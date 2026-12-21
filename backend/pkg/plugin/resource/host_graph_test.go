package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph/hostgraphtest"
	pb "github.com/omniviewdev/plugin-sdk/proto/v1/hostgraph"
)

func rigWidget(name string) *resourcev2.ResourceReference {
	return &resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: rigPlugin, Authority: rigConnection, Type: "widgets", Scope: nil, ID: name},
		Incarnation: nil,
	}
}

func TestHostGraphNoLiveReadOrCatalogWhenNotRecorded(t *testing.T) {
	rig := newHostGraphRig(t, false)
	settings, ok := rig.admission.settings.(*historySettings)
	require.True(t, ok)
	settings.enabled = false
	asked := 0
	registerMockPlugin(rig.admission.ingest.ctrl, rigPlugin, &mockProvider{CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		asked++
		return resourcev2.Catalog{}, errors.New("must not call the plugin")
	}})
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	connection := sdkgraph.Target{Connection: rigConnection}
	root := sdkgraph.Target{Connection: rigConnection, Reference: rigWidget("w1")}
	check := func(_ any, err error) {
		t.Helper()
		assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		if assert.Error(t, err) {
			assert.Equal(t, "No history is recorded for connection "+rigConnection+".", sentenceOf(t, err))
		}
	}
	check(graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: root, Down: 1}))
	check(graph.Find(ctx, sdkgraph.FindRequest{Target: connection, Type: "widgets"}))
	check(graph.Find(ctx, sdkgraph.FindRequest{Target: connection, Count: &sdkgraph.FindCount{Types: []string{"widgets"}}}))
	check(graph.Path(ctx, sdkgraph.PathRequest{From: root, To: root, Direction: sdkgraph.PathDown}))
	check(graph.Explain(ctx, sdkgraph.ExplainRequest{From: root, To: root}))
	rig.admission.validateReference = rig.admission.ingest.ValidateReference
	check(graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: root, Counts: true}))
	assert.Zero(t, asked)
}

// A plugin may name its own plugin on one end of a path or an explanation and leave it out on the other: the host takes both for the plugin's own, each end by itself, as the SDK sends them, and refuses any
// other plugin on either end.
func TestHostGraphTakesTheImplicitAndTheExplicitOwnPluginForOneOnEachEnd(t *testing.T) {
	rig := newHostGraphRig(t, true)
	rig.load(hostgraphtest.Standard())
	rig.loadNeighbour()
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	sprocket := &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: rigPlugin, Authority: rigConnection, Type: "sprockets", Scope: nil, ID: "s1"}, Incarnation: nil}
	gadget := &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: rigPlugin, Authority: rigConnection, Type: "gadgets", Scope: nil, ID: "g1"}, Incarnation: nil}
	end := func(plugin string, ref *resourcev2.ResourceReference) sdkgraph.Target {
		return sdkgraph.Target{PluginID: plugin, Connection: rigConnection, Reference: ref, Handle: ""}
	}
	for _, ends := range [][2]string{{"", ""}, {"", rigPlugin}, {rigPlugin, ""}, {rigPlugin, rigPlugin}} {
		path, err := graph.Path(ctx, sdkgraph.PathRequest{From: end(ends[0], rigWidget("w1")), To: end(ends[1], sprocket), Direction: sdkgraph.PathDown})
		require.NoError(t, err, "a path from %q to %q", ends[0], ends[1])
		assert.True(t, path.Found)
		explained, err := graph.Explain(ctx, sdkgraph.ExplainRequest{From: end(ends[0], rigWidget("w1")), To: end(ends[1], gadget)})
		require.NoError(t, err, "an explanation from %q to %q", ends[0], ends[1])
		assert.True(t, explained.Related)
	}
	for _, ends := range [][2]string{{rigOtherPlugin, ""}, {"", rigOtherPlugin}, {rigPlugin, rigOtherPlugin}, {rigOtherPlugin, rigOtherPlugin}} {
		_, err := graph.Path(ctx, sdkgraph.PathRequest{From: end(ends[0], rigWidget("w1")), To: end(ends[1], sprocket), Direction: sdkgraph.PathDown})
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "a path from %q to %q", ends[0], ends[1])
		_, err = graph.Explain(ctx, sdkgraph.ExplainRequest{From: end(ends[0], rigWidget("w1")), To: end(ends[1], gadget)})
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "an explanation from %q to %q", ends[0], ends[1])
	}
}

func TestHostGraphValidationHoldsASlotAndEndsWithTheGeneration(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	history := goldenRequest(t, "history_widget")
	synctest.Test(t, func(t *testing.T) {
		loop := newHostGraphLoopback(t, rig.process)
		entered := make(chan context.Context, 1)
		release := make(chan struct{})
		rig.admission.validateReference = func(ctx context.Context, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) error {
			entered <- ctx
			<-release
			return nil
		}
		done := make(chan error, 1)
		go func() { done <- loop.unary(t.Context(), "History", history) }()
		validating := <-entered
		_, bounded := validating.Deadline()
		assert.True(t, bounded, "the read deadline must include validation")
		assert.Len(t, rig.admission.slots, 1)
		rig.process.Retire()
		synctest.Wait()
		err := validating.Err()
		close(release)
		assert.Equal(t, codes.Unavailable, status.Code(<-done))
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, rig.admission.slots)
		events := rig.events.all()
		require.Len(t, events, 1)
		assert.Equal(t, hostGraphCancelled, events[0].Outcome)
	})
}

