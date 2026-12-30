package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const testPanic = `panic: boom

goroutine 1 [running]:
github.com/omniviewdev/omniview/internal/thing.Do(...)
	/src/internal/thing/thing.go:12 +0x1d
main.main()
	/src/main.go:5 +0x1d
`

type fakeFlight struct {
	path string
	err  error
	mu   sync.Mutex
	n    int
}

func (f *fakeFlight) SnapshotNow(_ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return f.path, f.err
}

type fakeProfiler struct {
	data      []byte
	err       error
	mu        sync.Mutex
	gotPlugin string
	gotSecs   int
}

func (f *fakeProfiler) Profile(_ context.Context, pluginID string, seconds int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotPlugin, f.gotSecs = pluginID, seconds
	return f.data, f.err
}

func (e *telemetryEndpoint) post(t *testing.T, path, body string, mutate func(*http.Request)) telemetryResponse {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.endpoint+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("X-Diagnostics-Generation", e.generation)
	req.Header.Set("Content-Type", "application/json")
	if mutate != nil {
		mutate(req)
	}
	res, err := e.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return telemetryResponse{status: res.StatusCode, header: res.Header, body: data}
}

func toolEndpoint(t *testing.T, level privacy.Level, tools Tools) *telemetryEndpoint {
	t.Helper()
	h := &fakeHub{status: testStatus(level), reader: store.NewReader(t.TempDir())}
	e := startTelemetryEndpoint(t, func() TelemetryHub { return h })
	e.server.SetTools(tools)
	e.server.rateInterval.Store(int64(time.Hour))
	return e
}

