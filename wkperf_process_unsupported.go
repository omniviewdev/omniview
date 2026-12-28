//go:build !darwin || !cgo || !wkperf || production || server

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

func startWKPerfProcessSampling(_ *application.WebviewWindow, _ *wkperf.Recorder, _ func() []wkperf.PluginProcess) func() {
	return func() {}
}
