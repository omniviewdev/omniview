package resource

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Signal the completion of both real snapshots before copying any frame to the Reference. No
// selector is involved: every edge here is read from the member that holds it.
type liveSnapshotBarrier struct {
	*ingestSink
	ends chan string
}

func (s *liveSnapshotBarrier) EndSnapshot(pop graphhistory.Population, complete bool) error {
	err := s.ingestSink.EndSnapshot(pop, complete)
	if err == nil && complete {
		s.ends <- pop.Type
	}
	return err
}

type liveReadPair struct {
	history, live *graphquery.Hub
	scope         *invocation.Scope
	boundary      *invocation.Boundary
	connection    graphquery.Target
	workers       resourcev2.ReadTarget
	pools         resourcev2.ReadTarget
}

func (p *liveReadPair) context(t testing.TB, operation string) context.Context {
	t.Helper()
	if p.boundary == nil {
		p.boundary = invocation.NewBoundary(nil)
	}
	ctx, err := p.boundary.Admit(p.scope.Context(t.Context()), operation, invocation.Target{Provider: "p1", Connection: p.connection.Route.Connection})
	require.NoError(t, err)
	return ctx
}

func (p *liveReadPair) target(read resourcev2.ReadTarget, id string) graphquery.Target {
	ref := sourceTestRecord(read, id, "").Reference
	return graphquery.Target{PluginID: "p1", Route: read.Route, Reference: &ref}
}

func liveReadFacts() []resourcev2.FactField {
	return []resourcev2.FactField{
		{Name: "phase", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackChanges},
		{Name: "rank", Kind: resourcev2.FactKindNumber, Track: resourcev2.FactTrackChanges},
		{Name: "private", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackNone},
		{Name: "recent", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackLatest},
	}
}

func liveWorker(open scriptedSourceOpen, id, phase string) resourcev2.SourceObservation {
	member := ingestObservationFacts(open, id, "uid-"+id, map[string]resourcev2.Value{"parent": parityString("pool")}, map[string]string{"team": "north", "internal": "hidden"}, map[string]resourcev2.FactValue{
		"phase": resourcev2.StringFact(phase), "rank": resourcev2.NumberFact(7), "private": resourcev2.StringFact("withheld"), "recent": resourcev2.StringFact("new"),
	})
	held := ingestLink(open, "pools", "owner")
	held.Facts = map[string]resourcev2.FactValue{"rank": resourcev2.NumberFact(3), "private": resourcev2.StringFact("withheld"), "recent": resourcev2.StringFact("not on an edge")}
	member.Derived.Links = []resourcev2.DerivedLink{held}
	return member
}

func newLiveReadPair(t *testing.T) liveReadPair {
	t.Helper()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	barrier := &liveSnapshotBarrier{ingestSink: rig.sink, ends: make(chan string, 2)}
	rig.ingest.sink = barrier
	base := rig.provider.currentCatalog()
	rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := base(ctx, request)
		catalog.Types[0].Type, catalog.Types[1].Type = "workers", "pools"
		for i := range catalog.Types {
			catalog.Types[i].Facts = liveReadFacts()
		}
		catalog.Types[0].Links = []string{resourcev2.LinkRelationOwns}
		catalog.Types[0].History = &resourcev2.HistoryPolicy{WithholdLabelValues: []string{"internal"}}
		return catalog, err
	})
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"workers": {ingestDeclared(resourcev2.RelUses, "pools", resourcev2.EdgeOutgoing, ingestFieldPath("parent"))}})
	rig.provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return liveCountPage("exact", "2"), nil
	}
	rig.ingest.connectionReady("p1", reachFull)
	workers, pools := rig.open(t, "workers"), rig.open(t, "pools")
	ingestSnapshot(pools, resourcev2.EnumerationExhausted, ingestObservation(pools, "pool", "uid-pool", nil, nil), ingestObservation(pools, "owner", "uid-owner", nil, nil))
	ingestSnapshot(workers, resourcev2.EnumerationExhausted, liveWorker(workers, "w2", "slow"), liveWorker(workers, "w1", "ready"))
	require.ElementsMatch(t, []string{"pools", "workers"}, []string{<-barrier.ends, <-barrier.ends})
	kit := graphhistorytest.NewReference()
	t.Cleanup(func() { assert.NoError(t, kit.Close(context.Background())) })
	environment := replayEnvironment(t, kit, rig)
	replayFrames(t, kit, environment, rig.sink.all())
	require.True(t, kit.Drain(5*time.Second))
	cfg := graphquery.Config{
		Reader: kit, Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", reachFull, environment, "workers", "pools"))),
		Admit: func(context.Context, string, access.Location) error { return nil }, WholePopulation: func(context.Context, string, access.Location) bool { return true },
		Gate: parityGate{}, Depth: func() int { return 2 }, Report: parityReporter{},
	}
	history, _ := graphquery.New(cfg)
	cfg.Gate, cfg.Live = graphQueryGate{settings: &historySettings{inactive: true}}, NewGraphLive(rig.ctrl, nil)
	live, _ := graphquery.New(cfg)
	return liveReadPair{history: history, live: live, scope: invocation.NewScope(invocation.KindWindow), connection: graphquery.Target{PluginID: "p1", Route: workers.request.Target.Route}, workers: workers.request.Target, pools: pools.request.Target}
}

func assertCurrentGraph(t *testing.T, recorded, live []graphquery.Node, stored, now []graphquery.Edge) {
	t.Helper()
	require.Len(t, live, len(recorded))
	for i := range recorded {
		assert.Equal(t, recorded[i].Resource.Reference.Address.ID, live[i].Resource.Reference.Address.ID)
		assert.Equal(t, recorded[i].Depth, live[i].Depth)
		assert.Equal(t, recorded[i].State, live[i].State)
		assert.Equal(t, recorded[i].Attributes, live[i].Attributes)
	}
	require.Len(t, now, len(stored))
	for i := range stored {
		want := stored[i]
		want.Origin, want.From, want.To = graphquery.OriginLive, "", ""
		assert.Equal(t, want, now[i])
	}
}

