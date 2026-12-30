package plugin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	regclient "github.com/omniviewdev/registry"
)

// batchRegistry answers the batch update check and records who was asked about.
type batchRegistry struct {
	*httptest.Server

	mu       sync.Mutex
	asked    [][]regclient.InstalledPlugin
	others   int // Requests to any other path.
	status   int // Nonzero: the batch check answers this status.
	answers  map[string]regclient.PluginUpdate
	onAnswer func()
}

func newBatchRegistry(t *testing.T, answers map[string]regclient.PluginUpdate) *batchRegistry {
	t.Helper()
	b := &batchRegistry{answers: answers}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if r.URL.Path != "/v1/plugins/updates" {
			b.others++
			http.NotFound(w, r)
			return
		}
		assert.Equal(t, http.MethodPost, r.Method)
		assert.NotEmpty(t, r.URL.Query().Get("ide_version"))
		var body struct {
			Platform string                      `json:"platform"`
			Plugins  []regclient.InstalledPlugin `json:"plugins"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, regclient.CurrentPlatform(), body.Platform)
		b.asked = append(b.asked, body.Plugins)
		if b.status != 0 {
			http.Error(w, "boom https://secret.example/token", b.status)
			return
		}
		data := make([]regclient.PluginUpdate, 0, len(body.Plugins))
		for _, plugin := range body.Plugins {
			answer, ok := b.answers[plugin.ID]
			if !ok {
				answer = regclient.PluginUpdate{Status: regclient.UpdateNotFound}
			}
			answer.ID = plugin.ID
			data = append(data, answer)
		}
		if b.onAnswer != nil {
			b.onAnswer()
		}
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data}))
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *batchRegistry) askedIDs() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	batches := [][]string{}
	for _, plugins := range b.asked {
		ids := []string{}
		for _, plugin := range plugins {
			ids = append(ids, plugin.ID)
		}
		slices.Sort(ids)
		batches = append(batches, ids)
	}
	return batches
}

func offers(version, channel string) regclient.PluginUpdate {
	return regclient.PluginUpdate{
		Status: regclient.UpdateAvailable, ChannelActive: true,
		Target: &regclient.UpdateTarget{Version: version, Channel: channel, Checksum: reviewTestChecksum},
	}
}

func TestPluginUpdatesComeFromOneBatch(t *testing.T) {
	blocked := func(reason regclient.BlockReason) regclient.PluginUpdate {
		return regclient.PluginUpdate{Status: regclient.UpdateCurrent, Blocked: &regclient.BlockedUpdate{
			Version: "2.0.0", Reason: reason, MinIDEVersion: "9.0.0", MaxIDEVersion: "0.1.0",
		}}
	}
	withdrawn := offers("1.1.0", "")
	withdrawn.InstalledWithdrawn = true
	server := newBatchRegistry(t, map[string]regclient.PluginUpdate{
		"a-old-host": blocked(regclient.BlockHostTooOld), "b-new-host": blocked(regclient.BlockHostTooNew),
		"c-platform": blocked(regclient.BlockNoPlatformArtifact), "d-bounds": blocked(regclient.BlockInvalidBounds),
		"e-unknown": blocked("something_new"), "f-withdrawn": {Status: regclient.UpdateCurrent, InstalledWithdrawn: true},
		"g-replaced": withdrawn, "h-pinned": offers("2.0.0", ""),
	})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL)
	for id := range server.answers {
		addInstalled(pm, id)
	}
	pm.records["h-pinned"].ReleaseChannel = "feature-abc"
	addInstalled(pm, "i-unpublished")

	updates := pm.ListPluginUpdates(t.Context())

	require.Len(t, server.askedIDs(), 1)
	require.Len(t, server.askedIDs()[0], 9)
	require.Zero(t, server.others)
	require.Contains(t, server.asked[0], regclient.InstalledPlugin{ID: "h-pinned", Version: "1.0.0", Channel: "feature-abc", Pinned: true})
	installed := "1.0.0"
	source, _ := pm.registryClient.SourceSnapshot()
	require.Equal(t, []PluginUpdate{{
		PluginID: "g-replaced", Name: "g-replaced", InstalledVersion: "1.0.0", Version: "1.1.0", Channel: "stable",
		Registry: "Omniview Registry",
		Release: RegistryRelease{
			PreviousVersion: &installed, PreviousRevision: "revision-g-replaced", Version: "1.1.0", Channel: "stable",
			RegistrySource: source, ArtifactChecksum: reviewTestChecksum, Unreviewed: true,
		},
	}, {
		PluginID: "h-pinned", Name: "h-pinned", InstalledVersion: "1.0.0", Version: "2.0.0", Channel: "stable",
		Registry: "Omniview Registry",
		Release: RegistryRelease{
			PreviousVersion: &installed, PreviousRevision: "revision-h-pinned", PreviousChannel: "feature-abc", Version: "2.0.0", Channel: "stable",
			RegistrySource: source, ArtifactChecksum: reviewTestChecksum, Unreviewed: true,
		},
	}}, updates.Available, "a pinned plugin takes stable and keeps its pin")
	require.Empty(t, updates.Failed)
	entry := func(id, version, message string) PluginUpdateBlocked {
		return PluginUpdateBlocked{PluginID: id, Name: id, Version: version, Message: message}
	}
	require.Equal(t, []PluginUpdateBlocked{
		entry("a-old-host", "2.0.0", "Update Omniview to 9.0.0 or newer to get 2.0.0."),
		entry("b-new-host", "2.0.0", "2.0.0 supports Omniview 0.1.0 or older."),
		entry("c-platform", "2.0.0", "2.0.0 has no build for this computer."),
		entry("d-bounds", "2.0.0", "2.0.0 cannot be installed."),
		entry("e-unknown", "2.0.0", "2.0.0 cannot be installed."),
		entry("f-withdrawn", "1.0.0", "The installed version is no longer available from the registry."),
	}, updates.Blocked)
}

func TestPluginUpdatesAskEachRegistryAboutItsOwnPlugins(t *testing.T) {
	public := newBatchRegistry(t, map[string]regclient.PluginUpdate{"open": offers("2.0.0", "")})
	private := newBatchRegistry(t, map[string]regclient.PluginUpdate{"closed": offers("2.0.0", "")})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(public.URL)
	pm.registries = newRegistrySet(pm, &registryTestVault{items: make(map[string]string)})
	_, err := pm.registries.save("", "Private", private.URL, "")
	require.NoError(t, err)
	addInstalled(pm, "open")
	addInstalled(pm, "closed").ArchiveProvenance = plugintypes.ArchiveProvenance{
		Kind: plugintypes.ArchiveRegistry, RegistryID: pm.registries.snapshot()[0].config.ID, RegistryURL: private.URL,
	}

	require.Len(t, pm.ListPluginUpdates(t.Context()).Available, 2)
	require.Equal(t, [][]string{{"open"}}, public.askedIDs())
	require.Equal(t, [][]string{{"closed"}}, private.askedIDs())

	restricted := pm.listPluginUpdates(t.Context(), false)
	require.Len(t, restricted.Available, 1)
	require.Equal(t, "open", restricted.Available[0].PluginID)
	require.Len(t, private.askedIDs(), 1, "the private registry is not asked for a caller without the right")
}

func TestPluginUpdatesFallBackOnlyForARegistryWithoutTheCheck(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		server := newBatchRegistry(t, nil)
		server.status = status
		pm := newTestManager(t)
		pm.registryClient = registry.NewClient(server.URL)
		addInstalled(pm, "one")
		addInstalled(pm, "two")

		pm.ListPluginUpdates(t.Context())
		pm.ListPluginUpdates(t.Context())
		require.Len(t, server.askedIDs(), 1, "status %d is remembered", status)
		require.Equal(t, 4, server.others, "each listing asks plugin by plugin")

		pm.registryClient.Configure(server.URL, strings.Repeat("a", 64))
		pm.ListPluginUpdates(t.Context())
		require.Len(t, server.askedIDs(), 2, "a changed registry is asked again")
	}

	server := newBatchRegistry(t, nil)
	server.status = http.StatusInternalServerError
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL)
	addInstalled(pm, "one")
	addInstalled(pm, "two")
	updates := pm.ListPluginUpdates(t.Context())
	require.Len(t, updates.Failed, 2)
	require.Equal(t, updates.Failed[0].Message, updates.Failed[1].Message)
	require.NotContains(t, updates.Failed[0].Message, "secret")
	require.Zero(t, server.others, "a failing registry gets no per-plugin requests")
}

func TestPluginUpdatesDropTheAnswerOfAChangedRegistry(t *testing.T) {
	server := newBatchRegistry(t, map[string]regclient.PluginUpdate{"one": offers("2.0.0", "")})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL)
	addInstalled(pm, "one")
	server.onAnswer = func() { pm.registryClient.Configure(server.URL, strings.Repeat("a", 64)) }

	updates := pm.ListPluginUpdates(t.Context())
	require.Empty(t, updates.Available)
	require.Empty(t, updates.Failed)
}

func TestHostChannelSyncInstallsFromTheBatch(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	data, checksum, signature, key := signedArtifact(t, writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: flux\nversion: " + next + "\ncapabilities: [ui]\n"},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "feature bundle"},
	}))
	offer := offers(next, "feature-abc")
	offer.Target.Checksum = checksum
	var server *httptest.Server
	var mu sync.Mutex
	var lookups []string
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/plugins/updates":
			// Only a stable release is installable for the other plugin.
			var body struct {
				Plugins []regclient.InstalledPlugin `json:"plugins"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			results := []regclient.PluginUpdate{}
			for _, plugin := range body.Plugins {
				result := offers("9.0.0", "")
				if plugin.ID == "flux" {
					result = offer
				}
				result.ID = plugin.ID
				results = append(results, result)
			}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": results}))
		case r.URL.Path == "/artifact":
			http.ServeContent(w, r, "artifact.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		default:
			mu.Lock()
			lookups = append(lookups, r.URL.Path)
			mu.Unlock()
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"version": next, "artifacts": map[string]any{
					regclient.CurrentPlatform(): map[string]string{"checksum": checksum, "signature": signature},
				},
			}}))
		}
	}))
	defer server.Close()

	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	setUpdateMode(pm, "automatic")
	pm.registryClient.Configure(server.URL, key)
	for _, id := range []string{"flux", "other"} {
		installPluginFixture(t, pm, id, []string{"ui"}, false)
		require.NoError(t, os.MkdirAll(pm.pluginsRoot.ResolvePath(id+"/assets"), 0755))
		_, err := pm.LoadPlugin(id, nil)
		require.NoError(t, err)
	}
	previous := pm.records["other"].Metadata.Version

	pm.syncHostChannelPlugins(t.Context())

	require.Equal(t, next, pm.records["flux"].Metadata.Version)
	require.Equal(t, previous, pm.records["other"].Metadata.Version, "a stable fallback is never installed at start")
	require.Equal(t, []string{"/v1/plugins/flux/versions/" + next}, lookups, "discovery took one request")
}

