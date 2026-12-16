package cmd_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	"github.com/mirrorboards-aura/aura-node/app"

	"github.com/mirrorboards-aura/aura-node/cmd/aura/cmd"
)

// runRoot executes the real root command with the given arguments.
func runRoot(t *testing.T, args ...string) error {
	t.Helper()

	rootCmd, _ := cmd.NewRootCmd()
	rootCmd.SetArgs(args)

	var err error
	require.NotPanics(t, func() { err = cmd.Execute(rootCmd, "AURA") })

	return err
}

// initGenesis runs `aura genesis init` in a new home and returns the home and the path of its genesis.json. It
// passes no chain id: init downloads the genesis of a named chain from GitHub, and a fresh one is generated
// only for a random chain id.
func initGenesis(t *testing.T) (string, string) {
	t.Helper()

	home := t.TempDir()
	require.NoError(t, runRoot(t, "genesis", "init", "moniker", "--home", home))

	return home, filepath.Join(home, "config", "genesis.json")
}

// editGenesis rewrites genesis.json after the edit function changed the decoded document.
func editGenesis(t *testing.T, genFile string, edit func(doc map[string]any)) {
	t.Helper()

	raw, err := os.ReadFile(genFile)
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	edit(doc)

	raw, err = json.MarshalIndent(doc, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(genFile, raw, 0o600))
}

// TestPrepareGenesisPreparesAFreshGenesis checks that prepare-genesis takes the chain id as its only argument and
// prepares a fresh genesis from `genesis init`: the chain id and the consensus params of DefaultGenesisParams
// (K-58: max gas of a block) land in the file.
func TestPrepareGenesisPreparesAFreshGenesis(t *testing.T) {
	home, genFile := initGenesis(t)

	require.NoError(t, runRoot(t, "prepare-genesis", "aura-fresh", "--home", home))

	genDoc, err := genutiltypes.AppGenesisFromFile(genFile)
	require.NoError(t, err)
	require.Equal(t, "aura-fresh", genDoc.ChainID)
	require.Equal(t, cmd.BlockMaxGas, genDoc.Consensus.Params.Block.MaxGas)
}

// TestPrepareGenesisTakesNoNetworkArgument checks that the network argument of the inherited mainnet and testnet
// parameter sets is gone: two arguments are refused and the file stays as it was.
func TestPrepareGenesisTakesNoNetworkArgument(t *testing.T) {
	home, genFile := initGenesis(t)

	before, err := os.ReadFile(genFile)
	require.NoError(t, err)

	err = runRoot(t, "prepare-genesis", "mainnet", "aura-1", "--home", home)
	require.ErrorContains(t, err, "accepts 1 arg(s), received 2")

	after, err := os.ReadFile(genFile)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// TestPrepareGenesisRefusesAnExportedGenesis checks that prepare-genesis prepares a fresh genesis only: a genesis
// of `aura export` is imported as it is (aura-spec identities.typ on the genesis_time of an export). It is
// recognized by exported true in the staking genesis, and the file stays byte-identical.
func TestPrepareGenesisRefusesAnExportedGenesis(t *testing.T) {
	home, genFile := initGenesis(t)
	editGenesis(t, genFile, func(doc map[string]any) {
		appState, ok := doc["app_state"].(map[string]any)
		require.True(t, ok)
		staking, ok := appState["staking"].(map[string]any)
		require.True(t, ok)
		staking["exported"] = true
	})

	before, err := os.ReadFile(genFile)
	require.NoError(t, err)

	err = runRoot(t, "prepare-genesis", "aura-fresh", "--home", home)
	require.ErrorContains(t, err, "is an exported genesis")
	require.ErrorContains(t, err, "prepare-genesis prepares a fresh genesis only")
	require.ErrorContains(t, err, "import an exported genesis as `aura export` wrote it")

	after, err := os.ReadFile(genFile)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// TestPrepareGenesisAcceptsAFreshGenesisWithAnInitialHeight checks that initial_height is no sign of an export:
// `genesis init --initial-height 5` writes a fresh genesis, and prepare-genesis prepares it. The height is edited
// into the file as the JSON number it is (the string form is the CometBFT one of a real file).
func TestPrepareGenesisAcceptsAFreshGenesisWithAnInitialHeight(t *testing.T) {
	home, genFile := initGenesis(t)
	editGenesis(t, genFile, func(doc map[string]any) { doc["initial_height"] = 5 })

	require.NoError(t, runRoot(t, "prepare-genesis", "aura-fresh", "--home", home))

	genDoc, err := genutiltypes.AppGenesisFromFile(genFile)
	require.NoError(t, err)
	require.EqualValues(t, 5, genDoc.InitialHeight)
}

// TestDefaultGenesisParamsPassTheGenesisValidation checks that a genesis prepared with DefaultGenesisParams passes
// ValidateGenesis of the module basic manager, so that no param of the set (the expedited gov values among them)
// is refused by the validation of its module.
func TestDefaultGenesisParamsPassTheGenesisValidation(t *testing.T) {
	encodingConfig := sdkutil.MakeEncodingConfig()
	mbm := app.ModuleBasics()
	mbm.RegisterInterfaces(encodingConfig.InterfaceRegistry)

	clientCtx := client.Context{}.WithCodec(encodingConfig.Codec).WithTxConfig(encodingConfig.TxConfig)
	appState := app.NewDefaultGenesisState(encodingConfig.Codec)

	appState, _, err := cmd.PrepareGenesis(clientCtx, appState, &genutiltypes.AppGenesis{Consensus: &genutiltypes.ConsensusGenesis{}}, cmd.DefaultGenesisParams(), "aura-fresh")
	require.NoError(t, err)
	require.NoError(t, mbm.ValidateGenesis(encodingConfig.Codec, encodingConfig.TxConfig, appState))
}
