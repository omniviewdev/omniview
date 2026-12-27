//go:build !server

package main

import (
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const wmEndSession = 0x0016

// installQuitGate tells the end of the Windows session, which Wails turns into a quit, from a person's: Windows ends the process as soon as
// the message is answered.
func installQuitGate(options *application.Options) *quitGate {
	gate := newQuitGate(options.ShouldQuit)
	gate.takeSignals(options)
	var sessionEnds atomic.Bool
	options.Windows.WndProcInterceptor = func(_ uintptr, msg uint32, wParam, _ uintptr) (uintptr, bool) {
		if msg == wmEndSession && wParam != 0 {
			sessionEnds.Store(true)
		}
		return 0, false
	}
	options.ShouldQuit = func() bool { return gate.shouldQuit(sessionEnds.Load()) }
	return gate
}
