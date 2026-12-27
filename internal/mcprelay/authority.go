package mcprelay

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var (
	errAuthority     = errors.New("external invocation is no longer permitted")
	errResultRetired = errors.New("external invocation result was retired")
)

const toolCallOperation = "tools.call"

// accessAuthorizationsPerPreflight is what one preflight allows: the admission of the question, and the one recheck that the hub
// makes of it when the provider has answered. Authorize is not told which admission it is asked for, so the preflight allows no more.
const accessAuthorizationsPerPreflight = 2

// hubActionOperation is the operation the hub admits a run of a connection or plugin action under. The call of an action
// tool the relay builds from the hub's catalog (agent_actions.go) is bound to it and to the exact target the hub admits.
const hubActionOperation = "resource.Action"

type authorityContextKey struct{}
type authorityCall struct {
	principal               invocation.Principal
	ctx                     context.Context
	cancel                  context.CancelFunc
	credential, session, id string
	epoch, policy, catalog  uint64
	tool                    ToolInfo
	resolved                *ToolInfo
	connection              string
	arguments               []byte
	operation               string
	target                  invocation.Target
	incarnation             string
	// createdAt is when the object with that incarnation was made, where that is known.
	createdAt         *time.Time
	bound, dispatched bool
	confirm, approved bool
	// begun says that the write of the call began: it was allowed then, and a rule saved later that asks no longer ends it.
	begun bool
	// accessPreflighted is set when the call's one provider access preflight began; accessOpen only while the relay asks it.
	accessPreflighted, accessOpen bool
	accessAuthorizations          int
	config                        Config
	delegation                    *invocation.Delegation
	// delegated says the call has registered its delegation. It is never cleared: the retirement of a grant does not let the same
	// admitted call hold another.
	delegated          bool
	sessionLifetime    context.Context
	generationLifetime context.Context
	// asking says that a person is asked about a change of one known object. The end of its plugin does not end the call then: the yes is held to
	// the object and to the definition that it was given for (Relay.settle).
	asking bool
	// pinned are the lifetimes of what the person was asked about besides the tool's own generation: the plugin instance that runs the
	// action and the owner's connection it borrows. The call ends when any of them does.
	pinned []context.Context
	// insisted says that a person is asked about the change, whatever the rules let run (Insist).
	insisted bool
	// owed says that the question about its group was left out, so that the change is asked about whatever the policy says of it.
	owed bool
	// caller ends when the agent no longer waits for the answer; nil for a call that no handler of a tool made.
	caller context.Context
	// read is set for a bound read of a provider's content (bound_read.go), which has no tool.
	read *readBinding
	// native holds only the distinct routes the native boundary admitted.
	native []access.Key
	// entry is the id of the catalog entry that the call is of; empty for a direct call.
	entry string
}

// Authority owns the relay's credential epoch and immutable call observations.
// A shared bearer proves possession of one credential, not a client name or a
// distinct person. Consent uses a host-issued scope for the SDK server session;
// clients sharing the bearer still share its policy and can use each other's
// session identifiers. Session IDs are ownership labels, not second credentials.
// Retirement invalidates every credential and session scope.
//
// Policy updates and dispatch admission linearize under mu. An update that no
// longer allows a call ends it: one that wins admission prevents dispatch, and
// one after admission cancels accepted work and fences its result; native side
// effects already started cannot be undone. A change that the update still allows
// goes on; one that began, or that a person said yes to, also where it now asks
// (carryLocked).
// No authority lock is held across a provider call or native resource lock.
//
// The authority is the port that says which connections the session of an agent may read ([access.AgentPolicy], see [Authority.Reads]). The access policy asks it for each connection of a
// call, holding no lock of its own, so mu is a leaf for that question: nothing that holds it calls the access policy or the hub, and it is held for map lookups and a few comparisons.
type Authority struct {
	mu                     sync.Mutex
	cfg                    Config
	credential             string
	epoch, policy, catalog uint64
	// views counts the views of the connections that changed what a bound read answers with no new revision of the policy.
	views    uint64
	tools    []ToolInfo
	calls    map[string]*authorityCall
	audit    func(AuditEvent)
	sessions map[*mcp.ServerSession]*authoritySession
	// sessionIDs holds the same sessions by the id the host issued them, which is what an agent's principal names as its session ([access.AgentPolicy]). A session is in it from the first
	// call it makes until the SDK says that it ended, as it is in sessions.
	sessionIDs map[string]*authoritySession
	observers  map[access.AgentObserver]struct{}
	// rightsChanged is told that the policy changed, or that every credential ended (startFor). It is called with no lock held.
	rightsChanged func()
	// sessionEnd is told that a session ended, once for each (see [Authority.OnSessionEnd]).
	sessionEnd func(session string)
}