func TestHostGraphRetirementFencesACompletedRead(t *testing.T) {
	rig := newHostGraphRig(t, false)
	loop := newHostGraphLoopback(t, rig.process)
	entered := make(chan struct{})
	release := make(chan struct{})
	rig.server.audit = func(HostGraphEvent) {
		close(entered)
		<-release
	}
	done := make(chan error, 1)
	go func() { done <- loop.unary(t.Context(), "Info", &pb.InfoRequest{Connection: rigConnection}) }()
	<-entered
	rig.process.Retire()
	close(release)
	assert.Equal(t, codes.Unavailable, status.Code(<-done), "the answer of a read that the end of the generation overtook is discarded")
}

func TestHostGraphUnrecordedTypeDoesNotRefreshSiblingCatalog(t *testing.T) {
	synctest.Test(t, checkUnrecordedType)
}

func checkUnrecordedType(t *testing.T) {
	t.Helper()
	bench := smallReadBench(t)
	defer bench.ingest.closeWatches()
	// Let listing and binding publications finish before dropping the
	// binding. Only callbacks attributable to these reads should count.
	synctest.Wait()
	bench.catalogReads.Store(0)
	process := NewHostGraphServer(bench.service.GraphHistoryAdmission, bench.service.hub, nil).Process("p1", "one")
	defer process.Retire()
	other := *bench.pod.Reference
	other.Address.Type = "unrecorded"
	parent := sdkgraph.Target{Connection: reachFull, Reference: bench.root.Reference}
	missing := sdkgraph.Target{Connection: reachFull, Reference: &other}
	connection := sdkgraph.Target{Connection: reachFull}
	ctx := t.Context()
	check := func(_ any, err error) {
		t.Helper()
		assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		assert.Zero(t, bench.catalogReads.Load())
	}
	bench.forgetBinding()
	check(process.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: missing}))
	check(process.Find(ctx, sdkgraph.FindRequest{Target: connection, Type: "unrecorded"}))
	check(process.Find(ctx, sdkgraph.FindRequest{Target: connection, Count: &sdkgraph.FindCount{Types: []string{"unrecorded"}}}))
	check(process.Path(ctx, sdkgraph.PathRequest{From: parent, To: missing, Direction: sdkgraph.PathDown}))
	for _, ends := range []sdkgraph.ExplainRequest{{From: missing, To: parent}, {From: parent, To: missing}} {
		answer, err := process.Explain(ctx, ends)
		require.NoError(t, err)
		assert.False(t, answer.Related)
		assert.Equal(t, sdkgraph.ExplainNotRecorded, answer.Reason)
		assert.Zero(t, bench.catalogReads.Load())
	}
	populations := []sdkgraph.WatchConnection{{Connection: reachFull, Types: []string{"unrecorded"}}}
	check(process.Changes(ctx, sdkgraph.ChangesRequest{Connections: populations}))
	for _, selection := range []sdkgraph.WatchRequest{{Connections: populations}, {Root: &sdkgraph.WatchRoot{Target: missing}}} {
		stream, err := process.Watch(ctx, selection)
		require.NoError(t, err)
		synctest.Wait()
		require.NoError(t, stream.Close())
		synctest.Wait()
		assert.Zero(t, bench.catalogReads.Load(), "a quiet watch does not refresh the catalog")
	}
	_, err := process.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: parent})
	require.NoError(t, err)
	assert.EqualValues(t, 1, bench.catalogReads.Load(), "a recorded route may refresh the binding in its slot")
}

func TestHostGraphCatalogSharesTheCallDeadlineAndCancellation(t *testing.T) {
	bench := smallReadBench(t)
	bench.forgetBinding()
	request := sdkgraph.HistoryRequest{Target: sdkgraph.Target{Connection: reachFull, Reference: bench.pod.Reference}}
	process := NewHostGraphServer(bench.service.GraphHistoryAdmission, bench.service.hub, nil).Process("p1", "one")
	defer process.Retire()
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	bench.provider.setCatalog(func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		entered <- ctx
		<-release
		return resourcev2.Catalog{}, resourcev2.NewError(scopeCodeConnectionNotStarted, "stopped")
	})
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_, err := process.History(ctx, request)
		done <- err
	}()
	var catalog context.Context
	select {
	case err := <-done:
		t.Fatalf("read returned before catalog: %v", err)
	case catalog = <-entered:
	}
	cancel()
	cancelled := catalog.Err()
	close(release)
	require.Error(t, <-done)
	require.ErrorIs(t, cancelled, context.Canceled)
	_, err := process.History(t.Context(), request)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
}

