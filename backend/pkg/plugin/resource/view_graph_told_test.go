package resource

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the arm tells a window of what the hub says: the first page of a feed and each delta after it, the detail that the window is told, what an answer that is too large for a window is
// told as, and what the hub says of how far to trust each.

// attachRead opens a view of a read that no verb of the table makes, for the reader, and waits until what the arm owes has been told.
func (r *graphArmRig) attachRead(reader *graphReader, read graphRead, detail graphquery.Detail) viewdata.Opened {
	r.t.Helper()
	admitted, err := r.arm.admitReader(reader.ctx, read.targets())
	require.NoError(r.t, err)
	opener, _ := invocation.FromContext(admitted)
	audience, err := sessionAudience(opener.Principal())
	require.NoError(r.t, err)
	var binding viewdata.GraphBinding
	binding.Read, binding.Request = "find", []byte(`{}`)
	key, err := viewdata.KeyOf(audience, binding, detail)
	require.NoError(r.t, err)
	opened, err := r.arm.attach(reader.ctx, opener, key, binding, graphVerb{operation: graphquery.OperationFind, decode: nil}, read, detail, "")
	require.NoError(r.t, err)
	require.NoError(r.t, r.arm.Sync(reader.ctx, opened.ViewID))
	synctest.Wait()
	return opened
}

// A feed tells the first page, and then each delta of the watch in the order the watch told them, in one generation of the view; a delta carries no cursor of the watch, which stays with the
// upstream. A delta that says reset reads the first page again, which every reader is told as a view built again: a reset, and the first page as the first event of a new generation.
func TestAFeedTellsItsFirstPageAndThenEachDeltaInOrderAndAResetReadsItAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 0, "down": 0}))
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)), "the first page")

		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		rig.tick()
		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta, viewdata.KindDelta}, kindsOf(told), "each delta of the watch, after the first page")
		for i, event := range told {
			assert.Equal(t, []string{"1", "2", "3"}[i], event.Sequence, "in order, in one generation")
			assert.Equal(t, told[0].ViewGeneration, event.ViewGeneration)
		}
		var delta graphquery.Delta
		require.NoError(t, json.Unmarshal(told[1].Graph.Delta, &delta))
		require.Len(t, delta.Nodes, 1)
		assert.Equal(t, graphquery.ChangeModified, delta.Nodes[0].Kind)
		assert.Equal(t, "pod-busy", delta.Nodes[0].Resource.Reference.Address.ID)
		assert.Empty(t, delta.Cursor, "the cursor the watch goes on from is the hub's, sealed for its holder: it stays with the upstream")
		assert.Equal(t, "changes", told[1].Graph.Read)
		assert.Contains(t, string(told[1].Graph.Delta), `"cursor":""`, "the member says nothing")

		// A late reader is told the first page and every delta since, in a generation of its own, and the readers that are there are told nothing again.
		late := rig.open(reader, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 0, "down": 0}))
		assert.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta, viewdata.KindDelta}, kindsOf(reader.window.told(late.ViewID)))
		assert.Len(t, reader.window.told(opened.ViewID), 3)

		rig.tick()
		rig.ingest.environmentCleared(rig.busy)
		rig.settle()
		told = reader.window.told(opened.ViewID)
		require.GreaterOrEqual(t, len(told), 5)
		tail := told[len(told)-2:]
		assert.Equal(t, []string{viewdata.KindReset, viewdata.KindAnswer}, kindsOf(tail), "the view is built again, and the first page is read again")
		assert.NotEqual(t, told[0].ViewGeneration, tail[1].ViewGeneration, "in a new generation")
		assert.Equal(t, "1", tail[1].Sequence)
		assert.Equal(t, "resync", tail[0].Reset.Reason)
	})
}

