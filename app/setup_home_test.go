package app_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// TestSetupDoesNotTouchHome guards that Setup without an explicit home never
// writes into the user's real home directory.
func TestSetupDoesNotTouchHome(t *testing.T) {
	// DefaultHome is computed from $HOME when the package is initialised, so
	// point both at an empty directory.
	home := t.TempDir()
	t.Setenv("HOME", home)

	saved := aura.DefaultHome
	aura.DefaultHome = home
	t.Cleanup(func() { aura.DefaultHome = saved })

	aura.Setup(t, aura.WithGenesis(aura.GenesisStateWithValSet))

	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	require.Empty(t, entries)
}
