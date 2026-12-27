package contextsource_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/contextsource"
	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The subject's connection is alpha's, and beta's connection is bound to it as a further source.
func own() access.Key   { return access.Key{Plugin: hubtest.Alpha, Connection: "c1"} }
func bound() access.Key { return access.Key{Plugin: hubtest.Beta, Connection: "c2"} }

// read is when the answer is made: the values are measured 90 seconds before it.
func readAt() time.Time { return time.Date(2000, time.January, 1, 0, 10, 0, 0, time.UTC) }

func measured() int64 { return readAt().Add(-90 * time.Second).UnixMicro() }

func descriptor(plugin, id string, kind signals.Kind) signals.Descriptor {
	d := signals.Descriptor{
		ID: id, Kind: kind, Display: "Signal " + id, Source: hubtest.Source(plugin),
		Applies: signals.Applies{Connection: true, Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
	}
	if kind == signals.KindSeries || kind == signals.KindNumeric {
		d.Unit = unit.None
	}
	if kind == signals.KindSeries {
		d.MinInterval = 30 * time.Second
	}
	return d
}

// scripted is one event of the fake's source.
type scripted struct {
	level   severity.Severity
	ago     time.Duration
	message string
}

// answering answers reads of current values from values, where a signal that has none is missing and one of a status says
// it, and reads of rows from events.
func answering(plugin string, values map[string]any, events []scripted) func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
	return func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		var response signals.QueryResponse
		if request.Window.Rows != nil {
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(plugin)})
			n, err := builder.AddSubject(request.Subjects[0].PluginID, request.Subjects[0].Subject)
			if err != nil {
				return response, err
			}
			for i, one := range events[:min(len(events), request.Window.Rows.Limit)] {
				builder.Event(signals.Event{
					Time: readAt().Add(-one.ago).UnixMicro(), Severity: one.level, Reason: "Reason", Message: one.message, Subject: n,
					ID: fmt.Sprintf("event-%d", i), Count: int64(i + 1),
				})
			}
			frame, err := builder.Frame()
			response.Frames = []signals.Frame{frame}
			return response, err
		}
		for _, id := range request.Signals {
			frame, err := numeric(plugin, id, request.Subjects, values[id])
			if err != nil {
				return response, err
			}
			response.Frames = append(response.Frames, frame)
		}
		return response, nil
	}
}

func numeric(plugin, id string, subjects []signals.QuerySubject, value any) (signals.Frame, error) {
	builder := signals.NewNumeric(signals.NumericSpec{Source: hubtest.Source(plugin), Signal: id, Display: "Signal " + id, Unit: unit.None})
	for _, subject := range subjects {
		n, err := builder.AddSubject(subject.PluginID, subject.Subject)
		if err != nil {
			return signals.Frame{}, err
		}
		switch value := value.(type) {
		case float64:
			builder.Value(n, value, measured())
		case signals.Status:
			builder.NoValue(n, value, 0)
		default:
			builder.NoValue(n, signals.StatusMissing, 0)
		}
	}
	return builder.Frame()
}

// agentGate lets everything be read but what a test takes away.
type agentGate struct {
	principal        invocation.Principal
	untold, pluginNo map[access.Key]bool
	// silent is the plugin whose content the agent is not given.
	silent string
}

func newGate() agentGate {
	return agentGate{principal: invocation.ForAgent("session").Principal(), untold: map[access.Key]bool{}, pluginNo: map[access.Key]bool{}}
}

func (g agentGate) Principal() invocation.Principal { return g.principal }
func (agentGate) Sharing() agentcontext.Sharing     { return agentcontext.SharingPage }
func (g agentGate) PluginOn(plugin string) bool     { return !g.pluginNo[access.Key{Plugin: plugin}] }
func (g agentGate) PluginContent(plugin string) bool { return plugin != g.silent }
func (agentGate) Sees(string, string) bool          { return true }
func (agentGate) ReadsResources(string, string) bool {
	return true
}
func (g agentGate) ReadsTelemetry(plugin, connection string) bool {
	return !g.untold[access.Key{Plugin: plugin, Connection: connection}]
}
func (agentGate) Withholds(kind resourcev2.ResourceType) bool { return kind.HiddenFromAgents() }
func (agentGate) Budget() agentout.Budget {
	return agentout.Budget{ResponseBytes: agentout.DefaultResponseBytes}
}

// host is the rest of what a view asks: one window, the two connections and two types.
type host struct{}

func (host) PluginName(plugin string) (string, bool) { return plugin, true }
func (host) Name(plugin, connection string) (string, bool) {
	return "Lab", plugin == own().Plugin && connection == own().Connection
}
func (host) Owners(string) []string { return nil }
func (host) HeldType(_, _, typ string) (resourcev2.ResourceType, bool) {
	var kind resourcev2.ResourceType
	kind.Type = typ
	if typ == "gadgets" {
		kind.AgentValues = resourcev2.AgentValuesHidden
	}
	return kind, true
}
func (host) Workspaces() []agentcontext.Workspace {
	return []agentcontext.Workspace{{Name: "main", Visible: true}}
}
func (host) Follow(func()) func() { return func() {} }
func (host) Findings(string, string, string, string, string, func(string) bool) agentcontext.Findings {
	return agentcontext.Findings{}
}

type fixture struct {
	alpha, beta *hubtest.Fake
	// gamma defines signals for the types that lenders says are lent to it.
	gamma   *hubtest.Fake
	lenders *lentTo
	hub         *hub.Hub
	view        *agentcontext.View
	page        *desktop.Service
	windows     *accesstest.Windows
	source      *contextsource.Source
}

// lentTo lends every type of alpha to its plugins.
type lentTo struct{ plugins []string }

func (l *lentTo) Borrowers(string) []string { return l.plugins }

func (l *lentTo) MayRead(context.Context, invocation.Principal, access.Key, string, string) access.Lending {
	return access.Lending{State: access.Lent}
}

// after runs a function once after a time of the clock of the test.
func after(wait time.Duration, run func()) { time.AfterFunc(wait, run) }

