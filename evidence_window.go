package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	pluginsettings "github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A single legacy source needs no setup extension. Multiple sources must have
// exactly one explicit, committed connection selection; inventory order grants nothing.
func (s *EvidenceWindowService) resourceSource(route evidence.Route, d *audit.Description) (*audit.Source, *pluginsettings.AuditSelection, string) {
	var only *audit.Source
	resources := 0
	for _, x := range d.GetSources() {
		if x != nil && slices.Contains(x.Modes, audit.Mode_RESOURCE) {
			only = x
			resources++
		}
	}
	if resources == 1 && only.GetSetupEnabledKey() == "" && len(only.GetSetupConnectors()) == 0 {
		return only, nil, "ok"
	}
	if resources == 0 || s.settings == nil {
		return nil, nil, "unsupported"
	}
	view, err := s.settings.ConnectionSettings(route.PluginID, route.ConnectionID)
	if err != nil || !view.Running || !view.InSync {
		return nil, nil, "unavailable"
	}
	selection := view.Selection
	if selection.SourceID == "" {
		return nil, nil, "disabled"
	}
	source := setupSource(d, selection.SourceID)
	if source == nil || !enabledSource(view, source) {
		return nil, nil, "disabled"
	}
	for _, other := range d.Sources {
		if other.GetId() != selection.SourceID && other.GetSetupEnabledKey() != "" && enabledSource(view, other) {
			return nil, nil, "unsupported"
		}
	}
	return source, &selection, "ok"
}

// EvidenceWindowService exposes reads, not grant creation, provider selection or credentials.
// Native approval covers one resource, one source profile and one finite search.
type EvidenceWindowService struct {
	intents  evidenceWindowIntents
	options  evidence.Options
	reads    *evidence.Service
	settings auditSetupSettings
	validate func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error
	confirm  func(context.Context, grantPair, string, string) error
}

type EvidenceWindowRequest struct {
	PluginID     string                       `json:"pluginID"`
	ConnectionID string                       `json:"connectionID"`
	Reference    resourcev2.ResourceReference `json:"reference"`
	From         time.Time                    `json:"from"`
	To           time.Time                    `json:"to"`
	Limit        uint32                       `json:"limit"`
	Cursor       string                       `json:"cursor,omitempty"`
	ClientToken  string                       `json:"clientToken"`
}

type EvidenceWindowActor struct {
	Role    string `json:"role"`
	Realm   string `json:"realm"`
	Subject string `json:"subject"`
}

type EvidenceWindowRow struct {
	Key     string                `json:"key"`
	Time    string                `json:"time"`
	Action  string                `json:"action"`
	Stage   string                `json:"stage"`
	Outcome string                `json:"outcome"`
	Match   string                `json:"match"`
	Actors  []EvidenceWindowActor `json:"actors,omitempty"`
}

type EvidenceWindowResult struct {
	State      string              `json:"state"`
	SourceID   string              `json:"sourceID,omitempty"`
	Rows       []EvidenceWindowRow `json:"rows,omitempty"`
	Coverage   string              `json:"coverage,omitempty"`
	Continuity string              `json:"continuity,omitempty"`
	Cursor     string              `json:"cursor,omitempty"`
}

func validEvidenceViewToken(id string) bool {
	token, err := uuid.Parse(id)
	return err == nil && token.Version() == 4 && token.String() == id
}

