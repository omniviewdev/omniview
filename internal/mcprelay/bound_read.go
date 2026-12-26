package mcprelay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ReadOperation is what a bound read asks of a provider, as the audit says it.
type ReadOperation string

// The operations of a bound read.
const (
	ResourcesRead      ReadOperation = "resources.read"
	PromptsGet         ReadOperation = "prompts.get"
	CompletionComplete ReadOperation = "completion.complete"
	// ResourcesSubscribe and ResourcesUnsubscribe are the requests to be told when a resource changed, and to stop being told
	// (subscriptions.go). A subscription is admitted as a read of the URI is.
	ResourcesSubscribe   ReadOperation = "resources.subscribe"
	ResourcesUnsubscribe ReadOperation = "resources.unsubscribe"
)

// What a client is told when a read does not complete. They are fixed: no provider's text reaches a client.
const (
	readFailedSentence      = "the read failed"
	readUnavailableSentence = "the content is unavailable"
	readTooLargeSentence    = "the reply is larger than the relay allows"
	readExpiredSentence     = "read authorization expired"
)

// defaultReadTimeout is the longest that a provider has to answer a read, a prompt or a completion before its context is cancelled and
// the client is told that the content is unavailable.
const defaultReadTimeout = 30 * time.Second

var (
	errReplyTooLarge = errors.New("provider reply is larger than the relay allows")
	errReadTimedOut  = errors.New("provider read timed out")
)

// readBinding is what the audit knows of a bound read: its operation and the names that the host registered for what it
// asks. It never holds anything the client chose.
type readBinding struct {
	operation ReadOperation
	// subject is the registered area of a resource or the registered name of a prompt, and "unknown" for anything else.
	subject string
	// plugin is the plugin whose content is read, [ident.HostPlugin] for the host's own, and empty when the read names no entry.
	plugin string
	// describes is the live catalog that a description reads (authority_describe.go); nil for a read of a provider's content.
	describes *describeRoute
}

// BoundRead is what a provider is told of the call it serves: the agent's principal, the operation and the relay's
// policy as it was when the read was admitted. It is made by [Authority.BindRead], and its answers do not change when the
// policy does: the policy cancels the read instead.
type BoundRead struct {
	principal invocation.Principal
	operation ReadOperation
	config    *Config
	reach     *access.Policy
	// policy is the revision that the read was admitted under (see [Authority.policyRevision]).
	policy uint64
}

// A BoundRead is the gate of what the person has open.
var _ agentcontext.Gate = (*BoundRead)(nil)

// Principal is the agent of the call, for a read of the graph through its hub.
func (b BoundRead) Principal() invocation.Principal { return b.principal }

// Operation is what the call asks.
func (b BoundRead) Operation() ReadOperation { return b.operation }

// Sees says whether an agent may be told of a connection: the plugin is switched on and the connection is allowed. It is
// the relay's rule for naming a connection, read from the policy the call was admitted under. It does not look at the switch of the
// plugin's agent content, which decides what the plugin offers agents ([BoundRead.PluginContent]) and not which connections an agent may
// be told of.
func (b BoundRead) Sees(plugin, connection string) bool {
	return b.config != nil && b.config.PluginOn(plugin) && b.config.ConnectionAccess(plugin, connection)
}

// PluginOn says whether the plugin is switched on for agents, in the policy the call was admitted under.
func (b BoundRead) PluginOn(plugin string) bool { return b.config != nil && b.config.PluginOn(plugin) }

// ReadsResources says whether an agent may read the resources of a plugin's own connection: the connection is allowed,
// its preset is not "none" and the resource read group is on there. It is the rule of a read of the graph without the graph
// switch, which decides the graph and not what an agent may read.
func (b BoundRead) ReadsResources(plugin, connection string) bool {
	return b.config != nil && b.config.readsGroup(plugin, connection, resourceReadGroup)
}

// ReadsTelemetry is [BoundRead.ReadsResources] for the telemetry group.
func (b BoundRead) ReadsTelemetry(plugin, connection string) bool {
	return b.config != nil && b.config.readsGroup(plugin, connection, resourceTelemetryGroup)
}

// Withholds says whether no value of an object of the type may leave for an agent, as the resource tools ask it.
func (b BoundRead) Withholds(kind resourcev2.ResourceType) bool { return withholdsValues(&kind) }

// PluginContent says whether an agent may be shown the content of a plugin: the plugin is switched on and so is its agent content.
// It always answers true for the host's own, and, as [BoundRead.Sees] does, it answers for the policy the call was admitted under.
func (b BoundRead) PluginContent(plugin string) bool {
	return b.config != nil && b.config.contentOn(plugin)
}

