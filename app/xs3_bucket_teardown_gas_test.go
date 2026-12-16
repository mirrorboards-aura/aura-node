package app_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/aura/names"
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	escrowkeeper "github.com/mirrorboards-aura/aura-node/x/escrow/keeper"
)

// The gas of `x s3 bucket update` and `x s3 rb` (XS-6, XS-10, XS-39, XS-57, XS-59, XS-79, XS-81, XS-84): the change
// of the settings of a bucket, its deletion, and the closing of the leases of its replicas after the deletion. They
// are measured as the replica steps of `x s3 mb` are (xs3_replica_steps_gas_test.go): every row on a fresh app in
// the heaviest state the command can meet, made with the handlers of the messages; the transaction is simulated as
// x simulates and delivered signed in the block after an empty one, directly and inside MsgExec of a delegated key.
//
// The bucket is the heaviest of newHeaviestIdentity, whose identity has a second live bucket, so the counters of the
// identity stay and are written. It carries the largest settings (heaviestSettings) with its first replica as the
// primary. Its n active replicas are SYNC, each the one lease of a deployment of 32 TiB at the maximum price of x,
// whose escrow a payer has topped up. A bucket with a leader also holds as many RETAINED replicas as fit beside them
// (MaxReplicas in all): a chain of replacements left all but the last with replaced_by set, the last was removed,
// and their leases are still open. Every message reads all of them (loadView), and the hook of xs3 reads them for
// every closed lease. A bucket without a leader (term 0) has only its LEARNING replicas, since only a bucket with a
// leader keeps a replica that left (XS-7). The orders hold no other bid: the closing touches only the open and
// active bids of an order, which the market finds by their state, never the bids a lease made lost, so those add
// no gas to these rows.
//
//  1. MsgUpdateBucket sends the largest settings again (other prefixes of the same lengths) and raises min_copies
//     from 1 to 2 on a bucket whose replicas voted, so the chain checks that a leading replica stays (XS-11).
//  2. MsgDeleteBucket deletes a bucket whose replicas voted, with a leader: they go RETAINED and the bucket stays,
//     deleted; or a bucket whose replicas are LEARNING and that never had a leader: they leave with their reserves
//     paid back and the bucket is destroyed with its deposit paid back.
//  3. After the deletion of a bucket with a leader, one MsgHostingExec closes leases: either MsgCloseLease of each
//     lease or MsgCloseDeployment of each deployment, of the n replicas that were active, or, when the leases of
//     the RETAINED replicas are closed too, of as many as one MsgHostingExec carries (MaxHostingMsgs): the 8 that
//     were active and 8 RETAINED; the leases of all MaxReplicas replicas take two. The hook of xs3 changes nothing,
//     since every replica is RETAINED.
//     The escrow of each such deployment holds its own deposit, which the payer (the owner, whose top-up merges into
//     that entry) has topped up, or, in the rows with full escrows, also an owner entry in uakt and
//     MaxDepositEntries (16) grant entries, each from its own grant to the owner with one denomination in its limit.
//     MsgCloseDeployment pays each grant entry back to its granter and gives the limit of the grant back. Those rows
//     are the heaviest for grants with one denomination in their limits (xs3_bucket_fund_gas_test.go has the slope
//     rows). An escrow whose owner pays from its balance, as x does through the hosting account, never holds a grant
//     entry, so its closing is bounded by the rows without full escrows; a deposit with the source grant can meet
//     grants of any size, chosen by their granters, unsolicited ones included, and that closing has no bound (K-59,
//     aura-research chain/index.typ).
//
// Directly, the manager signs MsgUpdateBucket and MsgDeleteBucket, and the active key of the organization signs
// MsgHostingExec. Inside MsgExec, a delegated key that signs for the first time holds a GenericAuthorization of the
// manager for the bucket messages, as `x grant create` grants them (X-30), or the HostingExecAuthorization of
// delegateHosting for the closing, with the fee from a feegrant. A row fails when its gas reaches its limit
// (gasLimitOf).

// teardownStep is the message of a row.
type teardownStep int

const (
	teardownUpdate teardownStep = iota + 1
	teardownDelete
	teardownCloseLeases
	teardownCloseDeployments
)

