package devcompose

import (
	"os"
	"runtime"
	"testing"
)

// symlink makes the link that a test needs. Windows lets an account make one only with a privilege (or its developer mode): there the test is skipped,
// and anywhere else a failure is a failure.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links need a privilege on Windows: %v", err)
		}
		t.Fatal(err)
	}
}
