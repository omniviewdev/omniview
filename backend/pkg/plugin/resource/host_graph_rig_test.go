package resource

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph/hostgraphtest"
)

// The rig of the host graph of a plugin's backend: the hub over the reference history, with a boundary that admits a plugin as the relay's authority does (the authority hands a plugin principal to
// [access.AuthorizePlugin], which its own test pins), the shared admission of the graph services, and the server that a plugin manager asks for the service of a process generation. A world of the SDK's test
// double is loaded into the history at the instants the double gives it, so that the contract the SDK states for a host can be held to this one.

const (
	rigPlugin     = hostgraphtest.Plugin
	rigConnection = hostgraphtest.Connection
	// rigOtherPlugin serves the second connection of a world with a neighbour: a plugin that the first may never read, whose resources are recorded in an environment of their own and declare relationships to
	// the resources of the first, and the other way round.
	rigOtherPlugin     = "gadgetco"
	rigOtherConnection = "c9"
	rigDigest          = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

type hostGraphEvents struct {
	mu   sync.Mutex
	list []HostGraphEvent
}

func (e *hostGraphEvents) add(event HostGraphEvent) {
	e.mu.Lock()
	e.list = append(e.list, event)
	e.mu.Unlock()
}

func (e *hostGraphEvents) all() []HostGraphEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]HostGraphEvent(nil), e.list...)
}

type hostGraphRig struct {
	t         *testing.T
	history   *graphhistorytest.Reference
	hub       *graphquery.Hub
	upkeep    *graphquery.Upkeep
	clock     *watchClock
	admission *GraphHistoryAdmission
	server    *HostGraphServer
	process   *HostGraphProcess
	events    *hostGraphEvents
	env       graphhistory.Environment
	other     graphhistory.Environment
	// current is what the world holds now, by the key of each resource, and links are the relationships it declared.
	current map[string]hostgraphtest.Resource
	links   []hostgraphtest.Link
}

func rigTypes() []string { return []string{"widgets", "gadgets", "sprockets"} }

// newHostGraphRig builds the host over an empty history, with one connection of the plugin acme. With a neighbour, the plugin gadgetco has a connection too, which the history will hold resources of.
func newHostGraphRig(t *testing.T, neighbour bool) *hostGraphRig {
	t.Helper()
	ctx := context.Background()
	history := graphhistorytest.NewReference()
	t.Cleanup(func() { require.NoError(t, history.Close(ctx)) })
	environment := func(name string) graphhistory.Environment {
		env, err := history.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
			Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: name, Strong: true, Exclusive: false}}, DisplayName: name,
		})
		require.NoError(t, err)
		return env
	}
	rig := &hostGraphRig{
		t: t, history: history, events: &hostGraphEvents{}, current: make(map[string]hostgraphtest.Resource),
		clock: &watchClock{mu: sync.Mutex{}, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timers: nil},
	}
	rig.env = environment("ENV-ACME")
	observed := func(env graphhistory.Environment, authority string, types ...string) []access.Observed {
		out := make([]access.Observed, len(types))
		for i, typ := range types {
			out[i] = access.Observed{Type: typ, Authority: authority, Environment: env, Scopes: []string{""}}
		}
		return out
	}
	connections := []accesstest.Connection{{
		Key: access.Key{Plugin: rigPlugin, Connection: rigConnection}, Provider: rigPlugin, Observed: observed(rig.env, rigConnection, rigTypes()...), Unobserved: nil,
	}}
	if neighbour {
		rig.other = environment("ENV-OTHER")
		connections = append(connections, accesstest.Connection{
			Key: access.Key{Plugin: rigOtherPlugin, Connection: rigOtherConnection}, Provider: rigOtherPlugin, Observed: observed(rig.other, rigOtherConnection, "fittings"), Unobserved: nil,
		})
	}
	settings := &historySettings{enabled: true, depth: 2, inactive: false}
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(access.AuthorizePlugin))
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	ctrl, _ := newTestControllerWithEmitter(t)
	ingest := new(GraphIngest)
	ingest.ctrl, ingest.settings, ingest.clock = ctrl, settings, &ingestFakeClock{}
	rig.admission = NewGraphHistoryAdmission(valid, invocation.NewScope(invocation.KindHost), boundary, settings, ingest, logging.NewNop())
	policy := access.New(accesstest.NewSources(connections...), access.WithRecording(settings.Enabled))
	rig.hub = newGraphHub(history, rig.admission, policy, rig.clock, NewGraphLive(ctrl, boundary))
	rig.upkeep = ingest.watchFeed().upkeep
	t.Cleanup(ingest.closeWatches)
	history.SetEventHandler(rig.upkeep.Committed)
	rig.server = NewHostGraphServer(rig.admission, rig.hub, rig.events.add)
	rig.process = rig.server.Process(rigPlugin, "generation-1")
	return rig
}