// teardownGasCase is one row of the table.
type teardownGasCase struct {
	step teardownStep
	n    int // the number of active replicas of the bucket
	// leader has the active replicas VOTING and the bucket a leader with RETAINED replicas beside them; otherwise
	// the replicas are LEARNING at the term 0. Only the deletion is measured both ways.
	leader bool
	// every closes the leases of MaxHostingMsgs replicas, the n that were active and RETAINED ones, instead of those
	// of the n that were active.
	every bool
	// full gives the escrow of each closed lease's deployment its own deposit, an owner entry in uakt and
	// MaxDepositEntries grant entries with one denomination in their limits: the heaviest such escrow, not a bound
	// (K-59). Only the rows that close leases of MaxHostingMsgs replicas have it.
	full bool
	// delegated sends the transaction inside MsgExec of a delegated key with a feegrant.
	delegated bool
}

// closing reports whether the row closes leases after the deletion.
func (tc teardownGasCase) closing() bool {
	return tc.step == teardownCloseLeases || tc.step == teardownCloseDeployments
}

func (tc teardownGasCase) row() string {
	titles := map[teardownStep]string{
		teardownUpdate:           "MsgUpdateBucket largest settings, min_copies 1 to 2",
		teardownDelete:           "MsgDeleteBucket",
		teardownCloseLeases:      "MsgCloseLease per replica, after the deletion",
		teardownCloseDeployments: "MsgCloseDeployment per replica, after the deletion",
	}

	row := fmt.Sprintf("%s, n=%d", titles[tc.step], tc.n)

	switch {
	case tc.every:
		row = fmt.Sprintf("%s, n=%d (%d active, %d of the %d RETAINED)", titles[tc.step], identityv1.MaxHostingMsgs, tc.n,
			identityv1.MaxHostingMsgs-tc.n, xs3v1.MaxReplicas-tc.n)
	case tc.step == teardownDelete && tc.leader:
		row += fmt.Sprintf(", VOTING replicas, leader, %d RETAINED", xs3v1.MaxReplicas-tc.n)
	case tc.step == teardownDelete:
		row += ", LEARNING replicas, no leader (term 0)"
	default:
		row += fmt.Sprintf(", %d RETAINED", xs3v1.MaxReplicas-tc.n)
	}

	if tc.full {
		row += fmt.Sprintf(", full escrows (uakt owner entry, %d grant entries)", escrowkeeper.MaxDepositEntries)
	}

	if tc.delegated {
		if tc.closing() {
			row += ", MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant"
		} else {
			row += ", MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant"
		}
	}

	return row
}

func teardownGasCases() []teardownGasCase {
	cases := make([]teardownGasCase, 0, 38)

	for _, delegated := range []bool{false, true} {
		for _, n := range []int{1, 2, 8} {
			cases = append(cases, teardownGasCase{step: teardownUpdate, n: n, leader: true, delegated: delegated})
		}

		for _, leader := range []bool{true, false} {
			for _, n := range []int{1, 2, 8} {
				cases = append(cases, teardownGasCase{step: teardownDelete, n: n, leader: leader, delegated: delegated})
			}
		}

		for _, step := range []teardownStep{teardownCloseLeases, teardownCloseDeployments} {
			for _, n := range []int{1, 2, 8} {
				cases = append(cases, teardownGasCase{step: step, n: n, leader: true, delegated: delegated})
			}

			cases = append(cases, teardownGasCase{step: step, n: xs3v1.MaxActiveReplicas, leader: true, every: true, delegated: delegated})
			cases = append(cases, teardownGasCase{step: step, n: xs3v1.MaxActiveReplicas, leader: true, every: true, full: true, delegated: delegated})
		}
	}

	return cases
}

