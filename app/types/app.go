package types

import (
	"errors"
	"fmt"
	"reflect"
	"sync"

	"cosmossdk.io/core/address"
	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"
	evidencekeeper "cosmossdk.io/x/evidence/keeper"
	evidencetypes "cosmossdk.io/x/evidence/types"
	"cosmossdk.io/x/feegrant"
	upgradekeeper "cosmossdk.io/x/upgrade/keeper"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/CosmWasm/wasmd/x/wasm"
	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/codec"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	consensusparamkeeper "github.com/cosmos/cosmos-sdk/x/consensus/keeper"
	consensusparamtypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	crisiskeeper "github.com/cosmos/cosmos-sdk/x/crisis/keeper"
	crisistypes "github.com/cosmos/cosmos-sdk/x/crisis/types"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govtypesv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	mintkeeper "github.com/cosmos/cosmos-sdk/x/mint/keeper"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	"github.com/cosmos/cosmos-sdk/x/params"
	paramskeeper "github.com/cosmos/cosmos-sdk/x/params/keeper"
	paramstypes "github.com/cosmos/cosmos-sdk/x/params/types"
	paramproposal "github.com/cosmos/cosmos-sdk/x/params/types/proposal"
	slashingkeeper "github.com/cosmos/cosmos-sdk/x/slashing/keeper"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/cosmos/ibc-go/v10/modules/apps/transfer"
	ibctransferkeeper "github.com/cosmos/ibc-go/v10/modules/apps/transfer/keeper"
	ibctransfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	transferv2 "github.com/cosmos/ibc-go/v10/modules/apps/transfer/v2"
	ibcclienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	ibcconnectiontypes "github.com/cosmos/ibc-go/v10/modules/core/03-connection/types"
	porttypes "github.com/cosmos/ibc-go/v10/modules/core/05-port/types"
	ibcapi "github.com/cosmos/ibc-go/v10/modules/core/api"
	ibcexported "github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibckeeper "github.com/cosmos/ibc-go/v10/modules/core/keeper"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"

	atypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/audit/v1"
	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	ctypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/cert/v1"
	dtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta3"
	epochstypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/epochs/v1beta1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/module"
	htypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/hold/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	otypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/oracle/v2"
	policyv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/policy/v1"
	pricingv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/pricing/v1"
	ptypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/provider/v1beta4"
	secretv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/secret/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"
	wtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/wasm/v1"
	xaiv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xai/v1"
	xjobsv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xjobs/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	sinktypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/sink/v1"

	budgetkeeper "github.com/mirrorboards-aura/aura-node-modules/budget/keeper"
	identitykeeper "github.com/mirrorboards-aura/aura-node-modules/identity/keeper"
	policykeeper "github.com/mirrorboards-aura/aura-node-modules/policy/keeper"
	pricingkeeper "github.com/mirrorboards-aura/aura-node-modules/pricing/keeper"
	secretkeeper "github.com/mirrorboards-aura/aura-node-modules/secret/keeper"
	servicekeeper "github.com/mirrorboards-aura/aura-node-modules/service/keeper"
	xaikeeper "github.com/mirrorboards-aura/aura-node-modules/xai/keeper"
	xjobskeeper "github.com/mirrorboards-aura/aura-node-modules/xjobs/keeper"
	xs3keeper "github.com/mirrorboards-aura/aura-node-modules/xs3/keeper"
	akeeper "github.com/mirrorboards-aura/aura-node/x/audit/keeper"
	bmekeeper "github.com/mirrorboards-aura/aura-node/x/bme/keeper"
	ckeeper "github.com/mirrorboards-aura/aura-node/x/cert/keeper"
	dkeeper "github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
	epochskeeper "github.com/mirrorboards-aura/aura-node/x/epochs/keeper"
	ekeeper "github.com/mirrorboards-aura/aura-node/x/escrow/keeper"
	feegrantkeeper "github.com/mirrorboards-aura/aura-node/x/feegrant/keeper"
	"github.com/mirrorboards-aura/aura-node/x/hold"
	holdkeeper "github.com/mirrorboards-aura/aura-node/x/hold/keeper"
	mhooks "github.com/mirrorboards-aura/aura-node/x/market/hooks"
	mkeeper "github.com/mirrorboards-aura/aura-node/x/market/keeper"
	okeeper "github.com/mirrorboards-aura/aura-node/x/oracle/keeper"
	pkeeper "github.com/mirrorboards-aura/aura-node/x/provider/keeper"
	sinkkeeper "github.com/mirrorboards-aura/aura-node/x/sink/keeper"
	awasm "github.com/mirrorboards-aura/aura-node/x/wasm"
	wasmbindings "github.com/mirrorboards-aura/aura-node/x/wasm/bindings"
	wkeeper "github.com/mirrorboards-aura/aura-node/x/wasm/keeper"
)

