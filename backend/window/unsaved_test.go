package window

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAWindowWithUnsavedChangesClosesOnlyOnAYes(t *testing.T) {
	h := newTestHarness(t, "", 0)
	asked, answer, answered := make(chan []string, 4), make(chan bool), make(chan struct{}, 4)
	unsaved := GuardUnsaved(h.service, func(name string, titles []string) bool {
		asked <- append([]string{name}, titles...)
		defer func() { answered <- struct{}{} }()
		return <-answer
	})
	first, second := h.open(t, KindWorkspace, nil), h.open(t, KindWorkspace, nil)
	listed := func() []string {
		var names []string
		for _, info := range h.service.List(context.Background()) {
			names = append(names, info.Name)
		}
		return names
	}

	// A window with nothing unsaved closes at once.
	require.NoError(t, h.service.SetUnsaved(context.Background(), first, []string{}))
	require.NoError(t, h.service.Close(first))
	require.NotContains(t, listed(), first)

	require.NoError(t, h.service.SetUnsaved(context.Background(), second, []string{"web"}))
	require.Equal(t, []string{"web"}, unsaved())
	require.NoError(t, h.service.Close(second))
	require.Contains(t, listed(), second, "the unsaved changes were discarded without asking")
	require.Equal(t, []string{second, "web"}, <-asked)
	answer <- false
	<-answered
	require.Contains(t, listed(), second)

	closed := make(chan struct{})
	h.native(second).closed = closed
	require.NoError(t, h.service.Close(second))
	<-asked
	answer <- true
	<-closed
	require.Empty(t, unsaved())
}
