package window

import (
	"context"
	"errors"
	"strings"
)

// OwnsReportPage checks the live native instance, not a caller-supplied window name.
// Keep this off Service's method set: it is only for host authorization.
func OwnsReportPage(s *Service, ctx context.Context) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.registry.get(ReportWindowName)
	if !ok || s.shuttingDown || entry.kind != KindReport {
		return false
	}
	owner, ok := entry.native.(pageOwner)
	return ok && owner.ownsPage(ctx)
}

// Longest plugin id and crash id the window accepts.
const maxReportIDLen = 200

// validReportCategory says whether c names a report category. Empty is a bug report.
func validReportCategory(c string) bool {
	switch c {
	case "", "bug", "slow", "crash", "plugin":
		return true
	}
	return false
}

func validReportID(id string) bool {
	return len(id) <= maxReportIDLen && !strings.ContainsAny(id, "\x00\r\n")
}

// reportSpec is the window the host creates for Report a problem: its preferred
// size, fitted to and centred on the work area it is made for.
func (s *Service) reportSpec() windowSpec {
	spec := windowSpec{
		Name:     ReportWindowName,
		Kind:     KindReport,
		Width:    reportDefaultWidth,
		Height:   reportDefaultHeight,
		Position: nil,
	}
	if area, ok := s.host.workAreaNear(0, 0); ok {
		spec.Width = min(spec.Width, area.Width)
		spec.Height = min(spec.Height, area.Height)
		spec.Position = &screenPosition{X: area.X + (area.Width-spec.Width)/2, Y: area.Y + (area.Height-spec.Height)/2}
	}
	return spec
}

// OpenReport shows the single Report a problem window for a launch. A second
// call focuses the open window and gives it the new launch (event
// report/launch); it never opens a second window. The window is an ordinary
// one: closing it destroys it, and it is not part of the saved session.
func (s *Service) OpenReport(launch ReportLaunch) (string, error) {
	if !validReportCategory(launch.Category) || !validReportID(launch.Plugin) || !validReportID(launch.CrashID) {
		return "", errors.New("invalid report request")
	}
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return "", errors.New("application is shutting down")
	}
	launch.RequestID = s.reportState.RequestID + 1
	s.reportState = launch
	entry, exists := s.registry.get(ReportWindowName)
	if !exists {
		entry = newWindowEntry(ReportWindowName, KindReport, nil, nil, nil)
		s.registry.add(entry)
	}
	s.emitter.emit(EventReportLaunch, s.reportState)
	native := entry.native
	s.mu.Unlock()
	switch {
	case !exists:
		s.createNativeWindow(s.reportSpec())
		s.mu.Lock()
		s.emitWindowsChangedLocked()
		s.mu.Unlock()
	case native != nil:
		native.Activate()
	}
	return ReportWindowName, nil
}

// GetReportLaunch returns the last request for the Report a problem window, for
// a page that loaded after the event.
func (s *Service) GetReportLaunch() ReportLaunch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reportState
}
