package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
	pluginsettings "github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	evidenceWindowOK            = "ok"
	evidenceWindowLookupTimeout = 5 * time.Second
)

// A single legacy source needs no setup extension. Multiple sources must have
// exactly one explicit, committed connection selection; inventory order grants nothing.
func (s *EvidenceWindowService) resourceSource(route evidence.Route, d *audit.Description) (*audit.Source, *pluginsettings.AuditSelection, string) {
	var only *audit.Source
	resources := 0
	for _, x := range d.GetSources() {
		if x != nil && slices.Contains(x.GetModes(), audit.Mode_RESOURCE) {
			only = x
			resources++
		}
	}
	if resources == 1 && only.GetSetupEnabledKey() == "" && len(only.GetSetupConnectors()) == 0 {
		return only, nil, evidenceWindowOK
	}
	if resources == 0 || s.settings == nil {
		return nil, nil, auditUnsupported
	}
	view, err := s.settings.ConnectionSettings(route.PluginID, route.ConnectionID)
	if err != nil || !view.Running || !view.InSync {
		return nil, nil, auditUnavailable
	}
	selection := view.Selection
	if selection.SourceID == "" {
		return nil, nil, auditDisabled
	}
	source := setupSource(d, selection.SourceID)
	if source == nil || !enabledSource(view, source) {
		return nil, nil, auditDisabled
	}
	for _, other := range d.GetSources() {
		if other.GetId() != selection.SourceID && other.GetSetupEnabledKey() != "" && enabledSource(view, other) {
			return nil, nil, auditUnsupported
		}
	}
	return source, &selection, evidenceWindowOK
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
		return evidenceWindowFailure(auditInvalid)
	}
	if in.PluginID == "" || in.ConnectionID == "" || len(in.PluginID) > 256 || len(in.ConnectionID) > 256 || len(addr.ID) > 256 || len(addr.Type) > 256 || len(addr.Authority) > 256 || len(addr.Provider) > 256 || len(addr.Scope) > 1 || in.Limit == 0 || in.Limit > 100 || in.From.IsZero() || !in.From.Before(in.To) || len(in.Cursor) > 256 || resourcev2.ValidateAddress(addr) != nil {
		return evidenceWindowFailure(auditInvalid)
	}
	var scope, incarnation string
	if len(addr.Scope) == 1 {
		if addr.Scope[0].Value == "" || len(addr.Scope[0].Value) > 256 || len(addr.Scope[0].Dimension) > 256 {
			return evidenceWindowFailure(auditInvalid)
		}
		scope = addr.Scope[0].Value
	}
	if in.Reference.Incarnation != nil {
		if *in.Reference.Incarnation == "" || len(*in.Reference.Incarnation) > 256 {
			return evidenceWindowFailure(auditInvalid)
		}
		incarnation = *in.Reference.Incarnation
	}
	req := evidence.Request{
		Route: evidence.Route{PluginID: in.PluginID, ConnectionID: in.ConnectionID},
		Resource: &audit.ResourceRef{
			Provider: addr.Provider, Authority: addr.Authority, Type: addr.Type, Id: addr.ID,
			Scope: scope, Incarnation: incarnation,
		},
		Actor: nil, Literal: nil,
		From: in.From, To: in.To, Limit: in.Limit, Cursor: in.Cursor, ViewID: in.ClientToken,
	}
	if in.Cursor == "" {
		if state := s.approve(ctx, in.Reference, req); state != evidenceWindowOK {
			return evidenceWindowFailure(state)
		}
	}
	return windowEvidenceResult(s.reads.Read(ctx, req))
}

func (s *EvidenceWindowService) Close(ctx context.Context, pluginID, connectionID, clientToken string) {
	if !validEvidenceViewToken(clientToken) || pluginID == "" || connectionID == "" || len(pluginID) > 256 || len(connectionID) > 256 {
		return
	}
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	if _, principal, ok := s.admitRead(ctx, target); ok {
		route := evidence.Route{PluginID: pluginID, ConnectionID: connectionID}
		s.intents.close(principal, route, clientToken)
		s.reads.RevokeView(principal, route, clientToken)
	}
}

func (s *EvidenceWindowService) admitRead(ctx context.Context, target invocation.Target) (context.Context, invocation.Principal, bool) {
	admitted, err := s.options.Boundary.Admit(s.options.Realm.Context(ctx), evidence.ReadOperation, target)
	caller, ok := invocation.FromContext(admitted)
	principal := caller.Principal()
	return admitted, principal, err == nil && ok && caller.OwnedBy(admitted) && principal.Origin() == invocation.TrustedUI
}

