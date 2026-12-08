package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	identitykeeper "github.com/mirrorboards-aura/aura-node-modules/identity/keeper"
	identitytypes "github.com/mirrorboards-aura/aura-node-modules/identity/types"
)

// newIdentityKeeper builds the identity keeper on the identity store and the
// account and bank keepers; authority is the gov module account. Modules that
// hold objects of identities register with the keeper's AddHolder in
// InitNormalKeepers, right after they are built, as service and policy do.
func newIdentityKeeper(app *App, cdc codec.Codec, authority string) *identitykeeper.Keeper {
	return identitykeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[identitytypes.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		authority,
	)
}
