package actions

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	PresetAll      = "all"
	PresetReadOnly = "read-only"
	PresetNone     = "none"

	AccessInherit = ""
	AccessAllowed = "allowed"
	AccessBlocked = "blocked"
)

// DescriptorRequiresConfirmation applies to an admitted descriptor regardless of caller policy.
func DescriptorRequiresConfirmation(descriptor sdkaction.Descriptor) bool {
	return descriptor.Confirmation != nil || descriptor.Effect == sdkaction.EffectDestructive
}

// personActs reports that a call is the person's own act in a window of the host, in a page of the host's or of a plugin's that it draws. It is the one reading of who is asked: the person is not asked again in a
// window apart for what they did themselves, while an agent's call is asked by the relay and an automation's of the approver of its grant.
func personActs(ctx context.Context) bool {
	request, ok := invocation.FromContext(ctx)
	return ok && request.Principal().Kind() == invocation.KindWindow
}

// MutationRequiresConfirmation identifies raw mutations that cannot waive consent.
func MutationRequiresConfirmation(verb string) bool {
	return verb == string(resourcev2.OperationDelete)
}

// AgentPluginAllowed applies the opt-out switch, including to host tool families.
func AgentPluginAllowed(enabled map[string]bool, pluginID string) bool {
	allowed, configured := enabled[pluginID]
	return !configured || allowed
}

// AgentConnectionAllowed applies connection access before any tool override.
func AgentConnectionAllowed(access string, blockByDefault bool) bool {
	switch access {
	case AccessAllowed:
		return true
	case AccessBlocked:
		return false
	default:
		return !blockByDefault
	}
}

// AgentToolClass identifies the host-admitted dispatch lane, not plugin metadata.
type AgentToolClass uint8

const (
	AgentCustomTool AgentToolClass = iota
	AgentHostTool
	AgentResourceAction
)

// AgentToolPolicy describes the public tool (the group for a grouped call).
type AgentToolPolicy struct {
	Name         string
	Class        AgentToolClass
	ReadOnlyHint bool
}

// TrustedReadOnly excludes custom code and resource actions even when their
// descriptors advertise a read effect. Only host classifications grant access.
func (t AgentToolPolicy) TrustedReadOnly() bool {
	return t.Class == AgentHostTool && t.ReadOnlyHint
}

// AgentPolicyScope is the preset and enabled override for one tool at one scope.
// A connection without a preset inherits the global effective state.
type AgentPolicyScope struct {
	Preset          string
	EnabledOverride *bool
}

// Enabled resolves overrides and presets after the plugin and route access gates.
// customTools returns the enabled names for a user preset, or nil if unknown.
func (t AgentToolPolicy) Enabled(global, connection AgentPolicyScope, customTools func(string) []string) bool {
	if connection.EnabledOverride != nil {
		return *connection.EnabledOverride
	}
	if connection.Preset == "" {
		if global.EnabledOverride != nil {
			return *global.EnabledOverride
		}
		connection = global
	}
	switch connection.Preset {
	case PresetAll:
		return true
	case PresetReadOnly:
		return t.TrustedReadOnly()
	case PresetNone:
		return false
	default:
		return slices.Contains(customTools(connection.Preset), t.Name)
	}
}

// AgentOperationPolicy describes the operation at the current consent gate.
// A conservative group default is not evidence that the exact operation is destructive.
type AgentOperationPolicy struct {
	Descriptor       *sdkaction.Descriptor
	HostRequired     bool
	ConfirmByDefault bool
}

// AgentOperationFacts describe the exact operation or unresolved group at the
// current gate, independently of the public tool that owns the overrides.
type AgentOperationFacts struct {
	Class                AgentToolClass
	GroupPreflight       bool
	Destructive          bool
	ExplicitConfirmation bool
	RawMutation          bool
	MutationVerb         string
	Descriptor           *sdkaction.Descriptor
}

// Policy classifies the operation's confirmation requirement and default.
func (f AgentOperationFacts) Policy() AgentOperationPolicy {
	var policy AgentOperationPolicy
	policy.HostRequired = f.ExplicitConfirmation
	policy.ConfirmByDefault = f.Destructive
	switch {
	case f.Class == AgentResourceAction:
		policy.Descriptor = f.Descriptor
		policy.ConfirmByDefault = true
	case f.RawMutation:
		policy.HostRequired = policy.HostRequired || MutationRequiresConfirmation(f.MutationVerb)
	case f.Class == AgentHostTool && !f.GroupPreflight:
		policy.HostRequired = policy.HostRequired || f.Destructive
	}
	return policy
}

// RequiresConfirmation reports whether overrides may not waive consent.
func (t AgentToolPolicy) RequiresConfirmation(operation AgentOperationPolicy) bool {
	return t.Class == AgentCustomTool || operation.HostRequired ||
		(operation.Descriptor != nil && DescriptorRequiresConfirmation(*operation.Descriptor))
}

// Confirm resolves consent for an admitted tool and its current operation.
func (t AgentToolPolicy) Confirm(operation AgentOperationPolicy, global, connection *bool) bool {
	if t.RequiresConfirmation(operation) {
		return true
	}
	if connection != nil {
		return *connection
	}
	if global != nil {
		return *global
	}
	return operation.ConfirmByDefault
}

// DelegatedResourceAllowed checks the resource rights of an already attached
// host grant. Call ownership and grant lifetime remain the authorizer's job.
func DelegatedResourceAllowed(grant *invocation.Delegation, operation string, target invocation.Target) bool {
	if grant == nil || target.Provider != grant.Owner || target.Connection != grant.Connection {
		return false
	}
	var right string
	switch operation {
	case "resource.Catalog":
		// Catalog remains filtered by the invocation-scoped broker.
		return target.ResourceType == "" && target.Action == ""
	case "resource.ResolveTarget", "resource.ResolveSchema", "resource.GetSchemaDocument":
		if target.ResourceType == "" || target.Action != "" {
			return false
		}
		right = "catalog"
	case "resource.Get":
		right = "get"
	case "resource.Enumerate":
		right = "enumerate"
	case "resource.Mutate":
		if grant.ReadOnly || target.Action != "update" {
			return false
		}
		right = "update"
	default:
		return false
	}
	return grant.Grant.Allows(right, target.ResourceType)
}