// teardownGasLimits are the limits of the rows, from the heaviest measured gas of each (gasLimitOf). A row without
// a limit fails the test, so a new row needs its limit.
var teardownGasLimits = map[string]uint64{
	"MsgUpdateBucket largest settings, min_copies 1 to 2, n=1, 31 RETAINED":                                                                                                                                                                            3_370_000,
	"MsgUpdateBucket largest settings, min_copies 1 to 2, n=2, 30 RETAINED":                                                                                                                                                                            3_370_000,
	"MsgUpdateBucket largest settings, min_copies 1 to 2, n=8, 24 RETAINED":                                                                                                                                                                            3_360_000,
	"MsgDeleteBucket, n=1, VOTING replicas, leader, 31 RETAINED":                                                                                                                                                                                       2_660_000,
	"MsgDeleteBucket, n=2, VOTING replicas, leader, 30 RETAINED":                                                                                                                                                                                       2_700_000,
	"MsgDeleteBucket, n=8, VOTING replicas, leader, 24 RETAINED":                                                                                                                                                                                       2_940_000,
	"MsgDeleteBucket, n=1, LEARNING replicas, no leader (term 0)":                                                                                                                                                                                      2_640_000,
	"MsgDeleteBucket, n=2, LEARNING replicas, no leader (term 0)":                                                                                                                                                                                      2_690_000,
	"MsgDeleteBucket, n=8, LEARNING replicas, no leader (term 0)":                                                                                                                                                                                      2_950_000,
	"MsgCloseLease per replica, after the deletion, n=1, 31 RETAINED":                                                                                                                                                                                  700_000,
	"MsgCloseLease per replica, after the deletion, n=2, 30 RETAINED":                                                                                                                                                                                  1_320_000,
	"MsgCloseLease per replica, after the deletion, n=8, 24 RETAINED":                                                                                                                                                                                  5_010_000,
	"MsgCloseLease per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED)":                                                                                                                                                             9_950_000,
	"MsgCloseLease per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED), full escrows (uakt owner entry, 16 grant entries)":                                                                                                          11_210_000,
	"MsgCloseDeployment per replica, after the deletion, n=1, 31 RETAINED":                                                                                                                                                                             750_000,
	"MsgCloseDeployment per replica, after the deletion, n=2, 30 RETAINED":                                                                                                                                                                             1_410_000,
	"MsgCloseDeployment per replica, after the deletion, n=8, 24 RETAINED":                                                                                                                                                                             5_350_000,
	"MsgCloseDeployment per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED)":                                                                                                                                                        10_630_000,
	"MsgCloseDeployment per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED), full escrows (uakt owner entry, 16 grant entries)":                                                                                                     22_180_000,
	"MsgUpdateBucket largest settings, min_copies 1 to 2, n=1, 31 RETAINED, MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                  3_410_000,
	"MsgUpdateBucket largest settings, min_copies 1 to 2, n=2, 30 RETAINED, MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                  3_410_000,
	"MsgUpdateBucket largest settings, min_copies 1 to 2, n=8, 24 RETAINED, MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                  3_410_000,
	"MsgDeleteBucket, n=1, VOTING replicas, leader, 31 RETAINED, MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                             2_710_000,
	"MsgDeleteBucket, n=2, VOTING replicas, leader, 30 RETAINED, MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                             2_750_000,
	"MsgDeleteBucket, n=8, VOTING replicas, leader, 24 RETAINED, MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                             2_990_000,
	"MsgDeleteBucket, n=1, LEARNING replicas, no leader (term 0), MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                            2_690_000,
	"MsgDeleteBucket, n=2, LEARNING replicas, no leader (term 0), MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                            2_730_000,
	"MsgDeleteBucket, n=8, LEARNING replicas, no leader (term 0), MsgExec of a delegated key, its first tx, GenericAuthorization, feegrant":                                                                                                            3_000_000,
	"MsgCloseLease per replica, after the deletion, n=1, 31 RETAINED, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                                              780_000,
	"MsgCloseLease per replica, after the deletion, n=2, 30 RETAINED, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                                              1_430_000,
	"MsgCloseLease per replica, after the deletion, n=8, 24 RETAINED, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                                              5_270_000,
	"MsgCloseLease per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED), MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                         10_400_000,
	"MsgCloseLease per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED), full escrows (uakt owner entry, 16 grant entries), MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":      11_660_000,
	"MsgCloseDeployment per replica, after the deletion, n=1, 31 RETAINED, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                                         820_000,
	"MsgCloseDeployment per replica, after the deletion, n=2, 30 RETAINED, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                                         1_510_000,
	"MsgCloseDeployment per replica, after the deletion, n=8, 24 RETAINED, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                                         5_610_000,
	"MsgCloseDeployment per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED), MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                                                    11_080_000,
	"MsgCloseDeployment per replica, after the deletion, n=16 (8 active, 8 of the 24 RETAINED), full escrows (uakt owner entry, 16 grant entries), MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant": 22_640_000,
}

// teardownEscrowBlocks is how many blocks at the maximum price a payer has deposited into the escrow of each
// replica's deployment beside the least deposit.
const teardownEscrowBlocks = 1_000

// teardownFunds is the ACT the hosting account gets beside replicaFunds: the reserves of MaxReplicas replicas at the
// maximum price (4.32e12 uact each) and the top-ups of their escrows.
const teardownFunds = 200_000_000_000_000

