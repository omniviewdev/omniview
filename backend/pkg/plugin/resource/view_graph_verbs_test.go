package resource

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func graphBindingOf(t *testing.T, read, request string) viewdata.GraphBinding {
	t.Helper()
	decoded, err := viewdata.Decode([]byte(`{"binding":"omniview.binding/v1","source":"graph","read":"` + read + `","request":` + request + `}`))
	require.NoError(t, err)
	binding, ok := decoded.(viewdata.GraphBinding)
	require.True(t, ok)
	return binding
}

// readOf is the read that a verb makes of a request, decoded as the arm decodes it.
func readOf(t *testing.T, read, request string) graphRead {
	t.Helper()
	verb, ok := graphVerbOf(read)
	require.True(t, ok, read)
	decoded, err := verb.decode(graphBindingOf(t, read, request))
	require.NoError(t, err, read)
	return decoded
}

const (
	hubConnection = `{"pluginID":"acme","route":{"connection":"c1"}}`
	hubWidget     = `{"pluginID":"acme","route":{"connection":"c1"},"reference":{"address":{"provider":"acme","authority":"a","type":"widgets","scope":[],"id":"w1"}}}`
)

// Each verb of the table reads the hub's request as the hub defines it, names what it is about, and follows what its answer depends on: a root for a read about one resource, a connection
// narrowed to its types for a read about a connection, and the state of the history for an info; and the record of the connection for every read of one that an answer of the history or of
// the live connection depends on.
func TestTheVerbsOfTheGraphArmNameWhatTheyAreAboutAndWhatTheyFollow(t *testing.T) {
	connection := graphquery.WatchConnection{PluginID: "acme", Connection: "c1", Types: nil}
	typed := graphquery.WatchConnection{PluginID: "acme", Connection: "c1", Types: []string{"widgets"}}
	cases := []struct {
		name, read, request string
		feed                bool
		targets             int
		root                bool
		links               bool
		connections         []graphquery.WatchConnection
		state               bool
	}{
		{name: "neighbourhood", read: "neighbourhood", request: `{"target":` + hubWidget + `,"up":1,"down":1}`, targets: 1, root: true, links: true, state: true},
		{name: "neighbourhood without links", read: "neighbourhood", request: `{"target":` + hubWidget + `,"links":"off"}`, targets: 1, root: true, state: true},
		{name: "neighbourhood with the weak links", read: "neighbourhood", request: `{"target":` + hubWidget + `,"links":"all"}`, targets: 1, connections: []graphquery.WatchConnection{connection}, state: true},
		{name: "find", read: "find", request: `{"target":` + hubConnection + `,"type":"widgets"}`, targets: 1, connections: []graphquery.WatchConnection{typed}, state: true},
		{name: "find by labels", read: "find", request: `{"target":` + hubConnection + `,"labels":{"app":"x"}}`, targets: 1, connections: []graphquery.WatchConnection{connection}, state: true},
		{name: "coverage", read: "coverage", request: `{"target":` + hubConnection + `,"type":"widgets"}`, targets: 1, connections: []graphquery.WatchConnection{typed}, state: true},
		{name: "coverage of units", read: "coverage", request: `{"target":` + hubConnection + `,"units":[{"type":"widgets"},{"type":"widgets"}]}`, targets: 1, connections: []graphquery.WatchConnection{typed}, state: true},
		{name: "info", read: "info", request: `{"pluginID":"acme","route":{"connection":"c1"}}`, targets: 1, state: true},
		{name: "info of every connection", read: "info", request: `{}`, targets: 1, state: true},
		{name: "path", read: "path", request: `{"from":` + hubWidget + `,"to":` + hubWidget + `,"direction":"any"}`, targets: 2, connections: []graphquery.WatchConnection{connection}, state: true},
		{name: "explain", read: "explain", request: `{"from":` + hubWidget + `,"to":` + hubWidget + `}`, targets: 2, connections: []graphquery.WatchConnection{connection}, state: true},
		{name: "diff", read: "diff", request: `{"target":` + hubWidget + `,"from":"1"}`, targets: 1, connections: []graphquery.WatchConnection{connection}, state: true},
		{name: "changes", read: "changes", request: `{"target":` + hubWidget + `,"up":1}`, feed: true, targets: 1, root: true, links: true},
		{name: "changes without links", read: "changes", request: `{"target":` + hubWidget + `,"links":"off"}`, feed: true, targets: 1, root: true},
		{name: "changes with the weak links", read: "changes", request: `{"target":` + hubWidget + `,"links":"all"}`, targets: 1, connections: []graphquery.WatchConnection{connection}, state: true},
		{name: "history", read: "history", request: `{"target":` + hubWidget + `}`, feed: true, targets: 1, root: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			read := readOf(t, c.read, c.request)
			assert.Equal(t, c.feed, read.feed(), "a feed is told as the first page and the deltas that follow it")
			assert.Len(t, read.targets(), c.targets)
			watch := read.follow(nil)
			assert.True(t, watch.Notify, "the hub tells the arm by a nudge")
			assert.Equal(t, c.state, watch.State != nil)
			switch {
			case c.root:
				require.NotNil(t, watch.Changes)
				require.NotNil(t, watch.Changes.Root)
				assert.Equal(t, c.links, watch.Changes.Root.Links)
				assert.Empty(t, watch.Changes.Connections)
			case len(c.connections) == 0:
				assert.Nil(t, watch.Changes, "the state of the history is the one part an info follows")
			default:
				require.NotNil(t, watch.Changes)
				assert.Nil(t, watch.Changes.Root)
				assert.Equal(t, c.connections, watch.Changes.Connections)
			}
		})
	}
}

