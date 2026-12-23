package settings

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestACommitThatIsRefusedAheadWritesNothing(t *testing.T) {
	refused := errors.New("the person said no")
	var answer error
	asked := 0
	binding := &Binding{Service: storedService(t), Before: func(_ context.Context, values map[string]any) error {
		require.Equal(t, "x", values["core.secret"])
		asked++
		return answer
	}}

	answer = refused
	_, err := binding.Commit(t.Context(), hostScope(), map[string]any{"core.secret": "x"})
	require.ErrorIs(t, err, refused)
	require.False(t, hostSnapshot(t, binding.Service).Stored["core.secret"])

	answer = nil
	_, err = binding.Commit(t.Context(), hostScope(), map[string]any{"core.secret": "x"})
	require.NoError(t, err)
	require.True(t, hostSnapshot(t, binding.Service).Stored["core.secret"])

	// What a plugin sets for itself is not asked here.
	_, _ = binding.Commit(t.Context(), Scope{Kind: "plugin", PluginID: "p"}, map[string]any{"core.secret": "x"})
	require.Equal(t, 2, asked)
}
