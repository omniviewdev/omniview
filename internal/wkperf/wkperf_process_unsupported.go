//go:build !darwin || !cgo || !wkperf || production || server

package wkperf

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

func StartProcessSampling(_ *application.WebviewWindow, _ *Recorder, _ func() []PluginProcess) func() {
	return func() {}
}
