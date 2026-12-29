// Package invocation owns host-issued provenance, request admission and ownership.
// Route IDs and SDK diagnostic metadata are never authenticated principals.
package invocation

import (
	"context"
	"encoding/json"
	"maps"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Kind says what a caller is: the host itself, a window of the host, the UI of a plugin, the backend of a plugin, an
// agent session or an automation. A kind is a fact about the caller; by itself it grants nothing and refuses nothing.
type Kind string

const (
	// KindHost is the host's own lifecycle and service calls.
	KindHost Kind = "host"
	// KindWindow is a window of the host, native or a browser page.
	KindWindow Kind = "window"
	// KindPluginUI is the UI of a plugin, mounted in a window of the host.
	KindPluginUI Kind = "plugin-ui"
	// KindPlugin is the backend of a plugin.
	KindPlugin Kind = "plugin"
	// KindAgent is an agent session of the MCP relay.
	KindAgent Kind = "agent"
	// KindAutomation is a run that a standing grant starts. [ForAutomation] issues it, for one grant.
	KindAutomation Kind = "automation"
)

// Valid reports whether k is one of the six kinds.
func (k Kind) Valid() bool {
	switch k {
	case KindHost, KindWindow, KindPluginUI, KindPlugin, KindAgent, KindAutomation:
		return true
	}
	return false
}

// HostOrWindow reports whether k is the host or a window of the host: the two kinds on the host's side of the boundary that a plugin, an
// agent and an automation are outside of. The switch names every kind, so that one added without a case here is outside it too.
// It says nothing of which window: a browser page, an audit session and a plugin's own view can be KindWindow too. Ask HostWindow before
// giving what only the host's own windows may have.
func (k Kind) HostOrWindow() bool {
	switch k {
	case KindHost, KindWindow:
		return true
	case KindPluginUI, KindPlugin, KindAgent, KindAutomation:
		return false
	}
	return false
}

type principalKey struct{}
type requestKey struct{}
type carriedKey struct{}

// carried is the call whose principal and request a context was given by [Carry].
type carried struct {
	principal Principal
	call      context.Context
}

// callEnded says that ctx was given principal from a call that has ended.
func callEnded(ctx context.Context, principal Principal) bool {
	from, ok := ctx.Value(carriedKey{}).(carried)
	return ok && from.principal == principal && from.call.Err() != nil
}

// Principal can only be issued by native host code. Initial generation reserves
// an ownership slot; it does not implement revocation or policy change detection.
// Its fields are facts about the caller: the kind, and the window, plugin,
// session and grant that the kind has. It stays comparable, as OwnedBy
// compares with ==.
type Principal struct {
	owner      string
	kind       Kind
	generation string
	window     *windowLifetime
	plugin     string
	session    string
	grant      *GrantHandle
	// held is the holder of a principal that is held by what it is of and not by its own owner: the UI of a plugin, which each call issues anew and which a window holds with its plugin.
	// It is empty for every other kind.
	held string
}

func (p Principal) Owner() string      { return p.owner }
func (p Principal) Kind() Kind         { return p.kind }
func (p Principal) Generation() string { return p.generation }

// Plugin is the plugin of a plugin-ui or a plugin principal, and empty for every other kind.
func (p Principal) Plugin() string { return p.plugin }

// Session is the session of an agent principal, and empty for every other kind.
func (p Principal) Session() string { return p.session }

// Holder is who keeps what a caller holds from one of its calls to the next, such as the places it takes in a pool of calls, the cursors it was given, the handles it was sealed and the watches it took. It is the session for an agent, whose every call is a principal of its own, so
// that what the calls hold is held by the session and not by the call; it is the window and the plugin for the UI of a plugin, whose every call is a principal of its own as well, so that the calls of one plugin's UI in one
// window share what they hold, and nothing is shared with another plugin in the same window or with the same plugin in another window; and it is the owner for every other kind, whose principal does not change from one call to
// the next. An agent that has no session has no holder but its own owner, so it shares with no other principal. It is a fact of the principal: it grants and refuses nothing.
func (p Principal) Holder() string {
	switch {
	case p.kind == KindAgent && p.session != "":
		return p.session
	case p.held != "":
		return p.held
	}
	return p.owner
}

// pluginUIHolder is the holder of the UI of a plugin in a window: the owner of the window, which is a UUID of a fixed length and so cannot run into the plugin that follows it, and the plugin.
func pluginUIHolder(window Principal, plugin string) string { return window.owner + "/" + plugin }

type Scope struct{ principal Principal }

// NewScope issues the scope of a kind that has no fact beyond the kind. A kind that has facts is issued by its own
// constructor: ForWindow, ForPluginUI, ForPlugin, ForAgent or ForAutomation. It panics for a kind that is not valid
// and for KindAutomation, whose grant only ForAutomation holds.
func NewScope(kind Kind) *Scope {
	if !kind.Valid() || kind == KindAutomation {
		panic("invalid host invocation kind")
	}
	return issue(kind)
}

// issue makes the scope of a new principal of a kind that its caller has checked, with none of the facts that a kind has.
func issue(kind Kind) *Scope {
	return &Scope{principal: Principal{owner: uuid.NewString(), kind: kind, generation: "initial", window: nil, plugin: "", session: "", grant: nil, held: ""}}
}

// ForPluginUI issues the principal of a plugin's UI that is mounted in window, a principal of KindWindow that has a
// lifetime. The UI shares that lifetime, so a call of the UI ends with the window. It panics for any other principal: a
// UI with no lifetime to share would outlive its window.
func ForPluginUI(plugin string, window Principal) *Scope {
	if window.kind != KindWindow || window.window == nil {
		panic("invalid host invocation window")
	}
	scope := NewScope(KindPluginUI)
	scope.principal.plugin = plugin
	scope.principal.window = window.window
	scope.principal.held = pluginUIHolder(window, plugin)
	return scope
}

// ForPlugin issues the principal of a plugin's backend.
func ForPlugin(plugin string) *Scope {
	scope := NewScope(KindPlugin)
	scope.principal.plugin = plugin
	return scope
}

// ForAgent issues the principal of an agent session.
func ForAgent(session string) *Scope {
	scope := NewScope(KindAgent)
	scope.principal.session = session
	return scope
}

func (s *Scope) Principal() Principal { return s.principal }
func (s *Scope) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, principalKey{}, s.principal)
}

