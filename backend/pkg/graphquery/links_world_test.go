package graphquery

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The world of a test of the links of the hub: the resources of a scenario of the SDK's conformance, laid out the way the host holds them. A resource that is recorded is in the reference
// history; every resource that carries a key is in the live key index, which holds the keys of every open connection, recorded or not; a resource that is live only is in the index and nowhere
// else. Each (plugin, environment) is a connection, and its resources are the ones it observes.

// linkWindows stands for a native transport. Guest tests supply their own transport and host realm instead.
type linkWindows struct{}

func (linkWindows) HostWindow(p invocation.Principal) bool { return p.Kind() == invocation.KindWindow }

func (linkWindows) AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	scope, ok := ctx.Value(linkWindows{}).(*invocation.Scope)
	if !ok {
		return invocation.WindowIdentity{}, nil, access.ErrNotPermitted
	}
	return invocation.WindowIdentity{}, scope, nil
}

func linkContext(ctx context.Context, scope *invocation.Scope) context.Context {
	return scope.Context(context.WithValue(ctx, linkWindows{}, scope))
}

func linkPolicy(sources access.Sources, policy ...access.Option) *access.Policy {
	options := []access.Option{access.WithWindows(linkWindows{}), access.WithHostWindows(linkWindows{})}
	return access.New(sources, append(options, policy...)...)
}

// worldGate says which connections record.
type worldGate struct{ recorded map[access.Key]bool }

func (g worldGate) Active() bool { return true }

func (g worldGate) Enabled(plugin, connection string) bool {
	return g.recorded[access.Key{Plugin: plugin, Connection: connection}]
}

func (worldGate) ClearedIn([]graphhistory.Environment) graphhistory.Instant { return "" }

func (worldGate) ClearingIn(graphhistory.Environment) bool { return false }

// LinkKind is one fixture declaration, shared by the named connections.
type LinkKind struct {
	Name        string
	Cardinality string
	Strength    string
	Connections []access.Key
}

// worldSource is the host's side of the links of a world: the live index, the rules and the kinds the host stores as a hash.
type worldSource struct {
	*links.Index
	rules     []graphhistory.KeyLinkRule
	sensitive map[string]bool
	// needs names, for a rule, the connections whose declarations make it: it is answered for some connections only when all of them are asked about. A rule it does not name is made by any.
	needs map[string][]access.Key

	kinds    []LinkKind
	declared []ConnectionDeclarations
	mu       sync.Mutex
	left     map[access.Key][]KeyLeft
	person   []access.Key
	recorded map[access.Key][]string
	// bearing are the connections of the world with the types of them that have a resource that holds a key, and unplanned the connections the host has not made a plan of.
	bearing   []KeyBearing
	unplanned map[access.Key]bool
	// hosted are the nodes that the host records of itself.
	hosted []hostgraph.Node
	// holds says of each question, in order, whether the history has accepted the rules in force; past its end it has.
	holds []bool
	// narrowed are the types that a connection follows in some scopes only, and leavesOut the kinds of which a value may be missing.
	narrowed, leavesOut map[string]bool
}

func (s *worldSource) ListsEverywhere(_, _, typ string) bool { return !s.narrowed[typ] }

func (s *worldSource) LeavesOut(_, _, kind string) bool { return s.leavesOut[kind] }

func (s *worldSource) HistoryHolds([]graphhistory.KeyLinkRule) bool {
	if len(s.holds) == 0 {
		return true
	}
	held := s.holds[0]
	s.holds = s.holds[1:]
	return held
}

func (s *worldSource) HostNodes() []hostgraph.Node { return s.hosted }

func (s *worldSource) Follows() bool { return true }

func (s *worldSource) Bearing() []KeyBearing {
	out := slices.Clone(s.bearing)
	for i := range out {
		out[i].Planned = !s.unplanned[access.Key{Plugin: out[i].Plugin, Connection: out[i].Connection}]
	}
	return out
}

// bears lists the types of each connection of a world that have a resource that holds a key; the host's own source is no connection.
func (w *hubWorld) bears() []KeyBearing {
	var out []KeyBearing
	for i := range w.resources {
		r := &w.resources[i]
		if r.Plugin == access.HostPlugin {
			continue
		}
		connection := w.connectionOf(r)
		at := slices.IndexFunc(out, func(one KeyBearing) bool { return one.Plugin == r.Plugin && one.Connection == connection })
		if at < 0 {
			out, at = append(out, KeyBearing{Plugin: r.Plugin, Connection: connection, Planned: true, Types: nil}), len(out)
		}
		if len(r.Keys) > 0 && !slices.Contains(out[at].Types, r.Type) {
			out[at].Types = append(out[at].Types, r.Type)
		}
	}
	return out
}

