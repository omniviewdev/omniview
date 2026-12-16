package resource

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A window lists what stands of the older details of each connection, and a person chooses to remove them or to keep them. Only a
// window of the host may choose, because a choice removes recorded history for good or stops a removal.

// decisionOf is the choice of a window that listed the questions rig.ask makes, which are about the details recorded before half an hour
// before the clock of the rig reads maintenanceNow.
func decisionOf(plugin, connection string, types ...string) GraphHistoryOlderDetailsDecision {
	shown := make([]GraphHistoryOlderDetailsQuestion, 0, len(types))
	for _, typ := range types {
		shown = append(shown, GraphHistoryOlderDetailsQuestion{Type: typ, Stopped: graphquery.Instant(graphhistory.InstantOf(maintenanceNow().Add(-30 * time.Minute)))})
	}
	return GraphHistoryOlderDetailsDecision{Target: graphquery.Target{PluginID: plugin, Route: resourcev2.AccessRoute{Connection: connection}, Reference: nil}, Types: shown}
}

func TestListOlderDetailsSaysWhatStandsOfEveryConnectionThatHasSome(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets", "tokens")
	rig.choose(detailsKeep, "tokens")
	rig.details.observe("acme", "west", []detailsSeen{{typ: "secrets", name: "Secrets", environment: "env-3", mode: GraphHistoryDetailsRecorded}}, rig.clock.Now().Add(-time.Hour))
	rig.details.observe("acme", "north", []detailsSeen{{typ: "keys", name: "Keys", environment: "env-2", mode: GraphHistoryDetailsRecorded}}, rig.clock.Now().Add(-time.Hour))
	rig.details.observe("acme", "north", []detailsSeen{{typ: "keys", name: "Keys", environment: "env-2", mode: GraphHistoryDetailsSensitive}}, rig.clock.Now().Add(-time.Minute))

	listed, err := rig.service.ListOlderDetails(context.Background())

	require.NoError(t, err)
	require.Len(t, listed, 2, "a connection that has nothing to say of is not listed")
	assert.Equal(t, "east", listed[0].Connection)
	assert.Equal(t, "north", listed[1].Connection)
	assert.Equal(t, "acme", listed[0].PluginID)
	require.Len(t, listed[0].Types, 2)
	assert.Equal(t, "secrets", listed[0].Types[0].Type)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, listed[0].Types[0].State)
	assert.Equal(t, GraphHistoryOlderDetailsKept, listed[0].Types[1].State)
	assert.Equal(t, "Keys", listed[1].Types[0].Name)

	empty, err := newRemovalRigOf(t).service.ListOlderDetails(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, empty, "a window is sent an empty list, never null")
	assert.Empty(t, empty)
}

func TestAPersonChoosesToRemoveOrToKeepTheOlderDetailsOfTheTypesTheyWereToldOf(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets", "tokens")
	ctx := context.Background()

	removed, err := rig.service.RemoveOlderDetails(ctx, decisionOf("acme", "east", "secrets"))

	require.NoError(t, err)
	assert.Equal(t, "east", removed.Connection)
	require.Len(t, removed.Types, 2)
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, removed.Types[0].State, "the type the person chose")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, removed.Types[1].State, "and not the one they did not: a person chooses for what they were told of")
	assert.Len(t, rig.service.maintenance.wake, 1, "the loop that removes is woken, so that a removal does not wait for its next look")

	kept, err := rig.service.KeepOlderDetails(ctx, decisionOf("acme", "east", "tokens"))
	require.NoError(t, err)
	assert.Equal(t, GraphHistoryOlderDetailsKept, kept.Types[1].State)
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, kept.Types[0].State)

	later, err := rig.service.RemoveOlderDetails(ctx, decisionOf("acme", "east", "tokens"))
	require.NoError(t, err, "a person who chose to keep them may still choose to remove them")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, later.Types[1].State)

	stopped, err := rig.service.KeepOlderDetails(ctx, decisionOf("acme", "east", "secrets", "tokens"))
	require.NoError(t, err, "and one who chose to remove them may stop")
	assert.Equal(t, GraphHistoryOlderDetailsKept, stopped.Types[0].State)
	assert.Equal(t, GraphHistoryOlderDetailsKept, stopped.Types[1].State)
}

