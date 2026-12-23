package resource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

const (
	rigUsage    = "cpu.usage"
	rigHappened = "widget.happened"
	rigHigh     = "p1/high-cpu"
	rigRestarts = "p1/restarting"
)

// signalRig is a check rig whose plugin serves signals: a metric that is high and a live events signal, both of pods.
type signalRig struct {
	*checkRig
	source  *hubtest.StreamFake
	queries atomic.Int32
	// answer, when set, is what a query answers instead of a high value.
	answer atomic.Pointer[func(context.Context, signals.QueryRequest) (signals.QueryResponse, error)]
	logs   func() string
	hub    *hubsignals.Hub
	// covered counts how often the host said that what it covers changed.
	covered atomic.Int32
}

type signalRigOptions struct {
	descriptors []signals.Descriptor
	serves      bool
	saved       []hubsignals.Binding
	// step is called inside the read of whether background checks run.
	step  func()
	sinks []checks.FindingSink
}

type savedSources []hubsignals.Binding

func (s savedSources) Bindings(access.Key) []hubsignals.Binding { return s }

// noQuestions fails the test that a check asks a person something in.
type noQuestions struct{ t *testing.T }

func (n noQuestions) ApproveConfig(context.Context, hubsignals.ConfigQuestion) error {
	n.t.Error("a check raised a question")
	return errors.New("no")
}

func rigMetric() signals.Descriptor {
	source := hubtest.Source("p1")
	var d signals.Descriptor
	d.ID, d.Kind, d.Unit, d.Display, d.Source = rigUsage, signals.KindSeries, unit.Ratio, "CPU usage", source
	d.Applies.Targets = []signals.Target{{Provider: "p1", Type: "*"}}
	return d
}

func rigEvents(id string) signals.Descriptor {
	d := rigMetric()
	d.ID, d.Kind, d.Unit, d.Stream = id, signals.KindEvents, "", true
	d.Applies.Connection = true
	return d
}

func signalPack() check.Pack {
	target := check.Target{Provider: "p1", Type: "pods"}
	return check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
		ID: rigHigh, Version: "1.0.0", Title: "CPU is high", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: target,
		Bind: map[string]check.Binding{"cpu": {Metric: &check.Metric{Signal: rigUsage, Aggregate: check.AggregateAvg, Window: "15m"}}},
		When: `{"ratio": cpu.value}[cpu.unit] > 0.8`, Message: "CPU is high",
	}, {
		ID: rigRestarts, Version: "1.0.0", Title: "Keeps restarting", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: target,
		Bind: map[string]check.Binding{"seen": {Events: &check.Events{Reasons: []string{"BackOff"}, Window: "15m"}}},
		When: `seen.exists(e, e.count >= 5)`, Message: "keeps restarting",
	}}}
}

func highValues(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	return seriesValued(0.9)(ctx, request)
}

// seriesValued answers a window read with the value at every point of the grid.
func seriesValued(value float64) func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
	return func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		return seriesAt(value, request)
	}
}

func seriesAt(value float64, request signals.QueryRequest) (signals.QueryResponse, error) {
	var response signals.QueryResponse
	grid := request.Window.Range
	for _, subject := range request.Subjects {
		series := signals.NewSeries(signals.SeriesSpec{Source: hubtest.Source("p1"), Signal: rigUsage, Unit: unit.Ratio})
		if _, err := series.AddSubject(subject.PluginID, subject.Subject); err != nil {
			return response, err
		}
		for at := grid.From; at <= grid.To; at += grid.Step {
			series.Point(at, value)
		}
		series.Window(grid.From, grid.To)
		frame, err := series.Frame()
		if err != nil {
			return response, err
		}
		response.Frames = append(response.Frames, frame)
	}
	return response, nil
}