// heaviestSettings are the largest settings a bucket takes (ValidateSettings): the largest retention, and
// MaxPrefixes append-only prefixes, expiry rules of the most days and notification prefixes, each prefix of
// the most bytes of its list (MaxPrefixLength, MaxNotificationPrefixLength) ending with a slash. A prefix begins with the letter of its list and the letter of its
// place, so no expiry prefix overlaps an append-only prefix; fill makes the rest, so two calls with other fills
// give other prefixes of the same lengths.
func heaviestSettings(fill byte) (xs3v1.Retention, []string, []xs3v1.ExpiryRule, []string) {
	prefix := func(list, place, length int) string {
		return string([]byte{byte('a' + list), byte('a' + place)}) + strings.Repeat(string(fill), length-3) + "/" //nolint:gosec // G115: list and place are small indices
	}

	appendOnly := make([]string, xs3v1.MaxPrefixes)
	expiry := make([]xs3v1.ExpiryRule, xs3v1.MaxPrefixes)
	notification := make([]string, xs3v1.MaxPrefixes)

	for i := range xs3v1.MaxPrefixes {
		appendOnly[i] = prefix(0, i, xs3v1.MaxPrefixLength)
		expiry[i] = xs3v1.ExpiryRule{Prefix: prefix(1, i, xs3v1.MaxPrefixLength), Days: xs3v1.MaxExpiryDays}
		notification[i] = prefix(2, i, xs3v1.MaxNotificationPrefixLength)
	}

	retention := xs3v1.Retention{NoncurrentVersions: xs3v1.MaxNoncurrentVersions, NoncurrentDays: xs3v1.MaxNoncurrentDays}

	return retention, appendOnly, expiry, notification
}

// teardownLease is the lease of a replica with its deployment and the bid it came from.
type teardownLease struct {
	id       dv1.DeploymentID
	bid      mv1.BidID
	lease    xs3v1.LeaseID
	provider int
}

// teardownWorld builds the replicas of a row on a replicaWorld.
type teardownWorld struct {
	*replicaWorld
	delegation xs3v1.ProviderDelegation // of the provider of the leader, for the certificates of the leader
	server     cryptotypes.PrivKey      // the server key it delegates
	// spare is how many places of MaxReplicas stay free beside the replicas of a bucket with a leader (the rows of
	// the replacement keep one); 0 fills the bucket.
	spare int
}

// newLease makes the deployment of a replica, the bid of the provider p on it alone and the lease, and tops up the
// escrow of the deployment: the least deposit that x pays covers less than one block at the maximum price, and the
// escrow settles every payment of the account when a lease closes, so with it alone the closing would find the
// account overdrawn and close the deployment as unpaid, which is no rb. A payer tops it up (`MsgAccountDeposit`,
// xs3-spec 04-rynek).
func (w *teardownWorld) newLease(p int) teardownLease {
	w.t.Helper()

	ids := w.deployments(1)
	bids, err := w.bidsOn(ids[0], []int{p})
	require.NoError(w.t, err)

	leases := w.leases(bids)

	w.c.mustHandle(w.exec(&escrowv1.MsgAccountDeposit{
		Signer: w.identity.org.hosted.String(), ID: ids[0].ToEscrowAccountID(),
		Deposit: deposit.Deposit{Amount: sdk.NewInt64Coin(xs3v1.ReplicaDenom, teardownEscrowBlocks*replicaMaxPrice), Sources: deposit.Sources{deposit.SourceBalance}},
	}))

	return teardownLease{id: ids[0], bid: bids[0], lease: leases[0], provider: p}
}

// declare declares the replica of l, replacing the replica of replaces when it is not empty.
func (w *teardownWorld) declare(l teardownLease, replaces xs3v1.LeaseID) {
	msg := w.replicaWorld.declare(l.lease)
	msg.Replaces = replaces
	w.c.mustHandle(w.exec(msg))
}

// delegate makes the provider of the leader delegate a server key that signs the certificates of the leader (XS-62).
func (w *teardownWorld) delegate(leader int) {
	w.t.Helper()

	w.server = newKey("leader-server")
	w.delegation = w.delegationOf(leader, w.server)
}

// delegationOf is the delegation of the provider p to the server key server, valid from an hour before the block
// to a day after it (XS-62).
func (w *teardownWorld) delegationOf(p int, server cryptotypes.PrivKey) xs3v1.ProviderDelegation {
	w.t.Helper()

	provider := newKey(fmt.Sprintf("replica-provider-%d", p))
	require.Equal(w.t, w.providers[p], sdk.AccAddress(provider.PubKey().Address()))

	now := w.c.ctx().BlockTime()
	content := xs3v1.ProviderDelegationContent{
		ChainId: w.c.ctx().ChainID(), Provider: w.providers[p].String(), ServerKey: server.PubKey().Bytes(),
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
	}

	input, err := xs3v1.ProviderDelegationSigningInput(&content)
	require.NoError(w.t, err)

	signature, err := provider.Sign(xs3v1.ADR036SignBytes(w.providers[p].String(), input))
	require.NoError(w.t, err)

	return xs3v1.ProviderDelegation{Content: content, ProviderPubKey: provider.PubKey().Bytes(), Signature: signature}
}

