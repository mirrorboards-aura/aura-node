package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	policykeeper "github.com/mirrorboards-aura/aura-node-modules/policy/keeper"
	policytypes "github.com/mirrorboards-aura/aura-node-modules/policy/types"
)

// newPolicyKeeper builds the policy keeper on the policy store and the
// identity keeper, which must exist already. The module has no params, no
// governance messages and no deposits, so the keeper takes no authority, no
// account keeper and no bank keeper.
func newPolicyKeeper(app *App, cdc codec.Codec) *policykeeper.Keeper {
	return policykeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[policytypes.StoreKey]),
		app.Keepers.Aura.Identity,
	)
}
