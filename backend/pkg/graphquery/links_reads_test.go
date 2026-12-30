package graphquery

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The reads that follow the links that keys make besides a neighbourhood and the changes: a path, an explanation, a diff, a statement and a find by identifier. Each is read over the world of
// made-up plugins of links_test.go: a gadget of the plugin acme refers to a serial that widgets of the plugin globex hold.

const (
	serialKindIdentifier = sharedKey
	secondName           = "gadget-2"
	groupKind            = sdklink.KindAWSVPCID
	groupID              = "sg-0aaa1111bbbb2222c"
)

func usesGroupIDRule() linktest.Rule {
	return linktest.Rule{Name: "uses a group", Join: linktest.RuleReference, Kind: groupKind, Relationship: "uses", Sense: linktest.SenseForward, Strength: sdklink.Strong}
}

func secondGadget() linktest.Resource {
	second := gadget()
	second.ID, second.Name = "gadget-two", secondName
	return second
}

func bothAgents() access.Option {
	return access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}, access.Key{Plugin: "globex", Connection: "c-" + globexEnv}))
}

// wholly says that the host proves of every population that the caller may read every resource of it, as it does for a window that no object-level rule narrows.
func (w *hubWorld) wholly() {
	w.hub.wholePopulation = func(context.Context, string, access.Location) bool { return true }
}

func (w *hubWorld) connectionTarget(r *linktest.Resource) Target {
	return Target{PluginID: r.Plugin, Route: resourcev2.AccessRoute{Connection: w.connectionOf(r)}}
}

// deny makes the boundary refuse a connection to the caller, as the person's settings do: the connection is none that the caller may read.
func (w *hubWorld) callerWithout(operation string, scope *invocation.Scope, r *linktest.Resource, hidden string) (invocation.Principal, context.Context) {
	w.t.Helper()
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Connection == "c-"+hidden {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(linkContext(w.t.Context(), scope), operation, invocation.Target{Provider: r.Plugin, Connection: w.connectionOf(r)})
	require.NoError(w.t, err)
	return scope.Principal(), ctx
}

func (w *hubWorld) path(scope *invocation.Scope, from, to string, request PathRequest) (Path, error) {
	w.t.Helper()
	r := w.byID(from)
	principal, ctx := w.callerFor(OperationPath, scope, r)
	request.From, request.To = w.target(r), w.target(w.byID(to))
	return w.hub.Path(ctx, principal, request)
}

func (w *hubWorld) explain(scope *invocation.Scope, from, to string, request ExplainRequest) (Explanation, error) {
	w.t.Helper()
	r := w.byID(from)
	principal, ctx := w.callerFor(OperationExplain, scope, r)
	request.From, request.To = w.target(r), w.target(w.byID(to))
	return w.hub.Explain(ctx, principal, request)
}

func (w *hubWorld) diff(scope *invocation.Scope, id string, request DiffRequest) (Changes, error) {
	w.t.Helper()
	r := w.byID(id)
	principal, ctx := w.callerFor(OperationDiff, scope, r)
	request.Target, request.From = w.target(r), "1"
	return w.hub.Diff(ctx, principal, request)
}

func keyEdgesOf(edges []Edge) []Edge {
	var keyed []Edge
	for _, edge := range edges {
		if edge.Origin == OriginKeys {
			keyed = append(keyed, edge)
		}
	}
	return keyed
}

func answerText(t *testing.T, value any) string {
	t.Helper()
	return withoutHandles(t, jsonOf(t, value))
}

// A window follows the links that keys make in a path, and the second resource may be of another connection that it may read; an agent, which is told of no link, is answered the path that follows
// none, which is the path that a window that asks for none is answered, and it names its two resources in one connection.
func TestAPathCrossesLinksForAWindowAndForNoOtherCaller(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), secondGadget(), widget("far", farName, false, false)}, 1, bothAgents())
	w.wholly()
	window, agent := invocation.NewScope(invocation.KindWindow), invocation.ForAgent("session-1")

	chain, err := w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2})
	require.NoError(t, err)
	require.True(t, chain.Found, "the two gadgets are joined by the widget that holds the serial that both refer to")
	require.Len(t, chain.Nodes, 3)
	require.Len(t, chain.Edges, 2)
	for _, edge := range chain.Edges {
		assert.Equal(t, OriginKeys, edge.Origin)
		require.NotNil(t, edge.Via)
		assert.Equal(t, Via{Kind: serialKind, Value: sharedKey, Rule: usesSerialRule().Name, Strength: string(sdklink.Strong), With: nil}, *edge.Via)
	}

	across, err := w.path(window, "gadget", "far", PathRequest{Direction: PathAny})
	require.NoError(t, err, "the second resource of a window that follows links may be of another connection")
	assert.True(t, across.Found)
	assert.Len(t, keyEdgesOf(across.Edges), 1)

	off, err := w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2, Links: LinksOff})
	require.NoError(t, err)
	assert.False(t, off.Found, "a path that follows no link crosses the relationships that resources declare, and the gadgets declare none")
	_, err = w.path(window, "gadget", "far", PathRequest{Direction: PathAny, Links: LinksOff})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "and it names its two resources in one connection")

	for _, mode := range []LinkMode{"", LinksStrong, LinksAll} {
		plain, plainErr := w.path(agent, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2, Links: mode})
		require.NoError(t, plainErr)
		assert.Equal(t, answerText(t, off), answerText(t, plain), "an agent is answered the plain path whatever mode it names: %q", mode)
		_, plainErr = w.path(agent, "gadget", "far", PathRequest{Direction: PathAny, Links: mode})
		assert.Equal(t, "INVALID_REQUEST", codeOf(plainErr), "an agent names its two resources in one connection")
	}
	_, err = w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Links: "sometimes"})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))
}

