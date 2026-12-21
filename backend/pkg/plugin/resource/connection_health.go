package resource

import (
	"context"
	"errors"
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
// one call at a time. A failed check changes nothing that is shown (a blip is not an outage); the healthFailuresShown-th in a
// row marks the connection lost: connectionState then reports it FAILED with the public error of what the check found and the
// time it was found (withHealth), and every window is told by the connection/status event. A lost connection is asked again
// after 5, 10, 20, 40 and then every 60 seconds, and the first check that finds it healthy ends the loss and tells the windows
// CONNECTED. A check a window asks for (CheckConnection) is one more sample for the same entry.
//
// An entry is kept only for a connection that the host took to be started: a start that ended connected makes it, and a stop,
// a failed start, a connection that leaves the list and a plugin that is unloaded remove it.

const (
	healthInterval      = 30 * time.Second
	healthRetryFirst    = 5 * time.Second
	healthRetryLongest  = 60 * time.Second
	healthProbeTimeout  = 10 * time.Second
	healthFailuresShown = 2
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

// healthWait is how long the entry waits for its next check: the interval while healthy, else the backoff.
func healthWait(failures int) time.Duration {
	if failures == 0 {
		return healthInterval
	}
	wait := healthRetryFirst
	for i := 1; i < failures && wait < healthRetryLongest; i++ {
		wait *= 2
	}
	return min(wait, healthRetryLongest)
}

// arm schedules the entry's next check. The caller holds m.mu.
func (c *controller) healthArm(key healthKey, entry *healthEntry) {
	if entry.stop != nil {
		entry.stop()
	}
	c.healthArmAfter(key, entry, healthWait(entry.failures))
}

func (c *controller) healthArmAfter(key healthKey, entry *healthEntry, wait time.Duration) {
	if entry.stop != nil {
		entry.stop()
	}
	m := &c.health
	m.seq++
	token := m.seq
	entry.token = token
	entry.stop = m.schedule(wait, func() { c.healthProbe(key, token) })
}

// healthTrack starts watching a connection that a start has just connected. A start joins the plugin's live client and asks
// nothing of the server, so it proves nothing: a loss the entry holds stays, and the answer says so (the payload to announce
// instead of CONNECTED), and a check follows after healthRetryFirst. Only a healthy check ends a loss.
func (c *controller) healthTrack(pluginID, connectionID string) *ConnectionStatusPayload {
	key := healthKey{pluginID, connectionID}
	m := &c.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[healthKey]*healthEntry)
	}
	entry := m.entries[key]
	if entry == nil {
		entry = &healthEntry{stop: nil, token: 0, failures: 0, lost: nil, since: time.Time{}, inFlight: false}
		m.entries[key] = entry
	}
	if entry.failures > 0 || entry.lost != nil {
		if !entry.inFlight {
			entry.failures = max(entry.failures, 1)
			c.healthArmAfter(key, entry, healthRetryFirst)
		}
		if entry.lost != nil {
			since := entry.since
			return &ConnectionStatusPayload{
				PluginID: pluginID, ConnectionID: connectionID, Status: string(types.ConnectionStatusFailed), Name: "", Error: entry.lost, Since: &since,
			}
		}
		return nil
	}
	c.healthArm(key, entry)
	return nil
}