// Sharing is how much of what the person has open an agent may be shown, in the policy the call was admitted under. The relay holds the
// level and does not apply it: a provider that serves what the person has open answers by it. A BoundRead that was not made by
// [Authority.BindRead] shares nothing.
func (b BoundRead) Sharing() ContextSharing {
	if b.config == nil {
		return SharingOff
	}
	return b.config.sharing()
}

// SearchText says whether the text that the person typed into a search field may be part of what [BoundRead.Sharing] lets through. It is
// the key and nothing more: with sharing off, a provider shows nothing of the page, search text included.
func (b BoundRead) SearchText() bool { return b.config != nil && b.config.Context.SearchText }

// Budget is the room that the reply has: the size that the person set, in the policy the call was admitted under, as
// [BoundRead.Sharing] is. A BoundRead that was not made by [Authority.BindRead], or whose policy holds no size, has the least size that
// a person can set: a read without the person's size is a bug, and the smallest reply is the safe one.
func (b BoundRead) Budget() agentout.Budget {
	size := agentout.MinPersonBytes
	if b.config != nil && b.config.Response.Bytes > 0 {
		size = b.config.Response.Bytes
	}
	return agentout.Budget{ResponseBytes: size, ItemLimit: 0}
}

// Reach says which connections of the graph the agent's session may read, as the access policy says it, in the relay's settings as they stand when it is asked. It answers
// [access.ErrDenied] for an agent while the host gave the policy no policy for agents.
func (b BoundRead) Reach(ctx context.Context, targets ...invocation.Target) (access.Reach, error) {
	if b.reach == nil {
		var none access.Reach
		return none, access.ErrDenied
	}
	return b.reach.Reach(ctx, b.principal, targets)
}

// contentOn says whether an agent may be shown the content of a plugin: the plugin is switched on and so is its agent content. The
// host's own content, and a read that names no entry (an empty plugin), is not a plugin's.
func (c *Config) contentOn(plugin string) bool {
	return plugin == "" || hostOwned(plugin) || (c.PluginOn(plugin) && c.agentContentOn(plugin))
}

// BindRead admits one read of the content of a provider for the session that ctx names (see [Authority.Session]) and
// audits it. The read is a bound call that holds the policy as it is now: the update of the policy and the end of the
// session cancel it, and [Authority.EndRead] drops its reply when it is no longer valid. It needs no consent and takes
// no tool, and the boundary admits nothing for it ([Authority.Authorize]): a provider reads host stores as the host
// and the graph through the hub with [BoundRead.Principal].
//
// It answers [ErrNotFound] when the content of the plugin, or of any of the others, is switched off, and errAuthority for any
// other refusal. The others are the plugins of the other entries that the same read can touch (see [providerLists.pluginsOf]).
func (a *Authority) BindRead(ctx context.Context, operation ReadOperation, subject, plugin string, reach *access.Policy, others ...string) (context.Context, BoundRead, error) {
	read := &readBinding{operation: operation, subject: subject, plugin: plugin, describes: nil}
	return a.admitRead(ctx, read, "", reach, func(cfg *Config) error {
		if !cfg.contentOn(plugin) || slices.ContainsFunc(others, func(other string) bool { return !cfg.contentOn(other) }) {
			return ErrNotFound
		}
		return nil
	})
}

// admitRead binds read for the session that ctx names, unless refuses says why not under the policy of now, and audits
// either. connection is what the audit says of a read that is of one connection, once it is admitted: the record of a refusal
// holds no connection that the client chose. refuses is called under the authority's lock.
func (a *Authority) admitRead(
	ctx context.Context, read *readBinding, connection string, reach *access.Policy, refuses func(*Config) error,
) (context.Context, BoundRead, error) {
	var refused BoundRead
	parent, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	session, bound := ctx.Value(authoritySessionKey{}).(*authoritySession)
	if !ok || !bound || session.ctx.Err() != nil {
		return ctx, refused, errAuthority
	}
	scope := invocation.ForAgent(session.id)
	callCtx, cancel := context.WithCancel(scope.Context(ctx))
	//nolint:exhaustruct // A call sets the fields its kind uses; a read has no tool, target, consent or delegation.
	c := &authorityCall{principal: scope.Principal(), ctx: callCtx, cancel: cancel,
		credential: parent.credential, session: session.id, id: uuid.NewString(), bound: true,
		operation: string(read.operation), sessionLifetime: session.ctx, read: read}
	a.mu.Lock()
	c.epoch, c.policy, c.config = a.epoch, a.policy, a.cfg
	revision := a.revisionLocked()
	var refusal error
	if !a.allowedLocked(parent) || session.epoch != a.epoch || session.ctx.Err() != nil {
		refusal = errAuthority
	} else {
		refusal = refuses(&c.config)
	}
	if refusal != nil {
		a.mu.Unlock()
		cancel()
		a.record(c, auditRefused)
		return ctx, refused, refusal
	}
	c.connection = connection
	a.calls[c.principal.Owner()] = c
	context.AfterFunc(callCtx, func() { a.forget(c) })
	a.mu.Unlock()
	a.record(c, auditAdmitted)
	return context.WithValue(callCtx, authorityContextKey{}, c),
		BoundRead{principal: c.principal, operation: read.operation, config: &c.config, reach: reach, policy: revision}, nil
}

