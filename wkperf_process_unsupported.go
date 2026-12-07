//go:build !darwin || !cgo || production || server

package main

import (
	"github.com/omniviewdev/omniview/internal/wkperf"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func startWKPerfProcessSampling(_ *application.WebviewWindow, _ *wkperf.Recorder) func() {
	return func() {}
}
