// Package capture takes the slowness capture of plan 05 section 2.8 and plan 06 section 2.7:
// the files that only the running app can produce when a person presses Report slowness. The
// diagnostics bundle builder (internal/telemetry/hub/bundle) takes them with [Service.Capture]
// and writes them as the profiles and flight items; the perf series and the traces come from the
// local store.
//
// Two modes, in order:
//
//   - Retro ("it was slow just now"): on the press, a flight-recorder snapshot of about the last
//     10 s (the stall monitor's on-request snapshot) and a goroutine profile of the host.
//   - Record: a window of [DefaultWindow] in which the host's CPU profile is taken, and the CPU,
//     allocation and goroutine profiles of the plugin behind the active surface when its own
//     profiler is running. Mutex and block profiling of the host are on for the window only and
//     are restored after it. At its end the host's allocation, goroutine, mutex and block
//     profiles are taken and a second flight snapshot.
//
// A part that cannot be taken leaves a note, not a failure: the capture holds the rest.
package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/pprof/profile"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// Settings of a recorded window.
const (
	// DefaultWindow is the length of a recorded window (plan 05 section 2.8). Plan 06 allows up to
	// 60 s; the window of plan 05 is the one the report window offers, and Record can be asked for
	// again.
	DefaultWindow = 10 * time.Second
	// MutexFraction is the sampling of mutex contention during a window: one event in ten.
	MutexFraction = 10
	// BlockRate is the sampling of blocking during a window, in nanoseconds blocked per sample:
	// one sample per 100 µs.
	BlockRate = 100_000
	// retroMaxAge is how old a retro capture may be and still serve as the start of a record
	// capture. An older one is taken again.
	retroMaxAge = 2 * time.Minute
	// pluginSlack is how long past the window a plugin's profile may take to arrive.
	pluginSlack = 5 * time.Second
	// maxPluginProfile bounds the bytes read from a plugin's profiler.
	maxPluginProfile = 32 << 20
)

// Names of the runtime profiles and of the plugin profiler's paths for them.
const (
	profileAllocs    = "allocs"
	profileGoroutine = "goroutine"
)

// Errors.
var (
	// ErrRecording is returned by a request made while a window is recording.
	ErrRecording = errors.New("capture: a recording is in progress")
	// ErrNotRecording is returned when no window is recording and none can be stopped.
	ErrNotRecording = errors.New("capture: no recording in progress")
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("capture: service closed")
	// ErrBusy is returned by [Service.Profile] while another CPU profile of the host runs.
	ErrBusy = errors.New("capture: a CPU profile of the host is already running")
	// ErrNoPluginProfiler is returned by [Service.Profile] when the host has no plugin profiler client.
	ErrNoPluginProfiler = errors.New("capture: this host has no plugin profiler client")
	// ErrPreempted is returned by [Service.AutoHostWindow] when a recording or a CPU profile took the place of the window.
	ErrPreempted = errors.New("capture: an automatic window gave way to a recording")
)

// Flight takes the flight-recorder snapshot of a capture. *stall.Monitor does.
type Flight interface {
	// SnapshotNow writes a snapshot and returns the path of its file.
	SnapshotNow(reason string) (string, error)
}

// PluginProfiler returns the base URL of a plugin's profiler, such as
// http://127.0.0.1:41233/debug/pprof/ (the lifecycle RPC GetProfilingStatus reports it), or an
// error that says why there is none: the plugin does not run, was not started with plugin
// profiling, or has an SDK without the profiling RPC. The error text goes in the capture's notes.
type PluginProfiler func(ctx context.Context, pluginID string) (string, error)

// Options configures a [Service]. Every field may be zero.
type Options struct {
	// Flight takes the flight snapshots; nil takes none, with a note.
	Flight Flight
	// Plugins finds a plugin's profiler; nil records the host only, with a note when a plugin is asked for.
	Plugins PluginProfiler
	// Tracer receives the report.capture span of [Service.ReportCreated]. Nil is a no-op.
	Tracer trace.TracerProvider
	// SessionID is the session the capture belongs to. Empty uses the bundle's default.
	SessionID string
	// Window is the length of a recorded window. Default [DefaultWindow].
	Window time.Duration
	// Client fetches plugin profiles. Default is a client with no timeout of its own: the window bounds it.
	Client *http.Client
	// Now is the clock. Default time.Now.
	Now func() time.Time
}

