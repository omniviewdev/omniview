package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A connection that the host started is asked, by itself, whether its server still answers. The plugin's readiness
// (GetConnectionStatus) reports only the client it registered and never probes the network, so without this a server that
// went away stays CONNECTED until somebody asks. One monitor entry exists for each started connection, whatever the number
// of windows or pages that show it, so the cost is the same with one window as with five.
//
// The entry asks the plugin's CheckConnection every healthInterval, with a deadline of healthProbeTimeout and never more than
// one call at a time. A failed check changes nothing that is shown (a blip is not an outage). When the healthFailuresShown-th in a
// row fails too, the rows of the connection are told as the last known (connectionHeard, source_retry.go), and the pages keep them.
// When the server has not answered for healthLostAfter as well, or the login is refused twice, the connection is lost, and its pages
// close what they read: connectionState then reports it FAILED with the public error of what the check found and the
// time it was found (withHealth), and every window is told by the connection/status event. A connection that fails is asked again
// after 5, 10, 20, 40 and then every 60 seconds: a check can run a login helper, and a plugin does not always say that one failed.
// One whose login is refused twice in a row (UNAUTHORIZED) needs a person, and is not asked again until one acts: a window's check (Retry,
// or the window that comes back to the front) or a start. The first check that finds the connection healthy ends the loss and
// tells the windows CONNECTED. A check a window asks for (CheckConnection) is one more sample for the same entry.
//
// While a window shows a source that is kept current, the check runs every healthIntervalRead, and it runs at once when a source of
// the connection loses its server (healthSuspect): the sooner of the two bounds how long a page can say that it is live when
// nothing answers. A changed row says that the server answers, so the check then waits for healthInterval, which it never passes:
// it also asks whether the person is still let in. A source that finds its server again has a failing connection checked
// (healthReturned). The sources of the connection are told what the check finds (connectionHeard, source_retry.go), and they ask a
// server that does not answer for nothing themselves.
//
// An entry is kept only for a connection that the host took to be started: a start that ended connected makes it, and a stop,
// a failed start, a connection that leaves the list and a plugin that is unloaded remove it.

const (
	healthInterval      = 30 * time.Second
	healthIntervalRead  = 10 * time.Second
	healthRetryFirst    = 5 * time.Second
	healthRetryLongest  = 60 * time.Second
	healthProbeTimeout  = 10 * time.Second
	healthFailuresShown = 2
	// healthLostAfter is how long a server does not answer, from the start of the first check that failed, before the connection is lost.
	healthLostAfter = 15 * time.Second
	// healthSuspectSpacing is the least time between two checks that sources ask for (healthSuspect).
	healthSuspectSpacing = time.Second
	// certificateErrorCode is a server whose certificate is not verified, which may be another server than the one that was trusted: it is said without the wait a silent
	// server gets. providerErrorCode is a check that failed otherwise, on an answer.
	certificateErrorCode = "CERTIFICATE_ERROR"
	providerErrorCode    = "PROVIDER_ERROR"
)

type healthKey struct{ plugin, connection string }

type healthEntry struct {
	stop     func()
	token    uint64
	failures int
	lost     *apperror.AppError
	since    time.Time
	// inFlight is set while a timer's check is running: a window's sample then changes the counts and leaves the timing to that check.
	inFlight bool
	// offline says that the last failure was a server that does not answer, and not one that refused the login.
	offline bool
	// refusals is how many checks in a row found that the login is refused, with no other finding between, and refusedAt is when the
	// last of them was counted. One within healthRetryFirst of it is the same refusal, asked by somebody else.
	refusals  int
	refusedAt time.Time
	// outage says that the server did not answer when healthFailuresShown checks in a row or more had failed, since the last healthy one.
	outage bool
	// failing is when the first of the failures in a row began.
	failing time.Time
	// answered is when the last healthy check ended, or the connection began to be watched, and slow says that the last timed one waited healthRetryFirst or longer for it.
	answered time.Time
	slow     bool
	// told says that the sources were told that nothing answers, and confirming that one check has answered since: they are told that it does at the next.
	told       bool
	confirming bool
	// shown says that a window's own check found one of them, or another call of a window failed since the last healthy check
	// (healthShown), so that the window may show it.
	shown bool
	// pending is what the last check waited for (pendingLogin, pendingOther), empty where it was answered.
	pending string
	// looked is when an agent's call last had a refused login looked at (loginGoodAgain).
	looked time.Time
	// suspected says that a source asked for the next check, which is made then whatever the rows say.
	suspected bool
	// asked is when the last timer's check began, and due is when the next one is.
	asked, due time.Time
}