func (r *hostGraphRig) population(typ string) graphhistory.Population {
	return graphhistory.Population{Environment: r.env, Type: typ, Scope: ""}
}

func (r *hostGraphRig) ref(ref hostgraphtest.Ref) graphhistory.Ref {
	return graphhistory.Ref{Environment: r.env, Type: ref.Type, Scope: "", Name: ref.Name}
}

func resourceKey(ref hostgraphtest.Ref) string { return ref.Type + "/" + ref.Name }

// upsert is the history's version of a resource of the world: the labels, the recorded facts and the incarnation it has, and the relationships that it declares, which read from it.
func (r *hostGraphRig) upsert(resource hostgraphtest.Resource) graphhistory.Upsert {
	upsert := graphhistory.Upsert{
		Scope: "", Name: resource.Name, Incarnation: resource.Incarnation, Labels: resource.Labels, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "",
		Edges: nil, EdgeOrigins: []string{"test"},
	}
	if len(resource.Facts) > 0 {
		facts, err := json.Marshal(resource.Facts)
		require.NoError(r.t, err)
		upsert.Attributes = facts
	}
	for _, link := range r.links {
		if resourceKey(link.From) == resourceKey(resource.Ref) {
			upsert.Edges = append(upsert.Edges, graphhistory.Edge{
				Relationship: link.Relationship, Sense: graphhistory.SenseForward, Label: link.Label, Target: r.ref(link.To), Origin: "test", Attributes: nil,
			})
		}
	}
	return upsert
}

// before moves the clock of the history to just before an instant, so that the frames of the step that follows are stamped before it, and after the step before.
func (r *hostGraphRig) before(at time.Time) {
	now, err := r.history.Clock().Micros()
	require.NoError(r.t, err)
	const room = 500
	if wait := at.UnixMicro() - room - now; wait > 0 {
		r.history.Advance(time.Duration(wait) * time.Microsecond)
	}
}

// load commits the steps of a world as the SDK's double does, at its instants, and records its runs.
func (r *hostGraphRig) load(world hostgraphtest.World) {
	r.t.Helper()
	ctx := context.Background()
	for n, step := range world.Steps {
		r.before(hostgraphtest.InstantOf(n))
		r.links = append(r.links, step.Link...)
		changed := make(map[string][]graphhistory.Upsert)
		removed := make(map[string][]graphhistory.Remove)
		for _, resource := range step.Put {
			r.current[resourceKey(resource.Ref)] = resource
			changed[resource.Type] = append(changed[resource.Type], r.upsert(resource))
		}
		for _, ref := range step.Remove {
			r.remove(ref, changed, removed)
		}
		r.commit(n == 0, changed, removed)
		for _, run := range step.Runs {
			r.record(ctx, world.Plugin, run)
		}
	}
	require.True(r.t, r.history.Drain(time.Minute), "the history told the hub of every commit")
}

// remove takes a resource out of the world. The history keeps a relationship of a resource until the resource that holds it declares it no more, so a resource that held a relationship to what has gone
// declares it no more.
func (r *hostGraphRig) remove(ref hostgraphtest.Ref, changed map[string][]graphhistory.Upsert, removed map[string][]graphhistory.Remove) {
	delete(r.current, resourceKey(ref))
	removed[ref.Type] = append(removed[ref.Type], graphhistory.Remove{Scope: "", Name: ref.Name, Incarnation: "", EventTime: ""})
	var kept []hostgraphtest.Link
	ended := make(map[string]hostgraphtest.Resource)
	for _, link := range r.links {
		if resourceKey(link.To) != resourceKey(ref) && resourceKey(link.From) != resourceKey(ref) {
			kept = append(kept, link)
			continue
		}
		if holder, held := r.current[resourceKey(link.From)]; held && resourceKey(link.To) == resourceKey(ref) {
			ended[resourceKey(link.From)] = holder
		}
	}
	r.links = kept
	for _, holder := range ended {
		changed[holder.Type] = append(changed[holder.Type], r.upsert(holder))
	}
}

