package mcprelay

import (
	"context"
	"time"
)

// AuditEvent deliberately excludes arguments, resource identity, raw provider
// errors, credential material and client-supplied metadata. Opaque host-issued
// identifiers correlate consent, admission and the final result locally.
type AuditEvent struct {
	At              time.Time `json:"At"`
	InvocationID    string    `json:"InvocationID"`
	CredentialID    string    `json:"CredentialID"`
	SessionID       string    `json:"SessionID"`
	PluginID        string    `json:"PluginID"`
	Tool            string    `json:"Tool"`
	Operation       string    `json:"Operation"`
	PolicyRevision  uint64    `json:"PolicyRevision"`
	CatalogRevision uint64    `json:"CatalogRevision"`
	Outcome         string    `json:"Outcome"`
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
	a.mu.Lock()
	sink := a.audit
	event := AuditEvent{At: time.Now(), InvocationID: c.id, CredentialID: c.credential,
		SessionID: c.session, PluginID: c.tool.PluginID, Tool: c.tool.MCPName,
		Operation: c.operation, PolicyRevision: c.policy, CatalogRevision: c.catalog, Outcome: outcome}
	a.mu.Unlock()
	if sink != nil {
		sink(event)
	}
}
