package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// requesterSourceProvider is a source provider that remembers who each of its upstream opens ran as: the requester a plugin sees on the
// session of the call that opens a stream. It tells which principal a shared session's upstream carries.
type requesterSourceProvider struct {
	*scriptedSourceProvider
	mu         sync.Mutex
	requesters []string
}

func (p *requesterSourceProvider) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	session, _ := resourcev2.SessionFromContext(ctx)
	p.mu.Lock()
	p.requesters = append(p.requesters, session.RequesterID)
	p.mu.Unlock()
	return p.scriptedSourceProvider.OpenSourceStream(ctx, request)
}

// drain returns the streams that were opened since the last call, in the order they were opened, with the requester each ran as.
func (p *requesterSourceProvider) drain() ([]scriptedSourceOpen, []string) {
	var opens []scriptedSourceOpen
	for {
		select {
		case open := <-p.opens:
			opens = append(opens, open)
			continue
		default:
		}
		break
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	requesters := slices.Clone(p.requesters)
	p.requesters = nil
	return opens, requesters
}

func newRequesterProvider(plugin string) *requesterSourceProvider {
	base := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog(plugin, "native::Pod")
			catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
			return catalog, nil
		},
	}
	return &requesterSourceProvider{scriptedSourceProvider: &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 16)}}
}

var errDeliveryHidden = errors.New("the host's authorizer hides the connection from this caller")

// deliveryRules is the authorizer the delivery table runs under: the reach of each kind of caller as the rules of the access package say it, applied to the
// operations that open and read a source view. A person (the host and a window) reads every connection; the UI and the backend of a plugin read the
// connections of their own plugin; an agent reads the connections the policy for agents allows (here, the connection conn-1); an automation reads the one
// connection of its grant. hidden names callers (by owner) that the authorizer refuses a connection, whatever their kind: a caller that was revoked.
func deliveryRules(hidden map[string]string) invocation.Authorizer {
	return invocation.AuthorizeFunc(func(p invocation.Principal, _ string, target invocation.Target) error {
		if hidden[p.Owner()] == target.Connection && target.Connection != "" {
			return errDeliveryHidden
		}
		switch p.Kind() {
		case invocation.KindHost, invocation.KindWindow:
			return nil
		case invocation.KindPluginUI, invocation.KindPlugin:
			if target.Provider == p.Plugin() {
				return nil
			}
		case invocation.KindAgent:
			if target.Connection == "conn-1" {
				return nil
			}
		case invocation.KindAutomation:
			_, plugin, connection := p.Grant()
			if target.Provider == plugin && target.Connection == connection {
				return nil
			}
		}
		return errDeliveryHidden
	})
}

// deliveryAuthority makes the authorizer that a run of the table is under, for the callers that take part in it.
type deliveryAuthority func(hidden map[string]string, callers ...deliveryCaller) invocation.Authorizer

// policyModel is the reach of each kind of caller as the rules of the access package say it.
func policyModel(hidden map[string]string, _ ...deliveryCaller) invocation.Authorizer {
	return deliveryRules(hidden)
}

// relayShape is the reach that production gives the operations that open and read a source view. The host and the windows read what they ask; a call of an agent is
// admitted for the operations that the relay bound it to, and for the connection of its policy; the UI and the backend of a plugin, and an automation, are admitted none
// (the relay's authority admits no other kind, and an automation is refused the operation of opening a source). The callers are bound the way the relay binds the
// calls of agents, except the ones that the table revokes. The relay cannot be imported here (it imports this package), so this is its shape and not its code.
func relayShape(hidden map[string]string, callers ...deliveryCaller) invocation.Authorizer {
	relay := newBoundCalls()
	for _, caller := range callers {
		if hidden[caller.scope.Principal().Owner()] == "" {
			relay.bind(caller.scope, "viewdata.Open", "viewdata.Sync", "viewdata.Close")
		}
	}
	return invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		if hidden[p.Owner()] == target.Connection && target.Connection != "" {
			return errDeliveryHidden
		}
		return relay.Authorize(p, operation, target)
	})
}

