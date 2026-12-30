package resource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A connection reads from the history only what it observes itself. Two connections of one plugin to the same cluster share one
// environment, and so one history: one of them (full) can read everything, and records it; the other (restricted) is refused
// by the plugin, because its credential reads less. What full recorded is not what restricted may read, and a read of the
// restricted connection reaches only the populations that its own sources hold a complete listing of.

const (
	reachFull       = "conn-1"
	reachRestricted = "conn-2"
)

// reachRig is an ingest of two connections over one history that they share, with a service that reads it and the one that maintains it.
type reachRig struct {
	*ingestRig
	history  *sharedHistory
	service  *GraphQueryService
	admin    *GraphHistoryAdminService
	sessions map[string]scriptedSourceOpen
}

func newReachRig(t testing.TB, scope resourcev2.QueryScope, dimensions ...string) *reachRig {
	t.Helper()
	return newReachRigAs(t, newHostWindowRealm(), func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }, scope, dimensions...)
}

// newReachRigAs is newReachRig for the calls of a kind of caller, which are made in realm, over a route whose binding the host looks up with validate.
func newReachRigAs(
	t testing.TB, realm invocation.ContextScope, validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error, scope resourcev2.QueryScope,
	dimensions ...string,
) *reachRig {
	t.Helper()
	rig := newIngestRig(t, scope, dimensions...)
	history := newSharedHistory()
	rig.ingest = newGraphIngest(rig.ctrl, history, rig.settings, logging.NewNop(), rig.clock)
	rig.ctrl.graphIngest.Store(rig.ingest)
	t.Cleanup(func() {
		assert.Empty(t, history.sink.violations(), "every frame the ingest sent is within the bounds of the history")
	})
	admission := NewGraphHistoryAdmission(validate, realm, ingestAdmitAll(), rig.settings, rig.ingest, logging.NewNop())
	policy := historyWindowPolicy(admission)
	return &reachRig{
		ingestRig: rig, history: history, service: NewGraphQueryService(admission, NewGraphHub(history, admission, policy, nil), policy, nil), admin: adminOver(admission, history, nil),
		sessions: make(map[string]scriptedSourceOpen),
	}
}

// session waits for the plugin to be asked for the session of a type of a connection, and returns it.
func (r *reachRig) session(t testing.TB, connection, typ string) scriptedSourceOpen {
	t.Helper()
	key := connection + "/" + typ
	deadline := time.After(10 * time.Second)
	for {
		if open, found := r.sessions[key]; found {
			delete(r.sessions, key)
			return open
		}
		select {
		case open := <-r.provider.opens:
			r.sessions[open.request.Target.Route.Connection+"/"+open.request.Target.Type] = open
		case <-deadline:
			t.Fatalf("no session of %q of %q was opened", typ, connection)
		}
	}
}

// refuseFor makes the plugin refuse the sessions of the types a connection's credential cannot read: every type when none is named.
func (r *reachRig) refuseFor(connection string, types ...string) {
	r.provider.refusing(func(request resourcev2.SourceOpenRequest) error {
		if request.Target.Route.Connection == connection && (len(types) == 0 || slices.Contains(types, request.Target.Type)) {
			return resourcev2.NewError("FORBIDDEN", "The credential of the connection cannot read this.")
		}
		return nil
	})
}

// listed waits until the history has the nth listing of a type.
func (r *reachRig) listed(t testing.TB, typ string, nth int) {
	t.Helper()
	require.Eventually(t, func() bool { return len(r.history.sink.of("end", typ)) >= nth }, 10*time.Second, time.Millisecond, "the listing %d of %s", nth, typ)
}

// recordFull connects the full connection and lists a node, and a pod that runs on it, to the history.
func (r *reachRig) recordFull(t *testing.T) (scriptedSourceOpen, scriptedSourceOpen) {
	t.Helper()
	r.ingest.connectionReady("p1", reachFull)
	nodes, pods := r.session(t, reachFull, "nodes"), r.session(t, reachFull, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "uid-n1", map[string]resourcev2.Value{}, map[string]string{"role": "worker"}))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), map[string]string{"app": "web"}))
	r.listed(t, "nodes", 1)
	r.listed(t, "pods", 1)
	return nodes, pods
}

// observes waits until a connection observes a type: the host holds a complete listing of it that the history took.
func (r *reachRig) observes(t testing.TB, connection, typ string) {
	t.Helper()
	require.Eventually(t, func() bool { return r.reaches(connection, typ) }, 10*time.Second, time.Millisecond, "%s observes %s", connection, typ)
}

