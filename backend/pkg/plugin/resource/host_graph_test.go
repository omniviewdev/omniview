package resource

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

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

func TestHostGraphNormalizesBothEndsBeforeComparingConnections(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	ctx := t.Context()
	implicit := sdkgraph.Target{Connection: rigConnection, Reference: rigWidget("w1")}
	named := implicit
	named.PluginID = rigPlugin
	_, err := rig.process.Path(ctx, sdkgraph.PathRequest{From: implicit, To: named, Direction: sdkgraph.PathDown})
	require.NoError(t, err)
	_, err = rig.process.Explain(ctx, sdkgraph.ExplainRequest{From: named, To: implicit})
	require.NoError(t, err)
	named.PluginID = rigOtherPlugin
	_, err = rig.process.Path(ctx, sdkgraph.PathRequest{From: implicit, To: named, Direction: sdkgraph.PathDown})
	assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	_, err = rig.process.Explain(ctx, sdkgraph.ExplainRequest{From: named, To: implicit})
	assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
}

func TestHostGraphValidationHoldsASlotAndEndsWithTheGeneration(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan context.Context, 1)
		release := make(chan struct{})
		rig.admission.validateReference = func(ctx context.Context, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) error {
			entered <- ctx
			<-release
			return nil
		}
		done := make(chan error, 1)
		go func() {
			_, err := rig.process.History(t.Context(), sdkgraph.HistoryRequest{Target: sdkgraph.Target{Connection: rigConnection, Reference: rigWidget("w1")}})
			done <- err
		}()
		validating := <-entered
		_, bounded := validating.Deadline()
		assert.True(t, bounded, "the read deadline must include validation")
		assert.Len(t, rig.admission.slots, 1)
		rig.process.Retire()
		synctest.Wait()
		err := validating.Err()
		close(release)
		require.ErrorIs(t, <-done, sdkgraph.ErrUnavailable)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, rig.admission.slots)
		events := rig.events.all()
		require.Len(t, events, 1)
		assert.Equal(t, hostGraphCancelled, events[0].Outcome)
	})
}

