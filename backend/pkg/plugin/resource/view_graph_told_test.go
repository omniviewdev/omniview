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
	opened, err := r.arm.attach(reader.ctx, opener, key, binding, graphVerb{operation: graphquery.OperationFind, decode: nil}, read, detail)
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

// connectionFeed is a read that no verb of the table makes: a feed of the changes of a whole connection, whose deltas also tell the action runs that touched what it follows. It is the one
// place where a delta can carry a run, so it proves what the arm tells of one.
type connectionFeed struct{ connection string }

func (r connectionFeed) target() graphquery.Target {
	return graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: r.connection}, Reference: nil}
}
func (r connectionFeed) targets() []graphquery.Target { return []graphquery.Target{r.target()} }
func (r connectionFeed) validate() error              { return nil }
func (r connectionFeed) feed() bool                   { return true }
func (r connectionFeed) fixed() bool                  { return false }
func (r connectionFeed) smaller() (graphRead, bool)   { return nil, false }
func (r connectionFeed) follow([]graphquery.WatchConnection) graphquery.WatchRequest {
	return watchConnections("p1", r.connection, nil, nil, false)
}

func (r connectionFeed) read(ctx context.Context, q *GraphQueryService, principal invocation.Principal, _ graphquery.Detail) (graphAnswer, error) {
	found, err := q.hub.Find(ctx, principal, graphquery.FindRequest{Target: r.target(), Type: "pods"})
	if err != nil {
		return graphAnswer{}, err
	}
	return pagedAnswer(found, func(m *graphquery.Matches) *graphquery.Page { return &m.Page }), nil
}

// A view carries no detail of an action run, whichever window reads it: what a run says of its session and its parameters is never told through an upstream, and the run's identifier is
// the hub's name for it and never its own. The verbs of the table follow a root, whose deltas hold no run; a feed of a whole connection does, and it is read as the others are.
func TestAViewCarriesNoDetailOfAnActionRunEvenForTheHostsOwnWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		own := rig.hostReader(host)
		opened := rig.attachRead(own, connectionFeed{connection: "busy"}, graphquery.DetailFull)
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
		_, views := up.keep(delta, nil)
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