// oldOwnerController refuses the wire of the owner's first version alone, as a host does that the owner's update is built for.
type oldOwnerController struct {
	archiveDeadRuntimeShutdownController
}

func (*oldOwnerController) OnPluginStart(id string, meta config.PluginMeta, _ plugintypes.PluginBackend) error {
	if id != "owner" || meta.Version != "1.0.0" {
		return nil
	}
	return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
		PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(), Wire: true, WaitsFor: "",
	}}
}

// The automatic pass takes an owner before its borrower: the borrower's new version needs the owner to run.
func TestHostChannelSyncUpdatesAnOwnerBeforeItsBorrower(t *testing.T) {
	pm, _ := ownerAndBorrowerUpdates(t, "1.0.1-feature-abc.1.1")
	pm.syncHostChannelPlugins(t.Context())
	pm.borrowerStarts.Wait()

	require.Equal(t, "1.0.1-feature-abc.1.1", pm.records["owner"].Metadata.Version)
	require.Equal(t, "1.0.1-feature-abc.1.1", pm.records[borrowerID].Metadata.Version, "%v", pm.syncResults.failed)
}

// inUse is what runs in the owner: how many operations, and from which look at it on.
type inUse struct {
	mu      sync.Mutex
	running int
	also    string // And what else, in the words of the host.
	after   int    // This many looks still find nothing.
	changed chan struct{}
}

