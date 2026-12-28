package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

	"github.com/gofrs/flock"
	"github.com/wailsapp/wails/v3/pkg/application"
	wailsupdater "github.com/wailsapp/wails/v3/pkg/updater"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	feed "github.com/omniviewdev/omniview/internal/updater"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// feedRequestCounts counts and steers requests to a signed feed fixture.
type feedRequestCounts struct {
	manifest      atomic.Int32
	payload       atomic.Int32
	failDownload  atomic.Bool
	blockManifest atomic.Bool
	blockPayload  atomic.Bool
	onManifest    atomic.Pointer[func()]
	// published replaces the served version, as a later release would.
	published atomic.Pointer[string]
	// requestBlocked receives once a blocked request waits; released ends every wait at cleanup.
	requestBlocked chan struct{}
	released       chan struct{}
}

// block holds a request until the client cancels it or the fixture closes.
func (requests *feedRequestCounts) block(r *http.Request) {
	select {
	case requests.requestBlocked <- struct{}{}:
	default:
	}
	select {
	case <-r.Context().Done():
	case <-requests.released:
	}
}

// newSignedFeedFixture serves a signed nightly manifest for version and its
// linux/amd64 payload. The provider follows providerChannel and keeps its
// rollback checkpoints in root.
func newSignedFeedFixture(t *testing.T, version, providerChannel, root string) (*httptest.Server, *feed.Provider, *feedRequestCounts) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	public, ok := key.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("ed25519 private key returned a non-ed25519 public key")
	}
	body := []byte("nightly binary")
	digest := sha256.Sum256(body)
	filename := "Omniview_" + version + "_linux_amd64"
	requests := &feedRequestCounts{requestBlocked: make(chan struct{}, 1), released: make(chan struct{})}
	var base string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version, filename := version, filename
		if later := requests.published.Load(); later != nil {
			version, filename = *later, "Omniview_"+*later+"_linux_amd64"
		}
		switch r.URL.Path {
		case "/channels/index.json":
			fmt.Fprint(w, `{"schema":"omniview-channel-index/v1","channels":[{"channel":"feature-abc","branch":"feature/abc","status":"active","desktopVersion":"1.0.1-feature-abc.1.1"}]}`)
		case "/channels/nightly.json":
			requests.manifest.Add(1)
			if requests.blockManifest.Load() {
				requests.block(r)
				return
			}
			if hook := requests.onManifest.Load(); hook != nil {
				(*hook)()
			}
			payload, err := json.Marshal(map[string]any{
				"schema": "omniview-update-manifest/v1", "product": "omniview",
				"channel": "nightly", "version": version,
				"issuedAt": time.Now().UTC(), "releaseUrl": "https://example.test/notes",
				"artifacts": []any{map[string]any{
					"platform": "linux", "arch": "amd64", "kind": "update",
					"filename": filename, "url": base + "/releases/nightly/" + version + "/" + filename,
					"size": len(body), "sha256": hex.EncodeToString(digest[:]),
				}},
			})
			if err != nil {
				t.Error(err)
				return
			}
			keyID := sha256.Sum256(public)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema":  "omniview-update-envelope/v1",
				"payload": base64.StdEncoding.EncodeToString(payload),
				"signatures": []any{map[string]string{
					"keyId": hex.EncodeToString(keyID[:8]), "algorithm": "ed25519",
					"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload)),
				}},
			})
		case "/releases/nightly/" + version + "/" + filename:
			requests.payload.Add(1)
			if requests.failDownload.Load() {
				http.Error(w, "download failed", http.StatusInternalServerError)
				return
			}
			if requests.blockPayload.Load() {
				requests.block(r)
				return
			}
			http.ServeContent(w, r, filename, time.Time{}, bytes.NewReader(body))
		default:
			http.NotFound(w, r)
		}
	}))
	// Cleanups run last-in first-out: release blocked handlers, then close the server.
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(requests.released) })
	base = server.URL
	provider, err := feed.NewProviderWithConfig(providerChannel, root, nil, base, []ed25519.PublicKey{public}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return server, provider, requests
}

// nothingEnds stands for a host that has nothing to ask about before a restart.
func nothingEnds(context.Context, actions.AlsoEnds) (func(), error) { return func() {}, nil }

func newTestUpdater(t *testing.T, provider *feed.Provider, currentVersion string) *wailsupdater.Updater {
	t.Helper()
	u := wailsupdater.New(updateTestHost{})
	if err := u.Init(wailsupdater.Config{CurrentVersion: currentVersion, Platform: "linux", Arch: "amd64", Providers: []wailsupdater.Provider{provider}, Window: wailsupdater.WindowNone}); err != nil {
		t.Fatal(err)
	}
	return u
}

const (
	testNightlyCurrent = "0.0.0-nightly.20261111.1.1"
	testNightlyNext    = "0.0.0-nightly.20261112.1.1"
)