// A read that crosses the weak links is watched through the whole of the connections that make them, and the connections that its answer's links reach are named after the root's own,
// whatever kind of watch the read has: a link opens or closes when a key changes at either end, and the hub's watch of a root follows the strong ones alone.
func TestTheLinksOfAnAnswerAreWatchedWhereTheyReachAndTheWeakOnesThroughTheWholeConnection(t *testing.T) {
	far := []graphquery.WatchConnection{{PluginID: "b", Connection: "far", Types: nil}}
	strong := readOf(t, "neighbourhood", `{"target":`+hubWidget+`}`).follow(far)
	require.NotNil(t, strong.Changes.Root)
	assert.True(t, strong.Changes.Root.Links)
	assert.Equal(t, far, strong.Changes.Connections, "the connections the links reach are named beside the root, which has its own")

	weak := readOf(t, "neighbourhood", `{"target":`+hubWidget+`,"links":"all"}`).follow(far)
	assert.Nil(t, weak.Changes.Root, "no watch of a root follows a weak link: the connections are watched whole")
	assert.Equal(t, []graphquery.WatchConnection{{PluginID: "acme", Connection: "c1", Types: nil}, far[0]}, weak.Changes.Connections)
	assert.Equal(t, &graphquery.WatchState{PluginID: "acme", Connection: "c1"}, weak.State)

	off := readOf(t, "neighbourhood", `{"target":`+hubWidget+`,"links":"off"}`).follow(far)
	assert.Empty(t, off.Changes.Connections, "a read that crosses no link names no connection but the root's")

	// The watch of a read that crosses the weak links says so, and no other does: the hub matches a change of the live index against the weak rules for it alone.
	for _, read := range []string{"neighbourhood", "changes"} {
		assert.Equal(t, graphquery.LinksAll, readOf(t, read, `{"target":`+hubWidget+`,"links":"all"}`).follow(nil).Changes.Links, read)
		assert.NotEqual(t, graphquery.LinksAll, readOf(t, read, `{"target":`+hubWidget+`,"links":"strong"}`).follow(nil).Changes.Links, read)
	}

	feed := readOf(t, "changes", `{"target":`+hubWidget+`}`).follow(far)
	require.NotNil(t, feed.Changes.Root)
	assert.Equal(t, far, feed.Changes.Connections, "the changes around a root follow the connections its links reach, as a neighbourhood does")
}

// Keys can join every resource of one side to every resource of the other. What a walk is compared by encodes each of them once, and holds no copy of them for each link.
func TestAWalkIsDigestedByEncodingEachResourceOnce(t *testing.T) {
	const side = 120
	var walk graphquery.Neighbourhood
	walk.Nodes = make([]graphquery.Node, 2*side)
	for i := range walk.Nodes {
		walk.Nodes[i].Resource = graphquery.Resource{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "c1"}, AddressKey: strconv.Itoa(i)}
	}
	for source := range side {
		for target := range side {
			walk.Edges = append(walk.Edges, graphquery.Edge{Source: source, Target: side + target, Type: "uses", Origin: graphquery.OriginKeys})
		}
	}
	signal, err := signalOf(graphquery.Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "c1"}}, &walk)
	require.NoError(t, err)
	assert.Equal(t, 2*side, signal.resources)
}