func newSignalRig(t *testing.T, change func(*signalRigOptions)) *signalRig {
	t.Helper()
	options := signalRigOptions{
		descriptors: []signals.Descriptor{rigMetric(), rigEvents(rigHappened)}, serves: true, saved: nil, step: func() {},
	}
	if change != nil {
		change(&options)
	}
	rig := &signalRig{source: hubtest.NewStreamFake()}
	rig.source.SetCatalog(signals.Catalog{Descriptors: options.descriptors})
	rig.source.OnQuery(func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		rig.queries.Add(1)
		if answer := rig.answer.Load(); answer != nil {
			return (*answer)(ctx, request)
		}
		return highValues(ctx, request)
	})
	hub, err := hubsignals.New(hubsignals.Config{
		Providers: hubtest.Providers{"p1": rig.source}, Sources: nil, Approver: noQuestions{t},
		Policy: hubtest.Policy([]access.Key{{Plugin: "p1", Connection: checkRigConnection}}),
	})
	require.NoError(t, err)
	t.Cleanup(hub.Close)
	rig.hub = hub

	ingest := newIngestRig(t, resourcev2.QueryScope{})
	ingest.settings.enabled.Store(false)
	started(ingest.provider)
	background := new(atomic.Bool)
	background.Store(true)
	logs, logger := recordingLogger()
	rig.logs = func() string { return fmt.Sprintf("%+v", logs) }
	var host *CheckHost
	host, err = NewCheckHost(ingest.ctrl, CheckHostOptions{
		Settings: settings.Open(new(checkDB)), Clock: checks.SystemClock(), Log: logger, Sinks: options.sinks,
		Background: func() bool { options.step(); return background.Load() },
		Covered:    func() { rig.covered.Add(1) },
		Signals: CheckSignals{
			Hub: hub, Saved: savedSources(options.saved), Serves: func(string) bool { return options.serves },
			Connected: func(key access.Key) bool { return host.Connected(key.Plugin, key.Connection) },
			OnRetired: hub.OnRetired,
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, host.Close()) })
	rig.checkRig = &checkRig{ingestRig: ingest, host: host, background: background}
	require.Empty(t, host.Engine().LoadPacks("p1", []check.Pack{signalPack()}))
	return rig
}

// run connects and lists one pod.
func (r *signalRig) run(t *testing.T) {
	t.Helper()
	r.start(t, "p1", checkRigConnection)
	r.list(t, "pods", resourcev2.EnumerationExhausted)
	r.pass(5 * time.Second)
}

// pass lets time go by, and the checks judge what came of it.
func (r *signalRig) pass(d time.Duration) {
	time.Sleep(d)
	r.judge()
}

// session is the last events session.
func (r *signalRig) session(t *testing.T) *hubtest.Session {
	t.Helper()
	sessions := r.source.Sessions()
	require.NotEmpty(t, sessions, "no events session")
	return sessions[len(sessions)-1]
}

// happen has the events source say that the pod restarted five times, and then that it is up to date.
func (r *signalRig) happen(t *testing.T) {
	t.Helper()
	r.restarted(t, "BackOff")
}

func (r *signalRig) restarted(t *testing.T, reason string) {
	t.Helper()
	s := r.session(t)
	next := s.Sink.Next()
	builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source("p1"), Stream: &next, Rows: 1})
	n, err := builder.AddSubject("p1", resourcev2.Subject{
		Route: resourcev2.AccessRoute{Connection: checkRigConnection},
		Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "p1", Authority: checkRigConnection, Type: "pods", ID: "one",
		}},
	})
	require.NoError(t, err)
	builder.Event(signals.Event{
		Time: time.Now().Add(-time.Minute).UnixMicro(), Severity: severity.Warning, Reason: reason, Message: "backed off",
		Subject: n, Count: 5, ID: "e1",
	})
	frame, err := builder.Frame()
	require.NoError(t, err)
	require.NoError(t, s.Sink.Send(s.Context, frame))
	var ready signals.SessionEvent
	ready.Kind = signals.SessionReady
	require.NoError(t, s.Sink.Report(s.Context, ready))
	r.pass(11 * time.Second)
}

// open are the checks that have an open finding, ordered.
func (r *signalRig) open() []string {
	var ids []string
	for f := range r.host.engine.Findings(checks.Query{State: checks.StateOpen}).All() {
		ids = append(ids, f.Check)
	}
	slices.Sort(ids)
	return ids
}

