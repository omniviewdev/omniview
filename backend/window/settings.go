package window

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// settingsRenderGrace is how long OpenSettings waits for the page to say it has
// drawn a new request before it shows the window anyway. The native approval
// window waits the same time (internal/consent, renderGrace).
const settingsRenderGrace = 250 * time.Millisecond

// defaultSettingsTarget is the page of the first request that names none.
const defaultSettingsTarget = "/settings?category=general"

// settingsRenderWait is the request OpenSettings holds the window back for.
type settingsRenderWait struct {
	requestID uint64
	// rendered is closed when the Settings page says it has drawn the request.
	rendered chan struct{}
}

func (s *Service) shutdownStarted() bool {
	return s.shutdownFlag.Load()
}

// settingsSpec is the window the host creates for Settings: its preferred size,
// fitted to and centred on the work area it is made for.
func (s *Service) settingsSpec() windowSpec {
	spec := windowSpec{
		Name:     SettingsWindowName,
		Kind:     KindSettings,
		Width:    settingsDefaultWidth,
		Height:   settingsDefaultHeight,
		Position: nil,
	}
	if area, ok := s.host.workAreaNear(0, 0); ok {
		spec.Width = min(spec.Width, area.Width)
		spec.Height = min(spec.Height, area.Height)
		spec.Position = &screenPosition{X: area.X + (area.Width-spec.Width)/2, Y: area.Y + (area.Height-spec.Height)/2}
	}
	return spec
}

// prewarmSettings creates the Settings window hidden, ahead of its first open,
// so that open waits for no page to boot. The window stays hidden until
// OpenSettings asks for it. Until then it is not the focused window, not a
// drag target and not visible, and its page has nothing to draw: it is told of
// no request. It does nothing when Settings exists already or the host is
// shutting down.
func (s *Service) prewarmSettings() {
	s.settingsOps.Lock()
	defer s.settingsOps.Unlock()
	s.mu.Lock()
	if _, exists := s.registry.get(SettingsWindowName); exists || s.shuttingDown {
		s.mu.Unlock()
		return
	}
	entry := newWindowEntry(SettingsWindowName, KindSettings, nil, nil, nil)
	entry.hidden = true
	s.registry.addBehind(entry)
	s.settingsRevision++
	s.settingsNativeBusy = true
	s.mu.Unlock()
	s.createNativeWindow(s.settingsSpec())
	s.mu.Lock()
	s.emitWindowsChangedLocked()
	s.mu.Unlock()
	s.finishSettingsNativeOperation(false)
	s.log.Debugw(context.Background(), "settings window created ahead of its first open")
}

// OpenSettings shows the single settings window. Empty targets preserve its location.
// A new request is shown once the page says it has drawn it, or after a short grace
// without that word, so the window never shows the page it held before.
func (s *Service) OpenSettings(target string) (string, error) {
	if !validSettingsTarget(target) {
		return "", fmt.Errorf("invalid settings target")
	}
	s.settingsOps.Lock()
	defer s.settingsOps.Unlock()
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return "", fmt.Errorf("application is shutting down")
	}
	entry, exists := s.registry.get(SettingsWindowName)
	s.settingsRevision++
	s.settingsNativeBusy = true
	requested := false
	if target != "" {
		s.settingsState.RequestID++
		s.settingsState.Target = target
		requested = true
	} else if s.settingsState.Target == "" {
		s.settingsState.RequestID++
		s.settingsState.Target = defaultSettingsTarget
		requested = true
	}
	s.settingsState.Visible = true
	if !exists {
		entry = newWindowEntry(SettingsWindowName, KindSettings, nil, nil, nil)
		s.registry.add(entry)
	}
	// Expect the answer before the request is emitted: the page may be quick.
	var rendered <-chan struct{}
	requestID := s.settingsState.RequestID
	if requested && s.settingsGrace > 0 {
		rendered = s.expectSettingsRenderLocked()
	}
	s.emitter.emit(EventSettingsState, s.settingsState)
	native := entry.native
	s.mu.Unlock()
	if native == nil {
		s.createNativeWindow(s.settingsSpec())
		s.mu.Lock()
		native = entry.native
		s.emitWindowsChangedLocked()
		s.mu.Unlock()
	}
	if rendered != nil {
		s.awaitSettingsRender(requestID, rendered)
	}
	native.Activate()
	s.finishSettingsNativeOperation(true)
	return SettingsWindowName, nil
}

// expectSettingsRenderLocked registers the request the page is to draw and
// returns the channel the page's answer closes. A request that was awaited
// before is no longer.
func (s *Service) expectSettingsRenderLocked() <-chan struct{} {
	wait := &settingsRenderWait{requestID: s.settingsState.RequestID, rendered: make(chan struct{})}
	s.settingsRender = wait
	return wait.rendered
}