func (u *inUse) set(running, after int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.running, u.after = running, after
	close(u.changed)
	u.changed = make(chan struct{})
}

func (u *inUse) look(id string) (func(), int, int, string, <-chan struct{}) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if id != "owner" || u.running == 0 && u.also == "" || u.after > 0 {
		if id == "owner" {
			u.after--
		}
		return func() {}, 0, 0, "", u.changed
	}
	return nil, u.running, 0, u.also, u.changed
}

func TestAnAutomaticUpdateAsksNobodyAndWaitsForWhatRuns(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	pm, asked := ownerAndBorrowerUpdates(t, next)
	owner := &inUse{running: 2, changed: make(chan struct{})}
	pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) {
		t.Error("an update that nobody asked for asked a person")
		return nil, errors.New("asked")
	}, owner.look)
	versions := func() [2]string {
		pm.recordsMu.RLock()
		defer pm.recordsMu.RUnlock()
		return [2]string{pm.records["owner"].Metadata.Version, pm.records[borrowerID].Metadata.Version}
	}
	waits := func(want int) {
		t.Helper()
		require.Eventually(t, func() bool {
			pm.syncResults.mu.Lock()
			defer pm.syncResults.mu.Unlock()
			return pm.syncResults.waiting["owner"].operations == want
		}, time.Minute, 5*time.Millisecond)
	}

	done := make(chan struct{})
	go func() { defer close(done); pm.syncHostChannelPlugins(t.Context()) }()
	waits(2)
	listed := map[string]int{}
	for _, update := range pm.ListPluginUpdates(t.Context()).Available {
		listed[update.PluginID] = update.WaitsFor
	}
	require.Equal(t, map[string]int{"owner": 2, borrowerID: 0}, listed)
	owner.set(1, 0)
	waits(1)
	// Nothing runs when the download starts, and three operations do when the package is to be replaced.
	owner.set(3, 2)
	waits(3)
	require.Equal(t, [2]string{"1.0.0", "1.0.0"}, versions(), "the borrower waits for its owner")
	require.Empty(t, pm.syncResults.failed, "a wait is no failure")

	owner.set(0, 0)
	<-done
	pm.borrowerStarts.Wait()
	require.Equal(t, [2]string{next, next}, versions(), "%v", pm.syncResults.failed)
	require.Empty(t, pm.syncResults.waiting)
	require.EqualValues(t, 2, asked.downloads.Load(), "each package is downloaded once, however often its plugin is in use")
}

