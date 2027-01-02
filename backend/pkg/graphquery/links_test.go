package graphquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The plugins, the types and the key kinds of these tests are made up: the host knows no plugin, and a kind that a test names is a test kind.
const (
	acmeEnv    = "acme-env"
	globexEnv  = "globex-env"
	serialKind = "acme.serial"
	hostKind   = "acme.host"
	sharedKey  = "sn-0001"
	hiddenName = "hidden-widget"
	farName    = "far-widget"
)

func usesSerialRule() linktest.Rule {
	return linktest.Rule{Name: "uses a serial", Join: linktest.RuleReference, Kind: serialKind, Relationship: "uses", Sense: linktest.SenseForward, Strength: sdklink.Strong}
}

func exposesHostRule() linktest.Rule {
	return linktest.Rule{Name: "exposes a host", Join: linktest.RuleReference, Kind: hostKind, Relationship: "exposes", Sense: linktest.SenseForward, Strength: sdklink.Weak}
}

func keyOf(kind, value, relationship string) linktest.Key {
	return linktest.Key{Key: sdklink.Key{Kind: kind, Value: value, Relationship: relationship}, From: 0, Until: 0}
}

// gadget is a resource of the plugin acme, which is recorded and refers to a serial.
func gadget() linktest.Resource {
	return linktest.Resource{ID: "gadget", Plugin: "acme", Environment: acmeEnv, Type: "gadgets", Name: "gadget-1", Keys: []linktest.Key{keyOf(serialKind, sharedKey, "uses")}}
}

// widget is a resource of the plugin globex that holds the serial the gadget refers to, live only or recorded, and refused by the host's admission or not.
func widget(id, name string, live, refused bool) linktest.Resource {
	return linktest.Resource{
		ID: id, Plugin: "globex", Environment: globexEnv, Type: "widgets", Name: name, Keys: []linktest.Key{keyOf(serialKind, sharedKey, "")}, Live: live, Outside: refused,
	}
}

// The keys that join two resources of one connection are read while the person does not record it, as those that join it with another connection are.
func TestAKeyJoinsTwoResourcesOfOneConnectionThatIsNotRecorded(t *testing.T) {
	root, far := gadget(), widget("part", "part-1", true, false)
	root.Live, far.Plugin, far.Environment = true, root.Plugin, root.Environment
	for name, tc := range map[string]struct {
		refused bool
		want    []string
	}{
		"a far end that the caller reads":        {false, []string{"gadget", "part"}},
		"a far end that the host's rules refuse": {true, []string{"gadget"}},
	} {
		t.Run(name, func(t *testing.T) {
			far.Outside = tc.refused
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1, access.WithRecording(func(string, string) bool { return false }))
			clear(w.gate.recorded)

			hood, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksStrong})

			require.NoError(t, err)
			assert.Equal(t, tc.want, nodeIDs(w, hood))
		})
	}
}

// seen is what a caller is shown of a link whose far end it may or may not read.
type seen string

const (
	seenNamed   seen = "the far end, named"
	seenStub    seen = "a stub that names the plugin and the type"
	seenNothing seen = "nothing: no link, no node, no mark"
	seenRefused seen = "the read is refused"
)

type caller struct {
	name    string
	scope   func() *invocation.Scope
	policy  []access.Option
	options []Option
	// see says what the caller is shown of a far end that it may read, that it may not read because its rules refuse the connection, and that the host's admission refuses.
	read, refusedByRules, refusedByHost seen
}

func callers() []caller {
	acmeOnly := access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}))
	bothPlugins := access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}, access.Key{Plugin: "globex", Connection: "c-" + globexEnv}))
	// A policy that lets another session read both: the agent of the table is not that session, so it reads nothing and is refused.
	anotherSession := access.WithAgents(accesstest.NewAgents("session-2", access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}, access.Key{Plugin: "globex", Connection: "c-" + globexEnv}))
	person := []Option{WithPerson(), WithStubs()}
	return []caller{
		{"a person's own window", func() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) }, nil, person, seenNamed, seenStub, seenStub},
		{"a window that the host did not ask stubs for", func() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) }, nil, nil, seenNamed, seenNothing, seenNothing},
		{"the host", func() *invocation.Scope { return invocation.NewScope(invocation.KindHost) }, nil, person, seenNamed, seenStub, seenStub},
		{"a plugin that reads its own connections", func() *invocation.Scope { return invocation.ForPlugin("acme") }, nil, person, seenNothing, seenNothing, seenNothing},
		{"the other plugin, which the gadget is not of", func() *invocation.Scope { return invocation.ForPlugin("globex") }, nil, person, seenRefused, seenRefused, seenRefused},
		{"an agent that may read the connection of the gadget", func() *invocation.Scope { return invocation.ForAgent("session-1") }, []access.Option{acmeOnly}, person, seenNothing, seenNothing, seenNothing},
		{"an agent that may read both", func() *invocation.Scope { return invocation.ForAgent("session-1") }, []access.Option{bothPlugins}, person, seenNothing, seenNothing, seenNothing},
		{"an agent when the host gave no policy for agents", func() *invocation.Scope { return invocation.ForAgent("session-1") }, nil, person, seenRefused, seenRefused, seenRefused},
		{"an agent whose session the policy for agents does not allow", func() *invocation.Scope { return invocation.ForAgent("session-1") }, []access.Option{anotherSession}, person, seenRefused, seenRefused, seenRefused},
		{"an agent that has no session", func() *invocation.Scope { return invocation.ForAgent("") }, []access.Option{bothPlugins}, person, seenRefused, seenRefused, seenRefused},
		{"an automation whose grant is the connection of the gadget", func() *invocation.Scope {
			return invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "acme", "c-"+acmeEnv))
		}, nil, person, seenNothing, seenNothing, seenNothing},
	}
}

