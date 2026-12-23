package graphquery

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// scriptedLive is a live walk that answers what a test scripts and keeps what it was asked.
type scriptedLive struct {
	Live
	mu       sync.Mutex
	requests []LiveRequest
	answer   LiveNeighbourhood
	err      error
}

func (l *scriptedLive) Neighbourhood(_ context.Context, request LiveRequest) (LiveNeighbourhood, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, request)
	return l.answer, l.err
}

func (l *scriptedLive) asked() []LiveRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]LiveRequest(nil), l.requests...)
}

type liveMiss struct {
	Live
	cuts []Cause
}

func (m liveMiss) Path(context.Context, LiveRequest, resourcev2.ResourceReference) (Path, error) {
	return Path{Page: Page{Truncation: Truncation{Truncated: len(m.cuts) > 0, Causes: m.cuts}}}, nil
}

func TestLiveExplainOnlyRulesOutPathsAfterSearchingTheRequestedHops(t *testing.T) {
	for _, tc := range []struct {
		cuts []Cause
		want ExplainReason
	}{
		{nil, ExplainUnrelated},
		{[]Cause{CauseDepth}, ExplainUnrelated},
		{[]Cause{CauseNodes}, ExplainNotRecorded},
		{[]Cause{CauseFanOut}, ExplainNotRecorded},
		{[]Cause{CauseDepth, CauseFanOut}, ExplainNotRecorded},
		{[]Cause{CauseScan}, ExplainNotRecorded},
	} {
		f := newFixture(t, false)
		f.allow = nil
		f.withLive(liveMiss{cuts: tc.cuts}, nil)
		out, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.set(), To: f.node()})
		require.NoError(t, err)
		assert.Equal(t, tc.want, out.Reason, "cuts: %v", tc.cuts)
		assert.Equal(t, len(tc.cuts) > 0, out.Truncation.Truncated)
	}
}

// scriptedHolders says which types hold what, and what it was asked.
type scriptedHolders struct {
	holders map[string][]string
	asked   []string
}

func (h *scriptedHolders) Holders(plugin, connection, resourceType string, relationships []string) []string {
	h.asked = append(h.asked, plugin+"/"+connection+"/"+resourceType+"/"+strings.Join(relationships, ","))
	return h.holders[resourceType]
}

// liveNodeOf is a node of a live answer, named for the connection c1 of the plugin kubernetes.
func liveNodeOf(typ, name string, depth int) Node {
	address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority:c1", Type: typ, Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: name}
	key, err := resourcev2.AddressKey(address)
	if err != nil {
		panic(err)
	}
	reference := resourcev2.ResourceReference{Address: address, Incarnation: nil}
	return Node{
		Resource: Resource{PluginID: "kubernetes", Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &reference, Part: nil}, AddressKey: key},
		Depth:    depth, State: NodeLive, Unresolved: false,
	}
}

// ownedPods is what a live walk of the connection answers for the replica set: its two pods, which hold the ownership.
func ownedPods() LiveNeighbourhood {
	return LiveNeighbourhood{
		Nodes:      []Node{liveNodeOf("replicasets", "rs-1", 0), liveNodeOf("pods", "web-0", 1), liveNodeOf("pods", "web-1", 1)},
		Edges:      []Edge{{Source: 0, Target: 1, Type: "owns", Label: "", Sense: SenseInverse}, {Source: 0, Target: 2, Type: "owns", Label: "", Sense: SenseInverse}},
		Truncation: Truncation{Truncated: false, Causes: nil}, Unread: nil,
	}
}

// withLive gives the hub of the fixture a live walk and a table of holders.
func (f *fixture) withLive(live Live, holders Holders) {
	f.hub, _ = New(Config{Reader: f.reader, Policy: access.New(f), Admit: f.admit, WholePopulation: f.wholePopulation, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter, Live: live, Holders: holders})
}

func (f *fixture) replicaSet() Target {
	target := f.pod("rs-1")
	target.Reference.Address.Type, target.Reference.Incarnation = "replicasets", nil
	return target
}

// recordingOff is every way that the history holds nothing of the connection of the fixture.
func recordingOff() map[string]func(*fixture) {
	return map[string]func(*fixture){
		"the person has the history off":            func(f *fixture) { f.gate.set(func(g *scriptedGate) { g.off = true }) },
		"recording is off for the connection":       func(f *fixture) { f.gate.set(func(g *scriptedGate) { g.disabled = true }) },
		"the connection observes none of its types": func(f *fixture) { f.allow = nil },
		"the connection observes nothing it plans yet": func(f *fixture) {
			f.allow, f.unobserved = nil, []access.Unobserved{{Type: "pods", Reason: access.Pending}}
		},
	}
}

