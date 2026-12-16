package app_test

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	"cosmossdk.io/x/feegrant"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/aura/names"
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	pv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/provider/v1beta4"
	attrs "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/attributes/v1"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	resources "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/resources/v1beta4"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
)

// The gas of the replica steps of `x s3 mb` that follow the creation of the bucket (XS-8, XS-9, XS-12, XS-59,
// ID-74): the deployments of the replicas, their leases, the closing of a deployment whose chosen provider did
// not bid, the declaration of the replicas and the setting of the primary. They run after earlier transactions
// of the same command, so x cannot simulate them at plan time and assumes a gas per step; the test gives that
// assumption its measurements. As in the test of the bucket (bucket_create_gas_test.go) each row runs on a fresh
// app, in the state that the earlier steps left, which is made with the handlers of the messages: the
// transaction is simulated as x simulates and delivered signed in the block after an empty one. The bucket is
// the heaviest that `x s3 mb` can ask for (newHeaviestIdentity): of an owned identity with its own active key,
// the manager, and a label of 32 characters, in the space of an organization with a name of 30 characters, the
// longest for which the address of a bucket with a name of 32 characters fits; both identities have an
// encryption key. The bucket has custody platform, require_tee and min_copies 1 (min_copies and that the bucket
// is the first of its identity do not change the gas of these handlers). The deployments have the dseq of x at a
// height of two years of blocks. Every step is measured directly and inside MsgExec of the acting key. Directly,
// the inner messages are in one MsgHostingExec of the organization signed by its active key, which pays the
// fee; only the setting of the primary is a plain MsgUpdateBucket of the manager, which signs it itself. Inside
// MsgExec, steps 1 to 4 are sent by a delegated key with a HostingExecAuthorization of the organization whose
// budget subject is a service of the owned identity, attached to the deepest budget of the heaviest budget path
// whose counters have been charged before (delegateHosting), and the fee from a feegrant of the active key; step
// 5 is sent by a delegated key with a GenericAuthorization from the manager and the fee from a feegrant of the
// manager (XS-41). Step 6p is the provider path of MsgSuspendReplica (XS-23, XS-24; 05-usluga, 06-replikacja):
// the keeper takes as signer the manager or the provider of a VOTING replica, and the provider of a VOTING
// replica suspends the leader or another VOTING replica that has been silent. The rows are those of step 6 (a
// bucket with a leader, all n active replicas VOTING, the most RETAINED ones) with the provider of the
// non-leader replica 1 suspending the leader, directly, signed and paid by the provider's own key, and inside
// MsgExec of the provider's server key, to which the provider has granted authz on MsgConfirmReplica,
// MsgSuspendReplica and MsgRemoveReplica (a GenericAuthorization each, only the one of MsgSuspendReplica is
// read). The provider pays the fee of the server key, which sets fee.granter to its address (05-usluga): the
// feegrant is an AllowedMsgAllowance for MsgExec only that wraps a PeriodicAllowance of 24 hours with an empty
// basic spend limit and the expiry of the grants (serverExec). A provider may not suspend the last leading replica
// (ErrNoLeadingReplica), so these rows start at n=2. The rows where the provider suspends its own non-leader
// replica (XS-24) cost the same as the leader rows to the unit: the handler does the same reads and writes
// whatever replica it suspends, and the leader changes later in the end blocker, so they cover the permission,
// not a lighter case. Steps 6c and 6r are the two other messages of the server key (05-usluga), each signed by
// the provider of its replica, directly and inside MsgExec of its server key with the grants and the feegrant of
// step 6p (xs3 sizes the period_spend_limit of that feegrant by the highest limit of the three messages inside
// MsgExec). Only the provider signs
// MsgConfirmReplica (the keeper reads the provider of the replica); the manager's certificate that the server
// carries after `x s3 bucket recover` is the heaviest case: the bucket holds all MaxReplicas replicas, the
// confirmed one is a LEARNING replacement of the last of n active ones (n=2 and 7; step 7 runs n=1, 2 and 7, and at n=1
// the replaced replica is the primary, which is lighter), the bucket is
// read-only with min_copies 2 (the manager suspended the n replicas a minute before the block, so the window of
// freshness is over), and the message carries the signed state of each of the 32 replicas (the most that
// `statuses` takes, each with its delegation: 32 delegations and 32 signatures that the handler verifies, and
// the bytes of the transaction; VerifySignature charges no gas, so the cost comes from the reads and the bytes). The row with the certificate of the server of the leader, which every other
// confirmation carries, replaces a VOTING replica in a bucket with a leader and is lighter. MsgRemoveReplica is
// signed by the manager or the provider of the replica (LEARNING or VOTING); the heaviest case is that of a
// bucket that had a leader, whose replica goes RETAINED: the provider of an active replica that is not the
// primary removes it from a bucket of MaxReplicas replicas (n=8; removing the primary clears bucket.primary, so
// the bucket record it saves is about 3.6K gas shorter). The n=1 row removes the leader, which is the primary and
// the last leading replica, and so also makes the bucket read-only. The rows of a bucket at the term 0, whose
// replica disappears and whose reserve goes back to the hosting account, are lighter. The live fields that the
// test chain keeps short or leaves out add to this: timestamps on a running chain carry nanoseconds (the 96
// timestamps of the restore message, a chain_time, a not_before and a not_after in each of 32 states, are about
// 5.8K gas), and provider records may carry more attributes than the 3 of the test (aura-ax registers up to 10;
// each 100 bytes more per record are about 9.6K gas over 32 reads); both fit the margin of 1.5 below. The groups are priced at the maximum of x (replicaMaxPrice) and the bids carry the resources
// offer that aura-provider sends. Block heights, balances and account numbers are those of a fresh test chain;
// on a running network these fields are a few bytes longer, a few thousand gas on the heaviest rows (under 1 %),
// which the margin of 1.5 covers. A row fails when its gas reaches its limit, the heaviest measured gas times 1.5
// rounded up to full 10 000 (gasLimitOf).

// The attributes of XS-12: the capability of a provider and the class of the volume of a replica.
const (
	replicaCapability    = "capabilities/aura/xs3"
	replicaClassKey      = "class"
	replicaClass         = "xs3"
	replicaPersistentKey = "persistent"
	replicaTrue          = "true"
)

const (
	replicaGiB = uint64(1) << 30
	replicaTiB = uint64(1) << 40
)

// replicaStep is the step of the plan that a row measures.
type replicaStep int

const (
	stepCreateDeployments replicaStep = iota + 1
	stepCreateLeases
	stepCloseDeployment
	stepDeclareReplicas
	stepSetPrimary
	stepSuspendReplica
	stepReplaceReplica
	stepProviderSuspend
	stepProviderConfirm
	stepProviderRemove
)

// replicaGasCase is one row of the table.
type replicaGasCase struct {
	step replicaStep
	n    int // the number of inner messages, or for the primary the number of replicas on the bucket
	// size is the volume of the group of each replica, in bytes; steps 4 and 5 do not depend on it (it moves
	// their gas by 9) and run with the typical one.
	size uint64
	// others are the other open bids on each order of the step: for the leases the losers beside the winning
	// bid, which the lease closes (server.go, "close losing bids"), for the closing of a deployment all of
	// its bids, which the closing of the group closes (OnGroupClosed).
	others replicaBids
	// For the primary: voting has the replicas VOTING, as after the votes of their providers, otherwise they
	// are LEARNING, as right after their declarations; granted sends MsgUpdateBucket inside MsgExec of a
	// delegated key with a GenericAuthorization of the manager and the fee from its allowance, as `x grant
	// create` grants them (X-30), otherwise the manager signs and pays.
	voting, granted bool
	// delegated is for steps 1 to 4 and 7: MsgHostingExec goes inside MsgExec of a delegated key with a
	// HostingExecAuthorization and a feegrant (hostingDelegation) instead of the active key of the organization
	// signing it.
	delegated bool
	// For step 6 granted is as for step 5: the manager signs MsgSuspendReplica or a delegated key sends it
	// inside MsgExec with a GenericAuthorization of the manager. The n replicas of steps 6 and 7 are the
	// active ones of a bucket with a leader that holds as many RETAINED replicas as the chain allows (see
	// churnWorld): step 6 suspends the leader, step 7 declares a replica that replaces the last active one.
	// Step 6p is step 6 signed by the provider of a VOTING replica (the n >= 2 replicas are all VOTING): it
	// suspends the leader, or with own the provider of the last active replica, which does not lead, suspends its
	// own replica. granted sends it inside MsgExec of the server key of the provider with a GenericAuthorization
	// of the provider and the fee from its allowance, otherwise the provider signs and pays.
	own bool
	// Step 6c is MsgConfirmReplica and step 6r MsgRemoveReplica, signed by the provider of the replica, directly or
	// inside MsgExec of its server key (granted, as in step 6p). Step 6c confirms the LEARNING replica that
	// replaces the last of the n active ones, with the certificate of the server of the leader, or with restore
	// the certificate of the manager of a read-only bucket with min_copies 2 and the signed states of all 32
	// replicas. Step 6r removes the leader, which is the primary, of a bucket with n VOTING replicas, or with
	// leaderless the primary of a bucket at the term 0 with n LEARNING replicas, whose reserve goes back.
	restore, leaderless bool
}