// A terminal of the plugin holds its update as an operation does, and is named for what it is. Once it ended, the update goes on by itself.
func TestAnAutomaticUpdateWaitsForWhatElseRunsInThePlugin(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	pm, _ := ownerAndBorrowerUpdates(t, next)
	owner := &inUse{also: "1 terminal, 1 port forward", changed: make(chan struct{})}
	pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) { return nil, errors.New("asked") }, owner.look)
	done := make(chan struct{})
	go func() { defer close(done); pm.syncHostChannelPlugins(t.Context()) }()

	listed := func() map[string]string {
		waits := map[string]string{}
		for _, update := range pm.ListPluginUpdates(t.Context()).Available {
			waits[update.PluginID] = update.WaitsForOthers
		}
		return waits
	}
	require.Eventually(t, func() bool { return listed()["owner"] != "" }, time.Minute, 5*time.Millisecond)
	require.Equal(t, map[string]string{"owner": "1 terminal, 1 port forward", borrowerID: ""}, listed())
	require.Equal(t, "1.0.0", listedPlugin(t, pm, "owner").Metadata.Version)

	owner.mu.Lock()
	owner.also = ""
	owner.mu.Unlock()
	owner.set(0, 0)
	<-done
	pm.borrowerStarts.Wait()
	require.Equal(t, next, listedPlugin(t, pm, "owner").Metadata.Version)
}

