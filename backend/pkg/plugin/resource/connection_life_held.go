package resource

import (
	"cmp"
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A person's Disconnect holds a connection, in every window: until a window asks for it with ConnectConnection, the host starts it for no one,
// not for a page that finds it stopped, an auto-connect or an agent. The hold is kept in memory: a new run of the app starts as it did.
// The host holds a connection so itself where its plugin keeps stopping (connection_life_comeback.go).

type heldConnection struct{ plugin, connection string }

// connectionHolds are the connections that are held, each with how many disconnects hold it: two can overlap, and one whose stop fails takes
// back its own hold alone. Its zero value works.
type connectionHolds struct {
	mu sync.RWMutex
	by map[heldConnection]*int
}

// add holds the connection once more. The second result says that nothing held it before.
func (h *connectionHolds) add(key heldConnection) (*int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	count, before := h.by[key]
	if !before {
		if h.by == nil {
			h.by = make(map[heldConnection]*int)
		}
		count = new(int)
		h.by[key] = count
	}
	*count++
	return count, !before
}

// takeBack ends one hold of count, and says whether it was the last. A count that a person's connect ended holds nothing.
func (h *connectionHolds) takeBack(key heldConnection, count *int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.by[key] != count {
		return false
	}
	*count--
	if *count > 0 {
		return false
	}
	delete(h.by, key)
	return true
}

func (h *connectionHolds) release(key heldConnection) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.by, key)
}

func (h *connectionHolds) has(key heldConnection) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.by[key] != nil
}

// HoldConnection holds the connection, and answers the function that takes this hold back, for a disconnect that failed.
func (l *connectionLife) HoldConnection(pluginID, connectionID string) func() {
	key := heldConnection{pluginID, connectionID}
	l.cameBack(pluginID, connectionID)
	count, first := l.heldConnections.add(key)
	if first {
		l.emitHeld(key, true)
		l.connectionTargets.tellStopped(pluginID, connectionID)
		l.tellRuns(pluginID, connectionID)
	}
	return func() {
		if l.heldConnections.takeBack(key, count) {
			l.emitHeld(key, false)
		}
	}
}

// emitHeld tells every window of a hold, at once and before what a disconnect stops: a window hides the pages of the connection before
// anything they read ends. A release needs no word of its own: what follows it is told as a status.
func (l *connectionLife) emitHeld(key heldConnection, held bool) {
	l.viewOwners.connectionsChanged()
	l.connectionBook.emitter.Emit(EventConnectionHeld, ConnectionHeldPayload{PluginID: key.plugin, ConnectionID: key.connection, Held: held})
}

// ReleaseConnection lets the connection be started again.
func (l *connectionLife) ReleaseConnection(pluginID, connectionID string) {
	l.heldConnections.release(heldConnection{pluginID, connectionID})
}

// CancelStart ends the start of the connection that runs now: a stop waits for it, and a login that waits for a person can take a minute.
func (l *connectionLife) CancelStart(pluginID, connectionID string) {
	running, _ := l.runningStarts.Load(connectionCallKey{plugin: pluginID, connection: connectionID})
	if start, runs := running.(runningStart); runs {
		start.cancel()
	}
}

// runningStart is one start that runs. failed is the failure that stands meanwhile: of the start before, where nobody pressed this one.
type runningStart struct {
	cancel context.CancelFunc
	failed *apperror.AppError
	// waits says that the plugin waited for a login when it was last asked, and login that this goes on so long that it waits for a person.
	waits, login *atomic.Bool
	// answered says that the plugin answered the start as connected: its login is done, whatever an earlier question still says.
	answered *atomic.Bool
}

const (
	// loginAskedEvery is how often a plugin is asked whether the start that runs waits for a login, and loginAskedFirst how often while the start
	// is younger than loginAskedEvery: most logins open then, and nobody can be asked once the plugin has died.
	loginAskedEvery = time.Second
	loginAskedFirst = loginAskedEvery / 10
	// loginToldAfter is how long a login goes on until the windows are told. One without a person, as of a cloud's own program, is done before.
	loginToldAfter = 9 * time.Second
	// goneWithin is how long after a failed start its plugin can be found to have died: the answer fails first.
	goneWithin     = 500 * time.Millisecond
	goneAskedEvery = 10 * time.Millisecond
)