// awaitSettingsRender holds the window back until the page says it has drawn
// the request or settingsGrace has passed, whichever is first. Whatever the
// page says after that is late and is ignored.
func (s *Service) awaitSettingsRender(requestID uint64, rendered <-chan struct{}) {
	grace := time.NewTimer(s.settingsGrace)
	defer grace.Stop()
	started := time.Now()
	outcome := "page drew the request"
	select {
	case <-rendered:
	case <-grace.C:
		outcome = "grace passed without the page"
	}
	s.mu.Lock()
	s.settingsRender = nil
	s.mu.Unlock()
	s.log.Debugw(context.Background(), "settings request shown", "requestId", requestID, "after", outcome, "waited", time.Since(started))
}

// SettingsRendered is the Settings page saying it has drawn a request: the host
// shows the window on it. It counts only for the request the host waits on and
// only from the Settings window's own page, so a late or foreign answer changes
// nothing.
func (s *Service) SettingsRendered(ctx context.Context, requestID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wait := s.settingsRender
	if wait == nil || wait.requestID != requestID {
		return
	}
	entry, exists := s.registry.get(SettingsWindowName)
	if !exists {
		return
	}
	if owner, ok := entry.native.(pageOwner); !ok || !owner.ownsPage(ctx) {
		return
	}
	s.settingsRender = nil
	close(wait.rendered)
}

// HideSettings keeps the native window and its frontend drafts alive.
func (s *Service) HideSettings() error {
	s.settingsOps.Lock()
	defer s.settingsOps.Unlock()
	s.mu.Lock()
	entry, exists := s.registry.get(SettingsWindowName)
	if !exists {
		s.mu.Unlock()
		return nil
	}
	native := entry.native
	s.settingsRevision++
	s.settingsNativeBusy = true
	entry.hidden, entry.shut = true, true
	s.settingsState.Visible = false
	s.emitter.emit(EventSettingsState, s.settingsState)
	s.mu.Unlock()
	if native != nil {
		native.Hide()
	}
	s.finishSettingsNativeOperation(false)
	return nil
}

// GetSettingsState returns the current routing request and native visibility.
func (s *Service) GetSettingsState() SettingsState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settingsState
}

// SetSettingsLocation records only navigation accepted for the current request.
func (s *Service) SetSettingsLocation(target string, requestID uint64) error {
	if !validSettingsTarget(target) {
		return fmt.Errorf("invalid settings target")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if requestID == s.settingsState.RequestID && target != "" {
		s.settingsState.Target = target
	}
	return nil
}

func validSettingsTarget(target string) bool {
	if target == "" {
		return true
	}
	rest, ok := strings.CutPrefix(target, "/settings")
	if !ok {
		return false
	}
	rest = strings.TrimPrefix(rest, "/")
	return rest == "" || rest[0] == '?' || rest[0] == '#'
}

// finishSettingsNativeOperation publishes the completed native operation. Native
// callbacks during the operation are ignored rather than re-entering its lock.
func (s *Service) finishSettingsNativeOperation(visible bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settingsNativeBusy = false
	if entry, ok := s.registry.get(SettingsWindowName); ok {
		entry.hidden = !visible
		if visible {
			entry.shut = false
		}
		if visible && s.registry.focusedName() != SettingsWindowName {
			s.registry.bringToFront(SettingsWindowName)
			s.emitWindowsChangedLocked()
		}
	}
}

// Native events can arrive after a later hide/show operation. Read actual
// visibility outside mu and fence the result against concurrent operations.
// A window that another one covers reads as not visible too (macOS occlusion),
// so the page is told it is hidden only where the window was put away: it would
// stop drawing, and stay blank in Mission Control and in captures.
func (s *Service) reconcileSettingsVisibility(focused, putAway bool) {
	s.mu.Lock()
	entry, ok := s.registry.get(SettingsWindowName)
	if !ok || entry.native == nil || s.settingsNativeBusy || s.shuttingDown {
		s.mu.Unlock()
		return
	}
	native, revision := entry.native, s.settingsRevision
	s.mu.Unlock()
	visible := native.IsVisible()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settingsNativeBusy || revision != s.settingsRevision || s.shuttingDown {
		return
	}
	entry.hidden = !visible
	if s.settingsState.Visible != visible && (visible || putAway) {
		s.settingsState.Visible = visible
		s.emitter.emit(EventSettingsState, s.settingsState)
	}
	if focused && visible && s.registry.focusedName() != SettingsWindowName {
		s.registry.bringToFront(SettingsWindowName)
		s.emitWindowsChangedLocked()
	}
}
