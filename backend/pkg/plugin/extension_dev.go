package plugin

import (
	"context"
	"crypto/sha256"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

// A development link serves its interface from the Vite dev server the host started for it and keeps no assets directory,
// so nothing under plugins/<id>/assets says what it publishes. The Omniview preset of that dev server compiles the same
// extension files a build would and answers them at devExtensionPath; the host keeps the answer as an immutable
// snapshot and gives each version of it a generation of its own, which is what makes an edit of the source a hot reload.

const (
	// devExtensionPath is where the preset answers {page, pageVersion, assets}.
	devExtensionPath = "/__omniview/extensions/v1"
	// devExtensionInterval is how often a link's dev server is asked whether what it compiled changed.
	devExtensionInterval = 750 * time.Millisecond
	// devExtensionFirstWait bounds the one fetch a load makes. The load never waits longer for a dev server: one that is slow, dead
	// or without the preset is asked again by the watcher.
	devExtensionFirstWait = 2 * time.Second
	// devExtensionPollWait bounds each fetch of the watcher.
	devExtensionPollWait = 5 * time.Second
	// devExtensionBodyLimit bounds what a dev server may send in one answer: the three assets at their limits, escaped, with room to spare.
	devExtensionBodyLimit = 4 << 20
	// devPageVersionLimit bounds the opaque token that says which page build the dev server serves.
	devPageVersionLimit = 128
	// devExtensionHeaderLimit bounds the headers of an answer.
	devExtensionHeaderLimit = 16 << 10
)

// devExtensionFiles are the files of an extension package and the limit of each: the answer of a dev server holds no others.
//
//nolint:gochecknoglobals // A constant table.
var devExtensionFiles = [...]struct {
	name  string
	limit int
}{
	{extensionManifestFile, extensionManifestLimit},
	{retiredManifestFile, extensionManifestLimit},
	{extensionFeaturesFile, extensionModuleLimit},
	{extensionViewsFile, extensionModuleLimit},
}

// devAsset is one file of a snapshot. A file over its limit is not kept: it reads as too large, as it does on disk.
type devAsset struct {
	data     []byte
	tooLarge bool
}

// devExtension is what a link's dev server compiled at one moment, standing in for the assets directory of an installed
// plugin. It is immutable. The zero value is "nothing compiled yet", which is no source and no page.
type devExtension struct {
	page   bool                // the project has an ordinary page of its own
	assets map[string]devAsset // by file name; a file the project does not have is absent
	hash   string              // of everything above and of the page build the dev server serves: equal hashes are one version
	// noPreset marks the answer of a dev server that is up and is not served by the Omniview preset: it has nothing to publish,
	// and the window is let to load its page, which is how it learns why there is none.
	noPreset bool
}

// errDevNoPreset is what a dev server that is not served by the Omniview preset answers to the question of what it compiled.
var errDevNoPreset = errors.New("the dev server does not serve extension snapshots: add omniviewBundleV1() to its Vite config")

func devNoPreset() *devExtension {
	return &devExtension{page: false, assets: map[string]devAsset{}, hash: "no preset", noPreset: true}
}

// compiled reports whether the dev server has answered at all.
func (d *devExtension) compiled() bool { return d.hash != "" }

// asset answers a file as readAsset answers it for an installed plugin: fs.ErrNotExist when the project has none, and
// errExtensionTooLarge or errExtensionUnavailable for one that is over its limit or empty.
func (d *devExtension) asset(name string) ([]byte, error) {
	file, ok := d.assets[name]
	switch {
	case !ok:
		return nil, fs.ErrNotExist
	case file.tooLarge:
		return nil, errExtensionTooLarge
	case len(file.data) == 0:
		return nil, errExtensionUnavailable
	}
	return file.data, nil
}

// decodeDevExtension reads the answer of a dev server. pageVersion says which build of the page the dev server serves, so
// that an edit of the page alone is a new version too.
func decodeDevExtension(body []byte) (*devExtension, error) {
	var answer struct {
		Page        bool              `json:"page"`
		PageVersion string            `json:"pageVersion"`
		Assets      map[string]string `json:"assets"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("the dev server's answer is not an extension snapshot: %w", err)
	}
	if len(answer.PageVersion) > devPageVersionLimit {
		return nil, errors.New("the dev server's page version is too long")
	}
	next := &devExtension{page: answer.Page, assets: make(map[string]devAsset, len(devExtensionFiles)), hash: "", noPreset: false}
	digest := sha256.New()
	fmt.Fprintf(digest, "page=%t\x00version=%d:%s\x00", answer.Page, len(answer.PageVersion), answer.PageVersion)
	for _, file := range devExtensionFiles {
		text, present := answer.Assets[file.name]
		fmt.Fprintf(digest, "%s\x00present=%t\x00len=%d\x00", file.name, present, len(text))
		if !present {
			continue
		}
		if len(text) > file.limit {
			next.assets[file.name] = devAsset{data: nil, tooLarge: true}
			continue
		}
		digest.Write([]byte(text))
		next.assets[file.name] = devAsset{data: []byte(text), tooLarge: false}
	}
	next.hash = string(digest.Sum(nil))
	return next, nil
}

// devLease is the one dev server a link may be asked about: the Vite server the host started for the plugin, on the
// loopback port the host leased to it. Only devExtensionLease issues one, from the state of the host's own dev server
// manager; nothing that a plugin, its record or its dev server says can name another address.
type devLease struct{ port int }

func (l devLease) url() string {
	return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(l.port)) + devExtensionPath
}

// dialDevServer connects to an IPv4 loopback address and to nothing else. Whatever a URL or a redirect names, no other host
// is dialled and no name is resolved.
func dialDevServer(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil || network != "tcp" || host != "127.0.0.1" {
		return nil, fmt.Errorf("refusing to dial %q: a dev server is reached at 127.0.0.1 and nowhere else", address)
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp4", address)
}

// Every request carries its own deadline (its context), which bounds the wait for headers and for the body alike.
//
//nolint:gochecknoglobals // One client, with the dial guard and the redirect refusal below, for every link.
var devExtensionClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                  nil,
		DialContext:            dialDevServer,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: devExtensionHeaderLimit,
	},
	// A redirect is an answer, not an instruction: it is refused as any status but 200.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// fetchDevExtension asks the leased dev server what it compiled. Only a JSON answer with status 200 and at most
// devExtensionBodyLimit bytes counts, and every file in it is held to its own limit. A dev server that has no such route (a
// 404, or the page Vite answers for a path it does not know) is not served by the preset: errDevNoPreset. Any other status is a
// dev server that is not ready, which the preset says with a 503 while its page has no first build.
func fetchDevExtension(ctx context.Context, lease devLease) (*devExtension, error) {
	if lease.port < 1 || lease.port > 65535 {
		return nil, errors.New("no dev server port")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, lease.url(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := devExtensionClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusNotFound:
		return nil, errDevNoPreset
	case response.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the dev server answered %s", response.Status)
	}
	if kind, _, parseErr := mime.ParseMediaType(response.Header.Get("Content-Type")); parseErr != nil || kind != "application/json" {
		return nil, errDevNoPreset
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, devExtensionBodyLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > devExtensionBodyLimit {
		return nil, errExtensionTooLarge
	}
	return decodeDevExtension(body)
}

// devExtensionLease answers the dev server the host leased to plugin id for source, once its Vite server is ready.
func (pm *pluginManager) devExtensionLease(id, source string) (devLease, bool) {
	if pm.devServerMgr == nil {
		return devLease{port: 0}, false
	}
	state := pm.devServerMgr.GetDevServerState(id)
	if state.PluginID != id || state.Mode != devserver.DevServerModeManaged || state.ViteStatus != devserver.DevProcessStatusReady ||
		state.VitePort < 1 || state.VitePort > 65535 {
		return devLease{port: 0}, false
	}
	canonical, err := devcontract.CanonicalPath(source)
	if err != nil || state.DevPath != canonical {
		return devLease{port: 0}, false
	}
	return devLease{port: state.VitePort}, true
}

// devExtensionFor is the one fetch of a load of a development link, and it waits at most devExtensionFirstWait for the dev
// server: whatever it does not get, the watcher gets. recordsMu is not held across the network, but the plugin's own
// operations lock is, because the load runs under it (LoadPlugin, ReloadManagedPlugin and the recovery of a crash all hold it
// for the whole load): an unload, a stop or a reload of the same plugin waits behind a dev server that is slow to answer for up
// to that long, and no operation on another plugin does. A dev server that is not the preset's is a state of the link, as it is
// for the watcher.
func (pm *pluginManager) devExtensionFor(rec *plugintypes.PluginRecord) *devExtension {
	if pm.extensionsOff || !devLinked(rec.DevMode, rec.DevPath) || !publishesExtensions(rec.ID, rec.Origin, rec.Metadata) {
		return nil
	}
	lease, ok := pm.devExtensionLease(rec.ID, rec.DevPath)
	if !ok {
		return nil
	}
	wait := devExtensionFirstWait
	if pm.devFirstWait > 0 {
		wait = pm.devFirstWait
	}
	ctx, cancel := context.WithTimeout(pm.installBaseContext(), wait)
	defer cancel()
	next, err := fetchDevExtension(ctx, lease)
	switch {
	case errors.Is(err, errDevNoPreset):
		return devNoPreset()
	case err != nil:
		return nil
	}
	return next
}

// devLinked reports whether a record is a development link: its interface is served by a dev server, not installed.
func devLinked(devMode bool, devPath string) bool { return devMode || devPath != "" }

// devExtensionTicks is the clock of the watchers. A test injects its own.
func (pm *pluginManager) devExtensionTicks() (<-chan time.Time, func()) {
	if pm.devTicker != nil {
		return pm.devTicker()
	}
	ticker := time.NewTicker(devExtensionInterval)
	return ticker.C, ticker.Stop
}

// watchDevExtension asks the dev server of the link s about once per devExtensionInterval, until s is retired: by an
// unload, a stop, a crash, a disable, the quit of the application or the refresh that replaces it. It is the only
// goroutine a link adds and nothing waits for it.
func (pm *pluginManager) watchDevExtension(s *extensionInstall) {
	ticks, stop := pm.devExtensionTicks()
	defer stop()
	for {
		select {
		case <-s.life.Done():
			return
		case <-ticks:
			pm.pollDevExtension(s)
		}
	}
}

// pollDevExtension is one step of the watcher. A dev server that is dead, slow, restarting or failing to compile changes
// nothing: the snapshot stands until it answers with another.
func (pm *pluginManager) pollDevExtension(s *extensionInstall) {
	if !pm.extensionCurrent(s.id, s) {
		return
	}
	lease, ok := pm.devExtensionLease(s.id, s.devSource)
	if !ok {
		return
	}
	wait := devExtensionPollWait
	if pm.devPollWait > 0 {
		wait = pm.devPollWait
	}
	ctx, cancel := context.WithTimeout(s.life, wait)
	defer cancel()
	next, err := fetchDevExtension(ctx, lease)
	switch {
	case errors.Is(err, errDevNoPreset):
		next = devNoPreset()
	case err != nil:
		return
	}
	pm.refreshDevExtension(s, next)
}

// refreshDevExtension replaces the load s by one that carries next, under a generation of its own: whatever was bound to s,
// a mounted contribution, a module read, a related read on its way, is fenced, and the window reads the inventory again.
// A snapshot with the content of the one s holds changes nothing and announces nothing, and neither does one for a load that
// is no longer the running one.
func (pm *pluginManager) refreshDevExtension(s *extensionInstall, next *devExtension) {
	pm.recordsMu.Lock()
	if pm.extensionInstalls[s.id] != s || !pm.extensionCurrentLocked(s.id, s) || s.snapshot.hash == next.hash {
		pm.recordsMu.Unlock()
		return
	}
	pm.replaceExtensionLocked(s.id, newExtensionInstall(s.id, s.machine, next, s.devSource))
	pm.recordsMu.Unlock()
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: s.id})
}
