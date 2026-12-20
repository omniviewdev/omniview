package profwindow_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/telemetry/profwindow"
	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

type grant struct {
	plugin   string
	deadline time.Time
}

type fakeGranter struct {
	mu     sync.Mutex
	grants []grant
	err    error
}

func (f *fakeGranter) GrantWindow(_ context.Context, id string, deadline time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.grants = append(f.grants, grant{id, deadline})
	return f.err
}

func (f *fakeGranter) got() []grant {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]grant(nil), f.grants...)
}

// instantHost takes no time: the limits are what the test looks at.
type instantHost struct{ calls atomic.Int32 }

func (h *instantHost) AutoHostWindow(context.Context, time.Duration) ([]bundle.CaptureFile, []string, error) {
	h.calls.Add(1)
	return []bundle.CaptureFile{{Name: "host-cpu", Data: []byte("cpu")}}, nil, nil
}

type fakeUploader struct{ n atomic.Int32 }

func (u *fakeUploader) Upload(context.Context, string, profwindow.Result) error {
	u.n.Add(1)
	return nil
}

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
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newClock() *clock { return &clock{t: time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)} }

func level(l privacy.Level) func() privacy.Level { return func() privacy.Level { return l } }

func windowRecords(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "window-*.json"))
	require.NoError(t, err)
	return m
}

func TestLimitsAreOneInFifteenMinutesAndFourADay(t *testing.T) {
	dir := t.TempDir()
	clk := newClock()
	host := &instantHost{}
	state := filepath.Join(t.TempDir(), "profwindows.json")
	m := profwindow.New(profwindow.Options{Dir: dir, StateFile: state, Host: host, Level: level(privacy.LevelLocal), Now: clk.now})
	trigger := profwindow.Trigger{Reason: profwindow.ReasonStall}

	require.NoError(t, m.Request(trigger))
	m.Wait()
	clk.advance(14 * time.Minute)
	require.ErrorIs(t, m.Request(trigger), profwindow.ErrRate, "a second window within 15 minutes")
	for i := range 3 {
		clk.advance(15*time.Minute + time.Duration(i)*time.Second)
		require.NoError(t, m.Request(trigger), "window %d", i+2)
		m.Wait()
	}
	clk.advance(15 * time.Minute)
	require.ErrorIs(t, m.Request(trigger), profwindow.ErrRate, "a fifth window within 24 hours")
	require.Equal(t, int32(4), host.calls.Load())
	require.Len(t, windowRecords(t, dir), 4)

	// A new launch keeps the count: the limits are read back from the records.
	// The janitor may sweep the profiles directory; the limits do not depend on it.
	require.NoError(t, os.RemoveAll(dir))
	again := profwindow.New(profwindow.Options{Dir: dir, StateFile: state, Host: host, Level: level(privacy.LevelLocal), Now: clk.now})
	require.ErrorIs(t, again.Request(trigger), profwindow.ErrRate)
	clk.advance(24 * time.Hour)
	require.NoError(t, again.Request(trigger), "the oldest window is a day old")
	again.Wait()
}

func TestNothingRunsBelowLocalOrAgainstThePolicy(t *testing.T) {
	dir := t.TempDir()
	host, plugins := &instantHost{}, &fakeGranter{}
	for _, l := range []privacy.Level{privacy.LevelOff} {
		m := profwindow.New(profwindow.Options{Dir: dir, Host: host, Plugins: plugins, Level: level(l)})
		require.ErrorIs(t, m.Request(profwindow.Trigger{Reason: profwindow.ReasonStall, Plugin: "k8s"}), profwindow.ErrLevel)
	}
	m := profwindow.New(profwindow.Options{
		Dir: dir, Host: host, Plugins: plugins, Level: level(privacy.LevelAll), Allowed: func() bool { return false },
	})
	require.ErrorIs(t, m.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}), profwindow.ErrPolicy)
	require.Zero(t, host.calls.Load())
	require.Empty(t, plugins.got())
	require.Empty(t, windowRecords(t, dir))
}

func TestUploadOnlyAtAll(t *testing.T) {
	for _, tc := range []struct {
		level privacy.Level
		want  int32
	}{{privacy.LevelLocal, 0}, {privacy.LevelCrash, 0}, {privacy.LevelError, 0}, {privacy.LevelAll, 1}} {
		up := &fakeUploader{}
		m := profwindow.New(profwindow.Options{
			Dir: t.TempDir(), Host: &instantHost{}, Upload: up, Level: level(tc.level),
		})
		require.NoError(t, m.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}))
		m.Wait()
		require.Equal(t, tc.want, up.n.Load(), "level %s", tc.level)
	}
}

