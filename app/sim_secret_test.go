package app_test

import (
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	secretv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/secret/v1"
	"github.com/mirrorboards-aura/aura-node-modules/secret"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// invariantSecretModule is the secret module with an EndBlocker that checks the secret invariants.
// The module has no EndBlocker of its own, so the check exists only in simulations.
type invariantSecretModule struct {
	secret.AppModule

	app *aura.AuraApp
}

// EndBlock fails the block when the secret store breaks an invariant.
func (m invariantSecretModule) EndBlock(ctx context.Context) error {
	if err := m.app.Keepers.Aura.Secret.CheckInvariants(ctx); err != nil {
		return fmt.Errorf("secret invariants at height %d: %w", sdk.UnwrapSDKContext(ctx).BlockHeight(), err)
	}

	return nil
}

// checkSecretInvariantsEveryBlock makes app check the secret invariants at the end of every block. It
// swaps the secret module in the module manager, which FinalizeBlock reads on every block.
func checkSecretInvariantsEveryBlock(app *aura.AuraApp) {
	switch m := app.MM.Modules[secretv1.ModuleName].(type) {
	case invariantSecretModule:
	case secret.AppModule:
		app.MM.Modules[secretv1.ModuleName] = invariantSecretModule{AppModule: m, app: app}
	default:
		panic(fmt.Sprintf("unexpected secret module %T", m))
	}
}
