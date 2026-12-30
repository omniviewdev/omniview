package devdisk

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
)

type fakeProvider struct {
	id      string
	items   []Item
	scanErr error
	errs    map[string]error

	mu     sync.Mutex
	pruned []string
}

func (f *fakeProvider) Area() Area { return Area{ID: f.id, Title: f.id} }

func (f *fakeProvider) Scan(context.Context, *Env) ([]Item, error) {
	return slices.Clone(f.items), f.scanErr
}

func (f *fakeProvider) Prune(_ context.Context, _ *Env, item Item) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruned = append(f.pruned, item.ID)
	if err := f.errs[item.ID]; err != nil {
		return 0, err
	}
	return item.Reclaimable, nil
}

func fakeItem(id string, tier Tier) Item {
	return Item{ID: id, Title: id, Path: "/fake/" + id, Tier: tier, Action: ActionDelete, Bytes: 10, Reclaimable: 10}
}

func testEnv(t *testing.T) *Env {
	home := t.TempDir()
	return &Env{
		Home: home, Now: time.Now(), Policy: DefaultPolicy(), StateDir: StateDir(home),
		Busy: func(string) bool { return false },
	}
}

func mustScan(t *testing.T, env *Env, areas []string, providers ...Provider) Report {
	t.Helper()
	report, err := scan(t.Context(), env, providers, areas)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func statuses(result PruneResult) map[string]string {
	got := map[string]string{}
	for _, outcome := range result.Outcomes {
		got[outcome.ID] = outcome.Status
	}
	return got
}

func TestPruneProtectsReviewAndKeepItems(t *testing.T) {
	env := testEnv(t)
	area := &fakeProvider{id: "a", items: []Item{fakeItem("safe", TierSafe), fakeItem("review", TierReview), fakeItem("keep", TierKeep)}}
	report := mustScan(t, env, nil, area)
	for _, selection := range []Selection{
		{Apply: true},
		{Areas: []string{"a"}, IncludeReview: true, Apply: true},
		{IDs: []string{"review"}, Apply: true},
		{IDs: []string{"keep"}, IncludeReview: true, Apply: true},
	} {
		if _, err := prune(t.Context(), env, []Provider{area}, report, selection); err != nil {
			t.Fatal(err)
		}
	}
	if slices.Contains(area.pruned, "review") || slices.Contains(area.pruned, "keep") {
		t.Fatalf("pruned a protected item: %v", area.pruned)
	}
	if _, err := prune(t.Context(), env, []Provider{area}, report, Selection{IDs: []string{"review"}, IncludeReview: true, Apply: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(area.pruned, "review") {
		t.Fatal("a named review item with include-review was not pruned")
	}
}

func TestPruneRefusesBeforeRemovingAnything(t *testing.T) {
	env := testEnv(t)
	area := &fakeProvider{id: "a", items: []Item{fakeItem("safe", TierSafe)}}
	report := mustScan(t, env, nil, area)
	for want, selection := range map[error]Selection{
		ErrAutoDisabled: {Auto: true, Apply: true},
		ErrUnknownItem:  {IDs: []string{"safe", "nope"}, Apply: true},
		ErrUnknownArea:  {Areas: []string{"nope"}, Apply: true},
	} {
		if _, err := prune(t.Context(), env, []Provider{area}, report, selection); !errors.Is(err, want) {
			t.Errorf("got %v, want %v", err, want)
		}
	}
	lock := flock.New(filepath.Join(env.StateDir, pruneLock))
	if locked, err := lock.TryLock(); err != nil || !locked {
		t.Fatal(locked, err)
	}
	defer func() { _ = lock.Unlock() }()
	if _, err := prune(t.Context(), env, []Provider{area}, report, Selection{Apply: true}); !errors.Is(err, ErrPruneRunning) {
		t.Errorf("concurrent prune: %v", err)
	}
	result, err := prune(t.Context(), env, []Provider{area}, report, Selection{})
	if err != nil || statuses(result)["safe"] != statusPlanned {
		t.Errorf("dry run: %+v %v", result, err)
	}
	if len(area.pruned) != 0 {
		t.Fatalf("removed %v", area.pruned)
	}
}

func TestPruneContinuesPastChangedAndFailedItems(t *testing.T) {
	env := testEnv(t)
	area := &fakeProvider{
		id:    "a",
		items: []Item{fakeItem("changed", TierSafe), fakeItem("broken", TierSafe), fakeItem("good", TierSafe)},
		errs:  map[string]error{"changed": ErrChanged, "broken": errors.New("boom")},
	}
	report := mustScan(t, env, nil, area)
	result, err := prune(t.Context(), env, []Provider{area}, report, Selection{Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	got := statuses(result)
	if got["changed"] != statusSkipped || got["broken"] != statusFailed || got["good"] != statusRemoved || result.Freed != 10 {
		t.Fatalf("outcomes %v, freed %d", got, result.Freed)
	}
	saved, err := LoadSnapshot(env.StateDir)
	if err != nil || len(saved.Areas[0].Items) != 2 || saved.Safe != 20 {
		t.Fatalf("snapshot after prune: %+v %v", saved, err)
	}
}

func TestScanIsolatesProviderErrorsAndMergesPartialScans(t *testing.T) {
	env := testEnv(t)
	a := &fakeProvider{id: "a", items: []Item{fakeItem("one", TierSafe)}}
	b := &fakeProvider{id: "b", scanErr: errors.New("boom")}
	report := mustScan(t, env, nil, a, b)
	if report.Areas[1].Error == "" || len(report.Areas[1].Items) != 0 || report.Safe != 10 {
		t.Fatalf("failed area not isolated: %+v", report)
	}
	b.items = []Item{fakeItem("partial", TierSafe)}
	if report = mustScan(t, env, nil, a, b); report.Areas[1].Error == "" || report.Safe != 20 {
		t.Fatalf("partly read area lost its items or its error: %+v", report)
	}
	b.scanErr, b.items = nil, []Item{fakeItem("two", TierReview)}
	report = mustScan(t, env, []string{"b"}, a, b)
	if len(report.Areas) != 2 || report.Safe != 10 || report.Review != 10 || report.Areas[1].Error != "" {
		t.Fatalf("partial scan lost an area: %+v", report)
	}
}

func TestAutoPruneKeepsToPolicyAreas(t *testing.T) {
	env := testEnv(t)
	env.Policy.AutoPrune, env.Policy.AutoAreas = true, []string{"b"}
	a := &fakeProvider{id: "a", items: []Item{fakeItem("one", TierSafe)}}
	b := &fakeProvider{id: "b", items: []Item{fakeItem("two", TierSafe), fakeItem("three", TierReview)}}
	report := mustScan(t, env, nil, a, b)
	if _, err := prune(t.Context(), env, []Provider{a, b}, report, Selection{Auto: true, IncludeReview: true, Apply: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.pruned) != 0 || !slices.Equal(b.pruned, []string{"two"}) {
		t.Fatalf("pruned %v and %v", a.pruned, b.pruned)
	}
}
