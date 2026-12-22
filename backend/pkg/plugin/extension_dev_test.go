package plugin

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

// guard bounds what a test waits for. It is a failure bound, never a pause: every wait below ends the moment its event happens.
const guard = 10 * time.Second

// viteStub is the Vite dev server of a development link as the host can tell it: it answers, at devExtensionPath, what the
// Omniview preset answers, and it keeps what it was asked.
type viteStub struct {
	server    *httptest.Server
	body      atomic.Pointer[string]
	status    atomic.Int32
	kind      atomic.Pointer[string]
	requests  atomic.Int32
	served    chan struct{} // one value for each snapshot request that was answered
	entered   chan struct{} // one value for each request that arrived while hold is set
	cancelled chan struct{} // one value for each held request that its client gave up
	hold      atomic.Bool
	release   chan struct{}
	number    int // the port it listens on
}

func newViteStub(t *testing.T) *viteStub {
	t.Helper()
	stub := &viteStub{served: make(chan struct{}, 64), entered: make(chan struct{}, 64), cancelled: make(chan struct{}, 64), release: make(chan struct{})}
	stub.status.Store(http.StatusOK)
	jsonType := "application/json"
	stub.kind.Store(&jsonType)
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != devExtensionPath {
			http.NotFound(w, r)
			return
		}
		if stub.hold.Load() {
			stub.entered <- struct{}{}
			select {
			case <-stub.release:
			case <-r.Context().Done():
				stub.cancelled <- struct{}{}
				return
			}
		}
		w.Header().Set("Content-Type", *stub.kind.Load())
		w.WriteHeader(int(stub.status.Load()))
		if text := stub.body.Load(); text != nil {
			_, _ = io.WriteString(w, *text)
		}
		stub.served <- struct{}{}
	}))
	// Cleanups run last in, first out: a held request is released before the server waits for it.
	t.Cleanup(stub.server.Close)
	stub.number = portOf(t, stub.server.Listener)
	t.Cleanup(func() { close(stub.release) })
	return stub
}

func (s *viteStub) port() int {
	return s.number
}

// portOf is the port a test server listens on.
func portOf(t *testing.T, listener net.Listener) int {
	t.Helper()
	address, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok)
	return address.Port
}

// awaitServed returns once one more request has been answered.
func (s *viteStub) awaitServed(t *testing.T) {
	t.Helper()
	select {
	case <-s.served:
	case <-time.After(guard):
		t.Fatal("the dev server was not asked")
	}
}

// serve sets what the preset answers: the page, which build of it is served and the files compiled.
func (s *viteStub) serve(t *testing.T, page bool, pageVersion string, assets map[string]string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"page": page, "pageVersion": pageVersion, "assets": assets})
	require.NoError(t, err)
	text := string(body)
	s.body.Store(&text)
}

// devAssets are the files the preset compiles for version. Their contents tell the versions apart: the manifest names it, and
// so do both modules.
func devAssets(version string) map[string]string {
	return map[string]string{
		extensionManifestFile: strings.Replace(extensionManifestFor("flux"), `"schemaVersion":1`, `"schemaVersion":1,"marker":"`+version+`"`, 1),
		extensionFeaturesFile: extensionTestFeatures + "\n/* " + version + " */",
		extensionViewsFile:    extensionViewsFor("flux") + "\n/* " + version + " */",
	}
}

// devWatch is one watcher of a development link as the injected clock sees it.
type devWatch struct {
	ticks   chan time.Time
	stopped chan struct{}
}

// tick wakes the watcher once. The send is taken only when the watcher is waiting for it.
func (w *devWatch) tick(t *testing.T) {
	t.Helper()
	select {
	case w.ticks <- time.Time{}:
	case <-time.After(guard):
		t.Fatal("the watcher is not waiting for a tick")
	}
}

// poll wakes the watcher and returns once the poll that woke it is over: the second tick is taken only when the watcher is back in
// its loop. The second tick starts a poll of its own, which a test must not rely on having finished.
func (w *devWatch) poll(t *testing.T) {
	t.Helper()
	w.tick(t)
	w.tick(t)
}

func (w *devWatch) requireStopped(t *testing.T, why string) {
	t.Helper()
	select {
	case <-w.stopped:
	case <-time.After(guard):
		t.Fatalf("the watcher did not stop: %s", why)
	}
}

func (w *devWatch) running() bool {
	select {
	case <-w.stopped:
		return false
	default:
		return true
	}
}