// deliveryCaller is one principal of the table and how the table names it.
type deliveryCaller struct {
	name  string
	scope *invocation.Scope
}

func (c deliveryCaller) context(parent context.Context) context.Context {
	return c.scope.Context(parent)
}

// A kind of caller of the table, with the principal that is "the caller" and one that is "another principal of the same audience": a second host
// principal, a second window, the UI of the same plugin in another window, another call of the same plugin, another call of the same agent session, another
// scope of the same grant.
type deliveryKind struct {
	kind    invocation.Kind
	self    func() deliveryCaller
	sibling func() deliveryCaller
}

func deliveryKinds() []deliveryKind {
	grant := invocation.NewGrantHandle("grant-0001", "p1", "conn-1")
	pluginUI := func() deliveryCaller {
		window := invocation.ForWindow(nil, "", nil)
		return deliveryCaller{"plugin-ui p1", invocation.ForPluginUI("p1", window.Principal())}
	}
	return []deliveryKind{
		{invocation.KindHost, func() deliveryCaller { return deliveryCaller{"host", invocation.NewScope(invocation.KindHost)} },
			func() deliveryCaller { return deliveryCaller{"host 2", invocation.NewScope(invocation.KindHost)} }},
		{invocation.KindWindow, func() deliveryCaller { return deliveryCaller{"window", invocation.NewScope(invocation.KindWindow)} },
			func() deliveryCaller { return deliveryCaller{"window 2", invocation.NewScope(invocation.KindWindow)} }},
		{invocation.KindPluginUI, pluginUI, pluginUI},
		{invocation.KindPlugin, func() deliveryCaller { return deliveryCaller{"plugin p1", invocation.ForPlugin("p1")} },
			func() deliveryCaller { return deliveryCaller{"plugin p1 again", invocation.ForPlugin("p1")} }},
		{invocation.KindAgent, func() deliveryCaller { return deliveryCaller{"agent s1", invocation.ForAgent("s1")} },
			func() deliveryCaller { return deliveryCaller{"agent s1 again", invocation.ForAgent("s1")} }},
		{invocation.KindAutomation, func() deliveryCaller { return deliveryCaller{"automation g1", invocation.ForAutomation(grant)} },
			func() deliveryCaller { return deliveryCaller{"automation g1 again", invocation.ForAutomation(grant)} }},
	}
}

// What one caller meets when it opens the view of a target that another principal, the holder, already reads.
type deliveryOutcome struct {
	// result is "refused" (the caller got no view), "shared" (it reads the session of the holder: one upstream serves both) or "own" (it reads a session of its
	// own: a second upstream).
	result string
	// requester is who the upstream that serves the caller ran as, when it has one.
	requester string
	// rows are the rows that reached the caller's view, named by the upstream that sent them.
	rows string
	// touchesHolder says that the caller could sync the holder's view by its id.
	touchesHolder bool
	// heard says which windows were told the events of the caller's view, for the cells that ask.
	heard string
	// sameAudience and samePrincipal say how the caller and the holder are related: whether the rules put them in one audience, and whether they are one principal.
	sameAudience, samePrincipal bool
}

func (o deliveryOutcome) String() string {
	if o.result == "refused" {
		return "refused"
	}
	if o.heard != "" {
		return o.heard
	}
	cell := o.result + "(" + o.requester + ")"
	if o.touchesHolder {
		cell += " +holder's view"
	}
	return cell
}

type deliveryScenario struct {
	column string
	// holder says who reads the target first, given the caller's kind.
	holder func(kind deliveryKind, caller deliveryCaller) deliveryCaller
	plugin string
	// connection is the target: conn-1 of p1 is the one that every kind of caller may read under the rules above.
	connection string
	// revoked makes the authorizer refuse the caller the connection.
	revoked bool
	// lingers makes the holder leave before the caller comes: the session of the holder has no reader, and the caller meets it while it lingers.
	lingers bool
	// targeted makes the cell say which windows were told the events of the caller's view.
	targeted bool
}

