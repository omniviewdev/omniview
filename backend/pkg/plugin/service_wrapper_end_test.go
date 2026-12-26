package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
)

// The manager is nil: a wrapper that ends a plugin before the person allowed it panics.
func TestNoPluginEndsBeforeThePersonAllowsIt(t *testing.T) {
	kept := errors.New("kept")
	for call, end := range map[string]func(*ServiceWrapper) error{
		"Reload plugin, by a retry": func(s *ServiceWrapper) error { _, err := s.RetryFailedPlugin(t.Context(), "acme"); return err },
		"Reload plugin":             func(s *ServiceWrapper) error { _, err := s.ReloadPlugin(t.Context(), "acme"); return err },
		"Disable plugin":            func(s *ServiceWrapper) error { _, err := s.SetPluginEnabled(t.Context(), "acme", false); return err },
		"Uninstall plugin":          func(s *ServiceWrapper) error { _, err := s.UninstallPlugin(t.Context(), "acme"); return err },
		"Unlink plugin":             func(s *ServiceWrapper) error { _, err := s.UnlinkDevPlugin(t.Context(), "acme"); return err },
	} {
		var asked string
		s := &ServiceWrapper{Mgr: nil, AuthorizePrivateRegistry: nil, AuthorizeLocalInstall: nil, ApproveInstall: nil, AuthorizeMainWindow: nil,
			PrepareEnd: func(_ context.Context, id, verb, _ string) (func(), error) {
				asked = verb + " " + id
				return nil, kept
			}}
		require.ErrorIs(t, end(s), kept)
		verb, _, _ := strings.Cut(call, ",")
		require.Equal(t, verb+" acme", asked)
	}
}

// A package that is refused must not have stopped anything, and one that is good replaces nothing before the person allowed it.
func TestAPackageAsksOnlyOnceItIsChecked(t *testing.T) {
	first, trusted := signedTestRelease(t, themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	second, _ := signedTestRelease(t, themeArchive(t, "2.0.0", themeFamily("#375DA1")))
	server, _ := serveIntegrityReleases(t, map[string]integrityRelease{"1.0.0": first, "2.0.0": second})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, trusted)
	_, err := pm.InstallPluginVersion(themeOwner, "1.0.0")
	require.NoError(t, err)

	kept := errors.New("kept")
	var asked []string
	pm.SetPrepareReplace(func(_ context.Context, id, verb, _ string) (func(), error) {
		asked = append(asked, verb+" "+id)
		return nil, kept
	}, nil)
	_, err = pm.InstallPluginVersion(themeOwner, "2.0.0") // Signed with a key that is not trusted.
	require.Error(t, err)
	require.Empty(t, asked)
	_, err = pm.InstallPluginFromPath(themeArchive(t, "3.0.0", themeFamily("#375DA1")))
	require.ErrorIs(t, err, kept)
	require.Equal(t, []string{"Update plugin " + themeOwner}, asked)
	require.Equal(t, "1.0.0", listedPlugin(t, pm, themeOwner).Metadata.Version)
}
