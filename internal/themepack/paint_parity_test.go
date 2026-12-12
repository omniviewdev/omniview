package themepack

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

func TestCacheColorsKitCompilerParity(t *testing.T) {
	const owner = "cache-parity"
	fixtures := filepath.Join("..", "..", "ui-next", "plugins", "fixture")
	personal := filepath.Join("testdata", "personal.theme.json")
	paths := []string{
		filepath.Join(fixtures, "fjord-theme", "themes", "fjord.theme.json"),
		filepath.Join(fixtures, "status-pack", "themes", "signal.theme.json"),
		filepath.Join("testdata", "cache-paint.theme.json"),
	}
	// Compare against the window compiler in this checkout, not a released
	// compiler bundle: a change to either side must exercise the same fixtures.
	cmd := exec.CommandContext(t.Context(), "node", append([]string{filepath.Join("testdata", "cache-compiler.mjs"), owner, personal}, paths...)...)
	cmd.Env = append(cmd.Environ(), "NODE_OPTIONS=")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
	var kit map[string]map[string]string
	require.NoError(t, json.Unmarshal(output, &kit))
	parents := make(map[string]*theme.Variant)
	for _, path := range append(paths, personal) {
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		var family theme.Family
		if path == personal {
			family, err = theme.ParseUserFamily(data)
		} else {
			family, err = theme.ParseFamily(owner, data)
		}
		require.NoError(t, err)
		for i := range family.Variants {
			v := &family.Variants[i]
			parent := parents[v.ThemeParent]
			if v.ThemeParent != "" {
				require.NotNil(t, parent, v.ThemeParent)
			}
			require.Equal(t, kit[v.ID], CacheColors(*v, parent), v.ID)
			delete(kit, v.ID)
			parents[v.ID] = v
		}
	}
	require.Empty(t, kit, "kit variants missing from the host catalog")
}
