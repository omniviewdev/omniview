package devdisk

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func pathItem(area, path string, size int64) Item {
	return Item{ID: area + ":" + path, Area: area, Path: path, Tier: TierSafe, Action: ActionDelete, Bytes: size, Reclaimable: size}
}

func TestScanCountsRepeatedAndNestedPathsOnce(t *testing.T) {
	env := testEnv(t)
	root := filepath.Join(env.Home, "w")
	// "w-2" sorts between "w" and "w/cache" as a plain string.
	cache := &fakeProvider{id: "app-caches", items: []Item{pathItem("app-caches", filepath.Join(root, "cache"), 30)}}
	loose := &fakeProvider{id: "unclassified", items: []Item{pathItem("unclassified", root, 100)}}
	trees := &fakeProvider{id: "worktrees", items: []Item{
		pathItem("worktrees", root, 100), pathItem("worktrees", root+"-2", 5),
		pathItem("worktrees", filepath.Join(root, "cache", "deep"), 10),
	}}
	providers := []Provider{cache, loose, trees}
	report := mustScan(t, env, nil, providers...)
	// w holds 100 in all: 70 of its own, 20 in cache, 10 in cache/deep.
	if report.Bytes != 105 || report.Safe != 105 || len(report.Areas[1].Items) != 0 {
		t.Fatalf("first scan: %+v", report)
	}
	for range 2 {
		report = mustScan(t, env, []string{"app-caches"}, providers...)
		if report.Bytes != 105 || report.Safe != 105 {
			t.Fatalf("partial scan counted twice or subtracted twice: %+v", report)
		}
	}
}

// orderProvider records when each removal starts and ends.
type orderProvider struct {
	*fakeProvider

	mu  sync.Mutex
	log []string
}

func (p *orderProvider) Prune(_ context.Context, _ *Env, item Item) (int64, error) {
	p.record("start " + filepath.Base(item.Path))
	defer p.record("end " + filepath.Base(item.Path))
	return item.Reclaimable, os.RemoveAll(item.Path)
}

func (p *orderProvider) record(line string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.log = append(p.log, line)
}

func TestPruneRemovesInnerItemsFirst(t *testing.T) {
	env := testEnv(t)
	outer := filepath.Join(env.Home, "outer")
	inner := filepath.Join(outer, "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	area := &orderProvider{fakeProvider: &fakeProvider{id: "a", items: []Item{
		pathItem("a", outer, 100), pathItem("a", inner, 30), pathItem("a", filepath.Join(outer, "gone"), 7),
	}}}
	report := mustScan(t, env, nil, area)
	result, err := prune(t.Context(), env, []Provider{area}, report, Selection{Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"start inner", "end inner", "start outer", "end outer"}; !slices.Equal(area.log, want) {
		t.Fatalf("order %v", area.log)
	}
	for _, outcome := range result.Outcomes {
		if outcome.Status != statusRemoved {
			t.Errorf("%s: %s %s", outcome.ID, outcome.Status, outcome.Error)
		}
	}
	if result.Freed != 93 {
		t.Errorf("freed %d", result.Freed)
	}
}

func TestPruningAnInnerItemLowersTheOuterOne(t *testing.T) {
	env := testEnv(t)
	outer := filepath.Join(env.Home, "outer")
	inner := filepath.Join(outer, "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	area := &fakeProvider{id: "a", items: []Item{pathItem("a", outer, 100), pathItem("a", inner, 30)}}
	report := mustScan(t, env, nil, area)
	if _, err := prune(t.Context(), env, []Provider{area}, report, Selection{IDs: []string{"a:" + inner}, Apply: true}); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadSnapshot(env.StateDir)
	if err != nil || saved.Bytes != 70 || saved.Safe != 70 {
		t.Fatalf("snapshot: %+v %v", saved, err)
	}
}