// State is where the service is.
type State string

// States.
const (
	// StateIdle: no capture was taken yet.
	StateIdle State = "idle"
	// StateRecording: a window is recording.
	StateRecording State = "recording"
	// StateDone: a capture is ready for the bundle builder.
	StateDone State = "done"
)

// Status is the state of the service, as the binding returns it.
type Status struct {
	State State `json:"state"`
	// CaptureID names the capture the bundle will hold; empty when there is none.
	CaptureID string `json:"captureId"`
	// Mode is "retro" or "record"; empty when there is no capture.
	Mode string `json:"mode"`
	// PluginID is the plugin of the recorded window; empty for the host only.
	PluginID string    `json:"pluginId"`
	TakenAt  time.Time `json:"takenAt"`
	// EndsAt is when the recording window ends, while it records.
	EndsAt        time.Time `json:"endsAt"`
	WindowSeconds int       `json:"windowSeconds"`
	// Files names the files the capture holds, such as profiles/host-cpu.
	Files []string `json:"files"`
	// Notes say why a part is absent.
	Notes []string `json:"notes"`
}

// Service takes slowness captures. Its methods are safe for concurrent use; one window records at a time.
type Service struct {
	opts   Options
	tracer trace.Tracer
	// runtimeMu serialises the process-wide profiler settings a window changes.
	runtimeMu sync.Mutex

	mu  sync.Mutex
	cur *bundle.Capture // the latest capture; nil before the first
	// pluginID is the plugin of cur's recorded window.
	pluginID string
	rec      *recording
	closed   bool
	// autoCancel ends the automatic host window in progress (see [Service.AutoHostWindow]); nil when none runs.
	autoCancel context.CancelFunc
	// autoDone is closed when that window has ended and released the profiler; nil when none runs.
	autoDone chan struct{}
	// preempted is set when a recording took the place of that window.
	preempted bool
}

// recording is a window in progress.
type recording struct {
	stop   context.CancelFunc // ends the window now
	done   chan struct{}      // closed when the window's capture is stored
	endsAt time.Time
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Window <= 0 {
		opts.Window = DefaultWindow
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Client == nil {
		opts.Client = &http.Client{}
	}
	var tp trace.TracerProvider = noop.NewTracerProvider()
	if opts.Tracer != nil {
		tp = opts.Tracer
	}
	return &Service{
		opts: opts, tracer: tp.Tracer("github.com/omniviewdev/omniview/internal/telemetry/capture"),
		runtimeMu: sync.Mutex{}, mu: sync.Mutex{}, cur: nil, pluginID: "", rec: nil, closed: false,
	}
}

// Retro takes a retro capture: a flight snapshot and a goroutine profile of the host, taken now.
// It replaces the latest capture. It fails with [ErrRecording] while a window records.
func (s *Service) Retro(_ context.Context) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Status{}, ErrClosed
	}
	if s.rec != nil {
		return Status{}, ErrRecording
	}
	s.cur, s.pluginID = s.retro(), ""
	return s.statusLocked(), nil
}

// retro takes the files of a retro capture.
func (s *Service) retro() *bundle.Capture {
	c := &bundle.Capture{
		ID: "ovc_" + uuid.NewString(), Mode: bundle.CaptureRetro, TakenAt: s.opts.Now().UTC(), Window: 0,
		Profiles: nil, Flight: nil, ProfileNotes: nil, FlightNotes: nil,
	}
	s.addFlight(c, "retro")
	s.addProfile(c, "host-goroutine-retro", profileGoroutine)
	return c
}

