package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
)

func authorityFixture(t *testing.T) (*Authority, Config, ToolInfo, context.Context) {
	t.Helper()
	a := NewAuthority()
	cfg := DefaultConfig("shared-secret")
	cfg.Enabled, cfg.Context.Seen = true, true // as a person's switch-on leaves it
	cfg.Global.Preset = actions.PresetAll
	tool := ToolInfo{MCPName: "plugin_custom", PluginID: "plugin", Name: "custom", Scope: ScopePlugin, Status: StatusOK}
	a.UpdatePolicy(cfg)
	a.UpdateCatalog([]ToolInfo{tool})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(a.Retire)
	// Unit fixture supplies the private session scope; HTTP integration exercises
	// the SDK-owned server session and its close notification.
	session := &authoritySession{id: "host-test-session", epoch: a.epoch, ctx: ctx, cancel: cancel}
	return a, cfg, tool, context.WithValue(a.Authenticate(ctx), authoritySessionKey{}, session)
}

func TestResourceGroupStartupAdmissionIsScopedAndRevocable(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	tool := resourceGroupTools("alpha", "Alpha")[0]
	a.UpdateCatalog([]ToolInfo{tool})
	bound, err := a.Bind(ctx, tool, "cluster-a", []byte(`{}`))
	require.NoError(t, err)
	start := invocation.Target{Provider: tool.PluginID, Connection: "cluster-a"}
	boundary := invocation.NewBoundary(a)
	_, err = boundary.Admit(bound, "resource.StartConnection", start)
	require.Error(t, err, "startup is forbidden before dispatch and consent")
	require.NoError(t, a.Approve(bound))
	require.Error(t, a.Dispatch(bound, func(callCtx context.Context) error {
		_, err := boundary.Admit(callCtx, "resource.StartConnection", start)
		require.NoError(t, err)
		_, err = boundary.Admit(callCtx, "resource.StartConnection", invocation.Target{Provider: tool.PluginID, Connection: "cluster-b"})
		require.Error(t, err)
		_, err = boundary.Admit(callCtx, "resource.StartConnection", invocation.Target{Provider: "other", Connection: "cluster-a"})
		require.Error(t, err)
		listing := invocation.Target{Provider: tool.PluginID, Connection: "cluster-a", ResourceType: "pods", Scope: map[string]string{"resource-scope": "null", "authority": ""}}
		_, err = boundary.Admit(callCtx, "resource.GetActions", listing)
		require.NoError(t, err)
		listing.Scope["authority"] = "other"
		_, err = boundary.Admit(callCtx, "resource.GetActions", listing)
		require.Error(t, err)
		_, err = boundary.Admit(callCtx, "resource.Mutate", start)
		require.Error(t, err)
		cfg.Global.Preset = actions.PresetNone
		a.UpdatePolicy(cfg)
		_, err = boundary.Admit(callCtx, "resource.StartConnection", start)
		require.Error(t, err)
		return nil
	}))
}

func TestResourceGroupStartupCancellationFencesResult(t *testing.T) {
	a, _, _, ctx := authorityFixture(t)
	tool := resourceGroupTools("alpha", "Alpha")[0]
	a.UpdateCatalog([]ToolInfo{tool})
	ctx, cancel := context.WithCancel(ctx)
	bound, err := a.Bind(ctx, tool, "cluster-a", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(bound))
	err = a.Dispatch(bound, func(callCtx context.Context) error {
		cancel()
		require.Error(t, callCtx.Err())
		_, err := invocation.NewBoundary(a).Admit(callCtx, "resource.StartConnection",
			invocation.Target{Provider: tool.PluginID, Connection: "cluster-a"})
		require.Error(t, err)
		return nil
	})
	require.Error(t, err)
}

func TestResourceGroupResolvedToolPolicyAndTarget(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	generic := resourceGroupTools("alpha", "Alpha")[0]
	a.UpdateCatalog([]ToolInfo{generic})
	real := ToolInfo{
		MCPName: "alpha_scope_values", PluginID: "alpha", Scope: ScopeConnection,
		ReadOnly: true, Status: StatusOK,
		Resource: &ResourceBinding{PluginID: "alpha", Route: resourcev2.AccessRoute{Connection: "cluster-a"},
			Operation: "resource.ScopeValues", Dimensions: []string{"namespace"}},
	}
	require.NoError(t, cfg.SetToolOverride(Scope{}, real.MCPName, ToolOverride{Enabled: new(false)}))
	a.UpdatePolicy(cfg)
	bound, err := a.Bind(ctx, generic, "cluster-a", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(bound))
	require.Error(t, a.Dispatch(bound, func(callCtx context.Context) error {
		_, confirm, resolveErr := a.resolveResourceGroup(callCtx, real, []byte(`{"dimension":"namespace"}`))
		require.NoError(t, resolveErr, "group policy must not consult the resolved tool override")
		require.False(t, confirm)
		target := invocation.Target{Provider: "alpha", Connection: "cluster-a", Scope: map[string]string{"dimension": "namespace"}}
		_, admitErr := invocation.NewBoundary(a).Admit(callCtx, "resource.ScopeValues", target)
		require.NoError(t, admitErr, "resolved tool override must not revoke the selected group")
		target.Scope["dimension"] = "other"
		_, admitErr = invocation.NewBoundary(a).Admit(callCtx, "resource.ScopeValues", target)
		require.Error(t, admitErr, "resolved scope must remain exact")
		_, admitErr = invocation.NewBoundary(a).Admit(callCtx, "resource.ScopeValues",
			invocation.Target{Provider: "alpha", Connection: "cluster-b"})
		require.Error(t, admitErr, "resolved target must remain exact")
		cfg.Global.Preset = actions.PresetNone
		a.UpdatePolicy(cfg)
		require.Error(t, a.approveResolvedResource(callCtx), "group policy changes revoke the call")
		return nil
	}))
}