func NewAuthority() *Authority {
	return &Authority{cfg: DefaultConfig("unconfigured"), credential: uuid.NewString(), calls: map[string]*authorityCall{}}
}

// Authenticate is called only after the listener has checked the bearer.
// Neither MCP client information nor tool arguments are used as identity.
func (a *Authority) Authenticate(ctx context.Context) context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	session := uuid.NewString()
	scope := invocation.ForAgent(session)
	callCtx, cancel := context.WithCancel(scope.Context(ctx))
	c := &authorityCall{principal: scope.Principal(), ctx: callCtx, cancel: cancel,
		credential: a.credential, session: session, id: uuid.NewString(), epoch: a.epoch}
	a.calls[c.principal.Owner()] = c
	context.AfterFunc(callCtx, func() { a.forget(c) })
	return context.WithValue(callCtx, authorityContextKey{}, c)
}

func (a *Authority) forget(c *authorityCall) {
	a.mu.Lock()
	if a.calls[c.principal.Owner()] == c {
		delete(a.calls, c.principal.Owner())
	}
	a.mu.Unlock()
}

func (a *Authority) retireLocked() []string {
	a.epoch++
	a.credential = uuid.NewString()
	for _, c := range a.calls {
		c.cancel()
	}
	var ended []string
	for _, session := range a.sessions {
		if len(a.observers) != 0 && session.ctx.Err() == nil {
			ended = append(ended, session.id)
		}
		session.cancel()
	}
	a.calls = map[string]*authorityCall{}
	return ended
}

// OnRightsChanged has changed called after each change of the policy, and after the end of every credential.
func (a *Authority) OnRightsChanged(changed func()) {
	a.mu.Lock()
	a.rightsChanged = changed
	a.mu.Unlock()
}

// Retire revokes listener, credential and all outstanding consent ownership.
func (a *Authority) Retire() {
	a.mu.Lock()
	ended, tell := a.retireLocked(), a.rightsChanged
	a.unlockAndNotify(ended)
	if tell != nil {
		tell()
	}
}

func (a *Authority) UpdatePolicy(cfg Config) {
	a.mu.Lock()
	if reflect.DeepEqual(a.cfg, cfg) {
		a.mu.Unlock()
		return
	}
	a.policy++
	var changed []string
	if a.cfg.Token != cfg.Token || a.cfg.Port != cfg.Port || a.cfg.Enabled != cfg.Enabled {
		changed = a.retireLocked()
	} else if len(a.observers) != 0 && !sameGraphAccess(a.cfg, cfg) {
		changed = []string{""}
	}
	a.cfg = cfg.clone()
	for _, c := range a.calls {
		if c.bound {
			a.carryLocked(c)
		}
	}
	tell := a.rightsChanged
	a.unlockAndNotify(changed)
	if tell != nil {
		tell()
	}
}

// standing says whether tools stay on for the connection, under the policy in force whenever it is asked, and the credential of now.
func (a *Authority) standing(plugin, connection string, tools []ToolInfo) func() bool {
	a.mu.Lock()
	epoch := a.epoch
	a.mu.Unlock()
	return func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.epoch == epoch && a.cfg.Enabled && !slices.ContainsFunc(tools, func(tool ToolInfo) bool {
			return !a.cfg.ConnectionEnabled(plugin, connection, tool)
		})
	}
}

