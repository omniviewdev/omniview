// Package views reads what a person organized for the data plane: it owns the answers of the organization arm of viewdata.
package views

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// interval is how long changes gather before an answer is read again: many plugins list their connections at once.
const interval = 200 * time.Millisecond

// Owner is the owner of the answers that the organization arm shares.
type Owner struct {
	service  *organization.Service
	boundary *invocation.Boundary
}

var _ viewdata.OrganizationOwner = (*Owner)(nil)

// New returns the owner. The service is nil in a host that could not open what is stored: every read then says that it is unavailable.
func New(service *organization.Service, boundary *invocation.Boundary) *Owner {
	return &Owner{service: service, boundary: boundary}
}

// Admit asks the host whether the caller of ctx may read what is the host's own.
func (o *Owner) Admit(ctx context.Context, _ viewdata.OrganizationBinding) (context.Context, error) {
	return o.boundary.Admit(ctx, viewdata.OperationOpen, invocation.Target{Provider: ident.HostPlugin, Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil})
}

// Reader makes what reads one page. It is the person's: the names of all their connections are in it.
func (o *Owner) Reader(_ context.Context, audience access.Audience, b viewdata.OrganizationBinding) (viewdata.OrganizationReader, error) {
	if audience.Class() != access.ClassPerson {
		return nil, resourcev2.NewError("FORBIDDEN", "What a person organized is read by the windows of the host alone.")
	}
	return &reader{service: o.service, page: b.Page, mu: sync.Mutex{}, changed: nil, stop: nil}, nil
}

type reader struct {
	service *organization.Service
	page    int

	mu sync.Mutex
	// changed is nil once the follow has stopped, and stop ends the pause during which changes gather, nil while there is none.
	changed func()
	stop    func() bool
}

func (r *reader) Read(context.Context, bool) (viewdata.OrganizationPayload, error) {
	if r.service == nil {
		var none viewdata.OrganizationPayload
		return none, resourcev2.NewError("UNAVAILABLE", "What you organized cannot be read.")
	}
	return r.service.Home().Page(r.page), nil
}

// Current is always true: no authority of a plugin holds an answer.
func (*reader) Current() bool { return true }

// Follow tells changed, at most once in each interval, that Home may be another.
func (r *reader) Follow(changed, _ func()) func() {
	if r.service == nil {
		return func() {}
	}
	r.mu.Lock()
	r.changed = changed
	r.mu.Unlock()
	leave := r.service.Subscribe(func(organization.Version) { r.gather() })
	return func() {
		leave()
		r.mu.Lock()
		defer r.mu.Unlock()
		r.changed = nil
		if r.stop != nil {
			r.stop()
			r.stop = nil
		}
	}
}

func (r *reader) gather() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.changed == nil || r.stop != nil {
		return
	}
	r.stop = viewdata.AfterFunc(interval, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stop = nil; r.changed != nil {
			r.changed()
		}
	})
}

// Close lets go of what the reader holds: nothing, once its Follow is stopped.
func (*reader) Close() {}
