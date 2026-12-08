//go:build !darwin || !cgo || !wkperf || production || server

package main

import (
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

// wkperfInspectorUnsupported limits the warning to once per process.
//
//nolint:gochecknoglobals // Process-wide state of a once-only warning.
var wkperfInspectorUnsupported sync.Once

func startWKPerfInspector(_ *application.WebviewWindow, _ string, _ bool, _ *wkperf.Recorder) {
	wkperfInspectorUnsupported.Do(func() {
		fmt.Fprintln(os.Stderr, "wkperf inspector: requires a macOS desktop development build with cgo and the wkperf tag")
	})
}

func stopWKPerfInspector() {}

func shutdownWKPerfInspector() {}