func deliveryScenarios() []deliveryScenario {
	own := func(_ deliveryKind, caller deliveryCaller) deliveryCaller { return caller }
	return []deliveryScenario{
		{column: "own records", holder: own, plugin: "p1", connection: "conn-1"},
		{column: "same audience, other owner", holder: func(kind deliveryKind, _ deliveryCaller) deliveryCaller { return kind.sibling() }, plugin: "p1", connection: "conn-1"},
		{column: "another window's", holder: func(deliveryKind, deliveryCaller) deliveryCaller {
			return deliveryCaller{"another window", invocation.NewScope(invocation.KindWindow)}
		}, plugin: "p1", connection: "conn-1"},
		{column: "another plugin's", holder: func(deliveryKind, deliveryCaller) deliveryCaller {
			return deliveryCaller{"plugin p2", invocation.ForPlugin("p2")}
		}, plugin: "p2", connection: "conn-p2"},
		{column: "another session's", holder: func(deliveryKind, deliveryCaller) deliveryCaller {
			return deliveryCaller{"agent s2", invocation.ForAgent("s2")}
		}, plugin: "p1", connection: "conn-1"},
		{column: "hidden connection", holder: func(kind deliveryKind, _ deliveryCaller) deliveryCaller { return kind.sibling() }, plugin: "p1", connection: "conn-1", revoked: true},
		{column: "after the holder left", holder: func(kind deliveryKind, _ deliveryCaller) deliveryCaller { return kind.sibling() }, plugin: "p1", connection: "conn-1", lingers: true},
		{column: "events of its views told to", holder: func(kind deliveryKind, _ deliveryCaller) deliveryCaller { return kind.sibling() }, plugin: "p1", connection: "conn-1", targeted: true},
	}
}

// deliveryViewWindows gives each owner a window of its own, as the realm of windows does. Each window records what it is told, so that who heard what is read from it, and tells the
// emitter, so that the rows of a view are read where a test reads them.
type deliveryViewWindows struct {
	emitter EventEmitter
	mu      sync.Mutex
	windows map[string]*deliveredWindow
}

func (w *deliveryViewWindows) WindowOf(owner string) (application.Window, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.windows[owner] == nil {
		w.windows[owner] = newDeliveredWindow()
	}
	return &forwardingWindow{deliveredWindow: w.windows[owner], emitter: w.emitter}, nil
}

// heardBy lists the owners whose window was told an event of the view.
func (w *deliveryViewWindows) heardBy(view string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var owners []string
	for owner, window := range w.windows {
		for _, batch := range window.told() {
			if slices.ContainsFunc(batch, func(told string) bool { return strings.HasPrefix(told, view+"/") }) {
				owners = append(owners, owner)
				break
			}
		}
	}
	return owners
}

type forwardingWindow struct {
	*deliveredWindow
	emitter EventEmitter
}

func (w *forwardingWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.deliveredWindow.DispatchWailsEvent(event)
	batch, _ := event.Data.(viewdata.Batch)
	for _, view := range batch.Events {
		w.emitter.Emit(view.ViewID, view)
	}
}