// A list that says what the last said moves when its type was last listed and nothing else: that is no other walk.
func TestWhenATypeWasLastListedIsNoPartOfWhatAWalkSays(t *testing.T) {
	said := func(state graphquery.IndexState, listed graphquery.Instant) walkSignal {
		var walk graphquery.Neighbourhood
		walk.Coverage.Indexing = []graphquery.Indexing{{Plugin: "acme", Connection: "far", Type: "widgets", State: state, Polled: true, ListedAt: listed}}
		signal, err := signalOf(graphquery.Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "c1"}}, &walk)
		require.NoError(t, err)
		assert.Equal(t, listed, walk.Coverage.Indexing[0].ListedAt, "the walk itself is left as it was read")
		return signal
	}
	first := said(graphquery.IndexIndexed, "1")
	assert.Equal(t, first.links, said(graphquery.IndexIndexed, "2").links)
	assert.NotEqual(t, first.links, said(graphquery.IndexFailed, "1").links)
}

// A watch names at most as many connections, and types of a connection, as the hub holds one to: types over that are followed as the whole connection, and the links that reach more
// connections than there is room for are the nearest.
func TestAWatchNamesNoMoreThanTheHubHoldsItTo(t *testing.T) {
	var types []string
	for i := range graphquery.MaxWatchTargets {
		types = append(types, "type"+strconv.Itoa(i))
	}
	whole := watchConnections("acme", "c1", types, nil, false)
	assert.Empty(t, whole.Changes.Connections[0].Types, "more types than a watch names are followed as the whole connection")

	var far []graphquery.WatchConnection
	for i := range graphquery.MaxWatchTargets * 2 {
		far = append(far, graphquery.WatchConnection{PluginID: "b", Connection: "far" + strconv.Itoa(i), Types: nil})
	}
	typed := watchConnections("acme", "c1", []string{"widgets", "gadgets"}, far, false)
	assert.Len(t, typed.Changes.Connections, graphquery.MaxWatchTargets-1, "two types take two of the places, and the root's connection is one of them")
	require.NoError(t, typed.Changes.CheckTargetLimit())
}

// A read that names the instant it reads as of is fixed: nothing recorded later can change it. A read of the present is not.
func TestAReadThatNamesTheInstantItReadsAsOfIsFixed(t *testing.T) {
	for _, c := range []struct {
		read, request string
		fixed         bool
	}{
		{"neighbourhood", `{"target":` + hubWidget + `}`, false},
		{"neighbourhood", `{"target":` + hubWidget + `,"at":"1700000000000000"}`, true},
		{"find", `{"target":` + hubConnection + `,"type":"widgets"}`, false},
		{"find", `{"target":` + hubConnection + `,"type":"widgets","at":"1700000000000000"}`, true},
		{"coverage", `{"target":` + hubConnection + `,"type":"widgets"}`, false},
		{"coverage", `{"target":` + hubConnection + `,"type":"widgets","to":"1700000000000000"}`, true},
		{"info", `{}`, false},
		{"path", `{"from":` + hubWidget + `,"to":` + hubWidget + `,"direction":"any"}`, false},
		{"path", `{"from":` + hubWidget + `,"to":` + hubWidget + `,"direction":"any","at":"1700000000000000"}`, true},
		{"explain", `{"from":` + hubWidget + `,"to":` + hubWidget + `,"at":"1700000000000000"}`, true},
		{"diff", `{"target":` + hubWidget + `,"from":"1"}`, false},
		{"diff", `{"target":` + hubWidget + `,"from":"1","to":"2"}`, true},
		{"changes", `{"target":` + hubWidget + `}`, false},
		{"changes", `{"target":` + hubWidget + `,"to":"1700000000000000"}`, true},
		{"history", `{"target":` + hubWidget + `}`, false},
		{"history", `{"target":` + hubWidget + `,"to":"1700000000000000"}`, true},
	} {
		assert.Equal(t, c.fixed, readOf(t, c.read, c.request).fixed(), "%s %s", c.read, c.request)
	}
}

