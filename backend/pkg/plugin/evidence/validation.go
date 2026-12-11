package evidence

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

const maxQueryRange = 31 * 24 * time.Hour

func text(s string, maxBytes int, required bool) bool {
	return (s != "" || !required) && len(s) <= maxBytes && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func id(s string) bool { return text(s, maxIdentifier, true) }

func known(m proto.Message) bool { return len(m.ProtoReflect().GetUnknown()) == 0 }

func validRoute(r Route) bool { return id(r.PluginID) && id(r.ConnectionID) }

func validRef(r *audit.ResourceRef) bool {
	return r != nil && known(r) && id(r.GetProvider()) && text(r.GetAuthority(), maxDisplay, true) &&
		text(r.GetType(), maxDisplay, true) && text(r.GetId(), maxDisplay, true) &&
		text(r.GetScope(), maxDisplay, false) && text(r.GetIncarnation(), maxDisplay, false)
}

func sameAddress(a, b *audit.ResourceRef) bool {
	return a.GetProvider() == b.GetProvider() && a.GetAuthority() == b.GetAuthority() && a.GetType() == b.GetType() &&
		a.GetScope() == b.GetScope() && a.GetId() == b.GetId()
}

func allowedRole(role audit.ActorRole) bool {
	return role >= audit.ActorRole_INITIATING && role <= audit.ActorRole_EFFECTIVE
}

func validActor(a *audit.ActorRef) bool {
	return a != nil && known(a) && id(a.GetRealm()) && id(a.GetSubject()) && allowedRole(a.GetRole()) &&
		text(a.GetLabel(), maxDisplay, false) && text(a.GetSearchValue(), maxIdentifier, false)
}

func validSet(values []string) bool {
	if len(values) > maxScopeItems {
		return false
	}
	for i, value := range values {
		if !text(value, maxDisplay, true) || slices.Contains(values[:i], value) {
			return false
		}
	}
	return true
}

func validScope(scope *audit.Scope) bool {
	return scope != nil && known(scope) && text(scope.GetAuthority(), maxDisplay, true) && len(scope.GetTypes()) != 0 &&
		(len(scope.GetScopes()) != 0 || scope.GetIncludeUnscoped()) && validSet(scope.GetTypes()) && validSet(scope.GetScopes())
}

func validModes(modes []audit.Mode) bool {
	if len(modes) == 0 || len(modes) > 3 {
		return false
	}
	for i, mode := range modes {
		if mode < audit.Mode_RESOURCE || mode > audit.Mode_LITERAL_EXACT || slices.Contains(modes[:i], mode) {
			return false
		}
	}
	return true
}

func validBinding(b Binding) bool {
	if !validRoute(b.Route) || !id(b.OwnerRevision) || !id(b.ProviderID) || !id(b.Fingerprint) ||
		!text(b.Artifact, maxDisplay, false) || !id(b.SourceID) || !id(b.ProfileID) || !id(b.ProfileRevision) ||
		!text(b.ViewID, maxIdentifier, false) || !validScope(b.Scope) || !validModes(b.Modes) {
		return false
	}
	if b.GuardApprovedTarget != nil && b.Resource == nil {
		return false
	}
	if b.Resource != nil && (!validRef(b.Resource) || !scopeAllows(b.Scope, b.Resource) || len(b.Modes) != 1 || b.Modes[0] != audit.Mode_RESOURCE) {
		return false
	}
	actorMode := slices.Contains(b.Modes, audit.Mode_ACTOR_REF) || slices.Contains(b.Modes, audit.Mode_LITERAL_EXACT)
	return text(b.ActorRealm, maxIdentifier, actorMode)
}

func cloneBinding(b Binding) Binding {
	b.Scope = proto.CloneOf(b.Scope)
	b.Modes = slices.Clone(b.Modes)
	b.Resource = proto.CloneOf(b.Resource)
	return b
}

func cloneRequest(r Request) Request {
	r.Resource = proto.CloneOf(r.Resource)
	r.Actor = proto.CloneOf(r.Actor)
	r.Literal = proto.CloneOf(r.Literal)
	return r
}

func scopeAllows(s *audit.Scope, r *audit.ResourceRef) bool {
	return s.GetAuthority() == r.GetAuthority() && slices.Contains(s.GetTypes(), r.GetType()) &&
		((r.GetScope() == "" && s.GetIncludeUnscoped()) || slices.Contains(s.GetScopes(), r.GetScope()))
}

func scopeCovers(outer, inner *audit.Scope) bool {
	if outer.GetAuthority() != inner.GetAuthority() || (inner.GetIncludeUnscoped() && !outer.GetIncludeUnscoped()) {
		return false
	}
	for _, kind := range inner.GetTypes() {
		if !slices.Contains(outer.GetTypes(), kind) {
			return false
		}
	}
	for _, scope := range inner.GetScopes() {
		if !slices.Contains(outer.GetScopes(), scope) {
			return false
		}
	}
	return true
}

func checkRequest(r Request) (audit.Mode, State) {
	if !validRoute(r.Route) || r.Limit == 0 || r.From.IsZero() || !r.From.Before(r.To) ||
		timestamppb.New(r.From).CheckValid() != nil || timestamppb.New(r.To).CheckValid() != nil ||
		!text(r.ViewID, maxIdentifier, false) || (r.Cursor != "" && !validToken(r.Cursor)) {
		return 0, StateInvalidRequest
	}
	if r.Limit > maxRows || r.To.Sub(r.From) > maxQueryRange {
		return 0, StateResourceLimit
	}
	switch {
	case r.Resource != nil && r.Actor == nil && r.Literal == nil && validRef(r.Resource):
		return audit.Mode_RESOURCE, StateOK
	case r.Resource == nil && r.Actor != nil && r.Literal == nil && validActor(r.Actor) && r.Actor.GetLabel() == "" && r.Actor.GetSearchValue() == "":
		return audit.Mode_ACTOR_REF, StateOK
	case r.Resource == nil && r.Actor == nil && r.Literal != nil && known(r.Literal) && id(r.Literal.GetValue()) && allowedRole(r.Literal.GetRole()):
		return audit.Mode_LITERAL_EXACT, StateOK
	default:
		return 0, StateInvalidRequest
	}
}

func invocationTarget(r Request, mode audit.Mode) invocation.Target {
	target := invocation.Target{Provider: r.Route.PluginID, Connection: r.Route.ConnectionID, Action: mode.String(), ResourceType: "", Object: "", Scope: nil}
	if ref := r.Resource; ref != nil {
		target.ResourceType, target.Object = ref.GetType(), ref.GetId()
		target.Scope = map[string]string{"authority": ref.GetAuthority(), "scope": ref.GetScope(), "incarnation": ref.GetIncarnation()}
	}
	return target
}

func (b *Binding) accepts(r Request, mode audit.Mode) State {
	if !slices.Contains(b.Modes, mode) {
		return StateForbidden
	}
	if r.Resource != nil && (!scopeAllows(b.Scope, r.Resource) ||
		(b.Resource != nil && (!sameAddress(b.Resource, r.Resource) || b.Resource.GetIncarnation() != r.Resource.GetIncarnation()))) {
		return StateForbidden
	}
	if r.Actor != nil && r.Actor.GetRealm() != b.ActorRealm {
		return StateForbidden
	}
	return StateOK
}

func queryFor(b *Binding, r Request) *audit.QueryRequest {
	q := &audit.QueryRequest{
		Major: audit.Major, SourceId: b.SourceID, ProfileId: b.ProfileID, ProfileRevision: b.ProfileRevision,
		Scope: b.Scope, Limit: r.Limit,
		Window:   &audit.Window{From: timestamppb.New(r.From), To: timestamppb.New(r.To)},
		Selector: nil, SnapshotId: "", Continuation: nil,
	}
	switch {
	case r.Resource != nil:
		q.Selector = &audit.QueryRequest_Resource{Resource: r.Resource}
	case r.Actor != nil:
		q.Selector = &audit.QueryRequest_Actor{Actor: r.Actor}
	case r.Literal != nil:
		q.Selector = &audit.QueryRequest_Literal{Literal: r.Literal}
	}
	return q
}

func withinSource(r Request, maxRange, maxCount uint32) bool {
	return r.Limit <= maxCount && r.To.Sub(r.From) <= time.Duration(maxRange)*time.Second
}

func beforeTimestamp(a, b *timestamppb.Timestamp) bool {
	return a.GetSeconds() < b.GetSeconds() || a.GetSeconds() == b.GetSeconds() && a.GetNanos() < b.GetNanos()
}

// completeCoverage uses SDK-validated intervals. A gap never certifies
// absence, and noncontiguous attestations do not cover the entire request.
func completeCoverage(c *audit.Coverage) bool {
	if len(c.GetGaps()) != 0 {
		return false
	}
	next := c.GetRequested().GetFrom()
	attested := c.GetAttested()
	for range attested {
		farthest := next
		for _, w := range attested {
			if !beforeTimestamp(next, w.GetFrom()) && beforeTimestamp(farthest, w.GetTo()) {
				farthest = w.GetTo()
			}
		}
		if farthest == next {
			break
		}
		if !beforeTimestamp(farthest, c.GetRequested().GetTo()) {
			return true
		}
		next = farthest
	}
	return false
}

func selectorAllows(q *audit.QueryRequest, row *audit.Evidence, realm string) bool {
	literal := q.GetLiteral()
	return literal == nil || slices.ContainsFunc(row.GetActors(), func(a *audit.ActorRef) bool {
		return a.GetRealm() == realm && a.GetRole() == literal.GetRole() && a.GetSearchValue() == literal.GetValue()
	})
}