// The provider's advisory question about an agent's action is one preflight: bound to the action and incarnation the call resolved, open
// only while the relay asks it, and never again for that call.
func TestAccessPreflightIsOneAdmissionBoundToTheResolvedAction(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	var group ToolInfo
	for _, tool := range resourceGroupTools("alpha", "Alpha") {
		if tool.Group == "action" {
			group = tool
			break
		}
	}
	for _, scope := range []Scope{{}, {PluginID: "alpha", ConnectionID: "cluster"}} {
		require.NoError(t, cfg.SetToolOverride(scope, group.MCPName, ToolOverride{Confirm: new(false)}))
	}
	a.UpdatePolicy(cfg)
	a.UpdateCatalog([]ToolInfo{group})
	bound, err := a.Bind(ctx, group, "cluster", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(bound))
	boundary := invocation.NewBoundary(a)
	require.NoError(t, a.Dispatch(bound, func(call context.Context) error {
		route := ResourceRoute{PluginID: "alpha", Route: resourcev2.AccessRoute{Connection: "cluster"}}
		descriptor := &sdkaction.Descriptor{ID: "raise", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil)}
		binding := ResourceBinding{
			PluginID: "alpha", Route: route.Route, Type: "items", Operation: opResourceAction, Action: "raise", TypeAction: true,
			Target:           resourcev2.ReadTarget{Route: route.Route, Provider: "alpha", Authority: "acme", Type: "items", Scope: nil, Representation: ""},
			ActionDescriptor: descriptor,
		}
		_, _, resolveErr := a.resolveResourceGroup(call, actionToolInfo(route, binding, "raise"), []byte(`{"input":{"kind":"map","value":{}}}`))
		require.NoError(t, resolveErr)
		c, _ := call.Value(authorityContextKey{}).(*authorityCall)
		probe := func(target invocation.Target) error {
			_, admitErr := boundary.Admit(call, actions.ProviderAccessOperation, target)
			return admitErr
		}
		request := resourcev2.ActionRequest{Route: route.Route, Action: "raise", ExpectedDescriptor: descriptor}

		accessTarget := actions.ProviderAccessTarget(c.target, c.incarnation)
		require.Error(t, probe(accessTarget), "no preflight was begun")
		other := request
		other.Action = "another"
		_, err = a.beginAccessPreflight(call, other)
		require.Error(t, err, "another action")
		other = request
		other.ExpectedDescriptor = &sdkaction.Descriptor{ID: "another", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectWrite}
		_, err = a.beginAccessPreflight(call, other)
		require.Error(t, err, "a descriptor that is not the action's")
		other = request
		other.Reference.Incarnation = new("a different incarnation")
		_, err = a.beginAccessPreflight(call, other)
		require.Error(t, err, "another incarnation")
		require.Error(t, probe(accessTarget), "a refused preflight opens nothing")

		end, preflightErr := a.beginAccessPreflight(call, request)
		require.NoError(t, preflightErr)
		require.Error(t, probe(c.target), "the run target without the incarnation it is asked for is not the question")
		require.Error(t, probe(actions.ProviderAccessTarget(c.target, "another incarnation")), "another incarnation")
		wrong := c.target
		wrong.Action = "another"
		require.Error(t, probe(actions.ProviderAccessTarget(wrong, c.incarnation)), "only the resolved target")
		require.NoError(t, probe(accessTarget), "the admission")
		require.NoError(t, probe(accessTarget), "and its one recheck")
		require.Error(t, probe(accessTarget), "and nothing more while the preflight is open")
		end()
		require.Error(t, probe(accessTarget), "closed once the relay has asked")
		_, err = a.beginAccessPreflight(call, request)
		require.Error(t, err, "one preflight for a call, never a second")
		require.NoError(t, a.approveResolvedResource(call))
		require.Error(t, probe(accessTarget), "nor after approval, nor during dispatch")
		return nil
	}))
}

