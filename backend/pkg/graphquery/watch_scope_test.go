package graphquery

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func oneOf(dimension string, values ...string) resourcev2.ScopeConstraint {
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}
}

func anyOf(dimension string) resourcev2.ScopeConstraint {
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny, Values: nil}
}

func namespaceKey(namespace string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: namespace}})
}

func TestPluginChangesAndWatchCursorsBindScopeAndGeneration(t *testing.T) {
	rig := newWatchRig(t, true)
	a, b := namespaceKey("a"), namespaceKey("b")
	rig.sources.set(accesstest.Connection{
		Key: fixtureKey(), Provider: rigPlugin,
		Observed: []access.Observed{{Type: "pods", Authority: "authority", Environment: rig.env, Scopes: []string{a, b}}},
	})
	for _, scope := range []string{a, b} {
		pop := rig.pods()
		pop.Scope = scope
		require.NoError(t, rig.ref.BeginSnapshot(pop))
		require.NoError(t, rig.ref.SnapshotPart(pop, []graphhistory.Upsert{upsertOf(scope, "one", "1", "uid-1"), upsertOf(scope, "two", "1", "uid-2")}))
		require.NoError(t, rig.ref.EndSnapshot(pop, true))
		rig.ref.Advance(time.Second)
		stamp, digest := rig.ref.Clock(), strings.Repeat("a", 64)
		require.NoError(t, rig.ref.RecordActionRun(t.Context(), graphhistory.ActionRun{
			Environment: rig.env, RunID: "run-" + string(stamp), PluginID: rigPlugin, ActionID: "scale", Outcome: "succeeded",
			ActorKind: "person", Started: stamp, Finished: stamp, DescriptorDigest: digest, ParamsHash: digest,
			Links: []graphhistory.ActionLink{{Node: graphhistory.Ref{Environment: rig.env, Type: "pods", Scope: scope, Name: "one"}, Incarnation: "uid-1", Role: graphhistory.ActionRoleTarget}},
		}))
	}
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	selectPods := func(names ...string) []WatchConnection {
		return []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}, Scope: resourcev2.QueryScope{oneOf("namespace", names...)}}}
	}
	request := ChangesRequest{Connections: selectPods("a", "missing"), Runs: true}
	page, err := rig.hub.Changes(ctx, plugin, request)
	require.NoError(t, err)
	require.Len(t, page.Nodes, 2)
	require.Len(t, page.Runs, 1)
	for _, change := range page.Nodes {
		assert.Equal(t, "a", change.Resource.Reference.Address.Scope[0].Value)
	}
	assert.Equal(t, "a", page.Runs[0].Links[0].Resource.Reference.Address.Scope[0].Value)

	request.Limit = 1
	first, err := rig.hub.Changes(ctx, plugin, request)
	require.NoError(t, err)
	require.NotEmpty(t, first.Next)
	request.Cursor, request.Connections = first.Next, selectPods("missing", "a")
	_, err = rig.hub.Changes(ctx, plugin, request)
	require.NoError(t, err)
	request.Connections = selectPods("a")
	_, err = rig.hub.Changes(ctx, plugin, request)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "the same reach today does not make these the same request")

	watch := WatchRequest{Changes: &WatchChanges{Connections: selectPods("a", "missing")}}
	held, err := rig.hub.Watch(ctx, plugin, watch, DetailTrimmed)
	require.NoError(t, err)
	require.NotEmpty(t, held.Cursor)
	require.NoError(t, rig.hub.Unwatch(ctx, plugin, held.Token))
	watch.Cursor, watch.Changes.Connections = held.Cursor, selectPods("missing", "a")
	_, err = rig.hub.Watch(ctx, plugin, watch, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.RetireOwner(plugin.Holder())
	next, fresh := rig.principal(invocation.KindPlugin, rigPlugin)
	_, err = rig.hub.Watch(fresh, next, watch, DetailTrimmed)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "a new generation must not resume the old watch")
	watch.Cursor = ""
	held, err = rig.hub.Watch(fresh, next, watch, DetailTrimmed)
	require.NoError(t, err)
	watch.Cursor, watch.Changes.Connections = held.Cursor, selectPods("a")
	_, err = rig.hub.Watch(fresh, next, watch, DetailTrimmed)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "resume must not silently change the scope")
}

