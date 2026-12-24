package checks

import (
	"slices"
	"time"
)

// The budgets of a check, in CEL cost units and counts, never in time: whether a check is stopped must not depend on the
// machine that runs it.
const (
	// PassBudget is how many CEL cost units a check may spend on each subject of one pass, on average: the budget of a pass
	// is PassBudget times the subjects it covers, so one heavy subject among light ones does not stop the check. It is the
	// plan's 50 ms of CPU for each 1,000 subjects, which is 50 µs for a subject, at the cost of a unit on the machine that
	// measured it (see DECISIONS.md, C2-5).
	PassBudget = 1000
	// BreachLimit is how many breaches within BreachWindow quarantine a check on a connection.
	BreachLimit = 3
	// BreachWindow is the sliding window, by the injected clock, in which breaches are counted.
	BreachWindow = 10 * time.Minute
	// MaxOpenFindings is how many live findings one check may hold on one connection. A check that holds more is
	// quarantined at once: a check that fires on that many objects is a wrong check, and a half of its findings would be
	// a dishonest one. 5,000 is the open findings of the memory budget.
	MaxOpenFindings = 5000
	// MaxPluginFindings is how many live findings the checks of one plugin may hold on one connection: the
	// open findings of four checks that are each at their cap. The store takes no more, and the first it has to refuse
	// quarantines every check of the plugin on the connection. A plugin can name as many objects as it likes, and every
	// check it ships can fire on each of them (and on each part, with Each): without it one plugin would choose how many
	// findings the host holds. Resolved findings have their own bound (MaxResolved).
	MaxPluginFindings = 4 * MaxOpenFindings
)

// breachKey names a check on a connection.
type breachKey struct {
	connection, check string
}

// breachLog holds the times of the latest breaches of each check on each connection. The engine's lock guards it.
type breachLog map[breachKey][]time.Time

// add records n breaches at now, and reports whether the check has now broken its budget BreachLimit times within
// BreachWindow.
func (l breachLog) add(key breachKey, n uint64, now time.Time) bool {
	cutoff := now.Add(-BreachWindow)
	times := slices.DeleteFunc(l[key], func(t time.Time) bool { return !t.After(cutoff) })
	for range min(n, BreachLimit) {
		times = append(times, now)
	}
	l[key] = times
	return len(times) >= BreachLimit
}

// breached records the breaches that a pass, or the events of one call, found in a check, and quarantines the check when it
// has broken its budget too often.
func (e *Engine) breached(c *connState, run *checkRun, n uint64) {
	if n == 0 || run.retired.Load() {
		return
	}
	now := e.ports.Clock.Now()
	e.mu.Lock()
	over := e.breaches.add(breachKey{connection: c.conn.ID, check: run.fc.ID}, n, now)
	e.mu.Unlock()
	if over {
		e.quarantine(c, QuarantineBreaches, run)
	}
}

// quarantine stops checks on a connection. Their live findings are marked stale and the sink is told, once for each. It waits
// for the turns that are recording what they found, so that none of them lifts the mark afterwards.
func (e *Engine) quarantine(c *connState, cause QuarantineCause, runs ...*checkRun) {
	stopped := false
	c.turns.Lock()
	for _, run := range runs {
		if run.quarantined.CompareAndSwap(false, true) {
			e.store.Quarantine(c.conn.ID, run.fc.ID, cause)
			stopped = true
		}
	}
	c.turns.Unlock()
	if stopped {
		e.changed(c.conn.ID)
	}
}

// capped quarantines a check that holds more live findings on a connection than one check may.
func (e *Engine) capped(c *connState, run *checkRun) {
	if e.store.Open(c.conn.ID, run.fc.ID) > MaxOpenFindings {
		e.quarantine(c, QuarantineFindings, run)
	}
}

// crowded quarantines every check of the plugins whose findings the store had no room for on a connection. Which of the
// checks of a plugin to stop would be arbitrary: its findings together are more than the store may hold, and the ones that
// it kept are not a fair half of them.
func (e *Engine) crowded(c *connState) {
	for _, plugin := range e.store.Refused(c.conn.ID) {
		e.quarantine(c, QuarantineBudget, c.runsOf(plugin)...)
	}
}

// Reenable ends the quarantine of a check on a connection, forgets its breaches and judges the objects it targets again.
// It does nothing for a check that is not quarantined, beyond forgetting the breaches.
func (e *Engine) Reenable(checkID, connection string) {
	e.mu.Lock()
	c := e.conns[connection]
	delete(e.breaches, breachKey{connection: connection, check: checkID})
	e.mu.Unlock()
	if c == nil {
		return
	}
	run := c.run(checkID)
	if run == nil || !run.quarantined.CompareAndSwap(true, false) {
		return
	}
	e.store.Release(connection, checkID)
	e.scanRuns(c, run)
	e.changed(connection)
}
