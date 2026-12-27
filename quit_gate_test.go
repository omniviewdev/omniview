package main

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestQuitPreservesOriginalSystemRequest(t *testing.T) {
	q := new(quitGate)
	require.True(t, q.shouldQuit(true), "do not cancel logout and start an app-only quit")
	q = &quitGate{approve: func() bool { return false }}
	require.False(t, q.shouldQuit(true), "respect the existing quit policy")
}

func TestQuitKeepsDispatchingUntilPluginsRetire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Model a plugin call waiting for a response on the same main loop
		// that must return from shouldQuit before it can deliver the response.
		response := make(chan struct{})
		resumed := make(chan bool, 1)
		approvals, drains := 0, 0
		q := &quitGate{
			approve: func() bool {
				approvals++
				return approvals > 1
			},
			drain: func() {
				drains++
				<-response
			},
		}
		q.resume = func() { resumed <- q.shouldQuit(false) }
		require.False(t, q.shouldQuit(false), "a veto must leave the app running")
		synctest.Wait()
		require.Zero(t, drains)
		require.False(t, q.shouldQuit(false))
		require.False(t, q.shouldQuit(false), "a repeated quit must not wait for or bypass the drain")
		synctest.Wait()
		require.Equal(t, 1, drains)
		require.Empty(t, resumed)
		close(response)
		require.True(t, <-resumed)
		require.Equal(t, 2, approvals, "the resumed quit must not ask for approval twice")
	})
}

// endingGate is a gate whose question and wait are open until the test answers or ctx ends them.
func endingGate() (*quitGate, chan bool, *int, *atomic.Int32, chan bool) {
	answers, resumed := make(chan bool), make(chan bool, 1)
	raised, stops := new(int), new(atomic.Int32)
	q := &quitGate{again: make(chan struct{}), signals: make(chan os.Signal, 1), stopNow: func() { stops.Add(1) }}
	q.prepare = func(ctx context.Context, again <-chan struct{}) bool {
		for {
			select {
			case <-again:
				*raised++
			case answer := <-answers:
				return answer
			case <-ctx.Done():
				return false
			}
		}
	}
	q.resume = func() { resumed <- q.shouldQuit(false) }
	return q, answers, raised, stops, resumed
}

func TestAQuitThatThePersonTakesBackCanBeAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, answers, raised, stops, resumed := endingGate()
		require.False(t, q.shouldQuit(false))
		synctest.Wait()
		require.False(t, q.shouldQuit(false), "a second request does not get past the question")
		synctest.Wait()
		require.Equal(t, 1, *raised)
		answers <- false
		synctest.Wait()
		require.Empty(t, resumed)

		require.False(t, q.shouldQuit(false))
		answers <- true
		require.True(t, <-resumed)
		require.Zero(t, stops.Load())
	})
}

func TestASystemQuitAsksNothingAndStopsTheOperations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, open := range []bool{false, true} {
			q, _, _, stops, resumed := endingGate()
			if open {
				require.False(t, q.shouldQuit(false))
				synctest.Wait()
			}
			require.True(t, q.shouldQuit(true))
			synctest.Wait() // The question of the person has ended with nothing left to do.
			require.EqualValues(t, 1, stops.Load())
			require.Empty(t, resumed)
		}
	})
}

func TestASignalWinsOverTheQuestionWheneverItComes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, open := range []bool{false, true} {
			q, _, _, stops, resumed := endingGate()
			go q.hear()
			if open {
				require.False(t, q.shouldQuit(false))
				synctest.Wait()
			}
			q.signals <- syscall.SIGTERM
			require.True(t, <-resumed)
			require.EqualValues(t, 1, stops.Load())
			close(q.signals)
		}
	})
}

// A signal quit ends the process even when a part of it never ends, and the line it leaves names that part.
func TestASignalQuitThatIsHeldEndsTheProcess(t *testing.T) {
	for name, held := range map[string]struct {
		hold func(q *quitGate, release <-chan struct{})
		ask  bool
		want string
	}{
		"a plugin that never ends its drain": {
			hold: func(q *quitGate, release <-chan struct{}) {
				q.drain = func() {
					q.at("stopping the plugins")
					<-release
				}
			},
			ask:  false,
			want: "stopping the plugins",
		},
		"a signal while a quit question that does not close is open": {
			hold: func(q *quitGate, release <-chan struct{}) {
				q.prepare = func(context.Context, <-chan struct{}) bool {
					<-release
					return false
				}
			},
			ask:  true,
			want: "asking about the running operations",
		},
		"a signal to an application that never starts": {
			hold: func(q *quitGate, release <-chan struct{}) {
				started := make(chan struct{})
				q.started = started
				go func() { <-release; close(started) }()
			},
			ask:  false,
			want: "waiting for the application to start",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q, _, _, _, resumed := endingGate()
				release := make(chan struct{})
				held.hold(q, release)
				abandoned := make(chan string, 2)
				q.abandon = func(during string) { abandoned <- during }
				go q.hear()
				if held.ask {
					require.False(t, q.shouldQuit(false))
					synctest.Wait()
				}

				q.signals <- syscall.SIGTERM
				time.Sleep(signalQuitLimit / 2)
				// A second signal neither puts the end off nor adds one.
				q.signals <- syscall.SIGTERM
				time.Sleep(signalQuitLimit/2 - time.Nanosecond)
				synctest.Wait()
				require.Empty(t, abandoned)

				time.Sleep(time.Nanosecond)
				synctest.Wait()
				require.Len(t, abandoned, 1)
				require.Equal(t, held.want, <-abandoned)

				close(release)
				<-resumed
				close(q.signals)
			})
		})
	}
}

