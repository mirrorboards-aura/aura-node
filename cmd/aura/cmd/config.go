package cmd

import (
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/cli"

	"github.com/mirrorboards-aura/aura-node/app"
)

type AppConfig struct {
	serverconfig.Config

	WasmConfig wasmtypes.NodeConfig `mapstructure:"wasm"`
}

var AppTemplate = serverconfig.DefaultConfigTemplate + `
###############################################################################
###                            Wasm Configuration                           ###
###############################################################################
` + wasmtypes.DefaultConfigTemplate() + app.WasmLimitsConfigTemplate()

func InitAppConfig() (string, interface{}) {
	appCfg := AppConfig{
		Config:     *serverconfig.DefaultConfig(),
		WasmConfig: wasmtypes.DefaultNodeConfig(),
	}

	appCfg.MinGasPrices = "0.0025uakt"
	appCfg.API.Enable = true
	appCfg.API.Address = "tcp://localhost:1317"

	// Prometheus metrics of the node (OB-W-1); the chain SDK adds the chain_id label through SetChainID.
	appCfg.Telemetry = cli.DefaultTelemetry("")

	return AppTemplate, &appCfg
}

// SetChainID labels all telemetry metrics with the chain id. The config
// generator of the chain SDK calls it before it writes app.toml.
func (c *AppConfig) SetChainID(chainID string) {
	if chainID == "" {
		return
	}

	c.Telemetry.GlobalLabels = [][]string{{"chain_id", chainID}}
}
