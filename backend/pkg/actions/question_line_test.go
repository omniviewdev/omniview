package actions

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The line of questions: who may wait in it, who goes first, what a run says while it waits, and what ends a question that nobody saw.

const (
	lineAgentLimit  = 2
	lineAgentsLimit = 6
	lineOwnPlaces   = 4
)

// lineApprover shows one question after another and answers each when the test says so.
type lineApprover struct {
	shown  chan access.Confirmation
	answer chan bool
	// down hears of each question that was taken down with no answer.
	down chan string
}

func newLineApprover() *lineApprover {
	const room = 64
	return &lineApprover{shown: make(chan access.Confirmation, room), answer: make(chan bool), down: make(chan string, room)}
}

func (a *lineApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	a.shown <- req
	select {
	case yes := <-a.answer:
		return yes, nil
	case <-ctx.Done():
		a.down <- req.Title
		return false, ctx.Err()
	}
}

type lineFixture struct {
	*testing.T

	broker   *Broker
	approver *lineApprover
	window   *invocation.Scope
	locked   atomic.Bool
}

func newLineFixture(t *testing.T, asked access.Approver, approver *lineApprover) *lineFixture {
	t.Helper()
	f := &lineFixture{T: t, approver: approver, window: invocation.NewScope(invocation.KindWindow)}
	f.broker = NewBroker(asked, WithPresence(func() bool { return !f.locked.Load() }, nil))
	return f
}

func inLine(t *testing.T, test func(t *testing.T, f *lineFixture)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		approver := newLineApprover()
		test(t, newLineFixture(t, approver, approver))
	})
}

func (f *lineFixture) ask(ctx context.Context, kind invocation.Kind, title string) <-chan brokerTestDecision {
	reply := askInBackground(ctx, f.broker, access.Confirmation{Title: title, Kind: string(kind)})
	synctest.Wait()
	return reply
}

// own is a question of the person's own press.
func (f *lineFixture) own(title string) <-chan brokerTestDecision {
	return f.ask(admittedAs(f.T, f.window), invocation.KindWindow, title)
}

func (f *lineFixture) agent(session, title string) <-chan brokerTestDecision {
	return f.ask(admittedAs(f.T, invocation.ForAgent(session)), invocation.KindAgent, title)
}

// page is a question of a page, each from a window of its own, so that no window's share is what ends it.
func (f *lineFixture) page(title string) <-chan brokerTestDecision {
	window := invocation.NewScope(invocation.KindWindow)
	return f.ask(withPageLane(admittedAs(f.T, window), laneRun, window.Principal()), invocation.KindWindow, title)
}

func (f *lineFixture) next() access.Confirmation {
	f.Helper()
	synctest.Wait()
	select {
	case req := <-f.approver.shown:
		return req
	default:
		require.FailNow(f, "no question was shown")
		return access.Confirmation{}
	}
}

func waits(t *testing.T, reply <-chan brokerTestDecision) bool {
	t.Helper()
	synctest.Wait()
	select {
	case <-reply:
		return false
	default:
		return true
	}
}

func TestOneAgentHasTwoQuestionsInTheLine(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		for range lineAgentLimit {
			require.True(t, waits(t, f.agent("one", "asked")))
		}
		require.Equal(t, brokerTestDecision{reason: confirmationBusy}, <-f.agent("one", "one too many"))
		require.True(t, waits(t, f.agent("two", "asked")), "another agent has places of its own")

		f.approver.answer <- false
		synctest.Wait()
		require.True(t, waits(t, f.agent("one", "again")), "an answer gives the place back")
	})
}

func TestAllAgentsHaveSixQuestionsInTheLine(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		for _, session := range []string{"one", "two", "three"} {
			for range lineAgentsLimit / 3 {
				require.True(t, waits(t, f.agent(session, "asked")))
			}
		}
		require.Equal(t, brokerTestDecision{reason: confirmationBusy}, <-f.agent("four", "one too many"))
	})
}