// devClock is the clock of every watcher a manager starts: none of them ticks until a test says so.
type devClock struct {
	mu   sync.Mutex
	cond *sync.Cond
	all  []*devWatch
}

func newDevClock() *devClock {
	c := &devClock{}
	c.cond = sync.NewCond(&c.mu)
	return c
}

func (c *devClock) ticker() (<-chan time.Time, func()) {
	w := &devWatch{ticks: make(chan time.Time), stopped: make(chan struct{})}
	c.mu.Lock()
	c.all = append(c.all, w)
	c.mu.Unlock()
	c.cond.Broadcast()
	return w.ticks, func() { close(w.stopped) }
}

// watcher waits for the i-th watcher to register its ticker. Its load can return before the goroutine runs.
func (c *devClock) watcher(t *testing.T, i int) *devWatch {
	t.Helper()
	expired := time.AfterFunc(guard, c.cond.Broadcast)
	defer expired.Stop()
	deadline := time.Now().Add(guard)
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.all) <= i {
		if time.Now().After(deadline) {
			t.Fatalf("watcher %d was never started", i)
		}
		c.cond.Wait()
	}
	return c.all[i]
}

func (c *devClock) running() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	live := 0
	for _, w := range c.all {
		if w.running() {
			live++
		}
	}
	return live
}

// devLink is a manager with a development link to a UI plugin whose dev server is a stub.
type devLink struct {
	pm     *pluginManager
	stub   *viteStub
	clock  *devClock
	events chan string // the plugin of each inventory change the manager announced
	id     string      // the linked plugin
	source string
}

func newDevLinkManager(t *testing.T, stub *viteStub) *devLink {
	t.Helper()
	t.Setenv(devcontract.WorkspaceEnvironment, "")
	pm := newTestManager(t)
	link := &devLink{pm: pm, stub: stub, clock: newDevClock(), events: make(chan string, 256), id: "flux", source: devSourceFixture(t, uiOnlyYaml)}
	pm.devTicker = link.clock.ticker
	pm.devFirstWait = time.Second
	pm.emitter = extensionEventFunc(func(event string, args ...any) {
		if payload, ok := args[0].(InventoryChangedPayload); event == EventInventoryChanged && ok {
			link.events <- payload.PluginID
		}
	})
	pm.devServerMgr = &transactionDevServers{vitePort: stub.port()}
	// Whatever a test leaves running is retired, and with it the watcher.
	t.Cleanup(func() { pm.retireExtension(link.id) })
	return link
}

// linkDevPlugin links the plugin the way the development workspace does: through the install transaction.
func linkDevPlugin(t *testing.T, stub *viteStub) *devLink {
	t.Helper()
	link := newDevLinkManager(t, stub)
	_, err := link.pm.InstallDevPluginFromPath(link.source)
	require.NoError(t, err)
	return link
}

// requireChanged waits for the manager to announce a change of the linked plugin. Another plugin's changes are not its business.
func (l *devLink) requireChanged(t *testing.T, why string) {
	t.Helper()
	expired := time.After(guard)
	for {
		select {
		case id := <-l.events:
			if id == l.id {
				return
			}
		case <-expired:
			t.Fatalf("no inventory change was announced: %s", why)
		}
	}
}

func (l *devLink) requireQuiet(t *testing.T, why string) {
	t.Helper()
	for {
		select {
		case id := <-l.events:
			if id == l.id {
				t.Fatalf("an inventory change was announced for %s: %s", id, why)
			}
		default:
			return
		}
	}
}

