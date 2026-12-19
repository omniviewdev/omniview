// Package crashsend is the host's next-start crash flow (plans/05 section 2.5): it decides, per consent level, what the
// person is told about crash reports earlier launches left behind, and it uploads their summaries to the ingest gateway
// (POST /v1/crash) within the client limits: one upload an hour, five a day, and the same fingerprint at most once a
// day, counted instead. A report leaves crashes/ only when it is sent, counted or dismissed.
package crashsend

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

// SummarySchema is the schema name of the crash summary.
const SummarySchema = "omniview-crash/v1"

// Limits of the summary (plans/05 section 2.5).
const (
	maxFrames  = 32
	maxOthers  = 20
	maxMessage = 200
	// maxVersionLen is the gateway's longest version string.
	maxVersionLen = 40
)

// Summary is the payload of one crash upload. It never holds raw crash text: that is the report window's opt-in, not the
// notice's Send.
type Summary struct {
	Schema         string                 `json:"schema"`
	ReportID       string                 `json:"report_id"`
	Kind           string                 `json:"kind"`
	ExitClass      string                 `json:"exit_class"`
	Service        string                 `json:"service"`
	AppVersion     string                 `json:"app_version"`
	Commit         string                 `json:"build_commit,omitempty"`
	Channel        string                 `json:"channel,omitempty"`
	OS             string                 `json:"os"`
	Arch           string                 `json:"arch"`
	CPUClass       string                 `json:"cpu_class,omitempty"`
	MemClass       string                 `json:"mem_class,omitempty"`
	PerfTier       string                 `json:"perf_tier,omitempty"`
	WebView        string                 `json:"webview_engine,omitempty"`
	SessionID      string                 `json:"session_id"`
	InstallID      string                 `json:"install_id"`
	UptimeBucket   string                 `json:"uptime_bucket"`
	Fingerprint    string                 `json:"fingerprint"`
	Frames         []crash.Frame          `json:"crashed_frames,omitempty"`
	GoroutineCount int                    `json:"goroutine_count"`
	Others         []crash.GoroutineGroup `json:"other_goroutines,omitempty"`
	Message        string                 `json:"message,omitempty"`
	Signal         string                 `json:"signal,omitempty"`
	// Count is the number of crashes with this fingerprint since the last upload of it, this one included.
	Count int `json:"count"`
}

// buildSummary turns a report into a summary. The report's text fields are scrubbed already (crash.Collect); the summary
// leaves RawScrubbed out.
func buildSummary(r *crash.Report, installID, webview string, count int) Summary {
	s := Summary{
		Schema: SummarySchema, ReportID: r.SessionID, Kind: r.Kind, ExitClass: r.ExitClass, Service: r.Service,
		AppVersion: r.AppVersion, Commit: r.Commit, Channel: r.Channel, OS: r.OS, Arch: r.Arch,
		CPUClass: r.CPUClass, MemClass: r.MemClass, PerfTier: r.PerfTier, WebView: webview,
		SessionID: r.SessionID, InstallID: installID, UptimeBucket: uptimeBucket(r.EndTime.Sub(r.StartTime)),
		Fingerprint: r.Fingerprint, GoroutineCount: r.GoroutineCount, Message: clipRunes(r.Message, maxMessage),
		Signal: clipRunes(r.Signal, maxMessage), Count: max(count, 1), Frames: nil, Others: nil,
	}
	if r.Crashed != nil {
		s.Frames = r.Crashed.Frames[:min(len(r.Crashed.Frames), maxFrames)]
	}
	s.Others = r.Others[:min(len(r.Others), maxOthers)]
	return s
}

func uptimeBucket(d time.Duration) string {
	switch {
	case d <= 0:
		return "unknown"
	case d < time.Minute:
		return "lt1m"
	case d < 10*time.Minute:
		return "lt10m"
	case d < time.Hour:
		return "lt1h"
	case d < 24*time.Hour:
		return "lt1d"
	default:
		return "ge1d"
	}
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// meta is the gateway's report metadata (ingest-gateway internal/server/reports.go ReportMeta). The gateway rejects
// unknown fields and checks each value against an enum or a pattern, so a value is mapped before it is sent.
type meta struct {
	Kind        string `json:"kind"`
	AppVersion  string `json:"app_version"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Channel     string `json:"channel"`
	Fingerprint string `json:"fingerprint"`
	SessionID   string `json:"session_id,omitempty"`
}

var (
	reBadVersion  = regexp.MustCompile(`[^0-9A-Za-z.+-]`)
	reHex32       = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reFingerprint = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
)

// buildMeta maps a report to the gateway's metadata. ok is false when the gateway would refuse it for good (no valid
// fingerprint, an OS or architecture it does not know): such a report is not sent.
func buildMeta(r *crash.Report) (meta, bool) {
	m := meta{
		Kind: gatewayKind(r.Kind), AppVersion: gatewayVersion(r.AppVersion), OS: r.OS, Arch: r.Arch,
		Channel: gatewayChannel(r.Channel), Fingerprint: r.Fingerprint, SessionID: uuidForm(r.SessionID),
	}
	switch m.OS {
	case "linux", "darwin", "windows":
	default:
		return m, false
	}
	switch m.Arch {
	case "amd64", "arm64":
	default:
		return m, false
	}
	return m, reFingerprint.MatchString(m.Fingerprint)
}

func gatewayKind(kind string) string {
	switch kind {
	case crash.KindPanic:
		return "go_panic"
	case crash.KindFatal:
		return "go_fatal"
	default:
		return "native"
	}
}

func gatewayChannel(c string) string {
	switch c {
	case "stable", "beta", "nightly", "dev":
		return c
	default:
		return "dev"
	}
}

func gatewayVersion(v string) string {
	v = strings.TrimPrefix(reBadVersion.ReplaceAllString(v, "-"), "-")
	if len(v) > maxVersionLen {
		v = v[:maxVersionLen]
	}
	if v == "" {
		return "0"
	}
	return v
}

// uuidForm writes a 32-digit hex session id in the 8-4-4-4-12 form the gateway checks; an id of another shape is dropped.
func uuidForm(id string) string {
	if !reHex32.MatchString(id) {
		return ""
	}
	return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// requestBody is the JSON body of POST /v1/crash: {"meta": ..., "payload": ...}.
func requestBody(m meta, s Summary) ([]byte, error) {
	payload, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Meta    meta            `json:"meta"`
		Payload json.RawMessage `json:"payload"`
	}{Meta: m, Payload: payload})
}
