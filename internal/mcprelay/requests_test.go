package mcprelay

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// A write through the host's own action pipeline has its record ended while the call is still inside it.
func TestAWriteWhoseRecordHasEndedIsNotRunningForTheNextEqualOne(t *testing.T) {
	calls, change := &requests{}, request{session: "s", tool: "t", connection: "c"}
	first := calls.enter(change, "")
	over := false
	calls.records(first, func() bool { return over })
	require.NoError(t, calls.begin(first))
	require.ErrorIs(t, calls.begin(calls.enter(change, "")), errConsentRunning)

	over = true
	require.NoError(t, calls.begin(calls.enter(change, "")))
}

func TestAnEqualRequestIsOneQuestionAndOneRun(t *testing.T) {
	var calls requests
	same := request{session: "agent", tool: "change"}
	ask := func(call *agentCall) (context.Context, bool, error) {
		asked, end := context.WithCancelCause(context.Background())
		t.Cleanup(func() { end(nil) })
		ended, err := calls.ask(call, "plugin", "north", end)
		return asked, ended, err
	}
	older, newer := calls.enter(same, ""), calls.enter(same, "")

	first, _, err := ask(older)
	require.NoError(t, err)
	require.NoError(t, calls.answered(first, older), "a yes to Continue")
	exact, _, err := ask(older)
	require.NoError(t, err)
	_, ended, err := ask(newer)
	require.NoError(t, err)
	require.True(t, ended, "at its second question too")
	require.ErrorIs(t, calls.answered(exact, older), errConsentRepeated)
	require.ErrorIs(t, calls.begin(older), errConsentRepeated, "a yes in that moment")
	require.NoError(t, calls.begin(newer))

	last := calls.enter(same, "")
	_, _, err = ask(last)
	require.ErrorIs(t, err, errConsentRunning)
	calls.leave(newer)
	_, _, err = ask(older)
	require.ErrorIs(t, err, errConsentRepeated, "an older one that comes late ends itself, though the newer is over")
	_, _, err = ask(last)
	require.NoError(t, err, "after the end it is a request like any other")
}

// Calls of one request, each with one or two questions, in any order of asking, yes, no, leaving and asking again.
//
//nolint:gocognit // The steps of one call are read in the order they run.
func TestNoOrderOfEqualRequestsRunsTwoAtOnceOrTwiceForOneYes(t *testing.T) {
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	for round := range uint64(300) {
		var calls requests
		var mu sync.Mutex
		running, yeses, runs := 0, 0, 0
		var all sync.WaitGroup
		for number := range uint64(6) {
			random := rand.New(rand.NewPCG(seed, round*10+number))
			all.Go(func() {
				call := calls.enter(request{session: "agent", tool: "change"}, "")
				defer calls.leave(call)
				yes := true
				for range 1 + random.IntN(2) {
					asked, end := context.WithCancelCause(context.Background())
					if _, err := calls.ask(call, "plugin", "north", end); err != nil {
						end(nil)
						return
					}
					for range random.IntN(50) {
						if asked.Err() != nil {
							break
						}
					}
					switch random.IntN(4) {
					case 0:
						end(errConsentLeft)
					case 1:
						yes = false
					}
					ended := calls.answered(asked, call)
					end(nil)
					if ended != nil || !yes {
						return
					}
				}
				mu.Lock()
				yeses++
				mu.Unlock()
				if err := calls.begin(call); err != nil {
					if !errors.Is(err, errConsentRepeated) && !errors.Is(err, errConsentRunning) {
						t.Errorf("a call that may not begin says why: %v", err)
					}
					return
				}
				mu.Lock()
				running++
				runs++
				if running > 1 {
					t.Errorf("two at once, seed %d", seed)
				}
				mu.Unlock()
				for range random.IntN(50) {
					_ = random.Uint64()
				}
				mu.Lock()
				running--
				mu.Unlock()
			})
		}
		all.Wait()
		require.LessOrEqual(t, runs, yeses)
		require.Empty(t, calls.calls)
	}
}

func TestAStopIsANoForTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls requests
		change := request{session: "agent", tool: "change"}
		first := calls.enter(change, "")
		require.NoError(t, calls.begin(first))
		late := calls.enter(change, "") // it came while the first ran, before anybody stopped that
		calls.stop(first)
		calls.leave(first)
		require.ErrorIs(t, calls.begin(late), errConsentStopped)

		time.Sleep(stoppedFor - time.Second)
		require.False(t, calls.stoppedAt(late).IsZero())
		calls.approved(late)
		require.NoError(t, calls.begin(late), "a yes that they gave since")
		calls.leave(late)
		require.True(t, calls.stoppedAt(late).IsZero(), "and it is dealt with")

		again := calls.enter(change, "")
		require.NoError(t, calls.begin(again))
		calls.stop(again)
		calls.leave(again)
		time.Sleep(stoppedFor + time.Second)
		require.NoError(t, calls.begin(calls.enter(change, "")))
	})
}

func TestThreeNosInARowPauseAnAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls requests
		asks := func(session string) error {
			call := calls.enter(request{session: session, tool: "change"}, "")
			defer calls.leave(call)
			_, err := calls.ask(call, "plugin", "north", func(error) {})
			return err
		}
		agent := calls.enter(request{session: "agent"}, "")
		no, yes := func() { calls.said(agent, false) }, func() { calls.said(agent, true) }

		no()
		no()
		yes()
		no()
		no()
		require.NoError(t, asks("agent"), "a yes begins the count anew")
		no()
		no() // to a question that was open already
		require.ErrorIs(t, asks("agent"), errConsentPaused)
		require.NoError(t, asks("another"))
		time.Sleep(refusalPause - time.Second)
		require.ErrorIs(t, asks("agent"), errConsentPaused)
		time.Sleep(2 * time.Second)
		require.NoError(t, asks("agent"), "it runs out by itself")
		no()
		require.NoError(t, asks("agent"), "and the count begins anew with it")

		yes()
		no()
		no()
		time.Sleep(refusalPause + time.Second)
		no()
		require.NoError(t, asks("agent"), "nos that are long ago count for nothing")
		require.Equal(t, 1, calls.refused[askerOf(agent)].count)
	})
}

func TestNosInOpenSessionsOfAClientPauseEveryOneOfThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls requests
		of := func(session, client string) *agentCall {
			return calls.enter(request{session: session, tool: "change"}, client)
		}
		asks := func(call *agentCall) error {
			_, err := calls.ask(call, "plugin", "north", func(error) {})
			return err
		}
		for _, session := range []string{"one", "two", "three"} {
			call := of(session, "client")
			require.NoError(t, asks(call), "a client that begins a session for each call and ends none")
			calls.said(call, false)
			calls.leave(call)
		}
		require.ErrorIs(t, asks(of("four", "client")), errConsentPaused, "a client of the same name shares the pause")
		require.NoError(t, asks(of("five", "another")))
		time.Sleep(refusalPause + time.Second)
		require.NoError(t, asks(of("six", "client")))

		for range refusalLimit {
			calls.said(of("nameless", ""), false)
		}
		require.ErrorIs(t, asks(of("nameless", "")), errConsentPaused)
		require.NoError(t, asks(of("another nameless", "")), "one that gives no name is its session")
		require.Len(t, calls.refused, 1, "what is over is forgotten")
	})
}

func TestAnAgentHasOneLongQuestion(t *testing.T) {
	var calls requests
	first, second := calls.enter(request{session: "agent", tool: "one"}, ""), calls.enter(request{session: "agent", tool: "two"}, "")
	require.True(t, calls.waitsLong(first))
	require.False(t, calls.waitsLong(second))
	require.True(t, calls.waitsLong(calls.enter(request{session: "another"}, "")))
	require.NoError(t, calls.answered(t.Context(), first))
	require.True(t, calls.waitsLong(second))
	require.False(t, calls.waitsLong(first))
}
