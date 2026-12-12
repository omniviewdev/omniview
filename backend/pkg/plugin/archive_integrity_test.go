package plugin

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/keycustody"
	regclient "github.com/omniviewdev/registry"
)

type integrityRelease struct {
	data      []byte
	checksum  string
	signature string
}

func signedTestRelease(t *testing.T, archive string) (integrityRelease, string) {
	t.Helper()
	data, checksum, signature, key := signedArtifact(t, archive)
	return integrityRelease{data, checksum, signature}, key
}

func (r integrityRelease) metadata(version string) map[string]any {
	return map[string]any{"version": version, "channel": "stable", "capabilities": []string{"themes"}, "artifacts": map[string]any{
		regclient.CurrentPlatform(): map[string]any{"checksum": r.checksum, "signature": r.signature, "size": len(r.data)},
	}}
}

// The real client resolves version metadata, follows the download endpoint and
// reads the compressed HTTP range. No verifier or installer is substituted.
func serveIntegrityReleases(t *testing.T, releases map[string]integrityRelease) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
		if len(p) == 2 && p[0] == "archive" {
			if release, ok := releases[p[1]]; ok {
				downloads.Add(1)
				http.ServeContent(w, req, "theme.tar.gz", time.Time{}, bytes.NewReader(release.data))
				return
			}
		}
		if len(p) < 4 || p[0] != "v1" || p[1] != "plugins" || p[2] != themeOwner {
			http.NotFound(w, req)
			return
		}
		if p[3] == "download" && len(p) == 6 {
			http.Redirect(w, req, "http://"+req.Host+"/archive/"+p[4], http.StatusFound)
			return
		}
		if p[3] == "versions" {
			if result := integrityVersions(releases, p[4:]); result != nil {
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": result}))
				return
			}
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(server.Close)
	return server, &downloads
}

func integrityVersions(releases map[string]integrityRelease, segments []string) any {
	switch len(segments) {
	case 0:
		items := make([]map[string]any, 0, len(releases))
		for version, release := range releases {
			items = append(items, release.metadata(version))
		}
		return items
	case 1:
		if release, ok := releases[segments[0]]; ok {
			return release.metadata(segments[0])
		}
	}
	return nil
}

func requireRejectedVerification(t *testing.T, err error, reason string) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, apperror.TypePluginVerificationFailed, problem.Type)
	require.Contains(t, problem.Detail, reason)
	require.Contains(t, problem.Detail, "Nothing was installed")
	require.Contains(t, problem.Detail, "contact the registry administrator")
}

