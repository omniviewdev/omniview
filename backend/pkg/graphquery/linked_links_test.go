package graphquery

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A linked read that follows the links that keys make, over the world of links_test.go: a gadget of the plugin acme refers to a serial that widgets of the plugin globex hold. The history
// joins the pairs it records; the hub joins the ends that are live only.

const annexEnv = "annex-env"

// farWidget is a widget of the plugin globex that holds the serial, in an environment of its own: recorded in the environment globexEnv, or live only in annexEnv, which the history records
// nothing of.
func farWidget(name, environment string, live bool) linktest.Resource {
	far := widget(name, name, live, false)
	far.Environment = environment
	return far
}

// linkedRead reads what the resources of a world are linked to, through the connection of the first, as a caller of a scope.
func (w *hubWorld) linkedRead(scope *invocation.Scope, request LinkedRequest, ids ...string) (Linked, error) {
	w.t.Helper()
	first := w.byID(ids[0])
	principal, ctx := w.callerFor(OperationLinked, scope, first)
	return w.hub.Linked(ctx, principal, w.linkedRequest(request, ids...))
}

func (w *hubWorld) linkedRequest(request LinkedRequest, ids ...string) LinkedRequest {
	request.Target = w.connectionTarget(w.byID(ids[0]))
	for _, id := range ids {
		request.Roots = append(request.Roots, *w.target(w.byID(id)).Reference)
	}
	if request.Types == nil {
		request.Types = []string{"widgets"}
	}
	return request
}

// windowLinked is a linked read of a person's own window.
func (w *hubWorld) windowLinked(request LinkedRequest, ids ...string) Linked {
	w.t.Helper()
	got, err := w.linkedRead(invocation.NewScope(invocation.KindWindow), request, ids...)
	require.NoError(w.t, err)
	require.Len(w.t, got.Roots, len(ids))
	return got
}

func (w *hubWorld) requireNoEnvironment(got Linked) {
	w.t.Helper()
	text, err := json.Marshal(got)
	require.NoError(w.t, err)
	for _, handle := range w.envs {
		assert.NotContains(w.t, string(text), string(handle))
	}
}

func serialWorld(t *testing.T, sensitive []string, resources ...linktest.Resource) *hubWorld {
	t.Helper()
	w := newHubWorld(t, []linktest.Rule{usesSerialRule(), exposesHostRule()}, sensitive, resources, 1, bothAgents())
	w.wholly()
	return w
}

func TestALinkedReadListsWhatAKeyJoinsARootToWhetherTheFarEndIsRecordedOrLiveOnly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		far   linktest.Resource
		value string
		// atLeast says that the count is a lower bound: a live end was added to it.
		atLeast bool
	}{
		{"a far end that is recorded: the history joins the pair", farWidget(farName, globexEnv, false), sharedKey, false},
		// A recorded root's keys are read from the index, which holds digests and no value.
		{"a far end that is live only: the hub joins it", farWidget(farName, annexEnv, true), "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), tc.far)
			got := w.windowLinked(LinkedRequest{}, "gadget")

			root := got.Roots[0]
			assert.True(t, root.Found)
			require.Equal(t, []string{farName}, listedNames(root))
			assert.Equal(t, Count{N: 1, AtLeast: tc.atLeast}, root.Count)
			assert.Equal(t, 1, root.Nodes[0].Depth, "the gadget refers to the widget, so it reads down to it")
			edge := root.Edges[0]
			edge.From, edge.To = "", ""
			assert.Equal(t, Edge{
				Source: 0, Target: 1, Type: "uses", Label: "", Sense: SenseForward, Origin: OriginKeys,
				Via: &Via{Kind: serialKind, Value: tc.value, Rule: usesSerialRule().Name, Strength: string(graphhistory.KeyStrong), With: nil},
			}, edge)
			assert.Equal(t, tc.atLeast, slices.Contains(got.Truncation.Causes, CauseScan))
			w.requireNoEnvironment(got)

			off := w.windowLinked(LinkedRequest{Links: LinksOff}, "gadget")
			assert.Empty(t, off.Roots[0].Nodes, "a read with links off follows what resources declare and nothing more")
			assert.Equal(t, Count{N: 0, AtLeast: false}, off.Roots[0].Count)
		})
	}
}

