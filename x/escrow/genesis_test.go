package escrow_test

import (
	"fmt"
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	eid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	emodule "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/module"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	types "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"

	"github.com/mirrorboards-aura/aura-node/x/escrow"
	"github.com/mirrorboards-aura/aura-node/x/escrow/keeper"
)

func address(seed string) string {
	return sdk.AccAddress(secp256k1.GenPrivKeyFromSecret([]byte(seed)).PubKey().Address()).String()
}

func entry(owner string, source deposit.Source, denom string) etypes.Depositor {
	return etypes.Depositor{Owner: owner, Height: 1, Source: source, Balance: sdk.NewDecCoin(denom, sdkmath.NewInt(1))}
}

// genesisWith is a genesis of one open account of the owner with the entries.
func genesisWith(owner string, entries ...etypes.Depositor) *types.GenesisState {
	return &types.GenesisState{Accounts: etypes.Accounts{{
		ID:    eid.Account{Scope: eid.ScopeDeployment, XID: owner + "/1"},
		State: etypes.AccountState{Owner: owner, State: etypes.StateOpen, Deposits: entries},
	}}}
}

// thirds are n entries of n third parties from their balance in uact.
func thirds(n int) []etypes.Depositor {
	entries := make([]etypes.Depositor, n)
	for i := range entries {
		entries[i] = entry(address(fmt.Sprintf("third-%d", i)), deposit.SourceBalance, "uact")
	}

	return entries
}

func TestValidateGenesis_EntriesAtTheCap(t *testing.T) {
	owner := address("owner")

	// The owner's balance entries are outside the cap: uact and uakt beside exactly MaxDepositEntries others.
	entries := append([]etypes.Depositor{entry(owner, deposit.SourceBalance, "uact"), entry(owner, deposit.SourceBalance, "uakt")}, thirds(keeper.MaxDepositEntries)...)
	require.NoError(t, escrow.ValidateGenesis(genesisWith(owner, entries...)))
}

func TestValidateGenesis_RefusesMoreThanTheCap(t *testing.T) {
	owner := address("owner")

	entries := append([]etypes.Depositor{entry(owner, deposit.SourceBalance, "uact")}, thirds(keeper.MaxDepositEntries+1)...)
	err := escrow.ValidateGenesis(genesisWith(owner, entries...))
	require.ErrorIs(t, err, emodule.ErrInvalidDeposit)
	require.ErrorContains(t, err, owner+"/1", "the error names the account")
}

func TestValidateGenesis_RefusesTwoEntriesWithTheSameKey(t *testing.T) {
	owner, third := address("owner"), address("third")

	for name, entries := range map[string][]etypes.Depositor{
		"owner":       {entry(owner, deposit.SourceBalance, "uact"), entry(owner, deposit.SourceBalance, "uact")},
		"third party": {entry(owner, deposit.SourceBalance, "uact"), entry(third, deposit.SourceBalance, "uact"), entry(third, deposit.SourceBalance, "uact")},
		"granter":     {entry(third, deposit.SourceGrant, "uact"), entry(third, deposit.SourceGrant, "uact")},
	} {
		err := escrow.ValidateGenesis(genesisWith(owner, entries...))
		require.ErrorIs(t, err, emodule.ErrInvalidDeposit, name)
		require.ErrorContains(t, err, owner+"/1", name)
	}

	// The same depositor from another source or in another denomination is another entry.
	require.NoError(t, escrow.ValidateGenesis(genesisWith(owner,
		entry(third, deposit.SourceBalance, "uact"), entry(third, deposit.SourceGrant, "uact"), entry(third, deposit.SourceBalance, "uakt"))))
}
