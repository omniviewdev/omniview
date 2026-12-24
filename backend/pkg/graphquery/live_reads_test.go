package graphquery

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestLiveCurrentReadsNeverAnswerAnInstant(t *testing.T) {
	for name, off := range recordingOff() {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			f.withLive(&scriptedLive{}, nil)
			off(f)
			from, to := f.set(), f.node()
			const then Instant = "1700000000000000"
			refuse := func(err error) {
				t.Helper()
				require.Error(t, err)
				assert.Equal(t, "UNAVAILABLE", codeOf(err))
				assert.Contains(t, err.Error(), from.Route.Connection)
			}
			_, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Name: "member", At: then})
			refuse(err)
			_, err = f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"workers"}}, At: then})
			refuse(err)
			_, err = f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: from, Types: []string{"workers"}, At: then})
			refuse(err)
			_, err = f.hub.Path(f.ctx, f.principal, PathRequest{From: from, To: to, Direction: PathAny, At: then})
			refuse(err)
			_, err = f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: from, To: to, At: then})
			refuse(err)
			_, err = f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: from, At: then})
			refuse(err)
			assert.Zero(t, f.reader.readCount())
		})
	}
}

type liveFinder struct {
	Live
	asked int
	out   Matches
}

func (l *liveFinder) Find(context.Context, LiveRequest, FindRequest) (Matches, error) {
	l.asked++
	return l.out, nil
}

func TestLiveFindDoesNotDiscloseAnUnaskedFactOrAnUnadmittedMember(t *testing.T) {
	f := newFixture(t, false)
	f.allow = nil
	row := liveNodeOf("workers", "one", 0)
	live := &liveFinder{out: Matches{Matches: []Match{{Resource: row.Resource, State: NodeLive, Attributes: json.RawMessage(`{"phase":"running","other":3}`)}}}}
	f.withLive(live, nil)
	find := FindRequest{Target: f.connection(), Type: "workers", Attributes: []string{"phase"}}
	out, err := f.hub.Find(f.ctx, f.principal, find)
	require.Error(t, err)
	assert.Equal(t, "INTERNAL", codeOf(err))
	assert.Empty(t, out.Matches)
	live.out.Matches[0].Attributes = json.RawMessage(`{"phase":"running"}`)
	f.denied["one"] = true
	out, err = f.hub.Find(f.ctx, f.principal, find)
	require.Error(t, err)
	assert.Equal(t, "FORBIDDEN", codeOf(err))
	assert.Empty(t, out.Matches)
	assert.Equal(t, 2, live.asked)
}

func TestLiveFindCountsKeepRefusalsAndNeverCountANarrowPopulation(t *testing.T) {
	f := newFixture(t, false)
	f.allow = nil
	f.unobserved = []access.Unobserved{{Type: "refused", Reason: access.Refused}, {Type: "pending", Reason: access.Pending}}
	live := &liveFinder{}
	f.withLive(live, nil)
	f.hub.wholePopulation = func(context.Context, string, access.Location) bool { return false }
	query := FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"workers", "refused", "pending"}}}
	out, err := f.hub.Find(f.ctx, f.principal, query)
	require.NoError(t, err)
	require.Len(t, out.Counts, 3)
	for i, reason := range []CountReason{CountNotCounted, CountRefused, CountPending} {
		assert.Equal(t, reason, out.Counts[i].Reason)
		assert.Nil(t, out.Counts[i].Count)
	}
	assert.True(t, out.Coverage.Partial)
	assert.Zero(t, live.asked)
}

func TestLiveCountDoesNotDeliverAfterItsPopulationGrantChanges(t *testing.T) {
	f := newFixture(t, false)
	f.allow = nil
	target := f.connection()
	live := &liveFinder{out: Matches{Counts: []CountRow{{
		Plugin: target.PluginID, Connection: target.Route.Connection, Type: "workers", Count: &Count{N: 3},
	}}}}
	f.withLive(live, nil)
	f.hub.wholePopulation = func(context.Context, string, access.Location) bool { return live.asked == 0 }
	out, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: target, Count: &FindCount{Types: []string{"workers"}}})
	require.Equal(t, "FORBIDDEN", codeOf(err))
	require.Empty(t, out.Counts)
}

func TestLiveCountDoesNotBorrowAnotherConnectionsScope(t *testing.T) {
	f := newFixture(t, false)
	f.gate.set(func(g *scriptedGate) { g.off = true })
	one := accesstest.Observing("p1", "first", f.env, "workers")
	two := accesstest.Observing("p1", "second", f.other, "workers")
	one.Observed[0].Scopes, two.Observed[0].Scopes = []string{"space=north"}, []string{"space=south"}
	live := &liveFinder{}
	hub, _ := New(Config{Reader: f.reader, Policy: access.New(accesstest.NewSources(one, two)), Admit: f.admit, WholePopulation: f.wholePopulation, Gate: f.gate, Report: f.reporter, Live: live})
	query := FindRequest{
		Target: Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: "first"}},
		Scope:  []resourcev2.ScopeEntry{{Dimension: "space", Value: "south"}}, Count: &FindCount{Types: []string{"workers"}},
	}
	out, err := hub.Find(f.ctx, f.principal, query)
	require.NoError(t, err)
	require.Len(t, out.Counts, 1)
	assert.Equal(t, CountNotCounted, out.Counts[0].Reason)
	_, err = hub.Find(f.ctx, f.principal, FindRequest{Target: query.Target, Type: "workers", Scope: query.Scope})
	require.Equal(t, "NOT_FOUND", codeOf(err), "the source must not be probed for an unlisted scope")
	_, err = hub.Find(f.ctx, f.principal, query, WithTargets(invocation.Target{Provider: "p1", Connection: "second"}))
	require.Error(t, err, "one live connection cannot answer a union read")
	assert.Zero(t, live.asked)
}

