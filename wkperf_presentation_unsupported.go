//go:build !darwin || !cgo || !wkperf || production || server

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/wkperf"
)

func registerWKPerfPresentation(*application.App, *application.WebviewWindow, *wkperf.Recorder) {}