func TestAgentsAndPagesLeavePlacesForThePersonsOwnPress(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		for _, session := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
			for range lineAgentLimit {
				f.agent(session, "agent")
			}
		}
		for range confirmationPageLimit {
			f.page("page")
		}
		for range lineOwnPlaces / confirmationOwnPerWindow {
			for range confirmationOwnPerWindow {
				require.True(t, waits(t, f.own("own")), "agents and pages took a place that is the person's")
			}
			f.window = invocation.NewScope(invocation.KindWindow)
		}
	})
}

func TestOneWindowLeavesPlacesForAPressInAnother(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		for range confirmationWindowLimit {
			require.True(t, waits(t, f.own("own")))
		}
		require.Equal(t, brokerTestDecision{reason: confirmationBusy}, <-f.own("one too many"))
		for _, session := range []string{"a", "b", "c"} {
			f.agent(session, "agent")
			f.agent(session, "agent")
		}
		f.window = invocation.NewScope(invocation.KindWindow)
		require.True(t, waits(t, f.own("in another window")))
	})
}

func TestThePersonsOwnPressGoesFirst(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		first := f.own("open")
		require.Equal(t, "open", f.next().Title)
		f.agent("one", "agent")
		f.page("page")
		f.own("own")

		f.approver.answer <- true
		require.Equal(t, brokerTestDecision{approved: true, reason: confirmationApproved}, <-first, "an own question steps back for nobody")
		require.Equal(t, "own", f.next().Title)
		f.approver.answer <- true
		require.Equal(t, "page", f.next().Title, "a press on a page comes before an agent that asked earlier")
		f.approver.answer <- true
		require.Equal(t, "agent", f.next().Title)
	})
}

func TestAnOpenQuestionOfAnotherStepsBackForThePersonsOwnPress(t *testing.T) {
	for _, who := range []string{"agent", "page"} {
		t.Run(who, func(t *testing.T) {
			inLine(t, func(t *testing.T, f *lineFixture) {
				var asked <-chan brokerTestDecision
				if who == "agent" {
					asked = f.agent("one", "theirs")
				} else {
					asked = f.page("theirs")
				}
				before := f.next()
				require.Equal(t, "theirs", before.Title)

				own := f.own("own")
				require.Equal(t, "own", f.next().Title)
				require.Equal(t, "theirs", <-f.approver.down)
				require.True(t, waits(t, asked), "to step back is no answer")
				f.approver.answer <- true
				require.True(t, (<-own).approved)

				after := f.next()
				require.Equal(t, "theirs", after.Title)
				require.NotEqual(t, before.ID, after.ID, "an answer to the window that was taken down answers nothing")
				f.approver.answer <- true
				require.True(t, (<-asked).approved)
			})
		})
	}
}

func TestAnOpenQuestionOfAnAgentStepsBackForAPressOnAPage(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		theirs, mine := new(askingRecording), new(askingRecording)
		asked := f.ask(askingAbout(admittedAs(t, invocation.ForAgent("one")), theirs), invocation.KindAgent, "theirs")
		before := f.next()
		require.Equal(t, before.ID, theirs.shows())

		page := f.ask(askingAbout(withPageLane(admittedAs(t, f.window), laneRun, f.window.Principal()), mine), invocation.KindWindow, "press on a page")
		shown := f.next()
		require.Equal(t, "press on a page", shown.Title)
		require.Equal(t, shown.ID, mine.shows(), "the run whose question is on the screen says so")
		require.True(t, theirs.asks())
		require.Empty(t, theirs.shows())

		f.approver.answer <- true
		require.True(t, (<-page).approved)
		require.Equal(t, f.next().ID, theirs.shows())
		f.approver.answer <- true
		require.True(t, (<-asked).approved)
		require.False(t, theirs.asks())
	})
}

