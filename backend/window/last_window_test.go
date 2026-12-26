package window

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Where nothing can bring a hidden window back (Linux, Windows), the cross of the last window on screen is a quit of the app.
func TestTheCrossOfTheLastWindowOnScreenQuits(t *testing.T) {
	t.Parallel()
	h := newTestHarness(t, "", time.Second)
	quits := make(chan struct{}, 8)
	h.service.quit = func() { quits <- struct{}{} }
	quitsNow := func(name string) {
		t.Helper()
		require.True(t, h.service.closeQuits(name), name)
		<-quits
	}

	h.service.prewarmSettings() // a window that was never shown is none on screen
	quitsNow(MainWindowName)

	panel, err := h.service.Open(OpenRequest{Kind: KindPanel})
	require.NoError(t, err)
	assert.False(t, h.service.closeQuits(MainWindowName), "another window stays")
	assert.False(t, h.service.closeQuits(panel), "the main window stays")

	h.service.windowShut(MainWindowName)
	quitsNow(panel)

	h.service.windowFocused(MainWindowName)
	assert.False(t, h.service.closeQuits(panel), "the main window is back")

	settings, err := h.service.OpenSettings("")
	require.NoError(t, err)
	h.service.windowShut(MainWindowName)
	assert.False(t, h.service.closeQuits(panel), "Settings is on screen")
	h.service.windowClosed(panel)
	quitsNow(settings)
	assert.Empty(t, quits)
}

// On macOS the Dock brings a hidden window back, and no close is a quit.
func TestNoCloseQuitsWhereAHiddenWindowCanComeBack(t *testing.T) {
	t.Parallel()
	h := newTestHarness(t, "", time.Second)

	assert.False(t, h.service.closeQuits(MainWindowName))
}

// A second start of the app brings a window back: the one that had the focus, or the main window where that one was closed to hidden.
func TestASecondStartBringsAWindowBack(t *testing.T) {
	t.Parallel()
	h := newTestHarness(t, "", time.Second)
	panel, err := h.service.Open(OpenRequest{Kind: KindPanel})
	require.NoError(t, err)
	h.service.windowFocused(panel)
	before := h.host.windows[panel].activated()

	require.NoError(t, ComeBack(h.service))
	assert.Equal(t, before+1, h.host.windows[panel].activated())

	h.service.windowFocused(MainWindowName)
	h.service.windowShut(MainWindowName)
	h.service.windowClosed(panel)
	require.NoError(t, ComeBack(h.service))
	assert.Equal(t, 1, h.mainWindow.activated())
}
