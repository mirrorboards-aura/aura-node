package state

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/runtime"
	epochstypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/epochs/v1beta1"
	sinktypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/sink/v1"
	"github.com/stretchr/testify/mock"

	"cosmossdk.io/store"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"

	atypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/audit/v1"
	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	dtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	emodule "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/module"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	oracletypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/oracle/v2"
	ptypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/provider/v1beta4"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	"github.com/mirrorboards-aura/aura-node/app"
	emocks "github.com/mirrorboards-aura/aura-node/testutil/cosmos/mocks"
	oracletestutil "github.com/mirrorboards-aura/aura-node/testutil/oracle"
	akeeper "github.com/mirrorboards-aura/aura-node/x/audit/keeper"
	bmekeeper "github.com/mirrorboards-aura/aura-node/x/bme/keeper"
	dkeeper "github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
	epochskeeper "github.com/mirrorboards-aura/aura-node/x/epochs/keeper"
	ekeeper "github.com/mirrorboards-aura/aura-node/x/escrow/keeper"
	mhooks "github.com/mirrorboards-aura/aura-node/x/market/hooks"
	mkeeper "github.com/mirrorboards-aura/aura-node/x/market/keeper"
	oraclekeeper "github.com/mirrorboards-aura/aura-node/x/oracle/keeper"
	pkeeper "github.com/mirrorboards-aura/aura-node/x/provider/keeper"
	skeeper "github.com/mirrorboards-aura/aura-node/x/sink/keeper"
)

// TestSuite encapsulates a functional Aura nodes data stores for
// ephemeral testing.
type TestSuite struct {
	t           testing.TB
	ms          store.CommitMultiStore
	ctx         sdk.Context
	app         *app.AuraApp
	keepers     Keepers
	priceFeeder *oracletestutil.PriceFeeder
}

type Keepers struct {
	Account    *emocks.AccountKeeper
	Audit      akeeper.IKeeper
	Authz      *emocks.AuthzKeeper
	Bank       *emocks.BankKeeper
	Epochs     epochskeeper.Keeper
	BME        bmekeeper.Keeper
	Deployment dkeeper.IKeeper
	Escrow     ekeeper.Keeper
	Market     mkeeper.IKeeper
	Oracle     oraclekeeper.Keeper
	Provider   pkeeper.IKeeper
	Sink       skeeper.Keeper
}

// SetupTestSuite provides toolkit for accessing stores and keepers
// for complex data interactions.
func SetupTestSuite(t testing.TB) *TestSuite {
	return SetupTestSuiteWithKeepers(t, Keepers{})
}

