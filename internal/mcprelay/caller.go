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

// callerKey holds the context of the agent that waits for the answer of a call.
type callerKey struct{}

// connected keeps the connection of a request until what it answers is called.
func (gs *generations) connected(req *http.Request) func() {
	id := uuid.NewString()
	req.Header.Set(connectionHeader, id)
	gs.connections.Store(id, req.Context())
	return func() { gs.connections.Delete(id) }
}

// whileItListens is ctx for one call, and ends when its agent no longer waits for the answer: it cancelled the call or ended its session, which end ctx, or it closed
// the connection that the answer would go to, of which the SDK says nothing.
func (gs *generations) whileItListens(ctx context.Context, extra *mcp.RequestExtra) (context.Context, func()) {
	ctx, leave := context.WithCancel(ctx)
	if extra == nil || extra.Header.Get(connectionHeader) == "" {
		return ctx, leave
	}
	held, _ := gs.connections.Load(extra.Header.Get(connectionHeader))
	connection, open := held.(context.Context)
	if !open {
		// It closed before its call got here.
		leave()
		return ctx, leave
	}
	stop := context.AfterFunc(connection, leave)
	return ctx, func() { stop(); leave() }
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