// Consent lowered and raised again while the window runs still takes the window back: it is the revocation that counts,
// not the level at the end.
func TestRevocationDuringTheWindowDropsItEvenIfThePermissionComesBack(t *testing.T) {
	dir := t.TempDir()
	var m atomic.Pointer[profwindow.Manager]
	host := hostFunc(func(context.Context, time.Duration) ([]bundle.CaptureFile, []string, error) {
		m.Load().Revoke()
		return []bundle.CaptureFile{{Name: "host-cpu", Data: []byte("x")}}, nil, nil
	})
	mgr := profwindow.New(profwindow.Options{Dir: dir, Host: host, Level: level(privacy.LevelLocal)})
	m.Store(mgr)
	require.NoError(t, mgr.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}))
	mgr.Wait()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "no record and no profile of a revoked window")
}

func TestRevokeEndsTheRunningWindow(t *testing.T) {
	dir := t.TempDir()
	started := make(chan struct{})
	host := hostFunc(func(ctx context.Context, _ time.Duration) ([]bundle.CaptureFile, []string, error) {
		close(started)
		<-ctx.Done()
		return []bundle.CaptureFile{{Name: "host-cpu", Data: []byte("x")}}, nil, nil
	})
	mgr := profwindow.New(profwindow.Options{Dir: dir, Host: host, Level: level(privacy.LevelLocal)})
	require.NoError(t, mgr.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}))
	<-started
	mgr.Revoke()
	done := make(chan struct{})
	go func() { mgr.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the window did not end on revoke")
	}
	entries, _ := os.ReadDir(dir)
	require.Empty(t, entries)
}

// A recording that holds or takes the profiler wins: the automatic window is dropped and does not use up the limits.
func TestWindowGivesWayToARecordingAndKeepsItsQuota(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(t.TempDir(), "profwindows.json")
	clk := newClock()
	host := hostFunc(func(context.Context, time.Duration) ([]bundle.CaptureFile, []string, error) {
		return nil, nil, capture.ErrPreempted
	})
	mgr := profwindow.New(profwindow.Options{Dir: dir, StateFile: state, Host: host, Level: level(privacy.LevelLocal), Now: clk.now})
	require.NoError(t, mgr.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}))
	mgr.Wait()
	entries, _ := os.ReadDir(dir)
	require.Empty(t, entries)
	raw, err := os.ReadFile(state)
	require.NoError(t, err)
	require.JSONEq(t, "[]", string(raw))
	require.NoError(t, mgr.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}), "the next trigger is not rate limited")
	mgr.Wait()
}

func TestWindowDoesNotStartWhenItsQuotaCannotBeSaved(t *testing.T) {
	host := &instantHost{}
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	mgr := profwindow.New(profwindow.Options{
		Dir: t.TempDir(), StateFile: filepath.Join(blocker, "profwindows.json"), Host: host, Level: level(privacy.LevelLocal),
	})
	require.Error(t, mgr.Request(profwindow.Trigger{Reason: profwindow.ReasonStall}))
	mgr.Wait()
	require.Zero(t, host.calls.Load())
}

func TestSubmitRunsTheWindowOffTheCallersGoroutine(t *testing.T) {
	host := &instantHost{}
	mgr := profwindow.New(profwindow.Options{Dir: t.TempDir(), Host: host, Level: level(privacy.LevelLocal)})
	t.Cleanup(mgr.Close)
	mgr.Submit(profwindow.Trigger{Reason: profwindow.ReasonStall})
	require.Eventually(t, func() bool { return host.calls.Load() == 1 }, 5*time.Second, 5*time.Millisecond)
}

// The host window ends with the plugin's grant, whatever the grant took.
func TestHostWindowUsesWhatIsLeftOfTheGrantsDeadline(t *testing.T) {
	var got atomic.Int64
	host := hostFunc(func(_ context.Context, d time.Duration) ([]bundle.CaptureFile, []string, error) {
		got.Store(int64(d))
		return nil, nil, nil
	})
	slowGrant := grantFunc(func(context.Context, string, time.Time) error { time.Sleep(300 * time.Millisecond); return nil })
	mgr := profwindow.New(profwindow.Options{Dir: t.TempDir(), Host: host, Plugins: slowGrant, Level: level(privacy.LevelLocal), Window: time.Second})
	require.NoError(t, mgr.Request(profwindow.Trigger{Reason: profwindow.ReasonStall, Plugin: "k8s"}))
	mgr.Wait()
	require.Less(t, time.Duration(got.Load()), 800*time.Millisecond)
	require.Greater(t, time.Duration(got.Load()), 300*time.Millisecond)
}

