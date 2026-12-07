package deployment

import (
	types "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"

	"github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
)

const (
	// StoreKey represents storekey of deployment module
	StoreKey = types.StoreKey
	// ModuleName represents current module name
	ModuleName = types.ModuleName
)

type (
	// Keeper defines keeper of deployment module
	Keeper = keeper.Keeper
)

var (
	// NewKeeper creates new keeper instance of deployment module
	NewKeeper = keeper.NewKeeper
)
