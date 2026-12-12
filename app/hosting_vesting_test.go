package app_test

import (
	"fmt"
	"testing"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
)

// strangerAddress is the address of the stranger who creates vesting accounts on the hosting address.
var strangerAddress = sdk.AccAddress([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})

// vestOnAddress creates the vesting account of the given kind at to, with the coins of the stranger
// in settlement_denom, the only denomination other than uakt that the hosting account takes (ID-73), that vests from the block time of the setup by start+100 s.
func (s *hostingSetup) vestOnAddress(kind string, to sdk.AccAddress) {
	s.t.Helper()

	coins := sdk.NewCoins(sdk.NewInt64Coin(settlement, 100))
	require.NoError(s.t, fund(s.ctx, s.app, strangerAddress, coins))

	end := s.ctx.BlockTime().Unix() + 200

	switch kind {
	case "continuous":
		require.NoError(s.t, s.send(&vestingtypes.MsgCreateVestingAccount{FromAddress: strangerAddress.String(), ToAddress: to.String(), Amount: coins, EndTime: end}))
	case "delayed":
		require.NoError(s.t, s.send(&vestingtypes.MsgCreateVestingAccount{FromAddress: strangerAddress.String(), ToAddress: to.String(), Amount: coins, EndTime: end, Delayed: true}))
	case "periodic":
		periods := []vestingtypes.Period{
			{Length: 100, Amount: sdk.NewCoins(sdk.NewInt64Coin(settlement, 50))},
			{Length: 100, Amount: sdk.NewCoins(sdk.NewInt64Coin(settlement, 50))},
		}
		require.NoError(s.t, s.send(&vestingtypes.MsgCreatePeriodicVestingAccount{FromAddress: strangerAddress.String(), ToAddress: to.String(), StartTime: s.ctx.BlockTime().Unix(), VestingPeriods: periods}))
	default:
		s.t.Fatalf("unknown kind %q", kind)
	}
}

// ID-35, ID-71, ID-81 (the rule of OriginalVesting): coins that arrived through a vesting agreement
// never hold the identity, whatever their schedule, even when the vested part is spendable.
func TestHostingAccount_VestedCoinsOfAStrangerDoNotHold(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		after time.Duration
	}{
		{"continuous", 100 * time.Second},
		{"periodic", 150 * time.Second},
		{"delayed", 300 * time.Second},
	} {
		for _, action := range []string{"deletion", "takeover"} {
			t.Run(tc.kind+" "+action, func(t *testing.T) {
				s := newHostingSetup(t)
				s.vestOnAddress(tc.kind, s.hosted)

				s.ctx = s.ctx.WithBlockTime(s.ctx.BlockTime().Add(tc.after))
				require.True(t, s.app.Keepers.Cosmos.Bank.SpendableCoins(s.ctx, s.hosted).IsAllPositive(), "part of it is spendable now")

				if action == "deletion" {
					require.NoError(t, s.delete())
				} else {
					require.NoError(t, s.send(s.offerIdentityMode()))
				}
			})
		}
	}
}

// ID-73: a stranger cannot put coins of other denominations into the hosting account, also through a
// vesting agreement, so the denominations of the account, and the cost of the check of its balance, are
// bounded by two.
func TestHostingAccount_VestingCoinsOfAnotherDenominationAreRefused(t *testing.T) {
	s := newHostingSetup(t)

	coins := sdk.NewCoins()
	for i := 0; i < 50; i++ {
		coins = coins.Add(sdk.NewInt64Coin(fmt.Sprintf("zz%03d", i), 1))
	}

	require.NoError(t, fund(s.ctx, s.app, strangerAddress, coins))
	require.ErrorIs(t, s.send(&vestingtypes.MsgCreatePermanentLockedAccount{FromAddress: strangerAddress.String(), ToAddress: s.hosted.String(), Amount: coins}), identityv1.ErrDenomNotAccepted)
	require.NoError(t, s.delete())
}
