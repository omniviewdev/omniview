package actions

import (
	"errors"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// windows is what the windows hold, as the test changes it.
type windows struct {
	mu     sync.Mutex
	drafts []Draft
}

func (w *windows) hold(titles ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drafts = nil
	for _, title := range titles {
		w.drafts = append(w.drafts, Draft{Key: title, Title: title})
	}
}

func (w *windows) unsaved() []Draft {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.drafts)
}

func lined(e *Endings) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.line)
}

func holding(e *Endings, titles ...string) *windows {
	w := &windows{}
	w.hold(titles...)
	e.Unsaved = w.unsaved
	return w
}

func TestAnEditTypedWhileTheQuitIsAskedAboutIsAskedAboutToo(t *testing.T) {
	for _, answered := range []bool{false, true} {
		f := startEndRun(t, sdkaction.CancellationStop)
		window := newEndWindow()
		endings := NewEndings(f.hub, window)
		held := holding(endings)
		done := prepareEnd(t, endings, quitting(), nil)
		require.Equal(t, "Quit and stop 1 running activity?", receiveConsentTest(t, window.shown).Title)

		held.hold("web")
		if answered {
			window.answer <- true
			receiveConsentTest(t, f.stopped)
		}
		close(f.finish)

		select {
		case question := <-window.shown:
			require.Equal(t, "Quit and discard the changes in “web”?", question.Title)
		case <-done:
			t.Fatalf("answered %v: the quit went on with an edit that no question named", answered)
		}
		window.answer <- false
		require.Error(t, receiveConsentTest(t, done).err)
	}
}

func TestAYesCoversOnlyTheChangesItsQuestionNamed(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	held := holding(endings, "web")

	done := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	held.hold("web", "api")
	window.answer <- true
	select {
	case question := <-window.shown:
		require.Equal(t, "Quit and discard the changes in 2 places?", question.Title)
	case <-done:
		t.Fatal("the yes to “web” discarded “api” too")
	}
	// What was saved meanwhile is not asked about.
	held.hold()
	window.answer <- true
	require.NoError(t, receiveConsentTest(t, done).err)
	require.Empty(t, window.shown)
}

func TestAnAllowedRestartIsAskedAboutAgainOnlyForNewChanges(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	held := holding(endings)
	restart := Ending{Scope: EndScope{PluginID: "", ConnectionID: ""}, Verb: "Restart", Do: "restart", Certain: false}
	release, err := endings.Prepare(t.Context(), restart, nil)
	require.NoError(t, err)
	defer release()

	held.hold("web")
	require.False(t, endings.EndIdle(), "a quit must not take an edit typed after the restart was allowed")
	done := prepareEnd(t, endings, restart, nil)
	select {
	case question := <-window.shown:
		require.Equal(t, "Restart and discard the changes in “web”?", question.Title)
	case <-done:
		t.Fatal("the restart went on without asking about the edit")
	}
	window.answer <- true
	again := receiveConsentTest(t, done)
	require.NoError(t, again.err)
	defer again.release()

	// The quit that the restart makes asks nothing: the person said yes to these.
	require.True(t, endings.EndIdle())
	require.Empty(t, window.shown)
}

func TestAQuitAsksAboutUnsavedChangesWhereNothingRuns(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	holding(endings, "web")

	require.False(t, endings.EndIdle(), "a quit must not take the changes without a question")
	done := prepareEnd(t, endings, quitting(), nil)
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Quit and discard the changes in “web”?", question.Title)
	require.Equal(t, "Discard and quit", question.Label)
	require.True(t, question.Unsaved)
	require.Empty(t, question.Operations)

	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}

func TestAQuitSaysTheOperationsAndTheUnsavedChangesInOneQuestion(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	holding(endings, "web", "api")
	done := prepareEnd(t, endings, quitting(), nil)
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Quit, stop 1 running activity and discard the changes in 2 places?", question.Title)
	require.Equal(t, []string{"web", "api"}, question.Discards, "the names are listed, not cut off with the title")
	require.Equal(t, "Stop, discard and quit", question.Label)
	require.Len(t, question.Operations, 1)

	// The operation ends while the person reads: the changes are still asked about.
	close(f.finish)
	change := receiveConsentTest(t, window.changes)
	require.Equal(t, "Quit and discard the changes in 2 places?", change.Title)
	require.Empty(t, change.Operations)

	window.answer <- true
	require.NoError(t, receiveConsentTest(t, done).err)
	require.Empty(t, window.shown, "one window says both")
}

func TestClosingAWindowWithUnsavedChangesAsksAndAQuitTakesItsPlace(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	holding(endings, "web", "api", "db")
	closing := func() <-chan bool {
		answered := make(chan bool, 1)
		go func() {
			closed, err := endings.ConfirmDiscard(t.Context(), "win-2", func() []Draft { return []Draft{{Key: "web", Title: "web"}} })
			assert.NoError(t, err)
			answered <- closed
		}()
		return answered
	}

	answered := closing()
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Discard the changes in “web”?", question.Title)
	require.Equal(t, "Discard", question.Label)
	require.Equal(t, "end-operations", question.Stage)
	require.True(t, question.Unsaved)
	window.answer <- true
	require.True(t, receiveConsentTest(t, answered))

	answered = closing()
	receiveConsentTest(t, window.shown)
	done := prepareEnd(t, endings, quitting(), nil)
	require.False(t, receiveConsentTest(t, answered), "the quit's question replaced it: the window stays")
	require.Equal(t, "Quit and discard the changes in 3 places?", receiveConsentTest(t, window.shown).Title)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}

