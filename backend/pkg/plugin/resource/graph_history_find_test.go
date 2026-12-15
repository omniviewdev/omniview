package resource

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func findScope(namespace string) []resourcev2.ScopeEntry {
	return []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
}

// locateAnyPod names any resource of the cluster the tests read in the host's terms, with the authority it is given, as the
// reach of a connection names the resources of its types.
func locateAnyPod(authority string) func(graphhistory.Ref) (graphHistoryLocation, bool) {
	return func(ref graphhistory.Ref) (graphHistoryLocation, bool) {
		entries, err := graphhistory.ParseScopeKey(ref.Scope)
		if err != nil {
			return graphHistoryLocation{}, false
		}
		scope := make([]resourcev2.ScopeEntry, 0, len(entries))
		for _, entry := range entries {
			scope = append(scope, resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
		}
		address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: authority, Type: ref.Type, Scope: scope, ID: ref.Name}
		return graphHistoryLocation{
			PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"},
			Reference: resourcev2.ResourceReference{Address: address, Incarnation: nil},
		}, true
	}
}

// reachOfAnyPod is the reach of a connection that records its pods: it names every pod with the authority it is given.
func reachOfAnyPod(authority string) graphHistoryReachFunc {
	return func(context.Context, GraphHistoryTarget) (graphHistoryReach, error) {
		return graphHistoryReach{
			Environment: historyEnvironment,
			Allow:       []graphhistory.Population{{Environment: historyEnvironment, Type: "pods", Scope: ""}},
			Locate:      locateAnyPod(authority),
		}, nil
	}
}

func TestGraphHistoryFindAsksForOneTypeByPrefixAndNamesEveryMatchForTheCallerAndAdmitsItAgain(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "web-1", "web-2"}})
	var asked graphhistory.FindQuery
	fixture.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		asked = query
		return graphhistory.FindResult{
			Matches: []graphhistory.Match{
				{Ref: historyRef("web-0"), State: graphhistory.NodeLive},
				{Ref: historyRef("web-1"), State: graphhistory.NodeHistorical},
				{Ref: historyRef("web-2"), State: graphhistory.NodeRemoved},
			},
			Next:       "cursor-2",
			Coverage:   graphhistory.Coverage{Partial: true, Unobserved: []graphhistory.Population{{Environment: historyEnvironment, Type: "pods", Scope: "namespace=default"}}, UnobservedTotal: 1},
			Truncation: graphhistory.Cut(graphhistory.CauseRows),
		}, nil
	}

	result, err := fixture.service.Find(context.Background(), GraphHistoryFindRequest{
		Target: historyConnection(), Type: "pods", Scope: findScope("default"), Prefix: "web-", At: "1700000000000002", Limit: 3, Cursor: "cursor-1",
	})

	require.NoError(t, err)
	assert.Equal(t, graphhistory.FindQuery{
		Environment: historyEnvironment, Type: "pods", Scope: "namespace=default", Prefix: "web-", At: "1700000000000002", Limit: 3, Cursor: "cursor-1",
		Allow: []graphhistory.Population{{Environment: historyEnvironment, Type: "pods", Scope: ""}, {Environment: historyEnvironment, Type: "replicasets", Scope: ""}},
	}, asked, "the history is asked about one type of the environment of the connection, in the scope that was named, and for what the caller may read")
	require.Len(t, result.Matches, 3)
	for i, name := range []string{"web-0", "web-1", "web-2"} {
		assert.Equal(t, name, result.Matches[i].Resource.Reference.Address.ID, "the order of the history is kept")
		assert.Equal(t, "authority:c1", result.Matches[i].Resource.Reference.Address.Authority, "a match carries the current authority of its connection")
		assert.Equal(t, "kubernetes", result.Matches[i].Resource.PluginID)
	}
	assert.Equal(t, []graphhistory.NodeState{graphhistory.NodeLive, graphhistory.NodeHistorical, graphhistory.NodeRemoved},
		[]graphhistory.NodeState{result.Matches[0].State, result.Matches[1].State, result.Matches[2].State}, "each match says how it stands now")
	assert.Equal(t, "cursor-2", result.Next)
	assert.True(t, result.Coverage.Partial, "what the history says of its coverage reaches the window unchanged")
	assert.Equal(t, graphhistory.Cut(graphhistory.CauseRows), result.Truncation)

	objects := make(map[string]int)
	for _, target := range *fixture.admitted {
		objects[target.Object]++
	}
	assert.Equal(t, 1, objects[""], "the connection is admitted for the call")
	for _, name := range []string{"web-0", "web-1", "web-2"} {
		assert.Equal(t, 1, objects[name], "every match of the answer is admitted again: "+name)
	}
	assert.ElementsMatch(t, []string{"web-0", "web-1", "web-2"}, *fixture.validated, "and checked against the catalog and authority of its route")
}

