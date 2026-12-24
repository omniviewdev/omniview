package resource

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// The rules of the record of a clearing: what the host does when a person chooses to clear the history a connection records into.
//
//   - A history is the environment its connections record, and two connections to the same system share it. The host keeps, for each
//     connection, the histories it recorded into, whatever its recording is now: a person who turned recording off clears what was
//     recorded all the same. A person clears a history from one connection, the one whose row they pressed, and is told of every other
//     that has it, because it is cleared for them too. A choice is applied only to the connections the person was shown: when others
//     share the history by then, the choice is refused and nothing is deleted.
//   - The choice is written before anything is deleted, and it is the one cut: from the moment it is written the history is closed. No read
//     reaches it, because no connection of it observes anything, and no source writes into it. What a restart does not forget is that
//     record, so a clearing that was cut goes on with the instant the history named for it, and the sources of the history wait for it.
//   - The record of older details of the history goes in the same write: whatever it asked the person, whatever the person chose, and a
//     removal that was under way, which is cancelled before it takes another step. The history holds nothing of what those were about when
//     the clearing ends.
//   - A history that is cleared again while it is being cleared is one clearing, and the person's second choice changes nothing. One that was
//     cleared is cleared again by another choice, which replaces what is kept of the first.
//   - A clearing is of a history and not of a connection: a connection that was removed meanwhile changes nothing of it, and a connection that
//     comes to the history after it ended records into what the history is then.
//   - A clearing that keeps failing leaves the history closed, which is safe and is no way out. A person may stop it when it has failed
//     graphHistoryClearStopAfter looks in a row, or when its last look found the history unavailable. The choice to stop is written first, as a
//     choice is, and the history stays closed until it has been told to abandon the pass (graphhistory.ClearRequest.Abandon) and has answered:
//     a history that still hid the environment from its readers must not be opened to the host's. Then the record says stopped, with the count of
//     the rows that were deleted, and the history is open again as it is: what the clearing had not deleted is read, what it had is gone, and
//     nothing says that the history starts later. A person who chooses to clear it again begins a clearing of its own.

var (
	// errClearNothing means a choice names a connection whose history the host does not know: it never recorded one, or it was cleared.
	errClearNothing = errors.New("graph history: no history of this connection is known")
	// errClearChanged means a choice names the connections a person was shown as sharing a history, and other connections share it by now.
	errClearChanged = errors.New("graph history: the connections that share this history changed since the person looked")
	// errClearIdle means a retry names a connection none of whose histories is being cleared.
	errClearIdle = errors.New("graph history: no clearing of this connection is under way")
	// errClearUnnamed means the record could not name every connection that recorded into a history of the connection: it keeps no more pairs of a
	// connection and a history than its limit, so a choice would delete what a connection it does not know of recorded, without its name.
	errClearUnnamed = errors.New("graph history: the record cannot name every connection that has this history")
	// errClearGoing means a choice to stop names a clearing that has not failed enough looks, and whose last look did not find the history unavailable.
	errClearGoing = errors.New("graph history: the clearing is going on")
)

// graphHistoryClearStopAfter is how many looks in a row that fail make a clearing one that a person may stop. The loop looks every ten minutes at
// most, and a person who retries makes a look each time.
const graphHistoryClearStopAfter = 3

// detailsClear is the clearing of one history: when the person chose it, the instant the history named for it, and how far it has gone.
// A history has one, the last: the clearing that ended stays as what a window says of the history until it is cleared again.
type detailsClear struct {
	Environment graphhistory.Environment `json:"environment"`
	// State is clearing until the history has said that nothing is left, and cleared after; or stopped, when the person stopped it.
	State GraphHistoryClearState `json:"state"`
	// Decided is the instant the person chose. It is what a window that has read the history compares to know that it was cleared since.
	Decided graphhistory.Instant `json:"decided"`
	// Before is the instant a clearing clears before: what began before it is deleted. It is fixed once, at the first step, by the history,
	// so that a clearing that goes on after a restart goes on with the same one. It is empty until then.
	Before graphhistory.Instant `json:"before,omitempty"`
	// Removed is how many rows the steps deleted.
	Removed int `json:"removed,omitempty"`
	// Finished is the instant the clearing ended.
	Finished graphhistory.Instant `json:"finished,omitempty"`
	// Failure is why the last step failed, empty when it did not.
	Failure GraphHistoryRemovalFailure `json:"failure,omitempty"`
	// Failed is how many looks in a row ended in a failure of the clearing: a step that failed, or a history that could not be used. A step that
	// succeeds sets it to zero. It is what makes a clearing one that a person may stop (see graphHistoryClearStopAfter).
	Failed int `json:"failed,omitempty"`
	// Stop says the person chose to stop the clearing. The history stays closed until the host has told it to abandon the pass and it has answered.
	Stop bool `json:"stop,omitempty"`
	// Covers are the connections the clearing was chosen for, which a window says it of while the history has none of them recorded. A
	// connection that came to the history while it was being cleared is one when the clearing ends.
	Covers []detailsCover `json:"covers"`
}