// The cursor of the next page of an answer is the hub's too, sealed for the holder that read it: a window is told the answer of a page that has another without it, and the hub's own
// truncation says that there are more.
func TestNoCursorOfTheHubReachesAWindowInAnAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		target := rig.podTarget("busy")
		rig.changePod(t, "busy", rig.busy)
		rig.tick()
		rig.changePod(t, "busy", rig.busy)
		request := map[string]any{"target": target, "up": 0, "down": 0, "limit": 1}
		page, err := rig.a.service.Changes(rig.a.ctx, graphquery.ChangesRequest{Target: target, Limit: 1})
		require.NoError(t, err)
		require.NotEmpty(t, page.Next, "the hub gives the page it cuts a cursor for the next")

		opened := rig.open(reader, graphBindingText("changes", request))
		told := reader.window.told(opened.ViewID)
		require.NotEmpty(t, told)
		var answer graphquery.Changes
		require.NoError(t, json.Unmarshal(told[0].Graph.Answer, &answer))
		assert.Empty(t, answer.Next, "a window is told no cursor of the hub's")
		assert.True(t, answer.Truncation.Truncated, "and is told by the hub's own mark that the page is cut")
		assert.Equal(t, viewdata.TruncationLimit, told[0].State.Truncated)
	})
}

// The authenticated window of the host and every other window of the person read apart: the key holds the detail that a reader is told, and what the hub tells a window of its own it tells
// this reader by the hub's own rule, with the principal of the window.
func TestTheHostsOwnWindowAndEveryOtherWindowAreToldAsTheHubTellsThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own, other := rig.hostReader(host), rig.reader(12)
		info := graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "busy"}})
		fromHost, fromOther := rig.open(own, info), rig.open(other, info)

		require.Len(t, rig.arm.upstreams, 2, "one upstream for each window")
		details := make(map[graphquery.Detail]string)
		for key, up := range rig.arm.upstreams {
			details[up.detail] = key.key.String()
		}
		require.Len(t, details, 2, "told two details")
		assert.Contains(t, details[graphquery.DetailFull], "/full/", "the key says the detail")
		assert.NotContains(t, details[graphquery.DetailTrimmed], "/full")

		assert.Contains(t, firstTold(own, fromHost).State.Source.Key, "/full/", "the state names the key of the upstream that tells it")
		assert.NotContains(t, firstTold(other, fromOther).State.Source.Key, "/full")
		for _, told := range []viewdata.Event{firstTold(own, fromHost), firstTold(other, fromOther)} {
			var info GraphQueryInfo
			require.NoError(t, json.Unmarshal(told.Graph.Answer, &info))
			assert.True(t, info.Available)
			assert.NotNil(t, info.Recording, "what the host records of the connection is told with what the hub says of the history")
		}
		var trimmed GraphQueryInfo
		require.NoError(t, json.Unmarshal(firstTold(other, fromOther).Graph.Answer, &trimmed))
		assert.Zero(t, trimmed.Size, "no size of what the host keeps is told to a window that is not the host's own")
		assert.Zero(t, trimmed.Usage)
	})
}

// The Graph page follows this feed outside Explore. Its first page is only a signal; subsequent changes come from the watch, never from polling the page again.
func TestGraphConnectionChangesFeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("changes", map[string]any{
			"connections": []map[string]string{{"pluginID": "p1", "connection": "busy"}}, "from": rig.history.Clock(), "limit": 1,
		}))
		first := firstTold(reader, opened)
		require.Equal(t, viewdata.KindAnswer, first.Kind)
		require.Equal(t, viewdata.FreshnessLive, first.State.Freshness)
		require.Equal(t, 1, rig.slotsHeld(reader.owner))
		next := rig.reads(operationWatchNext)
		rig.changePod(t, "quiet", rig.quiet)
		rig.settle()
		assert.Equal(t, next, rig.reads(operationWatchNext), "nothing outside the connection wakes the watch")

		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta}, kindsOf(told))
		assert.Equal(t, first.ViewGeneration, told[1].ViewGeneration)
		assert.Contains(t, string(told[1].Graph.Delta), "pod-busy")
		require.NoError(t, rig.arm.Close(reader.ctx, opened.ViewID))
		assert.Zero(t, rig.slotsHeld(reader.owner))
	})
}