func (s *worldSource) Rules() []graphhistory.KeyLinkRule { return s.rules }

func (s *worldSource) RulesFor(of []access.Key) []graphhistory.KeyLinkRule {
	return slices.DeleteFunc(slices.Clone(s.rules), func(rule graphhistory.KeyLinkRule) bool {
		return slices.ContainsFunc(s.needs[rule.Name], func(key access.Key) bool { return !slices.Contains(of, key) })
	})
}

func (s *worldSource) Sensitive(kind string) bool { return s.sensitive[kind] }

func (s *worldSource) Declared(allowed []access.Key) []ConnectionDeclarations {
	var out []ConnectionDeclarations
	// A world that declares nothing has a plan of each connection that says so.
	if s.declared == nil {
		for _, key := range allowed {
			out = append(out, ConnectionDeclarations{Plugin: key.Plugin, Connection: key.Connection, Planned: true, Types: nil})
		}
	}
	for _, one := range s.declared {
		if slices.Contains(allowed, access.Key{Plugin: one.Plugin, Connection: one.Connection}) {
			out = append(out, one)
		}
	}
	return out
}

func (s *worldSource) Kinds(allowed []access.Key) []KeyKind {
	var kinds []KeyKind
	for _, kind := range s.kinds {
		if slices.ContainsFunc(kind.Connections, func(key access.Key) bool { return slices.Contains(allowed, key) }) {
			kinds = append(kinds, KeyKind{Name: kind.Name, Cardinality: kind.Cardinality, Strength: kind.Strength, Sensitive: s.Sensitive(kind.Name)})
		}
	}
	return kinds
}

func (s *worldSource) Binding(_ context.Context, plugin, connection, _ string) (string, string, bool) {
	return plugin, "authority:" + connection, true
}

func (s *worldSource) LiveOnly(plugin, connection, typ string) bool {
	return !slices.Contains(s.recorded[access.Key{Plugin: plugin, Connection: connection}], typ)
}

func (s *worldSource) Indexing(plugin, connection string, person bool) LinkIndexing {
	key := access.Key{Plugin: plugin, Connection: connection}
	s.mu.Lock()
	defer s.mu.Unlock()
	if person {
		s.person = append(s.person, key)
	}
	var types []links.TypeState
	for _, state := range s.States(nil) {
		if state.Plugin == plugin && state.Connection == connection {
			types = append(types, state)
		}
	}
	return LinkIndexing{Types: types, Left: s.left[key]}
}

// asked lists the connections that a person's read asked the host to list again.
func (s *worldSource) asked() []access.Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.person)
}

// worldLive walks a connection that the history holds nothing of: the resource alone, with its keys, as a live walk reads them.
type worldLive struct {
	Live
	w *hubWorld
	// declared are the resources that the walk of a linked read finds that a resource declares a relationship to, by the resource.
	declared map[string][]string
	// asked is what the walk of the last linked read was asked for, when the test keeps it.
	asked *LiveRequest
}

func (l worldLive) Linked(_ context.Context, request LiveRequest, roots []resourcev2.ResourceReference, _ []string) (LiveLinked, error) {
	if l.asked != nil {
		*l.asked = request
	}
	out := LiveLinked{Linked: Linked{Roots: make([]LinkedRoot, len(roots))}, Keys: nil, Rest: nil}
	for i := range roots {
		r := l.w.byName(roots[i].Address.Type, roots[i].Address.ID)
		slot := LinkedRoot{Found: true, Nodes: []Node{}, Edges: []Edge{}, Count: Count{N: 0, AtLeast: false}}
		for _, id := range l.declared[r.ID] {
			far := l.w.target(l.w.byID(id))
			key, err := resourcev2.AddressKey(far.Reference.Address)
			if err != nil {
				return LiveLinked{}, err
			}
			slot.Count.N++
			if len(slot.Nodes) == request.MaxNodes {
				if request.Keys {
					out.Rest = uncounted(out.Rest, i, key)
				}
				continue
			}
			slot.Nodes = append(slot.Nodes, Node{
				Resource: Resource{PluginID: far.PluginID, Subject: resourcev2.Subject{Route: far.Route, Reference: far.Reference, Part: nil}, AddressKey: key},
				Depth:    1, State: NodeLive, Unresolved: false, Stub: nil,
			})
			slot.Edges = append(slot.Edges, Edge{Source: 0, Target: len(slot.Nodes), Type: "uses", Label: "", Sense: SenseForward})
		}
		out.Roots[i] = slot
		if request.Keys {
			out.Keys = append(out.Keys, LiveKeys{Node: i, Keys: l.w.keysOf(r)})
		}
	}
	return out, nil
}