// The preset's answer is a plugin's source: its page, its manifest and its modules, from the dev server and never from disk.
func TestADevLinkPublishesWhatItsDevServerCompiles(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", devAssets("v1"))
	link := newDevLinkManager(t, stub)
	// An archive install of the same plugin left a build under its assets: it is not the link's.
	installExtension(t, link.pm, "flux", tarEntry{name: "assets/entry.js", mode: 0644, body: "page of the archive"})
	archived := extensionGeneration(t, link.pm, "flux")
	require.Zero(t, link.clock.running(), "an installed plugin is not watched")

	_, err := link.pm.InstallDevPluginFromPath(link.source)
	require.NoError(t, err)

	row := listedPlugin(t, link.pm, "flux")
	require.True(t, row.DevMode)
	require.NotNil(t, row.HasPage)
	require.True(t, *row.HasPage, "the dev server says the project has a page")
	require.NotNil(t, row.Extension)
	require.Equal(t, devAssets("v1")[extensionManifestFile], row.Extension.Manifest)
	require.Empty(t, row.Extension.Error)
	generation := row.Extension.Generation
	require.NotEqual(t, archived, generation)
	for role, name := range map[string]string{"views": extensionViewsFile, "features": extensionFeaturesFile} {
		module, readErr := link.pm.ReadExtensionAsset("flux", generation, role)
		require.NoError(t, readErr, role)
		require.Equal(t, devAssets("v1")[name], module, "%s is the module of the dev server", role)
	}
	onDisk, err := link.pm.pluginsRoot.ReadFile("flux/assets/views.js")
	require.NoError(t, err)
	require.Equal(t, extensionViewsFor("flux"), string(onDisk), "the archive's files are still there, and none of them was read")
	_, err = link.pm.ReadExtensionAsset("flux", archived, "views")
	require.ErrorIs(t, err, errExtensionUnavailable, "the load of the archive is retired")
	require.EqualValues(t, 1, stub.requests.Load(), "a load asks the dev server once")
}

// An edit of the source is a hot reload: the next snapshot is a new generation, the old one is retired, and the window is told.
func TestAnEditOfTheSourceMintsAGenerationAndRetiresTheOldOne(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", devAssets("v1"))
	link := linkDevPlugin(t, stub)
	first := link.clock.watcher(t, 0)
	one := extensionGeneration(t, link.pm, "flux")

	stub.serve(t, true, "page-1", devAssets("v2"))
	first.tick(t)
	link.requireChanged(t, "an edit of a module")
	two := extensionGeneration(t, link.pm, "flux")
	require.NotEqual(t, one, two)
	first.requireStopped(t, "its load was replaced")
	_, err := link.pm.ReadExtensionAsset("flux", one, "views")
	require.ErrorIs(t, err, errExtensionUnavailable, "nothing of the old generation answers")
	module, err := link.pm.ReadExtensionAsset("flux", two, "views")
	require.NoError(t, err)
	require.Equal(t, devAssets("v2")[extensionViewsFile], module)

	// The page alone changed: its build has another version, and every file is as it was.
	second := link.clock.watcher(t, 1)
	stub.serve(t, true, "page-2", devAssets("v2"))
	second.tick(t)
	link.requireChanged(t, "an edit of the page")
	three := extensionGeneration(t, link.pm, "flux")
	require.NotEqual(t, two, three)

	// The same content is the same version: nothing is replaced and nothing is announced.
	third := link.clock.watcher(t, 2)
	third.poll(t)
	link.requireQuiet(t, "a poll that found nothing new")
	require.Equal(t, three, extensionGeneration(t, link.pm, "flux"))
	second.requireStopped(t, "its load was replaced")
	require.Equal(t, 1, link.clock.running(), "one watcher for one load")
}

// A read that is under way when the source is edited gets nothing: the bytes may be the old version's.
func TestAReadThatSpansAnEditReturnsNothing(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", devAssets("v1"))
	link := linkDevPlugin(t, stub)
	generation := extensionGeneration(t, link.pm, "flux")
	next, err := decodeDevExtension([]byte(`{"page":true,"pageVersion":"page-1","assets":{"extensions.js":"changed"}}`))
	require.NoError(t, err)

	data, err := link.pm.readCurrentAsset("flux", generation, extensionViewsFile, link.pm.readInstallAsset)
	require.NoError(t, err, "without an edit the same read answers")
	require.Equal(t, devAssets("v1")[extensionViewsFile], string(data))
	spanning := func(s *extensionInstall, name string, limit int64) ([]byte, error) {
		link.pm.refreshDevExtension(s, next) // the source is edited while its module is being read
		return link.pm.readInstallAsset(s, name, limit)
	}
	data, err = link.pm.readCurrentAsset("flux", generation, extensionViewsFile, spanning)
	require.ErrorIs(t, err, errExtensionUnavailable)
	require.Nil(t, data, "bytes read across the edit do not escape")
}