// healthUntrack stops watching a connection: it was stopped, its start failed, or it is gone.
func (c *controller) healthUntrack(pluginID, connectionID string) {
	key := healthKey{pluginID, connectionID}
	m := &c.health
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
// and has just written c.connections[pluginID].
func (c *controller) healthPruneLocked(pluginID string) {
	m := &c.health
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) == 0 {
		return
	}
	listed := make(map[string]struct{}, len(c.connections[pluginID]))
	for i := range c.connections[pluginID] {
		listed[c.connections[pluginID][i].ID] = struct{}{}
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

// withHealth says that a connection the plugin reports CONNECTED is not answering, where the plugin's own report cannot: it
// reads FAILED with the public error of what the last checks found, and since when. It runs after withStartFailure, which
// leaves a CONNECTED connection alone.
func (c *controller) withHealth(pluginID string, state *ConnectionState) {
	if state.Readiness != types.ConnectionStatusConnected {
		return
	}
	m := &c.health
	m.mu.Lock()
	entry := m.entries[healthKey{pluginID, state.Connection.ID}]
	var lost *apperror.AppError
	var since time.Time
	if entry != nil {
		lost, since = entry.lost, entry.since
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
	healthOK
	healthDown
)

// healthFinding is what one check found: the verdict, and for a failure the class of the public error (a resource error code).
type healthFinding struct {
	verdict healthVerdict
	code    string
}

// healthFindingOf reads what a check answered. A check that was cancelled, or whose plugin process is gone (the crash path
// answers for that), says nothing of the server. DISCONNECTED, PENDING and UNKNOWN say the plugin holds no client now, which the
// list says on its own. A check that did not answer in time, or any other failure, is a server that does not answer.
func healthFindingOf(status types.ConnectionStatus, err error) healthFinding {
	if err != nil {
		if errors.Is(err, context.Canceled) || isConnectionError(err) {
			return healthFinding{verdict: healthSkip, code: ""}
		}
		switch resource.ErrorCode(err) {
		case unauthorizedCode:
			return healthFinding{healthDown, unauthorizedCode}
		case errorCodeForbidden:
			return healthFinding{healthDown, errorCodeForbidden}
		}
		return healthFinding{healthDown, sourceReadUnavailableCode}
	}
	switch status.Status { //nolint:exhaustive // every other status is a failed check, said by the default.
	case types.ConnectionStatusConnected:
		return healthFinding{verdict: healthOK, code: ""}
	case types.ConnectionStatusUnauthorized:
		return healthFinding{healthDown, unauthorizedCode}
	case types.ConnectionStatusForbidden:
		return healthFinding{healthDown, errorCodeForbidden}
	case types.ConnectionStatusDisconnected, types.ConnectionStatusPending, types.ConnectionStatusUnknown:
		return healthFinding{verdict: healthSkip, code: ""}
	default:
		return healthFinding{healthDown, sourceReadUnavailableCode}
	}
}

// healthProbe is the entry's timer: it asks the plugin, with a deadline, and takes the answer if the entry is still the one
// that asked.
func (c *controller) healthProbe(key healthKey, token uint64) {
	m := &c.health
	m.mu.Lock()
	entry := m.entries[key]
	current := entry != nil && entry.token == token
	if current {
		entry.inFlight = true
	}
	m.mu.Unlock()
	if !current {
		return
	}
	if !c.connectionStarted(key.plugin, key.connection) {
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
	provider, err := c.getLifecycle(ctx, key.plugin)
	var status types.ConnectionStatus
	if err == nil {
		status, err = provider.CheckConnection(ctx, key.connection)
	}
	end(&err)
	c.healthObserve(key, token, nil, healthFindingOf(status, err))
}

// healthEntryOf is the entry a window's check belongs to, taken before the check runs: a stop and a start while it runs make
// another entry, and the check's answer says nothing of that one.
func (c *controller) healthEntryOf(pluginID, connectionID string) *healthEntry {
	m := &c.health
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[healthKey{pluginID, connectionID}]
}

// healthObserveCheck is a check a window asked for, counted as one sample of the entry it was asked of.
func (c *controller) healthObserveCheck(pluginID, connectionID string, asked *healthEntry, status types.ConnectionStatus, err error) {
	if asked == nil {
		return
	}
	c.healthObserve(healthKey{pluginID, connectionID}, 0, asked, healthFindingOf(status, err))
}

// healthObserve takes one finding. token is the timer's, which a later schedule makes stale; 0 is a sample from a window's check.
//
// A finding that announces a loss, or the end of one, changes what the host lists as connected (withHealth), so it tells the subscribers of the inventory (OnInventoryChange), as a start and a stop do. They
// are told after the order of the events is let go, as the contract of the subscribers says: the deferred call below runs after the unlock.
//
//nolint:gocognit // one switch over the verdicts, with the in-flight rule; splitting it would scatter the lock.
func (c *controller) healthObserve(key healthKey, token uint64, asked *healthEntry, finding healthFinding) {
	inventoryChanged := false
	defer func() {
		if inventoryChanged {
			c.notifyInventory()
		}
	}()
	m := &c.health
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
			c.healthArm(key, entry)
		}
	}
	var announce *ConnectionStatusPayload
	switch finding.verdict {
	case healthSkip:
		arm()
	case healthOK:
		// A loss, or failures a window's check saw that never became one, ends here: every window is told, because one may be
		// showing the failure its own check found.
		if entry.failures > 0 || entry.lost != nil {
			inventoryChanged = entry.lost != nil
			entry.failures, entry.lost, entry.since = 0, nil, time.Time{}
			announce = &ConnectionStatusPayload{PluginID: key.plugin, ConnectionID: key.connection, Status: string(types.ConnectionStatusConnected), Name: "", Error: nil, Since: nil}
		}
		arm()
	case healthDown:
		entry.failures++
		if entry.failures >= healthFailuresShown {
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
	if announce != nil {
		c.emitConnectionStatus(*announce)
	}
}
