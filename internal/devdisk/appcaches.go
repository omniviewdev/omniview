package devdisk

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	placeIdle        = 7 * 24 * time.Hour
	appCacheMinBytes = int64(1) << 20
	devCLIPrefix     = "omniview-dev-cli-v"
)

// measureFunc is Measure, or the cached measure while scanning.
type measureFunc func(context.Context, string) (Usage, error)

// measureDaily reuses a saved size for a day, for items that are never removed.
func (c *SizeCache) measureDaily(now time.Time) measureFunc {
	return func(ctx context.Context, path string) (Usage, error) {
		return c.MeasureUnchanged(ctx, path, "", now)
	}
}

// placeItem starts a keep item for path.
func placeItem(area, path, title string) Item {
	return Item{
		ID: area + ":" + path, Area: area, Title: title, Path: path,
		Tier: TierKeep, Action: ActionNone, Reasons: []Reason{},
		Detail: "", Bytes: 0, Reclaimable: 0, Files: 0, LastUsed: time.Time{}, Hint: "",
	}
}

func (item *Item) note(code string, ok bool, message string) {
	item.Reasons = append(item.Reasons, Reason{Code: code, Message: message, OK: ok})
}

// offer makes an item removable as a whole.
func (item *Item) offer(tier Tier) {
	item.Tier, item.Action, item.Reclaimable = tier, ActionDelete, item.Bytes
}

// measureItem fills the sizes and the last write of item. A failed measure is
// recorded on the item, which must then stay in keep.
func measureItem(ctx context.Context, measure measureFunc, item *Item) (bool, error) {
	usage, err := measure(ctx, item.Path)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		item.note("unmeasured", false, "Could not measure it: "+err.Error())
		return false, nil //nolint:nilerr // The item records the failure and stays in keep.
	}
	item.Bytes, item.Files, item.LastUsed = usage.Bytes, usage.Files, usage.Newest
	if info, statErr := os.Lstat(item.Path); statErr == nil && info.ModTime().After(item.LastUsed) {
		item.LastUsed = info.ModTime()
	}
	return true, nil
}

// tierStrictness orders the tiers from the one that allows the most.
func tierStrictness() map[Tier]int {
	return map[Tier]int{TierSafe: 0, TierReview: 1, TierKeep: len([]Tier{TierSafe, TierReview})}
}

// removeProven deletes fresh.Path if the new evidence is at least as good as the
// evidence that listed item.
func removeProven(ctx context.Context, fresh, item Item) (int64, error) {
	rank := tierStrictness()
	listed, known := rank[item.Tier]
	if !known || fresh.ID != item.ID || fresh.Action != ActionDelete || item.Action != ActionDelete || rank[fresh.Tier] > listed {
		return 0, fmt.Errorf("remove %s: %w", item.Path, ErrChanged)
	}
	if err := removeTree(ctx, fresh.Path); err != nil {
		return 0, fmt.Errorf("remove %s: %w", fresh.Path, err)
	}
	return fresh.Bytes, nil
}

// isBelow reports whether path is strictly below root, by name only.
func isBelow(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func matchesOmniview(name string) bool {
	return strings.Contains(strings.ToLower(name), "omniview")
}

type appCaches struct{}

func newAppCaches() Provider { return appCaches{} }

func (appCaches) Area() Area {
	return Area{
		ID: "app-caches", Title: "App caches", Symbol: "macwindow.on.rectangle",
		Description: "Caches that Omniview builds and test apps write under ~/Library/Caches.",
	}
}

func (p appCaches) Scan(ctx context.Context, env *Env) ([]Item, error) {
	root := filepath.Join(env.Home, "Library", "Caches")
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("scan app caches: %w", err)
	}
	var items []Item
	for _, entry := range entries {
		if !isAppCache(entry) {
			continue
		}
		item, inspectErr := p.inspect(ctx, env, env.Sizes.Measure, filepath.Join(root, entry.Name()))
		if inspectErr != nil {
			return nil, inspectErr
		}
		if item.Bytes >= appCacheMinBytes || (len(item.Reasons) > 0 && item.Reasons[0].Code == "unmeasured") {
			items = append(items, item)
		}
	}
	return items, nil
}

func isAppCache(entry fs.DirEntry) bool {
	return entry.IsDir() && matchesOmniview(entry.Name()) && !strings.HasSuffix(entry.Name(), ".lock")
}

func (p appCaches) inspect(ctx context.Context, env *Env, measure measureFunc, path string) (Item, error) {
	name := filepath.Base(path)
	item := placeItem(p.Area().ID, path, name)
	measured, err := measureItem(ctx, measure, &item)
	if err != nil || !measured {
		return item, err
	}
	production := slices.ContainsFunc([]string{"dev.omniview.app", "com.omniview.omniview", "com.wails.Omniview", "Omniview"},
		func(known string) bool { return strings.EqualFold(known, name) })
	switch {
	case production:
		item.note("production", false, "The installed Omniview app owns this cache.")
	case env.Busy(path):
		item.note("busy", false, "A running process uses it.")
	case strings.HasPrefix(strings.ToLower(name), devCLIPrefix):
		if link := linkInto(env.Home, path); link != "" {
			item.note("installed", false, link+" points into it.")
			break
		}
		item.note("may-be-used", false, "A running workspace or the installed omniview-dev symlink may use a binary in it.")
		item.offer(TierReview)
	case env.Now.Sub(item.LastUsed) < placeIdle:
		item.note("recent", false, "Something wrote to it in the last 7 days.")
	default:
		item.note("idle", true, "A cache that nothing wrote to for 7 days.")
		item.offer(TierSafe)
	}
	return item, nil
}

// linkInto returns the installed omniview-dev link that resolves inside dir.
func linkInto(home, dir string) string {
	target := resolved(dir)
	for _, link := range []string{
		"/opt/homebrew/bin/omniview-dev", "/usr/local/bin/omniview-dev",
		filepath.Join(home, "go", "bin", "omniview-dev"), filepath.Join(home, ".local", "bin", "omniview-dev"),
	} {
		if linked, linkErr := filepath.EvalSymlinks(link); linkErr == nil && isBelow(target, linked) {
			return link
		}
	}
	return ""
}

func (p appCaches) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	info, err := os.Lstat(item.Path)
	if err != nil || filepath.Dir(item.Path) != filepath.Join(env.Home, "Library", "Caches") ||
		!isAppCache(fs.FileInfoToDirEntry(info)) {
		return 0, fmt.Errorf("remove %s: %w", item.Path, ErrChanged)
	}
	fresh, err := p.inspect(ctx, env, Measure, item.Path)
	if err != nil {
		return 0, fmt.Errorf("check %s: %w", item.Path, err)
	}
	return removeProven(ctx, fresh, item)
}