type evidenceWindowApproval struct {
	request   evidence.Request
	target    invocation.Target
	principal invocation.Principal
	window    application.Window
	intent    *evidenceWindowIntent
	pin       evidence.EpochPin
	provider  evidence.ProviderLease
}

func (s *EvidenceWindowService) approve(ctx context.Context, ref resourcev2.ResourceReference, req evidence.Request) string {
	target := invocation.Target{
		Provider: req.Route.PluginID, Connection: req.Route.ConnectionID,
		ResourceType: req.Resource.GetType(), Object: req.Resource.GetId(), Action: "", Scope: nil,
	}
	caller, principal, ok := s.admitRead(ctx, target)
	if !ok {
		return auditDenied
	}
	intent, reserveErr := s.intents.reserve(caller, principal, req.Route, req.ViewID)
	switch {
	case errors.Is(reserveErr, errEvidenceWindowIntentBusy):
		return auditBusy
	case reserveErr != nil:
		return auditResetRequired
	}
	defer intent.abort()

	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok {
		return auditDenied
	}
	if scope := s.options.Realm.ScopeForWindow(window); scope == nil || scope.Principal() != principal {
		return auditResetRequired
	}
	pin, releasePin, pinErr := s.options.Epochs.Pin(req.Route)
	if pinErr != nil {
		return auditBusy
	}
	defer releasePin()
	if !intent.watch(pin.Context()) {
		return auditResetRequired
	}
	provider, loadErr := s.options.ResolveProvider(req.Route.PluginID)
	if loadErr != nil || provider.Client == nil || provider.Description == nil {
		return auditUnsupported
	}
	if !intent.watch(provider.Life) {
		return auditResetRequired
	}
	return s.approvePinned(ctx, ref, &evidenceWindowApproval{
		request: req, target: target, principal: principal, window: window,
		intent: intent, pin: pin, provider: provider,
	})
}

func (s *EvidenceWindowService) approvePinned(ctx context.Context, ref resourcev2.ResourceReference, approval *evidenceWindowApproval) string {
	req, intent := approval.request, approval.intent
	source, selection, state := s.resourceSource(req.Route, approval.provider.Description)
	if source == nil {
		return state
	}
	lookup, cancel := context.WithTimeout(intent.Context(), evidenceWindowLookupTimeout)
	defer cancel()
	if s.validate(lookup, req.Route.PluginID, resourcev2.AccessRoute{Connection: req.Route.ConnectionID}, ref) != nil {
		return auditDenied
	}
	owner, ownerErr := s.options.ResolveOwner(lookup, req.Route)
	if ownerErr != nil {
		return auditDenied
	}
	handedOff := false
	defer func() {
		if !handedOff && owner.Release != nil {
			owner.Release()
		}
	}()
	if !intent.watch(owner.Life) {
		return auditResetRequired
	}
	if !owner.AdmitTarget(lookup, req.Resource) {
		return auditDenied
	}
	profile, state := describeWindowProfile(lookup, approval.provider.Client, source.GetId(), req, selection)
	if state != evidenceWindowOK {
		return state
	}
	if consent := s.confirmApproval(intent, req, profile.sourceID); consent != evidenceWindowOK {
		return consent
	}
	state, handedOff = s.bindApproval(ctx, approval, owner, profile)
	return state
}

type evidenceWindowProfile struct {
	sourceID  string
	revision  string
	scope     *audit.Scope
	selection *pluginsettings.AuditSelection
}