// outcomeOf says what a read showed, and checks that what it showed holds nothing of the far end that it should not.
func outcomeOf(t *testing.T, hood Neighbourhood, err error, far string) seen {
	t.Helper()
	if err != nil {
		require.Contains(t, []string{"FORBIDDEN", "NOT_FOUND"}, codeOf(err), "a refusal says one of the two classes of a reach that does not hold the resource")
		return seenRefused
	}
	encoded, marshalErr := json.Marshal(hood)
	require.NoError(t, marshalErr)
	text := string(encoded)
	var stubs, named, keyEdges int
	for i := range hood.Nodes {
		switch node := &hood.Nodes[i]; {
		case node.Stub != nil:
			stubs++
			assert.Equal(t, Stub{Plugin: "globex", Type: "widgets"}, *node.Stub)
			assert.Nil(t, node.Resource.Reference, "a stub names no resource")
			assert.Empty(t, node.Resource.AddressKey)
			assert.Empty(t, node.Resource.Route.Connection)
		case node.Resource.Reference != nil && node.Resource.Reference.Address.ID == far:
			named++
		}
	}
	for i := range hood.Edges {
		if hood.Edges[i].Origin == OriginKeys {
			keyEdges++
		}
	}
	switch {
	case named == 1 && stubs == 0 && keyEdges == 1:
		return seenNamed
	case named == 0 && stubs == 1 && keyEdges == 1:
		assert.NotContains(t, text, far, "a stub names no resource")
		assert.NotContains(t, text, "c-"+globexEnv, "a stub names no connection")
		assert.NotContains(t, text, sharedKey, "a stub tells no value")
		return seenStub
	case named == 0 && stubs == 0 && keyEdges == 0 && len(hood.Nodes) == 1:
		assert.NotContains(t, text, far)
		assert.NotContains(t, text, "globex", "a far end that the caller may not read is not even named by its plugin")
		return seenNothing
	}
	t.Fatalf("an answer that is none of the four: %d named, %d stubs, %d links, %d nodes", named, stubs, keyEdges, len(hood.Nodes))
	return ""
}

// TestWhatEachKindOfCallerSeesOfALinkWhoseFarEndItMayAndMayNotRead is the table of the reach of a link, over the reference history and the live key index: a gadget of one plugin refers to
// a serial that a widget of another plugin holds. The far end is recorded or live only, and the caller may read it, may not because the rules of its kind refuse the connection, or may not
// because the host's admission refuses the resource. Only a person's own window and the host are told that something of another plugin is there, and then by a stub that holds the plugin and the
// type; no other kind of caller is told anything, whatever the host asks.
func TestWhatEachKindOfCallerSeesOfALinkWhoseFarEndItMayAndMayNotRead(t *testing.T) {
	for _, kind := range callers() {
		for _, live := range []bool{false, true} {
			for _, refused := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/live=%v/refused=%v", kind.name, live, refused), func(t *testing.T) {
					w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, live, refused)}, 1, kind.policy...)

					hood, err := w.read(kind.scope(), "gadget", NeighbourhoodRequest{Up: 1, Down: 1}, kind.options...)

					want := kind.read
					switch {
					case refused && !live && kind.read != seenRefused:
						want = seenNothing
					case refused:
						want = kind.refusedByHost
					case kind.read == seenNothing || kind.read == seenRefused:
						want = kind.read
					}
					assert.Equal(t, want, outcomeOf(t, hood, err, farName), kind.name)
					if want == seenNothing && kind.read == seenNothing {
						plain, plainErr := w.read(kind.scope(), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksOff})
						require.NoError(t, plainErr)
						assert.Equal(t, answerJSON(t, plain), answerJSON(t, hood), "no widening, link counts or link coverage")
						assert.Empty(t, w.src.asked())
					}
				})
			}
		}
	}
}

// A kind of caller that is told nothing of what it may not read is shown the same answer whether the far end exists or not: a holder it may not read is no link, no node, no count, no mark that
// more exist and no dangling reference that is not one. The answers are compared byte for byte.
func TestAnAnswerIsTheSameWhetherOrNotAResourceItMayNotReadExists(t *testing.T) {
	for _, kind := range callers() {
		if kind.read == seenRefused {
			continue
		}
		for _, liveRoot := range []bool{false, true} {
			for _, counts := range [][2]int{{0, 0}, {0, 1}, {0, 8}, {4, 8}, {7, 8}, {1, 1}} {
				recorded, total := counts[0], counts[1]
				t.Run(fmt.Sprintf("%s/liveRoot=%v/recorded=%d/total=%d", kind.name, liveRoot, recorded, total), func(t *testing.T) {
					compareHiddenHolder(t, kind, liveRoot, recorded, total)
				})
			}
		}
	}
}

func compareHiddenHolder(t *testing.T, kind caller, liveRoot bool, recorded, total int) {
	t.Helper()
	root := gadget()
	root.Live = liveRoot
	shared := []linktest.Resource{root}
	for i := range total {
		name := fmt.Sprintf("visible-%d", i)
		far := widget(name, name, i >= recorded, false)
		if far.Live && recorded > 0 {
			far.Type = "live-widgets"
		}
		shared = append(shared, far)
	}
	// The hidden holder sorts before the visible ones. The mixed case exercises both joins at the same bound.
	hidden := widget("hidden", "000-hidden", recorded == 0 && total != 0, true)
	read := func(resources []linktest.Resource) Neighbourhood {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1, kind.policy...)
		scope := kind.scope()
		hood, err := w.read(scope, "gadget", NeighbourhoodRequest{Up: 1, Down: 1}, kind.options...)
		if caller := scope.Principal().Kind(); liveRoot && (caller == invocation.KindPlugin || caller == invocation.KindAutomation) {
			require.EqualError(t, err, NotRecorded("c-"+acmeEnv).Error())
			assert.Empty(t, w.src.asked())
		} else {
			require.NoError(t, err)
		}
		return hood
	}
	a, b := read(append(slices.Clone(shared), hidden)), read(shared)
	if kind.refusedByHost == seenStub {
		a = withoutStubs(a)
	}
	if kind.read == seenNamed {
		require.Len(t, b.Edges, total)
	}
	assert.Equal(t, answerJSON(t, b), answerJSON(t, a))
}

