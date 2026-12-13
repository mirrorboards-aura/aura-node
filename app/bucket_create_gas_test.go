package app_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	storetypes "cosmossdk.io/store/types"
	abci "github.com/cometbft/cometbft/abci/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/aura/names"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
)

// The gas of MsgHostingExec{MsgCreateBucket} (ID-74, XS-59), the transaction of `x s3 mb` that follows the swap
// of AKT to ACT in bme. x cannot simulate it before the block of the swap, so its plan assumes the gas; the test
// gives that assumption its measurement. Each row runs twice on one fresh app: simulated as x simulates (an
// empty signature and a fee of one unit, BaseApp.Simulate on the committed state, the path of the Simulate
// query) and delivered signed in the block after an empty one (BaseApp.SimDeliver). The state is what the swap left: the
// hosting account holds AKT for the deposits of the default params and the minted ACT, and the active key of the
// organization, which signed the swap, has its public key on its account and the sequence 1. The test prints the
// table and fails when a row reaches its limit, the heaviest measured gas times 1.5 rounded up to full 10 000
// (gasLimitOf).

// bucketGasCase is one row of the table.
type bucketGasCase struct {
	row string
	// heavy is the heaviest bucket that `x s3 mb` can ask for: of the heaviest identity (newHeaviestIdentity: an
	// organization with a name of the longest length and an owned identity in its space with a label of the longest
	// length and its own active key, both with an encryption key), with a name of the longest length (ID-25; the
	// address of XS-5 still fits), custody platform, which stores the epoch, and min_copies 2, as the second bucket
	// of that identity.
	heavy bool
	// delegated sends MsgHostingExec inside MsgExec of a delegated key whose HostingExecAuthorization lists every
	// type of ID-74 and names a service of the organization as the budget subject, which is attached to the deepest
	// budget of the heaviest budget path (delegateHosting) whose counters have been charged before, with the fee
	// from a feegrant with a spend limit and no expiration, as x grants them (X-29, X-30). The hook of BU-30
	// measures the money of the organization around the message; the deposit stays in the funds of the
	// organization (ID-81), so nothing is charged. Otherwise the active key signs and pays.
	delegated bool
}

var bucketGasCases = []bucketGasCase{
	{row: "T  typical: bucket of acme-corp, active key signs and pays"},
	{row: "H  heaviest identity (30-char organization, owned, encryption keys), 32-char name, 2 copies, 2nd bucket", heavy: true},
	{row: "G  H inside MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant", heavy: true, delegated: true},
}

// bucketGasLimits are the limits of the rows, from the heaviest measured gas of each (gasLimitOf). A row without
// a limit fails the test, so a new row needs its limit.
var bucketGasLimits = map[string]uint64{
	"T  typical: bucket of acme-corp, active key signs and pays":                                                     160_000,
	"H  heaviest identity (30-char organization, owned, encryption keys), 32-char name, 2 copies, 2nd bucket":        170_000,
	"G  H inside MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant": 250_000,
}

// bucketGasName is a typical name of a bucket of `x s3 mb`.
const bucketGasName = "docs"

// bucketRig is an app with the organization of the row (acme-corp, or the organization of the heaviest identity) in
// the state that the swap left, and the transaction of the row.
type bucketRig struct {
	c       *spendChain
	key     cryptotypes.PrivKey // the signer of the transaction
	granter sdk.AccAddress      // the fee granter, nil when the signer pays
	msg     sdk.Msg             // the one message of the transaction
	check   func()              // the checks of the state after the delivery, nil when there are none
}

