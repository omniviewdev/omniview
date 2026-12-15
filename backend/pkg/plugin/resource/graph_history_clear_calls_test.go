package resource

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
)

// A window lists the connections whose history it may clear, with the others that record the same history, and a person chooses to clear
// one. Only a window of the host may list or choose, because a choice deletes recorded history for good.

func TestListClearableSaysWhatStandsOfEveryConnectionThatHasAHistoryRecordingOnOrOffAndWhoHasItToo(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.records("acme", "west", "pods")
	recordsInto(rig.details, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "pods")
	rig.records("acme", "idle", "pods")
	rig.settings.turnOff("acme", "idle")

	listed, err := rig.service.ListClearable(context.Background())

	require.NoError(t, err)
	require.Len(t, listed, 4, "a connection whose recording is off is listed: what it recorded is there to delete")
	assert.Equal(t, []string{"east", "idle", "north", "west"}, []string{listed[0].Connection, listed[1].Connection, listed[2].Connection, listed[3].Connection})
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "idle"}, {PluginID: "acme", Connection: "west"}}, listed[0].Also, "east is told of the two that have its history too, the one whose recording is off among them")
	assert.Equal(t, []GraphHistoryCoveredConnection{}, listed[2].Also, "north shares with nobody: an empty list, never null")
	assert.Equal(t, GraphHistoryClearIdle, listed[0].State)
	for _, one := range listed {
		assert.True(t, one.Clearable, one.Connection)
	}

	empty, err := newClearRigOf(t).service.ListClearable(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, empty, "a window is sent an empty list, never null")
	assert.Empty(t, empty)
}

func TestAPersonClearsTheHistoryOfAConnectionAndOfEveryConnectionThatSharesIt(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.records("acme", "west", "pods")
	recordsInto(rig.details, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "pods")
	ctx := context.Background()

	_, err := rig.service.ClearHistory(ctx, clearRequestOf("acme", "east"))
	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err), "a person who was not told of west is not asked to delete its history")
	_, err = rig.service.ClearHistory(ctx, clearRequestOf("acme", "east", "acme/west", "acme/north"))
	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err), "nor is one who was told of a connection that does not share it")
	assert.Empty(t, rig.service.maintenance.wake, "nothing was chosen, so the loop is not woken")
	_, found := clearStateOf(rig.details, "env-1")
	require.False(t, found)

	answer, err := rig.service.ClearHistory(ctx, clearRequestOf("acme", "east", "acme/west"))

	require.NoError(t, err)
	assert.Equal(t, "east", answer.Connection)
	assert.Equal(t, GraphHistoryClearing, answer.State, "the answer says the clearing has begun: it does not wait for it")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "west"}}, answer.Also)
	assert.Len(t, rig.service.maintenance.wake, 1, "the loop that deletes is woken, so that a clearing does not wait for its next look")
	assert.True(t, rig.ingest.clearing("env-1"), "and the history is closed to every read at once")
	assert.False(t, rig.ingest.clearing("env-2"))

	listed, err := rig.service.ListClearable(ctx)
	require.NoError(t, err)
	assert.Equal(t, []GraphHistoryClearState{GraphHistoryClearing, GraphHistoryClearIdle, GraphHistoryClearing}, []GraphHistoryClearState{listed[0].State, listed[1].State, listed[2].State}, "east and west say so, and north, which records another history, does not")

	again, err := rig.service.ClearHistory(ctx, clearRequestOf("acme", "west", "acme/east"))
	require.NoError(t, err, "a second window that chose too asks for what is done already")
	assert.Equal(t, GraphHistoryClearing, again.State)
	assert.Equal(t, graphhistory.InstantOf(rig.clock.Now()), rig.state(t, "env-1").Decided)
}

func TestOnlyAWindowOfTheHostMayListOrClearAHistory(t *testing.T) {
	for name, realm := range map[string]invocation.ContextScope{"a caller that is not a window": invocation.NewScope(invocation.KindHost), "a window of the host": invocation.NewScope(invocation.KindWindow)} {
		rig := newClearRig(t, appstate.NewTestService(t).RootDir(), maintenanceNow(), realm)
		rig.records("acme", "east", "pods")
		allowed := name == "a window of the host"

		_, listErr := rig.service.ListClearable(context.Background())
		_, clearErr := rig.service.ClearHistory(context.Background(), clearRequestOf("acme", "east"))
		_, retryErr := rig.service.RetryClearing(context.Background(), clearRequestOf("acme", "east").Target)

		if allowed {
			require.NoError(t, listErr, name)
			require.NoError(t, clearErr, name)
			require.NoError(t, retryErr, name)
			continue
		}
		assert.Equal(t, "FORBIDDEN", codeOf(t, listErr), name)
		assert.Equal(t, "FORBIDDEN", codeOf(t, clearErr), name)
		assert.Equal(t, "FORBIDDEN", codeOf(t, retryErr), name)
		_, found := clearStateOf(rig.details, "env-1")
		assert.False(t, found, name+": and nothing was chosen")
		assert.False(t, rig.ingest.clearing("env-1"), name)
		assert.Empty(t, rig.service.maintenance.wake, name+": nor the loop woken")
	}
}