// newFixture is one hub over two providers, read by a window's service and by page context, with the agent's graph rule
// over reads.
func newFixture(t *testing.T, serves bool, reads ...access.Key) *fixture {
	t.Helper()
	return newFixtureOf(t, nil, serves, reads...)
}

// newFixtureOf is newFixture with the choice between sources that a person has saved.
func newFixtureOf(t *testing.T, preferences hub.Preferences, serves bool, reads ...access.Key) *fixture {
	t.Helper()
	// The hub takes a source's time ahead of its own clock for its own: the fake clock is brought to the time of the read.
	time.Sleep(time.Until(readAt()))
	f := &fixture{alpha: hubtest.NewFake(), beta: hubtest.NewFake(), gamma: hubtest.NewFake(), lenders: new(lentTo), windows: accesstest.NewWindows()}
	h, err := hub.New(hub.Config{
		Providers: hubtest.Providers{hubtest.Alpha: f.alpha, hubtest.Beta: f.beta, "gamma": f.gamma}, Policy: hubtest.Policy(nil, reads...), Preferences: preferences,
		Lending: f.lenders,
		Sources: func(key access.Key) []access.Key {
			if key == own() {
				return []access.Key{bound()}
			}
			return nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(h.Close)
	f.hub = h
	f.page, err = desktop.New(desktop.Config{
		Hub: h, Windows: f.windows, Emit: func(string, string) {}, Retired: func(func(*invocation.Scope)) {},
		Admit: func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, nil
		},
		Current: func(context.Context) error { return nil },
		Batch:   func(ctx context.Context) (context.Context, func()) { return ctx, func() {} },
	})
	require.NoError(t, err)
	store := agentcontext.NewStore()
	store.SetSharing(agentcontext.SharingPage)
	f.source = contextsource.New(contextsource.Config{Hub: h, Serves: func(string) bool { return serves }, Now: time.Now, AfterFunc: after})
	f.view = agentcontext.NewView(store, host{}, host{}, host{}, f.source, host{}, readAt)
	t.Cleanup(f.view.Close)
	f.publish(t, store, "widgets")
	return f
}

func resourceOf(typ, id string) string {
	return fmt.Sprintf(`{"kind":"resource","route":{"connection":"c1"},"reference":{"address":
		{"provider":"alpha","authority":"authority-of-c1","type":%q,"scope":[],"id":%q}}}`, typ, id)
}

// publish sends a detail page whose subject is the object a of the type, with more members beside it.
func (f *fixture) publish(t *testing.T, store *agentcontext.Store, typ string, more ...string) {
	t.Helper()
	record := `{"v":1,"visit":1,"unsaved":false,"connection":"c1",
		"page":{"plugin":"alpha","contribution":"widgets","kind":"detail","title":"a","crumbs":[]},
		"subject":` + resourceOf(typ, "a") + strings.Join(more, "") + `}`
	window := agentcontext.Window{Name: "main", Scope: invocation.NewScope(invocation.KindWindow)}
	require.NoError(t, store.Publish(window, record, func() bool { return true }))
}

type said struct {
	Values []struct {
		Signal string   `json:"signal"`
		Source string   `json:"source"`
		State  string   `json:"state"`
		Why    string   `json:"why"`
		Age    string   `json:"age"`
		Value  *float64 `json:"value"`
	} `json:"values"`
	Events []struct {
		Message string `json:"message"`
		Age     string `json:"age"`
	} `json:"events"`
	NotRead        string `json:"notRead"`
	EventsState    string `json:"eventsState"`
	MoreSignals    int    `json:"moreSignals"`
	MoreEvents     int    `json:"moreEvents"`
	SourcesNotRead int    `json:"sourcesNotRead"`
}

// agent is the body that gate is answered, and what it says of the subject's signals, nil where it says nothing.
func (f *fixture) agent(t *testing.T, gate agentcontext.Gate) (string, *said) {
	t.Helper()
	body, err := f.view.Read(t.Context(), gate, "", func([]byte) bool { return true })
	require.NoError(t, err)
	var answer struct {
		Subject struct {
			Signals *said `json:"signals"`
		} `json:"subject"`
	}
	require.NoError(t, json.Unmarshal(body, &answer))
	return string(body), answer.Subject.Signals
}

const pageSubject = `{"pluginId":"alpha","route":{"connection":"c1"},"reference":{"address":
	{"provider":"alpha","authority":"authority-of-c1","type":"widgets","scope":[],"id":"a"}}}`

func frames(t *testing.T, raw []json.RawMessage) []signals.Frame {
	t.Helper()
	out := make([]signals.Frame, len(raw))
	for i := range raw {
		var err error
		out[i], err = signals.FromJSON(raw[i])
		require.NoError(t, err)
	}
	return out
}

// shownValue is what the page shows of the one row of a numeric frame.
func shownValue(word signals.Status, number float64) string {
	if word == signals.StatusOK {
		return fmt.Sprint(number)
	}
	if word == signals.StatusMissing {
		return "no data"
	}
	return "not read " + string(word)
}

// shown is what the window of the resource's page is answered: the value of each signal by id, the source of each, and
// the warnings and worse of its events, newest first.
func (f *fixture) shown(t *testing.T) (map[string]string, map[string]string, []string) {
	t.Helper()
	ctx := f.windows.Authenticate(t.Context())
	catalog, err := f.page.Catalog(ctx, `{"subject":`+pageSubject+`}`)
	require.NoError(t, err)
	values, from := map[string]string{}, map[string]string{}
	var warnings []string
	var ids []string
	var events string
	for _, signal := range catalog.Signals {
		from[signal.ID] = signal.Provider.PluginID
		switch signal.Kind {
		case string(signals.KindNumeric), string(signals.KindSeries):
			ids = append(ids, signal.ID)
		case string(signals.KindEvents):
			events = signal.ID
		}
	}
	asked, err := json.Marshal(ids)
	require.NoError(t, err)
	current, err := f.page.Query(ctx, `{"subjects":[`+pageSubject+`],"signals":`+string(asked)+`,"window":{"current":{"at":0,"maxSampleAge":0}}}`)
	require.NoError(t, err)
	for _, none := range current.NoData {
		status := frames(t, current.Frames[none.Frame:none.Frame+1])[0].Meta.Status
		values[ids[none.Signal]] = "not read " + string(status)
		if status == signals.StatusMissing {
			values[ids[none.Signal]] = "no data"
		}
	}
	for _, frame := range frames(t, current.Frames) {
		if frame.Meta.Status != signals.StatusOK {
			continue
		}
		field := frame.Fields[1]
		word := signals.StatusFromCode(int(frame.Fields[2].Codes[0]))
		values[field.Name] = shownValue(word, field.Numbers[0])
	}
	if events == "" {
		return values, from, nil
	}
	rows, err := f.page.Read(ctx, `{"subjects":[`+pageSubject+`],"signals":["`+events+`"],"window":{"rows":{"since":0,"until":0,"limit":500,"order":"newestFirst"}}}`)
	require.NoError(t, err)
	for _, frame := range frames(t, rows.Frames) {
		for row := range frame.Rows {
			if int(frame.Fields[2].Codes[row]) >= severity.Warning.Rank() && len(warnings) < agentcontext.MaxSignalEvents {
				warnings = append(warnings, string(frame.Fields[4].Bytes(row)))
			}
		}
	}
	return values, from, warnings
}

func told(t *testing.T, got *said) (map[string]string, []string) {
	t.Helper()
	require.NotNil(t, got)
	values := map[string]string{}
	for _, one := range got.Values {
		switch {
		case one.Value != nil:
			values[one.Signal] = fmt.Sprint(*one.Value)
			assert.Equal(t, "1m30s", one.Age, "an old value says its age")
		case one.State == "not read":
			values[one.Signal] = "not read " + one.Why
		default:
			values[one.Signal] = one.State
		}
	}
	var messages []string
	for _, event := range got.Events {
		messages = append(messages, event.Message)
	}
	return values, messages
}

func (f *fixture) differential() {
	f.alpha.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{
		descriptor(hubtest.Alpha, "cpu", signals.KindSeries),
		descriptor(hubtest.Alpha, "memory", signals.KindNumeric),
		descriptor(hubtest.Alpha, "broken", signals.KindNumeric),
		descriptor(hubtest.Alpha, "events", signals.KindEvents),
		descriptor(hubtest.Alpha, "lines", signals.KindLogs),
	}})
	f.beta.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{descriptor(hubtest.Beta, "remote", signals.KindNumeric)}})
	f.alpha.OnQuery(answering(hubtest.Alpha, map[string]any{"cpu": 0.25, "broken": signals.StatusFailed}, []scripted{
		{severity.Info, time.Second, "fine"}, {severity.Warning, 2 * time.Minute, "older warning"},
		{severity.Error, time.Minute, "newer error"},
	}))
	f.beta.OnQuery(answering(hubtest.Beta, map[string]any{"remote": 7.0}, nil))
}

