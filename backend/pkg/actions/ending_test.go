package actions

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// endWindow is the native window: each question it is given waits for an answer or for its end.
type endWindow struct {
	shown   chan access.Confirmation
	changes chan access.EndChange
	answer  chan bool
	broken  error
	open    atomic.Int32
}

func newEndWindow() *endWindow {
	return &endWindow{shown: make(chan access.Confirmation, 8), changes: make(chan access.EndChange, 8), answer: make(chan bool), broken: nil}
}

func (w *endWindow) ApproveEnd(ctx context.Context, c access.Confirmation, changes <-chan access.EndChange) (bool, error) {
	if w.broken != nil {
		return false, w.broken
	}
	w.open.Add(1)
	defer w.open.Add(-1)
	w.shown <- c
	for {
		select {
		case change := <-changes:
			w.changes <- change
		case answer := <-w.answer:
			return answer, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// reply answers the one window that is open. One that was just replaced may still be closing, and must not take the answer.
func (w *endWindow) reply(t *testing.T, answer bool) {
	t.Helper()
	require.Eventually(t, func() bool { return w.open.Load() == 1 }, 10*time.Second, time.Millisecond)
	w.answer <- answer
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
	// The window was answered at the admission: the run is accepted once it has its handle and its first event is no longer outstanding.
	for {
		f.hub.runs.mu.Lock()
		accepted := len(f.hub.runs.entries) == 1 && len(f.hub.runs.awaited) == 0
		changed := f.hub.runs.changed
		f.hub.runs.mu.Unlock()
		if accepted {
			return f
		}
		<-changed
	}
}

func TestOnlyARunThatAStopReachesIsAskedAbout(t *testing.T) {
	for mode, want := range map[sdkaction.Cancellation]int{sdkaction.CancellationStop: 1, sdkaction.CancellationDetach: 0, "": 0} {
		f := startEndRun(t, mode)
		endings := NewEndings(f.hub, nil)
		require.Len(t, endings.Running(EndScope{PluginID: "", ConnectionID: ""}), want, "cancellation %q", mode)
		// What goes on without the app is counted for the question of a disconnect.
		goesOn := 0
		if mode == sdkaction.CancellationDetach {
			goesOn = 1
		}
		require.Equal(t, goesOn, endings.GoesOn(pipelineGuardPlugin, "conn-1"), "cancellation %q", mode)
		require.Zero(t, endings.GoesOn(pipelineGuardPlugin, "another"))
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
	require.Equal(t, "Quit and stop 1 running activity?", question.Title)
	require.Equal(t, "Stop and quit", question.Label)
	require.Equal(t, []access.EndedOperation{{Title: "Run native stream", State: "Running", Plugin: pipelineGuardPlugin, Where: "", Connection: access.ConnectionRef{Plugin: pipelineGuardPlugin, Connection: "conn-1"}}}, question.Operations)
	require.False(t, question.Stopping)

	window.answer <- false
	require.Equal(t, apperror.CodeDeclined, apperror.ForResource(receiveConsentTest(t, done).err, "").Code)
	require.Empty(t, f.stopped)
	require.Len(t, endings.Running(quitting().Scope), 1)
	require.Empty(t, f.hub.runs.ending)
}

func TestTheEndOfAConnectionNamesIt(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	f.hub.host = namingHost{diagnosticHost: diagnosticHost{}, name: "West cluster"}
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	for scope, want := range map[EndScope]string{
		{PluginID: pipelineGuardPlugin, ConnectionID: "conn-1"}: "West cluster",
		{PluginID: pipelineGuardPlugin}:                         "",
		{}:                                                      "",
	} {
		done := prepareEnd(t, endings, Ending{Scope: scope, Verb: "Disconnect", Do: "disconnect"}, nil)
		require.Equal(t, want, receiveConsentTest(t, window.shown).ConnectionName, scope)
		window.answer <- false
		require.Error(t, receiveConsentTest(t, done).err)
	}
}

func TestTheEndOfAConnectionWhoseNameIsSharedSaysItsIDInItsRowsToo(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	f.hub.host = namingHost{diagnosticHost: diagnosticHost{}, name: "West cluster", shared: true}
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	done := prepareEnd(t, endings, Ending{Scope: EndScope{PluginID: pipelineGuardPlugin, ConnectionID: "conn-1"}, Verb: "Disconnect", Do: "disconnect"}, nil)
	question := receiveConsentTest(t, window.shown)
	require.Equal(t, "West cluster (conn-1)", question.ConnectionName)
	require.Equal(t, "West cluster (conn-1)", question.Operations[0].Where)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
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
	require.Equal(t, "Stopping 1 activity", waiting.Title)
	require.Equal(t, "Quit now", waiting.Label)
	require.Equal(t, "Stopping", waiting.Operations[0].State)
	require.Empty(t, done, "the run has not ended")
	_, request := admitRunTestRequest(t)
	_, err := f.hub.runs.reserve(request, func() {})
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(err, "").Code, "a run started while the host ends")
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(receiveConsentTest(t, f.start(f.owner)).err, "").Code)
	_, err = f.hub.admitActionPolicy(f.owner, "resource.Action", request.Target())
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(err, "").Code, "a run with no stream started while the host ends")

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
	require.True(t, receiveConsentTest(t, window.changes).Raise, "asked again, the window comes to the front")
	require.Empty(t, window.shown, "asked again, the wait is the same")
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

func TestAskingAgainBringsTheOpenQuestionToTheFront(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	again := make(chan struct{})
	done := prepareEnd(t, NewEndings(f.hub, window), quitting(), again)
	receiveConsentTest(t, window.shown)
	again <- struct{}{}
	require.True(t, receiveConsentTest(t, window.changes).Raise)
	require.Empty(t, window.shown)
	require.Empty(t, f.stopped)
	window.answer <- false
	require.Error(t, receiveConsentTest(t, done).err)
}

func TestWithoutAWindowOnlyAnEndThatMustHappenGoesOn(t *testing.T) {
	for name, tt := range map[string]struct {
		window  EndWindow
		certain bool
		ends    bool
	}{
		"quit":                       {&endWindow{shown: nil, changes: nil, answer: nil, broken: context.DeadlineExceeded}, true, true},
		"disconnect":                 {&endWindow{shown: nil, changes: nil, answer: nil, broken: context.DeadlineExceeded}, false, false},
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
	NewEndings(f.hub, nil).StopNow(ctx)
	require.NoError(t, ctx.Err())
	receiveConsentTest(t, f.stopped)
	receiveConsentTest(t, started)
}

// addEndRun puts an accepted run beside the fixture's own, and returns its end.
func addEndRun(t *testing.T, r *Runs, title string) func() {
	t.Helper()
	_, request := admitRunTestRequest(t)
	reservation, err := r.reserve(request, func() {})
	require.NoError(t, err)
	require.NoError(t, r.track(reservation, &stoppableRun{plugin: "another", connection: "c", label: title, stopOpening: func() {}}))
	return func() { r.release(reservation) }
}

func TestOneYesIsAboutEveryRunThatStartedDuringTheQuestion(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	done := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	var ends []func()
	for count := 2; count < 12; count++ {
		ends = append(ends, addEndRun(t, f.hub.runs, "Upgrade"))
		require.Contains(t, receiveConsentTest(t, window.changes).Title, " running activities?")
	}
	ends[0]()
	require.Equal(t, "Quit and stop 10 running activities?", receiveConsentTest(t, window.changes).Title, "the count follows a run that ends")

	window.answer <- true
	require.True(t, receiveConsentTest(t, window.shown).Stopping, "asked a second time")
	receiveConsentTest(t, f.stopped)
	for _, end := range ends[1:] {
		end()
	}
	close(f.finish)
	require.NoError(t, receiveConsentTest(t, done).err)
	require.Empty(t, window.shown)
}

func TestAnAllowedRestartIsNotAskedAboutAgainAtTheQuit(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	restart := prepareEnd(t, endings, Ending{Scope: quitting().Scope, Verb: "Restart", Do: "restart", Certain: false}, nil)
	receiveConsentTest(t, window.shown)
	window.answer <- true
	receiveConsentTest(t, window.shown)
	window.answer <- true
	resume := receiveConsentTest(t, restart)
	require.NoError(t, resume.err)

	require.NoError(t, receiveConsentTest(t, prepareEnd(t, endings, quitting(), nil)).err, "the plugin has not stopped, and was waited for once")
	require.Empty(t, window.shown)

	resume.release()
	prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown) // A restart that failed decides nothing about the next quit.
	window.answer <- false
}

func TestTheEndOfTheContextEndsTheQuestionAndTheWait(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	for _, waits := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := endings.Prepare(ctx, quitting(), nil)
			done <- err
		}()
		receiveConsentTest(t, window.shown)
		if waits {
			window.answer <- true
			require.True(t, receiveConsentTest(t, window.shown).Stopping)
		}
		cancel()
		require.Equal(t, waits, receiveConsentTest(t, done) == nil)
	}
}

