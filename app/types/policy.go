package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"

	policyv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/policy/v1"
	policykeeper "github.com/mirrorboards-aura/aura-node-modules/policy/keeper"
)

// newPolicyKeeper builds the policy keeper on the policy store, the identity
// keeper and the xs3 keeper, which must exist already: MsgSetPolicy resolves
// the bucket_ref of each BUCKET target through the xs3 keeper and checks the
// bucket_id of every objects entry against those buckets (PL-24). The module has no params, no
// governance messages and no deposits, so the keeper takes no authority, no
// account keeper and no bank keeper.
func newPolicyKeeper(app *App, cdc codec.Codec) *policykeeper.Keeper {
	return policykeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[policyv1.StoreKey]),
		app.Keepers.Aura.Identity,
		app.Keepers.Aura.Xs3,
	)
}