// What an agent gets is what the page's signals show for the same object at the same time, less what it may not read.
func TestAnAgentGetsWhatThePageShowsLessWhatItMayNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own(), bound())
		f.differential()
		start := time.Now()

		_, got := f.agent(t, newGate())

		t.Logf("the read took %s of the fake clock", time.Since(start))
		values, events := told(t, got)
		page, from, warnings := f.shown(t)
		require.Equal(t, map[string]string{"cpu": "0.25", "memory": "no data", "broken": "not read failed", "remote": "7"}, page)
		assert.Equal(t, page, values)
		assert.Equal(t, []string{"newer error", "older warning"}, warnings)
		assert.Equal(t, warnings, events)
		assert.Equal(t, "1m0s", got.Events[0].Age)

		// The same, with the telemetry of the bound source's connection switched off: its signal leaves no trace.
		synctest.Wait()
		time.Sleep(hub.CacheTTL)
		queried := len(f.beta.Queries())
		gate := newGate()
		gate.untold[bound()] = true

		body, got := f.agent(t, gate)

		values, events = told(t, got)
		for id, source := range from {
			if source == bound().Plugin {
				delete(page, id)
			}
		}
		assert.Equal(t, page, values)
		assert.Equal(t, warnings, events)
		assert.Len(t, f.beta.Queries(), queried, "nothing is read of it")
		for _, trace := range []string{"remote", "beta", "c2", "moreSignals", "sourcesNotRead"} {
			assert.NotContains(t, body, trace)
		}
	})
}

// A signal that another plugin defines is named in that plugin's words, which the agent gets with that plugin's content.
func TestTheNameOfALentSignalIsTheContentOfThePluginThatDefinesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own(), bound())
		f.lenders.plugins = []string{"gamma"}
		lent := descriptor("gamma", "gamma.load", signals.KindNumeric)
		lent.Source = signals.Source{PluginID: "gamma", ProviderID: "recipes"}
		lent.Recipe = &signals.Recipe{ID: "gamma.load", Unit: unit.None, Evaluator: "eval", Expression: "of-gamma"}
		f.gamma.SetCatalog(signals.Catalog{Epoch: "1", Descriptors: []signals.Descriptor{lent}})
		f.beta.SetCatalog(signals.Catalog{Epoch: "1", Evaluators: []signals.Evaluator{{Name: "eval", Source: signals.Source{
			PluginID: hubtest.Beta, DatasourceUID: "ds-1", DatasourceKind: "store",
		}}}})

		with, _ := f.agent(t, newGate())
		synctest.Wait()
		time.Sleep(hub.CacheTTL)
		gate := newGate()
		gate.silent = "gamma"
		without, _ := f.agent(t, gate)

		assert.Contains(t, with, "Signal gamma.load")
		assert.NotContains(t, without, "Signal gamma.load")
		assert.Contains(t, without, `"signal":"gamma.load"`)
	})
}

// The telemetry permission is what reads the signals of the object on the page: no graph is walked, and the graph switch,
// which the hub's policy asks of an agent, decides nothing of it.
func TestTheGraphSwitchDecidesNothingOfTheSignalsOfTheObjectShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The policy of the hub lets the agent read no connection, as with the switch off.
		f := newFixture(t, true)
		f.differential()

		body, got := f.agent(t, newGate())

		values, events := told(t, got)
		assert.Equal(t, "0.25", values["cpu"], "%s", body)
		assert.Equal(t, "7", values["remote"])
		assert.Len(t, events, 2)
	})
}