func SetupTestSuiteWithKeepers(t testing.TB, keepers Keepers) *TestSuite {
	dir, err := os.MkdirTemp("", "aurad-test-home")
	if err != nil {
		panic(fmt.Sprintf("failed creating temporary directory: %v", err))
	}

	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})

	if keepers.Bank == nil {
		bkeeper := &emocks.BankKeeper{}
		// do not set bank mock during suite setup, each test must set them manually
		// to make sure escrow balance values are tracked correctly

		bkeeper.
			On("SpendableCoin", mock.Anything, mock.Anything, mock.MatchedBy(func(denom string) bool {
				matched := denom == sdkutil.DenomUakt || denom == sdkutil.DenomUact
				return matched
			})).
			Return(func(_ context.Context, _ sdk.AccAddress, denom string) sdk.Coin {
				if denom == sdkutil.DenomUakt {
					return sdk.NewInt64Coin(sdkutil.DenomUakt, 10000000)
				}
				return sdk.NewInt64Coin("uact", 1800000)
			})

		// Mock GetSupply for BME collateral ratio checks
		bkeeper.
			On("GetSupply", mock.Anything, mock.MatchedBy(func(denom string) bool {
				return denom == sdkutil.DenomUakt || denom == sdkutil.DenomUact
			})).
			Return(func(ctx context.Context, denom string) sdk.Coin {
				if denom == sdkutil.DenomUakt {
					return sdk.NewInt64Coin(sdkutil.DenomUakt, 1000000000000) // 1T uakt total supply
				}
				// For CR calculation: CR = (BME_uakt_balance * swap_rate) / total_uact_supply
				// Target CR > 100% for tests: (600B * 3.0) / 1.8T = 1800B / 1800B = 1.0 = 100%
				return sdk.NewInt64Coin(sdkutil.DenomUact, 1800000000000) // 1.8T uact total supply
			})

		// Mock GetBalance for BME module account balance checks
		bkeeper.
			On("GetBalance", mock.Anything, mock.Anything, mock.MatchedBy(func(denom string) bool {
				return denom == sdkutil.DenomUakt || denom == sdkutil.DenomUact
			})).
			Return(func(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin {
				if denom == sdkutil.DenomUakt {
					// BME module should have enough uakt to maintain healthy CR
					return sdk.NewInt64Coin(sdkutil.DenomUakt, 600000000000) // 600B uakt in BME module
				}
				return sdk.NewInt64Coin(sdkutil.DenomUact, 100000000000) // 100B uact in BME module
			})

		keepers.Bank = bkeeper
	}

	if keepers.Authz == nil {
		keeper := &emocks.AuthzKeeper{}

		keepers.Authz = keeper
	}

	if keepers.Account == nil {
		akeeper := &emocks.AccountKeeper{}

		// Mock GetModuleAddress to return deterministic addresses for module accounts
		akeeper.
			On("GetModuleAddress", mock.Anything).
			Return(func(moduleName string) sdk.AccAddress {
				// Generate deterministic module addresses based on module name
				return authtypes.NewModuleAddress(moduleName)
			})

		keepers.Account = akeeper
	}

	app := app.Setup(
		app.WithCheckTx(false),
		app.WithHome(dir),
		app.WithGenesis(app.GenesisStateWithValSet),
	)

	ctx := app.NewContext(false)
	cdc := app.AppCodec()

	vals, err := app.Keepers.Cosmos.Staking.GetAllValidators(ctx)
	if err != nil {
		t.Fatal(err.Error())
	}

	// Manually set validator signing info, otherwise we panic
	for _, val := range vals {
		consAddr, _ := val.GetConsAddr()
		signingInfo := slashingtypes.NewValidatorSigningInfo(
			consAddr,
			0,
			ctx.BlockHeight(),
			time.Unix(0, 0),
			false,
			0,
		)
		err = app.Keepers.Cosmos.Slashing.SetValidatorSigningInfo(ctx, consAddr, signingInfo)
		if err != nil {
			t.Fatal(err.Error())
		}
	}

	if keepers.Audit == nil {
		keepers.Audit = akeeper.NewKeeper(cdc, app.GetKey(atypes.StoreKey))
	}

	if keepers.Epochs == nil {
		keepers.Epochs = epochskeeper.NewKeeper(cdc, runtime.NewKVStoreService(app.GetKey(epochstypes.StoreKey)))
	}

	if keepers.Oracle == nil {
		keepers.Oracle = oraclekeeper.NewKeeper(cdc, app.GetKey(oracletypes.StoreKey), app.GetTKey(oracletypes.TStoreKey), authtypes.NewModuleAddress(govtypes.ModuleName).String())
	}

	if keepers.BME == nil {
		keepers.BME = bmekeeper.NewKeeper(
			cdc,
			app.GetKey(bmetypes.StoreKey),
			app.GetTKey(bmetypes.TStoreKey),
			app.AC,
			authtypes.NewModuleAddress(govtypes.ModuleName).String(),
			keepers.Account,
			keepers.Bank,
			keepers.Oracle)
	}

	if keepers.Escrow == nil {
		keepers.Escrow = ekeeper.NewKeeper(cdc, app.GetKey(emodule.StoreKey), app.AC, keepers.Bank, keepers.Authz, keepers.Oracle, keepers.BME)
	}

	if keepers.Market == nil {
		keepers.Market = mkeeper.NewKeeper(cdc, app.GetKey(mv1.StoreKey), keepers.Escrow, authtypes.NewModuleAddress(govtypes.ModuleName).String())
	}

	if keepers.Deployment == nil {
		keepers.Deployment = dkeeper.NewKeeper(
			cdc,
			app.GetKey(dtypes.StoreKey),
			keepers.Escrow,
			keepers.Oracle,
			keepers.Market,
			keepers.Authz,
			keepers.Bank,
			authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		)
	}
	keepers.Escrow.SetDepositParams(keepers.Deployment)

	if keepers.Provider == nil {
		keepers.Provider = pkeeper.NewKeeper(cdc, app.GetKey(ptypes.StoreKey))
	}

	if keepers.Sink == nil {
		keepers.Sink = skeeper.NewKeeper(
			cdc,
			app.GetKey(sinktypes.StoreKey),
			app.GetTKey(sinktypes.TStoreKey),
			keepers.Account,
			keepers.Bank,
			keepers.Epochs,
			authtypes.NewModuleAddress(govtypes.ModuleName).String(),
		)
	}

	hook := mhooks.New(keepers.Deployment, keepers.Market)

	keepers.Escrow.AddOnAccountClosedHook(hook.OnEscrowAccountClosed)
	keepers.Escrow.AddOnPaymentClosedHook(hook.OnEscrowPaymentClosed)

	// Initialize price feeder for oracle testing
	priceFeeder, err := oracletestutil.SetupPriceFeeder(ctx, keepers.Oracle)
	if err != nil {
		t.Fatal("failed to setup price feeder:", err)
	}

	// Feed initial prices (AKT/USD = $3.00)
	if err := priceFeeder.FeedPrices(ctx); err != nil {
		t.Fatal("failed to feed initial prices:", err)
	}

	return &TestSuite{
		t:           t,
		app:         app,
		ctx:         ctx,
		keepers:     keepers,
		priceFeeder: priceFeeder,
	}
}