func TestLiveRouteAnswersANeighbourhoodOfAConnectionTheHistoryHoldsNothingOf(t *testing.T) {
	for name, off := range recordingOff() {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			live := &scriptedLive{answer: ownedPods()}
			f.withLive(live, nil)
			off(f)

			hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 2, Relationships: []string{"owns"}})

			require.NoError(t, err)
			require.Len(t, hood.Nodes, 3)
			require.Len(t, hood.Edges, 2)
			for _, edge := range hood.Edges {
				assert.Equal(t, OriginLive, edge.Origin, "an edge the walk made says so")
				assert.Empty(t, edge.From)
				assert.Empty(t, edge.To)
				assert.Nil(t, edge.Via)
			}
			assert.False(t, hood.Coverage.Partial)
			assert.Empty(t, hood.Coverage.Skipped, "the connection was read, by the walk")
			assert.Empty(t, hood.Settled, "a walk is complete up to no instant: it knows the present only")
			assert.Zero(t, f.reader.readCount(), "the history is asked nothing of a connection it holds nothing of")
			asked := live.asked()
			require.Len(t, asked, 1)
			assert.Equal(t, OperationNeighbourhood, asked[0].Operation)
			assert.Equal(t, "c1", asked[0].Target.Route.Connection)
			assert.Equal(t, 1, asked[0].Up)
			assert.Equal(t, 2, asked[0].Down)
			assert.Equal(t, []string{"owns"}, asked[0].Relationships)
			assert.Equal(t, MaxNeighbourhoodNodes, asked[0].MaxNodes, "a request that names no bound takes the most a neighbourhood holds")
		})
	}
}

func TestLiveRouteTellsHistoricalReadsThatNothingIsRecordedForTheConnectionByName(t *testing.T) {
	for name, off := range recordingOff() {
		for read, call := range callsAs(context.Background(), newFixture(t, false), newFixture(t, false).principal) {
			// A read of populations names connections and none as its own: what it is told of a connection that records nothing is the reach's, and is not the name of one.
			switch read {
			case "info", "neighbourhood", "neighbourhoodCounts", "changesOfPopulations", "find", "findFiltered", "findCounts", "linked", "linkedResource", "path", "explain", "dependents":
				continue
			}
			t.Run(name+"/"+read, func(t *testing.T) {
				f := newFixture(t, false)
				live := &scriptedLive{answer: ownedPods()}
				f.withLive(live, nil)
				off(f)
				call = callsAs(f.ctx, f, f.principal)[read]

				err := call()

				require.Error(t, err)
				assert.Equal(t, "UNAVAILABLE", codeOf(err))
				assert.Contains(t, err.Error(), "c1", "the connection is named, so that a window that reads several says which")
				assert.Zero(t, f.reader.readCount())
				assert.Empty(t, live.asked(), "a live walk knows no history")
			})
		}
	}
}

func TestLiveRouteOfAnInstantIsNotRecordedAndIsNotWalked(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), At: "1700000000000000", Up: 1, Down: 1})

	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.Contains(t, err.Error(), "c1")
	assert.Equal(t, ReadNotRecorded, ReadReasonOf(err))
	assert.Empty(t, live.asked(), "a walk answers the present, and an instant is the history's")
}

func TestLiveRouteWithoutAWalkAnswersANeighbourhoodAsEveryOtherReadIsAnswered(t *testing.T) {
	f := newFixture(t, false)
	f.gate.set(func(g *scriptedGate) { g.off = true })

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})

	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.Contains(t, err.Error(), "c1")
}

func TestLiveRouteLeavesARecordedConnectionToTheHistory(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	f.withLive(live, nil)

	hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	require.NoError(t, err)
	assert.Empty(t, live.asked(), "a connection that reads from the history is not walked")
	for _, edge := range hood.Edges {
		assert.Equal(t, OriginStored, edge.Origin)
	}
}

func TestLiveRouteRefusesAConnectionTheCallerMayNotReadBeforeItWalksIt(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })
	other := f.replicaSet()
	other.Route.Connection = "c9"

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: other, Up: 1, Down: 1})

	assert.Equal(t, "UNAVAILABLE", codeOf(err), "a connection that is not open is not walked")
	assert.Empty(t, live.asked())
}

