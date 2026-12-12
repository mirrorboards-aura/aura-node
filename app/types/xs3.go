package types

import (
	"context"
	"math"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"

	dtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	xs3keeper "github.com/mirrorboards-aura/aura-node-modules/xs3/keeper"
	xs3types "github.com/mirrorboards-aura/aura-node-modules/xs3/types"

	dkeeper "github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
	mkeeper "github.com/mirrorboards-aura/aura-node/x/market/keeper"
	pkeeper "github.com/mirrorboards-aura/aura-node/x/provider/keeper"
)

// newXs3Keeper builds the xs3 keeper on the xs3 store, the account and bank keepers, the identity
// keeper and the adapters over x/market, x/deployment and x/provider, which must exist already;
// authority is the gov module account (XS-4).
func newXs3Keeper(app *App, cdc codec.Codec, authority string) *xs3keeper.Keeper {
	return xs3keeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[xs3v1.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Aura.Identity,
		newReplicaLeases(app.Keepers.Aura.Market, app.Keepers.Aura.Deployment),
		newXs3Providers(app.Keepers.Aura.Provider),
		authority,
	)
}

// xs3Leases is the adapter that answers the LeaseKeeper of the xs3 module (K-35): it copies what the
// rules of XS-8, XS-9, XS-12 and XS-15 read from the lease of x/market and from the deployment and the
// group of x/deployment into the types of the module, so the module imports neither.
type xs3Leases struct {
	market     mkeeper.IKeeper
	deployment dkeeper.IKeeper
}

var _ xs3types.LeaseKeeper = xs3Leases{}

func newReplicaLeases(market mkeeper.IKeeper, deployment dkeeper.IKeeper) xs3Leases {
	return xs3Leases{market: market, deployment: deployment}
}

// ReplicaLease returns the data of lease id. A lease that does not exist gives Found = false and
// nothing else. A lease whose deployment or group is missing keeps Found, Lasts and the price and has
// no hash, requirements or resources, which the module refuses as a group of another shape.
func (l xs3Leases) ReplicaLease(ctx context.Context, id xs3v1.LeaseID) (xs3types.ReplicaLease, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)

	lease, found := l.market.GetLease(sdkCtx, mtypes.LeaseID{
		Owner:    id.Owner,
		DSeq:     id.Dseq,
		GSeq:     id.Gseq,
		OSeq:     id.Oseq,
		Provider: id.Provider,
		BSeq:     id.Bseq,
	})
	if !found {
		return xs3types.ReplicaLease{}, nil
	}

	info := xs3types.ReplicaLease{
		Found:      true,
		Lasts:      lease.State == mtypes.LeaseActive || lease.State == mtypes.LeaseReclaiming,
		Reclaiming: lease.State == mtypes.LeaseReclaiming,
		Price:      lease.Price,
	}

	if lease.Reclamation != nil {
		info.ReclaimWindow = lease.Reclamation.Window
	}

	deployment, found := l.deployment.GetDeployment(sdkCtx, dtypes.DeploymentID{Owner: id.Owner, DSeq: id.Dseq})
	if found {
		info.DeploymentHash = deployment.Hash
	}

	group, found := l.deployment.GetGroup(sdkCtx, dtypes.GroupID{Owner: id.Owner, DSeq: id.Dseq, GSeq: id.Gseq})
	if !found {
		return info, nil
	}

	for _, attribute := range group.GroupSpec.Requirements.Attributes {
		info.Requirements = append(info.Requirements, xs3types.GroupAttribute{Key: attribute.Key, Value: attribute.Value})
	}

	for _, unit := range group.GroupSpec.Resources {
		resource := xs3types.ReplicaResource{Count: unit.Count}

		for _, storage := range unit.Storage {
			volume := xs3types.ReplicaVolume{Size: math.MaxUint64}
			if storage.Quantity.Val.IsUint64() {
				volume.Size = storage.Quantity.Val.Uint64()
			}

			volume.Class, _ = storage.Attributes.Find("class").AsString()
			volume.Persistent, _ = storage.Attributes.Find("persistent").AsBool()

			resource.Volumes = append(resource.Volumes, volume)
		}

		info.Resources = append(info.Resources, resource)
	}

	return info, nil
}

// xs3Providers is the adapter that answers the ProviderKeeper of the xs3 module over x/provider.
type xs3Providers struct {
	providers pkeeper.IKeeper
}

var _ xs3types.ProviderKeeper = xs3Providers{}

func newXs3Providers(providers pkeeper.IKeeper) xs3Providers {
	return xs3Providers{providers: providers}
}

// IsProvider says whether addr is registered in x/provider (XS-62).
func (p xs3Providers) IsProvider(ctx context.Context, addr sdk.AccAddress) (bool, error) {
	_, found := p.providers.Get(sdk.UnwrapSDKContext(ctx), addr)

	return found, nil
}

// xs3PaymentHook returns the function that the escrow calls at every write of a payment in the state
// closed or overdrawn (spec: "Hak i EndBlocker"). It translates the payment into a lease, skips a
// payment that is no payment of a lease, calls OnLeaseClosed of the module and always returns nil, since
// an error would abort the transaction of the market.
func xs3PaymentHook(k *xs3keeper.Keeper) func(sdk.Context, etypes.Payment) error {
	return func(ctx sdk.Context, payment etypes.Payment) error {
		id, err := mtypes.LeaseIDFromPaymentID(payment.ID)
		if err != nil {
			return nil
		}

		lease := xs3v1.LeaseID{
			Owner:    id.Owner,
			Dseq:     id.DSeq,
			Gseq:     id.GSeq,
			Oseq:     id.OSeq,
			Provider: id.Provider,
			Bseq:     0, // the payment names a lease without its bseq, and the lease of a replica has none (XS-6)
		}

		// A payment whose lease has no valid shape cannot be a replica (XS-6).
		if lease.Validate() != nil {
			return nil
		}

		k.OnLeaseClosed(ctx, lease.Canonical())

		return nil
	}
}