// StartRecord starts a window of the service's length and returns at once. It records the host and,
// when pluginID is not empty, the plugin behind the active surface. A retro capture taken in the last
// two minutes is the start of the capture, and a window taken before it is replaced; without one,
// the retro files are taken first. It fails with [ErrRecording] while a window records.
func (s *Service) StartRecord(ctx context.Context, pluginID string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Status{}, ErrClosed
	}
	if s.rec != nil {
		return Status{}, ErrRecording
	}
	// The user's recording wins over an automatic window: that one ends now, and its profiles are not kept,
	// so the recording's host window starts at once and covers the window it advertises.
	if s.autoCancel != nil {
		s.preempted = true
		s.autoCancel()
	}
	base := s.cur
	if base == nil || s.opts.Now().Sub(base.TakenAt) > retroMaxAge {
		base = s.retro()
	}
	// The window's capture starts as a copy of the retro files: the recording adds to it.
	c := &bundle.Capture{
		ID: base.ID, Mode: bundle.CaptureRecord, TakenAt: base.TakenAt, Window: s.opts.Window,
		Flight:       slices.DeleteFunc(slices.Clone(base.Flight), func(f bundle.CaptureFile) bool { return f.Name != "flight-retro" }),
		Profiles:     slices.DeleteFunc(slices.Clone(base.Profiles), func(f bundle.CaptureFile) bool { return f.Name != "host-goroutine-retro" }),
		ProfileNotes: slices.Clone(base.ProfileNotes), FlightNotes: slices.Clone(base.FlightNotes),
	}
	wctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	r := &recording{stop: stop, done: make(chan struct{}), endsAt: s.opts.Now().Add(s.opts.Window)}
	s.rec, s.cur, s.pluginID = r, c, pluginID
	go s.record(wctx, r, c, pluginID)
	return s.statusLocked(), nil
}

// StopRecord ends the window now and returns when its capture is stored. The host's profiles
// cover the time until now; a plugin's CPU profile, which its profiler takes for a fixed time, is
// left out with a note. It fails with [ErrNotRecording] when no window records.
func (s *Service) StopRecord(ctx context.Context) (Status, error) {
	s.mu.Lock()
	r := s.rec
	s.mu.Unlock()
	if r == nil {
		return Status{}, ErrNotRecording
	}
	r.stop()
	select {
	case <-r.done:
	case <-ctx.Done():
		return Status{}, ctx.Err()
	}
	return s.Status(), nil
}

// Status returns where the service is.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

// IdleStatus is the status before the first capture.
func IdleStatus() Status {
	return Status{
		State: StateIdle, CaptureID: "", Mode: "", PluginID: "", TakenAt: time.Time{}, EndsAt: time.Time{},
		WindowSeconds: 0, Files: []string{}, Notes: []string{},
	}
}

func (s *Service) statusLocked() Status {
	st := IdleStatus()
	c := s.cur
	if c == nil {
		return st
	}
	st.State, st.CaptureID, st.Mode, st.PluginID, st.TakenAt = StateDone, c.ID, c.Mode, s.pluginID, c.TakenAt
	st.WindowSeconds = int(c.Window.Seconds())
	if s.rec != nil {
		st.State, st.EndsAt = StateRecording, s.rec.endsAt
	}
	for _, f := range c.Profiles {
		st.Files = append(st.Files, "profiles/"+f.Name)
	}
	for _, f := range c.Flight {
		st.Files = append(st.Files, "flight/"+f.Name)
	}
	st.Notes = append(append(st.Notes, c.ProfileNotes...), c.FlightNotes...)
	return st
}

// Capture returns the latest capture, for [bundle.Options.Capture], or nil when none was taken or
// a window still records. The files are shared, not copied; the bundle builder only reads them.
func (s *Service) Capture() *bundle.Capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec != nil {
		return nil
	}
	return s.cur
}

// Close ends a recording and an automatic window in progress, waits for them and refuses new requests.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	r := s.rec
	cancelAuto, autoDone := s.autoCancel, s.autoDone
	s.mu.Unlock()
	if r != nil {
		r.stop()
		<-r.done
	}
	if cancelAuto != nil {
		cancelAuto()
		<-autoDone
	}
}