const (
	AccountAddressPrefix = "aura"
)

var ErrEmptyFieldName = errors.New("empty field name")

type AppKeepers struct {
	Cosmos struct {
		Acct            authkeeper.AccountKeeper
		Authz           authzkeeper.Keeper
		FeeGrant        feegrantkeeper.Keeper
		Bank            bankkeeper.Keeper
		Staking         *stakingkeeper.Keeper
		Slashing        slashingkeeper.Keeper
		Mint            mintkeeper.Keeper
		Distr           distrkeeper.Keeper
		Gov             *govkeeper.Keeper
		Upgrade         *upgradekeeper.Keeper
		Crisis          *crisiskeeper.Keeper //nolint: staticcheck
		Params          paramskeeper.Keeper  //nolint: staticcheck
		ConsensusParams *consensusparamkeeper.Keeper
		IBC             *ibckeeper.Keeper
		Evidence        *evidencekeeper.Keeper
		Transfer        ibctransferkeeper.Keeper
		Wasm            *wasmkeeper.Keeper
	}

	Aura struct {
		Audit      akeeper.Keeper
		Bme        bmekeeper.Keeper
		Cert       ckeeper.Keeper
		Deployment dkeeper.IKeeper
		Epochs     epochskeeper.Keeper
		Escrow     ekeeper.Keeper
		Market     mkeeper.IKeeper
		Oracle     okeeper.Keeper
		Provider   pkeeper.IKeeper
		Sink       sinkkeeper.Keeper
		Hold       holdkeeper.Keeper
		Identity   *identitykeeper.Keeper
		Service    *servicekeeper.Keeper
		Policy     *policykeeper.Keeper
		Secret     *secretkeeper.Keeper
		Xs3        *xs3keeper.Keeper
		Pricing    *pricingkeeper.Keeper
		Xai        *xaikeeper.Keeper
		Xjobs      *xjobskeeper.Keeper
		Budget     *budgetkeeper.Keeper
		Wasm       wkeeper.Keeper
	}

	Modules struct {
		TMLight ibctm.LightClientModule
	}
}

type App struct {
	Cdc          codec.Codec
	AC           address.Codec
	Keepers      AppKeepers
	Configurator module.Configurator
	MM           *module.Manager
	Log          log.Logger

	// keys to access the substores
	kOnce   sync.Once
	keys    map[string]*storetypes.KVStoreKey
	tkeys   map[string]*storetypes.TransientStoreKey
	memKeys map[string]*storetypes.MemoryStoreKey
}

func (app *App) GenerateKeys() {
	// Define what keys will be used in the cosmos-sdk key/value store.
	// Cosmos-SDK modules each have a "key" that allows the application to reference what they've stored on the chain.
	app.kOnce.Do(func() {
		app.keys = storetypes.NewKVStoreKeys(kvStoreKeys()...)

		// Define transient store keys
		app.tkeys = storetypes.NewTransientStoreKeys(transientStoreKeys()...)

		// MemKeys are for information that is stored only in RAM.
		app.memKeys = storetypes.NewMemoryStoreKeys(memStoreKeys()...)
	})
}

// GetSubspace gets existing substore from keeper.
func (app *App) GetSubspace(moduleName string) paramstypes.Subspace {
	subspace, found := app.Keepers.Cosmos.Params.GetSubspace(moduleName)
	if !found {
		panic(fmt.Sprintf("params subspace \"%s\" not found", moduleName))
	}
	return subspace
}