type grantFunc func(context.Context, string, time.Time) error

func (f grantFunc) GrantWindow(ctx context.Context, id string, d time.Time) error {
	return f(ctx, id, d)
}

type hostFunc func(context.Context, time.Duration) ([]bundle.CaptureFile, []string, error)

func (f hostFunc) AutoHostWindow(ctx context.Context, d time.Duration) ([]bundle.CaptureFile, []string, error) {
	return f(ctx, d)
}

func pluginSpan(plugin string, d time.Duration) sdktrace.ReadOnlySpan {
	start := time.Now()
	return tracetest.SpanStub{
		Name:      "plugin.op",
		StartTime: start, EndTime: start.Add(d),
		Resource: resource.NewSchemaless(attribute.String(string(telemetrykeys.AttrPluginID), plugin)),
	}.Snapshot()
}

type mainLoop struct{ work chan func() }

func newMainLoop(t *testing.T) *mainLoop {
	t.Helper()
	l := &mainLoop{work: make(chan func(), 64)}
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			case fn := <-l.work:
				fn()
			}
		}
	}()
	return l
}

func (l *mainLoop) invoke(fn func()) { l.work <- fn }

// The acceptance of E4.2: a synthetic stall of the main thread makes a window, and the window holds mutex and block
// profiles of the host; the plugin whose spans dominated gets a WINDOW grant with mutex and block sampling that ends
// when the window does. The host's mutex and block sampling is on only during the window.
func TestSyntheticStallMakesAWindowForHostAndPlugin(t *testing.T) {
	require.Zero(t, runtime.SetMutexProfileFraction(-1), "the test starts with mutex sampling off")
	dir := filepath.Join(t.TempDir(), "profiles")
	const window = 400 * time.Millisecond

	watcher := profwindow.NewWatcher(profwindow.WatcherOptions{})
	plugins := &fakeGranter{}
	var during atomic.Int64
	during.Store(-1)
	slowness := capture.New(capture.Options{})
	t.Cleanup(slowness.Close)
	host := hostFunc(func(ctx context.Context, d time.Duration) ([]bundle.CaptureFile, []string, error) {
		go func() { // contend a mutex and block on a channel while the window runs
			var mu sync.Mutex
			stop := time.After(d / 2)
			for {
				select {
				case <-stop:
					return
				default:
					mu.Lock()
					go func() { mu.Lock(); mu.Unlock() }() //nolint:staticcheck // a deliberate contention
					time.Sleep(time.Millisecond)
					mu.Unlock()
				}
			}
		}()
		go func() {
			time.Sleep(d / 4)
			during.Store(int64(runtime.SetMutexProfileFraction(-1)))
		}()
		return slowness.AutoHostWindow(ctx, d)
	})
	m := profwindow.New(profwindow.Options{
		Dir: dir, Host: host, Plugins: plugins, Level: level(privacy.LevelLocal), Window: window,
	})
	t.Cleanup(m.Close)
	started := make(chan struct{})
	var once sync.Once
	watcher.SetSink(func(tr profwindow.Trigger) {
		if m.Request(tr) == nil {
			once.Do(func() { close(started) })
		}
	})
	// The plugin "k8s" spent the last minute in spans; "helm" a little.
	watcher.OnEnd(pluginSpan("k8s", 900*time.Millisecond))
	watcher.OnEnd(pluginSpan("helm", 50*time.Millisecond))

	mon, err := stall.New(stall.Options{Visible: true, OnStall: watcher.Stall, Getenv: func(string) string { return "" }})
	require.NoError(t, err)
	t.Cleanup(mon.Close)
	mon.SetLevel(privacy.LevelLocal)
	loop := newMainLoop(t)
	mon.WatchMainThread(loop.invoke)
	time.Sleep(3 * stall.Interval)
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the stall did not start a window")
	}
	m.Wait()
	mon.Close()

	require.Len(t, plugins.got(), 1)
	require.Equal(t, "k8s", plugins.got()[0].plugin)
	require.WithinDuration(t, time.Now().Add(-window), plugins.got()[0].deadline, 5*time.Second)
	require.Equal(t, int64(capture.MutexFraction), during.Load(), "mutex sampling is on in the window")
	require.Zero(t, runtime.SetMutexProfileFraction(-1), "and restored after it")

	var res profwindow.Result
	raw, err := os.ReadFile(windowRecords(t, dir)[0])
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &res))
	require.Equal(t, profwindow.ReasonStall, res.Reason)
	require.Equal(t, "k8s", res.Plugin)
	require.True(t, res.PluginGrant)
	require.Equal(t, capture.MutexFraction, res.MutexFraction)
	require.Equal(t, capture.BlockRate, res.BlockRate)
	kinds := map[string]bool{}
	for _, f := range res.Files {
		kinds[strings.TrimSuffix(strings.TrimPrefix(f, "window-"+res.ID+"-"), ".pb.gz")] = true
		data, readErr := os.ReadFile(filepath.Join(dir, f))
		require.NoError(t, readErr)
		_, parseErr := profile.Parse(strings.NewReader(string(data)))
		require.NoError(t, parseErr, f)
	}
	for _, want := range []string{"host-cpu", "host-allocs", "host-goroutine", "host-mutex", "host-block"} {
		require.True(t, kinds[want], "missing %s in %v", want, res.Files)
	}
}