func TestGraphHistoryFindAnswersAPageWithNoMatchAsAnEmptyListAndKeepsItsCursor(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		return graphhistory.FindResult{Next: "examined-up-to-here", Truncation: graphhistory.Cut(graphhistory.CauseScan)}, nil
	}

	result, err := fixture.service.Find(context.Background(), GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", Prefix: "web-"})

	require.NoError(t, err)
	assert.NotNil(t, result.Matches, "the list is an array on the wire, never null")
	assert.Empty(t, result.Matches)
	assert.Equal(t, "examined-up-to-here", result.Next, "a page that the bound on the work of the read ended is not the end of the list")
	assert.Equal(t, graphhistory.Cut(graphhistory.CauseScan), result.Truncation)
	wire, err := json.Marshal(result)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"matches":[]`)
}

func TestGraphHistoryNamesEveryResourceItReturnsWithTheHostsKeyOfItsCurrentAddress(t *testing.T) {
	const current = "authority:rotated"
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.service.reach = reachOfAnyPod(current)
	fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
		return graphhistory.NeighbourhoodResult{
			Nodes: []graphhistory.Node{
				{Ref: historyRef("web-0"), Depth: 0, State: graphhistory.NodeLive},
				{Ref: historyRef("owner-0"), Depth: -1, State: graphhistory.NodeRemoved},
			},
			Links: []graphhistory.Link{{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by"}},
		}, nil
	}
	fixture.backend.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
		return graphhistory.ChangesResult{
			Nodes: []graphhistory.NodeChange{{Kind: graphhistory.ChangeRemoved, At: "1700000000000003", Ref: historyRef("owner-0")}},
			Links: []graphhistory.LinkChange{{
				Kind: graphhistory.ChangeRemoved, At: "1700000000000003",
				Link: graphhistory.Link{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by"},
			}},
		}, nil
	}
	fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		return graphhistory.FindResult{Matches: []graphhistory.Match{
			{Ref: historyRef("owner-0"), State: graphhistory.NodeRemoved},
			{Ref: historyRef("web-0"), State: graphhistory.NodeLive},
		}}, nil
	}
	ctx := context.Background()

	hood, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})
	require.NoError(t, err)
	changes, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: historyTarget("web-0"), Up: 1})
	require.NoError(t, err)
	found, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})
	require.NoError(t, err)

	var returned []GraphHistoryResource
	for _, node := range hood.Nodes {
		returned = append(returned, node.Resource)
	}
	for _, change := range changes.Nodes {
		returned = append(returned, change.Resource)
	}
	for _, change := range changes.Edges {
		returned = append(returned, change.Source, change.Target)
	}
	for _, match := range found.Matches {
		returned = append(returned, match.Resource)
	}
	require.Len(t, returned, 7)
	keyOf := func(authority, name string) string {
		address := historyPod(name).Address
		address.Authority = authority
		key, keyErr := registry.CanonicalAddressKey(address)
		require.NoError(t, keyErr)
		return key
	}
	for _, resource := range returned {
		name := resource.Reference.Address.ID
		assert.Equal(t, keyOf(current, name), resource.AddressKey, "the key is the host's own, of the address the resource has now: "+name)
		assert.NotEqual(t, keyOf("authority:c1", name), resource.AddressKey, "and not of the address the caller named it by: "+name)
	}
	assert.NotEqual(t, keyOf(current, "web-0"), keyOf(current, "owner-0"), "two resources have two keys")
	assert.Equal(t, hood.Nodes[1].Resource.AddressKey, found.Matches[0].Resource.AddressKey, "a resource that is gone has the key it had, in every answer")
	wire, err := json.Marshal(found.Matches[0].Resource)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"addressKey":"`)
}