func (ts *TestSuite) PrepareMocks(fn func(ts *TestSuite)) {
	fn(ts)
}

func (ts *TestSuite) App() *app.AuraApp {
	return ts.app
}

// SetBlockHeight provides arbitrarily setting the chain's block height.
func (ts *TestSuite) SetBlockHeight(height int64) {
	ts.ctx = ts.ctx.WithBlockHeight(height)
}

// Store provides access to the underlying KVStore
func (ts *TestSuite) Store() store.CommitMultiStore {
	return ts.ms
}

// Context of the current mempool
func (ts *TestSuite) Context() sdk.Context {
	return ts.ctx
}

// AuditKeeper key store
func (ts *TestSuite) AuditKeeper() akeeper.IKeeper {
	return ts.keepers.Audit
}

// EscrowKeeper key store
func (ts *TestSuite) EscrowKeeper() ekeeper.Keeper {
	return ts.keepers.Escrow
}

// MarketKeeper key store
func (ts *TestSuite) MarketKeeper() mkeeper.IKeeper {
	return ts.keepers.Market
}

// DeploymentKeeper key store
func (ts *TestSuite) DeploymentKeeper() dkeeper.IKeeper {
	return ts.keepers.Deployment
}

// ProviderKeeper key store
func (ts *TestSuite) ProviderKeeper() pkeeper.IKeeper {
	return ts.keepers.Provider
}

// BankKeeper key store
func (ts *TestSuite) BankKeeper() *emocks.BankKeeper {
	return ts.keepers.Bank
}

// AuthzKeeper key store
func (ts *TestSuite) AuthzKeeper() *emocks.AuthzKeeper {
	return ts.keepers.Authz
}

// OracleKeeper key store
func (ts *TestSuite) OracleKeeper() oraclekeeper.Keeper {
	return ts.keepers.Oracle
}

// PriceFeeder returns the oracle price feeder for testing
func (ts *TestSuite) PriceFeeder() *oracletestutil.PriceFeeder {
	return ts.priceFeeder
}

// BmeKeeper key store
func (ts *TestSuite) BmeKeeper() bmekeeper.Keeper {
	return ts.keepers.BME
}

func (ts *TestSuite) SinkKeeper() skeeper.Keeper {
	return ts.keepers.Sink
}

// MockBMEForDeposit mocks bank operations for depositing funds into escrow.
// Deposits go directly to the escrow module account via SendCoinsFromAccountToModule.
func (ts *TestSuite) MockBMEForDeposit(from sdk.AccAddress, depositCoin sdk.Coin) {
	if ts.keepers.Bank == nil {
		return
	}

	ts.keepers.Bank.
		On("SendCoinsFromAccountToModule", mock.Anything, from, emodule.ModuleName, sdk.NewCoins(depositCoin)).
		Return(nil).Once()
}
