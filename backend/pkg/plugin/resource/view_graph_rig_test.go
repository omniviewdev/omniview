package resource

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The graph arm over the host's wiring of the hub: two connections of one plugin recorded into the reference history by the ingest, the hub over it with the clock of the registry of
// watches moved by the test, the delivery of the windows, and windows that read through the arm. The boundary is the test's own: it refuses the readers it is told to, counts the reads the
// upstreams make, and holds a read shut while a test wants it in flight.

// viewWindow is a native window of the host: it records what it is told of its views, in order.
type viewWindow struct {
	application.Window
	id     uint
	mu     sync.Mutex
	events []viewdata.Event
}

func (w *viewWindow) ID() uint { return w.id }

func (w *viewWindow) DispatchWailsEvent(event *application.CustomEvent) {
	batch, _ := event.Data.(viewdata.Batch)
	w.mu.Lock()
	w.events = append(w.events, batch.Events...)
	w.mu.Unlock()
}

// told lists what the window was told of one view, in order.
func (w *viewWindow) told(view string) []viewdata.Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	var events []viewdata.Event
	for _, event := range w.events {
		if event.ViewID == view {
			events = append(events, event)
		}
	}
	return events
}

func kindsOf(events []viewdata.Event) []string {
	kinds := make([]string, len(events))
	for i := range events {
		kinds[i] = events[i].Kind
	}
	return kinds
}

type viewWindows struct {
	mu      sync.Mutex
	windows map[string]application.Window
}

func (v *viewWindows) WindowOf(owner string) (application.Window, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if window := v.windows[owner]; window != nil {
		return window, nil
	}
	return nil, invocation.ErrWindowUnavailable
}

// graphTestRealm is the realm that the arm's tests read through: a call of the window that the realm of the host created is that window's, and the call of any other reader carries the
// principal its own scope issued, as the realm of a window that is not the host's would leave it. It says which window is the host's, and authenticates it, as the realm of the host does.
type graphTestRealm struct{ host *hostWindowRealm }

func (r graphTestRealm) Context(ctx context.Context) context.Context {
	if r.host != nil {
		if _, _, err := r.host.AdmitCaller(ctx); err == nil {
			return r.host.Context(ctx)
		}
	}
	return ctx
}

func (r graphTestRealm) AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	if r.host == nil {
		return invocation.WindowIdentity{}, nil, invocation.ErrWindowUnavailable
	}
	return r.host.AdmitCaller(ctx)
}

func (r graphTestRealm) HostWindow(principal invocation.Principal) bool {
	return r.host != nil && r.host.HostWindow(principal)
}

type graphArmRig struct {
	*watchHostRig
	t        testing.TB
	arm      *GraphViewArm
	queries  *GraphQueryService
	delivery *viewdata.Delivery
	windows  *viewWindows

	mu sync.Mutex
	// refused are the owners that the host refuses, and refusedOperations the operations that it refuses every owner. refusedTo are the connections that it refuses one window only, by owner and
	// connection. holds are the operations whose admission waits for the test to open the gate, and calls counts the admissions that were not refused, by operation: each read of the hub is one, and
	// connectionCalls the same by operation and connection. invalid is what the host says of the catalog and the authority of a route.
	refused           map[string]bool
	refusedOperations map[string]bool
	refusedConnection string
	// certifies says that the policy authorizes every resource of a type and scope that it admits, as the host's own does for its windows: links are then followed from the roots of a linked read.
	certifies       bool
	refusedTo       map[[2]string]bool
	holds           map[string]chan struct{}
	calls           map[string]int
	connectionCalls map[[2]string]int
	invalid         error
	readers         map[string]bool
	// refusedObject names a resource that the policy of the host refuses every reader.
	refusedObject string
	// lending is what lends between plugins in a rig over a host's windows; nothing is lent without it.
	lending access.Lenders
}

// Terms is [access.Lenders.Terms] of the rig's policy.
func (r *graphArmRig) Terms(ctx context.Context, contributor string, owner access.Key, operation string, types []string) ([]access.Terms, error) {
	r.mu.Lock()
	lending := r.lending
	r.mu.Unlock()
	if lending == nil {
		return make([]access.Terms, len(types)), nil
	}
	return lending.Terms(ctx, contributor, owner, operation, types)
}

func newGraphArmRig(t testing.TB) *graphArmRig {
	t.Helper()
	return newGraphArmRigOver(t, nil)
}

// newGraphArmRigOver is the rig over a realm that says which windows are the host's own, as the host's is: the arm tells the authenticated window of the host more of what it reads than
// it tells any other. With no realm none is.
func newGraphArmRigOver(t testing.TB, host *hostWindowRealm) *graphArmRig {
	t.Helper()
	return newGraphArmRigSetup(t, host, nil)
}