// Reads of a plugin that is being edited never mix versions: whatever answers for a generation is that generation's module.
func TestReadsDuringEditsNeverMixGenerations(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", devAssets("v0"))
	link := linkDevPlugin(t, stub)

	var violations atomic.Int64
	firstRead := make(chan struct{})
	answered := sync.OnceFunc(func() { close(firstRead) })
	stop := make(chan struct{})
	var readers sync.WaitGroup
	stopReaders := sync.OnceFunc(func() {
		close(stop)
		readers.Wait()
	})
	defer stopReaders()
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			link.readUntil(t, stop, answered, &violations)
		}()
	}
	const edits = 200
	for i := 1; i <= edits; i++ {
		link.pm.recordsMu.RLock()
		current := link.pm.extensionInstalls["flux"]
		link.pm.recordsMu.RUnlock()
		next, err := decodeDevExtension([]byte(`{"page":true,"pageVersion":"p","assets":` + marshalAssets(t, devAssets("v"+strconv.Itoa(i))) + `}`))
		require.NoError(t, err)
		link.pm.refreshDevExtension(current, next)
		if i == 1 {
			// Do not let the writer finish before a reader has served any generation.
			select {
			case <-firstRead:
			case <-time.After(guard):
				t.Fatal("no reader served a generation")
			}
		}
	}
	stopReaders()

	require.Zero(t, violations.Load(), "a read answered with another version's module")
	link.pm.retireExtension("flux")
	for i := range edits + 1 {
		link.clock.watcher(t, i).requireStopped(t, "every load but the running one was replaced, and the running one retired")
	}
}

// readUntil lists and reads the linked plugin until stop is closed: whatever answers must be the module of the generation it was asked for, which the manifest of that
// generation names.
func (l *devLink) readUntil(t *testing.T, stop <-chan struct{}, answered func(), violations *atomic.Int64) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		row := listedPlugin(t, l.pm, l.id)
		if row.Extension == nil {
			continue
		}
		module, err := l.pm.ReadExtensionAsset(l.id, row.Extension.Generation, "views")
		if err != nil {
			continue
		}
		answered()
		_, after, _ := strings.Cut(row.Extension.Manifest, `"marker":"`)
		marker, _, _ := strings.Cut(after, `"`)
		if !strings.HasSuffix(module, "/* "+marker+" */") {
			violations.Add(1)
		}
	}
}

func marshalAssets(t *testing.T, assets map[string]string) string {
	t.Helper()
	body, err := json.Marshal(assets)
	require.NoError(t, err)
	return string(body)
}

// The fetch can reach one server only: the one the host leased to the plugin, at its loopback address. That holds against a
// server that redirects, one that answers something else and one that sends too much.
func TestADevFetchReachesOnlyTheLeasedLoopbackServer(t *testing.T) {
	ctx := context.Background()
	t.Run("a redirect is not followed", func(t *testing.T) {
		elsewhere := newViteStub(t) // another server on this machine
		elsewhere.serve(t, true, "elsewhere", devAssets("elsewhere"))
		leased := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.server.URL+devExtensionPath, http.StatusFound)
		}))
		t.Cleanup(leased.Close)

		_, err := fetchDevExtension(ctx, devLease{port: portOf(t, leased.Listener)})
		require.Error(t, err)
		require.Zero(t, elsewhere.requests.Load(), "the other server was never asked")
		_, err = fetchDevExtension(ctx, devLease{port: elsewhere.port()})
		require.NoError(t, err, "control: it answers when it is the leased one")
	})
	t.Run("only a loopback address is dialled", func(t *testing.T) {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = listener.Close() })
		// The refusal is the guard's own, never a failed connection: a dial that was let through to an address that does not answer would end in another error.
		for _, address := range []string{"localhost:80", "[::1]:80", "127.0.0.2:80", "10.0.0.1:80", "example.invalid:80", "127.0.0.1"} {
			attempt, cancel := context.WithTimeout(ctx, time.Second)
			_, dialErr := dialDevServer(attempt, "tcp", address)
			cancel()
			require.ErrorContains(t, dialErr, "refusing to dial", address)
		}
		_, err = dialDevServer(ctx, "udp", listener.Addr().String())
		require.ErrorContains(t, err, "refusing to dial", "only TCP")
		conn, err := dialDevServer(ctx, "tcp", listener.Addr().String())
		require.NoError(t, err, "control: the loopback address of the lease is dialled")
		require.NoError(t, conn.Close())
	})
	t.Run("only JSON with status 200", func(t *testing.T) {
		stub := newViteStub(t)
		stub.serve(t, true, "v", devAssets("v"))
		lease := devLease{port: stub.port()}
		_, err := fetchDevExtension(ctx, lease)
		require.NoError(t, err, "control: the stub answers")
		for _, status := range []int{http.StatusNoContent, http.StatusInternalServerError, http.StatusServiceUnavailable} {
			stub.status.Store(int32(status))
			_, err = fetchDevExtension(ctx, lease)
			require.Error(t, err, "status %d", status)
			require.NotErrorIs(t, err, errDevNoPreset, "status %d is a dev server that is not ready, not one without the preset", status)
		}
		stub.status.Store(http.StatusNotFound)
		_, err = fetchDevExtension(ctx, lease)
		require.ErrorIs(t, err, errDevNoPreset, "no such route")
		stub.status.Store(http.StatusOK)
		html := "text/html"
		stub.kind.Store(&html) // what Vite answers for a path it does not know
		_, err = fetchDevExtension(ctx, lease)
		require.ErrorIs(t, err, errDevNoPreset)
		require.ErrorContains(t, err, "omniviewExtensionsV1")
	})
	t.Run("an answer over the limit", func(t *testing.T) {
		stub := newViteStub(t)
		huge := `{"page":true,"pageVersion":"v","assets":{"views.js":"` + strings.Repeat("a", devExtensionBodyLimit) + `"}}`
		stub.body.Store(&huge)
		_, err := fetchDevExtension(ctx, devLease{port: stub.port()})
		require.ErrorIs(t, err, errExtensionTooLarge)
	})
	t.Run("no port", func(t *testing.T) {
		for _, port := range []int{0, -1, 65536} {
			_, err := fetchDevExtension(ctx, devLease{port: port})
			require.Error(t, err, "port %d", port)
		}
	})
}