// carryLocked holds a change that the policy now in force still allows to that policy, and ends every other bound call. A
// change that has not begun, has no yes and is now to be asked about is not allowed: it would run unasked.
// A read is ended: its reply is of the policy that admitted it, and it changes nothing when it is asked again. Only the
// reply of a grouped read of one connection is not: the policy says whether it may be read, and whether a person is asked
// first, and no more. It goes on as a change does, so that a rule of something else does not end it. A question that such
// a call only asks for the catalog ([Relay.ask]) is for a reply about several connections, and ends.
func (a *Authority) carryLocked(c *authorityCall) {
	operation := c.tool
	if c.resolved != nil {
		operation = *c.resolved
	}
	ofOneConnection := c.tool.Group != "" && c.connection != "" && len(c.tool.nativeOperations) == 0 && c.ctx.Value(askOnlyKey{}) == nil
	if c.read == nil && (!operation.ReadOnly || ofOneConnection) && (c.begun || c.approved || !a.asksAnewLocked(c, operation)) {
		admitted := c.policy
		c.policy = a.policy
		if a.allowedLocked(c) {
			return
		}
		c.policy = admitted
	}
	c.cancel()
}

// asksAnewLocked says whether the policy now in force asks about a change that was not going to be asked about. A group
// that has not resolved its change is none yet: it takes the policy of now when it does. A read may have nothing to resolve.
func (a *Authority) asksAnewLocked(c *authorityCall, operation ToolInfo) bool {
	return !c.confirm && !c.owed && (c.tool.Group == "" || c.resolved != nil || operation.ReadOnly) &&
		a.cfg.confirmOperation(c.tool.PluginID, c.connection, c.tool, operation)
}

func (a *Authority) UpdateCatalog(tools []ToolInfo) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if sameCatalog(a.tools, tools) {
		return
	}
	a.catalog++
	a.tools = append(a.tools[:0], tools...)
	for _, c := range a.calls {
		if c.bound && !c.asking && !a.allowedLocked(c) {
			c.cancel()
		}
	}
}

func (a *Authority) allowedLocked(c *authorityCall) bool {
	if c.ctx.Err() != nil || c.epoch != a.epoch || !a.cfg.Enabled || a.calls[c.principal.Owner()] != c {
		return false
	}
	// The end of its session ends a call as the agent's own does (caller): what was sent goes on.
	if c.caller == nil && retiredLifetime(c.sessionLifetime) || !c.asking && retiredLifetime(c.generationLifetime) {
		return false
	}
	for _, lifetime := range c.pinned {
		if retiredLifetime(lifetime) {
			return false
		}
	}
	if c.read != nil {
		// A read holds while its session, the epoch and the policy it was admitted under do; the tool catalog does not apply to it.
		return c.policy == a.policy
	}
	if !c.bound {
		return true
	}
	if c.policy != a.policy || c.tool.Status != StatusOK {
		return false
	}
	found := false
	for _, t := range a.tools {
		if sameTool(t, c.tool) {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	if c.connection != "" {
		return a.cfg.ConnectionEnabled(c.tool.PluginID, c.connection, c.tool)
	}
	return a.cfg.offered(c.tool)
}

// startsLocked says whether what the call asks for may begin: it is still allowed, and its agent still waits for the answer. A yes to a question of an agent that has gone
// starts nothing. What began goes on without its agent.
func (a *Authority) startsLocked(ctx context.Context, c *authorityCall) bool {
	return ctx.Err() == nil && !retiredLifetime(c.caller) && !retiredLifetime(c.sessionLifetime) && a.allowedLocked(c)
}

// begins is [Authority.starts] for the call whose write is about to begin, and marks it (carryLocked).
func (a *Authority) begins(ctx context.Context) bool {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c.begun = c.begun || a.startsLocked(ctx, c)
	return c.begun
}

// starts is startsLocked for the call that ctx was bound for.
func (a *Authority) starts(ctx context.Context) bool {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.startsLocked(ctx, c)
}

// pluginEnded says whether the call ended because the plugin that it runs on did.
func (a *Authority) pluginEnded(ctx context.Context) bool {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return c.epoch == a.epoch && a.cfg.Enabled && c.policy == a.policy && retiredLifetime(c.generationLifetime)
}

// left says whether the call ended because its agent did, and not because the person's rules or the relay changed.
func (a *Authority) left(ctx context.Context) bool {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return c.epoch == a.epoch && a.cfg.Enabled && retiredLifetime(c.caller)
}

func retiredLifetime(lifetime context.Context) bool {
	return lifetime != nil && lifetime.Err() != nil
}

// restartTime is how long a question waits for a plugin that ended.
const restartTime = 30 * time.Second

// watchGenerationLocked ends the call with the provider generation that it runs on, unless a person is asked just then.
func (a *Authority) watchGenerationLocked(lifetime context.Context, c *authorityCall) {
	if lifetime == nil {
		return
	}
	c.generationLifetime = lifetime
	stop := context.AfterFunc(lifetime, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		switch {
		case c.generationLifetime != lifetime:
		case c.asking:
			// Its plugin may be started anew while the person reads. One that stays away has no yes to wait for.
			time.AfterFunc(restartTime, func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				if c.asking && !a.allowedLocked(c) {
					c.cancel()
				}
			})
		default:
			c.cancel()
		}
	})
	context.AfterFunc(c.ctx, func() { stop() })
}

