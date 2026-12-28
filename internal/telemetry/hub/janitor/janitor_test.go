package janitor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/janitor"
)

func testNow() time.Time { return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC) }

// put writes a file of size bytes under root with the given age.
func put(t *testing.T, root, rel string, size int, age time.Duration) {
	t.Helper()
	p := filepath.Join(root, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, make([]byte, size), 0o600))
	mt := testNow().Add(-age)
	require.NoError(t, os.Chtimes(p, mt, mt))
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	require.NoError(t, err)
	sort.Strings(out)
	return out
}

func freeSpace(n uint64) janitor.FreeSpaceFunc {
	return func(string) (uint64, error) { return n, nil }
}

func newJanitor(t *testing.T, root string, free janitor.FreeSpaceFunc, global int64, dirs ...janitor.Dir) *janitor.Janitor {
	t.Helper()
	j, err := janitor.New(janitor.Config{
		Root:              root,
		Dirs:              dirs,
		GlobalMaxBytes:    global,
		LowFreeBytes:      uint64(2 * janitor.GiB),
		CriticalFreeBytes: uint64(500 * janitor.MiB),
		FreeSpace:         free,
		Now:               testNow,
	})
	require.NoError(t, err)
	return j
}

const plenty = uint64(100 * janitor.GiB)

func TestPerDirCaps(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// bytes: 4 x 40 B, cap 100 B -> the two oldest go.
	for i, n := range []string{"a", "b", "c", "d"} {
		put(t, root, "bytes/"+n, 40, time.Duration(4-i)*time.Minute)
	}
	// count: 5 files, cap 3.
	for i, n := range []string{"a", "b", "c", "d", "e"} {
		put(t, root, "count/"+n, 1, time.Duration(5-i)*time.Minute)
	}
	// age: cap 1 day.
	put(t, root, "age/old", 1, 48*time.Hour)
	put(t, root, "age/new", 1, time.Hour)

	j := newJanitor(t, root, freeSpace(plenty), 0,
		janitor.Dir{Name: "bytes", Path: "bytes", MaxBytes: 100},
		janitor.Dir{Name: "count", Path: "count", MaxFiles: 3},
		janitor.Dir{Name: "age", Path: "age", MaxAge: 24 * time.Hour},
	)
	rep, err := j.Sweep(context.Background())
	require.NoError(t, err)

	assert.Equal(t, []string{"c", "d"}, names(t, filepath.Join(root, "bytes")))
	assert.Equal(t, []string{"c", "d", "e"}, names(t, filepath.Join(root, "count")))
	assert.Equal(t, []string{"new"}, names(t, filepath.Join(root, "age")))

	assert.Equal(t, 5, rep.FilesRemoved)
	assert.Equal(t, int64(83), rep.BytesFreed)
	assert.Equal(t, map[string]int{janitor.ReasonMaxBytes: 2, janitor.ReasonMaxFiles: 2, janitor.ReasonMaxAge: 1}, rep.Reasons)
	assert.Equal(t, janitor.DirReport{BytesFreed: 80, FilesRemoved: 2, BytesLeft: 80, FilesLeft: 2}, rep.ByDir["bytes"])
	assert.Equal(t, janitor.LevelNormal, rep.Mode.Level)
}

func TestGroupsSidecarsAndSkipsInProgress(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, root, "spool/001.seg", 10, 3*time.Minute)
	put(t, root, "spool/001.retry", 10, time.Second) // rewritten later; age follows the segment
	put(t, root, "spool/002.seg", 10, 2*time.Minute)
	put(t, root, "spool/003.seg", 10, time.Minute)
	put(t, root, "spool/.tmp-004.seg", 10, time.Hour)
	put(t, root, "spool/store.lock", 10, time.Hour)

	j := newJanitor(t, root, freeSpace(plenty), 0,
		janitor.Dir{Name: "spool", Path: "spool", MaxFiles: 2})
	rep, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{".tmp-004.seg", "002.seg", "003.seg", "store.lock"}, names(t, filepath.Join(root, "spool")))
	assert.Equal(t, 1, rep.FilesRemoved)
	assert.Equal(t, int64(20), rep.BytesFreed)
}

func TestProtectedFilesStay(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	logs := filepath.Join(t.TempDir(), "logs") // absolute, outside the telemetry root
	put(t, logs, "omniview.log", 50, 30*24*time.Hour)
	put(t, logs, "omniview-2026-12-01T00-00-00.000.log", 50, 20*24*time.Hour)
	put(t, logs, "plugin.k8s.log", 50, time.Hour)

	j := newJanitor(t, root, freeSpace(plenty), 0,
		janitor.Dir{Name: "logs", Path: logs, MaxAge: 14 * 24 * time.Hour, MaxBytes: 60,
			Protect: []string{"omniview.log", "plugin.*.log"}})
	_, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"omniview.log", "plugin.k8s.log"}, names(t, logs))
}