func TestGraphLiveParityOfCurrentReads(t *testing.T) {
	p := newLiveReadPair(t)
	caller := p.scope.Principal()
	pool, owner := p.target(p.pools, "pool"), p.target(p.pools, "owner")
	first, second := p.target(p.workers, "w1"), p.target(p.workers, "w2")
	t.Run("first hop counts are independent of the list and projection", func(t *testing.T) {
		ctx := p.context(t, graphquery.OperationNeighbourhood)
		query := graphquery.NeighbourhoodRequest{Target: owner, Down: 1, Attributes: []string{"phase", "private"}, Counts: true, CountBy: "phase", MaxNodes: 2}
		a, err := p.history.Neighbourhood(ctx, caller, query)
		require.NoError(t, err)
		b, err := p.live.Neighbourhood(ctx, caller, query)
		require.NoError(t, err)
		require.Len(t, b.Nodes, 2)
		require.Len(t, b.Edges, 1)
		assert.JSONEq(t, `{"phase":"ready"}`, string(b.Nodes[1].Attributes))
		assert.JSONEq(t, `{"rank":3}`, string(b.Edges[0].Attributes))
		assertCurrentGraph(t, a.Nodes, b.Nodes, a.Edges, b.Edges)
		require.Equal(t, a.Counts, b.Counts)
		require.Equal(t, &graphquery.Count{N: 2}, b.Counts.Total)
		assert.Len(t, b.Counts.ByAttribute, 2)
		assert.Equal(t, a.Truncation, b.Truncation)
	})
	t.Run("label name and sealed continuation", p.compareFind)
	t.Run("linked batch keeps missing and refused slots", func(t *testing.T) {
		ctx := p.context(t, graphquery.OperationLinked)
		absent := p.target(p.pools, "gone")
		query := graphquery.LinkedRequest{Target: p.connection, Roots: []resourcev2.ResourceReference{*owner.Reference, *absent.Reference, *pool.Reference}, Types: []string{"workers"}, PerRoot: 1, Attributes: []string{"phase"}}
		for range 2 {
			a, err := p.history.Linked(ctx, caller, query)
			require.NoError(t, err)
			b, err := p.live.Linked(ctx, caller, query)
			require.NoError(t, err)
			require.Len(t, b.Roots, 3)
			for i, root := range a.Roots {
				assert.Equal(t, root.Found, b.Roots[i].Found)
				assert.Equal(t, root.Count, b.Roots[i].Count)
				assertCurrentGraph(t, root.Nodes, b.Roots[i].Nodes, root.Edges, b.Roots[i].Edges)
			}
			require.Equal(t, graphquery.Count{N: 2}, b.Roots[0].Count)
			query.OmitRoot(2)
		}
		// A retired type in the first slot must not decide the authority of the entire batch.
		query.Roots[0].Address.Type = "retired"
		query.Roots[1] = *owner.Reference
		got, err := p.live.Linked(ctx, caller, query)
		require.NoError(t, err)
		require.Len(t, got.Roots, 3)
		assert.False(t, got.Roots[0].Found)
		assert.Equal(t, graphquery.Count{N: 2}, got.Roots[1].Count)
	})
	p.compareWalks(t, first, second, pool, owner)
}

func (p *liveReadPair) compareFind(t *testing.T) {
	caller := p.scope.Principal()
	ctx := p.context(t, graphquery.OperationFind)
	for i, query := range []graphquery.FindRequest{
		{Type: "workers", Prefix: "w", Limit: 1}, {Labels: map[string]string{"team": "north"}, Limit: 1}, {Name: "w1"}, {Type: "workers", Labels: map[string]string{"internal": "hidden"}},
	} {
		query.Target, query.Attributes = p.connection, []string{"phase", "private"}
		stored := query
		var names []string
		for {
			a, err := p.history.Find(ctx, caller, stored)
			require.NoError(t, err)
			b, err := p.live.Find(ctx, caller, query)
			require.NoError(t, err)
			require.Len(t, b.Matches, len(a.Matches))
			for j, row := range a.Matches {
				match := b.Matches[j]
				assert.Equal(t, row.Resource.Reference.Address.ID, match.Resource.Reference.Address.ID)
				assert.Equal(t, row.State, match.State)
				assert.Equal(t, row.Attributes, match.Attributes)
				names = append(names, match.Resource.Reference.Address.ID)
			}
			assert.Equal(t, a.Next != "", b.Next != "")
			if b.Next == "" {
				break
			}
			require.Len(t, names, 1)
			stored.Cursor, query.Cursor = a.Next, b.Next
			changed := query
			changed.Attributes = []string{"rank"}
			_, err = p.live.Find(ctx, caller, changed)
			require.Error(t, err)
		}
		assert.Equal(t, [][]string{{"w1", "w2"}, {"w1", "w2"}, {"w1"}, nil}[i], names)
	}
}

func (p *liveReadPair) compareWalks(t *testing.T, first, second, pool, owner graphquery.Target) {
	caller := p.scope.Principal()
	t.Run("shortest directed and mixed walks", func(t *testing.T) {
		ctx := p.context(t, graphquery.OperationPath)
		for _, query := range []graphquery.PathRequest{
			{From: owner, To: pool, Direction: graphquery.PathDown}, {From: first, To: second, Direction: graphquery.PathAny, Relationships: []string{"uses"}},
			{From: pool, To: first, Direction: graphquery.PathDown, Relationships: []string{"uses"}}, {From: first, To: first, Direction: graphquery.PathAny},
		} {
			a, err := p.history.Path(ctx, caller, query)
			require.NoError(t, err)
			b, err := p.live.Path(ctx, caller, query)
			require.NoError(t, err)
			require.Equal(t, a.Found, b.Found)
			assertCurrentGraph(t, a.Nodes, b.Nodes, a.Edges, b.Edges)
		}
		explanation, err := p.live.Explain(p.context(t, graphquery.OperationExplain), caller, graphquery.ExplainRequest{From: first, To: second, Hops: 2})
		require.NoError(t, err)
		assert.True(t, explanation.Related)
		assert.Len(t, explanation.Edges, 2)
	})
	t.Run("dependents and population counts", func(t *testing.T) {
		ctx := p.context(t, graphquery.OperationDependents)
		for _, target := range []graphquery.Target{pool, owner} {
			query := graphquery.DependentsRequest{Target: target, Depth: 2}
			a, err := p.history.Dependents(ctx, caller, query)
			require.NoError(t, err)
			b, err := p.live.Dependents(ctx, caller, query)
			require.NoError(t, err)
			assert.Equal(t, a.ByType, b.ByType)
			assert.Equal(t, a.Total, b.Total)
			assert.Equal(t, &graphquery.Count{N: 2}, b.Total)
		}
		ctx = p.context(t, graphquery.OperationFind)
		find := graphquery.FindRequest{Target: p.connection, Count: &graphquery.FindCount{Types: []string{"workers", "pools"}}}
		a, err := p.history.Find(ctx, caller, find)
		require.NoError(t, err)
		b, err := p.live.Find(ctx, caller, find)
		require.NoError(t, err)
		assert.Equal(t, a.Counts, b.Counts)
	})
}