// What a window may not read is no part of a path, and changes nothing in it: a connection that the boundary refuses, and a population that the host does not prove whole, are not crossed.
func TestAPathAnswersTheSameWhetherOrNotAResourceItMayNotReadExists(t *testing.T) {
	hidden := widget("hidden", "000-"+hiddenName, false, false)
	hidden.Environment = "separate"
	read := func(resources ...linktest.Resource) Path {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		w.wholly()
		first := w.byID("gadget")
		principal, ctx := w.callerWithout(OperationPath, invocation.NewScope(invocation.KindWindow), first, hidden.Environment)
		path, err := w.hub.Path(ctx, principal, PathRequest{From: w.target(first), To: w.target(w.byID("gadget-two")), Direction: PathAny, Hops: 2})
		require.NoError(t, err)
		return path
	}
	want := read(gadget(), secondGadget(), widget("far", farName, false, false))
	require.True(t, want.Found)
	assert.Equal(t, answerText(t, want), answerText(t, read(gadget(), secondGadget(), widget("far", farName, false, false), hidden)),
		"a holder in a connection that the caller may not read is no bridge and no cut: the answers are the same")

	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), secondGadget(), widget("far", farName, false, false)}, 1)
	w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
		return location.Route.Connection != "c-"+globexEnv
	}
	window := invocation.NewScope(invocation.KindWindow)
	chain, err := w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2})
	require.NoError(t, err)
	assert.False(t, chain.Found, "a population of another connection that the host does not prove whole is not read by a path, which cannot leave a resource of it out")
}

func TestAPathNamesTheLiveTypesItLeftOutAndRefusesALinkNoRuleMakes(t *testing.T) {
	live := widget("live", "live-widget", true, false)
	live.Type = "live-widgets"
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), secondGadget(), widget("far", farName, false, false), live}, 1)
	w.wholly()
	window := invocation.NewScope(invocation.KindWindow)

	chain, err := w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2})
	require.NoError(t, err)
	assert.Equal(t, []LeftOut{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "live-widgets"}}, chain.Coverage.Left, "a resource that is live only has no history: the type that was left out is named")
	assert.Empty(t, chain.Coverage.Indexing)

	off, err := w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2, Links: LinksOff})
	require.NoError(t, err)
	assert.Empty(t, off.Coverage.Left, "a read that follows no link left none out")

	w.src.rules = []graphhistory.KeyLinkRule{{
		Name: "uses a hostname", Join: graphhistory.JoinReference, Kind: hostKind, With: "", Agree: nil, Relationship: "uses", Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong,
	}}
	_, err = w.path(window, "gadget", "gadget-two", PathRequest{Direction: PathAny, Hops: 2})
	assert.Equal(t, "INTERNAL", codeOf(err), "the history returned a link of a rule that the host does not have in force: its fault, and nothing of the answer is shown")
}

