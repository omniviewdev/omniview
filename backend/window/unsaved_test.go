package window

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAWindowWithUnsavedChangesClosesOnlyOnAYes(t *testing.T) {
	h := newTestHarness(t, "", 0)
	asked, answer, answered := make(chan []string, 4), make(chan bool), make(chan struct{}, 4)
	unsaved := GuardUnsaved(h.service, func(name string, tabs []UnsavedTab) bool {
		question := []string{name}
		for _, tab := range tabs {
			question = append(question, tab.Title)
		}
		asked <- question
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
	holds := func(name string, ids ...string) {
		tabs := make([]UnsavedTab, len(ids))
		for i, id := range ids {
			tabs[i] = UnsavedTab{ID: id, Title: id}
		}
		require.NoError(t, h.service.SetUnsaved(context.Background(), name, tabs))
	}
	holds(first)
	require.NoError(t, h.service.Close(first))
	require.NotContains(t, listed(), first)

	holds(second, "web")
	require.Equal(t, []UnsavedTab{{ID: second + "/web", Title: "web"}}, unsaved())
	require.NoError(t, h.service.Close(second))
	require.Contains(t, listed(), second, "the unsaved changes were discarded without asking")
	require.Equal(t, []string{second, "web"}, <-asked)
	answer <- false
	<-answered
	require.Contains(t, listed(), second)

	// A yes is about the tabs that its question named: an edit typed while it was open is asked about.
	closed := make(chan struct{})
	h.native(second).closed = closed
	require.NoError(t, h.service.Close(second))
	<-asked
	holds(second, "web", "api")
	answer <- true
	<-answered
	select {
	case question := <-asked:
		require.Equal(t, []string{second, "web", "api"}, question)
	case <-closed:
		t.Fatal("the yes to web discarded api too")
	}
	require.Contains(t, listed(), second)

	answer <- true
	<-closed
	require.Empty(t, unsaved())
}
