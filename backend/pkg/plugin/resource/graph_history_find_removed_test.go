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
)

// removedBase is an instant of the tests, in microseconds since the epoch, and removedAt names the instant that many
// microseconds after it.
const removedBase = int64(1_700_000_000_000_000)

func removedAt(after int64) graphhistory.Instant {
	return graphhistory.InstantFromMicros(removedBase + after)
}

func TestGraphHistoryFindAsksForTheRemovedResourcesOnlyWhenTheRequestDoesAndSaysWhichMatchesAreRemoved(t *testing.T) {
	names := []string{"web-live", "web-other", "web-since", "web-gone", "web-back", "web-renamed"}
	fixture := newHistoryFixture(t, fixtureOptions{located: names})
	var asked []graphhistory.FindQuery
	fixture.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		asked = append(asked, query)
		if !query.IncludeRemoved {
			return graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: historyRef("web-live"), State: graphhistory.NodeLive}}}, nil
		}
		return graphhistory.FindResult{Matches: []graphhistory.Match{
			{Ref: historyRef("web-live"), State: graphhistory.NodeLive},
			{Ref: historyRef("web-other"), State: graphhistory.NodeHistorical},
			{Ref: historyRef("web-since"), State: graphhistory.NodeRemoved},
			{Ref: historyRef("web-gone"), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: removedAt(40)},
			{Ref: historyRef("web-back"), State: graphhistory.NodeLive, Removed: true, RemovedAt: removedAt(50), RemovedGap: removedAt(30)},
			{Ref: historyRef("web-renamed"), State: graphhistory.NodeHistorical, Removed: true, RemovedAt: removedAt(100)},
		}}, nil
	}
	ctx := context.Background()

	result, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", Prefix: "web-", At: removedAt(100), IncludeRemoved: true})
	require.NoError(t, err)
	plain, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", Prefix: "web-", At: removedAt(100)})
	require.NoError(t, err)

	require.Len(t, asked, 2)
	assert.True(t, asked[0].IncludeRemoved, "the history is asked for the removed resources when the request asks for them")
	assert.False(t, asked[1].IncludeRemoved, "and is not asked for them when it does not")
	assert.Len(t, plain.Matches, 1)
	assert.False(t, plain.Matches[0].Removed)

	type removal struct {
		removed bool
		at, gap graphhistory.Instant
		state   graphhistory.NodeState
	}
	want := []removal{
		{false, "", "", graphhistory.NodeLive},                      // existed at the instant, and exists now
		{false, "", "", graphhistory.NodeHistorical},                // existed at the instant, and its name now holds another object
		{false, "", "", graphhistory.NodeRemoved},                   // existed at the instant, and has been removed since
		{true, removedAt(40), "", graphhistory.NodeRemoved},         // removed at the instant, and gone
		{true, removedAt(50), removedAt(30), graphhistory.NodeLive}, // removed at the instant, back as the same object, found after a gap
		{true, removedAt(100), "", graphhistory.NodeHistorical},     // removed at the instant, and its name now holds another object
	}
	require.Len(t, result.Matches, len(want))
	keys := make(map[string]string)
	for i, match := range result.Matches {
		assert.Equal(t, names[i], match.Resource.Reference.Address.ID, "the order of the history is kept")
		got := removal{match.Removed, match.RemovedAt, match.RemovedGap, match.State}
		assert.Equal(t, want[i], got, names[i])
		assert.NotEmpty(t, match.Resource.AddressKey, "a removed resource has the key of its address like any other: "+names[i])
		keys[match.Resource.AddressKey] = names[i]
	}
	assert.Len(t, keys, len(names), "each resource has a key of its own, removed or not")

	removedWire, err := json.Marshal(result.Matches[4])
	require.NoError(t, err)
	assert.Contains(t, string(removedWire), `"state":"live","removed":true,"removedAt":"`+string(removedAt(50))+`","removedGap":"`+string(removedAt(30))+`"`)
	liveWire, err := json.Marshal(result.Matches[0])
	require.NoError(t, err)
	assert.Contains(t, string(liveWire), `"removed":false,"removedAt":"","removedGap":""`, "a match always says it, with an empty instant when it is not removed")
}