// A current read names its instant, through page context and through a window's own read of no instant: a source is never
// asked for the values of the first instant there is.
func TestASourceIsAskedForTheValuesOfNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		time.Sleep(7 * time.Second)
		now := func() int64 { return time.Now().Truncate(hub.CurrentStep).UnixMicro() }
		instants := func() []int64 {
			var at []int64
			for _, query := range f.alpha.Queries() {
				if query.Window.Current != nil {
					at = append(at, query.Window.Current.At)
				}
			}
			return at
		}
		want := now()

		f.agent(t, newGate())

		require.Equal(t, []int64{want}, instants())
		time.Sleep(hub.CacheTTL)
		want = now()

		f.shown(t)

		require.Len(t, instants(), 2)
		assert.Equal(t, want, instants()[1])
	})
}

// hanging answers as [answering] does with one warning, and where hangs is true never answers a read of current values.
func hanging(plugin string, values map[string]any, hangs bool) func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
	answer := answering(plugin, values, []scripted{{severity.Warning, time.Minute, "a warning"}})
	return func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		if hangs && request.Window.Rows == nil {
			<-ctx.Done()
			return signals.QueryResponse{}, ctx.Err()
		}
		return answer(ctx, request)
	}
}

// A source that does not answer takes nothing of what the others and the events say.
func TestASourceThatHangsHidesNothingOfTheOthers(t *testing.T) {
	for name, item := range map[string]struct {
		hangs                    string
		cpu, remote, eventsState string
	}{
		"the bound source":    {hangs: "beta", cpu: "0.25", remote: "not read deadline"},
		"the object's values": {hangs: "alpha", cpu: "not read deadline", remote: "7"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, true, own(), bound())
				f.differential()
				f.alpha.OnQuery(hanging(hubtest.Alpha, map[string]any{"cpu": 0.25}, item.hangs == hubtest.Alpha))
				f.beta.OnQuery(hanging(hubtest.Beta, map[string]any{"remote": 7.0}, item.hangs == hubtest.Beta))
				start := time.Now()

				body, got := f.agent(t, newGate())

				assert.LessOrEqual(t, time.Since(start), 2*time.Second)
				values, events := told(t, got)
				assert.Equal(t, item.cpu, values["cpu"], "%s", body)
				assert.Equal(t, item.remote, values["remote"])
				assert.Equal(t, []string{"a warning"}, events)
			})
		})
	}
}

// What the source of an object refuses is said as not read and denied: the agent may read the source, and the refusal is
// the cluster's own.
func TestARefusalOfASourceIsSaid(t *testing.T) {
	for name, refuse := range map[string]func(*hubtest.Fake){
		// As a plugin's refusal arrives over its transport.
		"an error": func(f *hubtest.Fake) { f.FailQuery(status.Error(codes.PermissionDenied, "canary-of-the-provider")) },
		"a status": func(f *hubtest.Fake) {
			f.OnQuery(func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
				if request.Window.Rows != nil {
					none := signals.NoData(signals.KindEvents, signals.StatusDenied, "canary-of-the-provider")
					return signals.QueryResponse{Frames: []signals.Frame{none}}, nil
				}
				values := map[string]any{}
				for _, id := range request.Signals {
					values[id] = signals.StatusDenied
				}
				return answering(hubtest.Alpha, values, nil)(ctx, request)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, true, own())
				f.differential()
				refuse(f.alpha)

				body, got := f.agent(t, newGate())

				values, _ := told(t, got)
				assert.Equal(t, "not read denied", values["cpu"], "%s", body)
				assert.Equal(t, "not read: denied", got.EventsState)
				assert.NotContains(t, body, "canary")
			})
		})
	}
}

// A signal that no source serves is not listed and not counted.
func TestASignalThatNothingServesIsLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		var catalog signals.Catalog
		for i := range 8 {
			defined := descriptor(hubtest.Alpha, fmt.Sprintf("defined_%d", i), signals.KindSeries)
			defined.Recipe = &signals.Recipe{ID: defined.ID, Unit: unit.None, Evaluator: "nothing-here", Expression: "up"}
			catalog.Descriptors = append(catalog.Descriptors, defined)
		}
		catalog.Descriptors = append(catalog.Descriptors, descriptor(hubtest.Alpha, "cpu", signals.KindNumeric),
			descriptor(hubtest.Alpha, "elsewhere", signals.KindNumeric))
		f.alpha.SetCatalog(catalog)
		f.alpha.OnQuery(answering(hubtest.Alpha, map[string]any{"cpu": 0.25, "elsewhere": signals.StatusUnsupported}, nil))

		body, got := f.agent(t, newGate())

		values, _ := told(t, got)
		assert.Equal(t, map[string]string{"cpu": "0.25"}, values, "%s", body)
		assert.Zero(t, got.MoreSignals)
	})
}

// Each value says which source it is from, and one that was refused says none.
func TestAValueSaysTheNameOfItsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own(), bound())
		f.differential()

		_, got := f.agent(t, newGate())

		names := map[string]string{}
		for _, value := range got.Values {
			names[value.Signal] = value.Source
		}
		assert.Equal(t, map[string]string{"cpu": "Lab", "memory": "Lab", "broken": "Lab", "remote": "beta"}, names)
	})
}

// A warning is found behind many newer events of other severities.
func TestAWarningIsFoundBehindManyNewerEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		var events []scripted
		for i := range 620 {
			events = append(events, scripted{severity.Info, time.Duration(i) * time.Millisecond, "noise"})
		}
		events = append(events, scripted{severity.Warning, time.Minute, "the warning"})
		f.alpha.OnQuery(answering(hubtest.Alpha, map[string]any{}, events))

		body, got := f.agent(t, newGate())

		_, warnings := told(t, got)
		assert.Equal(t, []string{"the warning"}, warnings, "%.600s", body)
	})
}