//nolint:gochecknoglobals // The one scope of the host's own calls, made once per process.
var hostScope = NewScope(KindHost)

// HostContext is native lifecycle/service provenance, never a frontend binding.
func HostContext(ctx context.Context) context.Context { return hostScope.Context(ctx) }

// Target is access-route input, not canonical resource identity or a grant.
type Target struct {
	Provider     string            `json:"Provider"`
	Connection   string            `json:"Connection"`
	ResourceType string            `json:"ResourceType"`
	Object       string            `json:"Object"`
	Action       string            `json:"Action"`
	Scope        map[string]string `json:"Scope"`
}

func (t Target) clone() Target { t.Scope = maps.Clone(t.Scope); return t }

// ResourceTarget preserves the declared scope sequence until domain validation rejects duplicate dimensions.
// A background boundary check must name exactly the same target as a full admission.
func ResourceTarget(provider, connection string, address resourcev2.ResourceAddress) Target {
	encoded, _ := json.Marshal(address.Scope) // Scope entries contain only strings.
	return Target{
		Provider: provider, Connection: connection, ResourceType: address.Type, Object: address.ID, Action: "",
		Scope: map[string]string{"resource-scope": string(encoded), "authority": address.Authority},
	}
}

type Request struct {
	id        string
	operation string
	target    Target
	principal Principal
	boundary  *Boundary
}

// PrincipalOf returns the principal a context carries, admitted or not: who a call is from, for what must be decided before anything is admitted for it. It grants nothing.
func PrincipalOf(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return principal, ok && principal.owner != ""
}

func (r Request) ID() string           { return r.id }
func (r Request) Operation() string    { return r.operation }
func (r Request) Target() Target       { return r.target.clone() }
func (r Request) Principal() Principal { return r.principal }
func (r Request) OwnedBy(ctx context.Context) bool {
	principal, ok := ctx.Value(principalKey{}).(Principal)
	return ok && principal.owner != "" && principal == r.principal && !callEnded(ctx, principal)
}
func FromContext(ctx context.Context) (Request, bool) {
	if ctx == nil {
		return Request{}, false
	}
	request, ok := ctx.Value(requestKey{}).(Request)
	return request, ok
}

