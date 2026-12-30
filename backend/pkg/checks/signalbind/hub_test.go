package signalbind_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The tests here run over the hub itself: what it selects, what it answers a failure with and what it admits are its own.

// offered is a claim of the signal for the objects of the plugin, served by the source of the name.
func offered(source signals.Source, name string, kind signals.Kind, of unit.ID, interval time.Duration) signals.Descriptor {
	source.ProviderID = name
	var d signals.Descriptor
	d.ID, d.Kind, d.Unit, d.MinInterval, d.Display, d.Source = usage, kind, of, interval, "CPU usage", source
	d.Applies.Targets = []signals.Target{{Provider: plugin, Type: "*"}}
	return d
}

func scripted(claims ...signals.Descriptor) *hubtest.Fake {
	provider := hubtest.NewFake()
	provider.SetCatalog(signals.Catalog{Descriptors: claims})
	return provider
}

// hubOver is the hub over providers, with the connections open, where the connections of the plugin are also answered
// by the extra sources.
func hubOver(t *testing.T, providers hubtest.Providers, extra []access.Key, connections ...string) *hubsignals.Hub {
	t.Helper()
	open := append([]access.Key{}, extra...)
	for _, connection := range connections {
		open = append(open, access.Key{Plugin: plugin, Connection: connection})
	}
	hub, err := hubsignals.New(hubsignals.Config{
		Providers: providers, Policy: hubtest.Policy(open),
		Sources: func(access.Key) []access.Key { return extra },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hub.Close)
	return hub
}

// seriesOf answers a window read with value at every point of the grid, as the source of the name says it.
func seriesOf(source signals.Source, of unit.ID, value float64, request signals.QueryRequest) (signals.QueryResponse, error) {
	var response signals.QueryResponse
	grid := request.Window.Range
	for _, subject := range request.Subjects {
		series := signals.NewSeries(signals.SeriesSpec{Source: source, Signal: usage, Unit: of})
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

// The hub answers what a provider cannot with rows of a status and no error.
func TestSourcesSayWhatTheHubAnswersAsStatuses(t *testing.T) {
	of := func(name string) signals.Source {
		source := hubtest.Source(plugin)
		source.ProviderID = name
		return source
	}
	for name, test := range map[string]struct {
		kind   signals.Kind
		answer error
		want   string
	}{
		"the source refuses":                {kind: signals.KindSeries, answer: status.Error(codes.PermissionDenied, "token=hunter2"), want: "map[denied:2]"},
		"the source is down":                {kind: signals.KindSeries, answer: errors.New("token=hunter2"), want: "map[unavailable:2]"},
		"a window of a current-only signal": {kind: signals.KindNumeric, want: "map[unsupported:2]"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := scripted(offered(of("native"), "native", test.kind, unit.Ratio, 0))
				provider.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
					return signals.QueryResponse{}, test.answer
				})
				w := worldOver(t, hubOver(t, hubtest.Providers{plugin: provider}, nil, "one"))
				c := w.connect("one", []checks.Read{avg()}, "a", "b")
				pass(5 * time.Second)
				if got := w.reasons(c); got != test.want {
					t.Errorf("sources %v, want %v", got, test.want)
				}
			})
		})
	}
}

// A window is read by the claim that can answer it, which is not the one that a catalog of no window selects.
func TestTheClaimThatAnswersTheWindowSaysTheUnitAndTheSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const other = "source-plugin"
		history := hubtest.Source(other)
		history.ProviderID = "history"
		source := scripted(offered(history, "history", signals.KindSeries, unit.Ratio, 0))
		source.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			return seriesOf(history, unit.Ratio, 0.5, request)
		})
		current := scripted(offered(hubtest.Source(plugin), "now", signals.KindNumeric, unit.Cores, time.Hour))
		extra := []access.Key{{Plugin: other, Connection: "metrics"}}
		w := worldOver(t, hubOver(t, hubtest.Providers{plugin: current, other: source}, extra, "one"))
		c := w.connect("one", []checks.Read{avg()}, "a")
		pass(5 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
		if got := w.ask(c, "a", avg()); got.Metric.Unit != "ratio" {
			t.Errorf("unit %q of the claim that answered", got.Metric.Unit)
		}
		w.binder.Retired(other, "")
		w.wantReason(c, "a", avg(), check.ReasonUnavailable)
	})
}