// detailsHistory says that a connection recorded into a history: the host keeps it, whatever the recording of the connection is, until
// the history is cleared or the connection is removed.
type detailsHistory struct {
	Plugin      string                   `json:"plugin"`
	Connection  string                   `json:"connection"`
	Environment graphhistory.Environment `json:"environment"`
}

// valid reports whether a history read from the file is one the host could have written.
func (h detailsHistory) valid() bool {
	return h.Plugin != "" && graphquery.ValidText(h.Plugin) && h.Connection != "" && graphquery.ValidText(h.Connection) && h.Environment != "" && graphhistory.ValidText(string(h.Environment))
}

// historiesOf checks the histories a document holds and returns them.
func historiesOf(document *detailsDocument) (map[detailsHistory]struct{}, error) {
	if len(document.Histories) > graphHistoryDetailsHistories {
		return nil, errDetailsRecord
	}
	histories := make(map[detailsHistory]struct{}, len(document.Histories))
	for _, history := range document.Histories {
		if _, repeated := histories[history]; repeated || !history.valid() {
			return nil, errDetailsRecord
		}
		histories[history] = struct{}{}
	}
	return histories, nil
}

// overflowedOf checks the histories a document says the record could not name every connection of, and returns them.
func overflowedOf(document *detailsDocument) (map[graphhistory.Environment]struct{}, error) {
	if len(document.Overflowed) > graphHistoryDetailsOverflowed {
		return nil, errDetailsRecord
	}
	overflowed := make(map[graphhistory.Environment]struct{}, len(document.Overflowed))
	for _, environment := range document.Overflowed {
		if _, repeated := overflowed[environment]; repeated || environment == "" || !graphhistory.ValidText(string(environment)) {
			return nil, errDetailsRecord
		}
		overflowed[environment] = struct{}{}
	}
	return overflowed, nil
}

// environmentsOf lists a set of histories in a fixed order.
func environmentsOf(set map[graphhistory.Environment]struct{}) []graphhistory.Environment {
	listed := make([]graphhistory.Environment, 0, len(set))
	for environment := range set {
		listed = append(listed, environment)
	}
	slices.Sort(listed)
	return listed
}

// knowHistoryLocked takes that a connection recorded into a history, and reports whether the record changed. A record at its limit does not
// drop the pair silently: a connection it cannot name is one that a choice to clear the history would delete the recordings of without its name. It makes
// room first, by dropping every pair of a history that no connection records into now, and when there is none to drop it keeps the history among
// the overflowed ones, which no choice can clear (see claimClear).
func (d *GraphHistoryDetailsRecord) knowHistoryLocked(plugin, connection string, environment graphhistory.Environment) bool {
	history := detailsHistory{Plugin: plugin, Connection: connection, Environment: environment}
	// A connection that was removed and records again is the same connection: it takes its entry back, and is listed as it is by its plugin.
	_, adopted := d.removed[detailsCover{Plugin: plugin, Connection: connection}]
	delete(d.removed, detailsCover{Plugin: plugin, Connection: connection})
	if _, known := d.histories[history]; known {
		return adopted
	}
	if len(d.histories) >= graphHistoryDetailsHistories && !d.makeRoomLocked() {
		return d.overflowLocked(environment) || adopted
	}
	d.histories[history] = struct{}{}
	return true
}

// makeRoomLocked drops every pair of the history that sorts first of those that no connection's plan names now, and reports whether there was
// one. The history is then one the record cannot name every connection of, which no choice can clear.
func (d *GraphHistoryDetailsRecord) makeRoomLocked() bool {
	named := make(map[graphhistory.Environment]struct{})
	for _, entry := range d.entries {
		named[entry.Environment] = struct{}{}
	}
	unnamed := make(map[graphhistory.Environment]struct{})
	for history := range d.histories {
		if _, isNamed := named[history.Environment]; !isNamed {
			unnamed[history.Environment] = struct{}{}
		}
	}
	if len(unnamed) == 0 {
		return false
	}
	dropped := environmentsOf(unnamed)[0]
	for history := range d.histories {
		if history.Environment == dropped {
			delete(d.histories, history)
		}
	}
	d.pruneRemovedLocked()
	d.overflowLocked(dropped)
	return true
}