func newGraphArmRigSetup(t testing.TB, host *hostWindowRealm, setup func(*GraphIngest)) *graphArmRig {
	t.Helper()
	rig := &graphArmRig{
		watchHostRig: newWatchHostRigSetup(t, setup), t: t, windows: &viewWindows{windows: make(map[string]application.Window)},
		refused: make(map[string]bool), refusedOperations: make(map[string]bool), refusedTo: make(map[[2]string]bool), holds: make(map[string]chan struct{}), calls: make(map[string]int),
		connectionCalls: make(map[[2]string]int), readers: make(map[string]bool),
	}
	// The controller lists configured connections independently of which ones the ingest is observing.
	ctrl := rig.ingest.ctrl
	ctrl.connsMu.Lock()
	ctrl.connections["p1"] = []types.Connection{{ID: "busy"}, {ID: "quiet"}, {ID: "waiting"}}
	ctrl.connsMu.Unlock()
	boundary := invocation.NewBoundary(armAuthority{rig})
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.invalid
	}
	admission := NewGraphHistoryAdmission(valid, graphTestRealm{host: host}, boundary, rig.settings, rig.ingest, logging.NewNop())
	policy := rig.policy
	if host != nil {
		policy = historyWindowPolicy(admission, access.WithLending(rig))
		rig.hub = newGraphHub(rig.history, admission, policy, rig.clock, NewGraphLive(ctrl, boundary))
	}
	rig.queries = NewGraphQueryService(admission, rig.hub, policy, nil)
	// The delivery asks the arm what the controller's coordinator asks it (view_owner_hooks.go).
	rig.delivery = viewdata.NewDelivery(func(owner string) { rig.arm.ResyncOwner(owner) }, func(owner string) { rig.arm.AnnounceOwner(owner) })
	rig.delivery.SetWindows(rig.windows)
	rig.arm = newGraphViewArm(rig.queries, rig.delivery, rig.ingest.watchFeed().windows, time.Now, viewdata.AfterFunc)
	// What a test leaves open is closed with it, so that no worker of a view outlives the bubble of the test.
	t.Cleanup(func() {
		rig.mu.Lock()
		owners := make([]string, 0, len(rig.readers))
		for owner := range rig.readers {
			owners = append(owners, owner)
		}
		rig.mu.Unlock()
		for _, owner := range owners {
			rig.arm.RetireOwner(owner)
		}
	})
	return rig
}

type armAuthority struct{ rig *graphArmRig }

func (a armAuthority) Authorize(principal invocation.Principal, operation string, target invocation.Target) error {
	return a.rig.authorize(principal, operation, target)
}

func (a armAuthority) CoversGraphPopulation(invocation.Principal, string, invocation.Target) bool {
	a.rig.mu.Lock()
	defer a.rig.mu.Unlock()
	return a.rig.certifies
}

// authorize is the host's boundary for the arm: the readers that the test refuses are refused, and what a read of the hub does waits at its gate.
func (r *graphArmRig) authorize(principal invocation.Principal, operation string, target invocation.Target) error {
	r.mu.Lock()
	refused := r.refused[principal.Owner()] || r.refusedOperations[operation] || target.Connection != "" && target.Connection == r.refusedConnection ||
		r.refusedTo[[2]string{principal.Owner(), target.Connection}] || r.refusedObject != "" && strings.Contains(target.Object, r.refusedObject)
	gate := r.holds[operation]
	if !refused {
		r.calls[operation]++
		r.connectionCalls[[2]string{operation, target.Connection}]++
	}
	r.mu.Unlock()
	if refused {
		return errors.New("the policy of the host refuses this window")
	}
	if gate != nil {
		<-gate
	}
	return nil
}

// reads is how many reads of the hub, or of what an operation names, the host admitted.
func (r *graphArmRig) reads(operation string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[operation]
}

// readsOf is how many reads of the hub of an operation the host admitted for a connection.
func (r *graphArmRig) readsOf(operation, connection string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.connectionCalls[[2]string{operation, connection}]
}

// refuse makes the host refuse the owner, and allow it again.
func (r *graphArmRig) refuse(owner string, refused bool) {
	r.mu.Lock()
	r.refused[owner] = refused
	r.mu.Unlock()
}

// refuseConnectionTo makes the host refuse one window a connection and no other, as a policy that gives one window less than another does.
func (r *graphArmRig) refuseConnectionTo(owner, connection string) {
	r.mu.Lock()
	r.refusedTo[[2]string{owner, connection}] = true
	r.mu.Unlock()
}

// refuseOperation makes the host refuse every owner an operation, and allow it again.
func (r *graphArmRig) refuseOperation(operation string, refused bool) {
	r.mu.Lock()
	r.refusedOperations[operation] = refused
	r.mu.Unlock()
}

