package mcprelay

import (
	"context"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// BenchmarkAuthorize measures what the host's one authorizer costs for a call of each kind that it decides by a rule of its own: a window's, which it lets through;
// an automation's, which the grant of its principal decides; and an agent's, which the relay's policy and the bound call decide.
func BenchmarkAuthorize(b *testing.B) {
	b.Run("window", func(b *testing.B) {
		benchmarkAuthorize(b, NewAuthority(), invocation.NewScope(invocation.KindWindow).Principal(), "resource.Action", benchmarkActionTarget())
	})
	b.Run("automation", func(b *testing.B) {
		principal := invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "plugin", "connection")).Principal()
		benchmarkAuthorize(b, NewAuthority(), principal, "resource.Action", benchmarkActionTarget())
	})
	b.Run("agent", benchmarkAuthorizeAgent)
}

func benchmarkActionTarget() invocation.Target {
	return invocation.Target{Provider: "plugin", Connection: "connection", ResourceType: "widgets", Action: "restart"}
}

func benchmarkAuthorize(b *testing.B, a *Authority, principal invocation.Principal, operation string, target invocation.Target) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		if err := a.Authorize(principal, operation, target); err != nil {
			b.Fatal(err)
		}
	}
}

// benchmarkAuthorizeAgent asks the authorizer about the call of an agent that is bound, approved and dispatched, the one an agent's tool makes.
func benchmarkAuthorizeAgent(b *testing.B) {
	a := NewAuthority()
	cfg := DefaultConfig("shared-secret")
	cfg.Enabled = true
	cfg.Global.Preset = actions.PresetAll
	tool := ToolInfo{MCPName: "plugin_custom", PluginID: "plugin", Name: "custom", Scope: ScopePlugin, Status: StatusOK}
	a.UpdatePolicy(cfg)
	a.UpdateCatalog([]ToolInfo{tool})
	life, cancel := context.WithCancel(context.Background())
	b.Cleanup(cancel)
	b.Cleanup(a.Retire)
	session := &authoritySession{id: "host-test-session", epoch: a.epoch, ctx: life, cancel: cancel}
	bound, err := a.Bind(context.WithValue(a.Authenticate(life), authoritySessionKey{}, session), tool, "", []byte(`{}`))
	if err != nil {
		b.Fatal(err)
	}
	if err = a.Approve(bound); err != nil {
		b.Fatal(err)
	}
	target := invocation.Target{Provider: tool.PluginID, Action: tool.Name}
	err = a.Dispatch(bound, func(call context.Context) error {
		admitted, admitErr := invocation.NewBoundary(a).Admit(call, "tools.call", target)
		if admitErr != nil {
			return admitErr
		}
		request, _ := invocation.FromContext(admitted)
		benchmarkAuthorize(b, a, request.Principal(), "tools.call", target)
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
}
