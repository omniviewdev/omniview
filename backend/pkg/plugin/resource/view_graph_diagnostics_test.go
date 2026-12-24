package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Every page of a kind outside the graph reads this way, so it is no failure to log.
func TestAReadOfAKindOutsideTheGraphIsNotLoggedAsAFailure(t *testing.T) {
	logs, logger := recordingLogger()
	q := &GraphHistoryAdmission{log: logger}

	q.reportGraphRead(t.Context(), graphquery.OperationNeighbourhood, time.Now(),
		graphquery.ReadReason("outside_graph").Wrap(resourcev2.NewError("UNSUPPORTED", "outside the graph")))

	require.Empty(t, loggedLines(logs))
}

// Exercise the live provider, the query hub and the view worker under the read deadline.
// The next read fails in another stage. The code alone cannot identify either cause.
func TestGraphViewReportsTheStepThatUsedItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		logs, logger := recordingLogger()
		q := rig.queries
		q.log = logger
		ctrl, _ := newTestControllerWithEmitter(t)
		provider := demandOwnershipTestProvider()
		const private = "private provider payload"
		provider.GetRelationshipsFunc = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]resourcev2.RelationshipDescriptor, error) {
			<-ctx.Done()
			return nil, resourcev2.NewError("UNAVAILABLE", private)
		}
		registerMockPlugin(ctrl, "p1", provider)
		target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod").Target
		root := demandRecord(t, target, "test-pod", "test-peer")
		hub, upkeep := graphquery.New(graphquery.Config{
			Reader: rig.history, Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", "conn-1", historyEnvironment, "native::Pod"))),
			Admit: q.admitLocation, WholePopulation: q.wholePopulation, Gate: graphQueryGate{settings: &historySettings{inactive: true}},
			Depth: func() int { return 2 }, Report: graphQueryReporter{log: logger}, Live: NewGraphLive(ctrl, nil),
		})
		t.Cleanup(upkeep.Close)
		q.hub = hub
		opened := rig.open(reader, graphBindingText("neighbourhood", map[string]any{
			"target": graphquery.Target{PluginID: "p1", Route: target.Route, Reference: &root.Reference}, "up": 1, "down": 1,
		}))
		time.Sleep(q.readTimeout)
		synctest.Wait()
		state := lastTold(reader, opened).State
		require.Equal(t, viewdata.PhaseUnavailable, state.Phase)
		require.NotNil(t, state.Error)
		require.Equal(t, "TIMEOUT", state.Error.Code)
		require.Equal(t, "declarations", state.Error.Reason)
		require.Contains(t, state.Error.Message, "relationship definitions")
		lines := loggedLines(logs)
		require.Len(t, lines, 1)
		require.Contains(t, lines[0], "graph read failed")
		require.Contains(t, lines[0], "operation="+graphquery.OperationNeighbourhood)
		require.Contains(t, lines[0], "stage=live_declarations")
		require.Contains(t, lines[0], "durationMs="+strconv.FormatInt(q.readTimeout.Milliseconds(), 10))
		require.Contains(t, lines[0], "reason=declarations")
		require.Contains(t, lines[0], "code=TIMEOUT")
		require.Contains(t, lines[0], "readKey="+state.Source.Key[len(state.Source.Key)-12:])
		requireNoLeak(t, private, state, lines)
		requireNoLeak(t, "test-pod", lines)
		requireNoLeak(t, reader.owner, lines)
		requireNoLeak(t, state.Source.Key, lines)

		provider.GetRelationshipsFunc = demandFieldRelationships
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		sourceNextOpen(t, provider.scriptedSourceProvider)
		time.Sleep(q.readTimeout)
		synctest.Wait()
		state = lastTold(reader, opened).State
		require.NotNil(t, state.Error)
		require.Equal(t, "TIMEOUT", state.Error.Code)
		require.Equal(t, "population_wait", state.Error.Reason)
		require.Contains(t, state.Error.Message, "resource listing")
		lines = loggedLines(logs)
		require.Len(t, lines, 2)
		require.Contains(t, lines[1], "stage=live_population")

		before := lastTold(reader, opened)
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		sourceNextOpen(t, provider.scriptedSourceProvider)
		time.Sleep(q.readTimeout)
		synctest.Wait()
		again := lastTold(reader, opened)
		require.NotEqual(t, before.Sequence, again.Sequence, "a reader that asked again is told that the read failed again, though the state is the same")
		require.Equal(t, before.State.Error, again.State.Error)

		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		open := sourceNextOpen(t, provider.scriptedSourceProvider)
		demandSnapshot(open, root)
		synctest.Wait()
		state = lastTold(reader, opened).State
		require.Equal(t, viewdata.PhaseReady, state.Phase)
		require.Nil(t, state.Error)
	})
}