// hold shuts the reads of an operation at the boundary until the function it answers is called.
func (r *graphArmRig) hold(operation string) func() {
	gate := make(chan struct{})
	r.mu.Lock()
	r.holds[operation] = gate
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.holds, operation)
		r.mu.Unlock()
		close(gate)
	}
}

// reader is a window that reads through the arm, with the window the host tells what it hears.
type graphReader struct {
	scope  *invocation.Scope
	ctx    context.Context
	window *viewWindow
	owner  string
}

// hostReader is the authenticated window of the host that the realm made: the one that the arm tells the most.
func (r *graphArmRig) hostReader(realm hostWindowRealm) *graphReader {
	native := invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, realm.window), realm.window.ID())
	_, scope, err := realm.AdmitCaller(native)
	require.NoError(r.t, err)
	window := &viewWindow{Window: nil, id: realm.window.ID(), mu: sync.Mutex{}, events: nil}
	owner := scope.Principal().Owner()
	r.windows.mu.Lock()
	r.windows.windows[owner] = window
	r.windows.mu.Unlock()
	r.mu.Lock()
	r.readers[owner] = true
	r.mu.Unlock()
	return &graphReader{scope: scope, ctx: scope.Context(native), window: window, owner: owner}
}

func (r *graphArmRig) reader(id uint) *graphReader {
	scope := invocation.NewScope(invocation.KindWindow)
	window := &viewWindow{Window: nil, id: id, mu: sync.Mutex{}, events: nil}
	owner := scope.Principal().Owner()
	r.windows.mu.Lock()
	r.windows.windows[owner] = window
	r.windows.mu.Unlock()
	r.mu.Lock()
	r.readers[owner] = true
	r.mu.Unlock()
	return &graphReader{scope: scope, ctx: scope.Context(context.Background()), window: window, owner: owner}
}

// open opens a view of a binding for the reader and asks it to sync, as a window does, and waits until what the arm owes has been told.
func (r *graphArmRig) open(reader *graphReader, binding string) viewdata.Opened {
	r.t.Helper()
	opened, err := r.openOnly(reader, binding)
	require.NoError(r.t, err)
	require.NoError(r.t, r.arm.Sync(reader.ctx, opened.ViewID))
	synctest.Wait()
	return opened
}

func (r *graphArmRig) openOnly(reader *graphReader, binding string) (viewdata.Opened, error) {
	r.t.Helper()
	decoded, err := viewdata.Decode([]byte(binding))
	require.NoError(r.t, err)
	return r.arm.Open(reader.ctx, decoded, viewdata.Reader{})
}

// upstreamsOf are the upstreams that the window of the reader holds.
func (r *graphArmRig) upstreamsOf(reader *graphReader) []*graphUpstream {
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	var held []*graphUpstream
	for key, up := range r.arm.upstreams {
		if key.owner == reader.owner {
			held = append(held, up)
		}
	}
	return held
}

// upstreamOf is the one upstream that the window of the reader holds.
func (r *graphArmRig) upstreamOf(reader *graphReader) *graphUpstream {
	r.t.Helper()
	held := r.upstreamsOf(reader)
	require.Len(r.t, held, 1, "the window holds one upstream")
	return held[0]
}

func (u *graphUpstream) picture() graphPicture {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pic
}

// token is the token of the watch that the upstream holds.
func (u *graphUpstream) token() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.watch.token
}

// nudge tells the upstream what the hub tells it when what it reads changed.
func (u *graphUpstream) nudge() { u.nudged(graphquery.Nudge{Token: u.token(), Data: true}) }

func graphBindingText(read string, request any) string {
	raw, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	return `{"binding":"omniview.binding/v1","source":"graph","read":"` + read + `","request":` + string(raw) + `}`
}

func (r *graphArmRig) findPods(connection string) string {
	return graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "type": "pods"})
}

// findRequest is the find of the pods of a connection that findPods binds.
func (r *graphArmRig) findRequest(connection string) graphquery.FindRequest {
	return graphquery.FindRequest{
		Target: graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: connection}, Reference: nil}, Type: "pods",
	}
}

// podTarget names the pod of a connection, as the hub says it of it.
func (r *graphArmRig) podTarget(connection string) graphquery.Target {
	r.t.Helper()
	found, err := r.a.service.Find(r.a.ctx, r.findRequest(connection))
	require.NoError(r.t, err)
	require.NotEmpty(r.t, found.Matches)
	resource := found.Matches[0].Resource
	return graphquery.Target{PluginID: resource.PluginID, Route: resource.Route, Reference: resource.Reference}
}

