package keeper_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/testutil"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"

	types "github.com/mirrorboards-aura/aura-chain-sdk/go/node/oracle/v2"

	"github.com/mirrorboards-aura/aura-node/x/oracle/keeper"
)

// TestExportGenesisPanicsOnCorruptSourceID guards that a source ID entry that
// cannot be decoded aborts the export instead of silently dropping the source IDs.
func TestExportGenesisPanicsOnCorruptSourceID(t *testing.T) {
	key := storetypes.NewKVStoreKey(types.StoreKey)
	tkey := storetypes.NewTransientStoreKey(types.TStoreKey)
	ctx := testutil.DefaultContextWithDB(t, key, tkey).Ctx
	encCfg := moduletestutil.MakeTestEncodingConfig()

	k := keeper.NewKeeper(encCfg.Codec, key, tkey, "authority")
	k.InitGenesis(ctx, types.DefaultGenesisState())

	require.NotPanics(t, func() { k.ExportGenesis(ctx) })

	// A uint32 value is four bytes long; a single byte cannot be decoded.
	entryKey := append(keeper.SourcesIDPrefix.Bytes(), []byte("source")...)
	ctx.KVStore(key).Set(entryKey, []byte{0x01})

	require.Panics(t, func() { k.ExportGenesis(ctx) })
}