// reaches says whether a connection observes a type now, in some scope: whether a read of the connection may reach it.
func (r *reachRig) reaches(connection, typ string) bool {
	held := r.ingest.connection("p1", connection)
	if held == nil {
		return false
	}
	_, _, sources := held.decided()
	source := sources[typ]
	if source == nil {
		return false
	}
	_, observing := source.observing()
	return observing
}

// stopped waits until every type of a connection is stopped: the plugin refused each of its sessions.
func (r *reachRig) stopped(t *testing.T, connection string) {
	t.Helper()
	require.Eventually(t, func() bool {
		return allStopped(r.ingest.recording("p1", connection))
	}, 10*time.Second, time.Millisecond, "every type of %s is stopped", connection)
}

// allStopped says that a recording names its types and every one is stopped.
func allStopped(recording *GraphHistoryRecording) bool {
	return len(recording.Types) > 0 && !slices.ContainsFunc(recording.Types, func(recorded GraphHistoryRecordedType) bool { return recorded.State != GraphHistoryTypeStopped })
}

func reachTarget(connection string) graphquery.Target {
	return graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: connection}, Reference: nil}
}

func reachPod(connection, name string, scope ...resourcev2.ScopeEntry) graphquery.Target {
	reference := resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: "p1", Authority: "authority:" + connection, Type: "pods", Scope: scope, ID: name},
		Incarnation: nil,
	}
	return graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: connection}, Reference: &reference}
}

// reads is every read of the service about the pod "pod-1" and the connection, by name.
func (r *reachRig) reads(connection string) map[string]func() error {
	ctx := context.Background()
	target, pod := reachTarget(connection), reachPod(connection, "pod-1")
	return map[string]func() error{
		"find": func() error {
			_, err := r.service.Find(ctx, graphquery.FindRequest{Target: target, Type: "pods"})
			return err
		},
		"find of the nodes": func() error {
			_, err := r.service.Find(ctx, graphquery.FindRequest{Target: target, Type: "nodes"})
			return err
		},
		"history": func() error {
			_, err := r.service.History(ctx, graphquery.HistoryRequest{Target: pod})
			return err
		},
		"neighbourhood": func() error {
			_, err := r.service.Neighbourhood(ctx, graphquery.NeighbourhoodRequest{Target: pod, Up: 1, Down: 1})
			return err
		},
		"changes": func() error {
			_, err := r.service.Changes(ctx, graphquery.ChangesRequest{Target: pod, Up: 1, Down: 1})
			return err
		},
		"coverage that discovers": func() error {
			_, err := r.service.Coverage(ctx, graphquery.CoverageRequest{Target: target})
			return err
		},
		"coverage of a unit": func() error {
			_, err := r.service.Coverage(ctx, graphquery.CoverageRequest{Target: target, Units: []graphquery.Unit{{Type: "pods"}}})
			return err
		},
		"statement": func() error {
			_, err := r.service.Statement(ctx, graphquery.StatementRequest{Target: target, Text: "MATCH (n) RETURN n"})
			return err
		},
		"catalog": func() error {
			_, err := r.service.Catalog(ctx, graphquery.CatalogRequest{Target: target})
			return err
		},
	}
}

func TestGraphHistoryAConnectionThatCannotListAnythingReadsNothingOfWhatAnotherRecorded(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.refuseFor(reachRestricted)
	rig.recordFull(t)
	rig.ingest.connectionReady("p1", reachRestricted)
	rig.stopped(t, reachRestricted)

	// What the full connection reads is what it recorded, in the populations of its own sources.
	for _, name := range slices.Sorted(maps.Keys(rig.reads(reachFull))) {
		t.Run("full "+name, func(t *testing.T) {
			require.NoError(t, rig.reads(reachFull)[name]())
		})
	}
	assert.ElementsMatch(t, []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}, rig.history.allowOf("find"),
		"the full connection may read the populations that its own sources listed")
	asked := rig.history.readCount()

	// The restricted connection observes nothing: the history holds nothing of it, so every read of it is told that no history is recorded for the connection, by name, and none
	// reaches the history.
	for _, name := range slices.Sorted(maps.Keys(rig.reads(reachRestricted))) {
		t.Run("restricted "+name, func(t *testing.T) {
			assert.Equal(t, "UNAVAILABLE", codeOf(t, rig.reads(reachRestricted)[name]()))
		})
	}
	assert.Equal(t, asked, rig.history.readCount(), "a read that reaches nothing is never asked of the history")
	// Also after the reads: see rig.stopped, which one more decision of the connection can end for a moment.
	rig.stopped(t, reachRestricted)

	// Nor does it write into the history that it shares: a connection the plugin refuses lists nothing, so the populations that the
	// full connection listed are neither begun again nor reset (which would say that nobody observes them) by it.
	for _, typ := range []string{"nodes", "pods"} {
		assert.Len(t, rig.history.sink.of("begin", typ), 1, typ+": only the full connection listed it")
		assert.Empty(t, rig.history.sink.of("reset", typ), typ+": and the refusal of the other did not mark it as unobserved")
	}
}

