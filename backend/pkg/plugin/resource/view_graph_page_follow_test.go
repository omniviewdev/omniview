package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a plugin page's graph binding follows is what the host records, and no more. The feeds (`history`, `changes`) and `info` hold a watch and are woken. Every other read is a snapshot: it holds no watch
// (no changes watch, no live interest, no tick entry), is told that it is not followed, is not woken by a change, and is read again when a reader asks (`refresh`). No page binding takes a live interest. The
// window's own binding of the same read is followed and woken as before.

func connectionTarget(connection string) map[string]any {
	return map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}
}

func countBinding(connection string, types ...string) string {
	return graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "count": map[string]any{"types": types}})
}

func coverageBinding(connection string) string {
	return graphBindingText("coverage", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "type": "pods"})
}

func infoBinding(connection string) string {
	return graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}})
}

func TestEveryReadOfAPageIsASnapshotThatTakesNoWatchAndIsReadAgainOnRefresh(t *testing.T) {
	reads := map[string]struct {
		binding   func(*graphArmRig) string
		operation string
	}{
		"find":          {func(r *graphArmRig) string { return r.findPods("busy") }, graphquery.OperationFind},
		"count":         {func(*graphArmRig) string { return countBinding("busy", "pods") }, graphquery.OperationFind},
		"coverage":      {func(*graphArmRig) string { return coverageBinding("busy") }, graphquery.OperationCoverage},
		"neighbourhood": {func(r *graphArmRig) string { return r.podNeighbourhood("busy", "", "") }, graphquery.OperationNeighbourhood},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				opened := rig.open(reader, asPage(read.binding(rig), "p1"))
				assert.Equal(t, viewdata.FreshnessStale, lastTold(reader, opened).State.Freshness, "it is not followed")
				assert.Empty(t, rig.upstreamOf(reader).token(), "and holds no watch")
				assert.Zero(t, rig.reads(graphquery.OperationWatch), "the hub is not asked for a watch")

				before, told := rig.reads(read.operation), len(reader.window.told(opened.ViewID))
				rig.addPod("busy", rig.busy, "pod-busy-2")
				rig.settle()
				assert.Equal(t, before, rig.reads(read.operation), "a change wakes nothing")
				assert.Len(t, reader.window.told(opened.ViewID), told, "and tells nothing")

				require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
				synctest.Wait()
				assert.Greater(t, rig.reads(read.operation), before, "a refresh reads it again")
				assert.Zero(t, rig.reads(graphquery.OperationWatch), "still no watch")
			})
		})
	}
}

// The feeds of a page follow the history of the resource they are of: a change of it is told as a delta, once, to a binding that says it is live. What else changes in the connection tells nothing.
func TestAPagesFeedsAreToldTheChangesOfTheirResource(t *testing.T) {
	for _, read := range []string{"history", "changes"} {
		t.Run(read, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				opened := rig.open(reader, asPage(graphBindingText(read, map[string]any{"target": rig.podTarget("busy")}), "p1"))
				assert.Equal(t, viewdata.FreshnessLive, lastTold(reader, opened).State.Freshness)
				told := len(reader.window.told(opened.ViewID))

				rig.addPod("busy", rig.busy, "pod-busy-2")
				rig.settle()
				assert.Len(t, reader.window.told(opened.ViewID), told, "another resource tells nothing")

				rig.replacePod("busy", rig.busy, "pod-busy", "uid-busy")
				rig.settle()
				events := reader.window.told(opened.ViewID)
				require.Len(t, events, told+1)
				assert.Equal(t, viewdata.KindDelta, events[told].Kind)
				assert.Contains(t, string(events[told].Graph.Delta), "pod-busy")
			})
		})
	}
}

// A page's info says what the host records of its connection, and follows it: recording that is turned off is told.
func TestAPagesInfoFollowsWhatTheHostRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(infoBinding("busy"), "p1"))
		assert.Equal(t, viewdata.FreshnessLive, lastTold(reader, opened).State.Freshness)
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), `"available":true`)

		rig.settings.silence("p1", "busy", true)
		rig.ingest.SettingsChanged()
		rig.settleState()
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), `"available":false`)
	})
}

