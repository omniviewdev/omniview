package agentcontext

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fakeGate answers as the relay's gate does with no block by default: whatever a test does not take away is allowed,
// also of a plugin and a connection that do not exist.
type fakeGate struct {
	// mu guards what was asked: a watch reads the gate on the view's goroutine.
	mu         sync.Mutex
	sharing    Sharing
	off        map[string]bool // plugins that are switched off
	content    map[string]bool // plugins whose content is switched off
	unseen     map[string]bool // plugin/connection: blocked
	unread     map[string]bool // plugin/connection: seen, and its resources not read
	untold     map[string]bool // plugin/connection: its telemetry not read
	asked      *[]string
	withholdIn *[]resourcev2.ResourceType
}

func newGate() *fakeGate {
	return &fakeGate{
		sharing: SharingSelection, off: map[string]bool{}, content: map[string]bool{}, unseen: map[string]bool{},
		unread: map[string]bool{}, untold: map[string]bool{}, asked: new([]string), withholdIn: new([]resourcev2.ResourceType),
	}
}

func (g *fakeGate) ask(question, plugin, connection string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	*g.asked = append(*g.asked, question+" "+plugin+"/"+connection)
}

func (g *fakeGate) Principal() invocation.Principal { return invocation.Principal{} }
func (g *fakeGate) Sharing() Sharing                { return g.sharing }
func (g *fakeGate) PluginOn(plugin string) bool     { g.ask("on", plugin, ""); return !g.off[plugin] }
func (g *fakeGate) PluginContent(plugin string) bool {
	return !g.off[plugin] && !g.content[plugin]
}

func (g *fakeGate) Sees(plugin, connection string) bool {
	g.ask("sees", plugin, connection)
	return !g.off[plugin] && !g.unseen[plugin+"/"+connection]
}

func (g *fakeGate) ReadsResources(plugin, connection string) bool {
	g.ask("reads", plugin, connection)
	return !g.off[plugin] && !g.unseen[plugin+"/"+connection] && !g.unread[plugin+"/"+connection]
}
func (g *fakeGate) ReadsTelemetry(plugin, connection string) bool {
	g.ask("telemetry", plugin, connection)
	return !g.off[plugin] && !g.unseen[plugin+"/"+connection] && !g.untold[plugin+"/"+connection]
}
func (g *fakeGate) Withholds(kind resourcev2.ResourceType) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	*g.withholdIn = append(*g.withholdIn, kind)
	return kind.HiddenFromAgents()
}
func (g *fakeGate) Budget() agentout.Budget {
	return agentout.Budget{ResponseBytes: agentout.DefaultResponseBytes}
}

// fakeHost is the host's memory: fixture-plugin owns c1 and c2 and borrows lent from other-plugin, which also has a
// connection c1 of its own.
type fakeHost struct {
	mu          sync.Mutex
	plugins     map[string]string
	connections map[string]map[string]string
	types       map[string]resourcev2.ResourceType
	workspaces  []Workspace
	// found is what the checks say of the object of each id. asked are the objects that they were asked of, and followers
	// the views that follow their changes.
	found     map[string]Findings
	owners    map[string]string
	asked     []string
	followers []func()
	followed  int
	// facts answers for the signals of a resource, and nil has nothing to say of any. requests are what was asked.
	facts    func(context.Context, SignalRequest) SignalFacts
	requests []SignalRequest
}

func (h *fakeHost) Facts(ctx context.Context, request SignalRequest) SignalFacts {
	h.mu.Lock()
	h.requests = append(h.requests, request)
	facts := h.facts
	h.mu.Unlock()
	if facts == nil {
		return SignalFacts{}
	}
	return facts(ctx, request)
}

// Findings answers what was put for the object, with the checks that may be named.
func (h *fakeHost) Findings(plugin, connection, typ, addressKey, _ string, named func(string) bool) Findings {
	h.mu.Lock()
	defer h.mu.Unlock()
	var address []any
	id := addressKey
	if err := json.Unmarshal([]byte(addressKey), &address); err == nil && len(address) > 0 {
		id, _ = address[len(address)-1].(string)
	}
	h.asked = append(h.asked, plugin+"/"+connection+"/"+typ+"/"+id)
	out, ok := h.found[plugin+"/"+connection+"/"+id]
	if !ok {
		return Findings{}
	}
	listed := []Finding{}
	for _, one := range out.Listed {
		owner := plugin
		if other, held := h.owners[one.Check]; held {
			owner = other
		}
		if named(owner) && len(listed) < MaxListedFindings {
			listed = append(listed, one)
		}
	}
	out.Listed = listed
	return out
}

func (h *fakeHost) Follow(changed func()) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.followers = append(h.followers, changed)
	h.followed++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.followed--
		h.followers = nil
	}
}

// find puts what the checks say of an object, and tells who follows.
func (h *fakeHost) find(key string, findings Findings) {
	h.mu.Lock()
	h.found[key] = findings
	followers := slices.Clone(h.followers)
	h.mu.Unlock()
	for _, changed := range followers {
		changed()
	}
}

func typeOf(name string) resourcev2.ResourceType {
	var kind resourcev2.ResourceType
	kind.Type = name
	return kind
}

