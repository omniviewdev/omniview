package devdisk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func placesEnv(t *testing.T) *Env {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Env{
		Home: home, Now: time.Now().Add(60 * 24 * time.Hour), Policy: DefaultPolicy(),
		Busy: func(string) bool { return false }, Sizes: OpenSizeCache(t.TempDir()),
	}
}

func writePlace(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func scanByPath(t *testing.T, p Provider, env *Env) map[string]Item {
	t.Helper()
	items, err := p.Scan(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]Item{}
	for _, item := range items {
		found[item.Path] = item
	}
	return found
}

func TestAppCachesKeepProductionAndBusy(t *testing.T) {
	env := placesEnv(t)
	caches := filepath.Join(env.Home, "Library", "Caches")
	production := filepath.Join(caches, "dev.omniview.app")
	busy := filepath.Join(caches, "dev.omniview.busy")
	idle := filepath.Join(caches, "dev.omniview.idle")
	for _, dir := range []string{production, busy, idle} {
		writePlace(t, filepath.Join(dir, "blob"), 2<<20)
	}
	env.Busy = func(path string) bool { return path == busy }
	found := scanByPath(t, newAppCaches(), env)
	if found[production].Tier != TierKeep || found[busy].Tier != TierKeep || found[idle].Tier != TierSafe {
		t.Fatalf("tiers: production %q, busy %q, idle %q", found[production].Tier, found[busy].Tier, found[idle].Tier)
	}
	// A cache that became busy after the scan must survive the prune.
	env.Busy = func(string) bool { return true }
	if _, err := newAppCaches().Prune(context.Background(), env, found[idle]); !errors.Is(err, ErrChanged) {
		t.Fatalf("prune of a busy cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(idle, "blob")); err != nil {
		t.Fatal(err)
	}
}

func TestSessionPruneRemovesOnlyIdleSessions(t *testing.T) {
	env := placesEnv(t)
	env.Now = time.Now()
	project := filepath.Join(sessionRoot(env.Home), "-project")
	old := env.Now.Add(-90 * 24 * time.Hour)
	for _, name := range []string{"old.jsonl", "old/log", "new.jsonl", "active.jsonl", "active/log"} {
		path := filepath.Join(project, name)
		writePlace(t, path, 10)
		if name != "new.jsonl" && name != "active/log" {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, dir := range []string{"old", "active"} {
		if err := os.Chtimes(filepath.Join(project, dir), old, old); err != nil {
			t.Fatal(err)
		}
	}
	env.StateDir = t.TempDir()
	report := mustScan(t, env, nil, newSessions())
	item := report.Areas[0].Items[0]
	if item.Tier != TierReview || item.Detail != "1 of 3 sessions idle over 30 days" {
		t.Fatalf("item: %q %q", item.Tier, item.Detail)
	}
	result, err := prune(t.Context(), env, []Provider{newSessions()}, report,
		Selection{IDs: []string{item.ID}, IncludeReview: true, Apply: true})
	if err != nil || result.Freed <= 0 {
		t.Fatalf("prune: %+v %v", result, err)
	}
	saved, err := LoadSnapshot(env.StateDir)
	if err != nil || len(saved.Areas[0].Items) != 1 || saved.Areas[0].Items[0].Bytes != item.Bytes-result.Freed {
		t.Fatalf("snapshot keeps the project with a lower size: %+v %v", saved, err)
	}
	for name, want := range map[string]bool{"old.jsonl": false, "old": false, "new.jsonl": true, "active.jsonl": true, "active/log": true} {
		if _, statErr := os.Stat(filepath.Join(project, name)); (statErr == nil) != want {
			t.Errorf("%s: exists %v, want %v", name, statErr == nil, want)
		}
	}
}

func TestCustomRefusesAMatchAroundAStricterOne(t *testing.T) {
	env := placesEnv(t)
	outer := filepath.Join(env.Home, "data", "outer")
	inner := filepath.Join(outer, "inner")
	writePlace(t, filepath.Join(inner, "file"), 10)
	env.Policy.Areas = []CustomArea{
		{ID: "a", Title: "t", Glob: outer, Tier: TierSafe},
		{ID: "b", Title: "t", Glob: inner, Tier: TierKeep},
	}
	item := scanByPath(t, newCustom(), env)[outer]
	if item.Tier != TierKeep || item.Action != ActionNone {
		t.Fatalf("outer: %q %q", item.Tier, item.Action)
	}
	item.Tier, item.Action = TierSafe, ActionDelete
	if _, err := newCustom().Prune(context.Background(), env, item); !errors.Is(err, ErrChanged) {
		t.Fatalf("prune: %v", err)
	}
}

func TestUnknownOmniviewDirectoryIsListed(t *testing.T) {
	env := placesEnv(t)
	temp := t.TempDir()
	unknown := filepath.Join(env.Home, "Library", "Application Support", "Omniview-next")
	known := filepath.Join(env.Home, ".omniview-dev", "profiles")
	fresh := filepath.Join(env.Home, ".omniview-dev", "new-store")
	checkout := filepath.Join(temp, "omniview-checkout")
	for _, file := range []string{unknown, known, fresh, filepath.Join(checkout, "repo", ".git")} {
		writePlace(t, filepath.Join(file, "data"), 4096)
	}
	found := scanByPath(t, unclassified{tempDirs: []string{temp}, minBytes: 1}, env)
	checkout = resolved(checkout)
	for _, path := range []string{unknown, fresh, checkout} {
		if item, ok := found[path]; !ok || item.Tier != TierKeep {
			t.Errorf("%s: listed %v, tier %q", path, ok, item.Tier)
		}
	}
	if _, ok := found[known]; ok {
		t.Errorf("a known directory is listed as new")
	}
}

func TestCustomRefusesProtectedPaths(t *testing.T) {
	env := placesEnv(t)
	writePlace(t, filepath.Join(env.Home, "Repos", "work", "file"), 10)
	writePlace(t, filepath.Join(env.Home, "data", "cache", "file"), 10)
	if err := os.Symlink(filepath.Join(env.Home, "Repos"), filepath.Join(env.Home, "data", "link")); err != nil {
		t.Fatal(err)
	}
	for i, glob := range []string{"~/Repos", "~/repos", env.Home, "~/data/link", "~/data/link/work", "~/data/cache"} {
		env.Policy.Areas = append(env.Policy.Areas, CustomArea{ID: string(rune('a' + i)), Title: "t", Glob: glob, Tier: TierSafe})
	}
	allowed := filepath.Join(env.Home, "data", "cache")
	for path, item := range scanByPath(t, newCustom(), env) {
		if want := path == allowed; (item.Action == ActionDelete) != want {
			t.Errorf("%s: action %q", path, item.Action)
		}
		if path != allowed {
			item.Tier, item.Action = TierSafe, ActionDelete
			if _, err := newCustom().Prune(context.Background(), env, item); !errors.Is(err, ErrChanged) {
				t.Errorf("prune %s: %v", path, err)
			}
		}
	}
}