// why are the reasons of the coverage of the sources, ordered, each once.
func (r *signalRig) why() []string {
	var reasons []string
	for _, source := range r.host.Coverage("p1", checkRigConnection).Sources {
		reasons = append(reasons, string(source.Reason))
	}
	slices.Sort(reasons)
	return slices.Compact(reasons)
}

func TestSignalChecksRunInTheHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		rig.happen(t)

		require.Equal(t, []string{rigHigh, rigRestarts}, rig.open())
		require.Empty(t, rig.why())
		require.False(t, rig.host.LastRound("p1", checkRigConnection, rigHigh).IsZero())
		require.False(t, rig.host.LastRound("p1", checkRigConnection, rigRestarts).IsZero(), "a list that became whole has no age")
		pass := time.Now()
		rig.pass(2 * time.Minute)
		for _, id := range []string{rigHigh, rigRestarts} {
			require.False(t, rig.host.LastRound("p1", checkRigConnection, id).Before(pass.Add(-time.Minute)), "no newer round of %s", id)
		}
		require.True(t, rig.host.LastRound("p1", "other", rigHigh).IsZero())
	})
}

func TestAConnectionThatStopsDuringAReadGivesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		held := make(chan struct{})
		release := sync.OnceFunc(func() { close(held) })
		defer release()
		answer := func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			<-held
			return highValues(ctx, request)
		}
		rig.answer.Store(&answer)
		rig.run(t)
		require.Equal(t, int32(1), rig.queries.Load())
		session := rig.session(t)

		_, err := rig.ctrl.StopConnection(testInvocationContext(), "p1", checkRigConnection)
		require.NoError(t, err)
		synctest.Wait()
		require.Error(t, session.Context.Err(), "the session goes on")
		release()
		rig.pass(5 * time.Minute)

		require.Empty(t, rig.open())
		require.Equal(t, int32(1), rig.queries.Load())
		require.Len(t, rig.source.Sessions(), 1)
	})
}

func TestAStoppedConnectionLosesItsReadingsBeforeTheStopReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		watched := rig.host.Watched()[0].ID
		require.False(t, rig.host.binder.LastRound(watched, rigHigh).IsZero())

		_, err := rig.ctrl.StopConnection(testInvocationContext(), "p1", checkRigConnection)
		require.NoError(t, err)

		require.True(t, rig.host.binder.LastRound(watched, rigHigh).IsZero(), "a reading is still held")
	})
}

func TestChecksThatAreTurnedOffReadNoMore(t *testing.T) {
	off := false
	for name, test := range map[string]struct {
		off, on func(*signalRig)
		// atOnce says that what was read is gone when the call that turned the checks off returns.
		atOnce bool
	}{
		"the connection": {
			atOnce: true,
			off:    func(r *signalRig) { require.NoError(t, r.host.store.SetOff("p1", checkRigConnection, true)) },
			on:     func(r *signalRig) { require.NoError(t, r.host.store.SetOff("p1", checkRigConnection, false)) },
		},
		"all background checks": {
			atOnce: true,
			off:    func(r *signalRig) { r.background.Store(false); r.host.SettingsChanged() },
			on:     func(r *signalRig) { r.background.Store(true); r.host.SettingsChanged() },
		},
		"each check": {
			off: func(r *signalRig) {
				for _, id := range []string{rigHigh, rigRestarts} {
					require.NoError(t, r.host.store.SetCheck("p1", checkRigConnection, id, settings.Check{Enabled: &off}))
				}
			},
			on: func(r *signalRig) {
				for _, id := range []string{rigHigh, rigRestarts} {
					require.NoError(t, r.host.store.SetCheck("p1", checkRigConnection, id, settings.Check{}))
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newSignalRig(t, nil)
				rig.run(t)
				rig.happen(t)
				session := rig.session(t)
				watched := rig.host.Watched()[0].ID
				require.False(t, rig.host.binder.LastRound(watched, rigHigh).IsZero())

				test.off(rig)
				if test.atOnce {
					require.True(t, rig.host.binder.LastRound(watched, rigHigh).IsZero(), "a reading is still held")
				}
				rig.judge()
				require.Error(t, session.Context.Err(), "the session goes on")
				queries := rig.queries.Load()
				rig.pass(5 * time.Minute)
				require.Equal(t, queries, rig.queries.Load(), "read while off")
				require.Len(t, rig.source.Sessions(), 1)
				require.Empty(t, rig.why())

				test.on(rig)
				rig.pass(5 * time.Second)
				rig.answerAll(t)
				rig.pass(time.Minute)
				require.Greater(t, rig.queries.Load(), queries, "not read once on again")
				require.Len(t, rig.source.Sessions(), 2)
			})
		})
	}
}

