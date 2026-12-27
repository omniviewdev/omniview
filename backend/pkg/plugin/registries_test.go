package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/keycustody"
	regclient "github.com/omniviewdev/registry"
)

type registryTestVault struct {
	mu    sync.Mutex
	items map[string]string
	reads atomic.Int32
}

func (*registryTestVault) Available() bool { return true }

func (s *registryTestVault) Get(ctx context.Context, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads.Add(1)
	if keycustody.PromptsAllowed(ctx) {
		return "", keycustody.ErrLocked
	}
	if token := s.items[id]; token != "" {
		return token, nil
	}
	return "", keycustody.ErrNoKey
}

func (s *registryTestVault) Set(_ context.Context, id, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[id] = token
	return nil
}

func (s *registryTestVault) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

func TestPrivateRegistryInstallsSignedThemeFromItsOwnOrigin(t *testing.T) {
	const (
		token        = "registry-test-credential"
		signedMarker = "signature-test-marker"
		version      = "1.0.0"
	)
	data, checksum, signature, key := signedArtifact(t, themeArchive(t, version, themeFamily("#81A1C1")))
	artifact := map[string]any{"checksum": checksum, "signature": signature, "size": len(data)}
	release := map[string]any{"version": version, "channel": "stable", "capabilities": []string{"themes"},
		"artifacts": map[string]any{regclient.CurrentPlatform(): artifact}}
	respond := func(w http.ResponseWriter, value any) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": value}); err != nil {
			t.Error(err)
		}
	}
	var artifactRequests atomic.Int32
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" {
			t.Error("the other origin received an authorization or referrer header")
		}
		switch r.URL.Path {
		case "/v1/plugins":
			respond(w, []map[string]any{{"id": "public-theme", "name": "Public theme"}})
		case "/v1/plugins/redirected":
			respond(w, map[string]any{"id": "redirected", "readme": "Public redirected README."})
		case "/artifact-hop":
			if r.URL.Query().Get("signature") != signedMarker {
				t.Error("the artifact's own signed URL was altered")
			}
			http.Redirect(w, r, "/artifact", http.StatusTemporaryRedirect)
		case "/artifact":
			artifactRequests.Add(1)
			http.ServeContent(w, r, "theme.tar.gz", time.Time{}, bytes.NewReader(data))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(public.Close)
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "Private catalog", http.StatusUnauthorized)
			return
		}
		switch path := strings.TrimPrefix(r.URL.Path, "/tenant"); {
		case path == "/v1/plugins":
			respond(w, []map[string]any{{"id": themeOwner, "name": "Private theme", "latest_version": version}})
		case path == "/v1/plugins/"+themeOwner+"/versions":
			respond(w, []any{release})
		case path == "/v1/plugins/"+themeOwner+"/versions/"+version:
			respond(w, release)
		case strings.HasPrefix(path, "/v1/plugins/"+themeOwner+"/download/"):
			http.Redirect(w, r, public.URL+"/artifact-hop?signature="+signedMarker, http.StatusFound)
		case path == "/v1/plugins/refusal":
			_, _ = fmt.Fprintf(w, `{"success":false,"message":%q}`, token)
		case path == "/v1/plugins/redirected":
			http.Redirect(w, r, public.URL+"/v1/plugins/redirected", http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(private.Close)

	vault := &registryTestVault{items: make(map[string]string)}
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(public.URL)
	pm.registries = newRegistrySet(pm, vault)
	type callerKey struct{}
	authorize := func(ctx context.Context) bool { return ctx.Value(callerKey{}) == true }
	service := &RegistryService{set: pm.registries, authorize: authorize}
	ctx := context.WithValue(t.Context(), callerKey{}, true)
	_, err := service.ListRegistries(t.Context())
	require.Error(t, err)
	require.NoError(t, service.SaveRegistry(ctx, "", "Team themes", private.URL+"/tenant/", key))
	before, err := service.ListRegistries(ctx)
	require.NoError(t, err)
	require.Len(t, before.Registries, 2)
	publicSource, team := before.Registries[0], before.Registries[1]
	require.Equal(t, private.URL+"/tenant", team.URL)
	_, err = service.ListRegistryPlugins(ctx, team.Source)
	require.ErrorContains(t, err, "denied access")

	require.NoError(t, service.SetRegistryToken(ctx, team.Source, token))
	current, err := service.ListRegistries(ctx)
	require.NoError(t, err)
	require.Zero(t, vault.reads.Load(), "listing does not read the token")
	oldSource := team.Source
	team = current.Registries[1]
	require.True(t, team.HasToken)
	require.NotEqual(t, oldSource, team.Source)
	require.ErrorIs(t, service.SaveRegistry(ctx, oldSource, "Stale editor", team.URL, ""), errRegistryEdited)
	require.ErrorIs(t, service.SetRegistryToken(ctx, oldSource, ""), errRegistryEdited)
	require.ErrorIs(t, service.RemoveRegistry(ctx, oldSource), errRegistryEdited)
	_, err = service.ListRegistryPlugins(ctx, oldSource)
	require.ErrorIs(t, err, registry.ErrRegistryChanged)
	privateCatalog, err := service.ListRegistryPlugins(ctx, team.Source)
	require.NoError(t, err)
	require.Len(t, privateCatalog, 1)
	require.Equal(t, themeOwner, privateCatalog[0].ID)
	publicCatalog, err := service.ListRegistryPlugins(ctx, publicSource.Source)
	require.NoError(t, err)
	require.Len(t, publicCatalog, 1)
	require.Equal(t, "public-theme", publicCatalog[0].ID)
	readme, err := service.GetRegistryReadme(ctx, team.Source, "redirected")
	require.NoError(t, err)
	require.Equal(t, "Public redirected README.", readme)
	_, err = service.GetRegistryReadme(ctx, team.Source, "refusal")
	require.Error(t, err)
	require.NotContains(t, err.Error(), token)

	history, err := service.GetRegistryReleaseHistory(ctx, team.Source, themeOwner, "", 0)
	require.NoError(t, err)
	require.Len(t, history.Versions, 1)
	listed := history.Versions[0]
	require.Equal(t, team.Source, listed.RegistrySource)
	require.Equal(t, checksum, listed.ArtifactChecksum)
	selection := RegistryRelease{Version: listed.Version, Channel: "stable", RegistrySource: listed.RegistrySource, ArtifactChecksum: listed.ArtifactChecksum}
	binding := &ServiceWrapper{Mgr: pm, AuthorizePrivateRegistry: authorize}
	reads := vault.reads.Load()
	_, err = binding.InstallRegistryRelease(t.Context(), themeOwner, selection)
	require.Error(t, err)
	require.Equal(t, reads, vault.reads.Load(), "an unauthorized install cannot try the token")
	_, err = binding.InstallRegistryRelease(ctx, themeOwner, selection)
	require.NoError(t, err)
	require.EqualValues(t, 1, artifactRequests.Load())
	require.Len(t, pm.ListThemeFamilies().Owners, 1)

	settings, err := pm.stateRoot.ReadFile(registrySettingsFile)
	require.NoError(t, err)
	require.NotContains(t, string(settings), token)
	wire, err := json.Marshal(current)
	require.NoError(t, err)
	require.NotContains(t, string(wire), token)

	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot, restarted.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	restarted.registryClient = registry.NewClient(public.URL)
	restarted.registries = newRegistrySet(restarted, vault)
	require.NoError(t, restarted.Initialize(ctx))
	proof := listedPlugin(t, restarted, themeOwner).ArchiveProvenance
	require.Equal(t, plugintypes.ArchiveRegistry, proof.Kind)
	require.Equal(t, team.ID, proof.RegistryID)
	require.Equal(t, "Team themes", proof.RegistryName)
	require.Equal(t, team.URL, proof.RegistryURL)
	require.Equal(t, checksum, proof.VerifiedSHA256)
	client, source, err := restarted.registryClientForPlugin(ctx, themeOwner)
	require.NoError(t, err)
	require.Equal(t, team.ID, source.ID)
	require.NotEqual(t, team.Source, source.Source)
	require.NoError(t, restarted.registries.remove(ctx, source.Source))
	_, _, err = restarted.registryClientForPlugin(ctx, themeOwner)
	require.ErrorIs(t, err, registry.ErrRegistryChanged)
	_, err = client.ListPlugins(ctx)
	require.ErrorIs(t, err, errRegistryNoToken)
	require.Equal(t, proof, listedPlugin(t, restarted, themeOwner).ArchiveProvenance)
}

func TestRegistryPromptOutlivesWindowButHasDeadline(t *testing.T) {
	window, closeWindow := context.WithCancel(t.Context())
	prompt, cancel := registryPromptContext(window)
	defer cancel()
	closeWindow()
	require.NoError(t, prompt.Err())
	deadline, bounded := prompt.Deadline()
	require.True(t, bounded)
	require.Positive(t, time.Until(deadline))
	require.LessOrEqual(t, time.Until(deadline), registryPromptTimeout)
}

func TestRegistryCredentialsRequireHTTPSBeyondLoopback(t *testing.T) {
	for _, url := range []string{
		"http://registry.example.com", "http://192.168.1.8", "https://name:password@registry.example.com",
		"https://registry.example.com?token=secret", "https://registry.example.com/#secret", "https://registry.example.com/tenant/../other",
		"https://registry.example.com/tenant%5Cother",
	} {
		_, err := normalizeRegistryURL(url)
		require.ErrorIs(t, err, errRegistryURL)
	}
	for input, expected := range map[string]string{
		"http://127.0.0.1:57113/":                  "http://127.0.0.1:57113",
		"http://[::1]:57113/":                      "http://[::1]:57113",
		"https://REGISTRY.example.com:443/tenant/": "https://registry.example.com/tenant",
	} {
		got, err := normalizeRegistryURL(input)
		require.NoError(t, err)
		require.Equal(t, expected, got)
	}
}

func TestHostChannelSyncLeavesLocalThemeUnsigned(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a local archive must never be looked up for automatic registry updates")
		_, _ = io.WriteString(w, `{"success":true,"data":[]}`)
	}))
	t.Cleanup(server.Close)
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	pm.syncHostChannelPlugins(t.Context())
	require.Equal(t, plugintypes.ArchiveLocal, listedPlugin(t, pm, themeOwner).ArchiveProvenance.Kind)
}

