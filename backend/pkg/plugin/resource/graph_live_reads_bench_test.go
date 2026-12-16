package resource

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	liveSidebarTypes   = 20
	liveSidebarMembers = 500
	liveOwners         = 100
	liveChildren       = 9900
)

type currentDataset struct {
	liveReadPair
	ctrl       *controller
	events     *recordingEmitter
	provider   *demandOwnershipRelationshipProvider
	types      []string
	coldReads  atomic.Int32
	bestEffort bool
}

func liveTestSources(t testing.TB, sidebar bool) *currentDataset {
	t.Helper()
	set := &currentDataset{}
	set.ctrl, set.events = newTestControllerWithEmitter(t)
	set.scope = invocation.NewScope(invocation.KindWindow)
	set.connection = graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: reachFull}}
	set.provider = demandOwnershipTestProvider()
	set.types = []string{"owners", "children"}
	if sidebar {
		set.types = make([]string, liveSidebarTypes)
		for i := range set.types {
			set.types[i] = fmt.Sprintf("kind-%02d", i)
		}
	}
	engine := derived.NewEngine(derived.Options{})
	engine.Start()
	set.ctrl.SetDerived(engine)
	t.Cleanup(engine.Stop)
	set.provider.CatalogFunc = set.catalog
	set.provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ != "children" {
			return nil, nil
		}
		return []resourcev2.RelationshipDescriptor{
			ingestDeclared(resourcev2.RelOwns, "owners", resourcev2.EdgeIncoming, ingestFieldPath("parent")),
			ingestDeclared(resourcev2.RelUses, "owners", resourcev2.EdgeOutgoing, ingestFieldPath("other")),
		}, nil
	}
	set.provider.EnumerateFunc = set.metadata
	registerMockPlugin(set.ctrl, "p1", set.provider)
	set.boundary = invocation.NewBoundary(nil)
	admission := NewGraphHistoryAdmission(set.ctrl.validateBoundReference, nil, set.boundary, &historySettings{inactive: true}, nil, nil)
	set.live, _ = graphquery.New(graphquery.Config{
		Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", reachFull, ""))), Gate: graphQueryGate{settings: &historySettings{inactive: true}},
		Admit: admission.admitLocation, WholePopulation: admission.wholePopulation,
		Report: parityReporter{}, Live: NewGraphLive(set.ctrl, set.boundary), Depth: func() int { return 2 },
	})
	return set
}

func newCurrentDataset(t testing.TB, sidebar bool) *currentDataset {
	t.Helper()
	set := liveTestSources(t, sidebar)
	for _, typ := range set.types {
		members := liveSidebarMembers
		switch typ {
		case "owners":
			members = liveOwners
		case "children":
			members = liveChildren
		}
		set.list(t, typ, members)
	}
	return set
}

func (s *currentDataset) catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog := canonicalTestCatalog("p1", "")
	catalog.Types = nil
	for _, typ := range s.types {
		d := canonicalTestCatalog("p1", typ).Types[0]
		d.DefaultRepresentation, d.Environment, d.Facts = "native", ingestTestEnvironment("world"), liveReadFacts()
		continuity := resourcev2.ContinuityGapFree
		if s.bestEffort {
			continuity = resourcev2.ContinuityBestEffort
		}
		d.Capabilities = append(d.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: continuity})
		var scope resourcev2.QueryScope
		if len(s.types) == liveSidebarTypes {
			d.IdentityDimensions, d.QueryDimensions = ingestDimensions([]string{"space"}), ingestDimensions([]string{"space"})
			scope = resourcev2.QueryScope{{Dimension: "space", Match: resourcev2.ScopeAny}}
		}
		for i := range d.Capabilities {
			d.Capabilities[i].Scope = scope
		}
		catalog.Types = append(catalog.Types, d)
	}
	return catalog, nil
}

func (s *currentDataset) metadata(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	s.coldReads.Add(1)
	if request.Cursor != nil || request.PageSize != 1 || len(request.Target.Scope) != 1 {
		return resourcev2.SourcePage{}, resourcev2.NewError("INVALID_ARGUMENT", "Expected one bounded count request.")
	}
	if request.Target.Scope[0].Match == resourcev2.ScopeAny {
		return liveCountPage("exact", "500"), nil
	}
	return liveCountPage("exact", "250"), nil
}

