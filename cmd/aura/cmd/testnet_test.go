package cmd_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	"github.com/mirrorboards-aura/aura-node/app"
	"github.com/mirrorboards-aura/aura-node/cmd/aura/cmd"
)

// TestInitTestnetGenesis runs the testnet initialization for two validators and checks the genesis files it leaves:
// they must read back as an AppGenesis, agree on chain id and time, keep the consensus params of
// TestnetGenesisParams (K-58: max gas of a block) and carry the gentxs of the validators.
func TestInitTestnetGenesis(t *testing.T) {
	const (
		chainID       = "aura-testnet-k60"
		numValidators = 2
	)

	encodingConfig := sdkutil.MakeEncodingConfig()
	app.ModuleBasics().RegisterInterfaces(encodingConfig.InterfaceRegistry)

	outputDir := t.TempDir()
	home := t.TempDir()

	rootCmd, _ := cmd.NewRootCmd()
	rootCmd.SetArgs([]string{
		"testnet", "--v", "2", "-o", outputDir, "--keyring-backend", "test", "--chain-id", chainID,
		"--node-daemon-home", "aurad", "--starting-ip-address", "192.168.0.1", "--home", home,
	})

	var err error
	require.NotPanics(t, func() { err = cmd.Execute(rootCmd, "AURA") })
	require.NoError(t, err)

	want := cmd.TestnetGenesisParams().ConsensusParams

	var first *genutiltypes.AppGenesis
	for _, node := range []string{"node0", "node1"} {
		genFile := filepath.Join(outputDir, node, "aurad", "config", "genesis.json")

		genDoc, err := genutiltypes.AppGenesisFromFile(genFile)
		require.NoError(t, err, node)
		require.Equal(t, chainID, genDoc.ChainID, node)
		require.NotNil(t, genDoc.Consensus, node)
		require.NotNil(t, genDoc.Consensus.Params, node)

		// The params are compared as they are: the testnet command overrides none of them.
		got := genDoc.Consensus.Params
		require.Equal(t, cmd.BlockMaxGas, got.Block.MaxGas, node)
		require.Equal(t, want, got, node)

		// collectGenFiles must still have collected the gentxs of both validators into the app state.
		var genutilState genutiltypes.GenesisState
		require.NotNil(t, genDoc.AppState, node)
		appState, err := genutiltypes.GenesisStateFromAppGenesis(genDoc)
		require.NoError(t, err, node)
		require.NoError(t, encodingConfig.Codec.UnmarshalJSON(appState[genutiltypes.ModuleName], &genutilState), node)
		require.Len(t, genutilState.GenTxs, numValidators, node)

		if first == nil {
			first = genDoc
			continue
		}
		require.True(t, first.GenesisTime.Equal(genDoc.GenesisTime), node)
	}
}