func TestHostGraphRefusalsHoldPlacesAndAggregateAudit(t *testing.T) {
	rig := newHostGraphRig(t, false)
	clock := &ingestFakeClock{}
	rig.admission.clock = clock
	rig.server.audit = func(event HostGraphEvent) {
		if event.Operation != "" {
			assert.Len(t, rig.admission.slots, 1, "the audit is part of the charged call")
		}
		rig.events.add(event)
	}
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	refuse := func() {
		_, err := graph.Info(t.Context(), sdkgraph.InfoRequest{PluginID: rigOtherPlugin, Connection: "foreign"})
		require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	}
	for range 20 {
		refuse()
	}
	before := rig.events.all()
	require.Less(t, len(before), 20)
	clock.move(time.Second)
	refuse()
	after := rig.events.all()
	require.Greater(t, len(after), len(before))
	assert.EqualValues(t, 20-len(before), after[len(before)].Suppressed)
	for range 20 {
		refuse()
	}
	rig.process.Retire()
	events := rig.events.all()
	assert.EqualValues(t, 21-len(before), events[len(events)-1].Suppressed)
}

// What a call names is audited whether the host held a watch or refused it: a watch by the resource that it follows, and a read of populations by the connections it names, each once and cleaned.
func TestHostGraphAuditNamesWatchAndPopulationConnectionsOnlyOnce(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	root, err := graph.Watch(ctx, sdkgraph.WatchRequest{Root: &sdkgraph.WatchRoot{Target: sdkgraph.Target{Connection: rigConnection, Reference: rigWidget("w1")}}})
	require.NoError(t, err)
	require.NoError(t, root.Close())
	connections := []sdkgraph.WatchConnection{{Connection: rigConnection}, {Connection: "second\nline"}, {Connection: rigConnection}}
	_, _ = graph.Changes(ctx, sdkgraph.ChangesRequest{Connections: connections})
	stream, err := graph.Watch(ctx, sdkgraph.WatchRequest{Connections: connections})
	if err == nil {
		require.NoError(t, stream.Close())
	}
	events := rig.events.all()
	require.Len(t, events, 3, "a watch is audited once, when the host holds it or refuses it")
	assert.Equal(t, []string{rigConnection}, events[0].Connections)
	for _, event := range events[1:] {
		assert.Equal(t, []string{rigConnection, "second line"}, event.Connections)
	}
}

// A request that the SDK refuses as invalid is charged and audited like any other: the place of the generation is taken before the SDK reads the request, so that a plugin cannot make the host decode
// without limit by sending requests that fail.
func TestHostGraphAuditsARequestTheSDKRefusesAsInvalid(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.server.audit = func(event HostGraphEvent) {
		assert.Len(t, rig.admission.slots, 1, "the audit is part of the charged call")
		rig.events.add(event)
	}
	conn := rig.connect(rig.process)
	err := conn.Invoke(t.Context(), rigServicePath+"Info", &pb.InfoRequest{PluginId: rigPlugin}, &pb.InfoResponse{})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), "a plugin without a connection is not a request")
	events := rig.events.all()
	require.Len(t, events, 1)
	assert.Equal(t, graphquery.OperationInfo, events[0].Operation)
	assert.Equal(t, hostGraphFailed, events[0].Outcome)
	assert.Empty(t, rig.admission.slots)
}

// A generation at its limit is refused for want of a place before the SDK reads a request, whether the request is valid or not, and the plugin is told what the host tells it of a read that finds no place.
func TestHostGraphChargesACallBeforeTheSDKReadsIt(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.admission.clock = &expiredClock{}
	conn := rig.connect(rig.process)
	for range access.CallLimit(invocation.KindPlugin) {
		release, err := rig.admission.calls.Take(t.Context(), rig.process.principal, nil)
		require.NoError(t, err)
		defer release()
	}
	err := conn.Invoke(t.Context(), rigServicePath+"Info", &pb.InfoRequest{PluginId: rigPlugin}, &pb.InfoResponse{})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "a request that would be invalid is refused for want of a place first")
	_, err = sdkgraph.NewClient(conn).Info(t.Context(), sdkgraph.InfoRequest{Connection: rigConnection})
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	assert.Equal(t, sentenceOf(t, hostGraphError(graphHistoryBusy())), sentenceOf(t, err), "the plugin is told the sentence of the host")
	events := rig.events.all()
	require.Len(t, events, 2)
	for _, event := range events {
		assert.Equal(t, graphquery.OperationInfo, event.Operation)
		assert.Equal(t, hostGraphFailed, event.Outcome)
	}
	assert.Equal(t, []string{rigConnection}, events[1].Connections, "a refused call still says where it was made")
}