// GetKVStoreKey gets KV Store keys.
func (app *App) GetKVStoreKey() map[string]*storetypes.KVStoreKey {
	return app.keys
}

// GetTransientStoreKey gets Transient Store keys.
func (app *App) GetTransientStoreKey() map[string]*storetypes.TransientStoreKey {
	return app.tkeys
}

// GetMemoryStoreKey get memory Store keys.
func (app *App) GetMemoryStoreKey() map[string]*storetypes.MemoryStoreKey {
	return app.memKeys
}

// GetKey returns the KVStoreKey for the provided store key.
//
// NOTE: This is solely to be used for testing purposes.
func (app *App) GetKey(storeKey string) *storetypes.KVStoreKey {
	return app.keys[storeKey]
}

// GetTKey returns the TransientStoreKey for the provided store key.
//
// NOTE: This is solely to be used for testing purposes.
func (app *App) GetTKey(storeKey string) *storetypes.TransientStoreKey {
	return app.tkeys[storeKey]
}

// GetMemKey returns the MemStoreKey for the provided mem key.
//
// NOTE: This is solely used for testing purposes.
func (app *App) GetMemKey(storeKey string) *storetypes.MemoryStoreKey {
	return app.memKeys[storeKey]
}

func (app *App) GetCodec() codec.Codec {
	return app.Cdc
}

// InitSpecialKeepers initiates special keepers (crisis appkeeper, upgradekeeper, params keeper)
func (app *App) InitSpecialKeepers(
	cdc codec.Codec,
	legacyAmino *codec.LegacyAmino,
	bApp *baseapp.BaseApp,
	skipUpgradeHeights map[int64]bool,
	homePath string) {

	app.GenerateKeys()

	app.Keepers.Cosmos.Params = initParamsKeeper(
		cdc,
		legacyAmino,
		app.keys[paramstypes.StoreKey],
		app.tkeys[paramstypes.TStoreKey],
	)

	// set the BaseApp's parameter store
	{
		keeper := consensusparamkeeper.NewKeeper(
			cdc,
			runtime.NewKVStoreService(app.keys[consensusparamtypes.StoreKey]),
			authtypes.NewModuleAddress(govtypes.ModuleName).String(),
			runtime.EventService{},
		)

		app.Keepers.Cosmos.ConsensusParams = &keeper
	}

	bApp.SetParamStore(app.Keepers.Cosmos.ConsensusParams.ParamsStore)

	app.Keepers.Cosmos.Upgrade = upgradekeeper.NewKeeper(
		skipUpgradeHeights,
		runtime.NewKVStoreService(app.GetKey(upgradetypes.StoreKey)),
		cdc,
		homePath,
		bApp,
		authtypes.NewModuleAddress(govtypes.ModuleName).String(),
	)
}

