package types

import (
	"context"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"
	identitykeeper "github.com/mirrorboards-aura/aura-node-modules/identity/keeper"
	servicekeeper "github.com/mirrorboards-aura/aura-node-modules/service/keeper"
	servicesim "github.com/mirrorboards-aura/aura-node-modules/service/simulation"
	servicetypes "github.com/mirrorboards-aura/aura-node-modules/service/types"

	mkeeper "github.com/mirrorboards-aura/aura-node/x/market/keeper"
)

// newServiceKeeper builds the service keeper on the service store, the
// account and bank keepers, the identity keeper and the lease adapter over
// x/market; authority is the gov module account. The identity keeper must
// exist already.
func newServiceKeeper(app *App, cdc codec.Codec, authority string) *servicekeeper.Keeper {
	return servicekeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[servicev1.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.ServiceIdentities(),
		newMarketLeases(app.Keepers.Aura.Market),
		authority,
	)
}

// serviceIdentities is the adapter over the identity keeper that gives the
// service keeper the control counter of an organization and its hosting account
// (ID-69, ID-73). The identity module of stage L1b provides both itself; until
// the app takes that identity module the adapter reads the counter from the
// identity record, where an organization that was never counted reads as 1,
// the value ID-69 gives it at creation.
type serviceIdentities struct {
	*identitykeeper.Keeper
}

var _ servicetypes.IdentityKeeper = serviceIdentities{}

// ServiceIdentities returns the identity adapter of the service module.
func (app *App) ServiceIdentities() servicetypes.IdentityKeeper {
	return serviceIdentities{Keeper: app.Keepers.Aura.Identity}
}

// ControlEpoch returns the control counter of the top-level identity id, at
// least 1 (ID-69).
func (i serviceIdentities) ControlEpoch(ctx context.Context, id uint64) (uint64, error) {
	identity, err := i.Identity(ctx, id)
	if err != nil {
		return 0, err
	}

	return max(identity.ControlEpoch, 1), nil
}

// HostingAccount returns the hosting account of the top-level identity id
// (ID-73).
func (serviceIdentities) HostingAccount(id uint64) sdk.AccAddress {
	return identityv1.HostingAccountAddress(id)
}

// marketLeases is the adapter over the x/market keeper that answers for the
// leases of services: it is the LeaseKeeper of the service keeper (SV-27) and
// the Leases of the service simulation.
type marketLeases struct {
	market mkeeper.IKeeper
}

var (
	_ servicetypes.LeaseKeeper = marketLeases{}
	_ servicesim.Leases        = marketLeases{}
)

// ServiceLeases returns the lease adapter over the x/market keeper, for the
// service module's simulation.
func (app *App) ServiceLeases() servicesim.Leases {
	return newMarketLeases(app.Keepers.Aura.Market)
}

func newMarketLeases(market mkeeper.IKeeper) marketLeases {
	return marketLeases{market: market}
}

// LeaseLasts reports whether lease id exists and whether it lasts: its state
// is active or reclaiming (SV-14).
func (l marketLeases) LeaseLasts(ctx context.Context, id servicev1.LeaseID) (found, lasts bool, err error) {
	lease, found := l.market.GetLease(sdk.UnwrapSDKContext(ctx), mtypes.LeaseID{
		Owner:    id.Owner,
		DSeq:     id.Dseq,
		GSeq:     id.Gseq,
		OSeq:     id.Oseq,
		Provider: id.Provider,
		BSeq:     id.Bseq,
	})
	if !found {
		return false, false, nil
	}

	return true, lease.State == mtypes.LeaseActive || lease.State == mtypes.LeaseReclaiming, nil
}

// LeaseIDs lists every lease of x/market in the order of its store, lasting
// or not.
func (l marketLeases) LeaseIDs(ctx context.Context) ([]servicev1.LeaseID, error) {
	var ids []servicev1.LeaseID

	l.market.WithLeases(sdk.UnwrapSDKContext(ctx), func(lease mtypes.Lease) bool {
		id := lease.ID
		ids = append(ids, servicev1.LeaseID{
			Owner:    id.Owner,
			Dseq:     id.DSeq,
			Gseq:     id.GSeq,
			Oseq:     id.OSeq,
			Provider: id.Provider,
			Bseq:     id.BSeq,
		})

		return false
	})

	return ids, nil
}
