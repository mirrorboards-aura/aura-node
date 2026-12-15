package xs3replicas

import (
	"math/rand"
	"time"

	sdkmath "cosmossdk.io/math"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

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
)

const (
	// replicaPrice is the price of a lease of a replica, in uact per block.
	replicaPrice = 10
	// fundingHosting and fundingProvider are what an operation mints into the hosting account (the deposit
	// of the deployment and the reserve of at most 1 296 000 blocks of the price) and into the provider
	// (the deposit of the bid), in uact.
	fundingHosting  = 30_000_000
	fundingProvider = 2_000_000
)

// hostingExec sends msg as the hosting account of the organization of t, through MsgHostingExec (ID-74).
func (w *world) hostingExec(ctx sdk.Context, t target, msg sdk.Msg) error {
	packed, err := codectypes.NewAnyWithValue(msg)
	if err != nil {
		return err
	}

	return w.deliver(ctx, &identityv1.MsgHostingExec{Signer: t.host.Address.String(), IdentityId: t.org.Id, Msgs: []*codectypes.Any{packed}})
}

// mint puts amount of denom into the account.
func (w *world) mint(ctx sdk.Context, to sdk.AccAddress, denom string, amount int64) error {
	coins := sdk.NewCoins(sdk.NewInt64Coin(denom, amount))
	if err := w.k.Bank.MintCoins(ctx, "mint", coins); err != nil {
		return err
	}

	return w.k.Bank.SendCoinsFromModuleToAccount(ctx, "mint", to, coins)
}

// usableProvider reports whether the account can be the provider of a replica of the bucket: it is not
// registered yet or it is registered with the capabilities of XS-12, and it has no replica LEARNING or
// VOTING of the bucket, except the replaced one (XS-9).
func (w *world) usableProvider(ctx sdk.Context, t target, acc sdk.AccAddress, replaces xs3v1.LeaseID) bool {
	for _, replica := range t.active() {
		if replica.Lease.Provider == acc.String() && replica.Lease != replaces {
			return false
		}
	}

	existing, found := w.k.Provider.Get(ctx, acc)
	if !found {
		return true
	}

	have := map[string]string{}
	for _, a := range existing.Attributes {
		have[a.Key] = a.Value
	}

	return have["capabilities/aura/xs3"] == keyTrue && have["capabilities/storage/1/class"] == "xs3" && have["capabilities/storage/1/persistent"] == keyTrue
}

