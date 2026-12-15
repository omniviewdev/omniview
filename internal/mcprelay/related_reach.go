package mcprelay

import (
	"encoding/json"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// relatedReach is what the related tool of an agent may read of the connection its call is bound to: the types the lane advertises a get tool for, each in the scopes that the plugin declares the
// capability for. The person's choice is made per tool and connection, and the connection of a call is the one it was admitted for, so what is left to decide for a resource or for a population
// the walk reads is its type and its scope, and this is that one answer. The authority gives it for what a call cites ([Authority.Authorize]), the adapter for what the walk may read and
// show ([LiveRelated]); no resource and no population is read for the call that the get tool of its type would not read.
type relatedReach struct {
	types map[string]RouteType
}

// allows says whether the type has a capability of the operation that covers the scope.
func (r relatedReach) allows(typ string, operation resourcev2.Operation, scope resourcev2.QueryScope) bool {
	route, advertised := r.types[typ]
	if !advertised {
		return false
	}
	return slices.ContainsFunc(route.Descriptor.Capabilities, func(capability resourcev2.Capability) bool {
		return capability.Operation == operation && scopeCovers(capability.Scope, scope)
	})
}

// lists says whether the call may read the members of a type in a scope as a population: the answer of its enumeration.
func (r relatedReach) lists(typ string, scope resourcev2.QueryScope) bool {
	return r.allows(typ, resourcev2.OperationEnumerate, scope)
}

// scopes lists the scopes in which the call may list the members of a type, one for each capability of enumeration of the type, as a scope of its query dimensions: a capability that has no scope
// allows every value of each dimension. It is what the walk lists the members of a type in to find the edges that point at a resource, so that a type that the call may read in some scopes only is
// read in those, and in no other.
func (r relatedReach) scopes(typ string) []resourcev2.QueryScope {
	route, advertised := r.types[typ]
	if !advertised {
		return nil
	}
	var scopes []resourcev2.QueryScope
	for _, capability := range route.Descriptor.Capabilities {
		if capability.Operation != resourcev2.OperationEnumerate {
			continue
		}
		scope := capability.Scope
		if scope == nil {
			scope = make(resourcev2.QueryScope, 0, len(route.Descriptor.QueryDimensions))
			for _, dimension := range route.Descriptor.QueryDimensions {
				scope = append(scope, resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny, Values: nil})
			}
		}
		scopes = append(scopes, scope)
	}
	return scopes
}

// enumerates says whether the call may list the members of the type of a resource in its scope. The walk reads the edges that a resource holds from the members of its type, so that a resource
// whose type the call may not list has edges that no read of the call can find.
func (r relatedReach) enumerates(reference resourcev2.ResourceReference) bool {
	route, advertised := r.types[reference.Address.Type]
	if !advertised {
		return false
	}
	scope, err := resourcev2.ScopeForAddress(reference.Address, route.Descriptor)
	return err == nil && r.lists(reference.Address.Type, scope)
}

// cites says whether the call may name a resource: its type is advertised, it is of the provider and the authority that the lane is bound to, its address names the identity of its type, and
// the capability of the get tool covers its scope.
func (r relatedReach) cites(reference resourcev2.ResourceReference) bool {
	address := reference.Address
	route, advertised := r.types[address.Type]
	if !advertised || address.Provider != route.Target.Provider || address.Authority != route.Target.Authority {
		return false
	}
	scope, err := resourcev2.ScopeForAddress(address, route.Descriptor)
	return err == nil && r.allows(address.Type, resourcev2.OperationGet, scope)
}

// admits says whether the call may name what a target of the boundary names, once its connection and its plugin are the call's: a resource it may cite, or a population it may list. A target
// that names a type alone asks for what the plugin declares of it, which holds no resource and no member, and the walk asks it of every type of the catalog.
func (r relatedReach) admits(target invocation.Target) bool {
	if target.Object == "" && len(target.Scope) == 0 {
		return true
	}
	route, advertised := r.types[target.ResourceType]
	if !advertised || target.Scope[resourceAuthorityField] != route.Target.Authority {
		return false
	}
	if encoded, named := target.Scope[resourceScopeTargetKey]; named {
		var entries []resourcev2.ScopeEntry
		if json.Unmarshal([]byte(encoded), &entries) != nil {
			return false
		}
		address := resourcev2.ResourceAddress{Provider: route.Target.Provider, Authority: route.Target.Authority, Type: target.ResourceType, Scope: entries, ID: target.Object}
		return r.cites(resourcev2.ResourceReference{Address: address, Incarnation: nil})
	}
	encoded, listed := target.Scope["query-scope"]
	if !listed || target.Object != "" {
		return false
	}
	var scope resourcev2.QueryScope
	return json.Unmarshal([]byte(encoded), &scope) == nil && r.lists(target.ResourceType, scope)
}

// scopeCovers says whether the scope of a capability holds the scope asked for. It is the check that the SDK's controller makes for a read ([resourcev2] scopeContains, which is not
// exported), so that the related tool admits a type in a scope as the SDK admits its get: no scope covers every one, and otherwise the dimensions are the same and each constraint asked
// is one that the capability allows.
func scopeCovers(outer, inner resourcev2.QueryScope) bool {
	if outer == nil {
		return true
	}
	if len(outer) != len(inner) {
		return false
	}
	for _, wanted := range inner {
		at := slices.IndexFunc(outer, func(allowed resourcev2.ScopeConstraint) bool { return allowed.Dimension == wanted.Dimension })
		if at < 0 || !constraintCovers(outer[at], wanted) {
			return false
		}
	}
	return true
}

// constraintCovers says whether a constraint of a capability allows one that is asked: any value allows every one, and otherwise the values asked are among the values allowed.
func constraintCovers(allowed, wanted resourcev2.ScopeConstraint) bool {
	if allowed.Match == resourcev2.ScopeAny {
		return true
	}
	if wanted.Match != resourcev2.ScopeOneOf || wanted.Values == nil || allowed.Values == nil {
		return false
	}
	for _, value := range *wanted.Values {
		if !slices.Contains(*allowed.Values, value) {
			return false
		}
	}
	return true
}
