package app_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
)

// ID-73: the hosting account takes only settlement_denom and the staking denomination, whoever sends and
// whichever way the coins go (a bank send, a module payout); every other recipient takes any denomination.
func TestID73_TheHostingAccountAcceptsOnlyTwoDenominations(t *testing.T) {
	c := newSpendChain(t)

	bond, err := c.app.Keepers.Cosmos.Staking.BondDenom(c.ctx())
	require.NoError(t, err)
	require.NotEqual(t, settlement, bond)

	stranger := sdk.AccAddress(newKey("stranger").PubKey().Address())
	foreign := sdk.NewInt64Coin("ufoo", 5)
	require.NoError(t, fund(c.ctx(), c.app, stranger, sdk.NewCoins(sdk.NewInt64Coin("ufoo", 10), sdk.NewInt64Coin(bond, 5), sdk.NewInt64Coin(settlement, 5))))

	bank := c.app.Keepers.Cosmos.Bank
	send := func(to sdk.AccAddress, coins ...sdk.Coin) error {
		return bank.SendCoins(c.ctx(), stranger, to, sdk.NewCoins(coins...))
	}

	require.ErrorIs(t, send(c.acme.hosted, foreign), identityv1.ErrDenomNotAccepted)
	require.ErrorIs(t, send(c.acme.hosted, foreign, sdk.NewInt64Coin(settlement, 1)), identityv1.ErrDenomNotAccepted, "one foreign coin is enough")
	require.ErrorIs(t, bank.SendCoinsFromModuleToAccount(c.ctx(), "mint", c.acme.hosted, sdk.NewCoins(foreign)), identityv1.ErrDenomNotAccepted, "also from a module")

	require.NoError(t, send(c.acme.hosted, sdk.NewInt64Coin(settlement, 2)))
	require.NoError(t, send(c.acme.hosted, sdk.NewInt64Coin(bond, 2)))
	require.NoError(t, send(c.acme.hosted, sdk.NewInt64Coin(bond, 1), sdk.NewInt64Coin(settlement, 1)))

	// The same coins go to the control key and to a stranger without a refusal.
	require.NoError(t, send(c.acme.addr, foreign))
	require.NoError(t, send(sdk.AccAddress(newKey("other").PubKey().Address()), foreign))

	// A transaction through the whole pipeline: MsgSend of a foreign denomination to the account fails.
	msg := banktypes.NewMsgSend(stranger, c.acme.hosted, sdk.NewCoins(foreign))
	require.Error(t, c.handle(msg))
}

// ID-73, ID-34: the hosting account of a tombstone takes no denomination, uakt and settlement_denom included,
// and a deletion still works: the account has no balance then.
func TestID73_TheHostingAccountOfATombstoneTakesNothing(t *testing.T) {
	s := newHostingSetup(t)

	bond, err := s.app.Keepers.Cosmos.Staking.BondDenom(s.ctx)
	require.NoError(t, err)

	require.NoError(t, fund(s.ctx, s.app, strangerAddress, sdk.NewCoins(sdk.NewInt64Coin(bond, 5), sdk.NewInt64Coin(settlement, 5))))

	bank := s.app.Keepers.Cosmos.Bank
	for _, denom := range []string{bond, settlement} {
		require.NoError(t, bank.SendCoins(s.ctx, strangerAddress, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(denom, 1))), "alive: %s", denom)
	}

	require.NoError(t, bank.SendCoins(s.ctx, s.hosted, strangerAddress, bank.GetAllBalances(s.ctx, s.hosted)))
	require.NoError(t, s.delete())
	require.True(t, bank.GetAllBalances(s.ctx, s.hosted).IsZero())

	for _, denom := range []string{bond, settlement} {
		require.ErrorIs(t, bank.SendCoins(s.ctx, strangerAddress, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(denom, 1))), identityv1.ErrIdentityDeleted, denom)
	}
}
