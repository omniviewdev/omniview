//go:build wkperf

// Package wkperf provides opt-in, session-local evidence for native profiling.
package wkperf

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/perf"
)

const maxPayload = 1 << 20

//go:embed boot.js
var bootScript string

// pageStatus is what the page is told of the recorder, for the window's profiling indicator: where the trace is written and where the profiling listener is, never the token that opens it.
type pageStatus struct {
	Trace    string `json:"trace"`
	Listener string `json:"listener"`
}

// BootScript is the trusted inline source to insert before frontend scripts: the probe, with the recorder's status as the page may know it.
func (r *Recorder) BootScript(inspectorRequested bool) string {
	status, _ := json.Marshal(pageStatus{Trace: r.tracePath, Listener: r.listenerURL}) // Two strings cannot fail; JSON's HTML escaping keeps a path from ending the script.
	return "<script>" + bootScript + "(" + strconv.FormatBool(inspectorRequested) + "," + string(status) + ");</script>"
}

type ClockReading struct {
	TS    int64  `json:"ts"`
	Clock string `json:"clock"`
	Unit  string `json:"unit"`
	PID   int    `json:"pid"`
}

type hostEvent struct {
	ClockReading
	Stage  string `json:"stage"`
	Phase  string `json:"phase"`
	Tx     string `json:"tx,omitempty"`
	Detail any    `json:"detail,omitempty"`
}

type processEvidence struct {
	ParentPID   int                            `json:"parentPID"`
	Identity    *devsession.ProcessObservation `json:"identity,omitempty"`
	Error       string                         `json:"error,omitempty"`
	Attribution string                         `json:"attribution"`
}

type Recorder struct {
	zero        time.Time
	pid         int
	file        *os.File
	encoder     *json.Encoder
	mu          sync.Mutex
	writeErr    error
	stats       traceStats
	server      *http.Server
	tracePath   string
	listenerURL string
	readyPath   string
	readyFile   os.FileInfo
	captures    captures
	live        liveState
	// closed ends when the recorder closes, to stop what is published.
	closed chan struct{}
	// revealer shows the trace in the file manager; absent, the platform's own.
	revealer *reveal.Revealer
}

// Start starts nothing if neither opt-in path is set.
func Start(tracePath, readyPath string) (*Recorder, error) {
	if tracePath == "" && readyPath == "" {
		return nil, nil //nolint:nilnil // The nil Recorder is the disabled one: every method of it does nothing.
	}
	zero := time.Now()
	if !filepath.IsAbs(tracePath) || (readyPath != "" && (!filepath.IsAbs(readyPath) || filepath.Clean(readyPath) == filepath.Clean(tracePath))) {
		return nil, errors.New("OMNIVIEW_WKPERF_TRACE must be absolute; OMNIVIEW_WKPERF_READY, if set, must be absolute and distinct")
	}
	file, err := os.OpenFile(tracePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	r := &Recorder{zero: zero, pid: os.Getpid(), file: file, tracePath: tracePath, closed: make(chan struct{})}
	r.encoder = json.NewEncoder(countingWriter{w: file, n: &r.stats.bytes})
	r.emit(hostEvent{ClockReading: r.clockAt(zero), Stage: "host.main.entry", Phase: "mark"})
	r.emit(hostEvent{ClockReading: r.clockAt(time.Now()), Stage: "process.host", Phase: "mark", Detail: r.process()})
	if readyPath != "" {
		if err := r.listen(readyPath); err != nil {
			r.Close()
			return nil, err
		}
	}
	return r, nil
}

func (r *Recorder) clockAt(now time.Time) ClockReading {
	return ClockReading{TS: now.Sub(r.zero).Nanoseconds(), Clock: "go.process_monotonic", Unit: "ns", PID: r.pid}
}

func (r *Recorder) process() processEvidence {
	result := processEvidence{ParentPID: os.Getppid(), Attribution: "host-self; webcontent/gpu unverified"}
	identity, err := devsession.ObserveProcess(r.pid)
	if err != nil {
		result.Error = err.Error()
	} else {
		result.Identity = &identity
	}
	return result
}

func (r *Recorder) write(records ...any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return os.ErrClosed
	}
	for _, record := range records {
		if r.writeErr != nil {
			break
		}
		if r.writeErr = r.encoder.Encode(record); r.writeErr == nil {
			r.stats.account(record)
		}
	}
	return r.writeErr
}

