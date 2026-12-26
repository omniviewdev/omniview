package activity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Of the runs that ask, only one has its question in a window.
func TestTheTaskInFrontIsNotOneThatWaitsInLine(t *testing.T) {
	s := &Service{asking: map[string]string{"first": QuestionInLine, "second": QuestionInLine}}
	require.Empty(t, s.askingTask())
	s.asking["front"] = "question"
	require.Equal(t, "front", s.askingTask())
}
