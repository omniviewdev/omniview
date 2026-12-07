//go:build !darwin || !cgo || production || server

package main

import (
	"github.com/omniviewdev/omniview/internal/wkperf"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func registerWKPerfPresentation(*application.App, *application.WebviewWindow, *wkperf.Recorder) {}