// asks says that a person is asked about what the call resolved to, until adopt. outlives says that the yes may be for a plugin that was started
// anew meanwhile, which only the identity of the object can tell.
func (a *Authority) asks(ctx context.Context, outlives bool) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.resolved == nil || c.approved || !a.startsLocked(ctx, c) {
		return errAuthority
	}
	c.asking = outlives
	return nil
}

// adopt has the call go on with the same change as it is offered after the yes, by the provider generation that offers it then. The caller has
// compared the two definitions (sameChange).
func (a *Authority) adopt(ctx context.Context, tool ToolInfo, target invocation.Target) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok || tool.Resource == nil {
		return errAuthority
	}
	_, lifetime := tool.Resource.Observation.Generation()
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.resolved == nil || !c.approved {
		return errAuthority
	}
	tool.descriptorDigest = c.resolved.descriptorDigest
	c.resolved, c.target = &tool, target
	a.watchGenerationLocked(lifetime, c)
	c.asking = false
	if !a.startsLocked(ctx, c) {
		c.cancel()
		return errAuthority
	}
	return nil
}

// WatchLifetimes ends a bound call when one of the lifetimes ends: a call that waits for the person's answer is bound to the
// instance of what it was asked about, and a replacement of it is no instance that the person agreed to. A nil lifetime is none.
func (a *Authority) WatchLifetimes(ctx context.Context, lifetimes ...context.Context) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return
	}
	for _, lifetime := range lifetimes {
		if lifetime == nil {
			continue
		}
		a.mu.Lock()
		c.pinned = append(c.pinned, lifetime)
		a.mu.Unlock()
		stop := context.AfterFunc(lifetime, c.cancel)
		context.AfterFunc(c.ctx, func() { stop() })
	}
}

// Bind captures arguments and target before consent. Callers must preserve
// the returned context's ownership through consent and native dispatch.
func (a *Authority) Bind(ctx context.Context, tool ToolInfo, connection string, args []byte) (context.Context, error) {
	parent, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return ctx, errAuthority
	}
	session, ok := ctx.Value(authoritySessionKey{}).(*authoritySession)
	if !ok || session.ctx.Err() != nil {
		return ctx, errAuthority
	}
	target := invocation.Target{Provider: tool.PluginID, Connection: connection, Action: tool.Name}
	operation := toolCallOperation
	if len(tool.nativeOperations) > 0 {
		operation = tool.nativeOperations[0]
	}
	if tool.actionPin != nil {
		operation = hubActionOperation
	}
	if tool.BuiltIn {
		operation = "resource.ListConnections"
		target = invocation.Target{Provider: tool.PluginID}
	}
	var incarnation string
	if tool.Resource != nil {
		decoded, readTarget, err := tool.Resource.arguments(args)
		if err != nil {
			a.refuseTool(ctx, tool)
			return ctx, err
		}
		target = tool.Resource.invocationTarget(decoded, readTarget)
		incarnation = decoded.incarnation()
		operation = tool.Resource.Operation
		if connection != "" && connection != target.Connection {
			a.refuseTool(ctx, tool)
			return ctx, errAuthority
		}
		connection = target.Connection
	}
	if tool.Resource == nil && tool.Scope == ScopeConnection && connection == "" {
		a.refuseTool(ctx, tool)
		return ctx, errAuthority
	}
	a.mu.Lock()
	if !a.allowedLocked(parent) || session.epoch != a.epoch || session.ctx.Err() != nil {
		a.mu.Unlock()
		a.Record(ctx, "admission-denied")
		return ctx, errAuthority
	}
	scope := invocation.ForAgent(session.id)
	callCtx, cancel := context.WithCancel(scope.Context(ctx))
	c := &authorityCall{principal: scope.Principal(), ctx: callCtx, cancel: cancel,
		credential: parent.credential, session: session.id, id: uuid.NewString(), epoch: a.epoch,
		policy: a.policy, catalog: a.catalog, tool: tool, connection: connection,
		arguments: append([]byte(nil), args...), operation: operation, target: target, incarnation: incarnation, bound: true,
		entry: parent.entry}
	c.caller, _ = ctx.Value(callerKey{}).(context.Context)
	c.confirm = actions.HasRunOrigin(ctx) || a.cfg.Confirm(tool.PluginID, connection, tool)
	// Authority replaces its document on update; the captured maps remain
	// immutable and share the exact revision used to bind consent.
	c.config = a.cfg
	c.target.Scope = maps.Clone(target.Scope)
	c.sessionLifetime = session.ctx
	if tool.Resource != nil {
		_, lifetime := tool.Resource.Observation.Generation()
		a.watchGenerationLocked(lifetime, c)
	}
	a.calls[c.principal.Owner()] = c
	if !a.allowedLocked(c) {
		delete(a.calls, c.principal.Owner())
		cancel()
		a.mu.Unlock()
		a.Record(context.WithValue(callCtx, authorityContextKey{}, c), "admission-denied")
		return ctx, errAuthority
	}
	context.AfterFunc(callCtx, func() { a.forget(c) })
	boundCtx := context.WithValue(callCtx, authorityContextKey{}, c)
	a.mu.Unlock()
	a.Record(boundCtx, auditAdmitted)
	return boundCtx, nil
}