// An answer that is too large for a window is read again with half the page, where the read has a page to halve; the others have none, and are no answer.
func TestTheReadsThatHaveAPageGiveASmallerOne(t *testing.T) {
	smaller, ok := readOf(t, "neighbourhood", `{"target":`+hubWidget+`}`).smaller()
	require.True(t, ok)
	half, ok := smaller.(neighbourhoodRead)
	require.True(t, ok)
	assert.Equal(t, graphquery.MaxNeighbourhoodNodes/2, half.request.MaxNodes, "half of the default page")
	smaller, ok = smaller.smaller()
	require.True(t, ok)
	quarter, ok := smaller.(neighbourhoodRead)
	require.True(t, ok)
	assert.Equal(t, graphquery.MaxNeighbourhoodNodes/4, quarter.request.MaxNodes, "and of that, again")

	limitOf := func(read graphRead) int {
		switch r := read.(type) {
		case findRead:
			return r.request.Limit
		case changesRead:
			return r.request.Limit
		case historyRead:
			return r.request.Limit
		}
		return -1
	}
	for _, c := range []struct{ read, target string }{{"find", hubConnection}, {"changes", hubWidget}, {"history", hubWidget}} {
		request := func(limit string) string {
			if c.read == "find" {
				return `{"target":` + c.target + `,"type":"widgets","limit":` + limit + `}`
			}
			return `{"target":` + c.target + `,"limit":` + limit + `}`
		}
		halved, found := readOf(t, c.read, request("10")).smaller()
		require.True(t, found, c.read)
		assert.Equal(t, 5, limitOf(halved), c.read)
		_, found = readOf(t, c.read, request("1")).smaller()
		assert.False(t, found, "%s: a page of one has no smaller", c.read)
	}
	for _, c := range []struct{ read, request string }{
		{"coverage", `{"target":` + hubConnection + `,"type":"widgets"}`}, {"info", `{}`},
		{"path", `{"from":` + hubWidget + `,"to":` + hubWidget + `,"direction":"any"}`},
		{"explain", `{"from":` + hubWidget + `,"to":` + hubWidget + `}`}, {"diff", `{"target":` + hubWidget + `,"from":"1"}`},
	} {
		_, found := readOf(t, c.read, c.request).smaller()
		assert.False(t, found, "%s has no page to halve", c.read)
	}
}

// What a window is told of an answer holds no cursor of the hub's, and what the arm compares it by holds neither that nor the instant it settled at: two reads that say the same are the same,
// whatever cursor the hub sealed for the next page of each and whenever it settled them.
func TestAnAnswerIsToldWithoutTheCursorOfItsNextPageAndComparedWithoutItOrItsInstant(t *testing.T) {
	first := graphquery.Matches{Page: graphquery.Page{Next: "sealed-for-the-holder-1", Settled: "100"}, Matches: []graphquery.Match{}}
	second := graphquery.Matches{Page: graphquery.Page{Next: "sealed-for-the-holder-2", Settled: "200"}, Matches: []graphquery.Match{}}
	page := func(m *graphquery.Matches) *graphquery.Page { return &m.Page }
	a, b := pagedAnswer(first, page), pagedAnswer(second, page)

	told, err := json.Marshal(a.value)
	require.NoError(t, err)
	assert.Contains(t, string(told), `"next":""`, "the cursor stays with the upstream")
	assert.NotContains(t, string(told), "sealed-for-the-holder")
	assert.Contains(t, string(told), `"settled":"100"`, "the instant is told")
	identityA, err := encodeGraphAnswer(a)
	require.NoError(t, err)
	identityB, err := encodeGraphAnswer(b)
	require.NoError(t, err)
	assert.Equal(t, identityA.identity, identityB.identity, "the same answer, whatever cursor it was sealed with and whenever it settled")
	assert.Equal(t, graphquery.Instant("100"), a.observed.Settled)
	assert.Equal(t, "sealed-for-the-holder-1", first.Next, "what the hub gave is not changed")
}

// A read the arm does not serve has no row. The runs of an action, a statement and the catalog are not served: a view carries no detail of an action run, and the others have no consumer
// of a view yet. `linked` is served to the window for the columns of a list, and to no page of a plugin.
func TestTheGraphArmServesNoReadThatHasNoRow(t *testing.T) {
	for _, read := range []string{"actionRuns", "statement", "catalog", "nonsense"} {
		_, ok := graphVerbOf(read)
		assert.False(t, ok, read)
	}
	assert.False(t, graphPageVerb("linked"), "a page reads what is linked through `ctx.graph`, narrowed to its plugin")
}

