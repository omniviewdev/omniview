package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	contextdesktop "github.com/omniviewdev/omniview/backend/pkg/agentcontext/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The proof of page context as a whole: a window of the host sends the record of a detail page through the window
// service, and an MCP client reads it through the relay. What the page shows is what the record, the checks and the
// signals hold here, and every text of it is marked, so that what an agent is given of it can be counted: all of it
// when nothing is kept from the agent, and otherwise a part of that with no trace of the rest, also not in when a
// subscriber is told of a change.

// marked finds every marked text of an answer.
var marked = regexp.MustCompile(`canary[-.a-z]*`)

func marksIn(texts ...string) []string {
	found := map[string]bool{}
	for _, text := range texts {
		for _, mark := range marked.FindAllString(text, -1) {
			found[mark] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// pageSays is the checks and the signals of the page, which count what they are asked.
type pageSays struct {
	mu        sync.Mutex
	finding   string
	followers []func()
	findings  int
	facts     int
}

func (p *pageSays) Findings(plugin, _, _, _, _ string, named func(string) bool) agentcontext.Findings {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.findings++
	out := agentcontext.Findings{Open: 1, Worst: severity.Error, Checks: 2}
	if named(plugin) {
		out.Listed = []agentcontext.Finding{{Check: "canary.check", Title: p.finding, Severity: severity.Error}}
	}
	return out
}

func (p *pageSays) Follow(changed func()) func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.followers = append(p.followers, changed)
	return func() {}
}

// find is a change of what the checks found.
func (p *pageSays) find(title string) {
	p.mu.Lock()
	p.finding = title
	followers := slices.Clone(p.followers)
	p.mu.Unlock()
	for _, changed := range followers {
		changed()
	}
}

// Facts answers as the source of the host does: nothing of a connection that the request does not let it read.
func (p *pageSays) Facts(_ context.Context, request agentcontext.SignalRequest) agentcontext.SignalFacts {
	p.mu.Lock()
	p.facts++
	p.mu.Unlock()
	var out agentcontext.SignalFacts
	connection := request.Subject.Route.Connection
	if !request.Source(request.Plugin, connection) {
		return out
	}
	value := 0.25
	out.Values = []agentcontext.SignalValue{{Plugin: request.Plugin, Connection: connection, ID: "canary.cpu", Name: "canary-signal", Value: &value}}
	out.Events = []agentcontext.SignalEvent{{Plugin: request.Plugin, Severity: severity.Warning, Reason: "canary-reason", Message: "canary-event"}}
	out.EventsAsked = true
	return out
}

func (p *pageSays) asked() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.findings, p.facts
}

// declaredTypes is what the host holds of its types, which a test can declare hidden from agents.
type declaredTypes struct {
	agentcontext.Types
	hidden atomic.Bool
}

func (d *declaredTypes) HeldType(plugin, connection, typ string) (resourcev2.ResourceType, bool) {
	kind, held := d.Types.HeldType(plugin, connection, typ)
	if d.hidden.Load() {
		kind.AgentValues = resourcev2.AgentValuesHidden
	}
	return kind, held
}

// hostWindow is the main window of the host, as far as the realm and the window service ask it.
type hostWindow struct{ application.Window }

func (hostWindow) ID() uint     { return 7 }
func (hostWindow) Name() string { return "main" }
func (hostWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

// proofRig is the relay over the real store, view and window service, with a detail page open.
type proofRig struct {
	*pageRig
	says    *pageSays
	types   *declaredTypes
	service *contextdesktop.Service
	calls   context.Context
	// passWindow is a hidden window that no other watch is of, and told says that the watch of it was told: see looked.
	passWindow agentcontext.Window
	passed     int
	told       chan struct{}
}

// passWindow is the name of the hidden window of [passWindows].
const passWindow = "passes"

// passWindows is the main window and a hidden one. A hidden window is named in no answer of another.
type passWindows struct{}

func (passWindows) Workspaces() []agentcontext.Workspace {
	return []agentcontext.Workspace{{Name: "main", Visible: true}, {Name: passWindow, Visible: false}}
}

func newProofRig(t *testing.T) *proofRig {
	t.Helper()
	port := pagePort(t, "canary-connection", "canary-plugin")
	r := &proofRig{says: &pageSays{finding: "canary-finding"}, types: &declaredTypes{Types: port}}
	r.pageRig = newPageRigOf(t, pagePorts{port: port, types: r.types, health: r.says, signals: r.says, windows: passWindows{}})

	var create func(application.Window)
	realm := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil,
		invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn })))
	r.service = contextdesktop.New(realm, r.store)
	window := hostWindow{}
	create(window)
	r.calls = invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, application.Window(window)), window.ID())
	_, err := r.service.Wants(r.calls, "document-1")
	require.NoError(t, err)
	r.passWindow = agentcontext.Window{Name: passWindow, Scope: invocation.NewScope(invocation.KindWindow), Document: "document-1"}
	r.told = make(chan struct{}, 64)
	cancel, err := r.view.Watch(allSeeing{}, passWindow, func() {
		select {
		case r.told <- struct{}{}:
		default:
		}
	})
	require.NoError(t, err)
	t.Cleanup(cancel)
	return r
}

