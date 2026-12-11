package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	types "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/testutil"
)

// ID-35, ID-71: HasPendingFrom reads the first entry of the pending swaps of one source in each
// of the two directions, so that the hosting account adapter of the node answers in constant time.
// A swap of another source and a finished record do not count.
func TestHasPendingFrom(t *testing.T) {
	suite := setupTest(t)
	k, ctx := suite.keeper, suite.ctx

	source := testutil.AccAddress(t).String()
	other := testutil.AccAddress(t).String()

	has, err := k.HasPendingFrom(ctx, source)
	require.NoError(t, err)
	require.False(t, has)

	add := func(owner, denom, toDenom string, height int64) {
		t.Helper()

		id := types.LedgerRecordID{Denom: denom, ToDenom: toDenom, Source: owner, Height: height, Sequence: 1}
		require.NoError(t, k.AddLedgerPendingRecord(ctx, id, types.LedgerPendingRecord{
			Owner: owner, To: owner, CoinsToBurn: sdk.NewInt64Coin(denom, 10), DenomToMint: toDenom,
		}))
	}

	add(other, sdkutil.DenomUakt, sdkutil.DenomUact, 1)
	add(other, sdkutil.DenomUact, sdkutil.DenomUakt, 1)

	has, err = k.HasPendingFrom(ctx, source)
	require.NoError(t, err)
	require.False(t, has, "swaps of another source")

	require.NoError(t, k.AddLedgerRecord(ctx, types.LedgerRecordID{Denom: sdkutil.DenomUakt, ToDenom: sdkutil.DenomUact, Source: source, Height: 1, Sequence: 1}, types.LedgerRecord{}))

	has, err = k.HasPendingFrom(ctx, source)
	require.NoError(t, err)
	require.False(t, has, "a finished record is not a swap in progress")

	add(source, sdkutil.DenomUakt, sdkutil.DenomUact, 5)

	has, err = k.HasPendingFrom(ctx, source)
	require.NoError(t, err)
	require.True(t, has, "AKT to ACT")

	other2 := testutil.AccAddress(t).String()
	add(other2, sdkutil.DenomUact, sdkutil.DenomUakt, 9)

	has, err = k.HasPendingFrom(ctx, other2)
	require.NoError(t, err)
	require.True(t, has, "ACT to AKT")
}