func TestALinkedReadListsTheResourcesThatReferToARootAsReadingToIt(t *testing.T) {
	w := serialWorld(t, nil, farWidget(farName, globexEnv, false), gadget())

	got := w.windowLinked(LinkedRequest{Types: []string{"gadgets"}}, farName)

	root := got.Roots[0]
	require.Equal(t, []string{"gadget-1"}, listedNames(root))
	assert.Equal(t, -1, root.Nodes[0].Depth)
	assert.Equal(t, []int{1, 0}, []int{root.Edges[0].Source, root.Edges[0].Target}, "the edge reads from the gadget to the widget, whichever of the two is the root")
}

func TestALinkedReadOfTheIngressListsWhatOnlyKeysJoinItTo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		awsLive bool
	}{{"the AWS plugin is recorded", false}, {"the AWS plugin is live only", true}} {
		t.Run(tc.name, func(t *testing.T) {
			w, fixture := ingressWorld(t, tc.awsLive)
			w.wholly()

			got := w.windowLinked(LinkedRequest{Types: awsFixtureTypes}, ingressWeb)

			root := got.Roots[0]
			linked := make(map[string]string, len(root.Nodes))
			for i := range root.Nodes {
				id, named := w.idOf(&root.Nodes[i])
				require.True(t, named)
				require.NotNil(t, root.Edges[i].Via, id)
				linked[id] = root.Edges[i].Via.Kind
			}
			want := linkedFrom(fixture, ingressWeb)
			require.Len(t, want, 5)
			assert.Equal(t, want, linked)
			assert.Equal(t, Count{N: len(want), AtLeast: tc.awsLive}, root.Count)
			assert.Empty(t, got.Coverage.Indexing)
			w.requireNoEnvironment(got)
		})
	}
}

func TestALinkedReadSaysThatTheIndexDoesNotKnowTheTypesOfALiveEndYet(t *testing.T) {
	w, _ := ingressWorld(t, true)
	w.wholly()
	for _, typ := range awsFixtureTypes {
		source := graphextract.KeySource{Plugin: "aws", Connection: accountConnection, Type: typ, Session: 1, Polled: true}
		w.src.Forget(source)
		w.src.Follow(source, nil)
	}

	got := w.windowLinked(LinkedRequest{Types: awsFixtureTypes}, ingressWeb)

	assert.Equal(t, Count{N: 0, AtLeast: true}, got.Roots[0].Count)
	cold := make([]string, 0, len(got.Coverage.Indexing))
	for _, one := range got.Coverage.Indexing {
		assert.Equal(t, IndexCold, one.State, one.Type)
		cold = append(cold, one.Type)
	}
	assert.ElementsMatch(t, awsFixtureTypes, cold)
	assert.Empty(t, w.windowLinked(LinkedRequest{Types: awsFixtureTypes, Links: LinksOff}, ingressWeb).Coverage.Indexing)
}

func TestALinkedReadListsTheRecordedFirstThenTheLiveOnesInTheirOrderWithinTheListLimit(t *testing.T) {
	// The live widgets sort before the recorded ones by name: they are listed after them all the same.
	w := serialWorld(t, nil, gadget(), farWidget("zz-b", globexEnv, false), farWidget("zz-a", globexEnv, false), farWidget("aa-b", annexEnv, true), farWidget("aa-a", annexEnv, true))
	all := []string{"zz-a", "zz-b", "aa-a", "aa-b"}
	for _, limit := range []int{0, 1, 3, MaxLinkedPerRoot} {
		got := w.windowLinked(LinkedRequest{PerRoot: limit}, "gadget")
		listed := len(all)
		if limit != 0 {
			listed = min(limit, len(all))
		}
		assert.Equal(t, all[:listed], listedNames(got.Roots[0]), "limit %d", limit)
		assert.Equal(t, Count{N: len(all), AtLeast: true}, got.Roots[0].Count, "limit %d: the count is of both", limit)
		if listed < len(all) {
			assert.ElementsMatch(t, []Cause{CauseNodes, CauseScan}, got.Truncation.Causes, "limit %d", limit)
		} else {
			assert.ElementsMatch(t, []Cause{CauseScan}, got.Truncation.Causes, "limit %d", limit)
		}
		for i := range got.Roots[0].Edges {
			edge := got.Roots[0].Edges[i]
			assert.Equal(t, []int{0, i + 1}, []int{edge.Source, edge.Target}, "an edge of a list names its resource by its place after the root")
		}
	}
}