func describeWindowProfile(ctx context.Context, client evidence.ProviderClient, sourceID string, req evidence.Request, selection *pluginsettings.AuditSelection) (evidenceWindowProfile, string) {
	var approved evidenceWindowProfile
	described, err := client.Describe(ctx, &audit.DescribeRequest{
		SupportedMajors: []uint32{1},
		Profile:         &audit.ProfileSelector{SourceId: sourceID, ProfileId: req.Route.ConnectionID},
	})
	if err != nil {
		switch status.Code(err) {
		case codes.NotFound, codes.FailedPrecondition:
			return approved, auditDisabled
		case codes.PermissionDenied, codes.Unauthenticated:
			return approved, auditDenied
		case codes.OK, codes.Canceled, codes.Unknown, codes.InvalidArgument, codes.DeadlineExceeded,
			codes.AlreadyExists, codes.ResourceExhausted, codes.Aborted, codes.OutOfRange,
			codes.Unimplemented, codes.Internal, codes.Unavailable, codes.DataLoss:
			fallthrough
		default:
			return approved, auditUnavailable
		}
	}
	profile := described.GetProfile()
	if selection != nil && !selectionMatches(*selection, profile) {
		return approved, auditDenied
	}
	target := req.Resource
	authority, typ := target.GetAuthority(), target.GetType()
	profileScope, revision := profile.GetScope(), profile.GetRevision()
	if described.GetMajor() != 1 || profile.GetSourceId() != sourceID || profile.GetProfileId() != req.Route.ConnectionID ||
		revision == "" || !slices.Contains(profile.GetModes(), audit.Mode_RESOURCE) ||
		profileScope.GetAuthority() != authority || !slices.Contains(profileScope.GetTypes(), typ) {
		return approved, auditDenied
	}
	resourceScope := target.GetScope()
	unscoped := resourceScope == ""
	if (unscoped && !profileScope.GetIncludeUnscoped()) || (!unscoped && !slices.Contains(profileScope.GetScopes(), resourceScope)) {
		return approved, auditDenied
	}
	if req.To.Sub(req.From) > time.Duration(profile.GetMaxRangeSeconds())*time.Second || req.Limit > profile.GetMaxRows() {
		return approved, auditInvalid
	}
	scope := &audit.Scope{Authority: authority, Types: []string{typ}, Scopes: nil, IncludeUnscoped: unscoped}
	if !unscoped {
		scope.Scopes = []string{resourceScope}
	}
	return evidenceWindowProfile{sourceID: sourceID, revision: revision, scope: scope, selection: selection}, evidenceWindowOK
}

func (s *EvidenceWindowService) confirmApproval(intent *evidenceWindowIntent, req evidence.Request, sourceID string) string {
	// Quote the entire identity. In particular, do not truncate two different names to the same approval prompt.
	q := strconv.QuoteToASCII
	target, route := req.Resource, req.Route
	message := fmt.Sprintf(
		"Plugin: %s\nConnection: %s\nEvidence source: %s\nAuthority: %s\nType: %s\nScope: %s\nResource: %s\nIncarnation: %s\nUTC: %s – %s\n\nAllow this window to read audit records, including actor identities, for this search?",
		q(route.PluginID), q(route.ConnectionID), q(sourceID), q(target.GetAuthority()), q(target.GetType()), q(target.GetScope()),
		q(target.GetId()), q(target.GetIncarnation()), req.From.UTC().Format(time.RFC3339Nano), req.To.UTC().Format(time.RFC3339Nano),
	)
	if !intent.current() {
		return auditResetRequired
	}
	if s.confirm(intent.Context(), grantPair{plugin: route.PluginID, credential: route.ConnectionID}, "Read resource audit evidence?", message) != nil {
		if !intent.current() {
			return auditResetRequired
		}
		return auditDenied
	}
	return evidenceWindowOK
}

func (s *EvidenceWindowService) bindApproval(ctx context.Context, approval *evidenceWindowApproval, owner evidence.OwnerLease, profile evidenceWindowProfile) (string, bool) {
	req, intent, provider := approval.request, approval.intent, approval.provider
	principal, pin, window := approval.principal, approval.pin, approval.window
	final, who, ok := s.admitRead(intent.Context(), approval.target)
	if !ok || who != principal || intent.Context().Err() != nil || !owner.Current() || !provider.Current() || !pin.Current() {
		return auditResetRequired, false
	}
	check, stop := context.WithTimeout(final, evidenceWindowLookupTimeout)
	defer stop()
	if !owner.AdmitTarget(check, req.Resource) {
		return auditDenied, false
	}
	route := req.Route
	if profile.selection != nil {
		saved, err := s.settings.AuditSelection(route.PluginID, route.ConnectionID)
		if err != nil || saved.Revision != profile.selection.Revision {
			return auditResetRequired, false
		}
	}

	target, token := req.Resource, req.ViewID
	admit, release := owner.AdmitTarget, owner.Release
	handedOff := false
	bindErr := intent.install(func(life context.Context, stopLife context.CancelFunc) error {
		grant := evidence.Binding{
			Route: route, OwnerRevision: owner.Revision, ProviderID: route.PluginID, ProviderGeneration: provider.Generation,
			Artifact: provider.Artifact, Fingerprint: provider.Fingerprint, SourceID: profile.sourceID, ProfileID: route.ConnectionID,
			ProfileRevision: profile.revision, Scope: profile.scope, Modes: []audit.Mode{audit.Mode_RESOURCE}, Resource: target,
			ActorRealm: "", ViewID: token, OwnerLife: owner.Life, Epoch: pin, ProviderLife: provider.Life, ViewLife: life,
			GuardApprovedTarget: func(delivery context.Context) bool { return admit(delivery, target) },
			OnRetire: func() {
				stopLife()
				if release != nil {
					release()
				}
				window.EmitEvent("evidence/retired/" + token)
			},
		}
		err := s.reads.Bind(principal, grant)
		// Bind owns the release even if install then detects retirement.
		handedOff = err == nil
		return err
	})
	switch {
	case errors.Is(bindErr, errEvidenceWindowIntentRetired):
		return auditResetRequired, handedOff
	case bindErr != nil:
		return auditDenied, handedOff
	}
	// Retirement can win just before Bind. Do not retain a grant for a closed window.
	if scope := s.options.Realm.ScopeForWindow(window); ctx.Err() != nil || scope == nil || scope.Principal() != principal {
		s.reads.RevokeView(principal, route, token)
		return auditResetRequired, handedOff
	}
	return evidenceWindowOK, handedOff
}

