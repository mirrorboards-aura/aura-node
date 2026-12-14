package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-node/cmd/aura/cmd"
)

// TestGenesisParamsMaxGas checks that the genesis of a public network caps the gas of a block (K-58): the
// mainnet and testnet params carry valid consensus params with BlockMaxGas, not the CometBFT default of -1.
func TestGenesisParamsMaxGas(t *testing.T) {
	require.EqualValues(t, 120_000_000, cmd.BlockMaxGas)

	for name, params := range map[string]cmd.GenesisParams{
		"mainnet": cmd.MainnetGenesisParams(),
		"testnet": cmd.TestnetGenesisParams(),
	} {
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, params.ConsensusParams)
			require.Equal(t, cmd.BlockMaxGas, params.ConsensusParams.Block.MaxGas)
			require.NoError(t, params.ConsensusParams.ValidateBasic())
		})
	}
}
