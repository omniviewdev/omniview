//go:build wkperf

package wkperf

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Wails checks the data of an event whose type is registered, so the recorder's status is told to the windows as the type it is.
//
//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[Status](StatusEvent)
}

// StartStatus tells every window of the recorder's status, for the profiling indicator of its status bar (ui-next/perf): when what the bar draws changes, and once a second while a window shows the detail.
// It stops when the recorder closes.
func StartStatus(app *application.App, perf *Recorder) {
	perf.Publish(func(name string, data any) { app.Event.Emit(name, data) })
}