// The clock of a question runs from when it was asked to its answer. To step back stops nothing of it.
func TestAQuestionThatSteppedBackHasNoNewTime(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		asked, start := f.agent("one", "theirs"), time.Now()
		f.next()
		time.Sleep(time.Minute)
		f.own("own")
		require.Equal(t, "own", f.next().Title)
		time.Sleep(30 * time.Second)
		f.approver.answer <- true
		require.Equal(t, "theirs", f.next().Title)
		require.Equal(t, brokerTestDecision{reason: confirmationTimedOut}, <-asked)
		require.Equal(t, confirmationTimeout, time.Since(start))
	})
}

// askingRecording is the record of a run, which says whether the run waits for an answer.
type askingRecording struct {
	Recording

	mu       sync.Mutex
	question string
	turn     uint64
}

func (r *askingRecording) setAsking(question string, turn uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.question, r.turn = question, turn
}

func (r *askingRecording) asks() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.question != ""
}

// shows is the question of the run that is on the screen, if it is.
func (r *askingRecording) shows() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.question == hostactivity.QuestionInLine {
		return ""
	}
	return r.question
}

func TestARunAsksFromItsPlaceInTheLine(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		f.own("open")
		f.next()
		recording := new(askingRecording)
		ctx, leave := context.WithCancel(askingAbout(admittedAs(t, f.window), recording))
		defer leave()
		reply := f.ask(ctx, invocation.KindWindow, "behind")
		require.True(t, recording.asks(), "a run that waits for its turn is not running")
		leave()
		<-reply
		require.False(t, recording.asks())
	})
}

// The list has the questions in the order of these turns, whenever each run began.
func TestTheTurnsOfRunsAreTheOrderInWhichTheyAreAsked(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		f.own("open")
		f.next()
		runs := map[string]*askingRecording{}
		asks := func(ctx context.Context, kind invocation.Kind, name string) {
			runs[name] = new(askingRecording)
			f.ask(askingAbout(ctx, runs[name]), kind, name)
		}
		page := invocation.NewScope(invocation.KindWindow)
		asks(admittedAs(t, invocation.ForAgent("one")), invocation.KindAgent, "agent")
		asks(admittedAs(t, invocation.ForAgent("two")), invocation.KindAgent, "later agent")
		asks(withPageLane(admittedAs(t, page), laneRun, page.Principal()), invocation.KindWindow, "page")
		asks(admittedAs(t, f.window), invocation.KindWindow, "own")

		listed := slices.SortedFunc(maps.Keys(runs), func(a, b string) int { return cmp.Compare(runs[a].turn, runs[b].turn) })
		require.Equal(t, []string{"own", "page", "agent", "later agent"}, listed)
		for _, name := range listed {
			f.approver.answer <- false
			require.Equal(t, name, f.next().Title)
		}
	})
}

func TestAQuestionThatWasNeverShownIsNotThePersonsSilence(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		open := f.own("open")
		f.next()
		reply := f.own("behind")
		// The one before it holds the window to the end of both.
		require.Equal(t, confirmationTimedOut, (<-open).reason)
		decision := <-reply
		require.Empty(t, f.approver.shown)
		require.False(t, decision.approved)
		require.NotEqual(t, confirmationTimedOut, decision.reason)
		var silence expiredConfirmationError
		require.NotErrorAs(t, consentRefusal(decision.reason), &silence)
	})
}

// away locks the screen, or unlocks it, and lets the line look at it.
func (f *lineFixture) away(away bool) {
	f.Helper()
	f.locked.Store(away)
	time.Sleep(lineTick)
	synctest.Wait()
}

func TestALockedScreenTakesTheQuestionDownAndAsksItAnew(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		asked := f.own("asked")
		before := f.next()
		f.away(true)
		require.Equal(t, "asked", <-f.approver.down)
		require.True(t, waits(t, asked), "a lock is no answer")

		other := f.agent("one", "while locked")
		require.Empty(t, f.approver.shown, "nothing is shown on a locked screen")

		f.away(false)
		after := f.next()
		require.Equal(t, "asked", after.Title)
		require.NotEqual(t, before.ID, after.ID)
		f.approver.answer <- true
		require.True(t, (<-asked).approved)
		require.Equal(t, "while locked", f.next().Title)
		f.approver.answer <- false
		require.False(t, (<-other).approved)
	})
}