// A run of an action that touched the resource is a change of its history that a page is told of, and nothing of the run is in what it is told: the runs are read apart, trimmed.
func TestAPagesFeedSaysThatARunTouchedItsResourceAndNothingOfTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own := rig.hostReader(host)
		opened := rig.open(own, asPage(graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "runs": true}), "p1"))
		told := len(own.window.told(opened.ViewID))

		rig.history.Advance(time.Second)
		run := historyActionRun("uid-busy")
		run.Environment, run.PluginID = rig.busy, "p1"
		run.Started, run.Finished = rig.history.Clock(), rig.history.Clock()
		run.Links[0].Node = graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-busy"}
		// More resources than a delta lists of one run.
		for i := range graphquery.MaxWatchRunLinks {
			link := run.Links[0]
			link.Incarnation, link.Role, link.Disposition = fmt.Sprintf("uid-busy-%d", i), graphhistory.ActionRoleAffected, graphhistory.ActionDispositionAccepted
			run.Links = append(run.Links, link)
		}
		require.NoError(t, rig.history.RecordActionRun(context.Background(), run))
		rig.settle()

		events := own.window.told(opened.ViewID)
		require.Len(t, events, told+1, "the reader is told that something changed")
		var delta graphquery.Delta
		require.NoError(t, json.Unmarshal(events[told].Graph.Delta, &delta))
		assert.Contains(t, string(events[told].Graph.Delta), `"runs":[]`, "the type promises a list")
		assert.Contains(t, string(events[told].Graph.Delta), `"keys":[]`)
		assert.False(t, delta.Truncation.Truncated, "what is cut of a run that a page is not told is nothing of its feed: %v", delta.Truncation)
		assert.NotContains(t, string(events[told].Graph.Delta), run.ActionID)
	})
}

// A feed of a resource whose type the history does not record opens no source for the page, though the same read by the window itself does.
func TestAPagesFeedOpensNoSourceForWhatTheHistoryDoesNotRecord(t *testing.T) {
	for _, read := range []string{"history", "changes"} {
		t.Run(read, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTickService(t)
				r.service.validateReference = func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
				native := invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, r.realm.window), r.realm.window.ID())
				_, scope, err := r.realm.AdmitCaller(native)
				require.NoError(t, err)
				windows := &viewWindows{windows: map[string]application.Window{scope.Principal().Owner(): &viewWindow{id: r.realm.window.ID()}}}
				var arm *GraphViewArm
				delivery := viewdata.NewDelivery(func(owner string) { arm.ResyncOwner(owner) }, func(owner string) { arm.AnnounceOwner(owner) })
				delivery.SetWindows(windows)
				arm = newGraphViewArm(r.service, delivery, newGraphWatchWindows(r.clock), time.Now, viewdata.AfterFunc)
				defer arm.RetireOwner(scope.Principal().Owner())

				reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
					Provider: "p1", Authority: "a", Type: r.request.Changes.Connections[0].Types[0], Scope: nil, ID: "web",
				}, Incarnation: nil}
				binding := graphBindingText(read, map[string]any{"target": graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: r.request.Changes.Connections[0].Connection}, Reference: &reference}})
				open := func(binding string) {
					decoded, decodeErr := viewdata.Decode([]byte(binding))
					require.NoError(t, decodeErr)
					opened, openErr := arm.Open(scope.Context(native), decoded, viewdata.Reader{})
					require.NoError(t, openErr)
					require.NoError(t, arm.Sync(scope.Context(native), opened.ViewID))
					synctest.Wait()
				}
				open(asPage(binding, "p1"))
				assert.Zero(t, r.interests(), "the page's feed")
				open(binding)
				assert.Equal(t, 1, r.interests(), "the window's own")
			})
		})
	}
}

// A find that a refresh reads again tells the answer that holds the new pod.
func TestARefreshOfAPageFindTellsTheNewAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(rig.findPods("busy"), "p1"))
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")
	})
}

// Opening many page bindings asks the hub for no watch; the window's own binding of the same read does, is live, and is woken.
func TestOpeningPageBindingsTakesNoWatchAndTheWindowsOwnBindingIsStillFollowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		page, window := rig.reader(11), rig.reader(12)
		for _, connection := range []string{"busy", "quiet", "busy", "quiet"} {
			rig.open(page, asPage(countBinding(connection, "pods"), "p1"))
			rig.open(page, asPage(rig.findPods(connection), "p1"))
		}
		assert.Zero(t, rig.reads(graphquery.OperationWatch), "no watch was asked of the hub for any page binding")

		opened := rig.open(window, rig.findPods("busy"))
		assert.Equal(t, viewdata.FreshnessLive, lastTold(window, opened).State.Freshness)
		assert.Positive(t, rig.reads(graphquery.OperationWatch))
		reads := rig.reads(graphquery.OperationFind)
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationFind), reads, "the window's own binding is woken")
		assert.Contains(t, viewAnswerOf(t, lastTold(window, opened)), "pod-busy-2")
	})
}