func TestFixRunOverridesRelayWaiverAtBothGates(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	var group ToolInfo
	for _, tool := range resourceGroupTools("alpha", "Alpha") {
		if tool.Group == "action" {
			group = tool
			break
		}
	}
	for _, scope := range []Scope{{}, {PluginID: "alpha", ConnectionID: "cluster"}} {
		require.NoError(t, cfg.SetToolOverride(scope, group.MCPName, ToolOverride{Confirm: new(false)}))
	}
	a.UpdatePolicy(cfg)
	a.UpdateCatalog([]ToolInfo{group})
	origin := access.Origin{Kind: "fix", CheckID: "limit", CheckVersion: "1", FindingID: "low", FixID: "raise", EvidenceHash: strings.Repeat("a", 64)}
	bound, err := a.Bind(actions.WithOrigin(ctx, origin), group, "cluster", []byte(`{}`))
	require.NoError(t, err)
	confirm, err := a.Confirm(bound)
	require.NoError(t, err)
	require.True(t, confirm)
	require.NoError(t, a.Approve(bound))
	require.NoError(t, a.Dispatch(bound, func(call context.Context) error {
		route := ResourceRoute{PluginID: "alpha", Route: resourcev2.AccessRoute{Connection: "cluster"}}
		binding := ResourceBinding{
			PluginID: "alpha", Route: route.Route, Type: "items", Operation: opResourceAction, Action: "raise", TypeAction: true,
			Target:           resourcev2.ReadTarget{Route: route.Route, Provider: "alpha", Authority: "acme", Type: "items", Scope: nil, Representation: ""},
			ActionDescriptor: &sdkaction.Descriptor{ID: "raise", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil)},
		}
		resolved := actionToolInfo(route, binding, "raise")
		_, required, resolveErr := a.resolveResourceGroup(call, resolved, []byte(`{"input":{"kind":"map","value":{}}}`))
		require.NoError(t, resolveErr)
		require.True(t, required, "a group decision cannot approve an exact fix")
		require.Error(t, a.verifyResolvedResource(call))
		require.NoError(t, a.approveResolvedResource(call))
		return a.verifyResolvedResource(call)
	}))
}

func TestResolvedResourceActionConsentOverridesGroupWaiver(t *testing.T) {
	confirmation := &sdkaction.Confirmation{Title: "Run check", Message: "Review the target before running.", Label: "Run"}
	for _, test := range []struct {
		name         string
		effect       sdkaction.Effect
		confirmation *sdkaction.Confirmation
		wentOn       bool
		required     bool
	}{
		{name: "ordinary read", effect: sdkaction.EffectRead},
		{name: "ordinary write", effect: sdkaction.EffectWrite},
		{name: "ordinary read whose group question was left out", effect: sdkaction.EffectRead, wentOn: true, required: true},
		{name: "ordinary write whose group question was left out", effect: sdkaction.EffectWrite, wentOn: true, required: true},
		{name: "explicit read", effect: sdkaction.EffectRead, confirmation: confirmation, required: true},
		{name: "destructive", effect: sdkaction.EffectDestructive, confirmation: confirmation, required: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, cfg, _, ctx := authorityFixture(t)
			const plugin, connection = "alpha", "cluster"
			var group ToolInfo
			for _, tool := range resourceGroupTools(plugin, "Alpha") {
				if tool.Group == "action" {
					group = tool
					break
				}
			}
			require.NoError(t, cfg.SetToolOverride(Scope{}, group.MCPName, ToolOverride{Confirm: new(false)}))
			require.NoError(t, cfg.SetToolOverride(Scope{PluginID: plugin, ConnectionID: connection}, group.MCPName, ToolOverride{Confirm: new(false)}))
			a.UpdatePolicy(cfg)
			a.UpdateCatalog([]ToolInfo{group})

			route := ResourceRoute{PluginID: plugin, Route: resourcev2.AccessRoute{Connection: connection}}
			binding := ResourceBinding{
				PluginID: plugin, Route: route.Route, Type: "items", Operation: opResourceAction, Action: "check", TypeAction: true,
				Target: resourcev2.ReadTarget{Route: route.Route, Provider: plugin, Authority: "acme", Type: "items", Scope: nil, Representation: ""},
				ActionDescriptor: &sdkaction.Descriptor{
					ID: "check", Scope: sdkaction.ScopeType, Effect: test.effect, ParamsSchema: closedFixtureSchema(nil), Confirmation: test.confirmation,
				},
			}
			resolved := actionToolInfo(route, binding, "action_check")
			readOnly := DefaultConfig("tok")
			require.False(t, readOnly.GlobalEnabled(resolved), "a plugin effect cannot grant access")

			bound, err := a.Bind(ctx, group, connection, []byte(`{}`))
			require.NoError(t, err)
			confirm, err := a.Confirm(bound)
			require.NoError(t, err)
			require.False(t, confirm, "the group may start without consent under its override")
			if test.wentOn {
				require.True(t, a.goOn(bound))
			}
			require.NoError(t, a.Dispatch(bound, func(callCtx context.Context) error {
				args := []byte(`{"input":{"kind":"map","value":{}}}`)
				_, required, resolveErr := a.resolveResourceGroup(callCtx, resolved, args)
				require.NoError(t, resolveErr)
				require.Equal(t, test.required, required)
				target, targetErr := binding.InvocationTarget(args)
				require.NoError(t, targetErr)
				boundary := invocation.NewBoundary(a)
				if test.required {
					_, admitErr := boundary.Admit(callCtx, opResourceAction, target)
					require.Error(t, admitErr)
					require.NoError(t, a.approveResolvedResource(callCtx))
				}
				_, admitErr := boundary.Admit(callCtx, opResourceAction, target)
				require.NoError(t, admitErr)
				return nil
			}))
		})
	}
}

