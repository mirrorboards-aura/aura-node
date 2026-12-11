package cmd_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-node/cmd/aura/cmd"
)

// TestGenesisInitWritesMetricsConfig runs `aura genesis init` in an empty home
// and checks the generated config.toml and app.toml (OB-W-1).
func TestGenesisInitWritesMetricsConfig(t *testing.T) {
	home := t.TempDir()

	rootCmd, _ := cmd.NewRootCmd()
	rootCmd.SetArgs([]string{"genesis", "init", "moniker", "--chain-id", "aura-test-1", "--home", home})

	require.NoError(t, cmd.Execute(rootCmd, "AURA"))

	cometbft, err := os.ReadFile(filepath.Join(home, "config", "config.toml"))
	require.NoError(t, err)
	require.Contains(t, string(cometbft), "prometheus = true")
	require.Contains(t, string(cometbft), `prometheus_listen_addr = ":26660"`)
	require.Contains(t, string(cometbft), `namespace = "cometbft"`)

	app, err := os.ReadFile(filepath.Join(home, "config", "app.toml"))
	require.NoError(t, err)
	require.Contains(t, string(app), "[telemetry]")
	require.Contains(t, string(app), `service-name = "aura_node"`)
	require.Contains(t, string(app), "enabled = true")
	require.Contains(t, string(app), "prometheus-retention-time = 60")
	require.Contains(t, string(app), `["chain_id", "aura-test-1"]`)
}
