//go:build linux && !android && !server && cgo && !purego && !gtk3

package windowmaterial

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The window of a real toolkit, before WebKit has drawn anything.
func TestWebViewShowsThePagesColorFirst(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: compiles a native fixture and initializes a real webview")
	}
	flags, err := exec.CommandContext(t.Context(), "pkg-config", "--cflags", "--libs", "gtk4", "webkitgtk-6.0").Output()
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "backing")
	args := append([]string{"native_linux.c", "testdata/backing_linux.c", "-o", binary}, strings.Fields(string(flags))...)
	if output, buildErr := exec.CommandContext(t.Context(), "cc", args...).CombinedOutput(); buildErr != nil {
		t.Fatalf("compile the fixture: %v\n%s", buildErr, output)
	}
	if output, runErr := exec.CommandContext(t.Context(), binary).CombinedOutput(); runErr != nil {
		var status *exec.ExitError
		if errors.As(runErr, &status) && status.ExitCode() == 77 {
			t.Skip("no graphical display available")
		}
		t.Fatalf("the first frame: %v\n%s", runErr, output)
	}
}