// replicaBids is how many other bids the order has: none, one, or as many as the chain accepts.
type replicaBids int

const (
	bidsNone replicaBids = iota
	bidsOne
	bidsMax
)

func (tc replicaGasCase) row() string {
	names := map[replicaStep]string{
		stepCreateDeployments: "1 MsgCreateDeployment",
		stepCreateLeases:      "2 MsgCreateLease",
		stepCloseDeployment:   "3 MsgCloseDeployment",
		stepDeclareReplicas:   "4 MsgDeclareReplica",
		stepSetPrimary:        "5 MsgUpdateBucket primary",
		stepSuspendReplica:    "6 MsgSuspendReplica",
		stepReplaceReplica:    "7 MsgDeclareReplica replaces",
		stepProviderSuspend:   "6p MsgSuspendReplica by a provider",
		stepProviderConfirm:   "6c MsgConfirmReplica by a provider",
		stepProviderRemove:    "6r MsgRemoveReplica by a provider",
	}

	row := fmt.Sprintf("%s, n=%d", names[tc.step], tc.n)

	switch tc.step {
	case stepCreateDeployments:
		row += ", " + sizeLabel(tc.size)
	case stepCreateLeases:
		row += ", " + sizeLabel(tc.size) + ", losing bids " + map[replicaBids]string{bidsNone: "0", bidsOne: "1", bidsMax: "max"}[tc.others]
	case stepCloseDeployment:
		row += ", " + sizeLabel(tc.size) + ", open bids " + map[replicaBids]string{bidsNone: "0", bidsOne: "1", bidsMax: "max"}[tc.others]
	case stepDeclareReplicas:
	case stepSetPrimary:
		state, signer := "LEARNING", "manager signs"
		if tc.voting {
			state = "VOTING"
		}

		if tc.granted {
			signer = "MsgExec of a delegated key, GenericAuthorization, feegrant"
		}

		row += ", " + state + " replicas, " + signer
	case stepSuspendReplica:
		signer := "manager signs"
		if tc.granted {
			signer = "MsgExec of a delegated key, GenericAuthorization, feegrant"
		}

		row += fmt.Sprintf(", VOTING replicas, leader, %d RETAINED, %s", xs3v1.MaxReplicas-tc.n, signer)
	case stepProviderSuspend:
		signer, target := "provider signs", "leader"
		if tc.granted {
			signer = "MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider"
		}

		if tc.own {
			target = "own non-leader replica"
		}

		row += fmt.Sprintf(", VOTING replicas, %s, %d RETAINED, %s", target, xs3v1.MaxReplicas-tc.n, signer)
	case stepProviderConfirm:
		signer, certificate := "provider signs", "certificate of the server of the leader, replaces a VOTING replica"
		if tc.granted {
			signer = "MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider"
		}

		if tc.restore {
			certificate = "read-only bucket with min_copies 2, certificate of the manager, 32 signed states, replaces a LEARNING replica"
		}

		row += fmt.Sprintf(", %s, %d RETAINED, %s", certificate, xs3v1.MaxReplicas-1-tc.n, signer)
	case stepProviderRemove:
		target := "own non-primary replica"
		if tc.n == 1 {
			target = "leader and primary"
		}

		signer, state := "provider signs", fmt.Sprintf("VOTING replicas, %s, %d RETAINED", target, xs3v1.MaxReplicas-tc.n)
		if tc.granted {
			signer = "MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider"
		}

		if tc.leaderless {
			state = "LEARNING replicas without a leader, " + target + ", reserve paid back"
		}

		row += ", " + state + ", " + signer
	case stepReplaceReplica:
		row += fmt.Sprintf(", %d active, %d RETAINED", tc.n, xs3v1.MaxReplicas-1-tc.n)
	}

	if tc.delegated {
		row += ", MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant"
	}

	return row
}

func sizeLabel(size uint64) string {
	if size == 32*replicaTiB {
		return "32 TiB"
	}

	return "10 GiB"
}

func replicaGasCases() []replicaGasCase {
	const typical = 10 * replicaGiB

	sizes := []uint64{typical, 32 * replicaTiB}
	cases := make([]replicaGasCase, 0, 75)

	for _, size := range sizes {
		for _, n := range []int{1, 2, 8} {
			cases = append(cases, replicaGasCase{step: stepCreateDeployments, n: n, size: size})
		}
	}

	for _, n := range []int{1, 2, 8} {
		cases = append(cases, replicaGasCase{step: stepCreateDeployments, n: n, size: 32 * replicaTiB, delegated: true})
	}

	for _, size := range sizes {
		for _, others := range []replicaBids{bidsNone, bidsOne, bidsMax} {
			cases = append(cases, replicaGasCase{step: stepCreateLeases, n: 1, size: size, others: others})
		}
	}

	cases = append(cases, replicaGasCase{step: stepCreateLeases, n: 1, size: 32 * replicaTiB, others: bidsMax, delegated: true})

	for _, size := range sizes {
		for _, others := range []replicaBids{bidsNone, bidsOne, bidsMax} {
			cases = append(cases, replicaGasCase{step: stepCloseDeployment, n: 1, size: size, others: others})
		}
	}

	cases = append(cases, replicaGasCase{step: stepCloseDeployment, n: 1, size: 32 * replicaTiB, others: bidsMax, delegated: true})

	for _, n := range []int{1, 2, 8} {
		cases = append(cases, replicaGasCase{step: stepDeclareReplicas, n: n, size: typical})
	}

	for _, n := range []int{1, 2, 8} {
		cases = append(cases, replicaGasCase{step: stepDeclareReplicas, n: n, size: typical, delegated: true})
	}

	for _, granted := range []bool{false, true} {
		for _, voting := range []bool{false, true} {
			for _, n := range []int{1, 2, 8} {
				cases = append(cases, replicaGasCase{step: stepSetPrimary, n: n, size: typical, voting: voting, granted: granted})
			}
		}
	}

	for _, granted := range []bool{false, true} {
		for _, n := range []int{1, 2, 8} {
			cases = append(cases, replicaGasCase{step: stepSuspendReplica, n: n, size: 32 * replicaTiB, granted: granted})
		}
	}

	// The provider of a VOTING replica may not suspend the last leading replica, so n=1 has no provider row.
	for _, granted := range []bool{false, true} {
		for _, n := range []int{2, 8} {
			cases = append(cases, replicaGasCase{step: stepProviderSuspend, n: n, size: 32 * replicaTiB, granted: granted})
		}
	}

	for _, granted := range []bool{false, true} {
		cases = append(cases, replicaGasCase{step: stepProviderSuspend, n: 8, size: 32 * replicaTiB, granted: granted, own: true})
	}

	for _, restore := range []bool{false, true} {
		for _, granted := range []bool{false, true} {
			for _, n := range []int{2, xs3v1.MaxActiveReplicas - 1} {
				cases = append(cases, replicaGasCase{step: stepProviderConfirm, n: n, size: 32 * replicaTiB, granted: granted, restore: restore})
			}
		}
	}

	for _, leaderless := range []bool{false, true} {
		for _, granted := range []bool{false, true} {
			for _, n := range []int{1, xs3v1.MaxActiveReplicas} {
				cases = append(cases, replicaGasCase{step: stepProviderRemove, n: n, size: 32 * replicaTiB, granted: granted, leaderless: leaderless})
			}
		}
	}

	// A bucket with n active replicas takes a replacement while the active ones are fewer than MaxActiveReplicas.
	for _, delegated := range []bool{false, true} {
		for _, n := range []int{1, 2, xs3v1.MaxActiveReplicas - 1} {
			cases = append(cases, replicaGasCase{step: stepReplaceReplica, n: n, size: 32 * replicaTiB, delegated: delegated})
		}
	}

	return cases
}