// watchLogin asks the plugin that until ctx ends, for whoever the start is made: once the plugin has died nobody can say. The windows read
// their list when a login begins to be told and when it ends. Whoever sees the browser of a login has to find who asks for it, also where
// nobody pressed.
func (l *connectionLife) watchLogin(ctx context.Context, provider resource.ConnectionReadinessProvider, pluginID, connectionID string, start runningStart) {
	ticks := time.NewTicker(loginAskedFirst)
	defer ticks.Stop()
	begun, isYoung := time.Now(), true
	var since time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
		if isYoung && time.Since(begun) >= loginAskedEvery {
			isYoung = false
			ticks.Reset(loginAskedEvery)
		}
		asking, cancel := context.WithTimeout(ctx, healthProbeTimeout)
		status, err := provider.GetConnectionStatus(asking, connectionID)
		cancel()
		if ctx.Err() != nil || err != nil {
			continue
		}
		waits := status.Status == types.ConnectionStatusPending && status.WaitsFor == types.ConnectionWaitsForLogin
		if start.waits.Swap(waits) != waits {
			since = time.Now()
		}
		told := waits && time.Since(since) >= loginToldAfter
		if start.login.Swap(told) != told {
			l.connectionBook.emitConnectionSync(pluginID)
		}
	}
}

// gone says that the process of the generation has ended, or ends just now.
func (s *pluginState) gone() bool {
	for deadline := time.Now().Add(goneWithin); s.ctx.Err() == nil && (s.backend == nil || !s.backend.Exited()); time.Sleep(goneAskedEvery) {
		if time.Now().After(deadline) {
			// It can be dead and not reaped yet: a login program that it started holds its output open.
			return s.backend != nil && !s.backend.Healthy()
		}
	}
	return true
}

// loginOpen says that a login of the connection is under way, told or not: of a start that runs, or of a connection that is up.
func (l *connectionLife) loginOpen(pluginID, connectionID string) bool {
	running, _ := l.runningStarts.Load(connectionCallKey{plugin: pluginID, connection: connectionID})
	start, runs := running.(runningStart)
	return runs && start.waits.Load() && !start.answered.Load() || l.LoginPending(pluginID, connectionID)
}

// startWaitsForLogin says that a start of the connection runs whose login waits for a person.
func (l *connectionLife) startWaitsForLogin(pluginID, connectionID string) bool {
	running, _ := l.runningStarts.Load(connectionCallKey{plugin: pluginID, connection: connectionID})
	start, runs := running.(runningStart)
	return runs && start.login.Load() && !start.answered.Load()
}

// StandingFailure is the failure that stays while a start runs that nobody pressed, for every reader: it would go and come back with each try.
// Nil: there is none, or a person's press is under way.
func (l *connectionLife) StandingFailure(pluginID, connectionID string) *apperror.AppError {
	key := connectionCallKey{plugin: pluginID, connection: connectionID}
	if l.pressExpected(key) {
		return nil
	}
	running, _ := l.runningStarts.Load(key)
	start, _ := running.(runningStart)
	return start.failed
}

// StartRuns says that a start of the connection runs now.
func (l *connectionLife) StartRuns(pluginID, connectionID string) bool {
	_, runs := l.runningStarts.Load(connectionCallKey{plugin: pluginID, connection: connectionID})
	return runs
}

// FirstStartRuns says that a start runs, or follows, of a connection that is not up.
func (l *connectionLife) FirstStartRuns(pluginID, connectionID string) bool {
	_, expected := l.expectedStarts.Load(connectionCallKey{plugin: pluginID, connection: connectionID})
	return (expected || l.StartRuns(pluginID, connectionID)) && !l.generations.connectionStarted(pluginID, connectionID)
}

// ExpectStart says that a start of the connection that a person pressed follows, from now until it begins: no reader hears between the two that it is disconnected.
// The function that it answers ends what is left where no start followed.
func (l *connectionLife) ExpectStart(pluginID, connectionID string) func() {
	return l.expectStart(pluginID, connectionID, true).end
}

// expectedStart is a start that follows. pressed says that a person asked for it, and not the host by itself.
type expectedStart struct {
	life    *connectionLife
	key     connectionCallKey
	pressed bool
}

func (l *connectionLife) expectStart(pluginID, connectionID string, pressed bool) *expectedStart {
	expected := &expectedStart{life: l, key: connectionCallKey{plugin: pluginID, connection: connectionID}, pressed: pressed}
	l.expectedStarts.Store(expected.key, expected)
	return expected
}

// pressExpected says that a start follows that a person pressed.
func (l *connectionLife) pressExpected(key connectionCallKey) bool {
	expected, _ := l.expectedStarts.Load(key)
	follows, ok := expected.(*expectedStart)
	return ok && follows.pressed
}

// stands says that no start has begun since, and nobody else is about to make one.
func (e *expectedStart) stands() bool {
	now, _ := e.life.expectedStarts.Load(e.key)
	return now == any(e)
}