func TestARunOnALentConnectionCountsForBothPlugins(t *testing.T) {
	run := &stoppableRun{plugin: "borrower", owner: "lender", connection: "c", label: "Upgrade", stopOpening: func() {}}
	for _, scope := range []EndScope{{}, {"borrower", "", false}, {"lender", "", false}, {"lender", "c", false}} {
		require.True(t, scope.cuts(run), "%+v", scope)
	}
	for _, scope := range []EndScope{{"borrower", "c", false}, {"lender", "another", false}, {"another", "c", false}} {
		require.False(t, scope.cuts(run), "%+v", scope)
	}
	r := newRuns(nil)
	r.holdScope(EndScope{"lender", "c", false})
	require.Error(t, r.refuses("borrower", "lender", "c"))
	require.NoError(t, r.refuses("borrower", "", "c"))

	// The borrower has a connection of its own with the same id: its end is no end of the lender's.
	r = newRuns(nil)
	r.holdScope(EndScope{"borrower", "c", false})
	require.Error(t, r.refuses("borrower", "", "c"))
	require.NoError(t, r.refuses("borrower", "lender", "c"))
}

func TestARunOnALentConnectionStartsWhileTheBorrowersOwnOfTheSameIDEnds(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	target := invocation.Target{Provider: pipelineGuardPlugin, Connection: "conn-1"}
	release := f.hub.runs.unhold(f.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin, ConnectionID: "conn-1"}))
	_, err := f.hub.admitActionPolicy(f.owner, "resource.Action", target)
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(err, "").Code)
	_, err = f.hub.admitActionPolicy(WithBorrowedRoute(f.owner), "resource.Action", target)
	require.NoError(t, err)
	// The write of a plan is on the connection of the plugin that it names.
	_, err = f.hub.admitActionPolicy(WithBorrowedRoute(f.owner), applyAdmission, target)
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(err, "").Code)
	release()
	defer f.hub.runs.unhold(f.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin}))()
	_, err = f.hub.admitActionPolicy(WithBorrowedRoute(f.owner), "resource.Action", target)
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(err, "").Code)
}

