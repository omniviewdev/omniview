package resource

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// TestGraphLiveMeasureNeighbourhoodOfATenThousandResourceConnection times a live neighbourhood of depth 2 over a connection of 10,000 resources, whose populations are held by
// sources that have listed them: the cost of the walk and not of the plugin's listing. It asserts no time. It runs only when GRAPH_LIVE_MEASURE is set, and prints what it measured:
// the median of the walks, what each allocated, and the most that the walk retained of the limits of the live graph.
func TestGraphLiveMeasureNeighbourhoodOfATenThousandResourceConnection(t *testing.T) { //nolint:gocognit // a measurement that builds its dataset and times it in one place
	if os.Getenv("GRAPH_LIVE_MEASURE") == "" {
		t.Skip("a measurement, run on demand")
	}
	const owners, members = 100, 9_900
	ctrl, events := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ != "native::Pod" {
			return nil, nil
		}
		return []resourcev2.RelationshipDescriptor{
			{Type: resourcev2.RelOwns, TargetType: "native::Peer", Direction: resourcev2.EdgeIncoming, Label: "owned by", TargetScope: []resourcev2.ScopeEntry{}, Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: "name"}},
			{Type: resourcev2.RelUses, TargetType: "native::Peer", Direction: resourcev2.EdgeOutgoing, Label: "uses", TargetScope: []resourcev2.ScopeEntry{}, Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: "uses"}},
		}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	pods := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	peers := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	podView, peerView := sourceTestOpen(t, ctrl, pods), sourceTestOpen(t, ctrl, peers)
	defer func() { _ = ctrl.CloseSourceView(testInvocationContext(), "p1", podView.ViewID) }()
	defer func() { _ = ctrl.CloseSourceView(testInvocationContext(), "p1", peerView.ViewID) }()
	listed := map[string]scriptedSourceOpen{}
	for range 2 {
		open := sourceNextOpen(t, provider.scriptedSourceProvider)
		listed[open.request.Target.Type] = open
	}
	for start := 0; start < owners; start += 16 {
		batch := make([]resourcev2.SourceObservation, 0, 16)
		for id := start; id < min(start+16, owners); id++ {
			batch = append(batch, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(peers.Target, fmt.Sprintf("peer-%03d", id), "uid"))})
		}
		sourceSend(listed["native::Peer"].stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: batch}})
	}
	sourceSend(listed["native::Peer"].stream, sourceBoundary(resourcev2.EnumerationExhausted))
	for start := 0; start < members; start += 16 {
		batch := make([]resourcev2.SourceObservation, 0, 16)
		for id := start; id < min(start+16, members); id++ {
			record := sourceTestRecord(pods.Target, fmt.Sprintf("pod-%05d", id), "uid")
			record.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
				"name": {Kind: "string", String: fmt.Sprintf("peer-%03d", id%owners)}, "uses": {Kind: "string", String: fmt.Sprintf("peer-%03d", (id+1)%owners)},
			}}
			batch = append(batch, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)})
		}
		sourceSend(listed["native::Pod"].stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: batch}})
	}
	sourceSend(listed["native::Pod"].stream, sourceBoundary(resourcev2.EnumerationExhausted))
	for _, view := range []HostSourceViewOpened{podView, peerView} {
		waitSourceView(t, events, view.ViewID, func(event viewdata.Event) bool {
			return event.Kind == "snapshotEnd" && event.Status != nil && event.Status.State == "following"
		})
	}

	live := NewGraphLive(ctrl, nil)
	root := sourceTestRecord(peers.Target, "peer-000", "uid").Reference
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peers.Target.Route, Reference: &root}, Up: 2, Down: 2,
		MaxNodes: graphquery.MaxNeighbourhoodNodes,
	}
	walk := func() graphquery.LiveNeighbourhood {
		answer, err := live.Neighbourhood(testInvocationContext(), request)
		require.NoError(t, err)
		return answer
	}
	answer := walk()
	require.Greater(t, len(answer.Nodes), 100)
	const samples = 5
	medians := make([]float64, 0, samples)
	var perWalk []float64
	for range samples {
		durations := make([]float64, 0, 20)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		for range 20 {
			start := time.Now()
			walk()
			durations = append(durations, float64(time.Since(start).Microseconds())/1000)
		}
		runtime.ReadMemStats(&after)
		slices.Sort(durations)
		medians = append(medians, durations[len(durations)/2])
		perWalk = append(perWalk, float64(after.TotalAlloc-before.TotalAlloc)/20/(1<<20))
	}
	// The retention is sampled in walks of its own: a sampler that runs beside the timed walks is a third of what two CPUs do.
	var peak atomic.Int64
	var stop atomic.Bool
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for !stop.Load() {
			if used := int64(ctrl.graphRetained.used); used > peak.Load() {
				peak.Store(used)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}()
	for range 5 {
		walk()
	}
	stop.Store(true)
	<-sampled
	slices.Sort(medians)
	slices.Sort(perWalk)
	t.Logf("live neighbourhood, up 2 down 2, %d resources, %d nodes, %d edges: median of the %d medians %.2f ms (medians %v); allocated per walk (median) %.1f MiB; most of the aggregate retention ledger seen %.2f MiB of %d MiB",
		owners+members, len(answer.Nodes), len(answer.Edges), samples, medians[samples/2], medians, perWalk[samples/2], float64(peak.Load())/(1<<20), maxGraphAggregateRetainedBytes>>20)
}
