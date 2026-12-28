package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	wailsupdater "github.com/wailsapp/wails/v3/pkg/updater"

	coresettings "github.com/omniviewdev/omniview/internal/settings"
)

const testNightlyLater = "0.0.0-nightly.20261113.1.1"

// newCachedTestService returns a service that has downloaded testNightlyNext, and the service a later run would make.
func newCachedTestService(t *testing.T) (*UpdateService, *feedRequestCounts, func() *UpdateService) {
	t.Helper()
	root := t.TempDir()
	_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "nightly", root)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	newService := func() *UpdateService {
		return &UpdateService{
			updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true,
			channel: "nightly", root: root, version: testNightlyCurrent, appDir: filepath.Dir(exe),
			prepareEnd: nothingEnds,
			updateMode: func() string { return coresettings.UpdateModeCheckOnly },
		}
	}
	s := newService()
	if setupErr := errors.Join(s.Check(), s.Download()); setupErr != nil {
		t.Fatal(setupErr)
	}
	if state := s.Status().State; state != string(wailsupdater.StateReady) {
		t.Fatalf("state %s", state)
	}
	return s, requests, newService
}

func downloads(t *testing.T, s *UpdateService) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.root, downloadDir))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestDownloadedUpdate(t *testing.T) {
	t.Run("is ready in the next run without another download", testDownloadReadyInTheNextRun)
	t.Run("that was altered is downloaded again", testAlteredDownload)
	t.Run("survives a failed check", testDownloadSurvivesAFailedCheck)
	t.Run("gives way to a newer release", testDownloadGivesWayToANewerRelease)
	t.Run("is deleted once installed, with partial files", testInstalledDownloadIsDeleted)
	t.Run("that fails or is canceled leaves no file", testFailedDownloadLeavesNoFile)
}

func testDownloadReadyInTheNextRun(t *testing.T) {
	_, requests, newService := newCachedTestService(t)
	next := newService()
	next.pruneInstalled()
	if err := next.Check(); err != nil {
		t.Fatal(err)
	}
	if state := next.Status().State; state != string(wailsupdater.StateReady) || requests.payload.Load() != 1 {
		t.Fatalf("state %s, payload requests %d", state, requests.payload.Load())
	}
}

