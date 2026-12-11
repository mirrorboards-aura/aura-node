// Copied from cosmossdk.io/x/feegrant v0.2.0 (Apache License 2.0, see x/feegrant/LICENSE and x/feegrant/README.md).

package module

import (
	"context"

	"github.com/mirrorboards-aura/aura-node/x/feegrant/keeper"
)

func EndBlocker(ctx context.Context, k keeper.Keeper) error {
	// 200 is an arbitrary value, we can change it later if needed
	return k.RemoveExpiredAllowances(ctx, 200)
}