// uncounted names one more neighbour of a root that the walk counted and did not list.
func uncounted(rest []LiveRest, node int, key string) []LiveRest {
	if len(rest) == 0 || rest[len(rest)-1].Node != node {
		rest = append(rest, LiveRest{Node: node, AddressKeys: nil})
	}
	rest[len(rest)-1].AddressKeys = append(rest[len(rest)-1].AddressKeys, key)
	return rest
}

func (l worldLive) Neighbourhood(_ context.Context, request LiveRequest) (LiveNeighbourhood, error) {
	r := l.w.byName(request.Target.Reference.Address.Type, request.Target.Reference.Address.ID)
	address := request.Target.Reference.Address
	key, err := resourcev2.AddressKey(address)
	if err != nil {
		return LiveNeighbourhood{}, err
	}
	root := Node{
		Resource: Resource{PluginID: request.Target.PluginID, Subject: resourcev2.Subject{Route: request.Target.Route, Reference: request.Target.Reference, Part: nil}, AddressKey: key},
		Depth:    0, State: NodeLive, Unresolved: false, Stub: nil,
	}
	return LiveNeighbourhood{Nodes: []Node{root}, Keys: []LiveKeys{{Node: 0, Keys: l.w.keysOf(r)}}}, nil
}

// hubWorld is the world of one scenario at one tick, and the hub over it.
type hubWorld struct {
	t         testing.TB
	resources []linktest.Resource
	rules     []graphhistory.KeyLinkRule
	sensitive map[string]bool
	tick      int
	ref       *graphhistorytest.Reference
	src       *worldSource
	hub       *Hub
	gate      worldGate
	envs      map[string]graphhistory.Environment
	denied    map[string]bool
	failures  *recordedFailures
	admitted  []string
	// hostEnv and hostTypes are what the host records of itself: resources of the plugin that stands for the host are in the history, and are the host's own source, not a connection.
	hostEnv   graphhistory.Environment
	hostTypes []string
	// sources are the connections the hub reads, which a test that reads through another connection of the same environment extends.
	sources []accesstest.Connection
}

func graphRules(rules []linktest.Rule) []graphhistory.KeyLinkRule {
	out := make([]graphhistory.KeyLinkRule, len(rules))
	for i, rule := range rules {
		out[i] = graphhistory.KeyLinkRule{
			Name: rule.Name, Join: graphhistory.KeyJoin(rule.Join), Kind: rule.Kind, With: rule.With, Agree: rule.Agree, Relationship: rule.Relationship,
			Sense: graphhistory.Sense(rule.Sense), Strength: graphhistory.KeyStrength(rule.Strength),
		}
	}
	return out
}

// newHubWorld lays out the resources of a scenario as they stand at a tick, and makes the hub over them: a resource that is live only at the tick is in the index alone, and a resource whose
// outside flag is set is one the host's admission refuses the caller.
func newHubWorld(t testing.TB, rules []linktest.Rule, sensitive []string, resources []linktest.Resource, tick int, policy ...access.Option) *hubWorld {
	t.Helper()
	ctx := context.Background()
	ref := graphhistorytest.NewReference()
	t.Cleanup(func() { require.NoError(t, ref.Close(ctx)) })
	w := &hubWorld{
		t: t, resources: resources, rules: graphRules(rules), sensitive: make(map[string]bool), tick: tick, ref: ref, gate: worldGate{recorded: make(map[access.Key]bool)},
		envs: make(map[string]graphhistory.Environment), denied: make(map[string]bool), failures: &recordedFailures{},
	}
	for _, kind := range sensitive {
		w.sensitive[kind] = true
	}
	for i := range resources {
		r := &resources[i]
		if _, made := w.envs[r.Environment]; !made {
			env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
				Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: r.Environment, Strong: true, Exclusive: false}}, DisplayName: r.Environment,
			})
			require.NoError(t, err)
			w.envs[r.Environment] = env
		}
		w.denied[r.Type+"/"+r.Name] = r.Outside
	}
	require.NoError(t, ref.SetKeyLinkRules(ctx, w.rules))
	index := links.New(links.DefaultLimits())
	t.Cleanup(index.Close)
	w.src = &worldSource{
		Index: index, rules: w.rules, sensitive: w.sensitive, left: make(map[access.Key][]KeyLeft), recorded: make(map[access.Key][]string),
		bearing: nil, unplanned: make(map[access.Key]bool), holds: nil,
	}
	w.src.bearing = w.bears()
	connections := w.record()
	if len(w.hostTypes) > 0 {
		policy = append(policy, access.WithHost(accesstest.Hosted(w.hostEnv, w.hostTypes...)))
		w.gate.recorded[access.HostKey()] = true
	}
	w.feed()
	sources := make([]accesstest.Connection, 0, len(connections))
	for _, key := range slices.SortedFunc(maps.Keys(connections), func(a, b access.Key) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	}) {
		sources = append(sources, connections[key])
	}
	w.sources = sources
	w.hub, _ = New(Config{
		Reader: ref, Policy: linkPolicy(accesstest.NewSources(sources...), policy...), Admit: w.admit, Gate: w.gate, Depth: func() int { return 2 }, Report: w.failures,
		Live: worldLive{w: w}, Links: w.src,
	})
	return w
}