// Two plugins wait, each for its own. A quit in the meantime ends the wait and changes nothing, and the next start updates both.
func TestUpdatesThatWaitWhenTheAppQuitsAreDoneAtTheNextStart(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	pm, _ := ownerAndBorrowerUpdates(t, next)
	ends := map[string]string{"owner": "1 terminal", borrowerID: "1 port forward"}
	never := make(chan struct{})
	pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) { return nil, errors.New("asked") }, func(id string) (func(), int, int, string, <-chan struct{}) {
		return nil, 0, 0, ends[id], never
	})
	ctx, quit := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); pm.syncHostChannelPlugins(ctx) }()
	require.Eventually(t, func() bool {
		waits := map[string]string{}
		for _, update := range pm.ListPluginUpdates(t.Context()).Available {
			waits[update.PluginID] = update.WaitsForOthers
		}
		return maps.Equal(ends, waits)
	}, time.Minute, 5*time.Millisecond)

	quit()
	<-done
	for id := range ends {
		require.Equal(t, "1.0.0", listedPlugin(t, pm, id).Metadata.Version)
	}

	pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) { return nil, errors.New("asked") }, func(string) (func(), int, int, string, <-chan struct{}) {
		return func() {}, 0, 0, "", never
	})
	pm.syncHostChannelPlugins(t.Context())
	pm.borrowerStarts.Wait()
	for id := range ends {
		require.Equal(t, next, listedPlugin(t, pm, id).Metadata.Version)
	}
}

