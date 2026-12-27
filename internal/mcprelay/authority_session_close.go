package mcprelay

import (
	"context"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sessionLocked retains a native session's ownership until SDK drain completes.
// A canceled entry also fences a first tool call racing with DELETE admission.
func (a *Authority) sessionLocked(server *mcp.ServerSession) *authoritySession {
	if a.sessions == nil {
		a.sessions = map[*mcp.ServerSession]*authoritySession{}
		a.sessionIDs = map[string]*authoritySession{}
	}
	session := a.sessions[server]
	if session != nil {
		return session
	}
	sessionCtx, cancel := context.WithCancel(context.Background())
	session = &authoritySession{ //nolint:exhaustruct // A session has used no entry yet.
		id: uuid.NewString(), epoch: a.epoch, ctx: sessionCtx, cancel: cancel, receipt: nil,
	}
	a.sessions[server] = session
	a.sessionIDs[session.id] = session
	// The end of the session's context is the end of the session, whichever way it comes (the transport, the listener's close, a retirement): the one place that says it, and says it once.
	id := session.id
	context.AfterFunc(sessionCtx, func() { a.sessionEnded(id) })
	go func(owned *authoritySession) {
		_ = server.Wait()
		a.mu.Lock()
		var ended []string
		if owned.ctx.Err() == nil {
			owned.cancel()
			ended = []string{owned.id}
		}
		if a.sessions[server] == owned {
			delete(a.sessions, server)
		}
		if a.sessionIDs[owned.id] == owned {
			delete(a.sessionIDs, owned.id)
		}
		a.unlockAndNotify(ended)
	}(session)
	return session
}

// OnSessionEnd installs the function that is told, once for each session, that the session ended: the relay tells the host families that keep something for it (toolcatalog.SessionEnder). It runs on a goroutine
// of its own after the session's context ended, with no lock of the authority held. Installing another replaces the one before.
func (a *Authority) OnSessionEnd(end func(session string)) {
	a.mu.Lock()
	a.sessionEnd = end
	a.mu.Unlock()
}

func (a *Authority) sessionEnded(session string) {
	a.mu.Lock()
	end := a.sessionEnd
	a.mu.Unlock()
	if end != nil {
		end(session)
	}
}

// CloseSession retires work at close START, before the transport asks the SDK
// to gracefully drain active RPCs. Waiting for ServerSession.Wait alone creates
// a cycle: drain waits for a consent-blocked RPC which still accepts approval.
// The authenticated HTTP layer must resolve its session selector against the
// server's actual native sessions and pass that object, never a client identity.
func (a *Authority) CloseSession(ctx context.Context, server *mcp.ServerSession) error {
	if server == nil || ctx == nil || ctx.Err() != nil {
		return errAuthority
	}
	receipt, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return errAuthority
	}
	a.mu.Lock()
	if receipt.bound || !a.allowedLocked(receipt) {
		a.mu.Unlock()
		return errAuthority
	}
	session := a.sessionLocked(server)
	if session.epoch != a.epoch {
		a.mu.Unlock()
		return errAuthority
	}
	session.cancel()
	// AfterFunc propagation is asynchronous. Cancel matching calls directly so
	// approval/dispatch cannot win after this method's close-start boundary.
	// A call that follows its agent ends with the scope of the session, and one whose write was sent goes on.
	for _, call := range a.calls {
		if call.session == session.id && call.caller == nil {
			call.cancel()
		}
	}
	a.unlockAndNotify([]string{session.id})
	return nil
}
