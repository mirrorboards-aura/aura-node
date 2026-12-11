package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	budgetkeeper "github.com/mirrorboards-aura/aura-node-modules/budget/keeper"
)

// newBudgetKeeper builds the budget keeper on the budget store, the identity keeper, the service keeper
// and the pricing keeper (settlement_denom), which must exist already. The module has no params, no
// authority, no module account and no deposits, so the keeper takes no governance address and no bank
// keeper.
func newBudgetKeeper(app *App, cdc codec.Codec) *budgetkeeper.Keeper {
	return budgetkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[budgetv1.StoreKey]),
		app.Keepers.Aura.Identity,
		app.Keepers.Aura.Service,
		app.Keepers.Aura.Pricing,
	)
}
