//go:build !darwin || !cgo || production || server

package main

import (
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var wkperfInspectorUnsupported sync.Once

func startWKPerfInspector(_ *application.WebviewWindow, _ string, _ bool) {
	wkperfInspectorUnsupported.Do(func() {
		fmt.Fprintln(os.Stderr, "wkperf inspector: requires a macOS desktop development build with cgo")
	})
}

func stopWKPerfInspector() {}

func shutdownWKPerfInspector() {}
