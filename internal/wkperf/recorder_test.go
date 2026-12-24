//go:build wkperf

package wkperf

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOptInAndListener(t *testing.T) {
	disabled, err := Start("", "")
	require.NoError(t, err)
	require.Nil(t, disabled)
	disabled.Mark("noop")

	dir := t.TempDir()
	tracePath, readyPath := filepath.Join(dir, "trace.ndjson"), filepath.Join(dir, "ready.json")
	r, err := Start(tracePath, readyPath)
	require.NoError(t, err)
	t.Cleanup(r.Close)

	for _, path := range []string{tracePath, readyPath} {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		if runtime.GOOS != "windows" {
			require.Equal(t, os.FileMode(0600), info.Mode().Perm())
		}
	}
	data, err := os.ReadFile(readyPath)
	require.NoError(t, err)
	var ready readiness
	require.NoError(t, json.Unmarshal(data, &ready))
	require.Equal(t, os.Getpid(), ready.PID)
	require.NotEmpty(t, ready.Token)
	require.Contains(t, ready.URL, "http://127.0.0.1:")

	client := http.Client{Timeout: 3 * time.Second}
	get := func(path, token, origin, host string) *http.Response {
		t.Helper()
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, ready.URL+path, nil)
		require.NoError(t, reqErr)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", origin)
		if host != "" {
			req.Host = host
		}
		resp, getErr := client.Do(req)
		require.NoError(t, getErr)
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	const clock = "/debug/wkperf/clock"
	require.Equal(t, http.StatusUnauthorized, get(clock, "wrong", "", "").StatusCode)
	require.Equal(t, http.StatusForbidden, get(clock, ready.Token, "https://example.invalid", "").StatusCode)
	require.Equal(t, http.StatusForbidden, get(clock, ready.Token, "", "example.invalid").StatusCode)
	var previous int64
	for range 2 {
		resp := get(clock, ready.Token, "", "")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var read ClockReading
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&read))
		require.Equal(t, "go.process_monotonic", read.Clock)
		require.Equal(t, "ns", read.Unit)
		require.Equal(t, ready.PID, read.PID)
		require.Greater(t, read.TS, previous)
		previous = read.TS
	}
	require.Equal(t, http.StatusOK, get("/debug/wkperf/processes", ready.Token, "", "").StatusCode)
	require.Equal(t, http.StatusOK, get("/debug/pprof/heap", ready.Token, "", "").StatusCode)
	require.Equal(t, http.StatusOK, get("/debug/pprof/goroutine?debug=1", ready.Token, "", "").StatusCode)
	for _, path := range []string{
		"/debug/pprof/heap?seconds=1",
		"/debug/pprof/goroutine?seconds=301",
		"/debug/pprof/profile?seconds=301",
		"/debug/pprof/trace?seconds=301",
	} {
		require.Equal(t, http.StatusBadRequest, get(path, ready.Token, "", "").StatusCode, path)
	}

	r.Close()
	_, err = os.Stat(readyPath)
	require.ErrorIs(t, err, os.ErrNotExist)
}

type stalledCaptureWriter struct {
	*httptest.ResponseRecorder
	conn     net.Conn
	deadline time.Time
}

func (w *stalledCaptureWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	// Keep the real connection stalled, but shorten its deadline for the test.
	return w.conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
}

func (w *stalledCaptureWriter) Write(p []byte) (int, error) {
	return w.conn.Write(p)
}