func (app *App) InitNormalKeepers(
	cdc codec.Codec,
	encodingConfig sdkutil.EncodingConfig,
	bApp *baseapp.BaseApp,
	maccPerms map[string][]string,
	wasmDir string,
	wasmConfig wasmtypes.NodeConfig,
	wasmVMConfig wasmtypes.VMConfig,
	wasmOpts []wasmkeeper.Option,
	blockedAddresses map[string]bool,
	invCheckPeriod uint,
) {

	authority := authtypes.NewModuleAddress(govtypes.ModuleName)

	legacyAmino := encodingConfig.Amino

	app.Keepers.Cosmos.Acct = authkeeper.NewAccountKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[authtypes.StoreKey]),
		authtypes.ProtoBaseAccount,
		maccPerms,
		addresscodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		AccountAddressPrefix,
		authority.String(),
		authkeeper.WithUnorderedTransactions(true),
	)

	app.Keepers.Cosmos.Bank = bankkeeper.NewBaseKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[banktypes.StoreKey]),
		app.Keepers.Cosmos.Acct,
		blockedAddresses,
		authority.String(),
		app.Log,
	)

	app.Keepers.Aura.Epochs = epochskeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[epochstypes.StoreKey]),
	)

	app.Keepers.Aura.Sink = sinkkeeper.NewKeeper(
		cdc,
		app.keys[sinktypes.StoreKey],
		app.tkeys[sinktypes.TStoreKey],
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Aura.Epochs,
		authority.String())

	app.Keepers.Cosmos.Crisis = crisiskeeper.NewKeeper( //nolint: staticcheck
		cdc,
		runtime.NewKVStoreService(app.keys[crisistypes.StoreKey]),
		invCheckPeriod,
		app.Keepers.Cosmos.Bank,
		authtypes.FeeCollectorName,
		authority.String(),
		addresscodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
	)

	// add authz keeper
	app.Keepers.Cosmos.Authz = authzkeeper.NewKeeper(
		runtime.NewKVStoreService(app.keys[authzkeeper.StoreKey]),
		cdc,
		bApp.MsgServiceRouter(),
		app.Keepers.Cosmos.Acct,
	)

	app.Keepers.Cosmos.Staking = stakingkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[stakingtypes.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		authority.String(),
		addresscodec.NewBech32Codec(sdk.GetConfig().GetBech32ValidatorAddrPrefix()),
		addresscodec.NewBech32Codec(sdk.GetConfig().GetBech32ConsensusAddrPrefix()),
	)

	app.Keepers.Cosmos.Distr = distrkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[distrtypes.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Cosmos.Staking,
		authtypes.FeeCollectorName,
		authority.String(),
	)

	app.Keepers.Cosmos.Slashing = slashingkeeper.NewKeeper(
		cdc,
		legacyAmino,
		runtime.NewKVStoreService(app.keys[slashingtypes.StoreKey]),
		app.Keepers.Cosmos.Staking,
		authority.String(),
	)

	// register IBC Keeper
	app.Keepers.Cosmos.IBC = ibckeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[ibcexported.StoreKey]),
		app.GetSubspace(ibcexported.ModuleName),
		app.Keepers.Cosmos.Upgrade,
		authority.String(),
	)

	// create evidence keeper with evidence router
	app.Keepers.Cosmos.Evidence = evidencekeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[evidencetypes.StoreKey]),
		app.Keepers.Cosmos.Staking,
		app.Keepers.Cosmos.Slashing,
		addresscodec.NewBech32Codec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		runtime.ProvideCometInfoService(),
	)

	app.Keepers.Cosmos.Mint = mintkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[minttypes.StoreKey]),
		app.Keepers.Cosmos.Staking,
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		authtypes.FeeCollectorName,
		authority.String(),
	)

	// register the proposal types
	govRouter := govtypesv1.NewRouter()
	govRouter.
		AddRoute(
			govtypes.RouterKey,
			govtypesv1.ProposalHandler,
		).
		AddRoute(
			paramproposal.RouterKey,
			params.NewParamChangeProposalHandler(app.Keepers.Cosmos.Params),
		)

	govConfig := govtypes.DefaultConfig()
	// Set the maximum metadata length for government-related configurations to 10,200, deviating from the default value of 256.
	govConfig.MaxMetadataLen = 10200

	app.Keepers.Cosmos.Gov = govkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[govtypes.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Cosmos.Staking,
		app.Keepers.Cosmos.Distr,
		bApp.MsgServiceRouter(),
		govConfig,
		authority.String(),
	)

	app.Keepers.Cosmos.Gov.SetLegacyRouter(govRouter)

	app.Keepers.Cosmos.FeeGrant = feegrantkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[feegrant.StoreKey]),
		app.Keepers.Cosmos.Acct,
	)

	// register Transfer Keepers
	app.Keepers.Cosmos.Transfer = ibctransferkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[ibctransfertypes.StoreKey]),
		app.GetSubspace(ibctransfertypes.ModuleName),
		app.Keepers.Cosmos.IBC.ChannelKeeper,
		app.Keepers.Cosmos.IBC.ChannelKeeper,
		bApp.MsgServiceRouter(),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		authority.String(),
	)

	/// Light client modules
	clientKeeper := app.Keepers.Cosmos.IBC.ClientKeeper
	storeProvider := app.Keepers.Cosmos.IBC.ClientKeeper.GetStoreProvider()
	app.Keepers.Modules.TMLight = ibctm.NewLightClientModule(cdc, storeProvider)

	clientKeeper.AddRoute(ibctm.ModuleName, &app.Keepers.Modules.TMLight)

	app.Keepers.Aura.Oracle = okeeper.NewKeeper(
		cdc,
		app.keys[otypes.StoreKey],
		app.tkeys[otypes.TStoreKey],
		authority.String(),
	)

	app.Keepers.Aura.Bme = bmekeeper.NewKeeper(
		cdc,
		app.keys[bmetypes.StoreKey],
		app.tkeys[bmetypes.TStoreKey],
		app.AC,
		authority.String(),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Aura.Oracle,
	)

	app.Keepers.Aura.Escrow = ekeeper.NewKeeper(
		cdc,
		app.keys[etypes.StoreKey],
		app.AC,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Cosmos.Authz,
		app.Keepers.Aura.Oracle,
		app.Keepers.Aura.Bme,
	)

	app.Keepers.Aura.Market = mkeeper.NewKeeper(
		cdc,
		app.keys[mtypes.StoreKey],
		app.Keepers.Aura.Escrow,
		authority.String(),
	)

	app.Keepers.Aura.Deployment = dkeeper.NewKeeper(
		cdc,
		app.keys[dtypes.StoreKey],
		app.Keepers.Aura.Escrow,
		app.Keepers.Aura.Oracle,
		app.Keepers.Aura.Market,
		app.Keepers.Cosmos.Authz,
		app.Keepers.Cosmos.Bank,
		authority.String(),
	)

	app.Keepers.Aura.Provider = pkeeper.NewKeeper(
		cdc,
		app.keys[ptypes.StoreKey],
	)

	app.Keepers.Aura.Audit = akeeper.NewKeeper(
		cdc,
		app.keys[atypes.StoreKey],
	)

	app.Keepers.Aura.Cert = ckeeper.NewKeeper(
		cdc,
		app.keys[ctypes.StoreKey],
	)

	app.Keepers.Aura.Hold = holdkeeper.NewKeeper(
		cdc,
		app.keys[htypes.StoreKey],
		app.tkeys[htypes.TStoreKey],
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		app.Keepers.Cosmos.Distr,
		authority.String(),
	)

	// Keep transfers out of frozen wallets: distribution payouts to them are
	// redirected into the hold module account, other module payouts (except
	// IBC transfer's) are delivered, and any other transfer is rejected. The
	// bank keepers given to staking and distribution share this restriction
	// chain.
	app.Keepers.Cosmos.Bank.AppendSendRestriction(app.Keepers.Aura.Hold.SendRestriction)

	// While ACT sends are disabled, accounts may send ACT only to the
	// addresses in bme's act_dest param, escrow and bme by default. Bank
	// checks the send-enabled flag only in MsgSend and MsgMultiSend, so
	// distribution deposits and fees would otherwise carry ACT between
	// accounts. Payouts from module accounts always go through.
	app.Keepers.Cosmos.Bank.AppendSendRestriction(app.Keepers.Aura.Bme.SendRestriction)

	app.Keepers.Aura.Identity = newIdentityKeeper(app, cdc, authority.String())
	app.Keepers.Aura.Service = newServiceKeeper(app, cdc, authority.String())
	app.Keepers.Aura.Identity.AddHolder(app.Keepers.Aura.Service)
	app.Keepers.Aura.Identity.AddTransferGuard(app.Keepers.Aura.Service)
	app.Keepers.Aura.Identity.AddFundsHolder(app.Keepers.Aura.Service)
	app.registerHostingAccount(cdc, bApp.MsgServiceRouter())
	// The policy keeper resolves the bucket_ref of each BUCKET target through the xs3 keeper (PL-24), so xs3 is
	// built first; the holder, guard and hook registrations below keep their order, which the identity
	// keeper walks.
	app.Keepers.Aura.Xs3 = newXs3Keeper(app, cdc, authority.String())
	app.Keepers.Aura.Policy = newPolicyKeeper(app, cdc)
	app.Keepers.Aura.Identity.AddHolder(app.Keepers.Aura.Policy)
	app.Keepers.Aura.Secret = newSecretKeeper(app, cdc, authority.String())
	app.Keepers.Aura.Service.AddServiceHolder(app.Keepers.Aura.Secret)
	app.Keepers.Aura.Identity.AddHolder(app.Keepers.Aura.Xs3)
	app.Keepers.Aura.Identity.AddTransferGuard(app.Keepers.Aura.Xs3)
	app.Keepers.Aura.Identity.AddTransferHook(app.Keepers.Aura.Xs3)
	app.Keepers.Aura.Identity.AddFundsHolder(app.Keepers.Aura.Xs3)
	// Pricing is a holder of services (PR-7, SV-52) and has the validators of the kinds xobs and xmcp
	// itself; the xai module validates the meters of the two XAI kinds and the xjobs module those of the
	// two XJobs kinds (PR-8).
	app.Keepers.Aura.Pricing = newPricingKeeper(app, cdc, authority.String())
	app.Keepers.Aura.Service.AddServiceHolder(app.Keepers.Aura.Pricing)
	app.Keepers.Aura.Xai = newXaiKeeper(app, cdc, authority.String())
	app.Keepers.Aura.Pricing.AddMeterValidator([]string{servicev1.KindXaiPublic, servicev1.KindXaiConfidential}, app.Keepers.Aura.Xai)
	app.Keepers.Aura.Xjobs = newXjobsKeeper(app, cdc, authority.String())
	app.Keepers.Aura.Pricing.AddMeterValidator([]string{servicev1.KindXjobsPublic, servicev1.KindXjobsConfidential}, app.Keepers.Aura.Xjobs)
	// Budget is a holder of identities (ID-35) and of services (SV-52), and the hook of the deletion of
	// both (ID-83, SV-54): an organization with a budget and a subject with gateways cannot be deleted,
	// and a subject that is stopped or stale takes its attachment with it (BU-34). It reads
	// settlement_denom of pricing (BU-5). The decorator ante plans the charges, the hook of the hosting
	// exec measures the money around each inner message of a charged MsgHostingExec, and the post handler
	// calls its Charge with the sum of the falls (BU-30, BU-31).
	app.Keepers.Aura.Budget = newBudgetKeeper(app, cdc)
	app.Keepers.Aura.Identity.AddHolder(app.Keepers.Aura.Budget)
	app.Keepers.Aura.Identity.AddIdentityDeleteHook(app.Keepers.Aura.Budget)
	app.Keepers.Aura.Service.AddServiceHolder(app.Keepers.Aura.Budget)
	app.Keepers.Aura.Service.AddServiceDeleteHook(app.Keepers.Aura.Budget)

	// A hosting account takes only settlement_denom and the staking denomination (ID-73). The restriction
	// asks the identity keeper, so it joins the chain after the keepers it asks exist.
	app.Keepers.Cosmos.Bank.AppendSendRestriction(NewHostingRestriction(
		app.Keepers.Aura.Identity,
		hostingDenominations{budget: app.Keepers.Aura.Budget, staking: app.Keepers.Cosmos.Staking},
		app.Keepers.Cosmos.Acct,
	).SendRestriction)

	app.Keepers.Aura.Wasm = wkeeper.NewKeeper(
		cdc,
		app.keys[wtypes.StoreKey],
		authority.String(),
	)

	wOpts := make([]wasmkeeper.Option, 0, len(wasmOpts)+2)

	wOpts = append(wOpts, wasmkeeper.WithMessageHandlerDecorator(
		app.Keepers.Aura.Wasm.NewMsgFilterDecorator(),
	))

	// Add custom query plugin for Aura-specific queries from CosmWasm contracts.
	// This enables contracts to query oracle module parameters using AuraQuery::OracleParams.
	wOpts = append(wOpts, wasmkeeper.WithQueryPlugins(&wasmkeeper.QueryPlugins{
		Custom: wasmbindings.CustomQuerier(app.Keepers.Aura.Oracle),
	}))

	wOpts = append(wOpts, wasmOpts...)

	// The last arguments can contain custom message handlers and custom query handlers
	// if we want to allow any custom callbacks
	wasmCapabilities := wasmkeeper.BuiltInCapabilities()
	wasmCapabilities = append(wasmCapabilities, "aura")

	wasmKeeper := wasmkeeper.NewKeeper(
		cdc,
		runtime.NewKVStoreService(app.keys[wasmtypes.StoreKey]),
		app.Keepers.Cosmos.Acct,
		app.Keepers.Cosmos.Bank,
		*app.Keepers.Cosmos.Staking,
		distrkeeper.NewQuerier(app.Keepers.Cosmos.Distr),
		app.Keepers.Cosmos.IBC.ChannelKeeper,
		app.Keepers.Cosmos.IBC.ChannelKeeper,
		app.Keepers.Cosmos.IBC.ChannelKeeperV2,
		app.Keepers.Cosmos.Transfer,
		bApp.MsgServiceRouter(),
		bApp.GRPCQueryRouter(),
		wasmDir,
		wasmConfig,
		wasmVMConfig,
		wasmCapabilities,
		authority.String(),
		wOpts...,
	)
	app.Keepers.Cosmos.Wasm = &wasmKeeper

	// Create fee enabled wasm ibc Stack
	wasmStackIBCHandler := wasm.NewIBCHandler(app.Keepers.Cosmos.Wasm, app.Keepers.Cosmos.IBC.ChannelKeeper, app.Keepers.Cosmos.Transfer, app.Keepers.Cosmos.IBC.ChannelKeeper)

	transferIBCModule := transfer.NewIBCModule(app.Keepers.Cosmos.Transfer)

	// Create static IBC router, add transfer route, then set and seal it
	ibcRouter := porttypes.NewRouter()
	ibcRouter.AddRoute(ibctransfertypes.ModuleName, transferIBCModule)
	ibcRouter.AddRoute(wasmtypes.ModuleName, wasmStackIBCHandler)

	app.Keepers.Cosmos.IBC.SetRouter(ibcRouter)

	ibcRouterV2 := ibcapi.NewRouter()
	ibcRouterV2 = ibcRouterV2.
		AddRoute(ibctransfertypes.PortID, transferv2.NewIBCModule(app.Keepers.Cosmos.Transfer)).
		AddPrefixRoute(wasmkeeper.PortIDPrefixV2, wasmkeeper.NewIBC2Handler(app.Keepers.Cosmos.Wasm))

	app.Keepers.Cosmos.IBC.SetRouterV2(ibcRouterV2)
}

