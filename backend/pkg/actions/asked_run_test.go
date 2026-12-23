package actions

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// refusingApprover answers each question it is shown with what the test sends.
type refusingApprover struct {
	shown  atomic.Int32
	answer chan bool
}

func (a *refusingApprover) Approve(ctx context.Context, _ access.Confirmation) (bool, error) {
	a.shown.Add(1)
	select {
	case yes := <-a.answer:
		return yes, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func askingHub(t *testing.T) (*Hub, *refusingApprover, func() error) {
	t.Helper()
	approver := &refusingApprover{shown: atomic.Int32{}, answer: make(chan bool, 8)}
	hub := New(diagnosticHost{}, nil)
	hub.SetBroker(NewBroker(approver))
	window := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	request := resourcev2.ActionRequest{Route: resourcev2.AccessRoute{Connection: "conn-1"}, Action: "restart"}
	return hub, approver, func() error {
		_, err := hub.askedRun(window, "p1", request, func(ctx context.Context) (activityLaunch, error) {
			return activityLaunch{}, hub.askApprover(ctx, access.Confirmation{PluginID: "p1"})
		})
		return err
	}
}

func requireSilenced(t *testing.T, err error) {
	t.Helper()
	assert.True(t, QuestionsSilenced(err))
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, actionDeclinedCode, refused.Code)
	assert.Equal(t, "You did not approve this twice. Try again in 30 seconds.", refused.Detail)
}

// A person who says no by mistake is asked once more; the second no within half a minute silences the run for as long.
func TestASecondDeclineSilencesARunAndTheFirstDoesNot(t *testing.T) {
	hub, approver, ask := askingHub(t)
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := start
	hub.registry.now = func() time.Time { return now }
	at := func(after time.Duration) error {
		now = start.Add(after)
		approver.answer <- false
		err := ask()
		// An answer that no question took is not left for the next one.
		select {
		case <-approver.answer:
		default:
		}
		return err
	}

	require.Error(t, at(0))
	require.Error(t, at(time.Second))
	require.EqualValues(t, 2, approver.shown.Load(), "one no does not silence")

	requireSilenced(t, at(2*time.Second))
	assert.EqualValues(t, 2, approver.shown.Load(), "two do")

	require.Error(t, at(30*time.Second))
	assert.EqualValues(t, 2, approver.shown.Load(), "for half a minute after the second")
	require.Error(t, at(31*time.Second))
	assert.EqualValues(t, 3, approver.shown.Load())

	// A no that is older than half a minute is no first one.
	require.Error(t, at(62*time.Second))
	require.Error(t, at(63*time.Second))
	assert.EqualValues(t, 5, approver.shown.Load())
}

// A run that is waiting for its question while the same one is declined twice is not shown.
func TestAWaitingQuestionOfASilencedRunIsNotShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, approver, ask := askingHub(t)
		refused := make([]error, 3)
		var running sync.WaitGroup
		for i := range refused {
			running.Go(func() { refused[i] = ask() })
		}
		synctest.Wait()

		for range 2 {
			approver.answer <- false
			synctest.Wait()
		}

		assert.EqualValues(t, 2, approver.shown.Load())
		close(approver.answer)
		running.Wait()
		silenced := 0
		for _, err := range refused {
			require.Error(t, err)
			if QuestionsSilenced(err) {
				silenced++
				requireSilenced(t, err)
			}
		}
		assert.Equal(t, 1, silenced)
	})
}

// A no to a question that was already shown does not take the silence away.
func TestAThirdDeclineKeepsTheSilence(t *testing.T) {
	var declines runDeclines
	var key pageDeclineKey
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	for after := range 3 {
		declines.declined(key, at.Add(time.Duration(after)*time.Second))
	}

	assert.True(t, declines.silenced(key, at.Add(3*time.Second)))
}