func TestGlobalCeilingOrder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, root, "logs/a", 50, time.Hour)
	put(t, root, "store/a", 20, 9*time.Hour)
	put(t, root, "store/b", 20, 8*time.Hour)
	put(t, root, "flight/a", 15, 2*time.Hour)
	put(t, root, "flight/b", 15, time.Hour)
	put(t, root, "bundles/a", 10, time.Minute)
	// total 130, ceiling 95: bundles/a (120), flight/a (105), flight/b (90).

	j := newJanitor(t, root, freeSpace(plenty), 95,
		janitor.Dir{Name: "logs", Path: "logs"},
		janitor.Dir{Name: "store", Path: "store", CeilingPriority: 3},
		janitor.Dir{Name: "spool", Path: "spool"}, // missing: ignored
		janitor.Dir{Name: "bundles", Path: "bundles", CeilingPriority: 1},
		janitor.Dir{Name: "flight", Path: "flight", CeilingPriority: 2},
	)
	rep, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"logs/a", "store/a", "store/b"}, names(t, root))
	assert.Equal(t, map[string]int{janitor.ReasonGlobalCeiling: 3}, rep.Reasons)
	assert.Equal(t, int64(40), rep.BytesFreed)
	assert.Equal(t, 2, rep.ByDir["flight"].FilesRemoved)
}

func TestLowDiskCritical(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i, n := range []string{"a", "b", "c"} {
		put(t, root, "crashes/"+n, 30, time.Duration(3-i)*time.Minute)
	}
	j := newJanitor(t, root, freeSpace(uint64(400*janitor.MiB)), 0,
		janitor.Dir{Name: "crashes", Path: "crashes", MaxBytes: 100})

	var got []janitor.Mode
	cancel := j.OnModeChange(func(m janitor.Mode) { got = append(got, m) })
	defer cancel()

	rep, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, janitor.LevelCritical, rep.Mode.Level)
	assert.True(t, rep.Mode.StopStoreWrites)
	assert.True(t, rep.Mode.StopFlight)
	assert.Equal(t, rep.Mode, j.Mode())
	require.Len(t, got, 1)
	assert.Equal(t, janitor.LevelCritical, got[0].Level)
	// 90 B is under the 100 B cap but over the halved 50 B: removals are low_disk.
	assert.Equal(t, map[string]int{janitor.ReasonLowDisk: 2}, rep.Reasons)
	assert.Equal(t, []string{"c"}, names(t, filepath.Join(root, "crashes")))

	// Same mode again: no new notification.
	_, err = j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

func TestLowDiskHalvesCaps(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i, n := range []string{"a", "b", "c"} {
		put(t, root, "flight/"+n, 1, time.Duration(3-i)*time.Minute)
	}
	j := newJanitor(t, root, freeSpace(uint64(1536*janitor.MiB)), 0,
		janitor.Dir{Name: "flight", Path: "flight", MaxFiles: 4})
	rep, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, janitor.LevelLow, rep.Mode.Level)
	assert.False(t, rep.Mode.StopStoreWrites)
	assert.False(t, rep.Mode.StopFlight)
	assert.Equal(t, []string{"b", "c"}, names(t, filepath.Join(root, "flight")))
	assert.Equal(t, map[string]int{janitor.ReasonLowDisk: 1}, rep.Reasons)
}

func TestUnknownFreeSpaceIsNormal(t *testing.T) {
	t.Parallel()
	j := newJanitor(t, t.TempDir(), func(string) (uint64, error) { return 0, janitor.ErrFreeSpaceUnknown }, 0)
	rep, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, janitor.Mode{}, rep.Mode)
}

func TestSymlinksAreNotFollowed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	put(t, outside, "victim", 10, 48*time.Hour)
	put(t, outside, "dir/victim", 10, 48*time.Hour)
	put(t, root, "spool/old", 10, 48*time.Hour)
	if err := os.Symlink(filepath.Join(outside, "victim"), filepath.Join(root, "spool", "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.NoError(t, os.Symlink(filepath.Join(outside, "dir"), filepath.Join(root, "spool", "linkdir")))
	// A managed directory that is itself a link out of the root is refused.
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "flight")))

	j := newJanitor(t, root, freeSpace(plenty), 0,
		janitor.Dir{Name: "spool", Path: "spool", MaxAge: time.Hour},
		janitor.Dir{Name: "flight", Path: "flight", MaxAge: time.Hour},
	)
	rep, err := j.Sweep(context.Background())
	require.Error(t, err) // flight refused
	assert.Equal(t, 1, rep.FilesRemoved)
	assert.Equal(t, []string{"dir/victim", "victim"}, names(t, outside))
	_, statErr := os.Lstat(filepath.Join(root, "spool", "link"))
	assert.NoError(t, statErr)
}

func TestNewRejectsEscapingPath(t *testing.T) {
	t.Parallel()
	_, err := janitor.New(janitor.Config{Root: t.TempDir(), Dirs: []janitor.Dir{{Name: "x", Path: "../x"}}})
	require.Error(t, err)
}