// replicaGasLimits are the limits of the rows, from the heaviest measured gas of each (gasLimitOf). A row without
// a limit fails the test, so a new row needs its limit.
var replicaGasLimits = map[string]uint64{
	"1 MsgCreateDeployment, n=1, 10 GiB": 270_000,
	"1 MsgCreateDeployment, n=2, 10 GiB": 430_000,
	"1 MsgCreateDeployment, n=8, 10 GiB": 1_420_000,
	"1 MsgCreateDeployment, n=1, 32 TiB": 270_000,
	"1 MsgCreateDeployment, n=2, 32 TiB": 430_000,
	"1 MsgCreateDeployment, n=8, 32 TiB": 1_420_000,
	"1 MsgCreateDeployment, n=1, 32 TiB, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant": 400_000,
	"1 MsgCreateDeployment, n=2, 32 TiB, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant": 590_000,
	"1 MsgCreateDeployment, n=8, 32 TiB, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant": 1_730_000,
	"2 MsgCreateLease, n=1, 10 GiB, losing bids 0":   330_000,
	"2 MsgCreateLease, n=1, 10 GiB, losing bids 1":   450_000,
	"2 MsgCreateLease, n=1, 10 GiB, losing bids max": 2_500_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids 0":   330_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids 1":   450_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids max": 2_500_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids max, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant": 2_560_000,
	"3 MsgCloseDeployment, n=1, 10 GiB, open bids 0":   250_000,
	"3 MsgCloseDeployment, n=1, 10 GiB, open bids 1":   370_000,
	"3 MsgCloseDeployment, n=1, 10 GiB, open bids max": 2_570_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids 0":   250_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids 1":   370_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids max": 2_570_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids max, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant": 2_630_000,
	"4 MsgDeclareReplica, n=1": 190_000,
	"4 MsgDeclareReplica, n=2": 300_000,
	"4 MsgDeclareReplica, n=8": 950_000,
	"4 MsgDeclareReplica, n=1, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant":                                                                                                                                                          250_000,
	"4 MsgDeclareReplica, n=2, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant":                                                                                                                                                          380_000,
	"4 MsgDeclareReplica, n=8, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant":                                                                                                                                                          1_180_000,
	"5 MsgUpdateBucket primary, n=1, LEARNING replicas, manager signs":                                                                                                                                                                                                        120_000,
	"5 MsgUpdateBucket primary, n=2, LEARNING replicas, manager signs":                                                                                                                                                                                                        120_000,
	"5 MsgUpdateBucket primary, n=8, LEARNING replicas, manager signs":                                                                                                                                                                                                        130_000,
	"5 MsgUpdateBucket primary, n=1, VOTING replicas, manager signs":                                                                                                                                                                                                          130_000,
	"5 MsgUpdateBucket primary, n=2, VOTING replicas, manager signs":                                                                                                                                                                                                          130_000,
	"5 MsgUpdateBucket primary, n=8, VOTING replicas, manager signs":                                                                                                                                                                                                          140_000,
	"5 MsgUpdateBucket primary, n=1, LEARNING replicas, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                                           150_000,
	"5 MsgUpdateBucket primary, n=2, LEARNING replicas, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                                           150_000,
	"5 MsgUpdateBucket primary, n=8, LEARNING replicas, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                                           150_000,
	"5 MsgUpdateBucket primary, n=1, VOTING replicas, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                                             150_000,
	"5 MsgUpdateBucket primary, n=2, VOTING replicas, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                                             150_000,
	"5 MsgUpdateBucket primary, n=8, VOTING replicas, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                                             160_000,
	"6 MsgSuspendReplica, n=1, VOTING replicas, leader, 31 RETAINED, manager signs":                                                                                                                                                                                           2_650_000,
	"6 MsgSuspendReplica, n=2, VOTING replicas, leader, 30 RETAINED, manager signs":                                                                                                                                                                                           2_650_000,
	"6 MsgSuspendReplica, n=8, VOTING replicas, leader, 24 RETAINED, manager signs":                                                                                                                                                                                           2_640_000,
	"6 MsgSuspendReplica, n=1, VOTING replicas, leader, 31 RETAINED, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                              2_670_000,
	"6 MsgSuspendReplica, n=2, VOTING replicas, leader, 30 RETAINED, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                              2_670_000,
	"6 MsgSuspendReplica, n=8, VOTING replicas, leader, 24 RETAINED, MsgExec of a delegated key, GenericAuthorization, feegrant":                                                                                                                                              2_670_000,
	"6p MsgSuspendReplica by a provider, n=2, VOTING replicas, leader, 30 RETAINED, provider signs":                                                                                                                                                                           2_640_000,
	"6p MsgSuspendReplica by a provider, n=8, VOTING replicas, leader, 24 RETAINED, provider signs":                                                                                                                                                                           2_640_000,
	"6p MsgSuspendReplica by a provider, n=8, VOTING replicas, own non-leader replica, 24 RETAINED, provider signs":                                                                                                                                                           2_640_000,
	"6p MsgSuspendReplica by a provider, n=2, VOTING replicas, leader, 30 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                                                                       2_670_000,
	"6p MsgSuspendReplica by a provider, n=8, VOTING replicas, leader, 24 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                                                                       2_670_000,
	"6p MsgSuspendReplica by a provider, n=8, VOTING replicas, own non-leader replica, 24 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                                                       2_670_000,
	"6c MsgConfirmReplica by a provider, n=2, certificate of the server of the leader, replaces a VOTING replica, 29 RETAINED, provider signs":                                                                                                                                2_710_000,
	"6c MsgConfirmReplica by a provider, n=7, certificate of the server of the leader, replaces a VOTING replica, 24 RETAINED, provider signs":                                                                                                                                2_700_000,
	"6c MsgConfirmReplica by a provider, n=2, certificate of the server of the leader, replaces a VOTING replica, 29 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                            2_730_000,
	"6c MsgConfirmReplica by a provider, n=7, certificate of the server of the leader, replaces a VOTING replica, 24 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                            2_730_000,
	"6c MsgConfirmReplica by a provider, n=2, read-only bucket with min_copies 2, certificate of the manager, 32 signed states, replaces a LEARNING replica, 29 RETAINED, provider signs":                                                                                     3_070_000,
	"6c MsgConfirmReplica by a provider, n=7, read-only bucket with min_copies 2, certificate of the manager, 32 signed states, replaces a LEARNING replica, 24 RETAINED, provider signs":                                                                                     3_070_000,
	"6c MsgConfirmReplica by a provider, n=2, read-only bucket with min_copies 2, certificate of the manager, 32 signed states, replaces a LEARNING replica, 29 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider": 3_100_000,
	"6c MsgConfirmReplica by a provider, n=7, read-only bucket with min_copies 2, certificate of the manager, 32 signed states, replaces a LEARNING replica, 24 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider": 3_090_000,
	"6r MsgRemoveReplica by a provider, n=1, VOTING replicas, leader and primary, 31 RETAINED, provider signs":                                                                                                                                                                2_650_000,
	"6r MsgRemoveReplica by a provider, n=8, VOTING replicas, own non-primary replica, 24 RETAINED, provider signs":                                                                                                                                                           2_650_000,
	"6r MsgRemoveReplica by a provider, n=1, VOTING replicas, leader and primary, 31 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                                                            2_670_000,
	"6r MsgRemoveReplica by a provider, n=8, VOTING replicas, own non-primary replica, 24 RETAINED, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                                                       2_680_000,
	"6r MsgRemoveReplica by a provider, n=1, LEARNING replicas without a leader, leader and primary, reserve paid back, provider signs":                                                                                                                                       2_580_000,
	"6r MsgRemoveReplica by a provider, n=8, LEARNING replicas without a leader, own non-primary replica, reserve paid back, provider signs":                                                                                                                                  2_610_000,
	"6r MsgRemoveReplica by a provider, n=1, LEARNING replicas without a leader, leader and primary, reserve paid back, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                                   2_610_000,
	"6r MsgRemoveReplica by a provider, n=8, LEARNING replicas without a leader, own non-primary replica, reserve paid back, MsgExec of the server key, GenericAuthorization of the provider, periodic feegrant of the provider":                                              2_630_000,
	"7 MsgDeclareReplica replaces, n=1, 1 active, 30 RETAINED":                                                                                                                                                                                                                2_700_000,
	"7 MsgDeclareReplica replaces, n=2, 2 active, 29 RETAINED":                                                                                                                                                                                                                2_700_000,
	"7 MsgDeclareReplica replaces, n=7, 7 active, 24 RETAINED":                                                                                                                                                                                                                2_700_000,
	"7 MsgDeclareReplica replaces, n=1, 1 active, 30 RETAINED, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant":                                                                                                                          2_760_000,
	"7 MsgDeclareReplica replaces, n=2, 2 active, 29 RETAINED, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant":                                                                                                                          2_760_000,
	"7 MsgDeclareReplica replaces, n=7, 7 active, 24 RETAINED, MsgExec of a delegated key, HostingExecAuthorization, heaviest budget path, feegrant":                                                                                                                          2_760_000,
}

// replicaWorld is the state around a row: the app with the organization of the heaviest identity, its owned
// identity, the bucket of that identity and the n providers.
type replicaWorld struct {
	t         *testing.T
	c         *spendChain
	size      uint64
	identity  heaviestIdentity
	bucket    uint64
	providers []sdk.AccAddress
	places    uint64 // the deployments made so far
}

// replicaHeight is the latest block height that x reads when it makes the dseq of a deployment: two years of
// blocks of 6 s, so the dseq takes the length it has on a network that runs.
const replicaHeight = 2 * 365 * 24 * 3600 / 6