func TestGraphHistoryFindRefusesATypeOrAScopeTheCallerMayNotReadBeforeAskingTheHistory(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	allow := []graphhistory.Population{{Environment: historyEnvironment, Type: "pods", Scope: "namespace=default"}}
	fixture.service.reach = func(context.Context, GraphHistoryTarget) (graphHistoryReach, error) {
		return graphHistoryReach{Environment: historyEnvironment, Allow: allow}, nil
	}
	var asked graphhistory.FindQuery
	fixture.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		asked = query
		return graphhistory.FindResult{}, nil
	}
	ctx := context.Background()

	for name, request := range map[string]GraphHistoryFindRequest{
		"another type": {Type: "secrets", Scope: findScope("default")},
		"a type of which the caller may read no scope": {Type: "secrets"},
		"another scope of a type the caller may read":  {Type: "pods", Scope: findScope("kube-system")},
	} {
		request.Target = historyConnection()
		_, err := fixture.service.Find(ctx, request)
		assert.Equal(t, "NOT_FOUND", codeOf(t, err), name+": answered as a population that was never recorded")
	}
	assert.Zero(t, fixture.backend.readCount(), "a type or a scope outside the reach is never asked about")

	_, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", Scope: findScope("default")})
	require.NoError(t, err, "the scope within the reach is read")
	assert.Equal(t, "namespace=default", asked.Scope)

	_, err = fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})
	require.NoError(t, err, "every scope of a type is read when the caller may read one: the allow list is permission, never selection")
	assert.Empty(t, asked.Scope)
	assert.Equal(t, allow, asked.Allow, "and the history is told which scopes it may read")
}

func TestGraphHistoryFindRefusesAnAnswerThatHoldsAResourceItWasNotAskedAbout(t *testing.T) {
	request := GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", Scope: findScope("default"), Prefix: "web-"}
	for name, stranger := range map[string]graphhistory.Ref{
		"another type":        {Environment: historyEnvironment, Type: "replicasets", Scope: "namespace=default", Name: "web-9"},
		"another environment": {Environment: "environment-2", Type: "pods", Scope: "namespace=default", Name: "web-9"},
		"another scope than the one that was named":  {Environment: historyEnvironment, Type: "pods", Scope: "namespace=kube-system", Name: "web-9"},
		"a name that does not begin with the prefix": {Environment: historyEnvironment, Type: "pods", Scope: "namespace=default", Name: "api-9"},
	} {
		fixture := newHistoryFixture(t, fixtureOptions{})
		fixture.service.reach = reachOfAnyPod("authority:c1")
		fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
			return graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: historyRef("web-0")}, {Ref: stranger}}}, nil
		}

		result, err := fixture.service.Find(context.Background(), request)

		assert.Equal(t, "INTERNAL", codeOf(t, err), name+": the history is not trusted to have kept to what it was asked about")
		assert.Empty(t, result.Matches, name+": no part of the answer is shown")
	}

	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.service.reach = reachOfAnyPod("authority:c1")
	fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		return graphhistory.FindResult{Matches: []graphhistory.Match{
			{Ref: graphhistory.Ref{Environment: historyEnvironment, Type: "pods", Scope: "namespace=default", Name: "web-0"}},
			{Ref: graphhistory.Ref{Environment: historyEnvironment, Type: "pods", Scope: "namespace=kube-system", Name: "web-0"}},
		}}, nil
	}
	result, err := fixture.service.Find(context.Background(), GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", Prefix: "web-"})
	require.NoError(t, err, "a find that names no scope is answered from every scope the caller may read")
	assert.Len(t, result.Matches, 2)
}