// confirm makes the provider of l confirm its replica under the certificate of the leader (XS-11).
func (w *teardownWorld) confirm(l teardownLease) {
	w.t.Helper()

	bucket, err := w.c.app.Keepers.Aura.Xs3.Bucket(w.c.ctx(), w.bucket)
	require.NoError(w.t, err)

	certificate := xs3v1.ReplicaCertificate{
		ChainId: w.c.ctx().ChainID(), BucketId: w.bucket, Lease: l.lease, Term: bucket.Term, LogIndex: 1,
		MerkleRoot: make([]byte, xs3v1.MerkleRootLength), ExpiresAtHeight: w.c.ctx().BlockHeight() + xs3v1.MaxCertificateBlocks,
		Incarnation: make([]byte, xs3v1.IncarnationLength),
	}

	input, err := xs3v1.ReplicaCertificateSigningInput(&certificate)
	require.NoError(w.t, err)

	signature, err := w.server.Sign(xs3v1.ADR036SignBytes(sdk.AccAddress(w.server.PubKey().Address()).String(), input))
	require.NoError(w.t, err)

	w.c.mustHandle(&xs3v1.MsgConfirmReplica{
		Signer: l.lease.Provider, BucketId: w.bucket, Lease: l.lease, Certificate: certificate, Signature: signature,
		SignedBy: &xs3v1.MsgConfirmReplica_Server{Server: &w.delegation},
	})
}

