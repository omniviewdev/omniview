package actions

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A person who says no by mistake is asked once more; the second no within half a minute silences the run for as long.
func TestASecondDeclineSilencesARunAndTheFirstDoesNot(t *testing.T) {
	hub := New(diagnosticHost{}, nil)
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := start
	hub.registry.now = func() time.Time { return now }
	window := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	request := resourcev2.ActionRequest{Route: resourcev2.AccessRoute{Connection: "conn-1"}, Action: "restart"}
	asked := 0
	at := func(after time.Duration) error {
		now = start.Add(after)
		_, err := hub.askedRun(window, "p1", request, func() (activityLaunch, error) {
			asked++
			return activityLaunch{}, apperror.ForResource(resourcev2.NewError(actionDeclinedCode, "No."), uuid.NewString())
		})
		return err
	}

	require.Error(t, at(0))
	require.Error(t, at(time.Second))
	require.Equal(t, 2, asked, "one no does not silence")

	err := at(2 * time.Second)
	assert.Equal(t, 2, asked, "two do")
	assert.True(t, QuestionsSilenced(err))
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, actionDeclinedCode, refused.Code)
	assert.Equal(t, "You did not approve this twice. Try again in 30 seconds.", refused.Detail)

	require.Error(t, at(30*time.Second))
	assert.Equal(t, 2, asked, "for half a minute after the second")
	require.Error(t, at(31*time.Second))
	assert.Equal(t, 3, asked)

	// A no that is older than half a minute is no first one.
	require.Error(t, at(62*time.Second))
	require.Error(t, at(63*time.Second))
	assert.Equal(t, 5, asked)
}