func TestPluginChangeDeliveryRechecksTheRoute(t *testing.T) {
	for _, watch := range []bool{false, true} {
		for _, reassign := range []bool{false, true} {
			rig := newWatchRig(t, true)
			rig.listPods("web-0")
			rig.settle()
			plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
			var held Watch
			if watch {
				held = rig.watchConnection(plugin, ctx, "")
				rig.updatePod("web-0", "2")
				rig.settle()
			}
			// The page is already read. Change the route as its first resource is named.
			rig.hub.admit = func(context.Context, string, access.Location) error {
				if reassign {
					conn := accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes")
					for i := range conn.Observed {
						conn.Observed[i].Authority = "replacement"
					}
					rig.sources.set(conn)
				} else {
					rig.sources.remove(fixtureKey())
				}
				return nil
			}
			if watch {
				got, err := rig.hub.Next(ctx, plugin, held.Token, held.Cursor, 0, DetailTrimmed)
				assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "watch, reassigned=%t", reassign)
				assert.Empty(t, got.Nodes)
			} else {
				got, err := rig.hub.Changes(ctx, plugin, ChangesRequest{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}})
				assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "changes, reassigned=%t", reassign)
				assert.Empty(t, got.Nodes)
			}
		}
	}
}

func TestPluginWatchRefreshWaitsForAnAdmittedRead(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	watched, err := rig.hub.Watch(ctx, plugin, WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{
		PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"},
	}}}}, DetailTrimmed)
	require.NoError(t, err)
	refresh := func() {
		t.Helper()
		attempts := 0
		rig.sources.observed = func(access.Key) { attempts++ }
		rig.hub.ReachChanged(rigPlugin, rigConnection)
		rig.step()
		assert.Zero(t, attempts, "an idle plugin watch cannot initiate a catalog fetch")
		rig.sources.observed = nil
		delta := rig.next(plugin, ctx, watched, watched.Cursor)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, ResetReach, delta.Reset.Cause)
		watched.Cursor = delta.Cursor
	}
	rig.sources.remove(fixtureKey())
	refresh()
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.pods()}})
	assert.True(t, rig.next(plugin, ctx, watched, watched.Cursor).quiet())
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	refresh()
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.pods()}})
	delta := rig.next(plugin, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetExpired, delta.Reset.Cause)
	require.NoError(t, rig.hub.watches.invariants())
}

func TestPluginWatchNeedsEvidenceOfReadableMaintenance(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	watched := rig.watchConnection(plugin, ctx, "")
	empty, err := rig.hub.Watch(ctx, plugin, WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{
		PluginID: rigPlugin, Connection: rigConnection, Types: []string{"missing"},
	}}}}, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired})
	rig.hub.Maintained(Maintenance{Kind: MaintenanceRules})
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Overflow: []graphhistory.Environment{rig.env}, At: rig.ref.Clock()})
	assert.True(t, rig.next(plugin, ctx, watched, watched.Cursor).quiet(), "no readable expiry, overflow or key rule")
	assert.True(t, rig.next(plugin, ctx, empty, empty.Cursor).quiet(), "nothing of an empty reach expired")
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.pods()}})
	delta := rig.next(plugin, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetExpired, delta.Reset.Cause)
}