// runDeliveryCell opens the view of one target for the holder and then for the caller, feeds every upstream that was opened one row named for it, and reports
// what the caller met, under the authorizer that authority makes.
func runDeliveryCell(t *testing.T, kind deliveryKind, scenario deliveryScenario, authority deliveryAuthority) deliveryOutcome {
	t.Helper()
	var outcome deliveryOutcome
	synctest.Test(t, func(t *testing.T) {
		ctrl, events := newTestControllerWithEmitter(t)
		views := &deliveryViewWindows{emitter: events, mu: sync.Mutex{}, windows: make(map[string]*deliveredWindow)}
		if scenario.targeted {
			ctrl.sources.delivery = viewdata.NewDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner)
		}
		ctrl.sources.delivery.SetWindows(views)
		providers := map[string]*requesterSourceProvider{"p1": newRequesterProvider("p1"), "p2": newRequesterProvider("p2")}
		for plugin, provider := range providers {
			registerMockPlugin(ctrl, plugin, provider)
		}
		target := admittedReadTarget(t, ctrl, scenario.plugin, scenario.connection, "native::Pod")
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}

		caller := kind.self()
		holder := scenario.holder(kind, caller)
		hidden := map[string]string{}
		if scenario.revoked {
			hidden[caller.scope.Principal().Owner()] = scenario.connection
		}
		ctrl.boundary = invocation.NewBoundary(authority(hidden, caller, holder))
		holderCtx, callerCtx := holder.context(t.Context()), caller.context(t.Context())
		outcome.sameAudience = access.AudienceOf(holder.scope.Principal()) == access.AudienceOf(caller.scope.Principal())
		outcome.samePrincipal = holder.scope.Principal() == caller.scope.Principal()

		if scenario.lingers {
			feed := func(open scriptedSourceOpen, id string) {
				record := sourceTestRecord(open.request.Target, id, "")
				sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			}
			holderView, holderErr := ctrl.openView(holderCtx, scenario.plugin, request)
			synctest.Wait()
			if holderErr != nil {
				outcome.result = "refused"
				return
			}
			held, heldBy := providers[scenario.plugin].drain()
			require.Len(t, held, 1)
			feed(held[0], "row-0")
			synctest.Wait()
			require.NoError(t, ctrl.closeView(holderCtx, scenario.plugin, holderView.ViewID))
			synctest.Wait()
			callerView, callerErr := ctrl.openView(callerCtx, scenario.plugin, request)
			synctest.Wait()
			if callerErr != nil {
				outcome.result = "refused"
				return
			}
			outcome.result, outcome.requester = "shared", heldBy[0]
			serving := 0
			if fresh, freshBy := providers[scenario.plugin].drain(); len(fresh) > 0 {
				outcome.result, outcome.requester, serving = "own", freshBy[0], 1
				feed(fresh[0], "row-1")
			}
			synctest.Wait()
			require.NoError(t, ctrl.syncView(callerCtx, scenario.plugin, callerView.ViewID))
			synctest.Wait()
			outcome.rows = strings.Join(rowIDs(t, events, callerView.ViewID), ",")
			require.Equal(t, fmt.Sprintf("row-%d", serving), outcome.rows, "the caller reads the rows of the session that serves it, and of none other")
			require.NoError(t, ctrl.closeView(callerCtx, scenario.plugin, callerView.ViewID))
			return
		}

		holderView, holderErr := ctrl.openView(holderCtx, scenario.plugin, request)
		synctest.Wait()
		callerView, callerErr := ctrl.openView(callerCtx, scenario.plugin, request)
		synctest.Wait()
		if callerErr != nil {
			outcome.result = "refused"
			if holderErr == nil {
				require.NoError(t, ctrl.closeView(holderCtx, scenario.plugin, holderView.ViewID))
			}
			return
		}
		opens, requesters := providers[scenario.plugin].drain()
		require.NotEmpty(t, opens, "an admitted caller is served by an upstream")
		require.Len(t, requesters, len(opens))
		serving := len(opens) - 1
		outcome.result = "own"
		if holderErr == nil && len(opens) == 1 {
			serving, outcome.result = 0, "shared"
		}
		outcome.requester = requesters[serving]
		for i, open := range opens {
			record := sourceTestRecord(open.request.Target, fmt.Sprintf("row-%d", i), "")
			sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
			sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		}
		synctest.Wait()
		require.NoError(t, ctrl.syncView(callerCtx, scenario.plugin, callerView.ViewID))
		synctest.Wait()
		if scenario.targeted {
			time.Sleep(viewdata.BatchInterval)
			synctest.Wait()
			require.Positive(t, sourceViewEventCount(events, callerView.ViewID, "snapshotEnd"))
		}
		outcome.rows = strings.Join(rowIDs(t, events, callerView.ViewID), ",")
		require.Equal(t, fmt.Sprintf("row-%d", serving), outcome.rows, "the caller reads the rows of the upstream that serves it, and of none other")
		if scenario.targeted {
			outcome.heard = "other windows too"
			if heard := views.heardBy(callerView.ViewID); len(heard) == 1 && heard[0] == caller.scope.Principal().Owner() {
				outcome.heard = "its own window only"
			}
		}
		if holderErr == nil {
			outcome.touchesHolder = ctrl.syncView(callerCtx, scenario.plugin, holderView.ViewID) == nil
			require.NoError(t, ctrl.closeView(holderCtx, scenario.plugin, holderView.ViewID))
		}
		require.NoError(t, ctrl.closeView(callerCtx, scenario.plugin, callerView.ViewID))
	})
	return outcome
}