// "Official" is Omniview's word: the registry of this build says it of its plugins, and a registry that a person added cannot say it of its own.
func TestOnlyTheBuiltInRegistryCallsItsPluginsOfficial(t *testing.T) {
	serve := func() string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{{"id": "kubernetes", "official": true}}})
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(serve())
	pm.registries = newRegistrySet(pm, &registryTestVault{items: make(map[string]string)})
	service := &RegistryService{set: pm.registries, authorize: func(context.Context) bool { return true }}
	require.NoError(t, service.SaveRegistry(t.Context(), "", "Team plugins", serve(), ""))
	registries, err := service.ListRegistries(t.Context())
	require.NoError(t, err)
	require.Len(t, registries.Registries, 2)

	for _, source := range registries.Registries {
		plugins, listErr := service.ListRegistryPlugins(t.Context(), source.Source)
		require.NoError(t, listErr)
		require.Len(t, plugins, 1)
		require.Equal(t, source.Builtin, plugins[0].Official, source.Name)
	}
}

// personsVault is a token store that asks a person when a person's own action reads, as the Secret Service's does. It notes,
// for each read, whether it was one under which the person could be asked.
type personsVault struct {
	registryTestVault
	asked []bool
	// left is the time that the first read of each call had, when it had an end.
	left []time.Duration
}

