package resource

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a read of the history costs the host, apart from the history itself. A page of the graph asks three to five reads at every
// refresh and several views refresh together, so what a read adds to the time of the history is what a person waits for. The
// benchmarks below read a connection that records a node and the pods that run on it, in ten namespaces, with the host's own
// validation of a reference and the plugin of a cluster-sized catalog; the history is the in-memory fake, so what they time is the
// host. Run them with
//
//	go test -run '^$' -bench GraphQuery -benchmem ./backend/pkg/plugin/resource/
//
// The custom metrics say how many times the plugin was asked for its catalog for each read, which is what a read must not do
// when nothing has changed.

const (
	// readBenchKinds is how many types the catalog declares besides the nodes and the pods, and readBenchClusterKinds how many a
	// cluster with its custom resources declares. The host validates the whole catalog to resolve the authority of one type.
	readBenchKinds        = 16
	readBenchClusterKinds = 150
	// readBenchNamespaces is how many namespaces the pods of a benchmark are spread over, and readBenchManyNamespaces how many a
	// large cluster has: each is one population of the connection.
	readBenchNamespaces     = 10
	readBenchManyNamespaces = 300
)

// readBenchSize is how big the connection of a benchmark is: the resources one read returns, the types of the catalog besides the
// nodes and the pods, and the namespaces the pods are spread over.
type readBenchSize struct{ nodes, kinds, namespaces int }

// readBench is a connection that records one node and the pods that run on it, and a service that reads the history of it.
type readBench struct {
	*reachRig
	// catalogReads counts the times the plugin was asked for the catalog of the connection.
	catalogReads atomic.Int64
	// connection names the connection, root the node that every pod runs on, and pod one of the pods.
	connection, root, pod graphquery.Target
	// open are the sessions the plugin was asked for, by type: a test ends one as the plugin does when it replaces its native client.
	open map[string]scriptedSourceOpen
}

// newReadBench records a node and the pods that run on it, so that the neighbourhood of the node holds nodes resources.
func newReadBench(tb testing.TB, size readBenchSize) *readBench {
	tb.Helper()
	nodes, kinds := size.nodes, size.kinds
	namespaces := make([]string, size.namespaces)
	for i := range namespaces {
		namespaces[i] = fmt.Sprintf("ns-%d", i)
	}
	rig := newReachRig(tb, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespaces}}, "namespace")
	bench := &readBench{reachRig: rig}
	catalog := rig.provider.currentCatalog()
	rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		bench.catalogReads.Add(1)
		read, err := catalog(ctx, request)
		if err != nil {
			return read, err
		}
		for i := range kinds {
			kind := read.Types[0]
			kind.Type, kind.DisplayName = fmt.Sprintf("kind-%d", i), fmt.Sprintf("kind-%d", i)
			read.Types = append(read.Types, kind)
		}
		return read, nil
	})
	admission := NewGraphHistoryAdmission(rig.ingest.ValidateReference, invocation.NewScope(invocation.KindWindow), ingestAdmitAll(), rig.settings, rig.ingest, logging.NewNop())
	policy := access.New(rig.ingest)
	rig.service = NewGraphQueryService(admission, NewGraphHub(rig.history, admission, policy, nil), policy, nil)

	rig.ingest.connectionReady("p1", reachFull)
	nodeSession, podSession := rig.session(tb, reachFull, "nodes"), rig.session(tb, reachFull, "pods")
	benchListing(nodeSession, []resourcev2.SourceObservation{ingestObservation(nodeSession, "node-0", "uid-n0", map[string]resourcev2.Value{}, nil)})
	pods := make([]resourcev2.SourceObservation, 0, nodes)
	for i := 1; i < nodes; i++ {
		pod := ingestObservation(podSession, fmt.Sprintf("pod-%d", i), fmt.Sprintf("uid-p%d", i), ingestNodeName("node-0"), nil)
		pod.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespaces[i%len(namespaces)]}}
		pods = append(pods, pod)
	}
	benchListing(podSession, pods)
	bench.open = map[string]scriptedSourceOpen{"nodes": nodeSession, "pods": podSession}
	rig.listed(tb, "nodes", 1)
	rig.listed(tb, "pods", 1)
	rig.observes(tb, reachFull, "nodes")
	rig.observes(tb, reachFull, "pods")

	bench.connection = reachTarget(reachFull)
	reach, err := policy.Reach(testInvocationContext(), ingestWindow(), ingestNamed(reachFull))
	require.NoError(tb, err)
	require.NotEmpty(tb, reach.Allow())
	environment := reach.Allow()[0].Environment
	named := func(typ, scope, name string) graphquery.Target {
		location, found := reach.Locate(graphhistory.Ref{Environment: environment, Type: typ, Scope: scope, Name: name})
		require.True(tb, found)
		return graphquery.Target{PluginID: location.PluginID, Route: location.Route, Reference: &location.Reference}
	}
	bench.root = named("nodes", "", "node-0")
	bench.pod = named("pods", graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: namespaces[1]}}), "pod-1")
	bench.catalogReads.Store(0)
	return bench
}

// benchListing sends the exhaustive listing of a type, in the batches its session may send.
func benchListing(open scriptedSourceOpen, observations []resourcev2.SourceObservation) {
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	batch := max(int(open.request.Limits.MaxBatchItems), 1)
	for from := 0; from < len(observations); from += batch {
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations[from:min(from+batch, len(observations))]}})
	}
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
}

