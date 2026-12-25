package grafana_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/builtinplugins/grafana"
)

// unread asks the built-in, over the state in dir, for the file of an earlier setup to tell of.
func unread(t *testing.T, dir string) string {
	t.Helper()
	entry := grafana.CatalogEntry(func() (*os.Root, error) { return os.OpenRoot(dir) })
	found, err := entry.TakeUnreadSetup()
	require.NoError(t, err)
	return found
}

func stateWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600))
	}
	return dir
}

func TestASetupOfAnEarlierBuildIsToldOfOnce(t *testing.T) {
	dir := stateWith(t, map[string]string{"connections.json": `{"one":{"public":{},"secret":"s"}}`})

	require.Equal(t, filepath.Join(dir, "connections.json"), unread(t, dir), "the person is told where the old tokens are")
	require.Empty(t, unread(t, dir), "it was told of already, by this process or an earlier one")

	old, err := os.ReadFile(filepath.Join(dir, "connections.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"one":{"public":{},"secret":"s"}}`, string(old), "the earlier build reads it again")
}

func TestThereIsNoEarlierSetupToTellOf(t *testing.T) {
	saved := `{"one":{"public":{},"secret":"s"}}`
	for name, files := range map[string]map[string]string{
		"nothing was saved":            {},
		"every connection was removed": {"connections.json": `{}`},
		"it was set up again":          {"connections.json": saved, "datasources.json": `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			require.Empty(t, unread(t, stateWith(t, files)))
		})
	}
}
