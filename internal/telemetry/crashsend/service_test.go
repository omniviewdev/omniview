package crashsend

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/buildcredential"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// clock is a fake clock the test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// upload is one request the fake gateway accepted.
type upload struct {
	at      time.Time
	meta    map[string]any
	payload Summary
	raw     string
}

// fakeGateway checks a request the way the ingest gateway does (kind enum, fingerprint, session id, bearer token) and records it.
type fakeGateway struct {
	srv *httptest.Server
	clk *clock

	mu        sync.Mutex
	registers int
	// credentials are the build credentials of the registrations; registerBody is the last body.
	credentials  []string
	registerBody string
	tokens       map[string]bool
	uploads      []upload
	// failures is the number of /v1/crash requests answered 503 before one is accepted.
	failures int
	// rejectToken makes the next /v1/crash answer 401 once.
	rejectToken bool
}

var (
	reFPTest   = regexp.MustCompile(`^[0-9a-f]{8,64}$`)
	reUUIDTest = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func newFakeGateway(t *testing.T, clk *clock) *fakeGateway {
	t.Helper()
	g := &fakeGateway{clk: clk, tokens: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/register", func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.registers++
		g.credentials = append(g.credentials, r.Header.Get(buildcredential.Header))
		body, _ := io.ReadAll(r.Body)
		g.registerBody = string(body)
		tok := fmt.Sprintf("token-%d", g.registers)
		g.tokens[tok] = true
		_ = json.NewEncoder(w).Encode(map[string]any{"install_id": "x", "token": tok, "expires_at": g.clk.now().Add(48 * time.Hour)})
	})
	mux.HandleFunc("/v1/crash", func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if g.rejectToken || !g.tokens[tok] {
			g.rejectToken = false
			delete(g.tokens, tok)
			http.Error(w, "token", http.StatusUnauthorized)
			return
		}
		if g.failures > 0 {
			g.failures--
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		var body bytesBody
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			http.Error(w, "bad_json", http.StatusBadRequest)
			return
		}
		var meta map[string]any
		_ = json.Unmarshal(body.Meta, &meta)
		for k := range meta {
			switch k {
			case "kind", "app_version", "os", "arch", "channel", "fingerprint", "session_id":
			default:
				http.Error(w, "unknown meta field "+k, http.StatusBadRequest)
				return
			}
		}
		fp, _ := meta["fingerprint"].(string)
		sid, _ := meta["session_id"].(string)
		kind, _ := meta["kind"].(string)
		if !map[string]bool{"go_panic": true, "go_fatal": true, "native": true, "webview_crash": true, "plugin_crash": true}[kind] ||
			!reFPTest.MatchString(fp) || (sid != "" && !reUUIDTest.MatchString(sid)) {
			http.Error(w, "bad_meta", http.StatusBadRequest)
			return
		}
		var s Summary
		if err := json.Unmarshal(body.Payload, &s); err != nil {
			http.Error(w, "payload", http.StatusBadRequest)
			return
		}
		g.uploads = append(g.uploads, upload{at: g.clk.now(), meta: meta, payload: s, raw: string(body.Payload)})
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"report_id":"ovr_test"}`))
	})
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

type bytesBody struct {
	Meta    json.RawMessage `json:"meta"`
	Payload json.RawMessage `json:"payload"`
}

func (g *fakeGateway) received() []upload {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]upload(nil), g.uploads...)
}

// fakeIdentity keeps an install id and token in memory.
type fakeIdentity struct {
	mu      sync.Mutex
	token   string
	expires time.Time
	levels  []privacy.Level
}

func (f *fakeIdentity) InstallID() (string, error) {
	return "0b3a3e0c-6a31-4d58-9c52-2d9e4b2f8f11", nil
}
func (f *fakeIdentity) Token() (string, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token, f.expires
}
func (f *fakeIdentity) SetToken(t string, e time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token, f.expires = t, e
	return nil
}
func (f *fakeIdentity) SetLevel(l privacy.Level, _ identity.LevelSource) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.levels = append(f.levels, l)
	return false, nil
}

// rig is a service over an in-memory crash directory, a fake clock and a fake gateway.
type rig struct {
	t        *testing.T
	clk      *clock
	gw       *fakeGateway
	id       *fakeIdentity
	dir      string
	settings Settings
	svc      *Service

	mu      sync.Mutex
	reports []*crash.Report
	removed []string
	notices []Notice
	ledger  *sent.Ledger
}

func newRig(t *testing.T, level privacy.Level, auto bool) *rig {
	t.Helper()
	clk := &clock{t: time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)}
	r := &rig{t: t, clk: clk, gw: newFakeGateway(t, clk), id: &fakeIdentity{}, dir: t.TempDir(), settings: Settings{Level: level, Source: identity.SourceUser, AutoSend: auto}}
	r.ledger = sent.New(r.dir+"/sent", sent.WithClock(clk.now))
	r.build(r.gw.srv.URL)
	return r
}

// build makes the service; a restart builds it again over the same directory.
func (r *rig) build(gatewayURL string) {
	r.svc = New(Options{
		CrashDir: "crashes", Dir: r.dir, Session: "current", Gateway: gatewayURL, Client: r.gw.srv.Client(), Identity: r.id,
		Settings: func() Settings { return r.settings },
		Ledger:   func() *sent.Ledger { return r.ledger },
		WebView:  "webkitgtk", Now: r.clk.now,
		Collect: func(string, string) ([]*crash.Report, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return append([]*crash.Report(nil), r.reports...), nil
		},
		Remove: func(_, id string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			for i, rep := range r.reports {
				if rep.SessionID == id {
					r.reports = append(r.reports[:i], r.reports[i+1:]...)
					break
				}
			}
			r.removed = append(r.removed, id)
			return nil
		},
	})
	r.svc.SetNotifier(func(n Notice) { r.notices = append(r.notices, n) })
}

// crashed adds a report that ended at the current fake time, after running uptime.
func (r *rig) crashed(n int, fingerprint string, uptime time.Duration) *crash.Report {
	rep := &crash.Report{
		SessionID: fmt.Sprintf("%032x", n), Service: "omniview", Kind: crash.KindPanic, ExitClass: "panic", AppVersion: "1.2.3", Channel: "stable",
		OS: "linux", Arch: "amd64", StartTime: r.clk.now().Add(-uptime), EndTime: r.clk.now(), Fingerprint: fingerprint,
		Message: "SECRET-PANIC-MESSAGE", GoroutineCount: 4, RawScrubbed: "SECRET-CRASH-TEXT",
		Crashed: &crash.Goroutine{ID: 1, State: "running", Frames: []crash.Frame{{Function: "main.run", File: "main.go", Line: 10, InApp: true}}},
	}
	r.mu.Lock()
	r.reports = append(r.reports, rep)
	r.mu.Unlock()
	return rep
}

func (r *rig) left() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, rep := range r.reports {
		ids = append(ids, rep.SessionID)
	}
	return ids
}

func fp(n int) string { return fmt.Sprintf("%016x", 0xabc000+n) }

func TestSixCrashesInADayUploadFive(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, true)
	for i := range 6 {
		r.crashed(i+1, fp(i), time.Minute)
	}
	ctx := context.Background()
	// A launch every 20 minutes for a day: the spacing and the daily limit decide, not the number of launches.
	for range 72 {
		require.NoError(t, r.svc.Start(ctx))
		r.clk.advance(20 * time.Minute)
	}
	got := r.gw.received()
	require.Len(t, got, 5, "at most five uploads in a day")
	for i := 1; i < len(got); i++ {
		assert.GreaterOrEqual(t, got[i].at.Sub(got[i-1].at), time.Hour, "uploads are an hour apart")
	}
	assert.Len(t, r.left(), 1, "the sixth report waits on disk")
	// Once the day has passed it goes.
	r.clk.advance(24 * time.Hour)
	require.NoError(t, r.svc.Start(ctx))
	assert.Len(t, r.gw.received(), 6)
	assert.Empty(t, r.left())
}

func TestSameFingerprintIsCoalescedIntoACount(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, true)
	ctx := context.Background()
	r.crashed(1, fp(1), time.Minute)
	r.clk.advance(time.Minute)
	r.crashed(2, fp(1), time.Minute)
	r.clk.advance(time.Minute)
	r.crashed(3, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	got := r.gw.received()
	require.Len(t, got, 1, "three reports of one fingerprint are one upload")
	assert.Equal(t, 3, got[0].payload.Count)
	assert.Empty(t, r.left())

	// Another one within a day is counted and removed, and nothing goes.
	r.clk.advance(2 * time.Hour)
	r.crashed(4, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	assert.Len(t, r.gw.received(), 1)
	assert.Empty(t, r.left())

	// The next upload of the fingerprint carries the count.
	r.clk.advance(25 * time.Hour)
	r.crashed(5, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	got = r.gw.received()
	require.Len(t, got, 2)
	assert.Equal(t, 2, got[1].payload.Count, "the crash counted earlier and this one")
}

func TestFailedUploadKeepsTheReportAndSuccessRemovesIt(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, true)
	ctx := context.Background()
	r.crashed(1, fp(1), time.Minute)
	r.gw.failures = 1
	err := r.svc.Start(ctx)
	require.Error(t, err)
	assert.Equal(t, []string{fmt.Sprintf("%032x", 1)}, r.left(), "a failed upload stays in crashes/")
	assert.Empty(t, r.gw.received())
	assert.Empty(t, readLedger(t, r.dir+"/sent"), "nothing was sent, nothing is in the ledger")

	require.NoError(t, r.svc.Start(ctx))
	require.Len(t, r.gw.received(), 1)
	assert.Empty(t, r.left())
	lines := readLedger(t, r.dir+"/sent")
	require.Len(t, lines, 1)
	assert.Equal(t, "crash", lines[0].Signal)
	assert.Contains(t, string(lines[0].Body), `"schema":"omniview-crash/v1"`)
}

func readLedger(t *testing.T, dir string) []sent.Entry {
	t.Helper()
	var out []sent.Entry
	require.NoError(t, sent.Scan(dir, sent.Query{}, func(e sent.Entry, _ []byte) error {
		out = append(out, e)
		return nil
	}))
	return out
}

// The registration carries the build credential in a header; its body stays as every gateway knows it.
func TestRegistrationCarriesTheBuildCredential(t *testing.T) {
	buildcredential.Value = "v1.payload.signature"
	t.Cleanup(func() { buildcredential.Value = "" })
	r := newRig(t, privacy.LevelCrash, true)
	r.crashed(1, "aaaaaaaa", time.Hour)
	require.NoError(t, r.svc.Start(t.Context()))
	r.gw.mu.Lock()
	defer r.gw.mu.Unlock()
	if len(r.gw.uploads) != 1 || len(r.gw.credentials) != 1 || r.gw.credentials[0] != "v1.payload.signature" {
		t.Fatalf("uploads %d, credentials %q", len(r.gw.uploads), r.gw.credentials)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(r.gw.registerBody), &body); err != nil || len(body) != 1 || body["install_id"] == nil {
		t.Fatalf("register body %q", r.gw.registerBody)
	}
}

func TestNothingUploadsAtOffAndLocal(t *testing.T) {
	for _, level := range []privacy.Level{privacy.LevelOff, privacy.LevelLocal} {
		r := newRig(t, level, true)
		r.crashed(1, fp(1), time.Minute)
		require.NoError(t, r.svc.Start(context.Background()))
		assert.Empty(t, r.gw.received(), level)
		assert.Zero(t, r.gw.registers, "no registration either at %s", level)
		require.Equal(t, NoticeQuit, r.svc.Pending().Kind, level)
		_, err := r.svc.Send(context.Background(), []string{fmt.Sprintf("%032x", 1)})
		require.Error(t, err, level)
		assert.Empty(t, r.gw.received())
	}
}

func TestNoticePerLevel(t *testing.T) {
	cases := []struct {
		name    string
		level   privacy.Level
		auto    bool
		gateway bool
		want    string
		sent    int
	}{
		{"off", privacy.LevelOff, false, true, NoticeQuit, 0},
		{"local", privacy.LevelLocal, false, true, NoticeQuit, 0},
		{"off with auto-send", privacy.LevelOff, true, true, NoticeQuit, 0},
		{"crash asks", privacy.LevelCrash, false, true, NoticeAsk, 0},
		{"error asks", privacy.LevelError, false, true, NoticeAsk, 0},
		{"all asks", privacy.LevelAll, false, true, NoticeAsk, 0},
		{"crash auto sends quietly", privacy.LevelCrash, true, true, "", 1},
		{"all auto sends quietly", privacy.LevelAll, true, true, "", 1},
		{"no gateway only announces", privacy.LevelCrash, false, false, NoticeQuit, 0},
		{"no gateway and auto-send", privacy.LevelCrash, true, false, NoticeQuit, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, c.level, c.auto)
			if !c.gateway {
				r.build("")
			}
			r.crashed(1, fp(1), time.Minute)
			require.NoError(t, r.svc.Start(context.Background()))
			assert.Equal(t, c.want, r.svc.Pending().Kind)
			assert.Len(t, r.gw.received(), c.sent)
			if c.want == "" {
				assert.Empty(t, r.notices)
			} else {
				require.Len(t, r.notices, 1)
				assert.Equal(t, 1, r.notices[0].Count)
			}
		})
	}
}

func TestSeveralReportsAreOneNotice(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, false)
	for i := range 3 {
		r.crashed(i+1, fp(i), time.Hour)
		r.clk.advance(time.Hour)
	}
	require.NoError(t, r.svc.Start(context.Background()))
	require.Len(t, r.notices, 1)
	assert.Equal(t, Notice{Kind: NoticeAsk, Count: 3, IDs: []string{fmt.Sprintf("%032x", 3), fmt.Sprintf("%032x", 2), fmt.Sprintf("%032x", 1)}}, r.notices[0])
	// A second start does not tell again.
	r.notices = nil
	require.NoError(t, r.svc.Start(context.Background()))
	assert.Empty(t, r.notices)
}

func TestSendFromTheNoticeSendsTheSummaryOnly(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, false)
	rep := r.crashed(1, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(context.Background()))
	res, err := r.svc.Send(context.Background(), []string{rep.SessionID})
	require.NoError(t, err)
	assert.Equal(t, Result{Sent: 1}, res)
	got := r.gw.received()
	require.Len(t, got, 1)
	assert.NotContains(t, got[0].raw, "SECRET-CRASH-TEXT", "the crash text is the report window's opt-in")
	assert.NotContains(t, got[0].raw, "SECRET-PANIC-MESSAGE", "a panic message can name a cluster")
	assert.Equal(t, "go_panic", got[0].meta["kind"])
	assert.Equal(t, rep.Fingerprint, got[0].meta["fingerprint"])
	assert.Equal(t, "webkitgtk", got[0].payload.WebView)
	assert.Equal(t, "lt10m", got[0].payload.UptimeBucket)
	assert.Empty(t, r.left())
	assert.Equal(t, Notice{}, r.svc.Pending())
	assert.Contains(t, r.id.levels, privacy.LevelCrash, "the identity state follows the level before an id is used")
}

func TestSendThatWaitsAsksAgainNextStart(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, false)
	r.crashed(1, fp(1), time.Minute)
	r.gw.failures = 1
	require.NoError(t, r.svc.Start(context.Background()))
	res, err := r.svc.Send(context.Background(), []string{fmt.Sprintf("%032x", 1)})
	require.Error(t, err)
	assert.Equal(t, 1, res.Failed)
	assert.Len(t, r.left(), 1)
	r.notices = nil
	r.build(r.gw.srv.URL)
	require.NoError(t, r.svc.Start(context.Background()))
	require.Len(t, r.notices, 1, "the report is offered again")
	assert.Equal(t, NoticeAsk, r.notices[0].Kind)
}

func TestDismissRemovesTheReportsOfTheNotice(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, false)
	one := r.crashed(1, fp(1), time.Minute)
	other := r.crashed(2, fp(2), time.Minute)
	require.NoError(t, r.svc.Start(context.Background()))
	require.NoError(t, r.svc.Dismiss([]string{one.SessionID, "not-in-the-notice"}))
	assert.Equal(t, []string{other.SessionID}, r.left(), "only an id of the open notice is removed")
	assert.Empty(t, r.gw.received())
	require.Error(t, r.svc.Dismiss([]string{other.SessionID}), "the notice is closed")
}

func TestTokenIsReusedAndRenewedOnce(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, true)
	ctx := context.Background()
	r.crashed(1, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	assert.Equal(t, 1, r.gw.registers)
	r.clk.advance(2 * time.Hour)
	r.crashed(2, fp(2), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	assert.Equal(t, 1, r.gw.registers, "the stored token is used again")
	r.clk.advance(2 * time.Hour)
	r.crashed(3, fp(3), time.Minute)
	r.gw.rejectToken = true
	require.NoError(t, r.svc.Start(ctx))
	assert.Equal(t, 2, r.gw.registers, "a refused token is renewed once")
	assert.Len(t, r.gw.received(), 3)
}

func TestLimitsSurviveARestart(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, true)
	ctx := context.Background()
	r.crashed(1, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	r.build(r.gw.srv.URL)
	r.clk.advance(10 * time.Minute)
	r.crashed(2, fp(2), time.Minute)
	require.NoError(t, r.svc.Start(ctx))
	assert.Len(t, r.gw.received(), 1, "the hour spacing holds across launches")
	assert.Len(t, r.left(), 1)
}

func TestCrashLoopNoticeAtEveryLevel(t *testing.T) {
	for _, c := range []struct {
		level privacy.Level
		auto  bool
	}{{privacy.LevelOff, false}, {privacy.LevelLocal, false}, {privacy.LevelCrash, false}, {privacy.LevelCrash, true}} {
		r := newRig(t, c.level, c.auto)
		for i := range 3 {
			r.crashed(i+1, fp(i), 4*time.Minute)
			r.clk.advance(15 * time.Minute)
		}
		require.NoError(t, r.svc.Start(context.Background()))
		require.Equal(t, NoticeLoop, r.svc.Pending().Kind, "%s auto=%v", c.level, c.auto)
	}
}

func TestNoLoopWhenCrashesRanLong(t *testing.T) {
	r := newRig(t, privacy.LevelCrash, true)
	r.crashed(1, fp(1), 4*time.Minute)
	r.clk.advance(15 * time.Minute)
	r.crashed(2, fp(2), 3*time.Hour)
	r.clk.advance(15 * time.Minute)
	r.crashed(3, fp(3), 4*time.Minute)
	require.NoError(t, r.svc.Start(context.Background()))
	assert.Equal(t, Notice{}, r.svc.Pending())
}

func TestSafeStartHoldsForOneLaunch(t *testing.T) {
	dir := t.TempDir()
	assert.False(t, ConsumeSafeStart(dir))
	require.NoError(t, RequestSafeStart(dir))
	assert.True(t, ConsumeSafeStart(dir))
	assert.False(t, ConsumeSafeStart(dir), "the request is cleared by the launch that reads it")
}

func TestMetaMapsToTheGatewaysEnums(t *testing.T) {
	rep := &crash.Report{
		SessionID: strings.Repeat("ab", 16), Kind: crash.KindUncleanExit, AppVersion: "v1.2.3 (beta)", Channel: "weird", OS: "linux", Arch: "amd64", Fingerprint: fp(1),
	}
	m, ok := buildMeta(rep)
	require.True(t, ok)
	assert.Equal(t, meta{Kind: "native", AppVersion: "v1.2.3--beta-", OS: "linux", Arch: "amd64", Channel: "dev", Fingerprint: fp(1), SessionID: "abababab-abab-abab-abab-abababababab"}, m)
	rep.Arch = "riscv64"
	_, ok = buildMeta(rep)
	assert.False(t, ok, "an architecture the gateway refuses for good is not sent")
}

func TestPolicyNeverSendsNothingAndOffersNoSend(t *testing.T) {
	r := newRig(t, privacy.LevelAll, true)
	r.settings.Never = true
	r.crashed(1, fp(1), time.Minute)
	require.NoError(t, r.svc.Start(context.Background()))
	assert.Empty(t, r.gw.received(), "no auto-send under never")
	assert.Equal(t, NoticeQuit, r.svc.Pending().Kind, "a notice with no Send button")
	_, err := r.svc.Send(context.Background(), []string{fmt.Sprintf("%032x", 1)})
	require.Error(t, err)
	assert.Empty(t, r.gw.received())
}
