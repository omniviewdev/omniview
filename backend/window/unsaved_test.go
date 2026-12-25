package window

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAWindowWithUnsavedChangesClosesOnlyOnAYes(t *testing.T) {
	h := newTestHarness(t, "", 0)
	asked, answer, answered := make(chan []string, 4), make(chan bool), make(chan struct{}, 4)
	unsaved := GuardUnsaved(h.service, func(name string, held func() []UnsavedTab) bool {
		question := []string{name}
		for _, tab := range held() {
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

	// A tab that the yes was not about, said before the close that it allowed: the window is asked about again.
	closed := make(chan struct{})
	h.native(second).closed = closed
	require.NoError(t, h.service.Close(second))
	<-asked
	answer <- true
	<-closed
	require.Empty(t, unsaved())
}

// A yes is kept only for the close that it answers: after "Keep editing" a window is asked about again, whatever an earlier answer of that close said.
func TestAfterKeepEditingTheWindowIsAskedAboutAgain(t *testing.T) {
	h := newTestHarness(t, "", 0)
	asked, answer, answered := make(chan []UnsavedTab, 4), make(chan bool), make(chan struct{}, 4)
	GuardUnsaved(h.service, func(_ string, held func() []UnsavedTab) bool {
		asked <- held()
		defer func() { answered <- struct{}{} }()
		return <-answer
	})
	name := h.open(t, KindWorkspace, nil)
	holds := func(ids ...string) {
		tabs := make([]UnsavedTab, len(ids))
		for i, id := range ids {
			tabs[i] = UnsavedTab{ID: id, Title: id}
		}
		require.NoError(t, h.service.SetUnsaved(context.Background(), name, tabs))
	}
	closed := make(chan struct{})
	h.native(name).closed = closed
	holds("web")
	require.NoError(t, h.service.Close(name))
	<-asked
	answer <- false
	<-answered
	holds("web")
	require.NoError(t, h.service.Close(name))
	select {
	case <-asked:
		answer <- false
	case <-closed:
		t.Fatal("web was discarded on a yes of a close that ended with Keep editing")
	}
}

// What a window holds unsaved says whose page holds it, and whoever waits for it to go is told: at each word of a window and when one closes.
func TestUnsavedChangesSayTheirPluginAndEveryChangeIsToldOfIt(t *testing.T) {
	h := newTestHarness(t, "", 0)
	unsaved := GuardUnsaved(h.service, func(string, func() []UnsavedTab) bool { return true })
	told := 0
	WatchUnsaved(h.service, func() { told++ })
	name := h.open(t, KindWorkspace, nil)

	require.NoError(t, h.service.SetUnsaved(context.Background(), name, []UnsavedTab{{ID: "1", Title: "web", Plugin: "kube"}}))
	require.Equal(t, []UnsavedTab{{ID: name + "/1", Title: "web", Plugin: "kube"}}, unsaved())
	require.Equal(t, 1, told)

	h.service.windowClosed(name)
	require.Empty(t, unsaved())
	require.Equal(t, 2, told)
}