func TestCoverageSaysWhyASourceGivesNothing(t *testing.T) {
	refuse := func(err error) func(*signalRig) {
		return func(r *signalRig) {
			answer := func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
				return signals.QueryResponse{}, err
			}
			r.answer.Store(&answer)
		}
	}
	metricOnly := func(o *signalRigOptions) { o.descriptors = []signals.Descriptor{rigMetric()} }
	ready := func(t *testing.T, r *signalRig) {
		var event signals.SessionEvent
		event.Kind = signals.SessionReady
		s := r.session(t)
		require.NoError(t, s.Sink.Report(s.Context, event))
	}
	for name, test := range map[string]struct {
		options func(*signalRigOptions)
		before  func(*signalRig)
		after   func(*testing.T, *signalRig)
		want    []string
	}{
		"a plugin that serves no signals": {options: func(o *signalRigOptions) { o.serves = false }, want: []string{"no-provider"}},
		"no live events":                  {options: metricOnly, want: []string{"unsupported"}},
		"a source that refuses": {
			options: metricOnly, before: refuse(status.Error(codes.PermissionDenied, "token=hunter2")), want: []string{"denied", "unsupported"},
		},
		"a source that is down": {before: refuse(errors.New("token=hunter2")), after: ready, want: []string{"unavailable"}},
		"a list that may lack events": {after: func(t *testing.T, r *signalRig) {
			var summary signals.SessionEvent
			failed := 1
			summary.Kind, summary.Summary.Failed = signals.SessionSummary, &failed
			s := r.session(t)
			require.NoError(t, s.Sink.Report(s.Context, summary))
			ready(t, r)
		}, want: []string{"incomplete"}},
		"more sources than are followed": {
			options: func(o *signalRigOptions) {
				for i := range 5 {
					o.descriptors = append(o.descriptors, rigEvents(fmt.Sprintf("widget.happened%c", 'a'+i)))
				}
			},
			want: []string{"over-limit"},
		},
		"a saved source that is not connected": {
			options: func(o *signalRigOptions) {
				o.saved = []hubsignals.Binding{{Provider: access.Key{Plugin: "p2", Connection: "metrics"}}}
			},
			after: ready,
			want:  []string{"not-connected"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newSignalRig(t, test.options)
				if test.before != nil {
					test.before(rig)
				}
				rig.run(t)
				if test.after != nil {
					test.after(t, rig)
				}
				rig.judge()

				rig.wantSources(t, test.want)
			})
		})
	}
}

// wantSources checks the reasons of the coverage of the sources, what each names, and that no text of a provider is a
// sentence of the host.
func (r *signalRig) wantSources(t *testing.T, want []string) {
	t.Helper()
	sources := r.host.Coverage("p1", checkRigConnection).Sources
	assert.Equal(t, want, r.why(), "%+v", sources)
	for _, source := range sources {
		// The entry of no check names the saved source that is not connected.
		if source.Check == "" {
			assert.Equal(t, CheckCoverageNotConnected, source.Reason)
			assert.Equal(t, "p2/metrics", source.Plugin+"/"+source.Connection)
			continue
		}
		assert.NotEmpty(t, source.Check)
		assert.NotEmpty(t, source.Binding)
		assert.False(t, source.Since.IsZero())
	}
	assert.NotContains(t, fmt.Sprintf("%+v", sources), "hunter2")
	assert.NotContains(t, r.logs(), "hunter2")
	for f := range r.host.engine.Findings(checks.Query{}).All() {
		assert.NotContains(t, fmt.Sprintf("%+v", f), "hunter2")
	}
}