func (*personsVault) PromptsForAPerson() {}

func (v *personsVault) Get(ctx context.Context, _ string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.asked = append(v.asked, keycustody.PromptsAllowed(ctx))
	var left time.Duration
	if end, bounded := ctx.Deadline(); bounded {
		left = time.Until(end)
	}
	v.left = append(v.left, left)
	return "a-token", nil
}

func (v *personsVault) reads() []bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	asked := v.asked
	v.asked, v.left = nil, nil
	return asked
}

// The token is read for every request. What a person starts in the window may ask them; what the host starts by itself may not.
func TestWhatAPersonStartsReadsTheTokenSoThatTheyCanBeAsked(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	vault := &personsVault{registryTestVault: registryTestVault{items: map[string]string{}}}
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient("https://public.example.test")
	pm.registries = newRegistrySet(pm, vault)
	allow := func(context.Context) bool { return true }
	service := &RegistryService{set: pm.registries, authorize: allow}
	require.NoError(t, service.SaveRegistry(t.Context(), "", "Team", server.URL, ""))
	listed, err := service.ListRegistries(t.Context())
	require.NoError(t, err)
	require.NoError(t, service.SetRegistryToken(t.Context(), listed.Registries[1].Source, "a-token"))
	listed, err = service.ListRegistries(t.Context())
	require.NoError(t, err)
	source := listed.Registries[1].Source
	selection := RegistryRelease{Version: "1.0.0", Channel: "stable", RegistrySource: source, ArtifactChecksum: strings.Repeat("a", 64)}
	binding := &ServiceWrapper{Mgr: pm, AuthorizePrivateRegistry: allow}
	all := func(asked []bool, want bool, what string) {
		t.Helper()
		require.NotEmpty(t, asked, what)
		for _, got := range asked {
			assert.Equal(t, want, got, what)
		}
	}

	firstRead := func(what string) {
		t.Helper()
		vault.mu.Lock()
		defer vault.mu.Unlock()
		require.NotEmpty(t, vault.left, what)
		// The prompt has its own time, which is longer than a request's.
		assert.Greater(t, vault.left[0], time.Minute, what)
		assert.LessOrEqual(t, vault.left[0], registryPromptTimeout, what)
	}
	_, _ = service.ListRegistryPlugins(t.Context(), source)
	firstRead("the catalogue")
	all(vault.reads(), true, "the catalogue that a person opens")
	_, _ = service.GetRegistryReadme(t.Context(), source, "a-plugin")
	all(vault.reads(), true, "a page of the catalogue")
	_, _ = binding.InstallRegistryRelease(t.Context(), "a-plugin", selection)
	firstRead("an install")
	all(vault.reads(), true, "an install or an update that a person presses")

	client, _, err := pm.registryClientForSource(t.Context(), source)
	require.NoError(t, err)
	_, _ = client.ListPlugins(t.Context())
	all(vault.reads(), false, "a read of the host's own")
	_, _ = pm.InstallRegistryRelease("a-plugin", selection)
	all(vault.reads(), false, "an install that no window asked for")
}

// The catalogue shows the sentence that it is given, so a wait that ran out is one too, and not the words of a context.
func TestAReadThatRanOutOfTimeIsSaidInWords(t *testing.T) {
	err := registryReadError(fmt.Errorf("get: %w", context.DeadlineExceeded))

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotContains(t, err.Error(), "context")
}
