package app_test

import (
	"testing"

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