func TestPluginRootWatchWakesForRunsAndShowsOnlyNeighbourhoodLinks(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("root", "near", "far", "remote")
	rig.updatePod("root", "2")
	require.NoError(t, rig.ref.Update(rig.pods(), []graphhistory.Upsert{upsertOf(namespaceDefault, "root", "3", "uid-root",
		edgeOf(podRef(rig.env, "near"), "owns", graphhistory.SenseForward))}, nil))
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	root := rig.rootOf("root", false)
	root.Root.Down = 1
	held := rig.watchRoot(plugin, ctx, root)
	digest := strings.Repeat("a", 64)
	run := func(name string) {
		rig.ref.Advance(time.Second)
		stamp := rig.ref.Clock()
		require.NoError(t, rig.ref.RecordActionRun(ctx, graphhistory.ActionRun{
			Environment: rig.env, RunID: "run-" + name, PluginID: rigPlugin, ActionID: "restart", Outcome: "succeeded",
			DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "a1b2c3d4", Started: stamp, Finished: stamp,
			Links: []graphhistory.ActionLink{
				{Node: podRef(rig.env, name), Incarnation: "uid-" + name, Role: graphhistory.ActionRoleTarget},
				{Node: podRef(rig.env, "far"), Incarnation: "uid-far", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
			},
		}))
		rig.settle()
		rig.step()
	}
	run("near")
	assert.Len(t, rig.log.of(held.Token), 1, "a run-only commit wakes the root watch")
	delta := rig.next(plugin, ctx, held, held.Cursor)
	require.Len(t, delta.Runs, 1)
	got := delta.Runs[0]
	assert.Equal(t, "restart", got.ActionID)
	assert.NotEqual(t, "run-near", got.RunID)
	assert.Empty(t, got.SessionLabel)
	assert.Empty(t, got.ParamsHash)
	require.Len(t, got.Links, 1)
	assert.Equal(t, "near", got.Links[0].Resource.Reference.Address.ID)
	assert.NotEmpty(t, got.Links[0].Resource.Handle)
	run("remote")
	assert.True(t, rig.next(plugin, ctx, held, delta.Cursor).quiet(), "unrelated runs in the same population stay private")
}

// A root watch that follows recorded state is a page's feed of one resource: a run that touched the resource and changed nothing of it wakes it, as it woke the page's history before.
func TestRecordedRootWatchWakesForARunThatChangedNothing(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("root", "far")
	rig.settle()
	window, ctx := rig.window()
	root := rig.rootOf("root", false)
	root.Recorded = true
	held := rig.watchRoot(window, ctx, root)
	digest := strings.Repeat("a", 64)
	rig.ref.Advance(time.Second)
	stamp := rig.ref.Clock()
	require.NoError(t, rig.ref.RecordActionRun(ctx, graphhistory.ActionRun{
		Environment: rig.env, RunID: "run-root", PluginID: rigPlugin, ActionID: "restart", Outcome: "failed",
		DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person", SessionLabel: "", Started: stamp, Finished: stamp,
		Links: []graphhistory.ActionLink{{Node: podRef(rig.env, "root"), Incarnation: "uid-root", Role: graphhistory.ActionRoleTarget}},
	}))
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(held.Token), 1, "a run-only commit wakes the watch")
	delta := rig.next(window, ctx, held, held.Cursor)
	require.Len(t, delta.Runs, 1)
	assert.Equal(t, "restart", delta.Runs[0].ActionID)
}

func TestWatchAConnectionNarrowedToAScopeIsNotWokenByAChangeInAnotherScope(t *testing.T) {
	rig := newWatchRig(t, true)
	here, elsewhere := namespaceKey("ns1"), namespaceKey("ns2")
	rig.sources.set(accesstest.Connection{
		Key: access.Key{Plugin: "scoped", Connection: "s1"}, Provider: "scoped",
		Observed: []access.Observed{{Type: "pods", Authority: "authority-of-s1", Environment: rig.env, Scopes: []string{here, elsewhere}}},
	})
	window, ctx := rig.window()
	watch := func(load string, scope resourcev2.QueryScope) Watch {
		watched, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "scoped", Connection: "s1", Types: []string{"pods"}, Scope: scope}}, Root: nil}, State: nil,
			Notify: true, Load: load, Replaces: "", Cursor: "",
		}, DetailTrimmed)
		require.NoError(t, err)
		return watched
	}
	narrowed := watch("narrowed", resourcev2.QueryScope{oneOf("namespace", "ns1")})
	wide := watch("wide", nil)
	commit := func(scope string) {
		rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{{Environment: rig.env, Type: "pods", Scope: scope}}})
	}
	marked := func() int {
		rig.hub.watches.mu.Lock()
		defer rig.hub.watches.mu.Unlock()
		return len(rig.hub.watches.marked)
	}
	require.NoError(t, rig.hub.watches.invariants())

	commit(elsewhere)
	assert.Equal(t, 1, marked(), "a change in another scope meets only the entry that follows every scope")
	rig.step()
	assert.Empty(t, rig.log.of(narrowed.Token), "a watch narrowed to a scope is not told of a change in another")
	assert.Len(t, rig.log.of(wide.Token), 1)

	rig.advance(WatchInterval)
	commit(here)
	assert.Equal(t, 2, marked(), "a change in the scope meets both entries")
	rig.step()
	assert.Len(t, rig.log.of(narrowed.Token), 1)
	assert.Len(t, rig.log.of(wide.Token), 2)

	rig.advance(WatchInterval)
	commit("")
	assert.Equal(t, 2, marked(), "a commit of every scope of the type is a commit of the scope too")
	rig.step()
	assert.Len(t, rig.log.of(narrowed.Token), 2)
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchRefusesOneOfOnAWholeType(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	for _, selection := range []resourcev2.ScopeConstraint{oneOf("namespace"), oneOf("namespace", "ns1")} {
		request := WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{
			PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}, Scope: resourcev2.QueryScope{selection},
		}}}}
		_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
		require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	}
	require.Empty(t, rig.hub.watches.entries)
}

