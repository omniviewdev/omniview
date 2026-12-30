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

// A change is told at once, and those that follow it gather for this long: many plugins list their connections at once. A card is small, and the windows that show it follow what is typed in another.
const (
	homeInterval = 200 * time.Millisecond
	cardInterval = 50 * time.Millisecond
)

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

// Reader makes what reads one page, one card or one folder. It is the person's: the names of all their connections are in it.
func (o *Owner) Reader(_ context.Context, audience access.Audience, b viewdata.OrganizationBinding) (viewdata.OrganizationReader, error) {
	if audience.Class() != access.ClassPerson {
		return nil, resourcev2.NewError("FORBIDDEN", "What a person organized is read by the windows of the host alone.")
	}
	interval := homeInterval
	if b.Read != viewdata.ReadHome {
		interval = cardInterval
	}
	return &reader{service: o.service, binding: b, interval: interval, mu: sync.Mutex{}, changed: nil, owed: false, stop: nil}, nil
}

type reader struct {
	service  *organization.Service
	binding  viewdata.OrganizationBinding
	interval time.Duration

	mu sync.Mutex
	// changed is nil once the follow has stopped, and stop ends the pause during which changes gather, nil while there is none.
	changed func()
	owed    bool // something changed during the pause
	stop    func() bool
}

func (r *reader) Read(context.Context, bool) (viewdata.OrganizationPayload, error) {
	var out viewdata.OrganizationPayload
	if r.service == nil {
		return out, resourcev2.NewError("UNAVAILABLE", "What you organized cannot be read.")
	}
	switch r.binding.Read {
	case viewdata.ReadCard:
		out.Card = new(r.service.Card(r.binding.Plugin, r.binding.Connection))
	case viewdata.ReadFolder:
		out.Folder = new(r.service.Folder(r.binding.Folder))
	default:
		out.HomePage = new(r.service.Home().Page(r.binding.Page))
	}
	return out, nil
}

// Current is always true: no authority of a plugin holds an answer.
func (*reader) Current() bool { return true }

// Follow tells changed that the answer may be another: at once, and then at most once in each interval.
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
	if r.stop != nil {
		r.owed = true
		return
	}
	r.tellLocked()
}

// tellLocked tells it, and begins the pause. What tells takes no lock that a caller of gather holds.
func (r *reader) tellLocked() {
	if r.changed == nil {
		return
	}
	r.changed()
	r.stop = viewdata.AfterFunc(r.interval, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stop = nil; r.owed {
			r.owed = false
			r.tellLocked()
		}
	})
}

// Close lets go of what the reader holds: nothing, once its Follow is stopped.
func (*reader) Close() {}