func TestRegistryIntegrityNeverPublishesRejectedTheme(t *testing.T) {
	original := themeFamily("#81A1C1")
	old, trusted := signedTestRelease(t, themeArchive(t, "1.0.0", original))
	otherArchive := themeArchive(t, "2.0.0", themeFamily("#375DA1"))
	other, _ := signedTestRelease(t, otherArchive)
	for _, tc := range []struct {
		name    string
		release integrityRelease
		reason  string
		swap    bool
	}{
		{"changed archive bytes", integrityRelease{other.data, old.checksum, old.signature}, "checksum", false},
		{"unsigned registry archive", integrityRelease{other.data, other.checksum, ""}, "did not supply a signature", false},
		{"malformed signature", integrityRelease{other.data, other.checksum, "!"}, "not valid", false},
		{"different signing key", other, "not valid", false},
		{"file replaced after signed download", old, "checksum", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := serveIntegrityReleases(t, map[string]integrityRelease{"1.0.0": old, "2.0.0": tc.release})
			pm := newTestManager(t)
			pm.registryClient = registry.NewClient(server.URL)
			pm.registryClient.Configure(server.URL, trusted)
			attempt := func() error {
				if !tc.swap {
					_, err := pm.InstallPluginVersion(themeOwner, "2.0.0")
					return err
				}
				lock := pm.installOpsLock(themeOwner)
				lock.Lock()
				defer lock.Unlock()
				path, verified, err := pm.downloadMarketplaceArchive(t.Context(), themeOwner, "2.0.0", nil, true)
				require.NoError(t, err)
				defer os.Remove(path)
				require.NoError(t, os.WriteFile(path, other.data, 0600))
				_, err = pm.installPluginArchive(t.Context(), path, themeOwner, "2.0.0", "", verified, nil)
				return err
			}

			before := archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath(""))
			requireRejectedVerification(t, attempt(), tc.reason)
			require.Equal(t, before, archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath("")))
			require.Empty(t, pm.ListPlugins())
			require.Empty(t, pm.ListThemeFamilies().Owners)
			states, err := pm.readPluginStateJSON()
			require.NoError(t, err)
			require.Empty(t, states)

			_, err = pm.InstallPluginVersion(themeOwner, "1.0.0")
			require.NoError(t, err)
			installed := listedPlugin(t, pm, themeOwner)
			require.Equal(t, plugintypes.ArchiveRegistry, installed.ArchiveProvenance.Kind)
			require.Equal(t, old.checksum, installed.ArchiveProvenance.VerifiedSHA256)
			require.Equal(t, server.URL, installed.ArchiveProvenance.RegistryURL)
			active := pm.ListThemeFamilies()
			require.Equal(t, original, onlyThemeDocument(t, active))
			before = archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath(""))
			persisted, err := pm.stateRoot.ReadFile(stateFileName)
			require.NoError(t, err)

			requireRejectedVerification(t, attempt(), tc.reason)
			require.Equal(t, before, archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath("")))
			require.Equal(t, installed, listedPlugin(t, pm, themeOwner))
			require.Equal(t, active, pm.ListThemeFamilies())
			after, err := pm.stateRoot.ReadFile(stateFileName)
			require.NoError(t, err)
			require.Equal(t, persisted, after)
		})
	}
}

func TestArchiveReceiptTracksInstallRatherThanIdenticalBytes(t *testing.T) {
	pm := newTestManager(t)
	archive := themeArchive(t, "1.0.0", themeFamily("#81A1C1"))
	local := plugintypes.ArchiveProvenance{Kind: plugintypes.ArchiveLocal}
	pick, err := pm.previewLocalPlugin(archive, false)
	require.NoError(t, err)
	require.NoError(t, pm.InstallNewLocalPlugin(pick.Token), "no registry, custom trust setting, or signing key for local installs")
	require.Equal(t, local, listedPlugin(t, pm, themeOwner).ArchiveProvenance, "a picker digest is not a signature")

	release, key := signedTestRelease(t, archive)
	server, _ := serveIntegrityReleases(t, map[string]integrityRelease{"1.0.0": release})
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, key)
	_, err = pm.InstallPluginVersion(themeOwner, "1.0.0")
	require.NoError(t, err)
	receipt := listedPlugin(t, pm, themeOwner).ArchiveProvenance
	require.Equal(t, plugintypes.ArchiveRegistry, receipt.Kind)
	require.Equal(t, release.checksum, receipt.VerifiedSHA256)
	require.Equal(t, server.URL, receipt.RegistryURL)
	require.NotEmpty(t, receipt.RegistryID)
	require.NotEmpty(t, receipt.RegistryName)
	_, err = pm.ReloadPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, receipt, listedPlugin(t, pm, themeOwner).ArchiveProvenance)
	_, err = pm.SetPluginEnabled(themeOwner, false)
	require.NoError(t, err)
	_, err = pm.SetPluginEnabled(themeOwner, true)
	require.NoError(t, err)
	_, err = pm.LoadPlugin(themeOwner, nil)
	require.NoError(t, err)
	require.Equal(t, receipt, listedPlugin(t, pm, themeOwner).ArchiveProvenance)
	pm.Shutdown()
	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot, restarted.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	require.NoError(t, restarted.Initialize(t.Context()))
	require.Equal(t, receipt, listedPlugin(t, restarted, themeOwner).ArchiveProvenance, "restart does not need a live registry")

	_, err = restarted.InstallPluginFromPath(archive)
	require.NoError(t, err)
	require.Equal(t, local, listedPlugin(t, restarted, themeOwner).ArchiveProvenance, "local reinstall must not inherit a previous signature")
	states, err := restarted.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, local, states[0].ArchiveProvenance)
}