// A configured connection can be idle when the page opens or stop while the page is following it. Neither is a loss of permission.
func TestGraphConnectionChangesSurviveDisconnectAndOpenBeforeConnect(t *testing.T) {
	for _, connection := range []string{"busy", "waiting"} {
		t.Run(connection, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				opened := rig.open(reader, graphBindingText("changes", map[string]any{
					"connections": []map[string]string{{"pluginID": "p1", "connection": connection}}, "from": rig.history.Clock(), "limit": 1,
				}))
				up := rig.upstreamOf(reader)
				require.NotEmpty(t, up.token())
				if connection == "busy" {
					rig.changePod(t, connection, rig.busy)
					rig.settle()
					require.Equal(t, viewdata.KindDelta, lastTold(reader, opened).Kind)
					// Fence the old source sessions before dropping the ingest's interests, as the controller does on stop.
					release, err := rig.ingest.ctrl.fenceStoppedRoute(nil, "p1", connection, nil)
					require.NoError(t, err)
					rig.ingest.connectionStopped("p1", connection)
					rig.ingest.ctrl.sources.closeConnectionInterests("p1", connection)
					release()
					delete(rig.sessions, connection+"/pods")
					delete(rig.sessions, connection+"/nodes")
					rig.settle()
				}
				require.Equal(t, 1, rig.slotsHeld(reader.owner))
				require.Same(t, up, rig.upstreamOf(reader))
				before := reader.window.told(opened.ViewID)
				rig.changePod(t, "quiet", rig.quiet)
				rig.settle()
				require.Equal(t, before, reader.window.told(opened.ViewID), "an idle connection is not a watch of everything")

				rig.ingest.connectionReady("p1", connection)
				nodes, pods := rig.session(t, connection, "nodes"), rig.session(t, connection, "pods")
				ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
				ingestSnapshot(pods, resourcev2.EnumerationExhausted, rig.pod(connection, "connected"))
				synctest.Wait()
				require.True(t, rig.observed(connection, "pods"))
				require.True(t, rig.history.Drain(time.Minute))
				rig.settle()
				resumed := lastTold(reader, opened)
				require.Equal(t, viewdata.KindAnswer, resumed.Kind)
				require.NotEqual(t, before[len(before)-1].ViewGeneration, resumed.ViewGeneration)

				// A watch that had no cursor gets a reach reset on its first Next. The page hears that change too, and thereafter receives deltas.
				environment := rig.sink.named(connection)
				rig.tick()
				rig.changePod(t, connection, environment)
				rig.settle()
				changed := lastTold(reader, opened)
				require.NotNil(t, changed.Graph)
				require.NotEqual(t, resumed, changed)
				rig.tick()
				rig.changePod(t, connection, environment)
				rig.settle()
				last := lastTold(reader, opened)
				require.Equal(t, viewdata.KindDelta, last.Kind)
				assert.Equal(t, changed.ViewGeneration, last.ViewGeneration)
				assert.NotEqual(t, changed.Sequence, last.Sequence)
				assert.Contains(t, string(last.Graph.Delta), "pod-"+connection)
				for _, event := range reader.window.told(opened.ViewID) {
					if event.State != nil {
						assert.NotEqual(t, viewdata.PhaseDenied, event.State.Phase)
					}
				}
				require.NoError(t, rig.arm.Close(reader.ctx, opened.ViewID))
				assert.Zero(t, rig.slotsHeld(reader.owner))
			})
		})
	}
}