// The history caps the recorded holders of a reference, and tells no one what it left out of them; the live ones are the hub's to cap, apart from those.
func TestTheRecordedHoldersOfAReferenceTakeNoPlaceOfTheLiveOnes(t *testing.T) {
	resources := []linktest.Resource{gadget()}
	for _, name := range []string{"r1", "r2", "r3", "r4", "r5", "r6", "r7", "r8", "r9"} {
		resources = append(resources, farWidget(name, globexEnv, false))
	}
	resources = append(resources, farWidget("live", annexEnv, true))
	w := serialWorld(t, nil, resources...)
	for _, limit := range []int{1, 0, MaxLinkedPerRoot} {
		got := w.windowLinked(LinkedRequest{PerRoot: limit}, "gadget")
		assert.Equal(t, Count{N: graphhistory.MaxLinksPerReference + 1, AtLeast: true}, got.Roots[0].Count, "limit %d", limit)
		assert.NotContains(t, got.Truncation.Causes, CauseFanOut, "what the history left out counts holders that the hub cannot check, limit %d", limit)
	}
	// As many are listed as the history caps at, so there may be more.
	recorded := serialWorld(t, nil, resources[:len(resources)-1]...).windowLinked(LinkedRequest{PerRoot: MaxLinkedPerRoot}, "gadget")
	assert.Equal(t, Count{N: graphhistory.MaxLinksPerReference, AtLeast: true}, recorded.Roots[0].Count)
	assert.Equal(t, []Cause{CauseScan}, recorded.Truncation.Causes)
}

func TestALiveEndOfATypeThatWasNotAskedForIsNeitherListedNorCounted(t *testing.T) {
	gizmo := farWidget("gizmo", annexEnv, true)
	gizmo.Type = "gizmos"
	w := serialWorld(t, nil, gadget(), farWidget(farName, annexEnv, true), gizmo)

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.Equal(t, []string{farName}, listedNames(got.Roots[0]))
	assert.Equal(t, Count{N: 1, AtLeast: true}, got.Roots[0].Count)
}

func TestAResourceThatKeysJoinToSeveralRootsIsListedForEach(t *testing.T) {
	w := serialWorld(t, nil, gadget(), secondGadget(), farWidget("recorded", globexEnv, false), farWidget("live", annexEnv, true))

	got := w.windowLinked(LinkedRequest{}, "gadget", "gadget-two")

	for i := range got.Roots {
		assert.Equal(t, []string{"recorded", "live"}, listedNames(got.Roots[i]), "root %d", i)
		assert.Equal(t, Count{N: 2, AtLeast: true}, got.Roots[i].Count, "root %d", i)
	}
}

func TestAKeyValueOfASensitiveKindIsNeverToldInALinkedAnswer(t *testing.T) {
	w := serialWorld(t, []string{serialKind}, gadget(), farWidget("recorded", globexEnv, false), farWidget("live", annexEnv, true))

	got := w.windowLinked(LinkedRequest{}, "gadget")

	require.Len(t, got.Roots[0].Edges, 2)
	for _, edge := range got.Roots[0].Edges {
		require.NotNil(t, edge.Via)
		assert.Empty(t, edge.Via.Value)
	}
	assert.NotContains(t, jsonOf(t, got), sharedKey)
}

func TestOnlyTheHostAndThePersonsOwnWindowAreGivenLinksByALinkedRead(t *testing.T) {
	windows, native, stamp := authenticatedWindow(t)
	pages, page, browser := authenticatedWindow(t)
	resources := []linktest.Resource{gadget(), farWidget("recorded", globexEnv, false), farWidget("live", annexEnv, true)}
	for _, tc := range []struct {
		name    string
		windows access.Windows
		scope   *invocation.Scope
		ctx     context.Context
	}{
		{"a browser page", pages, page, browser},
		{"a window that did not stamp the call", windows, native, t.Context()},
		{"an audit session", windows, invocation.NewScope(invocation.KindWindow), stamp},
		{"an agent", windows, invocation.ForAgent("session-1"), t.Context()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1,
				bothAgents(), access.WithWindows(tc.windows), access.WithHostWindows(stateHostWindow{native: native.Principal()}))
			w.wholly()
			read := func(mode LinkMode) Linked {
				admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
				ctx, err := invocation.NewBoundary(admitAll).Admit(tc.scope.Context(tc.ctx), OperationLinked, invocation.Target{Provider: "acme", Connection: "c-" + acmeEnv})
				require.NoError(t, err)
				got, err := w.hub.Linked(ctx, tc.scope.Principal(), w.linkedRequest(LinkedRequest{Links: mode}, "gadget"), WithPerson(), WithStubs())
				require.NoError(t, err)
				return got
			}
			plain := read(LinksOff)
			for _, mode := range []LinkMode{"", LinksStrong, LinksAll} {
				assert.Equal(t, plain, read(mode), "mode %q", mode)
			}
			assert.Empty(t, plain.Roots[0].Nodes)

			host, err := w.linkedRead(invocation.NewScope(invocation.KindHost), LinkedRequest{}, "gadget")
			require.NoError(t, err)
			require.Len(t, host.Roots[0].Nodes, 2, "the host follows the links, or what is above proves nothing")
		})
	}
	t.Run("a plugin backend and an automation", func(t *testing.T) {
		w := serialWorld(t, nil, resources...)
		for _, scope := range []*invocation.Scope{invocation.ForPlugin("acme"), invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "acme", "c-"+acmeEnv))} {
			_, off := w.linkedRead(scope, LinkedRequest{Links: LinksOff}, "gadget")
			_, all := w.linkedRead(scope, LinkedRequest{Links: LinksAll}, "gadget")
			require.Error(t, off)
			assert.Equal(t, off, all)
		}
	})
}