func TestReviewedReleaseCannotReplaceAnotherRegistrysSignedTheme(t *testing.T) {
	pm := newTestManager(t)
	first, keyA := signedTestRelease(t, themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	second, keyB := signedTestRelease(t, themeArchive(t, "2.0.0", themeFamily("#375DA1")))
	a, _ := serveIntegrityReleases(t, map[string]integrityRelease{"1.0.0": first})
	b, downloads := serveIntegrityReleases(t, map[string]integrityRelease{"2.0.0": second})
	pm.registryClient = registry.NewClient(a.URL)
	pm.registryClient.Configure(a.URL, keyA)
	pm.marketplaceRegistries = newMarketplaceRegistrySet(pm, keycustody.NewRegistryTokenStore())
	sourceB, err := pm.marketplaceRegistries.save("", "Second registry", b.URL, keyB)
	require.NoError(t, err)
	_, err = pm.InstallPluginVersion(themeOwner, "1.0.0")
	require.NoError(t, err)
	before := listedPlugin(t, pm, themeOwner)
	active := pm.ListThemeFamilies()
	bytesBefore := archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath(""))
	clientB, _, err := pm.marketplaceClientForSource(t.Context(), sourceB.Source)
	require.NoError(t, err)
	releases, _, err := clientB.GetPluginVersionsPage(t.Context(), themeOwner, "stable", 0)
	require.NoError(t, err)
	require.Len(t, releases, 1)
	review := releases[0]
	require.Equal(t, second.checksum, review.ArtifactChecksum)
	selection := MarketplaceRelease{
		Version: review.Version, Channel: "stable", RegistrySource: review.RegistrySource, ArtifactChecksum: review.ArtifactChecksum,
		PreviousVersion: &before.Metadata.Version, PreviousRevision: before.Revision,
	}
	_, err = pm.installMarketplaceRelease(themeOwner, selection, false)
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, http.StatusForbidden, problem.Status, "a non-host caller cannot acquire B’s private release")
	_, err = pm.InstallMarketplaceRelease(themeOwner, selection)
	require.ErrorAs(t, err, &problem)
	require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
	require.Contains(t, problem.Title, "another registry")
	require.Zero(t, downloads.Load(), "a valid signature in B cannot authorize replacing A, even for the same plugin ID")
	require.Equal(t, before, listedPlugin(t, pm, themeOwner))
	require.Equal(t, active, pm.ListThemeFamilies())
	require.Equal(t, bytesBefore, archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath("")))
}

func reviewedIntegrityPair(t *testing.T, pm *pluginManager, private bool, candidate string) (MarketplaceRegistry, MarketplaceRelease, MarketplaceRelease) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	releases := make(map[string]integrityRelease)
	for version, tarball := range map[string]string{"1.0.0": themeArchive(t, "1.0.0", themeFamily("#81A1C1")), "2.0.0": candidate} {
		data, digest, signature := signTestArchive(t, tarball, key)
		releases[version] = integrityRelease{data, digest, signature}
	}
	server, _ := serveIntegrityReleases(t, releases)
	pm.registryClient = registry.NewClient(server.URL + "/unused-primary")
	var origin MarketplaceRegistry
	if private {
		pm.marketplaceRegistries = newMarketplaceRegistrySet(pm, keycustody.NewRegistryTokenStore())
		origin, err = pm.marketplaceRegistries.save("", "Private fixture", server.URL, hex.EncodeToString(pub))
		require.NoError(t, err)
	} else {
		pm.registryClient.Configure(server.URL, hex.EncodeToString(pub))
		origin = pm.primaryMarketplace()
	}
	review := func(version string) MarketplaceRelease {
		return MarketplaceRelease{Version: version, Channel: "stable", RegistrySource: origin.Source,
			ArtifactChecksum: releases[version].checksum, DataOnlyTheme: true}
	}
	return origin, review("1.0.0"), review("2.0.0")
}

