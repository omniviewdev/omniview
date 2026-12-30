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

type customPlaces struct{ tempDirs []string }

func newCustom() Provider {
	return customPlaces{tempDirs: []string{"/tmp", "/private/tmp", os.TempDir()}}
}

func (customPlaces) Area() Area {
	return Area{
		ID: "custom", Title: "Custom places", Symbol: "folder.badge.gearshape",
		Description: "Places that the disk policy adds.",
	}
}

func expandHome(home, pattern string) string {
	if rest, found := strings.CutPrefix(pattern, "~/"); found {
		return filepath.Join(home, rest)
	}
	if pattern == "~" {
		return home
	}
	return pattern
}

type customMatch struct {
	path string
	area CustomArea
	// refusal says why the path may never be removed. It is empty when it may.
	refusal string
}

// matches expands every custom area. A path in two areas takes the stricter one.
// A match around a stricter one is refused, because removing it would remove that
// one too.
func (p customPlaces) matches(env *Env) ([]customMatch, error) {
	var found []customMatch
	index := map[string]int{}
	strictness := tierStrictness()
	add := func(match customMatch) {
		at, seen := index[match.path]
		if !seen {
			index[match.path] = len(found)
			found = append(found, match)
			return
		}
		idle := max(found[at].area.IdleHours, match.area.IdleHours)
		if strictness[match.area.Tier] > strictness[found[at].area.Tier] {
			found[at] = match
		}
		found[at].area.IdleHours = idle
	}
	for _, area := range env.Policy.Areas {
		pattern := expandHome(env.Home, area.Glob)
		if !filepath.IsAbs(pattern) {
			add(customMatch{path: area.Glob, area: area, refusal: "The glob must be absolute or start with ~/."})
			continue
		}
		paths, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("custom area %s: %w", area.ID, err)
		}
		for _, path := range paths {
			path = filepath.Clean(path)
			add(customMatch{path: path, area: area, refusal: p.refuse(env, path)})
		}
	}
	refuseAroundStricter(found)
	return found, nil
}

func refuseAroundStricter(found []customMatch) {
	strictness := tierStrictness()
	// Names compare without case, which can only refuse more.
	names := make([]string, len(found))
	for i := range found {
		names[i] = strings.ToLower(resolved(found[i].path))
	}
	for i := range found {
		for j := range found {
			if strictness[found[j].area.Tier] > strictness[found[i].area.Tier] && isBelow(names[i], names[j]) {
				found[i].refusal = "It contains " + found[j].path + ", which the disk policy treats more strictly."
				break
			}
		}
	}
}

// refuse returns why a custom area may not remove path, or an empty string.
func (p customPlaces) refuse(env *Env, path string) string {
	home := env.Home
	info, err := os.Lstat(path)
	if err != nil {
		return "It cannot be read."
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return "It is a symlink."
	}
	if reason := protectedPlace(home, developmentRoot(env), path, info); reason != "" {
		return reason
	}
	var base string
	if isBelow(home, path) {
		if rel, _ := filepath.Rel(home, path); !strings.ContainsRune(rel, filepath.Separator) {
			return "It is a top level entry of the home directory."
		}
		base = home
	} else if at := slices.IndexFunc(p.tempDirs, func(dir string) bool { return isBelow(dir, path) }); at >= 0 {
		base = filepath.Clean(p.tempDirs[at])
	} else {
		return "It is outside the home and temporary directories."
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || resolved(path) != filepath.Join(resolved(base), rel) {
		return "A symlink leads to it."
	}
	return ""
}

// protectedPlace returns why path is too close to something that must stay.
func protectedPlace(home, repositories, path string, info fs.FileInfo) string {
	// Compare files, not names: the volume ignores case.
	same := func(a fs.FileInfo, b string) bool {
		other, err := os.Stat(b)
		return err == nil && os.SameFile(a, other)
	}
	places := []string{repositories}
	for _, name := range []string{"", "Repos", ".omniview", ".ssh", "Library", "Documents"} {
		places = append(places, filepath.Join(home, name))
	}
	for _, place := range places {
		for protected := place; ; protected = filepath.Dir(protected) {
			if same(info, protected) {
				return "It is, or contains, a protected directory."
			}
			if protected == filepath.Dir(protected) {
				break
			}
		}
	}
	for parent := filepath.Dir(path); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		if parentInfo, err := os.Stat(parent); err == nil &&
			(same(parentInfo, filepath.Join(home, ".omniview")) || same(parentInfo, filepath.Join(home, ".ssh"))) {
			return "It is inside a protected directory."
		}
	}
	return ""
}

func (p customPlaces) inspect(ctx context.Context, env *Env, measure measureFunc, match customMatch) (Item, error) {
	item := placeItem(p.Area().ID, match.path, match.area.Title+": "+filepath.Base(match.path))
	item.Detail = match.area.Glob
	if match.refusal != "" {
		item.note("refused", false, match.refusal)
		return item, nil
	}
	measured, err := measureItem(ctx, measure, &item)
	if err != nil || !measured {
		return item, err
	}
	switch {
	case match.area.Tier == TierKeep:
		item.note("policy", false, "The disk policy keeps it.")
	case env.Busy(match.path):
		item.note("busy", false, "A running process uses it.")
	case env.Now.Sub(item.LastUsed) < time.Duration(match.area.IdleHours)*time.Hour:
		item.note("recent", false, fmt.Sprintf("Something wrote to it in the last %d hours.", match.area.IdleHours))
	default:
		item.note("policy", match.area.Tier == TierSafe, fmt.Sprintf("The disk policy marks it %s.", match.area.Tier))
		item.offer(match.area.Tier)
	}
	return item, nil
}

func (p customPlaces) Scan(ctx context.Context, env *Env) ([]Item, error) {
	found, err := p.matches(env)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, match := range found {
		item, inspectErr := p.inspect(ctx, env, env.Sizes.Measure, match)
		if inspectErr != nil {
			return nil, inspectErr
		}
		items = append(items, item)
	}
	return items, nil
}

func (p customPlaces) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	found, err := p.matches(env)
	if err != nil {
		return 0, err
	}
	index := slices.IndexFunc(found, func(match customMatch) bool { return match.path == item.Path })
	if index < 0 {
		return 0, fmt.Errorf("remove %s: %w", item.Path, ErrChanged)
	}
	fresh, err := p.inspect(ctx, env, Measure, found[index])
	if err != nil {
		return 0, fmt.Errorf("check %s: %w", item.Path, err)
	}
	return removeProven(ctx, fresh, item)
}