// overflowLocked takes that the record could not name every connection of a history, and reports whether the record changed. When it cannot
// even keep that, it refuses every choice until it is opened again (see untracked).
func (d *GraphHistoryDetailsRecord) overflowLocked(environment graphhistory.Environment) bool {
	if _, already := d.overflowed[environment]; already {
		return false
	}
	if len(d.overflowed) >= graphHistoryDetailsOverflowed {
		d.untracked = true
		return false
	}
	d.overflowed[environment] = struct{}{}
	return true
}

// unnamedLocked reports whether the record could not name every connection that has one of the histories.
func (d *GraphHistoryDetailsRecord) unnamedLocked(environments ...graphhistory.Environment) bool {
	if d.untracked {
		return true
	}
	return slices.ContainsFunc(environments, func(environment graphhistory.Environment) bool {
		_, lost := d.overflowed[environment]
		return lost
	})
}

// clearPass is a clearing that is under way: the history it clears, and the instant it clears before, which is empty until its first step
// is made. A pass that the person chose to stop is one to abandon, and not one to take a step of.
type clearPass struct {
	environment graphhistory.Environment
	before      graphhistory.Instant
	stop        bool
}

func validFailure(failure GraphHistoryRemovalFailure) bool {
	switch failure {
	case "", GraphHistoryRemovalUnavailable, GraphHistoryRemovalLimit, GraphHistoryRemovalTimedOut, GraphHistoryRemovalFailed:
		return true
	}
	return false
}

// valid reports whether a clearing read from the file is one the host could have written.
func (c *detailsClear) valid() bool {
	if c.Environment == "" || !graphhistory.ValidText(string(c.Environment)) || c.Decided == "" || c.Removed < 0 || c.Failed < 0 || !validFailure(c.Failure) ||
		!validInstantOrNone(c.Decided) || !validInstantOrNone(c.Before) || !validInstantOrNone(c.Finished) || len(c.Covers) > graphHistoryDetailsCovers {
		return false
	}
	if slices.ContainsFunc(c.Covers, func(cover detailsCover) bool {
		return cover.Plugin == "" || !graphquery.ValidText(cover.Plugin) || cover.Connection == "" || !graphquery.ValidText(cover.Connection)
	}) {
		return false
	}
	switch c.State {
	case GraphHistoryClearing:
		return c.Finished == ""
	case GraphHistoryCleared, GraphHistoryClearStopped:
		return c.Finished != "" && c.Failure == "" && c.Failed == 0 && !c.Stop
	case GraphHistoryClearIdle:
	}
	return false
}

// repaired takes out of a clearing read from the file what a clearing that ended cannot hold: the choice to stop it, and the look that failed. An earlier
// build wrote a clearing that said it ended and that a person chose to stop it, when the choice came while the last step ran, and what such a file holds is
// a clearing that ended. It reports whether it changed anything. What else valid refuses is not repaired: a clearing that is under way and cannot be read
// is one whose history may be half deleted, and the host cannot know which histories were being cleared once it has set the record aside.
func (c *detailsClear) repaired() bool {
	if c.State != GraphHistoryCleared && c.State != GraphHistoryClearStopped {
		return false
	}
	changed := c.Stop || c.Failure != "" || c.Failed != 0
	c.Stop, c.Failure, c.Failed = false, "", 0
	return changed
}

func instantMicros(instant graphhistory.Instant) int64 {
	micros, _ := instant.Micros()
	return micros
}

func compareCovers(a, b detailsCover) int {
	return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
}

// trimClearsLocked brings the clearings within their limit, and reports whether it changed. A clearing that is under way is never dropped:
// the ones that ended are, the oldest first.
func (d *GraphHistoryDetailsRecord) trimClearsLocked() bool {
	if len(d.clears) <= graphHistoryDetailsClears {
		return false
	}
	ended := make([]*detailsClear, 0, len(d.clears))
	for _, cleared := range d.clears {
		if cleared.State != GraphHistoryClearing {
			ended = append(ended, cleared)
		}
	}
	slices.SortFunc(ended, func(a, b *detailsClear) int {
		return cmp.Or(cmp.Compare(instantMicros(a.Finished), instantMicros(b.Finished)), cmp.Compare(a.Environment, b.Environment))
	})
	changed := false
	for len(d.clears) > graphHistoryDetailsClears && len(ended) > 0 {
		delete(d.clears, ended[0].Environment)
		ended = ended[1:]
		changed = true
	}
	return changed
}