// resolveResourceGroup binds the operation a grouped resource call resolved
// to to the already admitted call. The catalog observation on the resource
// binding fences provider generations.
func (a *Authority) resolveResourceGroup(ctx context.Context, tool ToolInfo, raw []byte) (resourceInvocation, bool, error) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok || tool.Resource == nil {
		return resourceInvocation{}, false, errAuthority
	}
	args, readTarget, err := tool.Resource.arguments(raw)
	if err != nil {
		return resourceInvocation{}, false, err
	}
	target := tool.Resource.invocationTarget(args, readTarget)
	if descriptor := tool.Resource.ActionDescriptor; descriptor != nil {
		tool.descriptorDigest, err = sdkaction.DescriptorDigest(*descriptor)
		if err != nil {
			return resourceInvocation{}, false, err
		}
	}
	_, lifetime := tool.Resource.Observation.Generation()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.dispatched || c.tool.Group == "" || c.resolved != nil ||
		ctx.Err() != nil || !a.allowedLocked(c) || retiredLifetime(lifetime) ||
		tool.Status != StatusOK || tool.PluginID != c.tool.PluginID ||
		target.Provider != c.tool.PluginID || target.Connection != c.connection {
		return resourceInvocation{}, false, errAuthority
	}
	c.resolved = &tool
	c.operation = tool.Resource.Operation
	c.target = target
	c.incarnation = args.incarnation()
	c.arguments = append([]byte(nil), raw...)
	c.confirm = actions.HasRunOrigin(ctx) || c.insisted && !tool.ReadOnly || c.owed || a.cfg.confirmOperation(c.tool.PluginID, c.connection, c.tool, tool)
	c.approved = false
	a.watchGenerationLocked(lifetime, c)
	return resourceInvocation{args: args, target: readTarget, observed: nil, held: false, tool: tool, again: nil}, c.confirm, nil
}

// beginAccessPreflight opens the one window in which the relay may ask the provider about the action this call resolved, before the person
// is asked. It is bound to the resolved descriptor's id and the target's incarnation, it opens once for a call, and the function it returns
// closes it: the same principal cannot ask again during or after dispatch.
func (a *Authority) beginAccessPreflight(ctx context.Context, request resourcev2.ActionRequest) (func(), error) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return nil, errAuthority
	}
	incarnation := ""
	if request.Reference.Incarnation != nil {
		incarnation = *request.Reference.Incarnation
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	resolved := c.resolved
	if !c.dispatched || resolved == nil || resolved.Resource == nil || resolved.Resource.ActionDescriptor == nil || c.accessPreflighted ||
		ctx.Err() != nil || !a.allowedLocked(c) || request.ExpectedDescriptor == nil ||
		request.ExpectedDescriptor.ID != resolved.Resource.ActionDescriptor.ID || request.Action != request.ExpectedDescriptor.ID ||
		request.Action != c.target.Action || incarnation != c.incarnation {
		return nil, errAuthority
	}
	c.accessPreflighted, c.accessOpen = true, true
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		c.accessOpen = false
	}, nil
}

