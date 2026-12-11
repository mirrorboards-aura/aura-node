package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-node-modules/xs3"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantXs3Module is the xs3 module with an EndBlocker that checks the xs3 invariants after the
// EndBlocker of the module itself.
type invariantXs3Module struct {
	xs3.AppModule

	app *aura.AuraApp
}

// EndBlock runs the EndBlocker of the module and fails the block when the xs3 store breaks an
// invariant.
func (m invariantXs3Module) EndBlock(ctx context.Context) error {
	if err := m.AppModule.EndBlock(ctx); err != nil {
		return err
	}

	if err := m.app.Keepers.Aura.Xs3.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("xs3 invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkXs3InvariantsEveryBlock makes app check the xs3 invariants at the end of every block. It swaps
// the xs3 module in the module manager, which FinalizeBlock reads on every block.
func checkXs3InvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[xs3v1.ModuleName].(type) {
	case invariantXs3Module:
	case xs3.AppModule:
		app.MM.Modules[xs3v1.ModuleName] = invariantXs3Module{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected xs3 module %T", m))
	}
}