func newBucketRig(t *testing.T, tc bucketGasCase) *bucketRig {
	t.Helper()

	require.True(t, tc.heavy || !tc.delegated, "a delegated row needs the heaviest identity")

	c := newSpendChain(t)
	ctx := c.ctx()
	org, identity := c.acme, c.acme.id
	owned := heaviestIdentity{}

	if tc.heavy {
		owned = newHeaviestIdentity(c)
		org, identity = owned.org, owned.id
	}

	params, err := c.app.Keepers.Aura.Xs3.Params(ctx)
	require.NoError(t, err)
	require.Equal(t, sdkutil.DenomUakt, params.BucketDeposit.Denom, "the default params take the deposit in AKT")

	// What the swap left: AKT for two deposits and change, and the minted ACT.
	deposits := params.BucketDeposit.Amount.MulRaw(2).AddRaw(4_000_000)
	require.NoError(t, fund(ctx, c.app, org.hosted, sdk.NewCoins(sdk.NewCoin(sdkutil.DenomUakt, deposits), sdk.NewInt64Coin(sdkutil.DenomUact, 25_000_000))))
	require.NoError(t, fund(ctx, c.app, org.addr, uact(1_000)))

	bucket := func(identity uint64, name string, copies uint32) *xs3v1.MsgCreateBucket {
		return &xs3v1.MsgCreateBucket{
			Signer: org.hosted.String(), IdentityId: identity, Name: name, Custody: identityv1.Custody_CUSTODY_PLATFORM,
			XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: true}, MinCopies: copies,
		}
	}

	measured := bucket(identity, bucketGasName, 1)

	if tc.heavy {
		c.mustHandle(hostingExec(t, org, bucket(identity, bucketGasName, 1)))
		measured = bucket(identity, strings.Repeat("a", names.MaxLabelLength), 2)
	}

	r := &bucketRig{c: c, key: org.key, msg: hostingExec(t, org, measured)}

	if tc.delegated {
		d := c.delegateHosting(owned)
		r.key, r.granter, r.msg = d.key, d.granter, d.exec(r.msg)

		// The deposit of a bucket is in AKT and stays in the funds of the organization: nothing is charged.
		r.check = func() { require.EqualValues(t, d.primed, c.used(d.budget), "nothing is charged to the budget") }
	}

	// The active key of the organization signed the swap, which goes only directly (BU-30): its public key is on
	// its account, and its sequence is 1. In row G the delegated key may sign for the first time, so its account
	// has no public key yet and the ante handler writes it, the heavier case.
	accounts := c.app.Keepers.Cosmos.Acct
	account := accounts.GetAccount(ctx, org.addr)
	require.NotNil(t, account)
	require.NoError(t, account.SetPubKey(org.key.PubKey()))
	require.NoError(t, account.SetSequence(1))
	accounts.SetAccount(ctx, account)

	return r
}

// messageGas is the gas of the handler of the message alone, on a copy of the state that is thrown away.
func (r *bucketRig) messageGas(t *testing.T) uint64 {
	t.Helper()

	ctx, _ := r.c.ctx().CacheContext()
	ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())

	_, err := r.c.app.MsgServiceRouter().Handler(r.msg)(ctx, r.msg)
	require.NoError(t, err)

	return ctx.GasMeter().GasConsumed()
}

// simulatedAndDelivered simulates the transaction as x does on the committed state, then delivers it signed
// in the block after the next one, and returns both gas values.
func (r *bucketRig) simulatedAndDelivered(t *testing.T) (simulated, delivered uint64) {
	t.Helper()

	app, cfg := r.c.app, r.c.app.TxConfig()
	next := r.c.ctx().BlockTime().Add(6 * time.Second)

	bytes, err := cfg.TxEncoder()(r.c.buildTx(t, r.key, r.granter, uact(1), false, r.msg))
	require.NoError(t, err)

	// The setup ran on the state of the block after FinalizeBlock wrote it, so it is written here, and the
	// commit gives it to the state that a simulation reads.
	store, ok := r.c.ctx().MultiStore().(storetypes.CacheMultiStore)
	require.True(t, ok)
	store.Write()

	_, err = app.Commit()
	require.NoError(t, err)

	// One empty block runs the end blockers on the state of the setup, as they have run in reality before x
	// simulates the transaction at its execution (the leader queue of xs3 is empty then), and its commit is what
	// the simulation reads.
	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 2, Time: next})
	require.NoError(t, err)

	_, err = app.Commit()
	require.NoError(t, err)

	info, _, err := app.Simulate(bytes)
	require.NoError(t, err)

	simulated = info.GasUsed

	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 3, Time: next.Add(6 * time.Second)})
	require.NoError(t, err)

	info, _, err = app.SimDeliver(cfg.TxEncoder(), r.c.buildTx(t, r.key, r.granter, uact(gasFee), true, r.msg))
	require.NoError(t, err)

	return simulated, info.GasUsed
}

func TestBucketCreateGas_Table(t *testing.T) {
	var table strings.Builder

	fmt.Fprintf(&table, "\n%-110s %9s %9s %9s %9s\n", "case", "simulated", "delivered", "message", "limit")

	type result struct{ simulated, delivered uint64 }

	results := map[string]result{}

	for _, tc := range bucketGasCases {
		r := newBucketRig(t, tc)
		msg := r.messageGas(t)
		simulated, delivered := r.simulatedAndDelivered(t)

		if r.check != nil {
			r.check()
		}

		results[tc.row] = result{simulated, delivered}
		fmt.Fprintf(&table, "%-110s %9d %9d %9d %9d\n", tc.row, simulated, delivered, msg, gasLimitOf(max(simulated, delivered)))
	}

	t.Log(table.String())

	for _, tc := range bucketGasCases {
		m := results[tc.row]
		limit, ok := bucketGasLimits[tc.row]
		require.True(t, ok, "row %q has no limit; the heaviest measured would give %d", tc.row, gasLimitOf(max(m.simulated, m.delivered)))
		require.Less(t, max(m.simulated, m.delivered), limit, "row %q: the gas reached its limit", tc.row)
	}
}
