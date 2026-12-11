package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	pricingv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/pricing/v1"
	pricingkeeper "github.com/mirrorboards-aura/aura-node-modules/pricing/keeper"
)

// newPricingKeeper builds the pricing keeper on the pricing store, the identity keeper and the service
// keeper, which must exist already; authority is the gov module account. The module has no deposits,
// so the keeper takes no account keeper and no bank keeper.
func newPricingKeeper(app *App, cdc codec.Codec, authority string) *pricingkeeper.Keeper {
	return pricingkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[pricingv1.StoreKey]),
		app.Keepers.Aura.Identity,
		app.Keepers.Aura.Service,
		authority,
	)
}
