package resource

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// The rules of the record: what the host does when it meets a type recorded in another way than it was, and what a choice does.
//
//   - A question is about one type of one history, whatever connections reach it: two connections to the same cluster share it, a
//     choice is for all of them, and a connection that comes to a history whose type was asked about is not asked again.
//   - A type whose details were recorded (recorded or undeclared) and are sensitive now has older details: the question awaits
//     the person. Nothing is removed before the person answers, and only for the question the person was shown.
//   - A type that was sensitive and records details again needs nothing, and a type that was always sensitive needs nothing. A
//     question nobody answered is dropped while no connection withholds the type, because the type is not withheld then; one that
//     was answered, or is being carried out, stays as what happened.
//   - A removal never removes what was recorded after details were recorded again. The instant it removes before is the instant they
//     began to be, when a connection records the type again since the question was asked, and otherwise the instant the history
//     names at the first step, once no connection records details of the type.
//   - A type that is sensitive for the second time, while a removal is under way, is a new question about what was recorded in
//     between, asked when the removal ends. One that is sensitive again after an answer is a new question, and the answer to the
//     earlier one is kept in the past.
//   - A history written before the host kept this record has no entry. A sensitive type the host meets with no entry, in a history
//     the record has no other entry or question about, is asked of the history, once, as of the instant the host first met it: when
//     the history holds anything of the type, which the host cannot tell from details, the question awaits the person, and says that
//     the host cannot say how the type was recorded.
//   - A history that a connection leaves, because the cluster behind it is another, keeps its question: the connection stays one it is
//     about, and the person is told that it is the history the connection used before.

// detailsSeen is what the plan of a connection says of one type it records: how its details are recorded, and in which history.
type detailsSeen struct {
	typ         string
	name        string
	environment graphhistory.Environment
	mode        GraphHistoryDetails
}

// detailsTarget is a question a person was shown: the type, and the instant from which the host recorded no details of it, which
// is what tells that question from another about the same type.
type detailsTarget struct {
	typ     string
	stopped graphhistory.Instant
}

// observe takes what a connection records of its types now. It is called before the connection starts recording them, from
// the goroutine that decides it. The entries of types that the connection no longer records are dropped, and a type that comes
// back is met as a new one: what the host must remember of a sensitive type lives in its question, which is not dropped.
func (d *GraphHistoryDetailsRecord) observe(plugin, connection string, seen []detailsSeen, now time.Time) {
	if d == nil {
		return
	}
	at := graphhistory.InstantOf(now)
	d.mu.Lock()
	defer d.unlock()
	changed := false
	present := make(map[string]bool, len(seen))
	for _, one := range seen {
		present[one.typ] = true
		changed = d.knowHistoryLocked(plugin, connection, one.environment) || changed
		key := detailsKey{plugin: plugin, connection: connection, typ: one.typ}
		entry := d.entries[key]
		if entry == nil || entry.Environment != one.environment {
			d.meetLocked(key, one, at)
			changed = true
			continue
		}
		changed = d.applyLocked(key, entry, one, at) || changed
	}
	for key := range d.entries {
		if key.plugin == plugin && key.connection == connection && !present[key.typ] {
			delete(d.entries, key)
			changed = true
		}
	}
	changed = d.trimLocked() || changed
	if changed {
		d.saveQuietLocked()
	}
}

// meetLocked takes a type that the connection records in a history the record has no entry of it for. A sensitive one that nothing
// else in the record knows is to be asked of the history, and the record keeps that with the history: the question stays when the type
// leaves the connection's plan, so that the history is asked as of the first sight of the type, and never as of a later one.
func (d *GraphHistoryDetailsRecord) meetLocked(key detailsKey, seen detailsSeen, at graphhistory.Instant) {
	population := populationKey{environment: seen.environment, typ: seen.typ}
	known := d.questions[population] != nil || d.otherEntryLocked(population, key)
	d.entries[key] = &detailsEntry{Type: seen.typ, Name: seen.name, Environment: seen.environment, Mode: seen.mode, Since: at}
	if seen.mode == GraphHistoryDetailsSensitive {
		question := d.markerLocked(population, seen.name)
		if !known {
			question.Probe = at
		}
	}
	if question := d.questions[population]; question != nil {
		d.coverLocked(question, key.plugin, key.connection)
		if seen.mode != GraphHistoryDetailsSensitive {
			question.Probe = ""
			d.resumedLocked(question, at, false)
		}
	}
}

