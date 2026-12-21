package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The relay tells the settings page three things, at the points where it did before the Notifier: a settings
// change (config), a listener that started or stopped (status) and a change of what an agent can list (tools).
// Each carries the same payload.
func TestNotifierGetsTheEventsTheDesktopAppGot(t *testing.T) {
	t.Run("a settings change is a config event, then the listener restarts and reports its status", func(t *testing.T) {
		h := newHarness(t)
		notifier := notifierOf(h.relay)
		seen := len(notifier.emitted())

		require.NoError(t, h.service.SetEnabled(h.settingsCtx, false))
		got := notifier.emitted()[seen:]
		require.Len(t, got, 3)
		require.Equal(t, recordedEvent{Name: EventConfigChanged, Payload: ""}, got[0])
		require.Equal(t, EventStatus, got[1].Name)
		require.Equal(t, EventStatus, got[2].Name)
		stopped, ok := got[2].Payload.(Status)
		require.True(t, ok, "a status event carries a Status")
		require.False(t, stopped.Enabled)
		require.False(t, stopped.Running)
		require.Equal(t, h.service.GetStatus(), stopped)
	})

	t.Run("a change of the tool list is one tools event", func(t *testing.T) {
		h := newHarness(t)
		notifier := notifierOf(h.relay)
		h.tools.mu.Lock()
		delete(h.tools.plugins, "alpha")
		h.tools.mu.Unlock()
		seen := len(notifier.emitted())
		for _, fn := range h.tools.listeners {
			fn()
		}
		require.Equal(t, []recordedEvent{{Name: EventToolsChanged, Payload: ""}}, notifier.emitted()[seen:])
	})

	t.Run("a tool list that did not change emits nothing", func(t *testing.T) {
		h := newHarness(t)
		notifier := notifierOf(h.relay)
		seen := len(notifier.emitted())
		for _, fn := range h.tools.listeners {
			fn()
		}
		require.Empty(t, notifier.emitted()[seen:])
	})
}
