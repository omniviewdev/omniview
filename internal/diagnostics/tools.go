package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Limits of the diagnostics tool routes (collection architecture §2.9).
const (
	// toolBodyCap bounds the JSON body of a POST.
	toolBodyCap = 4096
	// toolRateInterval is the least time between two POSTs of one route.
	toolRateInterval = 10 * time.Second
	// maxProfileSeconds bounds a profile request; defaultProfileSeconds is its length when the request names none.
	maxProfileSeconds     = 30
	defaultProfileSeconds = 10
	// flightFileCap bounds a flight snapshot the route serves; the recorder's window is far smaller.
	flightFileCap = telemetryResponseCap
	// maxFlightList bounds the snapshot list.
	maxFlightList = 100
	// writeSlack is how long past a long operation the response may still be written.
	writeSlack = 15 * time.Second
	// bundleBuildTimeout bounds one bundle build.
	bundleBuildTimeout = time.Minute
	flightExt          = ".trace"
	flightPrefix       = "flight-"
	// flightStampLen is the length of the time in a snapshot name, 20060102T150405.000Z.
	flightStampLen = len("20060102T150405.000Z")
)

// Route names of the crash, flight and tool routes.
const (
	routeCrashes    = "crashes"
	routeCrash      = "crash"
	routeFlight     = "flight"
	routeFlightFile = "flight_file"
	routeProfile    = "profile"
	routeBundles    = "bundles"
)

var (
	safeID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	flightIDRe = regexp.MustCompile(`^flight-[A-Za-z0-9._-]{1,200}$`)
)

// FlightSnapshotter writes a flight-recorder snapshot on request. *stall.Monitor does.
type FlightSnapshotter interface {
	SnapshotNow(reason string) (string, error)
}

// Profiler takes a CPU profile of the host (pluginID empty) or of a plugin. *capture.Service does.
type Profiler interface {
	Profile(ctx context.Context, pluginID string, seconds int) ([]byte, error)
}

// Tools are what the POST routes and the crash and flight routes need from the host. Every field may be zero; a route whose
// tool is missing answers 404 tool_unavailable.
type Tools struct {
	Flight   FlightSnapshotter
	Profiler Profiler
	// Bundle returns the options a local bundle is built with (state directory, app, settings, current crash session, latest
	// capture). The route sets the category and the plugin.
	Bundle func() bundle.Options
	// CurrentCrashSession is the live host's own crash session, which the crash routes never list.
	CurrentCrashSession string
}

// SetTools gives the tool routes their host parts. The host calls it once they exist.
func (s *HTTPServer) SetTools(t Tools) {
	if s == nil {
		return
	}
	s.tools.Store(&t)
}

func (s *HTTPServer) toolset() Tools {
	if t := s.tools.Load(); t != nil {
		return *t
	}
	return Tools{Flight: nil, Profiler: nil, Bundle: nil, CurrentCrashSession: ""}
}

// takeSlot admits one request of route per rate interval and reports the wait when it is refused.
func (s *HTTPServer) takeSlot(route string) (time.Duration, bool) {
	interval := time.Duration(s.rateInterval.Load())
	if interval <= 0 {
		interval = toolRateInterval
	}
	now := time.Now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	if last, ok := s.rateLast[route]; ok && now.Sub(last) < interval {
		return interval - now.Sub(last), false
	}
	if s.rateLast == nil {
		s.rateLast = map[string]time.Time{}
	}
	s.rateLast[route] = now
	return 0, true
}

// CrashSummary is one row of /diagnostics/v1/crashes. It carries no crash text.
type CrashSummary struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	ExitClass   string    `json:"exit_class"`
	Fingerprint string    `json:"fingerprint"`
	Service     string    `json:"service"`
	PluginID    string    `json:"plugin_id,omitempty"`
	Time        time.Time `json:"time"`
}

// FlightSnapshotInfo is one row of /diagnostics/v1/flight.
type FlightSnapshotInfo struct {
	ID     string    `json:"id"`
	Reason string    `json:"reason"`
	Time   time.Time `json:"time"`
	Bytes  int64     `json:"bytes"`
}

// BundleResult is the answer of POST /diagnostics/v1/bundles.
type BundleResult struct {
	ID       string          `json:"id"`
	Path     string          `json:"path"`
	Bytes    int64           `json:"bytes"`
	Manifest bundle.Manifest `json:"manifest"`
}