func TestGraphHistoryInfoTellsAConnectionThatReachesNothingNothingOfTheEnvironmentItShares(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	details := NewGraphHistoryDetailsRecord(appstate.NewTestService(t).RootDir(), logging.NewNop())
	rig.ingest.details = details
	rig.refuseFor(reachRestricted)
	rig.recordFull(t)
	rig.ingest.connectionReady("p1", reachRestricted)
	rig.stopped(t, reachRestricted)
	// The plugin declared the pods sensitive after the host recorded their details, for each of the two connections.
	for _, connection := range []string{reachFull, reachRestricted} {
		for hours, mode := range []GraphHistoryDetails{GraphHistoryDetailsRecorded, GraphHistoryDetailsSensitive} {
			details.observe("p1", connection, []detailsSeen{{typ: "pods", name: "pods", environment: "env-1", mode: mode}}, rig.clock.Now().Add(time.Duration(hours+1)*time.Hour))
		}
	}
	ctx := context.Background()

	full, err := rig.service.Info(ctx, graphquery.InfoRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: reachFull}})
	require.NoError(t, err)
	// The connection is decided once more right after its first time (the wake that began it is still pending), which begins
	// the refused sources again for a moment: it is read until every type says stopped.
	var restricted GraphQueryInfo
	require.Eventually(t, func() bool {
		restricted, err = rig.service.Info(ctx, graphquery.InfoRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: reachRestricted}})
		return err == nil && restricted.Recording != nil && allStopped(restricted.Recording)
	}, 10*time.Second, time.Millisecond, "every type of the restricted connection is stopped")

	assert.NotEmpty(t, full.HistoryStart, "a connection that reaches something is told since when it can read")
	assert.Empty(t, restricted.HistoryStart, "one that reaches nothing is told nothing of the history it shares")
	assert.NotEmpty(t, full.Usage.HistoryStart, "the usage of the history says when it began, to a connection that reads it")
	assert.Empty(t, restricted.Usage.HistoryStart, "and not to one that reaches nothing of it: with one environment that is the very start")
	assert.NotZero(t, restricted.Usage.UsedBytes, "the sizes stay")
	require.NotNil(t, restricted.Recording)
	assert.True(t, restricted.Recording.Connected)
	for _, recorded := range restricted.Recording.Types {
		assert.Equal(t, GraphHistoryTypeStopped, recorded.State, "and is told, type by type, that the host records nothing with it")
		assert.Nil(t, recorded.OlderDetails, "and nothing of the older details that the history holds of the type")
	}
	pods := slices.IndexFunc(full.Recording.Types, func(recorded GraphHistoryRecordedType) bool { return recorded.Type == "pods" })
	require.GreaterOrEqual(t, pods, 0)
	assert.NotNil(t, full.Recording.Types[pods].OlderDetails, "a connection that observes the pods is told of them")
}

