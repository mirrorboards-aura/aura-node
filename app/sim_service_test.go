package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/mirrorboards-aura/aura-node-modules/service"
	servicetypes "github.com/mirrorboards-aura/aura-node-modules/service/types"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantServiceModule is the service module with an EndBlocker that checks
// the service invariants. The module has no EndBlocker of its own, so the
// check exists only in simulations.
type invariantServiceModule struct {
	service.AppModule

	app *aura.AuraApp
}

// EndBlock fails the block when the service store breaks an invariant.
func (m invariantServiceModule) EndBlock(ctx context.Context) error {
	if err := m.app.Keepers.Aura.Service.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("service invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkServiceInvariantsEveryBlock makes app check the service invariants at
// the end of every block. It swaps the service module in the module manager,
// which FinalizeBlock reads on every block.
func checkServiceInvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[servicetypes.ModuleName].(type) {
	case invariantServiceModule:
	case service.AppModule:
		app.MM.Modules[servicetypes.ModuleName] = invariantServiceModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected service module %T", m))
	}
}
