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
	// Keep the first target's original observation guard. A repeated check must not
	// acquire the same address from a new observation after retirement.
	var mu sync.Mutex
	var pinned [6]string
	var guard *observedResourceGuard
	admit := func(delivery context.Context, target *audit.ResourceRef) bool {
		if !current() || !caller.OwnedBy(delivery) {
			return false
		}
		if target == nil {
			return false
		}
		id := [6]string{target.Provider, target.Authority, target.Type, target.Scope, target.Id, target.Incarnation}
		mu.Lock()
		previous, same := guard, pinned == id
		mu.Unlock()
		if previous != nil && same {
			return previous.deliver(delivery) == nil && current()
		}
		ref, ok := evidenceReference(bound, target)
		if !ok {
			return false
		}
		_, fresh, err := c.readObservedResource(delivery, "resource.Get", key.PluginID, route, ref, nil, nil, observeMembership)
		if err != nil {
			return false
		}
		mu.Lock()
		if guard == nil {
			pinned, guard = id, fresh
		}
		if pinned == id {
			fresh = guard
		}
		mu.Unlock()
		return fresh.deliver(delivery) == nil && current()
	}
	observationCurrent := func() bool {
		mu.Lock()
		original := guard
		mu.Unlock()
		return original != nil && original.current()
	}
	return evidence.OwnerLease{Revision: hex.EncodeToString(digest[:]), Life: bound.generation.ctx,
		Current: current, AdmitTarget: admit, ObservationCurrent: observationCurrent}, nil
}

func evidenceReference(bound *routeBinding, target *audit.ResourceRef) (resourcev2.ResourceReference, bool) {
	var ref resourcev2.ResourceReference
	if target == nil || target.Provider != bound.provider {
		return ref, false
	}
	typ, found := bound.types[target.Type]
	if !found || typ.authority != target.Authority || len(typ.identity) > 1 {
		return ref, false
	}
	ref.Address = resourcev2.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: target.Id}
	if len(typ.identity) == 1 {
		// An empty value in an explicit dimension must not alias the unscoped wire form.
		if target.Scope == "" {
			return resourcev2.ResourceReference{}, false
		}
		ref.Address.Scope = []resourcev2.ScopeEntry{{Dimension: typ.identity[0].Name, Value: target.Scope}}
	} else if target.Scope != "" {
		return resourcev2.ResourceReference{}, false
	}
	if target.Incarnation != "" {
		ref.Incarnation = &target.Incarnation
	}
	return ref, resourcev2.ValidateAddress(ref.Address, typ.identity) == nil
}
