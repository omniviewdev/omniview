package resource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ResolveEvidenceOwner binds a finite evidence read to the window's current resource route.
// The catalog identifies an address; only the window's live observation authorizes disclosure.
func (c *controller) ResolveEvidenceOwner(ctx context.Context, key evidence.Route) (evidence.OwnerLease, error) {
	var denied evidence.OwnerLease
	caller, ok := invocation.FromContext(ctx)
	route := resourcev2.AccessRoute{Connection: key.ConnectionID}
	if !ok || !caller.OwnedBy(ctx) || caller.Principal().Origin() != invocation.TrustedUI || key.PluginID == "" || key.ConnectionID == "" || caller.Target().Provider != key.PluginID || caller.Target().Connection != key.ConnectionID {
		return denied, errors.New("no admitted evidence route")
	}
	bound, err := c.bindingOf(ctx, key.PluginID, route)
	if err != nil || bound.generation.generationID == "" {
		return denied, errors.New("evidence route unavailable")
	}
	serial, err := json.Marshal([]any{bound.generation.generationID, bound.epoch, bound.active, bound.changes, bound.revision})
	if err != nil {
		return denied, err
	}
	digest := sha256.Sum256(serial)
	current := func() bool { return c.bindingCurrent(key.PluginID, key.ConnectionID, bound) }
	pin := new(evidenceObservationPin)
	admit := func(delivery context.Context, target *audit.ResourceRef) bool {
		if target == nil || !current() || !caller.OwnedBy(delivery) {
			return false
		}
		id := [6]string{target.GetProvider(), target.GetAuthority(), target.GetType(), target.GetScope(), target.GetId(), target.GetIncarnation()}
		if previous := pin.guardFor(id); previous != nil {
			return previous.deliver(delivery) == nil && current()
		}
		ref, valid := evidenceReference(bound, target)
		if !valid {
			return false
		}
		_, fresh, readErr := c.readObservedResource(delivery, "resource.Get", key.PluginID, route, ref, nil, nil, observeMembership)
		if readErr != nil {
			return false
		}
		return pin.remember(id, fresh).deliver(delivery) == nil && current()
	}
	return evidence.OwnerLease{Revision: hex.EncodeToString(digest[:]), Life: bound.generation.ctx,
		Current: current, AdmitTarget: admit, ObservationCurrent: pin.current, Release: nil}, nil
}

// Remember the first target's original guard. Repeated checks of that target
// must not acquire a new observation of the same address after retirement.
type evidenceObservationPin struct {
	mu     sync.Mutex
	target [6]string
	guard  *observedResourceGuard
}

func (p *evidenceObservationPin) guardFor(target [6]string) *observedResourceGuard {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.target == target {
		return p.guard
	}
	return nil
}

func (p *evidenceObservationPin) remember(target [6]string, fresh *observedResourceGuard) *observedResourceGuard {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.guard == nil {
		p.target, p.guard = target, fresh
	}
	if p.target == target {
		return p.guard
	}
	return fresh
}

func (p *evidenceObservationPin) current() bool {
	p.mu.Lock()
	original := p.guard
	p.mu.Unlock()
	return original != nil && original.current()
}

func evidenceReference(bound *routeBinding, target *audit.ResourceRef) (resourcev2.ResourceReference, bool) {
	var ref resourcev2.ResourceReference
	if target == nil || target.GetProvider() != bound.provider {
		return ref, false
	}
	typ, found := bound.types[target.GetType()]
	if !found || typ.authority != target.GetAuthority() || len(typ.identity) > 1 {
		return ref, false
	}
	selectedScope := target.GetScope()
	var scope []resourcev2.ScopeEntry
	if len(typ.identity) == 1 {
		// An empty value in an explicit dimension must not alias the unscoped wire form.
		if selectedScope == "" {
			return ref, false
		}
		scope = []resourcev2.ScopeEntry{{Dimension: typ.identity[0].Name, Value: selectedScope}}
	} else if selectedScope != "" {
		return ref, false
	}
	ref.Address = resourcev2.ResourceAddress{
		Provider: target.GetProvider(), Authority: target.GetAuthority(), Type: target.GetType(), ID: target.GetId(), Scope: scope,
	}
	if incarnation := target.GetIncarnation(); incarnation != "" {
		ref.Incarnation = &incarnation
	}
	return ref, resourcev2.ValidateAddress(ref.Address, typ.identity) == nil
}