// fedMember is a resource that a source tells the live index of.
type fedMember struct {
	scope, name string
	keys        []graphhistory.Key
}

func keyMembers(held []fedMember) []graphextract.KeyMember {
	members := make([]graphextract.KeyMember, len(held))
	for i, one := range held {
		members[i] = graphextract.KeyMember{Scope: one.scope, Name: one.name, Keys: one.keys}
	}
	return members
}

func (w *hubWorld) connectionOf(r *linktest.Resource) string {
	if r.Plugin == access.HostPlugin {
		return access.HostConnection
	}
	return "c-" + r.Environment
}

func (w *hubWorld) stored(kind, value string) string {
	if w.sensitive[kind] {
		return "h1:" + value
	}
	return value
}

// keysOf is the keys a resource carries at the tick, as the history and the index are sent them.
func (w *hubWorld) keysOf(r *linktest.Resource) []graphhistory.Key {
	var keys []graphhistory.Key
	for _, k := range r.Keys {
		if k.Active(w.tick) {
			keys = append(keys, graphhistory.Key{Kind: k.Kind, Value: w.stored(k.Kind, k.Value), Relationship: k.Relationship})
		}
	}
	return keys
}

// record lists the resources that are recorded at the tick in the reference history, and says what each connection observes.
func (w *hubWorld) record() map[access.Key]accesstest.Connection {
	ctx := context.Background()
	connections := make(map[access.Key]accesstest.Connection)
	type population struct{ env, typ string }
	upserts := make(map[population][]graphhistory.Upsert)
	for i := range w.resources {
		r := &w.resources[i]
		key := access.Key{Plugin: r.Plugin, Connection: w.connectionOf(r)}
		held := connections[key]
		held.Key, held.Provider = key, r.Plugin
		if key == access.HostKey() {
			w.hostEnv = w.envs[r.Environment]
			if !slices.Contains(w.hostTypes, r.Type) {
				w.hostTypes = append(w.hostTypes, r.Type)
			}
			upserts[population{r.Environment, r.Type}] = append(upserts[population{r.Environment, r.Type}], graphhistory.Upsert{Scope: scopeKeyOf(r.Scope), Name: r.Name, Keys: w.keysOf(r)})
			w.src.hosted = append(w.src.hosted, hostgraph.Node{Type: r.Type, Scope: scopeKeyOf(r.Scope), Name: r.Name, Keys: w.keysOf(r)})
			continue
		}
		w.gate.recorded[key] = true
		if !r.LiveAt(w.tick) {
			if !slices.ContainsFunc(held.Observed, func(o access.Observed) bool { return o.Type == r.Type }) {
				w.src.recorded[key] = append(w.src.recorded[key], r.Type)
				held.Observed = append(held.Observed, access.Observed{Type: r.Type, Authority: "authority:" + key.Connection, Environment: w.envs[r.Environment], Scopes: []string{""}})
			}
			upserts[population{r.Environment, r.Type}] = append(upserts[population{r.Environment, r.Type}], graphhistory.Upsert{Scope: scopeKeyOf(r.Scope), Name: r.Name, Keys: w.keysOf(r)})
		}
		connections[key] = held
	}
	for _, key := range slices.SortedFunc(maps.Keys(upserts), func(a, b population) int {
		return cmp.Or(cmp.Compare(a.env, b.env), cmp.Compare(a.typ, b.typ))
	}) {
		members := upserts[key]
		pop := graphhistory.Population{Environment: w.envs[key.env], Type: key.typ, Scope: ""}
		require.NoError(w.t, w.ref.BeginSnapshot(pop))
		require.NoError(w.t, w.ref.SnapshotPart(pop, members))
		require.NoError(w.t, w.ref.EndSnapshot(pop, true))
	}
	_ = ctx
	return connections
}