func TestNoCloseIsAskedAboutAfterAYesToQuit(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	holding(endings, "web")
	done := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	answered := make(chan bool, 1)
	go func() {
		closed, err := endings.ConfirmDiscard(t.Context(), "win-2", func() []Draft { return []Draft{{Key: "web", Title: "web"}} })
		assert.NoError(t, err)
		answered <- closed
	}()
	for lined(endings) != 1 { // Until the close waits behind the quit.
		runtime.Gosched()
	}

	window.answer <- true
	require.NoError(t, receiveConsentTest(t, done).err)
	select {
	case question := <-window.shown:
		t.Fatalf("a second question after a yes to quit: %s", question.Title)
	case closed := <-answered:
		require.False(t, closed, "the quit closes the window")
	}
}

func TestAYesCoversWhatIsLeftOfWhatItNamed(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	held := holding(endings, "web", "api")
	done := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	// "api" is saved while the question is open: the yes named what is left.
	held.hold("web")
	window.answer <- true
	select {
	case question := <-window.shown:
		t.Fatalf("asked again about what the yes named: %s", question.Title)
	case result := <-done:
		require.NoError(t, result.err)
	}
}

// A window that changes what it says at every answer is asked twice by name, and then about everything: an end is never a loop.
func TestTheThirdQuestionIsAboutEverything(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	held := holding(endings, "one")
	done := prepareEnd(t, endings, quitting(), nil)
	for _, step := range []struct{ title, next string }{
		{"Quit and discard the changes in “one”?", "two"},
		{"Quit and discard the changes in “two”?", "three"},
		{"Quit and discard all unsaved changes?", "four"},
	} {
		require.Equal(t, step.title, receiveConsentTest(t, window.shown).Title)
		held.hold(step.next)
		window.answer <- true
	}
	select {
	case question := <-window.shown:
		t.Fatalf("a fourth question: %s", question.Title)
	case result := <-done:
		require.NoError(t, result.err)
	}
}

// What is unsaved is lost on the person's yes alone: a quit that no window could ask about stops at once, whatever the windows go on to say, and nothing that runs
// is stopped for it.
func TestAQuitThatCannotAskKeepsWhatIsUnsaved(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	window.broken = errors.New("no window")
	endings := NewEndings(f.hub, window)
	reads := 0
	endings.Unsaved = func() []Draft {
		if reads++; reads > 20 {
			t.Error("the quit reads the windows again and again")
			return nil
		}
		return []Draft{{Key: strconv.Itoa(reads), Title: "web"}}
	}
	warned := 0
	endings.Warn = func(string) { warned++ }
	_, err := endings.Prepare(t.Context(), quitting(), nil)
	require.Error(t, err, "the quit goes ahead, and the changes are lost")
	require.Equal(t, apperror.CodeConfirmationUnavailable, apperror.ForResource(err, "").Code)
	require.Empty(t, f.stopped)
	require.Equal(t, 1, warned)
}

// The same where the window fails later: an edit typed while the operations stop was in no question, and no window can ask about it.
func TestAQuitKeepsAnEditTypedWhileItStopsWhereNoWindowCanAsk(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	held := holding(endings)
	done := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	window.answer <- true
	receiveConsentTest(t, f.stopped)
	held.hold("web")
	window.broken = errors.New("no window")
	close(f.finish)

	err := receiveConsentTest(t, done).err
	require.Error(t, err, "the quit goes ahead, and the edit is lost")
	require.Equal(t, apperror.CodeConfirmationUnavailable, apperror.ForResource(err, "").Code)
}

// A no ends the attempt, and every yes of it: the next one asks again about all that there is.
func TestAfterKeepEditingNothingIsCovered(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	held := holding(endings, "web")
	done := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	held.hold("web", "api")
	window.answer <- true
	receiveConsentTest(t, window.shown)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)

	held.hold("web")
	done = prepareEnd(t, endings, quitting(), nil)
	require.Equal(t, "Quit and discard the changes in “web”?", receiveConsentTest(t, window.shown).Title)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}

func TestAQuestionNamesSoManyTabsAndCountsThemAll(t *testing.T) {
	drafts := make([]Draft, maxListedDrafts+6)
	for i := range drafts {
		drafts[i] = Draft{Key: strconv.Itoa(i), Title: "web"}
	}
	names := listedNames(drafts)
	require.Len(t, names, maxListedDrafts+1)
	require.Equal(t, "and 6 more", names[maxListedDrafts])
	require.Equal(t, "the changes in 70 places", discards(drafts, false))
}

func TestACloseThatNoWindowCanAskAboutSaysSo(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	window.broken = errors.New("no window")
	closed, err := NewEndings(f.hub, window).ConfirmDiscard(t.Context(), "win-2", func() []Draft { return []Draft{{Key: "web", Title: "web"}} })
	require.Error(t, err)
	require.False(t, closed)
}