func newReplicaWorld(t *testing.T, size uint64, providers int) *replicaWorld {
	t.Helper()

	c := newSpendChain(t)
	ctx := c.ctx()
	h := newHeaviestIdentity(c)
	org := h.org

	params, err := c.app.Keepers.Aura.Xs3.Params(ctx)
	require.NoError(t, err)
	require.Equal(t, sdkutil.DenomUakt, params.BucketDeposit.Denom, "the default params take the deposit in AKT")

	// The hosting account holds AKT for the deposit of the bucket and plenty of ACT for the deposits of the
	// deployments and the reserves of the replicas; the signer pays its fee (x pays it in AKT; the gas is the same).
	require.NoError(t, fund(ctx, c.app, org.hosted, sdk.NewCoins(
		sdk.NewCoin(sdkutil.DenomUakt, params.BucketDeposit.Amount.AddRaw(4_000_000)), sdk.NewInt64Coin(sdkutil.DenomUact, replicaFunds))))
	require.NoError(t, fund(ctx, c.app, org.addr, uact(1_000)))

	w := &replicaWorld{t: t, c: c, size: size, identity: h}

	// The bucket of the owned identity with a name of the longest length, as in the heaviest row of the bucket test.
	create := &xs3v1.MsgCreateBucket{
		Signer: org.hosted.String(), IdentityId: h.id, Name: strings.Repeat("a", names.MaxLabelLength),
		Custody: identityv1.Custody_CUSTODY_PLATFORM, XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: true}, MinCopies: 1,
	}
	res, err := c.app.MsgServiceRouter().Handler(create)(ctx, create)
	require.NoError(t, err)

	var created xs3v1.MsgCreateBucketResponse
	require.NoError(t, c.app.AppCodec().Unmarshal(res.MsgResponses[0].Value, &created))
	w.bucket = created.BucketId

	w.addProviders(providers)

	return w
}

// addProviders registers n more providers; they carry the attributes that the group requires (XS-12) and hold
// the deposit of a bid.
func (w *replicaWorld) addProviders(n int) {
	c, ctx := w.c, w.c.ctx()

	for range n {
		i := len(w.providers)
		provider := sdk.AccAddress(newKey(fmt.Sprintf("replica-provider-%d", i)).PubKey().Address())
		require.NoError(w.t, fund(ctx, c.app, provider, uact(50_000_000)))
		c.mustHandle(&pv1.MsgCreateProvider{
			Owner: provider.String(), HostURI: "https://provider.example:8443",
			Attributes: attrs.Attributes{
				{Key: replicaCapability, Value: replicaTrue},
				{Key: "capabilities/storage/1/class", Value: replicaClass},
				{Key: "capabilities/storage/1/persistent", Value: replicaTrue},
			},
		})
		w.providers = append(w.providers, provider)
	}
}

// nextID returns the id of a new deployment of the hosting account, with the dseq that x makes (x-router-s3,
// replica.rs): the height in the high 56 bits and the place of the deployment in the low 8.
func (w *replicaWorld) nextID() dv1.DeploymentID {
	require.Less(w.t, w.places, uint64(1<<8))

	id := dv1.DeploymentID{Owner: w.identity.org.hosted.String(), DSeq: replicaHeight<<8 | w.places}
	w.places++

	return id
}

// createDeployment is MsgCreateDeployment of the group of a replica of XS-12 with the deposit of the params.
func (w *replicaWorld) createDeployment(id dv1.DeploymentID) *dvbeta.MsgCreateDeployment {
	w.t.Helper()

	params, err := w.c.app.Keepers.Aura.Deployment.GetParams(w.c.ctx())
	require.NoError(w.t, err)

	minDeposit, err := params.MinDepositFor(xs3v1.ReplicaDenom)
	require.NoError(w.t, err)

	spec := dvbeta.GroupSpec{
		Name:         replicaClass,
		Requirements: attrs.PlacementRequirements{Attributes: attrs.Attributes{{Key: replicaCapability, Value: replicaTrue}}},
		Resources: dvbeta.ResourceUnits{{
			Resources: resources.Resources{
				ID:     1,
				CPU:    &resources.CPU{Units: resources.NewResourceValue(10)},
				Memory: &resources.Memory{Quantity: resources.NewResourceValue(1 << 20)},
				GPU:    &resources.GPU{Units: resources.NewResourceValue(0)},
				Storage: resources.Volumes{{
					Name:       "data",
					Quantity:   resources.ResourceValue{Val: sdkmath.NewIntFromUint64(w.size)},
					Attributes: attrs.Attributes{{Key: replicaClassKey, Value: replicaClass}, {Key: replicaPersistentKey, Value: replicaTrue}},
				}},
			},
			Count: 1,
			Price: sdk.NewDecCoin(xs3v1.ReplicaDenom, sdkmath.NewInt(replicaMaxPrice)),
		}},
	}

	msg := dvbeta.NewMsgCreateDeployment(id, []dvbeta.GroupSpec{spec}, xs3v1.ReplicaDeploymentHash(w.bucket),
		deposit.Deposit{Amount: minDeposit, Sources: deposit.Sources{deposit.SourceBalance}})

	// XS-12: the deployment of a replica asks for the reclamation window of at least 7 days.
	msg.Reclamation = &dv1.DeploymentReclamation{MinWindow: xs3v1.MinReclamationWindow}

	return msg
}

// replicaFunds is the ACT of the hosting account, in uact: the reserve of a replica at the maximum price is the
// price of 432 000 blocks (4.32e12 uact), and a row declares up to 8 replicas.
const replicaFunds = 100_000_000_000_000

// replicaMaxPrice is the price of the group of a replica, in uact per block: the maximum of x (`MOST_PER_BLOCK`,
// x-router-s3, price.rs), above which the chain refuses a group.
const replicaMaxPrice = 10_000_000

func (w *replicaWorld) exec(msgs ...sdk.Msg) *identityv1.MsgHostingExec {
	return hostingExec(w.t, w.identity.org, msgs...)
}

// deployments creates n deployments through MsgHostingExec and returns their ids.
func (w *replicaWorld) deployments(n int) []dv1.DeploymentID {
	w.t.Helper()

	ids := make([]dv1.DeploymentID, n)
	msgs := make([]sdk.Msg, n)

	for i := range ids {
		ids[i] = w.nextID()
		msgs[i] = w.createDeployment(ids[i])
	}

	w.c.mustHandle(w.exec(msgs...))

	return ids
}

// bid is MsgCreateBid of the provider i on the deployment id, at the price of the order, with the resources offer
// of the order as aura-provider sends it, the deposit of the params of x/market and the reclamation window of XS-9.
func (w *replicaWorld) bid(i int, id dv1.DeploymentID) *mvbeta.MsgCreateBid {
	w.t.Helper()

	ctx := w.c.ctx()
	bidID := mv1.BidID{Owner: id.Owner, DSeq: id.DSeq, GSeq: 1, OSeq: 1, Provider: w.providers[i].String()}

	order, found := w.c.app.Keepers.Aura.Market.GetOrder(ctx, bidID.OrderID())
	require.True(w.t, found)

	params, err := w.c.app.Keepers.Aura.Market.GetParams(ctx)
	require.NoError(w.t, err)

	min := params.BidMinDeposits.AmountOf(xs3v1.ReplicaDenom)
	require.True(w.t, min.IsPositive(), "the bid deposit is taken in ACT")

	window := xs3v1.MinReclamationWindow
	msg := mvbeta.NewMsgCreateBid(bidID, order.Price(),
		deposit.Deposit{Amount: sdk.NewCoin(xs3v1.ReplicaDenom, min), Sources: deposit.Sources{deposit.SourceBalance}},
		mvbeta.ResourceOfferFromRU(order.Spec.Resources))
	msg.ReclamationWindow = &window

	return msg
}

// bidsOn makes the providers bid on the deployment id, through the handler of x/market, and returns the
// bids. The refusal of a bid is returned as an error.
func (w *replicaWorld) bidsOn(id dv1.DeploymentID, providers []int) ([]mv1.BidID, error) {
	w.t.Helper()

	out := make([]mv1.BidID, 0, len(providers))

	for _, i := range providers {
		msg := w.bid(i, id)
		if err := w.c.handle(msg); err != nil {
			return out, err
		}

		out = append(out, msg.ID)
	}

	return out, nil
}

// bidders lists the providers that bid on the deployment k: the provider k, when winner is true, and `others`
// providers from first on.
func (w *replicaWorld) bidders(k int, winner bool, first, others int) []int {
	var out []int

	if winner {
		out = append(out, k)
	}

	for j := range others {
		out = append(out, first+j)
	}

	return out
}