// An explanation says what the keys of two resources say: matched, with the kind, the rule and its strength; or why no key links them.
func TestAnExplanationSaysWhatTheKeysOfTwoResourcesSay(t *testing.T) {
	holdsOther := func(id, name string) linktest.Resource {
		return linktest.Resource{ID: id, Plugin: "globex", Environment: globexEnv, Type: "widgets", Name: name, Keys: []linktest.Key{keyOf("acme.other", "v-1", "")}}
	}
	withOther := gadget()
	withOther.Keys = append(withOther.Keys, keyOf("acme.other", "v-1", ""))
	differs := widget("differs", "other-widget", false, false)
	differs.Keys = []linktest.Key{keyOf(serialKind, "sn-9999", "")}
	bare := linktest.Resource{ID: "bare", Plugin: "globex", Environment: globexEnv, Type: "plains", Name: "bare-1"}
	cold := linktest.Resource{ID: "cold", Plugin: "globex", Environment: globexEnv, Type: "cold-widgets", Name: "cold-1"}
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{withOther, widget("far", farName, false, false), differs, bare, cold, holdsOther("holds-other", "other-holder")}, 1, bothAgents())
	w.wholly()
	w.src.Follow(graphextract.KeySource{Plugin: "globex", Connection: "c-" + globexEnv, Type: "cold-widgets", Session: 1, Polled: false}, nil)
	window := invocation.NewScope(invocation.KindWindow)

	explained, err := w.explain(window, "gadget", "far", ExplainRequest{})
	require.NoError(t, err)
	assert.True(t, explained.Related)
	assert.Equal(t, []KeyReason{{Reason: KeyReasonMatched, Kind: serialKind, Rule: usesSerialRule().Name, Strength: string(sdklink.Strong), Value: sharedKey}}, explained.Keys)
	require.Len(t, explained.Edges, 1)
	assert.Equal(t, OriginKeys, explained.Edges[0].Origin)

	for name, want := range map[string]struct {
		to      string
		reasons []KeyReason
	}{
		"no key on one end":            {"bare", []KeyReason{{Reason: KeyReasonNoKey, End: KeyEndTo}}},
		"a reference nothing holds":    {"differs", []KeyReason{{Reason: KeyReasonNoMatch, End: KeyEndFrom, Kind: serialKind}}},
		"a kind that no rule joins":    {"holds-other", []KeyReason{{Reason: KeyReasonNoRule, Kind: "acme.other"}}},
		"a type the index has not got": {"cold", []KeyReason{{Reason: KeyReasonCold, End: KeyEndTo}}},
	} {
		unlinked, readErr := w.explain(window, "gadget", want.to, ExplainRequest{})
		require.NoError(t, readErr, name)
		assert.False(t, unlinked.Related, name)
		assert.Equal(t, want.reasons, unlinked.Keys, name)
	}

	hiddenFar := widget("hidden", hiddenName, false, false)
	hiddenFar.Environment = "separate"
	hiding := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), hiddenFar}, 1)
	hiding.wholly()
	first := hiding.byID("gadget")
	principal, ctx := hiding.callerWithout(OperationExplain, window, first, hiddenFar.Environment)
	toHidden := hiding.target(hiding.byID("hidden"))
	toUnknown := toHidden
	toUnknown.Route.Connection = "c-nowhere"
	_, hiddenErr := hiding.hub.Explain(ctx, principal, ExplainRequest{From: hiding.target(first), To: toHidden})
	_, unknownErr := hiding.hub.Explain(ctx, principal, ExplainRequest{From: hiding.target(first), To: toUnknown})
	require.Error(t, hiddenErr)
	assert.Equal(t, unknownErr, hiddenErr, "a connection that the caller may not read is answered as one the host does not have")

	off, err := w.explain(window, "gadget", "differs", ExplainRequest{Links: LinksOff})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a read that follows no link names its two resources in one connection")
	assert.Empty(t, off.Keys)
	agent, err := w.explain(invocation.ForAgent("session-1"), "gadget", "differs", ExplainRequest{})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "and so does an agent, whatever mode it names")
	assert.Empty(t, agent.Keys)
	earlier, err := w.explain(window, "gadget", "differs", ExplainRequest{At: Instant(w.ref.Clock())})
	require.NoError(t, err)
	assert.Empty(t, earlier.Keys, "the index holds what is now: a read of another instant says what the chain says and no more")
}

