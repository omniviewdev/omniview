package appstate

import (
	"testing"
)

// InterruptChanges makes the state directory and the plugins directory ask before before each change they make, and not
// make one it answers with an error. A test leaves the disk with it as a process that died at that change would. It must be
// called while nothing uses the roots.
func (s *Service) InterruptChanges(before func() error) {
	s.rootDir.interrupt, s.plugins.interrupt = before, before
}

// NewTestService creates a Service backed by a temporary directory for use in tests.
// The service is automatically cleaned up when the test finishes.
func NewTestService(t testing.TB) *Service {
	t.Helper()
	dir := t.TempDir()
	svc, err := New(WithRoot(dir), WithFlock(false))
	if err != nil {
		t.Fatalf("appstate.NewTestService: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := svc.Close(); closeErr != nil {
			t.Errorf("appstate.NewTestService cleanup: %v", closeErr)
		}
	})
	return svc
}