// looked returns once every watch has looked at what the view held when it was called. Each change of the hidden window's
// record is told to its watch alone, by one pass of the view: the third that is told is of a pass after one that began
// after the call, and so that one has ended.
func (r *proofRig) looked(t *testing.T) {
	t.Helper()
	for len(r.told) > 0 {
		<-r.told
	}
	for range 3 {
		r.passed++
		record := fmt.Sprintf(`{"v":1,"visit":%d,"unsaved":false,"connection":"route-a","page":{"plugin":"fixture","contribution":"items","kind":"custom","title":"%d","crumbs":[]}}`,
			r.passed, r.passed)
		require.NoError(t, r.store.Publish(r.passWindow, record, func() bool { return true }))
		select {
		case <-r.told:
		case <-time.After(eventTimeout):
			t.Fatal("the view told no watch")
		}
	}
}

// send is the window's publication of the record.
func (r *proofRig) send(t *testing.T, record map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	require.NoError(t, r.service.Publish(r.calls, "document-1", string(encoded)))
}

// openDetail is the record of a detail page of the shared corpus, which the deriver of the window makes, moved to the
// fixture's plugin, connection and type, with every text of it marked.
func openDetail(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../backend/pkg/agentcontext/testdata/pagecontext.json")
	require.NoError(t, err)
	var corpus []struct {
		Name   string         `json:"name"`
		Record map[string]any `json:"record"`
	}
	require.NoError(t, json.Unmarshal(raw, &corpus))
	const wanted = "a detail page on a part of a resource, with logs in the panel"
	for _, one := range corpus {
		if one.Name != wanted {
			continue
		}
		record := one.Record
		record["connection"] = contextConnection
		page := membersOf(t, record["page"])
		page["plugin"], page["contribution"], page["title"], page["crumbs"] = contextPlugin, "items", "canary-title", []any{"canary-crumb"}
		move := func(value any, id, label string) map[string]any {
			subject := membersOf(t, value)
			subject["route"] = map[string]any{"connection": contextConnection}
			membersOf(t, subject["reference"])["address"] = map[string]any{
				"provider": "fixture-native", "authority": "fixture", "type": contextType, "scope": []any{}, "id": id,
			}
			subject["label"] = label
			return subject
		}
		subject := move(record["subject"], "canary-object", "canary-label")
		subject["part"] = map[string]any{"kind": "wheel", "name": "canary-part"}
		move(record["focus"], "canary-second", "canary-focus")
		move(membersOf(t, record["panel"])["subject"], "canary-third", "canary-panel")
		record["scope"] = []any{map[string]any{"dimension": "zone", "values": []any{"canary-scope"}}}
		return record
	}
	t.Fatalf("the corpus has no %q", wanted)
	return nil
}

// everySurface is the answer of the resource, of the window's own URI and of the tool, which are one answer.
func everySurface(t *testing.T, session *mcp.ClientSession) string {
	t.Helper()
	current := body(t, readContext(t, session, contextCurrent))
	require.Equal(t, current, body(t, readContext(t, session, contextMain)))
	result := callContext(t, session, map[string]any{})
	require.False(t, result.IsError)
	require.Equal(t, current, body(t, textOf(t, result)))
	require.JSONEq(t, current, structuredJSON(t, result))
	require.LessOrEqual(t, len(current), 8<<10, "an answer is at most 8 KiB")
	return current
}

// partOf requires that everything that restricted says is said by full at the same place, but for the counts of what was
// withheld and the words for why something is not said.
func partOf(t *testing.T, path string, restricted, full any) {
	t.Helper()
	switch part := restricted.(type) {
	case map[string]any:
		whole, ok := full.(map[string]any)
		require.True(t, ok, "%s: %v is no part of %v", path, restricted, full)
		for name, value := range part {
			if name == "withheld" || name == "valuesHidden" || name == "health" && value == "not shown for this type" {
				continue
			}
			require.Contains(t, whole, name, "%s: the whole answer says no such member", path)
			partOf(t, path+"."+name, value, whole[name])
		}
	case []any:
		whole, ok := full.([]any)
		require.True(t, ok && len(part) <= len(whole), "%s: %v is no part of %v", path, restricted, full)
		for i, value := range part {
			partOf(t, path, value, whole[i])
		}
	default:
		require.Equal(t, full, restricted, path)
	}
}