func TestAuthorityRejectsMissingOrInvalidActionIncarnationBeforeExactConsent(t *testing.T) {
	a, _, _, ctx := authorityFixture(t)
	const plugin, connection, typ = "alpha", "cluster", "items"
	var group ToolInfo
	for _, tool := range resourceGroupTools(plugin, "Alpha") {
		if tool.Group == resourceActionGroup {
			group = tool
			break
		}
	}
	route := ResourceRoute{PluginID: plugin, Route: resourcev2.AccessRoute{Connection: connection}}
	descriptor := groupChangeDescriptor()
	descriptor.Scope = sdkaction.ScopeInstance
	action := actionToolInfo(route, ResourceBinding{
		PluginID: plugin, Route: route.Route, Type: typ, Operation: opResourceAction, ActionDescriptor: &descriptor,
		Target: resourcev2.ReadTarget{Provider: "native", Authority: "cluster-a", Type: typ},
	}, "action_clean")
	a.UpdateCatalog([]ToolInfo{group, action})

	for _, tc := range []struct{ name, incarnationField string }{
		{name: "omitted"},
		{name: "empty", incarnationField: `,"incarnation":""`},
		{name: "null", incarnationField: `,"incarnation":null`},
		{name: "not a history token", incarnationField: `,"incarnation":"a\u0000b"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []byte(`{"reference":{"address":{"provider":"native","authority":"cluster-a","type":"items","id":"item","scope":[]}` +
				tc.incarnationField + `},"input":{"kind":"map","value":{"label":{"kind":"string","value":"fixture"}}}}`)
			_, err := a.Bind(ctx, action, connection, args)
			require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "direct admission must refuse before consent")

			bound, err := a.Bind(ctx, group, connection, []byte(`{}`))
			require.NoError(t, err)
			require.NoError(t, a.Approve(bound), "the startup gate does not approve an action")
			require.NoError(t, a.Dispatch(bound, func(callCtx context.Context) error {
				// Call exact admission directly, without the published JSON schema.
				_, _, resolveErr := a.resolveResourceGroup(callCtx, action, args)
				require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(resolveErr))
				require.ErrorIs(t, a.approveResolvedResource(callCtx), errAuthority)
				return nil
			}))
		})
	}
}

// Only what Authorize admits whatever it asks is certified so: a source may rely on it not to be refused later.
func TestOnlyTheHostAndItsWindowsAreAdmittedUnconditionally(t *testing.T) {
	boundary := invocation.NewBoundary(NewAuthority())
	for _, tc := range []struct {
		kind invocation.Kind
		want bool
	}{{invocation.KindHost, true}, {invocation.KindWindow, true}, {invocation.KindAgent, false}, {invocation.KindPlugin, false}} {
		if got := NewAuthority().Unconditional(invocation.NewScope(tc.kind).Principal()); got != tc.want {
			t.Fatalf("%s: unconditional = %v, want %v", tc.kind, got, tc.want)
		}
	}
	admitted, err := boundary.Admit(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "resource.Get", invocation.Target{})
	if err != nil {
		t.Fatal(err)
	}
	if !boundary.Unconditional(admitted) {
		t.Fatal("a window's admitted call is not certified by the boundary")
	}
}

func TestAuthorityRevocationDuringConsentPreventsProviderCall(t *testing.T) {
	a, cfg, tool, ctx := authorityFixture(t)
	bound, err := a.Bind(ctx, tool, "", []byte(`{"input":"immutable"}`))
	require.NoError(t, err)
	shown, release := make(chan access.Confirmation, 1), make(chan struct{})
	defer close(release)
	presenter := relayApproverFunc(func(_ context.Context, req access.Confirmation) (bool, error) {
		shown <- req
		<-release
		return true, nil
	})
	relay := &Relay{authority: a, broker: actions.NewBroker(presenter)}
	resolved := make(chan error, 1)
	go func() {
		resolved <- relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve)
	}()
	request := receiveRelay(t, shown)
	require.Equal(t, "host-test-session", request.SessionID)
	cfg.Global.Preset = actions.PresetNone
	a.UpdatePolicy(cfg)
	require.ErrorIs(t, receiveRelay(t, resolved), errConsentCancelled, "revocation must not wait for a late presenter")
	require.Error(t, a.Approve(bound))
	calls := 0
	require.Error(t, a.Dispatch(bound, func(context.Context) error { calls++; return nil }))
	require.Zero(t, calls)
}

func TestAuthorityUnrelatedCatalogChangeKeepsPendingConsent(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	bound, err := a.Bind(ctx, tool, "", []byte(`{}`))
	require.NoError(t, err)
	presenter := newControlledConsent()
	relay := &Relay{authority: a, broker: actions.NewBroker(presenter)}
	resolved := make(chan error, 1)
	go func() {
		resolved <- relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve)
	}()
	shown := presenter.next(t)
	unrelated := ToolInfo{MCPName: "other_custom", PluginID: "other", Name: "custom", Scope: ScopePlugin, Status: StatusOK}
	a.UpdateCatalog([]ToolInfo{tool, unrelated})
	require.NoError(t, shown.ctx.Err())
	shown.decide <- true
	require.NoError(t, receiveRelay(t, resolved))

	boundary := invocation.NewBoundary(a)
	effects := 0
	require.NoError(t, a.Dispatch(bound, func(callCtx context.Context) error {
		_, err := boundary.Admit(callCtx, "tools.call", invocation.Target{Provider: tool.PluginID, Action: tool.Name})
		if err != nil {
			return err
		}
		effects++
		_, err = boundary.Admit(callCtx, "tools.call", invocation.Target{Provider: unrelated.PluginID, Action: unrelated.Name})
		require.Error(t, err, "an unrelated catalog addition must not extend the admitted target")
		return nil
	}))
	require.Equal(t, 1, effects)
}

func TestAuthorityRetirementInvalidatesConsentAndLateResults(t *testing.T) {
	for _, change := range []string{"stop", "credential", "catalog", "policy"} {
		t.Run(change, func(t *testing.T) {
			a, cfg, tool, ctx := authorityFixture(t)
			bound, err := a.Bind(ctx, tool, "", []byte(`{}`))
			require.NoError(t, err)
			require.NoError(t, a.Approve(bound))
			entered, release := make(chan struct{}), make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- a.Dispatch(bound, func(context.Context) error { close(entered); <-release; return nil })
			}()
			<-entered
			switch change {
			case "stop":
				a.Retire()
			case "credential":
				cfg.Token = "rotated"
				a.UpdatePolicy(cfg)
			case "catalog":
				replacement := tool
				replacement.Description = "replacement"
				a.UpdateCatalog([]ToolInfo{replacement})
			case "policy":
				cfg.Global.Preset = actions.PresetNone
				a.UpdatePolicy(cfg)
			}
			require.Error(t, bound.Err())
			close(release)
			require.ErrorIs(t, receiveRelay(t, done), errResultRetired, "late provider success must never escape retirement")
		})
	}
}

func TestAuthorityBindsImmutableArgumentsAndActualCustomTarget(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	args := []byte(`{"n":9007199254740993}`)
	bound, err := a.Bind(ctx, tool, "", args)
	require.NoError(t, err)
	require.NoError(t, a.Approve(bound))
	require.Error(t, a.Approve(bound), "the same admission cannot consume a second decision")
	args[0] = '['
	payload := a.confirmation(bound, true)
	require.Equal(t, `{"n":9007199254740993}`, payload.ArgumentsJSON)
	require.Equal(t, "agent", payload.Kind)
	wire, err := json.Marshal(payload)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(wire, &fields))
	require.Equal(t, "agent", fields["kind"], "the consent window reads the caller's kind under this key, with these values")
	require.NotContains(t, fields, "origin")
	require.NotEmpty(t, payload.CredentialID)
	require.NotEmpty(t, payload.SessionID)
	boundary := invocation.NewBoundary(a)
	require.NoError(t, a.Dispatch(bound, func(callCtx context.Context) error {
		_, err := boundary.Admit(callCtx, "tools.call", invocation.Target{Provider: tool.PluginID, Action: tool.Name})
		require.NoError(t, err)
		_, err = boundary.Admit(callCtx, "tools.call", invocation.Target{Provider: tool.PluginID, Action: "other"})
		require.Error(t, err)
		_, err = boundary.Admit(callCtx, "resource.StartConnection", invocation.Target{Provider: tool.PluginID})
		require.Error(t, err)
		return nil
	}))
	require.Error(t, a.Dispatch(bound, func(context.Context) error { t.Fatal("must not dispatch twice"); return nil }))
}

func TestAuthorityPluginOnlyToolNeedsNoNativeConnection(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	bound, err := a.Bind(ctx, tool, "", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(bound))
	require.NoError(t, a.Dispatch(bound, func(ctx context.Context) error {
		_, err := invocation.NewBoundary(a).Admit(ctx, "tools.call", invocation.Target{Provider: tool.PluginID, Action: tool.Name})
		return err
	}))
}

func TestAuthorityMissingCatalogAndForgedScopeFailClosed(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	unknown := tool
	unknown.Name = "absent"
	_, err := a.Bind(ctx, unknown, "", []byte(`{}`))
	require.Error(t, err)
	forged := invocation.NewScope(invocation.KindAgent).Context(context.Background())
	_, err = invocation.NewBoundary(a).Admit(forged, "tools.call", invocation.Target{Provider: tool.PluginID, Action: tool.Name})
	require.Error(t, err)
	_, err = invocation.NewBoundary(nil).Admit(forged, "tools.call", invocation.Target{Provider: tool.PluginID, Action: tool.Name})
	require.Error(t, err)
}

func TestAuthorityNativeKindsRemainNative(t *testing.T) {
	a := NewAuthority()
	for _, kind := range []invocation.Kind{invocation.KindHost, invocation.KindWindow} {
		_, err := invocation.NewBoundary(a).Admit(invocation.NewScope(kind).Context(context.Background()), "resource.StartConnection", invocation.Target{Provider: "plugin"})
		require.NoError(t, err)
	}
}

// An automation is admitted by its grant and by nothing of the relay's: not its policy, not its catalog and not a session. It is let through for the operations of an
// action run on the connection of its grant, and refused every other call, as every kind that is not the host's, a window's or an agent's is.
func TestAuthorityAdmitsAnAutomationByItsGrantAlone(t *testing.T) {
	a := NewAuthority()
	boundary := invocation.NewBoundary(a)
	scope := invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "plugin", "connection"))
	ctx := scope.Context(context.Background())
	own := invocation.Target{Provider: "plugin", Connection: "connection", ResourceType: "widgets", Action: "restart"}

	for _, operation := range []string{"resource.GetActions", "resource.Action", "resource.ActionPreview"} {
		_, err := boundary.Admit(ctx, operation, own)
		require.NoError(t, err, "the relay's policy is not asked: it has none for an automation (%s)", operation)
	}
	for _, operation := range []string{"resource.StreamAction", "resource.Mutate", "resource.StartConnection", "tools.call", "resource.Get"} {
		_, err := boundary.Admit(ctx, operation, own)
		require.Error(t, err, operation)
	}
	other := own
	other.Connection = "another"
	_, err := boundary.Admit(ctx, "resource.Action", other)
	require.Error(t, err, "the grant is for one connection")
	other = own
	other.Provider = "another"
	_, err = boundary.Admit(ctx, "resource.Action", other)
	require.Error(t, err, "and for one plugin")
	require.NoError(t, a.Authorize(scope.Principal(), "resource.Action", own))
	require.ErrorIs(t, a.Authorize(scope.Principal(), "resource.Mutate", own), access.ErrNotGranted)
	require.False(t, a.CoversResourceGets(scope.Principal(), own), "an automation is not the person's to be covered by what a window may read")
}

func TestAuthorityAuditContainsCorrelatedConcreteOutcomes(t *testing.T) {
	a, _, _, ctx := authorityFixture(t)
	read := pluginDescriptor("custom", sdkaction.ScopePlugin)
	read.ParamsSchema = closedFixtureSchema(map[string]sdkaction.SchemaProperty{"secret": {Type: sdkaction.SchemaString}})
	tool := agentActionTools("plugin", "plugin", []sdkaction.Descriptor{read})[0]
	a.UpdateCatalog([]ToolInfo{tool})
	presenter := relayApproverFunc(func(context.Context, access.Confirmation) (bool, error) { return true, nil })
	nativeFailure := resourcev2.NewError("CONFLICT", "raw-secret-error")
	hub := &hubFake{declared: map[string][]sdkaction.Descriptor{"plugin": {read}}, callErr: nativeFailure, fakeConnections: &fakeConnections{}}
	relay := &Relay{authority: a, broker: actions.NewBroker(presenter), connections: hub}
	var events []AuditEvent
	a.SetAudit(func(e AuditEvent) { events = append(events, e) })
	args := []byte(`{"secret":"never-audit"}`)
	bound, err := a.Bind(ctx, tool, "", args)
	require.NoError(t, err)
	_, err = relay.runToolAttempt(context.WithValue(bound, hubPinKey{}, &hubPin{}), tool, nil, args)
	require.ErrorIs(t, err, nativeFailure)
	var outcomes []string
	for _, event := range events {
		require.Equal(t, events[0].InvocationID, event.InvocationID)
		outcomes = append(outcomes, event.Outcome)
	}
	require.Equal(t, []string{"admitted", "consent-requested", "consent-approved", "dispatched", "failed"}, outcomes)
	encoded, err := json.Marshal(events)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "never-audit")
	require.NotContains(t, string(encoded), "raw-secret-error")
	require.NotContains(t, string(encoded), "shared-secret")
}

func TestConsentRequiresReachableWindow(t *testing.T) {
	unavailable := actions.NewBroker(relayApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		return true, errors.New("no workspace")
	}))
	for _, broker := range []*actions.Broker{nil, unavailable} {
		a, _, tool, ctx := authorityFixture(t)
		bound, err := a.Bind(ctx, tool, "", []byte(`{}`))
		require.NoError(t, err)
		relay := &Relay{authority: a, broker: broker}
		require.ErrorIs(t, relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve), errConsentUnavailable)
		require.Error(t, a.Dispatch(bound, func(context.Context) error {
			t.Fatal("unavailable consent must not dispatch")
			return nil
		}))
	}
}

func TestAuthorityRequiresServerSessionBeforeConsent(t *testing.T) {
	a, _, tool, _ := authorityFixture(t)
	ctx := a.Authenticate(context.Background())
	_, err := a.Bind(ctx, tool, "", []byte(`{}`))
	require.Error(t, err)
	_, err = a.Session(ctx, nil)
	require.Error(t, err)
}

func TestConfirmationWirePreservesNumericMeaningAsText(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	const raw = `{"integer":9007199254740993,"maximum":18446744073709551615,"zero":-0,"decimal":0.12345678901234567890123456789}`
	bound, err := a.Bind(ctx, tool, "", []byte(raw))
	require.NoError(t, err)
	presenter := newControlledConsent()
	relay := &Relay{authority: a, broker: actions.NewBroker(presenter)}
	decided := make(chan error, 1)
	go func() {
		decided <- relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve)
	}()
	request := presenter.next(t)
	request.decide <- true
	require.NoError(t, receiveRelay(t, decided))

	// Decode the outer wire value with ordinary float64 semantics, as
	// JavaScript JSON.parse does. Argument numbers must stay in text.
	wire, err := json.Marshal(request.request)
	require.NoError(t, err)
	var object map[string]any
	require.NoError(t, json.Unmarshal(wire, &object))
	require.NotContains(t, object, "arguments", "embedded JSON would round before consent display")
	text, ok := object["argumentsJSON"].(string)
	require.True(t, ok)
	require.Equal(t, raw, text)
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var numbers map[string]json.Number
	require.NoError(t, decoder.Decode(&numbers))
	require.Equal(t, "9007199254740993", numbers["integer"].String())
	require.Equal(t, "18446744073709551615", numbers["maximum"].String())
	require.Equal(t, "0.12345678901234567890123456789", numbers["decimal"].String())
	zero, err := numbers["zero"].Float64()
	require.NoError(t, err)
	require.Zero(t, zero)
	require.True(t, math.Signbit(zero), "consent must distinguish negative zero")
}

func TestBoundBuiltinAdoptsConsentPolicyAfterBlockedDiscovery(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	tool := ToolInfo{MCPName: "plugin_list_connections", PluginID: "plugin", BuiltIn: true, ReadOnly: true, Scope: ScopePlugin, Status: StatusOK}
	a.UpdateCatalog([]ToolInfo{tool})
	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Confirm: new(false)}
	a.UpdatePolicy(cfg)
	discoveryEntered, discoveryRelease := make(chan struct{}), make(chan struct{})
	boundResult := make(chan context.Context, 1)
	errResult := make(chan error, 1)
	go func() {
		close(discoveryEntered)
		<-discoveryRelease
		bound, err := a.Bind(ctx, tool, "", []byte(`{}`))
		boundResult <- bound
		errResult <- err
	}()
	<-discoveryEntered
	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Confirm: new(true)}
	a.UpdatePolicy(cfg)
	close(discoveryRelease)
	bound := <-boundResult
	require.NoError(t, <-errResult)
	confirm, err := a.Confirm(bound)
	require.NoError(t, err)
	require.True(t, confirm, "pre-discovery Confirm=false must not waive the bound requirement")
	relay := &Relay{authority: a}
	require.ErrorIs(t, relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve), errConsentUnavailable)
	providerCalls := 0
	require.Error(t, a.Dispatch(bound, func(callCtx context.Context) error {
		_, err := invocation.NewBoundary(a).Admit(callCtx, "resource.ListConnections", invocation.Target{Provider: tool.PluginID})
		if err == nil {
			providerCalls++
		}
		return err
	}))
	require.Zero(t, providerCalls, "unavailable required consent must prevent actual inventory work")
}

func TestBuiltinInventoryUsesBoundPolicyAndFencesRevokedResult(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	tool := ToolInfo{MCPName: "plugin_list_connections", PluginID: "plugin", BuiltIn: true, ReadOnly: true, Scope: ScopePlugin, Status: StatusOK}
	a.UpdateCatalog([]ToolInfo{tool})
	cfg.Global.ToolOverrides[tool.MCPName] = ToolOverride{Confirm: new(true)}
	a.UpdatePolicy(cfg)
	bound, err := a.Bind(ctx, tool, "", []byte(`{}`))
	require.NoError(t, err)
	confirm, err := a.Confirm(bound)
	require.NoError(t, err)
	require.True(t, confirm)
	require.NoError(t, a.Approve(bound))
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- a.Dispatch(bound, func(callCtx context.Context) error {
			policy, err := a.Policy(callCtx)
			if err != nil {
				return err
			}
			if !policy.ConnectionAccess(tool.PluginID, "route") {
				return errors.New("initial route unexpectedly denied")
			}
			_, err = invocation.NewBoundary(a).Admit(callCtx, "resource.ListConnections", invocation.Target{Provider: tool.PluginID})
			if err != nil {
				return err
			}
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	cfg.BlockConnectionsByDefault = true
	a.UpdatePolicy(cfg)
	close(release)
	require.Error(t, <-done, "inventory collected under revoked policy must not escape")
	_, err = a.Policy(bound)
	require.Error(t, err, "old snapshot must not be reused after revision changes")
	require.Error(t, a.Approve(bound), "retired consent must never be accepted")
}

func TestCursorOwnerUsesSessionNotChildInvocation(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	first, err := a.Bind(ctx, tool, "", []byte(`{}`))
	require.NoError(t, err)
	next, err := a.Bind(ctx, tool, "", []byte(`{}`))
	require.NoError(t, err)
	firstCall := first.Value(authorityContextKey{}).(*authorityCall)
	nextCall := next.Value(authorityContextKey{}).(*authorityCall)
	require.NotEqual(t, firstCall.principal.Owner(), nextCall.principal.Owner())
	require.NotEmpty(t, AuthorityCursorOwner(first))
	require.Equal(t, AuthorityCursorOwner(first), AuthorityCursorOwner(next))
	otherSession := &authoritySession{id: "another-host-session", epoch: a.epoch, ctx: ctx}
	other, err := a.Bind(context.WithValue(ctx, authoritySessionKey{}, otherSession), tool, "", []byte(`{}`))
	require.NoError(t, err)
	require.NotEqual(t, AuthorityCursorOwner(first), AuthorityCursorOwner(other))
	require.Empty(t, AuthorityCursorOwner(invocation.HostContext(context.Background())))
	require.Empty(t, AuthorityCursorOwner(nil))
}

func TestDispatchPreservesNativeFailureDespiteOwnershipCleanup(t *testing.T) {
	a, _, tool, transport := authorityFixture(t)
	bound, err := a.Bind(transport, tool, "", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(bound))
	nativeFailure := errors.New("native operation denied")
	err = a.Dispatch(bound, func(ctx context.Context) error {
		_, admissionErr := invocation.NewBoundary(a).Admit(ctx, "tools.call", invocation.Target{Provider: tool.PluginID, Action: tool.Name})
		if admissionErr != nil {
			return admissionErr
		}
		return nativeFailure
	})
	require.ErrorIs(t, err, nativeFailure)
	require.ErrorIs(t, bound.Err(), context.Canceled, "finished ownership must be released")
	require.NoError(t, transport.Err(), "native failure and child cleanup are not transport cancellation")
}

func routeLaneBound(t *testing.T, operation string) (*Authority, context.Context, invocation.Target) {
	t.Helper()
	a, _, _, ctx := authorityFixture(t)
	descriptor := resourcev2.ResourceType{
		Type: "items", IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
		Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet}, {Operation: resourcev2.OperationEnumerate}},
	}
	readTarget := resourcev2.ReadTarget{Provider: "native", Authority: "auth", Type: "items"}
	routeType := RouteType{Descriptor: descriptor, Target: readTarget}
	allowed := []string{"a"}
	narrow := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &allowed}}
	scoped := resourcev2.ResourceType{
		Type: "scoped", IdentityDimensions: []resourcev2.Dimension{{Name: "namespace"}}, QueryDimensions: []resourcev2.Dimension{{Name: "namespace"}},
		Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: narrow}, {Operation: resourcev2.OperationEnumerate, Scope: narrow}},
	}
	binding := &ResourceBinding{
		PluginID: "plugin", Route: resourcev2.AccessRoute{Connection: "conn"}, Operation: operation,
		Types: map[string]RouteType{
			"items":  routeType,
			"scoped": {Descriptor: scoped, Target: resourcev2.ReadTarget{Provider: "native", Authority: "auth", Type: "scoped"}},
		},
	}
	tool := ToolInfo{
		MCPName: "resource_lane", PluginID: "plugin", Name: "lane", Scope: ScopeConnection, Status: StatusOK,
		ReadOnly: true, Resource: binding,
	}
	a.UpdateCatalog([]ToolInfo{tool})
	reference := `{"address":{"provider":"native","authority":"auth","type":"items","scope":[],"id":"one"},"incarnation":"observed-instance"}`
	args := []byte(`{"reference":` + reference + `}`)
	bound, err := a.Bind(ctx, tool, "conn", args)
	require.NoError(t, err)
	target, err := binding.InvocationTarget(args)
	require.NoError(t, err)
	return a, bound, target
}

func TestAuthorityHealthAdmitsOnlyItsOwnGet(t *testing.T) {
	a, bound, target := routeLaneBound(t, "resource.GetHealth")
	payload := a.confirmation(bound, true)
	require.Equal(t, "exact", payload.Stage)
	require.Equal(t, opGetHealth, payload.Target.Action)
	require.Equal(t, "observed-instance", payload.Incarnation)
	require.False(t, payload.ProviderDeclared, "the host classifies its resource read lane")
	require.NoError(t, a.Dispatch(bound, func(ctx context.Context) error {
		boundary := invocation.NewBoundary(a)
		_, err := boundary.Admit(ctx, "resource.Get", target)
		require.NoError(t, err)
		_, err = boundary.Admit(ctx, "resource.GetHealth", target)
		require.NoError(t, err)
		other := target
		other.Object = "two"
		_, err = boundary.Admit(ctx, "resource.Get", other)
		require.Error(t, err)
		_, err = boundary.Admit(ctx, "resource.GetResourceEvents", target)
		require.Error(t, err)
		return nil
	}))
}
