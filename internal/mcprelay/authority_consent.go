package mcprelay

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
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

// Approve accepts only the decision for this still-current immutable call.
// Consent never carries over to another revision or target.
func (a *Authority) Approve(ctx context.Context) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.bound || c.dispatched || c.approved || ctx.Err() != nil || !a.allowedLocked(c) {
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
	req.Kind = string(c.principal.Kind())
	req.CredentialID, req.SessionID, req.InvocationID = c.credential, c.session, c.id
	req.PolicyRevision, req.CatalogRevision = c.policy, c.catalog
	req.Target.Action = c.target.Action
	var args []byte
	if present {
		// The broker isolates the immutable target scope from the presenter.
		req.Target = c.target
		req.Incarnation = c.incarnation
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
	req.Stage = "exact"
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