func windowEvidenceState(state evidence.State) string {
	switch state {
	case evidence.StateOK, evidence.StatePartial:
		return evidenceWindowOK
	case evidence.StateForbidden, evidence.StateAuthenticationRequired:
		return auditDenied
	case evidence.StateRevoked, evidence.StateResetRequired:
		return auditResetRequired
	case evidence.StateNotConfigured:
		return auditDisabled
	case evidence.StateUnsupported, evidence.StateIncompatible:
		return auditUnsupported
	case evidence.StateInvalidRequest:
		return auditInvalid
	case evidence.StateRateLimited, evidence.StateResourceLimit:
		return auditBusy
	case evidence.StateUnavailable, evidence.StateTimeout, evidence.StateInvalidEvidence, evidence.StateCanceled:
		fallthrough
	default:
		return auditUnavailable
	}
}

func evidenceWindowFailure(state string) EvidenceWindowResult {
	var result EvidenceWindowResult
	result.State = state
	return result
}

func windowEvidenceResult(result evidence.Result) EvidenceWindowResult {
	state := windowEvidenceState(result.State)
	if state != evidenceWindowOK {
		return evidenceWindowFailure(state)
	}
	p := result.Page
	if p == nil {
		return evidenceWindowFailure(auditUnavailable)
	}
	rows := make([]EvidenceWindowRow, len(p.Rows))
	for i, r := range p.Rows {
		var actors []EvidenceWindowActor
		if entries := r.GetActors(); len(entries) > 0 {
			actors = make([]EvidenceWindowActor, len(entries))
			for j, a := range entries {
				actors[j] = EvidenceWindowActor{Role: strings.ToLower(a.GetRole().String()), Realm: a.GetRealm(), Subject: a.GetSubject()}
			}
		}
		rows[i] = EvidenceWindowRow{
			Key: r.GetKey(), Time: r.GetTime().AsTime().UTC().Format(time.RFC3339Nano), Action: r.GetAction(), Stage: r.GetStage(),
			Outcome: strings.ToLower(r.GetOutcome().String()), Match: strings.ToLower(r.GetMatch().String()), Actors: actors,
		}
	}
	return EvidenceWindowResult{
		State: state, SourceID: p.Provenance.SourceID, Rows: rows, Coverage: windowEvidenceCoverage(result.State, p.Coverage),
		Continuity: p.Continuity, Cursor: p.Cursor,
	}
}

func windowEvidenceCoverage(state evidence.State, coverage *audit.Coverage) string {
	attested, gaps := coverage.GetAttested(), coverage.GetGaps()
	if len(attested) == 0 && len(gaps) == 0 {
		return auditUnknown
	}
	if requested := coverage.GetRequested(); state == evidence.StateOK && len(gaps) == 0 && requested != nil {
		from, to := requested.GetFrom().AsTime(), requested.GetTo().AsTime()
		for _, w := range attested {
			if w.GetFrom().AsTime().Equal(from) && w.GetTo().AsTime().Equal(to) {
				return "attested"
			}
		}
	}
	return "partial"
}