// everyMark is every marked text of the page, of its checks and of its signals.
func everyMark() []string {
	return []string{
		"canary-connection", "canary-crumb", "canary-event", "canary-finding", "canary-focus", "canary-label",
		"canary-object", "canary-panel", "canary-part", "canary-plugin", "canary-reason", "canary-scope", "canary-second",
		"canary-signal", "canary-third", "canary-title", "canary.check", "canary.cpu",
	}
}

// twoChanges are two changes of what a subscriber may not be shown.
type twoChanges struct{ first, second func() }

func TestAnAgentReadsNoMoreOfAPageThanItShows(t *testing.T) {
	r := newProofRig(t)
	r.send(t, openDetail(t))
	session := r.connect(t, nil)

	whole := everySurface(t, session)
	require.Equal(t, everyMark(), marksIn(whole), "%s", whole)
	require.Contains(t, whole, `"health":{"checked":true,"open":1,"severity":"error"`)
	require.Contains(t, whole, `"values":[{"signal":"canary.cpu"`)
	require.True(t, strings.HasSuffix(whole, contextClosingWords), whole)
}

// Each switch of the person, and a type that the host declares hidden, on a page whose subscriber was told of it.
func TestWhatIsKeptFromAnAgentLeavesNoTrace(t *testing.T) {
	withoutSignals := func(mark string) bool {
		return !slices.Contains([]string{"canary.cpu", "canary-signal", "canary-reason", "canary-event"}, mark)
	}
	// Of a hidden type the addresses of its objects are left, and what says where the page is.
	addresses := []string{
		"canary-connection", "canary-object", "canary-plugin", "canary-scope", "canary-second", "canary-third",
	}
	// What the agent is shown nothing of changes: nothing tells a subscriber.
	everything := func(t *testing.T, r *proofRig) twoChanges {
		record := openDetail(t)
		navigate := func(title string) func() {
			return func() {
				membersOf(t, record["page"])["title"] = title
				r.says.find(title)
				r.send(t, record)
			}
		}
		return twoChanges{navigate("canary-beta"), navigate("canary-gamma")}
	}
	for _, item := range []struct {
		name   string
		keep   func(t *testing.T, r *proofRig)
		marks  []string
		absent []string
		// signals is how often the sources of signals are asked for one read of the page.
		signals int
		changes func(t *testing.T, r *proofRig) twoChanges
	}{
		{
			name: "the connection is blocked",
			keep: func(t *testing.T, r *proofRig) {
				require.NoError(t, r.pageRig.service.SetConnectionAccess(r.settingsCtx, contextPlugin, "", contextConnection, actions.AccessBlocked))
			},
			absent:  []string{contextConnection, contextPlugin, "items", `"page":{"kind"`},
			changes: everything,
		},
		{
			name: "the plugin is off",
			keep: func(t *testing.T, r *proofRig) {
				require.NoError(t, r.pageRig.service.SetPluginEnabled(r.settingsCtx, contextPlugin, false))
			},
			absent:  []string{contextConnection, contextPlugin, "items", `"page":{"kind"`},
			changes: everything,
		},
		{
			name: "sharing is off",
			keep: func(t *testing.T, r *proofRig) {
				require.NoError(t, r.pageRig.service.SetContextSharing(r.settingsCtx, SharingOff))
			},
			absent:  []string{contextConnection, contextPlugin, "items", "withheld", "observedAt"},
			changes: everything,
		},
		{
			name: "telemetry is off",
			keep: func(t *testing.T, r *proofRig) {
				require.NoError(t, r.pageRig.service.SetToolOverride(r.settingsCtx, Scope{PluginID: contextPlugin, ConnectionID: contextConnection},
					ident.MCPName(contextPlugin, "resource_"+resourceTelemetryGroup), ToolOverride{Enabled: new(false)}))
			},
			marks:  slices.DeleteFunc(everyMark(), func(mark string) bool { return !withoutSignals(mark) }),
			absent: []string{`"signals"`, "moreSignals", "sourcesNotRead", "eventsState"},
			// A watch reads no signal, whoever may read it: [TestContextUpdatesCoalesce] holds that.
		},
		{
			name: "resource reads are off",
			keep: func(t *testing.T, r *proofRig) {
				require.NoError(t, r.pageRig.service.SetToolOverride(r.settingsCtx, Scope{PluginID: contextPlugin, ConnectionID: contextConnection},
					ident.MCPName(contextPlugin, "resource_"+resourceReadGroup), ToolOverride{Enabled: new(false)}))
			},
			// The agent is told where the person is, and nothing that is on the connection.
			marks:   []string{"canary-connection", "canary-plugin"},
			absent:  []string{`"title"`, `"crumbs"`, `"subject"`, `"focus"`, `"scope"`, `"health"`, `"signals"`},
			changes: everything,
		},
		{
			name: "the plugin's agent content is off",
			keep: func(t *testing.T, r *proofRig) {
				require.NoError(t, r.pageRig.service.SetAgentContent(r.settingsCtx, contextPlugin, false))
			},
			// The plugin's words go: titles, check titles, signal names and the texts of events. The names of resources stay.
			marks: []string{
				"canary-connection", "canary-focus", "canary-label", "canary-object", "canary-panel", "canary-part",
				"canary-plugin", "canary-scope", "canary-second", "canary-third", "canary.cpu",
			},
			absent:  []string{`"title"`, `"crumbs"`, `"contribution"`, `"findings"`, `"reason"`, `"message"`},
			signals: 2,
			changes: everything,
		},
		{
			name:   "the type is hidden",
			keep:   func(_ *testing.T, r *proofRig) { r.types.hidden.Store(true); r.view.Changed() },
			marks:  addresses,
			absent: []string{`"signals"`, `"label"`, `"title"`, `"crumbs"`, `"part"`, `"open"`, `"findings"`},
			changes: func(t *testing.T, r *proofRig) twoChanges {
				record := openDetail(t)
				navigate := func(text string) func() {
					return func() {
						membersOf(t, record["page"])["title"] = text
						membersOf(t, record["subject"])["label"] = text
						r.says.find(text)
						r.send(t, record)
					}
				}
				return twoChanges{navigate("canary-beta"), navigate("canary-gamma")}
			},
		},
	} {
		t.Run(item.name, func(t *testing.T) {
			r := newProofRig(t)
			r.send(t, openDetail(t))
			session := r.connect(t, nil)
			whole := everySurface(t, session)

			item.keep(t, r)
			_, facts := r.says.asked()
			kept := body(t, readContext(t, session, contextCurrent))
			_, factsAfter := r.says.asked()
			require.Equal(t, item.signals, factsAfter-facts, "the sources of signals")

			require.Equal(t, kept, everySurface(t, session))
			require.Equal(t, item.marks, append([]string(nil), marksIn(kept)...), "%s", kept)
			for _, absent := range item.absent {
				require.NotContains(t, kept, absent)
			}
			if item.name == "sharing is off" {
				require.JSONEq(t, `{"sharing":"off","note":"Context sharing is off."}`, kept)
			} else {
				var restricted, full any
				require.NoError(t, json.Unmarshal([]byte(kept), &restricted))
				require.NoError(t, json.Unmarshal([]byte(whole), &full))
				// The time of a read is the same here: the view's clock does not move.
				partOf(t, "answer", restricted, full)
			}

			if item.changes == nil {
				return
			}
			c := r.connectWatching(t, "")
			c.subscribe(t, contextCurrent)
			r.clock.Advance(resourceUpdateInterval)
			changed := item.changes(t, r)
			if item.name == "sharing is off" {
				changed.first()
				changed.second()
				_, held := r.store.Get("main")
				require.False(t, held, "nothing is held while sharing is off")
			} else {
				for _, change := range []func(){changed.first, changed.second} {
					change()
					r.looked(t)
				}
			}
			r.quiet(t, c)
		})
	}
}

