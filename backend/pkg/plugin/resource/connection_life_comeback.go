package resource

import (
	"cmp"
	"context"
	"maps"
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

// The connections of a plugin end with its process, though nobody disconnected them. When it dies, or is reloaded or updated, the host
// notes which were on (PluginGone), and starts each once when the plugin is up. From before the plugin can be asked until then they read
// PENDING (ExpectStart), so a page waits and starts none itself, and whoever starts one first has made that start.
//
// mayStartByItself is asked right before each start that nobody asked for, whatever was noted earlier. The host repeats no start that failed,
// and what a person ends in the meantime (a disconnect, the plugin turned off, a removal) is owed nothing any more.
//
// The start itself can be what kills the plugin: from death to death the host waits longer, and after comebackPauses it holds the
// connections as a disconnect does. Only a person's Connect starts them then.

const (
	// comebackForget is how long a plugin runs until its earlier deaths no longer count.
	comebackForget = 5 * time.Minute
	// comebacksAtOnce is how many of a plugin's connections are started at a time.
	comebacksAtOnce = 4
	// comebackTurn is how long a start keeps the next one waiting: a login can wait for a person for minutes.
	comebackTurn = 15 * time.Second
	// pluginKeepsStopping is what a connection says that the host no longer starts.
	pluginKeepsStopping = "Plugin keeps stopping"
)

// comebackPauses is how long the host waits after each death in a row, from the plugin's start.
func comebackPauses() []time.Duration { return []time.Duration{0, 5 * time.Second, 30 * time.Second} }

// comeback is what is noted of one plugin.
type comeback struct {
	deaths int
	died   time.Time
	// afterDeath says that the last end was a death, and not one that a load follows.
	afterDeath bool
	// on are the connections that are still to be started, and whether a window read them.
	on map[string]bool
}

type comebacks struct {
	// mu is taken before connsMu, health.mu and targetsMu: PluginGone asks under it whether a connection may be started, which can read the
	// plugin's store. Take none of those before it.
	mu      sync.Mutex
	plugins map[string]*comeback
	// removed counts, by plugin, how often it was uninstalled: what a start of before learns is not kept for the next.
	removed map[string]uint64
}

func (of *comebacks) removalsOf(pluginID string) uint64 {
	of.mu.Lock()
	defer of.mu.Unlock()
	return of.removed[pluginID]
}

// unlessRemoved runs keep unless the plugin was uninstalled since removalsOf answered seen. An uninstall waits for it.
func (of *comebacks) unlessRemoved(pluginID string, seen uint64, keep func()) {
	of.mu.Lock()
	defer of.mu.Unlock()
	if of.removed[pluginID] == seen {
		keep()
	}
}

// PluginGone notes which connections of the plugin are on, just before they end with it: died says that its process did, else a load of
// the plugin follows. It is told again of one end without harm, except of a death.
func (l *connectionLife) PluginGone(pluginID string, died bool) {
	// An open run may not say that it goes on for as long as the plugin once asked to wait.
	defer l.tellRuns(pluginID, "")
	l.connectionBook.keepRefusedLogins(pluginID)
	l.endExpected(pluginID)
	l.connectionBook.connsMu.RLock()
	listed := slices.Collect(maps.Keys(l.connectionBook.lostConnections[pluginID])) // A read of the list that failed as the plugin died emptied it.
	for i := range l.connectionBook.connections[pluginID] {
		listed = append(listed, l.connectionBook.connections[pluginID][i].ID)
	}
	l.connectionBook.connsMu.RUnlock()
	on := make(map[string]bool)
	for _, id := range listed {
		if l.loginOpen(pluginID, id) && l.connectionBook.refusedOnce(pluginID, id) == nil {
			_ = l.connectionBook.keepOpenLogin(pluginID, id)
		}
		if l.generations.connectionStarted(pluginID, id) {
			on[id] = l.sources().followedByWindow(pluginID, id)
		}
	}
	now := l.connectionBook.health.clock()
	l.comebacks.mu.Lock()
	defer l.comebacks.mu.Unlock()
	noted := l.comebacks.plugins[pluginID]
	if noted == nil {
		if l.comebacks.plugins == nil {
			l.comebacks.plugins = make(map[string]*comeback)
		}
		noted = &comeback{deaths: 0, died: time.Time{}, afterDeath: false, on: make(map[string]bool)}
		l.comebacks.plugins[pluginID] = noted
	}
	maps.Copy(noted.on, on)
	maps.DeleteFunc(noted.on, func(id string, _ bool) bool { return l.onlyByPerson(pluginID, id) != nil })
	if !died {
		return
	}
	if now.Sub(noted.died) >= comebackForget {
		noted.deaths = 0
	}
	noted.deaths++
	noted.died, noted.afterDeath = now, true
}

// PluginTurnedOff says that a person ends the plugin: nothing of it comes back by itself, whenever it is turned on again.
func (l *connectionLife) PluginTurnedOff(pluginID string) {
	l.comebacks.mu.Lock()
	if noted := l.comebacks.plugins[pluginID]; noted != nil {
		clear(noted.on)
		noted.afterDeath = false
	}
	l.comebacks.mu.Unlock()
	l.endExpected(pluginID)
}

// endExpected ends what is said of starts of the host that follow: the plugin ends before them. A person's own is theirs to end.
func (l *connectionLife) endExpected(pluginID string) {
	l.expectedStarts.Range(func(key, value any) bool {
		if of, ok := value.(*expectedStart); ok && of.key.plugin == pluginID && !of.pressed {
			l.expectedStarts.CompareAndDelete(key, value)
		}
		return true
	})
}

// onlyByPerson is why the connection is started by nobody but a person: its login is refused, by a single check too, or was not finished, it
// is held, or it points elsewhere now. Nil: it is not.
func (l *connectionLife) onlyByPerson(pluginID, connectionID string) error {
	if refusal := l.connectionBook.refusedOnce(pluginID, connectionID); refusal != nil {
		return refusal
	}
	return l.mayStart(pluginID, connectionID)
}

// mayStartByItself is the one question of whether a start may be made now that nobody pressed. It answers the failure that stands, where
// that is why not.
func (l *connectionLife) mayStartByItself(pluginID, connectionID string) error {
	// A sign-in that was proven good since is the one reason to start what was refused.
	proven := l.signInProven(pluginID, connectionID)
	if err := l.onlyByPerson(pluginID, connectionID); err != nil && (!proven || l.mayStart(pluginID, connectionID) != nil) {
		return err
	}
	if !slices.ContainsFunc(l.connectionBook.getConnections(pluginID), hasID(connectionID)) {
		return resource.NewError("NOT_FOUND", "")
	}
	if _, err := l.generations.getProvider(pluginID); err != nil {
		return err
	}
	now, loggingIn := l.connectionBook.health.clock(), l.LoginPending(pluginID, connectionID)
	l.connectionBook.connsMu.RLock()
	defer l.connectionBook.connsMu.RUnlock()
	failure := l.connectionBook.startFailures[pluginID][connectionID]
	switch {
	case failure != nil && (loggingIn || !proven && now.Before(l.connectionBook.startPauses[healthKey{pluginID, connectionID}].until)):
		return failure
	case loggingIn: // Another login would open beside the one that is not done.
		return resource.NewError(applyConflictCode, "")
	}
	return nil
}

// MayStartByItself is mayStartByItself, for what a window asks.
func (l *connectionLife) MayStartByItself(pluginID, connectionID string) error {
	return l.mayStartByItself(pluginID, connectionID)
}

const (
	startPauseFirst   = 30 * time.Second
	startPauseLongest = 10 * time.Minute
	startPauseGrowth  = 2
)

// startPause is how long nobody but a person starts a connection again after its start failed, in any window. It grows from failure to
// failure, and a press ends it.
type startPause struct {
	wait  time.Duration
	until time.Time
}

// pauseStartsLocked is told of a start that failed. The caller holds connsMu.
func (b *connectionBook) pauseStartsLocked(pluginID, connectionID string) {
	key := healthKey{pluginID, connectionID}
	wait := min(max(startPauseFirst, startPauseGrowth*b.startPauses[key].wait), startPauseLongest)
	if b.startPauses == nil {
		b.startPauses = make(map[healthKey]startPause)
	}
	b.startPauses[key] = startPause{wait: wait, until: b.health.clock().Add(wait)}
}

func (b *connectionBook) endStartPause(pluginID, connectionID string) {
	b.connsMu.Lock()
	delete(b.startPauses, healthKey{pluginID, connectionID})
	b.connsMu.Unlock()
}

type byItselfKey struct{}

type byPressKey struct{}

// ByPress marks a start that a person pressed on a button of the host. Only such a one starts a connection whose login is refused or not
// finished, whenever it comes.
func ByPress(ctx context.Context) context.Context {
	return context.WithValue(ctx, byPressKey{}, true)
}

func startsByPress(ctx context.Context) bool { return ctx.Value(byPressKey{}) != nil }

// byItself marks a start that nobody pressed: mayStartByItself decides it.
func byItself(ctx context.Context) context.Context {
	return context.WithValue(ctx, byItselfKey{}, true)
}

// startByItself starts a connection that nobody asked for. Whether it may is asked inside the start, once no other start of it runs.
func (l *connectionLife) startByItself(ctx context.Context, pluginID, connectionID string) (types.ConnectionStatus, error) {
	return l.startConnection(byItself(invocation.HostContext(ctx)), pluginID, connectionID, nil)
}

func startsByItself(ctx context.Context) bool { return ctx.Value(byItselfKey{}) != nil }

// returning is a connection that the host is to start.
type returning struct {
	id       string
	expected *expectedStart
}

// comingBack are the connections that the host starts once the plugin has listed them, those that a window shows first, and how long it
// waits before. They read PENDING from now on. The names are of those that it starts no more, which are held from now on.
// generation is the process that starts.
func (l *connectionLife) comingBack(pluginID string, generation *pluginState) ([]returning, []string, time.Duration) {
	l.comebacks.mu.Lock()
	defer l.comebacks.mu.Unlock()
	noted := l.comebacks.plugins[pluginID]
	if noted != nil {
		generation.follows = noted.died
	}
	if noted == nil || len(noted.on) == 0 {
		return nil, nil, 0
	}
	ids := slices.SortedFunc(maps.Keys(noted.on), func(a, b string) int {
		if noted.on[a] != noted.on[b] {
			if noted.on[a] {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	pause := time.Duration(0)
	if noted.afterDeath {
		pauses := comebackPauses()
		if noted.deaths > len(pauses) {
			clear(noted.on)
			return nil, slices.DeleteFunc(ids, func(id string) bool {
				_, first := l.heldConnections.add(heldConnection{pluginID, id})
				return !first // A person disconnected it while the host waited.
			}), 0
		}
		pause = pauses[noted.deaths-1]
	}
	back := make([]returning, 0, len(ids))
	for _, id := range ids {
		back = append(back, returning{id: id, expected: l.expectStart(pluginID, id, false)})
	}
	return back, nil, pause
}

// cameBack ends what is owed to a connection.
func (l *connectionLife) cameBack(pluginID, connectionID string) {
	l.comebacks.mu.Lock()
	defer l.comebacks.mu.Unlock()
	noted := l.comebacks.plugins[pluginID]
	if noted != nil {
		delete(noted.on, connectionID)
	}
}

// bringBack starts the connections of the plugin that is up again, a few at a time.
func (l *connectionLife) bringBack(pluginID string, generation *pluginState, back []returning, pause time.Duration) {
	listed := l.connectionBook.getConnections(pluginID)
	// A stop ends the generation before it takes its list: a list read while it has not ended is the generation's.
	if generation.ctx.Err() != nil {
		for _, one := range back {
			one.expected.end()
		}
		return // The plugin ended meanwhile: what it is owed stays owed.
	}
	l.comebacks.mu.Lock()
	// The plugin is up: its next end can be another. A death noted since it began is this one's, and keeps its pause.
	if noted := l.comebacks.plugins[pluginID]; noted != nil && noted.died.Equal(generation.follows) {
		noted.afterDeath = false
	}
	l.comebacks.mu.Unlock()
	back = slices.DeleteFunc(back, func(one returning) bool {
		gone := !slices.ContainsFunc(listed, hasID(one.id))
		if gone {
			one.expected.end()
			l.cameBack(pluginID, one.id)
		}
		return gone
	})
	if len(back) == 0 {
		return
	}
	queue := make(chan returning, len(back))
	for _, one := range back {
		queue <- one
	}
	close(queue)
	var turns func(quit context.Context)
	turns = func(quit context.Context) {
		for one := range queue {
			next := l.connectionBook.health.schedule(comebackTurn, func() { l.backgroundWork.start(turns) })
			l.bringOneBack(quit, pluginID, generation, one)
			next()
		}
	}
	begin := func() {
		for range min(comebacksAtOnce, len(back)) {
			l.backgroundWork.start(turns)
		}
	}
	if pause == 0 {
		begin()
		return
	}
	l.connectionBook.health.schedule(pause, begin)
}

func (l *connectionLife) bringOneBack(quit context.Context, pluginID string, generation *pluginState, one returning) {
	defer one.expected.end()
	if generation.ctx.Err() != nil {
		return // The plugin ended meanwhile: the connection is owed its start still.
	}
	if one.expected.stands() {
		removals := l.comebacks.removalsOf(pluginID)
		status, err := l.startByItself(quit, pluginID, one.id)
		isRefused := status.Status == types.ConnectionStatusUnauthorized || (err != nil && apperror.ForResource(err, "").Code == unauthorizedCode)
		if isRefused && !l.generations.connectionStarted(pluginID, one.id) {
			// Also where the plugin ended before the answer was taken, and not where it was uninstalled meanwhile.
			l.comebacks.unlessRemoved(pluginID, removals, func() { l.connectionBook.keepRefusal(pluginID, one.id, loginRefusal()) })
		} else if err != nil && (generation.ctx.Err() != nil || (generation.backend != nil && generation.backend.Exited())) {
			return // Its plugin died of it, or beside it.
		}
		if err != nil {
			telemetryutil.LogError(quit, l.logger, logging.LevelWarn, "a connection did not come back with its plugin", err, "pluginID", pluginID, "connection_id", one.id)
		}
	}
	l.cameBack(pluginID, one.id)
}

// holdStopped says of connections that are held since their plugin started that it keeps stopping.
func (l *connectionLife) holdStopped(pluginID string, generation *pluginState, connectionIDs []string) {
	// Of the class of a plugin that failed: a server that does not answer is another thing, and is told as such.
	failure := apperror.ForResource(resource.NewError(providerErrorCode, ""), "")
	failure.Detail, failure.Err = pluginKeepsStopping, nil
	for _, id := range connectionIDs {
		listed := l.connectionBook.getConnections(pluginID)
		if generation.ctx.Err() != nil {
			return // As in bringBack: a list that is gone with its plugin releases nothing.
		}
		if !slices.ContainsFunc(listed, hasID(id)) {
			l.ReleaseConnection(pluginID, id)
			continue
		}
		// Under the lock that a stop takes the generation under: a plugin that replaced it hears nothing of the hold.
		l.generations.pluginsMu.RLock()
		isCurrent, name := l.generations.plugins[pluginID] == generation && generation.ctx.Err() == nil, ""
		if isCurrent {
			name = l.connectionBook.keepStartFailure(pluginID, id, failure)
		}
		l.generations.pluginsMu.RUnlock()
		if !isCurrent {
			return
		}
		l.emitHeld(heldConnection{pluginID, id}, true)
		l.connectionBook.emitConnectionStatus(ConnectionStatusPayload{
			PluginID: pluginID, ConnectionID: id, Status: string(types.ConnectionStatusFailed), Name: name, Error: failure, Since: nil,
		})
	}
}

// keptRefusal is why only a person starts a connection, and what it connected with then: another login is not refused.
type keptRefusal struct {
	failure    *apperror.AppError
	connection types.Connection
}

// maxRefusedLogins bounds what is kept of one plugin.
const maxRefusedLogins = 1024

// loginUnfinished is the failure of a last start that ended while its login was open. Another start would open another login. Nil: it did not.
func (b *connectionBook) loginUnfinished(pluginID, connectionID string) *apperror.AppError {
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	return b.loginUnfinishedLocked(pluginID, connectionID)
}

// loginUnfinishedLocked is loginUnfinished. The caller holds connsMu.
func (b *connectionBook) loginUnfinishedLocked(pluginID, connectionID string) *apperror.AppError {
	failure := b.startFailures[pluginID][connectionID]
	if failure == nil {
		failure = b.refusedLogins[pluginID][connectionID].failure
	}
	if failure == nil || failure.Code != applyConflictCode {
		return nil
	}
	return failure
}

// refusedOnce is LoginRefused, and counts a single check too, which a window has told as a sign-in already, and a login that was not
// finished.
func (b *connectionBook) refusedOnce(pluginID, connectionID string) *apperror.AppError {
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	return b.refusedOnceLocked(pluginID, connectionID)
}

// refusedOnceLocked is refusedOnce. The caller holds connsMu.
func (b *connectionBook) refusedOnceLocked(pluginID, connectionID string) *apperror.AppError {
	if refusal := cmp.Or(b.loginRefusedLocked(pluginID, connectionID), b.loginUnfinishedLocked(pluginID, connectionID)); refusal != nil {
		return refusal
	}
	b.health.mu.Lock()
	entry := b.health.entries[healthKey{pluginID, connectionID}]
	refused := entry != nil && entry.refusals > 0
	b.health.mu.Unlock()
	if !refused {
		return nil
	}
	return loginRefusal()
}

func loginRefusal() *apperror.AppError {
	refusal := apperror.ForResource(resource.NewError(unauthorizedCode, ""), "")
	refusal.Err = nil
	return refusal
}

// keepRefusedLogins keeps of each listed connection, through a stop of the plugin and a list without it, what only a person ends: that a login
// is refused, and why the host holds a connection. Pages start by themselves what they find stopped.
func (b *connectionBook) keepRefusedLogins(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.keepRefusedLoginsLocked(pluginID)
}

// keepRefusedLoginsLocked is keepRefusedLogins. The caller holds connsMu, and drops rows only after it.
func (b *connectionBook) keepRefusedLoginsLocked(pluginID string) {
	for _, connection := range b.connections[pluginID] {
		b.keepRefusedLoginLocked(pluginID, connection)
	}
}

func (b *connectionBook) keepRefusedLoginLocked(pluginID string, connection types.Connection) {
	if refusal := b.refusalToKeepLocked(pluginID, connection.ID); refusal != nil {
		b.keepRefusedLocked(pluginID, connection, refusal)
	} else {
		delete(b.refusedLogins[pluginID], connection.ID)
	}
}

// refusalToKeepLocked is why only a person may start a listed connection: its login is refused, or the host holds it. Nil: it is not so.
// The caller holds connsMu.
func (b *connectionBook) refusalToKeepLocked(pluginID, connectionID string) *apperror.AppError {
	refusal := b.refusedOnceLocked(pluginID, connectionID)
	if refusal == nil && b.held(pluginID, connectionID) {
		refusal = b.startFailures[pluginID][connectionID]
	}
	return refusal
}

// refusedBefore is why only a person may start a connection, and what the checks know where they found it. checks is nil where a start did.
type refusedBefore struct {
	failure *apperror.AppError
	checks  *healthEntry
}

// refusedOf is what is known of those of the connections that only a person may start.
func (b *connectionBook) refusedOf(pluginID string, connectionIDs []string) map[string]refusedBefore {
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	refused := make(map[string]refusedBefore)
	for _, id := range connectionIDs {
		if failure := b.refusalToKeepLocked(pluginID, id); failure != nil {
			refused[id] = refusedBefore{failure: failure, checks: b.healthRefused(pluginID, id)}
		}
	}
	return refused
}

// keepOpenLogin keeps that a login was open when its plugin ended, as of a start that gave up during one: only a person starts the connection
// then. It answers that failure.
func (b *connectionBook) keepOpenLogin(pluginID, connectionID string) error {
	unfinished := resource.NewError(applyConflictCode, "")
	failure := apperror.ForResource(unfinished, "")
	failure.Err = nil
	b.keepRefusal(pluginID, connectionID, failure)
	return unfinished
}

// keepRefusal keeps the refusal of a login whose answer came when the start was no longer admitted.
func (b *connectionBook) keepRefusal(pluginID, connectionID string, refusal *apperror.AppError) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	connection := types.Connection{ID: connectionID}
	for _, listed := range b.connections[pluginID] {
		if listed.ID == connectionID {
			connection = listed
		}
	}
	if b.startFailures[pluginID][connectionID] != nil {
		b.startFailures[pluginID][connectionID] = refusal // The failure of an earlier start would speak for the connection.
	}
	b.keepRefusedLocked(pluginID, connection, refusal)
}

func (b *connectionBook) keepRefusedLocked(pluginID string, connection types.Connection, refusal *apperror.AppError) {
	kept := b.refusedLogins[pluginID]
	if _, known := kept[connection.ID]; !known && len(kept) >= maxRefusedLogins {
		return
	}
	if kept == nil {
		if b.refusedLogins == nil {
			b.refusedLogins = make(map[string]map[string]keptRefusal)
		}
		kept = make(map[string]keptRefusal)
		b.refusedLogins[pluginID] = kept
	}
	kept[connection.ID] = keptRefusal{failure: refusal, connection: connection}
}

// giveRefusedLoginsLocked makes what was kept the failure of each connection that the plugin lists again, unless it connects with something
// else now. The caller holds connsMu and has just written b.connections[pluginID].
func (b *connectionBook) giveRefusedLoginsLocked(pluginID string) {
	kept := b.refusedLogins[pluginID]
	if len(kept) == 0 {
		return
	}
	for _, connection := range b.connections[pluginID] {
		refused, known := kept[connection.ID]
		if !known {
			continue
		}
		if refused.connection.Data != nil && !resource.SameConnectionClientConfig(refused.connection, connection) {
			delete(kept, connection.ID)
			continue
		}
		b.health.mu.Lock()
		_, watched := b.health.entries[healthKey{pluginID, connection.ID}]
		b.health.mu.Unlock()
		if watched || b.startFailures[pluginID][connection.ID] != nil {
			continue // What is known of it now counts.
		}
		if b.startFailures == nil {
			b.startFailures = make(map[string]map[string]*apperror.AppError)
		}
		if b.startFailures[pluginID] == nil {
			b.startFailures[pluginID] = make(map[string]*apperror.AppError)
		}
		b.startFailures[pluginID][connection.ID] = refused.failure
	}
}

// forgetRefusal ends the refusal of a connection: its login was good, or a person removed it.
func (b *connectionBook) forgetRefusal(pluginID, connectionID string) {
	b.connsMu.Lock()
	delete(b.refusedLogins[pluginID], connectionID)
	b.connsMu.Unlock()
	b.forgetStartFailure(pluginID, connectionID)
}

// forgetPlugin drops what is kept through the stops of a plugin that is removed.
func (l *connectionLife) forgetPlugin(pluginID string) {
	l.comebacks.mu.Lock()
	delete(l.comebacks.plugins, pluginID)
	if l.comebacks.removed == nil {
		l.comebacks.removed = make(map[string]uint64)
	}
	l.comebacks.removed[pluginID]++
	l.comebacks.mu.Unlock()
	l.connectionBook.forgetRefusals(pluginID)
}
