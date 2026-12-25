package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func holding(e *Endings, titles ...string) *Endings {
	e.Unsaved = func() []string { return titles }
	return e
}

func TestAQuitAsksAboutUnsavedChangesWhereNothingRuns(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := holding(NewEndings(f.hub, window), "web")

	require.False(t, endings.EndIdle(), "a quit must not take the changes without a question")
	done := prepareEnd(t, endings, quitting(), nil)
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Quit and discard the changes in web?", question.Title)
	require.Equal(t, "Discard and quit", question.Label)
	require.True(t, question.Unsaved)
	require.Empty(t, question.Operations)

	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}

func TestAQuitSaysTheOperationsAndTheUnsavedChangesInOneQuestion(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := holding(NewEndings(f.hub, window), "web", "api")
	done := prepareEnd(t, endings, quitting(), nil)
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Quit, stop 1 running operation and discard the changes in web and api?", question.Title)
	require.Equal(t, "Stop, discard and quit", question.Label)
	require.Len(t, question.Operations, 1)

	// The operation ends while the person reads: the changes are still asked about.
	close(f.finish)
	change := receiveConsentTest(t, window.changes)
	require.Equal(t, "Quit and discard the changes in web and api?", change.Title)
	require.Empty(t, change.Operations)

	window.answer <- true
	require.NoError(t, receiveConsentTest(t, done).err)
	require.Empty(t, window.shown, "one window says both")
}

func TestClosingAWindowWithUnsavedChangesAsksAndAQuitTakesItsPlace(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window := newEndWindow()
	endings := holding(NewEndings(f.hub, window), "web", "api", "db")
	closing := func() <-chan bool {
		answered := make(chan bool, 1)
		go func() { answered <- endings.ConfirmDiscard(t.Context(), "win-2", []string{"web"}) }()
		return answered
	}

	answered := closing()
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Discard the changes in web?", question.Title)
	require.Equal(t, "Discard", question.Label)
	require.Equal(t, "end-operations", question.Stage)
	require.True(t, question.Unsaved)
	window.answer <- true
	require.True(t, receiveConsentTest(t, answered))

	answered = closing()
	receiveConsentTest(t, window.shown)
	done := prepareEnd(t, endings, quitting(), nil)
	require.False(t, receiveConsentTest(t, answered), "the quit's question replaced it: the window stays")
	require.Equal(t, "Quit and discard the changes in 3 tabs?", receiveConsentTest(t, window.shown).Title)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}