func TestTheEndOfAConnectionLeavesARunOnALentOneOfTheSameID(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	f.hub.runs.mu.Lock()
	for _, handle := range f.hub.runs.entries {
		handle.stoppable.owner = "lender"
	}
	f.hub.runs.mu.Unlock()
	endings := NewEndings(f.hub, nil) // Nobody is asked: what the end reaches is stopped.
	release, ran, err := endings.PrepareConnection(t.Context(), pipelineGuardPlugin, "conn-1", "Disconnect", "disconnect")
	require.NoError(t, err)
	release()
	require.Empty(t, f.stopped, "the lender's run was told to stop")
	require.False(t, ran)
	require.Len(t, endings.Running(EndScope{PluginID: "lender", ConnectionID: "conn-1"}), 1)
}

func TestAnAutomaticUpdateHoldsAPluginOnlyWhileNothingRunsThere(t *testing.T) {
	r := newRuns(nil)
	e := &Endings{runs: r, ask: nil}
	end := addEndRun(t, r, "Upgrade")
	release, running, _, _, changed := e.EndPluginIdle("another")
	require.Nil(t, release)
	require.Equal(t, 1, running)
	end()
	receiveConsentTest(t, changed)
	release, running, _, _, _ = e.EndPluginIdle("another")
	require.Zero(t, running)
	require.Error(t, r.refuses("another", "", "c"))
	release()
	require.NoError(t, r.refuses("another", "", "c"))
}

