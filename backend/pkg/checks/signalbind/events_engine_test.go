package signalbind_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/signalstest/minimal"
)

// restarting is the sample check of the roadmap: an event of a reason that happened five times.
func restarting(provider string) check.Check {
	return check.Check{
		ID: provider + "/widget.restarting", Version: "1.0.0", Title: "Widget keeps restarting", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: provider, Type: widgets},
		Bind:     map[string]check.Binding{"seen": {Events: &check.Events{Reasons: []string{"BackOff", "Added"}, Window: "15m"}}},
		When:     `seen.exists(e, e.count >= 5) || seen.exists(e, e.message == "it happened")`,
		Evidence: map[string]string{"last": `seen.map(e, e.message)`}, Message: "the widget keeps restarting",
	}
}

func TestAFindingOfEventsOpensAndResolvesAsTheyAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := newFakeHub()
		hub.descriptors = []signals.Descriptor{eventsSignal(happened)}
		engine, _ := checking(t, hub, restarting(plugin))
		pass(time.Second)
		s := hub.opened()[0]
		if got := live(engine); len(got) != 0 {
			t.Fatalf("findings %v before the session is ready", got)
		}
		e := event("e1", "a", 14*time.Minute)
		e.count, e.message = 5, "backed off with password=hunter2"
		s.send(e)
		s.ready()
		// A change of what is known has the checks judge at most once in ten seconds.
		pass(11 * time.Second)
		if got := fmt.Sprint(live(engine)); got != "[a]" {
			t.Fatalf("findings %v", got)
		}
		for f := range engine.Findings(checks.Query{Connection: engineID("one")}).All() {
			var said strings.Builder
			fmt.Fprintf(&said, "%+v", f)
			for _, item := range f.Evidence {
				fmt.Fprintf(&said, " %+v", item)
			}
			told := said.String()
			if strings.Contains(told, "hunter2") || !strings.Contains(told, "backed off with") {
				t.Errorf("finding %s", told)
			}
		}
		// The event leaves the window, and a round has the check see it.
		pass(2 * time.Minute)
		if got := live(engine); len(got) != 0 {
			t.Fatalf("findings %v once the event aged out", got)
		}
	})
}

func TestManyEventsOfOneObjectQuarantineNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := newFakeHub()
		hub.descriptors = []signals.Descriptor{eventsSignal(happened)}
		engine, _ := checking(t, hub, restarting(plugin))
		pass(time.Second)
		s := hub.opened()[0]
		s.ready()
		s.sendMany(300, "a", time.Minute)
		s.sendMany(300, "b", time.Minute)
		pass(5 * time.Minute)
		engine.Flush()
		if got := engine.Coverage(engineID("one")); len(got.Quarantines) != 0 {
			t.Fatalf("quarantined %+v", got.Quarantines)
		}
	})
}

// named is the events provider of signalstest, which speaks about the origin of its session, saying that its events are
// of a connection and about one widget of it, as a source of a cluster does.
type named struct {
	*minimal.Provider
	about string
}

func (n named) Describe(_ context.Context, request signals.DescribeRequest) (signals.Catalog, error) {
	return signals.Catalog{Epoch: "1", Descriptors: []signals.Descriptor{{
		ID: minimal.Events, Kind: signals.KindEvents, Display: "Events", Stream: true,
		Applies: signals.Applies{Connection: true, Targets: []signals.Target{{Provider: minimal.PluginID, Type: widgets}}},
		Source:  signals.Source{PluginID: minimal.PluginID, ConnectionID: request.Connection, Native: true},
	}}}, nil
}

func (n named) Open(ctx context.Context, request signals.OpenRequest, sink signals.Sink) (signals.Session, error) {
	about := object(request.Connection, n.about)
	about.Address.Provider = minimal.PluginID
	request.Origin.Subject.Reference = &about
	return n.Provider.Open(ctx, request, sink)
}

// An event of signalstest's provider comes through the hub itself to a finding.
func TestAnEventOfAProviderReachesACheckThroughTheHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := named{Provider: minimal.New(), about: "a"}
		provider.Happened.Add("it happened", time.Now().Add(-time.Minute).UnixMicro())
		key := access.Key{Plugin: minimal.PluginID, Connection: "one"}
		hub, err := hubsignals.New(hubsignals.Config{
			Providers: hubtest.Providers{minimal.PluginID: provider}, Policy: hubtest.Policy([]access.Key{key}),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(hub.Close)
		engine, binder := checkingOf(t, hub, minimal.PluginID, restarting(minimal.PluginID))
		pass(15 * time.Second)
		if got := fmt.Sprint(live(engine)); got != "[a]" {
			t.Fatalf("findings %v, sources %+v", got, binder.Sources(engineID("one")))
		}
	})
}