func TestGraphHistoryFindFailsWholeWhenAMatchIsRefusedOnTheSecondLookOrItsConnectionWentAway(t *testing.T) {
	for name, test := range map[string]struct {
		options fixtureOptions
		code    string
	}{
		"the boundary refuses it": {
			fixtureOptions{located: []string{"web-0", "web-1"}, deny: func(target invocation.Target) bool { return target.Object == "web-1" }},
			"FORBIDDEN",
		},
		"it is not current for its route": {
			fixtureOptions{located: []string{"web-0", "web-1"}, refuse: func(reference resourcev2.ResourceReference) error {
				if reference.Address.ID == "web-1" {
					return resourcev2.NewError("RESET_REQUIRED", "Reference authority is not current for this route.")
				}
				return nil
			}},
			"RESET_REQUIRED",
		},
		"the caller has no route to it any more": {fixtureOptions{located: []string{"web-0"}}, "RESET_REQUIRED"},
	} {
		fixture := newHistoryFixture(t, test.options)
		fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
			return graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: historyRef("web-0")}, {Ref: historyRef("web-1")}}}, nil
		}

		result, err := fixture.service.Find(context.Background(), GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})

		assert.Equal(t, test.code, codeOf(t, err), name)
		assert.Empty(t, result.Matches, name+": no part of an answer that was refused is shown")
	}
}

func TestGraphHistoryHoldsEveryFindToItsBounds(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	long := strings.Repeat("l", graphhistory.MaxNameBytes+1)
	noConnection := GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}

	for name, request := range map[string]GraphHistoryFindRequest{
		"a find of a resource":                 {Target: historyTarget("web-0"), Type: "pods"},
		"a find without a connection":          {Target: noConnection, Type: "pods"},
		"a find without a type":                {Target: historyConnection()},
		"a type that is too long":              {Target: historyConnection(), Type: long},
		"a scope that names a dimension twice": {Target: historyConnection(), Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "namespace", Value: "b"}}},
		"a scope with an empty dimension":      {Target: historyConnection(), Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "", Value: "a"}}},
		"a prefix that is too long":            {Target: historyConnection(), Type: "pods", Prefix: long},
		"a prefix that is not UTF-8":           {Target: historyConnection(), Type: "pods", Prefix: "web-\xff"},
		"a prefix with a NUL byte":             {Target: historyConnection(), Type: "pods", Prefix: "web-\x00"},
		"an instant that is a date":            {Target: historyConnection(), Type: "pods", At: "2026-12-07"},
		"a negative page":                      {Target: historyConnection(), Type: "pods", Limit: -1},
		"a page over 250 resources":            {Target: historyConnection(), Type: "pods", Limit: graphhistory.MaxFindResults + 1},
		"a cursor over its bound":              {Target: historyConnection(), Type: "pods", Cursor: strings.Repeat("c", graphhistory.MaxCursorBytes+1)},
	} {
		_, err := fixture.service.Find(context.Background(), request)
		assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), name)
	}

	assert.Zero(t, fixture.backend.readCount(), "a request over a bound never reaches the history")
	assert.Empty(t, *fixture.admitted, "nor does it reach the boundary")
}

func TestGraphHistoryFindAcceptsARequestAtItsBoundsAndRefusesAnAnswerOverThem(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	var asked graphhistory.FindQuery
	fixture.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		asked = query
		return graphhistory.FindResult{}, nil
	}
	prefix := strings.Repeat("p", graphhistory.MaxNameBytes)
	cursor := strings.Repeat("c", graphhistory.MaxCursorBytes)
	require.GreaterOrEqual(t, graphhistory.MaxCursorBytes, 2*graphhistory.MaxNameBytes+1,
		"a find can be continued from the resource with the longest scope key and the longest name")

	_, err := fixture.service.Find(context.Background(), GraphHistoryFindRequest{
		Target: historyConnection(), Type: "pods", Prefix: prefix, Limit: graphhistory.MaxFindResults, Cursor: cursor,
	})

	require.NoError(t, err)
	assert.Equal(t, prefix, asked.Prefix)
	assert.Equal(t, graphhistory.MaxFindResults, asked.Limit)
	assert.Equal(t, cursor, asked.Cursor)

	fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		return graphhistory.FindResult{Matches: make([]graphhistory.Match, graphhistory.MaxFindResults+1)}, nil
	}
	_, err = fixture.service.Find(context.Background(), GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})
	assert.Equal(t, "INTERNAL", codeOf(t, err), "the history is not trusted to keep to the bounds it was asked to")
}