// A terminal can keep a downloaded update waiting for days, so the registry is asked again before the install. Its answer is followed. When
// it gives none, a young package goes in without one, and an old one waits until the registry answers: the network that ended a port forward
// is the one that the registry is asked over.
func TestAnUpdateThatWaitedIsAskedForAgain(t *testing.T) {
	const old, next = "1.0.0", "1.0.1-feature-abc.1.1"
	says := func(update regclient.PluginUpdate) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Plugins []regclient.InstalledPlugin `json:"plugins"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			answers := make([]regclient.PluginUpdate, len(body.Plugins))
			for i, plugin := range body.Plugins {
				answers[i] = update
				answers[i].ID = plugin.ID
			}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": answers}))
		}
	}
	fails := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	for name, c := range map[string]struct {
		waited    time.Duration
		answer    http.HandlerFunc
		installed string
		downloads int32  // Of the owner, after the wait.
		meanwhile string // The version until the registry answers again, where it does not.
	}{
		"still offered":              {2 * time.Hour, nil, next, 0, ""},
		"withdrawn":                  {10 * time.Minute, says(regclient.PluginUpdate{Status: regclient.UpdateCurrent, ChannelActive: true}), old, 0, ""},
		"a newer one":                {10 * time.Minute, says(offers("1.0.1-feature-abc.2.1", "feature-abc")), old, 1, ""}, // Its package is not the one the registry names here.
		"access refused":             {10 * time.Minute, fails(http.StatusForbidden), old, 0, ""},
		"no answer, a young package": {10 * time.Minute, fails(http.StatusServiceUnavailable), next, 0, next},
		"no answer, an old package":  {2 * time.Hour, fails(http.StatusServiceUnavailable), next, 0, old},
		"asked too often":            {2 * time.Hour, fails(http.StatusTooManyRequests), next, 0, old},
		"the registry was too slow":  {2 * time.Hour, fails(http.StatusRequestTimeout), next, 0, old},
		"the clock was set back":     {-2 * time.Hour, fails(http.StatusServiceUnavailable), next, 0, old},
	} {
		t.Run(name, func(t *testing.T) {
			pm, asked := ownerAndBorrowerUpdates(t, next)
			pm.syncResults.retry = 10 * time.Millisecond
			packages, err := os.MkdirTemp("", "u") // Not t.TempDir: a plugin has its socket here, and its path has to be short.
			require.NoError(t, err)
			t.Cleanup(func() { _ = os.RemoveAll(packages) })
			t.Setenv("TMPDIR", packages)
			owner := &inUse{running: 1, changed: make(chan struct{})} // It is looked at once the package is there.
			pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) { return nil, errors.New("asked") }, owner.look)
			done := make(chan struct{})
			go func() { defer close(done); pm.syncHostChannelPlugins(t.Context()) }()
			require.Eventually(t, func() bool {
				pm.syncResults.mu.Lock()
				defer pm.syncResults.mu.Unlock()
				return pm.syncResults.waiting["owner"].operations == 1
			}, time.Minute, 5*time.Millisecond)
			kept, err := filepath.Glob(filepath.Join(packages, "omniview-plugin-*.tar.gz"))
			require.NoError(t, err)
			require.NotEmpty(t, kept)
			for _, path := range kept {
				require.NoError(t, os.Chtimes(path, time.Time{}, time.Now().Add(-c.waited)))
			}
			checks, downloads := asked.checks.Load(), asked.owner.Load()
			if c.answer != nil {
				asked.answer.Store(&c.answer)
			}

			owner.set(0, 0)
			if c.meanwhile != "" {
				require.Eventually(t, func() bool { return asked.checks.Load() > checks+2 }, time.Minute, time.Millisecond, "it is asked again by itself")
				require.Equal(t, c.meanwhile, listedPlugin(t, pm, "owner").Metadata.Version)
				require.Equal(t, old, listedPlugin(t, pm, borrowerID).Metadata.Version, "it waited for its owner and has no package yet")
				asked.answer.Store(nil)
			}
			<-done
			pm.borrowerStarts.Wait()
			require.Greater(t, asked.checks.Load(), checks)
			require.Equal(t, c.installed, listedPlugin(t, pm, "owner").Metadata.Version)
			require.Equal(t, c.downloads, asked.owner.Load()-downloads)
			left, err := filepath.Glob(filepath.Join(packages, "omniview-plugin-*.tar.gz"))
			require.NoError(t, err)
			require.Empty(t, left, "no package is left over")
			if c.meanwhile != "" {
				require.Equal(t, next, listedPlugin(t, pm, borrowerID).Metadata.Version)
			}
		})
	}
}

// Something else holds the installation when the update could go on: a person who is asked about an update by hand and says no, or a read of the
// plugin's files, which can come at any start. The update goes on when that is over.
func TestAnUpdateIsNotLostToABusyInstallation(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	for name, running := range map[string]int{"after a wait": 1, "at a start with nothing open": 0} {
		t.Run(name, func(t *testing.T) {
			pm, asked := ownerAndBorrowerUpdates(t, next)
			owner := &inUse{running: running, changed: make(chan struct{})}
			pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) { return nil, errors.New("asked") }, owner.look)
			held := pm.installOpsLock("owner")
			if running == 0 {
				held.Lock()
			}
			done := make(chan struct{})
			go func() { defer close(done); pm.syncHostChannelPlugins(t.Context()) }()
			if running != 0 {
				require.Eventually(t, func() bool {
					pm.syncResults.mu.Lock()
					defer pm.syncResults.mu.Unlock()
					return pm.syncResults.waiting["owner"].operations == running
				}, time.Minute, 5*time.Millisecond)
				held.Lock()
				owner.set(0, 0)
			}
			select {
			case <-done:
				t.Error("the update was given up")
			case <-time.After(200 * time.Millisecond):
			}
			checks := asked.checks.Load()
			require.LessOrEqual(t, checks, int32(2), "it asks nobody again and again meanwhile")
			held.Unlock()

			select {
			case <-done:
			case <-time.After(time.Minute):
				t.Fatal("nothing woke it")
			}
			pm.borrowerStarts.Wait()
			require.Equal(t, next, listedPlugin(t, pm, "owner").Metadata.Version)
			require.Equal(t, next, listedPlugin(t, pm, borrowerID).Metadata.Version)
			require.Empty(t, pm.syncResults.failed)
		})
	}
}

// Short operations that come again and again leave the plugin idle for a moment only: never long enough to replace it.
func TestAnAutomaticUpdateOfAPluginThatIsNeverIdleGivesUp(t *testing.T) {
	pm, asked := ownerAndBorrowerUpdates(t, "1.0.1-feature-abc.1.1")
	ended := make(chan struct{})
	close(ended)
	pm.SetPrepareReplace(func(context.Context, string, string, string) (func(), error) { return nil, errors.New("asked") }, func(string) (func(), int, int, string, <-chan struct{}) {
		// One runs whenever the package is unpacked, and has ended when it is looked at again.
		if stages, _ := filepath.Glob(pm.pluginsRoot.ResolvePath(archiveStagePrefix + "owner-*")); len(stages) != 0 {
			return nil, 1, 0, "", ended
		}
		return func() {}, 0, 0, "", ended
	})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	pm.syncHostChannelPlugins(ctx)
	require.NoError(t, ctx.Err(), "it tried again and again")
	require.LessOrEqual(t, asked.downloads.Load(), int32(2))
	require.LessOrEqual(t, asked.checks.Load(), int32(2))
	require.Equal(t, "1.0.0", pm.records["owner"].Metadata.Version)
	require.Contains(t, pm.syncResults.failed["owner"].Message, "next start")
	require.Empty(t, pm.syncResults.waiting)
}

// registryCounts is how often a registry was asked for updates and for packages.
type registryCounts struct {
	checks, downloads atomic.Int32
	answer            atomic.Pointer[http.HandlerFunc] // Answers the question for updates instead, where it is set.
	owner             atomic.Int32                     // The downloads of the owner alone.
}

// ownerAndBorrowerUpdates is a manager with an owner and its borrower, whose registry offers both in the version next.
func ownerAndBorrowerUpdates(t *testing.T, next string) (*pluginManager, *registryCounts) {
	t.Helper()
	asked := new(registryCounts)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	type artifact struct {
		data                []byte
		checksum, signature string
	}
	artifacts := map[string]artifact{}
	for id, manifest := range map[string]string{"owner": exportingOwner, borrowerID: requiringManifest(borrowerID, "owner")} {
		data, checksum, signature := signTestArchive(t, writeTestTarball(t, []tarEntry{
			{name: "plugin.yaml", mode: 0o644, body: strings.Replace(manifest, "version: 1.0.0", "version: "+next, 1)},
			{name: "bin/", mode: 0o755, dir: true},
			{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
		}), privateKey)
		artifacts[id] = artifact{data: data, checksum: checksum, signature: signature}
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		if r.URL.Path == "/v1/plugins/updates" {
			asked.checks.Add(1)
			if answer := asked.answer.Load(); answer != nil {
				(*answer)(w, r)
				return
			}
			var body struct {
				Plugins []regclient.InstalledPlugin `json:"plugins"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			results := []regclient.PluginUpdate{}
			for _, plugin := range body.Plugins {
				result := offers(next, "feature-abc")
				result.ID, result.Target.Checksum = plugin.ID, artifacts[plugin.ID].checksum
				results = append(results, result)
			}
			reply(results)
			return
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/artifact/"); ok {
			if strings.HasPrefix(r.Header.Get("Range"), "bytes=0-") || r.Header.Get("Range") == "" {
				asked.downloads.Add(1)
				if id == "owner" {
					asked.owner.Add(1)
				}
			}
			http.ServeContent(w, r, "artifact.tar.gz", time.Time{}, bytes.NewReader(artifacts[id].data))
			return
		}
		id, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/plugins/"), "/")
		if strings.Contains(r.URL.Path, "/download/") {
			http.Redirect(w, r, server.URL+"/artifact/"+id, http.StatusFound)
			return
		}
		reply(map[string]any{"version": next, "artifacts": map[string]any{
			regclient.CurrentPlatform(): map[string]string{"checksum": artifacts[id].checksum, "signature": artifacts[id].signature},
		}})
	}))
	t.Cleanup(server.Close)
	pm := borrowingManager(t, "supported", map[string]bool{})
	pm.connfullControllers[capability.Resource] = &oldOwnerController{}
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	pm.registryClient.Configure(server.URL, hex.EncodeToString(publicKey))
	setUpdateMode(pm, "automatic")
	for _, id := range []string{"owner", borrowerID} {
		_, loadErr := pm.LoadPlugin(id, nil)
		require.Error(t, loadErr, "the owner needs its update, and the borrower waits for it")
	}
	return pm, asked
}