// Each file of a snapshot is held to the limit of an installed file of its name, and none over it is kept.
func TestADevSnapshotHoldsEachFileToItsLimit(t *testing.T) {
	answer := func(manifest, features, views int) *devExtension {
		t.Helper()
		next, err := decodeDevExtension([]byte(`{"page":true,"pageVersion":"v","assets":{"extensions.v1.json":"` + strings.Repeat("m", manifest) +
			`","extensions.js":"` + strings.Repeat("f", features) + `","views.js":"` + strings.Repeat("v", views) + `"}}`))
		require.NoError(t, err)
		return next
	}
	exact := answer(extensionManifestLimit, extensionModuleLimit, extensionModuleLimit)
	for _, name := range []string{extensionManifestFile, extensionFeaturesFile, extensionViewsFile} {
		data, err := exact.asset(name)
		require.NoError(t, err, "%s at its limit reads", name)
		require.NotEmpty(t, data)
	}
	over := answer(extensionManifestLimit+1, extensionModuleLimit+1, extensionModuleLimit+1)
	for _, name := range []string{extensionManifestFile, extensionFeaturesFile, extensionViewsFile} {
		data, err := over.asset(name)
		require.ErrorIs(t, err, errExtensionTooLarge, "%s over its limit", name)
		require.Nil(t, data, "and the bytes were not kept")
	}
	require.NotEqual(t, exact.hash, over.hash)
	empty, err := decodeDevExtension([]byte(`{"page":false,"pageVersion":"","assets":{"views.js":""}}`))
	require.NoError(t, err)
	_, err = empty.asset(extensionViewsFile)
	require.ErrorIs(t, err, errExtensionUnavailable, "an empty module is no module")
	_, err = empty.asset(extensionFeaturesFile)
	require.ErrorIs(t, err, fs.ErrNotExist, "a file the project does not have is absent")
}

// The lease is the host's own record of the server it started for the plugin, and nothing else.
func TestADevLeaseIsOnlyThePluginsOwnReadyServer(t *testing.T) {
	source := devSourceFixture(t, uiOnlyYaml)
	canonical, err := devcontract.CanonicalPath(source)
	require.NoError(t, err)
	ready := devserver.DevServerState{
		PluginID: "flux", Mode: devserver.DevServerModeManaged, DevPath: canonical, ViteStatus: devserver.DevProcessStatusReady, VitePort: 24101,
	}
	lease := func(change func(*devserver.DevServerState)) bool {
		state := ready
		change(&state)
		pm := newTestManager(t)
		pm.devServerMgr = &transactionDevServers{state: state}
		got, ok := pm.devExtensionLease("flux", source)
		if ok {
			require.Equal(t, 24101, got.port)
		}
		return ok
	}
	require.True(t, lease(func(*devserver.DevServerState) {}), "control: the ready server of the plugin's own source")
	require.False(t, lease(func(s *devserver.DevServerState) { s.PluginID = "other" }), "another plugin's server")
	require.False(t, lease(func(s *devserver.DevServerState) { s.Mode = devserver.DevServerModeIdle }), "no server")
	require.False(t, lease(func(s *devserver.DevServerState) { s.ViteStatus = devserver.DevProcessStatusStarting }), "a server that is not ready")
	require.False(t, lease(func(s *devserver.DevServerState) { s.DevPath = canonical + "-other" }), "the server of another source")
	require.False(t, lease(func(s *devserver.DevServerState) { s.VitePort = 0 }), "no port")
	require.False(t, lease(func(s *devserver.DevServerState) { s.VitePort = 65536 }), "no port")
	pm := newTestManager(t)
	_, ok := pm.devExtensionLease("flux", source)
	require.False(t, ok, "a manager with no dev server manager")
}