// Nothing writes ui.log any more, so an old one goes by age as every rotated log
// does. The logs that are open stay whatever their age.
func TestDefaultConfigDeletesAnOldUILog(t *testing.T) {
	t.Parallel()
	root, logs := t.TempDir(), t.TempDir()
	for _, name := range []string{"ui.log", "omniview.log", "plugin.k8s.log"} {
		put(t, logs, name, 1, 15*24*time.Hour)
	}
	config := janitor.DefaultConfig(root, logs)
	config.FreeSpace, config.Now = freeSpace(plenty), testNow
	j, err := janitor.New(config)
	require.NoError(t, err)
	_, err = j.Sweep(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"omniview.log", "plugin.k8s.log"}, names(t, logs))
}

func TestDefaultConfigIsValid(t *testing.T) {
	t.Parallel()
	_, err := janitor.New(janitor.DefaultConfig(t.TempDir(), t.TempDir()))
	require.NoError(t, err)
}

func TestRunStopsOnCancel(t *testing.T) {
	t.Parallel()
	j := newJanitor(t, t.TempDir(), freeSpace(plenty), 0)
	ctx, cancel := context.WithCancel(context.Background())
	sweeps := 0
	err := j.Run(ctx, time.Millisecond, func(janitor.Report, error) {
		sweeps++
		if sweeps == 3 {
			cancel()
		}
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.GreaterOrEqual(t, sweeps, 3)
}

func TestCleanupLegacyLogs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	keep := []string{
		"ui.log", "omniview.log", "omniview-2026-12-01T00-00-00.000.log",
		"plugin.k8s.log", "plugin.k8s-2026-12-01T00-00-00.000.log.gz", "myapp.log", "app.log.bak",
		"ui-2026-12-04T00-00-00.000.log.gz", "ui-2026-12-05T00-00-00.000.log.gz", "ui-2026-12-06T00-00-00.000.log",
		"sub/app.log",
	}
	remove := []string{
		"app.log", "app-2026-11-01T00-00-00.000.log", "app-2026-11-02T00-00-00.000.log.gz",
		"ui-2026-12-01T00-00-00.000.log.gz", "ui-2026-12-02T00-00-00.000.log.gz",
	}
	for _, n := range append(append([]string{}, keep...), remove...) {
		put(t, dir, n, 1, time.Hour)
	}
	put(t, dir, "ui-2026-12-03T00-00-00.000.log.gz", 30, time.Hour) // oversized
	remove = append(remove, "ui-2026-12-03T00-00-00.000.log.gz")
	opts := janitor.DefaultLegacyOptions()
	opts.UIMaxBackupBytes = 20

	rep, err := janitor.CleanupLegacyLogs(dir, opts)
	require.NoError(t, err)
	sort.Strings(remove)
	assert.Equal(t, remove, rep.Removed)
	sort.Strings(keep)
	assert.Equal(t, keep, names(t, dir))

	rep, err = janitor.CleanupLegacyLogs(filepath.Join(dir, "missing"), opts)
	require.NoError(t, err)
	assert.Empty(t, rep.Removed)
}

func TestFreeSpaceLookup(t *testing.T) {
	t.Parallel()
	free, err := janitor.FreeSpace(t.TempDir())
	if errors.Is(err, janitor.ErrFreeSpaceUnknown) {
		t.Skip("no lookup on this platform")
	}
	require.NoError(t, err)
	assert.Positive(t, free)
}

func TestCeilingNeverRemovesOpenStoreSegments(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var storeDir janitor.Dir
	for _, d := range janitor.DefaultConfig(root, "").Dirs {
		if d.Name == "store" {
			storeDir = d
		}
	}
	require.Equal(t, "store", storeDir.Name)
	put(t, root, "logs/omniview.log", 100, time.Minute)
	put(t, root, "store/traces/2026-12-16.001.jsonl.gz", 20, 30*time.Hour)
	put(t, root, "store/traces/2026-12-17.001.jsonl", 20, time.Minute)
	// The protected log alone is over the ceiling: every closed store segment goes, the open one stays.

	j := newJanitor(t, root, freeSpace(plenty), 50,
		janitor.Dir{Name: "logs", Path: "logs", Protect: []string{"omniview.log"}},
		storeDir,
	)
	_, err := j.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"logs/omniview.log", "store/traces/2026-12-17.001.jsonl"}, names(t, root))
}

func TestCleanupLegacyLogsLeavesSymlinksAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "precious.txt")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o600))
	if err := os.Symlink(outside, filepath.Join(dir, "app.log")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "ui-2026-01-01T00-00-00.000.log")))
	put(t, dir, "app.log.1", 1, time.Hour) // not a lumberjack name

	rep, err := janitor.CleanupLegacyLogs(dir, janitor.DefaultLegacyOptions())
	require.NoError(t, err)
	assert.Empty(t, rep.Removed)
	assert.FileExists(t, outside)
	assert.Equal(t, []string{"app.log", "app.log.1", "ui-2026-01-01T00-00-00.000.log"}, names(t, dir))
}
