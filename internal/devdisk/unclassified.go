package devdisk

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const unclassifiedMinBytes = 50 << 20

// coveredPlaces lists, as globs below home, what another provider reports.
func coveredPlaces() []string {
	return []string{
		"Library/Caches/*", // app-caches and the build cache providers
		".omniview-dev",    // its children are looked at one by one
		".omniview-dev/profiles",
		".omniview-dev/locks",
		".omniview-dev/sessions",
		".omniview-dev/disk",
		".omniview-dev/custom-profiles.*",
	}
}

type unclassified struct {
	tempDirs []string
	minBytes int64
}

func newUnclassified() Provider {
	return unclassified{tempDirs: []string{"/private/tmp", os.TempDir()}, minBytes: unclassifiedMinBytes}
}

func (unclassified) Area() Area {
	return Area{
		ID: "unclassified", Title: "New places", Symbol: "questionmark.folder.fill",
		Description: "Large Omniview data in places that this tool does not know yet.",
	}
}

type candidate struct {
	path      string
	temporary bool
}

// candidates lists the direct children that may be new Omniview writes.
func (p unclassified) candidates(env *Env) ([]candidate, error) {
	var found []candidate
	seen := map[string]bool{}
	var failures []error
	look := func(root string, temporary, every bool) {
		if seen[root] {
			return
		}
		seen[root] = true
		entries, err := os.ReadDir(root)
		// macOS refuses some Library folders without Full Disk Access.
		if err != nil && !os.IsNotExist(err) && !os.IsPermission(err) {
			failures = append(failures, err)
		}
		for _, entry := range entries {
			path := filepath.Join(root, entry.Name())
			if entry.Type()&fs.ModeSymlink == 0 && (every || matchesOmniview(entry.Name())) && !covered(env.Home, path) {
				found = append(found, candidate{path: path, temporary: temporary})
			}
		}
	}
	look(env.Home, false, false)
	for _, name := range []string{"Caches", "Application Support", "Logs", "WebKit", "HTTPStorages", "Containers"} {
		look(filepath.Join(env.Home, "Library", name), false, false)
	}
	look(filepath.Join(env.Home, ".omniview-dev"), false, true)
	for _, dir := range p.tempDirs {
		if target, err := filepath.EvalSymlinks(dir); err == nil {
			look(target, true, false)
		}
	}
	return found, errors.Join(failures...)
}

func covered(home, path string) bool {
	for _, pattern := range coveredPlaces() {
		if ok, _ := filepath.Match(filepath.Join(home, pattern), path); ok {
			return true
		}
	}
	return false
}

// customMatches resolves every custom area match, to compare with candidates.
func customMatches(env *Env) []string {
	var matches []string
	for _, area := range env.Policy.Areas {
		found, _ := filepath.Glob(expandHome(env.Home, area.Glob))
		for _, match := range found {
			matches = append(matches, resolved(match))
		}
	}
	return matches
}

func resolved(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return filepath.Clean(path)
}

// inspect returns false for a candidate that a custom area covers or that is small.
func (p unclassified) inspect(ctx context.Context, env *Env, measure measureFunc, custom []string, found candidate) (Item, bool, error) {
	item := placeItem(p.Area().ID, found.path, filepath.Base(found.path))
	target := resolved(found.path)
	if slices.ContainsFunc(custom, func(match string) bool { return match == target || isBelow(match, target) }) {
		return item, false, nil
	}
	measured, err := measureItem(ctx, measure, &item)
	if err != nil || !measured {
		// Most such failures are macOS privacy refusals of no interest.
		return item, false, err
	}
	if item.Bytes < p.minBytes {
		return item, false, nil
	}
	item.Detail = filepath.Dir(found.path)
	const classify = " To classify it, add it to areas in omniview-dev disk policy."
	switch {
	case found.path == filepath.Join(env.Home, ".omniview"):
		item.note("production", false, "Production state of the installed Omniview. It is always kept.")
	case !found.temporary:
		item.note("unknown", false, "Nothing is known about this place."+classify)
	case slices.ContainsFunc(custom, func(match string) bool { return isBelow(target, match) }):
		item.note("custom-inside", false, "A custom area covers part of it.")
	case env.Busy(found.path):
		item.note("busy", false, "A running process uses it.")
	case env.Now.Sub(item.LastUsed) < placeIdle:
		item.note("recent", false, "Something wrote to it in the last 7 days."+classify)
	case holdsCheckout(found.path):
		item.note("checkout", false, "It holds a Git checkout, or part of it cannot be read."+classify)
	default:
		item.note("temporary", false, "A temporary directory entry that nothing wrote to for 7 days."+classify)
		item.offer(TierReview)
	}
	return item, true, nil
}

// holdsCheckout reports a Git checkout at or below path, which may hold work
// that exists nowhere else. It also reports true when it cannot tell.
func holdsCheckout(path string) bool {
	found := false
	err := filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.EqualFold(entry.Name(), ".git") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found || err != nil
}

func (p unclassified) Scan(ctx context.Context, env *Env) ([]Item, error) {
	found, err := p.candidates(env)
	if err != nil {
		return nil, fmt.Errorf("look for new places: %w", err)
	}
	custom := customMatches(env)
	var items []Item
	for _, one := range found {
		item, listed, inspectErr := p.inspect(ctx, env, env.Sizes.Measure, custom, one)
		if inspectErr != nil {
			return nil, inspectErr
		}
		if listed {
			items = append(items, item)
		}
	}
	return items, nil
}

func (p unclassified) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	found, err := p.candidates(env)
	if err != nil {
		return 0, fmt.Errorf("check %s: %w", item.Path, err)
	}
	index := slices.IndexFunc(found, func(one candidate) bool { return one.path == item.Path })
	if index < 0 {
		return 0, fmt.Errorf("remove %s: %w", item.Path, ErrChanged)
	}
	fresh, _, err := p.inspect(ctx, env, Measure, customMatches(env), found[index])
	if err != nil {
		return 0, fmt.Errorf("check %s: %w", item.Path, err)
	}
	return removeProven(ctx, fresh, item)
}
