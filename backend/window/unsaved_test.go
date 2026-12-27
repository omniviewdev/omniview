package window

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAWindowWithUnsavedChangesClosesOnlyOnAYes(t *testing.T) {
	h := newTestHarness(t, "", 0)
	asked, answer, answered := make(chan []string, 4), make(chan bool), make(chan struct{}, 4)
	unsaved := GuardUnsaved(h.service, func(name string, held func() []UnsavedTab) (bool, error) {
		question := []string{name}
		for _, tab := range held() {
			question = append(question, tab.Title)
		}
		asked <- question
		defer func() { answered <- struct{}{} }()
		return <-answer, nil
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
	GuardUnsaved(h.service, func(_ string, held func() []UnsavedTab) (bool, error) {
		asked <- held()
		defer func() { answered <- struct{}{} }()
		return <-answer, nil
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

// A tab closed in the page is asked about in the same question as a window: only a yes there says it may go.
func TestATabCloseAsksInTheAppsQuestion(t *testing.T) {
	h := newTestHarness(t, "", 0)
	var asked []UnsavedTab
	answer := false
	var failure error
	GuardUnsaved(h.service, func(_ string, held func() []UnsavedTab) (bool, error) {
		asked = held()
		return answer, failure
	})
	name := h.open(t, KindWorkspace, nil)
	tabs := []UnsavedTab{{ID: "t1", Title: "web"}}

	answer = true
	yes, err := h.service.ConfirmDiscard(context.Background(), name, tabs)
	require.NoError(t, err)
	require.True(t, yes)
	require.Equal(t, tabs, asked)

	answer = false
	yes, err = h.service.ConfirmDiscard(context.Background(), name, tabs)
	require.NoError(t, err)
	require.False(t, yes)

	// A question that no window could show is not a no: the page is told, and asks itself.
	failure = errors.New("no window")
	yes, err = h.service.ConfirmDiscard(context.Background(), name, tabs)
	require.ErrorIs(t, err, failure)
	require.False(t, yes)
}

// A question counts every tab it discards, however few of their titles it keeps.
func TestEveryUnsavedTabIsCounted(t *testing.T) {
	h := newTestHarness(t, "", 0)
	unsaved := GuardUnsaved(h.service, func(string, func() []UnsavedTab) (bool, error) { return false, nil })
	name := h.open(t, KindWorkspace, nil)
	tabs := make([]UnsavedTab, maxUnsavedTitles+6)
	for i := range tabs {
		tabs[i] = UnsavedTab{ID: strconv.Itoa(i), Title: "web"}
	}
	require.NoError(t, h.service.SetUnsaved(context.Background(), name, tabs))
	require.Len(t, unsaved(), len(tabs))
}

// What a window holds unsaved says whose page holds it, and whoever waits for it to go is told: at each word of a window and when one closes.
func TestUnsavedChangesSayTheirPluginAndEveryChangeIsToldOfIt(t *testing.T) {
	h := newTestHarness(t, "", 0)
	unsaved := GuardUnsaved(h.service, func(string, func() []UnsavedTab) (bool, error) { return true, nil })
	told := 0
	WatchUnsaved(h.service, func() { told++ })
	name := h.open(t, KindWorkspace, nil)

	require.NoError(t, h.service.SetUnsaved(context.Background(), name, []UnsavedTab{{ID: "1", Title: "web", Plugin: "kube"}}))
	require.Equal(t, []UnsavedTab{{ID: name + "/1", Title: "web", Plugin: "kube"}}, unsaved())
	require.Equal(t, 1, told)

	// A form in another window, under the same id of that window's page, is another draft of the plugin.
	other := h.open(t, KindWorkspace, nil)
	require.NoError(t, h.service.SetUnsaved(context.Background(), other, []UnsavedTab{{ID: "1", Title: "New web", Plugin: "kube"}}))
	require.Equal(t, []UnsavedTab{{ID: name + "/1", Title: "web", Plugin: "kube"}, {ID: other + "/1", Title: "New web", Plugin: "kube"}}, unsaved())

	h.service.windowClosed(name)
	require.Equal(t, []UnsavedTab{{ID: other + "/1", Title: "New web", Plugin: "kube"}}, unsaved())
	require.Equal(t, 3, told)

	h.service.windowClosed(other)
	require.Empty(t, unsaved())
	require.Equal(t, 4, told)
}

// A page whose process ended took what was typed in it: its window holds nothing unsaved after, and closes without a question.
func TestAPageThatIsGoneHoldsNothingUnsaved(t *testing.T) {
	h := newTestHarness(t, "", 0)
	unsaved := GuardUnsaved(h.service, func(string, func() []UnsavedTab) (bool, error) { return false, nil })
	told := 0
	WatchUnsaved(h.service, func() { told++ })
	name, other := h.open(t, KindWorkspace, nil), h.open(t, KindWorkspace, nil)
	require.NoError(t, h.service.SetUnsaved(context.Background(), name, []UnsavedTab{{ID: "1", Title: "web"}, {ID: "2", Title: "api"}, {ID: "3"}}))
	require.NoError(t, h.service.SetUnsaved(context.Background(), other, []UnsavedTab{{ID: "1", Title: "kept"}}))

	lost := DropUnsaved(h.service, name)

	require.Equal(t, "Unsaved: web, api and 1 more", UnsavedNames(lost))
	require.Equal(t, []UnsavedTab{{ID: other + "/1", Title: "kept"}}, unsaved())
	require.Equal(t, 3, told)
	require.False(t, h.service.holdClose(name), "it closes without a question")
	require.Empty(t, DropUnsaved(h.service, name), "told once")
	require.Equal(t, 3, told)
}

// A window with no name of its own is told by its tab in front, as the window saved it.
func TestAWindowIsCalledByItsTabInFront(t *testing.T) {
	h := newTestHarness(t, "", 0)
	name := h.open(t, KindWorkspace, nil)
	save := func(session string) {
		require.NoError(t, h.service.SaveState(context.Background(), name, "session", session))
	}
	require.Equal(t, "Another Omniview window", Called(h.service, name), "nothing saved yet")

	save(`{"version":2,"tabs":{"version":2,"active":"b","tabs":[{"id":"a","face":{"title":"Home"}},{"id":"b","face":{"title":"web · Pods"}}]}}`)
	require.Equal(t, "The window with “web · Pods”", Called(h.service, name))

	save(`{"version":2,"tabs":{"version":2,"active":"b","tabs":[{"id":"b","face":{"title":"` + strings.Repeat("ü", 80) + `"}}]}}`)
	require.Equal(t, "The window with “"+strings.Repeat("ü", 60)+"…”", Called(h.service, name))

	save(`{"tabs":{"active":"b","tabs":[{"id":"b","face":{"title":"web\nPods\u202e\u0007 now"}}]}}`)
	require.Equal(t, "The window with “web Pods now”", Called(h.service, name), "no line break, control or direction character")

	save(`{"tabs":{"active":"b","tabs":[{"id":"b"}]}}`)
	require.Equal(t, "Another Omniview window", Called(h.service, name), "a tab whose face was not saved")
	save(`"not a session"`)
	require.Equal(t, "Another Omniview window", Called(h.service, name))
	require.Equal(t, "Omniview’s main window", Called(h.service, MainWindowName))
}