func TestGraphHistoryFindIsRefusedWhileTheHistoryCannotServeAndHasNoReachUntilTheIngestGivesIt(t *testing.T) {
	unavailable := newHistoryFixture(t, fixtureOptions{})
	unavailable.backend.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}
	off := newHistoryFixture(t, fixtureOptions{})
	off.settings.enabled = false
	request := GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"}

	_, unavailableErr := unavailable.service.Find(context.Background(), request)
	_, offErr := off.service.Find(context.Background(), request)

	assert.Equal(t, "UNAVAILABLE", codeOf(t, unavailableErr))
	assert.Equal(t, "UNAVAILABLE", codeOf(t, offErr), "recording is off for this connection, as Info says")
	assert.Zero(t, unavailable.backend.readCount())
	assert.Zero(t, off.backend.readCount())

	backend := newHistoryBackend()
	service := NewGraphHistoryService(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil), backend, &historySettings{enabled: true, depth: 2}, nil, nil, logging.Default())
	_, err := service.Find(context.Background(), request)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "no connection has an environment yet, so there is nothing to look in")
	assert.Zero(t, backend.readCount(), "a read with no populations the caller may read never reaches the history")
}

// historyNames is a history that holds some resources and answers a find as the seam says: the names of one type that begin
// with the prefix, in ascending order of scope key and then name, byte for byte, a page at a time, by a cursor that names where
// the order was left.
func historyNames(refs []graphhistory.Ref) func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
	return func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		var matched []graphhistory.Ref
		for _, ref := range refs {
			if ref.Environment == query.Environment && ref.Type == query.Type && (query.Scope == "" || ref.Scope == query.Scope) && strings.HasPrefix(ref.Name, query.Prefix) {
				matched = append(matched, ref)
			}
		}
		slices.SortFunc(matched, func(a, b graphhistory.Ref) int {
			return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Name, b.Name))
		})
		if query.Cursor != "" {
			scope, name, _ := strings.Cut(query.Cursor, "\x00")
			matched = slices.DeleteFunc(matched, func(ref graphhistory.Ref) bool {
				return cmp.Or(cmp.Compare(ref.Scope, scope), cmp.Compare(ref.Name, name)) <= 0
			})
		}
		limit := cmp.Or(query.Limit, graphhistory.DefaultFindResults)
		var result graphhistory.FindResult
		if len(matched) > limit {
			matched = matched[:limit]
			result.Next = matched[limit-1].Scope + "\x00" + matched[limit-1].Name
			result.Truncation = graphhistory.Cut(graphhistory.CauseRows)
		}
		for _, ref := range matched {
			result.Matches = append(result.Matches, graphhistory.Match{Ref: ref, State: graphhistory.NodeLive})
		}
		return result, nil
	}
}

func TestGraphHistoryFindPagesThroughEveryMatchOnceInOrder(t *testing.T) {
	ref := func(namespace, name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: historyEnvironment, Type: "pods", Scope: "namespace=" + namespace, Name: name}
	}
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.service.reach = reachOfAnyPod("authority:c1")
	fixture.backend.find = historyNames([]graphhistory.Ref{
		ref("b", "web-1"), ref("a", "web-2"), ref("b", "api-0"), ref("a", "web-0"), ref("b", "web-0"), ref("a", "web-10"), ref("a", "api-0"),
	})
	want := []string{"namespace=a/web-0", "namespace=a/web-10", "namespace=a/web-2", "namespace=b/web-0", "namespace=b/web-1"}

	for _, limit := range []int{0, 1, 2, 5} {
		var names []string
		cursor := ""
		for page := 0; ; page++ {
			require.Less(t, page, 10, "a find that never ends returns its cursor again")
			result, err := fixture.service.Find(context.Background(), GraphHistoryFindRequest{
				Target: historyConnection(), Type: "pods", Prefix: "web-", Limit: limit, Cursor: cursor,
			})
			require.NoError(t, err)
			for _, match := range result.Matches {
				address := match.Resource.Reference.Address
				names = append(names, graphhistory.ScopeKey(scopeEntries(address.Scope))+"/"+address.ID)
			}
			if result.Next == "" {
				break
			}
			cursor = result.Next
		}
		assert.Equal(t, want, names, "following the cursor returns every match once, in order, with a page of %d", limit)
	}
}

