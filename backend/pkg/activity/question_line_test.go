package activity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// Of the runs that ask, only one has its question in a window.
func TestTheTaskInFrontIsNotOneThatWaitsInLine(t *testing.T) {
	s := &Service{asking: map[string]string{"first": QuestionInLine, "second": QuestionInLine}}
	require.Empty(t, s.askingTask())
	s.asking["front"] = "question"
	require.Equal(t, "front", s.askingTask())
	for id, front := range map[string]bool{"first": false, "front": true} {
		stored := storedRecord{Record: sdk.Record{ID: id, Task: &sdk.Task{State: stateRunning}}}
		record := s.viewRecordLocked(stored, invocation.Principal{}, asEvent)
		require.True(t, record.Asking)
		require.Equal(t, front, record.Front, id)
	}
}