func TestAPopulationFailsOnceItsFollowerIsRetired(t *testing.T) {
	for name, retire := range map[string]func(*signalRig){
		"the connection stops": func(r *signalRig) {
			_, err := r.ctrl.StopConnection(testInvocationContext(), "p1", checkRigConnection)
			require.NoError(t, err)
		},
		"checks are turned off": func(r *signalRig) {
			require.NoError(t, r.host.store.SetOff("p1", checkRigConnection, true))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newSignalRig(t, nil)
				rig.run(t)
				watched := rig.host.Watched()
				require.Len(t, watched, 1)
				current := rig.host.Population(watched[0].ID, "pods")
				require.NoError(t, current())
				require.Error(t, rig.host.Population(watched[0].ID, "nodes")(), "a type that nothing follows")

				retire(rig)

				require.Error(t, current())
			})
		})
	}
}

func TestConnectingAgainAsksARefusedSourceAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		session := rig.session(t)
		require.NoError(t, session.Sink.Send(session.Context, deniedEvents(session)))
		rig.pass(5 * time.Minute)
		require.Contains(t, rig.why(), "denied")
		require.Len(t, rig.source.Sessions(), 1)

		rig.start(t, "p1", checkRigConnection)
		rig.pass(5 * time.Second)

		require.Len(t, rig.source.Sessions(), 2)
	})
}

func deniedEvents(s *hubtest.Session) signals.Frame {
	frame := signals.NoData(signals.KindEvents, signals.StatusDenied, "token=hunter2")
	next := s.Sink.Next()
	frame.Meta.Seq = &next.Seq
	return frame
}

// What the hub is told to retire, the reader of the signals is told too.
func TestARetiredSourceIsNotAnsweredFrom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		require.Equal(t, []string{rigHigh}, rig.open())
		held := make(chan struct{})
		defer close(held)
		answer := func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			select {
			case <-held:
			case <-ctx.Done():
			}
			return highValues(ctx, request)
		}
		rig.answer.Store(&answer)

		rig.hub.Retire("p1", "")
		rig.judge()

		for f := range rig.host.engine.Findings(checks.Query{State: checks.StateOpen}).All() {
			require.NotNil(t, f.Stale, "%s is still said to hold", f.Check)
		}
		require.Equal(t, []string{rigHigh}, rig.open())
	})
}

// held is a step at which the goroutines that reconcile the engine and a connection wait, so that what a test does in the
// meantime comes before either has seen any of it.
type held struct {
	armed   atomic.Bool
	release chan struct{}
}

func (h *held) step() {
	if !h.armed.Load() {
		return
	}
	stack := debug.Stack()
	if bytes.Contains(stack, []byte("(*Engine).reconcileLoop")) || bytes.Contains(stack, []byte("(*checkConnection).reconcile")) {
		<-h.release
	}
}

func TestChecksTurnedOffAndOnAtOnceAreReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := &held{release: make(chan struct{})}
		release := sync.OnceFunc(func() { close(at.release) })
		defer release()
		rig := newSignalRig(t, func(o *signalRigOptions) { o.step = at.step })
		rig.run(t)
		rig.happen(t)
		queries := rig.queries.Load()

		at.armed.Store(true)
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		synctest.Wait()
		at.armed.Store(false)
		release()

		rig.pass(5 * time.Second)
		rig.answerAll(t)
		rig.pass(3 * time.Minute)

		require.Greater(t, rig.queries.Load(), queries, "nothing is read of a connection that is on")
		require.Len(t, rig.source.Sessions(), 2)
	})
}

// Between the call that turns a connection off and the engine reading it, the engine still says what the checks read.
func TestAConnectionThatIsOffIsNotReadBeforeTheEngineKnows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := &held{release: make(chan struct{})}
		release := sync.OnceFunc(func() { close(at.release) })
		defer release()
		rig := newSignalRig(t, func(o *signalRigOptions) { o.step = at.step })
		rig.run(t)
		watched := rig.host.Watched()[0].ID
		at.armed.Store(true)
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		queries := rig.queries.Load()

		rig.host.binder.Changed(watched)
		time.Sleep(3 * time.Minute)
		synctest.Wait()

		require.Equal(t, queries, rig.queries.Load(), "a connection that is off is read")
		require.Len(t, rig.source.Sessions(), 1)
		at.armed.Store(false)
		release()
	})
}

