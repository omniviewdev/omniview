package graphquery

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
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
