package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	"github.com/mirrorboards-aura/aura-node-modules/identity"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantIdentityModule is the identity module with an EndBlocker that
// checks the identity invariants. The module has no EndBlocker of its own, so
// the check exists only in simulations.
type invariantIdentityModule struct {
	identity.AppModule

	app *aura.AuraApp
}

// EndBlock fails the block when the identity store breaks an invariant.
func (m invariantIdentityModule) EndBlock(ctx context.Context) error {
	if err := m.app.Keepers.Aura.Identity.CheckInvariants(sdk.UnwrapSDKContext(ctx)); err != nil {
		return fmt.Errorf("identity invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkIdentityInvariantsEveryBlock makes app check the identity invariants at
// the end of every block. It swaps the identity module in the module manager,
// which FinalizeBlock reads on every block.
func checkIdentityInvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[identityv1.ModuleName].(type) {
	case invariantIdentityModule:
	case identity.AppModule:
		app.MM.Modules[identityv1.ModuleName] = invariantIdentityModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected identity module %T", m))
	}
}