func (r *Recorder) emit(record hostEvent) {
	if err := r.write(record); err != nil && !errors.Is(err, os.ErrClosed) {
		fmt.Fprintln(os.Stderr, "wkperf trace:", err)
	}
}

// Mark records a host observation. A nil recorder is disabled.
func (r *Recorder) Mark(stage string) {
	r.MarkDetail(stage, nil)
}

// MarkDetail records host metadata, never browser payloads. The checkpoint also goes to the
// always-on startup marks.
func (r *Recorder) MarkDetail(stage string, detail any) {
	perf.Mark(stage)
	if r != nil {
		r.emit(hostEvent{ClockReading: r.clockAt(time.Now()), Stage: stage, Phase: "mark", Detail: detail})
	}
}

// MarkDetailAt records metadata using the local monotonic time of observation. The checkpoint
// also goes to the always-on startup marks.
func (r *Recorder) MarkDetailAt(stage string, at time.Time, detail any) {
	perf.MarkAt(stage, at)
	if r != nil {
		r.emit(hostEvent{ClockReading: r.clockAt(at), Stage: stage, Phase: "mark", Detail: detail})
	}
}

type requestProbeKey struct{}

type requestProbe struct {
	entry ClockReading
	echo  [2]hostEvent
}

// Middleware observes the Wails HTTP handler without reading request bodies or
// wrapping the response writer. Only a matching profiling binding emits rows.
func (r *Recorder) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/wails/runtime" {
			next.ServeHTTP(w, req)
			return
		}
		probe := requestProbe{entry: r.clockAt(time.Now())}
		next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), requestProbeKey{}, &probe)))
		exit := r.clockAt(time.Now())
		if tx := probe.echo[0].Tx; tx != "" {
			if err := r.write(
				hostEvent{ClockReading: probe.entry, Stage: "bridge.go.http", Phase: "begin", Tx: tx},
				probe.echo[0],
				probe.echo[1],
				hostEvent{ClockReading: exit, Stage: "bridge.go.http", Phase: "end", Tx: tx},
			); err != nil && !errors.Is(err, os.ErrClosed) {
				fmt.Fprintln(os.Stderr, "wkperf trace:", err)
			}
		}
	})
}

// Close stops the profiling listener and closes the trace. It is safe to call
// from the application shutdown hook and again if the run loop returns.
func (r *Recorder) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return
	}
	if r.closed != nil {
		close(r.closed)
	}
	if r.server != nil {
		_ = r.server.Close()
	}
	if r.readyFile != nil {
		if current, err := os.Lstat(r.readyPath); err == nil && os.SameFile(current, r.readyFile) {
			_ = os.Remove(r.readyPath)
		}
	}
	_ = r.file.Close()
	r.file = nil
}

func (r *Recorder) listen(readyPath string) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := listener.Addr().String()
	token := rand.Text()
	bearer := []byte("Bearer " + token)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Has("seconds") {
			http.Error(w, "seconds is only supported for CPU and execution trace captures", http.StatusBadRequest)
			return
		}
		pprof.Index(w, req)
	})
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	r.addCaptureHandlers(mux)
	mux.HandleFunc("GET /debug/wkperf/processes", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, processesEvidence{processEvidence: r.process(), Processes: r.processRows()})
	})
	r.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: profileDeliveryBudget, ConnState: r.connState, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Host != addr || req.Header.Get("Origin") != "" || req.Header.Get("Sec-Fetch-Site") != "" {
			http.Error(w, "local profiler clients only", http.StatusForbidden)
			return
		}
		if subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), bearer) != 1 {
			http.Error(w, "invalid profiler capability", http.StatusUnauthorized)
			return
		}
		r.seen(req, time.Now())
		mux.ServeHTTP(w, req)
	})}
	info, err := publishReady(readyPath, readiness{URL: "http://" + addr, PID: r.pid, Token: token})
	if err != nil {
		_ = listener.Close()
		return err
	}
	r.readyPath, r.readyFile, r.listenerURL = readyPath, info, "http://"+addr
	go func() {
		if err := r.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "wkperf listener:", err)
		}
	}()
	return nil
}