// A subscriber is told of the changes of a second once, and of no read of a signal: the budgets as counts of calls.
func TestContextUpdatesCoalesce(t *testing.T) {
	r := newProofRig(t)
	record := openDetail(t)
	r.send(t, record)
	c := r.connectWatching(t, "")
	c.subscribe(t, contextCurrent)
	title := func(text string) func() {
		return func() {
			membersOf(t, record["page"])["title"] = text
			r.send(t, record)
		}
	}
	r.clock.Advance(resourceUpdateInterval)
	title("canary-one")()
	c.expect(t, contextCurrent)

	for _, text := range []string{"canary-two", "canary-three", "canary-four", "canary-five"} {
		title(text)()
		r.looked(t)
	}
	r.quiet(t, c)
	r.clock.Advance(resourceUpdateInterval)
	c.expect(t, contextCurrent)
	r.quiet(t, c)

	// Idle says nothing, and publishes and watches read no signal.
	r.clock.Advance(time.Hour)
	r.quiet(t, c)
	_, facts := r.says.asked()
	require.Zero(t, facts, "no read of a signal without a read of the page")

	// A read asks of the subject and of the focus, once each.
	findings, _ := r.says.asked()
	readContext(t, c, contextCurrent)
	after, facts := r.says.asked()
	require.Equal(t, 2, facts)
	require.GreaterOrEqual(t, after-findings, 2)
}
