package resource

import (
	"context"
	"errors"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ErrInventorySetupPending requests a paced retry while the private store opens.
var ErrInventorySetupPending = errors.New("inventory setup pending")

// ErrInventoryDisabled ends window attachment after setup completes without a scheduler.
var ErrInventoryDisabled = errors.New("inventory disabled")

// EstateInventoryBinding starts the host's background inventory for a window.
// Neither route selection nor worker lifecycle is exposed to the renderer.
type EstateInventoryBinding struct {
	windows invocation.AuthenticatedWindows
	attach  func(context.Context) (func(), error)

	mu          sync.Mutex
	attachments map[invocation.WindowIdentity]inventoryAttachment
}

type inventoryAttachment struct {
	scope  *invocation.Scope
	detach func()
}

func NewEstateInventoryBinding(windows invocation.AuthenticatedWindows, attach func(context.Context) (func(), error)) *EstateInventoryBinding {
	s := &EstateInventoryBinding{windows: windows, attach: attach, mu: sync.Mutex{}, attachments: nil}
	if attach != nil {
		windows.OnScopeRetire(s.retire)
	}
	return s
}

// AttachEstateInventory registers an authenticated host window. Its lifetime
// follows that scope, not this short RPC or the palette. A true reply asks an
// authenticated or pending window to try again during startup.
func (s *EstateInventoryBinding) AttachEstateInventory(ctx context.Context) (bool, error) {
	if s.attach == nil {
		return false, nil // A host opt-out leaves passive search alone.
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	caller, scope, err := s.windows.AdmitCaller(ctx)
	if errors.Is(err, invocation.ErrBrowserWindowPending) || errors.Is(err, invocation.ErrWindowLimit) {
		return true, nil
	}
	if errors.Is(err, invocation.ErrWindowUnavailable) {
		return false, resourcev2.NewError("FORBIDDEN", "Estate inventory requires an authenticated host window.")
	}
	if err != nil {
		return false, err
	}
	if !s.windows.CallerCurrent(ctx, scope.Principal()) {
		return true, nil
	}
	if old, attached := s.attachments[caller]; attached {
		if old.scope == scope {
			return false, nil
		}
		// The document reconnected. Do not keep work for its old owner, and
		// do not let any later retirement of that scope cancel the new owner.
		old.detach()
		delete(s.attachments, caller)
	}
	detach, err := s.attach(scope.Context(context.Background()))
	if errors.Is(err, ErrInventorySetupPending) {
		return true, nil
	}
	if errors.Is(err, ErrInventoryDisabled) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if s.attachments == nil {
		s.attachments = make(map[invocation.WindowIdentity]inventoryAttachment)
	}
	s.attachments[caller] = inventoryAttachment{scope: scope, detach: detach}
	return false, nil
}

func (s *EstateInventoryBinding) retire(_ invocation.WindowIdentity, scope *invocation.Scope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for caller, attachment := range s.attachments {
		if attachment.scope == scope {
			attachment.detach()
			delete(s.attachments, caller)
			return
		}
	}
}
