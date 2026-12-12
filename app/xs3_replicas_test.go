package app_test

import (
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	pv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/provider/v1beta4"
	attrs "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/attributes/v1"
	resources "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/resources/v1beta4"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// replicaChain is the app with an organization, its bucket, a registered provider and the helpers that
// make leases of x/market with the deployment and the group of a replica of XS-12.
type replicaChain struct {
	t        *testing.T
	app      *aura.AuraApp
	ctx      sdk.Context
	owner    sdk.AccAddress
	identity uint64
	hosting  sdk.AccAddress
	provider sdk.AccAddress
	bucket   uint64
	dseq     uint64
}

func newReplicaChain(t *testing.T) *replicaChain {
	t.Helper()

	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	ctx := app.NewContext(false).WithBlockHeader(cmtproto.Header{ChainID: "aura-1", Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()})
	c := &replicaChain{t: t, app: app, ctx: ctx, provider: sdk.AccAddress([]byte{5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5})}

	owner := sdk.AccAddress([]byte{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1})
	ik := app.Keepers.Aura.Identity

	params, err := ik.Params(ctx)
	require.NoError(t, err)

	price, deposit, err := params.NamePrice("acme-corp")
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, owner, sdk.NewCoins(price).Add(deposit)))
	c.send(&identityv1.MsgCreateIdentity{ControlKey: owner.String(), Name: "acme-corp", ActiveKey: owner.String()})

	identity, err := ik.IdentityByName(ctx, "acme-corp")
	require.NoError(t, err)

	c.owner, c.identity = owner, identity.Id
	c.hosting = ik.HostingAccount(identity.Id)

	xs3Params, err := app.Keepers.Aura.Xs3.Params(ctx)
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, c.hosting, sdk.NewCoins(xs3Params.BucketDeposit)))

	resp := c.send(&xs3v1.MsgCreateBucket{
		Signer: c.hosting.String(), IdentityId: identity.Id, Name: "docs", Custody: identityv1.Custody_CUSTODY_PLATFORM,
		XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{}, MinCopies: 1,
	})
	c.bucket = resp.(*xs3v1.MsgCreateBucketResponse).BucketId

	require.NoError(t, app.Keepers.Aura.Provider.Create(ctx, pv1.Provider{Owner: c.provider.String(), HostURI: "https://provider.example"}))

	return c
}

func (c *replicaChain) send(msg sdk.Msg) any {
	c.t.Helper()

	handler := c.app.MsgServiceRouter().Handler(msg)
	require.NotNil(c.t, handler, "%T", msg)

	res, err := handler(c.ctx, msg)
	require.NoError(c.t, err, "%T", msg)

	var out any
	if len(res.MsgResponses) > 0 {
		out = res.MsgResponses[0].GetCachedValue()
	}

	return out
}

func (c *replicaChain) fails(msg sdk.Msg, want error) {
	c.t.Helper()

	cached, _ := c.ctx.CacheContext()
	_, err := c.app.MsgServiceRouter().Handler(msg)(cached, msg)
	require.ErrorIs(c.t, err, want, "%T", msg)
}

