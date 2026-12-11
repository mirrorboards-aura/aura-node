package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/mod/semver"

	utypes "github.com/mirrorboards-aura/aura-node/upgrades/types"
)

// TestUpgradesName guards every registered software upgrade: the name must be
// valid Semver with a "v" prefix. The registry is empty until the first upgrade.
func TestUpgradesName(t *testing.T) {
	for name := range utypes.GetUpgradesList() {
		require.True(t, strings.HasPrefix(name, "v"), "upgrade name must start with \"v\"")
		require.True(t, semver.IsValid(name), fmt.Sprintf("upgrade name \"%s\" must be valid Semver", name))
	}
}
