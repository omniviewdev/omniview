package window

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type namedWindow struct {
	application.Window
	name string
}

func (w namedWindow) Name() string { return w.name }
func (w namedWindow) ID() uint     { return 7 }

func TestFromMainWindowIsTheMainNativeWindowAlone(t *testing.T) {
	call := func(name string) context.Context {
		return context.WithValue(context.Background(), application.WindowKey, namedWindow{name: name})
	}
	require.True(t, FromMainWindow(call(MainWindowName)))
	require.False(t, FromMainWindow(call("window-2")))
	require.False(t, FromMainWindow(context.Background()))
	// A page of a browser tab is never the main window, whatever native window Wails fell back to.
	require.False(t, FromMainWindow(invocation.WithPage(call(MainWindowName), "tab")))
}

func TestTheNewPageOfANativeWindowIsToldOfItsOwnWindowAlone(t *testing.T) {
	var told []application.Window
	service := &Service{pageStarted: func(window application.Window, began float64) {
		told = append(told, window)
		require.InDelta(t, 12.5, began, 0)
	}}
	window := namedWindow{name: "window-2"}
	call := context.WithValue(context.Background(), application.WindowKey, window)
	service.PageStarted(call, 12.5)
	require.Equal(t, []application.Window{window}, told)

	// A page of a browser is never the page of the native window that Wails fell back to, and a call that no window made has no page.
	service.PageStarted(invocation.WithPage(call, "tab"), 12.5)
	service.PageStarted(context.Background(), 12.5)
	require.Len(t, told, 1)
	(&Service{}).PageStarted(call, 12.5)
}