func TestAPageOfAPluginIsGivenNoLinkByAnAnchoredLinkedRead(t *testing.T) {
	w := newAnchorWorld(t, false)
	rules := graphRules([]linktest.Rule{usesSerialRule()})
	require.NoError(t, w.ref.SetKeyLinkRules(t.Context(), rules))
	w.ref.Advance(time.Second)
	// The anchor refers to a serial that the second gadget holds; the first declares an edge to it.
	anchor := upsertOf(namespaceDefault, "web-0", "2", "uid-web-0")
	anchor.Keys = []graphhistory.Key{{Kind: serialKind, Value: sharedKey, Relationship: "uses"}}
	holder := upsertOf("", "gadget-2", "2", "uid-gadget-2")
	holder.Keys = []graphhistory.Key{{Kind: serialKind, Value: sharedKey, Relationship: ""}}
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{anchor}, nil))
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.env, Type: "gadgets", Scope: ""}, []graphhistory.Upsert{holder}, nil))
	// The index says that the connection of the gadgets bears keys, which is how a read that follows links comes to read it.
	index := links.New(links.DefaultLimits())
	t.Cleanup(index.Close)
	source := graphextract.KeySource{Plugin: "acme", Connection: "a1", Type: "gadgets", Session: 1, Polled: false}
	index.Follow(source, nil)
	index.Begin(source, "")
	index.Part(source, "", []graphextract.KeyMember{{Scope: "", Name: "gadget-2", Keys: holder.Keys}})
	index.End(source, true, time.Unix(1, 0))
	w.hub.links = &worldSource{
		Index: index, rules: rules, sensitive: nil, left: nil, recorded: map[access.Key][]string{{Plugin: "acme", Connection: "a1"}: {"gadgets"}},
		bearing: []KeyBearing{{Plugin: "acme", Connection: "a1", Planned: true, Types: []string{"gadgets"}}}, unplanned: nil, holds: nil,
	}

	read := func(mode LinkMode) Linked {
		got, err := w.linkedAs(w.ui("acme"), LinkedRequest{Target: w.pod("web-0"), Types: []string{"gadgets"}, Links: mode})
		require.NoError(t, err)
		// A handle is sealed afresh for every answer.
		for i := range got.Roots[0].Nodes {
			got.Roots[0].Nodes[i].Resource.Handle = ""
		}
		return got
	}
	plain := read(LinksOff)
	assert.Equal(t, []string{"gadget-1"}, listedNames(plain.Roots[0]))
	for _, mode := range []LinkMode{"", LinksStrong, LinksAll} {
		assert.Equal(t, plain, read(mode), "mode %q", mode)
	}

	host, principal := admittedAs(t, invocation.NewScope(invocation.KindHost), OperationLinked)
	got, err := w.hub.Linked(host, principal, LinkedRequest{Target: w.kubernetes(), Roots: []resourcev2.ResourceReference{*w.pod("web-0").Reference}, Types: []string{"gadgets"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"gadget-2", "gadget-1"}, listedNames(got.Roots[0]), "the host follows the link, which reads down from the anchor, or what is above proves nothing")
}