func TestAWindowIsToldWhenASourceStartsToRefuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		rig.happen(t)
		rig.pass(2 * time.Minute)
		told := rig.covered.Load()
		answer := func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{}, status.Error(codes.PermissionDenied, "no")
		}
		rig.answer.Store(&answer)

		rig.pass(2 * time.Minute)

		require.Contains(t, rig.why(), "denied")
		require.Greater(t, rig.covered.Load(), told, "nothing says that the coverage changed")
	})
}

func TestOnChangeHearsASourceOfSignalsThatIsLostAndComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, func(o *signalRigOptions) { o.descriptors = []signals.Descriptor{rigMetric()} })
		var down atomic.Bool
		answer := func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			if down.Load() {
				return signals.QueryResponse{}, errors.New("down")
			}
			return signals.QueryResponse{}, nil
		}
		rig.answer.Store(&answer)
		rig.run(t)
		rig.pass(2 * time.Minute)
		require.NotContains(t, rig.why(), "unavailable")
		heard := hearChecks(t, rig.host)

		down.Store(true)
		rig.pass(2 * time.Minute)

		require.Contains(t, rig.why(), "unavailable")
		require.Positive(t, heard.take(), "a source that is lost")
		require.Zero(t, rig.findings().Len())

		down.Store(false)
		rig.pass(10 * time.Minute)

		require.NotContains(t, rig.why(), "unavailable")
		require.Positive(t, heard.take(), "a source that came back")
	})
}

// A connection that another provider answers for is another connection of the engine. The engine forgets the old one only
// once it has judged what it is judging, and the signals of the old one are read no more meanwhile.
func TestAConnectionThatIsWithdrawnIsReadNoMoreBeforeTheEngineForgetsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		pack := signalPack()
		pack.Checks = append(pack.Checks, check.Check{
			ID: "p1/phase", Version: "1.0.0", Title: "Running", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: `self.facts.phase == "Running"`, Message: "runs",
		})
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{pack}))
		var moved atomic.Bool
		inner := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := inner(ctx, request)
			if moved.Load() {
				catalog.Provider = "p9"
			}
			return catalog, err
		})
		rig.run(t)
		session := rig.session(t)
		watched := rig.host.Watched()[0].ID

		// A judgment of the pod waits while it reads the pod.
		judged := make(chan struct{})
		release := sync.OnceFunc(func() { close(judged) })
		defer release()
		follower, _ := rig.host.follower(checkRigKey(), "pods")
		population := follower.writer.population
		population.mu.Lock()
		for i := range population.rows {
			population.rows[i].Facts = hookedFacts{FactReader: population.rows[i].Facts, step: func() { <-judged }}
		}
		population.mu.Unlock()
		rig.host.engine.Rejudge(watched, []string{"p1/phase"})
		synctest.Wait()

		moved.Store(true)
		rig.host.catalogObserved("p1", checkRigConnection, "r2")
		synctest.Wait()

		require.Error(t, session.Context.Err(), "the session of the old connection goes on")
		release()
	})
}

// A judgment of a check that reads a metric rests on data of a known age, and one of an unknown age proves nothing.
func TestJudgeOfASignalCheckSaysHowOldItsDataIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newSignalRig(t, nil)
		rig.run(t)
		var found string
		for f := range rig.host.engine.Findings(checks.Query{State: checks.StateOpen}).All() {
			if f.Check == rigHigh {
				found = f.ID
			}
		}
		require.NotEmpty(t, found)

		judged := rig.judgeFinding(t, found)

		require.Equal(t, checks.JudgeFires, judged.State, "reason %q", judged.Reason)
		require.False(t, judged.DataFrom.IsZero())
		require.Equal(t, rig.host.LastRound("p1", checkRigConnection, rigHigh), judged.DataFrom)
	})
}
