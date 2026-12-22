package devdisk

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	buildCachesArea    = "build-caches"
	parallelCacheScans = 4
)

type buildCaches struct{}

func newBuildCaches() Provider { return buildCaches{} }

func (buildCaches) Area() Area {
	return Area{
		ID: buildCachesArea, Title: "Go build caches", Symbol: "hammer.fill",
		Description: "Compiler and linter results. Go and golangci-lint rebuild what is missing.",
	}
}

type cacheDir struct{ path, title, detail string }

// discover lists the build caches that exist. When the worktrees cannot be
// listed it returns the other caches together with the error.
func (buildCaches) discover(ctx context.Context, env *Env) ([]cacheDir, error) {
	var found []cacheDir
	seen := map[string]bool{}
	add := func(path, title, detail string) {
		path = filepath.Clean(path)
		if info, err := os.Lstat(path); err != nil || !info.IsDir() || seen[path] { //nolint:gosec // Reads only.
			return
		}
		seen[path] = true
		found = append(found, cacheDir{path, title, detail})
	}

	goCache := os.Getenv("GOCACHE")
	if !filepath.IsAbs(goCache) {
		goCache = filepath.Join(env.Home, "Library", "Caches", "go-build")
	}
	add(goCache, "Go build cache", "Shared by every Go build of this user")
	add(filepath.Join(env.Home, "Library", "Caches", "golangci-lint"), "golangci-lint cache", "Shared by every lint run")

	profiles := filepath.Join(env.Home, ".omniview-dev", "profiles")
	entries, err := os.ReadDir(profiles)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return found, fmt.Errorf("list the profiles: %w", err)
	}
	for _, entry := range entries {
		add(filepath.Join(profiles, entry.Name(), "runtime", "go-build"), "Profile build cache", entry.Name())
	}

	worktrees, err := listWorktrees(ctx, env)
	for _, tree := range worktrees {
		add(filepath.Join(tree.Path, ".local", "cache", "go-build"), "Worktree build cache", tree.Path)
	}
	if err != nil {
		return found, fmt.Errorf("list the worktrees: %w", err)
	}
	return found, nil
}

func trimLimits(policy Policy) (time.Duration, int64) {
	return time.Duration(policy.CacheMaxAgeHours) * time.Hour, policy.CacheMaxBytes
}

func (p buildCaches) Scan(ctx context.Context, env *Env) ([]Item, error) {
	caches, discoverErr := p.discover(ctx, env)
	var (
		items   []Item
		mu      sync.Mutex
		workers sync.WaitGroup
		done    int
		bytes   int64
	)
	slots := make(chan struct{}, parallelCacheScans)
	for _, cache := range caches {
		slots <- struct{}{}
		workers.Go(func() {
			defer func() { <-slots }()
			item, ok := scanCache(ctx, env, cache)
			mu.Lock()
			defer mu.Unlock()
			done++
			if ok {
				items = append(items, item)
				bytes += item.Bytes
			}
			if env.Progress != nil {
				env.Progress(Event{Phase: phaseScan, Area: buildCachesArea, Done: done, Total: len(caches), Bytes: bytes, Message: cache.path})
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return items, discoverErr
}

// scanCache reports false for a directory that holds no cache.
func scanCache(ctx context.Context, env *Env, cache cacheDir) (Item, bool) {
	item := Item{
		ID: buildCachesArea + ":" + cache.path, Area: buildCachesArea,
		Title: cache.title, Detail: cache.detail, Path: cache.path,
		Tier: TierKeep, Action: ActionNone,
		Bytes: 0, Reclaimable: 0, Files: 0, LastUsed: time.Time{}, Reasons: nil, Hint: "",
	}
	maxAge, maxBytes := trimLimits(env.Policy)
	total, reclaim, err := env.Sizes.planTrim(ctx, cache.path, env.Now, maxAge, maxBytes)
	if errors.Is(err, errNotCache) {
		return item, false
	}
	if err != nil {
		item.Reasons = []Reason{{Code: "unreadable", Message: err.Error(), OK: false}}
		return item, true
	}
	item.Bytes, item.Files, item.LastUsed = total.Bytes, total.Files, total.Newest
	if reclaim == 0 {
		item.Reasons = []Reason{{Code: "nothing-to-trim", Message: "Every entry is recent and the cache is within its size limit.", OK: true}}
		return item, true
	}
	item.Tier, item.Action, item.Reclaimable = TierSafe, ActionTrim, reclaim
	item.Reasons = []Reason{
		{Code: "rebuildable", Message: "The next build recreates anything that is removed.", OK: true},
		{Code: "recent-kept", Message: "Entries used in the last 2 hours stay.", OK: true},
	}
	return item, true
}

func (p buildCaches) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	caches, discoverErr := p.discover(ctx, env)
	for _, cache := range caches {
		if cache.path == item.Path {
			maxAge, maxBytes := trimLimits(env.Policy)
			return trimCache(ctx, cache.path, env.Now, maxAge, maxBytes)
		}
	}
	if discoverErr != nil {
		return 0, discoverErr
	}
	return 0, fmt.Errorf("%s is not a build cache: %w", item.Path, ErrChanged)
}
