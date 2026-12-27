package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A resource of a connection that the person does not record, and the recorded connection of another plugin that holds its keys, through the host's own ingest, connection writer, live key index and hub.

// hostJoinWorld is the two of them, and a window of the host that reads.
type hostJoinWorld struct {
	t       *testing.T
	rig     *ingestRig
	history *graphhistorytest.Reference
	clock   *watchClock
	service *GraphQueryService
	window  *watchWindow
	ctx     context.Context
	// cluster is the resource that is live only, and node the connection.
	cluster, node graphquery.Target
}

func newHostJoinWorld(t *testing.T) *hostJoinWorld {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}, "namespace")
	history := graphhistorytest.NewReference()
	t.Cleanup(func() { assert.NoError(t, history.Close(context.Background())) })
	// The ingest of the rig records into a sink that joins nothing: this one records into the reference history.
	require.NoError(t, rig.ingest.Shutdown(context.Background()))
	rig.ingest = newGraphIngest(rig.ctrl, history, rig.settings, logging.NewNop(), rig.clock)
	rig.ctrl.graphIngest.Store(rig.ingest)
	index := links.New(links.DefaultLimits())
	t.Cleanup(index.Close)
	rig.ingest.SetLinks(index)
	registerMockPlugin(rig.ctrl, "acme", &mockProvider{})
	rig.provider.declareKeys("r1", map[string][]link.KeyField{"pods": {{Kind: link.KindHTTPOrigin, Path: "spec.origin"}, {Kind: link.KindX509SPKI, Path: "spec.spki"}}}, nil, nil)
	rig.settings.silence("p1", "conn-1", true)
	require.NoError(t, rig.ingest.attachHost())

	w := &hostJoinWorld{t: t, rig: rig, history: history, clock: &watchClock{now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}, window: newWatchWindow(1)}
	w.connections(acmeConnection("north", serverKeys(northOrigin, northAuthority)...))
	rig.ingest.connectionReady("p1", "conn-1")
	pods := rig.open(t, "pods")
	cluster := clusterSeenBy(pods)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, cluster)
	// A live read of the cluster opens sessions of its own.
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case open := <-rig.provider.opens:
				if open.request.Target.Type == "pods" {
					ingestSnapshot(open, resourcev2.EnumerationExhausted, clusterSeenBy(open))
				} else {
					ingestSnapshot(open, resourcev2.EnumerationExhausted)
				}
			case <-done:
				return
			}
		}
	}()

	var create func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	w.window.Window = &estatePerfWindow{id: 1}
	create(w.window)
	windows := invocation.NewAuthenticatedWindows(realm)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	admission := NewGraphHistoryAdmission(rig.ingest.ValidateReference, windows, boundary, rig.settings, rig.ingest, logging.NewNop())
	policy := access.New(rig.ingest, access.WithRecording(rig.settings.Enabled), access.WithWindows(windows), access.WithHost(rig.ingest), access.WithHostWindows(windows))
	w.service = NewGraphQueryService(admission, newGraphHub(history, admission, policy, w.clock, NewGraphLive(rig.ctrl, boundary)), policy, nil)
	t.Cleanup(rig.ingest.closeWatches)
	w.ctx = invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, application.Window(w.window)), w.window.ID())

	node := hostReference("acme", "north")
	w.cluster = graphquery.Target{PluginID: "p1", Route: pods.request.Target.Route, Reference: &cluster.Record.Reference}
	w.node = graphquery.Target{PluginID: access.HostPlugin, Route: resourcev2.AccessRoute{Connection: access.HostConnection}, Reference: &node}
	return w
}

// clusterSeenBy is the cluster as a session lists it, in a scope of its own.
func clusterSeenBy(open scriptedSourceOpen) resourcev2.SourceObservation {
	cluster := ingestObservation(open, "cluster-1", "uid-1", keyedBody(map[string]string{"origin": northOrigin, "spki": northAuthority}), nil)
	cluster.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "eu"}}
	return cluster
}

// connections has the plugin list its connections.
func (w *hostJoinWorld) connections(listed ...types.Connection) {
	w.rig.ctrl.connsMu.Lock()
	w.rig.ctrl.connections["acme"] = listed
	w.rig.ctrl.connsMu.Unlock()
	w.rig.ingest.connectionsListed("acme")
}