// A diff follows links as the changes do: a link is added or removed by the same measure, says what made it and never the value, and the live types that were left out are named. An agent is told of no link.
func TestADiffFollowsLinksAsChangesDo(t *testing.T) {
	live := widget("live", "live-widget", true, false)
	live.Type = "live-widgets"
	hidden := widget("hidden", "000-"+hiddenName, false, false)
	hidden.Environment = "separate"
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false), live}, 1, bothAgents())
	window := invocation.NewScope(invocation.KindWindow)

	linked, err := w.diff(window, "gadget", DiffRequest{Up: 1, Down: 1})
	require.NoError(t, err)
	var keyed []EdgeChange
	for _, edge := range linked.Edges {
		if edge.Origin == OriginKeys {
			keyed = append(keyed, edge)
		}
	}
	require.Len(t, keyed, 1)
	assert.Equal(t, ChangeAdded, keyed[0].Kind)
	assert.Equal(t, &Via{Kind: serialKind, Value: "", Rule: usesSerialRule().Name, Strength: string(sdklink.Strong), With: nil}, keyed[0].Via, "a change says what made a link and never the value of the key")
	assert.Equal(t, []LeftOut{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "live-widgets"}}, linked.Coverage.Left)

	off, err := w.diff(window, "gadget", DiffRequest{Up: 1, Down: 1, Links: LinksOff})
	require.NoError(t, err)
	for _, edge := range off.Edges {
		assert.NotEqual(t, OriginKeys, edge.Origin)
	}
	assert.Empty(t, off.Coverage.Left)
	for _, mode := range []LinkMode{"", LinksAll} {
		plain, plainErr := w.diff(invocation.ForAgent("session-1"), "gadget", DiffRequest{Up: 1, Down: 1, Links: mode})
		require.NoError(t, plainErr)
		assert.Equal(t, answerText(t, off), answerText(t, plain), "an agent is answered the diff that follows no link, whatever mode it names: %q", mode)
	}
	_, err = w.diff(window, "gadget", DiffRequest{Up: 1, Down: 1, Links: "sometimes"})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))

	read := func(resources ...linktest.Resource) Changes {
		hiding := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
		first := hiding.byID("gadget")
		principal, ctx := hiding.callerWithout(OperationDiff, window, first, hidden.Environment)
		changes, readErr := hiding.hub.Diff(ctx, principal, DiffRequest{Target: hiding.target(first), Up: 1, Down: 1, From: "1"})
		require.NoError(t, readErr)
		return changes
	}
	assert.Equal(t, answerText(t, read(gadget(), widget("far", farName, false, false))), answerText(t, read(gadget(), widget("far", farName, false, false), hidden)),
		"a holder in a connection that the caller may not read is no link, no cut and no mark")
}