// historiesOfLocked lists the histories a connection recorded into, in a fixed order.
func (d *GraphHistoryDetailsRecord) historiesOfLocked(cover detailsCover) []graphhistory.Environment {
	var found []graphhistory.Environment
	for history := range d.histories {
		if history.Plugin == cover.Plugin && history.Connection == cover.Connection {
			found = append(found, history.Environment)
		}
	}
	slices.Sort(found)
	return found
}

// connectionsOfLocked lists the connections other than self that recorded into one of the histories, in a fixed order. Whether they
// record now does not matter: the history is cleared for them whether they do or not.
func (d *GraphHistoryDetailsRecord) connectionsOfLocked(environments []graphhistory.Environment, self detailsCover) []detailsCover {
	found := make(map[detailsCover]struct{})
	for history := range d.histories {
		other := detailsCover{Plugin: history.Plugin, Connection: history.Connection}
		if other != self && slices.Contains(environments, history.Environment) {
			found[other] = struct{}{}
		}
	}
	return slices.SortedFunc(maps.Keys(found), compareCovers)
}

// sharersLocked lists the connections other than self that have a history self has: the ones a choice to clear the histories of self is for, and the
// only ones its request may name. A listing says them and a choice is checked against them, from this one function, so that a window never shows a
// connection that the host then refuses, which would leave the histories of self that were cleared once uncleared for ever, and never omits one that
// the host would delete the history of.
func (d *GraphHistoryDetailsRecord) sharersLocked(self detailsCover) []detailsCover {
	return d.connectionsOfLocked(d.historiesOfLocked(self), self)
}

// dropQuestionsLocked takes out of the record what it asks and keeps about the older details of every type of a history: whatever it asked the
// person and whatever the person chose, with the outcomes of the questions before and the instant to ask the history from. A removal that was
// under way is not found by the loop after this, so it takes no further step. What stays of each type is the marker that says the host met it
// sensitive. That is about the type, not about the details, which the history no longer holds: a connection that comes to the history later
// is not asked about details nobody recorded, as it would be if the host had never met the type.
func (d *GraphHistoryDetailsRecord) dropQuestionsLocked(environment graphhistory.Environment) {
	for population, question := range d.questions {
		if population.environment == environment {
			d.questions[population] = &detailsQuestion{Environment: question.Environment, Type: question.Type, Name: question.Name, Covers: nil, Probe: "", Older: nil, Next: nil, Past: nil}
		}
	}
}

// claimClear records a person's choice to clear the history a connection recorded into: every history the record knows of it, which is
// one but for a connection whose types declare other environments. The choice is for the connections the person was shown, and is
// refused as errClearChanged when others share a history now, and as errClearNothing when the record knows none of the connection. A
// choice that comes while one of the histories of the connection is being cleared claims nothing: a clearing under way is one clearing, of
// the histories it was chosen for, and a history that the connection came to since, which no dialog named, is not deleted without a person
// having been asked about it. It is all or none, and is written to disk before it returns; when it cannot be, nothing has changed. The
// questions about the older details of each history go with it.
func (d *GraphHistoryDetailsRecord) claimClear(plugin, connection string, shown []detailsCover, now time.Time) error {
	if d == nil {
		return errClearNothing
	}
	at := graphhistory.InstantOf(now)
	self := detailsCover{Plugin: plugin, Connection: connection}
	d.mu.Lock()
	defer d.unlock()
	environments := d.historiesOfLocked(self)
	if len(environments) == 0 {
		return errClearNothing
	}
	if d.unnamedLocked(environments...) {
		return errClearUnnamed
	}
	if !slices.Equal(d.sharersLocked(self), shown) {
		return errClearChanged
	}
	if slices.ContainsFunc(environments, d.clearingLocked) {
		return nil
	}
	covers := append([]detailsCover{self}, shown...)
	slices.SortFunc(covers, compareCovers)
	clearsBefore, questionsBefore := maps.Clone(d.clears), maps.Clone(d.questions)
	for _, environment := range environments {
		d.clears[environment] = &detailsClear{Environment: environment, State: GraphHistoryClearing, Decided: at, Before: "", Removed: 0, Finished: "", Failure: "", Failed: 0, Stop: false, Covers: slices.Clone(covers)}
		d.dropQuestionsLocked(environment)
	}
	d.trimClearsLocked()
	if err := d.saveLocked(); err != nil {
		d.clears, d.questions = clearsBefore, questionsBefore
		return err
	}
	d.publishClearingLocked()
	return nil
}

