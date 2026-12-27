package activity

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// OpenedRun is what a window is to open because a person pressed a notification of the system.
type OpenedRun struct {
	Open bool `json:"open"`
	// Run is empty where the notification was of many: the list opens.
	Run string `json:"run,omitempty"`
}

type askedToOpen struct{ window, run string }

// AskToOpen keeps a run for a window, by its name, until the window asks. It may not be there yet.
func (s *Service) AskToOpen(window, run string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.toOpen = &askedToOpen{window: window, run: run}
}

func (s *Service) takeOpened(window string) OpenedRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.toOpen == nil || s.toOpen.window != window {
		return OpenedRun{Open: false, Run: ""}
	}
	run := s.toOpen.run
	s.toOpen = nil
	return OpenedRun{Open: true, Run: run}
}

// StarterOf is the window that a person started a run in, while the host that saw it runs.
func (s *Service) StarterOf(id string) invocation.Principal {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.state.Records[id]
	return s.runNotices[s.batchOf(&v)].starter
}

// TakeOpened is asked by a window as it opens, and each time the host says that there is something to open. It is answered once.
func (f *FrontendService) TakeOpened(ctx context.Context) (OpenedRun, error) {
	window, err := f.caller(ctx)
	if err != nil {
		return OpenedRun{Open: false, Run: ""}, err
	}
	return f.Service.takeOpened(window.Name()), nil
}
