package devdisk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBusyMatchesWholePathSegmentsThroughSymlinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"work/sub", "work-2", "wor"} {
		if err = os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink(filepath.Join(root, "work"), filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	// "work-2" sorts between "work" and "work/sub".
	busy := busyMatcher([]string{filepath.Join(root, "work-2"), filepath.Join(root, "work", "sub")}, false)
	for path, want := range map[string]bool{
		"work": true, "work/sub": true, "link": true, "link/sub": true, "wor": false, "work/other": false,
	} {
		if got := busy(filepath.Join(root, path)); got != want {
			t.Errorf("busy(%s) = %t, want %t", path, got, want)
		}
	}
}