func (app *App) SetupHooks() {
	// register the staking hooks
	app.Keepers.Cosmos.Staking.SetHooks(
		stakingtypes.NewMultiStakingHooks(
			app.Keepers.Cosmos.Distr.Hooks(),
			app.Keepers.Cosmos.Slashing.Hooks(),
		),
	)
	app.Keepers.Cosmos.Gov.SetHooks(
		govtypes.NewMultiGovHooks(
		// insert governance hooks receivers here
		),
	)

	hook := mhooks.New(
		app.Keepers.Aura.Deployment,
		app.Keepers.Aura.Market,
	)

	app.Keepers.Aura.Escrow.SetDepositParams(app.Keepers.Aura.Deployment)
	app.Keepers.Aura.Escrow.AddOnAccountClosedHook(hook.OnEscrowAccountClosed)
	app.Keepers.Aura.Escrow.AddOnPaymentClosedHook(hook.OnEscrowPaymentClosed)
	app.Keepers.Aura.Escrow.AddOnPaymentClosedHook(xs3PaymentHook(app.Keepers.Aura.Xs3))

	app.Keepers.Aura.Epochs.SetHooks(epochstypes.NewMultiEpochHooks(
		okeeper.EpochHooksFor(app.Keepers.Aura.Oracle),
	))
}