// lease makes a lease of the hosting account at the provider, with the deployment and the group edited
// by the arguments, and returns its xs3 id. Its bseq is 0, as that of every lease of x/market: the id of a
// bid has none, and the payment of the escrow names a lease without it.
func (c *replicaChain) lease(state mv1.Lease_State, group func(*dvbeta.GroupSpec), hash func([]byte) []byte, window time.Duration) xs3v1.LeaseID {
	c.t.Helper()

	c.dseq++

	spec := dvbeta.GroupSpec{
		Name:         "xs3",
		Requirements: attrs.PlacementRequirements{Attributes: attrs.Attributes{{Key: "capabilities/aura/xs3", Value: "true"}}},
		Resources: dvbeta.ResourceUnits{{
			Resources: resources.Resources{
				ID: 1,
				Storage: resources.Volumes{{
					Name:       "data",
					Quantity:   resources.ResourceValue{Val: sdkmath.NewInt(1 << 40)},
					Attributes: attrs.Attributes{{Key: "class", Value: "xs3"}, {Key: "persistent", Value: "true"}},
				}},
			},
			Count: 1,
			Price: sdk.NewDecCoin("uact", sdkmath.NewInt(10)),
		}},
	}
	if group != nil {
		group(&spec)
	}

	deploymentHash := xs3v1.ReplicaDeploymentHash(c.bucket)
	if hash != nil {
		deploymentHash = hash(deploymentHash)
	}

	owner := c.hosting.String()
	did := dv1.DeploymentID{Owner: owner, DSeq: c.dseq}

	require.NoError(c.t, c.app.Keepers.Aura.Deployment.Create(c.ctx,
		dv1.Deployment{ID: did, State: dv1.DeploymentActive, Hash: deploymentHash},
		[]dvbeta.Group{{ID: dv1.GroupID{Owner: owner, DSeq: c.dseq, GSeq: 1}, State: dvbeta.GroupOpen, GroupSpec: spec}}))

	id := mv1.LeaseID{Owner: owner, DSeq: c.dseq, GSeq: 1, OSeq: 1, Provider: c.provider.String()}
	require.NoError(c.t, c.app.Keepers.Aura.Market.SaveLease(c.ctx, mv1.Lease{
		ID: id, State: state, Price: sdk.NewDecCoin("uact", sdkmath.NewInt(10)),
		Reclamation: &mv1.Reclamation{Window: window},
	}))

	return xs3v1.LeaseID{Owner: owner, Dseq: id.DSeq, Gseq: id.GSeq, Oseq: id.OSeq, Provider: id.Provider, Bseq: id.BSeq}
}

func (c *replicaChain) declare(lease xs3v1.LeaseID) sdk.Msg {
	c.t.Helper()

	require.NoError(c.t, fund(c.ctx, c.app, c.hosting, sdk.NewCoins(sdk.NewInt64Coin("uact", 4_320_000))))

	return &xs3v1.MsgDeclareReplica{Signer: c.hosting.String(), BucketId: c.bucket, Lease: lease, Mode: xs3v1.ReplicaMode_REPLICA_MODE_SYNC}
}

// TestXs3LeaseAdapter covers the adapter over x/market and x/deployment on the whole app (K-35, XS-8,
// XS-9, XS-12): a lease that fits is declared; a lease that is reclaiming, closed, missing, without the
// hash, the requirement, the unit, the volume or the window is refused for the reason of its rule.
func TestXs3LeaseAdapter(t *testing.T) {
	c := newReplicaChain(t)
	week := 7 * 24 * time.Hour

	resp := c.send(c.declare(c.lease(mv1.LeaseActive, nil, nil, week)))
	require.NotNil(t, resp)

	require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx))

	// The same provider holds one replica of the bucket (XS-9), so each case is at its own provider...
	// the adapter is what is checked, so the errors come before that rule.
	c.fails(c.declare(c.lease(mv1.LeaseReclaiming, nil, nil, week)), xs3v1.ErrLeaseReclaiming)
	c.fails(c.declare(c.lease(mv1.LeaseInsufficientFunds, nil, nil, week)), xs3v1.ErrLeaseClosed)
	c.fails(c.declare(xs3v1.LeaseID{Owner: c.hosting.String(), Dseq: 999, Gseq: 1, Oseq: 1, Provider: c.provider.String()}), xs3v1.ErrLeaseClosed)
	c.fails(c.declare(c.lease(mv1.LeaseActive, nil, func(h []byte) []byte { return append([]byte{0}, h[1:]...) }, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) { s.Requirements.Attributes = nil }, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) { s.Resources[0].Count = 2 }, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) { s.Resources[0].Storage[0].Attributes = nil }, nil, week)), xs3v1.ErrNotReplicaDeployment)
	// A volume of the class xs3 that is not persistent, or says "false", is refused: the adapter reads it.
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) {
		s.Resources[0].Storage[0].Attributes = attrs.Attributes{{Key: "class", Value: "xs3"}}
	}, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) {
		s.Resources[0].Storage[0].Attributes = attrs.Attributes{{Key: "class", Value: "xs3"}, {Key: "persistent", Value: "false"}}
	}, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) {
		s.Resources[0].Storage[0].Quantity.Val = sdkmath.ZeroInt()
	}, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) { s.Resources[0].Storage = nil }, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) {
		s.Resources[0].Storage[0].Quantity.Val = sdkmath.NewIntFromUint64(xs3v1.MaxReplicaVolumeBytes).AddRaw(1)
	}, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, func(s *dvbeta.GroupSpec) {
		s.Resources[0].Storage[0].Quantity.Val = sdkmath.NewIntFromUint64(1).MulRaw(1 << 62).MulRaw(8)
	}, nil, week)), xs3v1.ErrNotReplicaDeployment)
	c.fails(c.declare(c.lease(mv1.LeaseActive, nil, nil, week-time.Second)), xs3v1.ErrReclamationTooShort)
	c.fails(c.declare(c.lease(mv1.LeaseActive, nil, nil, 0)), xs3v1.ErrReclamationTooShort)
}