func TestLiveNeighbourhoodRequiresTheProjectedIncarnation(t *testing.T) {
	f := newFixture(t, false)
	f.allow = nil
	live := &scriptedLive{answer: ownedPods()}
	f.withLive(live, nil)
	query := NeighbourhoodRequest{Target: f.replicaSet(), Down: 1}
	recordable := strings.Repeat("t", MaxText)
	query.Target.Reference.Incarnation = &recordable
	out, err := f.hub.Neighbourhood(f.ctx, f.principal, query)
	require.Equal(t, "INTERNAL", codeOf(err), "the last recordable byte still matters")
	assert.Empty(t, out.Nodes)

	live.answer.Nodes[0].Resource.Reference.Incarnation = &recordable
	out, err = f.hub.Neighbourhood(f.ctx, f.principal, query)
	require.NoError(t, err)
	require.NotEmpty(t, out.Nodes)
	assert.Equal(t, &recordable, out.Nodes[0].Resource.Reference.Incarnation)

	native := recordable + "x"
	query.Target.Reference.Incarnation = &native
	out, err = f.hub.Neighbourhood(f.ctx, f.principal, query)
	require.Equal(t, "INTERNAL", codeOf(err), "a different token is not an omission")
	assert.Empty(t, out.Nodes)
}

type liveBatch struct {
	Live
	common, last json.RawMessage
}

func (l *liveBatch) Linked(_ context.Context, request LiveRequest, roots []resourcev2.ResourceReference, _ []string) (LiveLinked, error) {
	out := Linked{Roots: make([]LinkedRoot, len(roots))}
	out.Coverage.Unread = []Unread{{Connection: request.Target.Route.Connection, Type: "pending", Reason: UnreadPending}}
	for i := range roots {
		node := liveNodeOf("workers", "one", 1)
		node.Attributes = l.common
		if i == len(roots)-1 {
			node.Attributes = l.last
		}
		out.Roots[i] = LinkedRoot{Found: true, Count: Count{N: 1}, Nodes: []Node{node}, Edges: []Edge{{Target: 1, Type: "owns", Sense: SenseForward}}}
	}
	return LiveLinked{Linked: out, Keys: nil}, nil
}

func TestLiveLinkedChargesFinalSlotsAndHandles(t *testing.T) {
	f := newFixture(t, false)
	f.allow = nil
	facts := func(n int) json.RawMessage { return json.RawMessage(`{"phase":"` + strings.Repeat("x", n) + `"}`) }
	live := &liveBatch{common: facts(0), last: facts(0)}
	f.withLive(live, nil)
	const admitted = 40
	query := LinkedRequest{Target: f.connection(), Roots: make([]resourcev2.ResourceReference, MaxLinkedRoots), Types: []string{"workers"}, Attributes: []string{"phase"}}
	for i := range query.Roots {
		query.Roots[i] = *f.pod(strconv.Itoa(i)).Reference
		if i >= admitted {
			query.OmitRoot(i)
		}
	}

	// Measure the wire overhead independently, including the empty slots and the rebuilt page.
	out, err := f.hub.Linked(f.ctx, f.principal, query)
	require.NoError(t, err)
	require.Len(t, out.Roots, len(query.Roots))
	require.False(t, out.Roots[admitted].Found)
	space := MaxLiveResultBytes - len(mustJSON(t, out))
	last := space/admitted + space%admitted
	live.common, live.last = facts(space/admitted), facts(last)
	out, err = f.hub.Linked(f.ctx, f.principal, query)
	require.NoError(t, err)
	require.Len(t, mustJSON(t, out), MaxLiveResultBytes)

	// Plugins cannot request a live batch. Check the handle-bearing form at the
	// delivery boundary without changing which callers can make the request.
	c := &call{hub: f.hub, principal: invocation.ForPlugin(query.Target.PluginID).Principal()}
	node := &out.Roots[0].Nodes[0]
	node.Resource, err = c.shown(node.Resource)
	require.NoError(t, err)
	require.NotEmpty(t, node.Resource.Handle)
	require.Equal(t, "RESOURCE_LIMIT", codeOf(CheckLiveLinkedDelivery(&out, nil)))

	live.last = facts(last + 1)
	out, err = f.hub.Linked(f.ctx, f.principal, query)
	require.Equal(t, "RESOURCE_LIMIT", codeOf(err), "the admitted slots fit but the restored page is one byte over")
	assert.Empty(t, out.Roots)
}

func TestLiveNeighbourhoodRejectsFalseOrUnaskedCounts(t *testing.T) {
	f := newFixture(t, false)
	f.allow = nil
	answer := ownedPods()
	answer.Counts = &Counts{Total: &Count{N: 2}, ByRelationship: []RelationshipCount{{Type: "workers", Relationship: "owns", Direction: CountDown, Sense: SenseInverse, Count: Count{N: 1}}}}
	live := &scriptedLive{answer: answer}
	f.withLive(live, nil)
	for _, counts := range []bool{false, true} {
		out, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.set(), Down: 1, Counts: counts})
		require.Error(t, err)
		assert.Equal(t, "INTERNAL", codeOf(err))
		assert.Nil(t, out.Counts)
	}
}
