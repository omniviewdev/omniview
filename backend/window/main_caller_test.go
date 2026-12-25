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
