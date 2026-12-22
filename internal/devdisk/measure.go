package devdisk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	sizeCacheFile = "sizes.json"
	// sizeReuse is how long a scan trusts a size that only a fingerprint guards.
	sizeReuse = 24 * time.Hour
	// maxWalkers bounds the directory listings that run at once in the whole
	// process. More of them mostly contend inside the kernel.
	maxWalkers = 8
)

// walkers holds one slot for each running directory listing, for all areas.
//
//nolint:gochecknoglobals // The limit is for the whole process.
var walkers = make(chan struct{}, maxWalkers)

// Usage is what a tree holds on disk.
type Usage struct {
	// Bytes is what deleting the tree returns: blocks shared with clones do not count.
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
	// Newest is the latest modification time of anything in the tree.
	Newest time.Time `json:"newest"`
}

func (u *Usage) add(other Usage) {
	u.Bytes += other.Bytes
	u.Files += other.Files
	u.touch(other.Newest)
}

func (u *Usage) touch(modified time.Time) {
	if modified.After(u.Newest) {
		u.Newest = modified
	}
}

// Measure reports the private bytes at path. It does not follow symlinks or cross
// into another volume, and it skips directories it may not read. A missing path
// holds nothing.
func Measure(ctx context.Context, path string) (Usage, error) {
	usage, err := measureTree(ctx, path, nil)
	if err != nil {
		return Usage{}, fmt.Errorf("measure %s: %w", path, err)
	}
	return usage, nil
}

type sizeEntry struct {
	Fingerprint string    `json:"fingerprint"`
	Measured    time.Time `json:"measured"`
	Usage       Usage     `json:"usage"`
}

type sizeData struct {
	Trees  map[string]sizeEntry  `json:"trees"`
	Caches map[string]savedCache `json:"caches"`
}

// SizeCache remembers what earlier scans measured. Its sizes are advice: a
// removal measures again.
type SizeCache struct {
	path string
	mu   sync.Mutex
	data sizeData
}

// OpenSizeCache loads the size cache of stateDir. A missing or damaged file is an
// empty cache.
func OpenSizeCache(stateDir string) *SizeCache {
	cache := &SizeCache{path: filepath.Join(stateDir, sizeCacheFile), mu: sync.Mutex{}, data: emptySizeData()}
	data, err := os.ReadFile(cache.path)
	if err != nil || json.Unmarshal(data, &cache.data) != nil {
		cache.data = emptySizeData()
	}
	// A file may lack a part.
	if cache.data.Trees == nil {
		cache.data.Trees = map[string]sizeEntry{}
	}
	if cache.data.Caches == nil {
		cache.data.Caches = map[string]savedCache{}
	}
	return cache
}

func emptySizeData() sizeData {
	return sizeData{Trees: map[string]sizeEntry{}, Caches: map[string]savedCache{}}
}

// Measure is like the package function, but leaves out the Go build caches below
// path, which the build caches area owns, and takes each top-most pnpm
// node_modules from the cache. A nil cache remembers nothing.
func (c *SizeCache) Measure(ctx context.Context, path string) (Usage, error) {
	path = filepath.Clean(path)
	if marker, ok := modulesMarker(path); ok {
		return c.modules(ctx, path, marker)
	}
	type tree struct {
		path   string
		marker fs.FileInfo
	}
	var (
		mu     sync.Mutex
		nested []tree
	)
	usage, err := measureTree(ctx, path, func(dir string) bool {
		if isWorkspaceBuildCache(dir) {
			return true
		}
		marker, ok := modulesMarker(dir)
		if ok {
			mu.Lock()
			nested = append(nested, tree{dir, marker})
			mu.Unlock()
		}
		return ok
	})
	if err != nil {
		return Usage{}, fmt.Errorf("measure %s: %w", path, err)
	}
	for _, found := range nested {
		modules, modulesErr := c.modules(ctx, found.path, found.marker)
		if modulesErr != nil {
			return Usage{}, modulesErr
		}
		usage.add(modules)
	}
	return usage, nil
}

// isWorkspaceBuildCache reports whether dir is the Go build cache of a worktree
// or of a profile.
func isWorkspaceBuildCache(dir string) bool {
	if filepath.Base(dir) != "go-build" {
		return false
	}
	parent := filepath.Dir(dir)
	switch filepath.Base(parent) {
	case "runtime":
		return true
	case "cache":
		return filepath.Base(filepath.Dir(parent)) == ".local"
	default:
		return false
	}
}

