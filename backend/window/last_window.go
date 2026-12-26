package window

// closeQuits says that a close of the window is a quit of the app, and starts that quit: it is the last window on screen, where nothing
// could bring a hidden one back. The caller cancels the close, so that the window is still there where the quit is taken back. It is called
// on the UI thread, and the quit runs off it.
func (s *Service) closeQuits(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quit == nil || s.shuttingDown || !s.lastOnScreenLocked(name) {
		return false
	}
	go s.quit()
	return true
}

// lastOnScreenLocked says that the person has no other window: none but the named one is open, minimised ones included. A window that was
// closed to hidden is none, and neither is a Settings window that is not shown.
func (s *Service) lastOnScreenLocked(name string) bool {
	for other, entry := range s.registry.entries {
		if other == name || entry.shut || entry.kind == KindSettings && entry.hidden {
			continue
		}
		return false
	}
	return true
}

// windowShut says that the person closed a window that is kept, hidden.
func (s *Service) windowShut(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry, ok := s.registry.get(name); ok {
		entry.shut = true
	}
}

// ComeBack brings a window of the app back: the one that had the focus last, or the main window where that one was closed. It is no method
// of the service: no page calls it.
func ComeBack(s *Service) error {
	s.mu.Lock()
	name := s.registry.focusedName()
	if entry, ok := s.registry.get(name); !ok || entry.shut {
		name = MainWindowName
	}
	s.mu.Unlock()
	return s.Focus(name)
}
