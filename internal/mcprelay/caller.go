package mcprelay

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectionHeader names the connection a call came on, from the listener to the handler of its tool: the SDK hands that handler the headers of the request, and not its
// context. The listener sets it on every POST, over whatever the client sent.
const connectionHeader = "X-Omniview-Connection"

// progressInterval is how often an agent is told that its call goes on. Some clients end a call that says nothing for a minute.
const progressInterval = 20 * time.Second

type callerKey struct{}

// caller is the agent that waits for the answer of one call. It has gone when it cancelled the call, or closed the connection that the answer would go to. The SDK ends
// a call for the first, and says nothing of the second.
type caller struct{ request, connection context.Context }

// gone is safe on a nil caller, which is a call that no agent made over HTTP.
func (c *caller) gone() bool {
	return c != nil && (c.request.Err() != nil || c.connection.Err() != nil)
}

// connected keeps the connection of a request until what it answers is called.
func (gs *generations) connected(req *http.Request) func() {
	id := uuid.NewString()
	req.Header.Set(connectionHeader, id)
	gs.connections.Store(id, req.Context())
	return func() { gs.connections.Delete(id) }
}

// callerOf is the agent that waits for the call.
func (gs *generations) callerOf(request context.Context, extra *mcp.RequestExtra) *caller {
	if extra == nil || extra.Header.Get(connectionHeader) == "" {
		return nil
	}
	held, open := gs.connections.Load(extra.Header.Get(connectionHeader))
	connection, ok := held.(context.Context)
	if !open || !ok {
		// It closed before its call got here.
		closed, end := context.WithCancel(request)
		end()
		connection = closed
	}
	return &caller{request: request, connection: connection}
}

// tellProgress tells the agent that its call goes on, until what it answers is called. An agent that sent no token cannot be told.
func (r *Relay) tellProgress(ctx context.Context, req *mcp.CallToolRequest) func() {
	token := req.Params.GetProgressToken()
	if token == nil {
		return func() {}
	}
	ctx, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		began := time.Now()
		every := time.NewTicker(r.progressEvery)
		defer every.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-every.C:
				progress := &mcp.ProgressNotificationParams{Meta: nil, ProgressToken: token, Message: "", Progress: time.Since(began).Seconds(), Total: 0}
				if req.Session.NotifyProgress(ctx, progress) != nil {
					return
				}
			}
		}
	}()
	return func() {
		stop()
		<-ended
	}
}