// commit gives the history what a step changed: the first step is the listing of every population, and the others are the changes that a source reports.
func (r *hostGraphRig) commit(first bool, changed map[string][]graphhistory.Upsert, removed map[string][]graphhistory.Remove) {
	for _, typ := range rigTypes() {
		switch {
		case first:
			require.NoError(r.t, r.history.BeginSnapshot(r.population(typ)))
			require.NoError(r.t, r.history.SnapshotPart(r.population(typ), changed[typ]))
			require.NoError(r.t, r.history.EndSnapshot(r.population(typ), true))
		case len(changed[typ])+len(removed[typ]) > 0:
			require.NoError(r.t, r.history.Update(r.population(typ), changed[typ], removed[typ]))
		}
	}
}

// record gives the history an action run of the world, stamped at the clock of the history.
func (r *hostGraphRig) record(ctx context.Context, plugin string, run hostgraphtest.Run) {
	stamp := r.history.Clock()
	links := []graphhistory.ActionLink{{Node: r.ref(run.Target), Incarnation: r.incarnationOf(run.Target), Role: graphhistory.ActionRoleTarget, Disposition: ""}}
	for _, affected := range run.Affected {
		links = append(links, graphhistory.ActionLink{
			Node: r.ref(affected), Incarnation: r.incarnationOf(affected), Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted,
		})
	}
	record := graphhistory.ActionRun{
		Environment: r.env, RunID: run.ID, PluginID: plugin, ActionID: run.ActionID, DescriptorDigest: rigDigest, ParamsHash: rigDigest, ActorKind: "person",
		SessionLabel: "", Origin: nil, Outcome: run.Outcome, RetryOf: "", ParentID: "", Started: stamp, Finished: stamp, Admitted: "", Recorded: "", Incomplete: false, Links: links,
	}
	if origin := run.Origin; origin != nil {
		record.Origin = &graphhistory.ActionOrigin{
			Kind: origin.Kind, CheckID: origin.CheckID, CheckVersion: origin.CheckVersion, FindingID: origin.FindingID, FixID: origin.FixID, EvidenceHash: rigDigest, OfRun: origin.OfRun,
		}
	}
	require.NoError(r.t, r.history.RecordActionRun(ctx, record))
}

func (r *hostGraphRig) incarnationOf(ref hostgraphtest.Ref) string {
	return r.current[resourceKey(ref)].Incarnation
}

// loadNeighbour records a resource of the other plugin that declares a relationship to a resource of the first, and a resource of the first that declares one to it: what a plugin that reads its own
// connection must not be able to tell apart from a graph that has none of it.
func (r *hostGraphRig) loadNeighbour() {
	r.t.Helper()
	r.history.Advance(time.Millisecond)
	fitting := graphhistory.Ref{Environment: r.other, Type: "fittings", Scope: "", Name: "fitting-1"}
	widget := graphhistory.Ref{Environment: r.env, Type: "widgets", Scope: "", Name: "w1"}
	population := graphhistory.Population{Environment: r.other, Type: "fittings", Scope: ""}
	require.NoError(r.t, r.history.BeginSnapshot(population))
	require.NoError(r.t, r.history.SnapshotPart(population, []graphhistory.Upsert{{
		Scope: "", Name: "fitting-1", Incarnation: "", Labels: map[string]string{"app": "alpha"}, WithheldLabels: nil, Attributes: json.RawMessage(`{"size":7}`), SourceRevision: "", EventTime: "",
		Edges: []graphhistory.Edge{{Relationship: "owns", Sense: graphhistory.SenseForward, Label: "", Target: widget, Origin: "test", Attributes: nil}}, EdgeOrigins: []string{"test"},
	}}))
	require.NoError(r.t, r.history.EndSnapshot(population, true))
	r.history.Advance(time.Millisecond)
	w2 := r.upsert(hostgraphtest.Resource{Ref: hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: "w2"}, Labels: map[string]string{"app": "beta"}, Facts: map[string]any{"size": 1, "status": "ready"}})
	w2.Edges = append(w2.Edges, graphhistory.Edge{Relationship: "uses", Sense: graphhistory.SenseForward, Label: "", Target: fitting, Origin: "test", Attributes: nil})
	require.NoError(r.t, r.history.Update(r.population("widgets"), []graphhistory.Upsert{w2}, nil))
	require.True(r.t, r.history.Drain(time.Minute))
}

// connect serves a process over a real gRPC connection, as the SDK serves it to the plugin that dials it.
func (r *hostGraphRig) connect(process *HostGraphProcess) *grpc.ClientConn {
	r.t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(process.ServerOptions()...)
	retire := sdkgraph.RegisterServer(server, process)
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///hostgraph", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(r.t, err)
	r.t.Cleanup(func() {
		_ = conn.Close()
		retire()
		server.Stop()
	})
	return conn
}