// newModeTestService returns a configured nightly service whose update mode is *mode.
func newModeTestService(t *testing.T, mode *atomic.Value) (*UpdateService, *feedRequestCounts) {
	t.Helper()
	_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "nightly", t.TempDir())
	s := &UpdateService{
		updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true,
		channel: "nightly", root: t.TempDir(), modeChanged: make(chan struct{}, 1),
		updateMode: func() string {
			current, _ := mode.Load().(string)
			return current
		},
	}
	return s, requests
}

// shutDownWithTest ends the service with the test and waits for its running check: ServiceShutdown only cancels, and a download writes into the test's directory until it returns.
func shutDownWithTest(t *testing.T, s *UpdateService) {
	t.Helper()
	t.Cleanup(func() {
		_ = s.ServiceShutdown()
		s.flow.Lock() // A check or a download holds it for as long as it writes.
	})
}

func TestScheduledCheckFollowsUpdateMode(t *testing.T) {
	tests := []struct {
		mode             string
		wantState        wailsupdater.State
		wantManifestHits int32
		wantPayloadHits  int32
	}{
		{coresettings.UpdateModeAutomatic, wailsupdater.StateReady, 1, 1},
		{coresettings.UpdateModeCheckOnly, wailsupdater.StateAvailable, 1, 0},
		{coresettings.UpdateModeManual, wailsupdater.StateIdle, 0, 0},
	}
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			var mode atomic.Value
			mode.Store(test.mode)
			s, requests := newModeTestService(t, &mode)
			s.runScheduledCheck(context.Background(), s.currentMode())
			status := s.Status()
			if status.State != string(test.wantState) || requests.manifest.Load() != test.wantManifestHits || requests.payload.Load() != test.wantPayloadHits {
				t.Fatalf("status %+v, manifest %d, payload %d", status, requests.manifest.Load(), requests.payload.Load())
			}
			if test.mode != coresettings.UpdateModeManual && (status.LastCheckedAt == "" || status.ReleaseURL != "https://example.test/notes") {
				t.Fatalf("check details missing: %+v", status)
			}
		})
	}
}

func TestManualCheckFollowsUpdateMode(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeCheckOnly)
	s, requests := newModeTestService(t, &mode)
	if err := s.Download(); err == nil || err.Error() != "no update is available; check for updates first" {
		t.Fatalf("Download before check: %v", err)
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	if state := s.Status().State; state != string(wailsupdater.StateAvailable) || requests.payload.Load() != 0 {
		t.Fatalf("check only: state %s, payload %d", state, requests.payload.Load())
	}
	if err := s.Download(); err != nil {
		t.Fatal(err)
	}
	if state := s.Status().State; state != string(wailsupdater.StateReady) {
		t.Fatalf("after Download: %s", state)
	}
}

func TestCancelStopsDownload(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeCheckOnly)
	s, requests := newModeTestService(t, &mode)
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	requests.blockPayload.Store(true)
	done := make(chan error, 1)
	go func() { done <- s.Download() }()
	select {
	case <-requests.requestBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("payload request did not start")
	}
	if err := s.Cancel(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Download after Cancel returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Download did not return after Cancel")
	}
	status := s.Status()
	if !status.Canceled || status.Error != "" || status.State == string(wailsupdater.StateReady) {
		t.Fatalf("after cancel: %+v", status)
	}
	if err := s.Cancel(); err == nil || err.Error() != "no update check or download is running" {
		t.Fatalf("second Cancel: %v", err)
	}
}

func TestModeChangeStartsCheck(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeManual)
	s, requests := newModeTestService(t, &mode)
	if err := s.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	shutDownWithTest(t, s)
	time.Sleep(200 * time.Millisecond)
	if got := requests.manifest.Load(); got != 0 {
		t.Fatalf("manual mode made %d manifest requests", got)
	}
	mode.Store(coresettings.UpdateModeAutomatic)
	s.settingsChanged()
	deadline := time.Now().Add(5 * time.Second)
	for requests.payload.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("mode change made %d payload requests", requests.payload.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRestartRequiresConfirmationForActiveWork(t *testing.T) {
	s := &UpdateService{
		updater: wailsupdater.New(updateTestHost{}),
		listActiveWork: func() []ActiveWork {
			return []ActiveWork{{Kind: "terminal", Description: "Terminal: bash"}}
		},
	}
	if err := s.Restart(false); !errors.Is(err, errActiveWorkBlocksRestart) {
		t.Fatalf("Restart(false): %v", err)
	}
	if got := (&UpdateService{}).ActiveWork(); got == nil || len(got) != 0 {
		t.Fatalf("ActiveWork without lister: %#v", got)
	}
}

// The windows know a refusal over active work by this text.
func TestActiveWorkRefusalText(t *testing.T) {
	if !strings.Contains(errActiveWorkBlocksRestart.Error(), "active work would be lost") {
		t.Fatal(errActiveWorkBlocksRestart)
	}
}

func TestUpdateTargetProblem(t *testing.T) {
	var mu sync.Mutex
	var probed []string
	writableExcept := func(denied string) func(string) bool {
		return func(dir string) bool {
			mu.Lock()
			probed = append(probed, dir)
			mu.Unlock()
			return dir != denied
		}
	}
	tests := []struct {
		name, path, goos, denied, want string
	}{
		{"darwin translocated", "/private/var/folders/x/AppTranslocation/ABC/d/Omniview.app/Contents/MacOS/Omniview", "darwin", "", "Move Omniview to your Applications folder and open it again to receive updates."},
		{"darwin disk image", "/Volumes/Omniview/Omniview.app/Contents/MacOS/Omniview", "darwin", "", "Omniview is running from a disk image. Copy it to your Applications folder and open it from there to receive updates."},
		{"darwin unwritable", "/Applications/Omniview.app/Contents/MacOS/Omniview", "darwin", "/Applications", "Omniview cannot replace itself in /Applications. Move it to a folder you can write to, or update it with the tool that installed it."},
		{"linux unwritable", "/opt/omniview/Omniview", "linux", "/opt/omniview", "Omniview cannot replace itself in /opt/omniview. Move it to a folder you can write to, or update it with the tool that installed it."},
		{"linux writable", "/home/user/bin/Omniview", "linux", "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := updateTargetProblem(test.path, test.goos, writableExcept(test.denied)); got != test.want {
				t.Fatalf("updateTargetProblem = %q, want %q", got, test.want)
			}
		})
	}
	if dir := t.TempDir(); !directoryIsWritable(dir) {
		t.Fatalf("temporary directory %s is not writable", dir)
	}
}

