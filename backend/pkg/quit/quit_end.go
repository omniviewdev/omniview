package quit

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
)

// diagnosticsCloseLimit bounds the close of the diagnostics at quit. Telemetry that has not left by then is dropped.
const diagnosticsCloseLimit = time.Second

// End is what follows the last service of an orderly quit. Wails runs it as PostShutdown, the last step of its shutdown on every platform. A defer in
// main, or code after app.Run, is too late: on macOS AppKit ends the process inside app.Run ([NSApp terminate:] calls exit). Nil fields do nothing.
type End struct {
	once sync.Once
	// CloseMarker says that the session ended well. Every service has stopped by then, so what fails after it, a crash included, is not reported.
	CloseMarker func()
	// CloseDiagnostics runs for at most diagnosticsCloseLimit.
	CloseDiagnostics func()
	// Confirm tells the workspace supervisor, which may then end the process.
	Confirm func()
}

// InstallEnd has Wails end the quit with the close of capture's marker. Call it before application.New, which copies the options.
func InstallEnd(options *application.Options, capture *crashcapture.Capture) *End {
	end := &End{once: sync.Once{}, CloseDiagnostics: nil, Confirm: nil, CloseMarker: func() {
		// The logger's outputs have closed with the telemetry service. The class only: the text of a file error names a path.
		if err := capture.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "crash capture did not close cleanly:", telemetryutil.ErrorClass(err))
		}
	}}
	options.PostShutdown = end.Run
	return end
}

// Run runs the steps, once.
func (q *End) Run() {
	q.once.Do(func() {
		if q.CloseMarker != nil {
			q.CloseMarker()
		}
		if q.CloseDiagnostics != nil {
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				q.CloseDiagnostics()
			}()
			select {
			case <-closed:
			case <-time.After(diagnosticsCloseLimit):
			}
		}
		if q.Confirm != nil {
			q.Confirm()
		}
	})
}
