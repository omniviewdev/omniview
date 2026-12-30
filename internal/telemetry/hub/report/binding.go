package report

import (
	"context"
	"errors"
)

// Binding is the only Wails surface for a draft. Never register Service itself:
// plugins in another renderer can invoke method IDs without importing the SDK.
type Binding struct {
	service *Service
	owns    func(context.Context) bool
}

func NewBinding(service *Service, owns func(context.Context) bool) *Binding {
	return &Binding{service: service, owns: owns}
}

var errWrongWindow = errors.New("this action requires the active report window")

func (b *Binding) Begin(ctx context.Context, launch Launch) (Draft, error) {
	if !b.owns(ctx) {
		return Draft{}, errWrongWindow
	}
	return b.service.Begin(ctx, launch)
}

func (b *Binding) Rebuild(ctx context.Context, req RebuildRequest) (Draft, error) {
	if !b.owns(ctx) {
		return Draft{}, errWrongWindow
	}
	return b.service.Rebuild(ctx, req)
}

func (b *Binding) SetItem(ctx context.Context, id string, on bool) (Draft, error) {
	if !b.owns(ctx) {
		return Draft{}, errWrongWindow
	}
	return b.service.SetItem(id, on)
}

func (b *Binding) Preview(ctx context.Context, id string) (Preview, error) {
	if !b.owns(ctx) {
		return Preview{}, errWrongWindow
	}
	return b.service.Preview(id)
}

func (b *Binding) SaveBundle(ctx context.Context, form Form, extra Support) (SaveResult, error) {
	if !b.owns(ctx) {
		return SaveResult{}, errWrongWindow
	}
	return b.service.SaveBundle(form, extra)
}

func (b *Binding) Prepare(ctx context.Context, form Form, extra Support) (Prepared, error) {
	if !b.owns(ctx) {
		return Prepared{}, errWrongWindow
	}
	return b.service.Prepare(form, extra)
}

func (b *Binding) Submit(ctx context.Context, revision string) (Receipt, error) {
	if !b.owns(ctx) {
		return Receipt{}, errWrongWindow
	}
	return b.service.Submit(revision)
}

func (b *Binding) Cancel(ctx context.Context) error {
	if !b.owns(ctx) {
		return errWrongWindow
	}
	b.service.Cancel()
	return nil
}

func (b *Binding) Discard(ctx context.Context) error {
	if !b.owns(ctx) {
		return errWrongWindow
	}
	b.service.Discard()
	return nil
}
