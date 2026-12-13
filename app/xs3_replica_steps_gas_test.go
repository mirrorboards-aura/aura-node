package app_test

import (
	"fmt"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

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
// not bid, the
// declaration of the replicas and the setting of the primary. They run after earlier transactions of the same
// command, so x cannot simulate them at plan time and assumes a gas per step; the test gives that assumption its
// measurements. As in the test of the bucket (bucket_create_gas_test.go) each row runs on a fresh app, in the
// state that the earlier steps left, which is made with the handlers of the messages: the transaction is
// simulated as x simulates and delivered signed in the block after an empty one. Every inner message is in one
// MsgHostingExec of
// acme-corp signed by its active key, which pays the fee; only the setting of the primary is a plain
// transaction of the manager of the bucket. A row fails when its gas reaches its limit, the heaviest measured
// gas times 1.5 rounded up to full 10 000 (gasLimitOf).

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
		stepSetPrimary:        "5 MsgUpdateBucket primary, VOTING replicas on the bucket",
	}

	row := fmt.Sprintf("%s, n=%d", names[tc.step], tc.n)

	switch tc.step {
	case stepCreateDeployments:
		row += ", " + sizeLabel(tc.size)
	case stepCreateLeases:
		row += ", " + sizeLabel(tc.size) + ", losing bids " + map[replicaBids]string{bidsNone: "0", bidsOne: "1", bidsMax: "max"}[tc.others]
	case stepCloseDeployment:
		row += ", " + sizeLabel(tc.size) + ", open bids " + map[replicaBids]string{bidsNone: "0", bidsOne: "1", bidsMax: "max"}[tc.others]
	case stepDeclareReplicas, stepSetPrimary:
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
	cases := make([]replicaGasCase, 0, 24)

	for _, size := range sizes {
		for _, n := range []int{1, 2, 8} {
			cases = append(cases, replicaGasCase{step: stepCreateDeployments, n: n, size: size})
		}
	}

	for _, size := range sizes {
		for _, others := range []replicaBids{bidsNone, bidsOne, bidsMax} {
			cases = append(cases, replicaGasCase{step: stepCreateLeases, n: 1, size: size, others: others})
		}
	}

	for _, size := range sizes {
		for _, others := range []replicaBids{bidsNone, bidsOne, bidsMax} {
			cases = append(cases, replicaGasCase{step: stepCloseDeployment, n: 1, size: size, others: others})
		}
	}

	for _, n := range []int{1, 2, 8} {
		cases = append(cases, replicaGasCase{step: stepDeclareReplicas, n: n, size: typical})
	}

	for _, n := range []int{1, 2, 8} {
		cases = append(cases, replicaGasCase{step: stepSetPrimary, n: n, size: typical})
	}

	return cases
}

// replicaGasLimits are the limits of the rows, from the heaviest measured gas of each (gasLimitOf). A row without
// a limit fails the test, so a new row needs its limit.
var replicaGasLimits = map[string]uint64{
	"1 MsgCreateDeployment, n=1, 10 GiB":                            260_000,
	"1 MsgCreateDeployment, n=2, 10 GiB":                            430_000,
	"1 MsgCreateDeployment, n=8, 10 GiB":                            1_400_000,
	"1 MsgCreateDeployment, n=1, 32 TiB":                            270_000,
	"1 MsgCreateDeployment, n=2, 32 TiB":                            430_000,
	"1 MsgCreateDeployment, n=8, 32 TiB":                            1_400_000,
	"2 MsgCreateLease, n=1, 10 GiB, losing bids 0":                  320_000,
	"2 MsgCreateLease, n=1, 10 GiB, losing bids 1":                  430_000,
	"2 MsgCreateLease, n=1, 10 GiB, losing bids max":                2_360_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids 0":                  330_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids 1":                  430_000,
	"2 MsgCreateLease, n=1, 32 TiB, losing bids max":                2_360_000,
	"3 MsgCloseDeployment, n=1, 10 GiB, open bids 0":                250_000,
	"3 MsgCloseDeployment, n=1, 10 GiB, open bids 1":                360_000,
	"3 MsgCloseDeployment, n=1, 10 GiB, open bids max":              2_430_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids 0":                250_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids 1":                360_000,
	"3 MsgCloseDeployment, n=1, 32 TiB, open bids max":              2_430_000,
	"4 MsgDeclareReplica, n=1":                                      180_000,
	"4 MsgDeclareReplica, n=2":                                      280_000,
	"4 MsgDeclareReplica, n=8":                                      870_000,
	"5 MsgUpdateBucket primary, VOTING replicas on the bucket, n=1": 120_000,
	"5 MsgUpdateBucket primary, VOTING replicas on the bucket, n=2": 120_000,
	"5 MsgUpdateBucket primary, VOTING replicas on the bucket, n=8": 120_000,
}

// replicaWorld is the state around a row: the app with acme-corp, its bucket and the n providers.
type replicaWorld struct {
	t         *testing.T
	c         *spendChain
	size      uint64
	bucket    uint64
	providers []sdk.AccAddress
	dseq      uint64
}

