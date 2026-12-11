package settings

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

func TestGuardedOverrideCannotPersistAfterSelectionRetires(t *testing.T) {
	ctrl, _ := newController(t)
	live := true
	plugin := newTablePlugin(func(ctx context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		live = false // Native route retires after dispatch, before the plugin's acknowledgement.
		return accepts(ctx, sent, persist)
	})
	install(ctrl, "ledger", plugin)
	seed(t, ctrl, "ledger", tbl{"north": {"image": "previous"}})
	_, err := ctrl.ChangeOverrides(t.Context(), "ledger", OverrideChange{Connection: "north", Patch: map[string]any{"image": "selected"}, Current: func() bool { return live }})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, "previous", stored(t, ctrl, "ledger")["north"]["image"])
}
