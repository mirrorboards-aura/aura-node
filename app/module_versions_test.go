package app_test

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/types/module"

	aura "github.com/mirrorboards-aura/aura-node/app"
	utypes "github.com/mirrorboards-aura/aura-node/upgrades/types"
)

const auraModulePathPrefix = "github.com/mirrorboards-aura/"

// auraModules are the modules of this chain in the module manager: the x/ modules of aura-node
// and the modules of aura-node-modules. Any other module of the app comes from the Cosmos SDK,
// wasmd or ibc-go. x/take is not registered in the app, and x/wasm registers as "awasm".
var auraModules = []string{
	// aura-node/x
	"audit", "awasm", "bme", "cert", "deployment", "epochs", "escrow", "feegrant", "hold", "market",
	"oracle", "provider", "sink",
	// aura-node-modules
	"budget", "identity", "policy", "pricing", "secret", "service", "xai", "xjobs", "xs3",
}

// recordingConfigurator is a real configurator that remembers every migration
// a module tries to register.
type recordingConfigurator struct {
	module.Configurator
	migrations []string
}

func (c *recordingConfigurator) RegisterMigration(name string, from uint64, handler module.MigrationHandler) error {
	c.migrations = append(c.migrations, name)
	return c.Configurator.RegisterMigration(name, from, handler)
}

// TestAuraModulesHaveNoMigrations guards that this chain, which starts from its
// own genesis, keeps every own module at ConsensusVersion 1 and registers no
// migration for it, neither through RegisterServices nor through the registry
// that app/upgrades.go reads.
func TestAuraModulesHaveNoMigrations(t *testing.T) {
	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))

	own := make(map[string]bool)
	for name, mod := range app.MM.Modules {
		typ := reflect.TypeOf(mod)
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if strings.HasPrefix(typ.PkgPath(), auraModulePathPrefix) {
			own[name] = true
		}
	}

	found := make([]string, 0, len(own))
	for name := range own {
		found = append(found, name)
	}
	sort.Strings(found)
	expected := append([]string(nil), auraModules...)
	sort.Strings(expected)
	require.Equal(t, expected, found, "the own modules of the module manager changed: update auraModules")

	for _, name := range found {
		versioned, ok := app.MM.Modules[name].(module.HasConsensusVersion)
		if !assert.True(t, ok, "module %s must implement ConsensusVersion", name) {
			continue
		}
		assert.EqualValues(t, 1, versioned.ConsensusVersion(), "module %s must stay at ConsensusVersion 1", name)
	}

	msgRouter := baseapp.NewMsgServiceRouter()
	msgRouter.SetInterfaceRegistry(app.InterfaceRegistry())
	queryRouter := baseapp.NewGRPCQueryRouter()
	queryRouter.SetInterfaceRegistry(app.InterfaceRegistry())

	cfg := &recordingConfigurator{Configurator: module.NewConfigurator(app.AppCodec(), msgRouter, queryRouter)}
	require.NoError(t, app.MM.RegisterServices(cfg))
	for _, name := range cfg.migrations {
		assert.False(t, own[name], "module %s must not register a migration in RegisterServices", name)
	}

	utypes.IterateMigrations(func(name string, version uint64, _ utypes.NewMigrationFn) {
		assert.False(t, own[name], "module %s must not have a migration (version %d) in the upgrade registry", name, version)
	})
}
