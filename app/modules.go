package app

import (
	"cosmossdk.io/x/evidence"
	"cosmossdk.io/x/upgrade"
	"github.com/CosmWasm/wasmd/x/wasm"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/x/auth"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/auth/vesting"
	authzmodule "github.com/cosmos/cosmos-sdk/x/authz/module"
	"github.com/cosmos/cosmos-sdk/x/bank"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/consensus"
	distr "github.com/cosmos/cosmos-sdk/x/distribution"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	"github.com/cosmos/cosmos-sdk/x/gov"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/cosmos/cosmos-sdk/x/mint"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	"github.com/cosmos/cosmos-sdk/x/params"
	"github.com/cosmos/cosmos-sdk/x/slashing"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	"github.com/cosmos/cosmos-sdk/x/staking"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/cosmos/ibc-go/v10/modules/apps/transfer"
	ibc "github.com/cosmos/ibc-go/v10/modules/core"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	budget "github.com/mirrorboards-aura/aura-node-modules/budget"
	identity "github.com/mirrorboards-aura/aura-node-modules/identity"
	policy "github.com/mirrorboards-aura/aura-node-modules/policy"
	pricing "github.com/mirrorboards-aura/aura-node-modules/pricing"
	pricingsim "github.com/mirrorboards-aura/aura-node-modules/pricing/simulation"
	secret "github.com/mirrorboards-aura/aura-node-modules/secret"
	service "github.com/mirrorboards-aura/aura-node-modules/service"
	xai "github.com/mirrorboards-aura/aura-node-modules/xai"
	xaisim "github.com/mirrorboards-aura/aura-node-modules/xai/simulation"
	xjobs "github.com/mirrorboards-aura/aura-node-modules/xjobs"
	xjobssim "github.com/mirrorboards-aura/aura-node-modules/xjobs/simulation"
	xs3 "github.com/mirrorboards-aura/aura-node-modules/xs3"
	"github.com/mirrorboards-aura/aura-node/app/xs3replicas"
	"github.com/mirrorboards-aura/aura-node/x/audit"
	"github.com/mirrorboards-aura/aura-node/x/bme"
	"github.com/mirrorboards-aura/aura-node/x/cert"
	"github.com/mirrorboards-aura/aura-node/x/deployment"
	"github.com/mirrorboards-aura/aura-node/x/epochs"
	"github.com/mirrorboards-aura/aura-node/x/escrow"
	feegrantmodule "github.com/mirrorboards-aura/aura-node/x/feegrant/module"
	"github.com/mirrorboards-aura/aura-node/x/hold"
	"github.com/mirrorboards-aura/aura-node/x/market"
	"github.com/mirrorboards-aura/aura-node/x/oracle"
	"github.com/mirrorboards-aura/aura-node/x/provider"
	"github.com/mirrorboards-aura/aura-node/x/sink"
	awasm "github.com/mirrorboards-aura/aura-node/x/wasm"
)