func TestGraphHistoryFindRefusesARemovalThatDoesNotFitWhatWasAsked(t *testing.T) {
	removed := func(at, gap graphhistory.Instant) graphhistory.Match {
		return graphhistory.Match{Ref: historyRef("web-0"), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: at, RemovedGap: gap}
	}
	instant := removedAt(100)
	asking := GraphHistoryFindRequest{At: instant, IncludeRemoved: true}
	for name, test := range map[string]struct {
		request GraphHistoryFindRequest
		match   graphhistory.Match
		refused bool
	}{
		"a removed resource in a find that did not ask for them":         {request: GraphHistoryFindRequest{At: instant}, match: removed(removedAt(40), ""), refused: true},
		"a removal that says nothing of when":                            {request: asking, match: removed("", ""), refused: true},
		"a removal after the instant that was read":                      {request: asking, match: removed(removedAt(101), ""), refused: true},
		"a removal at a time that is no instant":                         {request: asking, match: removed("2026-12-07", ""), refused: true},
		"a gap that begins after the removal":                            {request: asking, match: removed(removedAt(40), removedAt(41)), refused: true},
		"a gap that is no instant":                                       {request: asking, match: removed(removedAt(40), "earlier"), refused: true},
		"a resource that is not removed, with a time of removal":         {request: asking, match: graphhistory.Match{Ref: historyRef("web-0"), State: graphhistory.NodeLive, RemovedAt: removedAt(40)}, refused: true},
		"a resource that is not removed, with the gap of a removal":      {request: asking, match: graphhistory.Match{Ref: historyRef("web-0"), State: graphhistory.NodeLive, RemovedGap: removedAt(40)}, refused: true},
		"a removal at the very instant that was read":                    {request: asking, match: removed(instant, ""), refused: false},
		"a gap that begins at the removal":                               {request: asking, match: removed(removedAt(40), removedAt(40)), refused: false},
		"a removal in a find of the state now, whenever it happened":     {request: GraphHistoryFindRequest{IncludeRemoved: true}, match: removed(removedAt(999_999), removedAt(5)), refused: false},
		"a find that asked for them and found only resources that exist": {request: asking, match: graphhistory.Match{Ref: historyRef("web-0"), State: graphhistory.NodeLive}, refused: false},
	} {
		fixture := newHistoryFixture(t, fixtureOptions{})
		fixture.service.reach = reachOfAnyPod("authority:c1")
		fixture.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
			return graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: historyRef("web-1"), State: graphhistory.NodeLive}, test.match}}, nil
		}
		request := test.request
		request.Target, request.Type = historyConnection(), "pods"

		result, err := fixture.service.Find(context.Background(), request)

		if test.refused {
			assert.Equal(t, "INTERNAL", codeOfOrEmpty(err), name+": the history is not trusted to have kept to what it was asked")
			assert.Empty(t, result.Matches, name+": no part of the answer is shown")
			continue
		}
		require.NoError(t, err, name)
		assert.Len(t, result.Matches, 2, name)
	}
}

// removedResource is a resource of a history that has removed some of its resources: it began at from and ended at to, or has
// not ended while to is zero. Both are microseconds after removedBase.
type removedResource struct {
	ref      graphhistory.Ref
	from, to int64
}

// historyOfRemoved answers a find as the seam says it of a history that holds removed resources: the resources of the type
// whose names begin with the prefix, in ascending order of scope key and name, that exist at the instant, and with
// IncludeRemoved those that had existed and did not, each as its last state. It examines at most examine resources of the
// scope in a page, whether they match or not, so that a page the bound ends may hold no match and has a Next that names the
// last resource it examined. The size of a page never binds in what the tests ask.
func historyOfRemoved(examine int, resources []removedResource) func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
	return func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		at, err := query.At.Micros()
		if err != nil {
			return graphhistory.FindResult{}, err
		}
		var result graphhistory.FindResult
		scanned := scanOrderOf(resources, &query)
		for i, resource := range scanned {
			if i == examine {
				last := scanned[i-1].ref
				result.Next, result.Truncation = last.Scope+"\x00"+last.Name, graphhistory.Cut(graphhistory.CauseScan)
				break
			}
			if match, found := resource.seenAt(at, query.IncludeRemoved); found && strings.HasPrefix(resource.ref.Name, query.Prefix) {
				result.Matches = append(result.Matches, match)
			}
		}
		return result, nil
	}
}

// scanOrderOf lists the resources a find reads, after its cursor, in the order it examines them: those of its type and
// scope, in ascending order of scope key and name.
func scanOrderOf(resources []removedResource, query *graphhistory.FindQuery) []removedResource {
	var scanned []removedResource
	for _, resource := range resources {
		if resource.ref.Environment == query.Environment && resource.ref.Type == query.Type && (query.Scope == "" || resource.ref.Scope == query.Scope) {
			scanned = append(scanned, resource)
		}
	}
	slices.SortFunc(scanned, func(a, b removedResource) int {
		return cmp.Or(cmp.Compare(a.ref.Scope, b.ref.Scope), cmp.Compare(a.ref.Name, b.ref.Name))
	})
	if query.Cursor != "" {
		scope, name, _ := strings.Cut(query.Cursor, "\x00")
		scanned = slices.DeleteFunc(scanned, func(resource removedResource) bool {
			return cmp.Or(cmp.Compare(resource.ref.Scope, scope), cmp.Compare(resource.ref.Name, name)) <= 0
		})
	}
	return scanned
}

