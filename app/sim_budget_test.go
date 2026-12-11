package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	"github.com/mirrorboards-aura/aura-node-modules/budget"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantBudgetModule is the budget module with an EndBlocker that checks the budget invariants after
// the EndBlocker of the module itself (BU-40).
type invariantBudgetModule struct {
	budget.AppModule

	app *aura.AuraApp
}

// EndBlock runs the EndBlocker of the module and fails the block when the budget store breaks an
// invariant.
func (m invariantBudgetModule) EndBlock(ctx context.Context) error {
	if err := m.AppModule.EndBlock(ctx); err != nil {
		return err
	}

	if err := m.app.Keepers.Aura.Budget.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("budget invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkBudgetInvariantsEveryBlock makes app check the budget invariants at the end of every block. It
// swaps the module in the module manager, which FinalizeBlock reads on every block.
func checkBudgetInvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[budgetv1.ModuleName].(type) {
	case invariantBudgetModule:
	case budget.AppModule:
		app.MM.Modules[budgetv1.ModuleName] = invariantBudgetModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected budget module %T", m))
	}
}
