//go:build server

package window

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestListIsolatesBrowserDocumentsAndRejectsReplacedSockets(t *testing.T) {
	h := newTestHarness(t, "", 0)
	first := application.NewBrowserWindow(42, "first")
	second := application.NewBrowserWindow(43, "second")
	live := map[string]application.Window{"first": first, "second": second}
	lookup := func(id string) application.Window { return live[id] }
	page := func(client string, w application.Window) context.Context {
		return invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, w), client)
	}
	firstCtx := page("first", first)
	slots, err := stateWindow(firstCtx, first.Name(), lookup)
	require.NoError(t, err)
	require.Equal(t, MainWindowName, slots)
	for _, foreign := range []string{second.Name(), MainWindowName, SettingsWindowName} {
		_, err = stateWindow(firstCtx, foreign, lookup)
		require.ErrorIs(t, err, ErrUnknownWindow)
	}
	_, err = stateWindow(page("second", first), first.Name(), lookup)
	require.ErrorIs(t, err, ErrUnknownWindow)
	require.Equal(t, []Info{{Name: "browser-42", Kind: KindWorkspace}}, h.service.listWindows(firstCtx, lookup))
	require.Equal(t, []Info{{Name: "browser-43", Kind: KindWorkspace}}, h.service.listWindows(page("second", second), lookup))
	require.Empty(t, h.service.listWindows(page("second", first), lookup))
	require.Empty(t, h.service.listWindows(page("first", &application.WebviewWindow{}), lookup))
	live["first"] = application.NewBrowserWindow(44, "first")
	_, err = stateWindow(firstCtx, first.Name(), lookup)
	require.ErrorIs(t, err, ErrUnknownWindow)
	require.Empty(t, h.service.listWindows(firstCtx, lookup))
	require.Equal(t, []Info{{Name: "browser-44", Kind: KindWorkspace}}, h.service.listWindows(page("first", live["first"]), lookup))
	delete(live, "second")
	require.Empty(t, h.service.listWindows(page("second", second), lookup))
	require.Equal(t, []Info{{Name: MainWindowName, Kind: KindWorkspace, Focused: true}}, h.service.List(t.Context()))
}