// otherEntryLocked reports whether a connection other than the one of key has an entry for the population.
func (d *GraphHistoryDetailsRecord) otherEntryLocked(population populationKey, key detailsKey) bool {
	for other, entry := range d.entries {
		if other != key && entry.Environment == population.environment && entry.Type == population.typ {
			return true
		}
	}
	return false
}

// markerLocked returns the question of a population, which it makes when there is none: a question with no older details is the
// record's memory that the host met the type sensitive.
func (d *GraphHistoryDetailsRecord) markerLocked(population populationKey, name string) *detailsQuestion {
	question := d.questions[population]
	if question == nil {
		question = &detailsQuestion{Environment: population.environment, Type: population.typ, Name: name, Covers: nil, Probe: "", Older: nil, Next: nil, Past: nil}
		d.questions[population] = question
	} else if name != "" {
		question.Name = name
	}
	return question
}

// coverLocked makes the connection one the question is about.
func (d *GraphHistoryDetailsRecord) coverLocked(question *detailsQuestion, plugin, connection string) {
	cover := detailsCover{Plugin: plugin, Connection: connection}
	if slices.Contains(question.Covers, cover) || len(question.Covers) >= graphHistoryDetailsCovers {
		return
	}
	question.Covers = append(question.Covers, cover)
	slices.SortFunc(question.Covers, func(a, b detailsCover) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
}

// coverAllLocked makes every connection that records the population one the question is about.
func (d *GraphHistoryDetailsRecord) coverAllLocked(question *detailsQuestion) {
	for key, entry := range d.entries {
		if entry.Environment == question.Environment && entry.Type == question.Type {
			d.coverLocked(question, key.plugin, key.connection)
		}
	}
}

// applyLocked takes what the plan says of a type the record knows, and reports whether anything changed.
func (d *GraphHistoryDetailsRecord) applyLocked(key detailsKey, entry *detailsEntry, seen detailsSeen, at graphhistory.Instant) bool {
	changed := entry.Name != seen.name
	entry.Name = seen.name
	population := populationKey{environment: entry.Environment, typ: entry.Type}
	if question := d.questions[population]; question != nil && seen.name != "" && question.Name != seen.name {
		question.Name, changed = seen.name, true
	}
	if entry.Mode == seen.mode {
		return changed
	}
	previous := entry.Mode
	entry.Mode, entry.Since = seen.mode, at
	if seen.mode == GraphHistoryDetailsSensitive {
		question := d.markerLocked(population, seen.name)
		d.coverLocked(question, key.plugin, key.connection)
		d.askLocked(question, previous, at)
		return true
	}
	if question := d.questions[population]; question != nil {
		question.Probe = ""
	}
	d.resumedLocked(d.questions[population], at, true)
	return true
}

// askLocked is the question about the details the type had until now, because a connection of the history declares it sensitive now.
func (d *GraphHistoryDetailsRecord) askLocked(question *detailsQuestion, recorded GraphHistoryDetails, at graphhistory.Instant) {
	switch {
	case question.Older == nil:
		question.Older = newOlderDetails(recorded, at)
	case question.Older.State == GraphHistoryOlderDetailsRemoving:
		// A removal whose instant is fixed does not reach what is recorded from now: it is asked about when the removal ends. One whose
		// instant is not fixed yet will take it after this, and reaches what was recorded meanwhile.
		switch {
		case question.Older.Before == "":
		case question.Next == nil:
			question.Next = newOlderDetails(recorded, at)
		default:
			question.Next.Stopped = at
		}
	case question.Older.State == GraphHistoryOlderDetailsAwaiting:
	default:
		question.retire()
		question.Older = newOlderDetails(recorded, at)
	}
	if question.Older != nil {
		d.coverAllLocked(question)
	}
}

func newOlderDetails(recorded GraphHistoryDetails, at graphhistory.Instant) *olderDetails {
	return &olderDetails{State: GraphHistoryOlderDetailsAwaiting, Recorded: recorded, Stopped: at, Decided: "", Before: "", Removed: 0, Finished: "", Failure: ""}
}

// resumedLocked takes that a connection records the details of the type from the instant. A removal that has not fixed the instant it
// removes before fixes it there, so that nothing recorded from then is removed. A question nobody answered is dropped when no
// connection withholds the type.
func (d *GraphHistoryDetailsRecord) resumedLocked(question *detailsQuestion, at graphhistory.Instant, dropAwaiting bool) {
	if question == nil || question.Older == nil {
		return
	}
	switch question.Older.State {
	case GraphHistoryOlderDetailsAwaiting:
		if dropAwaiting && !d.withheldLocked(question) {
			question.Older = nil
		}
	case GraphHistoryOlderDetailsRemoving:
		if question.Older.Before == "" {
			question.Older.Before = at
		}
	case GraphHistoryOlderDetailsRemoved, GraphHistoryOlderDetailsKept:
	}
}

// withheldLocked reports whether a connection of the history records no details of the type.
func (d *GraphHistoryDetailsRecord) withheldLocked(question *detailsQuestion) bool {
	for _, entry := range d.entries {
		if entry.Environment == question.Environment && entry.Type == question.Type && entry.Mode == GraphHistoryDetailsSensitive {
			return true
		}
	}
	return false
}

// resumedBeforeLocked is the instant from which a connection of the history records the details of the type again, when it began to
// after the question was asked: what a removal chosen now removes before, and nothing that was recorded since.
func (d *GraphHistoryDetailsRecord) resumedBeforeLocked(population populationKey, stopped graphhistory.Instant) graphhistory.Instant {
	floor, _ := stopped.Micros()
	var earliest graphhistory.Instant
	var earliestMicros int64
	for _, entry := range d.entries {
		if entry.Environment != population.environment || entry.Type != population.typ || entry.Mode == GraphHistoryDetailsSensitive {
			continue
		}
		since, _ := entry.Since.Micros()
		if since > floor && (earliestMicros == 0 || since < earliestMicros) {
			earliest, earliestMicros = entry.Since, since
		}
	}
	return earliest
}

// retire moves a question that was answered into the past.
func (q *detailsQuestion) retire() {
	if q.Older != nil && (q.Older.State == GraphHistoryOlderDetailsRemoved || q.Older.State == GraphHistoryOlderDetailsKept) {
		q.Past = append(q.Past, *q.Older)
		if extra := len(q.Past) - graphHistoryDetailsPast; extra > 0 {
			q.Past = slices.Delete(q.Past, 0, extra)
		}
	}
	q.Older = nil
}

// settle asks the question that waited for an answer to be carried out, once it was answered or the removal ended.
func (q *detailsQuestion) settle() {
	if q.Next == nil || q.Older == nil || (q.Older.State != GraphHistoryOlderDetailsRemoved && q.Older.State != GraphHistoryOlderDetailsKept) {
		return
	}
	next := q.Next
	q.Next = nil
	q.retire()
	q.Older = next
}

// detailsProbe is a sensitive type the host has no record of, which the history is to be asked about.
type detailsProbe struct {
	environment graphhistory.Environment
	typ         string
	at          graphhistory.Instant
}

// probes lists the types to ask the history about, in a fixed order. A type is asked about while a connection of its history
// declares it sensitive: when none does, nobody could be told the answer.
func (d *GraphHistoryDetailsRecord) probes() []detailsProbe {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.unlock()
	var found []detailsProbe
	for population, question := range d.questions {
		if question.Probe != "" && d.withheldLocked(question) && !d.clearingLocked(population.environment) {
			found = append(found, detailsProbe{environment: population.environment, typ: population.typ, at: question.Probe})
		}
	}
	slices.SortFunc(found, func(a, b detailsProbe) int {
		return cmp.Or(cmp.Compare(a.environment, b.environment), cmp.Compare(a.typ, b.typ))
	})
	return found
}

func compareKeys(a, b detailsKey) int {
	return cmp.Or(cmp.Compare(a.plugin, b.plugin), cmp.Compare(a.connection, b.connection), cmp.Compare(a.typ, b.typ))
}

// probed takes the answer of the history to a probe: whether it holds anything of the type that the host recorded before it met
// the type. A type it may hold something of awaits the person, and one it holds nothing of needs nothing.
func (d *GraphHistoryDetailsRecord) probed(probe detailsProbe, held bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	question := d.questions[populationKey{environment: probe.environment, typ: probe.typ}]
	if question == nil || question.Probe != probe.at || !d.withheldLocked(question) {
		return
	}
	question.Probe = ""
	if held && question.Older == nil {
		question.Older = &olderDetails{State: GraphHistoryOlderDetailsAwaiting, Recorded: "", Stopped: "", Decided: "", Before: "", Removed: 0, Finished: "", Failure: ""}
		d.coverAllLocked(question)
	}
	d.saveQuietLocked()
}

// detailsChoice is what a person chooses for older details.
type detailsChoice uint8

const (
	// detailsRemove chooses to remove the older details.
	detailsRemove detailsChoice = iota + 1
	// detailsKeep chooses to keep them, or to stop removing them.
	detailsKeep
)

// questionLocked finds the question a person was shown of a type of a connection: the one that is open, about the history the connection
// records the type in or used to, whose instant is the one that was shown. A type with no such question is errDetailsNothing, and
// one whose question is another by now is errDetailsChanged.
func (d *GraphHistoryDetailsRecord) questionLocked(plugin, connection string, target detailsTarget) (*detailsQuestion, error) {
	cover := detailsCover{Plugin: plugin, Connection: connection}
	open := false
	for _, question := range d.questions {
		if question.Type != target.typ || question.Older == nil || !slices.Contains(question.Covers, cover) {
			continue
		}
		open = true
		if question.Older.Stopped == target.stopped {
			return question, nil
		}
	}
	if open {
		return nil, errDetailsChanged
	}
	return nil, errDetailsNothing
}

// decide applies a choice to the older details of the questions it names, all or none. A type with no older details is
// errDetailsNothing, a question that changed since the person looked is errDetailsChanged, and a choice to keep the details of a
// type whose details were removed is errDetailsRemoved: the choice is not applied to any type then. A choice that already holds is
// applied again and changes nothing. It is written to disk before it returns, and when it cannot be, no type has changed.
func (d *GraphHistoryDetailsRecord) decide(plugin, connection string, targets []detailsTarget, choice detailsChoice, now time.Time) error {
	if d == nil {
		return errDetailsNothing
	}
	at := graphhistory.InstantOf(now)
	d.mu.Lock()
	defer d.unlock()
	chosen := make(map[populationKey]*detailsQuestion, len(targets))
	for _, target := range targets {
		question, err := d.questionLocked(plugin, connection, target)
		if err != nil {
			return err
		}
		if choice == detailsKeep && question.Older.State == GraphHistoryOlderDetailsRemoved {
			return errDetailsRemoved
		}
		chosen[populationKey{environment: question.Environment, typ: question.Type}] = question
	}
	before := make(map[populationKey]detailsQuestion, len(chosen))
	for population, question := range chosen {
		before[population] = question.clone()
		d.chooseLocked(population, question, choice, at)
	}
	if err := d.saveLocked(); err != nil {
		for population, question := range before {
			restored := question
			d.questions[population] = &restored
		}
		return err
	}
	return nil
}

// clone returns the question with nothing shared with it.
func (q *detailsQuestion) clone() detailsQuestion {
	copied := *q
	copied.Covers = slices.Clone(q.Covers)
	if q.Older != nil {
		older := *q.Older
		copied.Older = &older
	}
	if q.Next != nil {
		next := *q.Next
		copied.Next = &next
	}
	copied.Past = slices.Clone(q.Past)
	return copied
}

// chooseLocked applies a choice to the open question.
func (d *GraphHistoryDetailsRecord) chooseLocked(population populationKey, question *detailsQuestion, choice detailsChoice, at graphhistory.Instant) {
	older := question.Older
	switch choice {
	case detailsRemove:
		switch older.State {
		case GraphHistoryOlderDetailsAwaiting:
			older.State, older.Decided, older.Before = GraphHistoryOlderDetailsRemoving, at, d.resumedBeforeLocked(population, older.Stopped)
		case GraphHistoryOlderDetailsKept:
			recorded, stopped := older.Recorded, older.Stopped
			question.retire()
			question.Older = &olderDetails{
				State: GraphHistoryOlderDetailsRemoving, Recorded: recorded, Stopped: stopped, Decided: at, Before: d.resumedBeforeLocked(population, stopped), Removed: 0, Finished: "", Failure: "",
			}
		case GraphHistoryOlderDetailsRemoving, GraphHistoryOlderDetailsRemoved:
		}
	case detailsKeep:
		switch older.State {
		case GraphHistoryOlderDetailsAwaiting, GraphHistoryOlderDetailsRemoving:
			older.State, older.Decided, older.Failure = GraphHistoryOlderDetailsKept, at, ""
			question.settle()
		case GraphHistoryOlderDetailsKept, GraphHistoryOlderDetailsRemoved:
		}
	}
}

// detailsPass is a removal that is under way: the population it removes details from, and the instant it removes them before,
// which is empty until its first step is made.
type detailsPass struct {
	key    populationKey
	before graphhistory.Instant
}

// nextRemoval returns the first removal the person chose that is not finished and is not among skip, in a fixed order. A history that
// is being cleared has none: the clearing deletes what a removal would, and the history is closed.
func (d *GraphHistoryDetailsRecord) nextRemoval(skip map[populationKey]bool) (detailsPass, bool) {
	var none detailsPass
	if d == nil {
		return none, false
	}
	d.mu.Lock()
	defer d.unlock()
	var found *detailsQuestion
	var foundKey populationKey
	for key, question := range d.questions {
		if question.Older == nil || question.Older.State != GraphHistoryOlderDetailsRemoving || skip[key] || d.clearingLocked(key.environment) {
			continue
		}
		if found == nil || comparePopulations(key, foundKey) < 0 {
			found, foundKey = question, key
		}
	}
	if found == nil {
		return none, false
	}
	return detailsPass{key: foundKey, before: found.Older.Before}, true
}

// beforeOf is the instant the removal of a population removes details before now, empty when it is not fixed or there is no removal.
func (d *GraphHistoryDetailsRecord) beforeOf(population populationKey) graphhistory.Instant {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.unlock()
	if question := d.questions[population]; question != nil && question.Older != nil && question.Older.State == GraphHistoryOlderDetailsRemoving {
		return question.Older.Before
	}
	return ""
}

// sameLocked reports whether a pass is the removal the record holds for its population now.
func (d *GraphHistoryDetailsRecord) sameLocked(pass detailsPass) *detailsQuestion {
	question := d.questions[pass.key]
	if question == nil || question.Older == nil || question.Older.State != GraphHistoryOlderDetailsRemoving || question.Older.Before != pass.before {
		return nil
	}
	return question
}

// stoppedLocked returns the outcome of a removal that the person stopped by choosing to keep what it had not yet removed: the open
// question, or the last of the past when a question that waited was asked since.
func (d *GraphHistoryDetailsRecord) stoppedLocked(pass detailsPass) *olderDetails {
	question := d.questions[pass.key]
	if question == nil {
		return nil
	}
	stopped := func(older *olderDetails) bool {
		return older.State == GraphHistoryOlderDetailsKept && older.Before == pass.before
	}
	if question.Older != nil && stopped(question.Older) {
		return question.Older
	}
	if last := len(question.Past) - 1; last >= 0 && stopped(&question.Past[last]) {
		return &question.Past[last]
	}
	return nil
}

// stepped takes what one step of a removal did, and the end of the removal when it was the last. The first step fixes the instant the
// removal removes details before, which the history named, once. It reports false when the removal is not the one the record holds,
// which a choice to stop it has made it. The versions of a step that was under way when the person stopped the removal have lost
// their details, and are counted all the same.
func (d *GraphHistoryDetailsRecord) stepped(pass detailsPass, result graphhistory.RedactResult, now time.Time) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.unlock()
	question := d.sameLocked(pass)
	if question == nil {
		if stopped := d.stoppedLocked(pass); stopped != nil {
			stopped.Removed += result.Removed
			if stopped.Before == "" {
				stopped.Before = result.Before
			}
			d.saveQuietLocked()
		}
		return false
	}
	older := question.Older
	if older.Before == "" {
		older.Before = result.Before
	}
	older.Removed += result.Removed
	older.Failure = ""
	if !result.More {
		older.State, older.Finished = GraphHistoryOlderDetailsRemoved, graphhistory.InstantOf(now)
		question.settle()
	}
	d.saveQuietLocked()
	return true
}