func appModules(
	app *AuraApp,
	encodingConfig sdkutil.EncodingConfig,
) []module.AppModule { //nolint:staticcheck // SA1019: the module manager still takes module.AppModule
	cdc := encodingConfig.Codec

	return []module.AppModule{ //nolint:staticcheck // SA1019: the module manager still takes module.AppModule
		genutil.NewAppModule(
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Staking,
			app.BaseApp,
			encodingConfig.TxConfig,
		),
		auth.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Acct,
			nil,
			app.GetSubspace(authtypes.ModuleName),
		),
		vesting.NewAppModule(
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		bank.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.Acct,
			app.GetSubspace(banktypes.ModuleName),
		),
		gov.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Gov,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.GetSubspace(govtypes.ModuleName),
		),
		mint.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Mint,
			app.Keepers.Cosmos.Acct,
			nil, // todo akash-network/support#4
			app.GetSubspace(minttypes.ModuleName),
		),
		slashing.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Slashing,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.Staking,
			app.GetSubspace(slashingtypes.ModuleName),
			encodingConfig.InterfaceRegistry,
		),
		distr.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Distr,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.Staking,
			app.GetSubspace(distrtypes.ModuleName),
		),
		staking.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Staking,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.GetSubspace(stakingtypes.ModuleName),
		),
		upgrade.NewAppModule(
			app.Keepers.Cosmos.Upgrade,
			addresscodec.NewBech32Codec(sdkutil.Bech32PrefixAccAddr),
		),
		evidence.NewAppModule(
			*app.Keepers.Cosmos.Evidence,
		),
		authzmodule.NewAppModule(
			cdc, app.Keepers.Cosmos.Authz,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.interfaceRegistry,
		),
		feegrantmodule.NewAppModule(
			cdc,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.FeeGrant,
			app.interfaceRegistry,
		),
		ibc.NewAppModule(
			app.Keepers.Cosmos.IBC,
		),
		transfer.NewAppModule(
			app.Keepers.Cosmos.Transfer,
		),
		ibctm.NewAppModule(
			app.Keepers.Modules.TMLight,
		),
		params.NewAppModule( //nolint: staticcheck
			app.Keepers.Cosmos.Params,
		),
		consensus.NewAppModule(
			cdc,
			*app.Keepers.Cosmos.ConsensusParams,
		),
		escrow.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Escrow,
			app.Keepers.Cosmos.Authz,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Oracle,
		),
		deployment.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Deployment,
			app.Keepers.Aura.Market,
			app.Keepers.Aura.Escrow,
			app.Keepers.Aura.Bme,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		market.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Market,
			app.Keepers.Aura.Escrow,
			app.Keepers.Aura.Audit,
			app.Keepers.Aura.Deployment,
			app.Keepers.Aura.Provider,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Authz,
			app.Keepers.Cosmos.Bank,
		),
		provider.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Provider,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Market,
		),
		audit.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Audit,
		),
		cert.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Cert,
		),
		awasm.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Wasm,
		),
		epochs.NewAppModule(
			app.Keepers.Aura.Epochs,
		),
		oracle.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Oracle,
		),
		bme.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Bme,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		sink.NewAppModule(
			app.Keepers.Aura.Sink,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		hold.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Hold,
		),
		identity.NewAppModule(
			app.Keepers.Aura.Identity,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		service.NewAppModule(
			app.Keepers.Aura.Service,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.ServiceLeases(),
		),
		policy.NewAppModule(
			app.Keepers.Aura.Policy,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
		),
		secret.NewAppModule(
			app.Keepers.Aura.Secret,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.Keepers.Aura.Service,
		),
		xs3.NewAppModule(
			app.Keepers.Aura.Xs3,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.MsgServiceRouter(),
		),
		pricing.NewAppModule(
			app.Keepers.Aura.Pricing,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.Keepers.Aura.Service,
			[]pricingsim.Kind{xaisim.NewKind(app.Keepers.Aura.Xai), xjobssim.NewKind(app.Keepers.Aura.Xjobs)},
		),
		xai.NewAppModule(app.Keepers.Aura.Xai),
		xjobs.NewAppModule(app.Keepers.Aura.Xjobs),
		budget.NewAppModule(
			app.Keepers.Aura.Budget,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.Keepers.Aura.Service,
		),
		wasm.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Wasm,
			app.Keepers.Cosmos.Staking,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.MsgServiceRouter(),
			app.GetSubspace(wasmtypes.ModuleName),
		),
	}
}

