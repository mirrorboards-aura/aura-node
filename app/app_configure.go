package app

import (
	evidencetypes "cosmossdk.io/x/evidence/types"
	"cosmossdk.io/x/feegrant"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	consensustypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	crisistypes "github.com/cosmos/cosmos-sdk/x/crisis/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	transfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	ibchost "github.com/cosmos/ibc-go/v10/modules/core/exported"

	audittypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/audit/v1"

	identity "github.com/mirrorboards-aura/aura-node-modules/identity"
	identitytypes "github.com/mirrorboards-aura/aura-node-modules/identity/types"
	policy "github.com/mirrorboards-aura/aura-node-modules/policy"
	policytypes "github.com/mirrorboards-aura/aura-node-modules/policy/types"
	service "github.com/mirrorboards-aura/aura-node-modules/service"
	servicetypes "github.com/mirrorboards-aura/aura-node-modules/service/types"
	"github.com/mirrorboards-aura/aura-node/x/audit"
	"github.com/mirrorboards-aura/aura-node/x/bme"
	"github.com/mirrorboards-aura/aura-node/x/cert"
	"github.com/mirrorboards-aura/aura-node/x/deployment"
	"github.com/mirrorboards-aura/aura-node/x/epochs"
	"github.com/mirrorboards-aura/aura-node/x/escrow"
	"github.com/mirrorboards-aura/aura-node/x/hold"
	"github.com/mirrorboards-aura/aura-node/x/market"
	"github.com/mirrorboards-aura/aura-node/x/oracle"
	"github.com/mirrorboards-aura/aura-node/x/provider"
	"github.com/mirrorboards-aura/aura-node/x/sink"
	awasm "github.com/mirrorboards-aura/aura-node/x/wasm"
)

func auraModuleBasics() []module.AppModuleBasic {
	return []module.AppModuleBasic{
		epochs.AppModuleBasic{},
		escrow.AppModuleBasic{},
		deployment.AppModuleBasic{},
		market.AppModuleBasic{},
		provider.AppModuleBasic{},
		audit.AppModuleBasic{},
		cert.AppModuleBasic{},
		oracle.AppModuleBasic{},
		awasm.AppModuleBasic{},
		bme.AppModuleBasic{},
		sink.AppModuleBasic{},
		hold.AppModuleBasic{},
		identity.AppModuleBasic{},
		service.AppModuleBasic{},
		policy.AppModuleBasic{},
	}
}

// OrderInitGenesis returns module names in order for init genesis calls.
// NOTE: The genutils module must occur after staking so that pools are
// properly initialized with tokens from genesis accounts.
// NOTE: Capability module must occur first so that it can initialize any capabilities
// so that other modules that want to create or claim capabilities afterwards in InitChain
// can do so safely.
func orderInitGenesis(_ []string) []string {
	return []string{
		authtypes.ModuleName,
		authz.ModuleName,
		banktypes.ModuleName,
		epochs.ModuleName,
		distrtypes.ModuleName,
		stakingtypes.ModuleName,
		slashingtypes.ModuleName,
		govtypes.ModuleName,
		vestingtypes.ModuleName,
		paramstypes.ModuleName,
		audittypes.ModuleName,
		upgradetypes.ModuleName,
		minttypes.ModuleName,
		crisistypes.ModuleName,
		ibchost.ModuleName,
		evidencetypes.ModuleName,
		transfertypes.ModuleName,
		consensustypes.ModuleName,
		feegrant.ModuleName,
		cert.ModuleName,
		oracle.ModuleName,
		deployment.ModuleName,
		provider.ModuleName,
		market.ModuleName,
		genutiltypes.ModuleName,
		bme.ModuleName,
		escrow.ModuleName,
		awasm.ModuleName,
		wasmtypes.ModuleName,
		sink.ModuleName,
		hold.ModuleName,
		// After bank: InitGenesis checks that the module account balance equals
		// the sum of the deposits.
		identitytypes.ModuleName,
		// After bank and identity: InitGenesis checks that the module account
		// balance equals the sum of the deposits and that every service names a
		// live identity.
		servicetypes.ModuleName,
		// After identity: InitGenesis checks that every policy names a live
		// top-level identity (PL-20).
		policytypes.ModuleName,
	}
}