// linkPods joins the recorded pods of busy and quiet through a strong key. The index tells the hub which connections bear keys.
func (r *graphArmRig) linkPods() {
	r.t.Helper()
	index := links.New(links.DefaultLimits())
	r.t.Cleanup(index.Close)
	r.ingest.SetLinks(index)
	r.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p1", connection: "busy"}, &keyContribution{
		plugin: "p1", kinds: []keyKind{{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: link.Strong}},
		references: []keyReference{{kind: link.KindAWSVPCID, relationship: "uses"}}, holders: nil,
	})
	require.NoError(r.t, r.history.SetKeyLinkRules(r.t.Context(), r.ingest.ruleSet.rules()))
	for _, connection := range []string{"busy", "quiet"} {
		source := graphextract.KeySource{Plugin: "p1", Connection: connection, Type: "pods", Session: 1, Polled: false}
		index.Follow(source, nil)
		index.Begin(source, "")
		index.End(source, true, time.Unix(1, 0))
		r.updateLinkedPod(connection, "linked")
	}
}

func (r *graphArmRig) updateLinkedPod(connection, revision string) {
	r.t.Helper()
	key := graphhistory.Key{Kind: link.KindAWSVPCID, Value: "vpc-1", Relationship: ""}
	if connection == "busy" {
		key.Relationship = "uses"
	}
	var pod graphhistory.Upsert
	pod.Name, pod.Incarnation = "pod-"+connection, "uid-"+connection
	pod.Keys, pod.Labels = []graphhistory.Key{key}, map[string]string{"revision": revision}
	r.history.Advance(time.Minute)
	population := graphhistory.Population{Environment: r.sink.named(connection), Type: "pods", Scope: ""}
	require.NoError(r.t, r.history.Update(population, []graphhistory.Upsert{pod}, nil))
	require.True(r.t, r.history.Drain(time.Minute))
	// As the ingest does, the index is told the keys of what is listed, recorded or not.
	r.ingest.linkIndex.index.Load().Update(
		graphextract.KeySource{Plugin: "p1", Connection: connection, Type: "pods", Session: 1, Polled: false}, "",
		[]graphextract.KeyMember{{Scope: "", Name: pod.Name, Incarnation: pod.Incarnation, Keys: []graphhistory.Key{key}}}, nil)
}

// addPod gives the connection another pod, and waits until the history has taken it and told the hub.
func (r *graphArmRig) addPod(connection string, environment graphhistory.Environment, name string) {
	r.t.Helper()
	r.history.Advance(time.Minute)
	r.changes[connection]++
	added := ingestObservation(r.sessions[connection+"/pods"], name, "uid-"+name, ingestNodeName("node-1"), map[string]string{"revision": "added"})
	r.record(connection, environment, added)
}

// replacePod gives the name of a pod of the connection to another incarnation, and waits until the history has taken it and told the hub.
func (r *graphArmRig) replacePod(connection string, environment graphhistory.Environment, name, incarnation string) {
	r.t.Helper()
	r.history.Advance(time.Minute)
	r.changes[connection]++
	replaced := ingestObservation(r.sessions[connection+"/pods"], name, incarnation, ingestNodeName("node-1"), map[string]string{"revision": "replaced"})
	r.record(connection, environment, replaced)
}

// record sends the observation of a pod, and waits until the history has taken it and told the hub.
func (r *graphArmRig) record(connection string, environment graphhistory.Environment, observation resourcev2.SourceObservation) {
	r.t.Helper()
	sourceSend(r.sessions[connection+"/pods"].stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &observation}}}})
	require.Eventually(r.t, func() bool { return r.sink.recorded(environment) >= r.changes[connection] }, 10*time.Second, time.Millisecond, "the history takes the pod")
	require.True(r.t, r.history.Drain(time.Minute), "the history told the hub of every commit")
}

// tick lets the registry of watches tell the windows of what changed, as the interval of the hub does.
func (r *graphArmRig) tick() { r.clock.advance(graphquery.WatchInterval) }

// settle waits until the arm has told what was committed. The registry tells a watch at most once in an interval, and a nudge that was held to the end of the one it was due in is told
// when the interval passes once more.
func (r *graphArmRig) settle() {
	synctest.Wait()
	r.tick()
	synctest.Wait()
}

// viewAnswerOf is the JSON of the answer an event carries.
func viewAnswerOf(t *testing.T, event viewdata.Event) string {
	t.Helper()
	require.NotNil(t, event.Graph, "the event carries the answer")
	return string(event.Graph.Answer)
}

// firstTold is the first event a window was told of a view.
func firstTold(r *graphReader, opened viewdata.Opened) viewdata.Event {
	return r.window.told(opened.ViewID)[0]
}

// lastTold is the last event a window was told of a view.
func lastTold(r *graphReader, opened viewdata.Opened) viewdata.Event {
	told := r.window.told(opened.ViewID)
	return told[len(told)-1]
}