func newHost() *fakeHost {
	hidden := typeOf("gadgets")
	hidden.AgentValues = resourcev2.AgentValuesHidden
	sensitive := typeOf("sprockets")
	sensitive.History = &resourcev2.HistoryPolicy{Sensitive: true}
	host := &fakeHost{
		plugins: map[string]string{"fixture-plugin": "Fixture", "other-plugin": "Other"},
		connections: map[string]map[string]string{
			"fixture-plugin": {"c1": "Lab", "c2": "Field"},
			"other-plugin":   {"c1": "Other lab", "lent": "Lent"},
		},
		types:      map[string]resourcev2.ResourceType{},
		found:      map[string]Findings{},
		owners:     map[string]string{},
		workspaces: []Workspace{{Name: "main", Visible: true}},
	}
	for _, owner := range [][2]string{{"fixture-plugin", "c1"}, {"fixture-plugin", "c2"}, {"other-plugin", "c1"}} {
		for _, kind := range []resourcev2.ResourceType{typeOf("widgets"), hidden, sensitive} {
			host.types[owner[0]+"/"+owner[1]+"/"+kind.Type] = kind
		}
	}
	return host
}

func (h *fakeHost) PluginName(plugin string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	name, ok := h.plugins[plugin]
	return name, ok
}

func (h *fakeHost) Name(plugin, connection string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	name, ok := h.connections[plugin][connection]
	return name, ok
}

func (h *fakeHost) Owners(connection string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var owners []string
	for _, plugin := range []string{"fixture-plugin", "other-plugin"} {
		if _, ok := h.connections[plugin][connection]; ok {
			owners = append(owners, plugin)
		}
	}
	return owners
}

func (h *fakeHost) HeldType(plugin, connection, typ string) (resourcev2.ResourceType, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	kind, ok := h.types[plugin+"/"+connection+"/"+typ]
	return kind, ok
}

func (h *fakeHost) Workspaces() []Workspace {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Workspace(nil), h.workspaces...)
}

// rig is a view of one store over one host.
type rig struct {
	store   *Store
	host    *fakeHost
	view    *View
	windows map[string]Window
}

func newRig(t testing.TB) *rig {
	t.Helper()
	store, host := sharing(SharingSelection), newHost()
	view := NewView(store, host, host, host, host, host, stamp)
	t.Cleanup(view.Close)
	return &rig{store: store, host: host, view: view, windows: map[string]Window{}}
}

// publish sends the record from the window of that name.
func (r *rig) publish(t testing.TB, name string, record any) {
	t.Helper()
	window, open := r.windows[name]
	if !open {
		window = Window{Name: name, Scope: invocation.NewScope(invocation.KindWindow)}
		r.windows[name] = window
	}
	encoded := ""
	if record != nil {
		encoded = encode(t, record)
	}
	require.NoError(t, r.store.Publish(window, encoded, live))
}

func roomFor(limit int) func([]byte) bool {
	return func(body []byte) bool { return len(body) <= limit }
}

// read is the body that gate is answered of the current window, and its tree.
func (r *rig) read(t testing.TB, gate Gate) (string, members) {
	t.Helper()
	return r.readOf(t, gate, "", roomFor(1<<20))
}

func (r *rig) readOf(t testing.TB, gate Gate, window string, fits func([]byte) bool) (string, members) {
	t.Helper()
	body, err := r.view.Read(t.Context(), gate, window, fits)
	require.NoError(t, err)
	var tree members
	require.NoError(t, json.Unmarshal(body, &tree))
	return string(body), tree
}

// page is a record of a page of fixture-plugin on c1 whose every text holds mark.
func pageOf(kind, mark string) members {
	record := members{
		"v": 1, "visit": 2, "unsaved": false, "connection": "c1",
		"page": members{
			"plugin": "fixture-plugin", "contribution": "widgets", "kind": kind, "title": "title-" + mark, "crumbs": []any{"crumb-" + mark},
		},
	}
	return record
}

func subjectOf(connection, typ, id, label string) members {
	subject := members{"kind": "resource", "route": members{"connection": connection}, "reference": members{
		"address": members{"provider": "widgets", "authority": "fixture", "type": typ, "scope": []any{}, "id": id},
	}}
	if label != "" {
		subject["label"] = label
	}
	return subject
}

// detailOf is a detail page on one resource of the type, with every text of it holding mark.
func detailOf(typ, mark string) members {
	record := pageOf("detail", mark)
	subject := subjectOf("c1", typ, "id-"+mark, "label-"+mark)
	subject["part"] = members{"kind": "wheel", "name": "part-" + mark}
	record["subject"] = subject
	return record
}

// number is the whole number at the path.
func number(t testing.TB, tree members, path ...string) int {
	t.Helper()
	value, ok := at(tree, path[:len(path)-1]...)[path[len(path)-1]].(float64)
	require.True(t, ok, "no number at %v", path)
	return int(value)
}

// entries is the list at the path.
func entries(t testing.TB, tree members, path ...string) []any {
	t.Helper()
	value, ok := at(tree, path[:len(path)-1]...)[path[len(path)-1]].([]any)
	require.True(t, ok, "no list at %v", path)
	return value
}

func subjectsWithheld(t testing.TB, tree members) int {
	t.Helper()
	return number(t, tree, "withheld", "subjects")
}

func pagesWithheld(t testing.TB, tree members) int {
	t.Helper()
	return number(t, tree, "withheld", "page")
}

func many(count int) []any {
	out := make([]any, count)
	for i := range out {
		out[i] = subjectOf("c1", "widgets", fmt.Sprintf("id-%02d-%s", i, strings.Repeat("n", 100)), fmt.Sprintf("label-%02d", i))
	}
	return out
}