// ReportCreated records that a bundle was made from the latest capture: a report.capture span,
// from the capture's start to now, with a report.created event that holds the report id, the
// session id and the ids of the traces with a slow or failed span in the bundle. It is how a
// report opens the matching traces in the local store or Grafana. The report window calls it when
// the person saves or sends the bundle (a rebuild of the preview makes no event).
func (s *Service) ReportCreated(ctx context.Context, b *bundle.Bundle) {
	if b == nil {
		return
	}
	mode := telemetrykeys.ReportModeRetro
	start := b.CreatedAt
	if c := b.Capture; c != nil {
		start = c.TakenAt
		if c.Mode == bundle.CaptureRecord {
			mode = telemetrykeys.ReportModeRecord
		}
	}
	_, span := s.tracer.Start(ctx, telemetrykeys.SpanReportCapture, trace.WithTimestamp(start),
		trace.WithAttributes(telemetrykeys.AttrReportMode.String(mode), telemetrykeys.AttrSessionID.String(b.SessionID)))
	ids := b.TraceIDs
	if len(ids) > bundle.MaxTraceIDs {
		ids = ids[:bundle.MaxTraceIDs]
	}
	span.AddEvent(telemetrykeys.EventReportCreated, trace.WithAttributes(
		telemetrykeys.AttrReportID.String(b.ReportID),
		telemetrykeys.AttrSessionID.String(b.SessionID),
		telemetrykeys.AttrReportMode.String(mode),
		attribute.String(string(telemetrykeys.AttrReportTraceIds), joinIDs(ids)),
	), trace.WithTimestamp(b.CreatedAt))
	span.End(trace.WithTimestamp(b.CreatedAt))
}

func joinIDs(ids []string) string {
	var b bytes.Buffer
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(id)
	}
	return b.String()
}

// record runs a window and stores its capture.
func (s *Service) record(ctx context.Context, r *recording, c *bundle.Capture, pluginID string) {
	defer close(r.done)
	defer r.stop()
	// The plugin's profiler takes its CPU profile for the window's length, from now.
	var plugin sync.WaitGroup
	var pluginFiles []bundle.CaptureFile
	var pluginNotes []string
	if pluginID != "" {
		plugin.Add(1)
		go func() {
			defer plugin.Done()
			pluginFiles, pluginNotes = s.pluginProfiles(ctx, pluginID)
		}()
	}

	files, notes := s.HostWindow(ctx, s.opts.Window)
	host := hostRecord{profiles: files, notes: notes}
	plugin.Wait()
	// The flight snapshot at the end of the window, taken before the capture is changed: the
	// capture is read by Status until then.
	tail := new(bundle.Capture)
	s.addFlight(tail, "record")

	s.mu.Lock()
	defer s.mu.Unlock()
	c.Profiles = append(append(c.Profiles, host.profiles...), pluginFiles...)
	c.ProfileNotes = append(append(c.ProfileNotes, host.notes...), pluginNotes...)
	c.Flight = append(c.Flight, tail.Flight...)
	c.FlightNotes = append(c.FlightNotes, tail.FlightNotes...)
	s.rec = nil
}

// hostRecord is what a window took from the host.
type hostRecord struct {
	profiles []bundle.CaptureFile
	notes    []string
}

// Profile takes one CPU profile of seconds seconds and returns it as pprof bytes: the host's when
// pluginID is empty, else the plugin's, from its own profiler (see [PluginProfiler]). It does not
// touch the latest capture. It fails with [ErrBusy] while a window or another host profile runs,
// and with ctx's error when ctx ends first.
func (s *Service) Profile(ctx context.Context, pluginID string, seconds int) ([]byte, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, ErrClosed
	}
	window := time.Duration(seconds) * time.Second
	if pluginID != "" {
		if s.opts.Plugins == nil {
			return nil, ErrNoPluginProfiler
		}
		base, err := s.opts.Plugins(ctx, pluginID)
		if err != nil {
			return nil, err
		}
		fetchCtx, cancel := context.WithTimeout(ctx, window+pluginSlack)
		defer cancel()
		return s.fetch(fetchCtx, base, "profile?seconds="+strconv.Itoa(seconds))
	}
	if !s.runtimeMu.TryLock() {
		return nil, ErrBusy
	}
	defer s.runtimeMu.Unlock()
	var cpu bytes.Buffer
	if err := pprof.StartCPUProfile(&cpu); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBusy, err)
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	pprof.StopCPUProfile()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return cpu.Bytes(), nil
}