// A request over the receive bound is refused by gRPC, which reads nothing of it but its length: a unary one before any interceptor, and a watch by its own stream, which an interceptor sees. Each is audited
// once, and none is charged.
func TestHostGraphAuditsARequestThatGRPCRefusesForSize(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rows := make(chan HostGraphEvent, 4)
	rig.server.audit = func(event HostGraphEvent) { rows <- event }
	conn := rig.connect(rig.process)
	ctx := t.Context()
	huge := strings.Repeat("x", sdkgraph.MaxRequestBytes+1)

	err := conn.Invoke(ctx, rigServicePath+"Info", &pb.InfoRequest{Connection: huge}, &pb.InfoResponse{})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	row := <-rows
	assert.Equal(t, graphquery.OperationInfo, row.Operation)
	assert.Equal(t, hostGraphFailed, row.Outcome)
	assert.Empty(t, row.Connections, "nothing was read of the request")
	assert.Empty(t, rig.admission.slots, "nothing was charged")

	stream, err := conn.NewStream(ctx, &pb.HostGraph_ServiceDesc.Streams[0], rigServicePath+"Watch")
	require.NoError(t, err)
	require.NoError(t, stream.SendMsg(&pb.WatchRequest{Cursor: huge}))
	require.NoError(t, stream.CloseSend())
	assert.Equal(t, codes.ResourceExhausted, status.Code(stream.RecvMsg(&pb.WatchDelta{})))
	row = <-rows
	assert.Equal(t, graphquery.OperationWatch, row.Operation)
	assert.Equal(t, hostGraphFailed, row.Outcome)
	assert.Empty(t, rig.admission.slots)
}

// What an interceptor saw is not audited again by the stats handler, which audits what gRPC refused before any interceptor and the calls to methods that the service has not.
func TestHostGraphStatsAuditOnlyWhatNoInterceptorSaw(t *testing.T) {
	rig := newHostGraphRig(t, false)
	handler := hostGraphStats{process: rig.process}
	refused := &stats.End{Error: status.Error(codes.ResourceExhausted, "received message larger than max")}
	tag := func(method string) context.Context {
		return handler.TagRPC(t.Context(), &stats.RPCTagInfo{FullMethodName: method})
	}

	handler.HandleRPC(tag(pb.HostGraph_Info_FullMethodName), refused)
	handler.HandleRPC(tag(pb.HostGraph_Info_FullMethodName), &stats.End{Error: nil})
	handler.HandleRPC(tag("/nonesuch.Service/Method"), &stats.End{Error: status.Error(codes.Unimplemented, "unknown service")})
	entered := tag(pb.HostGraph_Info_FullMethodName)
	_, err := rig.process.open(entered, pb.HostGraph_Info_FullMethodName)
	require.NoError(t, err)
	handler.HandleRPC(entered, refused)

	events := rig.events.all()
	require.Len(t, events, 2, "a call that succeeded, and one that an interceptor opened, are the interceptor's")
	assert.Equal(t, graphquery.OperationInfo, events[0].Operation)
	assert.Equal(t, hostGraphFailed, events[0].Outcome)
	assert.Equal(t, hostGraphUnknownOperation, events[1].Operation, "the name of a method that does not exist is not echoed")
	assert.Equal(t, hostGraphFailed, events[1].Outcome)
}

// A watch holds its place until the host holds it and no longer: a generation that has one place free takes watch after watch, each audited when the host held it.
func TestHostGraphAWatchHoldsItsPlaceOnlyUntilTheHostHoldsIt(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	rig.admission.clock = &expiredClock{}
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	for range access.CallLimit(invocation.KindPlugin) - 1 {
		release, err := rig.admission.calls.Take(t.Context(), rig.process.principal, nil)
		require.NoError(t, err)
		defer release()
	}
	request := sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{Connection: rigConnection, Types: []string{"widgets"}}}}
	for taken := 1; taken <= 3; taken++ {
		stream, err := graph.Watch(t.Context(), request)
		require.NoError(t, err, "the place of the watch before it is given back to the generation")
		defer stream.Close()
		// The service reads the watch as soon as the host holds it, and that read holds a place of the plugin while it runs: a read is not the watch. The next watch is taken once the read of this one
		// is over and it waits for a change, which is when it arms its wait.
		require.Eventually(t, func() bool { return rig.clock.armed(graphquery.MaxWatchWait) >= taken }, 10*time.Second, time.Millisecond, "the read of the watch that was taken waits for a change")
	}
	events := rig.events.all()
	require.Len(t, events, 3)
	for _, event := range events {
		assert.Equal(t, graphquery.OperationWatch, event.Operation)
		assert.Equal(t, hostGraphSucceeded, event.Outcome)
	}
}

func TestHostGraphDoesNotEncodeOversizeWalks(t *testing.T) {
	facts := json.RawMessage(`{"value":"` + strings.Repeat("x", 180<<10) + `"}`)
	node := graphquery.Node{Attributes: facts}
	walk := graphquery.Neighbourhood{Nodes: []graphquery.Node{node, node, node}}
	_, err := translate(&walk, (*hostGraphAnswer).neighbourhood)
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
}