// healthMonitor is the entries and the clock they run on. Its zero value works.
type healthMonitor struct {
	// pub orders the events of changes (taken before mu, never while holding connsMu).
	pub     sync.Mutex
	mu      sync.Mutex
	entries map[healthKey]*healthEntry
	seq     uint64
	// after runs f once after d and answers the function that cancels it. Default: time.AfterFunc.
	after func(d time.Duration, f func()) (cancel func())
	now   func() time.Time
}

func (m *healthMonitor) schedule(d time.Duration, f func()) func() {
	if m.after != nil {
		return m.after(d, f)
	}
	timer := time.AfterFunc(d, f)
	return func() { timer.Stop() }
}

func (m *healthMonitor) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// wait is how long the entry waits for its next check: the interval while healthy, which is shorter while a window reads the
// connection, else the backoff.
func (e *healthEntry) wait(read bool) time.Duration {
	if e.failures == 0 {
		if read {
			return healthIntervalRead
		}
		return healthInterval
	}
	wait := healthRetryFirst
	for i := 1; i < e.failures && wait < healthRetryLongest; i++ {
		wait *= 2
	}
	return min(wait, healthRetryLongest)
}

// needsPerson says that the login of the connection is refused: only a person can change that.
func (e *healthEntry) needsPerson() bool { return e.refusals >= healthFailuresShown }

// healthRefused is a copy of what the checks know of a connection whose login they found refused, nil for any other. No check of it is due.
func (b *connectionBook) healthRefused(pluginID, connectionID string) *healthEntry {
	b.health.mu.Lock()
	defer b.health.mu.Unlock()
	entry := b.health.entries[healthKey{pluginID, connectionID}]
	if entry == nil || !entry.needsPerson() {
		return nil
	}
	known := *entry
	known.stop, known.inFlight = nil, false
	return &known
}

// healthPutBack has a connection that is listed again read as healthRefused found it. known can be nil.
func (b *connectionBook) healthPutBack(pluginID, connectionID string, known *healthEntry) {
	key := healthKey{pluginID, connectionID}
	b.connsMu.RLock()
	defer b.connsMu.RUnlock()
	if known == nil || !slices.ContainsFunc(b.connections[pluginID], hasID(connectionID)) {
		return
	}
	b.health.mu.Lock()
	defer b.health.mu.Unlock()
	if b.health.entries[key] == nil {
		b.health.entries[key] = known
	}
}

// arm schedules the entry's next check. The caller holds m.mu, and asked before whether a window reads the connection.
func (l *connectionLife) healthArm(key healthKey, entry *healthEntry, read bool) {
	if entry.needsPerson() {
		if entry.stop != nil {
			entry.stop()
			entry.stop = nil
		}
		return
	}
	l.healthArmAfter(key, entry, entry.wait(read))
}

func (l *connectionLife) healthArmAfter(key healthKey, entry *healthEntry, wait time.Duration) {
	if entry.stop != nil {
		entry.stop()
	}
	m := &l.connectionBook.health
	m.seq++
	token := m.seq
	entry.token = token
	entry.due = m.clock().Add(wait)
	entry.stop = m.schedule(wait, func() { l.healthProbe(key, token) })
}

// healthSooner brings the next check of a connection that is healthy, or that fails, forward to be made after wait, unless one runs
// or is due by then. The monitor's lock is the last that it takes, so a source calls it under its own.
func (l *connectionLife) healthSooner(pluginID, connectionID string, failing bool, wait func(entry *healthEntry, now time.Time) time.Duration) {
	key := healthKey{pluginID, connectionID}
	m := &l.connectionBook.health
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.entries[key]
	if entry == nil || entry.inFlight || entry.failures > 0 != failing {
		return
	}
	now := m.clock()
	if after := wait(entry, now); entry.stop == nil || entry.due.After(now.Add(after)) {
		l.healthArmAfter(key, entry, after)
	}
}

