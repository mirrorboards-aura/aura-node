package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/mirrorboards-aura/aura-node-modules/policy"
	policytypes "github.com/mirrorboards-aura/aura-node-modules/policy/types"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantPolicyModule is the policy module with an EndBlocker that checks
// the policy invariants. The module has no EndBlocker of its own, so the
// check exists only in simulations.
type invariantPolicyModule struct {
	policy.AppModule

	app *aura.AuraApp
}

// EndBlock fails the block when the policy store breaks an invariant.
func (m invariantPolicyModule) EndBlock(ctx context.Context) error {
	if err := m.app.Keepers.Aura.Policy.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("policy invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkPolicyInvariantsEveryBlock makes app check the policy invariants at
// the end of every block. It swaps the policy module in the module manager,
// which FinalizeBlock reads on every block.
func checkPolicyInvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[policytypes.ModuleName].(type) {
	case invariantPolicyModule:
	case policy.AppModule:
		app.MM.Modules[policytypes.ModuleName] = invariantPolicyModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected policy module %T", m))
	}
}
