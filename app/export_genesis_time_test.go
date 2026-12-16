package app_test

import (
	"fmt"
	"testing"
	"time"

	storetypes "cosmossdk.io/store/types"
	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// ID-68, genesis_time of an export (aura-spec identities.typ): `aura export` writes the header time of the
// last exported block as genesis_time, exact to the nanosecond (aura-chain-sdk 7489ca42), and the import
// refuses a taken_over_at later than genesis_time. The test commits a whole control-key takeover in a block at
// a sub-second time, exports the state with the exporter that `aura export` calls, and imports it with the
// genesis_time the command writes, with the same time rounded down to the second, and with the genesis_time of
// the original chain. The SDK helpers that derive the genesis_time of an export are unexported, so the test
// sets it by hand to the header time of block 2, the time that the command writes.
func TestExport_GenesisTimeOfTheLastBlockImportsATakeoverOfThatBlock(t *testing.T) {
	const name = "acme-corp"

	created := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	takeover := time.Date(2026, 12, 16, 12, 0, 0, 700_000_001, time.UTC)

	source := aura.Setup(t, aura.WithGenesis(aura.GenesisStateWithValSet))
	// The test app starts its chain at the Unix epoch: the genesis_time that a plain export would keep.
	originalGenesisTime := time.Unix(0, 0).UTC()

	ctx := func() sdk.Context { return source.GetContextForFinalizeBlock(nil) }
	// The handlers write to the state of the block in progress, so it is written to the store before the commit.
	commit := func() {
		t.Helper()

		store, ok := ctx().MultiStore().(storetypes.CacheMultiStore)
		require.True(t, ok)
		store.Write()

		_, err := source.Commit()
		require.NoError(t, err)
	}
	send := func(msg sdk.Msg) {
		t.Helper()

		handler := source.MsgServiceRouter().Handler(msg)
		require.NotNil(t, handler, "%T", msg)

		_, err := handler(ctx(), msg)
		require.NoError(t, err)
	}

	seller := sdk.AccAddress([]byte{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1})
	buyer := sdk.AccAddress([]byte{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2})

	// Block 1 creates the identity.
	_, err := source.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: created})
	require.NoError(t, err)

	ik := source.Keepers.Aura.Identity
	params, err := ik.Params(ctx())
	require.NoError(t, err)

	price, deposit, err := params.NamePrice(name)
	require.NoError(t, err)
	require.NoError(t, fund(ctx(), source, seller, sdk.NewCoins(price).Add(deposit)))
	send(&identityv1.MsgCreateIdentity{ControlKey: seller.String(), Name: name, ActiveKey: seller.String()})

	identity, err := ik.IdentityByName(ctx(), name)
	require.NoError(t, err)
	require.Nil(t, identity.TakenOverAt)

	commit()

	// Block 2 holds the whole acceptance, with the real messages, at the sub-second time.
	_, err = source.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 2, Time: takeover})
	require.NoError(t, err)

	whole := identityv1.TransferMode_TRANSFER_MODE_WHOLE
	send(&identityv1.MsgOfferKey{
		Signer: seller.String(), IdentityId: identity.Id, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		Key: buyer.String(), TransferMode: whole,
	})
	send(&identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: name, Role: identityv1.KeyRole_KEY_ROLE_CONTROL, TransferMode: whole,
	})

	taken, err := ik.IdentityByName(ctx(), name)
	require.NoError(t, err)
	require.NotNil(t, taken.TakenOverAt)
	require.True(t, takeover.Equal(*taken.TakenOverAt), "taken_over_at %s, want %s", taken.TakenOverAt, takeover)

	commit()

	exported, err := source.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(t, err)
	require.EqualValues(t, 3, exported.Height)

	// importAt initializes a fresh app from the exported state at genesis_time and returns the refusal, if any.
	importAt := func(genesisTime time.Time) (restored *aura.AuraApp, err error) {
		restored = aura.Setup(t, aura.WithCheckTx(true))

		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("%v", r)
			}
		}()

		_, err = restored.InitChain(&abci.RequestInitChain{
			Time: genesisTime, ChainId: "aura-1", InitialHeight: exported.Height, AppStateBytes: exported.AppState,
		})

		return restored, err
	}

	t.Run("genesis_time of the last block imports and keeps the time to the nanosecond", func(t *testing.T) {
		restored, err := importAt(takeover)
		require.NoError(t, err)

		got, err := restored.Keepers.Aura.Identity.IdentityByName(restored.GetContextForFinalizeBlock(nil), name)
		require.NoError(t, err)
		require.NotNil(t, got.TakenOverAt)
		require.Equal(t, takeover.UnixNano(), got.TakenOverAt.UnixNano())
	})

	// A genesis_time before the takeover, even by 700000001 ns, is refused: the check compares the exact
	// instants, so a genesis_time that is truncated to the second (12:00:00Z) or the old one is not enough.
	t.Run("genesis_time rounded down to the second is refused", func(t *testing.T) {
		_, err := importAt(takeover.Truncate(time.Second))
		require.ErrorContains(t, err, "taken_over_at")
		require.ErrorContains(t, err, "later than the block time")
	})

	t.Run("the original genesis_time is refused", func(t *testing.T) {
		_, err := importAt(originalGenesisTime)
		require.ErrorContains(t, err, "taken_over_at")
		require.ErrorContains(t, err, "later than the block time")
	})
}