// serveLocal answers the crash and flight reads. The caller has checked the hub and the level.
func (s *HTTPServer) serveLocal(w http.ResponseWriter, r *http.Request, route, arg string) {
	switch route {
	case routeCrashes:
		s.listCrashes(w)
	case routeCrash:
		s.getCrash(w, arg, r.URL.Query().Get("raw") == "1")
	case routeFlight:
		s.listFlight(w)
	case routeFlightFile:
		s.getFlight(w, arg)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *HTTPServer) crashes() ([]*crash.Report, bool) {
	reports, err := crashcapture.Peek(crashcapture.Root(s.stateRoot), s.toolset().CurrentCrashSession)
	return reports, len(reports) > 0 || err == nil
}

func (s *HTTPServer) listCrashes(w http.ResponseWriter) {
	reports, ok := s.crashes()
	if !ok {
		telemetryError(w, http.StatusInternalServerError, "operation_failed", "reading the crash reports failed")
		return
	}
	out := make([]CrashSummary, 0, len(reports))
	for _, r := range reports {
		out = append(out, CrashSummary{ID: r.SessionID, Kind: r.Kind, ExitClass: r.ExitClass, Fingerprint: r.Fingerprint, Service: r.Service, PluginID: r.PluginID, Time: r.EndTime})
	}
	writeJSON(w, map[string]any{"crashes": out})
}

// getCrash answers one report as the kit's Report. Its raw text is the kit's scrubbed text, and only a raw=1 request gets it.
func (s *HTTPServer) getCrash(w http.ResponseWriter, id string, raw bool) {
	if !safeID.MatchString(id) {
		telemetryError(w, http.StatusBadRequest, "invalid_request", "invalid crash report id")
		return
	}
	reports, ok := s.crashes()
	if !ok {
		telemetryError(w, http.StatusInternalServerError, "operation_failed", "reading the crash reports failed")
		return
	}
	i := slices.IndexFunc(reports, func(r *crash.Report) bool { return r.SessionID == id })
	if i < 0 {
		telemetryError(w, http.StatusNotFound, "not_found", "crash report not found")
		return
	}
	report := *reports[i]
	if raw && report.RawScrubbed == "" {
		telemetryError(w, http.StatusNotFound, "raw_unavailable", "this crash report has no scrubbed raw text")
		return
	}
	if !raw {
		report.RawScrubbed = ""
	}
	writeJSON(w, report)
}

func (s *HTTPServer) flightDir() string { return filepath.Join(s.stateRoot, "telemetry", "flight") }

func (s *HTTPServer) listFlight(w http.ResponseWriter) {
	entries, err := os.ReadDir(s.flightDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		telemetryError(w, http.StatusInternalServerError, "operation_failed", "reading the flight snapshots failed")
		return
	}
	out := []FlightSnapshotInfo{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, flightPrefix) || !strings.HasSuffix(name, flightExt) {
			continue
		}
		info, infoErr := e.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, flightInfo(strings.TrimSuffix(name, flightExt), info))
	}
	slices.SortFunc(out, func(a, b FlightSnapshotInfo) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	if len(out) > maxFlightList {
		out = out[:maxFlightList]
	}
	writeJSON(w, map[string]any{"snapshots": out})
}

// flightInfo reads the time and reason out of a snapshot name, flight-<time>-<reason>[-<n>]; the file time stands in for a name it cannot read.
func flightInfo(id string, info fs.FileInfo) FlightSnapshotInfo {
	out := FlightSnapshotInfo{ID: id, Reason: "", Time: info.ModTime().UTC(), Bytes: info.Size()}
	rest := strings.TrimPrefix(id, flightPrefix)
	if len(rest) > flightStampLen {
		if t, err := time.Parse("20060102T150405.000Z", rest[:flightStampLen]); err == nil {
			out.Time = t.UTC()
			out.Reason = strings.TrimPrefix(rest[flightStampLen:], "-")
		}
	}
	return out
}

