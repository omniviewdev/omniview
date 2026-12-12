package plugin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	regclient "github.com/omniviewdev/registry"
)

func TestMarketplaceInstallKeepsReviewedArtifact(t *testing.T) {
	t.Run("disable waits for a signed update with unchanged trust", func(t *testing.T) {
		testMarketplaceInstall(t, false, false)
	})
	t.Run("key revoked during signed download", func(t *testing.T) {
		testMarketplaceInstall(t, false, true)
	})
	t.Run("same version republished with different signed bytes", func(t *testing.T) {
		testMarketplaceInstall(t, true, false)
	})
}

//nolint:gocognit // This test drives the publication and refusal outcomes of a real signed transaction.
func testMarketplaceInstall(t *testing.T, republished, revoked bool) {
	pm := newTestManager(t)
	const id = "flux"
	installExtension(t, pm, id)
	current, lookupErr := pm.GetPlugin(id)
	require.NoError(t, lookupErr)
	data, checksum, signature, key := signedArtifact(t, extensionPackage(t, id, ""))
	reviewedChecksum := checksum
	if republished {
		oldPackage := extensionPackage(t, id, "", tarEntry{name: "assets/reviewed.js", mode: 0644, body: "reviewed package"})
		_, oldChecksum, inspectErr := inspectLocalArchive(oldPackage)
		require.NoError(t, inspectErr)
		reviewedChecksum = oldChecksum
		require.NotEqual(t, reviewedChecksum, checksum)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/artifact":
			if !republished && r.Method == http.MethodGet {
				close(entered)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, "http://"+r.Host+"/artifact", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/versions"):
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{{
				"version": "2.0.0", "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]string{"checksum": reviewedChecksum}},
			}}})
		default:
			if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"version": "2.0.0", "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]any{
					"checksum": checksum, "signature": signature, "size": len(data),
				}},
			}}); err != nil {
				t.Error(err)
			}
		}
	}))
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, key)
	history, historyErr := pm.GetMarketplaceReleaseHistory(t.Context(), id, "", 1)
	require.NoError(t, historyErr)
	require.Len(t, history.Versions, 1)
	selection := MarketplaceRelease{Version: "2.0.0", Channel: "stable", RegistrySource: history.Versions[0].RegistrySource,
		ArtifactChecksum: history.Versions[0].ArtifactChecksum,
		PreviousVersion:  &current.Metadata.Version, PreviousRevision: current.Revision}
	if republished {
		_, err := pm.InstallMarketplaceRelease(id, selection)
		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem)
		require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
		require.Equal(t, "Marketplace package changed", problem.Title)
		after, snapshotErr := pm.GetPlugin(id)
		require.NoError(t, snapshotErr)
		require.Equal(t, current.Revision, after.Revision)
		require.Equal(t, current.Metadata.Version, after.Metadata.Version)
		require.True(t, after.Enabled)
		return
	}
	installed, disabled := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := pm.InstallMarketplaceRelease(id, selection)
		installed <- err
	}()
	select {
	case <-entered:
	case err := <-installed:
		t.Fatalf("install did not reach the download: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("install did not reach the download")
	}
	if revoked {
		pm.registryClient.Configure(server.URL, "invalid replacement key")
	}
	attempted := make(chan struct{})
	go func() {
		close(attempted)
		_, err := pm.SetPluginEnabled(id, false)
		disabled <- err
	}()
	<-attempted
	select {
	case err := <-disabled:
		t.Fatalf("disable completed before the package change: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	for _, done := range []chan error{installed, disabled} {
		select {
		case err := <-done:
			if done == installed && revoked {
				var problem *apperror.AppError
				require.ErrorAs(t, err, &problem)
				require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
			} else {
				require.NoError(t, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("disable and package change deadlocked")
		}
	}
	result, err := pm.GetPlugin(id)
	require.NoError(t, err)
	if revoked {
		require.Equal(t, current.Metadata.Version, result.Metadata.Version)
		require.Equal(t, current.Revision, result.Revision)
		require.Equal(t, current.ArchiveProvenance, result.ArchiveProvenance)
	} else {
		require.Equal(t, "2.0.0", result.Metadata.Version)
		require.NotEqual(t, current.Revision, result.Revision)
		require.Equal(t, checksum, result.ArchiveProvenance.VerifiedSHA256)
	}
	require.False(t, result.Enabled)
}

func TestOrdinaryPluginReloadKeepsReviewedPackageRevision(t *testing.T) {
	pm := newTestManager(t)
	installExtension(t, pm, "flux")
	before, err := pm.GetPlugin("flux")
	require.NoError(t, err)
	after, err := pm.ReloadPlugin("flux")
	require.NoError(t, err)
	require.NotEmpty(t, before.Revision)
	require.Equal(t, before.Revision, after.Revision)
}