// An agent that polls asks the source for the rows of the events once in a step of the grid, for each object. Every read
// still passes the gate of its own call.
func TestTheRowsOfEventsAreReadOnceInAStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		rowReads := func() int {
			count := 0
			for _, query := range f.alpha.Queries() {
				if query.Window.Rows != nil {
					count++
				}
			}
			return count
		}

		// The budget of one read, as calls: each source is asked once which signals it serves, once for its values, and the
		// source of the events once for its rows.
		calls := func() [4]int {
			return [4]int{len(f.alpha.Describes()), len(f.beta.Describes()), len(f.alpha.Queries()), len(f.beta.Queries())}
		}

		_, first := f.agent(t, newGate())
		assert.Equal(t, [4]int{1, 1, 2, 1}, calls())
		synctest.Wait()
		time.Sleep(time.Second)
		_, again := f.agent(t, newGate())

		assert.Equal(t, [4]int{1, 1, 2, 1}, calls(), "a read again in the step asks no source")
		assert.Equal(t, 1, rowReads(), "one read of rows for one object in one step")
		_, warnings := told(t, first)
		_, reused := told(t, again)
		assert.Equal(t, warnings, reused)
		assert.Equal(t, first.MoreEvents, again.MoreEvents)

		// A gate that may not read the source is given nothing of what another was given.
		gate := newGate()
		gate.untold[own()] = true
		body, _ := f.agent(t, gate)
		assert.NotContains(t, body, "warning")

		synctest.Wait()
		time.Sleep(hub.CurrentStep)
		f.agent(t, newGate())
		assert.Equal(t, 2, rowReads(), "the next step reads again")
	})
}

// rowQueries counts the reads of rows that the source of the events was asked for.
func (f *fixture) rowQueries() int {
	count := 0
	for _, query := range f.alpha.Queries() {
		if query.Window.Rows != nil {
			count++
		}
	}
	return count
}

// failingRows answers the values of alpha and has rows answer what it is asked of the events.
func (f *fixture) failingRows(rows func(context.Context) error) {
	values := answering(hubtest.Alpha, map[string]any{"cpu": 0.25}, nil)
	f.alpha.OnQuery(func(ctx context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		if request.Window.Rows != nil {
			return signals.QueryResponse{}, rows(ctx)
		}
		return values(ctx, request)
	})
}

// A source that refuses, fails or does not answer the read of its events is asked once in a step too, and what it said of
// itself is not kept.
func TestAReadOfEventsThatWasNotAnsweredIsAskedOnceInAStep(t *testing.T) {
	for name, item := range map[string]struct {
		rows func(context.Context) error
		want string
	}{
		"refused": {rows: func(context.Context) error { return status.Error(codes.PermissionDenied, "canary-words") }, want: "not read: denied"},
		"failed":  {rows: func(context.Context) error { return errors.New("canary-words") }, want: "not read: failed"},
		"no answer": {rows: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}, want: "not read: deadline"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, true, own())
				f.differential()
				f.failingRows(item.rows)

				var said []string
				for range 4 {
					body, got := f.agent(t, newGate())
					said = append(said, got.EventsState)
					assert.NotContains(t, body, "canary-words")
					synctest.Wait()
				}

				assert.Equal(t, 1, f.rowQueries())
				assert.Equal(t, []string{item.want, item.want, item.want, item.want}, said)

				time.Sleep(hub.CurrentStep)
				f.agent(t, newGate())
				assert.Equal(t, 2, f.rowQueries(), "the next step asks again")
			})
		})
	}
}

// Whatever a read asks a source for is asked once in a step, also when the source refuses or fails all of it: the list of
// its signals, each value and the events.
func TestASourceIsAskedOnceInAStepWhateverItAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		for _, fake := range []*hubtest.Fake{f.alpha, f.beta} {
			fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
				return signals.QueryResponse{}, status.Error(codes.PermissionDenied, "canary-words")
			})
		}

		var bodies []string
		for range 4 {
			body, _ := f.agent(t, newGate())
			assert.NotContains(t, body, "canary-words")
			bodies = append(bodies, body)
			synctest.Wait()
		}

		asked := map[string]int{}
		for _, query := range append(f.alpha.Queries(), f.beta.Queries()...) {
			for _, id := range query.Signals {
				asked[id]++
			}
		}
		assert.Equal(t, map[string]int{"cpu": 1, "memory": 1, "broken": 1, "remote": 1, "events": 1}, asked)
		assert.Equal(t, [2]int{1, 1}, [2]int{len(f.alpha.Describes()), len(f.beta.Describes())})
		assert.Contains(t, bodies[0], `"why":"denied"`)
		assert.Equal(t, []string{bodies[0], bodies[0], bodies[0]}, bodies[1:])
	})
}

// A source that fails the list of its signals is asked for it no more often by four reads in a step than by one.
func TestAListThatFailsIsNotAskedAgainInTheStep(t *testing.T) {
	for name, item := range map[string]struct {
		source func(*fixture) *hubtest.Fake
		asked  int
	}{
		// The hub asks the resource's own source for its list again as it reads another source.
		"the resource's own source": {source: func(f *fixture) *hubtest.Fake { return f.alpha }, asked: 2},
		"a bound source":            {source: func(f *fixture) *hubtest.Fake { return f.beta }, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, true, own())
				f.differential()
				failing := item.source(f)
				failing.FailDescribe(status.Error(codes.PermissionDenied, "canary-words"))

				for range 4 {
					body, got := f.agent(t, newGate())
					assert.Equal(t, 1, got.SourcesNotRead, "%s", body)
					synctest.Wait()
				}

				assert.Len(t, failing.Describes(), item.asked)
				time.Sleep(hub.CurrentStep)
				f.agent(t, newGate())
				assert.Len(t, failing.Describes(), 2*item.asked, "the next step asks again")
			})
		})
	}
}

