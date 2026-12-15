package mcprelay

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ReadOperation is what a bound read asks of a provider, as the audit says it.
type ReadOperation string

// The operations of a bound read.
const (
	ResourcesRead      ReadOperation = "resources.read"
	PromptsGet         ReadOperation = "prompts.get"
	CompletionComplete ReadOperation = "completion.complete"
)

// What a client is told when a read does not complete. They are fixed: no provider's text reaches a client.
const (
	readFailedSentence      = "the read failed"
	readUnavailableSentence = "the content is unavailable"
	readTooLargeSentence    = "the reply is larger than the relay allows"
	readExpiredSentence     = "read authorization expired"
)

var errReplyTooLarge = errors.New("provider reply is larger than the relay allows")

// readBinding is what the audit knows of a bound read: its operation and the names that the host registered for what it
// asks. It never holds anything the client chose.
type readBinding struct {
	operation ReadOperation
	// subject is the registered area of a resource or the registered name of a prompt, and "unknown" for anything else.
	subject string
	// plugin is the plugin whose content is read, and empty for the host's own.
	plugin string
}

// BoundRead is what a provider is told of the call it serves: the agent's principal, the operation and the relay's
// policy as it was when the read was admitted. It is made by [Authority.BindRead], and its answers do not change when the
// policy does: the policy cancels the read instead.
type BoundRead struct {
	principal invocation.Principal
	operation ReadOperation
	config    *Config
	reach     *access.Policy
}

// Principal is the agent of the call, for a read of the graph through its hub.
func (b BoundRead) Principal() invocation.Principal { return b.principal }

// Operation is what the call asks.
func (b BoundRead) Operation() ReadOperation { return b.operation }

// Sees says whether an agent may be told of a connection: the plugin is switched on and the connection is allowed. It is
// the relay's rule for naming a connection, read from the policy the call was admitted under.
func (b BoundRead) Sees(plugin, connection string) bool {
	return b.config != nil && b.config.PluginOn(plugin) && b.config.ConnectionAccess(plugin, connection)
}

// PluginContent says whether an agent may be shown the content of a plugin, and always answers true for the host's own.
func (b BoundRead) PluginContent(plugin string) bool {
	return b.config != nil && b.config.contentOn(plugin)
}

// Budget is the room that the reply has.
func (BoundRead) Budget() agentout.Budget {
	return agentout.Budget{ResponseBytes: agentout.DefaultResponseBytes, ItemLimit: 0}
}

// Reach says which connections of the graph the agent may read, as the access policy says it. It answers
// [access.ErrDenied] for an agent while the host gave the policy no policy for agents.
func (b BoundRead) Reach(ctx context.Context, targets ...invocation.Target) (access.Reach, error) {
	if b.reach == nil {
		var none access.Reach
		return none, access.ErrDenied
	}
	return b.reach.Reach(ctx, b.principal, targets)
}

// contentOn says whether an agent may be shown the content of a plugin. The host's own content has no plugin.
func (c *Config) contentOn(plugin string) bool { return plugin == "" || c.PluginOn(plugin) }

// BindRead admits one read of the content of a provider for the session that ctx names (see [Authority.Session]) and
// audits it. The read is a bound call that holds the policy as it is now: the update of the policy and the end of the
// session cancel it, and [Authority.EndRead] drops its reply when it is no longer valid. It needs no consent and takes
// no tool, and the boundary admits nothing for it ([Authority.Authorize]): a provider reads host stores as the host
// and the graph through the hub with [BoundRead.Principal].
//
// It answers [ErrNotFound] for the content of a plugin that is switched off, and errAuthority for any other refusal.
func (a *Authority) BindRead(ctx context.Context, operation ReadOperation, subject, plugin string, reach *access.Policy) (context.Context, BoundRead, error) {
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
		operation: string(operation), sessionLifetime: session.ctx,
		read: &readBinding{operation: operation, subject: subject, plugin: plugin}}
	a.mu.Lock()
	c.epoch, c.policy, c.config = a.epoch, a.policy, a.cfg
	var refusal error
	switch {
	case !a.allowedLocked(parent) || session.epoch != a.epoch || session.ctx.Err() != nil:
		refusal = errAuthority
	case !a.cfg.contentOn(plugin):
		refusal = ErrNotFound
	}
	if refusal != nil {
		a.mu.Unlock()
		cancel()
		a.record(c, auditRefused)
		return ctx, refused, refusal
	}
	a.calls[c.principal.Owner()] = c
	context.AfterFunc(callCtx, func() { a.forget(c) })
	a.mu.Unlock()
	a.record(c, auditAdmitted)
	return context.WithValue(callCtx, authorityContextKey{}, c),
		BoundRead{principal: c.principal, operation: operation, config: &c.config, reach: reach}, nil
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

// readTarget says what a read of a provider is, for the audit and for the policy: see [readBinding].
type readTarget struct {
	operation ReadOperation
	subject   string
	plugin    string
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
	return wire(jsonrpc.CodeInvalidParams, "unknown prompt "+strconv.Quote(name))
}

// checkReply refuses the reply of a provider that is larger than the relay ever allows, whatever the budget was.
func checkReply(reply agentout.Result, err error) error {
	if err != nil {
		return err
	}
	if len(reply.Text) > agentout.MaxResponseBytes {
		return errReplyTooLarge
	}
	return nil
}

// serveRead runs fn as a bound read for the session of a request: it admits the read, calls fn with the context and the
// BoundRead of a provider's call, and fences what fn answers. A failure answers a closed error: [ErrNotFound], for the
// caller to say in the words of its own surface, the context's error for a read the client cancelled, or an error that
// holds one of the fixed sentences. The text of a provider's error goes to no client and to no log; its class and Go type
// go to the log.
func (r *Relay) serveRead(requestCtx context.Context, session *mcp.ServerSession, target readTarget, fn func(context.Context, BoundRead) error) error {
	ctx, err := r.authority.Session(requestCtx, session)
	if err == nil {
		var call BoundRead
		ctx, call, err = r.authority.BindRead(ctx, target.operation, target.subject, target.plugin, r.access)
		if err == nil {
			err = r.authority.EndRead(ctx, fn(ctx, call))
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
	r.log.Warnw(requestCtx, "mcp relay: a provider's read did not complete", errorLogFields(err, "operation", string(operation))...)
	switch {
	case errors.Is(err, ErrUnavailable):
		return wire(jsonrpc.CodeInternalError, readUnavailableSentence)
	case errors.Is(err, errReplyTooLarge):
		return wire(jsonrpc.CodeInternalError, readTooLargeSentence)
	}
	return wire(jsonrpc.CodeInternalError, readFailedSentence)
}
