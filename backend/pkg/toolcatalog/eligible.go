package toolcatalog

import sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"

// Eligible reports whether a descriptor can be offered to a finite MCP caller.
// It does not authorize execution, and it looks at no id: each lane that names a
// tool holds its ids to its own rule, so an id that breaks it is not offered.
func Eligible(d *sdkaction.Descriptor) bool {
	return d != nil && !d.Streaming && d.AgentEligible()
}
