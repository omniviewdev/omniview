package hostactions_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks/hostactions"
)

func TestTurningBackgroundChecksOffIsAskedAndTurningThemOnIsNot(t *testing.T) {
	turnedOff := 0
	entry := hostactions.BackgroundOffEntry(func() error { turnedOff++; return nil })
	catalog := actions.NewHostCatalog()
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(entry))

	_, err := entry.Run.Prepare(t.Context(), []byte(`{"enabled":true}`))
	require.Error(t, err)
	call, err := entry.Run.Prepare(t.Context(), []byte(`{}`))
	require.NoError(t, err)
	require.Empty(t, call.Connection)
	require.Zero(t, turnedOff, "nothing is written before the yes")
	require.NoError(t, call.Commit(t.Context()))
	require.Equal(t, 1, turnedOff)

	on, asked := true, 0
	var refuse error
	before := hostactions.AskBeforeBackgroundOff("checks.background", func() bool { return on }, func(context.Context) error {
		asked++
		return refuse
	})
	require.NoError(t, before(t.Context(), map[string]any{"checks.background": true, "other.setting": false}))
	require.NoError(t, before(t.Context(), map[string]any{"other.setting": false}))
	require.Zero(t, asked)
	refuse = actions.ErrNothingWritten
	require.ErrorIs(t, before(t.Context(), map[string]any{"checks.background": false}), refuse)
	require.ErrorIs(t, before(t.Context(), map[string]any{"checks.background": "no"}), refuse)
	on = false
	require.NoError(t, before(t.Context(), map[string]any{"checks.background": false}), "they are off already")
	require.Equal(t, 2, asked)
}