func TestGraphHistoryAConnectionReadsTheTypesItObservesAndNoOthers(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.refuseFor(reachRestricted, "nodes")
	rig.recordFull(t)
	rig.ingest.connectionReady("p1", reachRestricted)
	pods := rig.session(t, reachRestricted, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), map[string]string{"app": "web"}))
	rig.observes(t, reachRestricted, "pods")
	ctx := context.Background()
	reads := rig.reads(reachRestricted)

	require.NoError(t, reads["find"](), "the pods it lists are read")
	assert.Equal(t, "NOT_FOUND", codeOf(t, reads["find of the nodes"]()), "the nodes its credential cannot read are not, whatever the other connection recorded of them")
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: ""}}, rig.history.allowOf("find"))

	hood, err := rig.service.Neighbourhood(ctx, graphquery.NeighbourhoodRequest{Target: reachPod(reachRestricted, "pod-1"), Up: 1, Down: 1})
	require.NoError(t, err)
	require.Len(t, hood.Nodes, 1, "the node a pod runs on is of a type it does not observe: neither it nor the link to it is returned")
	assert.Empty(t, hood.Edges)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: ""}}, rig.history.allowOf("neighbourhood"))

	statement, err := rig.service.Statement(ctx, graphquery.StatementRequest{Target: reachTarget(reachRestricted), Text: "MATCH (n) RETURN n"})
	require.NoError(t, err)
	assert.NotContains(t, string(statement.Envelope), "nodes/", "a statement reads nothing of the types outside the reach")
	catalog, err := rig.service.Catalog(ctx, graphquery.CatalogRequest{Target: reachTarget(reachRestricted)})
	require.NoError(t, err)
	assert.Equal(t, []graphquery.CatalogEntry{{Name: "pods", Count: 1}}, catalog.Types, "the counts of the kinds outside the reach are not told")
	assert.Equal(t, []graphquery.CatalogEntry{{Name: "app", Count: 1}}, catalog.LabelKeys, "nor the label keys of them")
}

func TestGraphHistoryAMemberScopedTypeIsReadOnlyInTheScopesItsOwnSourceListed(t *testing.T) {
	selected := []string{"a", "b"}
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected}, {Dimension: "zone", Match: resourcev2.ScopeAny, Values: nil}}
	rig := newReachRig(t, scope, "namespace", "zone")
	rig.refuseFor(reachRestricted, "nodes")
	podIn := func(open scriptedSourceOpen, namespace, name string) resourcev2.SourceObservation {
		observation := ingestObservation(open, name, "uid-"+name, ingestNodeName("node-1"), nil)
		observation.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}, {Dimension: "zone", Value: "z"}}
		return observation
	}
	rig.ingest.connectionReady("p1", reachFull)
	nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, podIn(pods, "a", "pod-a"), podIn(pods, "b", "pod-b"))
	rig.observes(t, reachFull, "pods")
	rig.ingest.connectionReady("p1", reachRestricted)
	restricted := rig.session(t, reachRestricted, "pods")
	ingestSnapshot(restricted, resourcev2.EnumerationExhausted, podIn(restricted, "a", "pod-a"))
	rig.observes(t, reachRestricted, "pods")
	ctx := context.Background()
	inA := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "zone", Value: "z"}}
	inB := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "b"}, {Dimension: "zone", Value: "z"}}
	every, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachRestricted), Type: "pods"})
	require.NoError(t, err)
	require.Len(t, every.Matches, 1, "a type written by the scopes its members name is read in the scopes the connection listed")
	assert.Equal(t, "pod-a", every.Matches[0].Resource.Reference.Address.ID)
	// From here the history answers whatever it holds, whatever the list says: what the connection did not list is refused by the host.
	rig.history.lax = true
	asked := rig.history.readCount()
	_, err = rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachRestricted), Type: "pods", Scope: inB})
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "a scope it did not list is not read, though another connection recorded it")
	_, err = rig.service.History(ctx, graphquery.HistoryRequest{Target: reachPod(reachRestricted, "pod-b", inB...)})
	assert.Equal(t, "NOT_FOUND", codeOf(t, err))
	assert.Equal(t, asked, rig.history.readCount(), "the host refused both, and did not ask the history")
	_, err = rig.service.History(ctx, graphquery.HistoryRequest{Target: reachPod(reachRestricted, "pod-a", inA...)})
	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "zone", Value: "z"}})}},
		rig.history.allowOf("history"), "the allow list names the scope and no other")
	both, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	require.NoError(t, err)
	assert.Len(t, both.Matches, 2, "the connection that listed both reads both")
}

func TestGraphHistoryAnEnumerationThatWasNotCompleteIsNotAReach(t *testing.T) {
	for name, test := range map[string]struct {
		enumeration string
		reached     bool
		state       GraphHistoryTypeState
	}{
		"an exhaustive enumeration":      {resourcev2.EnumerationExhausted, true, GraphHistoryTypeRecording},
		"a partial enumeration":          {resourcev2.EnumerationPartial, false, GraphHistoryTypeIncomplete},
		"an enumeration that is unknown": {resourcev2.EnumerationUnknown, false, GraphHistoryTypeIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newReachRig(t, resourcev2.QueryScope{})
			rig.ingest.connectionReady("p1", reachFull)
			nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
			ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
			ingestSnapshot(pods, test.enumeration, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), nil))
			rig.listed(t, "pods", 1)
			// Until the connection observes the nodes, a partial pod listing leaves the whole history unavailable.
			rig.observes(t, reachFull, "nodes")
			require.Eventually(t, func() bool {
				return slices.ContainsFunc(rig.ingest.recording("p1", reachFull).Types, func(recorded GraphHistoryRecordedType) bool {
					return recorded.Type == "pods" && recorded.State == test.state
				})
			}, 10*time.Second, time.Millisecond, "the host says what it does with a type that the connection reads, and with one it follows and cannot read: it does not say it records both")

			_, err := rig.service.Find(context.Background(), graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})

			if test.reached {
				require.NoError(t, err)
				return
			}
			assert.Equal(t, "NOT_FOUND", codeOf(t, err), "a connection that listed only part of a type does not read the rest of it from the history")
		})
	}
}

