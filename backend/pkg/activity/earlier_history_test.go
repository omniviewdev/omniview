package activity

import (
	"bytes"
	"errors"
	"io/fs"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// testdata/activities-0.36.0.json was written by the history service of v0.36.0. That build reads version 1 of this file
// and no other, and does not start on anything else, so what it wrote must still be there byte for byte.
func startOn(t *testing.T, root *appstate.ScopedRoot) *Service {
	t.Helper()
	s, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure := s.LoadFailure(); failure != nil {
		t.Fatalf("history not read: %v", failure.Cause)
	}
	return s
}

func emptyRoot(t *testing.T) *appstate.ScopedRoot {
	t.Helper()
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	return state.RootDir()
}

func assertFile(t *testing.T, root *appstate.ScopedRoot, name string, want []byte) {
	t.Helper()
	got, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("v0.36.0 no longer reads %s: %.60s", name, got)
	}
}

func TestHistoryOfVersion036StaysReadableByIt(t *testing.T) {
	earlier := []byte(readActivityFixture(t, "activities-0.36.0"))
	root := emptyRoot(t)
	if err := root.WriteFile("activities.json", earlier, 0600); err != nil {
		t.Fatal(err)
	}
	first := startOn(t, root)
	if got := len(first.Snapshot().Records); got != 2 {
		t.Fatalf("imported %d records, want 2", got)
	}
	if _, err := first.publishMessage("native:alpha", messageSpec("after the switch", severityError)); err != nil {
		t.Fatal(err)
	}
	assertFile(t, root, "activities.json", earlier)

	if got := len(startOn(t, root).Snapshot().Records); got != 3 {
		t.Fatalf("second start holds %d records, want 3", got)
	}
	assertFile(t, root, "activities.json", earlier)

	// v0.36.0 ran again and wrote its own file. The history of this build wins, and the file stays as v0.36.0 left it.
	again := []byte(`{"version":1,"revision":9,"records":{}}`)
	if err := root.WriteFile("activities.json", again, 0600); err != nil {
		t.Fatal(err)
	}
	if got := len(startOn(t, root).Snapshot().Records); got != 3 {
		t.Fatalf("an older file replaced the history: %d records, want 3", got)
	}
	assertFile(t, root, "activities.json", again)
}

func TestFreshProfileWritesNoHistoryThatVersion036Refuses(t *testing.T) {
	root := emptyRoot(t)
	if _, err := startOn(t, root).publishMessage("native:alpha", taskSpec("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Stat("activities.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("activities.json was written: %v", err)
	}
}

// Builds of this line before its release saved their schema under the name that v0.36.0 reads, so such a profile has no
// file that v0.36.0 accepts. The history moves to its own name.
func TestPrereleaseHistoryLeavesTheNameVersion036Reads(t *testing.T) {
	root := emptyRoot(t)
	if err := root.WriteFile("activities.json", []byte(readActivityFixture(t, "activities-v2")), 0600); err != nil {
		t.Fatal(err)
	}
	want := len(startOn(t, root).Snapshot().Records)
	if want == 0 {
		t.Fatal("history lost")
	}
	if _, err := root.Stat("activities.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("v0.36.0 still finds a version it refuses: %v", err)
	}
	if got := len(startOn(t, root).Snapshot().Records); got != want {
		t.Fatalf("second start holds %d records, want %d", got, want)
	}
}

func TestEarlierHistoryThatCannotBeImportedIsLeftInPlace(t *testing.T) {
	root := emptyRoot(t)
	bad := []byte("sensitive text that is not json")
	if err := root.WriteFile("activities.json", bad, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure := s.LoadFailure(); failure == nil || failure.Quarantine != "" || failure.File != "activities.json" {
		t.Fatalf("load failure not reported: %+v", failure)
	}
	assertFile(t, root, "activities.json", bad)
	startOn(t, root)
}