func TestGraphLiveStatusWordAndRoleThroughWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		history := graphhistorytest.NewReference()
		t.Cleanup(func() { assert.NoError(t, history.Close(context.Background())) })
		rig := newCapPathRig(t, history)
		base := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := base(ctx, request)
			catalog.Types[0].Facts = []resourcev2.FactField{
				{Name: "status", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackLatest},
				{Name: "statusRole", Kind: resourcev2.FactKindString, Track: resourcev2.FactTrackChanges},
			}
			return catalog, err
		})
		rig.ingest.connectionReady("p1", "conn-1")
		nodes, pods := rig.session(t, "conn-1", "nodes"), rig.session(t, "conn-1", "pods")
		observe := func(revision, word, role string) resourcev2.SourceObservation {
			row := ingestPod(pods, "item", nil, map[string]resourcev2.FactValue{
				"status": resourcev2.StringFact(word), "statusRole": resourcev2.StringFact(role),
			})
			row.Record.SourceRevision = &revision
			return row
		}
		first := observe("1", "Queued", "progress")
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, first)
		synctest.Wait()

		scope, boundary := invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil)
		admission := NewGraphHistoryAdmission(rig.ingest.ValidateReference, scope, boundary, rig.settings, rig.ingest, rig.ingest.log)
		policy := access.New(rig.ingest)
		live := NewGraphLive(rig.ingest.ctrl, boundary)
		service := NewGraphQueryService(admission, NewGraphHub(history, admission, policy, live), policy, nil)
		window := newWatchWindow(1)
		ctx := context.WithValue(t.Context(), application.WindowKey, window)
		target := graphquery.Target{PluginID: "p1", Route: pods.request.Target.Route, Reference: &first.Record.Reference}
		query := graphquery.NeighbourhoodRequest{Target: target, Attributes: []string{"status", "statusRole"}}
		recorded := func() string {
			t.Helper()
			result, err := service.Neighbourhood(ctx, query)
			require.NoError(t, err)
			require.Len(t, result.Nodes, 1)
			return string(result.Nodes[0].Attributes)
		}
		watched, err := service.Watch(ctx, GraphWatchRequest{Load: "status", Changes: &graphquery.WatchChanges{Root: &graphquery.WatchRoot{Target: target}}})
		require.NoError(t, err)
		require.NotEmpty(t, watched.Cursor)

		// Wait for the source and ingest to settle before changing the role. The live
		// read proves the word arrived even though no history change was published.
		ingestChanged(pods, observe("2", "Retrying", "progress"))
		synctest.Wait()
		read, err := boundary.Admit(scope.Context(ctx), graphquery.OperationNeighbourhood, invocation.Target{Provider: "p1", Connection: target.Route.Connection})
		require.NoError(t, err)
		now, err := live.Neighbourhood(read, graphquery.LiveRequest{Operation: graphquery.OperationNeighbourhood, Target: target, Attributes: query.Attributes})
		require.NoError(t, err)
		require.Len(t, now.Nodes, 1)
		assert.JSONEq(t, `{"status":"Retrying","statusRole":"progress"}`, string(now.Nodes[0].Attributes))
		assert.JSONEq(t, `{"status":"Queued","statusRole":"progress"}`, recorded())
		assert.Empty(t, window.nudges())
		quiet, err := service.WatchNext(ctx, watched.Token, watched.Cursor)
		require.NoError(t, err)
		require.Nil(t, quiet.Reset)
		assert.Empty(t, quiet.Nodes)

		ingestChanged(pods, observe("3", "Retrying", "attention"))
		synctest.Wait()
		require.Equal(t, []graphquery.Nudge{{Token: watched.Token, Data: true}}, window.nudges())
		delta, err := service.WatchNext(ctx, watched.Token, quiet.Cursor)
		require.NoError(t, err)
		require.Nil(t, delta.Reset)
		require.Len(t, delta.Nodes, 1)
		assert.Equal(t, graphquery.ChangeModified, delta.Nodes[0].Kind)
		assert.Equal(t, "item", delta.Nodes[0].Resource.Reference.Address.ID)
		assert.Empty(t, delta.Edges)
		assert.JSONEq(t, `{"status":"Retrying","statusRole":"attention"}`, recorded())
	})
}

// A later round must still check the boundary that chose the edge. A walk of one moment ends there, and a lenient one goes on without the edge.
func TestGraphLiveCannotJoinAnOldEdgeWithANewerListing(t *testing.T) {
	for _, operation := range []string{graphquery.OperationPath, graphquery.OperationNeighbourhood, graphquery.OperationLinked} {
		t.Run(operation, func(t *testing.T) {
			set := liveTestSources(t, false)
			children := set.list(t, "children", 1)
			set.list(t, "owners", 2)
			target := set.target(set.workers, "member-00000")
			ctx := set.context(t, operation)
			walk, err := NewGraphLive(set.ctrl, nil).newWalk(ctx, graphquery.LiveRequest{
				Target: target, Operation: operation, Attributes: []string{"phase"}, Up: 1, Down: 1,
			})
			require.NoError(t, err)
			defer walk.close()
			root, err := nodeAt(target.Reference.Address)
			require.NoError(t, err)
			require.NoError(t, walk.expandLevel(ctx, []liveNode{root}, true, true))
			require.NotEmpty(t, walk.graph.steps(root.ref, 1, nil))
			require.Len(t, walk.populations, 1)
			set.changeChild(children, 0, true)
			set.waitChanged(walk.populations[0])
			require.NoError(t, walk.addTarget(ctx, "owners", nil, true))

			err = walk.load(ctx)

			if operation != graphquery.OperationPath {
				require.NoError(t, err)
				assert.True(t, walk.moved)
				assert.Empty(t, walk.graph.steps(root.ref, 1, nil), "the edge went with the member that held it")
				return
			}
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
			require.Equal(t, graphquery.ReadPopulationChanged, graphquery.ReadReasonOf(err))
		})
	}
}

// changeChild has the plugin say that a child was removed, or that it changed.
func (s *currentDataset) changeChild(children scriptedSourceOpen, id int, removed bool) {
	row := liveDatasetRow(children, "children", id)
	change := resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &row}
	if removed {
		change = resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &row.Record.Reference}
	}
	sourceSend(children.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{change}}})
}

func (s *currentDataset) waitChanged(population graphPopulation) {
	for s.ctrl.sources.graphPopulationCurrent(population) == nil {
		<-population.changed
	}
}

