package resource

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// The controller is nil: a wrapper that ends a connection before the person allowed it panics.
func TestNoConnectionEndsBeforeThePersonAllowsIt(t *testing.T) {
	kept := errors.New("kept")
	var s ServiceWrapper
	s.PrepareEnd = func(_ context.Context, plugin, connection, _, _ string) (func(), bool, error) {
		require.Equal(t, [2]string{"acme", "north"}, [2]string{plugin, connection})
		return nil, true, kept
	}
	_, err := s.StopConnection(t.Context(), "acme", "north")
	require.ErrorIs(t, err, kept)
	_, err = s.StopConnectionInUse(t.Context(), "acme", "north")
	require.ErrorIs(t, err, kept)
	require.ErrorIs(t, s.RemoveConnection(t.Context(), "acme", "north"), kept)
}

// The controller is nil again: a stop would panic.
func TestAConnectionThatNothingUsesIsLeftToTheWindowsOwnQuestion(t *testing.T) {
	released := false
	var s ServiceWrapper
	s.PrepareEnd = func(context.Context, string, string, string, string) (func(), bool, error) {
		return func() { released = true }, false, nil
	}
	stopped, err := s.StopConnectionInUse(t.Context(), "acme", "north")
	require.NoError(t, err)
	require.False(t, stopped)
	require.True(t, released, "runs can start again")
	removed, err := s.RemoveConnectionInUse(t.Context(), "acme", "north")
	require.NoError(t, err)
	require.False(t, removed)
}