// failed says why the last step of a removal did not succeed.
func (d *GraphHistoryDetailsRecord) failed(pass detailsPass, failure GraphHistoryRemovalFailure) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	if question := d.sameLocked(pass); question != nil && question.Older.Failure != failure {
		question.Older.Failure = failure
		d.saveQuietLocked()
	}
}

// failedAll says that no removal can go on, because the history cannot be used.
func (d *GraphHistoryDetailsRecord) failedAll(failure GraphHistoryRemovalFailure) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	changed := false
	for _, question := range d.questions {
		if question.Older != nil && question.Older.State == GraphHistoryOlderDetailsRemoving && question.Older.Failure != failure {
			question.Older.Failure = failure
			changed = true
		}
	}
	if changed {
		d.saveQuietLocked()
	}
}

// compacted says that a compaction that began at the instant ended: the details removed before it are gone from the files too. A
// removal that ended after it began is not, whatever instant the compaction ended at.
func (d *GraphHistoryDetailsRecord) compacted(began time.Time) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	d.compactedAt = graphhistory.InstantOf(began)
	d.touchLocked()
	if len(d.entries) > 0 || len(d.questions) > 0 || len(d.clears) > 0 {
		d.saveQuietLocked()
	}
}

// prune drops the entries of the connections that recording is not on for. They hold no question: that is in the question of the
// history. A connection that is turned on again is met as a new one, and a type it declares sensitive that no question remembers is
// asked of the history.
func (d *GraphHistoryDetailsRecord) prune(recorded func(plugin, connection string) bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	changed := false
	for key := range d.entries {
		if !recorded(key.plugin, key.connection) {
			delete(d.entries, key)
			changed = true
		}
	}
	if changed {
		d.saveQuietLocked()
	}
}

