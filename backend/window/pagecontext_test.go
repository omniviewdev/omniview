package window

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
)

func shown(name string) agentcontext.Workspace {
	return agentcontext.Workspace{Name: name, Visible: true}
}

func TestWorkspacesAreTheWindowsThatShowPagesInFocusOrder(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	listed := Workspaces(h.service)
	require.Equal(t, []agentcontext.Workspace{shown(MainWindowName)}, listed.Workspaces())

	second, err := h.service.Open(OpenRequest{Kind: KindWorkspace})
	require.NoError(t, err)
	_, err = h.service.Open(OpenRequest{Kind: KindPanel})
	require.NoError(t, err)
	_, err = h.service.OpenReport(ReportLaunch{RequestID: 0, Category: "", Plugin: "", CrashID: ""})
	require.NoError(t, err)
	assert.Equal(t, []agentcontext.Workspace{shown(second), shown(MainWindowName)}, listed.Workspaces())

	h.service.windowFocused(MainWindowName)
	assert.Equal(t, []agentcontext.Workspace{shown(MainWindowName), shown(second)}, listed.Workspaces())

	h.service.windowPutAway(MainWindowName, true)
	assert.Equal(t, []agentcontext.Workspace{{Name: MainWindowName, Visible: false}, shown(second)}, listed.Workspaces())

	h.service.windowClosed(second)
	assert.Equal(t, []agentcontext.Workspace{{Name: MainWindowName, Visible: false}}, listed.Workspaces())
}

// A saved window that waits for its turn to be made shows no page yet, and is not the one that the person is in.
func TestAWindowThatIsNotMadeYetIsNoWorkspace(t *testing.T) {
	path := filepath.Join(t.TempDir(), SessionFileName)
	first := newTestHarness(t, path, time.Second)
	for range 2 {
		_, err := first.service.Open(OpenRequest{Kind: KindWorkspace})
		require.NoError(t, err)
	}
	require.NoError(t, first.service.ServiceShutdown())

	restored := newTestHarness(t, path, time.Second)

	assert.Equal(t, []agentcontext.Workspace{shown(MainWindowName)}, Workspaces(restored.service).Workspaces())
}

func TestAnObserverHearsOfFocusVisibilityAndWindowsThatComeAndGo(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	changes, loaded := 0, []string{}
	Observe(h.service, func() { changes++ }, func(name string) { loaded = append(loaded, name) })
	heard := func() bool {
		had := changes
		changes = 0
		return had > 0
	}

	second, err := h.service.Open(OpenRequest{Kind: KindWorkspace})
	require.NoError(t, err)
	assert.True(t, heard(), "a window is opened")
	h.service.windowFocused(MainWindowName)
	assert.True(t, heard(), "the focus moves")
	h.service.windowFocused(MainWindowName)
	assert.False(t, heard(), "the window that has the focus is focused again")
	h.service.windowVisibilityChanged(second, false)
	assert.False(t, heard(), "what covers a window is nothing to hear")
	h.service.windowPutAway(second, true)
	assert.True(t, heard(), "a window is hidden")
	h.service.windowPutAway(second, true)
	assert.False(t, heard(), "it was hidden")
	h.service.windowPutAway(second, false)
	assert.True(t, heard(), "it is shown")
	h.service.windowPutAway(MainWindowName, true)
	require.True(t, heard())
	h.service.windowFocused(MainWindowName)
	assert.True(t, heard(), "focus brings back a hidden window that was focused last")
	h.service.windowClosed(second)
	assert.True(t, heard(), "a window is closed")

	h.service.windowLoaded(MainWindowName)
	assert.Equal(t, []string{MainWindowName}, loaded)
}

func TestAnObserverHearsOfASavedWindowThatIsMade(t *testing.T) {
	path := filepath.Join(t.TempDir(), SessionFileName)
	first := newTestHarness(t, path, time.Second)
	saved, err := first.service.Open(OpenRequest{Kind: KindWorkspace})
	require.NoError(t, err)
	require.NoError(t, first.service.ServiceShutdown())
	restored := newTestHarness(t, path, time.Second)
	changes := 0
	Observe(restored.service, func() { changes++ }, func(string) {})

	// The first saved window is made when the main window's page has loaded.
	_, err = restored.service.GetState(callFrom(MainWindowName), MainWindowName)
	require.NoError(t, err)

	require.Contains(t, Workspaces(restored.service).Workspaces(), shown(saved))
	assert.Positive(t, changes)
}