// What is kept is shown only to a gate that says of every source what the gate said that had it read: a permission that
// is taken away or given within the step holds at once.
func TestTheGateIsAskedBeforeWhatIsKeptIsShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		_, got := f.agent(t, newGate())
		values, _ := told(t, got)
		require.Equal(t, "7", values["remote"])
		synctest.Wait()
		queried := len(f.beta.Queries())

		gate := newGate()
		gate.untold[bound()] = true
		body, got := f.agent(t, gate)

		values, _ = told(t, got)
		assert.Equal(t, "0.25", values["cpu"])
		for _, trace := range []string{"remote", "beta", "c2"} {
			assert.NotContains(t, body, trace)
		}
		assert.Len(t, f.beta.Queries(), queried, "nothing is read of it")

		synctest.Wait()
		gate = newGate()
		gate.pluginNo[access.Key{Plugin: hubtest.Beta}] = true
		body, _ = f.agent(t, gate)
		assert.NotContains(t, body, "remote", "a plugin that is switched off")

		synctest.Wait()
		_, got = f.agent(t, newGate())
		values, _ = told(t, got)
		assert.Equal(t, "7", values["remote"], "given back")

		gate = newGate()
		gate.untold[own()] = true
		body, got = f.agent(t, gate)
		assert.Nil(t, got, "%s", body)
	})
}

// limitedHub refuses one agent session what a limit of the hub refuses it: the list of signals, the values or the events.
type limitedHub struct {
	*hub.Hub
	session, part string
}

func (h limitedHub) Catalog(ctx context.Context, caller invocation.Principal, request hub.CatalogRequest) (hub.Catalog, error) {
	if h.part == "list" && caller.Session() == h.session {
		return hub.Catalog{}, hub.NewError(hub.ClassTooLarge)
	}
	return h.Hub.Catalog(ctx, caller, request)
}

func (h limitedHub) Read(ctx context.Context, caller invocation.Principal, request hub.ReadRequest) (hub.ReadAnswer, error) {
	part := "values"
	if request.Window.Rows != nil {
		part = "events"
	}
	if h.part == part && caller.Session() == h.session {
		return hub.ReadAnswer{}, hub.NewError(hub.ClassTooLarge)
	}
	return h.Hub.Read(ctx, caller, request)
}

// What a limit of the hub stops can be a limit of one agent's session: it is not kept, so no other is told it.
func TestWhatALimitStoppedForOneAgentIsNotKeptForAnother(t *testing.T) {
	for _, part := range []string{"list", "values", "events"} {
		t.Run(part, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, true, own())
				f.differential()
				source := contextsource.New(contextsource.Config{
					Hub: limitedHub{Hub: f.hub, session: "busy", part: part}, Serves: func(string) bool { return true }, Now: time.Now, AfterFunc: after,
				})
				store := agentcontext.NewStore()
				store.SetSharing(agentcontext.SharingPage)
				f.view = agentcontext.NewView(store, host{}, host{}, host{}, source, host{}, readAt)
				t.Cleanup(f.view.Close)
				f.publish(t, store, "widgets")
				busy := newGate()
				busy.principal = invocation.ForAgent("busy").Principal()

				body, _ := f.agent(t, busy)
				require.Contains(t, body, "too large")
				synctest.Wait()
				body, got := f.agent(t, newGate())

				assert.NotContains(t, body, "too large")
				values, warnings := told(t, got)
				assert.Equal(t, "0.25", values["cpu"])
				assert.Len(t, warnings, 2)
			})
		})
	}
}

// Agents that may read different sources each have what was read for them: one does not take the place of another's.
func TestAgentsWithOtherRightsKeepTheirOwnReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		less := newGate()
		less.untold[bound()] = true
		asked := func() [2]int { return [2]int{len(f.alpha.Queries()), len(f.beta.Queries())} }
		read := func() (string, string) {
			all, _ := f.agent(t, newGate())
			synctest.Wait()
			some, _ := f.agent(t, less)
			synctest.Wait()
			return all, some
		}

		all, some := read()
		first := asked()
		require.Contains(t, all, "remote")
		require.NotContains(t, some, "remote")
		for range 3 {
			again, less := read()
			assert.Equal(t, all, again)
			assert.Equal(t, some, less)
		}

		assert.Equal(t, first, asked(), "no source is asked again for either of them")
	})
}

// A caller that goes away while the source is read says nothing of the source: the next one has it read.
func TestAReadThatItsCallerEndedIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		ctx, cancel := context.WithCancel(t.Context())
		f.failingRows(func(read context.Context) error {
			cancel()
			<-read.Done()
			return read.Err()
		})
		_, err := f.view.Read(ctx, newGate(), "", func([]byte) bool { return true })
		require.ErrorIs(t, err, context.Canceled)
		synctest.Wait()
		f.differential()

		_, got := f.agent(t, newGate())

		_, warnings := told(t, got)
		assert.Equal(t, []string{"newer error", "older warning"}, warnings)
		assert.Equal(t, 2, f.rowQueries())
	})
}

// What is kept of an event is what an answer can hold of it: no credential, and no more than the answer's bytes.
func TestTheTextsOfKeptEventsAreRedactedAndCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		long := "password=hunter2 " + strings.Repeat("restarting ", 500)
		f.alpha.OnQuery(answering(hubtest.Alpha, map[string]any{}, []scripted{{severity.Warning, time.Minute, long}}))

		facts := f.source.Facts(t.Context(), agentcontext.SignalRequest{
			Caller: newGate().Principal(), Plugin: hubtest.Alpha, Subject: hubtest.SubjectOf(hubtest.Alpha, "c1", "widgets", "a"),
			Source: func(string, string) bool { return true }, Current: nil,
		})

		require.Len(t, facts.Events, 1)
		assert.LessOrEqual(t, len(facts.Events[0].Message), 512)
		assert.Contains(t, facts.Events[0].Message, "restarting")
		assert.NotContains(t, facts.Events[0].Message, "hunter2")
	})
}

// recorded are two claims of one signal, of which the page reads the bound source's: the plugin's own is not native.
func (f *fixture) recorded() {
	own := descriptor(hubtest.Alpha, "shared", signals.KindNumeric)
	own.Source.Native = false
	f.alpha.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{own}})
	f.beta.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{descriptor(hubtest.Beta, "shared", signals.KindNumeric)}})
	f.alpha.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		builder := signals.NewNumeric(signals.NumericSpec{Source: own.Source, Signal: "shared", Unit: unit.None})
		n, err := builder.AddSubject(request.Subjects[0].PluginID, request.Subjects[0].Subject)
		if err != nil {
			return signals.QueryResponse{}, err
		}
		builder.Value(n, 1, measured())
		frame, err := builder.Frame()
		return signals.QueryResponse{Frames: []signals.Frame{frame}}, err
	})
	f.beta.OnQuery(answering(hubtest.Beta, map[string]any{"shared": 2.0}, nil))
}

