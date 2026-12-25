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
	s.PrepareEnd = func(_ context.Context, plugin, connection, _, _ string) (func(), error) {
		require.Equal(t, [2]string{"acme", "north"}, [2]string{plugin, connection})
		return nil, kept
	}
	_, err := s.StopConnection(t.Context(), "acme", "north")
	require.ErrorIs(t, err, kept)
	require.ErrorIs(t, s.RemoveConnection(t.Context(), "acme", "north"), kept)
}