// Only a committed removal, never a stopped connection or a removal that failed, ends the views. A later connection can reuse the name but never the watch.
func TestGraphConnectionChangesEndWhenTheConnectionIsRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		native, page := rig.reader(11), rig.reader(12)
		rig.windows.windows[page.owner] = &watchPage{watchWindow: newWatchWindow(12), client: "page"}
		one, two := rig.open(native, changesInBoth), rig.open(native, changesInBoth)
		pending := rig.open(page, changesInBoth)
		first, last := rig.viewOf(one), rig.viewOf(pending)
		up, other := rig.upstreamOf(native), rig.upstreamOf(page)
		remaining := rig.open(native, graphBindingText("changes", map[string]any{"connections": []map[string]string{{"pluginID": "p1", "connection": "quiet"}}}))
		require.NotEmpty(t, up.token())
		require.NotEmpty(t, other.token())

		rig.ingest.connectionRemoving("p1", "busy")
		rig.ingest.connectionKept("p1", "busy")
		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		require.Equal(t, viewdata.KindDelta, lastTold(native, one).Kind)

		rig.ingest.connectionRemoving("p1", "busy")
		rig.ingest.connectionRemoved("p1", "busy", "Busy")
		rig.settle()
		checkEnd := func(event viewdata.Event) {
			t.Helper()
			require.Equal(t, viewdata.KindStatus, event.Kind)
			require.NotNil(t, event.State)
			assert.Equal(t, viewdata.PhaseNotFound, event.State.Phase)
			assert.Nil(t, event.Graph)
		}
		for _, opened := range []viewdata.Opened{one, two} {
			checkEnd(lastTold(native, opened))
			require.Equal(t, "NOT_FOUND", graphErrorCode(rig.arm.Sync(native.ctx, opened.ViewID)))
		}
		require.Empty(t, up.token())
		require.Empty(t, other.token())
		assert.Equal(t, 1, rig.slotsHeld(native.owner))
		assert.Zero(t, rig.slotsHeld(page.owner))
		pulled := rig.delivery.Pull(page.owner, []string{pending.ViewID}, map[string]string{pending.ViewID: pending.PullCursor})
		require.Len(t, pulled.Events, 1, "the old page and deltas are withdrawn before the final status")
		checkEnd(pulled.Events[0])
		assert.Equal(t, "1", pulled.Events[0].Sequence, "the page never received the earlier generation")
		assert.True(t, first.Standing().Closed)
		retry := rig.delivery.Pull(page.owner, []string{pending.ViewID}, map[string]string{pending.ViewID: pending.PullCursor})
		assert.Equal(t, pulled, retry)
		rig.delivery.Pull(page.owner, []string{pending.ViewID}, pulled.Cursors)
		synctest.Wait()
		assert.True(t, last.Standing().Closed, "once acknowledged, a terminal view needs no further delivery")

		rig.ingest.connectionReady("p1", "busy")
		rig.changePod(t, "quiet", rig.quiet)
		rig.settle()
		checkEnd(lastTold(native, one))
		assert.Equal(t, viewdata.KindDelta, lastTold(native, remaining).Kind)
	})
}