// rowIDs are the ids of the rows that a view's snapshots delivered, once each and in order.
func rowIDs(t *testing.T, events *recordingEmitter, topic string) []string {
	t.Helper()
	var rows []string
	for _, emitted := range events.EventsWithKey(topic) {
		for _, record := range requireSourceViewEvent(t, emitted).Records {
			rows = append(rows, record.Record.Reference.Address.ID)
		}
	}
	sort.Strings(rows)
	return slices.Compact(rows)
}

// deliveryTable is who reads whose records: for each kind of caller (rows) and each kind of records it asks for (columns), what the caller meets when it opens the
// view of a target that another principal, the holder, already reads. "refused" is no view, "own" a session of the caller's own and "shared" the session of the holder;
// the requester in brackets is who the upstream that serves the caller runs as, and "+holder's view" says the caller could use the holder's view by its id.
//
// The "before" column was read from the code of the commit before the session key lost its owner (225a99229), by running this test against it. The "after" column is what
// the code does now, and the test holds it. What changed, and nothing else:
//
//   - the person's audience, the host and its windows, shares one session: a window and the host, and two windows, read one upstream;
//   - the UI and the backend of one plugin share one, and so do two calls of one agent session: the cells of "same audience, other owner";
//   - the upstream of a session runs as the principal of the session, never as its opener: "window" for the person, "plugin" for a plugin, "agent" for an agent session;
//   - an automation reads no view: the calls of an automation are an action run's, and the coordinator refuses it whatever the host's authorizer says.
//
// A caller of another audience never reads a session, a view of another principal is never open to a caller, and a connection hidden from a caller stays hidden when
// another principal of its audience reads it.
//
// The last two columns are for a session with no reader and for the delivery of events to the window that owns a view. "after the holder left": the holder reads, leaves, and the
// caller then opens the view of the same target. A session with no reader stays for a person or a plugin, so the caller joins the session of its audience and reads what it holds,
// where it opened a session of its own before; an agent's goes with its last call, whose authority it reads under. No caller reads the rows of a session that its principal is not admitted to. "events of its views told to": which windows are told
// the events of the caller's view, with a window of its own for the caller and for the holder; before, every event of a view went to a topic that every listener of the event bus
// hears. The "before" of these two columns was observed: the cells were run against the code of main at the commit this change is built on (c87910bfd), with this harness but for the
// windows (main has none: the events of a view were emitted on the host's emitter, under the topic of the view). Every cell but the automation's, which main refused too, gave the
// "before" written here: the session closed with its last reader, and the events of a view went to the host's emitter, which every listener of the event bus hears.
//
// The table is the policy model of the access package: the rows of the UI and the backend of a plugin, and of an automation, are cells that production never reaches,
// because it admits none of those kinds to a view. TestDeliveryTableUnderTheShapeOfTheRelay runs the table under the shape production gives the authorizer: those rows are
// refused there, and the rows of the others (the host, the windows and the calls the relay bound for an agent) are the table's.
const deliveryTable = `
host       | own records                | shared(host) +holder's view      | shared(window) +holder's view
host       | same audience, other owner | own(host)                        | shared(window)
host       | another window's           | own(host)                        | shared(window)
host       | another plugin's           | own(host)                        | own(window)
host       | another session's          | own(host)                        | own(window)
host       | hidden connection          | refused                          | refused
window     | own records                | shared(window) +holder's view    | shared(window) +holder's view
window     | same audience, other owner | own(window)                      | shared(window)
window     | another window's           | own(window)                      | shared(window)
window     | another plugin's           | own(window)                      | own(window)
window     | another session's          | own(window)                      | own(window)
window     | hidden connection          | refused                          | refused
plugin-ui  | own records                | shared(plugin-ui) +holder's view | shared(plugin) +holder's view
plugin-ui  | same audience, other owner | own(plugin-ui)                   | shared(plugin)
plugin-ui  | another window's           | own(plugin-ui)                   | own(plugin)
plugin-ui  | another plugin's           | refused                          | refused
plugin-ui  | another session's          | own(plugin-ui)                   | own(plugin)
plugin-ui  | hidden connection          | refused                          | refused
plugin     | own records                | shared(plugin) +holder's view    | shared(plugin) +holder's view
plugin     | same audience, other owner | own(plugin)                      | shared(plugin)
plugin     | another window's           | own(plugin)                      | own(plugin)
plugin     | another plugin's           | refused                          | refused
plugin     | another session's          | own(plugin)                      | own(plugin)
plugin     | hidden connection          | refused                          | refused
agent      | own records                | shared(agent) +holder's view     | shared(agent) +holder's view
agent      | same audience, other owner | own(agent)                       | shared(agent)
agent      | another window's           | own(agent)                       | own(agent)
agent      | another plugin's           | refused                          | refused
agent      | another session's          | own(agent)                       | own(agent)
agent      | hidden connection          | refused                          | refused
automation | own records                | shared(automation) +holder's view | refused
automation | same audience, other owner | own(automation)                  | refused
automation | another window's           | own(automation)                  | refused
automation | another plugin's           | refused                          | refused
automation | another session's          | own(automation)                  | refused
automation | hidden connection          | refused                          | refused
host       | after the holder left      | own(window)                      | shared(window)
window     | after the holder left      | own(window)                      | shared(window)
plugin-ui  | after the holder left      | own(plugin)                      | shared(plugin)
plugin     | after the holder left      | own(plugin)                      | shared(plugin)
agent      | after the holder left      | own(agent)                       | own(agent)
automation | after the holder left      | refused                          | refused
host       | events of its views told to | other windows too               | its own window only
window     | events of its views told to | other windows too               | its own window only
plugin-ui  | events of its views told to | other windows too               | its own window only
plugin     | events of its views told to | other windows too               | its own window only
agent      | events of its views told to | other windows too               | its own window only
automation | events of its views told to | refused                         | refused
`