// evaluated is a signal that the plugin only defines and that the bound source computes.
func (f *fixture) evaluated() {
	defined := descriptor(hubtest.Alpha, "shared", signals.KindSeries)
	defined.Recipe = &signals.Recipe{ID: "shared", Unit: unit.None, Evaluator: "beta", Expression: "up"}
	f.alpha.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{defined}})
	f.beta.SetCatalog(signals.Catalog{Evaluators: []signals.Evaluator{{Name: "beta", Source: hubtest.Source(hubtest.Beta)}}})
	f.beta.OnQuery(answering(hubtest.Beta, map[string]any{"shared": 2.0}, nil))
}

// A source that the agent may not read is not asked at all, not even which signals it serves. Where the hub knows without
// a call that the page reads it, from the catalog that it holds or from what the person chose, the signal is not read,
// and never the number that another source holds under the same name. Where nothing is known, the agent is given the
// value of a source that it may read, which says its name.
func TestABlockedSourceIsAskedNothing(t *testing.T) {
	for name, item := range map[string]struct {
		serve  func(*fixture)
		opened bool
		chosen bool
		want   map[string]string
	}{
		"its catalog held":             {serve: (*fixture).recorded, opened: true, want: map[string]string{"shared": "not read "}},
		"its catalog held, a recipe":   {serve: (*fixture).evaluated, opened: true, want: map[string]string{"shared": "not read "}},
		"the person's choice":          {serve: (*fixture).recorded, chosen: true, want: map[string]string{"shared": "not read "}},
		"nothing known":                {serve: (*fixture).recorded, want: map[string]string{"shared": "1"}},
		"nothing known, only a recipe": {serve: (*fixture).evaluated, want: map[string]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var preferences hub.Preferences
				if item.chosen {
					preferences = chosenSource{bound()}
				}
				f := newFixtureOf(t, preferences, true, own(), bound())
				item.serve(f)
				if item.opened {
					page, from, _ := f.shown(t)
					require.Equal(t, map[string]string{"shared": "2"}, page)
					require.Equal(t, hubtest.Beta, from["shared"])
					synctest.Wait()
					time.Sleep(hub.CacheTTL)
				}
				calls := len(f.beta.Calls())
				gate := newGate()
				gate.untold[bound()] = true

				body, got := f.agent(t, gate)

				assert.Equal(t, item.want, valuesOf(t, got), "%s", body)
				assert.Len(t, f.beta.Calls(), calls, "nothing is asked of it")
				for _, trace := range []string{"beta", "c2"} {
					assert.NotContains(t, body, trace)
				}
				if item.want["shared"] == "1" {
					assert.Equal(t, "Lab", got.Values[0].Source)
				}
			})
		})
	}
}

// valuesOf is what each signal reads in got, which is nil where nothing is said of any.
func valuesOf(t *testing.T, got *said) map[string]string {
	t.Helper()
	if got == nil {
		return map[string]string{}
	}
	values, _ := told(t, got)
	return values
}

// chosenSource is what a person chose for every signal: the source of one connection.
type chosenSource struct{ source access.Key }

func (c chosenSource) Prefer(_ access.Key, _ string, candidates []signals.Source) int {
	return slices.IndexFunc(candidates, func(s signals.Source) bool { return s.PluginID == c.source.Plugin })
}

func (c chosenSource) Chosen(access.Key, string) (access.Key, bool) { return c.source, true }

// preferred chooses the source of one plugin, which a test can change.
type preferred struct{ plugin atomic.Value }

func (p *preferred) Prefer(_ access.Key, _ string, candidates []signals.Source) int {
	return slices.IndexFunc(candidates, func(c signals.Source) bool { return c.PluginID == p.plugin.Load() })
}

// changingHub has a choice change between the catalog and the reads.
type changingHub struct {
	*hub.Hub
	after func()
}

func (h changingHub) Catalog(ctx context.Context, caller invocation.Principal, request hub.CatalogRequest) (hub.Catalog, error) {
	out, err := h.Hub.Catalog(ctx, caller, request)
	h.after()
	return out, err
}

// A source that may not be read is not asked for a value, also when the person's choice turns to it during the call.
func TestARefusedSourceIsNotQueriedWhenTheChoiceTurnsToItDuringARead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		choice := new(preferred)
		choice.plugin.Store(hubtest.Alpha)
		f := newFixtureOf(t, choice, true, own(), bound())
		f.alpha.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{descriptor(hubtest.Alpha, "shared", signals.KindNumeric)}})
		f.beta.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{descriptor(hubtest.Beta, "shared", signals.KindNumeric)}})
		f.alpha.OnQuery(answering(hubtest.Alpha, map[string]any{"shared": 1.0}, nil))
		source := contextsource.New(contextsource.Config{
			Hub: changingHub{Hub: f.hub, after: func() { choice.plugin.Store(hubtest.Beta) }}, Serves: func(string) bool { return true }, Now: time.Now, AfterFunc: after,
		})
		store := agentcontext.NewStore()
		store.SetSharing(agentcontext.SharingPage)
		f.view = agentcontext.NewView(store, host{}, host{}, host{}, source, host{}, readAt)
		t.Cleanup(f.view.Close)
		f.publish(t, store, "widgets")
		gate := newGate()
		gate.untold[bound()] = true

		body, got := f.agent(t, gate)

		values, _ := told(t, got)
		assert.Equal(t, map[string]string{"shared": "1"}, values, "%s", body)
		assert.Empty(t, f.beta.Queries())
	})
}