func TestGraphConnectionChangesShareOneWatchPerEffectiveSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		busy := map[string]any{"pluginID": "p1", "connection": "busy"}
		quiet := map[string]any{"pluginID": "p1", "connection": "quiet"}
		missing := map[string]any{"pluginID": "p1", "connection": "removed"}
		pods := map[string]any{"pluginID": "p1", "connection": "busy", "types": []string{"pods"}}
		nodes := map[string]any{"pluginID": "p1", "connection": "busy", "types": []string{"nodes"}}
		open := func(named ...map[string]any) viewdata.Opened {
			return rig.open(reader, graphBindingText("changes", map[string]any{"connections": named}))
		}
		one, two := open(busy, quiet), open(quiet, busy)
		three := open(busy, missing, quiet, busy)
		require.Len(t, rig.upstreamsOf(reader), 1)
		assert.Equal(t, 1, rig.readsOf(graphquery.OperationWatch, ""))
		open(busy)
		open(busy, busy)
		require.Len(t, rig.upstreamsOf(reader), 2, "a duplicate alone must not add a second connection")
		typed := open(pods, nodes)
		open(nodes, pods, pods)
		require.Len(t, rig.upstreamsOf(reader), 3, "different filters on the same connection must survive deduplication")
		page := viewAnswerOf(t, firstTold(reader, typed))
		assert.Contains(t, page, "pod-busy")
		assert.Contains(t, page, "node-1")
		open(map[string]any{"pluginID": "p1", "connection": "busy", "types": []string{"nodes", "pods"}})
		open(map[string]any{"pluginID": "p1", "connection": "busy", "types": []string{"pods", "nodes"}})
		require.Len(t, rig.upstreamsOf(reader), 4, "the order of the types does not change the watch")
		rig.changePod(t, "quiet", rig.quiet)
		rig.settle()
		for _, opened := range []viewdata.Opened{one, two, three} {
			assert.Equal(t, viewdata.KindDelta, lastTold(reader, opened).Kind)
		}
		assert.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(typed.ViewID)))
	})
}

func TestGraphConnectionChangesReadAndWatchOnlyEachWindowsConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		wide, narrow := rig.reader(11), rig.reader(12)
		rig.refuseConnectionTo(narrow.owner, "busy")
		binding := graphBindingText("changes", map[string]any{"connections": []graphquery.WatchConnection{
			{PluginID: "p1", Connection: "busy", Types: []string{}}, {PluginID: "p1", Connection: "absent", Types: []string{}}, {PluginID: "p1", Connection: "quiet", Types: []string{"pods"}},
		}})
		one := rig.open(narrow, binding)
		page := viewAnswerOf(t, firstTold(narrow, one))
		assert.Contains(t, page, "pod-quiet")
		assert.NotContains(t, page, "busy")
		assert.NotContains(t, page, "absent")
		assert.Zero(t, rig.readsOf(graphquery.OperationWatch, "absent"))
		assert.Zero(t, rig.readsOf(graphquery.OperationChanges, "absent"))
		assert.Positive(t, rig.readsOf(graphquery.OperationWatch, "quiet"))

		two := rig.open(wide, binding)
		require.NotSame(t, rig.upstreamOf(wide), rig.upstreamOf(narrow))
		page = viewAnswerOf(t, firstTold(wide, two))
		assert.Contains(t, page, "pod-busy")
		assert.Contains(t, page, "pod-quiet")
		assert.NotContains(t, page, "absent")
		rig.changePod(t, "busy", rig.busy)
		rig.settle()
		assert.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta}, kindsOf(wide.window.told(two.ViewID)))
		assert.Equal(t, []string{viewdata.KindAnswer}, kindsOf(narrow.window.told(one.ViewID)))
		rig.changePod(t, "quiet", rig.quiet)
		rig.settle()
		told := narrow.window.told(one.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta}, kindsOf(told))
		assert.Contains(t, string(told[1].Graph.Delta), "pod-quiet")
	})
}

func TestGraphConnectionChangesRefuseMissingAndDeniedAlikeWithoutAView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.refuseConnectionTo(reader.owner, "busy")
		busy := graphquery.WatchConnection{PluginID: "p1", Connection: "busy", Types: []string{}}
		missing := graphquery.WatchConnection{PluginID: "p1", Connection: "absent", Types: []string{}}
		var refused string
		for _, connections := range [][]graphquery.WatchConnection{{missing}, {busy}, {busy, missing}} {
			_, err := rig.openOnly(reader, graphBindingText("changes", map[string]any{"connections": connections}))
			require.Equal(t, "NOT_FOUND", graphErrorCode(err))
			if refused == "" {
				refused = err.Error()
			}
			require.EqualError(t, err, refused)
		}
		assert.Empty(t, rig.upstreamsOf(reader))
		assert.Zero(t, rig.slotsHeld(reader.owner))
		assert.Zero(t, rig.reads(graphquery.OperationWatch), "no empty watch of every connection")
	})
}

func TestGraphConnectionChangesValidateBeforeAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		connection := graphquery.WatchConnection{PluginID: "p1", Connection: "busy", Types: []string{}}
		many := make([]graphquery.WatchConnection, graphquery.MaxWatchTargets+1)
		for i := range many {
			many[i] = connection
		}
		for _, request := range []map[string]any{
			{"connections": many},
			{"connections": many[:1], "target": rig.podTarget("busy")},
			{"connections": many[:1], "up": 1},
			{"connections": many[:1], "from": "20", "to": "10"},
			{"connections": []graphquery.WatchConnection{{PluginID: "p1", Connection: "quiet", Types: []string{""}}}},
		} {
			_, err := rig.openOnly(reader, graphBindingText("changes", request))
			require.Equal(t, "INVALID_REQUEST", graphErrorCode(err))
		}
		assert.Zero(t, rig.reads(viewdata.OperationOpen))
		assert.Zero(t, rig.slotsHeld(reader.owner))
	})
}

// A page of one need not name every connection admitted for the feed. Losing either one must still stop delivery at both sinks, including a retry of an already offered page.
func TestGraphConnectionChangesRecheckAllConnectionsAtHandOffAndPull(t *testing.T) {
	for _, lost := range []string{"busy", "quiet"} {
		t.Run(lost+"/native", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
				rig.arm.delivery = gate
				opened, err := rig.openOnly(reader, changesInBoth)
				require.NoError(t, err)
				synctest.Wait()
				require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID))
				<-gate.entered
				rig.refuseConnectionTo(reader.owner, lost)
				close(gate.resume)
				synctest.Wait()
				told := reader.window.told(opened.ViewID)
				require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told))
				assert.Equal(t, viewdata.PhaseDenied, told[0].State.Phase)
				assert.Nil(t, told[0].Graph)
				assert.Zero(t, rig.slotsHeld(reader.owner))
			})
		})
		t.Run(lost+"/page", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				rig.windows.windows[reader.owner] = &watchPage{watchWindow: newWatchWindow(11), client: "page"}
				opened := rig.open(reader, changesInBoth)
				pull := func() []viewdata.Event {
					return rig.delivery.Pull(reader.owner, []string{opened.ViewID}, map[string]string{opened.ViewID: opened.PullCursor}).Events
				}
				require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(pull()))
				rig.refuseConnectionTo(reader.owner, lost)
				for _, event := range pull() {
					assert.Nil(t, event.Graph, "a retry of the same cursor must not replay the page")
				}
				synctest.Wait()
				assert.Zero(t, rig.slotsHeld(reader.owner))
			})
		})
	}
}

const changesInBoth = `{"binding":"omniview.binding/v1","source":"graph","read":"changes","request":{"connections":[{"pluginID":"p1","connection":"busy"},{"pluginID":"p1","connection":"quiet"}],"limit":1}}`

func TestGraphFeedReleasesTheTapOfAnUnknownWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy")}))
		up := rig.upstreamOf(reader)
		lost := up.token()
		require.NotEmpty(t, lost)
		require.NoError(t, rig.queries.Unwatch(reader.ctx, lost))
		up.nudge()
		synctest.Wait()
		require.NotEmpty(t, up.token())
		require.NotEqual(t, lost, up.token(), "the hub no longer knew the token, so the arm took another watch")
		require.NoError(t, rig.arm.Close(reader.ctx, opened.ViewID))
		windows := rig.ingest.watchFeed().windows
		windows.mu.Lock()
		defer windows.mu.Unlock()
		assert.Empty(t, windows.taps)
	})
}