// resultOf is the first word of a cell of the table: refused, own or shared.
func resultOf(cell string) string {
	word, _, _ := strings.Cut(cell, "(")
	return strings.TrimSpace(word)
}

type deliveryRow struct{ before, after string }

// parseDeliveryTable reads the table by the name of its cells: the kind of the caller and the kind of the records, as "kind/records".
func parseDeliveryTable(t *testing.T) map[string]deliveryRow {
	t.Helper()
	golden := map[string]deliveryRow{}
	for _, line := range strings.Split(strings.TrimSpace(deliveryTable), "\n") {
		cells := strings.Split(line, " | ")
		require.Len(t, cells, 4, line)
		golden[strings.TrimSpace(cells[0])+"/"+strings.TrimSpace(cells[1])] = deliveryRow{before: strings.TrimSpace(cells[2]), after: strings.TrimSpace(cells[3])}
	}
	require.Len(t, golden, len(deliveryKinds())*len(deliveryScenarios()), "every kind of caller has a cell for every kind of records")
	return golden
}

// Under the shape that production gives the authorizer, the kinds that it never admits to a view are refused every cell, and every cell of the others is the table's.
func TestDeliveryTableUnderTheShapeOfTheRelay(t *testing.T) {
	golden := parseDeliveryTable(t)
	for _, kind := range deliveryKinds() {
		for _, scenario := range deliveryScenarios() {
			name := string(kind.kind) + "/" + scenario.column
			t.Run(name, func(t *testing.T) {
				got := runDeliveryCell(t, kind, scenario, relayShape)
				switch kind.kind {
				case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAutomation:
					require.Equal(t, "refused", got.String(), "production admits no caller of this kind to a view")
				case invocation.KindHost, invocation.KindWindow, invocation.KindAgent:
					require.Equal(t, golden[name].after, got.String())
				}
			})
		}
	}
}