func (e *expectedStart) end() {
	if e.life.expectedStarts.CompareAndDelete(e.key, e) {
		e.life.connectionBook.emitConnectionSync(e.key.plugin)
	}
}

// tellStarting tells every window that a connection is being started, and what the start replaces is gone.
func (l *connectionLife) tellStarting(pluginID, connectionID string) {
	l.connectionBook.emitConnectionStatus(ConnectionStatusPayload{
		PluginID: pluginID, ConnectionID: connectionID, Status: string(types.ConnectionStatusPending), Name: cmp.Or(l.connectionBook.connectionNameOf(pluginID, connectionID), connectionID), Error: nil, Since: nil,
	})
}

func (l *connectionLife) connectionHeld(pluginID, connectionID string) bool {
	return l.heldConnections.has(heldConnection{pluginID, connectionID})
}

// ConnectionAlsoEnds words what else a disconnect of the connection ends, in every window: its terminals and port forwards, empty where
// that is nothing. With no connection named it is what an uninstall of the plugin ends, on all of its
// connections, and the host takes the uninstall that follows as a yes to that. A window's question names them.
func (s *ServiceWrapper) ConnectionAlsoEnds(_ context.Context, pluginID string, connectionID string) (string, error) {
	if s.AlsoEnds == nil {
		return "", nil
	}
	return s.AlsoEnds(pluginID, connectionID), nil
}

// DisconnectConnection is a person's Disconnect: a stop, and the hold. With inUseOnly it is as StopConnectionInUse: it disconnects only a
// connection that operations run on, once the host has asked about them. False: nothing ran, nothing was asked and nothing was done.
func (s *ServiceWrapper) DisconnectConnection(ctx context.Context, pluginID string, connectionID string, inUseOnly bool) (bool, error) {
	release, ran, err := s.prepareEnd(ctx, pluginID, connectionID, "Disconnect", "disconnect")
	if err != nil {
		return false, err
	}
	defer release()
	if inUseOnly && !ran {
		return false, nil
	}
	return true, s.holdAndStop(ctx, pluginID, connectionID)
}

// holdAndStop holds the connection before it is stopped, so that no start gets between the two.
func (s *ServiceWrapper) holdAndStop(ctx context.Context, pluginID, connectionID string) error {
	undo := s.Ctrl.HoldConnection(pluginID, connectionID)
	s.Ctrl.CancelStart(pluginID, connectionID)
	if _, err := s.Ctrl.StopConnection(s.realmContext(ctx), pluginID, connectionID); err != nil {
		undo()
		return err
	}
	return nil
}

// CancelConnection is a person's Cancel of a start. One that did not begin, such as while the question about it stands, is taken back and nothing else
// ends. One that runs is ended as Disconnect ends it, and the person is asked where more than the start ends.
func (s *ServiceWrapper) CancelConnection(ctx context.Context, pluginID string, connectionID string) error {
	if !s.Ctrl.StartRuns(pluginID, connectionID) {
		took, agreed := s.signIns.takeBack(connectionKey{pluginID, connectionID})
		if agreed {
			return s.holdAndStop(ctx, pluginID, connectionID) // Between its stop and its start: nothing is up, and the start is refused then.
		}
		if !took && s.Ctrl.FirstStartRuns(pluginID, connectionID) {
			return s.holdAndStop(ctx, pluginID, connectionID) // The host is about to start it, once its plugin is back.
		}
		if !took {
			return resource.NewError(applyConflictCode, "The start has already ended.")
		}
		return nil
	}
	if s.PrepareRestart != nil {
		release, err := s.PrepareRestart(ctx, pluginID, connectionID, "Disconnect", "disconnect")
		if err != nil {
			return err
		}
		defer release()
	}
	return s.holdAndStop(ctx, pluginID, connectionID)
}

// ConnectConnection is a person's Connect: it ends the hold of their Disconnect, and starts the connection.
func (s *ServiceWrapper) ConnectConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	defer s.Ctrl.ExpectStart(pluginID, connectionID)()
	s.Ctrl.ReleaseConnection(pluginID, connectionID)
	return s.startFresh(ByPress(ctx), pluginID, connectionID, false)
}

// StartOverConnection is ConnectConnection for a connection whose login is not done yet: that login ends, and another begins.
func (s *ServiceWrapper) StartOverConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	defer s.Ctrl.ExpectStart(pluginID, connectionID)()
	s.Ctrl.ReleaseConnection(pluginID, connectionID)
	return s.startFresh(ByPress(ctx), pluginID, connectionID, true)
}

// ConnectionHeldPayload is EventConnectionHeld's: whether the host holds the connection.
type ConnectionHeldPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Held         bool   `json:"held"`
}
