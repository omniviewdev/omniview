package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A connection start that fails is announced to every window by a connection/status event that says
// why, and its reason is kept, so that GetAllConnectionStates reads it back when a window reads the
// list again on that event. A start fails in two ways: its provider call returns an error (the event
// says FAILED), or it ends without an error and answers a status that is a failure (the event says
// the status the provider answered). The reason is a public error, never the provider's own text: for
// an error it is what apperror.ForResource gives every provider error (the class's own words, and the
// provider's sentence only after apperror.PublicText has cleaned it), and for an answered status it is
// the error of the status's class alone, because a status's Error and Details are plugin text that no
// gate has cleaned. So nothing of a plugin's text reaches a window except through that gate.
//
// A reason is kept only for a connection that is in its plugin's list, and goes when a later start
// answers without failing, the connection is stopped, it leaves the list (a sync, a removal, a change
// of what it connects with) or its plugin is unloaded, which only a refused login outlasts
// (keepRefusedLogins). A later start that fails replaces it. So the
// reasons kept never outnumber the connections listed, and none is kept for a connection that is
// gone. Every write of a plugin's list is followed by pruneUnlistedLocked, which keeps that true.

// answeredFailureCode is the class of the public error of a start whose provider call ended without an
// error and answered status, or "" when the status is not a failure of the start. The window made a
// failure of every answer but CONNECTED (outcomeOfStatus in ui-next/shell/connections/words.ts)
// and remembered its class itself; the host's list says it now:
//   - UNAUTHORIZED and FORBIDDEN are classes of their own: sign-in needed, access denied.
//   - FAILED, ERROR, BAD_REQUEST, NOT_FOUND, TIMEOUT, UNAVAILABLE and REQUEST_ENTITY_TOO_LARGE, the
//     SDK's other words for a connection that did not start, are INTERNAL: a failed start of no class
//     in particular. It is not PROVIDER_ERROR: that class is a 502, which the window reads as a
//     server that did not answer and not as the failed start it was told.
//   - CONNECTED is not a failure. PENDING is a start in progress, DISCONNECTED and UNKNOWN say only
//     that no client is registered, and a word this host does not know, or none, says nothing of a
//     failure: the start did not fail and is published as it always was.
func answeredFailureCode(status types.ConnectionStatusCode) string {
	switch status {
	case types.ConnectionStatusUnauthorized:
		return "UNAUTHORIZED"
	case types.ConnectionStatusForbidden:
		return "FORBIDDEN"
	case types.ConnectionStatusFailed, types.ConnectionStatusError, types.ConnectionStatusBadRequest, types.ConnectionStatusNotFound,
		types.ConnectionStatusTimeout, types.ConnectionStatusUnavailable, types.ConnectionStatusRequestEntityTooLarge:
		return "INTERNAL"
	case types.ConnectionStatusConnected, types.ConnectionStatusPending, types.ConnectionStatusDisconnected, types.ConnectionStatusUnknown:
		return ""
	default:
		return ""
	}
}

// publishStartFailure keeps and announces the failure of a start whose provider call returned
// startErr. The start is admitted once more first, as every other result of a start is, and a refusal
// publishes nothing (announceStartFailure); the caller is given the provider's error all the same.
func (l *connectionLife) publishStartFailure(
	ctx context.Context, pluginID, connectionID string, generation *pluginState, epoch uint64, startErr error,
) {
	request, _ := invocation.FromContext(ctx)
	failure := apperror.ForResource(startErr, request.ID())
	// The public form only: the raw error stays with the caller's copy of it.
	failure.Err = nil
	_ = l.announceStartFailure(ctx, pluginID, connectionID, generation, epoch, types.ConnectionStatusFailed, failure, "")
}

// publishAnsweredFailure keeps and announces the failure of a start whose provider call ended without
// an error and answered a status that is a failure, of the class code (answeredFailureCode). The
// reason is the public error of that class and nothing of the status: its Error and Details are the
// plugin's text. The event keeps the status the provider answered and is named as the event of every
// answered start is: the connection the provider returned, else its id. The host's refusal is
// returned when the start is not admitted (announceStartFailure), and then nothing is published.
func (l *connectionLife) publishAnsweredFailure(
	ctx context.Context, pluginID, connectionID string, generation *pluginState, epoch uint64, answer types.ConnectionStatus, code string,
) error {
	name := connectionID
	if answer.Connection != nil && answer.Connection.Name != "" {
		name = answer.Connection.Name
	}
	request, _ := invocation.FromContext(ctx)
	failure := apperror.ForResource(resource.NewError(code, ""), request.ID())
	failure.Err = nil
	return l.announceStartFailure(ctx, pluginID, connectionID, generation, epoch, answer.Status, failure, name)
}