// A statement follows links over the populations that the caller may read whole, and its plan costs what its run does.
func TestAStatementFollowsLinksOverWholePopulations(t *testing.T) {
	const text = "MATCH (g:gadgets)-[x:uses]->(w:widgets) RETURN g.name, x, w.name"
	run := func(request StatementRequest, wholeOf func(connection string) bool) (StatementResult, error) {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false)}, 1)
		w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
			return wholeOf(location.Route.Connection)
		}
		first := w.byID("gadget")
		principal, ctx := w.callerFor(OperationStatement, invocation.NewScope(invocation.KindHost), first)
		request.Text = text
		return w.hub.Statement(ctx, principal, request)
	}
	read := func(request StatementRequest, wholeOf func(connection string) bool) StatementResult {
		result, err := run(request, wholeOf)
		require.NoError(t, err)
		return result
	}
	everything := func(string) bool { return true }

	linked := read(StatementRequest{Links: LinksStrong}, everything)
	require.Nil(t, linked.Diagnostic)
	envelope, err := ReadEnvelope(linked.Envelope)
	require.NoError(t, err)
	require.Len(t, envelope.Graph.Edges, 1)
	assert.Equal(t, OriginKeys, envelope.Graph.Edges[0].Origin)
	assert.Equal(t, &Via{Kind: serialKind, Value: sharedKey, Rule: usesSerialRule().Name, Strength: string(sdklink.Strong), With: nil}, envelope.Graph.Edges[0].Via)

	planned := read(StatementRequest{Explain: true, Links: LinksStrong}, everything)
	assert.Equal(t, linked.Cost, planned.Cost, "the plan of the mode costs what its run does")

	off, err := ReadEnvelope(read(StatementRequest{Links: LinksOff}, everything).Envelope)
	require.NoError(t, err)
	assert.Empty(t, off.Graph.Edges, "a statement that follows no link finds none")

	assert.Equal(t, read(StatementRequest{Links: LinksOff}, everything), read(StatementRequest{}, everything))
	named := Target{PluginID: "acme", Route: resourcev2.AccessRoute{Connection: "c-" + acmeEnv}}
	local, err := ReadEnvelope(read(StatementRequest{Target: named, Links: LinksStrong}, everything).Envelope)
	require.NoError(t, err)
	assert.Empty(t, local.Graph.Edges, "naming a connection selects its environment even when the statement follows links")

	partial, err := ReadEnvelope(read(StatementRequest{Links: LinksStrong}, func(connection string) bool { return connection != "c-"+globexEnv }).Envelope)
	require.NoError(t, err)
	assert.Empty(t, partial.Graph.Edges, "a connection that the caller may not read whole is not read by a statement, which cannot leave a resource of it out")

	_, err = run(StatementRequest{Links: "sometimes"}, everything)
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))
}

// requireGoldenFor pins an answer as a window is sent it, without the handles of the world's environments, to the file testdata/name.
func requireGoldenFor(t *testing.T, name string, answer any) {
	t.Helper()
	var value any
	require.NoError(t, json.Unmarshal([]byte(answerText(t, answer)), &value))
	pretty, err := json.MarshalIndent(value, "", "  ")
	require.NoError(t, err)
	requireGolden(t, name, string(pretty))
}

// The members that following links added to the answers of a path, an explanation and a find by identifier, pinned byte for byte as a window is sent them. The runtime reads the same files as its
// hand-written types, so that a member that the hub adds, renames or drops fails there and not in a plugin.
func TestTheReadsThatFollowLinksKeepTheirShape(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule(), usesGroupIDRule()}, nil, []linktest.Resource{
		gadget(), widget("far", farName, false, false),
		{ID: "group", Plugin: "globex", Environment: globexEnv, Type: "groups", Name: "group-1", Keys: []linktest.Key{keyOf(groupKind, groupID, "")}},
		{ID: "bare", Plugin: "globex", Environment: globexEnv, Type: "plains", Name: "bare-1"},
	}, 1)
	w.wholly()
	window := invocation.NewScope(invocation.KindWindow)

	path, err := w.path(window, "gadget", "far", PathRequest{Direction: PathAny})
	require.NoError(t, err)
	require.True(t, path.Found)
	requireGoldenFor(t, "pathLinks.json", path)

	related, err := w.explain(window, "gadget", "far", ExplainRequest{})
	require.NoError(t, err)
	require.True(t, related.Related)
	requireGoldenFor(t, "explainLinks.json", related)

	unlinked, err := w.explain(window, "gadget", "bare", ExplainRequest{})
	require.NoError(t, err)
	require.False(t, unlinked.Related)
	requireGoldenFor(t, "explainKeys.json", unlinked)

	first := w.byID("far")
	principal, ctx := w.callerFor(OperationFind, window, first)
	found, err := w.hub.Find(ctx, principal, FindRequest{Target: w.connectionTarget(first), Identifier: serialKindIdentifier})
	require.NoError(t, err)
	assert.Empty(t, found.Matches, "the test kind of the serial is no kind that a text is read as")
	found, err = w.hub.Find(ctx, principal, FindRequest{Target: w.connectionTarget(first), Identifier: groupID})
	require.NoError(t, err)
	require.Len(t, found.Matches, 1)
	requireGoldenFor(t, "findIdentifier.json", found)
}

