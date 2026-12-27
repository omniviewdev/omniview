package window

import "github.com/omniviewdev/omniview/backend/pkg/agentcontext"

// These are functions of the package and no methods: every exported method of the service is bound to the page.

// Workspaces are the windows of the service that show pages, as page context asks of them.
func Workspaces(s *Service) agentcontext.Windows { return workspaces{s} }

type workspaces struct{ service *Service }

// Workspaces are the workspace windows that are made, the one that was focused last first.
func (w workspaces) Workspaces() []agentcontext.Workspace {
	s := w.service
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []agentcontext.Workspace
	for _, name := range s.registry.focusOrder {
		// A saved window that waits for its turn to be made shows nothing.
		if entry := s.registry.entries[name]; entry.kind == KindWorkspace && entry.native != nil {
			out = append(out, agentcontext.Workspace{Name: name, Visible: !entry.away && !s.applicationAway})
		}
	}
	return out
}

// Observe has changed told when the windows, their focus order or whether the person has one put away may be others, and loaded when
// a page of a window has loaded, again or for the first time. changed is told with the service's lock held: it must not
// block. Neither may call the service. A service has one observer.
func Observe(s *Service, changed func(), loaded func(name string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed, s.loaded = changed, loaded
}
