package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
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
		want := Status{Enabled: false, Running: false, Endpoint: h.service.statusView().Endpoint, Error: ""}
		require.Equal(t, recordedEvent{Name: EventStatus, Payload: want}, got[1])
		require.Equal(t, recordedEvent{Name: EventStatus, Payload: want}, got[2])
		require.Equal(t, want, h.service.statusView())
	})

	t.Run("a change of the tool list is one tools event", func(t *testing.T) {
		family := &fakeFamily{}
		h := newHarnessWith(t, func(o *Options) { o.HostTools = []toolcatalog.HostTools{family} })
		notifier := notifierOf(h.relay)
		settle(h.relay)
		seen := len(notifier.emitted())
		family.offer(true)
		settle(h.relay)
		require.Equal(t, []recordedEvent{{Name: EventToolsChanged, Payload: ""}}, notifier.emitted()[seen:])
	})

	t.Run("a tool list that did not change emits nothing", func(t *testing.T) {
		family := &fakeFamily{offered: true}
		h := newHarnessWith(t, func(o *Options) { o.HostTools = []toolcatalog.HostTools{family} })
		notifier := notifierOf(h.relay)
		settle(h.relay)
		seen := len(notifier.emitted())
		family.offer(true)
		settle(h.relay)
		require.Empty(t, notifier.emitted()[seen:])
	})
}