// Only the person's windows and the host follow links: the decided rule of every read that follows them.
func TestOnlyAWindowAndTheHostFollowLinks(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false)}, 1)
	window := invocation.NewScope(invocation.KindWindow)
	for _, scope := range []*invocation.Scope{
		window, invocation.NewScope(invocation.KindHost), invocation.NewScope(invocation.KindPluginUI), invocation.ForPlugin("acme"),
		invocation.ForAgent("session-1"), invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "acme", "c-"+acmeEnv)),
	} {
		principal, ctx := w.caller(scope, w.byID("gadget"))
		assert.Equal(t, scope == window || principal.Kind() == invocation.KindHost, w.hub.FollowsLinks(ctx, principal, "", nil), principal.Kind())
		assert.False(t, w.hub.FollowsLinks(ctx, principal, LinksOff, nil), principal.Kind())
		assert.False(t, w.hub.FollowsLinks(ctx, principal, LinksStrong, []string{"owns"}), "no rule of a relationship that the read names is in force")
	}
}

// A find by identifier reads the text as every kind that accepts it, across the connections that bear keys that the caller may read, and finds what holds it, each once.
func TestAFindByIdentifierReadsAcrossConnectionsAndNoFurtherThanTheCallerMay(t *testing.T) {
	holder := func(id, name string, live bool) linktest.Resource {
		return linktest.Resource{ID: id, Plugin: "globex", Environment: globexEnv, Type: "widgets", Name: name, Keys: []linktest.Key{keyOf(groupKind, groupID, "")}, Live: live}
	}
	referrer := linktest.Resource{ID: "gadget", Plugin: "acme", Environment: acmeEnv, Type: "gadgets", Name: "gadget-1", Keys: []linktest.Key{keyOf(groupKind, groupID, "uses")}}
	rules := []linktest.Rule{usesGroupIDRule()}
	find := func(w *hubWorld, scope *invocation.Scope, request FindRequest) (Matches, error) {
		first := w.byID("gadget")
		principal, ctx := w.callerFor(OperationFind, scope, first)
		request.Target = w.connectionTarget(first)
		return w.hub.Find(ctx, principal, request)
	}
	namesOf := func(matches Matches) []string {
		var names []string
		for _, match := range matches.Matches {
			names = append(names, match.Resource.Reference.Address.ID)
		}
		return names
	}
	w := newHubWorld(t, rules, nil, []linktest.Resource{referrer, holder("far", "far-widget", false)}, 1, bothAgents())
	w.wholly()
	window := invocation.NewScope(invocation.KindWindow)

	found, err := find(w, window, FindRequest{Identifier: groupID})
	require.NoError(t, err)
	assert.Equal(t, []string{"far-widget"}, namesOf(found), "the holder is of another connection than the one the request names, which the window may read")
	assert.Empty(t, found.Coverage.Left)

	typed, err := find(w, window, FindRequest{Identifier: groupID, Type: "gadgets"})
	require.NoError(t, err)
	assert.Empty(t, typed.Matches, "a type narrows it: nothing of the type holds the value")
	nothing, err := find(w, window, FindRequest{Identifier: "not an identifier"})
	require.NoError(t, err)
	assert.Empty(t, nothing.Matches, "a text that no kind accepts finds nothing")

	agent, err := find(w, invocation.ForAgent("session-1"), FindRequest{Identifier: groupID})
	require.NoError(t, err)
	assert.Empty(t, agent.Matches, "an agent reads the connection the request names alone: it is answered what a find by that key is")
	plain, err := find(w, invocation.ForAgent("session-1"), FindRequest{Key: &FindKey{Kind: groupKind, Value: groupID}})
	require.NoError(t, err)
	assert.Equal(t, answerText(t, plain), answerText(t, agent))

	for _, filters := range []FindRequest{{Identifier: groupID, Name: "other"}, {Identifier: groupID, Labels: map[string]string{"tier": "test"}}} {
		_, err = find(w, window, filters)
		require.EqualError(t, err, Invalid("An identifier cannot be combined with a name or labels.").Error())
		assert.Equal(t, "INVALID_REQUEST", codeOf(err))
	}
	_, err = find(w, window, FindRequest{Identifier: groupID, Key: &FindKey{Kind: groupKind, Value: groupID}})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))
	_, err = find(w, window, FindRequest{Identifier: groupID, Cursor: "again"})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))
	_, err = find(w, window, FindRequest{Identifier: groupID, Count: &FindCount{Types: []string{"widgets"}}})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))

	hidden := holder("hidden", "000-"+hiddenName, false)
	hidden.Environment = "separate"
	read := func(resources ...linktest.Resource) Matches {
		hiding := newHubWorld(t, rules, nil, resources, 1)
		hiding.wholly()
		first := hiding.byID("gadget")
		principal, ctx := hiding.callerWithout(OperationFind, window, first, hidden.Environment)
		matches, readErr := hiding.hub.Find(ctx, principal, FindRequest{Target: hiding.connectionTarget(first), Identifier: groupID})
		require.NoError(t, readErr)
		return matches
	}
	assert.Equal(t, answerText(t, read(referrer, holder("far", "far-widget", false))), answerText(t, read(referrer, holder("far", "far-widget", false), hidden)),
		"a holder of a connection that the caller may not read is absent, as one that does not exist is")

	cold := linktest.Resource{ID: "cold", Plugin: "globex", Environment: globexEnv, Type: "cold-widgets", Name: "cold-1"}
	marked := newHubWorld(t, rules, nil, []linktest.Resource{referrer, holder("far", "far-widget", false), cold}, 1)
	marked.wholly()
	marked.src.Follow(graphextract.KeySource{Plugin: "globex", Connection: "c-" + globexEnv, Type: "cold-widgets", Session: 1, Polled: false}, nil)
	notKnown, err := find(marked, window, FindRequest{Identifier: groupID})
	require.NoError(t, err)
	assert.Equal(t, []string{"far-widget"}, namesOf(notKnown))
	assert.Equal(t, []Indexing{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "cold-widgets", State: IndexCold, Polled: false, Stale: false, ListedAt: "", Dropped: 0}}, notKnown.Coverage.Indexing,
		"a type whose keys the index does not know yet is marked: a holder in it may exist, which is not that none does")

	live := newHubWorld(t, rules, nil, []linktest.Resource{referrer, holder("live", "live-widget", true)}, 1)
	live.wholly()
	liveFound, err := find(live, window, FindRequest{Identifier: groupID})
	require.NoError(t, err)
	assert.Equal(t, []string{"live-widget"}, namesOf(liveFound), "a holder that is live only is found at now, from the index")
	earlier, err := find(live, window, FindRequest{Identifier: groupID, At: Instant(live.ref.Clock())})
	require.NoError(t, err)
	assert.Empty(t, earlier.Matches, "and not at another instant, which the index does not hold")
	assert.Equal(t, []LeftOut{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "widgets"}}, earlier.Coverage.Left)
}