// healthSuspect says that a source of the connection lost its server: the check that says whether the others did too is made now, and
// at most once in healthSuspectSpacing, however many sources say so.
func (l *connectionLife) healthSuspect(pluginID, connectionID string) {
	l.healthSooner(pluginID, connectionID, false, func(entry *healthEntry, now time.Time) time.Duration {
		entry.suspected = true
		return max(0, entry.asked.Add(healthSuspectSpacing).Sub(now))
	})
}

// healthReturned says that a source of the connection found its server again: the pages of a connection that fails need not wait for
// the next check.
func (l *connectionLife) healthReturned(pluginID, connectionID string) {
	l.healthSooner(pluginID, connectionID, true, func(entry *healthEntry, now time.Time) time.Duration {
		return max(0, entry.asked.Add(healthRetryFirst).Sub(now))
	})
}

// healthShown says that a call of a window failed for a reason that can pass, and is no source that the host opens again by itself: if
// the connection fails now, the window has to hear that it answers again.
func (b *connectionBook) healthShown(pluginID, connectionID string) {
	m := &b.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.entries[healthKey{pluginID, connectionID}]; entry != nil {
		entry.shown = true
	}
}

// healthRead says that a window began to show a source of the connection that is kept current.
func (l *connectionLife) healthRead(pluginID, connectionID string) {
	l.healthSooner(pluginID, connectionID, false, func(*healthEntry, time.Time) time.Duration { return healthIntervalRead })
}

// healthStanding is what the checks of a connection say of it.
type healthStanding int

const (
	// healthUnchecked is a connection that has no check: it is stopped, or was never started.
	healthUnchecked healthStanding = iota
	healthAnswers
	healthFails
)

// healthNow says how the connection stands since its last check.
func (b *connectionBook) healthNow(pluginID, connectionID string) healthStanding {
	m := &b.health
	m.mu.Lock()
	defer m.mu.Unlock()
	switch entry := m.entries[healthKey{pluginID, connectionID}]; {
	case entry == nil:
		return healthUnchecked
	case entry.failures == 0:
		return healthAnswers
	default:
		return healthFails
	}
}

// healthTrack starts watching a connection that a start has just connected. A start joins the plugin's live client and asks
// nothing of the server, so it proves nothing: a loss the entry holds stays, and the answer says so (the payload to announce
// instead of CONNECTED), and a check follows after healthRetryFirst. Only a healthy check ends a loss.
func (l *connectionLife) healthTrack(pluginID, connectionID string) *ConnectionStatusPayload {
	key := healthKey{pluginID, connectionID}
	read := l.sources().followedByWindow(pluginID, connectionID)
	m := &l.connectionBook.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[healthKey]*healthEntry)
	}
	entry := m.entries[key]
	if entry == nil {
		entry = new(healthEntry)
		entry.answered = m.clock()
		m.entries[key] = entry
	}
	if entry.failures > 0 || entry.lost != nil {
		if !entry.inFlight {
			entry.failures = max(entry.failures, 1)
			l.healthArmAfter(key, entry, healthRetryFirst)
		}
		if entry.lost != nil {
			since := entry.since
			return &ConnectionStatusPayload{
				PluginID: pluginID, ConnectionID: connectionID, Status: string(types.ConnectionStatusFailed), Name: "", Error: entry.lost, Since: &since,
			}
		}
		return nil
	}
	l.healthArm(key, entry, read)
	return nil
}

// healthUntrack stops watching a connection: it was stopped, its start failed, or it is gone.
func (b *connectionBook) healthUntrack(pluginID, connectionID string) {
	key := healthKey{pluginID, connectionID}
	m := &b.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.entries[key]; entry != nil {
		if entry.stop != nil {
			entry.stop()
		}
		delete(m.entries, key)
	}
}

// healthPruneLocked stops watching every connection of the plugin that its list no longer holds. The caller holds connsMu
// and has just written b.connections[pluginID].
func (b *connectionBook) healthPruneLocked(pluginID string) {
	m := &b.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) == 0 {
		return
	}
	listed := make(map[string]struct{}, len(b.connections[pluginID]))
	for i := range b.connections[pluginID] {
		listed[b.connections[pluginID][i].ID] = struct{}{}
	}
	for key, entry := range m.entries {
		if key.plugin != pluginID {
			continue
		}
		if _, ok := listed[key.connection]; !ok {
			if entry.stop != nil {
				entry.stop()
			}
			delete(m.entries, key)
		}
	}
}