// A dev server that is slow, or that never answers, delays nothing: not the load, not the listing and not the end of the plugin.
func TestASlowDevServerNeverBlocksALoadAListingOrAShutdown(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "v", devAssets("v1"))
	stub.hold.Store(true)
	link := newDevLinkManager(t, stub)
	link.pm.devFirstWait = 20 * time.Millisecond
	link.pm.devPollWait = time.Hour // nothing but the end of the plugin can give up on a poll

	_, err := link.pm.InstallDevPluginFromPath(link.source)
	require.NoError(t, err, "the load gives up on the dev server and goes on")
	select {
	case <-stub.cancelled:
	case <-time.After(guard):
		t.Fatal("the load's own request was not given up")
	}
	row := listedPlugin(t, link.pm, "flux")
	require.Nil(t, row.Extension, "no source until the dev server answers")
	require.NotNil(t, row.HasPage)
	require.False(t, *row.HasPage, "nothing is known of its page, and the window loads nothing before its first generation")
	for range 3 {
		listedPlugin(t, link.pm, "flux") // the listing asks nobody
	}

	select {
	case <-stub.entered: // the load's own request, which the dev server held until the load gave up on it
	case <-time.After(guard):
		t.Fatal("the load's request never reached the dev server")
	}
	watcher := link.clock.watcher(t, 0)
	watcher.tick(t)
	select {
	case <-stub.entered: // the poll is in the dev server's hands
	case <-time.After(guard):
		t.Fatal("the poll never reached the dev server")
	}
	link.pm.Shutdown()
	select {
	case <-stub.cancelled:
	case <-time.After(guard):
		t.Fatal("the poll that was under way was not given up when the plugin was shut down")
	}
	watcher.requireStopped(t, "the plugin was shut down")
}

// A load that was too early for its dev server is completed by the watcher: the dev server is asked again, and the first answer
// is a generation of its own. A dev server that does not serve snapshots at all is asked in vain and costs the plugin nothing.
func TestAFirstFetchThatMissedIsPickedUpByTheWatcher(t *testing.T) {
	stub := newViteStub(t)
	stub.status.Store(http.StatusServiceUnavailable) // Vite is still compiling
	link := linkDevPlugin(t, stub)
	stub.awaitServed(t) // the load's own request
	watcher := link.clock.watcher(t, 0)
	require.Nil(t, listedPlugin(t, link.pm, "flux").Extension)
	require.False(t, *listedPlugin(t, link.pm, "flux").HasPage, "no page is known yet, so none is loaded")
	require.Equal(t, "Running", listedPlugin(t, link.pm, "flux").Phase, "the plugin runs without it")
	watcher.tick(t)
	stub.awaitServed(t) // the poll saw the same answer
	link.requireQuiet(t, "an answer that is not a snapshot")
	require.Nil(t, listedPlugin(t, link.pm, "flux").Extension)

	stub.status.Store(http.StatusOK)
	stub.serve(t, true, "page-1", devAssets("v1"))
	watcher.tick(t) // taken only when the poll before it is over
	link.requireChanged(t, "the first snapshot")
	generation := extensionGeneration(t, link.pm, "flux")
	module, err := link.pm.ReadExtensionAsset("flux", generation, "views")
	require.NoError(t, err)
	require.Equal(t, devAssets("v1")[extensionViewsFile], module)
	require.True(t, *listedPlugin(t, link.pm, "flux").HasPage)
}