func TestDeliveryTablePageCell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		rig.ctrl.boundary = invocation.NewBoundary(deliveryRules(nil))
		first, ctx := rig.window(t)
		second, other := rig.window(t)
		d := newDeliveryUnderTest()
		rig.ctrl.sources.delivery = d.Delivery
		page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
		d.windows.reach(first.Principal().Owner(), page)
		d.windows.reach(second.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
		// The page listens once the snapshot is committed: rows that are told while it is read are a delivery of their own.
		arm := rig.ctrl.ViewArm()
		view, err := arm.Open(ctx, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NoError(t, err)
		snapshot(sourceNextOpen(t, rig.provider.scriptedSourceProvider), "private")
		synctest.Wait()
		require.NoError(t, arm.Sync(ctx, view.ViewID))
		synctest.Wait()
		require.Equal(t, [][]any{{viewdata.Batch{}}}, page.global)
		d.clock.advance(d.interval)
		require.Equal(t, []string{viewdata.EventViewData}, page.named, "the row and completion need one wakeup")
		require.Equal(t, [][]any{{viewdata.Batch{}}}, page.global)
		ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
		foreign, err := rig.ctrl.pullViewEvents(other, ids, since)
		require.NoError(t, err)
		require.Empty(t, foreign)
		own, err := rig.ctrl.pullViewEvents(ctx, ids, since)
		require.NoError(t, err)
		require.Equal(t, []string{view.ViewID + "/snapshot/1", view.ViewID + "/snapshotEnd/2"}, eventsOf(own.Events))
		require.Equal(t, "private", own.Events[0].Records[0].Record.Reference.Address.ID)
	})
}

func TestDeliveryTable(t *testing.T) {
	golden := parseDeliveryTable(t)
	for _, kind := range deliveryKinds() {
		for _, scenario := range deliveryScenarios() {
			name := string(kind.kind) + "/" + scenario.column
			t.Run(name, func(t *testing.T) {
				expected, known := golden[name]
				require.True(t, known)
				got := runDeliveryCell(t, kind, scenario, policyModel)
				require.Equal(t, expected.after, got.String())
				before, after := resultOf(expected.before), resultOf(expected.after)
				switch {
				case before == "refused":
					require.Equal(t, "refused", after, "nothing is delivered that was not delivered before")
				case after == "refused":
					require.Equal(t, invocation.KindAutomation, kind.kind, "the one caller that is refused what it had before")
				case before == "own" && after == "shared":
					require.True(t, got.sameAudience, "a session is newly shared only inside one audience")
				}
				if got.result == "shared" {
					require.True(t, got.sameAudience, "a session is shared only inside one audience")
				}
				if got.touchesHolder {
					require.True(t, got.samePrincipal, "a view is open to the principal that opened it and to no other")
				}
			})
		}
	}
}