// withoutStubs drops the stub nodes of an answer, and the edges to them.
func withoutStubs(hood Neighbourhood) Neighbourhood {
	keep := make([]int, len(hood.Nodes))
	var nodes []Node
	for i := range hood.Nodes {
		keep[i] = -1
		if hood.Nodes[i].Stub == nil {
			keep[i] = len(nodes)
			nodes = append(nodes, hood.Nodes[i])
		}
	}
	edges := make([]Edge, 0, len(hood.Edges))
	for _, edge := range hood.Edges {
		if keep[edge.Source] >= 0 && keep[edge.Target] >= 0 {
			edge.Source, edge.Target = keep[edge.Source], keep[edge.Target]
			edges = append(edges, edge)
		}
	}
	hood.Nodes, hood.Edges = nodes, edges
	return hood
}

func answerJSON(t *testing.T, hood Neighbourhood) string {
	t.Helper()
	encoded, err := json.Marshal(hood)
	require.NoError(t, err)
	return withoutHandles(t, string(encoded))
}

// A pair that both ends of are recorded is joined by the history and not again by the hub, and one that has an end that is live only is the hub's: whichever the world, the pair is one link,
// and a type that is recorded from now on turns the pair over without a second link.
func TestAPairIsOneLinkWhoeverJoinsIt(t *testing.T) {
	for _, live := range []bool{true, false} {
		t.Run(fmt.Sprintf("the holder is live only=%v", live), func(t *testing.T) {
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, live, false)}, 1)

			hood, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1})
			require.NoError(t, err)

			links := 0
			for i := range hood.Edges {
				if hood.Edges[i].Origin == OriginKeys {
					links++
				}
			}
			assert.Equal(t, 1, links)
			assert.Len(t, hood.Nodes, 2)
		})
	}
}

func TestALinkModeThatIsNotOneIsRefusedAndOffFollowsNone(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false)}, 1)

	_, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: "sometimes"})
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))

	hood, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksOff})
	require.NoError(t, err)
	assert.Len(t, hood.Nodes, 1, "a read that follows no link crosses the edges that resources declare and nothing more")
	assert.Empty(t, hood.Coverage.Indexing)
}

func TestAReadOfSomeRelationshipsFollowsNoKeyOfAnother(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false)}, 1)
	window := invocation.NewScope(invocation.KindWindow)

	followed, err := w.read(window, "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Relationships: []string{usesSerialRule().Relationship}})
	require.NoError(t, err)
	assert.Len(t, followed.Nodes, 2)

	other, err := w.read(window, "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Relationships: []string{"exposes"}})
	require.NoError(t, err)
	assert.Len(t, other.Nodes, 1, "a key link of a relationship that the read leaves out is not walked")
	assert.Empty(t, other.Edges)
}

// A read of another instant than now has no live end: the live index holds what is now. It says which types it left out, for the connections the caller may read, and names no resource.
func TestAReadOfAnotherInstantSaysWhichLiveEndsItLeftOut(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false)}, 1, access.WithAgents(accesstest.NewAgents("session-1",
		access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}, access.Key{Plugin: "globex", Connection: "c-" + globexEnv})))
	at := Instant(w.ref.Clock())

	hood, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, At: at})

	require.NoError(t, err)
	assert.Len(t, hood.Nodes, 1, "the live end is left out")
	assert.Equal(t, []LeftOut{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "widgets"}}, hood.Coverage.Left)

	plugin, err := w.read(invocation.ForPlugin("acme"), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, At: at})
	require.NoError(t, err)
	assert.Empty(t, plugin.Coverage.Left, "what the caller may not read is not told, even as a type that was left out")
	assert.NotContains(t, answerJSON(t, plugin), "globex")
}

// Before a polled type has been listed the index says so, for the connections the caller may read and no other, with the time of the last list when there is one; a read of a person is the one
// that asks the host to list again, and it asks only for the connections the person reads.
func TestACallSaysWhatTheIndexDoesNotKnowYet(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false)}, 1)
	w.src.Follow(graphextract.KeySource{Plugin: "globex", Connection: "c-" + globexEnv, Type: "gadgets", Session: 2, Polled: true}, nil)
	w.src.left[access.Key{Plugin: "globex", Connection: "c-" + globexEnv}] = []KeyLeft{{Kind: serialKind, Reason: "unresolved", Count: 2}}

	hood, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1}, WithPerson())

	require.NoError(t, err)
	assert.Equal(t, []Indexing{{Plugin: "globex", Connection: "c-" + globexEnv, Type: "gadgets", State: IndexCold, Polled: true, Stale: true}}, hood.Coverage.Indexing,
		"a cold type is not known yet, which is not that it has no links")
	assert.Empty(t, hood.Coverage.KeysLeft, "the caller's share of a connection-wide count is unknown")
	assert.ElementsMatch(t, []access.Key{{Plugin: "acme", Connection: "c-" + acmeEnv}, {Plugin: "globex", Connection: "c-" + globexEnv}}, w.src.asked())

	asked := len(w.src.asked())
	_, err = w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1})
	require.NoError(t, err)
	assert.Len(t, w.src.asked(), asked, "a read that is not a person's asks for nothing to be listed")

	plugin, err := w.read(invocation.ForPlugin("acme"), "gadget", NeighbourhoodRequest{Up: 1, Down: 1}, WithPerson(), WithStubs())
	require.NoError(t, err)
	assert.Empty(t, plugin.Coverage.Indexing, "a connection the caller may not read is not named")
	assert.Empty(t, plugin.Coverage.KeysLeft)
	for _, key := range w.src.asked()[asked:] {
		assert.Equal(t, "acme", key.Plugin, "and none that the caller may not read is asked to list")
	}
}

