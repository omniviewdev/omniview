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
	h.service.windowFocused(MainWindowName)
	assert.False(t, h.service.closeQuits(panel), "the main window stays")
	h.service.windowFocused(panel)

	h.service.closeQuits(MainWindowName)
	quitsNow(panel)

	h.service.windowFocused(MainWindowName)
	assert.False(t, h.service.closeQuits(panel), "the main window is back")

	settings, err := h.service.OpenSettings("")
	require.NoError(t, err)
	h.service.closeQuits(MainWindowName)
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
	h.service.closeQuits(MainWindowName)
	h.service.windowClosed(panel)
	require.NoError(t, ComeBack(h.service))
	assert.Equal(t, 1, h.mainWindow.activated())
}

// "Close all windows" clicks the crosses at once: the one that goes ahead is gone for the other, which is then the last.
func TestTwoCrossesLeaveNoAppWithoutAWindow(t *testing.T) {
	t.Parallel()
	for range 200 {
		h := newTestHarness(t, "", time.Second)
		quits := make(chan struct{}, 2)
		h.service.quit = func() { quits <- struct{}{} }
		panel, err := h.service.Open(OpenRequest{Kind: KindPanel})
		require.NoError(t, err)

		start, held := make(chan struct{}), make(chan bool, 2)
		for _, name := range []string{MainWindowName, panel} {
			go func() {
				<-start
				held <- h.service.closeQuits(name)
			}()
		}
		close(start)

		first, second := <-held, <-held
		require.NotEqual(t, first, second, "one close goes ahead, the other is a quit")
		<-quits
	}
}

// A window whose close is held for its own question is still on screen.
func TestAWindowHeldForAQuestionStaysOnScreen(t *testing.T) {
	t.Parallel()
	h := newTestHarness(t, "", time.Second)
	h.service.quit = func() {}
	panel, err := h.service.Open(OpenRequest{Kind: KindPanel})
	require.NoError(t, err)
	GuardUnsaved(h.service, func(string, func() []UnsavedTab) (bool, error) { return false, nil })
	require.NoError(t, h.service.SetUnsaved(callFrom(panel), panel, []UnsavedTab{{ID: "t", Title: "draft", Plugin: ""}}))

	require.False(t, h.service.closeQuits(panel))
	require.True(t, h.service.holdClose(panel))

	assert.False(t, h.service.closeQuits(MainWindowName), "the held window is still there")
}

// A Settings window the person minimised is one they can get back to; one they closed, or never saw, is none.
func TestAMinimisedSettingsWindowCounts(t *testing.T) {
	t.Parallel()
	h := newTestHarness(t, "", time.Second)
	h.service.quit = func() {}
	settings, err := h.service.OpenSettings("")
	require.NoError(t, err)

	h.service.windowVisibilityChanged(settings, false)
	h.service.windowPutAway(settings, true)
	assert.False(t, h.service.closeQuits(MainWindowName))

	h.service.windowFocused(MainWindowName)
	require.NoError(t, h.service.HideSettings())
	assert.True(t, h.service.closeQuits(MainWindowName))
}

// A close by the page asks first whether the window would be kept: one whose close is a quit is, so that it is whole where the quit is
// taken back.
func TestAWindowWhoseCloseIsAQuitIsKept(t *testing.T) {
	t.Parallel()
	h := newTestHarness(t, "", time.Second)
	h.service.quit = func() {}
	panel, err := h.service.Open(OpenRequest{Kind: KindPanel})
	require.NoError(t, err)
	assert.False(t, h.service.keeps(panel))

	h.service.closeQuits(MainWindowName)

	assert.True(t, h.service.keeps(panel))
}
