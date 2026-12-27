package activity

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What the tests from outside need of a window and of a run.

func EndedRunForTest(t *testing.T, s *Service, starter invocation.Principal) string {
	return endedRun(t, s, starter)
}

func ServiceForTest(t *testing.T) *Service {
	s, _ := testService(t)
	return s
}

// WindowInViewForTest asks as a window that is in sight, and in front or not.
func WindowInViewForTest(s *Service, window invocation.Principal, id string, isFront bool) NoticeTurns {
	return s.takeNotices([]string{id}, false, windowView{visible: true, focused: isFront}, window)
}