func TestGraphHistoryAReachEndsAtOnceWhenTheHistoryAsksForAListingAndReturnsWithTheListing(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	ctx := context.Background()
	_, err := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	require.NoError(t, err)

	// The history asks for the pods to be listed again, and the listing is held before the history takes it: until it is taken,
	// the connection holds no listing of the pods that the history took.
	release := rig.history.hold("pods")
	t.Cleanup(release)
	rig.history.sink.emit(graphhistory.Event{Kind: graphhistory.EventRelist, Population: graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}, Relist: graphhistory.RelistStale})
	_, err = rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "the very next read finds the pods out of reach, however soon it is made")
	assert.False(t, rig.reaches(reachFull, "pods"))
	assert.True(t, rig.reaches(reachFull, "nodes"), "and the types that the history did not ask about are still read")

	// The listing is taken, and the reach returns with it.
	release()
	rig.listed(t, "pods", 2)
	require.Eventually(t, func() bool {
		_, readErr := rig.service.Find(ctx, graphquery.FindRequest{Target: reachTarget(reachFull), Type: "pods"})
		return readErr == nil
	}, 10*time.Second, time.Millisecond, "a reach is computed for every read, and nothing keeps it after the listing that gave it was outdated")
}

func TestGraphHistoryAListingThatARequestOutdatedWhileItWasWrittenIsNoReach(t *testing.T) {
	source := newIngestSource(&ingestConnection{ctx: context.Background(), ingest: &GraphIngest{}}, ingestType{typ: "pods"}, "env-1", "r1", nil)
	defer source.cancel()
	listing := source.requested()

	source.relistSoon()
	source.listingTaken(listing, []string{""}, true)
	units, observing := source.observing()
	assert.False(t, observing, "a listing begun before the history asked is outdated by the ask: it is not one that the history took")
	assert.Empty(t, units)
	assert.Equal(t, GraphHistoryTypeStarting, source.status(), "and the type is not recording while it waits to be listed again")

	source.listingTaken(source.requested(), []string{""}, true)
	units, observing = source.observing()
	assert.True(t, observing)
	assert.Equal(t, []string{""}, units)
	assert.Equal(t, GraphHistoryTypeRecording, source.status())

	source.unobserved()
	_, observing = source.observing()
	assert.False(t, observing, "a reset ends it")

	source.listingTaken(source.requested(), nil, false)
	_, observing = source.observing()
	assert.False(t, observing, "a listing that was not complete in any scope is no reach")
	assert.True(t, source.following(), "though the source goes on following the type")
	assert.Equal(t, GraphHistoryTypeIncomplete, source.status(), "and says so: it is not recording what it cannot read")
}

