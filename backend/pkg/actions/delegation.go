package actions

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A connection action whose descriptor names a ConnectionOwner runs on a connection that the plugin borrows from the owner.
// The host plans such an action with no token, as the SDK allows, and mints the grant for one call only after the question
// that its caller was asked for that exact call. The plugin's handler never holds the token: the SDK binds it to the call
// and clears it first. The hub runs the action for an agent's call, which the relay asked, and for a person's press in a
// window, which the hub asks itself (see admitScopedKind and Borrowing), and for no other caller.
//
// The token is a bearer credential. The messages that carry it are protobuf messages, and Go's protobuf prints every byte
// of them (it ignores debug_redact): never format, log, trace or wrap one of the request messages in an error. The host
// holds the token only in resourcev2.DelegationToken, which prints a fixed text.

// Delegator mints the grant that lets consumer run descriptor on connection, a connection of descriptor.ConnectionOwner. It
// answers an opaque token and the function that retires it. The hub calls the function as the plugin's call returns, on
// success, on error, on cancellation and on panic, or at shutdown, whichever is first. An error is the delegator's own words
// and is returned as it is. The context is the call's: what the caller pinned of the owner's connection travels in it to the
// delegator, which refuses a grant on any other instance of that connection.
type Delegator func(ctx context.Context, consumer string, descriptor sdkaction.Descriptor, connection string) (token []byte, release func(), err error)

// SetDelegator installs the delegator during native composition, before the hub serves a request.
func (h *Hub) SetDelegator(delegator Delegator) { h.delegator = delegator }

// SetPlanDelegator installs what mints the grant of a plan: one that reads what the action's plugin is lent and writes
// nothing, whatever the action's effect. Without it no action that accepts chosen objects runs.
func (h *Hub) SetPlanDelegator(delegator Delegator) { h.planDelegator = delegator }

// Borrowing is the host's side of a window's run on a borrowed connection. A person presses the item; the hub asks them every time,
// and the grant for the one call is made after their yes, as for an agent.
type Borrowing interface {
	// MayBorrow refuses what no grant of consumer on descriptor.ConnectionOwner allows as the two plugins are now: a write needs
	// the grant of `update`. It reads what the host holds and asks no plugin.
	MayBorrow(consumer string, descriptor sdkaction.Descriptor) error
	// Borrow pins connection, a started connection of descriptor.ConnectionOwner, for one run, before the person is asked.
	// chosen is the object whose facts the host filled parameters with, nil where it filled none. It is refused unless its
	// type is one of the owner's connection that consumer is lent and the host itself holds that object on the connection.
	Borrow(ctx context.Context, consumer string, descriptor sdkaction.Descriptor, connection string, chosen *resourcev2.ResourceReference) (Loan, error)
}

// Loan is one window's run on a borrowed connection, as it was when the person was asked.
type Loan struct {
	// Context carries the pin of the owner's connection (connshare.WithOwnerPin) and ends when that connection, the owner or the
	// sharing does. The grant is made on the pinned instance or not at all.
	Context context.Context
	// PluginName and OwnerName are what the manifests call the plugin that acts and the plugin whose connection it is.
	PluginName, OwnerName string
	// ChosenKind is what the owner calls the type of the chosen object, empty where nothing was chosen.
	ChosenKind string
	// Reach is [access.Borrowed.Reach] of this run, as the owner writes each name.
	Reach []string
	// Check refuses a loan whose grant ended, or whose chosen object is gone or replaced. It is asked again as the grant for the
	// call is made.
	Check func() error
	// Object refuses an address of the owner's connection whose type is not lent for what the action does, as the manifests
	// are now, and answers what the owner calls the type.
	Object func(resourcev2.ResourceAddress) (string, error)
}

// SetBorrowing installs what lends a window's run during native composition, before the hub serves a request. Without it no
// window runs an action that borrows a connection.
func (h *Hub) SetBorrowing(borrowing Borrowing) { h.borrowing = borrowing }

type loanKey struct{}

// lentRun is what a window's run keeps of its loan: the check of it, the two plugins as the question names them, and the owner
// and its connection as the record does. It travels in the run's context, which every lane keeps as far as the call.
type lentRun struct {
	check   func() error
	object  func(resourcev2.ResourceAddress) (string, error)
	plugins access.Borrowed
	record  recordedOwner
	// kind is what the question calls the chosen object, empty where the host filled nothing.
	kind string
}