// reads is every read of the service, about the node every pod runs on, the connection or one pod, by name.
func (b *readBench) reads() map[string]func(context.Context) (int, error) {
	return map[string]func(context.Context) (int, error){
		"neighbourhood": func(ctx context.Context) (int, error) {
			answer, err := b.service.Neighbourhood(ctx, graphquery.NeighbourhoodRequest{Target: b.root, Up: 1, Down: 1})
			return len(answer.Nodes), err
		},
		"changes": func(ctx context.Context) (int, error) {
			answer, err := b.service.Changes(ctx, graphquery.ChangesRequest{Target: b.root, Up: 1, Down: 1})
			return len(answer.Nodes), err
		},
		"find": func(ctx context.Context) (int, error) {
			answer, err := b.service.Find(ctx, graphquery.FindRequest{Target: b.connection, Type: "pods", Limit: graphquery.MaxFindResults})
			return len(answer.Matches), err
		},
		"history": func(ctx context.Context) (int, error) {
			answer, err := b.service.History(ctx, graphquery.HistoryRequest{Target: b.pod})
			return len(answer.Versions), err
		},
		"coverage": func(ctx context.Context) (int, error) {
			answer, err := b.service.Coverage(ctx, graphquery.CoverageRequest{Target: b.connection})
			return len(answer.Populations), err
		},
		"statement": func(ctx context.Context) (int, error) {
			_, err := b.service.Statement(ctx, graphquery.StatementRequest{Target: b.connection, Text: "MATCH (n) RETURN n"})
			return 0, err
		},
		"catalog": func(ctx context.Context) (int, error) {
			answer, err := b.service.Catalog(ctx, graphquery.CatalogRequest{Target: b.connection})
			return len(answer.Types), err
		},
		"info": func(ctx context.Context) (int, error) {
			answer, err := b.service.Info(ctx, graphquery.InfoRequest{PluginID: b.connection.PluginID, Route: b.connection.Route})
			return len(answer.Settings), err
		},
	}
}

// measureParallel runs a read from four goroutines at once, as a page asks several reads at each refresh.
func (b *readBench) measureParallel(tb *testing.B, read func(context.Context) (int, error)) {
	tb.Helper()
	ctx := context.Background()
	_, err := read(ctx)
	require.NoError(tb, err)
	b.catalogReads.Store(0)
	tb.ReportAllocs()
	tb.SetParallelism(1)
	tb.ResetTimer()
	tb.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, readErr := read(ctx); readErr != nil {
				tb.Error(readErr)
				return
			}
		}
	})
	tb.StopTimer()
	tb.ReportMetric(float64(b.catalogReads.Load())/float64(tb.N), "catalog-reads/op")
}

// measure runs a read b.N times, and says how many times the plugin was asked for its catalog for each.
func (b *readBench) measure(tb *testing.B, read func(context.Context) (int, error)) {
	tb.Helper()
	ctx := context.Background()
	_, err := read(ctx)
	require.NoError(tb, err)
	b.catalogReads.Store(0)
	tb.ReportAllocs()
	tb.ResetTimer()
	for range tb.N {
		if _, err = read(ctx); err != nil {
			tb.Fatal(err)
		}
	}
	tb.StopTimer()
	tb.ReportMetric(float64(b.catalogReads.Load())/float64(tb.N), "catalog-reads/op")
}

// BenchmarkGraphQueryNeighbourhood reads the neighbourhood of a node that holds 10, 100 and 250 resources in a catalog of 18
// types, 100 in a catalog of 152, and 250 in a cluster of 300 namespaces: what a page of the graph asks of the host at each refresh.
func BenchmarkGraphQueryNeighbourhood(b *testing.B) {
	for _, size := range []readBenchSize{
		{10, readBenchKinds, readBenchNamespaces}, {100, readBenchKinds, readBenchNamespaces}, {250, readBenchKinds, readBenchNamespaces},
		{100, readBenchClusterKinds, readBenchNamespaces}, {250, readBenchKinds, readBenchManyNamespaces},
	} {
		b.Run(fmt.Sprintf("nodes=%d/types=%d/namespaces=%d", size.nodes, size.kinds+2, size.namespaces), func(b *testing.B) {
			bench := newReadBench(b, size)
			got, err := bench.reads()["neighbourhood"](context.Background())
			require.NoError(b, err)
			require.Equal(b, size.nodes, got, "the answer holds the node and every pod")
			bench.measure(b, bench.reads()["neighbourhood"])
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(size.nodes), "ns/resource")
		})
	}
}

// BenchmarkGraphQueryNeighbourhoodParallel is the same read of 100 resources asked from four goroutines at once: ns/op is the
// time of the host for one read when four are asked together.
func BenchmarkGraphQueryNeighbourhoodParallel(b *testing.B) {
	bench := newReadBench(b, readBenchSize{100, readBenchKinds, readBenchNamespaces})
	bench.measureParallel(b, bench.reads()["neighbourhood"])
}

// BenchmarkGraphQueryReads is every other read of the history, about 100 resources where the read names many.
func BenchmarkGraphQueryReads(b *testing.B) {
	for _, name := range []string{"changes", "find", "history", "coverage", "statement", "catalog", "info"} {
		b.Run(name, func(b *testing.B) {
			bench := newReadBench(b, readBenchSize{100, readBenchKinds, readBenchNamespaces})
			bench.measure(b, bench.reads()[name])
		})
	}
}
