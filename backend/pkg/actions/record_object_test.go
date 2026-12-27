package actions

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// An agent's record keeps no resource: the name of the object that the relay gives is what a failed run says it is on.
func TestTheRecordOfAnAgentsRunIsToldItsObject(t *testing.T) {
	service := newRecorderTestService(t)
	service.TroubledRuns(nil) // What ends before the first listing is history.
	time.Sleep(time.Millisecond)
	var asked access.Confirmation
	asked.PluginID, asked.ConnectionID, asked.MCPName = "fixture-plugin", "c1", "fixture.restart"
	asked.SessionID, asked.Effect = "11111111-1111-4111-8111-111111111111", "write"

	_, run, err := NewAgentRecorder(service, nil).Begin(WithRecordedObject(context.Background(), "api"), asked)
	require.NoError(t, err)
	_, err = service.FinishOwnedTask(run.owner, sdkactivity.FinishTaskRequest{ID: run.id, State: "failed", Presentation: nil, Data: nil})
	require.NoError(t, err)

	troubled, _ := service.TroubledRuns(nil)
	require.Len(t, troubled, 1)
	require.Equal(t, "api", troubled[0].Object)
}
