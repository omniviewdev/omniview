package toolcatalog

import sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"

// Eligible reports whether a descriptor can be offered to a finite MCP caller.
// It does not authorize execution, and it looks at no id: each lane that names a
// tool holds its ids to its own rule, so an id that breaks it is not offered.
func Eligible(d *sdkaction.Descriptor) bool {
	return d != nil && !d.Streaming && d.AgentEligible()
}

// EligibleResourceAction reports whether a descriptor is an action on a resource type or on one resource that can be
// offered to a finite MCP caller.
func EligibleResourceAction(d *sdkaction.Descriptor) bool {
	return Eligible(d) && (d.Scope == sdkaction.ScopeInstance || d.Scope == sdkaction.ScopeType)
}

// OptedIn reports whether a plugin offered a descriptor to agents by an explicit Presentation.Agent of true. A connection or
// plugin action needs it: those were written for a window, and an agent must not get one because a field was absent.
func OptedIn(d *sdkaction.Descriptor) bool {
	return d != nil && d.Presentation != nil && d.Presentation.Agent != nil && *d.Presentation.Agent
}