func (s *EvidenceWindowService) Read(ctx context.Context, in EvidenceWindowRequest) EvidenceWindowResult {
	addr := in.Reference.Address
	if !validEvidenceViewToken(in.ClientToken) {
		return EvidenceWindowResult{State: "invalid"}
	}
	if in.PluginID == "" || in.ConnectionID == "" || len(in.PluginID) > 256 || len(in.ConnectionID) > 256 || len(addr.ID) > 256 || len(addr.Type) > 256 || len(addr.Authority) > 256 || len(addr.Provider) > 256 || len(addr.Scope) > 1 || in.Limit == 0 || in.Limit > 100 || in.From.IsZero() || !in.From.Before(in.To) || len(in.Cursor) > 256 || resourcev2.ValidateAddress(addr) != nil {
		return EvidenceWindowResult{State: "invalid"}
	}
	target := &audit.ResourceRef{Provider: addr.Provider, Authority: addr.Authority, Type: addr.Type, Id: addr.ID}
	if len(addr.Scope) == 1 {
		if addr.Scope[0].Value == "" || len(addr.Scope[0].Value) > 256 || len(addr.Scope[0].Dimension) > 256 {
			return EvidenceWindowResult{State: "invalid"}
		}
		target.Scope = addr.Scope[0].Value
	}
	if in.Reference.Incarnation != nil {
		if *in.Reference.Incarnation == "" || len(*in.Reference.Incarnation) > 256 {
			return EvidenceWindowResult{State: "invalid"}
		}
		target.Incarnation = *in.Reference.Incarnation
	}
	route := evidence.Route{PluginID: in.PluginID, ConnectionID: in.ConnectionID}
	req := evidence.Request{Route: route, Resource: target, From: in.From, To: in.To, Limit: in.Limit, Cursor: in.Cursor, ViewID: in.ClientToken}
	if in.Cursor == "" {
		if state := s.approve(ctx, in, req); state != "ok" {
			return EvidenceWindowResult{State: state}
		}
	}
	return windowEvidenceResult(s.reads.Read(ctx, req))
}

func (s *EvidenceWindowService) Close(ctx context.Context, pluginID, connectionID, clientToken string) {
	if !validEvidenceViewToken(clientToken) || pluginID == "" || connectionID == "" || len(pluginID) > 256 || len(connectionID) > 256 {
		return
	}
	admitted, err := s.options.Boundary.Admit(s.options.Realm.Context(ctx), evidence.ReadOperation, invocation.Target{Provider: pluginID, Connection: connectionID})
	caller, ok := invocation.FromContext(admitted)
	if err == nil && ok && caller.Principal().Origin() == invocation.TrustedUI && caller.OwnedBy(admitted) {
		s.intents.close(caller.Principal(), evidence.Route{PluginID: pluginID, ConnectionID: connectionID}, clientToken)
		s.reads.RevokeView(caller.Principal(), evidence.Route{PluginID: pluginID, ConnectionID: connectionID}, clientToken)
	}
}

