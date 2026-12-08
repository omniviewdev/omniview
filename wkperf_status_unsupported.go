//go:build !wkperf

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

// startWKPerfStatus does nothing: a build without the wkperf tag has no recorder to tell the windows of.
func startWKPerfStatus(*application.App, *wkperf.Recorder) {}
