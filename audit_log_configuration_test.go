package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	pluginsettings "github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/auditgate"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type configFixture struct {
	t                          *testing.T
	settings                   map[string]any
	writes, probes, scopeLists int
	fail                       error
	life                       context.Context
	observationLost            bool
	selection                  pluginsettings.AuditSelection
	saving                     func()
	unsynced                   bool
}

func (f *configFixture) Materialize(_ context.Context, r *audit.MaterializeRequest, _ *audit.SetupConnector) (map[string]any, error) {
	f.probes++
	require.Equal(f.t, "/selected/reader", r.GetFilePath())
	require.Equal(f.t, "tenant-north", r.GetScope().GetAuthority())
	require.Equal(f.t, []string{"build"}, r.GetScope().GetTypes())
	require.Equal(f.t, []string{"release"}, r.GetScope().GetScopes())
	require.Equal(f.t, r.GetConnectionId(), r.GetProfileId())
	if f.fail != nil {
		return nil, f.fail
	}
	return map[string]any{"ledger_enabled": true, "ledger_private_path": r.GetFilePath()}, nil
}
func (f *configFixture) Describe(_ context.Context, r *audit.DescribeRequest) (*audit.Description, error) {
	return &audit.Description{Major: audit.Major, Profile: &audit.ProfileReceipt{SourceId: r.GetProfile().GetSourceId(), ProfileId: r.GetProfile().GetProfileId(), Label: "Build ledger", Scope: &audit.Scope{Authority: "tenant-north", Types: []string{"build"}, Scopes: []string{"release"}}}}, nil
}
func (f *configFixture) Query(context.Context, *audit.QueryRequest) (*audit.Page, error) {
	f.t.Fatal("setup must not query evidence")
	return nil, nil
}
func (f *configFixture) AuditSelection(string, string) (pluginsettings.AuditSelection, error) {
	return f.selection, nil
}

func (f *configFixture) ConnectionSettings(string, string) (pluginsettings.ConnectionView, error) {
	v := pluginsettings.ConnectionView{Running: true, InSync: !f.unsynced, Selection: f.selection}
	for id, x := range f.settings {
		v.Settings = append(v.Settings, settingsservice.ConnectionSetting{ID: id, Value: x})
	}
	return v, nil
}
func (f *configFixture) ChangeOverrides(_ context.Context, id string, change pluginsettings.OverrideChange) (pluginsettings.ConnectionView, error) {
	if f.saving != nil {
		f.saving()
	}
	if !change.NativeOnly || change.ExpectedSelectionRevision != f.selection.Revision {
		return pluginsettings.ConnectionView{}, pluginsettings.ErrAuditSelectionChanged
	}
	if change.Current != nil && !change.Current() {
		return pluginsettings.ConnectionView{}, context.Canceled
	}
	f.writes++
	f.selection = pluginsettings.AuditSelection{}
	if change.Selection != nil {
		f.selection = *change.Selection
	}
	f.selection.Revision = f.t.Name() + string(rune('A'+f.writes))
	for k, v := range change.Patch {
		f.settings[k] = v
	}
	return f.ConnectionSettings(id, change.Connection)
}
func (f *configFixture) Catalog(context.Context, string, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return resourcev2.Catalog{Types: []resourcev2.ResourceType{{Type: "build", IdentityDimensions: []resourcev2.Dimension{{Name: "team"}}, Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet}}}}}, nil
}
func (f *configFixture) ScopeValues(context.Context, string, resourcev2.AccessRoute, string) ([]string, error) {
	f.scopeLists++
	return []string{"release"}, nil
}
func (f *configFixture) ResolveTarget(_ context.Context, _ string, r resource.ResolveTargetRequest) (resource.ResolvedTarget, error) {
	return resource.ResolvedTarget{Target: resourcev2.ReadTarget{Authority: "tenant-north", Provider: "ledger", Route: r.Route, Scope: r.Scope, Type: r.Type}}, nil
}

func newConfigurationFixture(t *testing.T) (*AuditLogConfigurationService, *configFixture, context.Context, AuditLogConnectRequest) {
	w := &evidenceTestWindow{retired: make(chan string, 1)}
	ctx := context.WithValue(t.Context(), application.WindowKey, w)
	f := &configFixture{t: t, settings: map[string]any{}, life: t.Context()}
	inventory := &audit.Description{Major: audit.Major, Sources: []*audit.Source{
		{Id: "records", Label: "Records", Modes: []audit.Mode{audit.Mode_RESOURCE}, SetupEnabledKey: "ledger_enabled", SetupConnectors: []*audit.SetupConnector{{Id: "key", Label: "API reader", FileKind: audit.SetupFileKind_API_CREDENTIAL}}},
		{Id: "history", Label: "History", Modes: []audit.Mode{audit.Mode_RESOURCE}, SetupEnabledKey: "other_enabled", SetupConnectors: []*audit.SetupConnector{{Id: "file", Label: "File", FileKind: audit.SetupFileKind_AUDIT_LOG}}},
	}}
	s := &AuditLogConfigurationService{resources: f, settings: f, options: evidence.Options{Realm: invocation.NewWindowRealm(nil), Boundary: invocation.NewBoundary(nil), ResolveProvider: func(string) (evidence.ProviderLease, error) {
		return evidence.ProviderLease{Client: f, Life: f.life, Description: inventory, Current: func() bool { return f.life.Err() == nil }}, nil
	}, ResolveOwner: func(context.Context, evidence.Route) (evidence.OwnerLease, error) {
		return evidence.OwnerLease{
			Life: t.Context(), Current: func() bool { return true },
			ObservationCurrent: func() bool { return !f.observationLost },
			AdmitTarget: func(_ context.Context, r *audit.ResourceRef) bool {
				return !f.observationLost && r.GetId() == "observed"
			},
		}, nil
	}}, pick: func(context.Context, string, string) (string, error) { return "/selected/reader", nil }}
	return s, f, ctx, AuditLogConnectRequest{PluginID: "ledger", ConnectionID: "north", SourceID: "records", ConnectorID: "key", ResourceType: "build", Scope: "release"}
}