func TestLiveRouteFailsWhatTheWalkReturnsAgainstTheRequest(t *testing.T) {
	foreign := func(h *LiveNeighbourhood) { h.Nodes[1].Resource.Route.Connection = "c2" }
	cases := map[string]func(*LiveNeighbourhood){
		"a node of another connection":  foreign,
		"a node of another plugin":      func(h *LiveNeighbourhood) { h.Nodes[1].Resource.PluginID = "other" },
		"a key that is not the address": func(h *LiveNeighbourhood) { h.Nodes[1].Resource.AddressKey = "k" },
		"a first node that is not the resource": func(h *LiveNeighbourhood) {
			h.Nodes[0], h.Nodes[1] = h.Nodes[1], h.Nodes[0]
		},
		"a node deeper than asked":    func(h *LiveNeighbourhood) { h.Nodes[1].Depth = 5 },
		"a second node at depth zero": func(h *LiveNeighbourhood) { h.Nodes[1].Depth = 0 },
		"an edge to no node":          func(h *LiveNeighbourhood) { h.Edges[0].Target = 9 },
		"an edge of no sense":         func(h *LiveNeighbourhood) { h.Edges[0].Sense = "sideways" },
		"an edge of no relationship":  func(h *LiveNeighbourhood) { h.Edges[0].Type = "" },
		"a node that is historical":   func(h *LiveNeighbourhood) { h.Nodes[1].State = NodeHistorical },
		"no node at all":              func(h *LiveNeighbourhood) { h.Nodes = nil },
		"more nodes than were asked": func(h *LiveNeighbourhood) {
			h.Nodes = append(h.Nodes, liveNodeOf("pods", "web-2", 1), liveNodeOf("pods", "web-3", 1))
		},
		"a type read for another connection": func(h *LiveNeighbourhood) {
			h.Unread = []Unread{{Connection: "c2", Type: "pods", Reason: UnreadRefused}}
		},
		"a type read for no reason": func(h *LiveNeighbourhood) { h.Unread = []Unread{{Connection: "c1", Type: "pods", Reason: "because"}} },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			live := &scriptedLive{answer: ownedPods()}
			f.withLive(live, nil)
			f.gate.set(func(g *scriptedGate) { g.disabled = true })
			spoil(&live.answer)

			_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1, MaxNodes: 3})

			assert.Equal(t, "INTERNAL", codeOf(err))
		})
	}
}

func TestLiveRouteAdmitsEveryResourceOfTheAnswerAgain(t *testing.T) {
	f := newFixture(t, false)
	f.withLive(&scriptedLive{answer: ownedPods()}, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })
	f.denied["web-1"] = true

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})

	assert.Equal(t, "FORBIDDEN", codeOf(err), "a resource the host refuses fails the call, and is never shown")
	assert.Equal(t, []string{"rs-1", "web-0", "web-1"}, f.admitted[:3])
}

func TestLiveRouteSaysWhichTypesThePluginRefusedToList(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	live.answer.Unread = []Unread{{Connection: "c1", Type: "secrets", Reason: UnreadRefused}}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })

	hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})

	require.NoError(t, err)
	assert.True(t, hood.Coverage.Partial, "an answer that lacks what a refused type holds is a partial one")
	assert.Equal(t, []Unread{{Connection: "c1", Type: "secrets", Reason: UnreadRefused}}, hood.Coverage.Unread)
}

func TestLiveRouteTellsAFailureOfTheWalkInTheHostsWords(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{err: resourcev2.NewError("RESOURCE_LIMIT", "Graph population limit reached.")}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err), "what the host classed is told as it is")
	assert.False(t, apperror.IsBusy(err))

	live.err = fmt.Errorf("walk: %w", apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Graph retention is saturated.")))
	_, err = f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	assert.True(t, apperror.IsBusy(err), "a host that is busy says nothing of the connection")
	assert.Equal(t, ReadBusy, ReadReasonOf(err))

	live.err = ReadDeclarations.Wrap(resourcev2.NewError("TIMEOUT", "private provider detail"))
	_, err = f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
	assert.Equal(t, "TIMEOUT", codeOf(err))
	assert.Equal(t, ReadDeclarations, ReadReasonOf(err))
	assert.NotContains(t, err.Error(), "private provider detail")

	live.err = assert.AnError
	_, err = f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
	assert.Equal(t, "INTERNAL", codeOf(err), "and anything else is a failure whose text no window is shown")
	assert.NotContains(t, err.Error(), assert.AnError.Error())
	assert.Len(t, f.reporter.failed, 1)
}

// A connection whose catalog does not answer when the host is asked what it observes is skipped and said, and not waited for again: it is listed as not read just now, and the live
// graph, which would wait on the same plugin, is not asked for it, whichever way the history came to hold nothing of it.
func TestLiveRouteSkipsAConnectionWhoseObservationStalled(t *testing.T) {
	off := recordingOff()
	for _, name := range []string{"the person has the history off", "the connection observes none of its types"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			live := &scriptedLive{answer: ownedPods()}
			f.withLive(live, nil)
			off[name](f)
			f.stall = true
			ctx, cancel := context.WithTimeout(f.ctx, 3*time.Second)
			defer cancel()

			_, err := f.hub.Neighbourhood(ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
			require.Error(t, err, "a connection that stalled is not answered from the live graph")
			assert.Equal(t, "UNAVAILABLE", codeOf(err))
			assert.Contains(t, err.Error(), "The history of this kind is not being read just now.")
			assert.Equal(t, ReadObservationTimeout, ReadReasonOf(err))

			_, err = f.hub.Neighbourhood(ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
			require.Error(t, err, "nor is it while the host backs off from it")
			assert.Equal(t, ReadObservationTimeout, ReadReasonOf(err))
			assert.Equal(t, "UNAVAILABLE", codeOf(err))
			assert.Empty(t, live.asked())
		})
	}
}