func TestWatchFollowRequiresThePrincipalOfTheCall(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	other, _ := rig.window()
	changes := WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}}}}
	_, err := rig.hub.WatchFollow(ctx, other, changes)
	require.Equal(t, "FORBIDDEN", codeOf(err))
	watched, err := rig.hub.WatchFollow(ctx, window, changes)
	require.NoError(t, err)
	_, err = rig.hub.NextFollow(ctx, other, watched.Token, watched.Cursor)
	require.Equal(t, "FORBIDDEN", codeOf(err))
}

func TestWatchFollowRequiresCoverageOfEveryType(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	changes := WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods", "nodes"}}}}
	rig.gate.set(func(g *scriptedGate) { g.disabled = true })
	_, err := rig.hub.WatchFollow(ctx, window, changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	rig.gate.set(func(g *scriptedGate) { g.disabled = false })
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	_, err = rig.hub.WatchFollow(ctx, window, changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	require.Empty(t, rig.hub.watches.entries)
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes"))
	watched, err := rig.hub.WatchFollow(ctx, window, changes)
	require.NoError(t, err)
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	_, err = rig.hub.NextFollow(ctx, window, watched.Token, watched.Cursor)
	require.ErrorIs(t, err, ErrFollowNotCovered, "coverage can also lapse after the watch started")
}

func TestWatchFollowIdleWaitDoesNotPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchRig(t, true)
		window, ctx := rig.window()
		rig.listPods("one")
		rig.settle()
		watched, err := rig.hub.WatchFollow(ctx, window, WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}}}})
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, waitErr := rig.hub.NextFollow(ctx, window, watched.Token, watched.Cursor)
			done <- waitErr
		}()
		synctest.Wait()
		reads := rig.reader.calls("PopulationChanges")
		rig.advance(time.Hour)
		synctest.Wait()
		require.Equal(t, reads, rig.reader.calls("PopulationChanges"))
		require.Zero(t, rig.clock.armed())
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
	})
}