func appSimModules(
	app *AuraApp,
	encodingConfig sdkutil.EncodingConfig,
) []module.AppModuleSimulation {
	return []module.AppModuleSimulation{
		auth.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Acct,
			authsims.RandomGenesisAccounts,
			app.GetSubspace(authtypes.ModuleName),
		),
		authzmodule.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Authz,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.interfaceRegistry,
		),
		bank.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.Acct,
			app.GetSubspace(banktypes.ModuleName),
		),
		feegrantmodule.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.FeeGrant,
			app.interfaceRegistry,
		),
		gov.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Gov,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.GetSubspace(govtypes.ModuleName),
		),
		mint.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Mint,
			app.Keepers.Cosmos.Acct,
			nil, // todo akash-network/support#4
			app.GetSubspace(minttypes.ModuleName),
		),
		staking.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Staking,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.GetSubspace(stakingtypes.ModuleName),
		),
		distr.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Distr,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.Staking,
			app.GetSubspace(distrtypes.ModuleName),
		),
		slashing.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Slashing,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Cosmos.Staking,
			app.GetSubspace(slashingtypes.ModuleName),
			encodingConfig.InterfaceRegistry,
		),
		params.NewAppModule( //nolint: staticcheck
			app.Keepers.Cosmos.Params,
		),
		evidence.NewAppModule(
			*app.Keepers.Cosmos.Evidence,
		),
		ibc.NewAppModule(
			app.Keepers.Cosmos.IBC,
		),
		transfer.NewAppModule(
			app.Keepers.Cosmos.Transfer,
		),
		// aura sim modules
		deployment.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Deployment,
			app.Keepers.Aura.Market,
			app.Keepers.Aura.Escrow,
			app.Keepers.Aura.Bme,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		market.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Market,
			app.Keepers.Aura.Escrow,
			app.Keepers.Aura.Audit,
			app.Keepers.Aura.Deployment,
			app.Keepers.Aura.Provider,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Authz,
			app.Keepers.Cosmos.Bank,
		),
		provider.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Provider,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Market,
		),
		cert.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Cert,
		),
		epochs.NewAppModule(
			app.Keepers.Aura.Epochs,
		),
		oracle.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Oracle,
		),
		bme.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Bme,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		sink.NewAppModule(
			app.Keepers.Aura.Sink,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		awasm.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Wasm,
		),
		wasm.NewAppModule(
			app.cdc,
			app.Keepers.Cosmos.Wasm,
			app.Keepers.Cosmos.Staking,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.MsgServiceRouter(),
			app.GetSubspace(wasmtypes.ModuleName),
		),
		// After bank: hold's simulated genesis funds the hold module account
		// in bank's genesis.
		hold.NewAppModule(
			app.cdc,
			app.Keepers.Aura.Hold,
		),
		// After bank: identity's simulated genesis funds the identity module
		// account in bank's genesis.
		identity.NewAppModule(
			app.Keepers.Aura.Identity,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
		),
		service.NewAppModule(
			app.Keepers.Aura.Service,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.ServiceLeases(),
		),
		policy.NewAppModule(
			app.Keepers.Aura.Policy,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
		),
		secret.NewAppModule(
			app.Keepers.Aura.Secret,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.Keepers.Aura.Service,
		),
		xs3replicas.NewModule(
			xs3.NewAppModule(
				app.Keepers.Aura.Xs3,
				app.Keepers.Cosmos.Bank,
				app.Keepers.Aura.Identity,
				app.MsgServiceRouter(),
			),
			xs3replicas.Keepers{
				Xs3:        app.Keepers.Aura.Xs3,
				Identities: app.Keepers.Aura.Identity,
				Bank:       app.Keepers.Cosmos.Bank,
				Market:     app.Keepers.Aura.Market,
				Deployment: app.Keepers.Aura.Deployment,
				Provider:   app.Keepers.Aura.Provider,
				Router:     app.MsgServiceRouter(),
			},
		),
		pricing.NewAppModule(
			app.Keepers.Aura.Pricing,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.Keepers.Aura.Service,
			[]pricingsim.Kind{xaisim.NewKind(app.Keepers.Aura.Xai), xjobssim.NewKind(app.Keepers.Aura.Xjobs)},
		),
		xai.NewAppModule(app.Keepers.Aura.Xai),
		xjobs.NewAppModule(app.Keepers.Aura.Xjobs),
		budget.NewAppModule(
			app.Keepers.Aura.Budget,
			app.Keepers.Cosmos.Acct,
			app.Keepers.Cosmos.Bank,
			app.Keepers.Aura.Identity,
			app.Keepers.Aura.Service,
		),
	}
}