// pin has the question of the call say which object the host observed, and when that was made. An empty incarnation says that it does not know.
func (a *Authority) pin(ctx context.Context, incarnation string, createdAt *time.Time) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.dispatched || c.resolved == nil || c.approved {
		return errAuthority
	}
	c.incarnation, c.createdAt = incarnation, createdAt
	return nil
}

func (a *Authority) approveResolvedResource(ctx context.Context) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !c.dispatched || c.resolved == nil || c.approved || !a.startsLocked(ctx, c) {
		return errAuthority
	}
	c.approved = true
	return nil
}

func (a *Authority) verifyResolvedResource(ctx context.Context) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.resolved == nil || (c.confirm && !c.approved) || !a.startsLocked(ctx, c) {
		return errAuthority
	}
	return nil
}

// Dispatch admits once, then fences cancellation and retirement before returning
// any result. The callback must use its supplied context, never a UI/host scope.
// Completion cancels the bound context to release ownership. Callers must use
// the returned error, not that context's post-completion Err, to classify native
// failure; only the original transport context can establish caller cancellation.
// The relay audits the terminal operation separately from authority retirement.
func (a *Authority) Dispatch(ctx context.Context, fn func(context.Context) error) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	if !c.bound || c.dispatched || (c.confirm && !c.approved) || !a.startsLocked(ctx, c) {
		a.mu.Unlock()
		a.Record(ctx, "dispatch-denied")
		return errAuthority
	}
	c.dispatched = true
	a.mu.Unlock()
	a.Record(ctx, "dispatched")
	err := fn(ctx)
	a.mu.Lock()
	valid := ctx.Err() == nil && a.allowedLocked(c)
	delete(a.calls, c.principal.Owner())
	a.mu.Unlock()
	c.cancel()
	if !valid {
		a.Record(ctx, "result-retired")
		// A pre-dispatch refusal has no result to fence.
		var refused consentError
		if errors.As(err, &refused) {
			return err
		}
		return errResultRetired
	}
	return err
}

// RegisterDelegation binds one host-issued grant to the dispatched principal.
func (a *Authority) RegisterDelegation(ctx context.Context, grant invocation.Delegation) (func(), error) {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return nil, errAuthority
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) || request.Principal() != c.principal ||
		request.Operation() != c.operation || !reflect.DeepEqual(request.Target(), c.target) {
		return nil, errAuthority
	}
	a.mu.Lock()
	// A read hint can restrict an existing grant, never create one.
	if !a.allowedLocked(c) || !c.dispatched || c.delegation != nil || c.delegated ||
		c.tool.PluginID != grant.Consumer || c.tool.ConnectionOwner == "" ||
		c.tool.ConnectionOwner != grant.Owner || c.connection != grant.Connection ||
		(c.tool.ReadOnly && !grant.ReadOnly) {
		a.mu.Unlock()
		return nil, errAuthority
	}
	retained := grant
	c.delegation = &retained
	c.delegated = true
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		if c.delegation == &retained {
			c.delegation = nil
		}
		a.mu.Unlock()
	}, nil
}

func unfilteredLocalPrincipal(p invocation.Principal) bool {
	return p.Kind() == invocation.KindHost || p.Kind() == invocation.KindWindow
}

// Unconditional certifies the branch of Authorize that admits a principal whatever it asks.
func (*Authority) Unconditional(p invocation.Principal) bool {
	return unfilteredLocalPrincipal(p)
}

// CoversResourceGets describes the same unconditional local policy branch as
// Authorize. It certifies no plugin, connection credential or backend rights.
func (*Authority) CoversResourceGets(p invocation.Principal, _ invocation.Target) bool {
	return unfilteredLocalPrincipal(p)
}

