package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	xs3keeper "github.com/mirrorboards-aura/aura-node-modules/xs3/keeper"
)

// newXs3Keeper builds the xs3 keeper on the xs3 store, the account and bank keepers and the
// identity keeper, which must exist already; authority is the gov module account. The stage without
// replication needs no adapter over x/market, x/deployment, x/provider or x/escrow: those come with
// the replicas.
func newXs3Keeper(app *App, cdc codec.Codec, authority string) *xs3keeper.Keeper {
	return xs3keeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[xs3v1.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Aura.Identity,
		authority,
	)
}