func loanOf(ctx context.Context) *lentRun {
	lent, _ := ctx.Value(loanKey{}).(*lentRun)
	return lent
}

func (h *Hub) mayBorrow(consumer string, descriptor sdkaction.Descriptor) error {
	if h.borrowing == nil {
		return resourcev2.DelegationNotActive()
	}
	return h.borrowing.MayBorrow(consumer, descriptor)
}

// borrow takes the loan of a window's run, before anything is asked, recorded or dispatched.
func (h *Hub) borrow(ctx context.Context, consumer string, descriptor sdkaction.Descriptor, connection string) (context.Context, error) {
	if h.borrowing == nil {
		return ctx, resourcev2.DelegationNotActive()
	}
	var reference *resourcev2.ResourceReference
	if chosen := chosenOf(ctx); chosen != nil {
		reference = &chosen.Reference
	}
	// Its owner would say only that the connection is not started.
	if host, ok := h.host.(interface{ ConnectionMoved(string, string) error }); ok {
		if err := host.ConnectionMoved(descriptor.ConnectionOwner, connection); err != nil {
			return ctx, err
		}
	}
	loan, err := h.borrowing.Borrow(ctx, consumer, descriptor, connection, reference)
	if err != nil {
		return ctx, err
	}
	called := h.connectionName(descriptor.ConnectionOwner, connection)
	var reach []string
	for _, name := range loan.Reach {
		if said := consentText(name, subjectLabelRunes); said != "" {
			reach = append(reach, said)
		}
	}
	return context.WithValue(loan.Context, loanKey{}, &lentRun{
		check: loan.Check, object: loan.Object, record: recordedOwner{owner: descriptor.ConnectionOwner, connectionID: connection, connection: called},
		kind: consentText(loan.ChosenKind, subjectLabelRunes),
		plugins: access.Borrowed{
			Asks: consentText(loan.PluginName, subjectLabelRunes), AsksID: consumer,
			Owner: consentText(loan.OwnerName, subjectLabelRunes), OwnerID: descriptor.ConnectionOwner, Object: nil, Given: nil, Reach: reach,
		},
	}), nil
}

// connectionName is what the host's list calls a connection, empty where it has no name for it.
func (h *Hub) connectionName(plugin, connection string) string {
	if names, ok := h.host.(interface{ ConsentConnectionName(string, string) string }); ok {
		return names.ConsentConnectionName(plugin, connection)
	}
	return ""
}

// givenTimestampKind is the kind of a value that names an instant.
const givenTimestampKind = "timestamp"

// givenParameters is what a borrowed run was given as its question lists it: text as it is, everything else as JSON.
func givenParameters(input resourcev2.Value) ([]access.Given, error) {
	values := input.Map
	switch input.Kind {
	case "map":
	case valueKindNull:
		return nil, nil
	default:
		values = map[string]resourcev2.Value{mcpInputArgument: input}
	}
	var given []access.Given
	for _, name := range slices.Sorted(maps.Keys(values)) {
		text, err := parameterText(values[name])
		if err != nil {
			return nil, err
		}
		given = append(given, access.Given{Name: name, Value: text, Filled: false, Default: false, Label: "", Unset: false})
	}
	return given, nil
}