// What a question showed before it was taken down may be another by now.
func TestAQuestionThatIsAskedAnewIsReadAgain(t *testing.T) {
	for _, refused := range []error{nil, context.Canceled} {
		inLine(t, func(t *testing.T, f *lineFixture) {
			ctx := withFreshQuestion(admittedAs(t, f.window), func(context.Context) (access.Confirmation, error) {
				return access.Confirmation{Title: "3 depend on it", Kind: string(invocation.KindWindow)}, refused
			})
			asked := f.ask(ctx, invocation.KindWindow, "2 depend on it")
			before := f.next()
			require.Equal(t, "2 depend on it", before.Title)
			f.away(true)
			f.away(false)
			if refused != nil {
				require.Equal(t, brokerTestDecision{reason: confirmationChanged}, <-asked, "what cannot be read again is not asked")
				return
			}
			after := f.next()
			require.Equal(t, "3 depend on it", after.Title)
			require.Equal(t, before.RequestedAt, after.RequestedAt)
			f.approver.answer <- true
			require.True(t, (<-asked).approved)
		})
	}
}

// lateApprover says yes whatever became of the question, as a click that was on its way does.
type lateApprover struct{ shown chan struct{} }

func (a lateApprover) Approve(ctx context.Context, _ access.Confirmation) (bool, error) {
	a.shown <- struct{}{}
	<-ctx.Done()
	return true, nil
}

func TestAYesToAQuestionThatALockTookDownIsNoYes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		approver := lateApprover{shown: make(chan struct{}, 2)}
		f := newLineFixture(t, approver, nil)
		reply := f.own("asked")
		<-approver.shown
		f.away(true)
		require.True(t, waits(t, reply))
		f.away(false)
		<-approver.shown
		require.False(t, (<-reply).approved)
	})
}

func TestTheTimeOfAQuestionGoesOnWhileTheMachineSleeps(t *testing.T) {
	inLine(t, func(t *testing.T, f *lineFixture) {
		var slept atomic.Int64
		f.broker.now = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
		asked := f.own("asked")
		f.next()
		f.away(true)
		slept.Store(int64(confirmationTimeout + time.Second))
		f.away(false)
		require.False(t, waits(t, asked), "its time was over before anyone was back")
		require.Empty(t, f.approver.shown)
	})
}

func TestOnlyAnAgentThatStaysHasTheLongTime(t *testing.T) {
	const long = 15 * time.Minute
	for name, tc := range map[string]struct {
		agent bool
		stays bool
		life  time.Duration
	}{
		"an agent that stays":    {agent: true, stays: true, life: long},
		"an agent that does not": {agent: true, stays: false, life: confirmationTimeout},
		"a press":                {agent: false, stays: true, life: confirmationTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			ask := func(t *testing.T, f *lineFixture) <-chan brokerTestDecision {
				scope, kind := f.window, invocation.KindWindow
				if tc.agent {
					scope, kind = invocation.ForAgent("one"), invocation.KindAgent
				}
				ctx := admittedAs(t, scope)
				if tc.stays {
					ctx = WithLongQuestion(ctx)
				}
				return f.ask(ctx, kind, "asked")
			}
			inLine(t, func(t *testing.T, f *lineFixture) {
				reply := ask(t, f)
				f.next()
				time.Sleep(tc.life - time.Minute)
				require.True(t, waits(t, reply))
				f.approver.answer <- true
				require.True(t, (<-reply).approved, "a minute before its end")
			})
			inLine(t, func(t *testing.T, f *lineFixture) {
				began := time.Now()
				reply := ask(t, f)
				f.next()
				require.Equal(t, confirmationTimedOut, (<-reply).reason)
				require.InDelta(t, tc.life.Seconds(), time.Since(began).Seconds(), 1)
			})
		})
	}
}