// The host environment is the host's own record of itself: a link into it is shown to the host and to nothing else, and no stub of it is made for a window that may not read it.
func TestALinkIntoTheHostEnvironmentIsShownToTheHostAlone(t *testing.T) {
	record := linktest.Resource{ID: "record", Plugin: access.HostPlugin, Environment: "host-env", Type: "connections", Name: "c-1", Keys: []linktest.Key{keyOf(serialKind, sharedKey, "")}}
	// A policy for agents that lets the session read the connection of the gadget and the host's own key, as a relay that allowed every connection would.
	everyConnection := access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}, access.HostKey()))
	for _, test := range []struct {
		name   string
		scope  func() *invocation.Scope
		policy []access.Option
		want   seen
	}{
		{"the host", func() *invocation.Scope { return invocation.NewScope(invocation.KindHost) }, nil, seenNamed},
		{"a window that is not one the host made", func() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) }, []access.Option{access.WithHostWindows(nil)}, seenNothing},
		{"a plugin", func() *invocation.Scope { return invocation.ForPlugin("acme") }, nil, seenNothing},
		{"an agent whose policy allows the host's own key", func() *invocation.Scope { return invocation.ForAgent("session-1") }, []access.Option{everyConnection}, seenNothing},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), record}, 1, test.policy...)

			hood, err := w.read(test.scope(), "gadget", NeighbourhoodRequest{Up: 1, Down: 1}, WithPerson(), WithStubs())

			require.NoError(t, err)
			if test.want == seenNamed {
				assert.Len(t, hood.Nodes, 2)
				return
			}
			assert.Len(t, hood.Nodes, 1, "no node, and no stub, for a resource of the host's record")
			assert.NotContains(t, answerJSON(t, hood), "connections")
		})
	}
}

// An agent that may read both connections is given the plain neighbourhood, whatever the host asks for it: no link is followed, no connection is asked to list again for it, and nothing of the index
// (what it does not know yet, what was left out of the keys, what is dangling) is told. A person's window asked for the same read is told all of it.
func TestAnAgentThatMayReadBothConnectionsAsksNoConnectionToListAgainAndIsToldNothingOfTheIndex(t *testing.T) {
	bothConnections := access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "acme", Connection: "c-" + acmeEnv}, access.Key{Plugin: "globex", Connection: "c-" + globexEnv}))
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false)}, 1, bothConnections)
	w.src.Follow(graphextract.KeySource{Plugin: "globex", Connection: "c-" + globexEnv, Type: "gadgets", Session: 2, Polled: true}, nil)
	w.src.left[access.Key{Plugin: "globex", Connection: "c-" + globexEnv}] = []KeyLeft{{Kind: serialKind, Reason: "unresolved", Count: 2}}

	person, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksAll}, WithPerson(), WithStubs())
	require.NoError(t, err)
	require.NotEmpty(t, person.Coverage.Indexing, "a person's window is told what the index does not know")
	require.NotEmpty(t, w.src.asked(), "and asks the host to list again")
	asked := len(w.src.asked())

	for _, links := range []LinkMode{"", LinksStrong, LinksAll} {
		agent, agentErr := w.read(invocation.ForAgent("session-1"), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: links}, WithPerson(), WithStubs())
		require.NoError(t, agentErr)
		plain, plainErr := w.read(invocation.ForAgent("session-1"), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksOff})
		require.NoError(t, plainErr)
		assert.Equal(t, plain, agent, "links %q: nothing is added to the plain neighbourhood", links)
		assert.Len(t, agent.Nodes, 1, "no far end, named or as a stub")
		assert.Empty(t, agent.Coverage.Indexing)
		assert.Empty(t, agent.Coverage.KeysLeft)
		assert.Empty(t, agent.Coverage.Dangling)
		assert.Empty(t, agent.Coverage.Left)
		assert.Empty(t, agent.LinkCuts)
		assert.NotContains(t, answerJSON(t, agent), "globex", "the plugin of the far end is not named")
	}
	assert.Len(t, w.src.asked(), asked, "no read of an agent asked a connection to list again")
}

func TestLinkedConnectionAdmissionPrecedesTheWalkAndCoverage(t *testing.T) {
	for _, live := range []bool{false, true} {
		root := gadget()
		root.Live = live
		for _, deny := range []string{"boundary", "recording"} {
			t.Run(fmt.Sprintf("liveRoot=%v/%s", live, deny), func(t *testing.T) {
				w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, widget("far", farName, false, false)}, 1,
					access.WithRecording(func(plugin, _ string) bool { return deny != "recording" || plugin != "globex" }))
				w.src.Follow(graphextract.KeySource{Plugin: "globex", Connection: "c-" + globexEnv, Type: "another", Session: 2, Polled: true}, nil)
				scope := invocation.NewScope(invocation.KindWindow)
				boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
					if deny == "boundary" && target.Provider == "globex" {
						return errors.New("denied")
					}
					return nil
				}))
				ctx, err := boundary.Admit(linkContext(t.Context(), scope), OperationNeighbourhood, invocation.Target{Provider: "acme", Connection: "c-" + acmeEnv})
				require.NoError(t, err)
				answer, err := w.hub.Neighbourhood(ctx, scope.Principal(), NeighbourhoodRequest{Target: w.target(&root), Down: 1}, WithPerson())
				require.NoError(t, err)
				assert.NotContains(t, answerJSON(t, answer), "globex")
				assert.NotContains(t, w.admitted, farName)
				assert.NotContains(t, w.src.asked(), access.Key{Plugin: "globex", Connection: "c-" + globexEnv})
			})
		}
	}
}

func TestLinkedConnectionsUseTheAccessBoundsAndNeverDisplaceTheHost(t *testing.T) {
	resources := []linktest.Resource{gadget()}
	for i := range access.MaxConnections {
		name := fmt.Sprintf("filler-%02d", i)
		filler := widget(name, name, false, false)
		filler.Environment = name
		filler.Keys = []linktest.Key{keyOf(serialKind, name, "")}
		resources = append(resources, filler)
	}
	last := widget("last", "last", false, false)
	last.Environment = "zz-last"
	host := widget("host", "host-record", false, false)
	host.Plugin, host.Environment = access.HostPlugin, "host-env"
	resources = append(resources, last, host)
	for _, leaveRoom := range []bool{false, true} {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1, access.WithRecording(func(_, connection string) bool {
			return !leaveRoom || (connection != "c-filler-00" && connection != "c-filler-01")
		}))
		answer, err := w.read(invocation.NewScope(invocation.KindHost), "gadget", NeighbourhoodRequest{Down: 1})
		require.NoError(t, err)
		assert.Contains(t, answerJSON(t, answer), "host-record")
		assert.Equal(t, leaveRoom, strings.Contains(answerJSON(t, answer), "zz-last"))
	}
}