func (s *EvidenceWindowService) approve(ctx context.Context, in EvidenceWindowRequest, req evidence.Request) string {
	t := invocation.Target{Provider: in.PluginID, Connection: in.ConnectionID, ResourceType: req.Resource.Type, Object: req.Resource.Id}
	admit := func(ctx context.Context) (context.Context, invocation.Principal, bool) {
		caller, err := s.options.Boundary.Admit(s.options.Realm.Context(ctx), evidence.ReadOperation, t)
		r, ok := invocation.FromContext(caller)
		return caller, r.Principal(), err == nil && ok && r.OwnedBy(caller) && r.Principal().Origin() == invocation.TrustedUI
	}
	caller, principal, ok := admit(ctx)
	if !ok {
		return "denied"
	}
	intent, err := s.intents.reserve(caller, principal, req.Route, in.ClientToken)
	if err != nil {
		if err == errEvidenceWindowIntentBusy {
			return "busy"
		}
		return "resetRequired"
	}
	defer intent.abort()
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok {
		return "denied"
	}
	if scope := s.options.Realm.ScopeForWindow(window); scope == nil || scope.Principal() != principal {
		return "resetRequired"
	}
	pin, releasePin, err := s.options.Epochs.Pin(req.Route)
	if err != nil {
		return "busy"
	}
	defer releasePin()
	if !intent.watch(pin.Context()) {
		return "resetRequired"
	}
	load, err := s.options.ResolveProvider(in.PluginID)
	if err != nil || load.Client == nil || load.Description == nil {
		return "unsupported"
	}
	if !intent.watch(load.Life) {
		return "resetRequired"
	}
	source, selection, state := s.resourceSource(req.Route, load.Description)
	if source == nil {
		return state
	}
	lookup, cancel := context.WithTimeout(intent.Context(), 5*time.Second)
	defer cancel()
	if err := s.validate(lookup, in.PluginID, resourcev2.AccessRoute{Connection: in.ConnectionID}, in.Reference); err != nil {
		return "denied"
	}
	owner, err := s.options.ResolveOwner(lookup, req.Route)
	if err != nil {
		return "denied"
	}
	handedOff := false
	defer func() {
		if !handedOff && owner.Release != nil {
			owner.Release()
		}
	}()
	if !intent.watch(owner.Life) {
		return "resetRequired"
	}
	if !owner.AdmitTarget(lookup, req.Resource) {
		return "denied"
	}
	described, err := load.Client.Describe(lookup, &audit.DescribeRequest{SupportedMajors: []uint32{1}, Profile: &audit.ProfileSelector{SourceId: source.Id, ProfileId: in.ConnectionID}})
	if err != nil {
		switch status.Code(err) {
		case codes.NotFound, codes.FailedPrecondition:
			return "disabled"
		case codes.PermissionDenied, codes.Unauthenticated:
			return "denied"
		default:
			return "unavailable"
		}
	}
	profile := described.GetProfile()
	if selection != nil && !selectionMatches(*selection, profile) {
		return "denied"
	}
	if described.GetMajor() != 1 || profile == nil || profile.SourceId != source.Id || profile.ProfileId != in.ConnectionID || profile.Revision == "" || !slices.Contains(profile.Modes, audit.Mode_RESOURCE) || profile.Scope.GetAuthority() != req.Resource.Authority || !slices.Contains(profile.Scope.Types, req.Resource.Type) {
		return "denied"
	}
	scope := &audit.Scope{Authority: req.Resource.Authority, Types: []string{req.Resource.Type}}
	if req.Resource.Scope == "" {
		if !profile.Scope.IncludeUnscoped {
			return "denied"
		}
		scope.IncludeUnscoped = true
	} else {
		if !slices.Contains(profile.Scope.Scopes, req.Resource.Scope) {
			return "denied"
		}
		scope.Scopes = []string{req.Resource.Scope}
	}
	if req.To.Sub(req.From) > time.Duration(profile.MaxRangeSeconds)*time.Second || req.Limit > profile.MaxRows {
		return "invalid"
	}
	// Quote the entire identity. In particular, do not truncate two different names to the same approval prompt.
	q := strconv.QuoteToASCII
	message := fmt.Sprintf("Plugin: %s\nConnection: %s\nEvidence source: %s\nAuthority: %s\nType: %s\nScope: %s\nResource: %s\nIncarnation: %s\nUTC: %s – %s\n\nAllow this window to read audit records, including actor identities, for this search?", q(in.PluginID), q(in.ConnectionID), q(source.Id), q(req.Resource.Authority), q(req.Resource.Type), q(req.Resource.Scope), q(req.Resource.Id), q(req.Resource.Incarnation), in.From.UTC().Format(time.RFC3339Nano), in.To.UTC().Format(time.RFC3339Nano))
	if !intent.current() {
		return "resetRequired"
	}
	if s.confirm(intent.Context(), grantPair{plugin: in.PluginID, credential: in.ConnectionID}, "Read resource audit evidence?", message) != nil {
		if !intent.current() {
			return "resetRequired"
		}
		return "denied"
	}
	final, who, ok := admit(intent.Context())
	if !ok || who != principal || intent.Context().Err() != nil || !owner.Current() || !load.Current() || !pin.Current() {
		return "resetRequired"
	}
	check, stop := context.WithTimeout(final, 5*time.Second)
	defer stop()
	if !owner.AdmitTarget(check, req.Resource) {
		return "denied"
	}
	if selection != nil {
		saved, err := s.settings.AuditSelection(in.PluginID, in.ConnectionID)
		if err != nil || saved.Revision != selection.Revision {
			return "resetRequired"
		}
	}
	grant := evidence.Binding{
		Epoch: pin,
		Route: req.Route, OwnerRevision: owner.Revision, ProviderID: in.PluginID, ProviderGeneration: load.Generation,
		Artifact: load.Artifact, Fingerprint: load.Fingerprint, SourceID: source.Id, ProfileID: in.ConnectionID,
		ProfileRevision: profile.Revision, Scope: scope, Modes: []audit.Mode{audit.Mode_RESOURCE}, Resource: req.Resource,
		GuardApprovedTarget: func(delivery context.Context) bool { return owner.AdmitTarget(delivery, req.Resource) },
	}
	grant.ViewID, grant.OwnerLife, grant.ProviderLife = in.ClientToken, owner.Life, load.Life
	err = intent.install(func(life context.Context, stopLife context.CancelFunc) error {
		grant.ViewLife = life
		grant.OnRetire = func() {
			stopLife()
			if owner.Release != nil {
				owner.Release()
			}
			window.EmitEvent("evidence/retired/" + in.ClientToken)
		}
		err := s.reads.Bind(principal, grant)
		handedOff = err == nil
		return err
	})
	if err != nil {
		if err == errEvidenceWindowIntentRetired {
			return "resetRequired"
		}
		return "denied"
	}
	// Retirement can win just before Bind. Do not retain a grant for a closed window.
	if scope := s.options.Realm.ScopeForWindow(window); ctx.Err() != nil || scope == nil || scope.Principal() != principal {
		s.reads.RevokeView(principal, req.Route, in.ClientToken)
		return "resetRequired"
	}
	return "ok"
}