// maxBids is the number of bids that the chain accepts on one order: bids from registered providers are made
// until the chain refuses one. An order takes exactly OrderMaxBids bids (x/market/handler/server.go), so the
// lease of a full order closes OrderMaxBids-1 losing bids and the closing of its deployment OrderMaxBids open
// ones, which x bounds its plan by. It returns the number of accepted bids and the refusal.
func maxBids(t *testing.T) (int, error) {
	t.Helper()

	w := newReplicaWorld(t, 10*replicaGiB, 0)

	params, err := w.c.app.Keepers.Aura.Market.GetParams(w.c.ctx())
	require.NoError(t, err)

	// Providers enough for the limit with some to spare; the chain, not this number, ends the loop.
	w.addProviders(int(params.OrderMaxBids) + 3)
	ids := w.deployments(1)

	accepted := 0

	for i := range w.providers {
		if _, err := w.bidsOn(ids[0], []int{i}); err != nil {
			require.ErrorIs(t, err, mv1.ErrInvalidBid)
			require.ErrorContains(t, err, "too many existing bids")
			require.EqualValues(t, params.OrderMaxBids, accepted, "an order takes exactly OrderMaxBids bids")

			return accepted, err
		}

		accepted++
	}

	require.Fail(t, "the chain accepted every bid", "%d bids", accepted)

	return accepted, nil
}

// leases accepts the bids through MsgHostingExec and returns the leases for MsgDeclareReplica.
func (w *replicaWorld) leases(bids []mv1.BidID) []xs3v1.LeaseID {
	w.t.Helper()

	msgs := make([]sdk.Msg, len(bids))
	out := make([]xs3v1.LeaseID, len(bids))

	for i, bid := range bids {
		msgs[i] = &mvbeta.MsgCreateLease{BidID: bid}
		out[i] = leaseOf(bid)
	}

	w.c.mustHandle(w.exec(msgs...))

	return out
}

func leaseOf(bid mv1.BidID) xs3v1.LeaseID {
	return xs3v1.LeaseID{Owner: bid.Owner, Dseq: bid.DSeq, Gseq: bid.GSeq, Oseq: bid.OSeq, Provider: bid.Provider}
}

// declare is MsgDeclareReplica in the mode SYNC of the hosting account, which takes the reserve in ACT.
func (w *replicaWorld) declare(lease xs3v1.LeaseID) *xs3v1.MsgDeclareReplica {
	return &xs3v1.MsgDeclareReplica{Signer: w.identity.org.hosted.String(), BucketId: w.bucket, Lease: lease, Mode: xs3v1.ReplicaMode_REPLICA_MODE_SYNC}
}

func (w *replicaWorld) declareAll(leases []xs3v1.LeaseID) *identityv1.MsgHostingExec {
	msgs := make([]sdk.Msg, len(leases))
	for i, lease := range leases {
		msgs[i] = w.declare(lease)
	}

	return w.exec(msgs...)
}

func (w *replicaWorld) replicas() []xs3v1.Replica {
	w.t.Helper()

	gs, err := w.c.app.Keepers.Aura.Xs3.ExportGenesis(w.c.ctx())
	require.NoError(w.t, err)

	return gs.Replicas
}

// balances are the uact balances of the providers.
func (w *replicaWorld) balances() []int64 {
	out := make([]int64, len(w.providers))
	for i, provider := range w.providers {
		out[i] = w.c.balance(provider, xs3v1.ReplicaDenom)
	}

	return out
}

// bidDeposit is the deposit of a bid of the params of x/market, in uact.
func (w *replicaWorld) bidDeposit() int64 {
	params, err := w.c.app.Keepers.Aura.Market.GetParams(w.c.ctx())
	require.NoError(w.t, err)

	return params.BidMinDeposits.AmountOf(xs3v1.ReplicaDenom).Int64()
}

// grantee is the acting key of the manager of the bucket (actingKey) with a GenericAuthorization of the type of
// msg, as `x grant create` grants it (X-30). It returns the key, the granter of the fee and MsgExec of msg.
func (w *replicaWorld) grantee(msg sdk.Msg) (cryptotypes.PrivKey, sdk.AccAddress, sdk.Msg) {
	w.t.Helper()

	manager := sdk.AccAddress(w.identity.manager.PubKey().Address())
	key, addr := w.c.actingKey(manager, authz.NewGenericAuthorization(sdk.MsgTypeURL(msg)))
	exec := authz.NewMsgExec(addr, []sdk.Msg{msg})

	return key, manager, &exec
}

