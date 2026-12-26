package actions

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestPageRunsUnasked(t *testing.T) {
	now := time.Unix(100, 0)
	hub := &Hub{registry: &Registry{now: func() time.Time { return now }}}
	page := withPageLane(context.Background(), laneRun, invocation.Principal{})
	yes := withApproval(page)

	require.False(t, hub.pageRunsUnasked(withApproval(context.Background())), "a call that no page made is not judged here")
	require.False(t, hub.pageRunsUnasked(page), "the window did not say the page is in front")

	for range pageBurstLimit - 1 {
		require.True(t, hub.pageRunsUnasked(yes))
	}
	require.False(t, hub.pageRunsUnasked(yes), "the sixth change within two seconds is a script's")
	require.False(t, hub.pageRunsUnasked(yes))

	now = now.Add(pageBurstWindow)
	require.True(t, hub.pageRunsUnasked(yes))
}
