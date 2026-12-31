package resource

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Sign in once, the others come back. A plugin says which of its connections use one sign-in that a start asks nobody about
// (types.Connection.UnpromptedSignIn). When one of them is proven good again, by a press of a person or by a check after its
// refusal, the others of the same plugin whose login was refused are started once. The value is compared within one plugin, is
// held nowhere but in the list, and no window, record or log is told it.

// signInProofs are the connections that a proof says may be started although their login was refused, under the value that
// was proven. An entry lasts for the one start it is for.
type signInProofs struct {
	mu     sync.Mutex
	proven map[healthKey]string
}

// sharedSignIn is what the list says of the sign-in of a connection, "" where it says nothing.
func (l *connectionLife) sharedSignIn(pluginID, connectionID string) string {
	for _, connection := range l.connectionBook.getConnections(pluginID) {
		if connection.ID == connectionID {
			return connection.UnpromptedSignIn
		}
	}
	return ""
}

// signInProven says that a proof stands for the sign-in that the connection uses now.
func (l *connectionLife) signInProven(pluginID, connectionID string) bool {
	l.signInProofs.mu.Lock()
	proven := l.signInProofs.proven[healthKey{pluginID, connectionID}]
	l.signInProofs.mu.Unlock()
	return proven != "" && proven == l.sharedSignIn(pluginID, connectionID)
}

// proveSignIn is told that the sign-in of a connection is good, by no start that the host made by itself: such a start
// follows a proof and is none, so that one proof starts each connection once.
func (l *connectionLife) proveSignIn(pluginID, connectionID string) {
	key := l.sharedSignIn(pluginID, connectionID)
	// The list is read again only where another connection of this sign-in waits for it.
	if key == "" || !slices.ContainsFunc(l.connectionBook.getConnections(pluginID), func(other types.Connection) bool {
		return other.ID != connectionID && other.UnpromptedSignIn == key && l.loginWasRefused(pluginID, other.ID)
	}) {
		return
	}
	l.backgroundWork.start(func(quit context.Context) { l.startTheOthers(quit, pluginID, connectionID, key) })
}

// startTheOthers starts the other connections of the plugin whose login was refused and that use the sign-in that was just proven good.
func (l *connectionLife) startTheOthers(quit context.Context, pluginID, provenID, key string) {
	// The list may be older than the configuration it was read from, which is what says that a start asks nobody.
	if _, err := l.loadConnections(invocation.HostContext(quit), pluginID, true, l.loadConfiguredConnections); err != nil {
		telemetryutil.LogError(quit, l.logger, logging.LevelWarn, "connections were not read before the others of a sign-in", err, "pluginID", pluginID)
		return
	}
	if l.sharedSignIn(pluginID, provenID) != key {
		return // Another sign-in than the one that was proven.
	}
	var refused []string
	for _, connection := range l.connectionBook.getConnections(pluginID) {
		id := connection.ID
		// Only what was refused for a login, and never what a person disconnected or what points elsewhere now.
		if id != provenID && connection.UnpromptedSignIn == key && l.loginWasRefused(pluginID, id) && l.mayStart(pluginID, id) == nil {
			refused = append(refused, id)
		}
	}
	slices.SortStableFunc(refused, func(a, b string) int {
		return -cmp.Compare(boolRank(l.sources().followedByWindow(pluginID, a)), boolRank(l.sources().followedByWindow(pluginID, b)))
	})
	turns := make(chan struct{}, comebacksAtOnce)
	for _, id := range refused {
		entry := healthKey{pluginID, id}
		l.signInProofs.mu.Lock()
		if l.signInProofs.proven == nil {
			l.signInProofs.proven = make(map[healthKey]string)
		}
		l.signInProofs.proven[entry] = key
		l.signInProofs.mu.Unlock()
		select {
		case turns <- struct{}{}:
		case <-quit.Done():
			return
		}
		l.backgroundWork.start(func(quit context.Context) {
			defer func() {
				l.signInProofs.mu.Lock()
				delete(l.signInProofs.proven, entry)
				l.signInProofs.mu.Unlock()
				<-turns
			}()
			if _, err := l.startByItself(quit, pluginID, id); err != nil {
				telemetryutil.LogError(quit, l.logger, logging.LevelDebug, "a connection did not come back with its sign-in", err, "pluginID", pluginID, "connection_id", id)
			}
		})
	}
}

// loginWasRefused says that a sign-in is what the connection waits for.
func (l *connectionLife) loginWasRefused(pluginID, connectionID string) bool {
	refusal := l.connectionBook.refusedOnce(pluginID, connectionID)
	return refusal != nil && refusal.Code == unauthorizedCode
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