// initParamsKeeper init params keeper and its subspaces
func initParamsKeeper(appCodec codec.BinaryCodec, legacyAmino *codec.LegacyAmino, key, tkey storetypes.StoreKey) paramskeeper.Keeper { // nolint: staticcheck
	paramsKeeper := paramskeeper.NewKeeper(appCodec, legacyAmino, key, tkey) // nolint: staticcheck

	ibctable := ibcclienttypes.ParamKeyTable()
	ibctable.RegisterParamSet(&ibcconnectiontypes.Params{})

	paramsKeeper.Subspace(authtypes.ModuleName).WithKeyTable(authtypes.ParamKeyTable())         // nolint: staticcheck
	paramsKeeper.Subspace(banktypes.ModuleName).WithKeyTable(banktypes.ParamKeyTable())         // nolint: staticcheck // SA1019
	paramsKeeper.Subspace(stakingtypes.ModuleName).WithKeyTable(stakingtypes.ParamKeyTable())   // nolint: staticcheck // SA1019
	paramsKeeper.Subspace(distrtypes.ModuleName).WithKeyTable(distrtypes.ParamKeyTable())       // nolint: staticcheck // SA1019
	paramsKeeper.Subspace(slashingtypes.ModuleName).WithKeyTable(slashingtypes.ParamKeyTable()) // nolint: staticcheck // SA1019
	paramsKeeper.Subspace(govtypes.ModuleName).WithKeyTable(govv1.ParamKeyTable())              // nolint: staticcheck // SA1019
	paramsKeeper.Subspace(crisistypes.ModuleName).WithKeyTable(crisistypes.ParamKeyTable())     // nolint: staticcheck // SA1019
	paramsKeeper.Subspace(ibctransfertypes.ModuleName).WithKeyTable(ibctransfertypes.ParamKeyTable())
	paramsKeeper.Subspace(ibcexported.ModuleName).WithKeyTable(ibctable)

	// aura params subspaces
	paramsKeeper.Subspace(dtypes.ModuleName).WithKeyTable(dvbeta.ParamKeyTable())
	paramsKeeper.Subspace(mtypes.ModuleName).WithKeyTable(mvbeta.ParamKeyTable())

	return paramsKeeper
}