func TestHostGraphWatchContinuesAfterAnOversizeBurst(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	driver := &hostGraphDriver{rig: rig, process: rig.process}
	ctx := t.Context()
	// Read on demand, so the entire burst precedes the first page.
	request := sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{Connection: rigConnection, Types: []string{"widgets"}}}}
	stream, err := rig.process.Watch(ctx, request)
	require.NoError(t, err)
	defer stream.Close()

	const count = 40
	var affected []hostgraphtest.Ref
	for i := range graphquery.MaxWatchRunLinks - 1 {
		ref := hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: fmt.Sprintf("widget-%03d-%s", i, strings.Repeat("n", 480))}
		widget := hostgraphtest.Resource{Ref: ref, Incarnation: fmt.Sprintf("uid-%d", i)}
		rig.current[resourceKey(ref)] = widget
		driver.Put(widget)
		affected = append(affected, ref)
	}
	driver.Commit()
	for i := range count {
		rig.history.Advance(time.Second)
		rig.record(ctx, rigPlugin, hostgraphtest.Run{
			ID: fmt.Sprintf("burst-%d", i), ActionID: "scale", Outcome: "succeeded",
			Target: hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: "w1"}, Affected: affected,
		})
	}
	driver.Commit()
	runs := make(map[string]bool)
	for {
		delta, recvErr := stream.Recv()
		require.NoError(t, recvErr)
		require.NotEmpty(t, delta.Cursor)
		require.Nil(t, delta.Reset, "the burst should fit in smaller pages")
		require.NotEmpty(t, delta.Runs)
		assert.Less(t, len(delta.Runs), count)
		require.True(t, delta.Truncation.Truncated)
		assert.Contains(t, delta.Truncation.Causes, sdkgraph.CauseRows)
		for _, run := range delta.Runs {
			require.False(t, runs[run.RunID], "the cursor must not replay a run")
			runs[run.RunID] = true
			assert.NotEmpty(t, run.Links)
			assert.Less(t, len(run.Links), len(affected)+1)
		}
		if !delta.More {
			require.Len(t, runs, count)
			break
		}
	}
	driver.Put(hostgraphtest.Resource{Ref: hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: "after"}})
	driver.Commit()
	delta, err := stream.Recv()
	require.NoError(t, err)
	require.Nil(t, delta.Reset)
	require.Len(t, delta.Nodes, 1)
	assert.Equal(t, "after", delta.Nodes[0].Resource.Reference.Address.ID)
}

func TestHostGraphOversizedDeltaAdvancesWithAnOverflowReset(t *testing.T) {
	burst := graphquery.Delta{Cursor: "after-burst", Settled: "12345", More: true}
	resource := graphquery.Resource{Handle: graphquery.Handle(strings.Repeat("h", graphquery.MaxHandleBytes))}
	for range hostGraphReplyBytes/graphquery.MaxHandleBytes + 1 {
		burst.Nodes = append(burst.Nodes, graphquery.NodeChange{Resource: resource})
	}
	answer, err := translate(&burst, (*hostGraphAnswer).delta)
	require.NoError(t, err)
	require.NotNil(t, answer.Reset)
	assert.Equal(t, sdkgraph.ResetOverflow, answer.Reset.Cause)
	assert.Equal(t, burst.Cursor, answer.Cursor)
	assert.Empty(t, answer.Nodes)
	assert.Equal(t, burst.More, answer.More)
}

func TestHostGraphHistoryCutsAtWholeVersions(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	value := strings.Repeat("x", 180<<10)
	for i := range 3 {
		rig.history.Advance(time.Second)
		rig.commit(false, map[string][]graphhistory.Upsert{"widgets": {rig.upsert(hostgraphtest.Resource{
			Ref: hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: "w1"}, Incarnation: "inc-1",
			Facts: map[string]any{"value": value, "revision": i},
		})}}, nil)
	}
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	page, err := graph.History(t.Context(), sdkgraph.HistoryRequest{
		Target: sdkgraph.Target{Connection: rigConnection, Reference: rigWidget("w1")}, Limit: sdkgraph.MaxHistoryVersions, Attributes: []string{"value", "revision"},
	})
	require.NoError(t, err)
	require.True(t, page.Truncation.Truncated)
	assert.Contains(t, page.Truncation.Causes, sdkgraph.CauseRows)
	require.NotEmpty(t, page.Versions)
	assert.Contains(t, string(page.Versions[0].Attributes), `"revision":2`)
	encoded, err := json.Marshal(page)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(encoded), 512<<10)
}

func sentenceOf(t *testing.T, err error) string {
	t.Helper()
	var classified *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &classified)
	return classified.Message
}

// The SDK's contract, held to this host with no exception: every golden read and every watch check.
func TestHostGraphConformsToTheSDKContract(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	hostgraphtest.Conform(t, rig.connect(rig.process), true, &hostGraphDriver{rig: rig, process: rig.process, staged: nil})
}

