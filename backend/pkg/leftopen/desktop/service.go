// Package desktop serves the list of what is left open to the person's own window.
package desktop

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ChangedEvent says that the list changed. It carries the revision and nothing of any entry: every window and socket hears it.
const ChangedEvent = "leftopen:changed"

// Windows admits a caller, as the other services of the host do.
type Windows interface {
	invocation.HostWindows
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
}

// Service lists and dismisses entries. It serves the windows that the host created itself: no page of a plugin and no
// browser page.
type Service struct {
	store   *leftopen.Store
	windows Windows
}

func New(store *leftopen.Store, windows Windows) *Service {
	return &Service{store: store, windows: windows}
}

func (s *Service) admit(ctx context.Context) error {
	_, scope, err := s.windows.AdmitCaller(ctx)
	if err != nil || !s.windows.HostWindow(scope.Principal()) {
		return resourcev2.NewError("FORBIDDEN", "The call is not allowed.")
	}
	return nil
}

func (s *Service) List(ctx context.Context) (leftopen.Listing, error) {
	if err := s.admit(ctx); err != nil {
		return leftopen.Listing{}, err
	}
	return s.store.List(), nil
}

func (s *Service) Dismiss(ctx context.Context, id string) error {
	if err := s.admit(ctx); err != nil {
		return err
	}
	if !s.store.Dismiss(id) {
		return resourcev2.NewError("NOT_FOUND", "There is no such entry.")
	}
	return nil
}