func kvStoreKeys() []string {
	keys := []string{
		consensusparamtypes.StoreKey,
		authtypes.StoreKey,
		feegrant.StoreKey,
		authzkeeper.StoreKey,
		banktypes.StoreKey,
		stakingtypes.StoreKey,
		minttypes.StoreKey,
		distrtypes.StoreKey,
		slashingtypes.StoreKey,
		govtypes.StoreKey,
		paramstypes.StoreKey,
		ibcexported.StoreKey,
		upgradetypes.StoreKey,
		evidencetypes.StoreKey,
		ibctransfertypes.StoreKey,
		// wasm after ibc transfer
		wasmtypes.StoreKey,
		epochstypes.StoreKey,
		etypes.StoreKey,
		dtypes.StoreKey,
		mtypes.StoreKey,
		ptypes.StoreKey,
		atypes.StoreKey,
		ctypes.StoreKey,
		awasm.StoreKey,
		otypes.StoreKey,
		bmetypes.StoreKey,
		sinktypes.StoreKey,
		hold.StoreKey,
		identityv1.StoreKey,
		servicev1.StoreKey,
		policyv1.StoreKey,
		secretv1.StoreKey,
		xs3v1.StoreKey,
		pricingv1.StoreKey,
		xaiv1.StoreKey,
		xjobsv1.StoreKey,
		budgetv1.StoreKey,
	}

	return keys
}

