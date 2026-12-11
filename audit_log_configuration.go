package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	pluginsettings "github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	auditpb "github.com/omniviewdev/plugin-sdk/proto/audit/v1"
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

type auditSetupChoice struct {
	load      evidence.ProviderLease
	client    auditSetupClient
	source    *audit.Source
	connector *audit.SetupConnector
	revision  string
}

type auditSetupTarget struct {
	scope   *audit.Scope
	ref     *audit.ResourceRef
	owner   evidence.OwnerLease
	current func() bool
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

func auditConfig(state string) AuditLogConfiguration {
	return AuditLogConfiguration{
		State:             state,
		Sources:           nil,
		ActiveSourceID:    "",
		ActiveConnectorID: "",
		Revision:          "",
		ActiveLabel:       "",
		ActiveScopes:      nil,
		ActiveTypes:       nil,
	}
}

func setupID(value string) bool {
	return value != "" && len(value) <= audit.MaxIdentifierBytes && strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func (s *AuditLogConfigurationService) caller(ctx context.Context, route evidence.Route) (context.Context, invocation.Principal, bool) {
	if !setupID(route.PluginID) || !setupID(route.ConnectionID) {
		return ctx, invocation.Principal{}, false
	}
	ctx, err := s.options.Boundary.Admit(s.options.Realm.Context(ctx), "audit.evidence.configure.v1", invocation.Target{
		Provider:     route.PluginID,
		Connection:   route.ConnectionID,
		ResourceType: "",
		Object:       "",
		Action:       "",
		Scope:        nil,
	})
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
	case auditpb.SetupFileKind_SETUP_FILE_UNSPECIFIED:
		fallthrough
	default:
		return ""
	}
}

func setupSource(d *audit.Description, id string) *audit.Source {
	for _, source := range d.GetSources() {
		if source.GetId() == id && sourceOffersSetup(source) {
			return source
		}
	}
	return nil
}

func sourceOffersSetup(source *audit.Source) bool {
	return source.GetSetupEnabledKey() != "" && len(source.GetSetupConnectors()) > 0 &&
		slices.Contains(source.GetModes(), audit.Mode_RESOURCE)
}

func (s *AuditLogConfigurationService) State(ctx context.Context, pluginID, connectionID string) AuditLogConfiguration {
	route := evidence.Route{PluginID: pluginID, ConnectionID: connectionID}
	ctx, _, ok := s.caller(ctx, route)
	if !ok {
		return auditConfig(auditDenied)
	}
	load, err := s.options.ResolveProvider(pluginID)
	if err != nil || load.Description == nil {
		return auditConfig(auditUnsupported)
	}
	out := auditConfig(auditOff)
	out.Sources = listAuditSources(load.Description)
	if len(out.Sources) == 0 {
		return auditConfig(auditUnsupported)
	}
	view, err := s.settings.ConnectionSettings(pluginID, connectionID)
	if err != nil {
		out.State = auditUnavailable
		return out
	}
	setStoredAuditSelection(&out, view.Selection)
	if !view.Running || !view.InSync {
		out.State = auditUnavailable
		if view.Selection.SourceID != "" {
			out.State = auditSaved
		}
		return out
	}
	if id, conflict := conflictingAuditSource(load.Description, view, out.Sources); conflict {
		out.State = auditChanged
		if out.ActiveSourceID == "" {
			out.ActiveSourceID = id
		}
		return out
	}
	if view.Selection.SourceID != "" {
		out.State, out.ActiveLabel = auditProfileStatus(ctx, load, view, connectionID)
		if out.State != auditConnected {
			return out
		}
	}
	if ctx.Err() != nil || !load.Current() {
		return auditConfig(auditChanged)
	}
	return out
}

func listAuditSources(description *audit.Description) []AuditLogSource {
	var sources []AuditLogSource
	for _, source := range description.GetSources() {
		if !sourceOffersSetup(source) {
			continue
		}
		var connectors []AuditLogConnector
		for _, c := range source.GetSetupConnectors() {
			if kind := connectorKind(c); kind != "" {
				connectors = append(connectors, AuditLogConnector{ID: c.GetId(), Label: c.GetLabel(), Kind: kind})
			}
		}
		if len(connectors) > 0 {
			sources = append(sources, AuditLogSource{ID: source.GetId(), Label: source.GetLabel(), Connectors: connectors})
		}
	}
	return sources
}

func setStoredAuditSelection(out *AuditLogConfiguration, sel pluginsettings.AuditSelection) {
	out.Revision = sel.Revision
	if sel.SourceID == "" {
		return
	}
	out.ActiveSourceID = sel.SourceID
	out.ActiveConnectorID = sel.ConnectorID
	out.ActiveTypes = []string{sel.ResourceType}
	if sel.Scope != "" {
		out.ActiveScopes = []string{sel.Scope}
	}
}

func conflictingAuditSource(description *audit.Description, view pluginsettings.ConnectionView, sources []AuditLogSource) (string, bool) {
	for _, item := range sources {
		if enabledSource(view, setupSource(description, item.ID)) && view.Selection.SourceID != item.ID {
			return item.ID, true
		}
	}
	return "", false
}

func auditProfileStatus(ctx context.Context, load evidence.ProviderLease, view pluginsettings.ConnectionView, connectionID string) (string, string) {
	sel := view.Selection
	source := setupSource(load.Description, sel.SourceID)
	if source == nil || !enabledSource(view, source) {
		return auditChanged, ""
	}
	call, cancel := context.WithTimeout(ctx, audit.RPCTimeout)
	d, err := load.Client.Describe(call, &audit.DescribeRequest{
		SupportedMajors: []uint32{audit.Major},
		Profile:         &audit.ProfileSelector{SourceId: sel.SourceID, ProfileId: connectionID},
	})
	cancel()
	if err != nil {
		return auditUnavailable, ""
	}
	p := d.GetProfile()
	if p.GetProfileId() != connectionID || !selectionMatches(sel, p) {
		return auditChanged, ""
	}
	return auditConnected, p.GetLabel()
}

func selectionMatches(s pluginsettings.AuditSelection, p *audit.ProfileReceipt) bool {
	scope := p.GetScope()
	types, scopes := scope.GetTypes(), scope.GetScopes()
	return s.SourceID != "" && p.GetSourceId() == s.SourceID && scope.GetAuthority() == s.Authority &&
		len(types) == 1 && types[0] == s.ResourceType &&
		((s.Scope == "" && scope.GetIncludeUnscoped() && len(scopes) == 0) ||
			(s.Scope != "" && !scope.GetIncludeUnscoped() && len(scopes) == 1 && scopes[0] == s.Scope))
}

func enabledSource(view pluginsettings.ConnectionView, source *audit.Source) bool {
	for _, v := range view.Settings {
		if v.ID == source.GetSetupEnabledKey() {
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
		return auditConfig(auditDenied)
	}
	if !setupID(in.SourceID) || !setupID(in.ConnectorID) || !setupID(in.ResourceType) || (in.Scope != "" && !setupID(in.Scope)) {
		return auditConfig(auditInvalid)
	}
	attempt := &auditSetupAttempt{route: route, principal: principal, stale: atomic.Bool{}}
	if !s.pending.CompareAndSwap(nil, attempt) {
		return auditConfig(auditBusy)
	}
	defer s.pending.CompareAndSwap(attempt, nil)
	window, hasWindow := ctx.Value(application.WindowKey).(application.Window)
	if !hasWindow {
		return auditConfig(auditDenied)
	}
	if scope := s.options.Realm.ScopeForWindow(window); scope == nil || scope.Principal() != principal {
		return auditConfig(auditChanged)
	}
	choice, state := s.selectAuditSetup(&in)
	if state != "" {
		return auditConfig(state)
	}
	call, cancel := context.WithTimeout(caller, audit.RPCTimeout)
	defer cancel()
	owner, err := s.options.ResolveOwner(call, route)
	if err != nil {
		return auditConfig(auditDenied)
	}
	if owner.Release != nil {
		defer owner.Release()
	}
	scope, ref, err := s.resolveScope(call, &in)
	if err != nil {
		return auditConfig(auditDenied)
	}
	if ref != nil && !owner.AdmitTarget(call, ref) {
		return auditConfig(auditDenied)
	}
	target := auditSetupTarget{
		scope: scope,
		ref:   ref,
		owner: owner,
		current: func() bool {
			return !attempt.stale.Load() && ctx.Err() == nil && choice.load.Life.Err() == nil && owner.Life.Err() == nil &&
				owner.Current() && choice.load.Current()
		},
	}
	path, state := s.requestSetupConsent(caller, &in, &choice, &target)
	if state != "" {
		return auditConfig(state)
	}
	probe, stop := context.WithTimeout(caller, audit.RPCTimeout)
	defer stop()
	patch, state := s.materializeAuditSetup(probe, &in, &choice, &target, path)
	if state != "" {
		return auditConfig(state)
	}
	return s.persistAuditSetup(ctx, caller, &in, &choice, &target, patch)
}

func (s *AuditLogConfigurationService) selectAuditSetup(in *AuditLogConnectRequest) (auditSetupChoice, string) {
	var none auditSetupChoice
	load, err := s.options.ResolveProvider(in.PluginID)
	if err != nil {
		return none, auditUnsupported
	}
	source := setupSource(load.Description, in.SourceID)
	client, supported := load.Client.(auditSetupClient)
	if !supported || source == nil {
		return none, auditUnsupported
	}
	connectors := source.GetSetupConnectors()
	i := slices.IndexFunc(connectors, func(c *audit.SetupConnector) bool {
		return c.GetId() == in.ConnectorID && connectorKind(c) != ""
	})
	if i < 0 {
		return none, auditInvalid
	}
	before, err := s.settings.AuditSelection(in.PluginID, in.ConnectionID)
	if err != nil {
		return none, auditUnavailable
	}
	if before.Revision != in.ExpectedRevision {
		return none, auditChanged
	}
	return auditSetupChoice{load: load, client: client, source: source, connector: connectors[i], revision: before.Revision}, ""
}

func (s *AuditLogConfigurationService) requestSetupConsent(ctx context.Context, in *AuditLogConnectRequest, choice *auditSetupChoice, target *auditSetupTarget) (string, string) {
	if !target.current() {
		return "", auditChanged
	}
	q := strconv.QuoteToASCII
	description := fmt.Sprintf("Plugin: %s\nConnection: %s\nSource: %s (%s)\nInput: %s (%s)\nAuthority: %s\nType: %s\nScope: %s",
		q(in.PluginID), q(in.ConnectionID), q(choice.source.GetLabel()), q(choice.source.GetId()),
		q(choice.connector.GetLabel()), q(choice.connector.GetId()), q(target.scope.GetAuthority()), q(in.ResourceType), q(in.Scope))
	path, err := s.pick(ctx, connectorKind(choice.connector), description)
	if errors.Is(err, errNoQuestionDialog) {
		return "", "desktopRequired"
	}
	if err != nil {
		return "", auditUnavailable
	}
	if path == "" {
		return "", "cancelled"
	}
	if !target.current() {
		return "", auditChanged
	}
	return path, ""
}

func (s *AuditLogConfigurationService) materializeAuditSetup(ctx context.Context, in *AuditLogConnectRequest, choice *auditSetupChoice, target *auditSetupTarget, path string) (map[string]any, string) {
	admitted := func() bool {
		if target.ref != nil {
			return target.owner.AdmitTarget(ctx, target.ref)
		}
		fresh, _, err := s.resolveScope(ctx, in)
		return err == nil && fresh.GetAuthority() == target.scope.GetAuthority()
	}
	if !admitted() || !target.current() {
		return nil, auditChanged
	}
	patch, err := choice.client.Materialize(ctx, &audit.MaterializeRequest{
		SourceId:     choice.source.GetId(),
		ConnectorId:  choice.connector.GetId(),
		ConnectionId: in.ConnectionID,
		ProfileId:    in.ConnectionID,
		Scope:        target.scope,
		FilePath:     path,
	}, choice.connector)
	if err != nil {
		return nil, setupFailure(err)
	}
	if enabled, isBool := patch[choice.source.GetSetupEnabledKey()].(bool); !isBool || !enabled {
		return nil, auditInvalid
	}
	if !target.current() || !admitted() {
		return nil, auditChanged
	}
	return patch, ""
}

func (s *AuditLogConfigurationService) persistAuditSetup(ctx, caller context.Context, in *AuditLogConnectRequest, choice *auditSetupChoice, target *auditSetupTarget, patch map[string]any) AuditLogConfiguration {
	view, err := s.settings.ConnectionSettings(in.PluginID, in.ConnectionID)
	if err != nil || !view.Running || !view.InSync {
		return auditConfig(auditUnavailable)
	}
	for _, source := range choice.load.Description.GetSources() {
		key := source.GetSetupEnabledKey()
		if source.GetId() != choice.source.GetId() && key != "" && enabledSource(view, source) {
			patch[key] = false
		}
	}
	if !target.current() {
		return auditConfig(auditChanged)
	}
	write, finish := context.WithTimeout(caller, audit.RPCTimeout)
	defer finish()
	sel := &pluginsettings.AuditSelection{
		Revision:     "",
		SourceID:     choice.source.GetId(),
		ConnectorID:  choice.connector.GetId(),
		Authority:    target.scope.GetAuthority(),
		ResourceType: in.ResourceType,
		Scope:        in.Scope,
	}
	guard := func() bool {
		return write.Err() == nil && target.current() && (target.ref == nil ||
			target.owner.ObservationCurrent != nil && target.owner.ObservationCurrent())
	}
	_, err = s.settings.ChangeOverrides(write, in.PluginID, pluginsettings.OverrideChange{
		Connection:                in.ConnectionID,
		Patch:                     patch,
		Clear:                     false,
		Current:                   guard,
		NativeOnly:                true,
		Selection:                 sel,
		ExpectedSelectionRevision: choice.revision,
	})
	if errors.Is(err, pluginsettings.ErrAuditSelectionChanged) {
		return auditConfig(auditChanged)
	}
	state := s.State(ctx, in.PluginID, in.ConnectionID)
	if err == nil || state.State == auditSaved {
		return state
	}
	if !guard() {
		return auditConfig(auditChanged)
	}
	return auditConfig(auditUnavailable)
}

func (s *AuditLogConfigurationService) resolveScope(ctx context.Context, in *AuditLogConnectRequest) (*audit.Scope, *audit.ResourceRef, error) {
	route := resourcev2.AccessRoute{Connection: in.ConnectionID}
	catalog, err := s.resources.Catalog(ctx, in.PluginID, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(catalog.Types, func(t resourcev2.ResourceType) bool { return t.Type == in.ResourceType })
	if i < 0 {
		return nil, nil, errAuditConfigScope
	}
	t := &catalog.Types[i]
	scope, query, err := s.selectResourceScope(ctx, in, route, t)
	if err != nil {
		return nil, nil, err
	}
	if !setupScopeReadable(t, in.Scope) {
		return nil, nil, errAuditConfigScope
	}
	resolved, err := s.resources.ResolveTarget(ctx, in.PluginID, resource.ResolveTargetRequest{
		Route: route, Type: t.Type, Representation: "", Scope: query,
	})
	if err != nil {
		return nil, nil, err
	}
	scope.Authority = resolved.Target.Authority
	if in.Reference == nil {
		return scope, nil, nil
	}
	a := in.Reference.Address
	if a.Type != t.Type || a.Provider != resolved.Target.Provider || a.Authority != scope.GetAuthority() ||
		resourcev2.ValidateAddress(a, t.IdentityDimensions) != nil || len(a.Scope) != len(t.IdentityDimensions) ||
		(len(a.Scope) == 1 && a.Scope[0].Value != in.Scope) {
		return nil, nil, errAuditConfigScope
	}
	r := &audit.ResourceRef{Provider: a.Provider, Authority: a.Authority, Type: a.Type, Id: a.ID, Scope: in.Scope, Incarnation: ""}
	if in.Reference.Incarnation != nil {
		r.Incarnation = *in.Reference.Incarnation
	}
	return scope, r, nil
}

func (s *AuditLogConfigurationService) selectResourceScope(ctx context.Context, in *AuditLogConnectRequest, route resourcev2.AccessRoute, t *resourcev2.ResourceType) (*audit.Scope, resourcev2.QueryScope, error) {
	scope := &audit.Scope{Authority: "", Types: []string{t.Type}, Scopes: nil, IncludeUnscoped: false}
	switch len(t.IdentityDimensions) {
	case 0:
		if in.Scope != "" {
			return nil, nil, errAuditConfigScope
		}
		scope.IncludeUnscoped = true
		return scope, nil, nil
	case 1:
		if in.Scope == "" {
			return nil, nil, errAuditConfigScope
		}
		dim := t.IdentityDimensions[0].Name
		scope.Scopes = []string{in.Scope}
		// Target resolution obtains the authority; the grant remains an exact
		// scope even when the owner does not expose that dimension as a query filter.
		var query resourcev2.QueryScope
		if slices.ContainsFunc(t.QueryDimensions, func(d resourcev2.Dimension) bool { return d.Name == dim }) {
			query = resourcev2.QueryScope{{Dimension: dim, Match: resourcev2.ScopeOneOf, Values: &scope.Scopes}}
		}
		if in.Reference == nil {
			values, err := s.resources.ScopeValues(ctx, in.PluginID, route, dim)
			if err != nil || !slices.Contains(values, in.Scope) {
				return nil, nil, errAuditConfigScope
			}
		}
		return scope, query, nil
	default:
		return nil, nil, errAuditConfigScope
	}
}

func setupScopeReadable(t *resourcev2.ResourceType, scope string) bool {
	return slices.ContainsFunc(t.Capabilities, func(c resourcev2.Capability) bool {
		if c.Operation != resourcev2.OperationGet && c.Operation != resourcev2.OperationEnumerate {
			return false
		}
		for _, filter := range c.Scope {
			if filter.Match == resourcev2.ScopeAny {
				continue
			}
			if filter.Match != resourcev2.ScopeOneOf || len(t.IdentityDimensions) != 1 ||
				filter.Dimension != t.IdentityDimensions[0].Name || filter.Values == nil || !slices.Contains(*filter.Values, scope) {
				return false
			}
		}
		return true
	})
}

var errAuditConfigScope = errors.New("audit scope not admitted")

func setupFailure(err error) string {
	switch {
	case errors.Is(err, audit.ErrForbidden), errors.Is(err, audit.ErrAuthenticationRequired):
		return auditDenied
	case errors.Is(err, audit.ErrResetRequired):
		return auditChanged
	case errors.Is(err, audit.ErrInvalidRequest):
		return auditInvalid
	case errors.Is(err, audit.ErrIncompatible), errors.Is(err, audit.ErrUnsupported):
		return auditUnsupported
	default:
		return auditUnavailable
	}
}

func (s *AuditLogConfigurationService) Disconnect(ctx context.Context, pluginID, connectionID, sourceID, expectedRevision string) AuditLogConfiguration {
	route := evidence.Route{PluginID: pluginID, ConnectionID: connectionID}
	caller, _, ok := s.caller(ctx, route)
	if !ok {
		return auditConfig(auditDenied)
	}
	if !setupID(sourceID) {
		return auditConfig(auditInvalid)
	}
	load, err := s.options.ResolveProvider(pluginID)
	if err != nil {
		return auditConfig(auditUnsupported)
	}
	source := setupSource(load.Description, sourceID)
	if source == nil {
		return auditConfig(auditUnsupported)
	}
	before, err := s.settings.AuditSelection(pluginID, connectionID)
	if err != nil {
		return auditConfig(auditUnavailable)
	}
	if before.Revision != expectedRevision || (before.SourceID != "" && before.SourceID != sourceID) {
		return auditConfig(auditChanged)
	}
	s.invalidate(pluginID, connectionID)
	if s.revoke != nil {
		s.revoke(route)
	}
	write, finish := context.WithTimeout(caller, audit.RPCTimeout)
	defer finish()
	_, err = s.settings.ChangeOverrides(write, pluginID, pluginsettings.OverrideChange{
		Connection:                connectionID,
		Patch:                     map[string]any{source.GetSetupEnabledKey(): false},
		Clear:                     false,
		Current:                   func() bool { return write.Err() == nil && load.Life.Err() == nil },
		NativeOnly:                true,
		Selection:                 nil,
		ExpectedSelectionRevision: before.Revision,
	})
	if errors.Is(err, pluginsettings.ErrAuditSelectionChanged) {
		return auditConfig(auditChanged)
	}
	if err != nil {
		return auditConfig(auditUnavailable)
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