// newReplicaStepRig builds the state before the step of the row and the transaction of the step. The checks
// of the state after the delivery are run by check. bids is the number of bids that one order takes.
func newReplicaStepRig(t *testing.T, tc replicaGasCase, bids int) (r *bucketRig, check func()) {
	t.Helper()

	if tc.step == stepSuspendReplica || tc.step == stepReplaceReplica || tc.step == stepProviderSuspend {
		return newReplicaChurnRig(t, tc)
	}

	if tc.step == stepProviderConfirm || tc.step == stepProviderRemove {
		return newReplicaServerRig(t, tc)
	}

	others := 0

	switch tc.others {
	case bidsNone:
	case bidsOne:
		others = 1
	case bidsMax:
		others = bids // all bids of an order, or beside the winning bid of a lease one less
		if tc.step == stepCreateLeases {
			others--
		}
	}

	w := newReplicaWorld(t, tc.size, tc.n+others)
	c := w.c
	r = &bucketRig{c: c, key: w.identity.org.key}

	// bidAll makes the bids of every deployment: the provider k wins the deployment k, when winners is true;
	// the providers from tc.n on are the others, the same on every order.
	bidAll := func(ids []dv1.DeploymentID, winners bool) (won []mv1.BidID, lost [][]mv1.BidID) {
		for k, id := range ids {
			got, err := w.bidsOn(id, w.bidders(k, winners, tc.n, others))
			require.NoError(t, err)

			if winners {
				won, lost = append(won, got[0]), append(lost, got[1:])
			} else {
				lost = append(lost, got)
			}
		}

		return won, lost
	}

	// The deposits of the other bids go back to their providers, one per order.
	before := []int64(nil)
	refunded := func(first int, orders int) {
		after, deposit := w.balances(), w.bidDeposit()
		for j := range others {
			i := first + j
			require.Equal(t, before[i]+int64(orders)*deposit, after[i], "the deposit of the bids of provider %d is refunded", i)
		}
	}

	// Steps 1 to 4 sent by the acting key: the delegation exists before the step, as `x grant create` made it
	// before `x s3 mb`.
	var delegation hostingDelegation

	if tc.delegated {
		delegation = c.delegateHosting(w.identity)
	}

	switch tc.step {
	case stepCreateDeployments:
		ids := make([]dv1.DeploymentID, tc.n)
		msgs := make([]sdk.Msg, tc.n)

		for i := range ids {
			ids[i] = w.nextID()
			msgs[i] = w.createDeployment(ids[i])
		}

		r.msg = w.exec(msgs...)
		check = func() {
			if tc.delegated {
				// The hook of BU-30 charged the deposits of the deployments, which fall from the hosting account, to
				// the whole path of the subject.
				params, err := c.app.Keepers.Aura.Deployment.GetParams(c.ctx())
				require.NoError(t, err)

				minDeposit, err := params.MinDepositFor(xs3v1.ReplicaDenom)
				require.NoError(t, err)
				charged := delegation.primed + int64(tc.n)*minDeposit.Amount.Int64()
				require.EqualValues(t, charged, c.used(delegation.budget), "the deposits are charged to the deepest budget")
				require.EqualValues(t, charged, c.used(1), "and to the root of the path")
			}

			for _, id := range ids {
				d, found := c.app.Keepers.Aura.Deployment.GetDeployment(c.ctx(), id)
				require.True(t, found)
				require.Equal(t, dv1.DeploymentActive, d.State)
				require.NotNil(t, d.Reclamation)
			}
		}

	case stepCreateLeases:
		won, lost := bidAll(w.deployments(tc.n), true)
		msgs := make([]sdk.Msg, tc.n)

		for i, bid := range won {
			msgs[i] = &mvbeta.MsgCreateLease{BidID: bid}
		}

		before = w.balances()
		r.msg = w.exec(msgs...)
		check = func() {
			for _, bid := range won {
				lease, found := c.app.Keepers.Aura.Market.GetLease(c.ctx(), bid.LeaseID())
				require.True(t, found)
				require.Equal(t, mv1.LeaseActive, lease.State)
			}

			for _, list := range lost {
				require.Len(t, list, others)

				for _, bid := range list {
					got, found := c.app.Keepers.Aura.Market.GetBid(c.ctx(), bid)
					require.True(t, found)
					require.Equal(t, mvbeta.BidLost, got.State)
				}
			}

			refunded(tc.n, tc.n)
		}

	case stepCloseDeployment:
		ids := w.deployments(1)
		_, lost := bidAll(ids, false)

		before = w.balances()
		r.msg = w.exec(&dvbeta.MsgCloseDeployment{ID: ids[0]})
		check = func() {
			d, found := c.app.Keepers.Aura.Deployment.GetDeployment(c.ctx(), ids[0])
			require.True(t, found)
			require.Equal(t, dv1.DeploymentClosed, d.State)
			require.Len(t, lost[0], others)

			for _, bid := range lost[0] {
				got, found := c.app.Keepers.Aura.Market.GetBid(c.ctx(), bid)
				require.True(t, found)
				require.Equal(t, mvbeta.BidClosed, got.State)
			}

			refunded(tc.n, 1)
		}

	case stepDeclareReplicas:
		won, _ := bidAll(w.deployments(tc.n), true)
		leases := w.leases(won)
		require.Empty(t, w.replicas(), "the bucket is fresh")

		r.msg = w.declareAll(leases)
		check = func() {
			replicas := w.replicas()
			require.Len(t, replicas, tc.n)

			for _, replica := range replicas {
				require.Equal(t, w.bucket, replica.BucketId)
				require.Equal(t, xs3v1.ReplicaMode_REPLICA_MODE_SYNC, replica.Mode)
			}

			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))
		}

	case stepSetPrimary:
		won, _ := bidAll(w.deployments(tc.n), true)
		leases := w.leases(won)
		c.mustHandle(w.declareAll(leases))
		require.Len(t, w.replicas(), tc.n)

		// The declarations put the bucket on the leader queue, and the end blocker of their block takes it off
		// without a leader: right after them the replicas are LEARNING and the term is 0. After the votes each
		// provider has confirmed its replica at the term 0 (no certificate), which puts the bucket on the queue
		// again, and the end blocker of xs3 has elected the leader at the term 1 and taken the bucket off.
		require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

		state, term := xs3v1.ReplicaState_REPLICA_STATE_LEARNING, uint64(0)

		if tc.voting {
			state, term = xs3v1.ReplicaState_REPLICA_STATE_VOTING, 1

			for _, lease := range leases {
				provider, err := sdk.AccAddressFromBech32(lease.Provider)
				require.NoError(t, err)
				c.mustHandle(&xs3v1.MsgConfirmReplica{Signer: provider.String(), BucketId: w.bucket, Lease: lease})
			}

			require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))
		}

		gs, err := c.app.Keepers.Aura.Xs3.ExportGenesis(c.ctx())
		require.NoError(t, err)
		require.Empty(t, gs.LeaderQueue, "the end blocker took the bucket off the leader queue")

		bucket, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
		require.NoError(t, err)
		require.Equal(t, term, bucket.Term)
		require.Equal(t, tc.voting, !bucket.Leader.IsEmpty(), "the bucket has a leader exactly when its replicas voted")
		require.True(t, bucket.Primary.IsEmpty())

		for _, replica := range w.replicas() {
			require.Equal(t, state, replica.State)
		}

		// The primary may be any replica LEARNING or VOTING in the mode SYNC (XS-75); the manager of the bucket is
		// the active key of its identity, which signs and pays or grants the message to a delegated key.
		r.key = w.identity.manager
		update := &xs3v1.MsgUpdateBucket{
			Signer: sdk.AccAddress(w.identity.manager.PubKey().Address()).String(), BucketId: w.bucket, Retention: bucket.Retention, MinCopies: bucket.MinCopies,
			AppendOnlyPrefixes: bucket.AppendOnlyPrefixes, Expiry: bucket.Expiry, NotificationPrefixes: bucket.NotificationPrefixes,
			Primary: leases[0],
		}
		r.msg = update

		if tc.granted {
			r.key, r.granter, r.msg = w.grantee(update)
		}

		check = func() {
			after, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
			require.NoError(t, err)
			require.Equal(t, leases[0], after.Primary)
			require.Equal(t, term, after.Term)

			for _, replica := range w.replicas() {
				require.Equal(t, state, replica.State)
			}
		}
	}

	if tc.delegated {
		r.key, r.granter, r.msg = delegation.key, delegation.granter, delegation.exec(r.msg)
	}

	// In steps 2 to 4 the money of the organization does not fall: a lease takes nothing from the hosting
	// account, the closing of a deployment returns its deposit there, and the reserve of a replica goes to xs3, a
	// funds holder. The delivery leaves the used total of the deepest budget where the priming left it.
	if tc.delegated && tc.step != stepCreateDeployments {
		used, inner := c.used(delegation.budget), check
		check = func() {
			inner()
			require.EqualValues(t, used, c.used(delegation.budget), "nothing is charged to the budget")
		}
	}

	// The keys that have signed before have their public key on the account and the sequence 1: the signer of the
	// step, which signed earlier steps of mb (in the rows of the acting key, its earlier MsgExec; in step 5 direct
	// it is the manager); the manager, whose key is on chain since it signed MsgAcceptKey; and the active key of
	// the organization, which signed the swap and in the rows of the acting key grants it and pays its fee.
	signedBefore(t, c, r.key, w.identity.manager, w.identity.org.key)

	return r, check
}

// signedBefore gives the keys the public key on their accounts and the sequence 1, as keys that have signed before.
func signedBefore(t *testing.T, c *spendChain, keys ...cryptotypes.PrivKey) {
	t.Helper()

	accounts := c.app.Keepers.Cosmos.Acct

	for _, key := range keys {
		account := accounts.GetAccount(c.ctx(), sdk.AccAddress(key.PubKey().Address()))
		require.NotNil(t, account)
		require.NoError(t, account.SetPubKey(key.PubKey()))
		require.NoError(t, account.SetSequence(1))
		accounts.SetAccount(c.ctx(), account)
	}
}

// newReplicaChurnRig builds the state before step 6 or 7 and its transaction: a bucket of the heaviest identity
// with a leader, the largest settings and its first replica as the primary, whose n active replicas are VOTING
// and that holds as many RETAINED replicas as fit beside them, all of which every message reads (loadView); for
// step 7 one place stays free for the replacement. The replicas are those of the teardown rows
// (teardownWorld.replicas).
func newReplicaChurnRig(t *testing.T, tc replicaGasCase) (r *bucketRig, check func()) {
	t.Helper()

	replace := tc.step == stepReplaceReplica

	// The providers of the n active replicas, of the chain of RETAINED ones and, for step 7, of the replacement.
	providers, spare := tc.n+1, 0
	if replace {
		providers, spare = tc.n+2, 1
	}

	w := &teardownWorld{replicaWorld: newReplicaWorld(t, tc.size, providers), spare: spare}
	c := w.c
	r = &bucketRig{c: c, key: w.identity.org.key}

	require.NoError(t, fund(c.ctx(), c.app, w.identity.org.hosted, sdk.NewCoins(sdk.NewInt64Coin(xs3v1.ReplicaDenom, teardownFunds))))

	var delegation hostingDelegation

	if tc.delegated {
		delegation = c.delegateHosting(w.identity)
	}

	active, retained := w.replicas(tc.n, true)
	require.Len(t, active, tc.n)

	manager := w.identity.managerAddr().String()
	retention, appendOnly, expiry, notification := heaviestSettings('x')
	c.mustHandle(&xs3v1.MsgUpdateBucket{
		Signer: manager, BucketId: w.bucket, Retention: retention, MinCopies: 1,
		AppendOnlyPrefixes: appendOnly, Expiry: expiry, NotificationPrefixes: notification, Primary: active[0].lease,
	})
	require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

	bucket, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
	require.NoError(t, err)
	require.EqualValues(t, 1, bucket.Term)
	require.Equal(t, active[0].lease, bucket.Leader, "the first replica leads")
	require.Equal(t, active[0].lease, bucket.Primary)

	before := w.replicaWorld.replicas()
	require.Len(t, before, len(active)+len(retained))

	for _, replica := range before {
		want := xs3v1.ReplicaState_REPLICA_STATE_RETAINED
		if slices.ContainsFunc(active, func(l teardownLease) bool { return l.lease == replica.Lease }) {
			want = xs3v1.ReplicaState_REPLICA_STATE_VOTING
		}

		require.Equal(t, want, replica.State)
	}

	if replace {
		require.Len(t, before, xs3v1.MaxReplicas-1, "one place is free")

		// The replacement is a new lease of its own provider that replaces the last active replica.
		l := w.newLease(tc.n + 1)
		replaced := active[tc.n-1].lease
		msg := w.replicaWorld.declare(l.lease)
		msg.Replaces = replaced
		r.msg = w.exec(msg)
		check = func() {
			after := w.replicaWorld.replicas()
			require.Len(t, after, xs3v1.MaxReplicas)

			i := slices.IndexFunc(after, func(replica xs3v1.Replica) bool { return replica.Lease == l.lease })
			require.GreaterOrEqual(t, i, 0)
			require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_LEARNING, after[i].State)
			require.Equal(t, replaced, after[i].Replaces)
			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))
		}
	} else {
		require.Len(t, before, xs3v1.MaxReplicas)

		// The manager suspends the leader, the replica that every other replica waits for.
		target := active[0]
		suspend := &xs3v1.MsgSuspendReplica{Signer: manager, BucketId: w.bucket, Lease: target.lease}
		r.key, r.msg = w.identity.manager, suspend

		if tc.granted && tc.step == stepSuspendReplica {
			r.key, r.granter, r.msg = w.grantee(suspend)
		}

		if tc.step == stepProviderSuspend {
			// The provider of a VOTING replica other than the leader signs, as in XS-23 and XS-24; its own
			// replica is the last active one. The state has no replica of the leader's provider but the leader.
			signer := active[1]
			if tc.own {
				target, signer = active[tc.n-1], active[tc.n-1]
			}

			key := newKey(fmt.Sprintf("replica-provider-%d", signer.provider))
			provider := sdk.AccAddress(key.PubKey().Address())
			require.Equal(t, signer.lease.Provider, provider.String())

			suspend = &xs3v1.MsgSuspendReplica{Signer: provider.String(), BucketId: w.bucket, Lease: target.lease}
			r.key, r.msg = key, suspend

			if tc.granted {
				r.key, r.granter, r.msg = w.serverExec(provider, suspend)
			}
		}

		check = func() {
			after := w.replicaWorld.replicas()
			require.Len(t, after, xs3v1.MaxReplicas)

			i := slices.IndexFunc(after, func(replica xs3v1.Replica) bool { return replica.Lease == target.lease })
			require.GreaterOrEqual(t, i, 0)
			require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_LEARNING, after[i].State)
			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))

			after2, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
			require.NoError(t, err)
			require.Equal(t, tc.n == 1 && tc.step == stepSuspendReplica, after2.ReadOnlySince != nil, "the last leading replica going makes the bucket read-only")
		}
	}

	if tc.delegated {
		r.key, r.granter, r.msg = delegation.key, delegation.granter, delegation.exec(r.msg)
	}

	signedBefore(t, c, r.key, w.identity.manager, w.identity.org.key)

	return r, check
}

