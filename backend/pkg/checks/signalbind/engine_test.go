package signalbind_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// highCPU is the sample check of the roadmap: an average over a window, compared as a ratio.
func highCPU() check.Check {
	return check.Check{
		ID: plugin + "/service.high-cpu", Version: "1.0.0", Title: "CPU is high", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: widgets},
		Bind: map[string]check.Binding{"cpu": {Metric: &check.Metric{Signal: usage, Aggregate: check.AggregateAvg, Window: "15m"}}},
		When: `{"ratio": cpu.value}[cpu.unit] > 0.8`, Message: "CPU is high",
	}
}

// checking runs an engine over the in-memory ports with a binder over hub as its bindings, with one check on the two
// objects of a connection.
func checking(t *testing.T, hub signalbind.Hub, running check.Check) (*checks.Engine, *signalbind.Binder) {
	t.Helper()
	return checkingOf(t, hub, plugin, running)
}

// checkingOf is checking for a check of another plugin.
func checkingOf(t *testing.T, hub signalbind.Hub, of string, running check.Check) (*checks.Engine, *signalbind.Binder) {
	t.Helper()
	inputs := memports.NewInputs()
	host := &fakeHost{
		routes: map[string]signalbind.Route{}, off: map[access.Key]bool{}, silent: map[string]bool{}, retired: map[string]bool{},
		generation: map[string]int{},
	}
	connection := checks.Connection{ID: engineID("one"), Provider: of}
	host.routes[connection.ID] = signalbind.Route{Connection: connection, Key: access.Key{Plugin: of, Connection: "one"}}
	binder := signalbind.New(t.Context(), signalbind.Config{
		Hub: hub, Inputs: listed{Inputs: inputs, listing: nil}, Clock: checks.SystemClock(), Host: host, Saved: nil,
	})
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: inputs, Settings: memports.NewSettings(), Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: memports.NewRedactor(), Bindings: binder,
	}, checks.Options{})
	binder.Start(engine)
	t.Cleanup(func() {
		binder.Close()
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	})
	if issues := engine.LoadPacks(of, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{running}}}); len(issues) != 0 {
		t.Fatalf("load errors: %v", issues)
	}
	if err := engine.Observe(connection); err != nil {
		t.Fatal(err)
	}
	inputs.Put(connection, widgets, memports.Object{Key: "a", Durable: true}, memports.Object{Key: "b", Durable: true})
	return engine, binder
}

func live(engine *checks.Engine) []string {
	engine.Flush()
	synctest.Wait()
	engine.Flush()
	var out []string
	for f := range engine.Findings(checks.Query{Connection: engineID("one")}).All() {
		line := f.Key
		if f.IsStale() {
			line += " stale"
		}
		out = append(out, line)
	}
	return out
}

func TestAFindingOpensAndClearsWithTheSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := newFakeHub()
		hub.sample = func(_, id string) sample { return sample{value: map[string]float64{"a": 0.9, "b": 0.2}[id]} }
		engine, _ := checking(t, hub, highCPU())
		pass(5 * time.Second)
		if got := fmt.Sprint(live(engine)); got != "[a]" {
			t.Fatalf("findings %v, want one for a", got)
		}

		// A source that stops answering leaves the finding, marked stale, and says nothing of its own.
		hub.set(func() { hub.readErr = func([]string) error { return errors.New("token=hunter2") } })
		pass(time.Minute)
		if got := fmt.Sprint(live(engine)); got != "[a stale]" {
			t.Fatalf("findings %v with the source down", got)
		}
		for f := range engine.Findings(checks.Query{Connection: engineID("one")}).All() {
			if strings.Contains(fmt.Sprintf("%+v %+v", f, f.Stale), "hunter2") {
				t.Errorf("provider text in the finding %+v", f)
			}
		}

		hub.set(func() {
			hub.readErr = nil
			hub.sample = func(string, string) sample { return sample{value: 0.2} }
		})
		pass(2 * time.Minute)
		if got := live(engine); len(got) != 0 {
			t.Fatalf("findings %v once the usage fell", got)
		}
	})
}

// A batch that is too large is no breach of the check, which three of would set it aside.
func TestASourceThatCannotAnswerQuarantinesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := newFakeHub()
		hub.sample = func(string, string) sample { return sample{value: 0.9} }
		hub.readErr = func([]string) error { return hubsignals.NewError(hubsignals.ClassTooLarge) }
		engine, _ := checking(t, hub, highCPU())
		pass(5 * time.Minute)
		if got := engine.Coverage(engineID("one")); len(got.Quarantines) != 0 {
			t.Fatalf("quarantined %+v", got.Quarantines)
		}
		hub.set(func() { hub.readErr = nil })
		pass(2 * time.Minute)
		if got := fmt.Sprint(live(engine)); got != "[a b]" {
			t.Fatalf("findings %v", got)
		}
	})
}