// linkedWhile asks for what is linked to two children, the second of which may not be there, and has the plugin say something before the round that lists the owners.
func (s *currentDataset) linkedWhile(t *testing.T, change func()) graphquery.LiveLinked {
	t.Helper()
	ctx, request := s.changing(t, graphquery.OperationLinked, change)
	request.Up, request.Down, request.MaxNodes, request.Attributes = 1, 1, 10, []string{"phase"}
	roots := []resourcev2.ResourceReference{*s.target(s.workers, "member-00000").Reference, *s.target(s.workers, "member-00001").Reference}
	out, err := NewGraphLive(s.ctrl, nil).Linked(ctx, request, roots, []string{"owners"})
	require.NoError(t, err)
	return out
}

// changing is a request about the first child during which the plugin says something: once the children were listed, when the walk first names an owner.
func (s *currentDataset) changing(t *testing.T, operation string, change func()) (context.Context, graphquery.LiveRequest) {
	t.Helper()
	ctx := s.context(t, operation)
	interest, err := s.ctrl.sources.acquire(ctx, "p1", s.workers, "ifSupported")
	require.NoError(t, err)
	t.Cleanup(func() { s.ctrl.sources.releaseInterest(interest) })
	require.NoError(t, s.ctrl.sources.attachReadInterest(interest))
	population, err := s.ctrl.sources.graphPopulation(ctx, interest, func(sourceMember) error { return nil })
	require.NoError(t, err)
	changed := false
	t.Cleanup(func() { assert.True(t, changed) })
	return ctx, graphquery.LiveRequest{
		Operation: operation, Target: s.target(s.workers, "member-00000"),
		Admit: func(_ context.Context, ref resourcev2.ResourceReference) error {
			if ref.Address.Type == "owners" && !changed {
				changed = true
				change()
				s.waitChanged(population)
			}
			return nil
		},
	}
}

// moveChild has the plugin say that the first child uses another owner.
func (s *currentDataset) moveChild(children scriptedSourceOpen, owner string) {
	row := liveDatasetRow(children, "children", 0)
	row.Record.Body.Map["other"] = parityString(owner)
	sourceSend(children.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &row}}}})
}

func addressesOf(nodes []graphquery.Node) []string {
	var names []string
	for i := range nodes {
		address := nodes[i].Resource.Reference.Address
		names = append(names, address.Type+"/"+address.ID)
	}
	return names
}

// The card of a resource with many neighbours is read while one of them changes. It is of the last round that was read, its facts too.
func TestGraphLiveNeighbourhoodAnswersFromItsLastRoundWhenAListingChanges(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*currentDataset, scriptedSourceOpen)
		want   []string
	}{
		"another version of the root": {func(s *currentDataset, children scriptedSourceOpen) { s.changeChild(children, 0, false) }, []string{"children/member-00000", "owners/member-00000", "owners/member-00001"}},
		"the root uses another":       {func(s *currentDataset, children scriptedSourceOpen) { s.moveChild(children, "member-00002") }, []string{"children/member-00000", "owners/member-00000", "owners/member-00002"}},
		"the root is gone":            {func(s *currentDataset, children scriptedSourceOpen) { s.changeChild(children, 0, true) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			set := liveTestSources(t, false)
			set.list(t, "owners", 3)
			children := set.list(t, "children", 2)
			ctx, request := set.changing(t, graphquery.OperationNeighbourhood, func() { c.change(set, children) })
			request.Up, request.Down, request.Attributes = 1, 1, []string{"phase"}

			out, err := NewGraphLive(set.ctrl, nil).Neighbourhood(ctx, request)

			if c.want == nil {
				require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, c.want, addressesOf(out.Nodes))
			assert.Len(t, out.Edges, len(c.want)-1)
			for i := range out.Nodes {
				assert.Equal(t, graphquery.NodeLive, out.Nodes[i].State)
				assert.Contains(t, string(out.Nodes[i].Attributes), "phase")
			}
		})
	}
}

// A root that others only point at declares nothing itself: it is listed for its facts alone. Gone by the last round, it is not answered as if it were there.
func TestGraphLiveNeighbourhoodOfARootThatOthersPointAtAndThatIsGoneIsNotFound(t *testing.T) {
	set := liveTestSources(t, false)
	owners := set.list(t, "owners", 2)
	set.list(t, "children", 2)
	ctx := set.context(t, graphquery.OperationNeighbourhood)
	root := set.target(set.pools, "member-00000")
	walk, err := NewGraphLive(set.ctrl, nil).newWalk(ctx, graphquery.LiveRequest{Operation: graphquery.OperationNeighbourhood, Target: root, Up: 1, Down: 1, Attributes: []string{"phase"}})
	require.NoError(t, err)
	defer walk.close()
	node, err := nodeAt(root.Reference.Address)
	require.NoError(t, err)
	require.NoError(t, walk.addTarget(ctx, "owners", nil, false))
	require.NoError(t, walk.load(ctx))
	require.NotNil(t, walk.observed[node.ref])
	gone := liveDatasetRow(owners, "owners", 0).Record.Reference
	sourceSend(owners.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &gone}}}})
	set.waitChanged(walk.populations[0])
	require.NoError(t, walk.levels(ctx, node, 1, 1))

	_, err = walk.answer(ctx, node)

	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
}

// What a resource links to beyond the first level is read of the one that the last round names, not only of the one that the first did.
func TestGraphLiveNeighbourhoodGoesOnFromAResourceThatAChangeBrought(t *testing.T) {
	set := liveTestSources(t, false)
	set.types = append(set.types, "rooms")
	set.provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		switch typ {
		case "children":
			return []resourcev2.RelationshipDescriptor{ingestDeclared(resourcev2.RelUses, "owners", resourcev2.EdgeOutgoing, ingestFieldPath("other"))}, nil
		case "owners":
			return []resourcev2.RelationshipDescriptor{ingestDeclared(resourcev2.RelUses, "rooms", resourcev2.EdgeOutgoing, ingestFieldPath("room"))}, nil
		}
		return nil, nil
	}
	set.listRows(t, "owners", 3, func(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
		row := liveDatasetRow(open, typ, id)
		row.Record.Body.Map["room"] = parityString(row.Record.Reference.Address.ID)
		return row
	})
	children := set.list(t, "children", 1)
	ctx, request := set.changing(t, graphquery.OperationNeighbourhood, func() { set.moveChild(children, "member-00002") })
	request.Down = 2

	out, err := NewGraphLive(set.ctrl, nil).Neighbourhood(ctx, request)

	require.NoError(t, err)
	assert.Equal(t, []string{"children/member-00000", "owners/member-00002", "rooms/member-00002"}, addressesOf(out.Nodes))
}