func TestAChoiceToClearThatIsNotValidOrNotAboutAHistoryTheHostKnowsIsRefusedAndChangesNothing(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	recordsInto(rig.details, "acme", "other", "env-3", GraphHistoryDetailsRecorded, "pods")
	rig.settings.turnOff("acme", "other")
	recordsInto(rig.details, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "pods")
	tooMany := make([]string, graphHistoryDetailsConnections+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("acme/c%d", i)
	}
	withResource := clearRequestOf("acme", "east")
	reference := historyPod("web-0")
	withResource.Target.Reference = &reference
	withEmpty := clearRequestOf("acme", "east")
	withEmpty.Also = []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: ""}}

	for name, test := range map[string]struct {
		request GraphHistoryClearRequest
		code    string
	}{
		"no connection":                        {request: clearRequestOf("acme", ""), code: "INVALID_REQUEST"},
		"no plugin":                            {request: clearRequestOf("", "east"), code: "INVALID_REQUEST"},
		"a resource":                           {request: withResource, code: "INVALID_REQUEST"},
		"the connection among the others":      {request: clearRequestOf("acme", "east", "acme/east"), code: "INVALID_REQUEST"},
		"another named twice":                  {request: clearRequestOf("acme", "east", "acme/west", "acme/west"), code: "INVALID_REQUEST"},
		"another with no name":                 {request: withEmpty, code: "INVALID_REQUEST"},
		"more others than the host can record": {request: clearRequestOf("acme", "east", tooMany...), code: "INVALID_REQUEST"},
		"a connection the host has no history": {request: clearRequestOf("acme", "unknown"), code: "NOT_FOUND"},
		"another that shares nothing":          {request: clearRequestOf("acme", "east", "acme/north"), code: "RESET_REQUIRED"},
	} {
		_, err := rig.service.ClearHistory(context.Background(), test.request)

		assert.Equal(t, test.code, codeOf(t, err), name)
	}
	for _, environment := range []graphhistory.Environment{"env-1", "env-2", "env-3"} {
		_, found := clearStateOf(rig.details, environment)
		assert.False(t, found, "none of them chose anything: "+string(environment))
		assert.False(t, rig.ingest.clearing(environment))
	}
	assert.Empty(t, rig.service.maintenance.wake)

	_, err := rig.service.ClearHistory(context.Background(), clearRequestOf("acme", "east"))
	require.NoError(t, err, "the control: a choice that names what the host knows is made")
}

func TestAPersonClearsWhatAConnectionWhoseRecordingIsOffRecordedAndTheOthersThatHaveItAreNamed(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.records("acme", "idle", "pods")
	rig.settings.turnOff("acme", "idle")
	ctx := context.Background()

	_, err := rig.service.ClearHistory(ctx, clearRequestOf("acme", "idle"))
	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err), "the connection that records into the history is told of, and not deleted for without its name")

	answer, err := rig.service.ClearHistory(ctx, clearRequestOf("acme", "idle", "acme/east"))

	require.NoError(t, err, "a person who turned recording off and then chooses to delete what was recorded can")
	assert.Equal(t, GraphHistoryClearing, answer.State)
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "east"}}, answer.Also)
	assert.True(t, rig.ingest.clearing("env-1"))

	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 6, More: false}})
	rig.run(ctx, t, 0)

	listed, err := rig.service.ListClearable(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2, "both are told what was done, the one whose recording is off included")
	for _, one := range listed {
		assert.Equal(t, GraphHistoryCleared, one.State, one.Connection)
	}
	assert.Equal(t, []string{"flush", "clear"}, rig.history.called())
}

func TestAChoiceToClearThatCannotBeSavedIsRefusedWithoutAPathAndTheHistoryStaysOpen(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	// A directory where the file goes: the record cannot be written over it.
	require.NoError(t, rig.root.Remove(graphHistoryDetailsFile))
	require.NoError(t, rig.root.MkdirAll(filepath.Join(graphHistoryDetailsFile, "held"), 0o700))

	_, err := rig.service.ClearHistory(context.Background(), clearRequestOf("acme", "east"))

	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, "INTERNAL", app.Code)
	assert.NotContains(t, app.Error(), graphHistoryDetailsFile, "the text of a file error names a path, and is not shown")
	assert.False(t, rig.ingest.clearing("env-1"), "a person who was told that the choice was not saved has not chosen, and the history is read as before")
	assert.Empty(t, rig.service.maintenance.wake)
	rig.run(context.Background(), t, 0)
	assert.Empty(t, rig.history.called(), "and nothing is cleared")
}

func TestAChoiceToClearIsRefusedWhileTheHistoryCannotBeUsed(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.history.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}

	_, err := rig.service.ClearHistory(context.Background(), clearRequestOf("acme", "east"))

	assert.Equal(t, "UNAVAILABLE", codeOf(t, err), "a history that cannot be used cannot be cleared, and the choice is not kept to be done when it can")
	assert.False(t, rig.ingest.clearing("env-1"))
}

