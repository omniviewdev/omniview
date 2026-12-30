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
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

const (
	// Service is the crash service name of the host (plans/05 section 2.6).
	Service = "omniview"

	// modulePrefix marks a function of the host's own module as in-app for fingerprints and reports.
	modulePrefix = "github.com/omniviewdev/omniview/"

	// pluginsDir holds the sessions of the plugins, one directory per plugin, inside the host's crash directory.
	pluginsDir = "plugins"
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
		InApp:          inApp,
	})
}

func inApp(function string) bool { return strings.HasPrefix(function, modulePrefix) }

// Emit records, at collection time, each report as a crash.collected event, and an unclean exit also as an app.unclean_exit event, on
// log. Both carry the kind, the exit class and the fingerprint, and nothing else of the report. An event is an error-level log
// record that the host's event core turns into an OTel log record in the hub (internal/telemetry/eventcore.go): unlike a span it
// is never sampled, so a launch that finds several crashes stores each. Nil log records nothing.
func Emit(log logging.Logger, reports []*crash.Report) {
	if log == nil {
		return
	}
	// A crash happened in another process. Link the events to this launch's
	// recovery work, not to a made-up trace of the process that died.
	var ctx context.Context
	for _, r := range reports {
		if r == nil {
			continue
		}
		if ctx == nil {
			var span trace.Span
			ctx, span = otel.Tracer("omniview.crashcapture").Start(context.Background(), telemetrykeys.SpanAppStartupPhase,
				trace.WithAttributes(telemetrykeys.AttrStartupPhase.String(telemetrykeys.StartupPhaseCrashRecovery)))
			defer span.End()
		}
		o := outcomeOf(r)
		if r.Kind == crash.KindUncleanExit {
			log.Errorw(ctx, "unclean exit", o.fields(telemetrykeys.EventAppUncleanExit)...)
		}
		log.Errorw(ctx, "crash collected", o.fields(telemetrykeys.EventCrashCollected)...)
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

// Outcome is what one plugin crash report says, and nothing else of it.
type Outcome struct {
	Kind        string // registry enum omniview.crash.kind
	ExitClass   string
	Fingerprint string
}

// Attributes are the span attributes of the outcome.
func (o Outcome) Attributes() []attribute.KeyValue {
	return []attribute.KeyValue{
		telemetrykeys.AttrCrashKind.String(o.Kind),
		telemetrykeys.AttrExitClass.String(o.ExitClass),
		telemetrykeys.AttrCrashFingerprint.String(o.Fingerprint),
	}
}

// fields are the log fields of the outcome as the event named event: the event name, then the declared attributes of the event.
func (o Outcome) fields(event string, extra ...any) []any {
	return append([]any{
		string(telemetrykeys.AttrEvent), event,
		string(telemetrykeys.AttrCrashKind), o.Kind,
		string(telemetrykeys.AttrExitClass), o.ExitClass,
		string(telemetrykeys.AttrCrashFingerprint), o.Fingerprint,
	}, extra...)
}

// LogPluginCrash records a plugin's crash report found beyond the crash the host is handling, as a plugin.crash.collected event on log.
func LogPluginCrash(log logging.Logger, pluginID string, o Outcome) {
	if log == nil {
		return
	}
	log.Errorw(context.Background(), "plugin crash collected",
		o.fields(telemetrykeys.EventPluginCrashCollected, string(telemetrykeys.AttrPluginIDSnake), pluginID)...)
}

func outcomeOf(r *crash.Report) Outcome {
	return Outcome{Kind: kindValue(r.Kind), ExitClass: r.ExitClass, Fingerprint: r.Fingerprint}
}

// Root is the directory of the host's crash sessions inside the state directory.
func Root(stateDir string) string { return filepath.Join(stateDir, "telemetry", "crashes") }

// LedgerPath is the ledger file, shared by the host and its plugins: session ids are random, so one list serves all.
func LedgerPath(stateDir string) string {
	return filepath.Join(stateDir, "telemetry", "crashes.emitted")
}

// PluginDir is where the plugin's sessions go, <Root>/plugins/<id>. It creates the directory (0700). An id that is not one
// path element is refused.
func PluginDir(stateDir, pluginID string) (string, error) {
	if pluginID == "" || pluginID == "." || pluginID == ".." || strings.ContainsAny(pluginID, `/\`+"\x00") {
		return "", errors.New("crashcapture: invalid plugin id")
	}
	dir := filepath.Join(Root(stateDir), pluginsDir, pluginID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// ledgerMu orders every read-modify-write of the ledger, in this process: the start-up pass and the crash of a plugin may meet.
var ledgerMu sync.Mutex //nolint:gochecknoglobals // the ledger is one file per process; its lock is process-wide

// ClaimPlugin collects the reports in the dir of a plugin whose process has ended, and claims each one not recorded yet: it is
// put in the ledger, so that no other path records it. The tail of the plugin's stderr fills in a missing fatal message
// (it is not kept). The claimed reports come back oldest first; the caller records them. A plugin without a report (an
// older SDK, a kill) gives none.
func ClaimPlugin(stateDir, pluginID, stderrTail string) ([]Outcome, error) {
	dir, err := PluginDir(stateDir, pluginID)
	if err != nil {
		return nil, err
	}
	reports, collectErr := Collect(dir, "")
	ledgerMu.Lock()
	defer ledgerMu.Unlock()
	ledger := LedgerPath(stateDir)
	done := readLedger(ledger)
	var out []Outcome
	ids := slices.Clone(done)
	for _, r := range reports {
		if r == nil || slices.Contains(done, r.SessionID) {
			continue
		}
		r.AttachStderrTail(stderrTail, nil)
		out = append(out, outcomeOf(r))
		ids = append(ids, r.SessionID)
	}
	if len(out) == 0 {
		return nil, collectErr
	}
	slices.Sort(ids)
	return out, errors.Join(collectErr, writeLedger(ledger, ids))
}

// DiscardPlugin removes the unclean-exit sessions of a plugin the host has stopped itself (shutdown, restart, uninstall), once its
// process has ended. The plugin's SDK closes its session only when its server returns normally, so a plugin the host had to
// kill leaves a marker with no crash text: that is not a crash. A session with crash text stays for the next start.
func DiscardPlugin(stateDir, pluginID string) error {
	dir, err := PluginDir(stateDir, pluginID)
	if err != nil {
		return err
	}
	reports, err := Collect(dir, "")
	return errors.Join(err, removeUnclean(dir, reports))
}

// DiscardLatestUnclean removes the latest earlier session in dir when it is an unclean exit with no crash text that started after since: the
// caller knows that this session ended normally. A session before it, and any crash, stays.
func DiscardLatestUnclean(dir, currentSession string, since time.Time) error {
	reports, err := Collect(dir, currentSession)
	var latest *crash.Report
	for _, r := range reports {
		if r != nil && (latest == nil || r.StartTime.After(latest.StartTime)) {
			latest = r
		}
	}
	if latest == nil || !latest.StartTime.After(since) {
		return err
	}
	return errors.Join(err, removeUnclean(dir, []*crash.Report{latest}))
}

// removeUnclean removes the sessions of the reports that are an unclean exit with no crash text, and returns the others.
func removeUnclean(dir string, reports []*crash.Report) error {
	var errs []error
	for _, r := range reports {
		if r != nil && r.Kind == crash.KindUncleanExit {
			errs = append(errs, crash.Remove(dir, r.SessionID))
		}
	}
	return errors.Join(errs...)
}

// Process collects the reports of the host (in dir, the Root) and of the plugins (in dir/plugins/<id>; their unclean exits are removed, not recorded) and records each one
// once, however many starts find it: a report stays on disk until something removes it, and Collect returns it every time.
// The ids already recorded are kept in the ledger file, which must lie outside dir (Collect may treat an unknown file there
// as a leftover). After a run the ledger holds only the ids of reports still on disk, so it stays within the SDK's caps. A
// missing or unreadable ledger means nothing was recorded yet. A host report is a crash.collected event, a plugin report a
// plugin.crash.collected event. Nil log records nothing and leaves the ledger alone.
func Process(dir, ledger, currentSession string, log logging.Logger) error {
	reports, err := Collect(dir, currentSession)
	// A plugin session with no crash text is a plugin the host killed or lost with itself, not a crash of the plugin.
	plugins, pluginErr := collectPlugins(dir, log != nil)
	err = errors.Join(err, pluginErr)
	if log == nil {
		return err
	}
	ledgerMu.Lock()
	defer ledgerMu.Unlock()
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
	Emit(log, fresh)
	for _, p := range plugins {
		for _, r := range p.reports {
			ids = append(ids, r.SessionID)
			if !slices.Contains(done, r.SessionID) {
				LogPluginCrash(log, p.id, outcomeOf(r))
			}
		}
	}
	slices.Sort(ids)
	if err != nil || slices.Equal(ids, done) {
		return err
	}
	return writeLedger(ledger, ids)
}

// pluginReports are the crash reports in the dir of one plugin.
type pluginReports struct {
	id      string
	reports []*crash.Report
}

// collectPlugins reads the reports of every plugin under dir/plugins. Unclean exits are never returned; with removeUncleanSessions they are removed from disk.
func collectPlugins(dir string, removeUncleanSessions bool) ([]pluginReports, error) {
	var (
		plugins []pluginReports
		err     error
	)
	entries, readErr := os.ReadDir(filepath.Join(dir, pluginsDir))
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		err = readErr
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pdir := filepath.Join(dir, pluginsDir, e.Name())
		rs, pluginErr := Collect(pdir, "")
		err = errors.Join(err, pluginErr)
		if removeUncleanSessions {
			err = errors.Join(err, removeUnclean(pdir, rs))
		}
		rs = slices.DeleteFunc(rs, func(r *crash.Report) bool { return r == nil || r.Kind == crash.KindUncleanExit })
		plugins = append(plugins, pluginReports{id: e.Name(), reports: rs})
	}
	return plugins, err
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