func TestLinkedPopulationRequiresListedScopeAndType(t *testing.T) {
	for _, live := range []bool{true, false} {
		for _, refused := range []bool{true, false} {
			root, far := gadget(), widget("far", farName, true, false)
			root.Live, far.Scope = live, "hidden"
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1)
			near := accesstest.Observing("acme", "c-"+acmeEnv, w.envs[acmeEnv], root.Type)
			if live {
				near.Observed = nil
			}
			other := accesstest.Observing("globex", "c-"+globexEnv, w.envs[globexEnv], far.Type)
			other.Observed[0].Scopes = []string{scopeKeyOf("visible")}
			if refused {
				other.Observed = nil
				other.Unobserved = []access.Unobserved{{Type: far.Type, Reason: access.Refused}}
			}
			w.hub.policy = linkPolicy(accesstest.NewSources(near, other))
			answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1})
			require.NoError(t, err)
			assert.Len(t, answer.Nodes, 1)
			assert.NotContains(t, w.admitted, farName)
			if live {
				assert.Equal(t, []Dangling{{Kind: serialKind, Rule: usesSerialRule().Name, Count: 1}}, answer.Coverage.Dangling)
			} else {
				assert.Empty(t, answer.Coverage.Dangling, "recorded aggregates do not identify the references admitted by the hub")
			}
		}
	}
}

type stalledLinkCatalog struct {
	access.Sources
	calls int
}

func (s *stalledLinkCatalog) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	if plugin != "globex" {
		return s.Sources.Observe(ctx, plugin, connection)
	}
	s.calls++
	<-ctx.Done()
	return access.Observation{}, ctx.Err()
}

type stalledLinkBinding struct {
	LinkSource
	calls int
}

func (s *stalledLinkBinding) Binding(ctx context.Context, plugin, connection, typ string) (string, string, bool) {
	if plugin != "globex" {
		return s.LinkSource.Binding(ctx, plugin, connection, typ)
	}
	s.calls++
	<-ctx.Done()
	return "", "", false
}

func TestLinkedStallsSkipOnlyThatConnectionAndBackOff(t *testing.T) {
	for _, stall := range []string{"observe", "bind", "admit", "recorded admission"} {
		t.Run(stall, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				far := widget("far", farName, stall != "recorded admission" && stall != "observe", false)
				w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), far}, 1)
				source := &stalledLinkCatalog{Sources: accesstest.NewSources(accesstest.Observing("acme", "c-"+acmeEnv, w.envs[acmeEnv], "gadgets"))}
				binding := &stalledLinkBinding{LinkSource: w.src}
				admissions := 0
				switch stall {
				case "observe":
					w.hub.policy = linkPolicy(source)
					w.hub.links = binding
				case "bind":
					w.hub.links = binding
				default:
					w.hub.admit = func(ctx context.Context, operation string, location access.Location) error {
						if location.PluginID == "globex" {
							admissions++
							<-ctx.Done()
							return ctx.Err()
						}
						return w.admit(ctx, operation, location)
					}
				}
				for range 2 {
					root := w.byID("gadget")
					principal, ctx := w.caller(invocation.NewScope(invocation.KindWindow), root)
					ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
					answer, err := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: w.target(root), Down: 1}, WithPerson(), WithStubs())
					cancel()
					require.NoError(t, err)
					assert.Len(t, answer.Nodes, 1)
					assert.Equal(t, []Skipped{{Plugin: "globex", Connection: "c-" + globexEnv, Reason: SkipNotObserved}}, answer.Coverage.Skipped)
					assert.True(t, answer.Coverage.Partial)
				}
				assert.Equal(t, 1, source.calls+binding.calls+admissions, "never probe a stalled connection again during its backoff")
			})
		})
	}
}

func TestLinkedDeclaredDescendantUsesTheCatalogDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root, far := gadget(), widget("far", farName, false, false)
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far}, 1)
		pop := graphhistory.Population{Environment: w.envs[globexEnv], Type: far.Type}
		child := graphhistory.Ref{Environment: pop.Environment, Type: pop.Type, Name: "child"}
		require.NoError(t, w.ref.BeginSnapshot(pop))
		require.NoError(t, w.ref.SnapshotPart(pop, []graphhistory.Upsert{
			{Name: farName, Keys: w.keysOf(&far), EdgeOrigins: []string{"declared"}, Edges: []graphhistory.Edge{
				{Relationship: "uses", Sense: graphhistory.SenseForward, Target: child, Origin: "declared"},
			}},
			{Name: child.Name},
		}))
		require.NoError(t, w.ref.EndSnapshot(pop, true))
		var probes []string
		w.hub.admit = func(ctx context.Context, operation string, location access.Location) error {
			if location.PluginID == "globex" {
				id := location.Reference.Address.ID
				probes = append(probes, id)
				if id == child.Name {
					<-ctx.Done()
					return ctx.Err()
				}
			}
			return w.admit(ctx, operation, location)
		}
		principal, ctx := w.caller(invocation.NewScope(invocation.KindWindow), &root)
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		answer, err := w.hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: w.target(&root), Down: 2})
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
		assert.Equal(t, []string{farName, child.Name}, probes, "each node is admitted once, even after the catalog stalls")
		assert.NotContains(t, answerJSON(t, answer), child.Name)
		assert.Equal(t, []Skipped{{Plugin: "globex", Connection: "c-" + globexEnv, Reason: SkipNotObserved}}, answer.Coverage.Skipped)
		assert.True(t, answer.Coverage.Partial)
	})
}

func TestLinkedStubLookupListsANamedStallOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false)}, 1)
		source := &stalledLinkCatalog{Sources: accesstest.NewSources(
			accesstest.Observing("acme", "c-"+acmeEnv, w.envs[acmeEnv], "gadgets"),
			accesstest.Observing("globex", "c-"+globexEnv, w.envs[globexEnv], "widgets"),
		)}
		w.hub.policy = linkPolicy(source)
		extra := WithTargets(invocation.Target{Provider: "globex", Connection: "c-" + globexEnv})
		for range 2 {
			answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1}, extra, WithStubs())
			require.NoError(t, err)
			assert.Equal(t, []Skipped{{Plugin: "globex", Connection: "c-" + globexEnv, Reason: SkipNotObserved}}, answer.Coverage.Skipped)
			assert.True(t, answer.Coverage.Partial)
			assert.Len(t, answer.Nodes, 1)
		}
		assert.Equal(t, 1, source.calls)
	})
}

func TestLinkedRecordedMarksDoNotDiscloseRefusals(t *testing.T) {
	root := gadget()
	root.Keys = append(root.Keys, keyOf(serialKind, "missing", "uses"), keyOf(serialKind, "another", "uses"))
	hidden := widget("hidden", hiddenName, false, true)
	hidden.Keys = []linktest.Key{keyOf(serialKind, "another", "")}
	for _, holders := range []int{0, graphhistory.MaxLinksPerReference + 1} {
		resources := []linktest.Resource{root}
		for i := range holders {
			name := fmt.Sprintf("visible-%02d", i)
			resources = append(resources, widget(name, name, false, false))
		}
		read := func(world []linktest.Resource) Neighbourhood {
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, world, 1)
			answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1})
			require.NoError(t, err)
			assert.Empty(t, answer.Coverage.Dangling, "the history's count cannot be attributed to visible references")
			return answer
		}
		without, with := read(resources), read(append(resources, hidden))
		assert.Equal(t, answerJSON(t, without), answerJSON(t, with))
	}
}

func TestLinkedCoverageWithholdsUnverifiedDroppedTotals(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false)}, 1)
	limits := links.DefaultLimits()
	limits.ConnectionResources = 1
	w.src.Index = links.New(limits)
	t.Cleanup(w.src.Close)
	w.feed()
	read := func() string {
		answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1})
		require.NoError(t, err)
		return answerJSON(t, answer)
	}
	before := read()
	w.resources = append(w.resources, widget("hidden", hiddenName, true, true))
	w.denied["widgets/"+hiddenName] = true
	w.src.left[access.Key{Plugin: "globex", Connection: "c-" + globexEnv}] = []KeyLeft{{Kind: serialKind, Reason: "unresolved", Count: 1}}
	w.feed()
	state, _ := w.src.State("globex", "c-"+globexEnv, "widgets")
	require.Equal(t, 1, state.Dropped)
	assert.Equal(t, before, read())
}

func TestLinkedReadRelistsOnlyConnectionsWhoseKeysItUsed(t *testing.T) {
	unrelated := widget("unrelated", "unrelated", true, false)
	unrelated.Plugin, unrelated.Environment = "elsewhere", "other"
	unrelated.Keys = []linktest.Key{keyOf(serialKind, "different", "")}
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, false), unrelated}, 1)
	_, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1}, WithPerson())
	require.NoError(t, err)
	assert.ElementsMatch(t, []access.Key{{Plugin: "acme", Connection: "c-" + acmeEnv}, {Plugin: "globex", Connection: "c-" + globexEnv}}, w.src.asked())
}

func TestLinkedStubsFitInsideTheNodeLimit(t *testing.T) {
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, true, true)}, 1)
	answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1, MaxNodes: 1}, WithStubs())
	require.NoError(t, err)
	assert.Len(t, answer.Nodes, 1)
	assert.Empty(t, answer.Edges)
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseNodes}}, answer.Truncation)
}

func TestLinkedRecordedRefusalDoesNotMarkTheAnswer(t *testing.T) {
	resources := []linktest.Resource{gadget(), widget("hidden", "000-hidden", false, true)}
	for i := range graphhistory.MaxLinksPerReference {
		name := fmt.Sprintf("visible-%d", i)
		resources = append(resources, widget(name, name, false, false))
	}
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
	answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1})
	require.NoError(t, err)
	assert.NotContains(t, answerJSON(t, answer), "000-hidden")
	assert.Empty(t, answer.LinkCuts)
	assert.False(t, answer.Truncation.Truncated)
	assert.Len(t, answer.Edges, graphhistory.MaxLinksPerReference-1)
}

func TestLinkedMixedHoldersShareOneCap(t *testing.T) {
	resources := []linktest.Resource{gadget()}
	for i := range graphhistory.MaxLinksPerReference {
		name := fmt.Sprintf("visible-%d", i)
		recorded, live := widget(name, name, false, false), widget("live-"+name, "live-"+name, true, false)
		live.Type = "live-widgets"
		resources = append(resources, recorded, live)
	}
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, resources, 1)
	answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1})
	require.NoError(t, err)
	assert.Len(t, answer.Edges, graphhistory.MaxLinksPerReference)
	assert.Equal(t, []LinkCut{{Rule: usesSerialRule().Name, Count: graphhistory.MaxLinksPerReference}}, answer.LinkCuts)
}

func TestLinkedPairCapsTheUnionOfPrimaryValues(t *testing.T) {
	rule := linktest.Rule{Name: "matches", Join: linktest.RulePair, Kind: serialKind, With: hostKind, Relationship: "same_resource", Sense: linktest.SenseSymmetric, Strength: sdklink.Strong}
	root := gadget()
	root.Keys = []linktest.Key{keyOf(serialKind, "first", ""), keyOf(serialKind, "second", ""), keyOf(hostKind, sharedKey, "")}
	resources := []linktest.Resource{root}
	for i := range 2 * graphhistory.MaxLinksPerReference {
		name := fmt.Sprintf("visible-%02d", i)
		far := widget(name, name, true, false)
		far.Keys = []linktest.Key{root.Keys[i%2], root.Keys[2]}
		if i == 0 {
			far.Keys = root.Keys
		}
		resources = append(resources, far)
	}
	w := newHubWorld(t, []linktest.Rule{rule}, nil, resources, 1)
	answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1})
	require.NoError(t, err)
	require.Len(t, answer.Edges, graphhistory.MaxLinksPerReference)
	assert.Equal(t, "visible-07", answer.Nodes[graphhistory.MaxLinksPerReference].Resource.Reference.Address.ID)
	assert.Equal(t, []LinkCut{{Rule: rule.Name, Count: graphhistory.MaxLinksPerReference}}, answer.LinkCuts)
}