func TestHostGraphRetirementFencesACompletedRead(t *testing.T) {
	rig := newHostGraphRig(t, false)
	entered := make(chan struct{})
	release := make(chan struct{})
	rig.server.audit = func(HostGraphEvent) {
		close(entered)
		<-release
	}
	done := make(chan error, 1)
	go func() {
		_, err := rig.process.Info(t.Context(), sdkgraph.InfoRequest{Connection: rigConnection})
		done <- err
	}()
	<-entered
	rig.process.Retire()
	close(release)
	require.ErrorIs(t, <-done, sdkgraph.ErrUnavailable)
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
	bench.provider.CatalogFunc = func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		entered <- ctx
		<-release
		return resourcev2.Catalog{}, resourcev2.NewError(scopeCodeConnectionNotStarted, "stopped")
	}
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
	refuse := func() {
		_, err := rig.process.Info(t.Context(), sdkgraph.InfoRequest{PluginID: rigOtherPlugin, Connection: "foreign"})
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

func TestHostGraphAuditNamesWatchAndPopulationConnectionsOnlyOnce(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	ctx := t.Context()
	root, err := rig.process.Watch(ctx, sdkgraph.WatchRequest{Root: &sdkgraph.WatchRoot{Target: sdkgraph.Target{Connection: rigConnection, Reference: rigWidget("w1")}}})
	require.NoError(t, err)
	watch, ok := root.(*hostGraphWatch)
	require.True(t, ok)
	watch.unwatch()
	_, err = watch.Recv()
	require.Error(t, err)
	require.NoError(t, root.Close())
	connections := []sdkgraph.WatchConnection{{Connection: rigConnection}, {Connection: "second\nline"}}
	_, _ = rig.process.Changes(ctx, sdkgraph.ChangesRequest{Connections: connections})
	stream, err := rig.process.Watch(ctx, sdkgraph.WatchRequest{Connections: connections})
	if err == nil {
		require.NoError(t, stream.Close())
	}
	events := rig.events.all()
	require.Len(t, events, 3)
	assert.Equal(t, []string{rigConnection}, events[0].Connections)
	for _, event := range events[1:] {
		assert.Equal(t, []string{rigConnection, "second line"}, event.Connections)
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

// recordedConformance is the test that Conform is given: it keeps what Conform reports of the golden reads, by the name of the case that each message begins with, and leaves the watches' own
// failures (which stop the test) to the real one.
type recordedConformance struct {
	testing.TB
	mu     sync.Mutex
	failed map[string]bool
}

func (r *recordedConformance) Errorf(format string, args ...any) {
	// Do not absorb a second failure (in particular a private run ID) just
	// because a golden comparison of this name is already expected to fail.
	if !strings.HasPrefix(format, "%s: the answer differs from the golden fixture\n") {
		r.TB.Errorf(format, args...)
		return
	}
	name := fmt.Sprint(args[0])
	r.mu.Lock()
	r.failed[name] = true
	r.mu.Unlock()
}

// The SDK double fixes a walk edge order and insertion order within a commit.
// Sort only contiguous ties of a single class. The reference stamps the frames
// of a fixture step in the preceding half millisecond (see hostGraphRig.before).
// Check the step and the original chronology before Mask clears timestamps.
func orderChanges[T interface{ GetAt() *timestamppb.Timestamp }](want, got []T, compare func(T, T) int) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if want[i].GetAt() == nil || got[i].GetAt() == nil {
			return false
		}
		at := got[i].GetAt().AsTime()
		if d := want[i].GetAt().AsTime().Sub(at); d < 0 || d > 500*time.Microsecond || i > 0 && at.Before(got[i-1].GetAt().AsTime()) {
			return false
		}
	}
	if compare != nil {
		for _, rows := range [][]T{want, got} {
			for len(rows) != 0 {
				end := 1
				for end < len(rows) && proto.Equal(rows[0].GetAt(), rows[end].GetAt()) {
					end++
				}
				slices.SortFunc(rows[:end], compare)
				rows = rows[end:]
			}
		}
	}
	return true
}

func fixtureOrder(want, got *pb.ChangesResponse) bool {
	return orderChanges(want.GetNodes(), got.GetNodes(), func(a, b *pb.NodeChange) int {
		return cmp.Or(cmp.Compare(a.GetDepth(), b.GetDepth()), strings.Compare(a.GetResource().GetAddressKey(), b.GetResource().GetAddressKey()))
	}) && orderChanges(want.GetEdges(), got.GetEdges(), func(a, b *pb.EdgeChange) int {
		return cmp.Or(strings.Compare(a.GetSource().GetAddressKey(), b.GetSource().GetAddressKey()), strings.Compare(a.GetTarget().GetAddressKey(), b.GetTarget().GetAddressKey()))
	}) && orderChanges(want.GetRuns(), got.GetRuns(), nil)
}

func fixtureChanges(name string, want, got *pb.ChangesResponse) bool {
	if name == "diff_widget" {
		for _, node := range want.GetNodes() {
			if node.GetResource().GetReference().GetAddress().GetId() == "g2" {
				node.Depth = 1
			}
		}
	} else if !fixtureOrder(want, got) {
		return false
	}
	if name != "changes_populations" {
		for _, edge := range want.GetEdges() {
			edge.GetSource().GetReference().Incarnation = nil
			edge.GetTarget().GetReference().Incarnation = nil
		}
	}
	return true
}

func fixtureNeighbourhood(name string, want, got *pb.NeighbourhoodResponse) {
	switch name {
	case "neighbourhood_both":
		for _, message := range []*pb.NeighbourhoodResponse{want, got} {
			slices.SortFunc(message.GetEdges(), func(a, b *pb.Edge) int {
				return cmp.Or(cmp.Compare(a.GetSource(), b.GetSource()), cmp.Compare(a.GetTarget(), b.GetTarget()))
			})
		}
	case "neighbourhood_at_first_commit":
		for _, node := range want.GetNodes() {
			if node.GetResource().GetReference().GetAddress().GetId() == "g2" {
				node.State = string(sdkgraph.NodeRemoved)
			}
		}
	}
}

// Only the expected message is corrected. Nodes, versions and node changes
// carry incarnations. Find matches and edge ends (including Diff) do not.
// In Standard, g2 alone is gone now and is the one neighbour in the diff.
func matchesFixture(golden hostgraphtest.Case, got proto.Message) bool {
	want := golden.Response
	switch fixture := want.(type) {
	case *pb.NeighbourhoodResponse:
		actual, ok := got.(*pb.NeighbourhoodResponse)
		if !ok {
			return false
		}
		fixtureNeighbourhood(golden.Name, fixture, actual)
	case *pb.ChangesResponse:
		actual, ok := got.(*pb.ChangesResponse)
		if !ok || !fixtureChanges(golden.Name, fixture, actual) {
			return false
		}
	case *pb.FindResponse:
		for _, match := range fixture.GetMatches() {
			match.GetResource().GetReference().Incarnation = nil
		}
	}
	hostgraphtest.Mask(got, true)
	hostgraphtest.Mask(want, true)
	return proto.Equal(want, got)
}

func TestHostGraphFixtureExceptionsPreserveUnrelatedFields(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	conn := rig.connect(rig.process)
	cases, err := hostgraphtest.Cases()
	require.NoError(t, err)
	for _, golden := range cases {
		switch golden.Name {
		case "changes_resource", "changes_populations", "diff_widget", "neighbourhood_at_first_commit":
		default:
			continue
		}
		got := golden.Response.ProtoReflect().New().Interface()
		require.NoError(t, conn.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, got))
		switch actual := got.(type) {
		case *pb.ChangesResponse:
			nodes := actual.GetNodes()
			switch golden.Name {
			case "changes_resource":
				nodes[0].GetResource().GetReference().Incarnation = nil
			case "changes_populations":
				nodes[0], nodes[2] = nodes[2], nodes[0]
			case "diff_widget":
				nodes[0].Depth = 2
			}
		case *pb.NeighbourhoodResponse:
			actual.GetNodes()[0].State = "removed"
		}
		assert.False(t, matchesFixture(golden, got), golden.Name)
	}
}