func TestAuditLogConfigurationConnectsAndDisconnectsOnlySelectedScope(t *testing.T) {
	s, f, ctx, in := newConfigurationFixture(t)
	off := s.State(ctx, in.PluginID, in.ConnectionID)
	require.Equal(t, auditOff, off.State)
	require.Len(t, off.Sources, 2)
	require.Zero(t, f.probes)
	f.settings["other_enabled"] = true
	connected := s.Connect(ctx, in)
	require.Equal(t, auditConnected, connected.State)
	require.Equal(t, "records", connected.ActiveSourceID)
	require.Equal(t, []string{"release"}, connected.ActiveScopes)
	require.Equal(t, false, f.settings["other_enabled"])
	out, err := json.Marshal(connected)
	require.NoError(t, err)
	require.NotContains(t, string(out), "/selected/reader")
	w := EvidenceWindowService{settings: f}
	load, err := s.options.ResolveProvider(in.PluginID)
	require.NoError(t, err)
	picked, _, state := w.resourceSource(evidence.Route{PluginID: in.PluginID, ConnectionID: in.ConnectionID}, load.Description)
	require.Equal(t, "ok", state)
	require.Equal(t, "records", picked.GetId())
	require.Equal(t, auditChanged, s.Disconnect(ctx, in.PluginID, in.ConnectionID, in.SourceID, "").State)
	require.Equal(t, auditConnected, s.State(ctx, in.PluginID, in.ConnectionID).State)
	f.unsynced = true
	require.Equal(t, auditSaved, s.State(ctx, in.PluginID, in.ConnectionID).State)
	f.unsynced = false
	f.selection.Scope = "different"
	require.Equal(t, auditChanged, s.State(ctx, in.PluginID, in.ConnectionID).State)
	require.Equal(t, auditOff, s.Disconnect(ctx, in.PluginID, in.ConnectionID, in.SourceID, connected.Revision).State)
	_, _, state = w.resourceSource(evidence.Route{PluginID: in.PluginID, ConnectionID: in.ConnectionID}, &audit.Description{Sources: load.Description.GetSources()[:1]})
	require.Equal(t, auditDisabled, state)
	require.Equal(t, "/selected/reader", f.settings["ledger_private_path"])
}

func TestAuditLogConfigurationObservationExpiresBeforeDurableWrite(t *testing.T) {
	s, f, ctx, in := newConfigurationFixture(t)
	in.Reference = &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "ledger", Authority: "tenant-north", Type: "build", Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "release"}}, ID: "observed"}}
	f.saving = func() { f.observationLost = true }
	require.Equal(t, auditChanged, s.Connect(ctx, in).State)
	require.Equal(t, 1, f.probes)
	require.Zero(t, f.writes)
}

func TestAuditLogConfigurationNoAmbientOrStaleEnabling(t *testing.T) {
	for _, name := range []string{"ambient", "unlisted scope", "missing explicit scope", "cancel picker", "browser", "route changes during picker", "unreadable credential", "forged reference", "observed scope", "observation retired in picker"} {
		t.Run(name, func(t *testing.T) {
			s, f, ctx, in := newConfigurationFixture(t)
			want := auditDenied
			switch name {
			case "ambient":
				ctx = invocation.HostContext(t.Context())
			case "unlisted scope":
				in.Scope = "peer"
			case "missing explicit scope":
				in.Scope = ""
			case "cancel picker":
				s.pick = func(context.Context, string, string) (string, error) { return "", nil }
				want = "cancelled"
			case "browser":
				s.pick = func(context.Context, string, string) (string, error) { return "", errNoQuestionDialog }
				want = "desktopRequired"
			case "route changes during picker":
				s.pick = func(context.Context, string, string) (string, error) {
					s.invalidate(in.PluginID, in.ConnectionID)
					return "/selected/reader", nil
				}
				want = auditChanged
			case "unreadable credential":
				f.fail = audit.ErrForbidden
			case "forged reference", "observed scope", "observation retired in picker":
				in.Reference = &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "ledger", Authority: "tenant-north", Type: "build", Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "release"}}, ID: "unknown"}}
				if name == "observed scope" {
					in.Reference.Address.ID = "observed"
					want = auditConnected
				}
				if name == "observation retired in picker" {
					in.Reference.Address.ID = "observed"
					s.pick = func(context.Context, string, string) (string, error) {
						f.observationLost = true
						return "/selected/reader", nil
					}
					want = auditChanged
				}
			}
			result := s.Connect(ctx, in)
			require.Equal(t, want, result.State)
			if want == auditConnected {
				require.Equal(t, 1, f.writes)
				require.Zero(t, f.scopeLists)
				return
			}
			require.Zero(t, f.writes)
			if name != "unreadable credential" {
				require.Zero(t, f.probes)
			}
		})
	}
}

func TestAuditLogConfigurationMethodsAreWindowOnly(t *testing.T) {
	policy := auditPolicy(t)
	var names []string
	for method := range reflect.TypeFor[*AuditLogConfigurationService]().Methods() {
		rule, ok := policy.Method("main.AuditLogConfigurationService." + method.Name)
		require.True(t, ok)
		require.Equal(t, auditgate.Deny, rule.Decision)
		names = append(names, method.Name)
	}
	require.ElementsMatch(t, []string{"Connect", "Disconnect", "State"}, names)
	require.Equal(t, auditUnavailable, setupFailure(errors.New("must never escape to JS")))
}
