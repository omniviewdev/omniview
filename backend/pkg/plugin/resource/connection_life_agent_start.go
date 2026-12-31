package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// An agent's call has a time limit, and its end says nothing of the connection: a login can wait for a person, a server can be slow. So the
// start that an agent asks for runs by itself, once for each connection, and ends by itself. A call waits for it as long as it may, and a
// later call joins the one that runs. It is held to the right of the agents that asked: it does not begin once that is withdrawn, and it ends
// with it, unless a page or a person waits for the connection too.

// agentStartLimit is how long such a start may run. A login of a person takes less.
const agentStartLimit = 15 * time.Minute

var (
	errAgentStartLimit     = errors.New("the start took too long")
	errAgentRightWithdrawn = errors.New("the agent may not use the connection any more")
)

type agentRightKey struct{}

// ForAgent marks a start that is made for an agent, whoever makes the call. allowed says whether the agent may use the connection still: it
// outlives the call, and is asked without a lock of the controller.
func ForAgent(ctx context.Context, allowed func() bool) context.Context {
	return context.WithValue(ctx, agentRightKey{}, allowed)
}

type agentStartKey struct{}

// agentStart is one start that runs for agents. Its other fields are guarded by agentStarts.mu, and status and err are read once done is closed.
type agentStart struct {
	key    connectionCallKey
	done   chan struct{}
	status types.ConnectionStatus
	err    error

	rights []func() bool
	cancel context.CancelCauseFunc
	// limit ends it: it is set when the start has its turn.
	limit func()
}

type agentStarts struct {
	mu   sync.Mutex
	runs map[connectionCallKey]*agentStart
	// others are how many starts that are none of an agent's wait or run for each connection.
	others map[connectionCallKey]int
}

// agentStartOf is the start of its own that ctx is of. Nil: it is none.
func agentStartOf(ctx context.Context) *agentStart {
	run, _ := ctx.Value(agentStartKey{}).(*agentStart)
	return run
}

// isAgents says that a start is made for an agent or an automation, whose own rules hold for it.
func isAgents(ctx context.Context) bool {
	request, _ := invocation.FromContext(ctx)
	kind := request.Principal().Kind()
	return kind == invocation.KindAgent || kind == invocation.KindAutomation || ctx.Value(agentRightKey{}) != nil || agentStartOf(ctx) != nil
}

// startForAgent starts the connection for the agent whose admitted call ctx is of, or joins the start that runs for one.
func (l *connectionLife) startForAgent(ctx context.Context, pluginID, connectionID string) (types.ConnectionStatus, error) {
	key := connectionCallKey{plugin: pluginID, connection: connectionID}
	allowed, marked := ctx.Value(agentRightKey{}).(func() bool)
	if !marked {
		request, _ := invocation.FromContext(ctx)
		target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
		allowed = func() bool { return request.PermitsTarget(context.Background(), target) }
	}
	l.agentStarts.mu.Lock()
	run := l.agentStarts.runs[key]
	if run == nil {
		run = new(agentStart)
		run.key, run.done = key, make(chan struct{})
		var own context.Context
		// It is the host's: the agent's own right ends with its call. What the start makes can live on, so its end does not cancel it.
		own, run.cancel = context.WithCancelCause(context.WithValue(invocation.HostContext(context.WithoutCancel(ctx)), agentStartKey{}, run))
		if !l.backgroundWork.start(func(quit context.Context) { l.runForAgent(quit, own, run) }) {
			l.agentStarts.mu.Unlock()
			return types.ConnectionStatus{}, context.Canceled
		}
		if l.agentStarts.runs == nil {
			l.agentStarts.runs = make(map[connectionCallKey]*agentStart)
		}
		l.agentStarts.runs[key] = run
	}
	run.rights = append(run.rights, allowed)
	l.agentStarts.mu.Unlock()
	select {
	case <-run.done:
		return run.status, run.err
	case <-ctx.Done():
		return types.ConnectionStatus{}, ctx.Err()
	}
}

// runForAgent is the start itself.
func (l *connectionLife) runForAgent(quit, ctx context.Context, run *agentStart) {
	defer func() {
		l.agentStarts.mu.Lock()
		delete(l.agentStarts.runs, run.key)
		limit := run.limit
		l.agentStarts.mu.Unlock()
		if limit != nil {
			limit()
		}
		close(run.done)
	}()
	defer context.AfterFunc(quit, func() { run.cancel(context.Canceled) })()
	l.generations.pluginsMu.RLock()
	generation := l.generations.plugins[run.key.plugin]
	l.generations.pluginsMu.RUnlock()
	run.status, run.err = l.startConnection(ctx, run.key.plugin, run.key.connection, nil)
	switch {
	case run.err == nil:
	case errors.Is(context.Cause(ctx), errAgentStartLimit):
		run.err = l.failAgentStart(run.key, generation)
	case l.mayStart(run.key.plugin, run.key.connection) == nil && l.connectionBook.loginUnfinished(run.key.plugin, run.key.connection) != nil:
		run.err = resource.NewError(unauthorizedCode, "") // An agent is to tell the person to sign in. A conflict would say that the connection moved.
	}
}