// A view carries no detail of an action run, whichever window reads it: what a run says of its session and its parameters is never told through an upstream, and the run's identifier is
// the hub's name for it and never its own. A watch of a whole connection follows the runs that touched its resources.
func TestAViewCarriesNoDetailOfAnActionRunEvenForTheHostsOwnWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own := rig.hostReader(host)
		opened := rig.open(own, graphBindingText("changes", map[string]any{"connections": []map[string]string{{"pluginID": "p1", "connection": "busy"}}}))
		up := rig.upstreamOf(own)
		require.True(t, rig.queries.ownWindow(rig.admitted(own)), "the reader is the authenticated window of the host")

		rig.history.Advance(time.Second)
		run := historyActionRun("uid-busy")
		run.Environment, run.PluginID = rig.busy, "p1"
		run.Started, run.Finished = rig.history.Clock(), rig.history.Clock()
		run.Links[0].Node = graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-busy"}
		require.NoError(t, rig.history.RecordActionRun(context.Background(), run))
		up.nudge()
		synctest.Wait()

		told := own.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindDelta}, kindsOf(told))
		var delta graphquery.Delta
		require.NoError(t, json.Unmarshal(told[1].Graph.Delta, &delta))
		require.Len(t, delta.Runs, 1, "the run that touched the pod is told")
		assert.Empty(t, delta.Runs[0].SessionLabel)
		assert.Empty(t, delta.Runs[0].ParamsHash)
		assert.NotEqual(t, run.RunID, delta.Runs[0].RunID)
		assert.NotContains(t, string(told[1].Graph.Delta), run.RunID)
	})
}

// admitted is the context of the admission of the reader, as the arm makes it.
func (r *graphArmRig) admitted(reader *graphReader) context.Context {
	r.t.Helper()
	admitted, err := r.queries.boundary.Admit(reader.ctx, graphquery.OperationFind, invocation.Target{})
	require.NoError(r.t, err)
	return admitted
}

// bigRead is a read that no verb of the table makes: it answers a value of the size that the test says, and a smaller one when it is asked for a smaller page.
type bigRead struct {
	connection string
	bytes      int
	pages      *atomic.Int32
	cuts       bool
}

func (r bigRead) target() graphquery.Target {
	return graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: r.connection}, Reference: nil}
}
func (r bigRead) targets() []graphquery.Target { return []graphquery.Target{r.target()} }
func (r bigRead) validate() error              { return nil }
func (r bigRead) feed() bool                   { return false }
func (r bigRead) fixed() bool                  { return true }
func (r bigRead) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	return watchConnections("p1", r.connection, nil, nil, false)
}

func (r bigRead) smaller() (graphRead, bool) {
	if !r.cuts {
		return nil, false
	}
	r.bytes /= 2
	return r, true
}

func (r bigRead) read(context.Context, *GraphQueryService, invocation.Principal, graphquery.Detail) (graphAnswer, error) {
	r.pages.Add(1)
	var answer graphAnswer
	answer.value = struct {
		Padding string `json:"padding"`
	}{Padding: strings.Repeat("x", r.bytes)}
	answer.observed.Truncation = graphquery.Truncation{Truncated: r.bytes < maxGraphAnswerBytes*3, Causes: []graphquery.Cause{graphquery.CauseNodes}}
	return answer, nil
}