func TestLinkedBeyondDoesNotHideAnotherValuesLiveResolution(t *testing.T) {
	root := gadget()
	root.Keys = append(root.Keys, keyOf(serialKind, "live", "uses"))
	far := widget("far", farName, true, false)
	far.Type, far.Keys = "live-widgets", []linktest.Key{keyOf(serialKind, "live", "")}
	outside := widget("hidden", hiddenName, false, false)
	outside.Scope = "hidden"
	w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{root, far, outside}, 1)
	other := accesstest.Observing("globex", "c-"+globexEnv, w.envs[globexEnv], outside.Type)
	other.Observed[0].Scopes = []string{scopeKeyOf("visible")}
	w.hub.policy = linkPolicy(accesstest.NewSources(accesstest.Observing("acme", "c-"+acmeEnv, w.envs[acmeEnv], root.Type), other))
	answer, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Down: 1}, WithStubs())
	require.NoError(t, err)
	assert.Len(t, answer.Edges, 2)
	assert.Empty(t, answer.Coverage.Dangling)
}

// linkLiar answers a neighbourhood as the history does and then changes the answer.
type linkLiar struct {
	Reader
	mutate func(*graphhistory.NeighbourhoodResult)
}

func (l linkLiar) Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	out, err := l.Reader.Neighbourhood(ctx, query)
	if err == nil {
		l.mutate(&out)
	}
	return out, err
}

// TestAHistoryThatLiesAboutLinksIsRefused: what the history returns of the links that keys make must be what the rules in force say, within what the caller may read, and only what was asked.
func TestAHistoryThatLiesAboutLinksIsRefused(t *testing.T) {
	farRef := func(w *hubWorld) graphhistory.Ref {
		return graphhistory.Ref{Environment: w.envs[globexEnv], Type: "widgets", Scope: "", Name: farName}
	}
	cases := []struct {
		name   string
		mode   LinkMode
		mutate func(w *hubWorld, out *graphhistory.NeighbourhoodResult)
	}{
		{"a link by a rule that is not in force", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.Links[0].Via.Rule = "a rule nobody wrote"
		}},
		{"a link by a kind that its rule does not join", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) { out.Links[0].Via.Kind = "acme.nothing" }},
		{"a link that is stronger than its rule", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.Links[0].Via.Strength = graphhistory.KeyWeak
		}},
		{"a link that reads the other way than its rule", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.Links[0].Sense = graphhistory.SenseInverse
		}},
		{"a conflict of a rule that joins no holders", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) { out.Links[0].Conflict = true }},
		{"a second key of a rule that has one key", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.Links[0].Via.With = &graphhistory.LinkKey{Kind: serialKind, Value: "x"}
		}},
		{"a link when none was asked for", LinksOff, func(_ *hubWorld, _ *graphhistory.NeighbourhoodResult) {}},
		{"a link to a resource outside the reach", "", func(w *hubWorld, out *graphhistory.NeighbourhoodResult) {
			stray := graphhistory.Ref{Environment: "ENV-NOBODY-READS", Type: "widgets", Scope: "", Name: "stray"}
			out.Nodes = append(out.Nodes, graphhistory.Node{Ref: stray, Depth: 1, State: graphhistory.NodeLive})
			out.Links = append(out.Links, graphhistory.Link{Source: out.Nodes[0].Ref, Target: stray, Relationship: "uses", Sense: graphhistory.SenseForward, Via: out.Links[0].Via})
			_ = farRef(w)
		}},
		{"cuts by a rule that is not in force", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.LinkCuts = []graphhistory.LinkCut{{Rule: "a rule nobody wrote", Count: 1}}
		}},
		{"dangling references of a rule that is not in force", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.Coverage.Dangling = []graphhistory.DanglingCount{{Rule: "a rule nobody wrote", Count: 1}}
		}},
		{"links beyond the reach that were not asked for", "", func(_ *hubWorld, out *graphhistory.NeighbourhoodResult) {
			out.Nodes[0].Beyond = []graphhistory.BeyondLink{{Kind: serialKind, Rule: "uses a serial", Strength: graphhistory.KeyStrong, Environment: "E", Type: "widgets"}}
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			w := newHubWorld(t, []linktest.Rule{usesSerialRule()}, nil, []linktest.Resource{gadget(), widget("far", farName, false, false)}, 1)
			if test.mode == LinksOff {
				// A key link in the answer of a read that follows none is one that no rule of this read makes.
				w.hub.reader = linkLiar{Reader: w.hub.reader, mutate: func(out *graphhistory.NeighbourhoodResult) {
					out.Links = append(out.Links, graphhistory.Link{Source: out.Nodes[0].Ref, Target: out.Nodes[0].Ref, Relationship: "uses", Sense: graphhistory.SenseForward,
						Via: &graphhistory.LinkVia{Kind: serialKind, Value: sharedKey, Rule: "uses a serial", Strength: graphhistory.KeyStrong}})
				}}
			} else {
				w.hub.reader = linkLiar{Reader: w.hub.reader, mutate: func(out *graphhistory.NeighbourhoodResult) { test.mutate(w, out) }}
			}

			_, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: test.mode}, WithPerson())
			if test.name == "links beyond the reach that were not asked for" {
				_, err = w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: test.mode})
			}

			requireClass(t, err, "INTERNAL")
			assert.NotContains(t, errText(err), sharedKey, "what a refusal says holds no value of a key")
		})
	}
}

