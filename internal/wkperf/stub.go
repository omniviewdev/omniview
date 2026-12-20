//go:build !wkperf

// Package wkperf provides opt-in, session-local evidence for native profiling.
//
// The recorder, the loopback listener and the profiling binding are compiled
// only into a build made with the `wkperf` tag (task build:wkperf; see
// docs/development-wkperf.md). Every other build carries this inert stand-in,
// so a release or server binary has no profiling listener, binding or boot
// script to switch on, whatever the environment says.
package wkperf

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/omniviewdev/omniview/internal/perf"
)

// Recorder is never created in this build: Start returns nil, and every method
// of a nil Recorder does nothing.
type Recorder struct{}

// Start reports that profiling is unavailable when a control asked for it, and
// starts nothing.
func Start(tracePath, readyPath string) (*Recorder, error) {
	if tracePath != "" || readyPath != "" {
		fmt.Fprintln(os.Stderr, "wkperf: ignored, this build has no profiling support (build with the wkperf tag: task build:wkperf)")
	}
	return nil, nil //nolint:nilnil // The nil Recorder is the disabled one: every method of it does nothing.
}

// Mark keeps the checkpoint in the always-on startup marks and writes nothing else.
func (*Recorder) Mark(stage string) { perf.Mark(stage) }

// MarkDetail keeps the checkpoint in the always-on startup marks; the detail is dropped.
func (*Recorder) MarkDetail(stage string, _ any) { perf.Mark(stage) }

// MarkDetailAt keeps the checkpoint in the always-on startup marks; the detail is dropped.
func (*Recorder) MarkDetailAt(stage string, at time.Time, _ any) { perf.MarkAt(stage, at) }

// BootScript is empty: nothing is injected into the page.
func (*Recorder) BootScript(bool) string { return "" }

// Middleware returns next unchanged.
func (*Recorder) Middleware(next http.Handler) http.Handler { return next }

// Close does nothing.
func (*Recorder) Close() {}

// Service keeps the declared service list compiling. It has no methods, so it
// binds nothing, and a build without the tag never registers it.
type Service struct{}

// Service returns nil: there is no profiling binding to register.
func (*Recorder) Service() *Service { return nil }