// serverExec is MsgExec of the server key of the provider with msg (05-usluga): the provider grants its server key
// authz on the three messages of its replicas, a GenericAuthorization each, and in the same transaction a feegrant,
// which pays the fee of MsgExec: an AllowedMsgAllowance for MsgExec only that wraps a PeriodicAllowance of 24 hours
// with an empty basic spend limit and the expiry of the grants. The spec sets period_spend_limit to 100 x L x
// 0.01 uact, with L the highest limit of the three messages inside MsgExec (about 3,100,000 here), so the limit
// is L uact; a fee of gasFee never reaches it. It returns the key, the granter of the fee and MsgExec.
func (w *replicaWorld) serverExec(provider sdk.AccAddress, msg sdk.Msg) (cryptotypes.PrivKey, sdk.AccAddress, sdk.Msg) {
	w.t.Helper()

	c := w.c
	key := newKey("server-key")
	addr := sdk.AccAddress(key.PubKey().Address())
	require.NoError(w.t, fund(c.ctx(), c.app, addr, uact(1)))

	expiry := c.ctx().BlockTime().Add(30 * 24 * time.Hour)

	for _, granted := range []sdk.Msg{&xs3v1.MsgConfirmReplica{}, &xs3v1.MsgSuspendReplica{}, &xs3v1.MsgRemoveReplica{}} {
		require.NoError(w.t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), addr, provider, authz.NewGenericAuthorization(sdk.MsgTypeURL(granted)), &expiry))
	}

	periodic := &feegrant.PeriodicAllowance{
		Basic:            feegrant.BasicAllowance{Expiration: &expiry},
		Period:           24 * time.Hour,
		PeriodSpendLimit: uact(3_100_000),
		PeriodCanSpend:   uact(3_100_000),
		PeriodReset:      c.ctx().BlockTime().Add(24 * time.Hour),
	}
	allowance, err := feegrant.NewAllowedMsgAllowance(periodic, []string{sdk.MsgTypeURL(&authz.MsgExec{})})
	require.NoError(w.t, err)
	require.NoError(w.t, c.app.Keepers.Cosmos.FeeGrant.GrantAllowance(c.ctx(), provider, addr, allowance))

	exec := authz.NewMsgExec(addr, []sdk.Msg{msg})

	return key, provider, &exec
}

// delegationOf is the delegation of the provider p to the server key server (XS-62).
// restoreMessage is MsgConfirmReplica of the replica l under the certificate of the manager of the read-only
// bucket, with the signed state of every replica of the bucket (XS-11, R11), all of the same index, root and
// triple as the certificate, each of them the largest uint64 (10 bytes as a varint), read at the end of the window of freshness.
func (w *teardownWorld) restoreMessage(l teardownLease, readOnlySince time.Time) *xs3v1.MsgConfirmReplica {
	w.t.Helper()

	c := w.c
	bucket, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
	require.NoError(w.t, err)

	const longest = uint64(math.MaxUint64)

	root, incarnation := bytes.Repeat([]byte{0xAB}, xs3v1.MerkleRootLength), bytes.Repeat([]byte{0xCD}, xs3v1.IncarnationLength)
	certificate := xs3v1.ReplicaCertificate{
		ChainId: c.ctx().ChainID(), BucketId: w.bucket, Lease: l.lease, Term: bucket.Term, LogIndex: longest,
		MerkleRoot: root, ExpiresAtHeight: c.ctx().BlockHeight() + xs3v1.MaxCertificateBlocks, Incarnation: incarnation,
	}

	input, err := xs3v1.ReplicaCertificateSigningInput(&certificate)
	require.NoError(w.t, err)

	manager := w.identity.manager
	signature, err := manager.Sign(xs3v1.ADR036SignBytes(w.identity.managerAddr().String(), input))
	require.NoError(w.t, err)

	delegations := map[string]xs3v1.ProviderDelegation{}
	servers := map[string]cryptotypes.PrivKey{}

	for p := range w.providers {
		server := newKey(fmt.Sprintf("replica-server-%d", p))
		servers[w.providers[p].String()], delegations[w.providers[p].String()] = server, w.delegationOf(p, server)
	}

	statuses := make([]xs3v1.SignedReplicaStatus, 0, xs3v1.MaxStatuses)

	for _, replica := range w.replicaWorld.replicas() {
		status := xs3v1.ReplicaStatus{
			ChainId: c.ctx().ChainID(), BucketId: w.bucket, Lease: replica.Lease, Incarnation: incarnation, LogIndex: longest,
			MerkleRoot: root, LastEntryTerm: longest, LastEntryStart: longest, ChainTime: readOnlySince.Add(xs3v1.RestoreFreshnessWindow),
		}

		statusInput, err := xs3v1.ReplicaStatusSigningInput(&status)
		require.NoError(w.t, err)

		server := servers[replica.Lease.Provider]
		statusSignature, err := server.Sign(xs3v1.ADR036SignBytes(sdk.AccAddress(server.PubKey().Address()).String(), statusInput))
		require.NoError(w.t, err)

		statuses = append(statuses, xs3v1.SignedReplicaStatus{Status: status, Signature: statusSignature, Delegation: delegations[replica.Lease.Provider]})
	}

	require.Len(w.t, statuses, xs3v1.MaxStatuses)

	return &xs3v1.MsgConfirmReplica{
		Signer: l.lease.Provider, BucketId: w.bucket, Lease: l.lease, Certificate: certificate, Signature: signature,
		SignedBy: &xs3v1.MsgConfirmReplica_ManagerPubKey{ManagerPubKey: manager.PubKey().Bytes()}, Statuses: statuses,
	}
}

