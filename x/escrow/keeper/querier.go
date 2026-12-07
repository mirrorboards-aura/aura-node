package keeper

import (
	types "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
)

func NewQuerier(k Keeper) types.QueryServer {
	return k.NewQuerier()
}