// What a check that answered PENDING waited for. A plugin from before the SDK's WaitsFor says that it is a login by its details (loggingDetails).
const (
	pendingLogin   = "login"
	pendingOther   = "connecting"
	loggingDetails = "Logging in"
)

// LoginPending says that a connection waits for its login: it is started, or its start waits for it or gave up while the login goes on.
func (l *connectionLife) LoginPending(pluginID, connectionID string) bool {
	if l.startWaitsForLogin(pluginID, connectionID) {
		return true
	}
	l.connectionBook.connsMu.RLock()
	failure := l.connectionBook.startFailures[pluginID][connectionID]
	l.connectionBook.connsMu.RUnlock()
	if failure != nil {
		return failure.Code == applyConflictCode
	}
	l.connectionBook.health.mu.Lock()
	defer l.connectionBook.health.mu.Unlock()
	entry := l.connectionBook.health.entries[healthKey{pluginID, connectionID}]
	return entry != nil && entry.pending == pendingLogin
}

// connectionLost reports whether a connection is told as lost.
func (b *connectionBook) connectionLost(pluginID, connectionID string) bool {
	b.health.mu.Lock()
	defer b.health.mu.Unlock()
	entry := b.health.entries[healthKey{pluginID, connectionID}]
	return entry != nil && entry.lost != nil
}

// withHealth says that a connection the plugin reports CONNECTED is not answering, where the plugin's own report cannot: it
// reads FAILED with the public error of what the last checks found, and since when. It runs after withStartFailure, which
// leaves a CONNECTED connection alone.
func (b *connectionBook) withHealth(pluginID string, state *ConnectionState) {
	if state.Readiness != types.ConnectionStatusConnected {
		return
	}
	m := &b.health
	m.mu.Lock()
	entry := m.entries[healthKey{pluginID, state.Connection.ID}]
	var lost *apperror.AppError
	var since time.Time
	if entry != nil {
		lost, since = entry.lost, entry.since
		if lost == nil {
			state.Pending = entry.pending
		}
	}
	m.mu.Unlock()
	if lost == nil {
		return
	}
	state.Readiness = types.ConnectionStatusFailed
	state.ReadinessError = lost
	state.ReadinessSince = &since
}

type healthVerdict int

const (
	healthSkip healthVerdict = iota
	// healthPending is a check that is not done, such as one that waited for a login: it says nothing of the server.
	healthPending
	healthOK
	healthDown
)

// healthFinding is what one check found: the verdict, and for a failure the class of the public error (a resource error code), for one that is not
// done what it waits for.
type healthFinding struct {
	verdict healthVerdict
	code    string
	// waited is how long the check waited for its answer, when the host measured it.
	waited time.Duration
}

const timeoutCode = "TIMEOUT"

// ranOutOfTime says that a check ended by a time limit, and not by an answer.
func ranOutOfTime(status types.ConnectionStatus, err error) bool {
	return err != nil && resource.ErrorCode(err) == timeoutCode || err == nil && status.Status == types.ConnectionStatusTimeout
}

// healthFindingOf reads what a check answered. A check that was cancelled, or whose plugin process is gone (the crash path
// answers for that), says nothing of the server. DISCONNECTED, PENDING and UNKNOWN say the plugin holds no client now, which the
// list says on its own. A check that did not answer in time, or any other failure, is a server that does not answer.
func healthFindingOf(status types.ConnectionStatus, err error) healthFinding {
	if err != nil {
		if errors.Is(err, context.Canceled) || isConnectionError(err) {
			return healthFinding{verdict: healthSkip, code: "", waited: 0}
		}
		switch resource.ErrorCode(err) {
		case unauthorizedCode:
			return healthFinding{healthDown, unauthorizedCode, 0}
		case errorCodeForbidden:
			return healthFinding{healthDown, errorCodeForbidden, 0}
		case certificateErrorCode:
			return healthFinding{healthDown, certificateErrorCode, 0}
		}
		return healthFinding{healthDown, sourceReadUnavailableCode, 0}
	}
	switch status.Status { //nolint:exhaustive // every other status is a failed check, said by the default.
	case types.ConnectionStatusConnected:
		return healthFinding{verdict: healthOK, code: "", waited: 0}
	case types.ConnectionStatusUnauthorized:
		return healthFinding{healthDown, unauthorizedCode, 0}
	case types.ConnectionStatusForbidden:
		return healthFinding{healthDown, errorCodeForbidden, 0}
	case types.ConnectionStatusPending:
		if status.WaitsFor == types.ConnectionWaitsForLogin || status.Details == loggingDetails {
			return healthFinding{verdict: healthPending, code: pendingLogin, waited: 0}
		}
		return healthFinding{verdict: healthPending, code: pendingOther, waited: 0}
	case types.ConnectionStatusDisconnected, types.ConnectionStatusUnknown:
		return healthFinding{verdict: healthSkip, code: "", waited: 0}
	// A check is asked only of a connection that was started, so its server was found: "not found" is then a lookup that failed (a plugin may still say so of one).
	case types.ConnectionStatusTimeout, types.ConnectionStatusUnavailable, types.ConnectionStatusNotFound:
		return healthFinding{healthDown, sourceReadUnavailableCode, 0}
	default: // the server answered, or was never asked for a reason that is not silence
		return healthFinding{healthDown, providerErrorCode, 0}
	}
}

