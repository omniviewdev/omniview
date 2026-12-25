package actions

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// endWindow is the native window: each question it is given waits for an answer or for its end.
type endWindow struct {
	shown  chan access.Confirmation
	answer chan bool
	broken error
}

func newEndWindow() *endWindow {
	return &endWindow{shown: make(chan access.Confirmation, 8), answer: make(chan bool), broken: nil}
}

func (w *endWindow) Approve(ctx context.Context, c access.Confirmation) (bool, error) {
	if w.broken != nil {
		return false, w.broken
	}
	w.shown <- c
	select {
	case answer := <-w.answer:
		return answer, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

type endResult struct {
	release func()
	err     error
}

func prepareEnd(t *testing.T, e *Endings, ending Ending, again <-chan struct{}) <-chan endResult {
	t.Helper()
	done := make(chan endResult, 1)
	go func() {
		release, err := e.Prepare(t.Context(), ending, again)
		done <- endResult{release, err}
	}()
	return done
}

func quitting() Ending {
	return Ending{Scope: EndScope{PluginID: "", ConnectionID: ""}, Verb: "Quit", Do: "quit", Certain: true}
}

// startEndRun starts the fixture's streaming run and waits until it is accepted.
func startEndRun(t *testing.T, mode sdkaction.Cancellation) *trackedStopFixture {
	t.Helper()
	f := newTrackedStopFixture(t, mode, true)
	started := f.start(f.owner)
	receiveConsentTest(t, f.dispatched)
	close(f.ready)
	require.NoError(t, receiveConsentTest(t, started).err)
	return f
}

func TestOnlyARunThatAStopReachesIsAskedAbout(t *testing.T) {
	for mode, want := range map[sdkaction.Cancellation]int{sdkaction.CancellationStop: 1, sdkaction.CancellationDetach: 0, "": 0} {
		f := startEndRun(t, mode)
		require.Len(t, NewEndings(f.hub, nil).Running(EndScope{PluginID: "", ConnectionID: ""}), want, "cancellation %q", mode)
	}
	for effect, want := range map[sdkaction.Effect]bool{
		sdkaction.EffectRead: false, sdkaction.EffectOpenUI: false, sdkaction.EffectWrite: true, sdkaction.EffectDestructive: true,
	} {
		var d sdkaction.Descriptor
		d.Cancellation, d.Effect = sdkaction.CancellationStop, effect
		require.Equal(t, want, endsWithHost(&d), effect)
	}
}

func TestKeepRunningEndsNothingAndAdmitsRunsAgain(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	done := prepareEnd(t, endings, quitting(), nil)
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "Quit and stop 1 running operation?", question.Title)
	require.Equal(t, "Stop and quit", question.Label)
	require.Equal(t, []access.EndedOperation{{Title: "Run native stream", State: "Starting"}}, question.Operations)
	require.False(t, question.Stopping)

	window.answer <- false
	require.Equal(t, apperror.CodeDeclined, apperror.ForResource(receiveConsentTest(t, done).err, "").Code)
	require.Empty(t, f.stopped)
	require.Len(t, endings.Running(quitting().Scope), 1)
	require.Empty(t, f.hub.runs.ending)
}

func TestStopAndQuitAsksThePluginToStopAndWaitsForTheEnd(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	done := prepareEnd(t, NewEndings(f.hub, window), quitting(), nil)
	receiveConsentTest(t, window.shown)
	window.answer <- true
	receiveConsentTest(t, f.stopped)

	waiting := receiveConsentTest(t, window.shown)
	require.True(t, waiting.Stopping)
	require.Equal(t, "Stopping 1 operation", waiting.Title)
	require.Equal(t, "Quit now", waiting.Label)
	require.Equal(t, "Stopping", waiting.Operations[0].State)
	require.Empty(t, done, "the run has not ended")
	_, request := admitRunTestRequest(t)
	_, err := f.hub.runs.reserve(request, func() {})
	require.Error(t, err, "a run started while the host ends")

	close(f.finish)
	require.NoError(t, receiveConsentTest(t, done).err)
}

func TestQuitNowDoesNotWaitForAPluginThatDoesNotStop(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	again := make(chan struct{})
	done := prepareEnd(t, NewEndings(f.hub, window), quitting(), again)
	receiveConsentTest(t, window.shown)
	window.answer <- true
	require.True(t, receiveConsentTest(t, window.shown).Stopping)
	again <- struct{}{}
	require.True(t, receiveConsentTest(t, window.shown).Stopping, "asked again, the wait goes on in a new window")
	require.Empty(t, done)
	window.answer <- true
	require.NoError(t, receiveConsentTest(t, done).err)
}

func TestARunThatEndsClosesTheQuestionAndTheEndGoesOn(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	done := prepareEnd(t, NewEndings(f.hub, window), quitting(), nil)
	receiveConsentTest(t, window.shown)
	close(f.finish)
	require.NoError(t, receiveConsentTest(t, done).err)
	require.Empty(t, f.stopped)
}

func TestAskingAgainOpensTheQuestionAnew(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	again := make(chan struct{})
	done := prepareEnd(t, NewEndings(f.hub, window), quitting(), again)
	first := receiveConsentTest(t, window.shown)
	again <- struct{}{}
	second := receiveConsentTest(t, window.shown)
	require.NotEqual(t, first.ID, second.ID)
	require.Empty(t, f.stopped)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}

func TestWithoutAWindowOnlyAnEndThatMustHappenGoesOn(t *testing.T) {
	for name, tt := range map[string]struct {
		window  access.Approver
		certain bool
		ends    bool
	}{
		"quit":                       {&endWindow{shown: nil, answer: nil, broken: context.DeadlineExceeded}, true, true},
		"disconnect":                 {&endWindow{shown: nil, answer: nil, broken: context.DeadlineExceeded}, false, false},
		"a build that has no window": {nil, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := startEndRun(t, sdkaction.CancellationStop)
			ending := quitting()
			ending.Certain = tt.certain
			done := prepareEnd(t, NewEndings(f.hub, tt.window), ending, nil)
			if !tt.ends {
				require.Equal(t, apperror.CodeConfirmationUnavailable, apperror.ForResource(receiveConsentTest(t, done).err, "").Code)
				require.Empty(t, f.stopped)
				return
			}
			receiveConsentTest(t, f.stopped)
			close(f.finish)
			require.NoError(t, receiveConsentTest(t, done).err)
		})
	}
}

func TestAnEndAsksOnlyAboutItsOwnScope(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	endings := NewEndings(f.hub, newEndWindow())
	plugin, connection := pipelineGuardPlugin, f.request.Request.Route.Connection
	require.Len(t, endings.Running(EndScope{PluginID: plugin, ConnectionID: connection}), 1)
	require.Len(t, endings.Running(EndScope{PluginID: plugin, ConnectionID: ""}), 1)
	for _, scope := range []EndScope{{PluginID: plugin, ConnectionID: "another"}, {PluginID: "another", ConnectionID: connection}} {
		release, err := endings.Prepare(t.Context(), Ending{Scope: scope, Verb: "Disconnect", Do: "disconnect", Certain: false}, nil)
		require.NoError(t, err)
		release()
	}
}

func TestAnEndStopsARunThatIsNotAcceptedYet(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	started := f.start(f.owner)
	receiveConsentTest(t, f.dispatched)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	NewEndings(f.hub, nil).StopNow(ctx, quitting().Scope)
	require.NoError(t, ctx.Err())
	receiveConsentTest(t, f.stopped)
	receiveConsentTest(t, started)
}