func testAlteredDownload(t *testing.T) {
	cached := "Omniview_" + testNightlyNext + "_linux_amd64"
	s, _, newService := newCachedTestService(t)
	if err := os.WriteFile(filepath.Join(s.root, downloadDir, cached), []byte("nightly bogus!"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := newService()
	if err := next.Check(); err != nil {
		t.Fatal(err)
	}
	if state := next.Status().State; state != string(wailsupdater.StateAvailable) {
		t.Fatalf("state %s", state)
	}
}

func testDownloadSurvivesAFailedCheck(t *testing.T) {
	s, requests, _ := newCachedTestService(t)
	requests.blockManifest.Store(true)
	done := make(chan error, 1)
	go func() { done <- s.Check() }()
	<-requests.requestBlocked
	if err := s.Cancel(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check: %v", err)
	}
	server, provider, _ := newSignedFeedFixture(t, testNightlyLater, "nightly", t.TempDir())
	server.Close()
	s.updater, s.provider = newTestUpdater(t, provider, testNightlyCurrent), provider
	if err := s.Check(); err == nil {
		t.Fatal("check of a closed feed succeeded")
	}
	if status := s.Status(); status.State != string(wailsupdater.StateReady) || status.Error == "" || len(downloads(t, s)) != 1 {
		t.Fatalf("status %+v, files %v", status, downloads(t, s))
	}
}

func testDownloadGivesWayToANewerRelease(t *testing.T) {
	s, requests, _ := newCachedTestService(t)
	later := testNightlyLater
	requests.published.Store(&later)
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	if status := s.Status(); status.State != string(wailsupdater.StateAvailable) || len(downloads(t, s)) != 0 {
		t.Fatalf("status %+v, files %v", status, downloads(t, s))
	}
}

func testInstalledDownloadIsDeleted(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	newer := "Omniview_" + testNightlyLater + "_linux_amd64"
	for _, name := range []string{newer, newer + partialSuffix} {
		if err := os.WriteFile(filepath.Join(s.root, downloadDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.version = testNightlyNext
	s.pruneInstalled()
	if got := downloads(t, s); len(got) != 1 || got[0] != newer {
		t.Fatalf("files %v", got)
	}
}

func testFailedDownloadLeavesNoFile(t *testing.T) {
	s, requests, _ := newCachedTestService(t)
	later := testNightlyLater
	requests.published.Store(&later)
	requests.failDownload.Store(true)
	if err := errors.Join(s.Check(), s.Download()); err == nil {
		t.Fatal("download succeeded")
	}
	if status := s.Status(); status.State != string(wailsupdater.StateError) || len(downloads(t, s)) != 0 {
		t.Fatalf("status %+v, files %v", status, downloads(t, s))
	}
}

func TestUpToDateCheckClearsTheAvailableRelease(t *testing.T) {
	root := t.TempDir()
	_, provider, _ := newSignedFeedFixture(t, testNightlyNext, "nightly", root)
	s := &UpdateService{
		updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true, channel: "nightly", root: root,
		updateMode: func() string { return coresettings.UpdateModeCheckOnly },
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	if status := s.Status(); status.Size == 0 || status.PublishedAt == "" || status.Changes == nil {
		t.Fatalf("details missing: %+v", status)
	}
	s.updater.SkipVersion(testNightlyNext)
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	if status := s.Status(); status.AvailableVersion != "" || status.Size != 0 || status.ReleaseURL != "" || status.PublishedAt != "" {
		t.Fatalf("status %+v", status)
	}
}

func TestInstallProblemChecksWithoutDownloading(t *testing.T) {
	var mode = coresettings.UpdateModeAutomatic
	_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "nightly", t.TempDir())
	s := &UpdateService{
		updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true, channel: "nightly",
		installProblem: "cannot replace", root: t.TempDir(), updateMode: func() string { return mode },
	}
	s.runScheduledCheck(context.Background(), mode)
	if err := s.Download(); err == nil || err.Error() != "cannot replace" {
		t.Fatalf("Download: %v", err)
	}
	if err := s.SwitchChannel("stable", false); err == nil || err.Error() != "cannot replace" {
		t.Fatalf("SwitchChannel: %v", err)
	}
	if status := s.Status(); status.State != string(wailsupdater.StateAvailable) || status.InstallProblem != "cannot replace" || requests.payload.Load() != 0 {
		t.Fatalf("status %+v, payload %d", status, requests.payload.Load())
	}
}

func TestRestart(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	s.flow.Lock()
	if err := s.Restart(true); !errors.Is(err, errUpdateOperationRunning) {
		t.Fatalf("during an operation: %v", err)
	}
	s.flow.Unlock()
	failure := errors.New("no helper")
	folder := ""
	s.restartApp = func(context.Context) error {
		if target, err := os.ReadFile(filepath.Join(s.root, restartTargetFile)); err != nil || string(target) != testNightlyNext {
			t.Errorf("restart target %q: %v", target, err)
		}
		recorded, err := os.ReadFile(filepath.Join(s.root, stagingRecordFile))
		if err != nil || !s.ownsStaging(string(recorded)) || s.Status().State != string(wailsupdater.StateInstalling) {
			t.Errorf("record %q, state %s: %v", recorded, s.Status().State, err)
		}
		folder = string(recorded)
		return failure
	}
	if err := s.Restart(true); !errors.Is(err, failure) {
		t.Fatalf("failed restart: %v", err)
	}
	if status := s.Status(); status.State != string(wailsupdater.StateReady) || status.Error == "" {
		t.Fatalf("after a failed restart: %+v", status)
	}
	for _, path := range []string{folder, filepath.Join(s.root, stagingRecordFile), filepath.Join(s.root, restartTargetFile)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s kept: %v", path, err)
		}
	}
	s.restartApp = func(context.Context) error { return nil }
	if err := s.Restart(true); err != nil {
		t.Fatal(err)
	}
	if err := s.Restart(true); !errors.Is(err, wailsupdater.ErrRestartPending) {
		t.Fatalf("second restart: %v", err)
	}
	if recorded, err := os.ReadFile(filepath.Join(s.root, restartTargetFile)); err != nil || string(recorded) != testNightlyNext {
		t.Fatalf("restart record %q: %v", recorded, err)
	}
	// The version the helper starts, or keeps, deletes the folder.
	recorded, err := os.ReadFile(filepath.Join(s.root, stagingRecordFile))
	if err != nil {
		t.Fatal(err)
	}
	(&UpdateService{appDir: s.appDir, root: s.root}).removeAbandonedStaging()
	if _, statErr := os.Stat(string(recorded)); !os.IsNotExist(statErr) {
		t.Fatalf("folder kept after the restart: %v", statErr)
	}
}

func TestRestartWithAnAlteredDownload(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	path := s.cachePath(s.available.release)
	if err := os.WriteFile(path, []byte("nightly bogus!"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.restartApp = func(context.Context) error {
		t.Error("restarted with an altered file")
		return nil
	}
	if err := s.Restart(true); err == nil {
		t.Fatal("restart succeeded")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || s.Status().State != string(wailsupdater.StateError) {
		t.Fatalf("state %s, file: %v", s.Status().State, err)
	}
}

func TestRecordedStagingFolderCleanup(t *testing.T) {
	appDir, root := t.TempDir(), t.TempDir()
	tests := []struct {
		dir     string
		deleted bool
	}{
		{filepath.Join(appDir, "wails-update-dead"), true},
		{filepath.Join(appDir, "Other.app"), false},
		{filepath.Join(appDir, "nested", "wails-update-deep"), false},
		{filepath.Join(t.TempDir(), "wails-update-elsewhere"), false},
	}
	s := &UpdateService{appDir: appDir, root: root}
	for _, test := range tests {
		if err := os.MkdirAll(test.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		s.writeStagingRecord(test.dir)
		s.removeAbandonedStaging()
		if _, err := os.Stat(test.dir); os.IsNotExist(err) != test.deleted {
			t.Errorf("%s: deleted = %v, want %v", test.dir, os.IsNotExist(err), test.deleted)
		}
	}
}

func TestLeftoverStagingFolders(t *testing.T) {
	old := time.Now().Add(-15 * 24 * time.Hour)
	tests := []struct {
		name    string
		files   map[string]string
		fresh   bool
		deleted bool
	}{
		{name: "bundle", files: map[string]string{"Omniview.app/x": "", ".payload-1/y": ""}, deleted: true},
		{name: "binary", files: map[string]string{"Omniview_1.0.0_linux_amd64": ""}, deleted: true},
		{name: "partial archive", files: map[string]string{".artifact": "PK\x03\x04Omniview.app/Contents"}, deleted: true},
		{name: "opened in Finder", files: map[string]string{"Omniview.app/x": "", ".DS_Store": ""}, deleted: true},
		{name: "recent", files: map[string]string{"Omniview.app/x": ""}, fresh: true},
		{name: "another app's archive", files: map[string]string{".artifact": "PK\x03\x04Other.app/"}},
		{name: "another app", files: map[string]string{"Other.app/x": ""}},
		{name: "something else too", files: map[string]string{"Omniview.app/x": "", "notes.txt": ""}},
		{name: "empty"},
	}
	appDir := t.TempDir()
	s := &UpdateService{appDir: appDir}
	for i, test := range tests {
		dir := filepath.Join(appDir, "wails-update-"+strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, content := range test.files {
			path := filepath.Join(dir, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		if !test.fresh {
			if err := os.Chtimes(dir, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := filepath.Join(appDir, "wails-update-link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Skip("cannot make a symlink:", err)
	}
	s.removeLeftovers()
	for i, test := range tests {
		_, err := os.Stat(filepath.Join(appDir, "wails-update-"+strconv.Itoa(i)))
		if os.IsNotExist(err) != test.deleted {
			t.Errorf("%s: deleted = %v, want %v", test.name, os.IsNotExist(err), test.deleted)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("symlink removed: %v", err)
	}
}

func TestUpdateTargetProblemOnDisk(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs file permissions that bind this user")
	}
	makeBundle := func(dir string) string {
		bundle := filepath.Join(dir, "Omniview (feature-ui-next).app")
		if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o700); err != nil {
			t.Fatal(err)
		}
		return bundle
	}
	executable := func(bundle string) string { return filepath.Join(bundle, "Contents", "MacOS", "Omniview") }
	home := filepath.Join(t.TempDir(), "Applications")
	bundle := makeBundle(home)
	problem := func(bundle string) string {
		return updateTargetProblem(executable(bundle), "darwin", directoryIsWritable)
	}
	if got := problem(bundle); got != "" {
		t.Fatalf("home Applications: %q", got)
	}
	link := filepath.Join(t.TempDir(), "Omniview.app")
	if err := os.Symlink(bundle, link); err != nil {
		t.Fatal(err)
	}
	if got := problem(link); !strings.Contains(got, "Open it from its real location") {
		t.Fatalf("symlinked bundle: %q", got)
	}
	contents := filepath.Join(bundle, "Contents")
	if err := os.Chmod(contents, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(contents, 0o700) })
	if got := problem(bundle); !strings.Contains(got, "cannot replace itself") {
		t.Fatalf("bundle of another account: %q", got)
	}

	image := filepath.Join(t.TempDir(), "Omniview.AppImage")
	if err := os.WriteFile(image, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	mount := t.TempDir()
	t.Setenv("APPIMAGE", image)
	t.Setenv("APPDIR", mount)
	readOnlyMount := func(dir string) bool { return dir != filepath.Join(mount, "usr") }
	if got := updateTargetProblem(appImagePath(filepath.Join(mount, "usr", "Omniview")), "linux", readOnlyMount); got != "" {
		t.Fatalf("AppImage: %q", got)
	}
}

// A channel with no feed yet has nothing to offer. That is an answer, not a failed attempt.
func TestCheckOfAChannelWithNoReleaseIsNotAFailure(t *testing.T) {
	_, provider, _ := newSignedFeedFixture(t, testNightlyNext, "stable", t.TempDir())
	s := &UpdateService{
		updater: newTestUpdater(t, provider, "1.0.0"), provider: provider, configured: true, channel: "stable", root: t.TempDir(),
		updateMode: func() string { return coresettings.UpdateModeCheckOnly },
	}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	got := s.Status()
	if !got.Unpublished || got.Error != "" || got.State != string(wailsupdater.StateUpToDate) || got.LastCheckedAt == "" {
		t.Fatalf("Status = %+v", got)
	}
}

func TestFailedSwitchOffersNoRelease(t *testing.T) {
	root := t.TempDir()
	_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "stable", root)
	s := &UpdateService{
		updater: newTestUpdater(t, provider, "1.0.0"), provider: provider, configured: true, channel: "stable", root: root,
		updateMode: func() string { return coresettings.UpdateModeCheckOnly },
	}
	s.available.release = &wailsupdater.Release{Version: "1.0.1"}
	requests.failDownload.Store(true)
	if err := s.SwitchChannel("nightly", false); err == nil {
		t.Fatal("failed download succeeded")
	}
	if got := s.Status().AvailableVersion; got != "" {
		t.Fatalf("AvailableVersion = %q", got)
	}
	if err := s.Download(); err == nil || err.Error() != "no update is available; check for updates first" {
		t.Fatalf("Download: %v", err)
	}
}

func TestRestartCanceledWhileUnpacking(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	s.restartApp = func(context.Context) error {
		t.Error("restarted after a cancel")
		return nil
	}
	s.emit = func(_ string, data any) {
		if status, ok := data.(UpdateStatus); ok && status.State == string(wailsupdater.StateInstalling) {
			// No record yet: quitting here is not a failed start.
			if _, err := os.Stat(filepath.Join(s.root, restartTargetFile)); !os.IsNotExist(err) {
				t.Errorf("restart target while unpacking: %v", err)
			}
			_ = s.Cancel()
		}
	}
	if err := s.Restart(true); !errors.Is(err, context.Canceled) {
		t.Fatalf("Restart: %v", err)
	}
	if status := s.Status(); status.State != string(wailsupdater.StateReady) || status.Error != "" {
		t.Fatalf("status %+v", status)
	}
	if _, err := os.Stat(filepath.Join(s.root, restartTargetFile)); !os.IsNotExist(err) {
		t.Fatalf("restart target: %v", err)
	}
}

func TestRestartWithoutRoomToInstall(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	s.installation.Path = filepath.Join(t.TempDir(), "Omniview")
	if err := os.WriteFile(s.installation.Path, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	size := uint64(s.available.release.Artifact.Size)
	s.freeSpace = func(string) (uint64, error) { return 3*size + 999, nil }
	s.restartApp = func(context.Context) error { return nil }
	err := s.Restart(true)
	if err == nil || !strings.Contains(err.Error(), "free space in "+s.appDir) {
		t.Fatalf("Restart: %v", err)
	}
	if status := s.Status(); status.State != string(wailsupdater.StateReady) || status.Error != err.Error() {
		t.Fatalf("status %+v", status)
	}
	s.freeSpace = func(string) (uint64, error) { return 3*size + 1000, nil }
	if restartErr := s.Restart(true); restartErr != nil {
		t.Fatal(restartErr)
	}
	_ = os.RemoveAll(s.stagingFolders()[0])
}

func TestStagingFolderThatTheListingMissed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be listed")
	}
	s, _, _ := newCachedTestService(t)
	// The folder can be written into and not listed, so the new staging folder is learned from the payload's path.
	if err := os.Chmod(s.appDir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.appDir, 0o700) })
	folder := ""
	s.restartApp = func(context.Context) error {
		recorded, err := os.ReadFile(filepath.Join(s.root, stagingRecordFile))
		folder = string(recorded)
		_ = os.Chmod(s.appDir, 0o700) // Deleting opens the parent folder.
		if err != nil || !s.ownsStaging(folder) {
			t.Errorf("record %q: %v", folder, err)
		}
		return errors.New("no helper")
	}
	if err := s.Restart(true); err == nil {
		t.Fatal("restart succeeded")
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatalf("folder kept: %v", err)
	}
}

func TestStateFollowsTheServiceNotTheUpdater(t *testing.T) {
	s, requests, _ := newCachedTestService(t)
	s.ready = false
	requests.blockManifest.Store(true)
	done := make(chan error, 1)
	go func() { done <- s.Check() }()
	<-requests.requestBlocked
	if state := s.Status().State; state != string(wailsupdater.StateChecking) {
		t.Fatalf("during a check: %s", state)
	}
	if err := s.Cancel(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check: %v", err)
	}
	// The updater is in its error state; the known release is still on offer and nothing failed.
	if status := s.Status(); status.State != string(wailsupdater.StateAvailable) || status.Error != "" {
		t.Fatalf("after a canceled check: %+v", status)
	}
}

func TestDownloadRefusedByTheServer(t *testing.T) {
	_, provider, requests := newSignedFeedFixture(t, testNightlyNext, "nightly", t.TempDir())
	s := &UpdateService{
		updater: newTestUpdater(t, provider, testNightlyCurrent), provider: provider, configured: true, channel: "nightly", root: t.TempDir(),
		updateMode: func() string { return coresettings.UpdateModeCheckOnly },
	}
	requests.failDownload.Store(true)
	if err := errors.Join(s.Check(), s.Download()); err == nil {
		t.Fatal("download succeeded")
	}
	if got := s.Status().Error; got != "The update could not be downloaded: the server answered 500 Internal Server Error." {
		t.Fatalf("Error = %q", got)
	}
}

func TestSwitchedChannelDownloadIsDeletedOnQuit(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	s.switchTarget = "nightly"
	path := s.cachePath(s.available.release)
	s.restartApp = func(context.Context) error { return errors.New("no helper") }
	if err := errors.Join(s.Restart(true)); err == nil {
		t.Fatal("restart succeeded")
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("download of a failed switch: %v", err)
	}
	s.restartApp = func(context.Context) error { return nil }
	if err := s.Restart(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.removeAbandonedStaging)
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("download kept after the switch: %v", err)
	}
}

func TestRolledBackRestartRemovesTheBackup(t *testing.T) {
	root := t.TempDir()
	installed := filepath.Join(t.TempDir(), "Omniview.app")
	if err := errors.Join(os.MkdirAll(installed+".bak", 0o700), os.WriteFile(filepath.Join(root, restartTargetFile), []byte(testNightlyNext), 0o600)); err != nil {
		t.Fatal(err)
	}
	s := &UpdateService{updater: wailsupdater.New(updateTestHost{}), channel: "nightly", root: root, version: testNightlyCurrent}
	s.installation.Path = installed
	s.recoverFromFailedRestart()
	if _, err := os.Stat(installed + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("backup kept: %v", err)
	}
}
