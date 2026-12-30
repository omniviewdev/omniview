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

	// A commit that would be refused is refused before anything is asked, which may write by itself.
	for name, values := range map[string]map[string]any{
		"an unknown setting": {"core.secret": "x", "core.unknown": true},
		"a value of no type": {"core.secret": "x", "core.name": 7},
	} {
		_, err = binding.Commit(t.Context(), hostScope(), values)
		var refusal *CommitError
		require.ErrorAs(t, err, &refusal, name)
		require.True(t, refusal.Validation, name)
	}
	binding.Service.guards = map[string]Guard{"core.name": func(_, _ any) error { return refused }}
	_, err = binding.Commit(t.Context(), hostScope(), map[string]any{"core.secret": "x", "core.name": "n"})
	require.ErrorIs(t, err, refused)
	require.Equal(t, 2, asked, "nothing was asked of a commit that is refused")

	_, err = binding.Commit(t.Context(), Scope{Kind: "host", PluginID: "p"}, map[string]any{"core.secret": "x"})
	require.Error(t, err)
	require.Equal(t, 2, asked, "nothing is asked of a scope that is refused")

	// What a plugin sets for itself is not asked here.
	_, _ = binding.Commit(t.Context(), Scope{Kind: "plugin", PluginID: "p"}, map[string]any{"core.secret": "x"})
	require.Equal(t, 2, asked)
}
