package types

import (
	"context"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	identitykeeper "github.com/mirrorboards-aura/aura-node-modules/identity/keeper"
)

// newIdentityKeeper builds the identity keeper on the identity store and the
// account and bank keepers and gives it the two denominations of the hosting account (ID-73);
// authority is the gov module account. Modules that
// hold objects of identities register with the keeper's AddHolder in
// InitNormalKeepers, right after they are built, as service and policy do.
func newIdentityKeeper(app *App, cdc codec.Codec, authority string) *identitykeeper.Keeper {
	return identitykeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[identityv1.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		// The keepers of the two denominations are built after this one, so the function reads them when called.
		func(ctx context.Context) ([]string, error) {
			return hostingDenominations{budget: app.Keepers.Aura.Budget, staking: app.Keepers.Cosmos.Staking}.Denominations(ctx)
		},
		authority,
	)
}
