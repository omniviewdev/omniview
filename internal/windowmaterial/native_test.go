//go:build darwin && !ios && !server && cgo && !purego

package windowmaterial

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exercise actual toolkit objects without opening the user's application or
// changing a desktop preference. This is a hierarchy test, not a pixel capture.
func TestNativeGlassLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: compiles a native fixture and initializes a real webview")
	}
	binary := filepath.Join(t.TempDir(), "material-lifecycle")
	build := exec.CommandContext(t.Context(), "xcrun", "clang", "-fobjc-arc", "-fblocks", "-mmacosx-version-min=13.0", "-framework", "AppKit", "-framework", "WebKit", "native_darwin.m", "testdata/lifecycle_darwin.m", "-o", binary)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile native lifecycle fixture: %v\n%s", err, output)
	}
	if output, err := exec.CommandContext(t.Context(), binary).CombinedOutput(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) && status.ExitCode() == 77 {
			t.Skip("no graphical display available")
		}
		t.Fatalf("native lifecycle: %v\n%s", err, output)
	}
}