// Something always changes in a busy connection. An answer is of the last round that was read.
func TestGraphLiveLinkedAnswersFromItsLastRoundWhenAListingChanges(t *testing.T) {
	for name, c := range map[string]struct {
		listed      int
		change      func(*currentDataset, scriptedSourceOpen)
		first, last bool
	}{
		"another version of a child": {2, func(s *currentDataset, children scriptedSourceOpen) { s.changeChild(children, 0, false) }, true, true},
		"a child is gone":            {2, func(s *currentDataset, children scriptedSourceOpen) { s.changeChild(children, 0, true) }, false, true},
		// What it holds was not read: to answer it would say that it is linked to nothing.
		"a child came that was not there when the read began": {1, func(s *currentDataset, children scriptedSourceOpen) { s.changeChild(children, 1, false) }, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			set := liveTestSources(t, false)
			set.list(t, "owners", 2)
			children := set.list(t, "children", c.listed)

			out := set.linkedWhile(t, func() { c.change(set, children) })

			for i, found := range []bool{c.first, c.last} {
				assert.Equal(t, found, out.Roots[i].Found)
				assert.Equal(t, found, len(out.Roots[i].Edges) > 0)
			}
		})
	}
}

// A member of a type that declares no field and says its links itself can say none in its next version.
func TestGraphLiveLinkedDropsTheLinkThatAMemberNoLongerSays(t *testing.T) {
	set := liveTestSources(t, false)
	set.provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ == "children" {
			return nil, nil
		}
		return []resourcev2.RelationshipDescriptor{ingestDeclared(resourcev2.RelUses, "children", resourcev2.EdgeOutgoing, ingestFieldPath("favourite"))}, nil
	}
	set.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := set.catalog(ctx, request)
		catalog.Types[1].Links = []string{resourcev2.LinkRelationOwns}
		return catalog, err
	})
	set.list(t, "owners", 2)
	child := func(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
		row := liveDatasetRow(open, typ, id)
		row.Derived = &resourcev2.DerivedFacts{Links: []resourcev2.DerivedLink{{
			Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: "uid-member-00000",
			Target: resourcev2.ResourceReference{Address: set.target(set.pools, "member-00000").Reference.Address},
		}}}
		return row
	}
	children := set.listRows(t, "children", 2, child)

	out := set.linkedWhile(t, func() {
		row := child(children, "children", 0)
		row.Derived = nil
		sourceSend(children.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &row}}}})
	})

	assert.Empty(t, out.Roots[0].Edges)
	assert.Zero(t, out.Roots[0].Count.N)
	assert.NotEmpty(t, out.Roots[1].Edges)
}

func TestGraphLiveFindOmitsNamesThatCannotBeContinued(t *testing.T) {
	set := liveTestSources(t, false)
	set.listRows(t, "children", 3, func(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
		member := liveDatasetRow(open, typ, id)
		if id == 0 {
			member.Record.Reference.Address.ID = strings.Repeat("a", graphquery.MaxText+1)
		}
		return member
	})
	ctx := set.context(t, graphquery.OperationFind)
	query := graphquery.FindRequest{Target: set.connection, Type: "children", Limit: 1}
	for _, name := range []string{"member-00001", "member-00002"} {
		page, err := set.live.Find(ctx, set.scope.Principal(), query)
		require.NoError(t, err)
		require.Len(t, page.Matches, 1)
		assert.Equal(t, name, page.Matches[0].Resource.Reference.Address.ID)
		query.Cursor = page.Next
	}
	assert.Empty(t, query.Cursor)
}

func TestGraphLivePathAdmitsNamesBeforeCuttingAMember(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.listRows(t, "children", 1, func(open scriptedSourceOpen, _ string, _ int) resourcev2.SourceObservation {
		names := make([]resourcev2.Value, 0, maxGraphIngestEdges+2)
		for i := range maxGraphIngestEdges + 1 {
			names = append(names, parityString("hidden-"+strconv.Itoa(i)))
		}
		names = append(names, parityString("member-00001"))
		return ingestObservation(open, "member-00000", "uid", map[string]resourcev2.Value{"other": parityList(names...)}, nil)
	})
	from, to := set.target(set.workers, "member-00000"), set.target(set.pools, "member-00001")
	query := graphquery.LiveRequest{
		Operation: graphquery.OperationPath, Target: from, Down: 1, Relationships: []string{"uses"},
		Admit: func(_ context.Context, ref resourcev2.ResourceReference) error {
			if strings.HasPrefix(ref.Address.ID, "hidden-") {
				return access.ErrNotPermitted
			}
			return nil
		},
	}
	path, err := NewGraphLive(set.ctrl, nil).Path(set.context(t, graphquery.OperationPath), query, *to.Reference)
	require.NoError(t, err)
	assert.True(t, path.Found, "the one visible name sorts after more than a member's limit")
	assert.False(t, path.Truncation.Truncated, "denied names must not change even the cut flags")
}

func TestGraphLiveLinkedSharesDistinctReach(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.listRows(t, "children", 5100, func(open scriptedSourceOpen, _ string, id int) resourcev2.SourceObservation {
		return ingestObservation(open, "child-"+strconv.Itoa(id), "uid", map[string]resourcev2.Value{
			"parent": parityString("member-00000"), "other": parityString("member-00001"),
		}, nil)
	})
	one, two := set.target(set.pools, "member-00000"), set.target(set.pools, "member-00001")
	roots := []resourcev2.ResourceReference{*one.Reference, *two.Reference}
	out, err := set.live.Linked(set.context(t, graphquery.OperationLinked), set.scope.Principal(), graphquery.LinkedRequest{
		Target: set.connection, Roots: roots, Types: []string{"children"}, PerRoot: 1,
	})
	require.NoError(t, err)
	require.Len(t, out.Roots, 2)
	for _, row := range out.Roots {
		require.True(t, row.Found)
		require.Len(t, row.Nodes, 1)
		assert.Equal(t, graphquery.Count{N: 5100}, row.Count)
	}
	hood, err := set.live.Neighbourhood(set.context(t, graphquery.OperationNeighbourhood), set.scope.Principal(), graphquery.NeighbourhoodRequest{
		Target: one, Down: 1, Counts: true, CountBy: "phase", MaxNodes: 2,
	})
	require.NoError(t, err)
	require.NotNil(t, hood.Counts)
	assert.Equal(t, &graphquery.Count{N: graphquery.MaxTally, AtLeast: true}, hood.Counts.Total)
}