func TestOnlyAWindowOfTheHostMayListOrChooseAboutOlderDetails(t *testing.T) {
	for name, realm := range map[string]invocation.ContextScope{"a caller that is not a window": invocation.NewScope(invocation.KindHost), "a window of the host": invocation.NewScope(invocation.KindWindow)} {
		rig := newRemovalRig(t, appstate.NewTestService(t).RootDir(), maintenanceNow(), realm)
		rig.ask("secrets")
		allowed := name == "a window of the host"

		_, listErr := rig.service.ListOlderDetails(context.Background())
		_, removeErr := rig.service.RemoveOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))
		_, keepErr := rig.service.KeepOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))

		if allowed {
			require.NoError(t, listErr, name)
			require.NoError(t, removeErr, name)
			require.NoError(t, keepErr, name)
			continue
		}
		assert.Equal(t, "FORBIDDEN", codeOf(t, listErr), name)
		assert.Equal(t, "FORBIDDEN", codeOf(t, removeErr), name)
		assert.Equal(t, "FORBIDDEN", codeOf(t, keepErr), name)
		assert.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("secrets").State, name+": and nothing was chosen")
		assert.Empty(t, rig.service.maintenance.wake, name+": nor the loop woken")
	}
}

func TestAChoiceThatIsNotValidOrNotAboutOlderDetailsIsRefusedAndChangesNothing(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets", "tokens")
	tooMany := make([]string, graphHistoryDetailsTypes+1)
	for i := range tooMany {
		tooMany[i] = "type"
	}
	withResource := decisionOf("acme", "east", "secrets")
	reference := historyPod("web-0")
	withResource.Target.Reference = &reference

	for name, test := range map[string]struct {
		request GraphHistoryOlderDetailsDecision
		code    string
	}{
		"no type":                                  {request: decisionOf("acme", "east"), code: "INVALID_REQUEST"},
		"more types than recorded":                 {request: decisionOf("acme", "east", tooMany...), code: "INVALID_REQUEST"},
		"a type that is empty":                     {request: decisionOf("acme", "east", ""), code: "INVALID_REQUEST"},
		"no connection":                            {request: decisionOf("acme", "", "secrets"), code: "INVALID_REQUEST"},
		"no plugin":                                {request: decisionOf("", "east", "secrets"), code: "INVALID_REQUEST"},
		"a resource":                               {request: withResource, code: "INVALID_REQUEST"},
		"a type with no older details":             {request: decisionOf("acme", "east", "pods"), code: "NOT_FOUND"},
		"a connection with none":                   {request: decisionOf("acme", "west", "secrets"), code: "NOT_FOUND"},
		"one type that has none, and one that has": {request: decisionOf("acme", "east", "secrets", "pods"), code: "NOT_FOUND"},
	} {
		_, removeErr := rig.service.RemoveOlderDetails(context.Background(), test.request)
		_, keepErr := rig.service.KeepOlderDetails(context.Background(), test.request)

		assert.Equal(t, test.code, codeOf(t, removeErr), name)
		assert.Equal(t, test.code, codeOf(t, keepErr), name)
	}
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("secrets").State, "none of them chose anything")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("tokens").State)
	assert.Empty(t, rig.service.maintenance.wake)

	_, err := rig.service.RemoveOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))
	require.NoError(t, err)
	_, keepErr := rig.service.KeepOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))
	require.NoError(t, keepErr, "the control: a choice that names what was told of is made")
}

func TestAPersonCannotKeepDetailsThatWereRemoved(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 2, More: false}})
	rig.run(context.Background(), t, 0)
	require.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State)

	_, err := rig.service.KeepOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))

	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), "what is gone cannot be kept, and the window is not told that it was")
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State)
}

func TestAChoiceThatCannotBeSavedIsRefusedWithoutAPathAndMakesNothingStand(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	// A directory where the file goes: the record cannot be written over it.
	require.NoError(t, rig.root.Remove(graphHistoryDetailsFile))
	require.NoError(t, rig.root.MkdirAll(filepath.Join(graphHistoryDetailsFile, "held"), 0o700))

	_, err := rig.service.RemoveOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))

	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, "INTERNAL", app.Code)
	assert.NotContains(t, app.Error(), graphHistoryDetailsFile, "the text of a file error names a path, and is not shown")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("secrets").State, "a person who was told that the choice was not saved has not chosen")
	assert.Empty(t, rig.service.maintenance.wake)
	rig.run(context.Background(), t, 0)
	assert.Empty(t, rig.history.called(), "and nothing is removed")
}

func TestCompactingTheHistoryIsWhatMakesARemovalFinalInTheFiles(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 2, More: false}})
	rig.run(context.Background(), t, 0)
	require.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State)
	listed, err := rig.service.ListOlderDetails(context.Background())
	require.NoError(t, err)
	assert.False(t, listed[0].Types[0].Compacted, "the bytes of what was removed may still be in the files")

	rig.clock.advance(time.Minute)
	require.NoError(t, rig.service.Compact(context.Background()))

	listed, err = rig.service.ListOlderDetails(context.Background())
	require.NoError(t, err)
	assert.True(t, listed[0].Types[0].Compacted, "a compaction that began after the removal ended rewrote them away")
	assert.Equal(t, []string{"flush", "redact", "compact"}, rig.history.called())
}