// Check the seven v0.55.0 fixture differences separately before running the
// SDK suite, which retires the process. Loose instants do not relax chronology.
func TestHostGraphConformsToTheSDKContract(t *testing.T) {
	rig := newHostGraphRig(t, false)
	rig.load(hostgraphtest.Standard())
	conn := rig.connect(rig.process)
	known := []string{"neighbourhood_both", "changes_populations", "changes_resource", "find_labels", "find_prefix", "diff_widget", "neighbourhood_at_first_commit"}
	cases, err := hostgraphtest.Cases()
	require.NoError(t, err)
	// The answers of the cases that differ are read first: the contract ends by retiring the process, which answers nothing afterwards.
	for _, golden := range cases {
		if !slices.Contains(known, golden.Name) {
			continue
		}
		got := golden.Response.ProtoReflect().New().Interface()
		require.NoError(t, conn.Invoke(t.Context(), rigServicePath+golden.Method, golden.Request, got), golden.Name)
		if !matchesFixture(golden, got) {
			t.Errorf("%s: more than the known difference\nwant: %s\ngot: %s", golden.Name, protojson.Format(golden.Response), protojson.Format(got))
		}
	}
	recorded := &recordedConformance{TB: t, mu: sync.Mutex{}, failed: make(map[string]bool)}
	hostgraphtest.Conform(recorded, conn, true, &hostGraphDriver{rig: rig, process: rig.process, staged: nil})
	for _, golden := range cases {
		assert.Equal(t, slices.Contains(known, golden.Name), recorded.failed[golden.Name], "%s: the known differences are exactly the cases that differ", golden.Name)
	}
	for name := range recorded.failed {
		assert.Contains(t, known, name, "unexpected fixture failure")
	}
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

// The calls of one plugin run at the limit of its kind of the pool of calls, and wait behind each other when they meet it: one is refused in the end, and the pool keeps its slots.
func TestHostGraphCallsRunUnderTheCallLimitOfAPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newHostGraphRig(t, false)
		rig.load(hostgraphtest.Standard())
		clock := &ingestFakeClock{}
		rig.admission.clock = clock
		limit := access.CallLimit(invocation.KindPlugin)
		releases := make([]func(), 0, limit)
		for range limit {
			release, err := rig.admission.calls.Take(t.Context(), rig.process.principal, nil)
			require.NoError(t, err)
			releases = append(releases, release)
		}
		refused := make(chan error, 3)
		for _, plugin := range []string{"", "foreign"} {
			go func() {
				_, err := rig.process.Info(t.Context(), sdkgraph.InfoRequest{PluginID: plugin, Connection: rigConnection})
				refused <- err
			}()
		}
		go func() {
			_, err := rig.process.Watch(t.Context(), sdkgraph.WatchRequest{Connections: []sdkgraph.WatchConnection{{Connection: rigConnection}}})
			refused <- err
		}()
		synctest.Wait()
		assert.Equal(t, cap(refused), clock.waiting(), "a refusal waits behind the calls of its own plugin too")
		assert.Empty(t, rig.events.all(), "do not audit before charging the generation")
		clock.fire()
		for range cap(refused) {
			assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(<-refused))
		}
		events := rig.events.all()
		require.Len(t, events, cap(refused))
		assert.ElementsMatch(t, [][]string{{rigConnection}, {rigConnection}, nil},
			[][]string{events[0].Connections, events[1].Connections, events[2].Connections}, "only the foreign connection is omitted")
		for _, release := range releases {
			release()
		}
		_, err := rig.process.Info(t.Context(), sdkgraph.InfoRequest{Connection: rigConnection})
		require.NoError(t, err, "the places are given back")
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