// CoversGraphPopulation certifies only the unconditional local branch and native graph tools, whose
// authorization is by connection. An object-specific grant must never certify an aggregate.
func (a *Authority) CoversGraphPopulation(p invocation.Principal, operation string, target invocation.Target) bool {
	if unfilteredLocalPrincipal(p) {
		return true
	}
	if p.Kind() != invocation.KindAgent || operation == "" {
		return false
	}
	a.mu.Lock()
	c := a.calls[p.Owner()]
	native := c != nil && c.bound && c.dispatched && slices.Contains(c.tool.nativeOperations, operation)
	a.mu.Unlock()
	// Authorize checks the live grant under the lock again and records the connection for revocation.
	return native && a.Authorize(p, operation, target) == nil
}

// Authorize is the single native invocation authorizer. Relay policy is checked
// here against the actual operation and target, not against an MCP tool hint.
// The calls of an automation are the grant's to say, not the relay's, and so are
// the calls of a plugin's backend: it reads the graph of its own plugin through
// the operations that [access.PluginOperations] lists, and nothing else.
func (a *Authority) Authorize(p invocation.Principal, operation string, target invocation.Target) error {
	if unfilteredLocalPrincipal(p) {
		return nil
	}
	if p.Kind() == invocation.KindAutomation {
		return access.AuthorizeAutomation(p, operation, target)
	}
	if p.Kind() == invocation.KindPlugin {
		return access.AuthorizePlugin(p, operation, target)
	}
	if p.Kind() != invocation.KindAgent {
		return errAuthority
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.calls[p.Owner()]
	if c == nil || c.principal != p || !a.allowedLocked(c) {
		return errAuthority
	}
	if c.read != nil {
		// A provider reads host stores as the host and the graph through the hub; the agent's own authority admits nothing for it.
		// A description is admitted for the reads of the one live catalog that it is built from (authority_describe.go).
		if c.read.describes.admits(operation, target) {
			return nil
		}
		return errAuthority
	}
	if !c.bound {
		switch operation {
		case "resource.ListConnections":
			if a.cfg.PluginOn(target.Provider) {
				return nil
			}
		case "resource.GetConnection":
			if a.cfg.PluginOn(target.Provider) && a.cfg.ConnectionAccess(target.Provider, target.Connection) {
				return nil
			}
		}
		return errAuthority
	}
	if c.dispatched && c.tool.Group != "" && c.resolved == nil {
		if liveCatalogRead(c.tool.PluginID, c.connection, operation, target) {
			return nil
		}
		return errAuthority
	}
	// The provider's advisory answer about exactly the action this call resolved may be asked before the person is: it
	// changes nothing, and a denial then spares the person a question for what the provider says cannot be done.
	if c.dispatched && c.accessOpen && c.accessAuthorizations < accessAuthorizationsPerPreflight && c.resolved != nil &&
		operation == actions.ProviderAccessOperation && c.operation == opResourceAction &&
		reflect.DeepEqual(target, actions.ProviderAccessTarget(c.target, c.incarnation)) {
		c.accessAuthorizations++
		return nil
	}
	if c.resolved != nil && c.confirm && !c.approved {
		return errAuthority
	}
	if c.dispatched && actions.DelegatedResourceAllowed(c.delegation, operation, target) {
		return nil
	}
	if len(c.tool.nativeOperations) > 0 {
		if !c.dispatched || !slices.Contains(c.tool.nativeOperations, operation) {
			return errAuthority
		}
		if target.Provider == "" && target.Connection == "" {
			return nil // The service expands this through the session's reach.
		}
		if target.Provider == "" || target.Connection == "" || !a.connectionReadableLocked(target.Provider, target.Connection) {
			return errAuthority
		}
		key := access.Key{Plugin: target.Provider, Connection: target.Connection}
		if !slices.Contains(c.native, key) {
			c.native = append(c.native, key)
		}
		return nil
	}
	// Health reads the bound object before assessing it; the Get stays exact.
	if !c.dispatched || (operation != c.operation && (c.operation != opGetHealth || operation != opGet)) {
		return errAuthority
	}
	// The native boundary alone derives query-scope after validating an exact
	// reference. It may add that scope, never change the bound address or route.
	if c.target.Object != "" && c.target.Scope["query-scope"] == "" {
		target.Scope = maps.Clone(target.Scope)
		delete(target.Scope, "query-scope")
	}
	if !reflect.DeepEqual(target, c.target) {
		return errAuthority
	}
	return nil
}