func TestGraphHistoryFindStopsWhenTheCallerLeaves(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.backend.entered = make(chan struct{}, 1)
	ctx, leave := context.WithCancel(context.Background())
	go func() {
		<-fixture.backend.entered
		leave()
	}()

	_, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})

	assert.Equal(t, "CANCELLED", codeOf(t, err), "the caller's cancellation reaches the history")
}

func TestGraphHistoryChangesAndVersionsSayWhenAChangeWasFoundAfterAGap(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "owner-0"}})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		return graphhistory.HistoryResult{Versions: []graphhistory.Version{
			{From: "1700000000000009", FromGap: "1700000000000005"},
			{From: "1700000000000002", To: "1700000000000009", ToGap: "1700000000000005", EndReason: graphhistory.EndChanged},
		}}, nil
	}
	fixture.backend.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
		return graphhistory.ChangesResult{
			Nodes: []graphhistory.NodeChange{
				{Kind: graphhistory.ChangeModified, At: "1700000000000009", AtGap: "1700000000000005", Ref: historyRef("web-0")},
				{Kind: graphhistory.ChangeModified, At: "1700000000000010", Ref: historyRef("web-0")},
			},
			Links: []graphhistory.LinkChange{{
				Kind: graphhistory.ChangeRemoved, At: "1700000000000009", AtGap: "1700000000000005",
				Link: graphhistory.Link{Source: historyRef("web-0"), Target: historyRef("owner-0"), Relationship: "owned_by", Sense: graphhistory.SenseInverse, From: "1700000000000001", To: "1700000000000009"},
			}},
			Truncation: graphhistory.Cut(graphhistory.CauseScan),
		}, nil
	}
	ctx := context.Background()

	versions, err := fixture.service.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
	require.NoError(t, err)
	changes, err := fixture.service.Changes(ctx, GraphHistoryChangesRequest{Target: historyTarget("web-0"), Up: 1})
	require.NoError(t, err)

	require.Len(t, versions.Versions, 2)
	assert.Equal(t, graphhistory.Instant("1700000000000005"), versions.Versions[0].FromGap, "the start of the gap a version began in")
	assert.Empty(t, versions.Versions[0].ToGap, "a version that is current has no end to find")
	assert.Empty(t, versions.Versions[1].FromGap, "a version that was seen to begin has no gap")
	assert.Equal(t, graphhistory.Instant("1700000000000005"), versions.Versions[1].ToGap, "the start of the gap a version ended in")
	require.Len(t, changes.Nodes, 2)
	assert.Equal(t, graphhistory.Instant("1700000000000005"), changes.Nodes[0].AtGap)
	assert.Empty(t, changes.Nodes[1].AtGap, "a change that was seen as it happened has no gap, whatever the change before it has")
	require.Len(t, changes.Edges, 1)
	assert.Equal(t, graphhistory.Instant("1700000000000005"), changes.Edges[0].AtGap)
	assert.Equal(t, "owner-0", changes.Edges[0].Source.Reference.Address.ID, "the ends of an inverse relationship are swapped, and the gap stays with the change")
	assert.Equal(t, graphhistory.Cut(graphhistory.CauseScan), changes.Truncation, "a result that left some gaps unread says so")

	version, err := json.Marshal(versions.Versions[1])
	require.NoError(t, err)
	assert.Contains(t, string(version), `"fromGap":""`, "an entry always says it, with the empty instant when there is no gap")
	assert.Contains(t, string(version), `"toGap":"1700000000000005"`)
	unmarked, err := json.Marshal(changes.Nodes[1])
	require.NoError(t, err)
	assert.Contains(t, string(unmarked), `"atGap":""`)
	marked, err := json.Marshal(changes.Edges[0])
	require.NoError(t, err)
	assert.Contains(t, string(marked), `"atGap":"1700000000000005"`)
}