// A project that declares no extension points has no manifest to publish, and it still has a page and a generation: an edit of
// the page is how it is loaded again.
func TestAProjectWithoutExtensionPointsStillHasAPageAndAGeneration(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", map[string]string{})
	link := linkDevPlugin(t, stub)
	row := listedPlugin(t, link.pm, "flux")
	require.NotNil(t, row.HasPage)
	require.True(t, *row.HasPage)
	require.NotNil(t, row.Extension)
	require.NotEmpty(t, row.Extension.Generation)
	require.Empty(t, row.Extension.Manifest)
	require.Empty(t, row.Extension.Error)
	_, err := link.pm.ReadExtensionAsset("flux", row.Extension.Generation, "views")
	require.ErrorIs(t, err, errExtensionUnavailable)

	stub.serve(t, true, "page-2", map[string]string{})
	link.clock.watcher(t, 0).tick(t)
	link.requireChanged(t, "an edit of the page")
	require.NotEqual(t, row.Extension.Generation, extensionGeneration(t, link.pm, "flux"))
}

// The watcher is bound to its load. Whatever ends the load ends it, and the plugin that is loaded again has one of its own.
func TestTheWatcherEndsWithItsLoad(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *devLink){
		"an unload":                   func(t *testing.T, l *devLink) { require.NoError(t, l.pm.UnloadPlugin("flux")) },
		"the quit of the application": func(_ *testing.T, l *devLink) { l.pm.Shutdown() },
		"a stop of the plugin":        func(t *testing.T, l *devLink) { require.NoError(t, l.pm.StopDevPlugin("flux")) },
		"a disable": func(t *testing.T, l *devLink) {
			_, err := l.pm.SetPluginEnabled("flux", false)
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			stub := newViteStub(t)
			stub.serve(t, true, "page-1", devAssets("v1"))
			link := linkDevPlugin(t, stub)
			watcher := link.clock.watcher(t, 0)
			require.True(t, watcher.running())

			end(t, link)

			watcher.requireStopped(t, name)
			require.Zero(t, link.clock.running(), "no watcher is left")
		})
	}
	t.Run("a reload", func(t *testing.T) {
		stub := newViteStub(t)
		stub.serve(t, true, "page-1", devAssets("v1"))
		link := linkDevPlugin(t, stub)
		old := link.clock.watcher(t, 0)
		_, err := link.pm.ReloadPlugin("flux")
		require.NoError(t, err)
		old.requireStopped(t, "the plugin was loaded again")
		fresh := link.clock.watcher(t, 1)
		require.True(t, fresh.running(), "and the new load has its own")
		require.Equal(t, 1, link.clock.running())
	})
}

// A plugin whose load is not the running one is not asked about, and a snapshot for it changes nothing: the candidate of an
// archive update can be Running before its commit is durable, and it is not the load a window may bind to.
func TestAWatcherLeavesALoadThatIsNotTheRunningOneAlone(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", devAssets("v1"))
	link := linkDevPlugin(t, stub)
	stub.awaitServed(t) // the load's own request
	watcher := link.clock.watcher(t, 0)
	generation := extensionGeneration(t, link.pm, "flux")
	link.pm.recordsMu.RLock()
	load := link.pm.extensionInstalls["flux"]
	link.pm.recordsMu.RUnlock()
	next, err := decodeDevExtension([]byte(`{"page":true,"pageVersion":"page-2","assets":{}}`))
	require.NoError(t, err)

	require.NoError(t, link.pm.beginArchivePersistence("flux"))
	link.pm.refreshDevExtension(load, next)
	link.requireQuiet(t, "a snapshot for a load that is not the running one")
	stub.serve(t, true, "page-2", devAssets("v2"))
	// The step is called here and not by a tick: a tick's poll can still be on its way when the publication ends, and then
	// it replaces the load and the watcher stops.
	link.pm.pollDevExtension(load)
	require.EqualValues(t, 1, stub.requests.Load(), "the dev server is not asked about it")
	link.pm.endArchivePersistence("flux")
	require.Equal(t, generation, extensionGeneration(t, link.pm, "flux"), "an aborted publication leaves the load as it was")

	watcher.tick(t)
	link.requireChanged(t, "the load runs again and the watcher asks again")
	require.NotEqual(t, generation, extensionGeneration(t, link.pm, "flux"))
}