// modulesMarker returns the .modules.yaml of a pnpm node_modules directory.
func modulesMarker(dir string) (fs.FileInfo, bool) {
	if filepath.Base(dir) != "node_modules" {
		return nil, false
	}
	info, err := os.Lstat(filepath.Join(dir, ".modules.yaml"))
	return info, err == nil && info.Mode().IsRegular()
}

// modules reuses the size of a node_modules tree until pnpm rewrites its marker.
func (c *SizeCache) modules(ctx context.Context, dir string, marker fs.FileInfo) (Usage, error) {
	fingerprint := fmt.Sprintf("%d:%d", marker.ModTime().UnixNano(), marker.Size())
	return c.remember(dir, fingerprint, time.Time{}, func() (Usage, error) { return Measure(ctx, dir) })
}

// MeasureUnchanged is Measure, but returns the saved size of path for up to
// sizeReuse while fingerprint stays the same.
func (c *SizeCache) MeasureUnchanged(ctx context.Context, path, fingerprint string, now time.Time) (Usage, error) {
	return c.remember(path, fingerprint, now, func() (Usage, error) { return c.Measure(ctx, path) })
}

// remember returns the saved usage of path or measures and saves it. A zero now
// means that the saved usage does not expire.
func (c *SizeCache) remember(path, fingerprint string, now time.Time, measure func() (Usage, error)) (Usage, error) {
	if c == nil {
		return measure()
	}
	c.mu.Lock()
	entry, ok := c.data.Trees[path]
	c.mu.Unlock()
	if ok && entry.Fingerprint == fingerprint && (now.IsZero() || now.Sub(entry.Measured) < sizeReuse) {
		return entry.Usage, nil
	}
	usage, err := measure()
	if err != nil {
		return Usage{}, err
	}
	c.mu.Lock()
	c.data.Trees[path] = sizeEntry{Fingerprint: fingerprint, Measured: now, Usage: usage}
	c.mu.Unlock()
	return usage, nil
}

// Save writes the cache without the paths that no longer exist.
func (c *SizeCache) Save() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	gone := func(path string) bool {
		_, err := os.Lstat(path)
		return errors.Is(err, fs.ErrNotExist)
	}
	maps.DeleteFunc(c.data.Trees, func(path string, _ sizeEntry) bool { return gone(path) })
	maps.DeleteFunc(c.data.Caches, func(path string, _ savedCache) bool { return gone(path) })
	if err := writeJSON(c.path, c.data); err != nil {
		return fmt.Errorf("save the size cache: %w", err)
	}
	return nil
}

// removeTree deletes path and everything in it. It removes symlinks without
// following them, stops at another volume and makes read-only directories
// writable first. A missing path is not an error.
func removeTree(ctx context.Context, path string) error {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || filepath.Dir(path) == path {
		return fmt.Errorf("remove %q: not an absolute path below the root", path)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	defer parent.Close()
	if err = removeEntry(ctx, parent, filepath.Base(path), info, deviceOf(info)); err != nil {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

func removeEntry(ctx context.Context, parent *os.Root, name string, info fs.FileInfo, device uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !info.IsDir() {
		return parent.Remove(name)
	}
	if deviceOf(info) != device {
		return fmt.Errorf("%s is on another volume", name)
	}
	if mode := info.Mode().Perm(); mode&privateDirectory != privateDirectory {
		if err := parent.Chmod(name, mode|privateDirectory); err != nil {
			return err
		}
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	// A symlink put in the place of the directory must not redirect the removal.
	opened, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return fmt.Errorf("%s: %w", name, ErrChanged)
	}
	children, err := readNames(dir)
	if err != nil {
		return err
	}
	for _, child := range children {
		childInfo, statErr := dir.Lstat(child)
		if errors.Is(statErr, fs.ErrNotExist) {
			continue
		}
		if statErr != nil {
			return statErr
		}
		if err = removeEntry(ctx, dir, child, childInfo, device); err != nil {
			return err
		}
	}
	return parent.Remove(name)
}

func readNames(dir *os.Root) ([]string, error) {
	file, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Readdirnames(-1)
}