// Carry gives ctx the principal and the admitted request of from, and keeps everything else of ctx, its lifetime included. It is for work that several admitted
// callers share and that passes from the call of one to the call of another. It admits nothing, and says false, with ctx as it was, when from holds no request of
// its own principal. What is carried is of the call of from: once from is done, the principal admits and owns nothing on the context returned.
func Carry(ctx, from context.Context) (context.Context, bool) {
	request, ok := FromContext(from)
	if !ok || !request.OwnedBy(from) {
		return ctx, false
	}
	call := from
	if earlier, carries := from.Value(carriedKey{}).(carried); carries && earlier.principal == request.principal {
		call = earlier.call
	}
	ctx = context.WithValue(ctx, carriedKey{}, carried{principal: request.principal, call: call})
	return context.WithValue(context.WithValue(ctx, principalKey{}, request.principal), requestKey{}, request), true
}

type Authorizer interface {
	Authorize(Principal, string, Target) error
}
type AuthorizeFunc func(Principal, string, Target) error

func (f AuthorizeFunc) Authorize(p Principal, op string, target Target) error {
	return f(p, op, target)
}

type Boundary struct{ authorizer Authorizer }

// CoversResourceGets certifies the host-policy layer only: every object Get
// in this acquisition scope is allowed. Asking Authorize for an empty object
// does not imply this. Unknown policies can authorize individual Gets but
// cannot certify absence; the native owner must independently prove its rights.
func (b *Boundary) CoversResourceGets(ctx context.Context, target Target) bool {
	request, ok := FromContext(ctx)
	if !ok || ctx.Err() != nil || request.boundary != b || !request.OwnedBy(ctx) || request.principal.kind != KindWindow ||
		target.Provider == "" || target.Connection == "" || target.ResourceType == "" || target.Object != "" ||
		target.Provider != request.target.Provider || target.Connection != request.target.Connection {
		return false
	}
	if b == nil || b.authorizer == nil {
		return false // No independent scope attestation installed.
	}
	policy, ok := b.authorizer.(interface{ CoversResourceGets(Principal, Target) bool })
	return ok && policy.CoversResourceGets(request.principal, target.clone())
}

// Unconditional says that the principal of ctx's admitted request is admitted whatever it asks: the policy certifies it, or there is none and the principal is one
// that needs none (the host and its windows). No change of the policy refuses such a principal. It admits nothing itself.
func (b *Boundary) Unconditional(ctx context.Context) bool {
	request, ok := FromContext(ctx)
	if !ok || request.boundary != b || !request.OwnedBy(ctx) {
		return false
	}
	if b == nil || b.authorizer == nil {
		return request.principal.kind == KindWindow || request.principal.kind == KindHost
	}
	policy, ok := b.authorizer.(interface{ Unconditional(Principal) bool })
	return ok && policy.Unconditional(request.principal)
}

// CoversGraphPopulation requires a policy that authorizes every resource of this type and scope for the
// admitted graph operation. Authorizing a single target, even one with no object, cannot establish this.
func (b *Boundary) CoversGraphPopulation(ctx context.Context, operation string, target Target) bool {
	request, ok := FromContext(ctx)
	if !ok || ctx.Err() != nil || request.boundary != b || !request.OwnedBy(ctx) || request.operation != operation ||
		target.Provider == "" || target.Connection == "" || target.ResourceType == "" || target.Object != "" {
		return false
	}
	if b == nil || b.authorizer == nil {
		return request.principal.kind == KindWindow || request.principal.kind == KindHost
	}
	policy, ok := b.authorizer.(interface {
		CoversGraphPopulation(Principal, string, Target) bool
	})
	return ok && policy.CoversGraphPopulation(request.principal, operation, target.clone())
}

// Delegation is a host-created, invocation-bound resource grant.
type Delegation struct {
	Consumer   string
	Owner      string
	Connection string
	ReadOnly   bool
	Grant      config.ConnectionGrant
}

type delegationRegistrar interface {
	RegisterDelegation(context.Context, Delegation) (func(), error)
}

// RegisterDelegation attaches a narrow owner grant to the already admitted call: a tool call, or the run of a connection
// action that the hub admits. The authorizer still binds the grant to that call's own operation and exact target.
func (b *Boundary) RegisterDelegation(ctx context.Context, grant Delegation) (func(), error) {
	request, ok := FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) || (request.Operation() != "tools.call" && request.Operation() != "resource.Action") ||
		request.Target().Provider != grant.Consumer || request.Target().Connection != grant.Connection {
		return nil, apperror.Forbidden("Access denied", "A matching admitted tool call is required.")
	}
	// A window's run of an action on a borrowed connection: every call it leads to is the window's own, which the policy admits
	// whatever it asks, so there is no authority to widen and nothing to register. What it borrows is held to its grant.
	if request.Principal().Kind() == KindWindow && request.Operation() == "resource.Action" {
		return func() {}, nil
	}
	if b == nil {
		return nil, apperror.Forbidden("Access denied", "Delegated access is unavailable.")
	}
	registrar, ok := b.authorizer.(delegationRegistrar)
	if !ok {
		return nil, apperror.Forbidden("Access denied", "Delegated access is unavailable.")
	}
	return registrar.RegisterDelegation(ctx, grant)
}

