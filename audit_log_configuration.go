package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	pluginsettings "github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// The renderer selects a declared connector and a scope, never a path, credential or override patch.
type AuditLogConnectRequest struct {
	PluginID         string                        `json:"pluginID"`
	ConnectionID     string                        `json:"connectionID"`
	SourceID         string                        `json:"sourceID"`
	ConnectorID      string                        `json:"connectorID"`
	ResourceType     string                        `json:"resourceType"`
	Scope            string                        `json:"scope"`
	ExpectedRevision string                        `json:"expectedRevision"`
	Reference        *resourcev2.ResourceReference `json:"reference,omitempty"`
}

type AuditLogConnector struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

type AuditLogSource struct {
	ID         string              `json:"id"`
	Label      string              `json:"label"`
	Connectors []AuditLogConnector `json:"connectors"`
}

type AuditLogConfiguration struct {
	State             string           `json:"state"`
	Sources           []AuditLogSource `json:"sources,omitempty"`
	ActiveSourceID    string           `json:"activeSourceID,omitempty"`
	ActiveConnectorID string           `json:"activeConnectorID,omitempty"`
	Revision          string           `json:"revision,omitempty"`
	ActiveLabel       string           `json:"activeLabel,omitempty"`
	ActiveScopes      []string         `json:"activeScopes,omitempty"`
	ActiveTypes       []string         `json:"activeTypes,omitempty"`
}

type auditSetupAttempt struct {
	route     evidence.Route
	principal invocation.Principal
	stale     atomic.Bool
}