func TestADisconnectNamesItsConnectionAndWhatElseEnds(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	connection := f.request.Request.Route.Connection
	endings.AlsoEnds = func(_, id string) AlsoEnds { return AlsoEnds{{Noun: "terminal on " + id, Count: 1}} }
	type result struct {
		ran bool
		err error
	}
	done := make(chan result, 1)
	go func() {
		_, ran, err := endings.PrepareConnection(t.Context(), pipelineGuardPlugin, connection, "Disconnect", "disconnect")
		done <- result{ran, err}
	}()
	require.Equal(t, "1 terminal on "+connection, receiveConsentTest(t, window.shown).AlsoEnds)
	window.answer <- false
	kept := receiveConsentTest(t, done)
	require.True(t, kept.ran)
	require.Error(t, kept.err)

	release, ran, err := endings.PrepareConnection(t.Context(), pipelineGuardPlugin, "another", "Disconnect", "disconnect")
	require.NoError(t, err)
	require.False(t, ran)
	release()
}

// countedEnds is what else a connection ends, as it changes while a question is open.
type countedEnds struct{ terminals, forwards atomic.Int32 }

func (c *countedEnds) now(string, string) AlsoEnds {
	return AlsoEnds{{Noun: "terminal", Count: int(c.terminals.Load())}, {Noun: "port forward", Count: int(c.forwards.Load())}}
}

func restarted(t *testing.T, e *Endings, connection string) <-chan endResult {
	t.Helper()
	done := make(chan endResult, 1)
	go func() {
		release, err := e.PrepareRestart(t.Context(), pipelineGuardPlugin, connection, "Sign in again", "sign in")
		done <- endResult{release, err}
	}()
	return done
}

// A restart with nothing running asks only where it ends something else, and says in the question what. A yes covers no more than that.
func TestARestartAsksAboutAllThatItEnds(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	window, ends := newEndWindow(), &countedEnds{}
	endings := NewEndings(f.hub, window)
	endings.AlsoEnds = ends.now
	asks := func(also string) {
		t.Helper()
		question := receiveConsentTest(t, window.shown)
		require.Equal(t, "Sign in again?", question.Title)
		require.Equal(t, "End and sign in", question.Label)
		require.Equal(t, also, question.AlsoEnds)
		require.Empty(t, question.Operations)
	}
	receiveConsentTest(t, restarted(t, endings, "prod")).release() // Nothing else ends, so nobody is asked.

	ends.terminals.Store(2)
	ends.forwards.Store(1)
	done := restarted(t, endings, "prod")
	asks("2 terminals, 1 port forward")
	window.reply(t, false)
	require.Equal(t, apperror.CodeDeclined, endCode(t, receiveConsentTest(t, done).err))

	done = restarted(t, endings, "prod")
	asks("2 terminals, 1 port forward")
	endings.Raise(pipelineGuardPlugin, "another")
	endings.Raise(pipelineGuardPlugin, "prod")
	require.True(t, receiveConsentTest(t, window.changes).Raise)
	require.Empty(t, window.changes, "the question of another connection was raised")
	ends.terminals.Store(1) // Fewer of one kind does not make up for more of another.
	ends.forwards.Store(2)
	window.reply(t, true)
	asks("1 terminal, 2 port forwards")
	ends.forwards.Store(1)
	window.reply(t, true)
	allowed := receiveConsentTest(t, done)
	require.NoError(t, allowed.err, "fewer than the question named")
	allowed.release()

	endings.ask = nil
	require.Error(t, receiveConsentTest(t, restarted(t, endings, "prod")).err, "without a window nothing ends")
}