// hostGraphLoopback runs the calls of a process as the gRPC server of the host runs them, without a transport: the interceptor of the generation, then the handler that the SDK registered. A test that needs
// the chain under a fake clock uses it, where a connection is never quiet.
type hostGraphLoopback struct {
	t       *testing.T
	process *HostGraphProcess
	desc    *grpc.ServiceDesc
	impl    any
}

func (l *hostGraphLoopback) RegisterService(desc *grpc.ServiceDesc, impl any) {
	l.desc, l.impl = desc, impl
}

func newHostGraphLoopback(t *testing.T, process *HostGraphProcess) *hostGraphLoopback {
	t.Helper()
	loop := &hostGraphLoopback{t: t, process: process, desc: nil, impl: nil}
	t.Cleanup(sdkgraph.RegisterServer(loop, process))
	return loop
}

// unary runs one call of the service that answers once, by the name of its method, with the request that gRPC would have decoded, and answers what the call ended with.
func (l *hostGraphLoopback) unary(ctx context.Context, name string, request proto.Message) error {
	l.t.Helper()
	for i := range l.desc.Methods {
		method := &l.desc.Methods[i]
		if method.MethodName != name {
			continue
		}
		decode := func(into any) error {
			message, ok := into.(proto.Message)
			if !ok {
				return errors.New("not a message")
			}
			proto.Merge(message, request)
			return nil
		}
		_, err := method.Handler(l.impl, ctx, decode, l.process.unary)
		return err
	}
	l.t.Fatalf("the service has no method %s", name)
	return nil
}

// expiredClock is the clock of a host whose every wait is over as soon as it begins, so that a call that finds no place is refused at once.
type expiredClock struct{ ingestFakeClock }

func (*expiredClock) After(time.Duration) <-chan time.Time {
	over := make(chan time.Time, 1)
	over <- time.Time{}
	return over
}

// goldenRequest is the request of a golden case of the SDK: a valid one, as the SDK writes it.
func goldenRequest(t *testing.T, name string) proto.Message {
	t.Helper()
	cases, err := hostgraphtest.Cases()
	require.NoError(t, err)
	for _, golden := range cases {
		if golden.Name == name {
			return golden.Request
		}
	}
	t.Fatalf("the SDK has no golden case %s", name)
	return nil
}

// hostGraphDriver is what the contract's watch checks use to publish changes and to retire the process: the history commits, the registry is told, and the time the registry merges nudges over moves on.
type hostGraphDriver struct {
	rig     *hostGraphRig
	process *HostGraphProcess
	staged  []hostgraphtest.Resource
}

func (d *hostGraphDriver) Put(resource hostgraphtest.Resource) { d.staged = append(d.staged, resource) }

func (d *hostGraphDriver) Commit() time.Time {
	byType := make(map[string][]graphhistory.Upsert)
	for _, resource := range d.staged {
		byType[resource.Type] = append(byType[resource.Type], d.rig.upsert(resource))
	}
	d.staged = nil
	for typ, upserts := range byType {
		require.NoError(d.rig.t, d.rig.history.Update(d.rig.population(typ), upserts, nil))
	}
	require.True(d.rig.t, d.rig.history.Drain(time.Minute), "the history told the hub of the commit")
	d.rig.clock.advance(graphquery.WatchInterval)
	now, err := d.rig.history.Clock().Time()
	require.NoError(d.rig.t, err)
	return now
}

func (d *hostGraphDriver) Reset(cause sdkgraph.ResetCause) {
	require.Equal(d.rig.t, sdkgraph.ResetExpired, cause, "the host's maintenance is what resets a plugin's watch")
	d.rig.upkeep.Maintained(graphquery.Maintenance{Kind: graphquery.MaintenanceExpired, Populations: []graphhistory.Population{d.rig.population("widgets")}, Environments: nil})
	d.rig.clock.advance(graphquery.WatchInterval)
}

func (d *hostGraphDriver) Retire() { d.process.Retire() }

// service paths of the SDK's HostGraph service, as the golden fixtures name them.
const rigServicePath = "/omniview.hostgraph.v1.HostGraph/"

// leaks lists the words of the other plugin that an answer to the first holds.
func leaks(answer string) []string {
	var found []string
	for _, word := range []string{rigOtherPlugin, rigOtherConnection, "fitting", "ENV-OTHER"} {
		if strings.Contains(answer, word) {
			found = append(found, word)
		}
	}
	return found
}
