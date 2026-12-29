//go:build !darwin || !cgo || !wkperf || production || server

package wkperf

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

func RegisterPresentation(*application.App, *application.WebviewWindow, *Recorder) {}