func windowEvidenceResult(result evidence.Result) EvidenceWindowResult {
	var state string
	switch result.State {
	case evidence.StateOK, evidence.StatePartial:
		state = "ok"
	case evidence.StateForbidden, evidence.StateAuthenticationRequired:
		state = "denied"
	case evidence.StateRevoked, evidence.StateResetRequired:
		state = "resetRequired"
	case evidence.StateNotConfigured:
		state = "disabled"
	case evidence.StateUnsupported, evidence.StateIncompatible:
		state = "unsupported"
	case evidence.StateInvalidRequest:
		state = "invalid"
	case evidence.StateRateLimited, evidence.StateResourceLimit:
		state = "busy"
	default:
		state = "unavailable"
	}
	if state != "ok" {
		return EvidenceWindowResult{State: state}
	}
	p := result.Page
	if p == nil {
		return EvidenceWindowResult{State: "unavailable"}
	}
	out := EvidenceWindowResult{State: state, SourceID: p.Provenance.SourceID, Continuity: p.Continuity, Cursor: p.Cursor, Coverage: "unknown", Rows: make([]EvidenceWindowRow, 0, len(p.Rows))}
	if c := p.Coverage; c != nil {
		if len(c.Attested) > 0 || len(c.Gaps) > 0 {
			out.Coverage = "partial"
		}
		if result.State == evidence.StateOK && len(c.Gaps) == 0 && c.Requested != nil {
			for _, w := range c.Attested {
				if w.GetFrom().AsTime().Equal(c.Requested.From.AsTime()) && w.GetTo().AsTime().Equal(c.Requested.To.AsTime()) {
					out.Coverage = "attested"
					break
				}
			}
		}
	}
	for _, r := range p.Rows {
		row := EvidenceWindowRow{Key: r.Key, Time: r.Time.AsTime().UTC().Format(time.RFC3339Nano), Action: r.Action, Stage: r.Stage, Outcome: strings.ToLower(r.Outcome.String()), Match: strings.ToLower(r.Match.String())}
		for _, a := range r.Actors {
			row.Actors = append(row.Actors, EvidenceWindowActor{Role: strings.ToLower(a.Role.String()), Realm: a.Realm, Subject: a.Subject})
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}