// A page's followed info does not stay ready and live once its window may no longer read the connection.
func TestAPagesFollowedInfoEndsWhenItsWindowLosesTheConnection(t *testing.T) {
	for _, at := range []string{"nudge", "removal"} {
		t.Run(at, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				opened := rig.open(reader, asPage(graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "busy"}}), "p1"))
				require.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), `"available":true`)

				if at == "removal" {
					rig.arm.connectionRemoved("p1", "busy")
				} else {
					resume := rig.hold(graphquery.OperationInfo)
					rig.settings.silence("p1", "busy", true)
					rig.ingest.SettingsChanged()
					rig.settleState()
					rig.refuseConnectionTo(reader.owner, "busy")
					resume()
				}
				synctest.Wait()

				last := lastTold(reader, opened)
				require.NotNil(t, last.State, "the reader is told that the view ended")
				assert.NotEqual(t, viewdata.PhaseReady, last.State.Phase)
				assert.NotEqual(t, viewdata.FreshnessLive, last.State.Freshness)
				assert.Empty(t, rig.upstreamsOf(reader))
			})
		})
	}
}

// A page's feed of one resource covers its neighbourhood: a run on a neighbour that changed nothing wakes it, as the host's boundary admits the neighbour for the window, and a run on a resource outside it does not.
func TestAPagesFeedIsWokenByARunOnANeighbour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own := rig.hostReader(host)
		rig.addPod("busy", rig.busy, "pod-other")
		around, err := rig.queries.Neighbourhood(own.ctx, graphquery.NeighbourhoodRequest{Target: rig.podTarget("busy"), Up: 1, Down: 1, Links: graphquery.LinksOff})
		require.NoError(t, err)
		require.Greater(t, len(around.Nodes), 1, "the pod has a neighbour")
		neighbour := around.Nodes[1].Resource.Reference
		opened := rig.open(own, asPage(graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1}), "p1"))
		told := func() int {
			rig.settle()
			return len(own.window.told(opened.ViewID))
		}
		record := func(id string, node graphhistory.Ref, incarnation string) {
			rig.history.Advance(time.Second)
			run := historyActionRun(incarnation)
			run.RunID, run.Environment, run.PluginID = id, rig.busy, "p1"
			run.Started, run.Finished = rig.history.Clock(), rig.history.Clock()
			run.Links[0].Node = node
			require.NoError(t, rig.history.RecordActionRun(context.Background(), run))
		}
		// The first commit after the view opens is where its watch learns where it stands.
		record("7f1c5e6a-0000-4000-8000-000000000001", graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-other"}, "uid-pod-other")
		before := told()

		record("7f1c5e6a-0000-4000-8000-000000000002", graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-other"}, "uid-pod-other")
		require.Equal(t, before, told(), "a run outside the neighbourhood wakes nobody")

		incarnation := ""
		if neighbour.Incarnation != nil {
			incarnation = *neighbour.Incarnation
		}
		record("7f1c5e6a-0000-4000-8000-000000000003", graphhistory.Ref{Environment: rig.busy, Type: neighbour.Address.Type, Name: neighbour.Address.ID}, incarnation)
		assert.Equal(t, before+1, told(), "a run on the neighbour %s %s does", neighbour.Address.Type, neighbour.Address.ID)
	})
}

// A page asks of a resource by the incarnation it was just drawn with, which the history may not have taken yet: the read finds nothing and the hub takes no watch of it. The feed is read again when the
// history of the connection says something changed, so it does not stay "not found" until the person asks.
func TestAPagesFeedOfAResourceTheHistoryHasNotTakenYetIsReadWhenItDoes(t *testing.T) {
	for _, read := range []string{"changes", "history"} {
		t.Run(read, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				own := rig.hostReader(host)
				target := rig.podTarget("busy")
				reference, incarnation := *target.Reference, "uid-new"
				reference.Incarnation = &incarnation
				target.Reference = &reference
				opened := rig.open(own, asPage(graphBindingText(read, map[string]any{"target": target}), "p1"))
				rig.settle()
				require.Equal(t, viewdata.PhaseNotFound, lastTold(own, opened).State.Phase)

				rig.replacePod("busy", rig.busy, "pod-busy", incarnation)
				rig.settle()
				rig.settle()

				var state viewdata.DataState
				for _, told := range own.window.told(opened.ViewID) {
					if told.State != nil {
						state = *told.State
					}
				}
				assert.Equal(t, viewdata.PhaseReady, state.Phase)
				assert.Equal(t, viewdata.FreshnessLive, state.Freshness, "and is followed from there")
			})
		})
	}
}
