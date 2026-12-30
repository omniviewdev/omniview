package activity

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

func TestTheAlertsObserverHearsOfAlertsAndNotOfTasks(t *testing.T) {
	s, _ := testService(t)
	heard := 0
	s.OnAlertsChange(func() { heard++ })
	producer := s.Reporter("alpha", "one")

	_, err := producer.BeginTask(context.Background(), sdk.BeginTaskRequest{Spec: taskSpec("work")})
	require.NoError(t, err)
	require.Zero(t, heard)

	_, err = producer.UpsertAlert(context.Background(), sdk.AlertRequest{Spec: taskSpec("disk"), Key: "disk", ObservedAt: "2026-11-24T10:00:00Z"})
	require.NoError(t, err)
	require.Equal(t, 1, heard)

	_, err = producer.ResolveAlert(context.Background(), sdk.ResolveAlertRequest{Key: "disk", ObservedAt: "2026-11-24T11:00:00Z"})
	require.NoError(t, err)
	require.Equal(t, 2, heard)

	require.NoError(t, s.ClearHistory())
	require.Equal(t, 3, heard, "what is forgotten is heard of")
}