// parameterText is a parameter's value as a question says it: a text as it is, and anything else as JSON writes it.
func parameterText(value resourcev2.Value) (string, error) {
	if value.Kind == applyStringKind && value.String != "" {
		return value.String, nil
	}
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(plainValue(value)); err != nil {
		return "", resourcev2.NewError("INVALID_REQUEST", "The action arguments cannot be confirmed.")
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

// plainValue is a value without its tags, as JSON writes it. An integer keeps all its digits.
func plainValue(value resourcev2.Value) any {
	switch value.Kind {
	case applyBoolKind:
		return value.Bool
	case applyStringKind:
		return value.String
	case applyIntKind:
		return json.Number(value.Int)
	case applyUintKind:
		return json.Number(value.Uint)
	case applyDoubleKind:
		return value.Double
	case givenTimestampKind:
		return value.Timestamp
	case applyListKind:
		list := make([]any, len(value.List))
		for i := range value.List {
			list[i] = plainValue(value.List[i])
		}
		return list
	case "map":
		entries := make(map[string]any, len(value.Map))
		for name, entry := range value.Map {
			entries[name] = plainValue(entry)
		}
		return entries
	default:
		return nil
	}
}

// agentCall says that the admitted caller is an agent, which the relay asked before the call reached the hub.
func agentCall(ctx context.Context) bool {
	request, ok := invocation.FromContext(ctx)
	return ok && request.OwnedBy(ctx) && request.Principal().Kind() == invocation.KindAgent
}

type borrowedRouteKey struct{}

// WithBorrowedRoute marks a context for a call whose route is a connection of another plugin, which the plugin borrows. No
// catalog of the plugin holds that connection, so the registry reads the plugin's actions without one, as it does for a
// plugin action. Only an action whose descriptor names a ConnectionOwner runs under the mark, and only that action runs
// without it: the hub refuses the other pairing, so the mark widens nothing.
func WithBorrowedRoute(ctx context.Context) context.Context {
	return context.WithValue(ctx, borrowedRouteKey{}, true)
}

func borrowedRoute(ctx context.Context) bool {
	marked, _ := ctx.Value(borrowedRouteKey{}).(bool)
	return marked
}

// catalogless says that the route has no catalog of the plugin to read: no connection (a plugin action) or a borrowed one.
func catalogless(ctx context.Context, route resourcev2.AccessRoute) bool {
	return route.Connection == "" || borrowedRoute(ctx)
}

// ObserveAgentActions lists the connection actions of a route, or the plugin actions when the route names no connection, that
// their plugin opted in to agents. This is the whole of what the MCP relay offers of these two scopes, and it is read by the
// host's own call: what an agent may then run is the relay's decision and the hub's (admitScopedKind). The actions that borrow
// a connection are listed here and in no other list.
func (h *Hub) ObserveAgentActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, ActionObservation, error) {
	list, observation, err := h.listBorrowing(ctx, pluginID, route)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	eligible := list[:0:0]
	for i := range list {
		// One that borrows and could reach nothing by the two manifests is not offered. An owner that does not run hides nothing: its actions stay listed.
		// A plan is asked of a person about objects they chose: an agent is offered none.
		if list[i].Accepts == nil && MCPConnectionActionEligible(&list[i]) && (!borrows(&list[i]) || h.borrowing == nil || resourcev2.ErrorCode(h.borrowing.MayBorrow(pluginID, list[i])) != "GRANT_DENIED") {
			eligible = append(eligible, list[i])
		}
	}
	return eligible, observation, nil
}

// liveGrants are the grants that the hub sent with a plugin's call and that are not retired yet. Shutdown closes the set: a grant
// that would be sent after it began is retired instead, and every grant in the set is retired by shutdown itself. The lock is held
// only to add, remove or close, never across a plugin's call or the delegator.
type liveGrants struct {
	mu     sync.Mutex
	closed bool
	live   map[*func()]struct{}
}

// publish adds the retirement of a grant to the set, unless shutdown began (closed is checked with the hub's lifetime under the
// lock, so a grant either is in the set before shutdown takes it, or is refused). It answers the retirement, which runs once.
func (g *liveGrants) publish(lifetime context.Context, release func()) (func(), bool) {
	retire := sync.OnceFunc(release)
	g.mu.Lock()
	if g.closed || lifetime.Err() != nil {
		g.mu.Unlock()
		return retire, false
	}
	if g.live == nil {
		g.live = map[*func()]struct{}{}
	}
	key := &retire
	g.live[key] = struct{}{}
	g.mu.Unlock()
	// The grant leaves the set only once its release ran: a shutdown that begins meanwhile finds it and waits on the same release.
	return func() {
		retire()
		g.mu.Lock()
		delete(g.live, key)
		g.mu.Unlock()
	}, true
}

// close refuses every later grant and retires every live one.
func (g *liveGrants) close() {
	g.mu.Lock()
	g.closed = true
	live := g.live
	g.live = nil
	g.mu.Unlock()
	for retire := range live {
		(*retire)()
	}
}

// borrows says that the descriptor names another plugin's connection.
func borrows(d *sdkaction.Descriptor) bool { return d != nil && d.ConnectionOwner != "" }

// admitBorrowingDescriptor holds the declaration of an action that borrows a connection to what the host runs. The SDK
// already refuses an owner outside the connection scope and an owner with a stream or a preview. The provider arm asks for
// the person's own credential with no delegation, so it cannot stand beside an owner.
func admitBorrowingDescriptor(d *sdkaction.Descriptor) error {
	if borrows(d) && d.Availability != nil && d.Availability.Provider != nil {
		return resourcev2.NewError("INVALID_REQUEST", "A provider advertised an action that borrows another plugin's connection and asks the provider for access.")
	}
	return nil
}

// CannotRunActions is what a caller is told of an action of a plugin that did not state prepared dispatch.
const CannotRunActions = "This plugin cannot run actions with this version of Omniview. Update the plugin."

// ErrCannotRunActions refuses such an action.
var ErrCannotRunActions = resourcev2.NewError("UNSUPPORTED", CannotRunActions)

// canRun says that the plugin can run an action of the lane: it has the prepared method of that lane and stated prepared
// dispatch, which is how it says that it verifies the descriptor's pin.
func canRun(provider any, features actionFeatures, streaming bool) bool {
	return features.prepared && supportsActionLane(provider, streaming)
}

// runnable drops, in place, the actions that the plugin cannot run, so that nobody is offered one that would be refused.
func runnable(list []sdkaction.Descriptor, provider any, features actionFeatures) []sdkaction.Descriptor {
	return slices.DeleteFunc(list, func(d sdkaction.Descriptor) bool { return !canRun(provider, features, d.Streaming) })
}

// withoutBorrowing drops the actions that borrow a connection. Only the lane that delegates lists them: a window, the host
// and an automation do not run them, so what they are shown is what they can run.
func withoutBorrowing(list []sdkaction.Descriptor) []sdkaction.Descriptor {
	if !slices.ContainsFunc(list, func(d sdkaction.Descriptor) bool { return borrows(&d) }) {
		return list
	}
	kept := make([]sdkaction.Descriptor, 0, len(list))
	for i := range list {
		if !borrows(&list[i]) {
			kept = append(kept, list[i])
		}
	}
	return kept
}

// callDelegated runs an action that borrows a connection. It runs after the person's question for this call was answered and the
// call was committed. The dispatch span starts before the grant is made and ends after it is retired, so that nothing a span
// processor runs can see a live grant. The call ends with the hub (ShutdownActions). It answers whether the plugin was called.
func (h *Hub) callDelegated(ctx context.Context, plugin string, a preparedAction, prepared preparedActioner, onDispatch func()) (resourcev2.Value, bool, error) {
	if h.delegator == nil {
		return resourcev2.Value{}, false, resourcev2.DelegationNotActive()
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Registered before the check, so that a shutdown after it still ends the call, and one before it is seen by it.
	defer context.AfterFunc(h.consentLifetime, cancel)()
	if err := h.consentLifetime.Err(); err != nil {
		return resourcev2.Value{}, false, unavailableAction()
	}
	callCtx, span := startActionStage(callCtx, actionDispatchSpan)
	var err error
	defer func() { endActionStage(span, err) }()
	var value resourcev2.Value
	var called bool
	value, called, err = h.callGranted(callCtx, plugin, a, prepared, onDispatch)
	return value, called, err
}

// callGranted is the whole life of a grant: made immediately before the plugin's one call, sent with it, and retired as that call
// returns, panic included, before anything else runs. It is never held through the end of the dispatch span, the validation of the
// reply, the registry's verification of the source or the terminal record. A grant made once shutdown began is retired unsent, and
// shutdown retires one that was sent.
func (h *Hub) callGranted(ctx context.Context, plugin string, a preparedAction, prepared preparedActioner, onDispatch func()) (resourcev2.Value, bool, error) {
	// The person said yes to this loan some time ago: the grant under it is looked at again as the call's own is made.
	if lent := loanOf(ctx); lent != nil {
		if err := lent.check(); err != nil {
			return resourcev2.Value{}, false, err
		}
	}
	token, release, err := h.delegator(ctx, plugin, *a.Request.ExpectedDescriptor, a.Request.Route.Connection)
	if err != nil {
		return resourcev2.Value{}, false, err
	}
	retire, published := h.grants.publish(h.consentLifetime, release)
	defer retire()
	defer clear(token)
	if !published {
		return resourcev2.Value{}, false, unavailableAction()
	}
	if err = ctx.Err(); err != nil {
		return resourcev2.Value{}, false, err
	}
	a.Request.DelegationToken = token
	onDispatch()
	value, err := prepared.ActionPrepared(ctx, handedRequest(a.Request), a.Type)
	return value, true, err
}
