package app_test

import (
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
)

// slashRedelegationPaying sets up a delegator whose withdraw address is to (MsgSetWithdrawAddress), lets
// the genesis validator earn rewards in the given coins (the pool of the validator, as
// MsgDepositValidatorRewardsPool fills it) and calls SlashRedelegation, which the BeginBlocker of
// x/slashing and of x/evidence call through Slash for a redelegation of the delegator. The slash pays
// the rewards of the delegator to the withdraw address from the distribution module account.
func slashRedelegationPaying(t *testing.T, c *spendChain, to sdk.AccAddress, rewards sdk.Coins) error {
	t.Helper()

	ctx := c.ctx()
	staking := c.app.Keepers.Cosmos.Staking

	bond, err := staking.BondDenom(ctx)
	require.NoError(t, err)

	vals, err := staking.GetAllValidators(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, vals)

	operator, err := sdk.ValAddressFromBech32(vals[0].GetOperator())
	require.NoError(t, err)

	delegator := sdk.AccAddress(newKey("delegator").PubKey().Address())
	require.NoError(t, fund(ctx, c.app, delegator, sdk.NewCoins(sdk.NewInt64Coin(bond, 1_000_000))))
	c.mustHandle(distrtypes.NewMsgSetWithdrawAddress(delegator, to))
	c.mustHandle(stakingtypes.NewMsgDelegate(delegator.String(), vals[0].GetOperator(), sdk.NewInt64Coin(bond, 1_000_000)))

	// A delegation earns nothing in the block in which it starts.
	ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 1)

	bank := c.app.Keepers.Cosmos.Bank
	require.NoError(t, bank.MintCoins(ctx, "mint", rewards))
	require.NoError(t, bank.SendCoinsFromModuleToModule(ctx, "mint", distrtypes.ModuleName, rewards))

	validator, err := staking.GetValidator(ctx, operator)
	require.NoError(t, err)
	require.NoError(t, c.app.Keepers.Cosmos.Distr.AllocateTokensToValidator(ctx, validator, sdk.NewDecCoinsFromCoins(rewards...)))

	redelegation := stakingtypes.Redelegation{
		DelegatorAddress: delegator.String(), ValidatorSrcAddress: vals[0].GetOperator(), ValidatorDstAddress: vals[0].GetOperator(),
		Entries: []stakingtypes.RedelegationEntry{{
			CreationHeight: ctx.BlockHeight(), CompletionTime: ctx.BlockTime().Add(time.Hour),
			InitialBalance: sdkmath.NewInt(1_000_000), SharesDst: sdkmath.LegacyNewDec(1_000_000),
		}},
	}

	_, err = staking.SlashRedelegation(ctx, validator, redelegation, ctx.BlockHeight(), sdkmath.LegacyNewDecWithPrec(1, 2))

	return err
}

// ID-73: the slash of a redelegation, which runs in a BeginBlocker, pays the rewards of the delegator to
// the withdraw address that a stranger set to the hosting account of a live identity, with a foreign
// denomination in the rewards, and to that of a tombstone. The block passes and the rewards arrive: a
// refusal there would halt the chain.
func TestID73_ASlashPaysRewardsToAHostingAccountSetAsWithdrawAddress(t *testing.T) {
	rewards := sdk.NewCoins(sdk.NewInt64Coin("uakt", 1_000_000_000), sdk.NewInt64Coin("ufoo", 1_000_000_000))

	t.Run("live account, foreign reward", func(t *testing.T) {
		c := newSpendChain(t)
		before := c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), c.acme.hosted, "ufoo")

		require.NoError(t, slashRedelegationPaying(t, c, c.acme.hosted, rewards))
		require.True(t, c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), c.acme.hosted, "ufoo").Amount.GT(before.Amount), "the foreign reward arrived")
	})

	t.Run("tombstone", func(t *testing.T) {
		c := newSpendChain(t)
		victim := c.organization("tomb-corp")
		c.mustHandle(&identityv1.MsgDeleteIdentity{Signer: victim.addr.String(), IdentityId: victim.id})

		require.NoError(t, slashRedelegationPaying(t, c, victim.hosted, rewards))
		require.True(t, c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), victim.hosted, "uakt").Amount.IsPositive(), "the reward arrived")
	})
}