// An answer that is too large for a window to be told is read again with a smaller page where the read has one, and the hub's own truncation says that it was cut; where the read has none,
// there is no answer, and the window is told that it is over the limit. The event would otherwise never leave the delivery, whose batches are bounded.
func TestAnAnswerThatIsTooLargeForAWindowIsCutByTheReadOrIsNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		pages := new(atomic.Int32)
		cut := rig.attachRead(reader, bigRead{connection: "busy", bytes: maxGraphAnswerBytes * 3, pages: pages, cuts: true}, graphquery.DetailTrimmed)

		told := reader.window.told(cut.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(told))
		assert.LessOrEqual(t, len(told[0].Graph.Answer), maxGraphAnswerBytes, "what is told fits what a window is told")
		assert.Equal(t, int32(3), pages.Load(), "read at three times the limit, at half of that, and at a quarter, which fits")
		assert.Equal(t, viewdata.PhaseReady, told[0].State.Phase)
		assert.Equal(t, viewdata.TruncationLimit, told[0].State.Truncated, "the hub's own mark says that it was cut")
		assert.Less(t, len(told[0].Graph.Answer)+viewdata.StateBytes, viewdata.BatchBytes)
	})

	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		pages := new(atomic.Int32)
		over := rig.attachRead(reader, bigRead{connection: "busy", bytes: maxGraphAnswerBytes * 2, pages: pages, cuts: false}, graphquery.DetailTrimmed)

		told := reader.window.told(over.ViewID)
		require.Equal(t, []string{viewdata.KindStatus}, kindsOf(told), "no answer is told")
		assert.Nil(t, told[0].Graph)
		assert.Equal(t, viewdata.PhaseFailed, told[0].State.Phase)
		require.NotNil(t, told[0].State.Error)
		assert.Equal(t, "RESOURCE_LIMIT", told[0].State.Error.Code)
		assert.Equal(t, int32(1), pages.Load(), "a read that has no smaller page is read once")
	})
}

// A feed's deltas say how far to trust it as the first page does: a delta that says a population was not observed, or that a connection was not read, makes what the reader holds partial,
// and a bound that cut it makes it truncated, until the first page is read again. Whatever the hub said first is not forgotten, and the instant is the latest.
func TestWhatTheHubSaysInADeltaMovesTheStateOfAFeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("history", map[string]any{"target": rig.podTarget("busy")}))
		up := rig.upstreamOf(reader)
		first := lastTold(reader, opened)
		require.NotNil(t, first.State)
		require.Equal(t, viewdata.CoverageComplete, first.State.Coverage)
		require.Equal(t, viewdata.FreshnessLive, first.State.Freshness)

		var delta graphquery.Delta
		delta.Coverage.Skipped = []graphquery.Skipped{{Plugin: "p1", Connection: "elsewhere", Reason: graphquery.SkipNeverRecorded}}
		delta.Truncation = graphquery.Truncation{Truncated: true, Causes: []graphquery.Cause{graphquery.CauseScan}}
		delta.Settled = "1700000000000042"
		_, views := up.keep(up.token(), delta, nil)
		for _, v := range views {
			v.signal()
		}
		synctest.Wait()

		told := lastTold(reader, opened)
		require.NotNil(t, told.State)
		assert.Equal(t, viewdata.KindStatus, told.Kind, "a delta that tells nothing moves the state, and tells that")
		assert.Equal(t, viewdata.CoveragePartial, told.State.Coverage, "a connection that was not read is a gap in what the reader holds")
		assert.Equal(t, viewdata.TruncationBudget, told.State.Truncated, "and the bound that cut the work of the delta cuts what it says")
		assert.Equal(t, viewdata.FreshnessStale, told.State.Freshness, "nothing recorded of the connection wakes the watch")
		assert.Equal(t, int64(1700000000000042), told.State.AsOf.UnixMicro(), "the instant is the delta's")
	})
}

// An info says the connections it did not read in its coverage, as every other answer does: what an info says of a connection that is not connected is not the whole of what was asked.
func TestAnInfoThatSkipsAConnectionIsPartialAndNeverReadsComplete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "nowhere"}}))

		told := firstTold(reader, opened)
		var info GraphQueryInfo
		require.NoError(t, json.Unmarshal(told.Graph.Answer, &info))
		require.NotEmpty(t, info.Skipped, "the hub says that it did not read the connection")
		require.NotNil(t, told.State)
		assert.Equal(t, viewdata.CoveragePartial, told.State.Coverage, "what was asked is not all of what is told")
	})
}
