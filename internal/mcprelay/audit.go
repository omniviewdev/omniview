package mcprelay

import (
	"context"
	"time"
)

// The outcomes the audit records for a bound read of a provider's content (bound_read.go). A read is admitted or refused;
// an admitted one ends succeeded, failed, or cancelled when the call or the policy ended before the reply could be given.
const (
	auditAdmitted  = "admitted"
	auditRefused   = "refused"
	auditSucceeded = "succeeded"
	auditFailed    = "failed"
	auditCancelled = "cancelled"
)

// AuditEvent deliberately excludes arguments, resource identity, raw provider
// errors, credential material and client-supplied metadata. Opaque host-issued
// identifiers correlate consent, admission and the final result locally.
type AuditEvent struct {
	At           time.Time `json:"At"`
	InvocationID string    `json:"InvocationID"`
	CredentialID string    `json:"CredentialID"`
	SessionID    string    `json:"SessionID"`
	PluginID     string    `json:"PluginID"`
	ConnectionID string    `json:"ConnectionID,omitempty"`
	// Owner is the plugin whose connection a borrowing tool ran on. PluginID is the plugin that ran it.
	Owner           string `json:"Owner,omitempty"`
	Tool            string `json:"Tool"`
	// Entry is the id of the catalog entry that was called, and empty for a direct call.
	Entry           string `json:"Entry,omitempty"`
	Operation       string `json:"Operation"`
	PolicyRevision  uint64 `json:"PolicyRevision"`
	CatalogRevision uint64 `json:"CatalogRevision"`
	Outcome         string `json:"Outcome"`
}

// SetAudit installs a local audit sink. The callback runs without authority or
// native resource locks held and must not expose the event to external clients.
func (a *Authority) SetAudit(sink func(AuditEvent)) {
	a.mu.Lock()
	a.audit = sink
	a.mu.Unlock()
}

func (a *Authority) Record(ctx context.Context, outcome string) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return
	}
	a.record(c, outcome)
}

// refuseTool records an authenticated attempt rejected before binding. Only
// the registered tool and host-issued identity are known, never a requested route.
func (a *Authority) refuseTool(ctx context.Context, tool ToolInfo) {
	call, _ := ctx.Value(authorityContextKey{}).(*authorityCall)
	a.mu.Lock()
	sink := a.audit
	event := AuditEvent{At: time.Now(), InvocationID: call.id, CredentialID: call.credential,
		SessionID: call.session, PluginID: tool.PluginID, ConnectionID: "", Owner: tool.ConnectionOwner, Tool: tool.MCPName,
		Entry: calledFrom(ctx).entry,
		Operation: toolCallOperation, PolicyRevision: a.policy, CatalogRevision: a.catalog, Outcome: auditRefused}
	a.mu.Unlock()
	if sink != nil {
		sink(event)
	}
}

// record audits an outcome of the call. A bound read has no tool: its event names the plugin and the registered subject
// of the read instead, and the operation is the read's.
func (a *Authority) record(c *authorityCall, outcome string) {
	a.mu.Lock()
	sink := a.audit
	event := AuditEvent{At: time.Now(), InvocationID: c.id, CredentialID: c.credential,
		SessionID: c.session, PluginID: c.tool.PluginID, ConnectionID: c.connection, Owner: c.tool.ConnectionOwner, Tool: c.tool.MCPName,
		Entry: c.entry,
		Operation: c.operation, PolicyRevision: c.policy, CatalogRevision: c.catalog, Outcome: outcome}
	if c.read != nil {
		event.PluginID, event.Tool = c.read.plugin, c.read.subject
	}
	native := c.native // Append-only; already admitted rows never change.
	a.mu.Unlock()
	if sink == nil {
		return
	}
	if len(native) == 0 {
		sink(event)
		return
	}
	for _, route := range native {
		event.PluginID, event.ConnectionID = route.Plugin, route.Connection
		sink(event)
	}
}