func TestWatchAScopeThatNamesTwoDimensionsIsOneEntryInWhateverOrderItIsWritten(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.sources.set(accesstest.Connection{
		Key: access.Key{Plugin: rigPlugin, Connection: rigConnection}, Provider: rigPlugin,
		Observed: []access.Observed{{Type: "pods", Authority: "authority", Environment: rig.env, Scopes: []string{namespaceKey("ns1")}}},
	})
	window, ctx := rig.window()
	take := func(load string, scope resourcev2.QueryScope) {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}, Scope: scope}}, Root: nil}, State: nil,
			Notify: true, Load: load, Replaces: "", Cursor: "",
		}, DetailTrimmed)
		require.NoError(t, err)
	}
	take("a", resourcev2.QueryScope{oneOf("namespace", "ns1", "ns2"), oneOf("region", "east")})
	take("b", resourcev2.QueryScope{oneOf("region", "east"), oneOf("namespace", "ns2", "ns1")})
	rig.hub.watches.mu.Lock()
	entries := len(rig.hub.watches.entries)
	rig.hub.watches.mu.Unlock()
	assert.Equal(t, 1, entries, "two requests that select the same scope share what they follow")

	take("c", resourcev2.QueryScope{oneOf("namespace", "ns1"), oneOf("region", "east")})
	take("d", nil)
	rig.hub.watches.mu.Lock()
	entries = len(rig.hub.watches.entries)
	rig.hub.watches.mu.Unlock()
	assert.Equal(t, 3, entries, "another scope, and no scope, are entries of their own")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchAScopeThatAReadTargetWouldRefuseIsRefused(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	for name, scope := range map[string]resourcev2.QueryScope{
		"a dimension twice":          {oneOf("namespace", "a"), anyOf("namespace")},
		"an unknown match":           {{Dimension: "namespace", Match: "like", Values: nil}},
		"values for any":             {{Dimension: "namespace", Match: resourcev2.ScopeAny, Values: &[]string{"a"}}},
		"no values for oneOf":        {{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: nil}},
		"a dimension with no name":   {oneOf("", "a")},
		"a value of unwritable text": {oneOf("namespace", "a\x00b")},
	} {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil, Scope: scope}}, Root: nil}, State: nil,
			Notify: true, Load: "", Replaces: "", Cursor: "",
		}, DetailTrimmed)
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), name)
	}
	rig.hub.watches.mu.Lock()
	defer rig.hub.watches.mu.Unlock()
	assert.Empty(t, rig.hub.watches.entries, "a scope that is refused leaves no watch behind")
}

func TestScopeWithin(t *testing.T) {
	for name, test := range map[string]struct {
		scope resourcev2.QueryScope
		key   string
		want  bool
	}{
		"a value of the scope":                                     {resourcev2.QueryScope{oneOf("namespace", "a", "b")}, namespaceKey("b"), true},
		"a value that is not":                                      {resourcev2.QueryScope{oneOf("namespace", "a", "b")}, namespaceKey("c"), false},
		"any value":                                                {resourcev2.QueryScope{anyOf("namespace")}, namespaceKey("c"), true},
		"a dimension the scope leaves out":                         {resourcev2.QueryScope{oneOf("region", "east")}, namespaceKey("c"), false},
		"no dimension asked":                                       {nil, namespaceKey("c"), true},
		"a dimension the key has not":                              {resourcev2.QueryScope{oneOf("namespace", "a")}, graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "region", Value: "a"}}), false},
		"any of a dimension the key has not":                       {resourcev2.QueryScope{anyOf("namespace")}, graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "region", Value: "a"}}), true},
		"a key that is not written by the history is never missed": {resourcev2.QueryScope{oneOf("namespace", "a")}, "namespace=b&namespace=c", true},
		"no value of oneOf":                                        {resourcev2.QueryScope{oneOf("namespace")}, namespaceKey("a"), false},
	} {
		assert.Equal(t, test.want, scopeWithin(test.scope, test.key), name)
	}
}

// A page's feed of one resource is read when that resource, or a run that touched it, moved: an update of another member of its population wakes nobody, so no reader reads for it.
func TestRecordedRootWatchSleepsThroughAnUnrelatedUpdate(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("root", "far")
	rig.settle()
	window, ctx := rig.window()
	root := rig.rootOf("root", false)
	root.Recorded = true
	held := rig.watchRoot(window, ctx, root)
	update := func(name, revision string) int {
		rig.updatePod(name, revision)
		rig.settle()
		rig.advance(WatchInterval)
		return len(rig.log.of(held.Token))
	}
	// The first commit of the population is where the watch learns where it stands.
	woken := update("far", "2")
	cursor := rig.next(window, ctx, held, held.Cursor).Cursor

	assert.Equal(t, woken, update("far", "3"), "an unrelated update wakes nobody")
	assert.Equal(t, woken+1, update("root", "2"), "an update of the resource wakes its watch")
	require.NotEmpty(t, rig.next(window, ctx, held, cursor).Nodes)
}