func TestTimedCaptureUnblocksStalledWriter(t *testing.T) {
	writer, reader := net.Pipe()
	defer writer.Close()
	defer reader.Close()
	w := &stalledCaptureWriter{ResponseRecorder: httptest.NewRecorder(), conn: writer}
	r := Recorder{zero: time.Now()}
	var dst io.Writer
	var writeErr error
	const duration = time.Millisecond
	handler := r.timedCapture("trace", "trace", 1, func(out io.Writer) error {
		require.False(t, w.deadline.IsZero(), "deadline must be set before the profiler starts")
		dst = out
		return nil
	}, func() {
		_, writeErr = dst.Write([]byte("trace"))
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/debug/pprof/trace?seconds=0.001", nil)
	before := time.Now()
	go func() {
		// Bound the test even if the handler stops setting write deadlines.
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
			_ = reader.Close()
		case <-req.Context().Done():
		}
	}()
	handler.ServeHTTP(w, req)
	require.ErrorIs(t, writeErr, os.ErrDeadlineExceeded)
	require.False(t, w.deadline.Before(before.Add(duration+profileDeliveryBudget)))
	require.False(t, w.deadline.After(time.Now().Add(duration+profileDeliveryBudget)))
	_, state := r.captureStates()
	require.False(t, state.Active)
	require.NotNil(t, state.Stop)
}

func TestBridgeTransactionTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.ndjson")
	r, err := Start(path, "")
	require.NoError(t, err)
	t.Cleanup(r.Close)
	svc := Service{Recorder: r}

	const tx = "test-document-1"
	const request = "do-not-write-request-payload"
	var result EchoResult
	handler := r.Middleware(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		result, err = svc.Echo(req.Context(), tx, request, 3)
		require.NoError(t, err)
		writeJSON(w, result)
	}))
	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/wails/runtime", nil))
	require.Equal(t, http.StatusOK, resp.Code)
	require.Equal(t, "xxx", result.Payload)
	require.Equal(t, tx, result.Tx)

	require.NoError(t, svc.Record([]ClientEvent{{Stage: "clock.anchor", Phase: "mark", Tx: tx,
		TS: 2, Document: "test-document", TimeOrigin: 1,
		Detail: map[string]any{"jsSend": 1.0, "jsReceive": 2.0, "goTs": float64(result.TS), "goClock": result.Clock, "goUnit": result.Unit, "timeOrigin": 1.0},
	}}))
	require.Error(t, svc.Record([]ClientEvent{{Stage: "js.mark", Phase: "mark", Tx: tx,
		TS: 2, Document: "test-document", TimeOrigin: 1, Detail: map[string]any{"body": request},
	}}))

	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	scan := bufio.NewScanner(file)
	var stages []string
	var previous int64
	for scan.Scan() {
		require.NotContains(t, scan.Text(), request)
		var row struct {
			Stage string  `json:"stage"`
			Phase string  `json:"phase"`
			Clock string  `json:"clock"`
			Tx    string  `json:"tx"`
			TS    float64 `json:"ts"`
		}
		require.NoError(t, json.Unmarshal(scan.Bytes(), &row))
		if row.Tx != tx {
			continue
		}
		stages = append(stages, row.Stage+"/"+row.Phase)
		if row.Clock == "go.process_monotonic" {
			require.GreaterOrEqual(t, int64(row.TS), previous)
			previous = int64(row.TS)
		}
	}
	require.NoError(t, scan.Err())
	require.Equal(t, []string{"bridge.go.http/begin", "bridge.go.handler/begin", "bridge.go.handler/end", "bridge.go.http/end", "clock.anchor/mark"}, stages)
}

func TestBootScriptTellsThePageWhereTheHostRecordsAndListensButNeverTheToken(t *testing.T) {
	// Two directories whose joined path would end the script if it were written as it is.
	dir := filepath.Join(t.TempDir(), "<", "script><b>")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.Contains(t, dir, "</script>")
	tracePath, readyPath := filepath.Join(dir, "trace.ndjson"), filepath.Join(dir, "ready.json")
	r, err := Start(tracePath, readyPath)
	require.NoError(t, err)
	t.Cleanup(r.Close)
	data, err := os.ReadFile(readyPath)
	require.NoError(t, err)
	var ready readiness
	require.NoError(t, json.Unmarshal(data, &ready))

	script := r.BootScript(true)
	require.Equal(t, 1, strings.Count(script, "</script>"), "only the script's own closing tag")
	require.NotContains(t, script, ready.Token)
	call := script[strings.LastIndex(script, bootScript)+len(bootScript):]
	require.True(t, strings.HasPrefix(call, "(true,"), call)
	var status pageStatus
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(call, "(true,"), ");</script>")), &status))
	require.Equal(t, pageStatus{Trace: tracePath, Listener: ready.URL}, status)

	// With no listener the page is told none, and the Inspector request is the caller's.
	quiet, err := Start(filepath.Join(dir, "quiet.ndjson"), "")
	require.NoError(t, err)
	t.Cleanup(quiet.Close)
	require.Contains(t, quiet.BootScript(false), `(false,{"trace":`)
	require.Contains(t, quiet.BootScript(false), `,"listener":""});</script>`)
}
