//go:build wkperf

package wkperf

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"runtime/pprof"
	"runtime/trace"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	captureIDHeader       = "X-WKPerf-Capture-ID"
	maxCaptureSeconds     = 300
	profileDeliveryBudget = 5 * time.Second
	// The kinds of a capture the listener starts; the Inspector's is captureWebKit (live.go).
	captureCPU   = "cpu"
	captureTrace = "trace"
)

type captureState struct {
	ID     string        `json:"id"`
	Kind   string        `json:"kind,omitempty"`
	Active bool          `json:"active"`
	Start  *ClockReading `json:"start,omitempty"`
	Stop   *ClockReading `json:"stop,omitempty"`
	// duration is the length that was asked for: the status shows how far a capture is, and the wire format is unchanged.
	duration time.Duration
}

type captures struct {
	mu    sync.Mutex
	cpu   captureState
	trace captureState
	nonce atomic.Uint64
}

func (r *Recorder) addCaptureHandlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /debug/pprof/profile", r.timedCapture(captureCPU, "profile", 30, pprof.StartCPUProfile, pprof.StopCPUProfile))
	mux.HandleFunc("GET /debug/pprof/trace", r.timedCapture(captureTrace, "trace", 1, trace.Start, trace.Stop))
	mux.HandleFunc("GET /debug/wkperf/clock", r.serveClock)
	mux.HandleFunc("GET /debug/wkperf/captures", func(w http.ResponseWriter, _ *http.Request) {
		cpu, execTrace := r.captureStates()
		writeJSON(w, map[string]captureState{"cpu": cpu, "trace": execTrace})
	})
	mux.HandleFunc("GET /debug/wkperf/capture", func(w http.ResponseWriter, req *http.Request) {
		id := req.URL.Query().Get("id")
		cpu, execTrace := r.captureStates()
		switch {
		case id != "" && id == cpu.ID:
			writeJSON(w, cpu)
		case id != "" && id == execTrace.ID:
			writeJSON(w, execTrace)
		default:
			writeJSON(w, captureState{ID: id})
		}
	})
}

func (r *Recorder) serveClock(w http.ResponseWriter, req *http.Request) {
	if !trace.IsEnabled() {
		writeJSON(w, r.clockAt(time.Now()))
		return
	}
	nonce := fmt.Sprintf("%d %d", r.pid, r.captures.nonce.Add(1))
	trace.Log(req.Context(), "wkperf.clock.begin", nonce)
	reading := r.clockAt(time.Now())
	trace.Log(req.Context(), "wkperf.clock.end", nonce+" "+strconv.FormatInt(reading.TS, 10))
	writeJSON(w, reading)
}

func (r *Recorder) captureStates() (captureState, captureState) {
	r.captures.mu.Lock()
	defer r.captures.mu.Unlock()
	return r.captures.cpu, r.captures.trace
}

func (r *Recorder) setCapture(state captureState) {
	r.captures.mu.Lock()
	defer r.captures.mu.Unlock()
	if state.Kind == captureCPU {
		r.captures.cpu = state
	} else {
		r.captures.trace = state
	}
}

// timedCapture uses the standard Go binary capture formats. It records active
// only after Start completes and clears active just before Stop begins.
func (r *Recorder) timedCapture(kind, name string, defaultSeconds float64, start func(io.Writer) error, stop func()) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		id := req.Header.Get(captureIDHeader)
		if id != "" && !label.MatchString(id) {
			http.Error(w, "invalid capture ID", http.StatusBadRequest)
			return
		}
		seconds := defaultSeconds
		if value := req.URL.Query().Get("seconds"); value != "" {
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsNaN(parsed) || parsed <= 0 || parsed > maxCaptureSeconds {
				http.Error(w, fmt.Sprintf("capture seconds must be in (0, %d]", maxCaptureSeconds), http.StatusBadRequest)
				return
			}
			seconds = parsed
		}
		duration := time.Duration(seconds * float64(time.Second))
		// Runtime profilers write while active and may wait on writes during Stop.
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(duration + profileDeliveryBudget)); err != nil {
			http.Error(w, "cannot set capture write deadline", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		if err := start(w); err != nil {
			w.Header().Del("Content-Disposition")
			w.Header().Del("Content-Type")
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		started := r.clockAt(time.Now())
		state := captureState{ID: id, Kind: kind, Active: true, Start: &started, duration: duration}
		r.setCapture(state)
		timer := time.NewTimer(duration)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-req.Context().Done():
		}
		stopped := r.clockAt(time.Now())
		state.Active, state.Stop = false, &stopped
		r.setCapture(state)
		stop()
	}
}
