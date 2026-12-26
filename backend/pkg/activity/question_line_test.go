package activity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// Of the runs that ask, only one has its question in a window.
func TestTheTaskInFrontIsNotOneThatWaitsInLine(t *testing.T) {
	s := &Service{asking: map[string]string{"first": QuestionInLine, "second": QuestionInLine}, turns: map[string]uint64{"first": 7, "front": 3, "over": 9}}
	require.Empty(t, s.askingTask())
	s.asking["front"] = "question"
	require.Equal(t, "front", s.askingTask())
	for id, turn := range map[string]uint64{"first": 7, "front": 3} {
		stored := storedRecord{Record: sdk.Record{ID: id, Task: &sdk.Task{State: stateRunning}}}
		record := s.viewRecordLocked(stored, invocation.Principal{}, asEvent)
		require.True(t, record.Asking)
		require.Equal(t, turn, record.Turn, id)
	}
	over := s.viewRecordLocked(storedRecord{Record: sdk.Record{ID: "over", Task: &sdk.Task{State: stateRunning}}}, invocation.Principal{}, asEvent)
	require.Zero(t, over.Turn, "one that does not ask has no turn")
}
