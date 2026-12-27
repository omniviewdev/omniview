package views

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Windows admits a caller, as the other services of the host do.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
}

// Service lists the views to an authenticated window, as the other reads of a window do: a page in a browser (server
// mode) is one. A view holds what a plugin ships and nothing of a connection or of the person.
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
	if _, _, err := s.windows.AdmitCaller(ctx); err != nil {
		return Listing{}, resourcev2.NewError("FORBIDDEN", "The call is not allowed.")
	}
	return s.store.List(), nil
}