// A holder that the caller may not read, or that the host refuses it, changes nothing of an answer: not its rows, their order, a count, a truncation or the coverage. The hidden holder
// sorts first, so that a holder that took a place of the cap or of the list would be seen.
func TestAHolderThatTheCallerMayNotReadChangesNothingOfALinkedRead(t *testing.T) {
	visible := func(live bool) []linktest.Resource {
		environment := globexEnv
		if live {
			environment = annexEnv
		}
		var resources []linktest.Resource
		for _, name := range []string{"v1", "v2", "v3", "v4", "v5", "v6", "v7", "v8"} {
			resources = append(resources, farWidget(name, environment, live))
		}
		return resources
	}
	for name, tc := range map[string]struct {
		live    bool
		refused bool
		open    func(w *hubWorld, scope *invocation.Scope) (invocation.Principal, context.Context)
	}{
		"recorded, in a connection the caller may not read": {open: func(w *hubWorld, scope *invocation.Scope) (invocation.Principal, context.Context) {
			return w.callerWithout(OperationLinked, scope, w.byID("gadget"), "vault")
		}},
		"recorded, in a connection the caller does not read whole": {open: func(w *hubWorld, scope *invocation.Scope) (invocation.Principal, context.Context) {
			w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
				return location.Route.Connection != "c-vault"
			}
			return w.callerFor(OperationLinked, scope, w.byID("gadget"))
		}},
		"live only, refused by the host": {live: true, refused: true, open: func(w *hubWorld, scope *invocation.Scope) (invocation.Principal, context.Context) {
			return w.callerFor(OperationLinked, scope, w.byID("gadget"))
		}},
		"live only, in a connection the caller may not read": {live: true, open: func(w *hubWorld, scope *invocation.Scope) (invocation.Principal, context.Context) {
			return w.callerWithout(OperationLinked, scope, w.byID("gadget"), "vault")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			read := func(present bool) Linked {
				environment := "vault"
				if tc.refused {
					environment = annexEnv
				}
				hidden := farWidget("a-hidden", environment, tc.live)
				hidden.Outside = tc.refused
				if !present {
					hidden.Keys = nil
				}
				w := serialWorld(t, nil, append([]linktest.Resource{hidden, gadget()}, visible(tc.live)...)...)
				scope := invocation.NewScope(invocation.KindWindow)
				principal, ctx := tc.open(w, scope)
				got, err := w.hub.Linked(ctx, principal, w.linkedRequest(LinkedRequest{PerRoot: 3}, "gadget"))
				require.NoError(t, err)
				return got
			}
			without := read(false)
			assert.Equal(t, []string{"v1", "v2", "v3"}, listedNames(without.Roots[0]))
			assert.Equal(t, answerText(t, without), answerText(t, read(true)))
		})
	}
}

// The history caps the holders of a reference before the host admits any: a caller that does not read every member of what it names is answered without links.
func TestALinkedReadOfAConnectionThatIsNotReadWholeFollowsNoLink(t *testing.T) {
	w := serialWorld(t, nil, gadget(), farWidget("recorded", globexEnv, false), farWidget("live", annexEnv, true))
	w.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool { return location.PluginID != "acme" }

	assert.Equal(t, w.windowLinked(LinkedRequest{Links: LinksOff}, "gadget"), w.windowLinked(LinkedRequest{Links: LinksAll}, "gadget"))
}

func TestALinkedReadRefusesAHistoryThatReturnsALinkNoRuleOfTheReadMakes(t *testing.T) {
	for name, spoil := range map[string]struct {
		mode  LinkMode
		spoil func(*graphhistory.LinkedRoot)
	}{
		"a rule that is not in force": {"", func(root *graphhistory.LinkedRoot) { root.Links[0].Via.Rule = "no such rule" }},
		"a weak rule in a strong read": {"", func(root *graphhistory.LinkedRoot) {
			root.Links[0].Via = &graphhistory.LinkVia{Kind: hostKind, Value: "v", Rule: exposesHostRule().Name, Strength: graphhistory.KeyWeak}
			root.Links[0].Relationship = "exposes"
		}},
		"a strength that is not the rule's":   {"", func(root *graphhistory.LinkedRoot) { root.Links[0].Via.Strength = graphhistory.KeyWeak }},
		"a link to a name that is unrecorded": {"", func(root *graphhistory.LinkedRoot) { root.Nodes[0].Unresolved = true }},
	} {
		t.Run(name, func(t *testing.T) {
			w := serialWorld(t, nil, gadget(), farWidget("recorded", globexEnv, false))
			w.hub.reader = &liar{Reader: w.ref, linked: func(query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
				// The history answers as if the read had asked for links, whatever it asked.
				query.Links = true
				if len(query.Allow) < 2 {
					query.Allow = append(query.Allow, graphhistory.Population{Environment: w.envs[globexEnv], Type: "widgets", Scope: ""})
				}
				out, err := w.ref.Linked(t.Context(), query)
				if err == nil && len(out.Roots[0].Links) == 1 {
					spoil.spoil(&out.Roots[0])
				}
				return out, err
			}}
			got, err := w.linkedRead(invocation.NewScope(invocation.KindWindow), LinkedRequest{Links: spoil.mode}, "gadget")
			require.Error(t, err)
			assert.Equal(t, internalFault, codeOf(err))
			assert.Empty(t, got.Roots)
		})
	}
}