// busySeries answers a window read with 0.9 at every point for every subject.
func busySeries(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	var response signals.QueryResponse
	grid := request.Window.Range
	if grid == nil {
		return response, errors.New("this check reads a window")
	}
	for _, subject := range request.Subjects {
		series := signals.NewSeries(signals.SeriesSpec{Source: hubtest.Source(plugin), Signal: usage, Unit: unit.Ratio})
		if _, err := series.AddSubject(subject.PluginID, subject.Subject); err != nil {
			return response, err
		}
		for at := grid.From; at <= grid.To; at += grid.Step {
			series.Point(at, 0.9)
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

// realHub is the hub itself over a provider of the signal, for connections of the plugin.
func realHub(t *testing.T, query func(context.Context, signals.QueryRequest) (signals.QueryResponse, error), connections ...string) *hubsignals.Hub {
	t.Helper()
	provider := hubtest.NewFake()
	provider.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{{
		ID: usage, Kind: signals.KindSeries, Unit: unit.Ratio, Display: "CPU usage",
		Applies: signals.Applies{Connection: false, Targets: []signals.Target{{Provider: plugin, Type: "*"}}},
		Source:  hubtest.Source(plugin),
	}}})
	provider.OnQuery(query)
	open := make([]access.Key, len(connections))
	for i, connection := range connections {
		open[i] = access.Key{Plugin: plugin, Connection: connection}
	}
	hub, err := hubsignals.New(hubsignals.Config{Providers: hubtest.Providers{plugin: provider}, Policy: hubtest.Policy(open)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	return hub
}

// A provider that answers nothing holds no lock of the engine or of the binder.
func TestAHeldProviderStopsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := newFakeHub()
		release := hub.hold()
		defer release()
		engine, binder := checking(t, hub, highCPU())
		pass(time.Second)
		if got := live(engine); len(got) != 0 {
			t.Fatalf("findings %v of nothing read", got)
		}
		engine.Forget(engineID("one"))
		binder.Close()
	})
}

// A person's read of a window is not behind the reads of the checks, which are two at most however many the objects are.
func TestAWindowQueryStartsWhileTheReadsOfChecksAreHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var holding atomic.Bool
		var held atomic.Int32
		release := make(chan struct{})
		hub := realHub(t, func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			if !holding.Load() {
				return busySeries(ctx, request)
			}
			held.Add(1)
			defer held.Add(-1)
			select {
			case <-release:
				return busySeries(ctx, request)
			case <-ctx.Done():
				return signals.QueryResponse{Frames: nil, NextCursor: ""}, context.Cause(ctx)
			}
		}, "one", "two")
		w := worldOver(t, hub)
		for _, connection := range []string{"one", "two"} {
			w.connect(connection, []checks.Read{avg()}, keysOf(2_000)...)
		}
		// Both connections are in the rounds after the first, and their reads are held from here on.
		pass(2 * time.Minute)
		holding.Store(true)
		for range 60 {
			if held.Load() == 2 {
				break
			}
			pass(time.Second)
		}
		if n := held.Load(); n != 2 {
			t.Fatalf("%d reads of the checks are in flight, want 2", n)
		}
		done := make(chan error, 1)
		to := time.Now().UnixMicro()
		go func() {
			host := invocation.HostContext(t.Context())
			caller, _ := invocation.PrincipalOf(host)
			_, err := hub.Read(host, caller, hubsignals.ReadRequest{
				QueryRequest: hubsignals.QueryRequest{
					Subjects: []signals.QuerySubject{hubtest.Subject(plugin, "one", widgets, "a-person-looks")}, Signals: []string{usage},
					Window: signals.ReadWindow{Range: &signals.Window{From: to - quarter.Microseconds(), To: to, Step: time.Minute.Microseconds()}},
				},
				Mode: hubsignals.ReadSummary,
			})
			done <- err
		}()
		// The hub starts its calls a quarter of a second apart.
		pass(time.Second)
		if n := held.Load(); n != 3 {
			t.Errorf("%d reads are in the provider, want the window query with the two of the checks", n)
		}
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// The fake hub checks nothing of what it is asked, so the same check also runs over the hub itself.
func TestTheHubAdmitsWhatTheBinderAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine, binder := checking(t, realHub(t, busySeries, "one"), highCPU())
		pass(5 * time.Second)
		if got := fmt.Sprint(live(engine)); got != "[a b]" {
			t.Fatalf("findings %v, sources %+v", got, binder.Sources(engineID("one")))
		}
	})
}