func NewBoundary(authorizer Authorizer) *Boundary { return &Boundary{authorizer: authorizer} }
func (b *Boundary) Admit(ctx context.Context, operation string, target Target) (context.Context, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	requestID := uuid.NewString()
	if err := ctx.Err(); err != nil {
		return ctx, apperror.ForResource(err, requestID)
	}
	principal, ok := ctx.Value(principalKey{}).(Principal)
	if refusal, refused := ctx.Value(refusalKey{}).(error); refused && (!ok || principal.owner == "") {
		// A retryable transport refusal is not a permission refusal.
		return ctx, apperror.ForResource(refusal, requestID)
	}
	if !ok || principal.owner == "" || !principal.kind.Valid() {
		return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "This operation requires a host-issued invocation."), requestID)
	}
	if operation == "" {
		return ctx, apperror.ForResource(apperror.New(apperror.TypeValidation, 400, "Invalid request", "An operation is required."), requestID)
	}
	if callEnded(ctx, principal) {
		return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "The call of this request has ended."), requestID)
	}
	target = target.clone()
	// Every caller but the host and its windows requires the host's authorizer. A missing
	// policy dependency must not turn an authenticated credential into unrestricted access.
	if principal.kind != KindHost && principal.kind != KindWindow && (b == nil || b.authorizer == nil) {
		return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "External operations require host authorization."), requestID)
	}
	if b != nil && b.authorizer != nil {
		if err := b.authorizer.Authorize(principal, operation, target.clone()); err != nil {
			return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "The operation is not permitted."), requestID)
		}
	}
	request := Request{id: requestID, operation: operation, target: target, principal: principal, boundary: b}
	return context.WithValue(ctx, requestKey{}, request), nil
}

// PermitsConnection repeats the original boundary admission for one connection of a read or watch.
func (r Request) PermitsConnection(ctx context.Context, provider, connection string) bool {
	return r.PermitsTarget(ctx, Target{Provider: provider, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil})
}

// PermitsTarget repeats the original boundary check without retaining a caller's context or asking a plugin.
// A watch peek may use this only to send the same bare nudge an admitted change would have sent. Full admission
// can still refuse the resource when the caller reads: the nudge grants nothing and discloses no change.
func (r Request) PermitsTarget(ctx context.Context, target Target) bool {
	scope := Scope{principal: r.principal}
	_, err := r.boundary.Admit(scope.Context(ctx), r.operation, target)
	return err == nil
}

// Reauthorize refines an existing reference request with its catalogue-derived
// query scope. It never issues a new identity, changes the bound resource, or
// treats an earlier allow decision as permission for the refined scope.
func (b *Boundary) Reauthorize(ctx context.Context, target Target) (context.Context, error) {
	request, ok := FromContext(ctx)
	if !ok || request.id == "" || request.operation == "" || request.boundary != b || !request.OwnedBy(ctx) {
		return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "An existing host-issued invocation is required."), "")
	}
	if err := ctx.Err(); err != nil {
		return ctx, apperror.ForResource(err, request.id)
	}
	current := request.target
	if current.Provider == "" || current.ResourceType == "" || current.Object == "" ||
		target.Provider != current.Provider || target.Connection != current.Connection ||
		target.ResourceType != current.ResourceType || target.Object != current.Object || target.Action != current.Action {
		return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "An invocation cannot be retargeted."), request.id)
	}
	for key, value := range current.Scope {
		if refined, present := target.Scope[key]; !present || refined != value {
			return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "An invocation cannot change its bound scope."), request.id)
		}
	}
	for key := range target.Scope {
		if _, present := current.Scope[key]; !present && key != "query-scope" {
			return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "Only a derived query scope may refine an invocation."), request.id)
		}
	}
	target = target.clone()
	if b != nil && b.authorizer != nil {
		if err := b.authorizer.Authorize(request.principal, request.operation, target.clone()); err != nil {
			return ctx, apperror.ForResource(apperror.Forbidden("Access denied", "The operation is not permitted."), request.id)
		}
	}
	request.target = target
	return context.WithValue(ctx, requestKey{}, request), nil
}
