package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUpdateTargetInASyncedFolder(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "Omniview.app")
	if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(bundle, "com.apple.fileprovider.fpfs#P", []byte{1}, 0); err != nil {
		t.Fatal(err)
	}
	got := updateTargetProblem(filepath.Join(bundle, "Contents", "MacOS", "Omniview"), "darwin", directoryIsWritable)
	if !strings.Contains(got, "iCloud syncs") {
		t.Fatalf("synced bundle: %q", got)
	}
}
