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
	service := &Service{pageStarted: func(window application.Window) { told = append(told, window) }}
	window := namedWindow{name: "window-2"}
	call := context.WithValue(context.Background(), application.WindowKey, window)
	service.PageStarted(call)
	require.Equal(t, []application.Window{window}, told)

	// A page of a browser is never the page of the native window that Wails fell back to, and a call that no window made has no page.
	service.PageStarted(invocation.WithPage(call, "tab"))
	service.PageStarted(context.Background())
	require.Len(t, told, 1)
	(&Service{}).PageStarted(call)
}