func (s *HTTPServer) getFlight(w http.ResponseWriter, id string) {
	if !flightIDRe.MatchString(id) {
		telemetryError(w, http.StatusBadRequest, "invalid_request", "invalid flight snapshot id")
		return
	}
	path := filepath.Join(s.flightDir(), id+flightExt)
	info, err := os.Lstat(path) //nolint:gosec // id matches flightIDRe: one path element, no separators
	if err != nil || !info.Mode().IsRegular() {
		telemetryError(w, http.StatusNotFound, "not_found", "flight snapshot not found")
		return
	}
	if info.Size() > flightFileCap {
		telemetryError(w, http.StatusRequestEntityTooLarge, "too_large", "the flight snapshot is larger than the response limit")
		return
	}
	f, err := os.Open(path) //nolint:gosec // id matches flightIDRe: one path element, no separators
	if err != nil {
		telemetryError(w, http.StatusNotFound, "not_found", "flight snapshot not found")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+flightExt+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	_, _ = io.Copy(w, io.LimitReader(f, info.Size()))
}

// postRoute names the POST route a path asks for.
func postRoute(path string) (string, bool) {
	rest, versioned := strings.CutPrefix(path, "/diagnostics/v1/")
	if !versioned {
		return "", false
	}
	switch rest {
	case routeFlight, routeProfile, routeBundles:
		return rest, true
	}
	return "", false
}

// decodeBody reads the request's JSON object into v. An empty body leaves v as it was. It answers the error itself and reports false.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Header.Get("Content-Type") != "application/json" {
		telemetryError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "JSON content required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, toolBodyCap)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(v)
	if err == nil && decoder.Decode(new(any)) != io.EOF {
		err = errors.New("trailing data")
	}
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		telemetryError(w, http.StatusRequestEntityTooLarge, "request_too_large", "the request body is larger than 4 KiB")
		return false
	}
	telemetryError(w, http.StatusBadRequest, "invalid_request", "invalid request body")
	return false
}

type profileRequest struct {
	Target  string `json:"target"`
	Seconds int    `json:"seconds"`
	Type    string `json:"type"`
}

type bundleRequest struct {
	Category string `json:"category"`
	Plugin   string `json:"plugin"`
}

// servePost answers the POST tool routes and reports whether the path was one of them. The caller has checked the request's origin,
// token and generation. Like the store routes they answer 404 while there is no hub and at level off.
func (s *HTTPServer) servePost(w http.ResponseWriter, r *http.Request) bool {
	route, ok := postRoute(r.URL.Path)
	if !ok {
		return false
	}
	if !s.storeAvailable(w) {
		return true
	}
	tools := s.toolset()
	var (
		profile profileRequest
		bundleR bundleRequest
		body    any = &struct{}{}
	)
	switch route {
	case routeProfile:
		body = &profile
	case routeBundles:
		body = &bundleR
	}
	if !decodeBody(w, r, body) {
		return true
	}
	var (
		pluginID string
		seconds  int
		category bundle.Category
	)
	switch route {
	case routeProfile:
		var valid bool
		if pluginID, seconds, valid = checkProfile(w, profile); !valid {
			return true
		}
	case routeBundles:
		var err error
		if category, err = bundle.ParseCategory(bundleR.Category); err != nil || (bundleR.Plugin != "" && !safeID.MatchString(bundleR.Plugin)) {
			telemetryError(w, http.StatusBadRequest, "invalid_request", "invalid bundle category or plugin")
			return true
		}
	}
	if tool := map[string]bool{routeFlight: tools.Flight != nil, routeProfile: tools.Profiler != nil, routeBundles: tools.Bundle != nil}[route]; !tool {
		telemetryError(w, http.StatusNotFound, "tool_unavailable", "this host does not provide that tool")
		return true
	}
	if wait, admitted := s.takeSlot(route); !admitted {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		telemetryError(w, http.StatusTooManyRequests, "rate_limited", "one request per 10 seconds for this route")
		return true
	}
	switch route {
	case routeFlight:
		s.postFlight(w, tools)
	case routeProfile:
		s.postProfile(w, r, tools, pluginID, seconds)
	case routeBundles:
		s.postBundle(w, r, tools, category, bundleR.Plugin)
	}
	return true
}

// storeAvailable answers 404 and reports false while there is no hub or the level is off.
func (s *HTTPServer) storeAvailable(w http.ResponseWriter) bool {
	h := s.telemetryHub()
	if h == nil {
		telemetryError(w, http.StatusNotFound, "telemetry_unavailable", "the telemetry hub is not running")
		return false
	}
	if h.Status().Level == privacy.LevelOff {
		telemetryError(w, http.StatusNotFound, "telemetry_off", "telemetry is off, so its local store is not served")
		return false
	}
	return true
}