// feed lists every resource that carries a key at the tick in the live index, whether it is recorded or not: the index holds the keys of every open connection.
func (w *hubWorld) feed() {
	type source struct{ plugin, connection, typ string }
	members := make(map[source][]fedMember)
	for i := range w.resources {
		r := &w.resources[i]
		if keys := w.keysOf(r); len(keys) > 0 && r.Plugin != access.HostPlugin {
			id := source{r.Plugin, w.connectionOf(r), r.Type}
			members[id] = append(members[id], fedMember{scope: scopeKeyOf(r.Scope), name: r.Name, keys: keys})
		}
	}
	for id, held := range members {
		key := graphextract.KeySource{Plugin: id.plugin, Connection: id.connection, Type: id.typ, Session: 1, Polled: false}
		w.src.Follow(key, nil)
		w.src.Begin(key, "")
		w.src.Part(key, "", keyMembers(held))
		w.src.End(key, true, time.Unix(1, 0))
	}
}

func (w *hubWorld) admit(_ context.Context, _ string, location access.Location) error {
	w.admitted = append(w.admitted, location.Reference.Address.ID)
	if w.denied[location.Reference.Address.Type+"/"+location.Reference.Address.ID] {
		return resourcev2.NewError("FORBIDDEN", "denied")
	}
	return nil
}

// scopeKeyOf is the scope key of a scope that a scenario names by a word: a resource with none is in no scope.
func scopeKeyOf(scope string) string {
	if scope == "" {
		return ""
	}
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "scope", Value: scope}})
}

func scopeEntriesOf(scope string) []resourcev2.ScopeEntry {
	if scope == "" {
		return nil
	}
	return []resourcev2.ScopeEntry{{Dimension: "scope", Value: scope}}
}

func (w *hubWorld) byName(typ, name string) *linktest.Resource {
	for i := range w.resources {
		if w.resources[i].Type == typ && w.resources[i].Name == name {
			return &w.resources[i]
		}
	}
	w.t.Fatalf("the world has no resource named %q", name)
	return nil
}

func (w *hubWorld) byID(id string) *linktest.Resource {
	for i := range w.resources {
		if w.resources[i].ID == id {
			return &w.resources[i]
		}
	}
	w.t.Fatalf("the world has no resource %q", id)
	return nil
}

// target names a resource of the world as a call does.
func (w *hubWorld) target(r *linktest.Resource) Target {
	address := resourcev2.ResourceAddress{Provider: r.Plugin, Authority: "authority:" + w.connectionOf(r), Type: r.Type, Scope: scopeEntriesOf(r.Scope), ID: r.Name}
	return Target{PluginID: r.Plugin, Route: resourcev2.AccessRoute{Connection: w.connectionOf(r)}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: nil}}
}

// caller makes a caller of a kind with its own call context, as the boundary admits it for a neighbourhood.
func (w *hubWorld) caller(scope *invocation.Scope, r *linktest.Resource) (invocation.Principal, context.Context) {
	w.t.Helper()
	return w.callerFor(OperationNeighbourhood, scope, r)
}

// callerFor makes a caller of a kind with its own call context, as the boundary admits it for an operation.
func (w *hubWorld) callerFor(operation string, scope *invocation.Scope, r *linktest.Resource) (invocation.Principal, context.Context) {
	w.t.Helper()
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(w.t.Context(), scope), operation, invocation.Target{
		Provider: r.Plugin, Connection: w.connectionOf(r), ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(w.t, err)
	return scope.Principal(), ctx
}

// read asks for the neighbourhood of a resource as a caller of a scope.
func (w *hubWorld) read(scope *invocation.Scope, id string, request NeighbourhoodRequest, opts ...Option) (Neighbourhood, error) {
	w.t.Helper()
	r := w.byID(id)
	principal, ctx := w.caller(scope, r)
	request.Target = w.target(r)
	return w.hub.Neighbourhood(ctx, principal, request, opts...)
}

// idOf says which resource of the scenario a node of an answer is.
func (w *hubWorld) idOf(node *Node) (string, bool) {
	if node.Stub != nil || node.Resource.Reference == nil {
		return "", false
	}
	address := node.Resource.Reference.Address
	for i := range w.resources {
		r := &w.resources[i]
		if r.Plugin == node.Resource.PluginID && w.connectionOf(r) == node.Resource.Route.Connection && r.Type == address.Type && r.Name == address.ID && scopeKeyOf(r.Scope) == access.ScopeKey(address.Scope) {
			return r.ID, true
		}
	}
	return "", false
}