// newReplicaServerRig builds the state before step 6c or 6r and its transaction: a bucket of the heaviest identity
// with the largest settings and its first replica as the primary, in the state of the row (see replicaGasCase).
// For 6c one place of MaxReplicas stays free for the replacement, which is declared in a lease of its own provider
// and replaces the last active replica; with restore the manager suspends all the n active replicas a minute before
// the block, which makes the bucket read-only with the window of freshness over at the block, and raises
// min_copies to 2. The replicas are those of the teardown rows (teardownWorld.replicas).
func newReplicaServerRig(t *testing.T, tc replicaGasCase) (r *bucketRig, check func()) {
	t.Helper()

	confirm := tc.step == stepProviderConfirm

	providers, spare := tc.n+1, 0
	if confirm {
		providers, spare = tc.n+2, 1
	}

	if tc.leaderless {
		providers = tc.n
	}

	w := &teardownWorld{replicaWorld: newReplicaWorld(t, tc.size, providers), spare: spare}
	c := w.c
	r = &bucketRig{c: c}

	require.NoError(t, fund(c.ctx(), c.app, w.identity.org.hosted, sdk.NewCoins(sdk.NewInt64Coin(xs3v1.ReplicaDenom, teardownFunds))))

	active, retained := w.replicas(tc.n, !tc.leaderless)
	require.Len(t, active, tc.n)

	manager := w.identity.managerAddr().String()
	minCopies := uint32(1)

	if tc.restore {
		minCopies = 2
	}

	retention, appendOnly, expiry, notification := heaviestSettings('x')
	c.mustHandle(&xs3v1.MsgUpdateBucket{
		Signer: manager, BucketId: w.bucket, Retention: retention, MinCopies: minCopies,
		AppendOnlyPrefixes: appendOnly, Expiry: expiry, NotificationPrefixes: notification, Primary: active[0].lease,
	})
	require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

	bucket, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
	require.NoError(t, err)
	require.Equal(t, active[0].lease, bucket.Primary)

	provider := func(p int) (cryptotypes.PrivKey, sdk.AccAddress) {
		key := newKey(fmt.Sprintf("replica-provider-%d", p))

		return key, sdk.AccAddress(key.PubKey().Address())
	}

	if tc.leaderless {
		require.Zero(t, bucket.Term)
		require.Len(t, w.replicaWorld.replicas(), tc.n)
	} else {
		require.EqualValues(t, 1, bucket.Term)
		require.Equal(t, active[0].lease, bucket.Leader, "the first replica leads")
		require.Len(t, w.replicaWorld.replicas(), len(active)+len(retained))
	}

	if !confirm {
		// With n=1 the provider of the first replica, the leader and the primary, removes it: the last leading
		// replica, so the bucket goes read-only. With more replicas the provider of the last active one, which is
		// not the primary, removes it: the primary stays, so the bucket record that is saved is longer.
		target := active[tc.n-1]
		key, addr := provider(target.provider)
		require.Equal(t, target.lease.Provider, addr.String())

		remove := &xs3v1.MsgRemoveReplica{Signer: addr.String(), BucketId: w.bucket, Lease: target.lease}
		r.key, r.msg = key, remove

		if tc.granted {
			r.key, r.granter, r.msg = w.serverExec(addr, remove)
		}

		var reserve sdk.Coin

		for _, replica := range w.replicaWorld.replicas() {
			if replica.Lease == target.lease {
				reserve = replica.Reserve
			}
		}

		check = func() {
			after := w.replicaWorld.replicas()
			after2, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
			require.NoError(t, err)

			if tc.n == 1 {
				require.True(t, after2.Primary.IsEmpty(), "the primary is cleared")
			} else {
				require.Equal(t, active[0].lease, after2.Primary, "the primary stays")
			}

			require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))

			if tc.leaderless {
				require.True(t, reserve.IsPositive(), "the replica held a reserve")
				require.Len(t, after, tc.n-1, "the replica of a bucket without a leader disappears")
				require.Nil(t, after2.ReadOnlySince)

				return
			}

			require.Len(t, after, xs3v1.MaxReplicas)

			i := slices.IndexFunc(after, func(replica xs3v1.Replica) bool { return replica.Lease == target.lease })
			require.GreaterOrEqual(t, i, 0)
			require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_RETAINED, after[i].State)
			require.Equal(t, tc.n == 1, after2.ReadOnlySince != nil, "the last leading replica going makes the bucket read-only")
		}

		signedBefore(t, c, r.key, w.identity.manager, w.identity.org.key)

		return r, check
	}

	// The replacement is a new lease of its own provider that replaces the last active replica.
	l := w.newLease(tc.n + 1)
	replaced := active[tc.n-1].lease
	w.declare(l, replaced)

	readOnlySince := time.Time{}

	if tc.restore {
		at := c.ctx().BlockTime().Add(-time.Minute)
		handler := c.app.MsgServiceRouter().Handler(&xs3v1.MsgSuspendReplica{})

		for _, a := range active {
			_, err := handler(c.ctx().WithBlockTime(at), &xs3v1.MsgSuspendReplica{Signer: manager, BucketId: w.bucket, Lease: a.lease})
			require.NoError(t, err)
		}

		readOnlySince = at
	}

	require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

	bucket, err = c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
	require.NoError(t, err)
	require.EqualValues(t, 1, bucket.Term)
	require.Len(t, w.replicaWorld.replicas(), xs3v1.MaxReplicas)

	var msg *xs3v1.MsgConfirmReplica

	if tc.restore {
		require.NotNil(t, bucket.ReadOnlySince)
		require.True(t, readOnlySince.Equal(*bucket.ReadOnlySince))
		require.EqualValues(t, 2, bucket.MinCopies)

		msg = w.restoreMessage(l, readOnlySince)
	} else {
		require.Nil(t, bucket.ReadOnlySince)

		certificate := xs3v1.ReplicaCertificate{
			ChainId: c.ctx().ChainID(), BucketId: w.bucket, Lease: l.lease, Term: bucket.Term, LogIndex: 1,
			MerkleRoot: make([]byte, xs3v1.MerkleRootLength), ExpiresAtHeight: c.ctx().BlockHeight() + xs3v1.MaxCertificateBlocks,
			Incarnation: make([]byte, xs3v1.IncarnationLength),
		}

		input, err := xs3v1.ReplicaCertificateSigningInput(&certificate)
		require.NoError(t, err)

		signature, err := w.server.Sign(xs3v1.ADR036SignBytes(sdk.AccAddress(w.server.PubKey().Address()).String(), input))
		require.NoError(t, err)

		msg = &xs3v1.MsgConfirmReplica{
			Signer: l.lease.Provider, BucketId: w.bucket, Lease: l.lease, Certificate: certificate, Signature: signature,
			SignedBy: &xs3v1.MsgConfirmReplica_Server{Server: &w.delegation},
		}
	}

	key, addr := provider(tc.n + 1)
	require.Equal(t, l.lease.Provider, addr.String())

	r.key, r.msg = key, msg

	if tc.granted {
		r.key, r.granter, r.msg = w.serverExec(addr, msg)
	}

	check = func() {
		after := w.replicaWorld.replicas()
		require.Len(t, after, xs3v1.MaxReplicas)

		i := slices.IndexFunc(after, func(replica xs3v1.Replica) bool { return replica.Lease == l.lease })
		require.GreaterOrEqual(t, i, 0)
		require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_VOTING, after[i].State)
		require.True(t, after[i].Replaces.IsEmpty())

		j := slices.IndexFunc(after, func(replica xs3v1.Replica) bool { return replica.Lease == replaced })
		require.GreaterOrEqual(t, j, 0)
		require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_RETAINED, after[j].State)
		require.Equal(t, l.lease, after[j].ReplacedBy)
		require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx()))

		after2, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
		require.NoError(t, err)
		require.Nil(t, after2.ReadOnlySince, "the confirmed replica leads")
		require.Equal(t, tc.restore, after2.Leader.IsEmpty(), "the certificate of the manager clears the leader")
	}

	signedBefore(t, c, r.key, w.identity.manager, w.identity.org.key)

	return r, check
}

func TestXs3ReplicaStepsGas_Table(t *testing.T) {
	var table strings.Builder

	// The most bids that one order takes: found with real bids, and the next one is refused.
	bids, refusal := maxBids(t)
	t.Logf("an order takes %d bids (so %d losing bids beside the winner's); the next is refused: %v", bids, bids-1, refusal)

	// The cap of the gas of a block in the test app. A network takes its cap from its genesis (CometBFT's default
	// max_gas is -1, no cap), so this says only that the rows fit in the test app's blocks.
	probe := newSpendChain(t)
	params := probe.app.GetConsensusParams(probe.ctx())

	if params.Block == nil {
		t.Log("the test app sets no block params, so its blocks have no gas cap")
	} else {
		t.Logf("the test app's block params: max_gas %d, max_bytes %d", params.Block.MaxGas, params.Block.MaxBytes)
	}

	width := 0
	for _, tc := range replicaGasCases() {
		width = max(width, len(tc.row()))
	}

	fmt.Fprintf(&table, "\n%-*s %9s %9s %9s %9s\n", width, "case", "simulated", "delivered", "message", "limit")

	type result struct{ simulated, delivered uint64 }

	cases := replicaGasCases()
	results := map[string]result{}

	for _, tc := range cases {
		r, check := newReplicaStepRig(t, tc, bids)
		msg := r.messageGas(t)
		simulated, delivered := r.simulatedAndDelivered(t)

		check()

		results[tc.row()] = result{simulated, delivered}
		fmt.Fprintf(&table, "%-*s %9d %9d %9d %9d\n", width, tc.row(), simulated, delivered, msg, gasLimitOf(max(simulated, delivered)))
	}

	t.Log(table.String())

	for _, tc := range cases {
		m := results[tc.row()]
		limit, ok := replicaGasLimits[tc.row()]
		require.True(t, ok, "row %q has no limit; the heaviest measured would give %d", tc.row(), gasLimitOf(max(m.simulated, m.delivered)))
		require.Less(t, max(m.simulated, m.delivered), limit, "row %q: the gas reached its limit", tc.row())
	}
}
