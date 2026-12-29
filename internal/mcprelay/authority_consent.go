package mcprelay

import (
	"cmp"
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Confirm returns the consent requirement captured atomically with the bound
// policy revision. A handler must not consult an earlier relay config snapshot.
func (a *Authority) Confirm(ctx context.Context) (bool, error) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return false, errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.bound || ctx.Err() != nil || !a.allowedLocked(c) {
		return false, errAuthority
	}
	return c.confirm, nil
}

// Insist has a person asked about the change of the call. A group is asked about what it finds.
func (a *Authority) Insist(ctx context.Context) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c.insisted = true
	c.confirm = c.confirm || c.tool.Group == "" && !c.tool.ReadOnly
}

// goOn has a call of a group look for its change without a question, and owe one about the change.
func (a *Authority) goOn(ctx context.Context) bool {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.bound || c.dispatched || c.tool.Group == "" || !a.startsLocked(ctx, c) {
		return false
	}
	c.confirm, c.owed = false, true
	return true
}

// Approve accepts only the decision for this still-current immutable call.
// Consent never carries over to another revision or target.
func (a *Authority) Approve(ctx context.Context) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.bound || c.dispatched || c.approved || !a.startsLocked(ctx, c) {
		return errAuthority
	}
	c.approved = true
	return nil
}

// confirmation snapshots the same immutable admission used by native dispatch.
// A revoked admission may still be recorded; it cannot be approved or dispatched.
func (a *Authority) confirmation(ctx context.Context, present bool) access.Confirmation {
	c, _ := ctx.Value(authorityContextKey{}).(*authorityCall) // Only a bound relay call can reach either consent gate.
	a.mu.Lock()
	tool := c.tool
	if c.resolved != nil {
		tool = *c.resolved
	}
	var req access.Confirmation
	req.MCPName, req.PluginID, req.PluginName = c.tool.MCPName, tool.PluginID, tool.PluginName
	req.ConnectionID = c.connection
	// The connection that is acted on may be another plugin's than the one that acts.
	if c.connection != "" {
		req.Connection = access.ConnectionRef{Plugin: cmp.Or(tool.ConnectionOwner, tool.PluginID), Connection: c.connection}
	}
	req.Kind = string(c.principal.Kind())
	req.CredentialID, req.SessionID, req.InvocationID = c.credential, c.session, c.id
	req.PolicyRevision, req.CatalogRevision = c.policy, c.catalog
	req.Target.Action = c.target.Action
	var args []byte
	if present {
		// The broker isolates the immutable target scope from the presenter.
		req.Target = c.target
		req.Incarnation, req.CreatedAt = c.incarnation, c.createdAt
		if req.Target.Action == "" {
			req.Target.Action = c.operation
		}
		args = c.arguments
	}
	a.mu.Unlock()

	req.Effect = consentEffect(tool)
	if !present {
		return req
	}
	req.ArgumentsJSON = string(args)
	// The question of an action lists what it runs with. Where that cannot be worked out, Details has what was sent, and the run is refused.
	if descriptor, input, ok := actionInput(tool, args); ok {
		if parameters, err := actions.QuestionParameters(descriptor, input); err == nil {
			req.Parameters = parameters
		}
	}
	req.Stage = stageExact
	if tool.Group != "" {
		req.Stage = "group"
	}
	req.ProviderDeclared = tool.isResourceAction() || !tool.hostAuthority()
	req.DescriptorDigest = tool.descriptorDigest
	if tool.Resource != nil {
		req.Generation, _ = tool.Resource.Observation.Generation()
		actions.NameTypeTarget(&req, &tool.Resource.Descriptor, tool.Resource.SharedName)
	}
	if tool.ConnectionOwner != "" {
		req.PluginName += " via " + tool.ConnectionOwner
	}
	setConsentText(&req, tool)
	return req
}

// actionInput is the action that a call runs and what it sends it, where the call runs one.
func actionInput(tool ToolInfo, args []byte) (*sdkaction.Descriptor, resourcev2.Value, bool) {
	var input resourcev2.Value
	var descriptor *sdkaction.Descriptor
	var err error
	switch {
	case tool.actionPin != nil: // An action of a connection or a plugin: the arguments are its input.
		descriptor = tool.actionPin
		input, err = resourcev2.JSONToValue(args)
	case tool.isResourceAction() && tool.Resource.ActionDescriptor != nil:
		var decoded resourceArguments
		descriptor = tool.Resource.ActionDescriptor
		decoded, _, err = tool.Resource.arguments(args)
		input = decoded.Input
	default:
		return nil, input, false
	}
	if input.Kind == "" { // Nothing was sent.
		input.Kind = jsonNull
	}
	return descriptor, input, err == nil
}

// Policy supplies the same bound policy document for inventory filtering. A
// later policy update cancels the call, and Dispatch fences an in-flight result.
func (a *Authority) Policy(ctx context.Context) (Config, error) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return Config{}, errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.bound || !a.allowedLocked(c) {
		return Config{}, errAuthority
	}
	return c.config.clone(), nil
}

// reaches is the connection that the admitted call is about, and the plugin that owns it.
func (a *Authority) reaches(ctx context.Context) (string, string) {
	c, _ := ctx.Value(authorityContextKey{}).(*authorityCall)
	if c == nil {
		return "", ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	tool := c.tool
	if c.resolved != nil {
		tool = *c.resolved
	}
	if tool.ConnectionOwner != "" {
		return tool.ConnectionOwner, c.connection
	}
	return tool.PluginID, c.connection
}
