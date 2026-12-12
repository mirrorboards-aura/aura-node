package app_test

import (
	"fmt"
	"testing"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
)

// lockOnAddress is what a stranger does to a predictable address: it creates a permanently locked
// vesting account there with its own coins.
func (s *hostingSetup) lockOnAddress(to sdk.AccAddress) {
	s.t.Helper()

	stranger := sdk.AccAddress([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})
	locked := sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 100))

	require.NoError(s.t, fund(s.ctx, s.app, stranger, locked))
	require.NoError(s.t, s.send(&vestingtypes.MsgCreatePermanentLockedAccount{
		FromAddress: stranger.String(), ToAddress: to.String(), Amount: locked,
	}))
	require.Equal(s.t, locked, s.app.Keepers.Cosmos.Bank.LockedCoins(s.ctx, to), "the stranger's coins are locked for ever")
}

// ID-35, ID-71: a stranger creates a permanently locked vesting account at the hosting address of an
// identity that has no account yet. The locked coins cannot be spent by anybody, so they must not
// hold the identity: the deletion and the IDENTITY takeover still pass.
func TestHostingAccount_LockedCoinsOfAStrangerDoNotHold(t *testing.T) {
	t.Run("deletion", func(t *testing.T) {
		s := newHostingSetup(t)
		s.lockOnAddress(s.hosted)

		require.NoError(t, s.delete())
	})

	t.Run("takeover", func(t *testing.T) {
		s := newHostingSetup(t)
		s.lockOnAddress(s.hosted)

		require.NoError(t, s.send(s.offerIdentityMode()))
	})

	t.Run("before the identity exists", func(t *testing.T) {
		s := newHostingSetup(t)
		s.lockOnAddress(identityv1.HostingAccountAddress(s.id + 1))

		second := sdk.AccAddress([]byte{6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6})
		params, err := s.app.Keepers.Aura.Identity.Params(s.ctx)
		require.NoError(t, err)

		price, deposit, err := params.NamePrice("acme-two")
		require.NoError(t, err)
		require.NoError(t, fund(s.ctx, s.app, second, sdk.NewCoins(price).Add(deposit)))
		require.NoError(t, s.send(&identityv1.MsgCreateIdentity{ControlKey: second.String(), Name: "acme-two", ActiveKey: second.String()}))

		identity, err := s.app.Keepers.Aura.Identity.IdentityByName(s.ctx, "acme-two")
		require.NoError(t, err)
		require.Equal(t, s.id+1, identity.Id)
		require.NoError(t, s.send(&identityv1.MsgDeleteIdentity{Signer: second.String(), IdentityId: identity.Id}))
	})

	t.Run("unlocked coins still hold", func(t *testing.T) {
		s := newHostingSetup(t)
		s.lockOnAddress(s.hosted)
		require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 1))))

		require.ErrorIs(t, s.delete(), identityv1.ErrIdentityHoldsObjects)
		require.ErrorIs(t, s.send(s.offerIdentityMode()), identityv1.ErrTransferBlocked)
	})
}

// ID-35, ID-73: a foreign denomination that reaches the hosting account blocks nothing, whatever their
// number, since the balance check reads the two balances of the account, and a coin of the account in one
// of its two denominations still blocks the deletion. Locked coins of a stranger do not count.
func TestHostingAccount_AForeignDenominationBlocksNothingButTheTwoDenominationsDo(t *testing.T) {
	s := newHostingSetup(t)
	s.lockOnAddress(s.hosted)

	for i := 0; i < 3; i++ {
		require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(fmt.Sprintf("zz%03d", i), 1))))
	}

	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 1))))
	require.ErrorIs(t, s.delete(), identityv1.ErrIdentityHoldsObjects)
}

// ID-35, ID-71, ID-73: foreign coins that arrived before the identity existed or by a payout stay on the
// account and do not block the deletion or the takeover of the identity.
func TestHostingAccount_ForeignCoinsOnTheAccountDoNotBlockTheDeletion(t *testing.T) {
	s := newHostingSetup(t)
	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin("zz000", 7))))
	require.NoError(t, s.delete())
}

