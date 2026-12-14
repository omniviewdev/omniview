package mcprelay

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/internal/appstate"
)

type relayPresenterFunc func(context.Context, actions.Confirmation) (bool, error)

func (f relayPresenterFunc) Present(ctx context.Context, req actions.Confirmation) (bool, error) {
	return f(ctx, req)
}

type shownConsent struct {
	request actions.Confirmation
	ctx     context.Context
	decide  chan bool
}

type controlledConsent struct{ shown chan shownConsent }

func newControlledConsent() *controlledConsent {
	return &controlledConsent{shown: make(chan shownConsent, 8)}
}

func (p *controlledConsent) Present(ctx context.Context, req actions.Confirmation) (bool, error) {
	shown := shownConsent{request: req, ctx: ctx, decide: make(chan bool, 1)}
	select {
	case p.shown <- shown:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case decision := <-shown.decide:
		return decision, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (p *controlledConsent) next(t *testing.T) shownConsent {
	t.Helper()
	return receiveRelay(t, p.shown)
}

func receiveRelay[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the relay")
		var zero T
		return zero
	}
}

type relayToolReply struct {
	result *mcp.CallToolResult
	err    error
}

func asyncRelayTool(ctx context.Context, session *mcp.ClientSession, params *mcp.CallToolParams) <-chan relayToolReply {
	done := make(chan relayToolReply, 1)
	go func() {
		result, err := session.CallTool(ctx, params)
		done <- relayToolReply{result: result, err: err}
	}()
	return done
}

func (p *controlledConsent) nextForCall(ctx context.Context, t *testing.T, done <-chan relayToolReply) shownConsent {
	t.Helper()
	select {
	case shown := <-p.shown:
		return shown
	case reply := <-done:
		t.Fatalf("tool completed before expected consent: %v %v", reply.result, reply.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(5 * time.Second):
		t.Fatal("confirmation did not reach the presenter")
	}
	return shownConsent{}
}

func (p *controlledConsent) call(ctx context.Context, t *testing.T, session *mcp.ClientSession, params *mcp.CallToolParams, decisions ...bool) (*mcp.CallToolResult, error) {
	t.Helper()
	done := asyncRelayTool(ctx, session, params)
	for _, decision := range decisions {
		p.nextForCall(ctx, t, done).decide <- decision
	}
	reply := receiveRelay(t, done)
	return reply.result, reply.err
}

func newRelayActivity(t testing.TB) *hostactivity.Service {
	t.Helper()
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	return service
}