// linkLies are the answers of a history that follows links and lies about them: each is a neighbourhood of the fixture's first pod, with a rule in force that joins a test kind, in which the
// history says something that the rules, the reach or the request do not allow. A link that the rules make is shown, so that the refusals are of the lie and of nothing else.
func linkLies() []lie {
	keyLink := func(_ *fixture, out *graphhistory.NeighbourhoodResult, change func(*graphhistory.Link)) {
		link := graphhistory.Link{
			Source: out.Nodes[0].Ref, Target: out.Nodes[1].Ref, Relationship: "uses", Sense: graphhistory.SenseForward, Label: "",
			Via: &graphhistory.LinkVia{Kind: serialKind, Value: sharedKey, Rule: "uses a serial", Strength: graphhistory.KeyStrong},
		}
		change(&link)
		out.Links = append(out.Links, link)
	}
	with := func(mutate func(*fixture, *graphhistory.NeighbourhoodResult)) func(*fixture, *liar) {
		return func(f *fixture, l *liar) {
			f.hub.links = &worldSource{Index: links.New(links.DefaultLimits()), rules: graphRules([]linktest.Rule{usesSerialRule()}), sensitive: nil, left: nil}
			l.neighbourhood = func(query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
				out, err := f.reader.Neighbourhood(context.Background(), query)
				if err == nil {
					mutate(f, &out)
				}
				return out, err
			}
		}
	}
	alter := func(change func(*graphhistory.Link)) func(*fixture, *liar) {
		return with(func(f *fixture, out *graphhistory.NeighbourhoodResult) { keyLink(f, out, change) })
	}
	askStubs := func(f *fixture) error {
		_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1}, WithStubs())
		return err
	}
	askOff := func(f *fixture) error {
		_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1, Links: LinksOff})
		return err
	}
	beyond := graphhistory.BeyondLink{Kind: serialKind, Rule: "uses a serial", Strength: graphhistory.KeyStrong, Environment: "E", Type: "widgets"}
	return []lie{
		{"a link that a rule in force makes", alter(func(*graphhistory.Link) {}), askNeighbourhood, showsAnswer},
		{"a link that keys made carrying edge facts", alter(func(l *graphhistory.Link) { l.Attributes = []byte(directMount) }), askNeighbourhood, internalFault},
		{"a link by a rule that is not in force", alter(func(l *graphhistory.Link) { l.Via.Rule = "a rule nobody wrote" }), askNeighbourhood, internalFault},
		{"a link by a kind that its rule does not join", alter(func(l *graphhistory.Link) { l.Via.Kind = "acme.nothing" }), askNeighbourhood, internalFault},
		{"a link that is stronger than its rule", alter(func(l *graphhistory.Link) { l.Via.Strength = graphhistory.KeyWeak }), askNeighbourhood, internalFault},
		{"a link that reads the other way than its rule", alter(func(l *graphhistory.Link) { l.Sense = graphhistory.SenseInverse }), askNeighbourhood, internalFault},
		{"a conflict of a rule that joins no holders", alter(func(l *graphhistory.Link) { l.Conflict = true }), askNeighbourhood, internalFault},
		{"a second key of a rule that has one key", alter(func(l *graphhistory.Link) { l.Via.With = &graphhistory.LinkKey{Kind: serialKind, Value: "x"} }), askNeighbourhood, internalFault},
		{"a link when the request follows none", alter(func(*graphhistory.Link) {}), askOff, internalFault},
		{"a link whose far end is outside the list", with(func(f *fixture, out *graphhistory.NeighbourhoodResult) {
			out.Nodes = append(out.Nodes, graphhistory.Node{Ref: outsideRef(f), Depth: 1, State: graphhistory.NodeLive})
			keyLink(f, out, func(l *graphhistory.Link) { l.Target = outsideRef(f) })
		}), askNeighbourhood, internalFault},
		{"cuts by a rule that is not in force", with(func(_ *fixture, out *graphhistory.NeighbourhoodResult) {
			out.LinkCuts = []graphhistory.LinkCut{{Rule: "a rule nobody wrote", Count: 1}}
		}), askNeighbourhood, internalFault},
		{"dangling references of a rule that is not in force", with(func(_ *fixture, out *graphhistory.NeighbourhoodResult) {
			out.Coverage.Dangling = []graphhistory.DanglingCount{{Rule: "a rule nobody wrote", Count: 1}}
		}), askNeighbourhood, internalFault},
		{"links beyond the reach that were not asked for", with(func(_ *fixture, out *graphhistory.NeighbourhoodResult) {
			out.Nodes[0].Beyond = []graphhistory.BeyondLink{beyond}
		}),
			askNeighbourhood, internalFault},
		{"a link beyond the reach that no rule in force makes", with(func(_ *fixture, out *graphhistory.NeighbourhoodResult) {
			unknown := beyond
			unknown.Rule = "a rule nobody wrote"
			out.Nodes[0].Beyond = []graphhistory.BeyondLink{unknown}
		}), askStubs, internalFault},
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return strings.ToLower(err.Error())
}

// The links of a neighbourhood as a window is sent them, pinned byte for byte, for a person's own window with weak links asked for: a link by a strong rule to a live end, the same by a weak
// rule marked as such, and a stub for a holder that the host's admission refuses. The runtime reads the same file as its hand-written types.
func TestTheLinksOfANeighbourhoodKeepTheirShape(t *testing.T) {
	record := linktest.Resource{ID: "record", Plugin: "initech", Environment: "initech-env", Type: "records", Name: "app", Keys: []linktest.Key{keyOf(hostKind, "app.example", "")}, Live: true}
	web := gadget()
	web.Keys = append(web.Keys, keyOf(hostKind, "app.example", "exposes"))
	w := newHubWorld(t, []linktest.Rule{usesSerialRule(), exposesHostRule()}, nil,
		[]linktest.Resource{web, widget("far", farName, true, false), widget("hidden", hiddenName, true, true), record}, 1)

	hood, err := w.read(invocation.NewScope(invocation.KindWindow), "gadget", NeighbourhoodRequest{Up: 1, Down: 1, Links: LinksAll}, WithPerson(), WithStubs())

	require.NoError(t, err)
	var indented strings.Builder
	encoded := answerJSON(t, hood)
	var value any
	require.NoError(t, json.Unmarshal([]byte(encoded), &value))
	pretty, err := json.MarshalIndent(value, "", "  ")
	require.NoError(t, err)
	indented.Write(pretty)
	requireGolden(t, "neighbourhoodLinks.json", indented.String())
}