func TestGraphLiveLinkedChargesStepsBeforeRelationshipFiltering(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.listRows(t, "children", 5000, func(open scriptedSourceOpen, _ string, id int) resourcev2.SourceObservation {
		return ingestObservation(open, "child-"+strconv.Itoa(id), "uid", map[string]resourcev2.Value{
			"parent": parityString("member-00000"), "other": parityString("member-00000"),
		}, nil)
	})
	first := *set.target(set.pools, "member-00000").Reference
	isolated := *set.target(set.pools, "member-00001").Reference
	missing := *set.target(set.pools, "missing").Reference
	roots := slices.Repeat([]resourcev2.ResourceReference{first}, 10)
	roots = append(roots, isolated, missing, first)
	out, err := set.live.Linked(set.context(t, graphquery.OperationLinked), set.scope.Principal(), graphquery.LinkedRequest{
		Target: set.connection, Roots: roots, Types: []string{"children"}, Relationships: []string{"uses"}, PerRoot: 1,
	})
	require.NoError(t, err)
	require.Len(t, out.Roots, len(roots))
	for _, row := range out.Roots[:10] {
		assert.Equal(t, graphquery.Count{N: 5000}, row.Count)
	}
	for _, i := range []int{10, 12} {
		assert.True(t, out.Roots[i].Found)
		assert.Equal(t, graphquery.Count{AtLeast: true}, out.Roots[i].Count)
		assert.Empty(t, out.Roots[i].Nodes)
	}
	assert.False(t, out.Roots[11].Found)
	assert.Contains(t, out.Truncation.Causes, graphquery.CauseScan)
}

// A hub that joins keys lists what a key joins a root to after what the walk listed, and counts a resource once: the walk names the neighbours it counted and did not list, and no more of them.
func TestGraphLiveLinkedNamesTheNeighboursItCountedAndDidNotListOnlyToAHubThatJoinsKeys(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.listRows(t, "children", 1, func(open scriptedSourceOpen, _ string, _ int) resourcev2.SourceObservation {
		return ingestObservation(open, "child", "uid", map[string]resourcev2.Value{
			"parent": parityList(parityString("member-00000"), parityString("member-00001")),
		}, nil)
	})
	child := set.target(set.workers, "child")
	read := func(keys bool) graphquery.LiveLinked {
		out, err := NewGraphLive(set.ctrl, nil).Linked(set.context(t, graphquery.OperationLinked), graphquery.LiveRequest{
			Operation: graphquery.OperationLinked, Target: child, Up: 1, Down: 1, MaxNodes: 1, Keys: keys,
		}, []resourcev2.ResourceReference{*child.Reference}, []string{"owners"})
		require.NoError(t, err)
		return out
	}

	got := read(true)
	require.Len(t, got.Roots[0].Nodes, 1)
	require.Len(t, got.Rest, 1)
	assert.Equal(t, 0, got.Rest[0].Node)
	require.Len(t, got.Rest[0].AddressKeys, 1)
	listed := got.Roots[0].Nodes[0].Resource
	assert.Contains(t, listed.AddressKey, "member-00000")
	// The one that was not listed is named by the address key that it would be listed by.
	other := listed.Reference.Address
	other.ID = "member-00001"
	want, err := resourcev2.AddressKey(other)
	require.NoError(t, err)
	assert.Equal(t, []string{want}, got.Rest[0].AddressKeys)
	assert.Empty(t, read(false).Rest)
}

func TestGraphLiveLinkedRechecksUnlistedContributors(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.listRows(t, "children", 1, func(open scriptedSourceOpen, _ string, _ int) resourcev2.SourceObservation {
		return ingestObservation(open, "child", "uid", map[string]resourcev2.Value{
			"parent": parityList(parityString("member-00000"), parityString("member-00001")),
		}, nil)
	})
	child := set.target(set.workers, "child")
	revoked := false
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationLinked, Target: child, Up: 1, Down: 1, MaxNodes: 1, Attributes: []string{"phase"},
		Admit: func(_ context.Context, ref resourcev2.ResourceReference) error {
			// Reading the first neighbour's facts lists the owners after both names
			// have contributed to the count. Only the unlisted neighbour loses access.
			if ref.Address.Type == "owners" && ref.Incarnation != nil {
				revoked = true
			}
			if revoked && ref.Address.ID == "member-00001" {
				return access.ErrNotPermitted
			}
			return nil
		},
	}
	out, err := NewGraphLive(set.ctrl, nil).Linked(set.context(t, graphquery.OperationLinked), request,
		[]resourcev2.ResourceReference{*child.Reference}, []string{"owners"})
	require.True(t, revoked)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	assert.Empty(t, out.Roots)
}

func TestGraphLiveSelectorsShareAListingAcrossIdentityScopes(t *testing.T) {
	set := liveTestSources(t, false)
	set.types = append(set.types, "groups")
	set.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := set.catalog(ctx, request)
		catalog.Types[1].IdentityDimensions = ingestDimensions([]string{"space"})
		return catalog, err
	})
	set.provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ == "children" {
			return nil, nil
		}
		scope := "north"
		if typ == "groups" {
			scope = "south"
		}
		rule := paritySelector(resourcev2.RelSelects, "children", "selector", resourcev2.MethodLabelSelector)
		rule.TargetScope = []resourcev2.ScopeEntry{{Dimension: "space", Value: scope}}
		return []resourcev2.RelationshipDescriptor{rule}, nil
	}
	root := func(open scriptedSourceOpen, _ string, _ int) resourcev2.SourceObservation {
		return ingestObservation(open, "root", "uid", map[string]resourcev2.Value{
			"selector": parityObject(map[string]resourcev2.Value{"tier": parityString("worker")}),
		}, nil)
	}
	a := set.listRows(t, "owners", 1, root)
	b := set.listRows(t, "groups", 1, root)
	set.listRows(t, "children", 2, func(open scriptedSourceOpen, _ string, id int) resourcev2.SourceObservation {
		row := ingestObservation(open, "child", "uid", map[string]resourcev2.Value{}, map[string]string{"tier": "worker"})
		row.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "space", Value: []string{"north", "south"}[id]}}
		return row
	})
	rows, err := set.live.Linked(set.context(t, graphquery.OperationLinked), set.scope.Principal(), graphquery.LinkedRequest{
		Target: set.connection, Types: []string{"children"}, PerRoot: 1,
		Roots: []resourcev2.ResourceReference{*set.target(a.request.Target, "root").Reference, *set.target(b.request.Target, "root").Reference},
	})
	require.NoError(t, err)
	require.Len(t, rows.Roots, 2)
	for i, scope := range []string{"north", "south"} {
		row := rows.Roots[i]
		require.Equal(t, graphquery.Count{N: 1}, row.Count)
		require.Len(t, row.Nodes, 1)
		assert.Equal(t, scope, row.Nodes[0].Resource.Reference.Address.Scope[0].Value)
	}
}