// seenAt says how a find as of the instant at, in microseconds, or now when it is zero, sees the resource: as it was when it
// existed then, as its last state when it did not and the find asks for the removed, or not at all.
func (r removedResource) seenAt(at int64, includeRemoved bool) (graphhistory.Match, bool) {
	state := graphhistory.NodeLive
	if r.to != 0 {
		state = graphhistory.NodeRemoved
	}
	from, to := removedBase+r.from, removedBase+r.to
	switch {
	case at != 0 && from > at:
		return graphhistory.Match{}, false // It began after the instant: it was not there.
	case r.to == 0, at != 0 && to > at: // It has not ended, or the instant lies in its life.
		return graphhistory.Match{Ref: r.ref, State: state}, true
	case includeRemoved:
		return graphhistory.Match{Ref: r.ref, State: state, Removed: true, RemovedAt: graphhistory.InstantFromMicros(to)}, true
	}
	return graphhistory.Match{}, false
}

func TestGraphHistoryFindFollowsTheCursorThroughPagesTheBoundOnItsWorkEndedUntilItIsEmpty(t *testing.T) {
	ref := func(namespace, name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: historyEnvironment, Type: "pods", Scope: "namespace=" + namespace, Name: name}
	}
	resources := []removedResource{
		{ref("a", "api-0"), 1, 0}, {ref("a", "api-1"), 1, 0}, {ref("a", "api-2"), 1, 0},
		{ref("a", "web-0"), 1, 0},    // exists at the instant, and now
		{ref("a", "web-1"), 1, 40},   // removed before the instant
		{ref("a", "web-2"), 200, 0},  // began after the instant
		{ref("a", "web-3"), 10, 150}, // existed at the instant, and was removed after it
		{ref("b", "web-0"), 1, 60},   // removed before the instant
		{ref("b", "web-9"), 1, 0},
	}
	fixture := newHistoryFixture(t, fixtureOptions{})
	fixture.service.reach = reachOfAnyPod("authority:c1")
	var asked []graphhistory.FindQuery
	history := historyOfRemoved(2, resources)
	fixture.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		asked = append(asked, query)
		return history(query)
	}
	type found struct {
		name    string
		state   graphhistory.NodeState
		removed bool
		at      graphhistory.Instant
	}
	readAll := func(request GraphHistoryFindRequest) ([]found, []GraphHistoryMatches) {
		var list []found
		var pages []GraphHistoryMatches
		request.Target, request.Type, request.Prefix = historyConnection(), "pods", "web-"
		for {
			require.Less(t, len(pages), 10, "a find that never ends returns its cursor again")
			page, err := fixture.service.Find(context.Background(), request)
			require.NoError(t, err)
			pages = append(pages, page)
			for _, match := range page.Matches {
				address := match.Resource.Reference.Address
				list = append(list, found{graphhistory.ScopeKey(scopeEntries(address.Scope)) + "/" + address.ID, match.State, match.Removed, match.RemovedAt})
			}
			if page.Next == "" {
				return list, pages
			}
			request.Cursor = page.Next
		}
	}

	asking, pages := readAll(GraphHistoryFindRequest{At: removedAt(100), IncludeRemoved: true})

	assert.Equal(t, []found{
		{"namespace=a/web-0", graphhistory.NodeLive, false, ""},
		{"namespace=a/web-1", graphhistory.NodeRemoved, true, removedAt(40)},
		{"namespace=a/web-3", graphhistory.NodeRemoved, false, ""},
		{"namespace=b/web-0", graphhistory.NodeRemoved, true, removedAt(60)},
		{"namespace=b/web-9", graphhistory.NodeLive, false, ""},
	}, asking, "following the cursor returns every match once, in order, the removed among the others")
	require.Len(t, pages, 5)
	assert.Empty(t, pages[0].Matches, "the bound on the work of the read ended the first page before it found a match")
	assert.NotNil(t, pages[0].Matches, "and its list is an array on the wire, never null")
	assert.NotEmpty(t, pages[0].Next, "an empty page is not the end of the list")
	assert.Equal(t, graphhistory.Cut(graphhistory.CauseScan), pages[0].Truncation)
	assert.Empty(t, pages[4].Next, "the last page has no cursor")
	assert.False(t, pages[4].Truncation.Truncated)
	for i, query := range asked {
		assert.True(t, query.IncludeRemoved, "every page is asked for the removed resources")
		assert.Equal(t, removedAt(100), query.At, "and as of the same instant")
		if i > 0 {
			assert.Equal(t, pages[i-1].Next, query.Cursor, "and continues where the page before it was ended")
		}
	}

	nameOf := func(list []found) []string {
		listed := make([]string, 0, len(list))
		for _, item := range list {
			listed = append(listed, item.name)
		}
		return listed
	}

	asked = nil
	withoutRemoved, _ := readAll(GraphHistoryFindRequest{At: removedAt(100)})
	assert.Equal(t, []string{"namespace=a/web-0", "namespace=a/web-3", "namespace=b/web-9"}, nameOf(withoutRemoved),
		"a find that does not ask for the removed resources finds what existed at the instant, and only that")
	for _, query := range asked {
		assert.False(t, query.IncludeRemoved)
	}

	now, _ := readAll(GraphHistoryFindRequest{IncludeRemoved: true})
	for _, match := range now {
		assert.Equal(t, match.removed, match.state == graphhistory.NodeRemoved, "a find of the state now finds a resource that is live, or one that is removed: "+match.name)
	}
	assert.Equal(t, []string{"namespace=a/web-0", "namespace=a/web-1", "namespace=a/web-2", "namespace=a/web-3", "namespace=b/web-0", "namespace=b/web-9"}, nameOf(now))
}

