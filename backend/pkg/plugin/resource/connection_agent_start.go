package resource

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// An agent's call has a time limit, and its end says nothing of the connection: a login can wait for a person, a server can be slow. So the
// start that an agent asks for runs by itself, once for each connection, and ends by itself. A call waits for it as long as it may, and a
// later call joins the one that runs.

// isAgentCall says that no person makes the call, but an agent or an automation.
func isAgentCall(ctx context.Context) bool {
	request, _ := invocation.FromContext(ctx)
	kind := request.Principal().Kind()
	return kind == invocation.KindAgent || kind == invocation.KindAutomation
}

type forAgentKey struct{}

// isAgents says that a start is made for an agent, whose own rules hold for it.
func isAgents(ctx context.Context) bool { return ctx.Value(forAgentKey{}) != nil || isAgentCall(ctx) }

type agentStarts struct {
	mu   sync.Mutex
	runs map[connectionCallKey]*agentStart
}

type agentStart struct {
	done   chan struct{}
	status types.ConnectionStatus
	err    error
}

// startForAgent starts the connection for the agent whose admitted call ctx is of, or joins the start that runs for one.
func (c *controller) startForAgent(ctx context.Context, pluginID, connectionID string) (types.ConnectionStatus, error) {
	key := connectionCallKey{plugin: pluginID, connection: connectionID}
	c.agentStarts.mu.Lock()
	run := c.agentStarts.runs[key]
	if run == nil {
		run = new(agentStart)
		run.done = make(chan struct{})
		if !c.background.start(func(quit context.Context) { c.runForAgent(quit, ctx, key, run) }) {
			c.agentStarts.mu.Unlock()
			return types.ConnectionStatus{}, context.Canceled
		}
		if c.agentStarts.runs == nil {
			c.agentStarts.runs = make(map[connectionCallKey]*agentStart)
		}
		c.agentStarts.runs[key] = run
	}
	c.agentStarts.mu.Unlock()
	select {
	case <-run.done:
		return run.status, run.err
	case <-ctx.Done():
		return types.ConnectionStatus{}, ctx.Err()
	}
}

// runForAgent is the start itself. It is the host's: the agent's own right ends with its call.
func (c *controller) runForAgent(quit, call context.Context, key connectionCallKey, run *agentStart) {
	defer func() {
		c.agentStarts.mu.Lock()
		delete(c.agentStarts.runs, key)
		c.agentStarts.mu.Unlock()
		close(run.done)
	}()
	// What the start makes can live on: only the quit cancels it, and who ends the start (CancelStart).
	ctx, cancel := context.WithCancel(context.WithValue(invocation.HostContext(context.WithoutCancel(call)), forAgentKey{}, true))
	defer context.AfterFunc(quit, cancel)()
	run.status, run.err = c.startConnection(ctx, key.plugin, key.connection, nil)
}