func (s *currentDataset) list(t testing.TB, typ string, n int) scriptedSourceOpen {
	t.Helper()
	return s.listRows(t, typ, n, liveDatasetRow)
}

func (s *currentDataset) listRows(t testing.TB, typ string, n int, row func(scriptedSourceOpen, string, int) resourcev2.SourceObservation) scriptedSourceOpen {
	t.Helper()
	ctx := s.scope.Context(t.Context())
	query := resourcev2.QueryScope{}
	if len(s.types) == liveSidebarTypes {
		query = resourcev2.QueryScope{{Dimension: "space", Match: resourcev2.ScopeAny}}
	}
	target, err := s.ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{Route: s.connection.Route, Type: typ, Representation: "native", Scope: query})
	require.NoError(t, err)
	view, err := s.ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.ctrl.closeView(s.scope.Context(context.Background()), "p1", view.ViewID) })
	require.NoError(t, s.ctrl.syncView(ctx, "p1", view.ViewID))
	open := <-s.provider.opens
	require.Equal(t, typ, open.request.Target.Type)
	switch typ {
	case "owners":
		s.pools = open.request.Target
	case "children":
		s.workers = open.request.Target
	}
	for start := 0; start < n; start += 16 {
		batch := make([]resourcev2.SourceObservation, 0, 16)
		for id := start; id < min(n, start+16); id++ {
			batch = append(batch, row(open, typ, id))
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: batch}})
	}
	end := sourceBoundary(resourcev2.EnumerationExhausted)
	end.SnapshotEnd.Coverage.Consistency = resourcev2.ConsistencyPointInTime
	if !s.bestEffort {
		end.SnapshotEnd.Continuity = resourcev2.ContinuityGapFree
	}
	sourceSend(open.stream, end)
	s.waitForView(t, view.ViewID)
	return open
}

func liveDatasetRow(open scriptedSourceOpen, typ string, id int) resourcev2.SourceObservation {
	name := fmt.Sprintf("member-%05d", id)
	body := map[string]resourcev2.Value{"name": parityString(name)}
	if typ == "children" {
		body["parent"] = parityString(fmt.Sprintf("member-%05d", id%liveOwners))
		body["other"] = parityString(fmt.Sprintf("member-%05d", (id+1)%liveOwners))
	}
	phase := "ready"
	if id%3 == 0 {
		phase = "waiting"
	}
	member := ingestObservationFacts(open, name, "uid-"+name, body, nil, map[string]resourcev2.FactValue{"phase": resourcev2.StringFact(phase)})
	if typ != "children" && typ != "owners" {
		member.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "space", Value: []string{"north", "south"}[id%2]}}
	}
	return member
}