// duringLogin is what a check answered, for a connection whose last word was that a login is awaited: one that ran out of time waited for that login as
// well, and says nothing of the server.
func (b *connectionBook) duringLogin(key healthKey, status types.ConnectionStatus, err error) (types.ConnectionStatus, error) {
	if !ranOutOfTime(status, err) {
		return status, err
	}
	b.health.mu.Lock()
	defer b.health.mu.Unlock()
	if entry := b.health.entries[key]; entry == nil || entry.pending != pendingLogin {
		return status, err
	}
	return types.ConnectionStatus{Connection: status.Connection, Status: types.ConnectionStatusPending, Error: "", Details: loggingDetails, WaitsFor: types.ConnectionWaitsForLogin}, nil
}

// healthProbe is the entry's timer: it asks the plugin, with a deadline, and takes the answer if the entry is still the one
// that asked.
func (l *connectionLife) healthProbe(key healthKey, token uint64) {
	m := &l.connectionBook.health
	age, changes := l.sources().changedWithin(key.plugin, key.connection, healthIntervalRead)
	m.mu.Lock()
	entry := m.entries[key]
	current := entry != nil && entry.token == token
	asked := m.clock()
	if current && changes && entry.failures == 0 && !entry.suspected && asked.Sub(entry.asked) < healthInterval {
		// The next look is when nothing will have changed for an interval, so that silence is found no later than without the change.
		l.healthArmAfter(key, entry, min(healthIntervalRead-age, entry.asked.Add(healthInterval).Sub(asked)))
		current = false
	}
	if current {
		entry.inFlight, entry.asked, entry.suspected = true, asked, false
	}
	m.mu.Unlock()
	if !current {
		return
	}
	if !l.generations.connectionStarted(key.plugin, key.connection) {
		m.mu.Lock()
		if m.entries[key] == entry {
			if entry.stop != nil {
				entry.stop()
			}
			delete(m.entries, key)
		}
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthProbeTimeout)
	defer cancel()
	ctx, end := h3StartOperation(ctx, telemetrykeys.SpanResourceHealthProbe,
		telemetrykeys.AttrProbeWorkload.String(telemetrykeys.ProbeWorkloadPeriodic))
	provider, err := l.generations.getLifecycle(ctx, key.plugin)
	var status types.ConnectionStatus
	if err == nil {
		// A check that has waited healthRetryFirst for nothing says so now, and not when it gives up.
		defer m.schedule(healthRetryFirst, func() { l.healthSilent(key, token) })()
		status, err = provider.CheckConnection(ctx, key.connection)
		l.connectionTargets.noteReplaced(key.plugin, key.connection, err)
	}
	end(&err)
	finding := healthFindingOf(l.connectionBook.duringLogin(key, status, err))
	finding.waited = m.clock().Sub(asked)
	l.healthObserve(key, token, nil, finding)
}

