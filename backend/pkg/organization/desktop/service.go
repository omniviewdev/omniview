// Package desktop is what a window says to the host of the connections as a person organized them. What it shows of them it reads through the organization arm of viewdata.
package desktop

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// person is who a call of a window is of.
const person organization.Actor = "person"

// Windows admits a caller, as the other services of the host do.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
}

// Service is the Wails service. Each exported method is bound to the page.
type Service struct {
	service *organization.Service
	windows Windows
}

// New returns the service. The first is nil in a host that could not open what is stored: every call is then refused.
func New(service *organization.Service, windows Windows) *Service {
	return &Service{service: service, windows: windows}
}

func (s *Service) admit(ctx context.Context) (context.Context, error) {
	_, scope, err := s.windows.AdmitCaller(ctx)
	if err != nil || access.AudienceOf(scope.Principal()).Class() != access.ClassPerson {
		return nil, resourcev2.NewError("FORBIDDEN", "The call is not allowed.")
	}
	if s.service == nil {
		return nil, resourcev2.NewError("UNAVAILABLE", "What you organized cannot be read.")
	}
	return organization.As(ctx, person), nil
}

// Opened notes that the person opened a connection, or went to a tab of it.
func (s *Service) Opened(ctx context.Context, plugin, connection string) error {
	ctx, err := s.admit(ctx)
	if err != nil {
		return err
	}
	return s.service.Opened(ctx, plugin, connection)
}

// PutAway takes a connection that its plugin does not list off Home, or brings it back. It changes nothing that a plugin keeps.
func (s *Service) PutAway(ctx context.Context, plugin, connection string, away bool) error {
	ctx, err := s.admit(ctx)
	if err != nil {
		return err
	}
	if err = s.service.PutAway(ctx, plugin, connection, away); errors.Is(err, organization.ErrListed) {
		return resourcev2.NewError("CONFLICT", "The connection is listed now, so it stays on Home.")
	}
	return err
}

// SetLook keeps what the person chose of how Home is shown. It changes nothing that they organized.
func (s *Service) SetLook(ctx context.Context, look organization.Look) error {
	ctx, err := s.admit(ctx)
	if err != nil {
		return err
	}
	return told(s.service.SetLook(ctx, look))
}

// Confirm takes the word of the person that what is there after a loss is right, up to the loss that Home names by a number.
func (s *Service) Confirm(ctx context.Context, noted uint64) error {
	ctx, err := s.admit(ctx)
	if err != nil {
		return err
	}
	return s.service.Confirm(ctx, noted)
}

// Change makes a change of what the person said, whole or not at all. A conflict is no error: the answer says what is there now.
func (s *Service) Change(ctx context.Context, change organization.Change) (organization.Result, error) {
	ctx, err := s.admit(ctx)
	if err != nil {
		var none organization.Result
		return none, err
	}
	result, err := s.service.Change(ctx, change)
	return result, told(err)
}

// Undo takes back the change that made a revision. It is a change with an id of its own.
func (s *Service) Undo(ctx context.Context, operation string, revision uint64) (organization.Result, error) {
	ctx, err := s.admit(ctx)
	if err != nil {
		var none organization.Result
		return none, err
	}
	result, err := s.service.Undo(ctx, operation, revision)
	return result, told(err)
}

// Card is what the person said of a connection, with who said each of it and when.
func (s *Service) Card(ctx context.Context, plugin, connection string) (organization.Card, error) {
	if _, err := s.admit(ctx); err != nil {
		var none organization.Card
		return none, err
	}
	return s.service.Card(plugin, connection), nil
}

// Folder is what the person said of a folder, with who said each of it and when.
func (s *Service) Folder(ctx context.Context, id string) (organization.FolderCard, error) {
	if _, err := s.admit(ctx); err != nil {
		var none organization.FolderCard
		return none, err
	}
	return s.service.Folder(id), nil
}

// told is an error as a window reads it. A refusal is a sentence, and nothing was written. After anything else nobody knows whether the change is on the disk: the window sends the same one again.
func told(err error) error {
	var refusal organization.RefusalError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refusal):
		return resourcev2.NewError("INVALID_REQUEST", refusal.Error())
	default:
		return resourcev2.NewError("UNAVAILABLE", "It is not known whether this was saved.")
	}
}