func (s *currentDataset) waitForView(t testing.TB, id string) {
	t.Helper()
	seen := 0
	for {
		s.events.mu.Lock()
		for ; seen < len(s.events.events); seen++ {
			e := s.events.events[seen]
			if e.Key == id && len(e.Data) == 1 {
				if view, ok := e.Data[0].(viewdata.Event); ok && view.Status != nil && (view.Kind == "snapshotEnd" || view.Status.State == "failed") {
					s.events.mu.Unlock()
					require.Equal(t, "following", view.Status.State)
					return
				}
			}
		}
		changed := s.events.changed
		s.events.mu.Unlock()
		select {
		case <-changed:
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
}

func (s *currentDataset) sidebar(scoped bool) graphquery.FindRequest {
	query := graphquery.FindRequest{Target: s.connection, Count: &graphquery.FindCount{Types: s.types}}
	if scoped {
		query.Scope = []resourcev2.ScopeEntry{{Dimension: "space", Value: "north"}}
	}
	return query
}

func TestGraphLiveSidebarCountsTwentyTypesInOneScopeAndAllScopes(t *testing.T) {
	set := newCurrentDataset(t, true)
	other := liveReadPair{scope: invocation.NewScope(invocation.KindWindow), boundary: set.boundary, connection: set.connection}
	for _, source := range []*liveReadPair{&set.liveReadPair, &other} {
		for _, scoped := range []bool{true, false} {
			before := set.coldReads.Load()
			got, err := set.live.Find(source.context(t, graphquery.OperationFind), source.scope.Principal(), set.sidebar(scoped))
			require.NoError(t, err)
			require.Len(t, got.Counts, liveSidebarTypes)
			expected := liveSidebarMembers
			if scoped {
				expected /= 2
			}
			for i, row := range got.Counts {
				require.Equal(t, set.types[i], row.Type)
				require.Equal(t, &graphquery.Count{N: expected}, row.Count, "%+v", row)
			}
			want := 0
			if source == &other {
				want = liveSidebarTypes
			}
			require.EqualValues(t, want, set.coldReads.Load()-before, "another window may not borrow the open sessions")
		}
	}
}

func BenchmarkGraphLiveSidebar10k(b *testing.B) {
	set := newCurrentDataset(b, true)
	other := liveReadPair{scope: invocation.NewScope(invocation.KindWindow), boundary: set.boundary, connection: set.connection}
	for _, source := range []*liveReadPair{&set.liveReadPair, &other} {
		for _, scoped := range []bool{true, false} {
			name := "Open"
			if source == &other {
				name = "Metadata"
			}
			if scoped {
				name += "/Scope"
			} else {
				name += "/All"
			}
			b.Run(name, func(b *testing.B) {
				ctx := source.context(b, graphquery.OperationFind)
				caller, query := source.scope.Principal(), set.sidebar(scoped)
				before := set.coldReads.Load()
				b.ReportAllocs()
				for b.Loop() {
					answer, err := set.live.Find(ctx, caller, query)
					if err != nil || len(answer.Counts) != liveSidebarTypes || answer.Counts[0].Count == nil {
						b.Fatalf("count failed: %v (%+v)", err, answer.Counts)
					}
				}
				b.ReportMetric(float64(set.coldReads.Load()-before)/float64(b.N), "lists/op")
			})
		}
	}
}

// BenchmarkGraphLiveSidebarWindows10k keeps three window callers busy on the
// same host. One owns the open sources. The other two must get independent
// metadata, even while the owner is reading. One op is one read per window;
// the percentiles are individual read latencies, not aggregate throughput.
func BenchmarkGraphLiveSidebarWindows10k(b *testing.B) {
	set := liveTestSources(b, true)
	const windows = 3
	var callers [windows]liveReadPair
	callers[0] = set.liveReadPair
	for i := 1; i < windows; i++ {
		callers[i] = liveReadPair{scope: invocation.NewScope(invocation.KindWindow), boundary: set.boundary, connection: set.connection}
	}
	listsByWindow := set.trackSidebarLists(callers[:])
	for _, typ := range set.types {
		set.list(b, typ, liveSidebarMembers)
	}
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	samples := make([]time.Duration, b.N*windows)
	before := set.coldReads.Load()
	for i := range callers {
		ctx := callers[i].context(b, graphquery.OperationFind)
		principal := callers[i].scope.Principal()
		queries := [2]graphquery.FindRequest{set.sidebar(false), set.sidebar(true)}
		ready.Add(1)
		done.Go(func() {
			ready.Done()
			<-start
			for j := range b.N {
				scope := (i + j) % 2
				begin := time.Now()
				answer, err := set.live.Find(ctx, principal, queries[scope])
				samples[i*b.N+j] = time.Since(begin)
				if err != nil || !set.sidebarCountsMatch(answer.Counts, liveSidebarMembers/(1+scope)) {
					b.Errorf("window %d: unexpected counts: %+v, error: %v", i, answer.Counts, err)
					return
				}
			}
		})
	}
	ready.Wait()
	b.ReportAllocs()
	b.ResetTimer()
	close(start)
	done.Wait()
	b.StopTimer()
	lists := int(set.coldReads.Load() - before)
	require.Equal(b, b.N*(windows-1)*liveSidebarTypes, lists)
	require.Zero(b, listsByWindow[0].Load())
	for i := 1; i < windows; i++ {
		require.EqualValues(b, b.N*liveSidebarTypes, listsByWindow[i].Load())
	}
	b.ReportMetric(float64(lists)/float64(b.N), "lists/op")
	slices.Sort(samples)
	b.ReportMetric(float64(graphBenchPercentile(samples, 0.95)), "p95-ns/read")
	b.ReportMetric(float64(graphBenchPercentile(samples, 0.99)), "p99-ns/read")
}

// A total alone could hide an owner fetching metadata while another window
// borrowed its open source. Attribute each list to its caller.
func (s *currentDataset) trackSidebarLists(callers []liveReadPair) []atomic.Int64 {
	lists := make([]atomic.Int64, len(callers))
	s.provider.EnumerateFunc = func(ctx context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		call, _ := invocation.FromContext(ctx)
		for i := range callers {
			if callers[i].scope.Principal().Owner() == call.Principal().Owner() {
				lists[i].Add(1)
				break
			}
		}
		return s.metadata(ctx, request)
	}
	return lists
}

func (s *currentDataset) sidebarCountsMatch(rows []graphquery.CountRow, want int) bool {
	if len(rows) != len(s.types) {
		return false
	}
	for i, row := range rows {
		if row.Type != s.types[i] || row.Count == nil || row.Count.AtLeast || row.Count.N != want {
			return false
		}
	}
	return true
}

func BenchmarkGraphLiveReads10k(b *testing.B) {
	set := newCurrentDataset(b, false)
	benchLiveNeighbourhood(b, set)
	benchLiveLists(b, set)
	benchLivePaths(b, set)
}

func benchLiveNeighbourhood(b *testing.B, set *currentDataset) {
	caller := set.scope.Principal()
	owner := set.target(set.pools, "member-00000")
	for _, projected := range []bool{false, true} {
		name := "Neighbourhood"
		query := graphquery.NeighbourhoodRequest{Target: owner, Up: 2, Down: 2}
		if projected {
			name = "AttributesCounts"
			query.Attributes, query.Counts, query.CountBy = []string{"phase"}, true, "phase"
		}
		b.Run(name, func(b *testing.B) {
			ctx := set.context(b, graphquery.OperationNeighbourhood)
			b.ReportAllocs()
			for b.Loop() {
				answer, err := set.live.Neighbourhood(ctx, caller, query)
				if err != nil || len(answer.Nodes) != 201 || projected && (answer.Counts.Total.N != 198 || len(answer.Counts.ByAttribute) != 2) {
					b.Fatalf("walk failed: %v (%d nodes, %+v)", err, len(answer.Nodes), answer.Counts)
				}
			}
		})
	}
}

func benchLiveLists(b *testing.B, set *currentDataset) {
	caller := set.scope.Principal()
	b.Run("Find", func(b *testing.B) {
		ctx := set.context(b, graphquery.OperationFind)
		query := graphquery.FindRequest{Target: set.connection, Type: "children", Prefix: "member-00", Attributes: []string{"phase"}}
		b.ReportAllocs()
		for b.Loop() {
			answer, err := set.live.Find(ctx, caller, query)
			if err != nil || len(answer.Matches) == 0 || answer.Next == "" {
				b.Fatalf("find failed: %v (%d matches)", err, len(answer.Matches))
			}
		}
	})
	b.Run("Linked50", func(b *testing.B) {
		ctx := set.context(b, graphquery.OperationLinked)
		query := graphquery.LinkedRequest{Target: set.connection, Types: []string{"children"}, Attributes: []string{"phase"}}
		for i := range graphquery.MaxLinkedRoots {
			query.Roots = append(query.Roots, *set.target(set.pools, fmt.Sprintf("member-%05d", i)).Reference)
		}
		b.ReportAllocs()
		for b.Loop() {
			answer, err := set.live.Linked(ctx, caller, query)
			if err != nil || len(answer.Roots) != len(query.Roots) || slices.ContainsFunc(answer.Roots, func(r graphquery.LinkedRoot) bool { return r.Count.N != 198 }) {
				b.Fatalf("linked failed: %v (%d roots)", err, len(answer.Roots))
			}
		}
	})
}

func benchLivePaths(b *testing.B, set *currentDataset) {
	caller := set.scope.Principal()
	owner := set.target(set.pools, "member-00000")
	b.Run("Path", func(b *testing.B) {
		ctx := set.context(b, graphquery.OperationPath)
		query := graphquery.PathRequest{From: owner, To: set.target(set.workers, "member-00000"), Direction: graphquery.PathDown, Hops: 1}
		b.ReportAllocs()
		for b.Loop() {
			answer, err := set.live.Path(ctx, caller, query)
			if err != nil || !answer.Found {
				b.Fatalf("path failed: %v", err)
			}
		}
	})
	b.Run("Dependents", func(b *testing.B) {
		ctx := set.context(b, graphquery.OperationDependents)
		query := graphquery.DependentsRequest{Target: owner, Depth: 1}
		b.ReportAllocs()
		for b.Loop() {
			answer, err := set.live.Dependents(ctx, caller, query)
			if err != nil || answer.Total == nil || answer.Total.N != 198 {
				b.Fatalf("dependents failed: %v (%+v)", err, answer.Total)
			}
		}
	})
}