// healthSilent tells the sources of the connection that nothing answers, while the check that was asked with token still waits. A server that was as slow to answer the last time is slow,
// and one of which a row changed since the check began is not silent.
func (l *connectionLife) healthSilent(key healthKey, token uint64) {
	m := &l.connectionBook.health
	m.pub.Lock()
	defer m.pub.Unlock()
	m.mu.Lock()
	entry := m.entries[key]
	waiting := entry != nil && entry.token == token && entry.inFlight && !entry.slow
	var waited time.Duration
	if waiting {
		waited = m.clock().Sub(entry.asked)
	}
	m.mu.Unlock()
	if !waiting {
		return
	}
	if _, changed := l.sources().changedWithin(key.plugin, key.connection, waited); changed {
		return
	}
	m.mu.Lock()
	entry.told, entry.confirming = true, false
	m.mu.Unlock()
	l.sources().connectionHeard(key.plugin, key.connection, false, false, false)
}

// healthAnswered is when something of the connection's server last answered a check, and the zero time where it has no check.
func (b *connectionBook) healthAnswered(pluginID, connectionID string) time.Time {
	m := &b.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry := m.entries[healthKey{pluginID, connectionID}]; entry != nil {
		return entry.answered
	}
	return time.Time{}
}

// healthEntryOf is the entry a window's check belongs to, taken before the check runs: a stop and a start while it runs make
// another entry, and the check's answer says nothing of that one.
func (b *connectionBook) healthEntryOf(pluginID, connectionID string) *healthEntry {
	m := &b.health
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[healthKey{pluginID, connectionID}]
}

// loginGoodAgain asks a started connection whose login was refused whether its server takes it now. A check can run a login helper, so agents get one
// in healthRetryLongest, however often they call. A connection that is not started has nothing to ask with.
func (l *connectionLife) loginGoodAgain(ctx context.Context, pluginID, connectionID string) bool {
	m := &l.connectionBook.health
	m.mu.Lock()
	entry, now := m.entries[healthKey{pluginID, connectionID}], m.clock()
	if entry == nil || now.Sub(entry.looked) < healthRetryLongest {
		m.mu.Unlock()
		return false
	}
	entry.looked = now
	m.mu.Unlock()
	provider, err := l.generations.getLifecycle(ctx, pluginID)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	status, err := provider.CheckConnection(ctx, connectionID)
	l.healthObserveCheck(pluginID, connectionID, entry, status, err)
	l.connectionTargets.noteReplaced(pluginID, connectionID, err)
	return err == nil && status.Status == types.ConnectionStatusConnected
}

// healthObserveCheck is a check a window asked for, counted as one sample of the entry it was asked of.
func (l *connectionLife) healthObserveCheck(pluginID, connectionID string, asked *healthEntry, status types.ConnectionStatus, err error) {
	if asked == nil {
		return
	}
	l.healthObserve(healthKey{pluginID, connectionID}, 0, asked, healthFindingOf(status, err))
}

