package plugin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	regclient "github.com/omniviewdev/registry"
)

func TestRegistryThemePreviewDoesNotInstall(t *testing.T) {
	const version = "1.0.0"
	family := themeFamily("#486884")
	cases := []struct {
		name      string
		version   string
		extra     []tarEntry
		alter     func(*RegistryThemeSelection)
		badSig    bool
		revoke    bool
		oversized bool
		wantError string
	}{
		{name: "signed release", version: version},
		{name: "signed release with its facts", version: version, extra: []tarEntry{{name: "contract.json", mode: 0o644, body: "{}"}}},
		{name: "wrong manifest version", version: "2.0.0", wantError: apperror.TypeValidation},
		{name: "signed executable", version: version, extra: []tarEntry{{name: "run.sh", mode: 0o755, body: "exit 0"}}, wantError: apperror.TypeValidation},
		{name: "signed undeclared family", version: version, extra: []tarEntry{{name: "themes/extra.theme.json", mode: 0o644, body: family}}, wantError: apperror.TypeValidation},
		{name: "signed script document", version: version, extra: []tarEntry{{name: "LICENSE", mode: 0o644, body: "#!example\n"}}, wantError: apperror.TypeValidation},
		{name: "different registry", version: version, alter: func(s *RegistryThemeSelection) { s.RegistrySource = "expired-source" }, wantError: apperror.TypePluginSelectionChanged},
		{name: "different release bytes", version: version, alter: func(s *RegistryThemeSelection) { s.ArtifactChecksum = strings.Repeat("a", 64) }, wantError: apperror.TypePluginSelectionChanged},
		{name: "bad signature", version: version, badSig: true, wantError: apperror.TypePluginVerificationFailed},
		{name: "trust changed during download", version: version, revoke: true, wantError: apperror.TypePluginSelectionChanged},
		{name: "oversized download", version: version, oversized: true, wantError: apperror.TypeValidation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, checksum, signature, key := signedArtifact(t, themeArchive(t, tc.version, family, tc.extra...))
			if tc.badSig {
				signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
			}
			pm := catalogManager(t, nil)
			server := serveRegistryThemePreview(t, pm, version, integrityRelease{data, checksum, signature}, tc.oversized, tc.revoke)
			pm.registryClient = registry.NewClient(server.URL)
			pm.registryClient.Configure(server.URL, key)
			before := pm.ListThemeFamilies()
			selection := RegistryThemeSelection{Version: version, Channel: "stable", RegistrySource: pm.primaryRegistry().Source, ArtifactChecksum: checksum}
			if tc.alter != nil {
				tc.alter(&selection)
			}
			service := &ThemeService{Mgr: pm}
			_, err := service.PreviewRegistryTheme(t.Context(), themeOwner, selection)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, apperror.TypeResourceForbidden, problem.Type)
			service.AuthorizeUserThemes = func(context.Context) bool { return true }
			families, err := service.PreviewRegistryTheme(t.Context(), themeOwner, selection)
			if tc.wantError == "" {
				require.NoError(t, err)
				require.Len(t, families, 1)
				require.JSONEq(t, family, string(families[0]))
			} else {
				require.ErrorAs(t, err, &problem)
				require.Equal(t, tc.wantError, problem.Type)
				require.Empty(t, families)
				if tc.oversized {
					require.ErrorIs(t, err, registry.ErrArtifactTooLarge)
				}
			}
			require.Empty(t, pm.ListPlugins())
			require.Equal(t, before, pm.ListThemeFamilies())
			_, err = os.Stat(pm.pluginsRoot.ResolvePath(themeOwner))
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func serveRegistryThemePreview(t *testing.T, pm *pluginManager, version string, release integrityRelease, oversized, revoke bool) *httptest.Server {
	t.Helper()
	size := len(release.data)
	if oversized {
		size = maxRegistryThemeArchive + 1
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/package":
			if oversized {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-16777215/%d", size))
				w.WriteHeader(http.StatusPartialContent)
				return
			}
			if revoke {
				pm.registryClient.Configure("http://"+r.Host, "")
			}
			http.ServeContent(w, r, "theme.tar.gz", time.Time{}, bytes.NewReader(release.data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, "http://"+r.Host+"/package", http.StatusFound)
		default:
			if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"version": version, "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]any{
					"checksum": release.checksum, "signature": release.signature, "size": size,
				}},
			}}); err != nil {
				t.Error(err)
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}