func TestGraphHistoryFindOfRemovedResourcesReadsNoMoreThanTheCallerMayRead(t *testing.T) {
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
		"another type":                         {Type: "secrets"},
		"another scope of a type that is read": {Type: "pods", Scope: findScope("kube-system")},
	} {
		request.Target, request.IncludeRemoved = historyConnection(), true
		_, err := fixture.service.Find(ctx, request)
		assert.Equal(t, "NOT_FOUND", codeOf(t, err), name+": a removed resource is no more readable than one that exists")
	}
	assert.Zero(t, fixture.backend.readCount(), "and the history is not asked")

	_, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", IncludeRemoved: true})
	require.NoError(t, err)
	assert.True(t, asked.IncludeRemoved)
	assert.Equal(t, allow, asked.Allow, "the history is told what the caller may read, whether or not it is asked for the removed resources")

	denied := newHistoryFixture(t, fixtureOptions{
		located: []string{"web-0", "web-1"},
		deny:    func(target invocation.Target) bool { return target.Object == "web-1" },
	})
	denied.backend.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		return graphhistory.FindResult{Matches: []graphhistory.Match{
			{Ref: historyRef("web-0"), State: graphhistory.NodeLive},
			{Ref: historyRef("web-1"), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: removedAt(40)},
		}}, nil
	}
	result, err := denied.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", IncludeRemoved: true})
	assert.Equal(t, "FORBIDDEN", codeOf(t, err), "a removed resource is admitted again like any other, and one that is refused fails the whole call")
	assert.Empty(t, result.Matches)

	gone := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}})
	gone.backend.find = denied.backend.find
	_, err = gone.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", IncludeRemoved: true})
	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err), "and one the caller has no route to any more is no better off for having been removed")
}

func TestGraphHistoryFindSaysWhatTheRetentionLeftOutAsEveryReadDoes(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}})
	trimmed := graphhistory.Coverage{HistoryStart: removedAt(20), BeforeHistoryStart: true}
	fixture.backend.find = func(query graphhistory.FindQuery) (graphhistory.FindResult, error) {
		if query.At != "" && query.At < removedAt(20) {
			return graphhistory.FindResult{Coverage: trimmed}, nil
		}
		return graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: historyRef("web-0"), State: graphhistory.NodeRemoved, Removed: true, RemovedAt: removedAt(40)}}, Coverage: trimmed}, nil
	}
	ctx := context.Background()

	found, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", At: removedAt(100), IncludeRemoved: true})
	require.NoError(t, err)
	before, err := fixture.service.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods", At: removedAt(10), IncludeRemoved: true})
	require.NoError(t, err)

	assert.Len(t, found.Matches, 1, "what was removed after the history start is found")
	assert.Equal(t, trimmed, found.Coverage, "and the answer says that what was removed before the history start is not, whether or not there was any")
	assert.Equal(t, trimmed, before.Coverage, "an instant before the history start is not an error either")
	assert.Empty(t, before.Matches)
	wire, err := json.Marshal(found.Coverage)
	require.NoError(t, err)
	assert.Contains(t, string(wire), `"beforeHistoryStart":true`)
}