func TestTrustRevokedDuringCandidateStartupCannotPublish(t *testing.T) {
	for _, kind := range []string{"primary", "private"} {
		t.Run(kind, func(t *testing.T) {
			pm := newTestManager(t)
			origin, old, update := reviewedIntegrityPair(t, pm, kind == "private", themeArchive(t, "2.0.0", themeFamily("#375DA1")))
			_, err := pm.InstallMarketplaceRelease(themeOwner, old)
			require.NoError(t, err)
			previous := listedPlugin(t, pm, themeOwner)
			update.PreviousVersion, update.PreviousRevision = &previous.Metadata.Version, previous.Revision
			beforeFiles := archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath(""))
			beforeTheme := onlyThemeDocument(t, pm.ListThemeFamilies())
			persisted, err := pm.stateRoot.ReadFile(stateFileName)
			require.NoError(t, err)
			var revoked bool
			var revokeErr error
			pm.emitter = extensionEventFunc(func(event string, data ...any) {
				if event != EventStateChange || revoked {
					return
				}
				payload, ok := data[0].(StateChangePayload)
				require.True(t, ok)
				if payload.To != lifecycle.PhaseRunning {
					return
				}
				revoked = true // The candidate has started, but is not durably committed.
				if kind == "private" {
					revokeErr = pm.marketplaceRegistries.remove(t.Context(), origin.Source)
				} else {
					pm.registryClient.Configure(origin.URL, "revoked key")
				}
			})
			_, err = pm.InstallMarketplaceRelease(themeOwner, update)
			require.True(t, revoked)
			require.NoError(t, revokeErr)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
			current := listedPlugin(t, pm, themeOwner)
			require.Equal(t, previous.Metadata.Version, current.Metadata.Version)
			require.Equal(t, previous.Revision, current.Revision)
			require.Equal(t, previous.ArchiveProvenance, current.ArchiveProvenance)
			require.Equal(t, string(lifecycle.PhaseRunning), current.Phase)
			require.Equal(t, beforeTheme, onlyThemeDocument(t, pm.ListThemeFamilies()))
			require.Equal(t, beforeFiles, archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath("")))
			after, err := pm.stateRoot.ReadFile(stateFileName)
			require.NoError(t, err)
			require.Equal(t, persisted, after)
		})
	}
}