func TestAClearingOutlivesTheConnectionThatChoseItAndTheListSaysItOfTheRemovedConnectionUntilItEnds(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")

	// The person removes the connection while it is being cleared: the record keeps the connection, as removed, and the clearing.
	rig.details.forget("acme", "east", "East cluster", rig.clock.Now())
	listed, err := rig.service.ListClearable(context.Background())
	require.NoError(t, err)
	require.Len(t, listed, 1, "a window says what is being done to the history of the removed connection")
	assert.True(t, listed[0].Gone)
	assert.Equal(t, "East cluster", listed[0].Name)
	assert.Equal(t, GraphHistoryClearing, listed[0].State)
	assert.True(t, rig.ingest.clearing("env-1"), "and the history stays closed until it is deleted")

	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 12, More: false}})
	rig.run(context.Background(), t, 0)

	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State, "and it is deleted")
	assert.False(t, rig.ingest.clearing("env-1"))
	listed, err = rig.service.ListClearable(context.Background())
	require.NoError(t, err)
	assert.Empty(t, listed, "and the removed connection, which has nothing left of the history, is listed no more")
}

func TestCompactingTheHistoryIsWhatMakesAClearingFinalInTheFiles(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 2, More: false}})
	rig.run(context.Background(), t, 0)
	listed, err := rig.service.ListClearable(context.Background())
	require.NoError(t, err)
	require.Equal(t, GraphHistoryCleared, listed[0].State)
	assert.False(t, listed[0].Compacted, "the bytes of what was deleted may still be in the files")

	rig.clock.advance(time.Minute)
	require.NoError(t, rig.service.Compact(context.Background()))

	listed, err = rig.service.ListClearable(context.Background())
	require.NoError(t, err)
	assert.True(t, listed[0].Compacted, "a compaction that began after the clearing ended rewrote them away")
	assert.Equal(t, []string{"flush", "clear", "compact"}, rig.history.called())
}

func TestRetryingAClearingWakesTheLoopAndClaimsNothing(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	// The cluster behind the connection was recreated: it records into another history now, which no dialog named.
	recordsInto(rig.details, "acme", "east", "env-2", GraphHistoryDetailsRecorded, "pods")
	<-rig.service.maintenance.wake
	ctx := context.Background()

	answer, err := rig.service.RetryClearing(ctx, clearRequestOf("acme", "east").Target)

	require.NoError(t, err)
	assert.Equal(t, GraphHistoryClearing, answer.State)
	assert.Len(t, rig.service.maintenance.wake, 1, "the loop looks at once")
	assert.False(t, rig.ingest.clearing("env-2"), "a history that no dialog named is not claimed by a retry")
	_, found := clearStateOf(rig.details, "env-2")
	assert.False(t, found)

	_, err = rig.service.RetryClearing(ctx, clearRequestOf("acme", "west").Target)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "a connection none of whose histories is being cleared has nothing to retry")
	_, err = rig.service.RetryClearing(ctx, clearRequestOf("acme", "").Target)
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), "and a retry names a connection")
}

func TestListClearableOffersNothingToClearWhileTheHistoryCannotBeUsedAndStillSaysWhatStands(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	recordsInto(rig.details, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "pods")
	rig.choose(t, "acme", "north")
	rig.history.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}

	listed, err := rig.service.ListClearable(context.Background())

	require.NoError(t, err)
	require.Len(t, listed, 2)
	for _, one := range listed {
		assert.False(t, one.Clearable, one.Connection+": ClearHistory refuses while the history cannot be used, so a window is not told to offer what it will refuse")
	}
	assert.Equal(t, GraphHistoryClearing, clearListed(listed, "acme", "north").State, "what stands of a clearing is told as it is")

	rig.history.info = func() (graphhistory.Info, error) { return graphhistory.Info{Available: true}, nil }
	listed, err = rig.service.ListClearable(context.Background())
	require.NoError(t, err)
	assert.True(t, clearListed(listed, "acme", "east").Clearable, "the control: it is offered when the history can be used")
}

func TestRecordLossSaysWhenTheHostFoundItsRecordUnreadableAndNothingWhenItNeverDid(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	require.NoError(t, root.WriteFile(graphHistoryDetailsFile, []byte("not a record"), graphHistoryDetailsMode))
	lost := newClearRig(t, root, maintenanceNow(), invocation.NewScope(invocation.KindWindow))
	whole := newClearRigOf(t)

	told, err := lost.service.RecordLoss(context.Background())
	require.NoError(t, err)
	control, err := whole.service.RecordLoss(context.Background())
	require.NoError(t, err)

	assert.NotEmpty(t, told.Unreadable, "the window is told when the host found its record unreadable")
	assert.Empty(t, control.Unreadable, "and nothing when it did not")
	_, err = newClearRig(t, appstate.NewTestService(t).RootDir(), maintenanceNow(), invocation.NewScope(invocation.KindHost)).service.RecordLoss(context.Background())
	assert.Equal(t, "FORBIDDEN", codeOf(t, err), "only a window of the host asks")
}