func TestNoProviderIsAskedOfWhatAnAgentMayNotRead(t *testing.T) {
	for name, item := range map[string]struct {
		reads  []access.Key
		serves bool
		typ    string
		deny   func(agentGate)
	}{
		"telemetry off":         {reads: []access.Key{own(), bound()}, serves: true, typ: "widgets", deny: func(g agentGate) { g.untold[own()] = true }},
		"plugin off":            {reads: []access.Key{own(), bound()}, serves: true, typ: "widgets", deny: func(g agentGate) { g.pluginNo[access.Key{Plugin: own().Plugin}] = true }},
		"withheld type":         {reads: []access.Key{own(), bound()}, serves: true, typ: "gadgets", deny: func(agentGate) {}},
		"a plugin of no signal": {reads: []access.Key{own(), bound()}, typ: "widgets", deny: func(agentGate) {}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, item.serves, item.reads...)
				f.differential()
				if item.typ != "widgets" {
					store := agentcontext.NewStore()
					store.SetSharing(agentcontext.SharingPage)
					f.view = agentcontext.NewView(store, host{}, host{}, host{},
						contextsource.New(contextsource.Config{Hub: f.hub, Serves: func(string) bool { return true }, Now: time.Now, AfterFunc: after}), host{}, readAt)
					t.Cleanup(f.view.Close)
					f.publish(t, store, item.typ)
				}
				gate := newGate()
				item.deny(gate)

				body, got := f.agent(t, gate)

				assert.Nil(t, got)
				assert.NotContains(t, body, "signals")
				assert.Empty(t, f.alpha.Calls())
				assert.Empty(t, f.beta.Calls())
			})
		})
	}
}

// Many signals and many events: the first six in the order of the catalog, the five newest warnings, one catalog and one
// read for each of the two, and an answer within its cap.
func TestManySignalsAreCutBeforeTheyAreRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		var catalog signals.Catalog
		values := map[string]any{}
		for i := range 40 {
			id := fmt.Sprintf("value_%02d", i)
			catalog.Descriptors = append(catalog.Descriptors, descriptor(hubtest.Alpha, id, signals.KindNumeric))
			values[id] = float64(i)
		}
		catalog.Descriptors = append(catalog.Descriptors, descriptor(hubtest.Alpha, "events", signals.KindEvents),
			descriptor(hubtest.Alpha, "more_events", signals.KindEvents))
		var events []scripted
		for i := range 30 {
			events = append(events, scripted{severity.Warning, time.Duration(30-i) * time.Second, fmt.Sprintf("warning %02d %s", i, strings.Repeat("m", 2000))})
		}
		f.alpha.SetCatalog(catalog)
		f.alpha.OnQuery(answering(hubtest.Alpha, values, events))

		body, got := f.agent(t, newGate())

		assert.LessOrEqual(t, len(body), 8<<10)
		require.Len(t, got.Values, agentcontext.MaxSignalValues)
		assert.Equal(t, "value_00", got.Values[0].Signal)
		assert.Equal(t, "value_05", got.Values[5].Signal)
		assert.Equal(t, 34, got.MoreSignals)
		require.Len(t, got.Events, agentcontext.MaxSignalEvents)
		assert.True(t, strings.HasPrefix(got.Events[0].Message, "warning 29"), "newest first")
		assert.True(t, strings.HasPrefix(got.Events[4].Message, "warning 25"))
		assert.Equal(t, 25, got.MoreEvents)
		assert.Len(t, f.alpha.Describes(), 1)
		queries := f.alpha.Queries()
		require.Len(t, queries, 2)
		asked := slices.Concat(queries[0].Signals, queries[1].Signals)
		assert.Len(t, asked, agentcontext.MaxSignalValues+1, "no signal beyond the cap is read")
	})
}

// The subject and the focus are read at once: the hub asks a source one time for the values of both, and neither waits
// for the other within the one deadline.
func TestTheSubjectAndTheFocusAreReadAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		store := agentcontext.NewStore()
		store.SetSharing(agentcontext.SharingPage)
		source := contextsource.New(contextsource.Config{Hub: f.hub, Serves: func(string) bool { return true }, Now: time.Now, AfterFunc: after})
		f.view = agentcontext.NewView(store, host{}, host{}, host{}, source, host{}, readAt)
		t.Cleanup(f.view.Close)
		f.publish(t, store, "widgets", `,"focus":`+resourceOf("widgets", "b"))

		body, _ := f.agent(t, newGate())

		assert.Equal(t, 2, strings.Count(body, `"signal":"cpu","source":"Lab","name":"Signal cpu","unit":"none","value":0.25`), "%s", body)
		assert.Len(t, f.alpha.Describes(), 1)
		var values [][]string
		for _, query := range f.alpha.Queries() {
			if query.Window.Current != nil {
				values = append(values, []string{query.Subjects[0].Subject.Reference.Address.ID, query.Subjects[len(query.Subjects)-1].Subject.Reference.Address.ID})
			}
		}
		require.Len(t, values, 1, "one read of values")
		assert.ElementsMatch(t, []string{"a", "b"}, values[0])
	})
}

// A source that does not answer ends at the deadline with the class of the error, and says nothing of its own().
func TestABlockedProviderEndsAtTheDeadline(t *testing.T) {
	for _, stage := range []string{"catalog", "read"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFixture(t, true, own())
				f.differential()
				if stage == "catalog" {
					release := f.alpha.Hold()
					defer release()
				} else {
					f.alpha.OnQuery(func(ctx context.Context, _ signals.QueryRequest) (signals.QueryResponse, error) {
						<-ctx.Done()
						return signals.QueryResponse{}, ctx.Err()
					})
				}
				start := time.Now()

				body, got := f.agent(t, newGate())

				assert.LessOrEqual(t, time.Since(start), 2*time.Second)
				require.NotNil(t, got)
				if stage == "catalog" {
					assert.Contains(t, []string{got.NotRead, strconv.Itoa(got.SourcesNotRead)}, "deadline")
				} else {
					values, _ := told(t, got)
					assert.Equal(t, "not read deadline", values["cpu"], "%s", body)
					assert.Equal(t, "not read: deadline", got.EventsState)
				}
			})
		})
	}
}

func TestAProvidersWordsAreNeverSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true, own())
		f.differential()
		f.alpha.FailQuery(errors.New("token=canary-of-the-provider"))

		body, got := f.agent(t, newGate())

		require.NotNil(t, got)
		assert.NotContains(t, body, "canary")
		values, _ := told(t, got)
		assert.Equal(t, "not read failed", values["cpu"], "%s", body)
		assert.Equal(t, "not read: failed", got.EventsState)
	})
}

var _ agentcontext.Gate = agentGate{}