// forget takes a connection that a person removed out of the record: its entries, and its place in the questions it was one of the connections of and in
// the clearings that were chosen for it, so that no notice about older details names a connection that is gone. The histories it recorded into stay,
// with the name it had, for as long as the history does (see detailsRemoved): a person who removed it without clearing them can still clear them, from
// the row of the removed connection, and one that is removed again before it recorded anything since keeps what its first removal wrote of it. A question
// stays with the history it is about, as the details are still in it, and a connection that comes to the
// history later is told of them. A clearing stays whatever its covers are: it is of the history, and the marker that says the history was cleared is what
// a window that read it compares with.
func (d *GraphHistoryDetailsRecord) forget(plugin, connection, name string, now time.Time) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.unlock()
	changed := false
	for key := range d.entries {
		if key.plugin == plugin && key.connection == connection {
			delete(d.entries, key)
			changed = true
		}
	}
	gone := detailsCover{Plugin: plugin, Connection: connection}
	for history := range d.histories {
		if history.Plugin == plugin && history.Connection == connection {
			// A connection that is removed again before it recorded anything since keeps what its first removal wrote of it: the name and the time belong to
			// the history it left then, and the time says which of the removed connections the record forgets first.
			if _, kept := d.removed[gone]; !kept {
				d.removed[gone] = detailsRemoved{Plugin: plugin, Connection: connection, Name: clampText(name, graphhistory.MaxNameBytes), At: graphhistory.InstantOf(now)}
				d.trimRemovedLocked()
				changed = true
			}
			break
		}
	}
	for _, question := range d.questions {
		held := len(question.Covers)
		question.Covers = slices.DeleteFunc(question.Covers, func(cover detailsCover) bool { return cover == gone })
		changed = changed || len(question.Covers) != held
	}
	for _, cleared := range d.clears {
		held := len(cleared.Covers)
		cleared.Covers = slices.DeleteFunc(cleared.Covers, func(cover detailsCover) bool { return cover == gone })
		changed = changed || len(cleared.Covers) != held
	}
	if changed {
		d.saveQuietLocked()
	}
}

