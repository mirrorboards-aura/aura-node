package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	xaiv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xai/v1"
	xaikeeper "github.com/mirrorboards-aura/aura-node-modules/xai/keeper"
)

// newXaiKeeper builds the xai keeper on the xai store; authority is the gov module account. The module
// depends on no other keeper (XA-8).
func newXaiKeeper(app *App, cdc codec.Codec, authority string) *xaikeeper.Keeper {
	return xaikeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[xaiv1.StoreKey]),
		authority,
	)
}
