package app_test

import (
	"fmt"
	"testing"
	"time"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/stretchr/testify/require"
)

// strangerAddress is the address of the stranger who creates vesting accounts on the hosting address.
var strangerAddress = sdk.AccAddress([]byte{9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9})

// vestOnAddress creates the vesting account of the given kind at to, with the coins of the stranger
// in a worthless denomination that vests from the block time of the setup by start+100 s.
func (s *hostingSetup) vestOnAddress(kind string, to sdk.AccAddress) {
	s.t.Helper()

	coins := sdk.NewCoins(sdk.NewInt64Coin("junk", 100))
	require.NoError(s.t, fund(s.ctx, s.app, strangerAddress, coins))

	end := s.ctx.BlockTime().Unix() + 200

	switch kind {
	case "continuous":
		require.NoError(s.t, s.send(&vestingtypes.MsgCreateVestingAccount{FromAddress: strangerAddress.String(), ToAddress: to.String(), Amount: coins, EndTime: end}))
	case "delayed":
		require.NoError(s.t, s.send(&vestingtypes.MsgCreateVestingAccount{FromAddress: strangerAddress.String(), ToAddress: to.String(), Amount: coins, EndTime: end, Delayed: true}))
	case "periodic":
		periods := []vestingtypes.Period{
			{Length: 100, Amount: sdk.NewCoins(sdk.NewInt64Coin("junk", 50))},
			{Length: 100, Amount: sdk.NewCoins(sdk.NewInt64Coin("junk", 50))},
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

// ID-35, ID-71: the cost of the deletion grows at most linearly with the number of denominations
// of the vesting agreement of a stranger (the original vesting is read once).
func TestHostingAccount_DeletionCostGrowsLinearlyWithLockedDenominations(t *testing.T) {
	gasOfDeletion := func(n int) uint64 {
		s := newHostingSetup(t)

		coins := sdk.NewCoins()
		for i := 0; i < n; i++ {
			coins = coins.Add(sdk.NewInt64Coin(fmt.Sprintf("zz%03d", i), 1))
		}

		require.NoError(t, fund(s.ctx, s.app, strangerAddress, coins))
		require.NoError(t, s.send(&vestingtypes.MsgCreatePermanentLockedAccount{FromAddress: strangerAddress.String(), ToAddress: s.hosted.String(), Amount: coins}))

		meter := storetypes.NewInfiniteGasMeter()
		s.ctx = s.ctx.WithGasMeter(meter)

		require.NoError(t, s.delete())

		return meter.GasConsumed()
	}

	g1, g50, g200 := gasOfDeletion(1), gasOfDeletion(50), gasOfDeletion(200)
	t.Logf("gas of the deletion: 1 denomination %d, 50 denominations %d, 200 denominations %d", g1, g50, g200)

	require.Less(t, g200, uint64(3_000_000), "an absolute limit")
	// linear: the step per denomination between 50 and 200 is at most twice the step between 1 and 50.
	require.LessOrEqual(t, (g200-g50)*49, 2*(g50-g1)*150, "at most linear growth")
}