// The walk is handed the admission of the call, so that it counts only the resources that the caller may be shown toward its bounds.
func TestLiveRouteHandsTheWalkTheAdmissionOfTheCall(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })
	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})
	require.NoError(t, err)
	require.Len(t, live.asked(), 1)
	admit := live.asked()[0].Admit
	require.NotNil(t, admit)

	f.denied["web-1"] = true

	require.Error(t, admit(f.ctx, *f.pod("web-1").Reference), "a resource that the hub would refuse is one the walk is told it may not count")
	require.NoError(t, admit(f.ctx, *f.pod("web-0").Reference))
}

func TestLiveRouteNeverTellsWhatAPluginSaidOfAFailure(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{err: resourcev2.NewError("UNAVAILABLE", "the credential token=abc123 was refused by https://private.example")}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})

	assert.Equal(t, "UNAVAILABLE", codeOf(err), "the class of the failure is told")
	assert.NotContains(t, err.Error(), "abc123", "and not what the plugin said of it")
	assert.NotContains(t, err.Error(), "private.example")
}

// A history that cannot be used because its file cannot is down, and is told so. It is not a connection that records nothing, and nothing is answered from the live graph in its place.
func TestLiveRouteIsNotTakenWhenTheHistoryIsDownForWantOfItsFile(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	f.hub, _ = New(Config{
		Reader: graphhistory.NewUnavailable(graphhistory.ReasonFile), Policy: access.New(f), Admit: f.admit, WholePopulation: f.wholePopulation, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter, Live: live,
	})

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})

	require.Error(t, err, "the live graph does not stand in for a history that is down")
	assert.Equal(t, "UNAVAILABLE", codeOf(err))
	assert.Contains(t, err.Error(), "Graph history is not available.")
	assert.Equal(t, ReadHistoryUnavailable, ReadReasonOf(err))
	assert.Empty(t, live.asked(), "an outage of the history is not answered from the live graph")
}

// A resource of a scope that the connection does not list is refused whether the history is on or not: what the connection lists is what a caller may name of it.
func TestLiveRouteKeepsTheRefusalOfAResourceOfAScopeTheConnectionDoesNotList(t *testing.T) {
	f := newFixture(t, false)
	live := &scriptedLive{answer: ownedPods()}
	f.allow = []graphhistory.Population{{Environment: f.env, Type: "replicasets", Scope: access.ScopeKey([]resourcev2.ScopeEntry{{Dimension: "namespace", Value: "other"}})}}
	f.withLive(live, nil)
	f.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 1, Down: 1})

	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(err))
	assert.Empty(t, live.asked(), "the live graph is not asked for what the connection does not list")
}

func TestARecordedNeighbourhoodNamesTheTypesThatCanHoldWhatItAsksAndAreNotRead(t *testing.T) {
	f := newFixture(t, false)
	f.unobserved = []access.Unobserved{{Type: "secrets", Reason: access.Refused}, {Type: "events", Reason: access.Pending}, {Type: "configmaps", Reason: access.Pending}}
	holders := &scriptedHolders{holders: map[string][]string{"replicasets": {"events", "pods", "secrets"}}}
	f.withLive(nil, holders)

	hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 0, Down: 1, Relationships: []string{"owns"}})

	require.NoError(t, err)
	assert.Equal(t, []Unread{{Connection: "c1", Type: "events", Reason: UnreadPending}, {Connection: "c1", Type: "secrets", Reason: UnreadRefused}}, hood.Coverage.Unread,
		"the types that can hold an owner edge into a replica set and that the connection does not read, each with why: pods are read, and configmaps cannot hold one")
	assert.True(t, hood.Coverage.Partial)
	assert.Equal(t, []string{"kubernetes/c1/replicasets/owns"}, holders.asked)
}

func TestARecordedNeighbourhoodSaysNothingOfTypesWhenAllAreRead(t *testing.T) {
	f := newFixture(t, false)
	f.withLive(nil, &scriptedHolders{holders: map[string][]string{"replicasets": {"pods"}}})

	hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.replicaSet(), Up: 0, Down: 1})

	require.NoError(t, err)
	assert.Empty(t, hood.Coverage.Unread)
	assert.False(t, hood.Coverage.Partial)
}