func TestOlderDetailsOfATypeAConnectionDoesNotObserveAreForTheHostWindowAndNotForAPlugin(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	details := NewGraphHistoryDetailsRecord(appstate.NewTestService(t).RootDir(), logging.NewNop())
	rig.ingest.details = details
	rig.refuseFor(reachRestricted)
	rig.recordFull(t)
	rig.ingest.connectionReady("p1", reachRestricted)
	rig.stopped(t, reachRestricted)
	// A new release of the plugin declares the pods sensitive after the host recorded their details. The connection that cannot read them decides again from it.
	rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: true, WithholdLabelValues: nil})
	rig.provider.set("r2", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	rig.ingest.connection("p1", reachRestricted).wake()
	require.Eventually(t, func() bool { return details.olderOf("p1", reachRestricted, "pods") != nil }, 10*time.Second, time.Millisecond, "the person is asked about the older details")
	ctx := context.Background()

	// What a plugin's page is told of its connection holds nothing of the older details of a type the connection does not observe.
	info, err := rig.service.Info(ctx, graphquery.InfoRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: reachRestricted}})
	require.NoError(t, err)
	require.NotNil(t, info.Recording)
	for _, recorded := range info.Recording.Types {
		assert.Nil(t, recorded.OlderDetails, recorded.Type)
	}

	// The host's window lists them all the same, and chooses for them: it reads only the host's record, and a person who cannot reach
	// the system now may still want what the history holds of it removed.
	listed, err := rig.admin.ListOlderDetails(ctx)
	require.NoError(t, err)
	// The question is the history's, so every connection to its environment is listed with it, whether or not it reads the type.
	at := slices.IndexFunc(listed, func(entry GraphHistoryConnectionOlderDetails) bool { return entry.Connection == reachRestricted })
	require.GreaterOrEqual(t, at, 0, "the connection that cannot read the type is listed")
	require.Len(t, listed[at].Types, 1)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, listed[at].Types[0].State)
	removed, err := rig.admin.RemoveOlderDetails(ctx, GraphHistoryOlderDetailsDecision{
		Target: reachTarget(reachRestricted),
		Types:  []GraphHistoryOlderDetailsQuestion{{Type: "pods", Stopped: listed[at].Types[0].Stopped}},
	})
	require.NoError(t, err)
	require.Len(t, removed.Types, 1)
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, removed.Types[0].State)
}

func TestGraphHistoryAKindThatIsNotBeingReadJustNowIsAnsweredToAskAgainAndAKindOfNoPlanAsNeverRecorded(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.ingest.connectionReady("p1", reachFull)
	nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
	ctx := context.Background()
	read := func(target graphquery.Target) error {
		_, err := rig.service.History(ctx, graphquery.HistoryRequest{Target: target})
		return err
	}
	require.Eventually(t, func() bool {
		return slices.ContainsFunc(rig.ingest.recording("p1", reachFull).Types, func(recorded GraphHistoryRecordedType) bool {
			return recorded.Type == "pods" && recorded.State == GraphHistoryTypeStarting
		})
	}, 10*time.Second, time.Millisecond)

	// The nodes are listed, so the connection is recorded. The pods are in its plan and their session has not listed them yet: they cannot be read just now.
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	rig.observes(t, reachFull, "nodes")
	assert.Equal(t, "UNAVAILABLE", codeOf(t, read(reachPod(reachFull, "pod-1"))), "a page may ask again, and is not told that nothing was recorded")
	secret := reachPod(reachFull, "key")
	secret.Reference.Address.Type = "secrets"
	assert.Equal(t, "NOT_FOUND", codeOf(t, read(secret)), "a kind that is in no plan of the connection was never recorded by it")

	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), nil))
	rig.observes(t, reachFull, "pods")
	assert.NotEqual(t, "UNAVAILABLE", errorClassOf(read(reachPod(reachFull, "pod-1"))), "and once the listing is taken the pods are read")
}

// errorClassOf is the class of an error a window would be shown, and empty for none.
func errorClassOf(err error) string {
	if err == nil {
		return ""
	}
	var shown *apperror.AppError
	if errors.As(err, &shown) {
		return shown.Code
	}
	return "OTHER"
}

// The history ends the coverage of a type for every connection that records it, and two connections to one cluster record one history. Only a listing opens the coverage
// again, so when one of the two leaves, the other writes what it lists again, from the session it holds.
func TestAConnectionToTheSameClusterListsAgainWhenTheOtherLeavesTheRecording(t *testing.T) {
	t.Parallel()
	for name, leaves := range map[string]func(*reachRig){
		"turned off": func(r *reachRig) {
			r.settings.silence("p1", reachFull, true)
			r.ingest.SettingsChanged()
		},
		"disconnected": func(r *reachRig) { r.ingest.connectionStopped("p1", reachFull) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newReachRig(t, resourcev2.QueryScope{})
			rig.recordFull(t)
			rig.ingest.connectionReady("p1", reachRestricted)
			nodes, pods := rig.session(t, reachRestricted, "nodes"), rig.session(t, reachRestricted, "pods")
			ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
			ingestSnapshot(pods, resourcev2.EnumerationExhausted)
			rig.listed(t, "nodes", 2)
			rig.listed(t, "pods", 2)

			leaves(rig)

			for _, typ := range []string{"nodes", "pods"} {
				require.Eventually(t, func() bool {
					stopped := false
					for _, frame := range rig.history.sink.all() {
						switch {
						case frame.population.Type != typ:
						case frame.kind == "reset":
							stopped = true
						case stopped && frame.kind == "end":
							return true
						}
					}
					return false
				}, 10*time.Second, time.Millisecond, "a listing of %s follows the reset that the leaving connection wrote", typ)
			}
		})
	}
}