// A source that takes whole steps of its interval, and dates a period at its start, answers a window of a check.
func TestAWindowIsReadAtWholeSettledStepsOfTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		native := hubtest.Source(plugin)
		native.ProviderID = "native"
		provider := scripted(offered(native, "native", signals.KindSeries, unit.Ratio, time.Minute))
		var grid signals.Window
		provider.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			grid = *request.Window.Range
			minute := time.Minute.Microseconds()
			// The period that starts at the last point is over.
			if grid.Step%minute != 0 || grid.From%minute != 0 || grid.To%minute != 0 || grid.To+grid.Step > time.Now().UnixMicro() {
				return signals.QueryResponse{}, errors.New("the grid is not whole settled minutes")
			}
			return seriesOf(native, unit.Ratio, 0.5, request)
		})
		w := worldOver(t, hubOver(t, hubtest.Providers{plugin: provider}, nil, "one"))
		pass(1537 * time.Millisecond)
		hour := metric(busy, widgets, usage, check.AggregateAvg, time.Hour)
		c := w.connect("one", []checks.Read{hour}, "a")
		pass(5 * time.Second)
		if got := w.ask(c, "a", hour); got.Metric == nil {
			t.Errorf("reason %q of the grid %+v", got.Reason, grid)
		}
	})
}

// A connection whose source does not answer keeps no other connection waiting.
func TestASickConnectionStopsNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		native := hubtest.Source(plugin)
		native.ProviderID = "native"
		claim := offered(native, "native", signals.KindSeries, unit.Ratio, 0)
		provider := scripted(claim)
		provider.OnDescribe(func(ctx context.Context, request signals.DescribeRequest) (signals.Catalog, error) {
			if request.Connection == "one" {
				<-ctx.Done()
				return signals.Catalog{}, context.Cause(ctx)
			}
			return signals.Catalog{Descriptors: []signals.Descriptor{claim}}, nil
		})
		provider.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			return seriesOf(native, unit.Ratio, 0.5, request)
		})
		// Both are there when the first round is planned.
		w := worldUnstarted(t, hubOver(t, hubtest.Providers{plugin: provider}, nil, "one", "two"))
		w.connect("one", []checks.Read{avg()}, "a")
		c := w.connect("two", []checks.Read{avg()}, "a")
		w.binder.Start(w.engine)
		pass(2 * time.Second)
		w.wantValue(c, "a", avg(), 0.5)
	})
}

// Two connections whose sources do not answer, with many types each, take no other connection's turn. The hub answers a
// description that did not come in time with a catalog that says so, and no error.
func TestTwoSickConnectionsStopNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		native := hubtest.Source(plugin)
		native.ProviderID = "native"
		claim := offered(native, "native", signals.KindSeries, unit.Ratio, 0)
		provider := scripted(claim)
		provider.OnDescribe(func(ctx context.Context, request signals.DescribeRequest) (signals.Catalog, error) {
			if request.Connection != "z-well" {
				<-ctx.Done()
				return signals.Catalog{}, context.Cause(ctx)
			}
			return signals.Catalog{Descriptors: []signals.Descriptor{claim}}, nil
		})
		provider.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
			return seriesOf(native, unit.Ratio, 0.5, request)
		})
		w := worldUnstarted(t, hubOver(t, hubtest.Providers{plugin: provider}, nil, "a-sick", "b-sick", "z-well"))
		var reads []checks.Read
		for i := range 12 {
			reads = append(reads, metric(busy, fmt.Sprintf("widgets-%02d", i), usage, check.AggregateAvg, quarter))
		}
		w.connect("a-sick", reads, "a")
		w.connect("b-sick", reads, "a")
		c := w.connect("z-well", reads[:1], "a")
		w.binder.Start(w.engine)
		pass(30 * time.Second)
		w.wantValue(c, "a", reads[0], 0.5)
		// A connection that timed out goes last, so the next round does not begin with it.
		pass(3 * time.Minute)
		w.wantValue(c, "a", reads[0], 0.5)
	})
}

// Of two claims of one events signal the hub opens the one that is live, which a catalog need not select.
func TestAnEventsSignalIsFollowedByTheClaimThatIsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const other = "source-plugin"
		claim := func(source signals.Source, name string, live bool) signals.Descriptor {
			d := offered(source, name, signals.KindEvents, "", 0)
			d.ID, d.Stream = happened, live
			d.Applies.Connection = true
			return d
		}
		polled := scripted(claim(hubtest.Source(plugin), "polled", false))
		streaming := hubtest.NewStreamFake()
		streaming.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{claim(hubtest.Source(other), "watched", true)}})
		extra := []access.Key{{Plugin: other, Connection: "watcher"}}
		w := worldOver(t, hubOver(t, hubtest.Providers{plugin: polled, other: streaming}, extra, "one"))
		c := w.connect("one", []checks.Read{seen(quarter, nil, nil)}, "a")
		pass(5 * time.Second)
		if n := len(streaming.Sessions()); n != 1 {
			t.Fatalf("%d sessions of the live claim, sources %v", n, w.reasons(c))
		}
	})
}