func TestPluginUpdatesSendTheInstalledVersionWithoutItsPrefix(t *testing.T) {
	server := newBatchRegistry(t, map[string]regclient.PluginUpdate{"one": offers("1.3.0", "")})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL)
	addInstalled(pm, "one").Metadata.Version = "v1.2.0"

	require.Len(t, pm.ListPluginUpdates(t.Context()).Available, 1)
	require.Equal(t, "1.2.0", server.asked[0][0].Version)
}

func TestHostChannelSyncStopsWhenAutomaticIsTurnedOff(t *testing.T) {
	for _, batch := range []bool{true, false} {
		var pm *pluginManager
		var mu sync.Mutex
		var lookups, downloads int
		// The person switches to Manual while the registry is being asked about a release.
		turnOff := func() { setUpdateMode(pm, "manual") }
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.URL.Path == "/v1/plugins/updates" && batch:
				var body struct {
					Plugins []regclient.InstalledPlugin `json:"plugins"`
				}
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				results := []regclient.PluginUpdate{}
				for _, plugin := range body.Plugins {
					result := offers("1.0.1-feature-abc.1.1", "feature-abc")
					result.ID = plugin.ID
					results = append(results, result)
				}
				turnOff()
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": results}))
			case strings.HasSuffix(r.URL.Path, "/channels"):
				lookups++
				_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
			case strings.HasSuffix(r.URL.Path, "/latest-version"):
				turnOff()
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": published("1.0.1-feature-abc.1.1", "feature-abc")}))
			case r.URL.Path == "/v1/plugins/updates":
				http.NotFound(w, r)
			default:
				downloads++
				http.NotFound(w, r)
			}
		}))
		pm = newTestManager(t)
		pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
		setUpdateMode(pm, "automatic")
		addInstalled(pm, "one")
		addInstalled(pm, "two")

		pm.syncHostChannelPlugins(t.Context())
		server.Close()

		require.Zero(t, downloads, "batch %v", batch)
		if !batch {
			require.Equal(t, 1, lookups, "the pass stops")
		}
		require.Empty(t, pm.syncResults.failed, "turning it off is not a failure")
	}
}
