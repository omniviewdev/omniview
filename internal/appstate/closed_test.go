package appstate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// What is still under way while the application quits asks for a plugin's directories after the state is closed.
func TestAClosedServiceAnswersClosedAndMakesNothing(t *testing.T) {
	root := t.TempDir()
	service, err := New(WithRoot(root))
	require.NoError(t, err)
	require.NoError(t, service.Close())

	asks := map[string]func() error{
		"PluginStore": func() error {
			_, refused := service.PluginStore("acme")
			return refused
		},
		"PluginData": func() error {
			_, refused := service.PluginData("acme")
			return refused
		},
		"PluginDataIfExists": func() error {
			_, _, refused := service.PluginDataIfExists("acme")
			return refused
		},
	}
	for name, ask := range asks {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, ask(), os.ErrClosed)
			_, made := os.Stat(filepath.Join(service.Root(), "plugins", "acme"))
			require.ErrorIs(t, made, os.ErrNotExist)
		})
	}
	service.ReleasePluginRoots("acme")
}
