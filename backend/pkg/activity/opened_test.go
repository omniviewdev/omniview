package activity

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type namedWindow struct {
	*feedWindow
	name string
}

func (w namedWindow) Name() string { return w.name }

func TestTheRunOfAPressIsForOneWindowAndOnce(t *testing.T) {
	f := newFeedFrontend(t)
	feed, _ := newFeedWindow(1)
	window := namedWindow{feedWindow: feed, name: "second"}
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	none := OpenedRun{Open: false, Run: ""}
	got, err := f.TakeOpened(ctx)
	require.NoError(t, err)
	require.Equal(t, none, got)
	f.Service.AskToOpen("another", "a")
	got, err = f.TakeOpened(ctx)
	require.NoError(t, err)
	require.Equal(t, none, got)
	f.Service.AskToOpen(window.Name(), "a")
	for _, want := range []OpenedRun{{Open: true, Run: "a"}, none} {
		got, err = f.TakeOpened(ctx)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	f.Service.AskToOpen(window.Name(), "")
	got, err = f.TakeOpened(ctx)
	require.NoError(t, err)
	require.Equal(t, OpenedRun{Open: true, Run: ""}, got, "the list")
	_, err = f.TakeOpened(t.Context())
	require.Error(t, err)
}