// A polled type has a gap after every list, whoever else records it: the reset that opens the gap asks nobody to list, or two connections to one cluster would ask each other forever.
func TestTwoConnectionsToTheSameClusterDoNotAskEachOtherToListAPolledTypeAgain(t *testing.T) {
	t.Parallel()
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.provider.polled = []string{"gadgets"}
	sources := make(map[string]*ingestSource)
	for _, connection := range []string{reachFull, reachRestricted} {
		rig.ingest.connectionReady("p1", connection)
		polledSnapshot(rig.session(t, connection, "gadgets"), resourcev2.EnumerationExhausted)
		_, _, decided := rig.ingest.connection("p1", connection).decided()
		source := decided["gadgets"]
		require.NotNil(t, source)
		require.Eventually(t, func() bool { return !source.busy() }, 10*time.Second, time.Millisecond, "the list of %s ends", connection)
		sources[connection] = source
	}

	assert.False(t, sources[reachFull].busy(), "the gap after the list of the second connection asked the first for no list")
}

// sourceOf is the source that follows a type of a connection.
func (r *reachRig) sourceOf(t *testing.T, connection, typ string) *ingestSource {
	t.Helper()
	_, _, sources := r.ingest.connection("p1", connection).decided()
	require.NotNil(t, sources[typ], "%s follows %s", connection, typ)
	return sources[typ]
}