// A plugin names no plugin but its own: every other is refused in one answer before the host is asked anything, whether the other plugin has a connection that is open or not, so that a refusal tells
// nothing of what exists.
func TestHostGraphRefusesEveryOtherPluginInTheSameWords(t *testing.T) {
	rig := newHostGraphRig(t, true)
	rig.load(hostgraphtest.Standard())
	rig.loadNeighbour()
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	foreign := []sdkgraph.Target{{PluginID: rigOtherPlugin, Connection: rigOtherConnection}, {PluginID: "nonesuch", Connection: "nowhere"}}
	reads := map[string]func(sdkgraph.Target) error{
		"Info": func(target sdkgraph.Target) error {
			_, err := graph.Info(ctx, sdkgraph.InfoRequest{PluginID: target.PluginID, Connection: target.Connection})
			return err
		},
		"Neighbourhood": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: target, Down: 1})
			return err
		},
		"History": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.History(ctx, sdkgraph.HistoryRequest{Target: target})
			return err
		},
		"Changes": func(target sdkgraph.Target) error {
			_, err := graph.Changes(ctx, sdkgraph.ChangesRequest{Connections: []sdkgraph.WatchConnection{{PluginID: target.PluginID, Connection: target.Connection}}})
			return err
		},
		"Find": func(target sdkgraph.Target) error {
			_, err := graph.Find(ctx, sdkgraph.FindRequest{Target: target, Prefix: "w", Type: "widgets"})
			return err
		},
		"Coverage": func(target sdkgraph.Target) error {
			_, err := graph.Coverage(ctx, sdkgraph.CoverageRequest{Target: target})
			return err
		},
		"Catalog": func(target sdkgraph.Target) error {
			_, err := graph.Catalog(ctx, sdkgraph.CatalogRequest{Target: target})
			return err
		},
		"ActionRuns": func(target sdkgraph.Target) error {
			_, err := graph.ActionRuns(ctx, sdkgraph.ActionRunsRequest{Target: target})
			return err
		},
		"Path": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Path(ctx, sdkgraph.PathRequest{From: target, To: target, Direction: sdkgraph.PathDown})
			return err
		},
		"Explain": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Explain(ctx, sdkgraph.ExplainRequest{From: target, To: target})
			return err
		},
		"Diff": func(target sdkgraph.Target) error {
			target.Reference = rigWidget("w1")
			_, err := graph.Diff(ctx, sdkgraph.DiffRequest{Target: target, From: hostgraphtest.Epoch()})
			return err
		},
		"Watch": func(target sdkgraph.Target) error {
			stream, err := graph.Watch(ctx, sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{PluginID: target.PluginID, Connection: target.Connection}}})
			if err == nil {
				_ = stream.Close()
			}
			return err
		},
	}
	for name, read := range reads {
		var sentence string
		for i, target := range foreign {
			err := read(target)
			require.Error(t, err, name)
			assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), name)
			if i == 0 {
				sentence = sentenceOf(t, err)
			}
			assert.Equal(t, sentence, sentenceOf(t, err), "%s: a plugin that exists and one that does not are refused alike", name)
		}
	}
	// Its own plugin may be named, and is the default.
	own, err := graph.Info(ctx, sdkgraph.InfoRequest{PluginID: rigPlugin, Connection: rigConnection})
	require.NoError(t, err)
	assert.True(t, own.Available)
}

// What a plugin reads of its own connection is the same whether or not another plugin's connection holds resources that declare relationships to its own: every answer of the golden calls is equal once the
// opaque names are masked, and none names the other plugin.
func TestHostGraphAnswersDoNotChangeWithAnotherPluginsLinkedResources(t *testing.T) {
	alone, neighbour := newHostGraphRig(t, false), newHostGraphRig(t, true)
	alone.load(hostgraphtest.Standard())
	neighbour.load(hostgraphtest.Standard())
	neighbour.loadNeighbour()
	cases, err := hostgraphtest.Cases()
	require.NoError(t, err)
	connAlone, connNeighbour := alone.connect(alone.process), neighbour.connect(neighbour.process)
	for _, golden := range cases {
		a, b := golden.Response.ProtoReflect().New().Interface(), golden.Response.ProtoReflect().New().Interface()
		require.NoError(t, connAlone.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, a), golden.Name)
		require.NoError(t, connNeighbour.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, b), golden.Name)
		hostgraphtest.Mask(a, true)
		hostgraphtest.Mask(b, true)
		assert.True(t, proto.Equal(a, b), "%s: the answer changed with the other plugin's resources\nalone: %s\nwith:  %s", golden.Name, protojson.Format(a), protojson.Format(b))
		assert.Empty(t, leaks(protojson.Format(b)), golden.Name)
	}
	// The walk that reaches both neighbours of the first connection, in whole: the edges that lead out of the plugin's reach are not edges of its answer, and no cut or count says they were.
	around := func(rig *hostGraphRig) sdkgraph.Neighbourhood {
		graph := sdkgraph.NewClient(rig.connect(rig.process))
		got, readErr := graph.Neighbourhood(t.Context(), sdkgraph.NeighbourhoodRequest{
			Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}, Up: 3, Down: 3, Counts: true, Attributes: []string{"size"},
		})
		require.NoError(t, readErr)
		for i := range got.Nodes {
			got.Nodes[i].Resource.Handle = ""
		}
		got.Settled, got.Coverage.HistoryStart = time.Time{}, time.Time{}
		for i := range got.Edges {
			got.Edges[i].From, got.Edges[i].To = time.Time{}, time.Time{}
		}
		return got
	}
	assert.Equal(t, around(alone), around(neighbour))
}

