// Package xs3replicas is the simulation of the replicas of the xs3 module. The messages of the
// replicas need leases of x/market, deployments of x/deployment and providers of x/provider, which the
// xs3 module does not import (XS-4), so the operations that send them live here, in the application.
package xs3replicas

import (
	"context"

	"github.com/cosmos/cosmos-sdk/baseapp"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"

	xs3 "github.com/mirrorboards-aura/aura-node-modules/xs3"
	xs3keeper "github.com/mirrorboards-aura/aura-node-modules/xs3/keeper"
	xs3types "github.com/mirrorboards-aura/aura-node-modules/xs3/types"

	dkeeper "github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
	mkeeper "github.com/mirrorboards-aura/aura-node/x/market/keeper"
	pkeeper "github.com/mirrorboards-aura/aura-node/x/provider/keeper"
)

// Minter is what the simulation needs of x/bank to fund the hosting accounts and the providers with
// uact, the denomination of the leases of replicas (XS-12).
type Minter interface {
	MintCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
}

// Router delivers a message to the handler of its Msg service.
type Router interface {
	Handler(msg sdk.Msg) baseapp.MsgServiceHandler
}

// Keepers are what the operations read and write.
type Keepers struct {
	Xs3        *xs3keeper.Keeper
	Identities xs3types.IdentityKeeper
	Bank       Minter
	Market     mkeeper.IKeeper
	Deployment dkeeper.IKeeper
	Provider   pkeeper.IKeeper
	Router     Router
}

// Module is the xs3 module for the simulation manager: its own operations and those of the replicas.
type Module struct {
	xs3.AppModule

	keepers Keepers
}

var _ module.AppModuleSimulation = Module{}

// NewModule wraps the xs3 module.
func NewModule(base xs3.AppModule, keepers Keepers) Module {
	return Module{AppModule: base, keepers: keepers}
}

// WeightedOperations returns the operations of the buckets and those of the replicas.
func (m Module) WeightedOperations(simState module.SimulationState) []simtypes.WeightedOperation {
	return append(m.AppModule.WeightedOperations(simState), operations(simState.AppParams, m.keepers)...)
}
