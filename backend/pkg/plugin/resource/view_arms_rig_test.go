package resource

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The data plane with every arm that a window opens (resources, object, graph, read and schema) over one controller and one delivery, as the host wires them (backend/host), with a plugin that is a
// fixture. It exists to count what the arms hold for windows that read nothing new: the timers they set and the memory their views and upstreams keep. A source session is answered with an
// empty snapshot, so no binding holds a row: what is measured is the data plane's own, and not the owners' data.

const (
	// armsRealmWindows is how many native windows the realm of the rig has made.
	armsRealmWindows = 4
	// armsWindowReads is how many distinct read bindings a window may hold for one plugin (the arm's limit).
	armsWindowReads = 16
	// armsReadAction is the connection action that every read binding of the rig runs.
	armsReadAction = "armsRead"
)

// armsMix says how many bindings of each arm a window opens. A binding of an arm is named by its index, so that every window that opens the same index reads the same upstream.
type armsMix struct {
	resources, objects, graphs, schemas, reads int
}

// idleWindowMix is a window of 250 views, which leaves room under the cap of 256 for a window: 12 reads is under the 16 distinct read bindings that a window may hold for a plugin.
func idleWindowMix() armsMix {
	return armsMix{resources: 60, objects: 59, graphs: 59, schemas: 60, reads: 12}
}

// armsWindow is the native window of the delivery: it notes which views it was told something of.
type armsWindow struct {
	application.Window
	rig *armsRig
}

func (w *armsWindow) DispatchWailsEvent(event *application.CustomEvent) {
	batch, _ := event.Data.(viewdata.Batch)
	w.rig.mu.Lock()
	defer w.rig.mu.Unlock()
	for i := range batch.Events {
		event := batch.Events[i]
		w.rig.told[event.ViewID] = struct{}{}
		if event.State != nil {
			w.rig.phases[event.ViewID] = string(event.State.Phase)
		}
	}
}

// armsView is one open view, the arm that holds it, and the phase its state settles in.
type armsView struct {
	name string
	arm  viewdata.Arm
	id   string
	want string
}

// armsReader is one window that reads through the arms.
type armsReader struct {
	ctx   context.Context
	owner string
	views []armsView
}

type armsRig struct {
	tb      testing.TB
	ctrl    *controller
	tick    *tickService
	realm   hostWindowRealm
	natives []*estatePerfWindow
	windows *deliveryWindows

	resources *ViewArm
	graphs    *GraphViewArm
	reads     *viewdata.ReadArm
	schemas   *viewdata.SchemaArm

	// armed counts the timers that the delivery, the coordinator and the arms set through their own clocks.
	armed atomic.Int64

	mu sync.Mutex
	// told holds the views that a window was told something of, and phases the phase of the last state that it was told for each.
	told    map[string]struct{}
	phases  map[string]string
	readers int
	targets map[string]ResolvedTarget
}

// after is the clock of every arm that sets a timer: it counts the timers and arms them.
func (r *armsRig) after(wait time.Duration, call func()) func() bool {
	r.armed.Add(1)
	return time.AfterFunc(wait, call).Stop
}

func newArmsRig(tb testing.TB) *armsRig {
	tb.Helper()
	var create func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	natives := make([]*estatePerfWindow, armsRealmWindows)
	for i := range natives {
		natives[i] = &estatePerfWindow{Window: nil, id: uint(i + 1), closing: nil}
		create(natives[i])
	}
	hostRealm := hostWindowRealm{AuthenticatedWindows: invocation.NewAuthenticatedWindows(realm), window: natives[0]}
	read := sdkaction.Descriptor{ID: armsReadAction, Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead}
	tick := newTickServiceOver(tb, hostRealm, nil, func(provider *scriptedSourceProvider) {
		provider.GetActionsFunc = advertiseTestActions(read)
		provider.ActionFunc = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
			return resourcev2.Value{Kind: "string", String: "answer"}, nil
		}
	})
	r := &armsRig{
		tb: tb, ctrl: tick.reader.c, tick: tick, realm: hostRealm, natives: natives, windows: newDeliveryWindows(),
		told: make(map[string]struct{}), phases: make(map[string]string), targets: make(map[string]ResolvedTarget),
	}
	ctrl := r.ctrl
	// The host's delivery with its own interval and budget, over a clock that counts the timers it sets: it tells through its batch timer, as it does in the host.
	ctrl.sources.delivery = viewdata.NewDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner, viewdata.WithClock(time.Now, r.after))
	ctrl.sources.delivery.SetWindows(r.windows)
	ctrl.sources.after = func(wait time.Duration) <-chan time.Time {
		r.armed.Add(1)
		return time.After(wait)
	}
	ctrl.sources.runAfterFunc = r.after
	ctrl.schemaArm = viewdata.NewSchemaArm(ctrl.schemaViews, ctrl.sources.delivery, viewdata.WithAnswerAfter(r.after))
	r.resources = ctrl.ViewArm()
	r.reads = viewdata.NewReadArm(&readHost{c: ctrl, hub: tick.reader.hub}, ctrl.sources.delivery, viewdata.WithReadClock(time.Now, r.after))
	r.schemas = ctrl.schemaArm
	r.graphs = newGraphViewArm(tick.service, ctrl.sources.delivery, nil, time.Now, r.after)
	// The provider answers every source that opens with an empty snapshot, as a plugin whose list holds nothing does, except the source of an object binding: it holds that one object.
	go func() {
		for {
			select {
			case open := <-tick.opens:
				snapshot := &resourcev2.SourceSnapshot{}
				if strings.HasPrefix(open.request.Target.Route.Connection, "obj-") {
					snapshot.Observations = []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(sourceTestRecord(open.request.Target, "object", ""))}}
				}
				sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: snapshot})
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			case <-tb.Context().Done():
				return
			}
		}
	}()
	return r
}