// EndRead releases a bound read and audits how it ended. err is what the provider answered. The reply of a read that was
// cancelled, or that the policy or the session ended while the provider ran, is dropped: EndRead answers errResultRetired
// for it, as [Authority.Dispatch] does for a tool.
func (a *Authority) EndRead(ctx context.Context, err error) error {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok || c.read == nil {
		return errAuthority
	}
	a.mu.Lock()
	valid := ctx.Err() == nil && a.allowedLocked(c)
	if a.calls[c.principal.Owner()] == c {
		delete(a.calls, c.principal.Owner())
	}
	a.mu.Unlock()
	c.cancel()
	switch {
	case !valid:
		a.record(c, auditCancelled)
		return errResultRetired
	case err != nil:
		a.record(c, auditFailed)
		return err
	}
	a.record(c, auditSucceeded)
	return nil
}

// callGate is the gate of a tool call that ctx is of, for a host handler: the agent and the policy that the call was
// admitted under. A context that holds no call has a gate that shows nothing.
func (a *Authority) callGate(ctx context.Context, reach *access.Policy) BoundRead {
	var gate BoundRead
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return gate
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	config := c.config
	gate.principal, gate.config, gate.reach, gate.policy = c.principal, &config, reach, c.policy
	return gate
}

// readTarget says what a read of a provider is, for the audit and for the policy: see [readBinding].
type readTarget struct {
	operation ReadOperation
	subject   string
	plugin    string
	// also are the plugins of the other entries that the read can touch, whose content must be on as well.
	also []string
}

// providerPanicError is the panic of a provider, kept as the Go type of what it panicked with and no more: the text of a
// panic may hold what the provider was reading.
type providerPanicError struct{ kind string }

func (e *providerPanicError) Error() string { return "provider panicked with a " + e.kind }

// Is makes a panic of a provider the content being unavailable, which is all that a client is told of it.
func (e *providerPanicError) Is(target error) bool { return target == ErrUnavailable }

// guarded calls a function of a provider and answers the error of a panic instead of letting it stop the host.
func guarded[T any](call func() T) (T, error) {
	var result T
	var failure error
	func() {
		defer func() {
			if value := recover(); value != nil {
				failure = &providerPanicError{kind: fmt.Sprintf("%T", value)}
			}
		}()
		result = call()
	}()
	return result, failure
}

// providerFailureFields describes a failure of a provider for the log: the class and the Go type of the error and, for a panic,
// the Go type of what it panicked with. Never the text of either.
func providerFailureFields(err error, kv ...any) []any {
	fields := errorLogFields(err, kv...)
	var panicked *providerPanicError
	if errors.As(err, &panicked) {
		fields = append(fields, "panicType", panicked.kind)
	}
	return fields
}

// readServedKey carries through a request whether a handler of the relay served it.
type readServedKey struct{}

// auditUnservedReads audits the reads of a resource or a prompt that the SDK refuses before a handler of the relay runs,
// because nothing is registered for the URI or the name: content that never existed, and content that a person switched off.
// Each is audited as the completion of a prompt that nothing serves is, as an unknown read, and the client is told what the
// SDK tells it.
func (r *Relay) auditUnservedReads() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			var operation ReadOperation
			switch method {
			case "resources/read":
				operation = ResourcesRead
			case "prompts/get":
				operation = PromptsGet
			default:
				return next(ctx, method, req)
			}
			served := new(atomic.Bool)
			result, err := next(context.WithValue(ctx, readServedKey{}, served), method, req)
			if err != nil && !served.Load() {
				r.auditUnknownRead(ctx, req, operation)
			}
			return result, err
		}
	}
}

// auditUnknownRead audits a read that nothing serves, with the subject unknown and no plugin: what was asked for is a string the
// client chose and is not recorded.
func (r *Relay) auditUnknownRead(ctx context.Context, req mcp.Request, operation ReadOperation) {
	session, ok := req.GetSession().(*mcp.ServerSession)
	if !ok {
		return
	}
	scope, err := r.authority.Session(ctx, session)
	if err != nil {
		return
	}
	if bound, _, bindErr := r.authority.BindRead(scope, operation, unknownSubject, "", r.access); bindErr == nil {
		_ = r.authority.EndRead(bound, ErrNotFound)
	}
}

