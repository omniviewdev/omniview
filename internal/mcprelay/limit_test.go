package mcprelay

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// A change that a group finds is asked about within the time of its call. A yes shortly before the end of it leaves the write a whole time of its own.
func TestAWriteHasTheWholeTimeOfACallAfterALateYes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, tool, ctx := authorityFixture(t)
		bound, err := a.Bind(ctx, tool, "north", []byte(`{}`))
		require.NoError(t, err)
		relay := &Relay{authority: a}
		attempt := &agentAttempt{call: relay.requests.enter(request{})}
		tool.ReadOnly = false
		call, end := attempt.limited(bound)
		defer end()

		time.Sleep(toolCallTimeout - 5*time.Second)
		require.NoError(t, relay.beginWrite(call, attempt, tool, nil))
		time.Sleep(10 * time.Second)
		require.NoError(t, call.Err(), "a write of 10 s after a yes at 1:55")
		time.Sleep(toolCallTimeout)
		require.ErrorIs(t, context.Cause(call), errToolCallTimedOut)
	})
}

func TestACallThatMayNotBeginEndsNoOther(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	bound, err := a.Bind(ctx, tool, "north", []byte(`{}`))
	require.NoError(t, err)
	relay := &Relay{authority: a}
	older, newer := relay.requests.enter(request{tool: "change"}), &agentAttempt{call: relay.requests.enter(request{tool: "change"})}
	asked, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	_, err = relay.requests.ask(older, "plugin", "north", stop)
	require.NoError(t, err)
	a.Retire()
	tool.ReadOnly = false
	require.ErrorIs(t, relay.beginWrite(bound, newer, tool, nil), errConsentCancelled)
	require.ErrorIs(t, relay.askConsent(bound, newer.call, a.confirmation(bound, true), a.Approve), errConsentCancelled)
	require.NoError(t, asked.Err())
}