// healthObserve takes one finding. token is the timer's, which a later schedule makes stale; 0 is a sample from a window's check.
//
// A finding that announces a loss, or the end of one, changes what the host lists as connected (withHealth), so it tells the subscribers of the inventory (OnInventoryChange), as a start and a stop do. They
// are told after the order of the events is let go, as the contract of the subscribers says: the deferred call below runs after the unlock.
//
// The sources of the connection are told in the order of the events, before the next sample: that the server does not answer at the
// second failure in a row, or at the first that waited healthRetryFirst for nothing, and that it answers at the first check that finds so.
//
//nolint:gocognit,gocyclo,cyclop,funlen // one switch over the verdicts, with the in-flight rule; splitting it would scatter the lock.
func (l *connectionLife) healthObserve(key healthKey, token uint64, asked *healthEntry, finding healthFinding) {
	inventoryChanged, used, renewed := false, false, false
	defer func() {
		if renewed {
			l.proveSignIn(key.plugin, key.connection)
		}
		if inventoryChanged {
			l.inventorySubscriptions.notifyInventory()
		}
		// Once the monitor's locks are let go.
		if used {
			l.askRefused(key.plugin, key.connection, false)
		}
	}()
	read := l.sources().followedByWindow(key.plugin, key.connection)
	_, changed := l.sources().changedWithin(key.plugin, key.connection, finding.waited)
	quiet, heard, outage, once := false, false, false, false
	m := &l.connectionBook.health
	// Changes and their events are published in the order they were made: the next sample waits until this one's event is out.
	m.pub.Lock()
	defer m.pub.Unlock()
	m.mu.Lock()
	entry := m.entries[key]
	if entry == nil || (token != 0 && entry.token != token) || (token == 0 && entry != asked) {
		m.mu.Unlock()
		return
	}
	if token != 0 {
		entry.inFlight = false
	}
	sample := token == 0 && entry.inFlight
	arm := func() {
		if !sample {
			l.healthArm(key, entry, read)
		}
	}
	var announce *ConnectionStatusPayload
	pending := ""
	switch finding.verdict {
	case healthPending:
		pending = finding.code
	case healthSkip:
		pending = entry.pending
	case healthOK, healthDown:
	}
	turned := pending != entry.pending
	entry.pending = pending
	switch finding.verdict {
	case healthSkip:
		arm()
	case healthPending:
		if !sample {
			l.healthArmAfter(key, entry, healthRetryFirst)
		}
	case healthOK:
		used = read
		// A loss, or failures a window's check saw that never became one, ends here: every window is told, because one may be
		// showing the failure its own check found, or that of a call it made. Failures that only the host saw are told to nobody:
		// a window that is told CONNECTED opens everything that it reads again.
		// What was read during a login can have failed for want of it, and is read again.
		heard = entry.failures > 0 || entry.told || turned
		entry.answered = m.clock()
		if token != 0 {
			entry.slow = finding.waited >= healthRetryFirst
		}
		// One answer between silences says little: the sources that were told of one are told that it answers at the next.
		once = entry.told && !entry.confirming
		entry.confirming, entry.told = once, once
		tell := entry.failures > 0 && (entry.lost != nil || entry.shown)
		inventoryChanged = entry.lost != nil
		outage = entry.outage
		renewed = entry.refusals > 0 || entry.lost != nil && entry.lost.Code == unauthorizedCode
		entry.refusals, entry.outage = 0, false
		entry.failures, entry.lost, entry.since, entry.shown = 0, nil, time.Time{}, false
		if tell {
			announce = &ConnectionStatusPayload{PluginID: key.plugin, ConnectionID: key.connection, Status: string(types.ConnectionStatusConnected), Name: "", Error: nil, Since: nil}
		}
		switch {
		case !once:
			arm()
		case !sample:
			entry.suspected = true
			l.healthArmAfter(key, entry, healthRetryFirst)
		}
	case healthDown:
		if entry.failures == 0 {
			entry.failing = m.clock().Add(-finding.waited)
		}
		entry.failures++
		entry.shown = entry.shown || token == 0
		entry.offline = finding.code != unauthorizedCode && finding.code != errorCodeForbidden // the connection cannot be read
		entry.outage = entry.outage || entry.offline && entry.failures >= healthFailuresShown
		if now := m.clock(); finding.code != unauthorizedCode {
			entry.refusals = 0
		} else if entry.refusals == 0 || now.Sub(entry.refusedAt) >= healthRetryFirst {
			entry.refusals++
			entry.refusedAt = now
		}
		quiet = entry.offline && (entry.failures >= healthFailuresShown || finding.waited >= healthRetryFirst && !changed)
		entry.confirming = false
		entry.told = entry.told || quiet
		if entry.failures >= healthFailuresShown && (!entry.offline || finding.code == certificateErrorCode || entry.lost != nil || m.clock().Sub(entry.failing) >= healthLostAfter) {
			failure := apperror.ForResource(resource.NewError(finding.code, ""), "")
			failure.Err = nil
			if entry.lost == nil || entry.lost.Code != failure.Code {
				if entry.lost == nil {
					entry.since = m.clock()
				}
				entry.lost = failure
				inventoryChanged = true
				since := entry.since
				announce = &ConnectionStatusPayload{
					PluginID: key.plugin, ConnectionID: key.connection, Status: string(types.ConnectionStatusFailed), Name: "", Error: failure, Since: &since,
				}
			}
		}
		arm()
	}
	m.mu.Unlock()
	if renewed {
		l.connectionBook.forgetRefusal(key.plugin, key.connection) // Before a page hears of it and starts.
	}
	if announce != nil {
		l.connectionBook.emitConnectionStatus(*announce)
	}
	if turned {
		l.connectionBook.emitConnectionSync(key.plugin) // The windows read their list again. A status would have them drop what they show.
	}
	if quiet || heard {
		l.sources().connectionHeard(key.plugin, key.connection, heard, outage, once)
	}
}