func TestWatcherTriggers(t *testing.T) {
	clk := newClock()
	budget := 100 * time.Millisecond
	w := profwindow.NewWatcher(profwindow.WatcherOptions{BindingBudget: func() time.Duration { return budget }, Now: clk.now})
	var got []profwindow.Trigger
	w.SetSink(func(tr profwindow.Trigger) { got = append(got, tr) })
	span := func(name string, d time.Duration) sdktrace.ReadOnlySpan {
		return tracetest.SpanStub{Name: name, StartTime: clk.now(), EndTime: clk.now().Add(d)}.Snapshot()
	}

	// Binding calls under the budget do nothing, however many.
	for range 50 {
		w.OnEnd(span(telemetrykeys.SpanBindingHandle, 20*time.Millisecond))
		clk.advance(time.Second)
	}
	require.Empty(t, got)
	// More than 5 % over the budget moves the p95 over it.
	for range 10 {
		w.OnEnd(span(telemetrykeys.SpanBindingHandle, 300*time.Millisecond))
		clk.advance(time.Second)
	}
	require.Len(t, got, 1)
	require.Equal(t, profwindow.ReasonBindingSlow, got[0].Reason)
	// One trigger per minute of this cause, not one per call.
	for range 10 {
		w.OnEnd(span(telemetrykeys.SpanBindingHandle, 300*time.Millisecond))
		clk.advance(time.Second)
	}
	require.Len(t, got, 1)

	// Interactions: two slow ones and a fast one are not three slow ones; the third within a minute is.
	got = nil
	clk.advance(2 * time.Minute)
	w.OnEnd(span(telemetrykeys.SpanFrontendInteraction, 600*time.Millisecond))
	clk.advance(10 * time.Second)
	w.OnEnd(span(telemetrykeys.SpanFrontendInteraction, 100*time.Millisecond))
	w.OnEnd(span(telemetrykeys.SpanFrontendInteraction, 600*time.Millisecond))
	require.Empty(t, got)
	clk.advance(55 * time.Second) // the first slow one is now over a minute old
	w.OnEnd(span(telemetrykeys.SpanFrontendInteraction, 600*time.Millisecond))
	require.Empty(t, got)
	clk.advance(time.Second)
	w.OnEnd(span(telemetrykeys.SpanFrontendInteraction, 700*time.Millisecond))
	require.Len(t, got, 1)
	require.Equal(t, profwindow.ReasonInteractionSlow, got[0].Reason)

	// A binding span that ran for a plugin puts the plugin on the trigger.
	got = nil
	w.OnEnd(pluginSpan("k8s", 5*time.Second))
	w.Stall("main_thread", 400*time.Millisecond)
	require.Len(t, got, 1)
	require.Equal(t, profwindow.ReasonStall, got[0].Reason)
	require.Equal(t, "k8s", got[0].Plugin)
	clk.advance(2 * time.Minute)
	require.Empty(t, w.Dominant(), "a plugin that ran nothing for a minute does not dominate")
}

// ui-next names its interaction span ui.interaction; the old page's is frontend.interaction. Both count.
func TestInteractionTriggerMatchesBothPageSpanNames(t *testing.T) {
	for _, name := range []string{telemetrykeys.SpanUIInteraction, telemetrykeys.SpanFrontendInteraction} {
		clk := newClock()
		w := profwindow.NewWatcher(profwindow.WatcherOptions{Now: clk.now})
		var got []profwindow.Trigger
		w.SetSink(func(tr profwindow.Trigger) { got = append(got, tr) })
		for range 3 {
			w.OnEnd(tracetest.SpanStub{Name: name, StartTime: clk.now(), EndTime: clk.now().Add(700 * time.Millisecond)}.Snapshot())
			clk.advance(time.Second)
		}
		require.Len(t, got, 1, name)
		require.Equal(t, profwindow.ReasonInteractionSlow, got[0].Reason)
	}
}