func TestGraphLiveOnlyDemandsRelevantHolders(t *testing.T) {
	set := liveTestSources(t, false)
	// More holders than a walk could ever acquire. Each is a dependant in neither
	// direction: an owner uses it, not the other way round.
	for i := range maxGraphPopulations {
		set.types = append(set.types, "other-"+strconv.Itoa(i))
	}
	base := set.provider.GetRelationshipsFunc
	set.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if strings.HasPrefix(typ, "other-") {
			return []resourcev2.RelationshipDescriptor{ingestDeclared(resourcev2.RelUses, "owners", resourcev2.EdgeIncoming, ingestFieldPath("name"))}, nil
		}
		return base(ctx, route, typ)
	}
	set.list(t, "owners", 1)
	set.list(t, "children", 1)
	owner, missing := set.target(set.pools, "member-00000"), set.target(set.pools, "missing")
	principal := set.scope.Principal()
	rows, err := set.live.Linked(set.context(t, graphquery.OperationLinked), principal, graphquery.LinkedRequest{
		Target: set.connection, Roots: []resourcev2.ResourceReference{*owner.Reference}, Types: []string{"children"}, PerRoot: 1,
	})
	require.NoError(t, err)
	require.Len(t, rows.Roots, 1)
	assert.Equal(t, graphquery.Count{N: 1}, rows.Roots[0].Count)
	count, err := set.live.Dependents(set.context(t, graphquery.OperationDependents), principal, graphquery.DependentsRequest{Target: owner, Depth: 1})
	require.NoError(t, err)
	assert.Equal(t, &graphquery.Count{N: 1}, count.Total)
	_, err = set.live.Path(set.context(t, graphquery.OperationPath), principal, graphquery.PathRequest{From: missing, To: owner, Hops: 1, Direction: graphquery.PathDown})
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	_, err = set.live.Neighbourhood(set.context(t, graphquery.OperationNeighbourhood), principal,
		graphquery.NeighbourhoodRequest{Target: missing, Up: 1, Down: 1, Counts: true})
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
}

func TestGraphLiveFindSkipsNonListingTypes(t *testing.T) {
	set := liveTestSources(t, false)
	set.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := set.catalog(ctx, request)
		for i := range maxGraphPopulations {
			d := canonicalTestCatalog("p1", "details-"+strconv.Itoa(i)).Types[0]
			d.DefaultRepresentation = "native"
			d.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet}}
			catalog.Types = append(catalog.Types, d)
		}
		d := canonicalTestCatalog("p1", "no-default").Types[0]
		d.DefaultRepresentation = ""
		catalog.Types = append(catalog.Types, d)
		return catalog, err
	})
	set.list(t, "owners", 1)
	set.list(t, "children", 2)
	out, err := set.live.Find(set.context(t, graphquery.OperationFind), set.scope.Principal(), graphquery.FindRequest{Target: set.connection, Name: "member-00001"})
	require.NoError(t, err)
	require.Len(t, out.Matches, 1)
	require.Equal(t, "children", out.Matches[0].Resource.Reference.Address.Type)
	require.Len(t, out.Coverage.Unread, maxGraphPopulations+1)
	out, err = set.live.Find(set.context(t, graphquery.OperationFind), set.scope.Principal(), graphquery.FindRequest{Target: set.connection, Type: "no-default"})
	require.NoError(t, err)
	require.Len(t, out.Coverage.Unread, 1)
	assert.Equal(t, "no-default", out.Coverage.Unread[0].Type)
	assert.Equal(t, graphquery.UnreadPending, out.Coverage.Unread[0].Reason)
}

func TestGraphLiveFindCountsANonNativeScopeInEitherOrder(t *testing.T) {
	set := liveTestSources(t, false)
	set.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := set.catalog(ctx, request)
		catalog.Types[1].IdentityDimensions = ingestDimensions([]string{"region", "space"})
		return catalog, err
	})
	set.listRows(t, "children", 2, func(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
		row := liveDatasetRow(open, typ, id)
		row.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "region", Value: "n"}, {Dimension: "space", Value: []string{"a", "b"}[id]}}
		return row
	})
	scope := []resourcev2.ScopeEntry{{Dimension: "space", Value: "b"}, {Dimension: "region", Value: "n"}}
	ctx := set.context(t, graphquery.OperationFind)
	out, err := set.live.Find(ctx, set.scope.Principal(), graphquery.FindRequest{Target: set.connection, Type: "children", Scope: scope})
	require.NoError(t, err)
	require.Len(t, out.Matches, 1)
	assert.Equal(t, "member-00001", out.Matches[0].Resource.Reference.Address.ID)
	count := graphquery.FindRequest{Target: set.connection, Scope: scope, Count: &graphquery.FindCount{Types: []string{"children"}}}
	out, err = set.live.Find(ctx, set.scope.Principal(), count)
	require.NoError(t, err)
	require.Len(t, out.Counts, 1)
	assert.Equal(t, &graphquery.Count{N: 1}, out.Counts[0].Count)
	other := liveReadPair{scope: invocation.NewScope(invocation.KindWindow), boundary: set.boundary, connection: set.connection}
	out, err = set.live.Find(other.context(t, graphquery.OperationFind), other.scope.Principal(), count)
	require.NoError(t, err)
	require.Len(t, out.Counts, 1)
	assert.Nil(t, out.Counts[0].Count, "metadata for the whole population is not a count of this scope")
	assert.Equal(t, graphquery.CountPending, out.Counts[0].Reason)
}

func TestGraphLiveMetadataCountRechecksEarlierGrant(t *testing.T) {
	set := liveTestSources(t, false)
	revoked := false
	set.provider.EnumerateFunc = func(_ context.Context, query resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		revoked = query.Target.Type == "owners"
		return liveCountPage("exact", "1"), nil
	}
	set.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if revoked && target.ResourceType == "children" {
			return access.ErrNotPermitted
		}
		return nil
	}))
	out, err := NewGraphLive(set.ctrl, set.boundary).Find(set.context(t, graphquery.OperationFind), graphquery.LiveRequest{
		Target: set.connection, Operation: graphquery.OperationFind,
	}, graphquery.FindRequest{Target: set.connection, Count: &graphquery.FindCount{Types: []string{"children", "owners"}}})
	require.True(t, revoked)
	require.Error(t, err)
	require.Empty(t, out.Counts)
}