// Nor does a yes to the question about operations. They run on until every question is answered.
func TestAYesToStopOperationsCoversNoMoreOfTheRest(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window, ends := newEndWindow(), &countedEnds{}
	endings := NewEndings(f.hub, window)
	endings.AlsoEnds = ends.now
	ends.terminals.Store(1)
	done := restarted(t, endings, f.request.Request.Route.Connection)
	question := receiveConsentTest(t, window.shown)
	require.Len(t, question.Operations, 1)
	require.Equal(t, "1 terminal", question.AlsoEnds)
	ends.terminals.Store(2)
	window.reply(t, true)
	question = receiveConsentTest(t, window.shown)
	require.Len(t, question.Operations, 1, "the operation was stopped before the person was asked anew")
	require.Equal(t, "2 terminals", question.AlsoEnds)
	window.reply(t, false)
	require.Equal(t, apperror.CodeDeclined, endCode(t, receiveConsentTest(t, done).err))
}

// A question that closes because its operations ended was not answered. What else would end is asked about by itself.
func TestOperationsThatEndAreNoYesToTheRest(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window, ends := newEndWindow(), &countedEnds{}
	endings := NewEndings(f.hub, window)
	endings.AlsoEnds = ends.now
	ends.terminals.Store(2)
	done := restarted(t, endings, f.request.Request.Route.Connection)
	require.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
	close(f.finish)
	question := receiveConsentTest(t, window.shown)
	require.Empty(t, question.Operations)
	require.Equal(t, "2 terminals", question.AlsoEnds)
	window.reply(t, false)
	require.Equal(t, apperror.CodeDeclined, endCode(t, receiveConsentTest(t, done).err))
}

// A larger end that is under way covers the operations, and so nobody would be asked about them again and again. The sign in gives way to it.
func TestARestartGivesWayToAnEndThatIsUnderWay(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window, ends := newEndWindow(), &countedEnds{}
	endings := NewEndings(f.hub, window)
	endings.AlsoEnds = ends.now
	ends.terminals.Store(1)
	hold := f.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin})
	f.hub.runs.settle(hold)
	// Ends the loop where the test fails.
	t.Cleanup(func() { f.hub.runs.unhold(hold)(); ends.terminals.Store(0) })
	done := restarted(t, endings, f.request.Request.Route.Connection)
	require.Equal(t, apperror.CodeDeclined, endCode(t, receiveConsentTest(t, done).err))
	require.Empty(t, window.shown)
}

// endOf is the end of the fixture's connection, or without one of its whole plugin.
func (f *trackedStopFixture) endOf(connection bool, verb, do string) Ending {
	ending := Ending{Scope: EndScope{PluginID: pipelineGuardPlugin, ConnectionID: ""}, Verb: verb, Do: do, Certain: false}
	if connection {
		ending.Scope.ConnectionID = f.request.Request.Route.Connection
	}
	return ending
}

func endCode(t *testing.T, err error) string {
	t.Helper()
	require.Error(t, err)
	return apperror.ForResource(err, "").Code
}

