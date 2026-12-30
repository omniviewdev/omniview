package devdisk

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A Go build cache, and the golangci-lint cache, is root/xx/<64 hex>-a|-d with xx
// from 00 to ff. A -d entry may also be a directory that holds one executable.

// errNotCache reports a directory that does not have the layout of a build cache.
var errNotCache = errors.New("not a build cache")

// trimStep is the precision of a cutoff. Sizes are summed per step, so a plan
// over millions of entries needs no list of them.
const (
	trimStep = int64(time.Minute / time.Second)
	// hashLength is the length of the hexadecimal name of a cache entry.
	hashLength = 64
	shardName  = "00"
)

type bucket struct {
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
}

// histogram sums the entries of a cache by the step of their modification time.
type histogram struct {
	Newest time.Time        `json:"newest"`
	Steps  map[int64]bucket `json:"steps"`
}

// savedCache is a histogram that holds while the shard directories of the cache
// keep their fingerprint.
type savedCache struct {
	Fingerprint string    `json:"fingerprint"`
	Histogram   histogram `json:"histogram"`
}

type listedEntry struct {
	name               string
	directory, regular bool
	modified           time.Time
	bytes              int64
}

type trimPlan struct {
	total Usage
	// Entries modified before the step cut are removed. Zero removes nothing.
	cut     int64
	reclaim int64
}

// planTrim reports what the cache holds and what trimCache would free. It plans
// from the saved histogram while no shard directory changed. An entry used since
// then only makes the plan too large, because trimCache looks at every entry
// again.
func (c *SizeCache) planTrim(ctx context.Context, root string, now time.Time, maxAge time.Duration, maxBytes int64) (Usage, int64, error) {
	found, err := c.histogram(ctx, root)
	if err != nil {
		return Usage{}, 0, fmt.Errorf("plan the trim of %s: %w", root, err)
	}
	plan := selectEntries(found, now, maxAge, maxBytes)
	return plan.total, plan.reclaim, nil
}

func (c *SizeCache) histogram(ctx context.Context, root string) (histogram, error) {
	shards, err := cacheShards(root)
	if err != nil {
		return histogram{}, err
	}
	if c == nil {
		return walkCache(ctx, shards)
	}
	before, err := fingerprintShards(shards)
	if err != nil {
		return histogram{}, err
	}
	c.mu.Lock()
	saved, ok := c.data.Caches[root]
	c.mu.Unlock()
	if ok && saved.Fingerprint == before {
		return saved.Histogram, nil
	}
	found, err := walkCache(ctx, shards)
	if err != nil {
		return histogram{}, err
	}
	// A cache that was written during the walk may be only partly counted.
	after, err := fingerprintShards(shards)
	if err == nil && after == before {
		c.mu.Lock()
		c.data.Caches[root] = savedCache{Fingerprint: before, Histogram: found}
		c.mu.Unlock()
	}
	return found, nil
}