// HostWindow profiles the host for window: CPU for the whole window, mutex (one event in ten) and
// block (one sample per 100 µs) profiling on for it only and restored after it. At the end it
// returns the CPU, allocation, goroutine, mutex and block profiles as host-cpu, host-allocs,
// host-goroutine, host-mutex and host-block, with a note for each that could not be taken. It
// returns early when ctx ends, and it waits while another window or host CPU profile holds the
// process-wide profiler settings. It does not touch the latest capture.
func (s *Service) HostWindow(ctx context.Context, window time.Duration) ([]bundle.CaptureFile, []string) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	return s.hostWindowLocked(ctx, window, false)
}

// AutoHostWindow reports allocation, mutex and block deltas instead of lifetime totals.
// It otherwise follows [Service.HostWindow] for package profwindow. It never waits for the
// profiler settings and never delays a recording: it fails with [ErrBusy] when a recording, a CPU profile or another
// window holds them, and with [ErrPreempted] when a recording starts while it runs; it then returns no profiles.
func (s *Service) AutoHostWindow(ctx context.Context, window time.Duration) ([]bundle.CaptureFile, []string, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, ErrClosed
	}
	if s.rec != nil || !s.runtimeMu.TryLock() {
		s.mu.Unlock()
		return nil, nil, ErrBusy
	}
	wctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.autoCancel, s.autoDone, s.preempted = cancel, done, false
	s.mu.Unlock()
	files, notes := s.hostWindowLocked(wctx, window, true)
	s.mu.Lock()
	preempted := s.preempted
	s.autoCancel, s.autoDone, s.preempted = nil, nil, false
	s.mu.Unlock()
	cancel()
	s.runtimeMu.Unlock()
	close(done)
	if preempted {
		return nil, nil, ErrPreempted
	}
	return files, notes, nil
}

type snapshot struct {
	data []byte
	at   time.Time
}

func takeSnapshot(name string) (snapshot, error) {
	var buf bytes.Buffer
	at := time.Now()
	err := pprof.Lookup(name).WriteTo(&buf, 0)
	return snapshot{data: buf.Bytes(), at: at}, err
}