func TestTheSameEndJoinsTheOpenQuestion(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	first := prepareEnd(t, endings, f.endOf(true, "Disconnect", "disconnect"), nil)
	receiveConsentTest(t, window.shown)
	second := prepareEnd(t, endings, f.endOf(true, "Disconnect", "disconnect"), nil)
	require.True(t, receiveConsentTest(t, window.changes).Raise)
	require.Empty(t, window.shown)
	window.answer <- true
	receiveConsentTest(t, f.stopped)
	close(f.finish)
	require.NoError(t, receiveConsentTest(t, first).err)
	require.NoError(t, receiveConsentTest(t, second).err, "one answer is the answer of both")
}

func TestAnEndThatALargerOneReplacedIsAskedAgain(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	disconnect := prepareEnd(t, endings, f.endOf(true, "Disconnect", "disconnect"), nil)
	require.Contains(t, receiveConsentTest(t, window.shown).Title, "Disconnect")
	quit := prepareEnd(t, endings, quitting(), nil)
	require.Contains(t, receiveConsentTest(t, window.shown).Title, "Quit")
	require.Empty(t, disconnect, "it was dropped")
	require.Empty(t, window.shown, "a second question beside the open one")

	window.reply(t, false)
	require.Equal(t, apperror.CodeDeclined, endCode(t, receiveConsentTest(t, quit).err))
	require.Contains(t, receiveConsentTest(t, window.shown).Title, "Disconnect")
	window.reply(t, false)
	require.Equal(t, apperror.CodeDeclined, endCode(t, receiveConsentTest(t, disconnect).err))
	require.Empty(t, f.stopped)
}

func TestAPageCannotKeepOutTheEndOfItsPlugin(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	refused := make(chan endResult, 32)
	ask := func(ending Ending) {
		done := prepareEnd(t, endings, ending, nil)
		go func() { refused <- <-done }()
	}
	quit := prepareEnd(t, endings, quitting(), nil)
	receiveConsentTest(t, window.shown)
	for i := range endingWaitLimit + 2 {
		ask(f.endOf(true, "Close "+strconv.Itoa(i), "close"))
	}
	for range 2 {
		require.Equal(t, "RESOURCE_LIMIT", endCode(t, receiveConsentTest(t, refused).err), "eight wait, and no more")
	}
	disable := prepareEnd(t, endings, f.endOf(false, "Disable plugin", "disable"), nil)
	require.Equal(t, "RESOURCE_LIMIT", endCode(t, receiveConsentTest(t, refused).err), "it takes the place of one that it covers")
	window.reply(t, false)
	require.Error(t, receiveConsentTest(t, quit).err)
	receiveConsentTest(t, window.shown)

	// Whatever is open of the plugin now, a person who disables it is asked at once.
	uninstall := prepareEnd(t, endings, f.endOf(false, "Uninstall plugin", "uninstall"), nil)
	require.Contains(t, receiveConsentTest(t, window.shown).Title, "Uninstall")
	require.Empty(t, disable)
	require.Empty(t, uninstall)
	window.reply(t, true)
	receiveConsentTest(t, f.stopped)
	close(f.finish)
	require.NoError(t, receiveConsentTest(t, uninstall).err)
	require.NoError(t, receiveConsentTest(t, disable).err)
	for range endingWaitLimit - 1 {
		require.NoError(t, receiveConsentTest(t, refused).err, "nothing runs any more")
	}
}

func TestAQuestionNamesThePluginsFromTheHostsRecords(t *testing.T) {
	f := startEndRun(t, sdkaction.CancellationStop)
	window := newEndWindow()
	endings := NewEndings(f.hub, window)
	endings.PluginName = func(id string) string { return "Named “" + id + "”" }
	go func() { _, _ = endings.PreparePlugin(t.Context(), pipelineGuardPlugin, "Disable plugin", "disable") }()
	question := receiveConsentTest(t, window.shown)
	encoded, err := json.Marshal(question.Operations)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"plugin":`+strconv.Quote("Named "+pipelineGuardPlugin))
	require.Equal(t, "Disable plugin “Named "+pipelineGuardPlugin+"” and stop 1 running activity?", question.Title)
	window.answer <- false
}