func TestALinkedReadThatAskedForNoLinkRefusesAHistoryThatReturnsOne(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{Reader: f.reader, linked: func(query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		out, err := f.reader.Linked(f.ctx, query)
		out.Roots[0].Links[0].Via = &graphhistory.LinkVia{Kind: serialKind, Value: sharedKey, Rule: usesSerialRule().Name, Strength: graphhistory.KeyStrong, With: nil}
		return out, err
	}}

	got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: []resourcev2.ResourceReference{*f.pod("web-0").Reference}, Types: []string{"nodes"}})

	require.Error(t, err)
	assert.Equal(t, internalFault, codeOf(err))
	assert.Empty(t, got.Roots)
}

func TestALinkedReadRefusesAModeThatIsNone(t *testing.T) {
	w := serialWorld(t, nil, gadget())
	_, err := w.linkedRead(invocation.NewScope(invocation.KindWindow), LinkedRequest{Links: "sometimes"}, "gadget")
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))
}

// A connection that the history holds nothing of is walked live, and the hub joins the keys of its roots, whose values the walk read, to what the index and the other connections hold.
func TestALiveLinkedReadJoinsTheKeysOfARootThatIsNotRecorded(t *testing.T) {
	root := gadget()
	root.Live = true
	w := serialWorld(t, nil, root, farWidget("recorded", globexEnv, false), farWidget("live", annexEnv, true))

	got := w.windowLinked(LinkedRequest{}, "gadget")

	assert.True(t, got.Roots[0].Found)
	assert.Equal(t, []string{"live", "recorded"}, listedNames(got.Roots[0]), "no history lists any of them: they come in the order of plugin, type, scope and name")
	assert.Equal(t, Count{N: 2, AtLeast: false}, got.Roots[0].Count)
	for _, edge := range got.Roots[0].Edges {
		require.NotNil(t, edge.Via)
		assert.Equal(t, sharedKey, edge.Via.Value, "the walk read the value the root refers to")
	}
	assert.Empty(t, w.windowLinked(LinkedRequest{Links: LinksOff}, "gadget").Roots[0].Nodes)

	agent := invocation.ForAgent("session-1")
	off, err := w.linkedRead(agent, LinkedRequest{Links: LinksOff}, "gadget")
	require.NoError(t, err)
	all, err := w.linkedRead(agent, LinkedRequest{Links: LinksAll}, "gadget")
	require.NoError(t, err)
	assert.Equal(t, off, all)
}

func TestALiveLinkedReadListsAndCountsAResourceThatIsDeclaredAndJoinedOnce(t *testing.T) {
	root, gizmo := gadget(), farWidget("gizmo", acmeEnv, true)
	root.Live = true
	gizmo.Plugin, gizmo.Type = "acme", "gizmos"
	w := serialWorld(t, nil, root, gizmo, farWidget("other", annexEnv, true))
	w.hub.live = worldLive{w: w, declared: map[string][]string{"gadget": {"gizmo"}}}

	for _, limit := range []int{1, 0} {
		got := w.windowLinked(LinkedRequest{Types: []string{"gizmos", "widgets"}, PerRoot: limit}, "gadget")

		assert.Equal(t, []string{"gizmo", "other"}[:map[int]int{0: 2, 1: 1}[limit]], listedNames(got.Roots[0]), "limit %d: what the resources declare comes first", limit)
		assert.Equal(t, Count{N: 2, AtLeast: false}, got.Roots[0].Count, "limit %d", limit)
		assert.Equal(t, OriginLive, got.Roots[0].Edges[0].Origin)
		assert.Equal(t, limit == 1, slices.Contains(got.Truncation.Causes, CauseNodes))
	}
}