// A target of the wrong kind for the read is refused before the host is asked anything of it, as the service that reads the graph refuses it.
func TestTheGraphArmRefusesATargetOfTheWrongKindBeforeAskingTheHost(t *testing.T) {
	verb, _ := graphVerbOf("find")
	_, err := verb.decode(graphBindingOf(t, "find", `{"target":`+hubWidget+`,"type":"widgets"}`))
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	verb, _ = graphVerbOf("neighbourhood")
	_, err = verb.decode(graphBindingOf(t, "neighbourhood", `{"target":`+hubConnection+`}`))
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

// The hub holds a history, a neighbourhood, the changes around a resource and the root of a watch to the incarnation a reference names. It does not hold a path, an explain or a diff
// to it, so the arm refuses to answer them about an object that another one may have replaced, and names the field.
func TestTheGraphArmRefusesAnIncarnationWhereTheHubDoesNotHoldTheReadToIt(t *testing.T) {
	named := `{"pluginID":"acme","route":{"connection":"c1"},"reference":{"address":{"provider":"acme","authority":"a","type":"widgets","scope":[],"id":"w1"},"incarnation":"uid-1"}}`
	refused := map[string]string{
		"path":    `{"from":` + named + `,"to":` + hubWidget + `,"direction":"any"}`,
		"explain": `{"from":` + hubWidget + `,"to":` + named + `}`,
		"diff":    `{"target":` + named + `,"from":"1"}`,
	}
	for read, request := range refused {
		verb, _ := graphVerbOf(read)
		_, err := verb.decode(graphBindingOf(t, read, request))
		require.Error(t, err, read)
		assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), read)
		assert.Contains(t, err.Error(), "incarnation", read)
	}
	for _, read := range []string{"neighbourhood", "history", "changes"} {
		verb, _ := graphVerbOf(read)
		_, err := verb.decode(graphBindingOf(t, read, `{"target":`+named+`}`))
		assert.NoError(t, err, "the hub itself holds %s to the incarnation", read)
	}
}

func graphTestNode(plugin, connection string, depth int) graphquery.Node {
	var n graphquery.Node
	n.Resource.PluginID, n.Resource.Route.Connection, n.Depth = plugin, connection, depth
	return n
}

// The connections that the links of a neighbourhood reach are the ends of its edges that keys made, each once, never the root's own and never a stub, the nearest first.
func TestLinkedConnectionsAreTheOnesTheLinksOfAnAnswerReach(t *testing.T) {
	stub := graphTestNode("secret", "s1", 1)
	stub.Stub = &graphquery.Stub{}
	answer := graphquery.Neighbourhood{
		Nodes: []graphquery.Node{
			graphTestNode("acme", "c1", 0), graphTestNode("b", "far", 2), graphTestNode("b", "near", -1), stub, graphTestNode("a", "near", 1), graphTestNode("acme", "c1", 1),
		},
		Edges: []graphquery.Edge{
			{Source: 0, Target: 1, Origin: graphquery.OriginKeys},
			{Source: 0, Target: 2, Origin: graphquery.OriginKeys},
			{Source: 0, Target: 3, Origin: graphquery.OriginKeys},
			{Source: 0, Target: 4, Origin: graphquery.OriginKeys},
			{Source: 0, Target: 5, Origin: graphquery.OriginKeys},
			{Source: 0, Target: 99, Origin: graphquery.OriginKeys},
			{Source: 0, Target: 1, Origin: graphquery.OriginStored},
		},
	}
	root := graphquery.Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "c1"}}
	linked := linkedConnections(answer, root)
	assert.Equal(t, []graphquery.WatchConnection{
		{PluginID: "a", Connection: "near"}, {PluginID: "b", Connection: "near"}, {PluginID: "b", Connection: "far"},
	}, linked, "the nearest first, then by name; the root's own connection, a stub and an edge that no key made reach none")
	assert.Empty(t, linkedConnections(graphquery.Neighbourhood{Nodes: answer.Nodes, Edges: answer.Edges[6:]}, root), "an edge that a resource declared joins nothing across connections")
}
