package plugin

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// The manager is nil: a wrapper that ends a plugin before the person allowed it panics.
func TestNoPluginEndsBeforeThePersonAllowsIt(t *testing.T) {
	kept := errors.New("kept")
	for verb, end := range map[string]func(*ServiceWrapper) error{
		"Reload plugin":    func(s *ServiceWrapper) error { _, err := s.ReloadPlugin(t.Context(), "acme"); return err },
		"Disable plugin":   func(s *ServiceWrapper) error { _, err := s.SetPluginEnabled(t.Context(), "acme", false); return err },
		"Uninstall plugin": func(s *ServiceWrapper) error { _, err := s.UninstallPlugin(t.Context(), "acme"); return err },
		"Unlink plugin":    func(s *ServiceWrapper) error { _, err := s.UnlinkDevPlugin(t.Context(), "acme"); return err },
		"Update plugin": func(s *ServiceWrapper) error {
			_, err := s.InstallPluginVersion(t.Context(), "acme", "2.0.0")
			return err
		},
	} {
		var asked string
		s := &ServiceWrapper{Mgr: nil, AuthorizePrivateRegistry: nil, AuthorizeLocalInstall: nil, ApproveInstall: nil, AuthorizeMainWindow: nil,
			PrepareEnd: func(_ context.Context, id, verb, _ string) (func(), error) {
				asked = verb + " " + id
				return nil, kept
			}}
		require.ErrorIs(t, end(s), kept)
		require.Equal(t, verb+" acme", asked)
	}
}