func TestGraphLiveLinkedChargesEscapedIncarnations(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 50)
	names := make([]resourcev2.Value, 50)
	roots := make([]resourcev2.ResourceReference, 50)
	for i := range names {
		id := fmt.Sprintf("member-%05d", i)
		roots[i] = *set.target(set.pools, id).Reference
		names[i] = parityString(id)
	}
	set.listRows(t, "children", 100, func(open scriptedSourceOpen, _ string, id int) resourcev2.SourceObservation {
		return ingestObservation(open, "child-"+strconv.Itoa(id), strings.Repeat("&", graphhistory.MaxNameBytes),
			map[string]resourcev2.Value{"parent": parityList(names...)}, nil)
	})
	out, err := set.live.Linked(set.context(t, graphquery.OperationLinked), set.scope.Principal(), graphquery.LinkedRequest{
		Target: set.connection, Roots: roots, Types: []string{"children"}, PerRoot: 100,
	})
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	assert.Empty(t, out.Roots)
}

func TestGraphLiveOmitsAnUnrecordableIncarnation(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 1)
	set.listRows(t, "children", 1, func(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
		row := liveDatasetRow(open, typ, id)
		token := strings.Repeat("t", 40<<10)
		row.Record.Reference.Incarnation = &token
		return row
	})
	out, err := set.live.Neighbourhood(set.context(t, graphquery.OperationNeighbourhood), set.scope.Principal(), graphquery.NeighbourhoodRequest{
		Target: set.target(set.pools, "member-00000"), Down: 1,
	})
	require.NoError(t, err)
	require.Len(t, out.Nodes, 2)
	assert.Nil(t, out.Nodes[1].Resource.Reference.Incarnation)
}

func TestGraphLiveChecksUnrecordableEndpointIncarnations(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	token := strings.Repeat("t", graphhistory.MaxNameBytes+1)
	set.listRows(t, "children", 1, func(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
		row := liveDatasetRow(open, typ, id)
		row.Record.Reference.Incarnation = &token
		return row
	})
	caller := set.scope.Principal()
	child, owner := set.target(set.workers, "member-00000"), set.target(set.pools, "member-00000")
	child.Reference.Incarnation = &token
	hood, err := set.live.Neighbourhood(set.context(t, graphquery.OperationNeighbourhood), caller, graphquery.NeighbourhoodRequest{Target: child, Up: 1})
	require.NoError(t, err)
	require.Len(t, hood.Nodes, 2)
	assert.Nil(t, hood.Nodes[0].Resource.Reference.Incarnation)

	path, err := set.live.Path(set.context(t, graphquery.OperationPath), caller, graphquery.PathRequest{From: owner, To: child, Direction: graphquery.PathDown})
	require.NoError(t, err)
	require.True(t, path.Found)
	require.Len(t, path.Nodes, 2)
	assert.Nil(t, path.Nodes[1].Resource.Reference.Incarnation)
	explanation, err := set.live.Explain(set.context(t, graphquery.OperationExplain), caller, graphquery.ExplainRequest{From: child, To: owner})
	require.NoError(t, err)
	require.True(t, explanation.Related)
	require.Len(t, explanation.Nodes, 2)
	assert.Nil(t, explanation.Nodes[0].Resource.Reference.Incarnation)

	// Even a change past the graph's text limit names a different native incarnation.
	replaced := token[:graphhistory.MaxNameBytes] + "x"
	child.Reference.Incarnation = &replaced
	hood, err = set.live.Neighbourhood(set.context(t, graphquery.OperationNeighbourhood), caller, graphquery.NeighbourhoodRequest{Target: child, Up: 1})
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	assert.Empty(t, hood.Nodes)
	path, err = set.live.Path(set.context(t, graphquery.OperationPath), caller, graphquery.PathRequest{From: owner, To: child, Direction: graphquery.PathDown})
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	assert.Empty(t, path.Nodes)
}

func liveCountPage(kind, n string) resourcev2.SourcePage {
	count := resourcev2.Count{Kind: kind}
	if n != "" {
		count.Value = &n
	}
	return resourcev2.SourcePage{Records: []resourcev2.Record{}, Count: count, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Consistency: resourcev2.ConsistencyBestEffort}
}

func TestGraphLiveMetadataCountsDoNotOpenSourcesOrFollowPages(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	var asked []string
	types := []string{"empty", "large", "refused", "pending", "approx", "unknown"}
	rig.provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", types[0])
		catalog.Types = nil
		for _, typ := range types[:len(types)-1] {
			descriptor := canonicalTestCatalog("p1", typ).Types[0]
			descriptor.DefaultRepresentation = "native"
			catalog.Types = append(catalog.Types, descriptor)
		}
		return catalog, nil
	})
	rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		assert.Nil(t, request.Cursor)
		assert.EqualValues(t, 1, request.PageSize)
		asked = append(asked, request.Target.Type)
		switch request.Target.Type {
		case "empty":
			return liveCountPage("exact", "0"), nil
		case "large":
			page := liveCountPage("exact", strconv.Itoa(graphquery.MaxCount+1))
			cursor := "do-not-read"
			page.NextCursor = &cursor
			return page, nil
		case "refused":
			return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "not a public message")
		case "approx":
			return liveCountPage("estimate", "90"), nil
		default:
			return liveCountPage("unknown", ""), nil
		}
	}
	p := liveReadPair{scope: invocation.NewScope(invocation.KindWindow), connection: graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: reachFull}}}
	hub, _ := graphquery.New(graphquery.Config{
		Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", reachFull, ""))), Gate: graphQueryGate{settings: &historySettings{inactive: true}},
		Admit: func(context.Context, string, access.Location) error { return nil }, WholePopulation: func(context.Context, string, access.Location) bool { return true },
		Report: parityReporter{}, Live: NewGraphLive(rig.ctrl, nil),
	})
	answer, err := hub.Find(p.context(t, graphquery.OperationFind), p.scope.Principal(), graphquery.FindRequest{Target: p.connection, Count: &graphquery.FindCount{Types: slices.Clone(types)}})
	require.NoError(t, err)
	require.Equal(t, types[:len(types)-1], asked)
	require.Len(t, answer.Counts, len(types))
	assert.Equal(t, &graphquery.Count{}, answer.Counts[0].Count)
	assert.Equal(t, &graphquery.Count{N: graphquery.MaxCount, AtLeast: true}, answer.Counts[1].Count)
	assert.Contains(t, answer.Truncation.Causes, graphquery.CauseScan)
	for i, why := range []graphquery.CountReason{graphquery.CountRefused, graphquery.CountPending, graphquery.CountPending, graphquery.CountNeverRecorded} {
		assert.Nil(t, answer.Counts[i+2].Count)
		assert.Equal(t, why, answer.Counts[i+2].Reason)
	}
	assert.Empty(t, rig.provider.opens)
}
