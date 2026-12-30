package devdisk

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testFileSize = 1 << 20

// writeRandom writes incompressible data and forces it to disk, so that its
// blocks are allocated.
func writeRandom(t *testing.T, path string, size int) {
	t.Helper()
	data := make([]byte, size)
	_, _ = rand.Read(data)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		t.Fatal(err)
	}
}

func measured(t *testing.T, path string) Usage {
	t.Helper()
	usage, err := Measure(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return usage
}

func TestMeasureDoesNotCountSharedOrForeignBytes(t *testing.T) {
	outside := t.TempDir()
	writeRandom(t, filepath.Join(outside, "big"), testFileSize)

	tree := t.TempDir()
	writeRandom(t, filepath.Join(tree, "a", "file"), testFileSize)
	if err := os.Link(filepath.Join(tree, "a", "file"), filepath.Join(tree, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(tree, "link")); err != nil {
		t.Fatal(err)
	}
	usage := measured(t, tree)
	// The file once, plus at most a block for the symlink.
	if usage.Files != 2 || usage.Bytes < testFileSize || usage.Bytes > testFileSize+64<<10 {
		t.Fatalf("usage = %+v, want one copy of the file and the link itself", usage)
	}
	if missing := measured(t, filepath.Join(tree, "missing")); missing != (Usage{}) {
		t.Fatalf("missing path = %+v", missing)
	}
}

func TestMeasureCountsNoBytesForClones(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("APFS clones")
	}
	dir := t.TempDir()
	original, clone := filepath.Join(dir, "original"), filepath.Join(dir, "clone")
	writeRandom(t, filepath.Join(original, "file"), testFileSize)
	if err := os.Mkdir(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cp", "-c", filepath.Join(original, "file"), filepath.Join(clone, "file")).CombinedOutput(); err != nil {
		t.Skipf("the volume cannot clone: %s", out)
	}
	for _, path := range []string{clone, filepath.Join(clone, "file")} {
		if usage := measured(t, path); usage.Files != 1 || usage.Bytes > 64<<10 {
			t.Fatalf("%s = %+v, want a clone to hold nothing", path, usage)
		}
	}
}

func TestSizeCacheRemeasuresWhenModulesChange(t *testing.T) {
	tree, state := t.TempDir(), t.TempDir()
	modules := filepath.Join(tree, "pkg", "node_modules")
	marker := filepath.Join(modules, ".modules.yaml")
	writeRandom(t, marker, 100)
	writeRandom(t, filepath.Join(modules, "dep"), testFileSize)

	size := func(cache *SizeCache) int64 {
		usage, err := cache.Measure(context.Background(), tree)
		if err != nil {
			t.Fatal(err)
		}
		return usage.Bytes
	}
	cache := OpenSizeCache(state)
	first := size(cache)
	writeRandom(t, filepath.Join(modules, "added"), testFileSize)
	if err := cache.Save(); err != nil {
		t.Fatal(err)
	}
	cache = OpenSizeCache(state)
	if got := size(cache); got != first {
		t.Fatalf("unchanged marker: %d, want the saved %d", got, first)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(marker, later, later); err != nil {
		t.Fatal(err)
	}
	if got := size(cache); got < first+testFileSize {
		t.Fatalf("changed marker: %d, want more than %d", got, first+testFileSize)
	}
}

type testCache struct {
	t    *testing.T
	root string
	now  time.Time
}

func (c testCache) entry(shard, suffix string, age time.Duration) string {
	path := filepath.Join(c.root, shard, shard+strings.Repeat("0", 62)+suffix)
	writeRandom(c.t, path, 64<<10)
	c.age(path, age)
	return path
}

func (c testCache) age(path string, age time.Duration) {
	at := c.now.Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		c.t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestTrimKeepsRecentAndForeignFiles(t *testing.T) {
	cache := testCache{t, t.TempDir(), time.Now()}
	expired := cache.entry("00", "-a", 48*time.Hour)
	older := cache.entry("01", "-d", 5*time.Hour)
	recent := cache.entry("02", "-d", time.Hour)
	// An executable entry is a directory.
	executable := filepath.Join(cache.root, "03", "03"+strings.Repeat("0", 62)+"-d")
	writeRandom(t, filepath.Join(executable, "main"), 64<<10)
	cache.age(executable, 30*time.Hour)

	foreign := []string{
		filepath.Join(cache.root, "README"), filepath.Join(cache.root, "trim.txt"),
		filepath.Join(cache.root, "fuzz", strings.Repeat("0", 64)+"-a"),
		filepath.Join(cache.root, "00", "notes"), filepath.Join(cache.root, "00", "short-a"),
	}
	for _, path := range foreign {
		writeRandom(t, path, 100)
		cache.age(path, 100*time.Hour)
	}

	ctx := context.Background()
	// A cap of zero asks for everything, so only the floor protects.
	total, reclaim, err := (*SizeCache)(nil).planTrim(ctx, cache.root, cache.now, 24*time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	freed, err := trimCache(ctx, cache.root, cache.now, 24*time.Hour, 0)
	if err != nil {
		t.Fatal(err)
	}
	if freed != reclaim || total.Files != 4 || reclaim >= total.Bytes {
		t.Fatalf("total %+v, planned %d, freed %d", total, reclaim, freed)
	}
	if exists(expired) || exists(older) || exists(executable) || !exists(recent) {
		t.Fatal("want every entry but the recent one removed")
	}
	for _, path := range foreign {
		if !exists(path) {
			t.Fatalf("removed %s", path)
		}
	}
}

func TestTrimRemovesOldestFirstToFit(t *testing.T) {
	cache := testCache{t, t.TempDir(), time.Now()}
	oldest := cache.entry("00", "-a", 10*time.Hour)
	middle := cache.entry("01", "-a", 8*time.Hour)
	newest := cache.entry("02", "-a", 6*time.Hour)
	info, err := os.Lstat(newest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = trimCache(context.Background(), cache.root, cache.now, 24*time.Hour, 2*allocatedBytes(info)); err != nil {
		t.Fatal(err)
	}
	if exists(oldest) || !exists(middle) || !exists(newest) {
		t.Fatal("want only the oldest entry removed")
	}
}

func TestTrimRefusesWhatIsNotACache(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	good := testCache{t, t.TempDir(), now}
	kept := good.entry("00", "-a", 48*time.Hour)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(good.root, link); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()
	writeRandom(t, filepath.Join(plain, "src", strings.Repeat("0", 64)+"-a"), 100)

	nested := testCache{t, t.TempDir(), now}
	spared := nested.entry("00", "-a", 48*time.Hour)
	writeRandom(t, filepath.Join(nested.root, "01", strings.Repeat("1", 64)+"-a", "data"), 100)

	for _, root := range []string{link, plain, nested.root} {
		if _, err := trimCache(ctx, root, now, 24*time.Hour, 0); !errors.Is(err, errNotCache) {
			t.Fatalf("%s: err = %v, want a refusal", root, err)
		}
	}
	if !exists(kept) || !exists(spared) {
		t.Fatal("a refused directory lost files")
	}
}

func TestRemoveTreeDoesNotFollowSymlinks(t *testing.T) {
	outside, dir := t.TempDir(), t.TempDir()
	writeRandom(t, filepath.Join(outside, "keep"), 100)
	tree := filepath.Join(dir, "tree")
	writeRandom(t, filepath.Join(tree, "locked", "file"), 100)
	if err := os.Symlink(outside, filepath.Join(tree, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(tree, "locked"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := removeTree(context.Background(), tree); err != nil {
		t.Fatal(err)
	}
	if exists(tree) || !exists(filepath.Join(outside, "keep")) {
		t.Fatal("want the tree gone and the link target kept")
	}
}

// The build cache area owns the caches inside worktrees and profiles, so their
// bytes must appear there once and be subtracted from no other item.
func TestBuildCachesAreCountedOnlyByTheirArea(t *testing.T) {
	env := testEnv(t)
	env.Sizes = OpenSizeCache(env.StateDir)
	profile := filepath.Join(env.Home, "profile")
	writeRandom(t, filepath.Join(profile, "state", "db"), testFileSize)
	cache := testCache{t, filepath.Join(profile, "runtime", "go-build"), env.Now}
	cache.entry("00", "-a", time.Hour)

	outer, err := env.Sizes.Measure(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	inner, _, err := env.Sizes.planTrim(t.Context(), cache.root, env.Now, 24*time.Hour, testFileSize)
	if err != nil {
		t.Fatal(err)
	}
	report := mustScan(t, env, nil,
		&fakeProvider{id: buildCachesArea, items: []Item{{ID: "b", Area: buildCachesArea, Path: cache.root, Bytes: inner.Bytes}}},
		&fakeProvider{id: profilesAreaID, items: []Item{{ID: "p", Area: profilesAreaID, Path: profile, Bytes: outer.Bytes}}},
	)
	if outer.Files != 1 || report.Areas[1].Bytes != outer.Bytes || report.Bytes != outer.Bytes+inner.Bytes {
		t.Fatalf("profile %+v, cache %+v, report %+v", outer, inner, report)
	}
}

func TestSavedHistogramNeverRemovesAnEntryUsedSince(t *testing.T) {
	cache := testCache{t, t.TempDir(), time.Now()}
	used := cache.entry("00", "-a", 48*time.Hour)
	old := cache.entry("00", "-d", 48*time.Hour)
	sizes := OpenSizeCache(t.TempDir())
	plan := func() (Usage, int64) {
		total, reclaim, err := sizes.planTrim(t.Context(), cache.root, cache.now, 24*time.Hour, 1<<40)
		if err != nil {
			t.Fatal(err)
		}
		return total, reclaim
	}
	total, first := plan()
	// A cache hit changes the time of the entry, not of its shard.
	cache.age(used, 0)
	if _, again := plan(); again != first {
		t.Fatalf("unchanged shards: planned %d, then %d", first, again)
	}
	freed, err := trimCache(t.Context(), cache.root, cache.now, 24*time.Hour, 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	if !exists(used) || exists(old) || freed >= first {
		t.Fatalf("freed %d of a plan of %d", freed, first)
	}
	if after, _ := plan(); after.Files != total.Files-1 {
		t.Fatalf("changed shard: %+v", after)
	}
}