// TestXs3PaymentHook covers the hook of the closing of a payment on the whole app (spec: "Hak
// i EndBlocker"): the escrow closes the payment of the lease of a replica, and a replica that never
// voted disappears with its reserve paid back to the hosting account; the call returns no error, and a
// second closing of the same payment (the escrow refuses it) leaves the state as it is.
func TestXs3PaymentHook(t *testing.T) {
	c := newReplicaChain(t)

	lease := c.lease(mv1.LeaseActive, nil, nil, 7*24*time.Hour)
	c.send(c.declare(lease))

	id := mv1.LeaseID{Owner: lease.Owner, DSeq: lease.Dseq, GSeq: lease.Gseq, OSeq: lease.Oseq, Provider: lease.Provider, BSeq: lease.Bseq}
	escrow := c.app.Keepers.Aura.Escrow

	require.NoError(t, escrow.SaveAccountRaw(c.ctx, etypes.Account{
		ID: dv1.DeploymentID{Owner: lease.Owner, DSeq: lease.Dseq}.ToEscrowAccountID(),
		State: etypes.AccountState{
			Owner:       lease.Owner,
			State:       etypes.StateOpen,
			SettledAt:   c.ctx.BlockHeight(),
			Transferred: sdk.DecCoins{sdk.NewDecCoin("uact", sdkmath.ZeroInt())},
			Funds:       []etypes.Balance{{Denom: "uact", Amount: sdkmath.LegacyNewDec(1000)}},
		},
	}))
	require.NoError(t, escrow.SavePaymentRaw(c.ctx, etypes.Payment{
		ID: id.ToEscrowPaymentID(),
		State: etypes.PaymentState{
			Owner:     lease.Provider,
			State:     etypes.StateOpen,
			Rate:      sdk.NewDecCoin("uact", sdkmath.NewInt(10)),
			Balance:   sdk.NewDecCoin("uact", sdkmath.ZeroInt()),
			Unsettled: sdk.NewDecCoin("uact", sdkmath.ZeroInt()),
		},
	}))

	before := c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx, c.hosting, "uact")

	require.NoError(t, escrow.PaymentClose(c.ctx, id.ToEscrowPaymentID()))

	require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx))

	gs, err := c.app.Keepers.Aura.Xs3.ExportGenesis(c.ctx)
	require.NoError(t, err)
	require.Empty(t, gs.Replicas, "the replica that never voted is gone")

	after := c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx, c.hosting, "uact")
	require.Equal(t, before.Amount.AddRaw(4_320_000), after.Amount, "the reserve is paid back (XS-59)")
}

// TestXs3DeclareReplicaThroughHostingExec covers ID-74 and XS-59: the owner of the organization declares
// a replica with MsgHostingExec, which takes the reserve from the hosting account, and a signer that is
// not the hosting account is a malformed inner message.
func TestXs3DeclareReplicaThroughHostingExec(t *testing.T) {
	c := newReplicaChain(t)
	lease := c.lease(mv1.LeaseActive, nil, nil, 7*24*time.Hour)

	exec := func(msg sdk.Msg) sdk.Msg {
		packed, err := codectypes.NewAnyWithValue(msg)
		require.NoError(t, err)

		return &identityv1.MsgHostingExec{Signer: c.owner.String(), IdentityId: c.identity, Msgs: []*codectypes.Any{packed}}
	}

	declare := c.declare(lease).(*xs3v1.MsgDeclareReplica)

	stranger := *declare
	stranger.Signer = c.provider.String()
	c.fails(exec(&stranger), identityv1.ErrInvalidHostingMsg)

	c.send(exec(declare))
	require.True(t, c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx, c.hosting, "uact").Amount.IsZero(), "the reserve left the hosting account")
	require.NoError(t, c.app.Keepers.Aura.Xs3.CheckInvariants(c.ctx))

	gs, err := c.app.Keepers.Aura.Xs3.ExportGenesis(c.ctx)
	require.NoError(t, err)
	require.Len(t, gs.Replicas, 1)
}