func TestHostGraphAHandleOpensForTheGenerationItWasGivenToAndNobodyElse(t *testing.T) {
	rig := newHostGraphRig(t, true)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	read := func() sdkgraph.Neighbourhood {
		around, err := graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{
			Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}, Down: 1,
		})
		require.NoError(t, err)
		require.Len(t, around.Nodes, 2)
		return around
	}
	first, second := read(), read()
	handle := first.Nodes[1].Resource.Handle
	require.Len(t, first.Nodes, 2, "the widget and the gadget that it still owns")
	require.NotEmpty(t, handle)
	assert.Equal(t, first.Nodes[1].Resource.AddressKey, second.Nodes[1].Resource.AddressKey)
	assert.NotEqual(t, handle, second.Nodes[1].Resource.Handle, "a handle is made afresh for every answer: two of one resource are never equal")

	byHandle := sdkgraph.HistoryRequest{Target: sdkgraph.Target{PluginID: "", Connection: "", Reference: nil, Handle: handle}, Count: true}
	versions, err := graph.History(ctx, byHandle)
	require.NoError(t, err, "a handle opens for the process it was given to")
	require.NotNil(t, versions.Count)

	forged := byHandle
	forged.Target.Handle = "not-a-handle"
	_, refusal := graph.History(ctx, forged)
	require.Error(t, refusal)
	assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(refusal))

	// Another plugin's process, in the same host.
	neighbour := sdkgraph.NewClient(rig.connect(rig.server.Process(rigOtherPlugin, "generation-1")))
	_, err = neighbour.History(ctx, byHandle)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	assert.Equal(t, sentenceOf(t, refusal), sentenceOf(t, err), "a forged handle and another process's are one answer")

	// The next generation of the same plugin.
	next := sdkgraph.NewClient(rig.connect(rig.server.Process(rigPlugin, "generation-2")))
	_, err = next.History(ctx, byHandle)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	assert.Equal(t, sentenceOf(t, refusal), sentenceOf(t, err))

	// A generation that is retired answers nothing, and what it was given opens for nobody.
	rig.process.Retire()
	_, err = graph.History(ctx, byHandle)
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
}

// A generation holds at most the watches of a guest, and ends every one of them when it is retired: the streams end with the end of the file, and no call is admitted afterwards.
func TestHostGraphAGenerationHoldsSixteenWatchesAndEndsThemWhenRetired(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	require.Equal(t, sdkgraph.MaxWatches, graphquery.WatchLimit(invocation.KindPlugin), "the SDK and the hub say one number")
	request := sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{PluginID: "", Connection: rigConnection, Types: []string{"widgets"}, Scope: nil}}, Root: nil, Cursor: ""}
	streams := make([]sdkgraph.Stream, 0, sdkgraph.MaxWatches)
	for range sdkgraph.MaxWatches {
		stream, err := graph.Watch(ctx, request)
		require.NoError(t, err)
		streams = append(streams, stream)
	}
	_, err := graph.Watch(ctx, request)
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "the seventeenth watch of a generation is refused before the stream")

	// Another generation of the plugin holds watches of its own.
	next := sdkgraph.NewClient(rig.connect(rig.server.Process(rigPlugin, "generation-2")))
	other, err := next.Watch(ctx, request)
	require.NoError(t, err)
	defer other.Close()

	rig.process.Retire()
	for _, stream := range streams {
		_, recvErr := stream.Recv()
		require.ErrorIs(t, recvErr, io.EOF, "a watch of a retired generation ends with the end of the file")
	}
	_, err = graph.Info(ctx, sdkgraph.InfoRequest{PluginID: "", Connection: rigConnection})
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	_, err = graph.Watch(ctx, request)
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	driver := &hostGraphDriver{rig: rig, process: rig.process, staged: nil}
	driver.Put(hostgraphtest.Resource{Ref: hostgraphtest.Ref{Connection: rigConnection, Type: "widgets", Name: "w9", Scope: nil}, Labels: nil, Facts: nil, Incarnation: ""})
	driver.Commit()
	delta, err := other.Recv()
	require.NoError(t, err, "a generation that was not retired still hears the change")
	require.Len(t, delta.Nodes, 1)
}

