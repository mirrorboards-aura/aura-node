package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	xjobsv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xjobs/v1"
	xjobskeeper "github.com/mirrorboards-aura/aura-node-modules/xjobs/keeper"
)

// newXjobsKeeper builds the xjobs keeper on the xjobs store; authority is the gov module account. The module
// depends on no other keeper (XJ-6).
func newXjobsKeeper(app *App, cdc codec.Codec, authority string) *xjobskeeper.Keeper {
	return xjobskeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[xjobsv1.StoreKey]),
		authority,
	)
}