func TestReviewedDataOnlyThemeRejectsSignedMixedPackage(t *testing.T) {
	mixed := writeTestTarball(t, []tarEntry{
		{name: pluginMetaFile, mode: 0644, body: "id: arctic\nversion: 2.0.0\ncapabilities: [themes, ui]\nthemes:\n  families: [" + themePath + "]\n"},
		{name: themePath, mode: 0644, body: themeFamily("#375DA1")},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
	})
	for _, kind := range []string{"primary", "private"} {
		t.Run(kind, func(t *testing.T) {
			pm := newTestManager(t)
			_, old, update := reviewedIntegrityPair(t, pm, kind == "private", mixed)
			attempt := func() {
				t.Helper()
				files := archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath(""))
				themes := pm.ListThemeFamilies()
				inventory := pm.ListPlugins()
				_, err := pm.InstallMarketplaceRelease(themeOwner, update)
				var problem *apperror.AppError
				require.ErrorAs(t, err, &problem)
				require.Equal(t, apperror.TypePluginThemeConsentMismatch, problem.Type)
				require.Contains(t, problem.Detail, "Nothing was installed")
				require.Equal(t, files, archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath("")))
				require.Equal(t, themes, pm.ListThemeFamilies())
				require.Equal(t, inventory, pm.ListPlugins())
			}
			attempt() // No prior installation.
			_, err := pm.InstallMarketplaceRelease(themeOwner, old)
			require.NoError(t, err)
			previous := listedPlugin(t, pm, themeOwner)
			update.PreviousVersion, update.PreviousRevision = &previous.Metadata.Version, previous.Revision
			attempt() // Existing signed installation stays active.
			files := archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath(""))
			_, err = pm.InstallPluginVersion(themeOwner, update.Version)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, apperror.TypePluginThemeConsentMismatch, problem.Type, "a version number alone cannot grant code execution")
			require.Equal(t, previous, listedPlugin(t, pm, themeOwner))
			require.Equal(t, files, archiveDeadRuntimeTree(t, pm.pluginsRoot.ResolvePath("")))
			update.DataOnlyTheme = false // Control: a user explicitly agreed to plugin code.
			_, err = pm.InstallMarketplaceRelease(themeOwner, update)
			require.NoError(t, err)
			require.FileExists(t, pm.pluginsRoot.ResolvePath(themeOwner+"/assets/entry.js"))
			require.Equal(t, update.ArtifactChecksum, listedPlugin(t, pm, themeOwner).ArchiveProvenance.VerifiedSHA256)
			require.Equal(t, themeFamily("#375DA1"), onlyThemeDocument(t, pm.ListThemeFamilies()))
		})
	}
}

func TestRegistryDownloadErrorDoesNotExposeRemoteText(t *testing.T) {
	release, key := signedTestRelease(t, themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	const canary = "private-download-diagnostic-canary"
	for _, failure := range []string{"error envelope", "artifact URL"} {
		t.Run(failure, func(t *testing.T) {
			pm := newTestManager(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch {
				case failure == "error envelope":
					_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "message": canary})
				case strings.Contains(req.URL.Path, "/download/"):
					http.Redirect(w, req, "http://"+req.Host+"/artifact?access="+canary, http.StatusFound)
				case req.URL.Path == "/artifact":
					conn, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close() // net/http wraps the failed request with its full signed URL.
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": release.metadata("1.0.0")})
				}
			}))
			t.Cleanup(server.Close)
			pm.registryClient = registry.NewClient(server.URL)
			pm.registryClient.Configure(server.URL, key)
			var published string
			pm.emitter = extensionEventFunc(func(event string, data ...any) {
				if event == EventUpdateError {
					payload, ok := data[0].(UpdateErrorPayload)
					require.True(t, ok)
					published = payload.Error
				}
			})
			_, err := pm.InstallPluginVersion(themeOwner, "1.0.0")
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, apperror.TypePluginInstallFailed, problem.Type)
			require.Contains(t, problem.Detail, "registry connection")
			require.NotContains(t, err.Error(), canary)
			require.Equal(t, err.Error(), published, "events must not reintroduce untrusted response text")
			require.Empty(t, pm.ListThemeFamilies().Owners)
			require.NoDirExists(t, pm.pluginsRoot.ResolvePath(themeOwner))
		})
	}
}

func TestPluginLoadBindingCannotIssueArchiveReceipt(t *testing.T) {
	pm := newTestManager(t)
	require.NoError(t, pm.pluginsRoot.MkdirAll(themeOwner, 0700))
	archive := themeArchive(t, "1.0.0", themeFamily("#81A1C1"))
	require.NoError(t, unpackPluginArchive(archive, pm.pluginsRoot.ResolvePath(themeOwner), "", nil))
	var options LoadPluginOptions
	err := json.Unmarshal([]byte(`{"ExistingState":{"id":"arctic","enabled":true,"archiveProvenance":{"kind":"registry","registryID":"fake","registryName":"Fake","verifiedSHA256":"abc"}}}`), &options)
	require.NoError(t, err)
	info, err := pm.LoadPlugin(themeOwner, &options)
	require.NoError(t, err)
	require.Zero(t, info.ArchiveProvenance)
}