// viewLocked is what the host says of the older details of a question, for one of the connections it is about.
func (d *GraphHistoryDetailsRecord) viewLocked(question *detailsQuestion, cover detailsCover) GraphHistoryOlderDetails {
	older := question.Older
	name := question.Name
	if name == "" {
		name = question.Type
	}
	finished, _ := older.Finished.Micros()
	compacted, _ := d.compactedAt.Micros()
	also := make([]GraphHistoryCoveredConnection, 0, len(question.Covers))
	for _, other := range question.Covers {
		if other != cover {
			also = append(also, GraphHistoryCoveredConnection{PluginID: other.Plugin, Connection: other.Connection})
		}
	}
	entry := d.entries[detailsKey{plugin: cover.Plugin, connection: cover.Connection, typ: question.Type}]
	return GraphHistoryOlderDetails{
		Type: question.Type, Name: name, State: older.State, Recorded: older.Recorded, Stopped: graphquery.Instant(older.Stopped), Decided: graphquery.Instant(older.Decided),
		Before: graphquery.Instant(older.Before), Removed: older.Removed, Finished: graphquery.Instant(older.Finished), Failure: older.Failure,
		Compacted: older.State == GraphHistoryOlderDetailsRemoved && compacted > finished,
		Also:      also, Previous: entry != nil && entry.Environment != question.Environment,
	}
}