// target is the resolved target of the Pod list of a connection.
func (r *armsRig) target(connection string) ResolvedTarget {
	r.tb.Helper()
	if target, ok := r.targets[connection]; ok {
		return target
	}
	target := admittedReadTarget(r.tb, r.ctrl, "p1", connection, "native::Pod")
	r.targets[connection] = target
	return target
}

// window is a window of the realm that reads through the arms, and is retired when the test ends.
func (r *armsRig) window() *armsReader {
	r.tb.Helper()
	r.mu.Lock()
	native := r.natives[r.readers]
	r.readers++
	r.mu.Unlock()
	ctx := invocation.WithNativeWindowID(context.WithValue(r.tb.Context(), application.WindowKey, native), native.ID())
	_, scope, err := r.realm.AdmitCaller(ctx)
	if err != nil {
		r.tb.Fatal(err)
	}
	owner := scope.Principal().Owner()
	r.windows.reach(owner, &armsWindow{Window: nil, rig: r})
	r.tb.Cleanup(func() {
		r.ctrl.RetireSourceOwner(owner)
		r.graphs.RetireOwner(owner)
		r.reads.RetireOwner(owner)
	})
	return &armsReader{ctx: scope.Context(ctx), owner: owner}
}

// bindings are the bindings of a mix, each of its arms named by index.
func (r *armsRig) bindings(mix armsMix) []armsBinding {
	r.tb.Helper()
	var out []armsBinding
	for i := range mix.resources {
		out = append(out, armsBinding{"resources", r.resources, resourcesBindingOf(r.target("res-" + strconv.Itoa(i))), "ready"})
	}
	for i := range mix.objects {
		out = append(out, armsBinding{"object", r.resources, objectBindingOf(r.target("obj-"+strconv.Itoa(i)), "object", ""), "ready"})
	}
	for i := range mix.graphs {
		request := map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "conn-1"}}, "type": "pods", "limit": i + 1}
		binding, err := viewdata.Decode([]byte(graphBindingText("find", request)))
		if err != nil {
			r.tb.Fatal(err)
		}
		// The hub of the rig has no history, so a graph binding settles in `unavailable`.
		out = append(out, armsBinding{"graph", r.graphs, binding, "unavailable"})
	}
	for i := range mix.schemas {
		out = append(out, armsBinding{"schema", r.schemas, viewdata.SchemaBinding{Plugin: "p1", Connection: "sch-" + strconv.Itoa(i), Type: "native::Pod", Path: ""}, "ready"})
	}
	for i := range mix.reads {
		out = append(out, armsBinding{"read", r.reads, viewdata.ReadBinding{
			Plugin: "p1", Action: armsReadAction, Target: viewdata.ActionTarget{Route: resourcev2.AccessRoute{Connection: "conn-1"}, Reference: nil, TypeTarget: nil},
			Params: resourcev2.Value{Kind: "string", String: strconv.Itoa(i)},
		}, "ready"})
	}
	return out
}

type armsBinding struct {
	name    string
	arm     viewdata.Arm
	binding viewdata.Binding
	want    string
}

// open opens a view of each binding for the reader and asks it to sync, as a page does.
func (r *armsRig) open(reader *armsReader, bindings []armsBinding) {
	r.tb.Helper()
	for _, b := range bindings {
		opened, err := b.arm.Open(reader.ctx, b.binding, viewdata.Reader{})
		if err != nil {
			r.tb.Fatal(err)
		}
		if err = b.arm.Sync(reader.ctx, opened.ViewID); err != nil {
			r.tb.Fatal(err)
		}
		reader.views = append(reader.views, armsView{name: b.name, arm: b.arm, id: opened.ViewID, want: b.want})
	}
}

// toldViews is how many views a window was told something of.
func (r *armsRig) toldViews() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.told)
}

// allSettled says whether every view of the readers has been told the phase that it settles in. The first event of a view can come before its snapshot is complete, so being told
// something is not being settled.
func (r *armsRig) allSettled(readers []*armsReader) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, reader := range readers {
		for _, view := range reader.views {
			if r.phases[view.id] != view.want {
				return false
			}
		}
	}
	return true
}

// phasesOf counts the views by the phase of the last state that a window was told for them.
func (r *armsRig) phasesOf() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	counts := make(map[string]int)
	for view := range r.told {
		counts[r.phases[view]]++
	}
	return counts
}

// timers is how many timers the host holds for the windows: those the delivery holds.
func (r *armsRig) timers() int { return r.ctrl.sources.delivery.Timers() }
