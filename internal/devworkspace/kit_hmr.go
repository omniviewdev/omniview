package devworkspace

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/internal/devsession"
)

const kitHMREnvironment = "OMNIVIEW_KIT_HMR"

func (s *workspaceSupervisor) kitHMREnabled() bool {
	o := s.options
	m := &s.workspace.Manifest
	if o.Mode != "browser" || o.UI != "next" || !o.LiveFrontend || !o.Watch || o.archiveRuntime() ||
		!m.Links.HostPackages || len(m.Plugins) != 0 {
		return false
	}
	// A source checkout need not have a running plugin. Admit only the
	// host and its explicitly linked UI and SDK repositories.
	for _, repo := range m.Repositories {
		if repo.ID != "omniview" && (m.Links.UIRepositoryID == nil || repo.ID != *m.Links.UIRepositoryID) &&
			(m.Links.SDKRepositoryID == nil || repo.ID != *m.Links.SDKRepositoryID) {
			return false
		}
	}
	return true
}

// Under runMu, use only the listener confirmed at launch, never a URL supplied
// by a checkout or by the preparation response. Check again after network I/O.
func (s *workspaceSupervisor) heldKitListener() (ServiceStatus, bool) {
	s.feedbackMu.Lock()
	defer s.feedbackMu.Unlock()
	f := s.feedback
	if f == nil || f.kitVite == nil || f.started.IsZero() || f.hostPending || f.pending ||
		!bytes.Equal(f.current, f.held) || s.validateFeedbackLocked() != nil {
		return ServiceStatus{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	vite, host := s.children["vite"], s.children["host"]
	service := s.status.Services["vite"]
	lease := s.leases["vite"]
	if s.sessionCanceled() || s.terminalFailure != nil || s.status.LastError != nil || s.hostReplacementPending ||
		host == nil || s.status.Instance == nil || s.status.Instance.Process != host.identity ||
		vite != f.kitVite || !service.Ready || service.Process != vite.identity || service.HMR == "" ||
		lease.Generation != s.generation || lease.Port <= 0 || lease.Port != s.hostFrontendPort ||
		service.URL != "http://127.0.0.1:"+strconv.Itoa(lease.Port) {
		return ServiceStatus{}, false
	}
	if _, exited := s.exitedServiceLocked(); exited != nil {
		return ServiceStatus{}, false
	}
	for _, child := range []*ownedChild{host, vite} {
		child.mu.Lock()
		retiring := child.stopping || child.disposed
		child.mu.Unlock()
		if retiring {
			return ServiceStatus{}, false
		}
	}
	return service, true
}

// Preparation only invalidates Vite's graph. The existing feedback transaction
// alone releases updates, after host control and all readiness checks succeed.
func (s *workspaceSupervisor) prepareKitHMR(ctx context.Context) bool {
	if !s.kitHMREnabled() {
		return false
	}
	service, ok := s.heldKitListener()
	if !ok {
		return false
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, service.URL+"/__omniview_kit_prepare", nil)
	if err != nil {
		return false
	}
	client := http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	prepared := response.Header.Values("X-Omniview-Kit-Prepared")
	if response.StatusCode != http.StatusNoContent || len(prepared) != 1 || prepared[0] != "1" {
		return false
	}
	listener, err := devsession.ProbeViteHMR(ctx, service.URL)
	if err != nil || listener != service.HMR {
		return false
	}
	current, ok := s.heldKitListener()
	return ok && current == service
}