// A signal that comes while the application still starts is not lost: the ordered quit runs once it has started, and the session file is
// written at the signal.
func TestASignalBeforeTheApplicationRunsQuitsWhenItDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, _, _, stops, resumed := endingGate()
		q.started = make(chan struct{})
		var saves atomic.Int32
		q.save = func() { saves.Add(1) }
		go q.hear()

		q.signals <- syscall.SIGTERM
		q.signals <- syscall.SIGTERM
		synctest.Wait()
		require.EqualValues(t, 1, saves.Load())
		require.Zero(t, stops.Load())
		require.Empty(t, resumed)

		q.running()
		require.True(t, <-resumed)
		require.EqualValues(t, 1, stops.Load())
		close(q.signals)
	})
}

// A platform can say twice that the application started: GTK's "activate" comes again from another launch over D-Bus.
func TestASecondStartEventDoesNothing(t *testing.T) {
	q := newQuitGate(nil)
	q.running()
	require.NotPanics(t, q.running)
}

// Until the gate stands there is nothing a quit could run, and a start that hangs must not ignore the signal.
func TestASignalBeforeTheGateStandsExits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, _, _, stops, resumed := endingGate()
		var exits, closed atomic.Int32
		q.exit = func() { exits.Add(1) }
		q.beforeExit(func() {
			require.Zero(t, exits.Load(), "what must be closed is closed before the process ends")
			closed.Add(1)
		})
		q.unready.Store(true)
		go q.hear()

		q.signals <- syscall.SIGTERM
		synctest.Wait()
		require.EqualValues(t, 1, exits.Load())
		require.EqualValues(t, 1, closed.Load())
		require.Zero(t, stops.Load())

		q.stand()
		q.signals <- syscall.SIGTERM
		require.True(t, <-resumed)
		require.EqualValues(t, 1, exits.Load())
		close(q.signals)
	})
}

// The last words of an abandoned quit have their own limit: a disk that hangs keeps neither the processes alive nor the app.
func TestAnAbandonedQuitExitsWhateverHangs(t *testing.T) {
	for _, hung := range []string{"the log line", "ending the processes"} {
		t.Run(hung, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				var done []string
				var mu sync.Mutex
				step := func(name string) func() {
					return func() {
						if name == hung {
							<-release
						}
						mu.Lock()
						defer mu.Unlock()
						done = append(done, name)
					}
				}
				began := time.Now()

				endNow(step("the log line"), step("ending the processes"), step("exit"))

				require.Equal(t, abandonLimit, time.Since(began))
				require.Len(t, done, 2)
				require.Equal(t, "exit", done[1])
				require.NotEqual(t, hung, done[0])
				close(release)
			})
		})
	}
}

// A quit the person may still take back is not one the app is leaving by.
func TestTheGateSaysWhenTheAppIsLeaving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, answers, _, _, resumed := endingGate()
		require.False(t, q.shouldQuit(false))
		synctest.Wait()
		require.False(t, q.leaving(), "the question is open")

		answers <- true

		require.True(t, <-resumed)
		require.True(t, q.leaving())
	})
}

// A quit that the system asked for, by a signal or a session's end, starts nothing again: a shutdown must not be followed by a start.
func TestTheGateSaysWhenTheSystemAskedForTheQuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		person, answers, _, _, resumed := endingGate()
		require.False(t, person.shouldQuit(false))
		answers <- true
		require.True(t, <-resumed)
		require.False(t, person.bySystem())

		signalled, _, _, _, gone := endingGate()
		go signalled.hear()
		signalled.signals <- syscall.SIGTERM
		require.True(t, <-gone)
		require.True(t, signalled.bySystem())
		close(signalled.signals)

		logout, _, _, _, _ := endingGate()
		require.True(t, logout.shouldQuit(true))
		require.True(t, logout.bySystem())
	})
}

func TestAQuitWithNothingToStopNeedsNoSecondRequest(t *testing.T) {
	q := &quitGate{idle: func() bool { return true }}
	require.True(t, q.shouldQuit(false))
}

type countedSessions int

func (c countedSessions) CountSessions(string, string) int { return int(c) }

func TestWhatElseADisconnectEnds(t *testing.T) {
	none := func() int { return 0 }
	require.Empty(t, endsWith(countedSessions(0), countedSessions(0), none, true)("p", "c").String())
	require.Equal(t, "2 terminals, 1 port forward", endsWith(countedSessions(2), countedSessions(1), func() int { return 1 }, true)("p", "c").String())
}

// A quit counts what a disconnect counts, and the open questions; the system says whether it asks about them.
func TestWhatElseAQuitEnds(t *testing.T) {
	asking := func() int { return 1 }
	require.Equal(t, "2 terminals, 1 port forward, 1 open question", endsWith(countedSessions(2), countedSessions(1), asking, true)("", "").String())
	require.Empty(t, endsWith(countedSessions(2), countedSessions(1), asking, false)("", "").String(), "a system whose quit asks nothing of them")
}
