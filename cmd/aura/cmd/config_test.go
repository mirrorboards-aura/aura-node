package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-node/cmd/aura/cmd"
)

func TestInitAppConfigEnablesTelemetry(t *testing.T) {
	_, cfg := cmd.InitAppConfig()

	appCfg, ok := cfg.(*cmd.AppConfig)
	require.True(t, ok)

	require.True(t, appCfg.Telemetry.Enabled)
	require.Equal(t, "aura", appCfg.Telemetry.ServiceName)
	require.EqualValues(t, 60, appCfg.Telemetry.PrometheusRetentionTime)
	require.False(t, appCfg.Telemetry.EnableHostnameLabel)
	require.Empty(t, appCfg.Telemetry.GlobalLabels)
}

func TestAppConfigLabelsTelemetryWithChainID(t *testing.T) {
	_, cfg := cmd.InitAppConfig()

	appCfg := cfg.(*cmd.AppConfig)
	appCfg.SetChainID("aura-1")

	require.Equal(t, [][]string{{"chain_id", "aura-1"}}, appCfg.Telemetry.GlobalLabels)
}

func TestInitCmtConfigEnablesPrometheus(t *testing.T) {
	cfg := cmd.InitCmtConfig()

	require.True(t, cfg.Instrumentation.Prometheus)
	require.Equal(t, ":26660", cfg.Instrumentation.PrometheusListenAddr)
	require.Equal(t, "cometbft", cfg.Instrumentation.Namespace)
}