func fingerprintShards(shards []string) (string, error) {
	hash := sha256.New()
	for _, shard := range shards {
		info, err := os.Lstat(shard)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%s %d %d %d\n", filepath.Base(shard), info.ModTime().UnixNano(), inodeOf(info), info.Size())
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// trimCache removes entries unused for maxAge, then the oldest ones until the
// rest fit in maxBytes. It never removes an entry used within cacheFloor.
func trimCache(ctx context.Context, root string, now time.Time, maxAge time.Duration, maxBytes int64) (int64, error) {
	shards, err := cacheShards(root)
	if err != nil {
		return 0, fmt.Errorf("trim %s: %w", root, err)
	}
	found, err := walkCache(ctx, shards)
	if err != nil {
		return 0, fmt.Errorf("trim %s: %w", root, err)
	}
	plan := selectEntries(found, now, maxAge, maxBytes)
	if plan.cut == 0 {
		return 0, nil
	}
	var freed atomic.Int64
	err = eachShard(ctx, shards, func(shard string) error {
		return eachEntry(ctx, shard, func(entry cacheEntry) error {
			if entry.modified.Unix()/trimStep >= plan.cut {
				return nil
			}
			removed, removeErr := entry.remove(plan.cut)
			freed.Add(removed)
			return removeErr
		})
	})
	if err != nil {
		return freed.Load(), fmt.Errorf("trim %s: %w", root, err)
	}
	return freed.Load(), nil
}

func walkCache(ctx context.Context, shards []string) (histogram, error) {
	var mu sync.Mutex
	found := histogram{Steps: map[int64]bucket{}, Newest: time.Time{}}
	err := eachShard(ctx, shards, func(shard string) error {
		local := map[int64]bucket{}
		var newest time.Time
		err := eachEntry(ctx, shard, func(entry cacheEntry) error {
			step := entry.modified.Unix() / trimStep
			sum := local[step]
			sum.Bytes += entry.bytes
			sum.Files += entry.files
			local[step] = sum
			if entry.modified.After(newest) {
				newest = entry.modified
			}
			return nil
		})
		mu.Lock()
		defer mu.Unlock()
		for step, sum := range local {
			total := found.Steps[step]
			total.Bytes += sum.Bytes
			total.Files += sum.Files
			found.Steps[step] = total
		}
		if newest.After(found.Newest) {
			found.Newest = newest
		}
		return err
	})
	return found, err
}

// selectEntries finds the cutoff that both a plan and a trim use.
func selectEntries(found histogram, now time.Time, maxAge time.Duration, maxBytes int64) trimPlan {
	var plan trimPlan
	plan.total.Newest = found.Newest
	for _, sum := range found.Steps {
		plan.total.Bytes += sum.Bytes
		plan.total.Files += sum.Files
	}

	// Both limits round down to a step, which keeps a little more.
	floor := now.Add(-cacheFloor).Unix() / trimStep
	expired := now.Add(-max(maxAge, cacheFloor)).Unix() / trimStep
	remaining := plan.total.Bytes
	for _, step := range slices.Sorted(maps.Keys(found.Steps)) {
		if step >= floor || step >= expired && remaining <= maxBytes {
			break
		}
		remaining -= found.Steps[step].Bytes
		plan.cut = step + 1
	}
	plan.reclaim = plan.total.Bytes - remaining
	return plan
}

// cacheShards returns the shard directories of root.
func cacheShards(root string) ([]string, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", errNotCache, root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var shards []string
	for _, entry := range entries {
		if entry.IsDir() && isHex(entry.Name(), len(shardName)) {
			shards = append(shards, filepath.Join(root, entry.Name()))
		}
	}
	if len(shards) == 0 {
		return nil, fmt.Errorf("%w: %s has no shard directories", errNotCache, root)
	}
	return shards, nil
}

func isHex(value string, length int) bool {
	if len(value) != length || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func isEntryName(name string) bool {
	return len(name) == hashLength+len("-a") && (name[hashLength:] == "-a" || name[hashLength:] == "-d") &&
		isHex(name[:hashLength], hashLength)
}

func eachShard(ctx context.Context, shards []string, visit func(shard string) error) error {
	var (
		next    atomic.Int64
		workers sync.WaitGroup
		mu      sync.Mutex
		first   error
	)
	for range min(maxWalkers, runtime.NumCPU()) {
		workers.Go(func() {
			for ctx.Err() == nil {
				index := int(next.Add(1)) - 1
				if index >= len(shards) {
					return
				}
				walkers <- struct{}{}
				err := visit(shards[index])
				<-walkers
				if err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
					return
				}
			}
		})
	}
	workers.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}

type cacheEntry struct {
	path     string
	modified time.Time
	bytes    int64
	files    int64
	// inside names the files of an executable entry. It is nil for a file.
	inside []string
}

// eachEntry visits the entries of a shard. Anything that is not named like an
// entry is left alone. The shard is listed before the first visit, so a visit may
// remove entries.
func eachEntry(ctx context.Context, shard string, visit func(cacheEntry) error) error {
	list, err := listDirectory(shard)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, listed := range list {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !isEntryName(listed.name) {
			continue
		}
		entry, ok, readErr := readEntry(filepath.Join(shard, listed.name), listed)
		if readErr != nil {
			return readErr
		}
		if ok {
			if err = visit(entry); err != nil {
				return err
			}
		}
	}
	return nil
}

// readEntry describes the listed entry at path. It reports false for an entry
// that is gone or is neither a file nor a directory.
func readEntry(path string, listed listedEntry) (cacheEntry, bool, error) {
	entry := cacheEntry{path: path, modified: listed.modified, bytes: 0, files: 0, inside: nil}
	switch {
	case listed.regular:
		entry.bytes, entry.files = listed.bytes, 1
		return entry, true, nil
	case !listed.directory:
		return entry, false, nil
	case !strings.HasSuffix(path, "-d"):
		return entry, false, fmt.Errorf("%w: %s is a directory", errNotCache, path)
	}
	list, err := listDirectory(path)
	if errors.Is(err, fs.ErrNotExist) {
		return entry, false, nil
	}
	if err != nil {
		return entry, false, err
	}
	entry.inside = make([]string, 0, len(list))
	for _, file := range list {
		if !file.regular {
			return entry, false, fmt.Errorf("%w: %s holds more than files", errNotCache, path)
		}
		entry.inside = append(entry.inside, file.name)
		entry.bytes += file.bytes
		entry.files++
	}
	return entry, true, nil
}

// remove deletes the entry unless it was used since the plan, and returns the
// bytes it freed.
func (e cacheEntry) remove(cut int64) (int64, error) {
	info, err := os.Lstat(e.path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.ModTime().Unix()/trimStep >= cut || info.IsDir() != (e.inside != nil) {
		return 0, nil
	}
	for _, name := range e.inside {
		if err = os.Remove(filepath.Join(e.path, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
	}
	if err = os.Remove(e.path); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	return e.bytes, nil
}