// announceStartFailure admits the start once more, keeps failure and emits the event that says it. A
// caller that gave up, a generation of the plugin that was retired and a route whose configuration
// changed meanwhile are the host's own refusals and not a failure of the connection: nothing is kept
// or emitted, and the refusal is returned. The reason is kept before the event is emitted, so that a
// window that reads the list on the event finds it. name is the name of the event; "" is the name the
// windows know the connection by (keepStartFailure).
func (l *connectionLife) announceStartFailure(
	ctx context.Context, pluginID, connectionID string, generation *pluginState, epoch uint64,
	status types.ConnectionStatusCode, failure *apperror.AppError, name string,
) error {
	// pluginsMu is held across the check and the keeping, so that the generation checked cannot
	// be retired between them: its unload clears the reasons after it took pluginsMu.
	l.generations.pluginsMu.RLock()
	if refusal := l.generations.checkBorrowableStartLocked(ctx, pluginID, connectionID, generation, epoch); refusal != nil {
		l.generations.pluginsMu.RUnlock()
		return refusal
	}
	listedName := l.connectionBook.keepStartFailure(pluginID, connectionID, failure)
	l.generations.pluginsMu.RUnlock()
	l.runningStarts.Delete(connectionCallKey{plugin: pluginID, connection: connectionID}) // It is over for who reads the list on the event.
	if name == "" {
		name = listedName
	}

	l.connectionBook.emitConnectionStatus(ConnectionStatusPayload{
		PluginID:     pluginID,
		ConnectionID: connectionID,
		Status:       string(status),
		Name:         name,
		Error:        failure,
		Since:        nil,
	})
	return nil
}

// keepStartFailure keeps the failure of a connection that the plugin lists and answers the name
// the windows know the connection by: its listed name, else its id. A connection the plugin does
// not list is named by its id and is not kept, because nothing would ever remove its reason.
// The caller holds pluginsMu.
func (b *connectionBook) keepStartFailure(pluginID, connectionID string, failure *apperror.AppError) string {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	listed := b.connections[pluginID]
	for i := range listed {
		if listed[i].ID != connectionID {
			continue
		}
		if b.startFailures == nil {
			b.startFailures = make(map[string]map[string]*apperror.AppError)
		}
		if b.startFailures[pluginID] == nil {
			b.startFailures[pluginID] = make(map[string]*apperror.AppError)
		}
		b.startFailures[pluginID][connectionID] = failure
		delete(b.refusedLogins[pluginID], connectionID)
		b.pauseStartsLocked(pluginID, connectionID)
		b.healthUntrack(pluginID, connectionID)
		if listed[i].Name != "" {
			return listed[i].Name
		}
		return connectionID
	}
	return connectionID
}

// forgetStartFailure drops the failure of a connection's last start: a later start answered, or
// the connection was stopped.
func (b *connectionBook) forgetStartFailure(pluginID, connectionID string) {
	b.connsMu.RLock()
	_, kept := b.startFailures[pluginID][connectionID]
	_, refused := b.refusedLogins[pluginID][connectionID]
	b.connsMu.RUnlock()
	if !kept && !refused {
		return
	}
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	delete(b.refusedLogins[pluginID], connectionID)
	delete(b.startPauses, healthKey{pluginID, connectionID})
	failures := b.startFailures[pluginID]
	delete(failures, connectionID)
	if len(failures) == 0 {
		delete(b.startFailures, pluginID)
	}
}

// pruneUnlistedLocked drops the start failure and its pause, and ends the health watch, of every connection of the plugin that is not in its
// list. The caller holds connsMu and has just written b.connections[pluginID].
func (b *connectionBook) pruneUnlistedLocked(pluginID string) {
	b.healthPruneLocked(pluginID)
	failures := b.startFailures[pluginID]
	if len(failures) == 0 {
		return
	}
	stays := make(map[string]struct{}, len(failures))
	listed := b.connections[pluginID]
	for i := range listed {
		if _, failed := failures[listed[i].ID]; failed {
			stays[listed[i].ID] = struct{}{}
		}
	}
	for id := range failures {
		if _, listedStill := stays[id]; !listedStill {
			delete(b.startPauses, healthKey{pluginID, id})
			delete(failures, id)
		}
	}
	if len(failures) == 0 {
		delete(b.startFailures, pluginID)
	}
}

// withStartFailure says why a connection's last start failed where the plugin's own report cannot:
// a plugin reports no reason with FAILED, and reports DISCONNECTED or PENDING for a start that
// never registered a client. The connection then reads FAILED, with that reason. CONNECTED is the
// plugin's word that a client is registered, and then the connection is not failed.
func (b *connectionBook) withStartFailure(pluginID string, state *ConnectionState) {
	if state.Readiness == types.ConnectionStatusConnected {
		return
	}
	b.connsMu.RLock()
	failure := b.startFailures[pluginID][state.Connection.ID]
	b.connsMu.RUnlock()
	if failure == nil {
		return
	}
	state.Readiness = types.ConnectionStatusFailed
	state.ReadinessError = failure
}

func (b *connectionBook) lastStartFailure(pluginID, connectionID string) *apperror.AppError {
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	return b.startFailures[pluginID][connectionID]
}

// LoginRefused is why a connection needs a person to sign in, by what the host heard last: its last start failed so, or its login is refused since.
// Nil: it does not.
func (b *connectionBook) LoginRefused(pluginID, connectionID string) *apperror.AppError {
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	return b.loginRefusedLocked(pluginID, connectionID)
}

// loginRefusedLocked is LoginRefused. The caller holds connsMu.
func (b *connectionBook) loginRefusedLocked(pluginID, connectionID string) *apperror.AppError {
	refusal, before := b.startFailures[pluginID][connectionID], b.refusedLogins[pluginID][connectionID].failure
	if refusal == nil {
		b.health.mu.Lock()
		if entry := b.health.entries[healthKey{pluginID, connectionID}]; entry != nil {
			refusal = entry.lost
		} else {
			refusal = before // It is not listed, or not listed yet.
		}
		b.health.mu.Unlock()
	}
	if refusal == nil || refusal.Code != "UNAUTHORIZED" {
		return nil
	}
	return refusal
}
