package views

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Windows admits a caller, as the other services of the host do.
type Windows interface {
	invocation.HostWindows
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
}

// Service lists the views. It serves the windows that the host created itself: no page of a plugin and no browser page.
type Service struct {
	store   *Store
	windows Windows
}

// NewService returns the service that lists what store holds.
func NewService(store *Store, windows Windows) *Service {
	return &Service{store: store, windows: windows}
}

// List answers every admitted view, and what was refused.
func (s *Service) List(ctx context.Context) (Listing, error) {
	_, scope, err := s.windows.AdmitCaller(ctx)
	if err != nil || !s.windows.HostWindow(scope.Principal()) {
		return Listing{}, resourcev2.NewError("FORBIDDEN", "The call is not allowed.")
	}
	return s.store.List(), nil
}