// callProvider runs fn for a provider under a deadline, and answers the content being unavailable when the provider panics or
// when the deadline ends the call. A provider that does not heed its context is not stopped, as the call of a tool is not.
func (r *Relay) callProvider(ctx context.Context, call BoundRead, fn func(context.Context, BoundRead) error) error {
	callCtx, cancel := context.WithTimeoutCause(ctx, r.readTimeout, errReadTimedOut)
	defer cancel()
	err, panicked := guarded(func() error { return fn(callCtx, call) })
	switch {
	case panicked != nil:
		return panicked
	case err != nil && errors.Is(context.Cause(callCtx), errReadTimedOut):
		return ErrUnavailable
	}
	return err
}

// refusalError is an error that the relay made for a client: a fixed sentence and its JSON-RPC code. A provider cannot
// make one, so that no text of a provider reaches a client through an error.
type refusalError struct {
	code    int64
	message string
}

func (e *refusalError) Error() string { return e.message }

// invalidParams is a refusal that fn of [Relay.serveRead] answers for a request that cannot be served as it is.
func invalidParams(message string) error {
	return &refusalError{code: jsonrpc.CodeInvalidParams, message: message}
}

// wire is the error that a client reads.
func wire(code int64, message string) error {
	return &jsonrpc.Error{Code: code, Message: message, Data: nil}
}

// unknownPrompt is what a client is told of a prompt that nothing serves, in the words of the SDK.
func unknownPrompt(name string) error {
	return wire(jsonrpc.CodeInvalidParams, "unknown prompt "+echoedName(name))
}

// shownReply makes the reply of a provider into the text that a client reads (see [shown]), and refuses a reply whose result is
// longer than the size that the person set, as the call was admitted under it ([BoundRead.Budget]). The size is of the whole
// result as it is written: wrap makes the result of the text as shown, with its URI and the rest, and it is measured after the
// redaction, the envelope and the escapes of JSON are in it. A reply that is larger than the relay ever allows is refused without
// being read.
func shownReply(call BoundRead, plugin, kind string, reply agentout.Result, err error, wrap func(text string) any) (string, error) {
	if err != nil {
		return "", err
	}
	if len(reply.Text) > agentout.MaxResponseBytes {
		return "", errReplyTooLarge
	}
	text := shown(plugin, kind, reply.Text)
	size, sizeErr := encodedSize(wrap(text))
	if sizeErr != nil {
		return "", sizeErr
	}
	if size > call.Budget().ResponseBytes {
		return "", errReplyTooLarge
	}
	return text, nil
}

// serveRead runs fn as a bound read for the session of a request: it admits the read, calls fn with the context and the
// BoundRead of a provider's call, and fences what fn answers. A failure answers a closed error: [ErrNotFound], for the
// caller to say in the words of its own surface, the context's error for a read the client cancelled, or an error that
// holds one of the fixed sentences. The text of a provider's error goes to no client and to no log; its class and Go type
// go to the log.
func (r *Relay) serveRead(requestCtx context.Context, session *mcp.ServerSession, target readTarget, fn func(context.Context, BoundRead) error) error {
	if served, ok := requestCtx.Value(readServedKey{}).(*atomic.Bool); ok {
		served.Store(true)
	}
	ctx, err := r.authority.Session(requestCtx, session)
	if err == nil {
		var call BoundRead
		ctx, call, err = r.authority.BindRead(ctx, target.operation, target.subject, target.plugin, r.access, target.also...)
		if err == nil {
			err = r.authority.EndRead(ctx, r.callProvider(ctx, call, fn))
		}
	}
	if err == nil {
		return nil
	}
	return r.readFailure(requestCtx, target.operation, err)
}

func (r *Relay) readFailure(requestCtx context.Context, operation ReadOperation, err error) error {
	var refused *refusalError
	switch {
	case requestCtx.Err() != nil:
		return requestCtx.Err()
	case errors.Is(err, ErrNotFound):
		return ErrNotFound
	case errors.As(err, &refused):
		return wire(refused.code, refused.message)
	case errors.Is(err, errAuthority), errors.Is(err, errResultRetired):
		return wire(jsonrpc.CodeInternalError, readExpiredSentence)
	}
	r.log.Warnw(requestCtx, "mcp relay: a provider's read did not complete", providerFailureFields(err, "operation", string(operation))...)
	switch {
	case errors.Is(err, ErrUnavailable):
		return wire(jsonrpc.CodeInternalError, readUnavailableSentence)
	case errors.Is(err, errReplyTooLarge):
		return wire(jsonrpc.CodeInternalError, readTooLargeSentence)
	}
	return wire(jsonrpc.CodeInternalError, readFailedSentence)
}