// endAgentLogin ends what the plugin still runs of a start that was ended for the agents, such as a login program whose page is open: only a
// stop does. It is called while the start holds its turn, so that it stops no other.
func (l *connectionLife) endAgentLogin(ctx context.Context, provider resource.ConnectionLifecycle, pluginID, connectionID string) {
	cause := context.Cause(ctx)
	if !errors.Is(cause, errAgentStartLimit) && !errors.Is(cause, errAgentRightWithdrawn) || l.generations.connectionStarted(pluginID, connectionID) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), healthProbeTimeout)
	defer cancel()
	if _, err := provider.StopConnection(ctx, connectionID); err != nil {
		telemetryutil.LogError(ctx, l.logger, logging.LevelWarn, "a start that was ended could not be stopped", err, "pluginID", pluginID, "connection_id", connectionID)
	}
}

// failAgentStart tells that a start had no end, unless the connection is up: it joined the client then, which is none of its failure.
func (l *connectionLife) failAgentStart(key connectionCallKey, generation *pluginState) error {
	failure := apperror.ForResource(resource.NewError("TIMEOUT", ""), "")
	failure.Err = nil
	if l.generations.connectionStarted(key.plugin, key.connection) {
		return failure
	}
	l.generations.pluginsMu.RLock()
	current := generation != nil && l.generations.plugins[key.plugin] == generation && generation.ctx.Err() == nil
	name := key.connection
	if current {
		name = l.connectionBook.keepStartFailure(key.plugin, key.connection, failure)
	}
	l.generations.pluginsMu.RUnlock()
	if current {
		l.connectionBook.emitConnectionStatus(ConnectionStatusPayload{
			PluginID: key.plugin, ConnectionID: key.connection, Status: string(types.ConnectionStatusFailed), Name: name, Error: failure, Since: nil,
		})
	}
	return failure
}

// mayStartForAgent is asked where a start of an agent has its turn, and begins its time.
func (l *connectionLife) mayStartForAgent(ctx context.Context, pluginID, connectionID string) error {
	if l.connectionBook.loginUnfinished(pluginID, connectionID) != nil && !l.generations.connectionStarted(pluginID, connectionID) {
		return resource.NewError(unauthorizedCode, "") // An agent that asks in a loop opens no browser each time.
	}
	run := agentStartOf(ctx)
	if run == nil {
		return nil
	}
	if !l.agentStarts.allowed(run) {
		return resource.NewError(errorCodeForbidden, "")
	}
	limit := l.connectionBook.health.schedule(agentStartLimit, func() { run.cancel(errAgentStartLimit) })
	l.agentStarts.mu.Lock()
	run.limit = limit
	l.agentStarts.mu.Unlock()
	return nil
}

// AgentStartRefused is why a start for an agent needs a person first. It is asked before a person is asked about a call that needs the start:
// their yes to it could do nothing. Nil: it does not, or the start itself says so.
func (l *connectionLife) AgentStartRefused(ctx context.Context, pluginID, connectionID string) error {
	if l.connectionHeld(pluginID, connectionID) {
		return l.mayStart(pluginID, connectionID)
	}
	refused := l.connectionBook.LoginRefused(pluginID, connectionID) != nil && !l.loginGoodAgain(ctx, pluginID, connectionID)
	if refused || l.connectionBook.loginUnfinished(pluginID, connectionID) != nil && !l.generations.connectionStarted(pluginID, connectionID) {
		return resource.NewError(unauthorizedCode, "")
	}
	return nil
}

// allowed says that one of the agents that asked for the start may use the connection still.
func (a *agentStarts) allowed(run *agentStart) bool {
	a.mu.Lock()
	rights := slices.Clone(run.rights)
	a.mu.Unlock()
	return slices.ContainsFunc(rights, func(right func() bool) bool { return right() })
}

// AgentRightsChanged ends each start that no agent who asked for it may make any more, and that nobody else waits for.
func (l *connectionLife) AgentRightsChanged() {
	l.agentStarts.mu.Lock()
	var runs []*agentStart
	for key, run := range l.agentStarts.runs {
		if l.agentStarts.others[key] == 0 {
			runs = append(runs, run)
		}
	}
	l.agentStarts.mu.Unlock()
	for _, run := range runs {
		if !l.agentStarts.allowed(run) {
			run.cancel(errAgentRightWithdrawn)
		}
	}
}

// waits counts a start that is none of an agent's from before it has its turn, and answers what ends that.
func (a *agentStarts) waits(key connectionCallKey) func() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.others == nil {
		a.others = make(map[connectionCallKey]int)
	}
	a.others[key]++
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.others[key]--; a.others[key] == 0 {
			delete(a.others, key)
		}
	}
}