// Binding samples older than the horizon are pruned on append, so a long quiet evaluation window cannot grow them,
// and the p95 reads only the last minute.
func TestBindingSamplesOutsideTheHorizonDoNotCount(t *testing.T) {
	clk := newClock()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{BindingBudget: func() time.Duration { return 100 * time.Millisecond }, Now: clk.now})
	var got []profwindow.Trigger
	w.SetSink(func(tr profwindow.Trigger) { got = append(got, tr) })
	span := func(d time.Duration) sdktrace.ReadOnlySpan {
		return tracetest.SpanStub{Name: telemetrykeys.SpanBindingHandle, StartTime: clk.now(), EndTime: clk.now().Add(d)}.Snapshot()
	}
	// Too few to evaluate, but over the budget: they would tip the p95 if they were kept.
	for range 19 {
		w.OnEnd(span(500 * time.Millisecond))
	}
	clk.advance(2 * time.Minute)
	for range 30 {
		w.OnEnd(span(10 * time.Millisecond))
	}
	require.Empty(t, got, "slow calls older than a minute are gone; the fast ones are under the budget")
}

// The plugin comes from the authenticated resource identity; a span attribute naming another plugin does not move it.
func TestPluginAttributionUsesTheResourceNotTheSpanAttribute(t *testing.T) {
	clk := newClock()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{Now: clk.now})
	forged := tracetest.SpanStub{
		Name: "plugin.op", StartTime: clk.now(), EndTime: clk.now().Add(time.Second),
		Resource:   resource.NewSchemaless(attribute.String(string(telemetrykeys.AttrPluginID), "evil")),
		Attributes: []attribute.KeyValue{telemetrykeys.AttrPluginID.String("victim")},
	}.Snapshot()
	w.OnEnd(forged)
	require.Equal(t, "evil", w.Dominant())
}

// Spans arrive in batches, late. The histories use the time a span ended: three slow interactions from three
// different minutes are not three within one.
func TestLateSpansAreJudgedByWhenTheyEnded(t *testing.T) {
	clk := newClock()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{Now: clk.now})
	var got []profwindow.Trigger
	w.SetSink(func(tr profwindow.Trigger) { got = append(got, tr) })
	at := func(ago time.Duration) sdktrace.ReadOnlySpan {
		end := clk.now().Add(-ago)
		return tracetest.SpanStub{Name: telemetrykeys.SpanUIInteraction, StartTime: end.Add(-700 * time.Millisecond), EndTime: end}.Snapshot()
	}
	for _, ago := range []time.Duration{180 * time.Second, 110 * time.Second, 40 * time.Second} {
		w.OnEnd(at(ago))
	}
	require.Empty(t, got, "one is too old to count and the others are over a minute apart")
	// Three that did end within a minute count, whatever order they arrive in.
	w.OnEnd(at(5 * time.Second))
	w.OnEnd(at(30 * time.Second))
	require.Len(t, got, 1)
}

func TestDominantPluginExpiresAfterAMinute(t *testing.T) {
	clk := newClock()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{Now: clk.now})
	w.OnEnd(tracetest.SpanStub{
		Name: "plugin.op", StartTime: clk.now(), EndTime: clk.now().Add(time.Second),
		Resource: resource.NewSchemaless(attribute.String(string(telemetrykeys.AttrPluginID), "k8s")),
	}.Snapshot())
	clk.advance(59 * time.Second)
	require.Equal(t, "k8s", w.Dominant())
	clk.advance(2 * time.Second)
	require.Empty(t, w.Dominant())
}

// The interval between evaluations is not used up by a call that came before there were enough samples to evaluate.
func TestEvaluationIntervalStartsWithEnoughSamples(t *testing.T) {
	clk := newClock()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{BindingBudget: func() time.Duration { return 100 * time.Millisecond }, Now: clk.now})
	var got []profwindow.Trigger
	w.SetSink(func(tr profwindow.Trigger) { got = append(got, tr) })
	for range profwindow.MinBindingSamples { // all within one second
		w.OnEnd(tracetest.SpanStub{Name: telemetrykeys.SpanBindingHandle, StartTime: clk.now(), EndTime: clk.now().Add(500 * time.Millisecond)}.Snapshot())
		clk.advance(10 * time.Millisecond)
	}
	require.Len(t, got, 1, "the 20th call evaluates, though the first came less than 5 s before")
}