// Like net/http/pprof's delta handler, subtract matching stacks and retain the
// end timestamp. Use monotonic time for the interval even if the clock changed.
func (start snapshot) delta(end snapshot) ([]byte, error) {
	before, err := profile.ParseData(start.data)
	if err != nil {
		return nil, err
	}
	after, err := profile.ParseData(end.data)
	if err != nil {
		return nil, err
	}
	before.Scale(-1)
	diff, err := profile.Merge([]*profile.Profile{after, before})
	if err != nil {
		return nil, err
	}
	diff.TimeNanos = end.at.UnixNano()
	diff.DurationNanos = end.at.Sub(start.at).Nanoseconds()
	var buf bytes.Buffer
	if err = diff.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type windowPart struct {
	name       string
	start, end snapshot
	err        error
}

func (p *windowPart) finish(automatic bool) ([]byte, error) {
	if p.err != nil {
		return nil, p.err
	}
	if automatic && p.name != profileGoroutine {
		return p.start.delta(p.end)
	}
	return p.end.data, nil
}

// hostWindowLocked is the body of [Service.HostWindow]; the caller holds runtimeMu.
func (s *Service) hostWindowLocked(ctx context.Context, window time.Duration, automatic bool) ([]bundle.CaptureFile, []string) {
	var out hostRecord
	names := [...]string{profileAllocs, profileGoroutine, "mutex", "block"}
	var parts [len(names)]windowPart
	for i, name := range names {
		parts[i].name = name
	}
	if automatic {
		// Baselines count against the same deadline as the plugin's grant.
		deadline := time.Now().Add(window)
		for i := range parts {
			p := &parts[i]
			if p.name != profileGoroutine {
				p.start, p.err = takeSnapshot(p.name)
			}
		}
		window = time.Until(deadline)
	}
	prevMutex := runtime.SetMutexProfileFraction(MutexFraction)
	runtime.SetBlockProfileRate(BlockRate)
	restore := func() {
		runtime.SetMutexProfileFraction(prevMutex)
		runtime.SetBlockProfileRate(0)
	}
	if !automatic {
		defer restore()
	}

	var cpu bytes.Buffer
	cpuErr := pprof.StartCPUProfile(&cpu)
	timer := time.NewTimer(window)
	select {
	case <-timer.C:
	case <-ctx.Done():
		timer.Stop()
	}
	if automatic {
		restore()
	}
	if cpuErr == nil {
		pprof.StopCPUProfile()
		out.profiles = append(out.profiles, bundle.CaptureFile{Name: "host-cpu", Data: cpu.Bytes()})
	} else {
		out.notes = append(out.notes, "host CPU profile: "+cpuErr.Error())
	}
	// Finish every snapshot before parsing any: merging can itself allocate heavily.
	for i := range parts {
		p := &parts[i]
		if p.err == nil {
			p.end, p.err = takeSnapshot(p.name)
		}
	}
	for i := range parts {
		p := &parts[i]
		data, err := p.finish(automatic)
		if err != nil {
			out.notes = append(out.notes, fmt.Sprintf("host %s profile: %v", p.name, err))
			continue
		}
		out.profiles = append(out.profiles, bundle.CaptureFile{Name: "host-" + p.name, Data: data})
	}
	return out.profiles, out.notes
}

// pluginProfiles takes the CPU profile of the window and the allocation and goroutine profiles
// of a plugin from its own profiler.
func (s *Service) pluginProfiles(ctx context.Context, pluginID string) ([]bundle.CaptureFile, []string) {
	label := "plugin " + pluginID
	if s.opts.Plugins == nil {
		return nil, []string{label + ": this host has no plugin profiler client"}
	}
	base, err := s.opts.Plugins(ctx, pluginID)
	if err != nil {
		return nil, []string{label + " profiles: " + err.Error()}
	}
	var (
		files []bundle.CaptureFile
		notes []string
	)
	seconds := int(math.Ceil(s.opts.Window.Seconds()))
	for _, p := range [...]struct{ file, path string }{
		{"cpu", "profile?seconds=" + strconv.Itoa(seconds)}, {profileAllocs, profileAllocs}, {profileGoroutine, profileGoroutine},
	} {
		fetchCtx, cancel := context.WithTimeout(ctx, s.opts.Window+pluginSlack)
		data, fetchErr := s.fetch(fetchCtx, base, p.path)
		cancel()
		switch {
		case fetchErr == nil:
			files = append(files, bundle.CaptureFile{Name: "plugin-" + pluginID + "-" + p.file, Data: data})
		case ctx.Err() != nil && p.file == "cpu":
			notes = append(notes, label+" CPU profile: the recording was stopped before it ended")
		default:
			notes = append(notes, fmt.Sprintf("%s %s profile: %v", label, p.file, fetchErr))
		}
	}
	return files, notes
}

// fetch reads one profile from a plugin's profiler. The profiler accepts a direct loopback request with
// no Origin header only.
func (s *Service) fetch(ctx context.Context, base, path string) ([]byte, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	rel, err := url.Parse(path)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.ResolveReference(rel).String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := s.opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the profiler answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPluginProfile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPluginProfile {
		return nil, errors.New("the profile is larger than the limit")
	}
	return data, nil
}

// addProfile adds a host profile to c, with a note when it cannot be written.
func (s *Service) addProfile(c *bundle.Capture, name, profile string) {
	var buf bytes.Buffer
	if err := pprof.Lookup(profile).WriteTo(&buf, 0); err != nil {
		c.ProfileNotes = append(c.ProfileNotes, fmt.Sprintf("host %s profile: %v", profile, err))
		return
	}
	c.Profiles = append(c.Profiles, bundle.CaptureFile{Name: name, Data: buf.Bytes()})
}

// addFlight adds a flight snapshot to c: reason is "retro" or "record".
func (s *Service) addFlight(c *bundle.Capture, reason string) {
	if s.opts.Flight == nil {
		c.FlightNotes = append(c.FlightNotes, "flight recorder: none in this build")
		return
	}
	path, err := s.opts.Flight.SnapshotNow("report_" + reason)
	if path == "" {
		c.FlightNotes = append(c.FlightNotes, fmt.Sprintf("flight snapshot (%s): %v", reason, err))
		return
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		c.FlightNotes = append(c.FlightNotes, fmt.Sprintf("flight snapshot (%s): %v", reason, readErr))
		return
	}
	c.Flight = append(c.Flight, bundle.CaptureFile{Name: "flight-" + reason, Data: data})
}