func TestUpdateModeDefaultsToCheckOnlyAndKeepsAStoredChoice(t *testing.T) {
	service, err := settingsservice.Initialize(settingsservice.Options{Categories: coresettings.Definitions(false)})
	if err != nil {
		t.Fatal(err)
	}
	hostScope := settingsservice.Scope{Kind: "host"}
	snapshot, err := service.GetSnapshot(hostScope)
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshot.Categories["general"].Settings["update_mode"].Value; got != coresettings.UpdateModeCheckOnly {
		t.Fatalf("update_mode default = %#v", got)
	}
	store, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if saveErr := store.SaveCategory("general", map[string]any{"update_mode": coresettings.UpdateModeAutomatic}); saveErr != nil {
		t.Fatal(saveErr)
	}
	stored, err := settingsservice.Initialize(settingsservice.Options{Store: store, Categories: coresettings.Definitions(false)})
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.CategoryValues("general")["update_mode"]; got != coresettings.UpdateModeAutomatic {
		t.Fatalf("stored update_mode = %#v", got)
	}
	for value, wantValid := range map[string]bool{"bogus": false, coresettings.UpdateModeCheckOnly: true} {
		result, validateErr := service.Validate(hostScope, "general.update_mode", value)
		if validateErr != nil {
			t.Fatal(validateErr)
		}
		if result.Valid != wantValid {
			t.Fatalf("Validate(%q) = %+v", value, result)
		}
	}
}

type updateTestHost struct{}

func (updateTestHost) Emit(string, ...any) bool                                        { return false }
func (updateTestHost) OnEvent(string, func(any)) func()                                { return func() {} }
func (updateTestHost) OpenWindow(wailsupdater.WindowOptions) wailsupdater.WindowHandle { return nil }
func (updateTestHost) Quit()                                                           {}

func TestUpdateServiceUnconfigured(t *testing.T) {
	u := wailsupdater.New(updateTestHost{})
	s := &UpdateService{updater: u, channel: releasechannel.Stable}
	if err := s.SwitchChannel(releasechannel.Nightly, false); err == nil || err.Error() != "updater is not configured" {
		t.Fatalf("SwitchChannel: %v", err)
	}
	list := s.ListChannels()
	if list.Current != releasechannel.Stable || len(list.Options) != 2 {
		t.Fatalf("ListChannels: %+v", list)
	}
	if got := s.Status(); got.Channel != releasechannel.Stable || got.SwitchTarget != "" {
		t.Fatalf("Status: %+v", got)
	}
}

func TestUpdateServiceListCurrentRetired(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, releasechannel.StateLabel("feature-abc")), 0700); err != nil {
		t.Fatal(err)
	}
	s := &UpdateService{channel: "feature-abc"}
	list := s.ListChannels()
	if len(list.Options) != 3 || list.Options[2].Status != "archived" || !list.Options[2].StateExists {
		t.Fatalf("ListChannels: %+v", list)
	}
	if list.Options[2].StatePath != filepath.Join(home, ".omniview-feature-abc") {
		t.Fatalf("channel path: %q", list.Options[2].StatePath)
	}
}

func TestUpdateServiceListCurrentCustomRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := t.TempDir()
	s := &UpdateService{channel: releasechannel.Stable, root: root}
	list := s.ListChannels()
	if list.Options[0].StatePath != root || !list.Options[0].StateExists {
		t.Fatalf("current channel: %+v", list.Options[0])
	}
	if want := filepath.Join(home, ".omniview-nightly"); list.Options[1].StatePath != want || list.Options[1].StateExists {
		t.Fatalf("other channel: %+v", list.Options[1])
	}
}

func TestUpdateServiceProfileMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, ".omniview")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "settings.db"), []byte("settings"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &UpdateService{channel: releasechannel.Stable, root: root}
	option := s.ListChannels().Options[0]
	if option.StateInUse != "in-use" || option.StateModifiedAt == "" || option.StateFileModifiedAt["settings.db"] == "" {
		t.Fatalf("profile metadata: %+v", option)
	}
	if _, ok := option.StateFileModifiedAt["plugin_state.json"]; ok {
		t.Fatalf("reported missing file: %+v", option.StateFileModifiedAt)
	}
}

func TestSwitchChannelDownloadsAndSeeds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, ".omniview")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	version := "0.0.0-nightly.20261112.1.1"
	_, provider, requests := newSignedFeedFixture(t, version, "stable", root)
	u := newTestUpdater(t, provider, "1.0.0")
	s := &UpdateService{updater: u, provider: provider, configured: true, channel: "stable", root: root}
	var checking, downloading []string
	s.emit = func(name string, data any) {
		if status, ok := data.(UpdateStatus); ok && name == updateStatusChangedEvent {
			switch status.State {
			case string(wailsupdater.StateChecking):
				checking = append(checking, status.SwitchTarget)
			case string(wailsupdater.StateDownloading):
				downloading = append(downloading, status.SwitchTarget)
			}
		}
	}
	list := s.ListChannels()
	if len(list.Options) != 3 || list.Options[2].Channel != "feature-abc" || list.Options[2].DesktopVersion == "" {
		t.Fatalf("ListChannels: %+v", list)
	}
	if err := s.SwitchChannel("feature-missing", false); err == nil || !strings.Contains(err.Error(), "has no active desktop release") {
		t.Fatalf("missing feature: %v", err)
	}
	createTarget := func() {
		if err := os.Mkdir(filepath.Join(home, ".omniview-nightly"), 0700); err != nil {
			t.Error(err)
		}
	}
	requests.onManifest.Store(&createTarget)
	if err := s.SwitchChannel("nightly", true); err == nil {
		t.Fatal("switch accepted concurrently created target")
	}
	if s.Status().State == string(wailsupdater.StateReady) {
		t.Fatal("seed failure left update staged")
	}
	requests.onManifest.Store(nil)
	if err := os.Remove(filepath.Join(home, ".omniview-nightly")); err != nil {
		t.Fatal(err)
	}
	requests.failDownload.Store(true)
	if err := s.SwitchChannel("nightly", true); err == nil {
		t.Fatal("failed download succeeded")
	}
	if got := s.Status(); got.SwitchTarget != "" || got.AvailableVersion != "" {
		t.Fatalf("failed download left the switch: %+v", got)
	}
	// The first try found the other channel's data and downloaded nothing.
	if !slices.Equal(checking, []string{"nightly", "nightly"}) || !slices.Equal(downloading, []string{"nightly"}) {
		t.Fatalf("switch targets said while checking %q, while downloading %q", checking, downloading)
	}
	if _, err := os.Lstat(filepath.Join(home, ".omniview-nightly")); !os.IsNotExist(err) {
		t.Fatalf("failed download left seed target: %v", err)
	}
	requests.failDownload.Store(false)
	if err := s.SwitchChannel("nightly", true); err != nil {
		t.Fatal(err)
	}
	status := s.Status()
	if status.State != string(wailsupdater.StateReady) || status.SwitchTarget != "nightly" || status.AvailableVersion != version {
		t.Fatalf("Status: %+v", status)
	}
	data, err := os.ReadFile(filepath.Join(home, ".omniview-nightly", "switch-seed.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seed struct {
		Schema string `json:"schema"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(data, &seed); err != nil || seed.Schema != "omniview-switch-seed/v1" || seed.Source != root {
		t.Fatalf("seed: %s: %v", data, err)
	}
	if err := s.SwitchChannel("feature-abc", false); err == nil || !strings.Contains(err.Error(), "restart to apply") {
		t.Fatalf("switch while ready: %v", err)
	}
}

// abandonedSwitch is a stable app in a home of its own. The function it returns opens it again, as after a quit: nothing of a switch is
// remembered but what is on disk. After it come the state roots of the stable and the nightly channel.
func abandonedSwitch(t *testing.T) (func() *UpdateService, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, ".omniview")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() *UpdateService {
		_, provider, _ := newSignedFeedFixture(t, "0.0.0-nightly.20261112.1.1", "stable", root)
		return &UpdateService{
			updater: newTestUpdater(t, provider, "1.0.0"), provider: provider, configured: true, channel: "stable", root: root,
			prepareEnd: nothingEnds,
		}
	}, root, filepath.Join(home, ".omniview-nightly")
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// A switch that was downloaded and never restarted into leaves its request to copy behind.
func TestSwitchChannelForgetsAnAbandonedCopy(t *testing.T) {
	started, _, target := abandonedSwitch(t)
	for _, copyAgain := range []bool{true, false} {
		if err := started().SwitchChannel("nightly", true); err != nil {
			t.Fatal(err)
		}
		s := started()
		if option := s.ListChannels().Options[1]; option.Channel != "nightly" || option.StateExists {
			t.Fatalf("an abandoned switch counts as data: %+v", option)
		}
		if err := s.SwitchChannel("nightly", copyAgain); err != nil {
			t.Fatal(err)
		}
		if got := fileExists(filepath.Join(target, instance.SwitchSeedFile)); got != copyAgain {
			t.Fatalf("copy %v, request %v", copyAgain, got)
		}
	}
	if fileExists(target) {
		t.Fatal("the abandoned target is still there")
	}
}

// The person's own request is theirs however the way to the profile is spelled.
func TestSwitchChannelKnowsItsOwnRequestThroughALink(t *testing.T) {
	started, root, target := abandonedSwitch(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	if err := instance.WriteSwitchSeed(target, link); err != nil {
		t.Fatal(err)
	}
	own := flock.New(filepath.Join(root, ".lock"))
	if locked, err := own.TryLock(); err != nil || !locked {
		t.Fatalf("lock: %v, %v", locked, err)
	}
	defer own.Unlock() //nolint:errcheck // The test is over.
	if err := started().SwitchChannel("nightly", false); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchChannelLeavesDataBesideARequest(t *testing.T) {
	started, root, target := abandonedSwitch(t)
	if err := instance.WriteSwitchSeed(target, root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "settings.db"), []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := started()
	if option := s.ListChannels().Options[1]; !option.StateExists {
		t.Fatalf("data not listed: %+v", option)
	}
	if err := s.SwitchChannel("nightly", false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "settings.db"))
	if err != nil || string(data) != "theirs" {
		t.Fatalf("settings.db: %q, %v", data, err)
	}
}

// The request of another app stands while that app is open: it may still restart into the channel.
func TestSwitchChannelKeepsTheRequestOfAnOpenApp(t *testing.T) {
	started, root, target := abandonedSwitch(t)
	other := root + "-feature-abc"
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := instance.WriteSwitchSeed(target, other); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(target, instance.SwitchSeedFile)
	theirs, err := os.ReadFile(seed)
	if err != nil {
		t.Fatal(err)
	}
	open := flock.New(filepath.Join(other, ".lock"))
	if locked, lockErr := open.TryLock(); lockErr != nil || !locked {
		t.Fatalf("lock: %v, %v", locked, lockErr)
	}
	for _, copyData := range []bool{true, false} {
		if err = started().SwitchChannel("nightly", copyData); !errors.Is(err, instance.ErrSwitchCopyWanted) {
			t.Fatalf("copy %v: %v", copyData, err)
		}
	}
	kept, err := os.ReadFile(seed)
	if err != nil || !bytes.Equal(kept, theirs) {
		t.Fatalf("the request of the open app: %q, %v", kept, err)
	}
	if err = open.Unlock(); err != nil {
		t.Fatal(err)
	}
	if err = started().SwitchChannel("nightly", false); err != nil {
		t.Fatal(err)
	}
	if fileExists(target) {
		t.Fatal("the request of a closed app is still there")
	}
}

func TestRolledBackRestartSkipsThatVersion(t *testing.T) {
	root := t.TempDir()
	newService := func() (*UpdateService, *feedRequestCounts) {
		_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "nightly", root)
		s := &UpdateService{
			updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true,
			channel: "nightly", root: root, version: testNightlyCurrent, modeChanged: make(chan struct{}, 1),
			updateMode: func() string { return coresettings.UpdateModeAutomatic },
		}
		s.recoverFromFailedRestart()
		return s, requests
	}
	failRestart := func() {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, restartTargetFile), []byte(testNightlyNext), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	failRestart()
	s, requests := newService()
	s.runScheduledCheck(context.Background(), coresettings.UpdateModeCheckOnly)
	if first := s.Status(); first.State != string(wailsupdater.StateAvailable) || first.Error != "Omniview "+testNightlyNext+" did not start, so Omniview kept "+testNightlyCurrent+". You can try again." {
		t.Fatalf("after first rollback: %+v", first)
	}
	failRestart()
	s, requests = newService()
	if _, err := os.Stat(filepath.Join(root, restartTargetFile)); !os.IsNotExist(err) {
		t.Fatalf("restart record kept: %v", err)
	}
	s.runScheduledCheck(context.Background(), coresettings.UpdateModeAutomatic)
	status := s.Status()
	if status.State != string(wailsupdater.StateUpToDate) || requests.payload.Load() != 0 || !strings.Contains(status.Error, "did not start") {
		t.Fatalf("after rollback: %+v, payload %d", status, requests.payload.Load())
	}
	// The skip survives the next start, which has no restart record.
	s, requests = newService()
	s.runScheduledCheck(context.Background(), coresettings.UpdateModeAutomatic)
	if next := s.Status(); next.State != string(wailsupdater.StateUpToDate) || requests.payload.Load() != 0 || next.Error != "" {
		t.Fatalf("next start: %+v, payload %d", next, requests.payload.Load())
	}
}

func TestSuccessfulRestartSkipsNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, restartTargetFile), []byte(testNightlyCurrent), 0o600); err != nil {
		t.Fatal(err)
	}
	_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "nightly", root)
	s := &UpdateService{
		updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true, channel: "nightly", root: root, version: testNightlyCurrent,
		updateMode: func() string { return coresettings.UpdateModeAutomatic },
	}
	s.recoverFromFailedRestart()
	if _, err := os.Stat(filepath.Join(root, skippedVersionFile)); !os.IsNotExist(err) {
		t.Fatalf("successful restart recorded a skip: %v", err)
	}
	s.runScheduledCheck(context.Background(), coresettings.UpdateModeAutomatic)
	if status := s.Status(); status.State != string(wailsupdater.StateReady) || requests.payload.Load() != 1 || status.Error != "" {
		t.Fatalf("after successful restart: %+v", status)
	}
}

func TestCancelStopsCheck(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeCheckOnly)
	s, requests := newModeTestService(t, &mode)
	requests.blockManifest.Store(true)
	done := make(chan error, 1)
	go func() { done <- s.Check() }()
	select {
	case <-requests.requestBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("manifest request did not start")
	}
	if err := s.Cancel(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Check after Cancel returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Check did not return after Cancel")
	}
	if status := s.Status(); !status.Canceled || status.Error != "" {
		t.Fatalf("after cancel: %+v", status)
	}
}

func TestModeChangeWaitsForRunningOperation(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeManual)
	s, requests := newModeTestService(t, &mode)
	s.flow.Lock()
	if err := s.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	shutDownWithTest(t, s)
	mode.Store(coresettings.UpdateModeAutomatic)
	s.settingsChanged()
	time.Sleep(300 * time.Millisecond)
	if got := requests.manifest.Load(); got != 0 {
		t.Fatalf("check ran while another operation held the flow: %d", got)
	}
	s.flow.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for requests.payload.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("pending mode change made %d payload requests", requests.payload.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestModeChangeDuringCheckStopsAutomaticDownload(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeAutomatic)
	s, requests := newModeTestService(t, &mode)
	switchToCheckOnly := func() { mode.Store(coresettings.UpdateModeCheckOnly) }
	requests.onManifest.Store(&switchToCheckOnly)
	s.runScheduledCheck(context.Background(), coresettings.UpdateModeAutomatic)
	if status := s.Status(); status.State != string(wailsupdater.StateAvailable) || requests.payload.Load() != 0 {
		t.Fatalf("mode changed to Check only during the check: %+v, payload %d", status, requests.payload.Load())
	}
}

func TestScheduledChecksFollowTheCheckInterval(t *testing.T) {
	var mode atomic.Value
	mode.Store(coresettings.UpdateModeCheckOnly)
	s, requests := newModeTestService(t, &mode)
	var interval atomic.Int64
	interval.Store(int64(time.Hour))
	s.checkInterval = func() time.Duration { return time.Duration(interval.Load()) }

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.schedule(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	waitFor := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for requests.manifest.Load() < want {
			if time.Now().After(deadline) {
				t.Fatalf("manifest requests = %d, want at least %d", requests.manifest.Load(), want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor(1)
	time.Sleep(80 * time.Millisecond)
	if got := requests.manifest.Load(); got != 1 {
		t.Fatalf("an hour-long interval checked again after %d requests", got)
	}

	interval.Store(int64(20 * time.Millisecond))
	s.settingsChanged()
	waitFor(3)
}

func TestCheckIntervalFallsBackToTheDefault(t *testing.T) {
	for _, bad := range []time.Duration{0, -time.Hour} {
		s := &UpdateService{checkInterval: func() time.Duration { return bad }}
		if got := s.interval(); got != scheduledCheckInterval {
			t.Fatalf("interval %v = %v", bad, got)
		}
	}
	if got := (&UpdateService{}).interval(); got != scheduledCheckInterval {
		t.Fatalf("no setting: %v", got)
	}
	if got := CheckIntervalOf(map[string]any{"check_interval_hours": float64(12)}); got != 12*time.Hour {
		t.Fatalf("12 hours: %v", got)
	}
	for _, bad := range []any{nil, "6", float64(0), float64(-1), float64(100000), 1.5} {
		if got := CheckIntervalOf(map[string]any{"check_interval_hours": bad}); got != scheduledCheckInterval {
			t.Fatalf("%v: %v", bad, got)
		}
	}
}

func TestRestartAsksAboutRunningOperationsBeforeItReplacesAnything(t *testing.T) {
	s := &UpdateService{
		prepareEnd: func(context.Context, actions.AlsoEnds) (func(), error) {
			return nil, resourcev2.NewError(apperror.CodeDeclined, "")
		},
		restartApp: func(context.Context) error { t.Error("the app was restarted"); return nil },
		ready:      true,
	}
	var problem *apperror.AppError
	if err := s.Restart(true); !errors.As(err, &problem) || problem.Code != apperror.CodeDeclined {
		t.Fatalf("a restart that the person took back: %v", err)
	}
	if s.phase != "" || s.restarting {
		t.Fatal("a restart that the person took back left the updater busy")
	}
}

// The windows stay in use while the update is unpacked: what a yes did not cover is asked about before the app is replaced.
func TestRestartAsksAgainBeforeTheSwapAndKeepsRunningOnNo(t *testing.T) {
	asked, resumed := 0, 0
	s, _, _ := newCachedTestService(t)
	restarted := false
	s.restartApp = func(context.Context) error {
		restarted = true
		return nil
	}
	s.prepareEnd = func(context.Context, actions.AlsoEnds) (func(), error) {
		if asked++; asked > 1 {
			return nil, resourcev2.NewError(apperror.CodeDeclined, "")
		}
		return func() { resumed++ }, nil
	}
	var problem *apperror.AppError
	if err := s.Restart(true); !errors.As(err, &problem) || problem.Code != apperror.CodeDeclined {
		t.Fatalf("a restart taken back after the unpacking: %v", err)
	}
	if asked != 2 || restarted || resumed != 1 || s.restarting {
		t.Fatalf("asked %d times, restarted %v, resumed %d, restarting %v", asked, restarted, resumed, s.restarting)
	}
}

// The quit that the restart makes can be declined, when it asks about an edit typed after the last question. The helper gives up after a while, so
// the restart is given up: what it held runs again, and the update can be tried again.
func TestAQuitThatIsDeclinedGivesUpTheRestart(t *testing.T) {
	for _, when := range []string{"before the restart call returns", "after it"} {
		t.Run(when, func(t *testing.T) {
			s, _, _ := newCachedTestService(t)
			resumed := 0
			s.prepareEnd = func(context.Context, actions.AlsoEnds) (func(), error) { return func() { resumed++ }, nil }
			s.restartApp = func(context.Context) error {
				if when == "before the restart call returns" {
					s.abandonRestart()
				}
				return nil
			}
			if err := s.Restart(true); err != nil {
				t.Fatal(err)
			}
			if when == "after it" {
				s.abandonRestart()
			}
			status := s.Status()
			if resumed != 2 || s.restarting || status.State != string(wailsupdater.StateReady) {
				t.Fatalf("resumed %d, restarting %v, %s", resumed, s.restarting, status.State)
			}
			// The updater cannot start a second restart in this process, so it is not offered as one that could be tried again.
			if again := s.Restart(true); status.Error != restartGivenUp || again == nil || again.Error() != restartGivenUp {
				t.Fatalf("says %q, then %v", status.Error, again)
			}
			if _, err := os.Stat(filepath.Join(s.root, restartTargetFile)); !os.IsNotExist(err) {
				t.Fatalf("the restart that was given up would count as a failed start: %v", err)
			}
		})
	}
}

// helperOfARestart gives this test the environment of the swap helper that a running app of profile starts: the app's own, with what the
// host published for its children, and Wails' word that it is the helper. It runs what the helper runs before the swap.
func helperOfARestart(t *testing.T, profile instance.Profile) func(context.Context) error {
	t.Helper()
	published, err := profile.ChildEnvironment([]string{}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range published {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	return func(context.Context) error {
		t.Setenv("WAILS_UPDATER_HELPER", "1")
		instance.LeaveProfileInSwapHelper()
		return nil
	}
}

// stableProfile is the profile of a stable app with its state in a new home.
func stableProfile(t *testing.T) instance.Profile {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	profile, err := instance.Resolve(instance.Options{Channel: "stable", Home: home, StateRoot: filepath.Join(home, ".omniview"), Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(profile.Descriptor.StateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	return profile
}

func TestTheHelperOfAChannelSwitchNamesNothingOfTheOldProfile(t *testing.T) {
	profile := stableProfile(t)
	s := &UpdateService{root: profile.Descriptor.StateRoot, restartApp: helperOfARestart(t, profile)}
	if err := s.startHelper(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	// What the other channel's app inherits from the helper.
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(key, "OMNIVIEW_") {
			continue
		}
		for _, of := range []string{profile.Descriptor.StateRoot, profile.Descriptor.InstanceID, profile.Descriptor.WorkspaceID, profile.Descriptor.Generation} {
			if of != "" && value == of {
				t.Errorf("the helper passes on %s of the channel that is left", key)
			}
		}
	}
}

func TestTheHelperOfAnUpdateKeepsTheProfile(t *testing.T) {
	profile := stableProfile(t)
	root := profile.Descriptor.StateRoot
	s := &UpdateService{root: root, restartApp: helperOfARestart(t, profile)}
	// An earlier switch whose helper never ran left its record.
	if err := os.WriteFile(filepath.Join(root, instance.SwitchRestartFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.startHelper(context.Background(), "1.1.0"); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("OMNIVIEW_STATE_DIR"); got != root {
		t.Fatalf("the updated app starts on %q, not on %q", got, root)
	}
}

func TestTheRunningAppKeepsItsEnvironmentThroughASwitch(t *testing.T) {
	profile := stableProfile(t)
	root := profile.Descriptor.StateRoot
	helperOfARestart(t, profile)
	t.Setenv("WAILS_UPDATER_HELPER", "")
	if err := os.WriteFile(filepath.Join(root, instance.SwitchRestartFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	instance.LeaveProfileInSwapHelper()
	if got := os.Getenv("OMNIVIEW_STATE_DIR"); got != root {
		t.Fatalf("a process that is no helper lost its state root: %q", got)
	}
}

// switchedWithACopy is a stable app that has downloaded nightly with a copy asked for, and nightly's state root.
func switchedWithACopy(t *testing.T) (*UpdateService, string) {
	t.Helper()
	started, _, target := abandonedSwitch(t)
	s := started()
	if err := s.SwitchChannel("nightly", true); err != nil {
		t.Fatal(err)
	}
	return s, target
}

func TestQuitTakesBackTheCopyOfASwitchThatWasNotRestarted(t *testing.T) {
	s, target := switchedWithACopy(t)
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the other channel still has the request after the quit: %v", err)
	}
}

func TestQuitKeepsTheCopyOfARestartUnderWay(t *testing.T) {
	for name, afterRestart := range map[string]func(*UpdateService){
		"the quit of the restart":                   func(*UpdateService) {},
		"a quit that was declined, with its helper": (*UpdateService).abandonRestart,
	} {
		t.Run(name, func(t *testing.T) {
			s, target := switchedWithACopy(t)
			s.restartApp = func(context.Context) error { return nil }
			if err := s.Restart(false); err != nil {
				t.Fatal(err)
			}
			afterRestart(s)
			if err := s.ServiceShutdown(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(target, instance.SwitchSeedFile)); err != nil {
				t.Fatalf("the restart lost its copy: %v", err)
			}
		})
	}
}

func TestQuitTakesBackTheCopyAfterARestartThatStartedNoHelper(t *testing.T) {
	s, target := switchedWithACopy(t)
	s.restartApp = func(context.Context) error { return errors.New("no helper") }
	if err := s.Restart(false); err == nil {
		t.Fatal("the restart did not fail")
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the other channel still has the request after the quit: %v", err)
	}
}

// A quit does not wait for a switch under way, which may not unwind before the process ends: here it is held where the window is told of the
// download, with the other channel's guard.
func TestQuitDuringTheDownloadTakesBackTheCopy(t *testing.T) {
	started, _, target := abandonedSwitch(t)
	s := started()
	downloading, quit := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.emit = func(_ string, data any) {
		if status, ok := data.(UpdateStatus); ok && status.State == string(wailsupdater.StateDownloading) {
			once.Do(func() {
				close(downloading)
				<-quit
			})
		}
	}
	switched := make(chan error, 1)
	go func() { switched <- s.SwitchChannel("nightly", true) }()
	<-downloading
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	left := fileExists(target)
	close(quit)
	if err := <-switched; err == nil {
		t.Error("the switch went on after the quit")
	}
	if left {
		t.Fatal("the other channel still has the request when the quit is over")
	}
}

// A switch that had not asked for its copy when the app quit asks for none.
func TestASwitchAsksForNoCopyOnceTheAppQuits(t *testing.T) {
	started, _, target := abandonedSwitch(t)
	s := started()
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	_ = s.SwitchChannel("nightly", true)
	if fileExists(target) {
		t.Fatal("a request to copy outlives the app")
	}
}

// After a declined restart a downloaded update is installed by opening the app again; a switch is not, and the words must not say so.
func TestADeclinedSwitchSaysToSwitchAgain(t *testing.T) {
	s, _ := switchedWithACopy(t)
	s.restartApp = func(context.Context) error { return nil }
	if err := s.Restart(false); err != nil {
		t.Fatal(err)
	}
	s.abandonRestart()
	again := s.Restart(false)
	for _, said := range []string{s.Status().Error, fmt.Sprint(again)} {
		if said != "Quit and open Omniview, then switch channels again" {
			t.Errorf("a declined switch says %q", said)
		}
	}
}

// Once a switch has let the other channel's guard go, a quit takes the request back only under a guard of its own: here another holds it.
func TestQuitAfterASwitchLeavesARequestThatAnotherGuards(t *testing.T) {
	s, target := switchedWithACopy(t)
	release, err := instance.LockSwitchProfile(context.Background(), target)
	if err != nil {
		t.Fatalf("the switch kept the guard: %v", err)
	}
	defer func() { _ = release() }()
	if err = s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(target, instance.SwitchSeedFile)) {
		t.Fatal("the request was removed while another held the guard")
	}
}