// declareReplica makes a lease that fits XS-8, XS-9 and XS-12 through the messages of the chain: the
// hosting account creates the deployment of the replicas of the bucket and its group, a provider bids
// and the hosting account accepts the bid; then it declares the lease as a replica, in one case in four
// replacing an active one.
func declareReplica(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	var candidates []target

	for _, t := range w.targets {
		if t.host != nil && len(t.active()) < xs3v1.MaxActiveReplicas && len(t.replicas) < xs3v1.MaxReplicas {
			candidates = append(candidates, t)
		}
	}

	t, ok := pick(r, candidates)
	if !ok {
		return nil, "no bucket with room for a replica that a simulation account hosts", nil
	}

	var replaces xs3v1.LeaseID

	if active := t.active(); len(active) > 0 && r.Intn(4) == 0 {
		replaces = active[r.Intn(len(active))].Lease
	}

	var providers []sdk.AccAddress

	for _, acc := range w.accs {
		if w.usableProvider(ctx, t, acc.Address, replaces) {
			providers = append(providers, acc.Address)
		}
	}

	provider, ok := pick(r, providers)
	if !ok {
		return nil, "no provider without a replica of the bucket", nil
	}

	hosting := w.k.Identities.HostingAccount(t.org.Id)

	if _, found := w.k.Provider.Get(ctx, provider); !found {
		err := w.deliver(ctx, &pv1.MsgCreateProvider{
			Owner:   provider.String(),
			HostURI: "https://provider.example:8443",
			Attributes: attrs.Attributes{
				{Key: "capabilities/aura/xs3", Value: keyTrue},
				{Key: "capabilities/storage/1/class", Value: "xs3"},
				{Key: "capabilities/storage/1/persistent", Value: keyTrue},
			},
		})
		if err != nil {
			return nil, "", err
		}
	}

	if err := w.mint(ctx, hosting, xs3v1.ReplicaDenom, fundingHosting); err != nil {
		return nil, "", err
	}

	dseq := uint64(ctx.BlockHeight())*1_000_000 + uint64(r.Intn(1_000_000)) //nolint:gosec
	for {
		if _, found := w.k.Deployment.GetDeployment(ctx, dv1.DeploymentID{Owner: hosting.String(), DSeq: dseq}); !found {
			break
		}

		dseq++
	}

	did := dv1.DeploymentID{Owner: hosting.String(), DSeq: dseq}

	deploymentParams, err := w.k.Deployment.GetParams(ctx)
	if err != nil {
		return nil, "", err
	}

	minDeposit, err := deploymentParams.MinDepositFor(xs3v1.ReplicaDenom)
	if err != nil {
		return nil, "", err
	}

	spec := dvbeta.GroupSpec{
		Name:         "xs3",
		Requirements: attrs.PlacementRequirements{Attributes: attrs.Attributes{{Key: "capabilities/aura/xs3", Value: keyTrue}}},
		Resources: dvbeta.ResourceUnits{{
			Resources: resources.Resources{
				ID:     1,
				CPU:    &resources.CPU{Units: resources.NewResourceValue(100)},
				Memory: &resources.Memory{Quantity: resources.NewResourceValue(1 << 20)},
				GPU:    &resources.GPU{Units: resources.NewResourceValue(0)},
				Storage: resources.Volumes{{
					Name:       "data",
					Quantity:   resources.ResourceValue{Val: sdkmath.NewInt(1 << 30)},
					Attributes: attrs.Attributes{{Key: "class", Value: "xs3"}, {Key: "persistent", Value: keyTrue}},
				}},
			},
			Count: 1,
			Price: sdk.NewDecCoin(xs3v1.ReplicaDenom, sdkmath.NewInt(replicaPrice)),
		}},
	}

	create := dvbeta.NewMsgCreateDeployment(did, []dvbeta.GroupSpec{spec}, xs3v1.ReplicaDeploymentHash(t.bucket.Id),
		deposit.Deposit{Amount: minDeposit, Sources: deposit.Sources{deposit.SourceBalance}})
	if err := w.hostingExec(ctx, t, create); err != nil {
		return nil, "", err
	}

	bidID := mv1.BidID{Owner: did.Owner, DSeq: dseq, GSeq: 1, OSeq: 1, Provider: provider.String()}

	order, found := w.k.Market.GetOrder(ctx, bidID.OrderID())
	if !found {
		return nil, "", errNoOrder
	}

	marketParams, err := w.k.Market.GetParams(ctx)
	if err != nil {
		return nil, "", err
	}

	// The deposit of a bid is in a denomination of the params of x/market: uact when they have it.
	bidDeposit := marketParams.BidMinDeposits.AmountOf(xs3v1.ReplicaDenom)
	bidDenom := xs3v1.ReplicaDenom

	if bidDeposit.IsZero() {
		bidDenom = marketParams.BidMinDeposits[0].Denom
		bidDeposit = marketParams.BidMinDeposits[0].Amount
	}

	if err := w.mint(ctx, provider, bidDenom, fundingProvider); err != nil {
		return nil, "", err
	}

	window := xs3v1.MinReclamationWindow + time.Duration(r.Intn(3))*24*time.Hour
	bid := mvbeta.NewMsgCreateBid(bidID, order.Price(),
		deposit.Deposit{Amount: sdk.NewCoin(bidDenom, bidDeposit), Sources: deposit.Sources{deposit.SourceBalance}}, nil)
	bid.ReclamationWindow = &window

	if err := w.deliver(ctx, bid); err != nil {
		return nil, "", err
	}

	if err := w.hostingExec(ctx, t, &mvbeta.MsgCreateLease{BidID: bidID}); err != nil {
		return nil, "", err
	}

	declare := &xs3v1.MsgDeclareReplica{
		Signer: hosting.String(), BucketId: t.bucket.Id, Mode: xs3v1.ReplicaMode_REPLICA_MODE_SYNC, Replaces: replaces,
		Lease: xs3v1.LeaseID{Owner: did.Owner, Dseq: dseq, Gseq: 1, Oseq: 1, Provider: provider.String()},
	}

	return declare, "", w.hostingExec(ctx, t, declare)
}

const keyTrue = "true"