// replicas builds the replicas of the row and returns the leases of the active ones, then those of the RETAINED ones.
// Without a leader, the providers 0 to n-1 declare n replicas, which stay LEARNING at the term 0. With a leader, the
// provider 0 declares and confirms the first replica at the term 0 and the end blocker makes it the leader at the
// term 1; then the provider n declares a chain of MaxReplicas-n replicas, each confirmed under the certificate of
// the leader: the first replaces nothing, each later one replaces the one before, which goes RETAINED with
// replaced_by, and the manager removes the last; then the providers 1 to n-1 declare the other active replicas,
// confirmed under the certificate of the leader. The chain runs before them, because during it the leader, the
// head of the chain and the new link are already 3 active replicas, and with n=8 active ones the first link would
// be one more than MaxActiveReplicas.
func (w *teardownWorld) replicas(n int, leader bool) (active, retained []teardownLease) {
	w.t.Helper()

	c := w.c

	if !leader {
		for p := range n {
			l := w.newLease(p)
			w.declare(l, xs3v1.LeaseID{})
			active = append(active, l)
		}

		require.NoError(w.t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

		return active, nil
	}

	first := w.newLease(0)
	w.declare(first, xs3v1.LeaseID{})
	c.mustHandle(&xs3v1.MsgConfirmReplica{Signer: first.lease.Provider, BucketId: w.bucket, Lease: first.lease})
	require.NoError(w.t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))
	active = append(active, first)

	w.delegate(0)

	previous := xs3v1.LeaseID{}

	for range xs3v1.MaxReplicas - n - w.spare {
		l := w.newLease(n)
		w.declare(l, previous)
		w.confirm(l)
		retained = append(retained, l)
		previous = l.lease
	}

	c.mustHandle(&xs3v1.MsgRemoveReplica{Signer: w.identity.managerAddr().String(), BucketId: w.bucket, Lease: previous})

	for p := 1; p < n; p++ {
		l := w.newLease(p)
		w.declare(l, xs3v1.LeaseID{})
		w.confirm(l)
		active = append(active, l)
	}

	require.NoError(w.t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

	return active, retained
}

// newTeardownRig builds the state before the step of the row and the transaction of the step. The checks of the
// state after the delivery are run by check.
func newTeardownRig(t *testing.T, tc teardownGasCase) (r *bucketRig, check func()) {
	t.Helper()

	providers := tc.n
	if tc.leader {
		providers++ // the provider of the chain of RETAINED replicas
	}

	w := &teardownWorld{replicaWorld: newReplicaWorld(t, 32*replicaTiB, providers)}
	c := w.c

	// The closing of full escrows takes more gas than the 10 000 000 of the other rows. The test app sets no block
	// max_gas (InitChain sets no consensus params); a real network takes it from its genesis (K-58).
	if tc.full {
		c.txGas = 100_000_000
	}
	r = &bucketRig{c: c}

	// The second live bucket of the identity, so that the counters of the identity stay when the measured bucket is
	// deleted or destroyed.
	params, err := c.app.Keepers.Aura.Xs3.Params(c.ctx())
	require.NoError(t, err)

	hosted := w.identity.org.hosted
	require.NoError(t, fund(c.ctx(), c.app, hosted, sdk.NewCoins(params.BucketDeposit, sdk.NewInt64Coin(xs3v1.ReplicaDenom, teardownFunds))))
	c.mustHandle(&xs3v1.MsgCreateBucket{
		Signer: hosted.String(), IdentityId: w.identity.id, Name: strings.Repeat("b", names.MaxLabelLength),
		Custody: identityv1.Custody_CUSTODY_PLATFORM, XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: true}, MinCopies: 1,
	})

	// The closing sent by the acting key: the delegation exists before the step, as `x grant create` made it.
	var delegation hostingDelegation

	if tc.delegated && tc.closing() {
		delegation = c.delegateHosting(w.identity)
	}

	active, retained := w.replicas(tc.n, tc.leader)

	manager := w.identity.managerAddr().String()
	settings := func(fill byte, minCopies uint32) *xs3v1.MsgUpdateBucket {
		retention, appendOnly, expiry, notification := heaviestSettings(fill)

		return &xs3v1.MsgUpdateBucket{
			Signer: manager, BucketId: w.bucket, Retention: retention, MinCopies: minCopies,
			AppendOnlyPrefixes: appendOnly, Expiry: expiry, NotificationPrefixes: notification, Primary: active[0].lease,
		}
	}

	// The bucket carries the largest settings and its primary before the step: with min_copies 1 before the update,
	// which raises it, and with min_copies 2 before the other steps. The end blocker takes it off the leader queue.
	minCopies := uint32(2)
	if tc.step == teardownUpdate {
		minCopies = 1
	}

	c.mustHandle(settings('x', minCopies))
	require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

	bucket, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
	require.NoError(t, err)
	require.Equal(t, active[0].lease, bucket.Primary)
	require.Equal(t, minCopies, bucket.MinCopies)

	if tc.leader {
		require.EqualValues(t, 1, bucket.Term)
		require.Equal(t, active[0].lease, bucket.Leader, "the first replica leads")
	} else {
		require.Zero(t, bucket.Term)
		require.True(t, bucket.Leader.IsEmpty())
	}

	state := xs3v1.ReplicaState_REPLICA_STATE_LEARNING
	if tc.leader {
		state = xs3v1.ReplicaState_REPLICA_STATE_VOTING
	}

	records := w.replicaWorld.replicas()
	byLease := map[xs3v1.LeaseID]xs3v1.Replica{}

	for _, replica := range records {
		require.True(t, replica.Reserve.IsPositive(), "the replica holds a reserve")
		byLease[replica.Lease] = replica
	}

	require.Len(t, records, len(active)+len(retained))
	require.Len(t, active, tc.n)

	for _, l := range active {
		require.Equal(t, state, byLease[l.lease].State)
	}

	if tc.leader {
		require.Len(t, records, xs3v1.MaxReplicas)

		for i, l := range retained {
			replica := byLease[l.lease]
			require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_RETAINED, replica.State)

			if i+1 < len(retained) {
				require.Equal(t, retained[i+1].lease, replica.ReplacedBy, "a RETAINED replica of the chain was replaced")
			} else {
				require.True(t, replica.ReplacedBy.IsEmpty(), "the last of the chain was removed")
			}
		}
	}

	// The closing follows the deletion, which left every replica RETAINED.
	if tc.closing() {
		c.mustHandle(&xs3v1.MsgDeleteBucket{Signer: manager, BucketId: w.bucket})
		require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))
	}

	allRetained := func() {
		after := w.replicaWorld.replicas()
		require.Len(t, after, xs3v1.MaxReplicas)

		for _, replica := range after {
			require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_RETAINED, replica.State)
		}
	}

	switch tc.step {
	case teardownUpdate:
		update := settings('y', 2)
		r.key, r.msg = w.identity.manager, update

		if tc.delegated {
			r.key, r.granter, r.msg = w.grantee(update)
		}

		check = func() {
			after, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
			require.NoError(t, err)
			require.EqualValues(t, 2, after.MinCopies)
			require.Equal(t, update.AppendOnlyPrefixes, after.AppendOnlyPrefixes)
			require.Equal(t, update.Expiry, after.Expiry)
			require.Equal(t, update.NotificationPrefixes, after.NotificationPrefixes)
			require.Equal(t, update.Retention, after.Retention)
			require.Equal(t, active[0].lease, after.Primary)
			require.Nil(t, after.ReadOnlySince)
			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))
		}

	case teardownDelete:
		del := &xs3v1.MsgDeleteBucket{Signer: manager, BucketId: w.bucket}
		r.key, r.msg = w.identity.manager, del

		if tc.delegated {
			r.key, r.granter, r.msg = w.grantee(del)
		}

		reserves := sdkmath.ZeroInt()

		for _, l := range active {
			reserves = reserves.Add(byLease[l.lease].Reserve.Amount)
		}

		act, akt := c.balance(hosted, xs3v1.ReplicaDenom), c.balance(hosted, sdkutil.DenomUakt)

		check = func() {
			after, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
			require.NoError(t, err)
			require.True(t, after.Deleted)
			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))

			if tc.leader {
				// XS-10: the replicas keep their reserves through the grace period, and the bucket keeps its deposit.
				require.False(t, after.Destroyed)
				require.NotNil(t, after.ReadOnlySince, "the bucket lost its last leading replica")
				allRetained()
				require.Equal(t, act, c.balance(hosted, xs3v1.ReplicaDenom))
				require.Equal(t, akt, c.balance(hosted, sdkutil.DenomUakt))

				return
			}

			// XS-7, XS-59: the replicas leave with their reserves paid back, and the bucket is destroyed with its
			// deposit paid back, both to the hosting account.
			require.True(t, after.Destroyed)
			require.Empty(t, w.replicaWorld.replicas())
			require.Equal(t, act+reserves.Int64(), c.balance(hosted, xs3v1.ReplicaDenom))
			require.Equal(t, akt+params.BucketDeposit.Amount.Int64(), c.balance(hosted, sdkutil.DenomUakt))
		}

	case teardownCloseLeases, teardownCloseDeployments:
		closed := active
		if tc.every {
			closed = append(append([]teardownLease{}, active...), retained[:identityv1.MaxHostingMsgs-len(active)]...)
		}

		// The most entries that the cut allows in the escrow of each closed lease's deployment, on top of its own
		// deposit (the payer of newLease is the owner, so its top-up merges into that entry and takes no capped slot):
		// an owner entry in uakt, which the hosting account holds, and MaxDepositEntries grant entries, each from a
		// grant with one denomination in its limit. That is the heaviest closing for such grants; with more
		// denominations in their limits it has no bound (K-59).
		var granters []sdk.AccAddress

		ids := make([]dv1.DeploymentID, len(closed))
		for k, l := range closed {
			ids[k] = l.id
		}

		akt := c.balance(hosted, sdkutil.DenomUakt)

		if tc.full {
			require.NoError(t, fund(c.ctx(), c.app, hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, int64(len(ids))*fundOwnerAkt))))

			for _, id := range ids {
				c.mustHandle(&escrowv1.MsgAccountDeposit{
					Signer: hosted.String(), ID: id.ToEscrowAccountID(),
					Deposit: deposit.Deposit{Amount: sdk.NewInt64Coin(sdkutil.DenomUakt, fundOwnerAkt), Sources: deposit.Sources{deposit.SourceBalance}},
				})
			}

			akt = c.balance(hosted, sdkutil.DenomUakt)
			granters = w.grantEntries(ids, escrowkeeper.MaxDepositEntries, fundTopUp)

			for _, id := range ids {
				entries := w.escrow(id).State.Deposits
				require.Len(t, entries, 2+escrowkeeper.MaxDepositEntries, "the owner's uact and uakt entries and the grant entries")
				require.Equal(t, sdkutil.DenomUakt, entries[1].Balance.Denom)
				require.Equal(t, deposit.SourceGrant, entries[len(entries)-1].Source)
			}
		}

		msgs := make([]sdk.Msg, len(closed))
		leases := map[int]int64{} // the leases closed per provider

		for k, l := range closed {
			if tc.step == teardownCloseLeases {
				msgs[k] = &mvbeta.MsgCloseLease{ID: l.bid.LeaseID()}
			} else {
				msgs[k] = &dvbeta.MsgCloseDeployment{ID: l.id}
			}

			leases[l.provider]++
		}

		r.key = w.identity.org.key
		r.msg = w.exec(msgs...)

		if tc.delegated {
			r.key, r.granter, r.msg = delegation.key, delegation.granter, delegation.exec(r.msg)
		}

		before := w.balances()

		var used int64
		if tc.delegated {
			used = c.used(delegation.budget)
		}

		check = func() {
			for k, l := range closed {
				lease, found := c.app.Keepers.Aura.Market.GetLease(c.ctx(), l.bid.LeaseID())
				require.True(t, found)
				require.Equal(t, mv1.LeaseClosed, lease.State)

				d, found := c.app.Keepers.Aura.Deployment.GetDeployment(c.ctx(), l.id)
				require.True(t, found)

				if tc.step == teardownCloseDeployments {
					require.Equal(t, dv1.DeploymentClosed, d.State)

					if tc.full {
						require.Equal(t, etypes.StateClosed, w.escrow(l.id).State.State)
						require.Empty(t, w.escrow(l.id).State.Deposits)
					}

					continue
				}

				// MsgCloseLease leaves the deployment active, and its group, still open, gets a new order.
				require.Equal(t, dv1.DeploymentActive, d.State)

				next := l.bid.OrderID()
				next.OSeq++

				order, found := c.app.Keepers.Aura.Market.GetOrder(c.ctx(), next)
				require.True(t, found, "the group of lease %d has a new order", k)
				require.Equal(t, mvbeta.OrderOpen, order.State)
			}

			// The closing of a bid pays its deposit back to its provider, and the escrow settles the blocks of the
			// lease to it on top.
			after, bidDeposit := w.balances(), w.bidDeposit()
			for p, count := range leases {
				require.Greater(t, after[p]-before[p], count*bidDeposit, "provider %d is paid for its %d leases", p, count)
			}

			// The closing pays every grant entry back to its granter and gives the limit of the grant back, and the
			// owner entry in uakt to the hosting account.
			if tc.full && tc.step == teardownCloseDeployments {
				for k, granter := range granters {
					require.Equal(t, int64(len(ids))*fundTopUp, c.balance(granter, xs3v1.ReplicaDenom), "granter %d is paid back", k)
					require.Equal(t, sdk.NewCoins(sdk.NewInt64Coin(xs3v1.ReplicaDenom, int64(len(ids))*fundTopUp)), w.grantLimit(granter), "grant %d", k)
				}

				require.Equal(t, akt+int64(len(ids))*fundOwnerAkt, c.balance(hosted, sdkutil.DenomUakt))
			}

			allRetained()
			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))

			if tc.delegated {
				require.EqualValues(t, used, c.used(delegation.budget), "nothing is charged to the budget")
			}
		}
	}

	// The keys that have signed before have their public key on the account and the sequence 1: the manager, whose
	// key is on chain since it signed MsgAcceptKey, and the active key of the organization. A delegated key signs
	// for the first time, as `x s3 rb` right after `x grant create`, so its account has no public key yet and the
	// ante handler writes it, the heavier case.
	accounts := c.app.Keepers.Cosmos.Acct

	for _, key := range []cryptotypes.PrivKey{w.identity.manager, w.identity.org.key} {
		account := accounts.GetAccount(c.ctx(), sdk.AccAddress(key.PubKey().Address()))
		require.NotNil(t, account)
		require.NoError(t, account.SetPubKey(key.PubKey()))
		require.NoError(t, account.SetSequence(1))
		accounts.SetAccount(c.ctx(), account)
	}

	return r, check
}