func transientStoreKeys() []string {
	return []string{
		paramstypes.TStoreKey,
		sinktypes.TStoreKey,
		bmetypes.TStoreKey,
		otypes.TStoreKey,
		hold.TStoreKey,
	}
}

func memStoreKeys() []string {
	return []string{}
}

// FindStructField if an interface is either a struct or a pointer to a struct
// and has the defined member field, if error is nil, the given
// fieldName exists and is accessible with reflect.
func FindStructField[C any](obj interface{}, fieldName string) (C, error) {
	if fieldName == "" {
		return *new(C), ErrEmptyFieldName
	}
	rValue := reflect.ValueOf(obj)

	if rValue.Type().Kind() != reflect.Pointer {
		pValue := reflect.New(reflect.TypeOf(obj))
		pValue.Elem().Set(rValue)
		rValue = pValue
	}

	field := rValue.Elem().FieldByName(fieldName)
	if !field.IsValid() {
		return *new(C), fmt.Errorf("interface `%s` does not have the field `%s`",
			rValue.Type(),
			fieldName)
	}

	res, valid := field.Interface().(C)
	if !valid {
		return *new(C), fmt.Errorf(
			"object's `%s` expected type `%s` does not match actual `%s`",
			fieldName,
			reflect.TypeOf(*new(C)), field.Type().String())
	}

	return res, nil
}