func writeCrashSession(t *testing.T, dir, id string, marker bool, text string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(crash.Meta{SessionID: id, Service: crashcapture.Service, AppVersion: "1.0.0", StartTime: time.Now().Add(-time.Hour).UTC(), OS: "linux", Arch: "amd64", PID: 2147483646, Mode: "monitor"})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{id + ".json": string(meta)}
	if marker {
		files[id+".running"] = "2147483646\n"
	}
	if text != "" {
		files[id+".crash"] = text
	}
	for name, data := range files {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestCrashRoutes(t *testing.T) {
	e := toolEndpoint(t, privacy.LevelLocal, Tools{CurrentCrashSession: "current1"})
	dir := crashcapture.Root(e.server.stateRoot)
	writeCrashSession(t, dir, "panicked1", false, testPanic)
	writeCrashSession(t, dir, "unclean1", true, "")
	writeCrashSession(t, dir, "current1", true, "")
	before := dirNames(t, dir)

	list := e.get(t, "/diagnostics/v1/crashes", true)
	var listed struct {
		Crashes []CrashSummary `json:"crashes"`
	}
	if err := json.Unmarshal(list.body, &listed); err != nil || list.status != http.StatusOK || len(listed.Crashes) != 2 {
		t.Fatalf("list: %d %s", list.status, list.body)
	}
	for _, c := range listed.Crashes {
		if c.ID == "current1" || c.Kind == "" || c.ExitClass == "" || c.Service != crashcapture.Service || c.Time.IsZero() {
			t.Fatalf("bad row %+v", c)
		}
		if c.ID == "panicked1" && (c.Fingerprint == "" || c.Kind != crash.KindPanic) {
			t.Fatalf("bad panic row %+v", c)
		}
	}
	if strings.Contains(string(list.body), "boom") || strings.Contains(string(list.body), "raw_scrubbed") {
		t.Fatalf("list carries crash text: %s", list.body)
	}

	checkCrashReports(t, e)
	if after := dirNames(t, dir); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Fatalf("reading changed the crash directory: %v -> %v", before, after)
	}
}

func checkCrashReports(t *testing.T, e *telemetryEndpoint) {
	t.Helper()
	one := e.get(t, "/diagnostics/v1/crashes/panicked1", true)
	var report crash.Report
	if err := json.Unmarshal(one.body, &report); err != nil || one.status != http.StatusOK || report.SessionID != "panicked1" || report.Fingerprint == "" {
		t.Fatalf("report: %d %s", one.status, one.body)
	}
	if report.RawScrubbed != "" || strings.Contains(string(one.body), "raw_scrubbed") {
		t.Fatalf("raw text without raw=1: %s", one.body)
	}
	raw := e.get(t, "/diagnostics/v1/crashes/panicked1?raw=1", true)
	if err := json.Unmarshal(raw.body, &report); err != nil || raw.status != http.StatusOK || !strings.Contains(report.RawScrubbed, "boom") {
		t.Fatalf("raw: %d %s", raw.status, raw.body)
	}
	if res := e.get(t, "/diagnostics/v1/crashes/unclean1?raw=1", true); res.status != http.StatusNotFound || res.errorCode(t) != "raw_unavailable" {
		t.Fatalf("raw of a report without text: %d %s", res.status, res.body)
	}
	if res := e.get(t, "/diagnostics/v1/crashes/nope", true); res.status != http.StatusNotFound || res.errorCode(t) != "not_found" {
		t.Fatalf("unknown crash: %d %s", res.status, res.body)
	}
	if res := e.get(t, "/diagnostics/v1/crashes/current1", true); res.status != http.StatusNotFound {
		t.Fatalf("the live session is not served: %d", res.status)
	}
	if res := e.get(t, "/diagnostics/v1/crashes/..%2Fx", true); res.status != http.StatusBadRequest && res.status != http.StatusNotFound {
		t.Fatalf("path id: %d", res.status)
	}
}

func TestFlightRoutes(t *testing.T) {
	e := toolEndpoint(t, privacy.LevelLocal, Tools{})
	dir := e.server.flightDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	older := "flight-20261201T100000.000Z-stall"
	newer := "flight-20261201T110000.000Z-api"
	for id, data := range map[string]string{older: "old-trace", newer: "new-trace-data"} {
		if err := os.WriteFile(filepath.Join(dir, id+".trace"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, junk := range []string{"notes.txt", ".tmp-x", "flight-bad.txt"} {
		if err := os.WriteFile(filepath.Join(dir, junk), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list := e.get(t, "/diagnostics/v1/flight", true)
	var listed struct {
		Snapshots []FlightSnapshotInfo `json:"snapshots"`
	}
	if err := json.Unmarshal(list.body, &listed); err != nil || list.status != http.StatusOK || len(listed.Snapshots) != 2 {
		t.Fatalf("list: %d %s", list.status, list.body)
	}
	if got := listed.Snapshots[0]; got.ID != newer || got.Reason != "api" || got.Bytes != int64(len("new-trace-data")) || !got.Time.Equal(time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("newest row %+v", got)
	}
	file := e.get(t, "/diagnostics/v1/flight/"+older, true)
	if file.status != http.StatusOK || string(file.body) != "old-trace" || file.header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("file: %d %q %v", file.status, file.body, file.header)
	}
	if res := e.get(t, "/diagnostics/v1/flight/flight-missing", true); res.status != http.StatusNotFound || res.errorCode(t) != "not_found" {
		t.Fatalf("missing: %d %s", res.status, res.body)
	}
	if res := e.get(t, "/diagnostics/v1/flight/notes", true); res.status != http.StatusBadRequest {
		t.Fatalf("id without the flight prefix: %d", res.status)
	}
	if res := e.get(t, "/diagnostics/v1/flight/flight-..%2F..%2Fx", true); res.status == http.StatusOK {
		t.Fatalf("traversal served: %s", res.body)
	}

	checkFlightCap(t, e, dir)
}

func checkFlightCap(t *testing.T, e *telemetryEndpoint, dir string) {
	t.Helper()
	// A snapshot over the response cap is refused, not cut.
	big := "flight-20261201T120000.000Z-big"
	f, err := os.Create(filepath.Join(dir, big+".trace"))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(flightFileCap + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if res := e.get(t, "/diagnostics/v1/flight/"+big, true); res.status != http.StatusRequestEntityTooLarge || res.errorCode(t) != "too_large" {
		t.Fatalf("over the cap: %d", res.status)
	}
	empty := toolEndpoint(t, privacy.LevelLocal, Tools{})
	res := empty.get(t, "/diagnostics/v1/flight", true)
	if res.status != http.StatusOK || !strings.Contains(string(res.body), `"snapshots":[]`) {
		t.Fatalf("no directory: %d %s", res.status, res.body)
	}
}

func TestPostFlight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flight-20261201T100000.000Z-api.trace")
	if err := os.WriteFile(path, []byte("trace"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeFlight{path: path}
	e := toolEndpoint(t, privacy.LevelLocal, Tools{Flight: f})
	res := e.post(t, "/diagnostics/v1/flight", "", nil)
	var info FlightSnapshotInfo
	if err := json.Unmarshal(res.body, &info); err != nil || res.status != http.StatusOK || info.ID != "flight-20261201T100000.000Z-api" || info.Reason != "api" || info.Bytes != 5 {
		t.Fatalf("snapshot: %d %s", res.status, res.body)
	}
	if res = e.post(t, "/diagnostics/v1/flight", "{}", nil); res.status != http.StatusTooManyRequests || res.errorCode(t) != "rate_limited" || res.header.Get("Retry-After") == "" {
		t.Fatalf("second request: %d %s", res.status, res.body)
	}
	if f.n != 1 {
		t.Fatalf("the refused request took a snapshot: %d", f.n)
	}

	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{flight.ErrNotRunning, http.StatusConflict, "flight_not_running"},
		{stall.ErrFlightOff, http.StatusConflict, "flight_off"},
		{stall.ErrOnDemandCap, http.StatusTooManyRequests, "rate_limited"},
		{errors.New("disk"), http.StatusInternalServerError, "operation_failed"},
	} {
		failing := toolEndpoint(t, privacy.LevelLocal, Tools{Flight: &fakeFlight{err: c.err}})
		if got := failing.post(t, "/diagnostics/v1/flight", "{}", nil); got.status != c.status || got.errorCode(t) != c.code {
			t.Fatalf("%v: %d %s", c.err, got.status, got.body)
		}
	}
}

func TestPostProfile(t *testing.T) {
	p := &fakeProfiler{data: []byte("pprof-bytes")}
	e := toolEndpoint(t, privacy.LevelLocal, Tools{Profiler: p})
	e.server.rateInterval.Store(int64(time.Nanosecond))
	res := e.post(t, "/diagnostics/v1/profile", `{"target":"host","seconds":3,"type":"cpu"}`, nil)
	if res.status != http.StatusOK || string(res.body) != "pprof-bytes" || res.header.Get("Content-Type") != "application/octet-stream" || p.gotPlugin != "" || p.gotSecs != 3 {
		t.Fatalf("host: %d %q %+v", res.status, res.body, p)
	}
	res = e.post(t, "/diagnostics/v1/profile", `{"target":"plugin:acme.logs"}`, nil)
	if res.status != http.StatusOK || p.gotPlugin != "acme.logs" || p.gotSecs != defaultProfileSeconds {
		t.Fatalf("plugin: %d %s %+v", res.status, res.body, p)
	}
	for _, body := range []string{
		`{"target":"host","seconds":31}`, `{"target":"host","seconds":-1}`, `{"target":"host","type":"heap"}`, `{"target":"plugin:"}`,
		`{"target":"plugin:../x"}`, `{"target":"other"}`, `{}`, `{"target":"host","extra":1}`, `{"target":"host"} {}`, `not json`,
	} {
		if res = e.post(t, "/diagnostics/v1/profile", body, nil); res.status != http.StatusBadRequest || res.errorCode(t) != "invalid_request" {
			t.Fatalf("%s: %d %s", body, res.status, res.body)
		}
	}

	busy := toolEndpoint(t, privacy.LevelLocal, Tools{Profiler: &fakeProfiler{err: capture.ErrBusy}})
	if res = busy.post(t, "/diagnostics/v1/profile", `{"target":"host"}`, nil); res.status != http.StatusConflict || res.errorCode(t) != "busy" {
		t.Fatalf("busy: %d %s", res.status, res.body)
	}
	gone := toolEndpoint(t, privacy.LevelLocal, Tools{Profiler: &fakeProfiler{err: errors.New("plugin acme does not run")}})
	if res = gone.post(t, "/diagnostics/v1/profile", `{"target":"plugin:acme"}`, nil); res.status != http.StatusConflict || res.errorCode(t) != "profile_unavailable" || !strings.Contains(string(res.body), "does not run") {
		t.Fatalf("unavailable: %d %s", res.status, res.body)
	}
}

func TestPostBundle(t *testing.T) {
	state := t.TempDir()
	e := toolEndpoint(t, privacy.LevelLocal, Tools{Bundle: func() bundle.Options {
		return bundle.Options{StateDir: state, Include: []bundle.ItemID{bundle.ItemSystem}, Identity: &bundle.LocalIdentity{}}
	}})
	res := e.post(t, "/diagnostics/v1/bundles", `{"category":"slow","plugin":"acme"}`, nil)
	var out BundleResult
	if err := json.Unmarshal(res.body, &out); err != nil || res.status != http.StatusOK {
		t.Fatalf("bundle: %d %s", res.status, res.body)
	}
	if want := filepath.Join(e.server.stateRoot, "telemetry", "bundles", out.ID+".zip"); out.Path != want || out.Manifest.ReportID != out.ID || out.Manifest.Category != bundle.CategorySlow || out.Bytes <= 0 {
		t.Fatalf("result %+v", out)
	}
	if info, err := os.Stat(out.Path); err != nil || info.Size() != out.Bytes || info.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", info, err)
	}
	for _, body := range []string{`{"category":"nope"}`, `{"plugin":"../x"}`, `{"upload":true}`} {
		other := toolEndpoint(t, privacy.LevelLocal, Tools{Bundle: func() bundle.Options { return bundle.Options{StateDir: state} }})
		if res = other.post(t, "/diagnostics/v1/bundles", body, nil); res.status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", body, res.status, res.body)
		}
	}
	empty := toolEndpoint(t, privacy.LevelLocal, Tools{Bundle: func() bundle.Options {
		return bundle.Options{StateDir: state, Include: []bundle.ItemID{bundle.ItemSystem}, Identity: &bundle.LocalIdentity{}}
	}})
	if res = empty.post(t, "/diagnostics/v1/bundles", "", nil); res.status != http.StatusOK {
		t.Fatalf("empty body: %d %s", res.status, res.body)
	}
}

func TestToolRoutesGuards(t *testing.T) {
	tools := Tools{Flight: &fakeFlight{err: flight.ErrNotRunning}, Profiler: &fakeProfiler{}, Bundle: func() bundle.Options { return bundle.Options{} }}
	e := toolEndpoint(t, privacy.LevelLocal, tools)
	posts := []string{"/diagnostics/v1/flight", "/diagnostics/v1/profile", "/diagnostics/v1/bundles"}
	gets := []string{"/diagnostics/v1/crashes", "/diagnostics/v1/crashes/x", "/diagnostics/v1/flight", "/diagnostics/v1/flight/flight-x"}

	for _, path := range gets {
		if res := e.get(t, path, false); res.status != http.StatusUnauthorized {
			t.Fatalf("GET %s without a token: %d", path, res.status)
		}
	}
	for _, path := range posts {
		checkPostGuards(t, e, path)
	}
	if res := e.post(t, "/diagnostics/v1/spans", "{}", nil); res.status != http.StatusMethodNotAllowed {
		t.Fatalf("POST to a read route: %d", res.status)
	}
	req, err := http.NewRequest(http.MethodDelete, e.endpoint+"/diagnostics/v1/flight", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("X-Diagnostics-Generation", e.generation)
	if res, doErr := e.http.Do(req); doErr != nil || res.StatusCode == http.StatusOK {
		t.Fatalf("DELETE flight: %v %v", res, doErr)
	} else {
		res.Body.Close()
	}
}

func checkPostGuards(t *testing.T, e *telemetryEndpoint, path string) {
	t.Helper()
	{
		if res := e.post(t, path, `{"target":"host"}`, func(r *http.Request) { r.Header.Del("Authorization") }); res.status != http.StatusUnauthorized {
			t.Fatalf("POST %s without a token: %d", path, res.status)
		}
		if res := e.post(t, path, "{}", func(r *http.Request) { r.Header.Set("X-Diagnostics-Generation", "stale") }); res.status != http.StatusConflict {
			t.Fatalf("POST %s with a stale generation: %d", path, res.status)
		}
		if res := e.post(t, path, "{}", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }); res.status != http.StatusForbidden {
			t.Fatalf("POST %s with an origin: %d", path, res.status)
		}
		if res := e.post(t, path, "{}", func(r *http.Request) { r.Host = "evil.example" }); res.status != http.StatusForbidden {
			t.Fatalf("POST %s with a foreign host: %d", path, res.status)
		}
		if res := e.post(t, path, "{}", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); res.status != http.StatusUnsupportedMediaType {
			t.Fatalf("POST %s without JSON content: %d", path, res.status)
		}
		big := `{"target":"host","type":"` + strings.Repeat("a", toolBodyCap) + `"}`
		if res := e.post(t, path, big, nil); res.status != http.StatusRequestEntityTooLarge || res.errorCode(t) != "request_too_large" {
			t.Fatalf("POST %s over the body cap: %d %s", path, res.status, res.body)
		}
	}
}

func TestToolRoutesRateLimitPerRoute(t *testing.T) {
	e := toolEndpoint(t, privacy.LevelLocal, Tools{Flight: &fakeFlight{err: flight.ErrNotRunning}, Profiler: &fakeProfiler{data: []byte("p")}})
	if res := e.post(t, "/diagnostics/v1/flight", "{}", nil); res.status != http.StatusConflict {
		t.Fatalf("first flight: %d %s", res.status, res.body)
	}
	if res := e.post(t, "/diagnostics/v1/flight", "{}", nil); res.status != http.StatusTooManyRequests {
		t.Fatalf("second flight: %d %s", res.status, res.body)
	}
	// Another route has its own slot.
	if res := e.post(t, "/diagnostics/v1/profile", `{"target":"host","seconds":1}`, nil); res.status != http.StatusOK {
		t.Fatalf("profile after flight: %d %s", res.status, res.body)
	}
	// A request refused for its body does not use the slot.
	other := toolEndpoint(t, privacy.LevelLocal, Tools{Profiler: &fakeProfiler{data: []byte("p")}})
	if res := other.post(t, "/diagnostics/v1/profile", `{"target":"x"}`, nil); res.status != http.StatusBadRequest {
		t.Fatalf("bad profile: %d", res.status)
	}
	if res := other.post(t, "/diagnostics/v1/profile", `{"target":"host","seconds":1}`, nil); res.status != http.StatusOK {
		t.Fatalf("profile after a bad one: %d %s", res.status, res.body)
	}
}

func TestToolRoutesAtOffAndWithoutTools(t *testing.T) {
	tools := Tools{Flight: &fakeFlight{}, Profiler: &fakeProfiler{}, Bundle: func() bundle.Options { return bundle.Options{} }}
	off := toolEndpoint(t, privacy.LevelOff, tools)
	for _, path := range []string{"/diagnostics/v1/crashes", "/diagnostics/v1/crashes/x", "/diagnostics/v1/flight", "/diagnostics/v1/flight/flight-x"} {
		if res := off.get(t, path, true); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_off" {
			t.Fatalf("GET %s at off: %d %s", path, res.status, res.body)
		}
	}
	for path, body := range map[string]string{"/diagnostics/v1/flight": "{}", "/diagnostics/v1/profile": `{"target":"host"}`, "/diagnostics/v1/bundles": "{}"} {
		if res := off.post(t, path, body, nil); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_off" {
			t.Fatalf("POST %s at off: %d %s", path, res.status, res.body)
		}
	}
	if res := off.get(t, "/diagnostics/v1/identity", true); res.status != http.StatusOK {
		t.Fatalf("identity at off: %d", res.status)
	}
	if res := off.get(t, "/diagnostics/v1/telemetry/status", true); res.status != http.StatusOK {
		t.Fatalf("status at off: %d", res.status)
	}

	none := startTelemetryEndpoint(t, nil)
	if res := none.get(t, "/diagnostics/v1/crashes", true); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_unavailable" {
		t.Fatalf("crashes without a hub: %d %s", res.status, res.body)
	}
	if res := none.post(t, "/diagnostics/v1/flight", "{}", nil); res.status != http.StatusNotFound || res.errorCode(t) != "telemetry_unavailable" {
		t.Fatalf("flight without a hub: %d %s", res.status, res.body)
	}
	bare := toolEndpoint(t, privacy.LevelLocal, Tools{})
	for path, body := range map[string]string{"/diagnostics/v1/flight": "{}", "/diagnostics/v1/profile": `{"target":"host"}`, "/diagnostics/v1/bundles": "{}"} {
		if res := bare.post(t, path, body, nil); res.status != http.StatusNotFound || res.errorCode(t) != "tool_unavailable" {
			t.Fatalf("POST %s without its tool: %d %s", path, res.status, res.body)
		}
	}
}