func TestXs3BucketTeardownGas_Table(t *testing.T) {
	var table strings.Builder

	cases := teardownGasCases()

	width := 0
	for _, tc := range cases {
		width = max(width, len(tc.row()))
	}

	fmt.Fprintf(&table, "\n%-*s %9s %9s %9s %9s\n", width, "case", "simulated", "delivered", "message", "limit")

	type result struct{ simulated, delivered uint64 }

	results := map[string]result{}

	for _, tc := range cases {
		r, check := newTeardownRig(t, tc)
		msg := r.messageGas(t)
		simulated, delivered := r.simulatedAndDelivered(t)

		check()

		results[tc.row()] = result{simulated, delivered}
		fmt.Fprintf(&table, "%-*s %9d %9d %9d %9d\n", width, tc.row(), simulated, delivered, msg, gasLimitOf(max(simulated, delivered)))
	}

	t.Log(table.String())

	for _, tc := range cases {
		m := results[tc.row()]
		limit, ok := teardownGasLimits[tc.row()]
		require.True(t, ok, "row %q has no limit; the heaviest measured would give %d", tc.row(), gasLimitOf(max(m.simulated, m.delivered)))
		require.Less(t, max(m.simulated, m.delivered), limit, "row %q: the gas reached its limit", tc.row())
	}
}