type auditSetupResources interface {
	Catalog(context.Context, string, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
	ScopeValues(context.Context, string, resourcev2.AccessRoute, string) ([]string, error)
	ResolveTarget(context.Context, string, resource.ResolveTargetRequest) (resource.ResolvedTarget, error)
}

type auditSetupSettings interface {
	AuditSelection(string, string) (pluginsettings.AuditSelection, error)
	ConnectionSettings(string, string) (pluginsettings.ConnectionView, error)
	ChangeOverrides(context.Context, string, pluginsettings.OverrideChange) (pluginsettings.ConnectionView, error)
}

type auditSetupClient interface {
	Materialize(context.Context, *audit.MaterializeRequest, *audit.SetupConnector) (map[string]any, error)
}

type AuditLogConfigurationService struct {
	options   evidence.Options
	resources auditSetupResources
	settings  auditSetupSettings
	pick      func(context.Context, string, string) (string, error)
	revoke    func(evidence.Route)
	pending   atomic.Pointer[auditSetupAttempt]
}

func auditConfig(state string) AuditLogConfiguration { return AuditLogConfiguration{State: state} }

func setupID(value string) bool {
	return value != "" && len(value) <= audit.MaxIdentifierBytes && strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func (s *AuditLogConfigurationService) caller(ctx context.Context, route evidence.Route) (context.Context, invocation.Principal, bool) {
	if !setupID(route.PluginID) || !setupID(route.ConnectionID) {
		return ctx, invocation.Principal{}, false
	}
	ctx, err := s.options.Boundary.Admit(s.options.Realm.Context(ctx), "audit.evidence.configure.v1", invocation.Target{Provider: route.PluginID, Connection: route.ConnectionID})
	r, ok := invocation.FromContext(ctx)
	return ctx, r.Principal(), err == nil && ok && r.OwnedBy(ctx) && r.Principal().Origin() == invocation.TrustedUI
}

func (s *AuditLogConfigurationService) invalidate(plugin, connection string) {
	if p := s.pending.Load(); p != nil && p.route.PluginID == plugin && (connection == "" || p.route.ConnectionID == connection) {
		p.stale.Store(true)
	}
}
func (s *AuditLogConfigurationService) retire(principal invocation.Principal) {
	if p := s.pending.Load(); p != nil && p.principal == principal {
		p.stale.Store(true)
	}
}

func connectorKind(c *audit.SetupConnector) string {
	switch c.GetFileKind() {
	case audit.SetupFileKind_API_CREDENTIAL:
		return "reader"
	case audit.SetupFileKind_AUDIT_LOG:
		return "file"
	default:
		return ""
	}
}

func setupSource(d *audit.Description, id string) *audit.Source {
	for _, source := range d.GetSources() {
		if source.GetId() == id && source.GetSetupEnabledKey() != "" && len(source.GetSetupConnectors()) > 0 && slices.Contains(source.Modes, audit.Mode_RESOURCE) {
			return source
		}
	}
	return nil
}

func (s *AuditLogConfigurationService) State(ctx context.Context, pluginID, connectionID string) AuditLogConfiguration {
	route := evidence.Route{PluginID: pluginID, ConnectionID: connectionID}
	ctx, _, ok := s.caller(ctx, route)
	if !ok {
		return auditConfig("denied")
	}
	load, err := s.options.ResolveProvider(pluginID)
	if err != nil || load.Description == nil {
		return auditConfig("unsupported")
	}
	out := auditConfig("off")
	for _, x := range load.Description.Sources {
		if x.GetSetupEnabledKey() == "" || !slices.Contains(x.Modes, audit.Mode_RESOURCE) {
			continue
		}
		d := AuditLogSource{ID: x.Id, Label: x.Label}
		for _, c := range x.SetupConnectors {
			if kind := connectorKind(c); kind != "" {
				d.Connectors = append(d.Connectors, AuditLogConnector{ID: c.Id, Label: c.Label, Kind: kind})
			}
		}
		if len(d.Connectors) > 0 {
			out.Sources = append(out.Sources, d)
		}
	}
	if len(out.Sources) == 0 {
		return auditConfig("unsupported")
	}
	view, err := s.settings.ConnectionSettings(pluginID, connectionID)
	if err != nil {
		out.State = "unavailable"
		return out
	}
	sel := view.Selection
	out.Revision = sel.Revision
	if sel.SourceID != "" {
		out.ActiveSourceID = sel.SourceID
		out.ActiveConnectorID = sel.ConnectorID
		out.ActiveTypes = []string{sel.ResourceType}
		if sel.Scope != "" {
			out.ActiveScopes = []string{sel.Scope}
		}
	}
	if !view.Running || !view.InSync {
		out.State = "unavailable"
		if sel.SourceID != "" {
			out.State = "saved"
		}
		return out
	}
	for _, x := range out.Sources {
		source := setupSource(load.Description, x.ID)
		if enabledSource(view, source) && sel.SourceID != x.ID {
			out.State = "changed"
			if out.ActiveSourceID == "" {
				out.ActiveSourceID = x.ID
			}
			return out
		}
	}
	if sel.SourceID != "" {
		source := setupSource(load.Description, sel.SourceID)
		if source == nil || !enabledSource(view, source) {
			out.State = "changed"
			return out
		}
		call, cancel := context.WithTimeout(ctx, audit.RPCTimeout)
		d, e := load.Client.Describe(call, &audit.DescribeRequest{SupportedMajors: []uint32{audit.Major}, Profile: &audit.ProfileSelector{SourceId: sel.SourceID, ProfileId: connectionID}})
		cancel()
		if e != nil {
			out.State = "unavailable"
			return out
		}
		p := d.GetProfile()
		if p.GetProfileId() != connectionID || !selectionMatches(sel, p) {
			out.State = "changed"
			return out
		}
		out.State = "connected"
		out.ActiveLabel = p.Label
	}
	if ctx.Err() != nil || !load.Current() {
		return auditConfig("changed")
	}
	return out
}

func selectionMatches(s pluginsettings.AuditSelection, p *audit.ProfileReceipt) bool {
	scope := p.GetScope()
	return s.SourceID != "" && p.GetSourceId() == s.SourceID && scope.GetAuthority() == s.Authority &&
		len(scope.GetTypes()) == 1 && scope.Types[0] == s.ResourceType &&
		((s.Scope == "" && scope.IncludeUnscoped && len(scope.Scopes) == 0) ||
			(s.Scope != "" && !scope.IncludeUnscoped && len(scope.Scopes) == 1 && scope.Scopes[0] == s.Scope))
}

func enabledSource(view pluginsettings.ConnectionView, source *audit.Source) bool {
	for _, v := range view.Settings {
		if v.ID == source.SetupEnabledKey {
			enabled, _ := v.Value.(bool)
			return enabled
		}
	}
	return false
}

func (s *AuditLogConfigurationService) Connect(ctx context.Context, in AuditLogConnectRequest) AuditLogConfiguration {
	route := evidence.Route{PluginID: in.PluginID, ConnectionID: in.ConnectionID}
	caller, principal, ok := s.caller(ctx, route)
	if !ok {
		return auditConfig("denied")
	}
	if !setupID(in.SourceID) || !setupID(in.ConnectorID) || !setupID(in.ResourceType) || (in.Scope != "" && !setupID(in.Scope)) {
		return auditConfig("invalid")
	}
	attempt := &auditSetupAttempt{route: route, principal: principal}
	if !s.pending.CompareAndSwap(nil, attempt) {
		return auditConfig("busy")
	}
	defer s.pending.CompareAndSwap(attempt, nil)
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok {
		return auditConfig("denied")
	}
	if scope := s.options.Realm.ScopeForWindow(window); scope == nil || scope.Principal() != principal {
		return auditConfig("changed")
	}
	load, err := s.options.ResolveProvider(in.PluginID)
	if err != nil {
		return auditConfig("unsupported")
	}
	source := setupSource(load.Description, in.SourceID)
	client, ok := load.Client.(auditSetupClient)
	if !ok || source == nil {
		return auditConfig("unsupported")
	}
	var connector *audit.SetupConnector
	for _, c := range source.SetupConnectors {
		if c.GetId() == in.ConnectorID && connectorKind(c) != "" {
			connector = c
			break
		}
	}
	if connector == nil {
		return auditConfig("invalid")
	}
	before, err := s.settings.AuditSelection(in.PluginID, in.ConnectionID)
	if err != nil {
		return auditConfig("unavailable")
	}
	if before.Revision != in.ExpectedRevision {
		return auditConfig("changed")
	}
	call, cancel := context.WithTimeout(caller, audit.RPCTimeout)
	defer cancel()
	owner, err := s.options.ResolveOwner(call, route)
	if err != nil {
		return auditConfig("denied")
	}
	if owner.Release != nil {
		defer owner.Release()
	}
	scope, ref, err := s.resolveScope(call, in)
	if err != nil {
		return auditConfig("denied")
	}
	if ref != nil && !owner.AdmitTarget(call, ref) {
		return auditConfig("denied")
	}
	alive := func() bool {
		return !attempt.stale.Load() && ctx.Err() == nil && load.Life.Err() == nil && owner.Life.Err() == nil
	}
	current := func() bool { return alive() && owner.Current() && load.Current() }
	if !current() {
		return auditConfig("changed")
	}
	q := strconv.QuoteToASCII
	description := fmt.Sprintf("Plugin: %s\nConnection: %s\nSource: %s (%s)\nInput: %s (%s)\nAuthority: %s\nType: %s\nScope: %s", q(in.PluginID), q(in.ConnectionID), q(source.Label), q(source.Id), q(connector.Label), q(connector.Id), q(scope.Authority), q(in.ResourceType), q(in.Scope))
	path, err := s.pick(caller, connectorKind(connector), description)
	if errors.Is(err, errNoQuestionDialog) {
		return auditConfig("desktopRequired")
	}
	if err != nil {
		return auditConfig("unavailable")
	}
	if path == "" {
		return auditConfig("cancelled")
	}
	if !current() {
		return auditConfig("changed")
	}
	call2, stop := context.WithTimeout(caller, audit.RPCTimeout)
	defer stop()
	admitted := func() bool {
		if ref != nil {
			return owner.AdmitTarget(call2, ref)
		}
		fresh, _, e := s.resolveScope(call2, in)
		return e == nil && fresh.Authority == scope.Authority
	}
	if !admitted() || !current() {
		return auditConfig("changed")
	}
	patch, err := client.Materialize(call2, &audit.MaterializeRequest{SourceId: source.Id, ConnectorId: connector.Id, ConnectionId: in.ConnectionID, ProfileId: in.ConnectionID, Scope: scope, FilePath: path}, connector)
	if err != nil {
		return auditConfig(setupFailure(err))
	}
	if value, ok := patch[source.SetupEnabledKey].(bool); !ok || !value {
		return auditConfig("invalid")
	}
	if !current() || !admitted() {
		return auditConfig("changed")
	}
	view, err := s.settings.ConnectionSettings(in.PluginID, in.ConnectionID)
	if err != nil || !view.Running || !view.InSync {
		return auditConfig("unavailable")
	}
	for _, x := range load.Description.Sources {
		if x != nil && x.Id != source.Id && x.SetupEnabledKey != "" && enabledSource(view, x) {
			patch[x.SetupEnabledKey] = false
		}
	}
	if !current() {
		return auditConfig("changed")
	}
	write, finish := context.WithTimeout(caller, audit.RPCTimeout)
	defer finish()
	sel := &pluginsettings.AuditSelection{SourceID: source.Id, ConnectorID: connector.Id, Authority: scope.Authority, ResourceType: in.ResourceType, Scope: in.Scope}
	guard := func() bool {
		return write.Err() == nil && current() && (ref == nil || owner.ObservationCurrent != nil && owner.ObservationCurrent())
	}
	_, err = s.settings.ChangeOverrides(write, in.PluginID, pluginsettings.OverrideChange{Connection: in.ConnectionID, Patch: patch, Current: guard, NativeOnly: true, Selection: sel, ExpectedSelectionRevision: before.Revision})
	if err != nil {
		if errors.Is(err, pluginsettings.ErrAuditSelectionChanged) {
			return auditConfig("changed")
		}
		state := s.State(ctx, in.PluginID, in.ConnectionID)
		if state.State == "saved" {
			return state
		}
		if !guard() {
			return auditConfig("changed")
		}
		return auditConfig("unavailable")
	}
	return s.State(ctx, in.PluginID, in.ConnectionID)
}

func (s *AuditLogConfigurationService) resolveScope(ctx context.Context, in AuditLogConnectRequest) (*audit.Scope, *audit.ResourceRef, error) {
	route := resourcev2.AccessRoute{Connection: in.ConnectionID}
	catalog, err := s.resources.Catalog(ctx, in.PluginID, resourcev2.CatalogRequest{Route: route})
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(catalog.Types, func(t resourcev2.ResourceType) bool { return t.Type == in.ResourceType })
	if i < 0 {
		return nil, nil, errAuditConfigScope
	}
	t := catalog.Types[i]
	var query resourcev2.QueryScope
	scope := &audit.Scope{Types: []string{t.Type}}
	switch len(t.IdentityDimensions) {
	case 0:
		if in.Scope != "" {
			return nil, nil, errAuditConfigScope
		}
		scope.IncludeUnscoped = true
	case 1:
		if in.Scope == "" {
			return nil, nil, errAuditConfigScope
		}
		dim := t.IdentityDimensions[0].Name
		scope.Scopes = []string{in.Scope}
		// Target resolution obtains the authority; the grant remains an exact
		// scope even when the owner does not expose that dimension as a query filter.
		if slices.ContainsFunc(t.QueryDimensions, func(d resourcev2.Dimension) bool { return d.Name == dim }) {
			query = resourcev2.QueryScope{{Dimension: dim, Match: resourcev2.ScopeOneOf, Values: &scope.Scopes}}
		}
		if in.Reference == nil {
			values, e := s.resources.ScopeValues(ctx, in.PluginID, route, dim)
			if e != nil || !slices.Contains(values, in.Scope) {
				return nil, nil, errAuditConfigScope
			}
		}
	default:
		return nil, nil, errAuditConfigScope
	}
	readable := slices.ContainsFunc(t.Capabilities, func(c resourcev2.Capability) bool {
		if c.Operation != resourcev2.OperationGet && c.Operation != resourcev2.OperationEnumerate {
			return false
		}
		for _, filter := range c.Scope {
			if filter.Match == resourcev2.ScopeAny {
				continue
			}
			if filter.Match != resourcev2.ScopeOneOf || len(t.IdentityDimensions) != 1 || filter.Dimension != t.IdentityDimensions[0].Name || filter.Values == nil || !slices.Contains(*filter.Values, in.Scope) {
				return false
			}
		}
		return true
	})
	if !readable {
		return nil, nil, errAuditConfigScope
	}
	resolved, err := s.resources.ResolveTarget(ctx, in.PluginID, resource.ResolveTargetRequest{Route: route, Type: t.Type, Scope: query})
	if err != nil {
		return nil, nil, err
	}
	scope.Authority = resolved.Target.Authority
	if in.Reference == nil {
		return scope, nil, nil
	}
	a := in.Reference.Address
	if a.Type != t.Type || a.Provider != resolved.Target.Provider || a.Authority != scope.Authority || resourcev2.ValidateAddress(a, t.IdentityDimensions) != nil || len(a.Scope) != len(t.IdentityDimensions) || (len(a.Scope) == 1 && a.Scope[0].Value != in.Scope) {
		return nil, nil, errAuditConfigScope
	}
	r := &audit.ResourceRef{Provider: a.Provider, Authority: a.Authority, Type: a.Type, Id: a.ID, Scope: in.Scope}
	if in.Reference.Incarnation != nil {
		r.Incarnation = *in.Reference.Incarnation
	}
	return scope, r, nil
}

var errAuditConfigScope = errors.New("audit scope not admitted")

func setupFailure(err error) string {
	switch {
	case errors.Is(err, audit.ErrForbidden), errors.Is(err, audit.ErrAuthenticationRequired):
		return "denied"
	case errors.Is(err, audit.ErrResetRequired):
		return "changed"
	case errors.Is(err, audit.ErrInvalidRequest):
		return "invalid"
	case errors.Is(err, audit.ErrIncompatible), errors.Is(err, audit.ErrUnsupported):
		return "unsupported"
	default:
		return "unavailable"
	}
}

func (s *AuditLogConfigurationService) Disconnect(ctx context.Context, pluginID, connectionID, sourceID, expectedRevision string) AuditLogConfiguration {
	route := evidence.Route{PluginID: pluginID, ConnectionID: connectionID}
	caller, _, ok := s.caller(ctx, route)
	if !ok {
		return auditConfig("denied")
	}
	if !setupID(sourceID) {
		return auditConfig("invalid")
	}
	load, err := s.options.ResolveProvider(pluginID)
	if err != nil {
		return auditConfig("unsupported")
	}
	source := setupSource(load.Description, sourceID)
	if source == nil {
		return auditConfig("unsupported")
	}
	before, err := s.settings.AuditSelection(pluginID, connectionID)
	if err != nil {
		return auditConfig("unavailable")
	}
	if before.Revision != expectedRevision || (before.SourceID != "" && before.SourceID != sourceID) {
		return auditConfig("changed")
	}
	s.invalidate(pluginID, connectionID)
	if s.revoke != nil {
		s.revoke(route)
	}
	write, finish := context.WithTimeout(caller, audit.RPCTimeout)
	defer finish()
	_, err = s.settings.ChangeOverrides(write, pluginID, pluginsettings.OverrideChange{Connection: connectionID, Patch: map[string]any{source.SetupEnabledKey: false}, NativeOnly: true, ExpectedSelectionRevision: before.Revision, Current: func() bool { return write.Err() == nil && load.Life.Err() == nil }})
	if errors.Is(err, pluginsettings.ErrAuditSelectionChanged) {
		return auditConfig("changed")
	}
	if err != nil {
		return auditConfig("unavailable")
	}
	return s.State(ctx, pluginID, connectionID)
}

func pickAuditFile(ctx context.Context, kind, message string) (string, error) {
	win, ok := ctx.Value(application.WindowKey).(application.Window)
	app := application.Get()
	if !ok || app == nil || serverBuild {
		return "", errNoQuestionDialog
	}
	title := "Connect audit log file"
	if kind == "reader" {
		title = "Connect audit reader credentials"
	}
	return app.Dialog.OpenFile().AttachToWindow(win).SetTitle(title).SetMessage(message).SetButtonText("Connect").CanChooseFiles(true).CanChooseDirectories(false).CanCreateDirectories(false).ResolvesAliases(false).PromptForSingleSelection()
}