// olderOf says what the host says of the older details of one type of one connection, in the history the connection records it in
// now, and nothing when there are none.
func (d *GraphHistoryDetailsRecord) olderOf(plugin, connection, typ string) *GraphHistoryOlderDetails {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.unlock()
	entry := d.entries[detailsKey{plugin: plugin, connection: connection, typ: typ}]
	if entry == nil {
		return nil
	}
	question := d.questions[populationKey{environment: entry.Environment, typ: typ}]
	if question == nil || question.Older == nil {
		return nil
	}
	view := d.viewLocked(question, detailsCover{Plugin: plugin, Connection: connection})
	return &view
}

// listing says, for each connection that has some, what the host says of the older details of its types.
func (d *GraphHistoryDetailsRecord) listing() []GraphHistoryConnectionOlderDetails {
	if d == nil {
		return []GraphHistoryConnectionOlderDetails{}
	}
	d.mu.Lock()
	defer d.unlock()
	byConnection := make(map[detailsCover][]GraphHistoryOlderDetails)
	for _, question := range d.questions {
		if question.Older == nil {
			continue
		}
		for _, cover := range question.Covers {
			byConnection[cover] = append(byConnection[cover], d.viewLocked(question, cover))
		}
	}
	listed := make([]GraphHistoryConnectionOlderDetails, 0, len(byConnection))
	for _, cover := range slices.SortedFunc(maps.Keys(byConnection), func(a, b detailsCover) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	}) {
		types := byConnection[cover]
		slices.SortFunc(types, func(a, b GraphHistoryOlderDetails) int {
			return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Stopped, b.Stopped))
		})
		listed = append(listed, GraphHistoryConnectionOlderDetails{PluginID: cover.Plugin, Connection: cover.Connection, Types: types})
	}
	return listed
}

// listingOf is the listing of one connection, with no type when it has none.
func (d *GraphHistoryDetailsRecord) listingOf(plugin, connection string) GraphHistoryConnectionOlderDetails {
	for _, listed := range d.listing() {
		if listed.PluginID == plugin && listed.Connection == connection {
			return listed
		}
	}
	return GraphHistoryConnectionOlderDetails{PluginID: plugin, Connection: connection, Types: []GraphHistoryOlderDetails{}}
}
