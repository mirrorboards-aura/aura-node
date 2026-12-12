package app_test

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	escrowid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	emodule "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/module"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	aura "github.com/mirrorboards-aura/aura-node/app"
	"github.com/mirrorboards-aura/aura-node/x/escrow"
)

// The escrow account of a bid, once closed, is exported with the escrow genesis. InitGenesis saves
// it through the same path that calls the hooks of closed accounts, and panics when a hook fails.
func TestEscrowGenesis_ClosedAccountOfBidImports(t *testing.T) {
	source := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	ctx := source.NewContext(false)

	provider := sdk.AccAddress([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})
	owner := sdk.AccAddress([]byte{8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8})
	bid := escrowid.Account{Scope: escrowid.ScopeBid, XID: owner.String() + "/1/1/1/" + provider.String()}
	coin := sdk.NewCoin(sdkutil.DenomUact, sdkmath.NewInt(1000))

	require.NoError(t, fund(ctx, source, provider, sdk.NewCoins(coin)))
	require.NoError(t, source.Keepers.Aura.Escrow.AccountCreate(ctx, bid, provider, []etypes.Depositor{{
		Owner: provider.String(), Height: ctx.BlockHeight(), Source: deposit.SourceBalance, Balance: sdk.NewDecCoinFromCoin(coin),
	}}))
	require.NoError(t, source.Keepers.Aura.Escrow.AccountClose(ctx, bid))

	exported := escrow.ExportGenesis(ctx, source.Keepers.Aura.Escrow)
	require.Len(t, exported.Accounts, 1)
	require.Equal(t, etypes.StateClosed, exported.Accounts[0].State.State)
	require.NoError(t, escrow.ValidateGenesis(exported))

	var restored *aura.AuraApp
	require.NotPanics(t, func() {
		restored = aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(func(cdc codec.Codec) aura.GenesisState {
			state := aura.GenesisStateWithValSet(cdc)
			state[emodule.ModuleName] = cdc.MustMarshalJSON(exported)

			return state
		}))
	})

	account, err := restored.Keepers.Aura.Escrow.GetAccount(restored.NewContext(false), bid)
	require.NoError(t, err)
	require.Equal(t, etypes.StateClosed, account.State.State)
}

// A genesis state that holds a closed account of a bid built by hand, as a state of another chain or
// of an older version would, imports the same way: no AccountClose runs, so only the hook of the
// import itself decides.
func TestEscrowGenesis_HandBuiltClosedAccountOfBidImports(t *testing.T) {
	provider := sdk.AccAddress([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})
	owner := sdk.AccAddress([]byte{8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8})
	bid := escrowid.Account{Scope: escrowid.ScopeBid, XID: owner.String() + "/1/1/1/" + provider.String()}

	genesis := &escrowv1.GenesisState{Accounts: []etypes.Account{{
		ID:    bid,
		State: etypes.AccountState{Owner: provider.String(), State: etypes.StateClosed, SettledAt: 1},
	}}}
	require.NoError(t, escrow.ValidateGenesis(genesis))

	var restored *aura.AuraApp
	require.NotPanics(t, func() {
		restored = aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(func(cdc codec.Codec) aura.GenesisState {
			state := aura.GenesisStateWithValSet(cdc)
			state[emodule.ModuleName] = cdc.MustMarshalJSON(genesis)

			return state
		}))
	})

	account, err := restored.Keepers.Aura.Escrow.GetAccount(restored.NewContext(false), bid)
	require.NoError(t, err)
	require.Equal(t, etypes.StateClosed, account.State.State)
}