func newReplicaWorld(t *testing.T, size uint64, providers int) *replicaWorld {
	t.Helper()

	c := newSpendChain(t)
	ctx := c.ctx()
	acme := c.acme

	params, err := c.app.Keepers.Aura.Xs3.Params(ctx)
	require.NoError(t, err)
	require.Equal(t, sdkutil.DenomUakt, params.BucketDeposit.Denom, "the default params take the deposit in AKT")

	// The hosting account holds AKT for the deposit of the bucket and plenty of ACT for the deposits of the
	// deployments and the reserves of the replicas; the signer pays its fee (x pays it in AKT; the gas is the same).
	require.NoError(t, fund(ctx, c.app, acme.hosted, sdk.NewCoins(
		sdk.NewCoin(sdkutil.DenomUakt, params.BucketDeposit.Amount.AddRaw(4_000_000)), sdk.NewInt64Coin(sdkutil.DenomUact, 200_000_000))))
	require.NoError(t, fund(ctx, c.app, acme.addr, uact(1_000)))

	w := &replicaWorld{t: t, c: c, size: size, dseq: 100}

	// The bucket of the typical row of the bucket test.
	create := &xs3v1.MsgCreateBucket{
		Signer: acme.hosted.String(), IdentityId: acme.id, Name: bucketGasName, Custody: identityv1.Custody_CUSTODY_PLATFORM,
		XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: true}, MinCopies: 1,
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

// nextID returns the id of a new deployment of the hosting account.
func (w *replicaWorld) nextID() dv1.DeploymentID {
	w.dseq++

	return dv1.DeploymentID{Owner: w.c.acme.hosted.String(), DSeq: w.dseq}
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
			Price: sdk.NewDecCoin(xs3v1.ReplicaDenom, sdkmath.NewInt(replicaGasPrice)),
		}},
	}

	msg := dvbeta.NewMsgCreateDeployment(id, []dvbeta.GroupSpec{spec}, xs3v1.ReplicaDeploymentHash(w.bucket),
		deposit.Deposit{Amount: minDeposit, Sources: deposit.Sources{deposit.SourceBalance}})

	// XS-12: the deployment of a replica asks for the reclamation window of at least 7 days.
	msg.Reclamation = &dv1.DeploymentReclamation{MinWindow: xs3v1.MinReclamationWindow}

	return msg
}

// replicaGasPrice is the price of a lease of a replica, in uact per block.
const replicaGasPrice = 10

func (w *replicaWorld) exec(msgs ...sdk.Msg) *identityv1.MsgHostingExec {
	return hostingExec(w.t, w.c.acme, msgs...)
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

// bid is MsgCreateBid of the provider i on the deployment id, with the deposit of the params of x/market and
// the reclamation window of XS-9.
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
		deposit.Deposit{Amount: sdk.NewCoin(xs3v1.ReplicaDenom, min), Sources: deposit.Sources{deposit.SourceBalance}}, nil)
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
	return &xs3v1.MsgDeclareReplica{Signer: w.c.acme.hosted.String(), BucketId: w.bucket, Lease: lease, Mode: xs3v1.ReplicaMode_REPLICA_MODE_SYNC}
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

// newReplicaStepRig builds the state before the step of the row and the transaction of the step. The checks
// of the state after the delivery are run by check. bids is the number of bids that one order takes.
func newReplicaStepRig(t *testing.T, tc replicaGasCase, bids int) (r *bucketRig, check func()) {
	t.Helper()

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
	r = &bucketRig{c: c, key: c.acme.key}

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

		// In the flow of x the providers have voted by now: each confirms its replica at the term 0 (no
		// certificate), the end blocker of xs3 elects the leader at the term 1, and the bucket is off the leader
		// queue.
		for _, lease := range leases {
			provider, err := sdk.AccAddressFromBech32(lease.Provider)
			require.NoError(t, err)
			c.mustHandle(&xs3v1.MsgConfirmReplica{Signer: provider.String(), BucketId: w.bucket, Lease: lease})
		}

		require.NoError(t, c.app.Keepers.Aura.Xs3.EndBlock(c.ctx()))

		bucket, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
		require.NoError(t, err)
		require.EqualValues(t, 1, bucket.Term)
		require.False(t, bucket.Leader.IsEmpty())
		require.True(t, bucket.Primary.IsEmpty())

		for _, replica := range w.replicas() {
			require.Equal(t, xs3v1.ReplicaState_REPLICA_STATE_VOTING, replica.State)
		}

		// The primary may be any replica VOTING in the mode SYNC (XS-75); the manager of the bucket is the active
		// key of its identity, here the identity of the organization.
		r.msg = &xs3v1.MsgUpdateBucket{
			Signer: c.acme.addr.String(), BucketId: w.bucket, Retention: bucket.Retention, MinCopies: bucket.MinCopies,
			AppendOnlyPrefixes: bucket.AppendOnlyPrefixes, Expiry: bucket.Expiry, NotificationPrefixes: bucket.NotificationPrefixes,
			Primary: leases[0],
		}
		check = func() {
			after, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx(), w.bucket)
			require.NoError(t, err)
			require.Equal(t, leases[0], after.Primary)
			require.EqualValues(t, 1, after.Term)
		}
	}

	// The signer signed the earlier steps: its public key is on its account, and its sequence is 1.
	accounts := c.app.Keepers.Cosmos.Acct
	account := accounts.GetAccount(c.ctx(), sdk.AccAddress(r.key.PubKey().Address()))
	require.NotNil(t, account)
	require.NoError(t, account.SetPubKey(r.key.PubKey()))
	require.NoError(t, account.SetSequence(1))
	accounts.SetAccount(c.ctx(), account)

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

	const width = 90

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
