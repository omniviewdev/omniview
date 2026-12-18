// Package crashcapture is the host's crash capture (plans/05 sections 2.2 and 2.5). Start turns capture on as soon as the
// state directory is known; Collect and Emit read what earlier launches left behind and record it locally. Reports stay on
// disk: nothing here uploads them.
package crashcapture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

const (
	// Service is the crash service name of the host (plans/05 section 2.6).
	Service = "omniview"

	// modulePrefix marks a function of the host's own module as in-app for fingerprints and reports.
	modulePrefix = "github.com/omniviewdev/omniview/"

	tracerName = "github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
)

// ErrNoCapture says crash capture could not start.
var ErrNoCapture = errors.New("crash capture unavailable")

// Capture is a running crash capture. Close it on a clean quit only.
type Capture struct {
	session *crash.Session
}

// Session is the SDK session, whose id is the one Meta carried.
func (c *Capture) Session() *crash.Session { return c.session }

// Close ends the session cleanly: the marker goes, so the next start sees no unclean exit. Nil-safe.
func (c *Capture) Close() error {
	if c == nil || c.session == nil {
		return nil
	}
	return c.session.Close()
}

// Start enables in-process crash capture into dir (file mode): the runtime writes the crash text to <session>.crash. It needs
// no second process; the only loss against a monitor is the "fatal error:" line, which the report infers from the throw site.
// On failure it returns the error wrapped in ErrNoCapture and a nil capture, and the host goes on without capture.
// meta.Service defaults to Service.
func Start(dir string, meta crash.Meta) (*Capture, error) {
	return start(dir, meta, crash.Install)
}

func start(dir string, meta crash.Meta, install func(string, crash.Options) (*crash.Session, error)) (*Capture, error) {
	if meta.Service == "" {
		meta.Service = Service
	}
	s, err := install(dir, crash.Options{Meta: meta}) //nolint:exhaustruct // Traceback keeps the runtime default
	if err != nil {
		return nil, errors.Join(ErrNoCapture, err)
	}
	return &Capture{session: s}, nil
}

// Collect returns the reports of earlier sessions in dir, newest data first as the SDK orders them. It skips the current
// session and sessions of live processes. The SDK's caps apply (20 files, 20 MiB, 30 days). The hub has no scrubber, so
// the reports keep their file names as the kit stores them; they stay on this machine.
func Collect(dir, currentSession string) ([]*crash.Report, error) {
	return crash.Collect(dir, crash.CollectOptions{ //nolint:exhaustruct // the other options take the kit's defaults, caps included
		CurrentSession: currentSession,
		InApp:          func(function string) bool { return strings.HasPrefix(function, modulePrefix) },
	})
}

// Emit records, at collection time, each report as a crash.collected span, and an unclean exit also as app.unclean_exit, on tp. Both carry
// the kind, the exit class and the fingerprint, and nothing else of the report. A crash is an error span, which the hub's
// sampling always keeps: a plain span would be rate-limited, and a launch that finds several crashes would store one. Nil tp records nothing.
func Emit(tp trace.TracerProvider, reports []*crash.Report) {
	if tp == nil {
		return
	}
	tracer := tp.Tracer(tracerName)
	for _, r := range reports {
		if r == nil {
			continue
		}
		attrs := trace.WithAttributes(
			telemetrykeys.AttrCrashKind.String(kindValue(r.Kind)),
			telemetrykeys.AttrExitClass.String(r.ExitClass),
			telemetrykeys.AttrCrashFingerprint.String(r.Fingerprint),
		)
		if r.Kind == crash.KindUncleanExit {
			_, span := tracer.Start(context.Background(), telemetrykeys.SpanAppUncleanExit, attrs)
			span.SetStatus(codes.Error, "")
			span.End()
		}
		_, span := tracer.Start(context.Background(), telemetrykeys.SpanCrashCollected, attrs)
		span.SetStatus(codes.Error, "")
		span.End()
	}
}

// kindValue maps a report's kind to the registry enum omniview.crash.kind.
func kindValue(kind string) string {
	switch kind {
	case crash.KindPanic, crash.KindFatal, crash.KindSignal, crash.KindUncleanExit:
		return kind
	default:
		return crash.KindUnknown
	}
}

// Process collects the reports in dir and records each one once, however many starts find it: a report stays on disk until
// something removes it, and Collect returns it every time. The ids already recorded are kept in the ledger file, which must
// lie outside dir (Collect may treat an unknown file there as a leftover). After a run the ledger holds only the ids of
// reports still on disk, so it stays within the SDK's caps. A missing or unreadable ledger means nothing was recorded yet.
// Nil tp records nothing and leaves the ledger alone.
func Process(dir, ledger, currentSession string, tp trace.TracerProvider) error {
	reports, err := Collect(dir, currentSession)
	if tp == nil {
		return err
	}
	done := readLedger(ledger)
	var fresh []*crash.Report
	ids := make([]string, 0, len(reports))
	for _, r := range reports {
		if r == nil {
			continue
		}
		ids = append(ids, r.SessionID)
		if !slices.Contains(done, r.SessionID) {
			fresh = append(fresh, r)
		}
	}
	Emit(tp, fresh)
	slices.Sort(ids)
	if err != nil || slices.Equal(ids, done) {
		return err
	}
	return writeLedger(ledger, ids)
}

// readLedger returns the recorded session ids, sorted, or nil when the file is missing or not a JSON list of strings.
func readLedger(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ids []string
	if json.Unmarshal(data, &ids) != nil {
		return nil
	}
	slices.Sort(ids)
	return ids
}

// writeLedger replaces the ledger atomically: a synced temp file renamed over the old one.
func writeLedger(path string, ids []string) error {
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return werr
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}
