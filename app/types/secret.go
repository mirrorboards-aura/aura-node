package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	secretv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/secret/v1"
	secretkeeper "github.com/mirrorboards-aura/aura-node-modules/secret/keeper"
)

// newSecretKeeper builds the secret keeper on the secret store, the identity keeper and the service
// keeper, which must exist already; authority is the gov module account. The module has no deposits,
// so the keeper takes no account keeper and no bank keeper.
func newSecretKeeper(app *App, cdc codec.Codec, authority string) *secretkeeper.Keeper {
	return secretkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[secretv1.StoreKey]),
		app.Keepers.Aura.Identity,
		app.Keepers.Aura.Service,
		authority,
	)
}