// joined is the links of the keys in a read of a resource, and none for a read that fails.
func (w *hostJoinWorld) joined(target graphquery.Target) []string {
	hood, err := w.service.Neighbourhood(w.ctx, graphquery.NeighbourhoodRequest{Target: target, Up: 1, Down: 1})
	if err != nil {
		return nil
	}
	return hubLinks(hood)
}

func (w *hostJoinWorld) waitJoined(target graphquery.Target, want ...string) {
	w.t.Helper()
	require.Eventually(w.t, func() bool { return assert.ObjectsAreEqual(want, w.joined(target)) }, 10*time.Second, time.Millisecond)
}

func TestARecordedConnectionIsJoinedToAResourceThatIsLiveOnlyFromEitherEnd(t *testing.T) {
	w := newHostJoinWorld(t)
	same := hubLink("cluster-1", "acme/north", link.RelationshipSameResource, pairRuleName)

	w.waitJoined(w.cluster, same)
	w.waitJoined(w.node, same)

	w.rig.settings.silence("acme", "north", true)
	assert.Empty(t, w.joined(w.cluster), "the switch ends the link at once, before the writer lists again")
}

// The resource declares its keys in its body, which a read that asks for no type of its own connection has no other reason to open.
func TestALinkedReadOfALiveResourceThatAsksOnlyForTypesOfOthersCountsThem(t *testing.T) {
	w := newHostJoinWorld(t)
	w.waitJoined(w.cluster, hubLink("cluster-1", "acme/north", link.RelationshipSameResource, pairRuleName))

	out, err := w.service.Linked(w.ctx, graphquery.LinkedRequest{
		Target: w.cluster, Types: []string{hostgraph.ConnectionType}, Links: graphquery.LinksStrong,
	})

	require.NoError(t, err)
	require.Len(t, out.Roots, 1)
	assert.Equal(t, graphquery.Count{N: 1, AtLeast: true}, out.Roots[0].Count)
}

func TestAWindowThatWatchesALiveResourceIsToldWhenTheConnectionItIsJoinedToChanges(t *testing.T) {
	north := acmeConnection("north", serverKeys(northOrigin, northAuthority)...)
	for name, change := range map[string]func(w *hostJoinWorld){
		"it has other keys": func(w *hostJoinWorld) {
			w.connections(acmeConnection("north", serverKeys(southOrigin, northAuthority)...))
		},
		"it is removed":    func(w *hostJoinWorld) { w.connections() },
		"another is added": func(w *hostJoinWorld) { w.connections(north, acmeConnection("south", north.Keys...)) },
		"it is recorded no more": func(w *hostJoinWorld) {
			w.rig.settings.silence("acme", "north", true)
			w.rig.ingest.SettingsChanged()
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newHostJoinWorld(t)
			w.waitJoined(w.cluster, hubLink("cluster-1", "acme/north", link.RelationshipSameResource, pairRuleName))
			watched, err := w.service.Watch(w.ctx, GraphWatchRequest{Load: "load", Changes: &graphquery.WatchChanges{
				Connections: []graphquery.WatchConnection{{PluginID: access.HostPlugin, Connection: access.HostConnection}},
				Root:        &graphquery.WatchRoot{Target: w.cluster, Up: 1, Down: 1, Links: true},
			}})
			require.NoError(t, err)
			// read reads what the watch holds, and says whether it must read again for the host.
			read := func() bool {
				delta, nextErr := w.service.WatchNext(w.ctx, watched.Token, watched.Cursor)
				require.NoError(t, nextErr)
				watched.Cursor = delta.Cursor
				return delta.Reset != nil && (delta.Reset.Cause == graphquery.ResetLinks || delta.Reset.Cause == graphquery.ResetReach)
			}
			w.rig.ingest.host.Load().Stop(context.Background(), "an environment that is not the host's")
			w.clock.advance(time.Second)
			read()

			change(w)

			require.Eventually(t, func() bool { w.clock.advance(graphquery.WatchInterval); return read() }, 10*time.Second, 5*time.Millisecond)
		})
	}
}