// clearingIn reports whether a person chose to clear the history and the host has not finished. Nothing is read from it, and nothing is
// recorded into it, until it has. It reads the set that the last change of the clearings published, and never waits for the record.
func (d *GraphHistoryDetailsRecord) clearingIn(environment graphhistory.Environment) bool {
	if d == nil {
		return false
	}
	now := d.clearingNow.Load()
	if now == nil {
		return false
	}
	_, clearing := (*now)[environment]
	return clearing
}

func (d *GraphHistoryDetailsRecord) clearingLocked(environment graphhistory.Environment) bool {
	held := d.clears[environment]
	return held != nil && held.State == GraphHistoryClearing
}

// publishClearingLocked makes the histories that are being cleared now the ones clearingIn answers for. It is called after every change of
// the clearings that the record keeps, and not before the change is on disk: a choice that could not be written is not made.
func (d *GraphHistoryDetailsRecord) publishClearingLocked() {
	d.touchLocked()
	now := make(clearingSet)
	for environment, held := range d.clears {
		if held.State == GraphHistoryClearing {
			now[environment] = struct{}{}
		}
	}
	d.clearingNow.Store(&now)
}

// knownOfLocked lists the histories a connection has, in a fixed order: the ones it recorded into, whatever its recording is now, and the ones a
// clearing was chosen for it, which a clearing that ended keeps after the record no longer says it recorded into them.
func (d *GraphHistoryDetailsRecord) knownOfLocked(self detailsCover) []graphhistory.Environment {
	found := make(map[graphhistory.Environment]struct{})
	for history := range d.histories {
		if history.Plugin == self.Plugin && history.Connection == self.Connection {
			found[history.Environment] = struct{}{}
		}
	}
	for environment, held := range d.clears {
		if slices.Contains(held.Covers, self) {
			found[environment] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// clearingOfConnection reports whether one of the histories a connection has is being cleared: what a retry is about.
func (d *GraphHistoryDetailsRecord) clearingOfConnection(plugin, connection string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.unlock()
	return slices.ContainsFunc(d.knownOfLocked(detailsCover{Plugin: plugin, Connection: connection}), d.clearingLocked)
}

// clearedIn is the instant the person last chose to clear one of the histories, empty when none was chosen: what a window that read a
// history compares with what it read before, to know that what it holds of it is gone.
func (d *GraphHistoryDetailsRecord) clearedIn(environments []graphhistory.Environment) graphhistory.Instant {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.unlock()
	var latest graphhistory.Instant
	for _, environment := range environments {
		if held := d.clears[environment]; held != nil && instantMicros(held.Decided) > instantMicros(latest) {
			latest = held.Decided
		}
	}
	return latest
}

// nextClear returns the first clearing the person chose that is not finished and is not among skip, in a fixed order.
func (d *GraphHistoryDetailsRecord) nextClear(skip map[graphhistory.Environment]bool) (clearPass, bool) {
	var none clearPass
	if d == nil {
		return none, false
	}
	d.mu.Lock()
	defer d.unlock()
	var found *detailsClear
	for environment, held := range d.clears {
		if held.State != GraphHistoryClearing || skip[environment] {
			continue
		}
		if found == nil || cmp.Compare(environment, found.Environment) < 0 {
			found = held
		}
	}
	if found == nil {
		return none, false
	}
	return clearPass{environment: found.Environment, before: found.Before, stop: found.Stop}, true
}

// sameClearLocked returns the clearing a pass is, when the record still holds it: a clearing that finished, or that a later choice began
// again, is not the pass any more.
func (d *GraphHistoryDetailsRecord) sameClearLocked(pass clearPass) *detailsClear {
	held := d.clears[pass.environment]
	if held == nil || held.State != GraphHistoryClearing || held.Before != pass.before {
		return nil
	}
	return held
}

// stoppable reports whether a person may stop the clearing: it has failed graphHistoryClearStopAfter looks in a row, or its last look found the
// history unavailable, and nobody chose to stop it yet.
func (c *detailsClear) stoppable() bool {
	return c.State == GraphHistoryClearing && !c.Stop && (c.Failed >= graphHistoryClearStopAfter || c.Failure == GraphHistoryRemovalUnavailable)
}

// claimStop records a person's choice to stop the clearings of the histories a connection has that may be stopped (see stoppable). It is refused as
// errClearIdle when none of them is being cleared, and as errClearGoing when they are and none has failed enough. A second choice changes nothing.
// It is written to disk before it returns; when it cannot be, nothing has changed. The history stays closed: it is the loop that ends the
// clearing, once the history has abandoned the pass (see clearStopped).
func (d *GraphHistoryDetailsRecord) claimStop(plugin, connection string) error {
	if d == nil {
		return errClearIdle
	}
	d.mu.Lock()
	defer d.unlock()
	var chosen []*detailsClear
	going, stopping := false, false
	for _, environment := range d.knownOfLocked(detailsCover{Plugin: plugin, Connection: connection}) {
		held := d.clears[environment]
		if held == nil || held.State != GraphHistoryClearing {
			continue
		}
		going, stopping = true, stopping || held.Stop
		if held.stoppable() {
			chosen = append(chosen, held)
		}
	}
	switch {
	case len(chosen) > 0:
	case stopping:
		return nil
	case going:
		return errClearGoing
	default:
		return errClearIdle
	}
	for _, held := range chosen {
		held.Stop = true
	}
	if err := d.saveLocked(); err != nil {
		for _, held := range chosen {
			held.Stop = false
		}
		return err
	}
	return nil
}

// clearStopped ends a clearing that a person chose to stop, because the history has abandoned its pass: the record says stopped, with the count of
// what was deleted, and the history is open again as it is. The pairs of a connection and the history stay: what the connections recorded of it is
// there, so a person may choose to clear it again. It is on disk before the host opens the history, as the end of a clearing is.
func (d *GraphHistoryDetailsRecord) clearStopped(pass clearPass, now time.Time) steppedResult {
	if d == nil {
		return steppedGone
	}
	d.mu.Lock()
	defer d.unlock()
	held := d.sameClearLocked(pass)
	if held == nil || !held.Stop {
		return steppedGone
	}
	kept := *held
	held.State, held.Finished, held.Stop, held.Failure, held.Failed = GraphHistoryClearStopped, graphhistory.InstantOf(now), false, "", 0
	if err := d.saveLocked(); err != nil {
		*held = kept
		return steppedUnsaved
	}
	d.publishClearingLocked()
	return steppedKept
}

// steppedResult says what the record did with one step of a clearing.
type steppedResult uint8

const (
	// steppedGone: the clearing is not the one the record holds, because it ended or a later choice began another. The step changed nothing.
	steppedGone steppedResult = iota + 1
	// steppedKept: the record holds what the step did.
	steppedKept
	// steppedUnsaved: the record could not be written, and holds what it held before the step.
	steppedUnsaved
)

// clearStepped takes what one step of a clearing did, and the end of the clearing when it was the last. The first step fixes the instant the
// clearing clears before, which the history named, once. When the clearing ends the connections that recorded into the history are the ones
// it is said of, and the record no longer says that any of them recorded into it: what they record from then on is another history of the same
// environment, which is known when they record it.
//
// Two things are on disk before the host acts on them, and a write that fails gives the step back whole. The instant the clearing clears before:
// no step relies on an instant that only memory holds. And the end: the history is open again to every read and every source only when the file
// says cleared, because a file that still said clearing would, after a restart, take an instant of its own and delete what was recorded
// since. The count of a step in between is not: if its write is lost the count is short by it, and no more.
func (d *GraphHistoryDetailsRecord) clearStepped(pass clearPass, result graphhistory.ClearResult, now time.Time) steppedResult {
	if d == nil {
		return steppedGone
	}
	d.mu.Lock()
	defer d.unlock()
	held := d.sameClearLocked(pass)
	if held == nil {
		return steppedGone
	}
	kept, historiesBefore, questionsBefore, overflowedBefore, removedBefore := *held, maps.Clone(d.histories), maps.Clone(d.questions), maps.Clone(d.overflowed), maps.Clone(d.removed)
	durable := held.Before == "" || !result.More
	if held.Before == "" {
		held.Before = result.Before
	}
	held.Removed += result.Removed
	held.Failure, held.Failed = "", 0
	if !result.More {
		// A person may have chosen to stop while this step ran, which the record took because the clearing had failed before: the clearing ended
		// all the same, and a choice to stop what has ended is no choice that anything acts on. It is not kept: a file that said both is one that
		// valid refuses.
		held.State, held.Finished, held.Stop = GraphHistoryCleared, graphhistory.InstantOf(now), false
		held.Covers = d.coversWithHistoryLocked(held)
		for history := range d.histories {
			if history.Environment == pass.environment {
				delete(d.histories, history)
			}
		}
		// A removed connection has nothing left of the history to be listed for: it is forgotten, and no clearing is said of it.
		forgotten := d.pruneRemovedLocked()
		held.Covers = slices.DeleteFunc(held.Covers, func(cover detailsCover) bool { return slices.Contains(forgotten, cover) })
		// A question the host asked while the history was being cleared is about details that the clearing deleted.
		d.dropQuestionsLocked(pass.environment)
		// Every connection that records into the history from now on is named when it does: nothing of what it held is left to be deleted unnamed.
		delete(d.overflowed, pass.environment)
	}
	if !durable {
		d.saveQuietLocked()
		d.publishClearingLocked()
		return steppedKept
	}
	if err := d.saveLocked(); err != nil {
		*held, d.histories, d.questions, d.overflowed, d.removed = kept, historiesBefore, questionsBefore, overflowedBefore, removedBefore
		return steppedUnsaved
	}
	d.publishClearingLocked()
	return steppedKept
}

// coversWithHistoryLocked is the connections a clearing was chosen for and those that came to the history while it was being cleared.
func (d *GraphHistoryDetailsRecord) coversWithHistoryLocked(held *detailsClear) []detailsCover {
	covers := slices.Clone(held.Covers)
	for history := range d.histories {
		if history.Environment == held.Environment {
			covers = append(covers, detailsCover{Plugin: history.Plugin, Connection: history.Connection})
		}
	}
	slices.SortFunc(covers, compareCovers)
	return slices.CompactFunc(covers, func(a, b detailsCover) bool { return a == b })
}

// clearFailed says why the last step of a clearing did not succeed.
func (d *GraphHistoryDetailsRecord) clearFailed(pass clearPass, failure GraphHistoryRemovalFailure) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	if held := d.sameClearLocked(pass); held != nil {
		held.Failure = failure
		held.Failed++
		d.saveQuietLocked()
	}
}

// clearFailedAll says that no clearing can go on, because the history cannot be used: it is unavailable.
func (d *GraphHistoryDetailsRecord) clearFailedAll() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	changed := false
	for _, held := range d.clears {
		if held.State == GraphHistoryClearing {
			held.Failure = GraphHistoryRemovalUnavailable
			held.Failed++
			changed = true
		}
	}
	if changed {
		d.saveQuietLocked()
	}
}

// tells reports whether the listing says anything of the clearing. One that a person stopped before the history had answered a single step left the history
// as it was, and the record keeps it for itself: nothing of the history is cleared, so no connection is told of a clearing. A step that was answered may
// have deleted rows whatever the count says: the history may answer that it deleted none and that more is left, and the count of a step in between is
// not on disk before the next one is, so the clearing is told of once the instant it clears before is known.
func (c *detailsClear) tells() bool {
	return c.State != GraphHistoryClearStopped || c.Removed > 0 || c.Before != ""
}

// tellsMoreThan reports whether a clearing is the one to tell of when a connection records into more than one history: one that is under
// way, the first chosen, and else the one that ended last.
func (c *detailsClear) tellsMoreThan(other *detailsClear) bool {
	if other == nil {
		return true
	}
	if (c.State == GraphHistoryClearing) != (other.State == GraphHistoryClearing) {
		return c.State == GraphHistoryClearing
	}
	if c.State == GraphHistoryClearing {
		return cmp.Or(cmp.Compare(instantMicros(c.Decided), instantMicros(other.Decided)), cmp.Compare(c.Environment, other.Environment)) < 0
	}
	return cmp.Or(-cmp.Compare(instantMicros(c.Finished), instantMicros(other.Finished)), cmp.Compare(c.Environment, other.Environment)) < 0
}

// knownHistoriesLocked is, for each connection the record knows something of, the histories: the ones it recorded into, whatever its
// recording is now, and the ones a clearing was chosen for it. A connection is clearable when it recorded into one.
func (d *GraphHistoryDetailsRecord) knownHistoriesLocked() (map[detailsCover]map[graphhistory.Environment]struct{}, map[detailsCover]bool) {
	known, clearable := make(map[detailsCover]map[graphhistory.Environment]struct{}), make(map[detailsCover]bool)
	add := func(cover detailsCover, environment graphhistory.Environment) {
		if known[cover] == nil {
			known[cover] = make(map[graphhistory.Environment]struct{})
		}
		known[cover][environment] = struct{}{}
	}
	lost := make(map[detailsCover]bool)
	for history := range d.histories {
		cover := detailsCover{Plugin: history.Plugin, Connection: history.Connection}
		add(cover, history.Environment)
		clearable[cover] = true
		lost[cover] = lost[cover] || d.unnamedLocked(history.Environment)
	}
	// A connection that has a history the record could not name every connection of is not offered to clear it: the choice is refused.
	for cover, unnamed := range lost {
		clearable[cover] = !unnamed
	}
	for environment, held := range d.clears {
		if !held.tells() {
			continue
		}
		for _, cover := range held.Covers {
			add(cover, environment)
		}
	}
	return known, clearable
}

// clearViewLocked is what stands of the clearing of the histories of one connection, and which other connections have them. The ones it names are
// the ones a choice from this connection is checked against (see sharersLocked); the clearings that ended, which a connection that has no history
// recorded into since is told of, are what its state says and are not what it shares.
func (d *GraphHistoryDetailsRecord) clearViewLocked(cover detailsCover, held map[graphhistory.Environment]struct{}, clearable bool, compacted int64) GraphHistoryConnectionClear {
	var headline *detailsClear
	stopping := false
	for environment := range held {
		one := d.clears[environment]
		if one == nil || !one.tells() {
			continue
		}
		stopping = stopping || (one.State == GraphHistoryClearing && one.Stop)
		if one.tellsMoreThan(headline) {
			headline = one
		}
	}
	sharers := d.sharersLocked(cover)
	also := make([]GraphHistoryCoveredConnection, 0, len(sharers))
	for _, other := range sharers {
		also = append(also, GraphHistoryCoveredConnection{PluginID: other.Plugin, Connection: other.Connection})
	}
	view := GraphHistoryConnectionClear{
		PluginID: cover.Plugin, Connection: cover.Connection, State: GraphHistoryClearIdle, Clearable: clearable, Histories: len(d.historiesOfLocked(cover)), Also: also, Removed: 0, Begun: false, Finished: "",
		Failure: "", Stoppable: false, Stopping: false, Compacted: false, Gone: false, Name: "",
	}
	if headline != nil {
		view.State, view.Removed, view.Finished, view.Failure, view.Stoppable = headline.State, headline.Removed, graphquery.Instant(headline.Finished), headline.Failure, headline.stoppable()
		view.Begun, view.Stopping = headline.Before != "", stopping
		view.Compacted = headline.State != GraphHistoryClearing && compacted > instantMicros(headline.Finished)
	}
	if gone, removed := d.removed[cover]; removed {
		view.Gone, view.Name = true, gone.Name
	}
	return view
}

// clearListing says, for each connection the host knows a history of, whether it recorded into one now and what stands of the clearing of
// it, and which other connections have the same history. A connection whose recording is off is listed all the same.
func (d *GraphHistoryDetailsRecord) clearListing() []GraphHistoryConnectionClear {
	if d == nil {
		return []GraphHistoryConnectionClear{}
	}
	d.mu.Lock()
	defer d.unlock()
	known, clearable := d.knownHistoriesLocked()
	compacted := instantMicros(d.compactedAt)
	listed := make([]GraphHistoryConnectionClear, 0, len(known))
	for _, cover := range slices.SortedFunc(maps.Keys(known), compareCovers) {
		listed = append(listed, d.clearViewLocked(cover, known[cover], clearable[cover], compacted))
	}
	return listed
}

// clearOf is the listing of one connection, with the state idle and no other connection when the host knows no history of it.
func (d *GraphHistoryDetailsRecord) clearOf(plugin, connection string) GraphHistoryConnectionClear {
	for _, listed := range d.clearListing() {
		if listed.PluginID == plugin && listed.Connection == connection {
			return listed
		}
	}
	return GraphHistoryConnectionClear{
		PluginID: plugin, Connection: connection, State: GraphHistoryClearIdle, Clearable: false, Histories: 0, Also: []GraphHistoryCoveredConnection{}, Removed: 0, Begun: false, Finished: "", Failure: "", Stoppable: false,
		Stopping: false, Compacted: false, Gone: false, Name: "",
	}
}