// Every call of the plugin is audited: who made it, what it was and on which connection of the plugin, and how it came out, and nothing of its parameters or of its answer.
func TestHostGraphAuditsEveryCallWithWhoAndWhatAndNeverTheParametersOrTheAnswer(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	graph := sdkgraph.NewClient(rig.connect(rig.process))
	ctx := t.Context()
	_, err := graph.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}, Down: 1})
	require.NoError(t, err)
	_, err = graph.Find(ctx, sdkgraph.FindRequest{Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: nil, Handle: ""}, Type: "widgets", Prefix: "secret-prefix"})
	require.NoError(t, err)
	_, err = graph.Info(ctx, sdkgraph.InfoRequest{PluginID: rigOtherPlugin, Connection: rigOtherConnection})
	require.Error(t, err)
	_, err = graph.Catalog(ctx, sdkgraph.CatalogRequest{Target: sdkgraph.Target{PluginID: "", Connection: "", Reference: nil, Handle: ""}})
	require.NoError(t, err)

	events := rig.events.all()
	require.Len(t, events, 4)
	for _, event := range events {
		assert.Equal(t, rigPlugin, event.PluginID)
		assert.Equal(t, "generation-1", event.Generation)
		assert.False(t, event.At.IsZero())
	}
	assert.Equal(t, []string{"graphquery.Neighbourhood", "graphquery.Find", "graphquery.Info", "graphquery.Catalog"}, []string{events[0].Operation, events[1].Operation, events[2].Operation, events[3].Operation})
	assert.Equal(t, [][]string{{rigConnection}, {rigConnection}, nil, nil}, [][]string{events[0].Connections, events[1].Connections, events[2].Connections, events[3].Connections})
	assert.Equal(t, []string{hostGraphSucceeded, hostGraphSucceeded, hostGraphRefused, hostGraphSucceeded}, []string{events[0].Outcome, events[1].Outcome, events[2].Outcome, events[3].Outcome})
	for _, event := range events {
		assert.NotContains(t, strings.Join(event.Connections, ",")+event.Operation+event.Outcome, "secret-prefix", "no parameter is audited")
	}
}

// The calls of one plugin run at the limit of its kind of the pool of calls, and wait behind each other when they meet it: one is refused in the end, and the pool keeps its slots. The place is taken before
// the SDK reads a request, so a refusal names what the request names without the request being decoded.
func TestHostGraphCallsRunUnderTheCallLimitOfAPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newHostGraphRig(t, false)
		rig.load(hostgraphtest.Standard())
		clock := &ingestFakeClock{}
		rig.admission.clock = clock
		loop := newHostGraphLoopback(t, rig.process)
		limit := access.CallLimit(invocation.KindPlugin)
		releases := make([]func(), 0, limit)
		for range limit {
			release, err := rig.admission.calls.Take(t.Context(), rig.process.principal, nil)
			require.NoError(t, err)
			releases = append(releases, release)
		}
		refused := make(chan error, 3)
		ask := func(name string, request proto.Message) {
			go func() { refused <- loop.unary(t.Context(), name, request) }()
		}
		ask("Info", &pb.InfoRequest{Connection: rigConnection})
		ask("Info", &pb.InfoRequest{PluginId: "foreign", Connection: rigConnection})
		ask("Changes", &pb.ChangesRequest{Connections: []*pb.WatchConnection{{Connection: rigConnection}}})
		synctest.Wait()
		assert.Equal(t, cap(refused), clock.waiting(), "a refusal waits behind the calls of its own plugin too")
		assert.Empty(t, rig.events.all(), "do not audit before charging the generation")
		clock.fire()
		for range cap(refused) {
			assert.Equal(t, codes.ResourceExhausted, status.Code(<-refused))
		}
		events := rig.events.all()
		require.Len(t, events, cap(refused))
		assert.ElementsMatch(t, [][]string{{rigConnection}, {rigConnection}, nil},
			[][]string{events[0].Connections, events[1].Connections, events[2].Connections}, "only the foreign connection is omitted")
		for _, release := range releases {
			release()
		}
		require.NoError(t, loop.unary(t.Context(), "Info", &pb.InfoRequest{Connection: rigConnection}), "the places are given back")
		assert.Empty(t, rig.admission.slots, "every slot is given back")
	})
}

// A call that the context ends is told as the SDK tells it, and a watch that is closed lets go of its place in the registry.
func TestHostGraphACancelledCallAndAClosedWatchLeaveNothingBehind(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := rig.process.Neighbourhood(ctx, sdkgraph.NeighbourhoodRequest{Target: sdkgraph.Target{PluginID: "", Connection: rigConnection, Reference: rigWidget("w1"), Handle: ""}})
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled) || resourcev2.ErrorCode(err) == "CANCELLED", "got %v", err)

	request := sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{PluginID: "", Connection: rigConnection, Types: nil, Scope: nil}}, Root: nil, Cursor: ""}
	for range 2 * sdkgraph.MaxWatches {
		stream, watchErr := rig.process.Watch(t.Context(), request)
		require.NoError(t, watchErr, "a watch that was closed is let go of, so that the generation can take another")
		require.NoError(t, stream.Close())
	}
}
