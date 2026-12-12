package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	pricingv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/pricing/v1"
	xaiv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xai/v1"
	xjobsv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xjobs/v1"
	"github.com/mirrorboards-aura/aura-node-modules/pricing"
	"github.com/mirrorboards-aura/aura-node-modules/xai"
	"github.com/mirrorboards-aura/aura-node-modules/xjobs"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantPricingModule is the pricing module with an EndBlocker that checks the pricing invariants
// after the EndBlocker of the module itself (PR-12).
type invariantPricingModule struct {
	pricing.AppModule

	app *aura.AuraApp
}

// EndBlock runs the EndBlocker of the module and fails the block when the pricing store breaks an
// invariant.
func (m invariantPricingModule) EndBlock(ctx context.Context) error {
	if err := m.AppModule.EndBlock(ctx); err != nil {
		return err
	}

	if err := m.app.Keepers.Aura.Pricing.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("pricing invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// invariantXaiModule is the xai module with an EndBlocker that checks the shape of its params. The
// module has no EndBlocker of its own, so the check exists only in simulations.
type invariantXaiModule struct {
	xai.AppModule

	app *aura.AuraApp
}

// EndBlock fails the block when the xai store breaks an invariant.
func (m invariantXaiModule) EndBlock(ctx context.Context) error {
	if err := m.app.Keepers.Aura.Xai.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("xai invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// invariantXjobsModule is the xjobs module with an EndBlocker that checks the shape of its params. The
// module has no EndBlocker of its own, so the check exists only in simulations.
type invariantXjobsModule struct {
	xjobs.AppModule

	app *aura.AuraApp
}

// EndBlock fails the block when the xjobs store breaks an invariant.
func (m invariantXjobsModule) EndBlock(ctx context.Context) error {
	if err := m.app.Keepers.Aura.Xjobs.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("xjobs invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkPricingInvariantsEveryBlock makes app check the pricing, xai and xjobs invariants at the end of every
// block. It swaps the modules in the module manager, which FinalizeBlock reads on every block.
func checkPricingInvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[pricingv1.ModuleName].(type) {
	case invariantPricingModule:
	case pricing.AppModule:
		app.MM.Modules[pricingv1.ModuleName] = invariantPricingModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected pricing module %T", m))
	}

	switch m := app.MM.Modules[xaiv1.ModuleName].(type) {
	case invariantXaiModule:
	case xai.AppModule:
		app.MM.Modules[xaiv1.ModuleName] = invariantXaiModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected xai module %T", m))
	}

	switch m := app.MM.Modules[xjobsv1.ModuleName].(type) {
	case invariantXjobsModule:
	case xjobs.AppModule:
		app.MM.Modules[xjobsv1.ModuleName] = invariantXjobsModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected xjobs module %T", m))
	}
}
