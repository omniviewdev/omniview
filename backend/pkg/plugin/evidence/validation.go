package evidence

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const maxQueryRange = 31 * 24 * time.Hour

func text(s string, max int, required bool) bool {
	return (s != "" || !required) && len(s) <= max && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func id(s string) bool { return text(s, maxIdentifier, true) }

func known(m proto.Message) bool { return len(m.ProtoReflect().GetUnknown()) == 0 }

func validRoute(r Route) bool { return id(r.PluginID) && id(r.ConnectionID) }

func validRef(r *audit.ResourceRef) bool {
	return r != nil && known(r) && id(r.Provider) && text(r.Authority, maxDisplay, true) &&
		text(r.Type, maxDisplay, true) && text(r.Id, maxDisplay, true) &&
		text(r.Scope, maxDisplay, false) && text(r.Incarnation, maxDisplay, false)
}

func sameAddress(a, b *audit.ResourceRef) bool {
	return a.Provider == b.Provider && a.Authority == b.Authority && a.Type == b.Type && a.Scope == b.Scope && a.Id == b.Id
}

func allowedRole(role audit.ActorRole) bool {
	return role >= audit.ActorRole_INITIATING && role <= audit.ActorRole_EFFECTIVE
}

func validActor(a *audit.ActorRef) bool {
	return a != nil && known(a) && id(a.Realm) && id(a.Subject) && allowedRole(a.Role) &&
		text(a.Label, maxDisplay, false) && text(a.SearchValue, maxIdentifier, false)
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
	return scope != nil && known(scope) && text(scope.Authority, maxDisplay, true) && len(scope.Types) != 0 &&
		(len(scope.Scopes) != 0 || scope.IncludeUnscoped) && validSet(scope.Types) && validSet(scope.Scopes)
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
	return s.Authority == r.Authority && slices.Contains(s.Types, r.Type) &&
		((r.Scope == "" && s.IncludeUnscoped) || slices.Contains(s.Scopes, r.Scope))
}

func scopeCovers(outer, inner *audit.Scope) bool {
	if outer.Authority != inner.Authority || (inner.IncludeUnscoped && !outer.IncludeUnscoped) {
		return false
	}
	for _, kind := range inner.Types {
		if !slices.Contains(outer.Types, kind) {
			return false
		}
	}
	for _, scope := range inner.Scopes {
		if !slices.Contains(outer.Scopes, scope) {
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
	case r.Resource == nil && r.Actor != nil && r.Literal == nil && validActor(r.Actor) && r.Actor.Label == "" && r.Actor.SearchValue == "":
		return audit.Mode_ACTOR_REF, StateOK
	case r.Resource == nil && r.Actor == nil && r.Literal != nil && known(r.Literal) && id(r.Literal.Value) && allowedRole(r.Literal.Role):
		return audit.Mode_LITERAL_EXACT, StateOK
	default:
		return 0, StateInvalidRequest
	}
}

func invocationTarget(r Request, mode audit.Mode) invocation.Target {
	target := invocation.Target{Provider: r.Route.PluginID, Connection: r.Route.ConnectionID, Action: mode.String()}
	if ref := r.Resource; ref != nil {
		target.ResourceType, target.Object = ref.Type, ref.Id
		target.Scope = map[string]string{"authority": ref.Authority, "scope": ref.Scope, "incarnation": ref.Incarnation}
	}
	return target
}

func (b *Binding) accepts(r Request, mode audit.Mode) State {
	if !slices.Contains(b.Modes, mode) {
		return StateForbidden
	}
	if r.Resource != nil && (!scopeAllows(b.Scope, r.Resource) ||
		(b.Resource != nil && (!sameAddress(b.Resource, r.Resource) || b.Resource.Incarnation != r.Resource.Incarnation))) {
		return StateForbidden
	}
	if r.Actor != nil && r.Actor.Realm != b.ActorRealm {
		return StateForbidden
	}
	return StateOK
}

func queryFor(b *Binding, r Request) *audit.QueryRequest {
	q := &audit.QueryRequest{
		Major: audit.Major, SourceId: b.SourceID, ProfileId: b.ProfileID, ProfileRevision: b.ProfileRevision,
		Scope: b.Scope, Limit: r.Limit,
		Window: &audit.Window{From: timestamppb.New(r.From), To: timestamppb.New(r.To)},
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
	return a.Seconds < b.Seconds || a.Seconds == b.Seconds && a.Nanos < b.Nanos
}

// completeCoverage uses SDK-validated intervals. A gap never certifies
// absence, and noncontiguous attestations do not cover the entire request.
func completeCoverage(c *audit.Coverage) bool {
	if len(c.Gaps) != 0 {
		return false
	}
	next := c.Requested.From
	for range c.Attested {
		farthest := next
		for _, w := range c.Attested {
			if !beforeTimestamp(next, w.From) && beforeTimestamp(farthest, w.To) {
				farthest = w.To
			}
		}
		if farthest == next {
			break
		}
		if !beforeTimestamp(farthest, c.Requested.To) {
			return true
		}
		next = farthest
	}
	return false
}

func selectorAllows(q *audit.QueryRequest, row *audit.Evidence, realm string) bool {
	literal := q.GetLiteral()
	return literal == nil || slices.ContainsFunc(row.Actors, func(a *audit.ActorRef) bool {
		return a.Realm == realm && a.Role == literal.Role && a.SearchValue == literal.Value
	})
}
