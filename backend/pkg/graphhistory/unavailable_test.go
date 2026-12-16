package graphhistory_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func TestAnUnavailableBackendSaysWhyAndServesNothing(t *testing.T) {
	ctx := context.Background()
	backend := graphhistory.NewUnavailable(graphhistory.ReasonFile)

	info, err := backend.Info(ctx)

	require.NoError(t, err, "Info of an unavailable backend is an answer, not a failure")
	assert.False(t, info.Available)
	assert.Equal(t, graphhistory.ReasonFile, info.Reason)
	assert.Empty(t, info.Version)
	assert.Zero(t, info.Usage)
	assert.Empty(t, info.Promptness, "an unavailable backend runs with no level")

	population := graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}
	allow := []graphhistory.Population{population}
	failing := map[string]error{
		"ActionRuns":      second(backend.ActionRuns(ctx, graphhistory.ActionRunsQuery{Allow: allow})),
		"RecordActionRun": backend.RecordActionRun(ctx, graphhistory.ActionRun{}),

		"History":       second(backend.History(ctx, graphhistory.HistoryQuery{Allow: allow})),
		"Neighbourhood": second(backend.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{Allow: allow})),
		"Find":          second(backend.Find(ctx, graphhistory.FindQuery{Environment: "env-1", Type: "pods", Prefix: "web", Allow: allow})),
		"Count":         second(backend.Count(ctx, graphhistory.CountQuery{Allow: allow})),
		"Tally":         second(backend.Tally(ctx, graphhistory.TallyQuery{Allow: allow})),
		"Linked":        second(backend.Linked(ctx, graphhistory.LinkedQuery{Allow: allow})),
		"Changes":       second(backend.Changes(ctx, graphhistory.ChangesQuery{Root: graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "web-0"}, Up: 1, Down: 1, Allow: allow})),
		"Coverage":      second(backend.Coverage(ctx, graphhistory.CoverageQuery{Environment: "env-1", Units: []graphhistory.Unit{{Type: "pods", Scope: ""}}, Allow: allow})),
		"Discovery":     second(backend.Coverage(ctx, graphhistory.CoverageQuery{Environment: "env-1", Type: "pods", Allow: allow})),
		"Statement":     second(backend.Statement(ctx, graphhistory.StatementQuery{Allow: allow})),
		"Catalog":       second(backend.Catalog(ctx, graphhistory.CatalogQuery{Allow: allow})),
		"EnsureEnvironment": second(backend.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
			Fingerprints: []graphhistory.Fingerprint{{Scheme: "plugin.uid", Value: "u", Strong: true, Exclusive: false}},
			DisplayName:  "cluster",
		})),
		"BeginSnapshot": backend.BeginSnapshot(population),
		"SnapshotPart":  backend.SnapshotPart(population, []graphhistory.Upsert{{Name: "web-0"}}),
		"EndSnapshot":   backend.EndSnapshot(population, true),
		"Update":        backend.Update(population, nil, []graphhistory.Remove{{Name: "web-0"}}),
		"Reset":         backend.Reset(population, graphhistory.ResetStopped),
		"Usage":         second(backend.Usage(ctx)),
		"Expire":        second(backend.Expire(ctx, graphhistory.ExpireRequest{Horizon: "1", MaxRows: 1})),
		"Redact":        second(backend.Redact(ctx, graphhistory.RedactRequest{Population: population, Before: "1", MaxVersions: 1})),
		"Clear":         second(backend.Clear(ctx, graphhistory.ClearRequest{Environment: "env-1", Before: "1", MaxRows: 1})),
		"Compact":       backend.Compact(ctx),
		"SetPromptness": backend.SetPromptness(graphhistory.PromptnessEconomy),
	}
	for call, err := range failing {
		require.ErrorIs(t, err, graphhistory.ErrUnavailable, call)
		reason, said := graphhistory.ReasonOf(err)
		assert.True(t, said, call)
		assert.Equal(t, graphhistory.ReasonFile, reason, call)
	}
}

func TestAnUnavailableBackendHasNothingToFlushOrClose(t *testing.T) {
	ctx := context.Background()
	backend := graphhistory.NewUnavailable(graphhistory.ReasonFile)
	backend.SetEventHandler(func(graphhistory.Event) { t.Error("an unavailable backend raised an event") })
	assert.Empty(t, backend.Clock(), "it cannot say what its clock reads, so the host uses its own")

	require.NoError(t, backend.Flush(ctx))
	require.NoError(t, backend.Resume(ctx))
	require.NoError(t, backend.Close(ctx))
	require.NoError(t, backend.Close(ctx), "Close may be called again")
}

func TestReasonOfReadsTheReasonThroughWrapping(t *testing.T) {
	wrapped := errors.Join(errors.New("context"), graphhistory.Unavailable(graphhistory.ReasonFile))

	reason, said := graphhistory.ReasonOf(wrapped)

	assert.True(t, said)
	assert.Equal(t, graphhistory.ReasonFile, reason)
	require.ErrorIs(t, wrapped, graphhistory.ErrUnavailable)
	_, said = graphhistory.ReasonOf(graphhistory.ErrNotFound)
	assert.False(t, said, "only an unavailable error has a reason")
	require.NotErrorIs(t, graphhistory.Unavailable(graphhistory.ReasonFile), graphhistory.ErrNotFound)
}

func TestTruncationIsTrueExactlyWhenACauseIsNamed(t *testing.T) {
	none := graphhistory.Cut()
	assert.False(t, none.Truncated)
	assert.NotNil(t, none.Causes, "a complete answer lists no cause, and the list is an empty array on the wire, not null")
	assert.Empty(t, none.Causes)

	cut := graphhistory.Cut(graphhistory.CauseNodes, graphhistory.CauseRows)
	assert.True(t, cut.Truncated)
	assert.Equal(t, []graphhistory.Cause{graphhistory.CauseNodes, graphhistory.CauseRows}, cut.Causes)
}

func second[T any](_ T, err error) error { return err }