type readiness struct {
	URL   string `json:"url"`
	PID   int    `json:"pid"`
	Token string `json:"token"`
}

func publishReady(path string, ready readiness) (os.FileInfo, error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".wkperf-ready-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	info, statErr := file.Stat()
	writeErr := json.NewEncoder(file).Encode(ready)
	if err := errors.Join(statErr, writeErr, file.Close()); err != nil {
		return nil, err
	}
	// Atomically publish complete contents without replacing an existing path.
	return info, os.Link(file.Name(), path)
}

func writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(data)
}

var label = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,80}$`)

// Service is registered only when the profiler is enabled. The audit gateway
// denies it; native app pages already have access to other host services.
type Service struct {
	Recorder *Recorder
}

// ClientEvent contains scalar timing metadata, never call arguments or results.
type ClientEvent struct {
	Stage      string         `json:"stage"`
	Phase      string         `json:"phase"`
	Tx         string         `json:"tx,omitempty"`
	TS         float64        `json:"ts"`
	Document   string         `json:"document"`
	TimeOrigin float64        `json:"timeOrigin"`
	Detail     map[string]any `json:"detail,omitempty"`
}

type clientRecord struct {
	ClientEvent
	Clock string `json:"clock"`
	Unit  string `json:"unit"`
	PID   int    `json:"pid"`
}

// Record persists a batch of already timestamped webview observations.
func (s *Service) Record(events []ClientEvent) error {
	if len(events) > 256 {
		s.Recorder.reject()
		return errors.New("too many wkperf events in batch")
	}
	records := make([]any, 0, len(events))
	for _, event := range events {
		if !label.MatchString(event.Stage) || !label.MatchString(event.Document) || (event.Tx != "" && !label.MatchString(event.Tx)) ||
			(event.Phase != "mark" && event.Phase != "begin" && event.Phase != "end") || event.TS < 0 || event.TimeOrigin <= 0 || len(event.Detail) > 8 {
			s.Recorder.reject()
			return errors.New("invalid wkperf event")
		}
		for key, value := range event.Detail {
			_, numeric := value.(float64)
			anchorClock := event.Stage == "clock.anchor" && ((key == "goClock" && value == "go.process_monotonic") || (key == "goUnit" && value == "ns"))
			if !label.MatchString(key) || (!numeric && !anchorClock) {
				s.Recorder.reject()
				return errors.New("invalid wkperf detail")
			}
		}
		records = append(records, clientRecord{ClientEvent: event, Clock: "js.performance_now", Unit: "ms", PID: s.Recorder.pid})
	}
	return s.Recorder.write(records...)
}

type EchoResult struct {
	ClockReading
	Tx      string `json:"tx"`
	Payload string `json:"payload"`
}

// Echo is a real Wails binding, with a configurable request and response size.
// Payload is synthetic ASCII. Its contents are not written to the trace.
func (s *Service) Echo(ctx context.Context, tx, request string, responseBytes int) (EchoResult, error) {
	entry := s.Recorder.clockAt(time.Now())
	if !label.MatchString(tx) || len(request) > maxPayload || responseBytes < 0 || responseBytes > maxPayload {
		return EchoResult{}, errors.New("invalid wkperf echo arguments")
	}
	result := EchoResult{ClockReading: entry, Tx: tx, Payload: strings.Repeat("x", responseBytes)}
	exit := s.Recorder.clockAt(time.Now())
	detail := struct {
		RequestBytes  int `json:"requestBytes"`
		ResponseBytes int `json:"responseBytes"`
	}{len(request), responseBytes}
	events := [2]hostEvent{
		{ClockReading: entry, Stage: "bridge.go.handler", Phase: "begin", Tx: tx, Detail: detail},
		{ClockReading: exit, Stage: "bridge.go.handler", Phase: "end", Tx: tx},
	}
	if probe, ok := ctx.Value(requestProbeKey{}).(*requestProbe); ok {
		probe.echo = events
		return result, nil
	}
	return result, s.Recorder.write(events[0], events[1])
}

// Service returns the profiling binding for this recorder.
func (r *Recorder) Service() *Service { return &Service{Recorder: r} }