// alsoRecords connects another connection to the same cluster, which lists no node and no pod.
func (r *reachRig) alsoRecords(t *testing.T, connection string) {
	t.Helper()
	r.ingest.connectionReady("p1", connection)
	nodes, pods := r.session(t, connection, "nodes"), r.session(t, connection, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	r.observes(t, connection, "nodes")
	r.observes(t, connection, "pods")
}

// leaves turns the recording off for a connection, and returns when its sources have written their resets and ended.
func (r *reachRig) leaves(t *testing.T, connection string) {
	t.Helper()
	sources := []*ingestSource{r.sourceOf(t, connection, "nodes"), r.sourceOf(t, connection, "pods")}
	r.settings.silence("p1", connection, true)
	r.ingest.SettingsChanged()
	for _, source := range sources {
		select {
		case <-source.done:
		case <-time.After(10 * time.Second):
			t.Fatalf("a source of %s did not end", connection)
		}
	}
}

// requestsOfPods is how often each connection's source of pods was asked to list again.
func (r *reachRig) requestsOfPods(t *testing.T, connections ...string) map[string]uint64 {
	t.Helper()
	requests := make(map[string]uint64, len(connections))
	for _, connection := range connections {
		requests[connection] = r.sourceOf(t, connection, "pods").requested()
	}
	return requests
}

// askedOf splits the connections into those whose source of pods was asked to list since the count was taken, and the others.
func (r *reachRig) askedOf(t *testing.T, before map[string]uint64) (asked, others []string) {
	t.Helper()
	now := r.requestsOfPods(t, slices.Collect(maps.Keys(before))...)
	for _, connection := range slices.Sorted(maps.Keys(before)) {
		if now[connection] != before[connection] {
			asked = append(asked, connection)
		} else {
			others = append(others, connection)
		}
	}
	return asked, others
}

// Two listings of one population at once have the history record as gone what one of them has not named yet, so one connection alone lists in place of one that left, and a
// second that leaves before that listing is written asks the same one again.
func TestOneConnectionAloneListsAgainInPlaceOfThoseThatLeave(t *testing.T) {
	t.Parallel()
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.recordFull(t)
	for _, connection := range []string{"conn-2", "conn-3", "conn-4"} {
		rig.alsoRecords(t, connection)
	}
	before := rig.requestsOfPods(t, "conn-2", "conn-3", "conn-4")
	// The listings that are asked for find the history refusing them, and wait: they are not written when the next connection leaves.
	rig.history.sink.failNext("begin", graphhistory.ErrRelist)
	rig.history.sink.failNext("begin", graphhistory.ErrRelist)

	rig.leaves(t, reachFull)

	asked, others := rig.askedOf(t, before)
	require.Len(t, asked, 1, "one connection lists, not every one")
	require.Eventually(t, rig.sourceOf(t, asked[0], "pods").retrying.Load, 10*time.Second, time.Millisecond)
	before = rig.requestsOfPods(t, append(asked, others[1:]...)...)

	rig.leaves(t, others[0])

	again, _ := rig.askedOf(t, before)
	assert.Equal(t, asked, again, "the one whose listing is not written yet is asked again, and no second one lists beside it")
}

// A source that the history asked to list again has ended its own coverage and not opened it yet. When it leaves in that time, the others still have to list.
func TestAConnectionThatLeavesBeforeItListedAgainStillAsksTheOtherToList(t *testing.T) {
	t.Parallel()
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.ingest.connectionReady("p1", reachFull)
	nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.observes(t, reachFull, "pods")
	rig.ingest.connectionReady("p1", reachRestricted)
	rig.session(t, reachRestricted, "nodes")
	second := rig.session(t, reachRestricted, "pods")
	ingestSnapshot(second, resourcev2.EnumerationExhausted)
	rig.observes(t, reachRestricted, "pods")
	rig.history.sink.failNext("update", graphhistory.ErrRelist)
	ingestChanged(second, ingestObservation(second, "pod-2", "uid-2", ingestNodeName("node-1"), nil))
	source := rig.sourceOf(t, reachRestricted, "pods")
	require.Eventually(t, source.retrying.Load, 10*time.Second, time.Millisecond, "the second connection waits to list again")
	before := rig.requestsOfPods(t, reachFull)

	rig.settings.silence("p1", reachRestricted, true)
	rig.ingest.SettingsChanged()
	<-source.done

	asked, _ := rig.askedOf(t, before)
	assert.Equal(t, []string{reachFull}, asked)
}

// The listing that another connection is asked for says of each resource what that connection's session knows now: the one that left may have written newer facts than the
// ones this connection last sent, and old ones must not be written over them.
func TestTheListingAskedOfAConnectionSendsTheFactsAsTheyAreNow(t *testing.T) {
	t.Parallel()
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.provider.declare("pods", ingestPodFacts(), nil)
	sessions := make(map[string]scriptedSourceOpen)
	for _, connection := range []string{reachFull, reachRestricted} {
		rig.ingest.connectionReady("p1", connection)
		nodes, pods := rig.session(t, connection, "nodes"), rig.session(t, connection, "pods")
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestPod(pods, "pod-1", nil, ingestFactsOfAPod("Running", 1, "")))
		rig.observes(t, connection, "pods")
		sessions[connection] = pods
	}
	// The counter moves, which by itself sends nothing; the pod beside it says when the change was read.
	ingestChanged(sessions[reachFull], ingestPod(sessions[reachFull], "pod-1", nil, ingestFactsOfAPod("Running", 50, "")),
		ingestPod(sessions[reachFull], "pod-9", nil, ingestFactsOfAPod("Running", 0, "")))
	require.Eventually(t, func() bool { return len(rig.history.sink.of("update", "pods")) == 1 }, 10*time.Second, time.Millisecond)
	listings := len(rig.history.sink.of("end", "pods"))

	rig.leaves(t, reachRestricted)

	require.Eventually(t, func() bool { return len(rig.history.sink.of("end", "pods")) > listings }, 10*time.Second, time.Millisecond)
	parts := rig.history.sink.of("part", "pods")
	assert.JSONEq(t, `{"phase":"Running","restarts":50}`, string(ingestUpsertNamed(t, parts[len(parts)-1].upserts, "pod-1").Attributes))
}

// The listing of a type whose scopes are those its members name is never complete for the history, so it opens no coverage: nobody is asked for one.
func TestNoListingIsAskedOfATypeWhoseScopesItsMembersName(t *testing.T) {
	t.Parallel()
	names := []string{"a"}
	rig := newReachRig(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &names}, {Dimension: "zone", Match: resourcev2.ScopeAny}}, "namespace", "zone")
	for _, connection := range []string{reachFull, reachRestricted} {
		rig.ingest.connectionReady("p1", connection)
		nodes, pods := rig.session(t, connection, "nodes"), rig.session(t, connection, "pods")
		pod := ingestObservation(pods, "pod-1", "uid-1", ingestNodeName("node-1"), nil)
		pod.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "zone", Value: "z"}}
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, pod)
		require.Eventually(t, rig.sourceOf(t, connection, "pods").following, 10*time.Second, time.Millisecond)
	}
	before := rig.requestsOfPods(t, reachFull)

	rig.leaves(t, reachRestricted)

	asked, _ := rig.askedOf(t, before)
	assert.Empty(t, asked)
}