// The read an owner's point declares is the one in the manifest its dev server compiled for this load, not a file that is
// on disk: an edit of the declaration retires the read of the old generation and admits the new.
func TestAnOwnersDeclaredReadIsTheOneItsDevServerCompiled(t *testing.T) {
	stub := newViteStub(t)
	declare := func(read string) map[string]string {
		return map[string]string{extensionManifestFile: strings.Replace(readTestOwner, "owner/near@2", read, 1)}
	}
	stub.serve(t, true, "page-1", declare("owner/near@2"))
	link := newDevLinkManager(t, stub)
	link.id, link.source = "owner", devSourceFixture(t, "id: owner\nversion: 0.3.0\ncapabilities:\n  - ui\n")
	_, err := link.pm.InstallDevPluginFromPath(link.source)
	require.NoError(t, err)
	installExtension(t, link.pm, "peer")
	binding := func(read string) extensionread.Binding {
		return extensionread.Binding{
			Point: "owner/slot", Offer: "peer/peer-view", Read: read,
			OwnerGeneration: extensionGeneration(t, link.pm, "owner"), ContributorGeneration: extensionGeneration(t, link.pm, "peer"),
		}
	}
	first := binding("owner/near@2")
	contract, ok := link.pm.ResolveExtensionRead(first)
	require.True(t, ok)
	require.Equal(t, "owner/near@2", contract.Operation)
	_, ok = link.pm.ResolveExtensionRead(binding("owner/near@3"))
	require.False(t, ok, "a read the manifest does not declare")

	stub.serve(t, true, "page-1", declare("owner/near@3"))
	link.clock.watcher(t, 0).tick(t)
	link.requireChanged(t, "an edit of the declaration")
	_, ok = link.pm.ResolveExtensionRead(first)
	require.False(t, ok, "the binding of the old generation is refused")
	_, ok = link.pm.ResolveExtensionRead(binding("owner/near@3"))
	require.True(t, ok, "the new declaration under the new generation")
}

// A dev server that is up and is not served by the preset says so: the link has a page the window can try, which is how the window
// says why there is none. It is published once, and the preset's own answer replaces it.
func TestADevServerThatIsNotThePresetsIsAPageTheWindowCanTry(t *testing.T) {
	stub := newViteStub(t)
	stub.status.Store(http.StatusNotFound)
	link := linkDevPlugin(t, stub)
	row := listedPlugin(t, link.pm, "flux")
	require.NotNil(t, row.HasPage)
	require.True(t, *row.HasPage)
	require.NotNil(t, row.Extension)
	require.NotEmpty(t, row.Extension.Generation)
	require.Empty(t, row.Extension.Manifest)
	require.Contains(t, row.Extension.Error, "omniviewExtensionsV1")
	watcher := link.clock.watcher(t, 0)
	watcher.tick(t)
	stub.awaitServed(t) // the load's own request
	stub.awaitServed(t) // the poll saw the same answer, and it is settled: nothing the test changes now reaches it
	link.requireQuiet(t, "the same answer again")
	require.Equal(t, row.Extension.Generation, extensionGeneration(t, link.pm, "flux"))

	stub.status.Store(http.StatusOK)
	stub.serve(t, true, "page-1", devAssets("v1"))
	watcher.tick(t)
	link.requireChanged(t, "the preset's first answer")
	next := listedPlugin(t, link.pm, "flux")
	require.Empty(t, next.Extension.Error)
	require.NotEqual(t, row.Extension.Generation, next.Extension.Generation)
	require.True(t, *next.HasPage)
}

// A link that is turned off is never the running load, so nothing watches it: a watcher that cannot find its load current only
// asks, about once a second, for as long as the link stays as it is.
func TestADisabledDevLinkKeepsNoWatcher(t *testing.T) {
	stub := newViteStub(t)
	stub.serve(t, true, "page-1", devAssets("v1"))
	link := linkDevPlugin(t, stub)
	watcher := link.clock.watcher(t, 0)
	require.Equal(t, 1, link.clock.running(), "a link that runs is watched")
	require.NoError(t, link.pm.UnloadPlugin("flux"))
	watcher.requireStopped(t, "its load was unloaded")

	// The host starts again with the plugin turned off: it is loaded from the state that was persisted, which says so.
	_, err := link.pm.LoadPlugin("flux", &LoadPluginOptions{ExistingState: &plugintypes.PluginStateRecord{ID: "flux", Enabled: false, DevMode: true, DevPath: link.source}})
	require.NoError(t, err)
	require.Equal(t, "Installed", listedPlugin(t, link.pm, "flux").Phase, "it is loaded as a plugin that is off")
	link.pm.recordsMu.RLock()
	off := link.pm.extensionInstalls["flux"]
	link.pm.recordsMu.RUnlock()
	require.NotNil(t, off)
	require.Nil(t, off.snapshot, "it has no snapshot, and a watcher is started for an install that has one")
	require.Zero(t, link.clock.running(), "so nothing watches it")
}