// checkProfile validates a profile request and returns the plugin id (empty for the host) and the length.
func checkProfile(w http.ResponseWriter, p profileRequest) (string, int, bool) {
	seconds := p.Seconds
	if seconds == 0 {
		seconds = defaultProfileSeconds
	}
	pluginID, isPlugin := strings.CutPrefix(p.Target, "plugin:")
	if !isPlugin {
		pluginID = ""
	}
	validTarget := p.Target == "host" || (isPlugin && safeID.MatchString(pluginID))
	if !validTarget || seconds < 1 || seconds > maxProfileSeconds || (p.Type != "" && p.Type != "cpu") {
		telemetryError(w, http.StatusBadRequest, "invalid_request", `target must be "host" or "plugin:<id>", seconds 1 to 30, type "cpu"`)
		return "", 0, false
	}
	return pluginID, seconds, true
}

func (s *HTTPServer) postFlight(w http.ResponseWriter, tools Tools) {
	path, err := tools.Flight.SnapshotNow("api")
	switch {
	case errors.Is(err, flight.ErrNotRunning):
		telemetryError(w, http.StatusConflict, "flight_not_running", "the flight recorder is not recording")
	case errors.Is(err, stall.ErrFlightOff):
		telemetryError(w, http.StatusConflict, "flight_off", "the flight recorder is turned off")
	case errors.Is(err, stall.ErrOnDemandCap), errors.Is(err, flight.ErrRateLimited):
		telemetryError(w, http.StatusTooManyRequests, "rate_limited", "too many flight snapshots on request")
	case errors.Is(err, flight.ErrBusy):
		telemetryError(w, http.StatusConflict, "busy", "a flight snapshot is already in progress")
	case path == "":
		telemetryError(w, http.StatusInternalServerError, "operation_failed", "taking the flight snapshot failed")
	default:
		info, statErr := os.Stat(path)
		if statErr != nil {
			telemetryError(w, http.StatusInternalServerError, "operation_failed", "taking the flight snapshot failed")
			return
		}
		writeJSON(w, flightInfo(strings.TrimSuffix(filepath.Base(path), flightExt), info))
	}
}

func (s *HTTPServer) postProfile(w http.ResponseWriter, r *http.Request, tools Tools, pluginID string, seconds int) {
	// A profile takes as long as it is asked to, past the server's write timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Duration(seconds)*time.Second + writeSlack*2))
	data, err := tools.Profiler.Profile(r.Context(), pluginID, seconds)
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="cpu.pprof"`)
		_, _ = w.Write(data)
	case errors.Is(err, capture.ErrBusy):
		telemetryError(w, http.StatusConflict, "busy", "a CPU profile of the host is already running")
	case r.Context().Err() != nil:
		// the caller left
	default:
		telemetryError(w, http.StatusConflict, "profile_unavailable", "the profile could not be taken: "+err.Error())
	}
}

func (s *HTTPServer) postBundle(w http.ResponseWriter, r *http.Request, tools Tools, category bundle.Category, plugin string) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(bundleBuildTimeout + writeSlack))
	ctx, cancel := context.WithTimeout(r.Context(), bundleBuildTimeout)
	defer cancel()
	opts := tools.Bundle()
	opts.Category = category
	opts.Report.Plugin = plugin
	b, err := bundle.Build(ctx, opts)
	if err != nil {
		telemetryError(w, http.StatusInternalServerError, "operation_failed", "building the bundle failed")
		return
	}
	dir := filepath.Join(s.stateRoot, "telemetry", "bundles")
	path := filepath.Join(dir, b.ReportID+".zip")
	if err = os.MkdirAll(dir, 0o700); err == nil {
		err = b.WriteFile(path)
	}
	var size int64
	if err == nil {
		var info os.FileInfo
		if info, err = os.Stat(path); err == nil {
			size = info.Size()
		}
	}
	if err != nil {
		telemetryError(w, http.StatusInternalServerError, "operation_failed", "writing the bundle failed")
		return
	}
	writeJSON(w, BundleResult{ID: b.ReportID, Path: path, Bytes: size, Manifest: b.Manifest()})
}
