//go:build !darwin || !cgo || !wkperf || production || server

package wkperf

import (
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// wkperfInspectorUnsupported limits the warning to once per process.
//
//nolint:gochecknoglobals // Process-wide state of a once-only warning.
var wkperfInspectorUnsupported sync.Once

func StartInspector(_ *application.WebviewWindow, _ string, _ bool, _ *Recorder) {
	wkperfInspectorUnsupported.Do(func() {
		fmt.Fprintln(os.Stderr, "wkperf inspector: requires a macOS desktop development build with cgo and the wkperf tag")
	})
}

func StopInspector() {}

func ShutdownInspector() {}