// ID-71, ID-73: foreign coins on the account do not block the takeover in the IDENTITY mode.
func TestHostingAccount_ForeignCoinsOnTheAccountDoNotBlockTheTakeover(t *testing.T) {
	s := newHostingSetup(t)
	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin("zz000", 7))))
	require.NoError(t, s.send(s.offerIdentityMode()))
}

// ID-81: expected_balance of MsgAcceptKey in the WHOLE mode compares the spendable balance of the
// hosting account, so coins locked in a vesting account by a stranger do not meet it.
func TestHostingAccount_LockedCoinsDoNotMeetExpectedBalance(t *testing.T) {
	s := newHostingSetup(t)
	s.lockOnAddress(s.hosted)

	buyer := sdk.AccAddress([]byte{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2})
	refund := sdk.AccAddress([]byte{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3})
	mode := identityv1.TransferMode_TRANSFER_MODE_WHOLE

	require.NoError(t, s.send(&identityv1.MsgOfferKey{
		Signer: s.owner.String(), IdentityId: s.id, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		Key: buyer.String(), TransferMode: mode, RefundAddress: refund.String(),
	}))

	accept := &identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: hostingIdentityName, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		TransferMode: mode, RefundAddress: refund.String(),
		ExpectedBalance: sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 50)),
	}

	require.ErrorIs(t, s.send(accept), identityv1.ErrTransferConditions, "the 100 locked uakt are not the 50 expected")

	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 50))))
	require.NoError(t, s.send(accept), "50 spendable uakt meet it")
}

// ID-81, the counted part is the balance minus OriginalVesting, not minus the locked part: a
// stranger's delayed vesting account whose end has passed has nothing locked any more, yet its
// coins arrived through a vesting agreement and still do not meet expected_balance.
func TestHostingAccount_UnlockedVestingCoinsDoNotMeetExpectedBalance(t *testing.T) {
	s := newHostingSetup(t)

	stranger := sdk.AccAddress([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})
	vested := sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 100))
	end := s.ctx.BlockTime().Add(time.Hour)

	require.NoError(t, fund(s.ctx, s.app, stranger, vested))
	require.NoError(t, s.send(&vestingtypes.MsgCreateVestingAccount{
		FromAddress: stranger.String(), ToAddress: s.hosted.String(), Amount: vested, EndTime: end.Unix(), Delayed: true,
	}))
	require.Equal(t, vested, s.app.Keepers.Cosmos.Bank.LockedCoins(s.ctx, s.hosted), "locked until the end")

	s.ctx = s.ctx.WithBlockTime(end.Add(time.Hour))
	require.True(t, s.app.Keepers.Cosmos.Bank.LockedCoins(s.ctx, s.hosted).IsZero(), "nothing is locked after the end")
	require.True(t, s.app.Keepers.Cosmos.Bank.SpendableCoins(s.ctx, s.hosted).AmountOf(sdkutil.DenomUakt).Equal(vested.AmountOf(sdkutil.DenomUakt)), "all of it is spendable")

	buyer := sdk.AccAddress([]byte{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2})
	refund := sdk.AccAddress([]byte{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3})
	mode := identityv1.TransferMode_TRANSFER_MODE_WHOLE

	require.NoError(t, s.send(&identityv1.MsgOfferKey{
		Signer: s.owner.String(), IdentityId: s.id, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		Key: buyer.String(), TransferMode: mode, RefundAddress: refund.String(),
	}))

	accept := &identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: hostingIdentityName, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		TransferMode: mode, RefundAddress: refund.String(),
		ExpectedBalance: sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 50)),
	}

	require.ErrorIs(t, s.send(accept), identityv1.ErrTransferConditions, "the 100 vested uakt are not counted")

	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 50))))
	require.NoError(t, s.send(accept), "50 coins that did not arrive through vesting meet it")
}
