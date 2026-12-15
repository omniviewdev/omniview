package resource

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The history cannot say whether a version of a resource ever held details: a version that lost its labels and its facts reads
// as one that had none. So when a plugin declares a type sensitive after the host recorded details of it, only the host can know
// that older ones may be in the history, and only the host can remember what the person decided about them. This is that memory.
//
// It has four parts. For each type of each connection, how the connection records the details of the type and since when: that is
// what shows a plugin changing its declaration. For each type of each history, which is what a pass of removal works on and
// what two connections to the same cluster share, the question about the older details with the answer to it: the connections
// it is about, what the person chose, and how far a removal has gone. For each connection, the histories it recorded into, whether
// its recording is on or off now: that is what lets a person who turned recording off delete what was recorded, and say whom that
// is for. And for each history a person chose to clear, how far the clearing has gone: a clearing that a restart cut is the one thing
// here that must not be forgotten, because the history it names is closed to readers and to the sources that write into it until it
// ends. It lives in a file of the state root, as the host's other durable state does: written whole to a temporary file and renamed
// over the old one, readable by the current user alone, moved aside when it cannot be read.

const (
	// graphHistoryDetailsFile is the file of the state root that holds the record.
	graphHistoryDetailsFile = "graph-history-details.json"
	// graphHistoryDetailsVersion is the version of the file the host writes. It reads this version and the two before it, and writes this one the
	// next time it saves, so a file of an earlier version needs no step of its own. Another version is not read: the file is moved aside, as one that
	// cannot be read is, which is what a build that knows an earlier version of the file does with this one.
	graphHistoryDetailsVersion = 3
	// graphHistoryDetailsVersionClears is the version a host wrote before it kept the connections a person removed that had recorded into a history.
	// A file of it holds none of them, and a file that says it is of this version and holds some is not one a host wrote.
	graphHistoryDetailsVersionClears = 2
	// graphHistoryDetailsVersionEarlier is the version a host wrote before it kept which histories a connection recorded into and the clearings of
	// them. A file of it holds none of that, and a file that says it is of this version and holds some is not one a host wrote.
	graphHistoryDetailsVersionEarlier = 1
	// graphHistoryDetailsMode is the mode the file is written with.
	graphHistoryDetailsMode = 0o600
	// The limits of the record, which a file is read with and the host keeps when it writes one: a file the host wrote is never one it
	// refuses to read. They bound the connections the settings can name, the types a connection follows (more than the ingest
	// follows of one connection at once, since a type that left a plan keeps its question), the questions of all histories, the
	// connections one question is about, and the size of the file the others lead to.
	graphHistoryDetailsFileBytes   = 8 << 20
	graphHistoryDetailsConnections = 1024
	graphHistoryDetailsTypes       = 256
	graphHistoryDetailsQuestions   = 4096
	graphHistoryDetailsCovers      = 1024
	// graphHistoryDetailsHistories is how many pairs of a connection and a history the record keeps, which is more than the connections
	// and the histories each of them reaches: a connection that records into more is not offered to clear the ones past the limit.
	graphHistoryDetailsHistories = 4096
	// graphHistoryDetailsOverflowed is how many histories the record keeps that it could not name every connection of.
	graphHistoryDetailsOverflowed = graphHistoryDetailsHistories
	// graphHistoryDetailsRemoved is how many removed connections the record keeps with the histories they recorded into (see detailsRemoved).
	graphHistoryDetailsRemoved = 256
	// graphHistoryDetailsClears is how many histories the record keeps a clearing of: one for each, the last. A history that is cleared
	// again replaces its entry, and past the limit the entries that ended are dropped, the oldest first.
	graphHistoryDetailsClears = 1024
	// graphHistoryDetailsPast is how many earlier outcomes of the question about one type the record keeps: the ones a later
	// question or a later choice replaced.
	graphHistoryDetailsPast = 8
)

var (
	// errDetailsRecord means the file of the record is not one this host reads.
	errDetailsRecord = errors.New("graph history: the record of details is not valid")
	// errDetailsNothing means a choice names a type that has no older details to choose about.
	errDetailsNothing = errors.New("graph history: no older details of this type await a choice")
	// errDetailsRemoved means a choice to keep older details names a type whose details were removed.
	errDetailsRemoved = errors.New("graph history: the older details of this type were removed")
	// errDetailsChanged means a choice names the question a person was shown, and the question is another by now.
	errDetailsChanged = errors.New("graph history: the older details of this type changed since the person looked")
)

// detailsKey names one type of one connection.
type detailsKey struct {
	plugin     string
	connection string
	typ        string
}

// populationKey names one type of one history: the unit a question and a removal are about, whatever connections reach it.
type populationKey struct {
	environment graphhistory.Environment
	typ         string
}

// detailsEntry is what the record says of how one connection records one type.
type detailsEntry struct {
	Type string `json:"type"`
	// Name is what the plugin called the type when the host last saw it.
	Name string `json:"name"`
	// Environment is the history the connection records the type in, as the history named it.
	Environment graphhistory.Environment `json:"environment"`
	// Mode is how the connection last recorded the details of the type, and Since when it began to, as far as the host knows: the
	// instant it first met the type, or the one it met the plugin's declaration change. A connection that records details again
	// after a type was sensitive is the one place that says since when the history holds details that the person was not asked
	// about, and a removal never removes anything recorded from then.
	Mode  GraphHistoryDetails  `json:"mode"`
	Since graphhistory.Instant `json:"since"`
}

// detailsCover is a connection a question is about.
type detailsCover struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

// detailsQuestion is the question about the older details of one type of one history, and what was chosen. A question with no older
// details is a marker: the host met the type sensitive, so a connection that comes to it later has no history to ask about.
type detailsQuestion struct {
	Environment graphhistory.Environment `json:"environment"`
	Type        string                   `json:"type"`
	// Name is what the plugin called the type when the host last saw it.
	Name string `json:"name"`
	// Covers are the connections the question is about, which a choice about it is for. A connection stays one after its type
	// leaves its plan, or its history changes, for as long as the question is open.
	Covers []detailsCover `json:"covers,omitempty"`
	// Probe is set while the host has met the type sensitive with nothing in the record to say how the history holds it, and has not
	// yet asked the history: it is asked as of this instant, before anything the host records of the type from then. It is kept with
	// the history, not with a connection, so that a connection that leaves and comes back is not a new sight of the type: the
	// versions that the host wrote since are not older details, and a question about them would be false.
	Probe graphhistory.Instant `json:"probe,omitempty"`
	// Older is the question about the details recorded before the type was declared sensitive, absent when there is none.
	Older *olderDetails `json:"older,omitempty"`
	// Next is the question about what was recorded after the instant a removal under way removes before, which is asked when the
	// removal ends: details that were recorded again, and are withheld again.
	Next *olderDetails `json:"next,omitempty"`
	// Past are the outcomes of earlier questions, oldest first.
	Past []olderDetails `json:"past,omitempty"`
}

// olderDetails is the question about the details a type had before its plugin declared it sensitive, and what was chosen.
type olderDetails struct {
	State GraphHistoryOlderDetailsState `json:"state"`
	// Recorded is how the host recorded the details until it applied the declaration, empty when it cannot say.
	Recorded GraphHistoryDetails `json:"recorded,omitempty"`
	// Stopped is the instant the host applied the declaration, empty when it cannot say.
	Stopped graphhistory.Instant `json:"stopped,omitempty"`
	// Decided is the instant the person chose.
	Decided graphhistory.Instant `json:"decided,omitempty"`
	// Before is the instant a removal removes the details before. It is fixed once, so that a removal that goes on after a restart
	// goes on with the same one: when details were recorded again since the question was asked, it is the instant they began to be,
	// and otherwise the instant the history names at the first step.
	Before graphhistory.Instant `json:"before,omitempty"`
	// Removed is how many versions lost their details to the removal.
	Removed int `json:"removed,omitempty"`
	// Finished is the instant the removal ended.
	Finished graphhistory.Instant `json:"finished,omitempty"`
	// Failure is why the last step of the removal failed, empty when it did not.
	Failure GraphHistoryRemovalFailure `json:"failure,omitempty"`
}

// detailsDocument is the file.
type detailsDocument struct {
	Version int `json:"version"`
	// CompactedAt is the instant the host last began a compaction that ended, which is what makes a removal final in the files.
	CompactedAt graphhistory.Instant       `json:"compactedAt,omitempty"`
	Connections []detailsConnection        `json:"connections"`
	Questions   []detailsQuestion          `json:"questions"`
	Clears      []detailsClear             `json:"clears"`
	Histories   []detailsHistory           `json:"histories"`
	Overflowed  []graphhistory.Environment `json:"overflowed"`
	// Removed are the connections a person removed that had recorded into a history, which stay until the history is cleared.
	Removed []detailsRemoved `json:"removed"`
	// UnreadableAt is the instant the host found the record before this one unreadable and began this one, which it moved the old one aside from. A clearing
	// that was under way, and a choice about older details, may have been lost with it.
	UnreadableAt graphhistory.Instant `json:"unreadableAt,omitempty"`
}

// detailsConnection is the entries of one connection.
type detailsConnection struct {
	Plugin     string         `json:"plugin"`
	Connection string         `json:"connection"`
	Types      []detailsEntry `json:"types"`
}

// clearingSet is a set of histories that are being cleared.
type clearingSet map[graphhistory.Environment]struct{}

// GraphHistoryDetailsRecord is the host's record of how it recorded the details of the types of each connection, of what a
// person decided about the details recorded before a plugin declared a type sensitive, and of the histories a person chose to clear.
// It survives a restart. The service reads it, the ingest writes what it observes into it, and the loop that maintains the history
// removes the details it says to and clears the histories it says to.
//
// Its methods may be called on a nil record, which records nothing and says nothing: a host built without a history has none.
type GraphHistoryDetailsRecord struct {
	root *appstate.ScopedRoot
	log  logging.Logger

	mu          sync.Mutex
	entries     map[detailsKey]*detailsEntry
	questions   map[populationKey]*detailsQuestion
	clears      map[graphhistory.Environment]*detailsClear
	histories   map[detailsHistory]struct{}
	compactedAt graphhistory.Instant
	// clearingNow is the histories that are being cleared, as of the last change of the clearings: a set that is read without the lock. Every
	// decision of a connection asks whether a history is being cleared, under a lock of its own, and the lock above is held across the write of
	// the file, which waits for the disk: a read must not wait behind a write.
	clearingNow atomic.Pointer[clearingSet]
	// overflowed is the histories that some connection recorded into and the record could not name it of, because it keeps no more pairs of a
	// connection and a history than graphHistoryDetailsHistories. A choice to clear one of them would delete that connection's recordings without
	// its name, so none is made. It is in the file, so that a restart does not forget it.
	overflowed map[graphhistory.Environment]struct{}
	// untracked is set when even the overflowed histories could not be kept: every choice is refused until the record is opened again, which finds
	// the connections that are connected, and meets the overflow again for as long as it holds.
	untracked bool
	// unreadableAt is the instant the host found the record before this one unreadable: a history that was being cleared when that happened is read as
	// it was left, because the host cannot know which, and the record says so for a window to tell the person. It is in the file.
	unreadableAt graphhistory.Instant
	// notify says that the record changed: the ingest, which tells the windows that follow what the record says. It is set once, before the record
	// is used by more than one goroutine, and never waits. It is called after the record's lock is released, so that what reads the record for the
	// windows never waits behind the write of its file.
	notify func()
	// changed says that the record changed under the lock that is held: unlock tells notify.
	changed bool
	// removed is the connections a person removed that still have a pair with a history, by the connection: what a window lists them by. It is in the file.
	removed map[detailsCover]detailsRemoved
}

// NewGraphHistoryDetailsRecord opens the record in the state root. A file that cannot be read is moved aside, never copied:
// the host starts without a record, and asks again about whatever it can no longer rule out. A nil root keeps the record in
// memory only.
func NewGraphHistoryDetailsRecord(root *appstate.ScopedRoot, log logging.Logger) *GraphHistoryDetailsRecord {
	record := &GraphHistoryDetailsRecord{
		root: root, log: log, mu: sync.Mutex{}, entries: make(map[detailsKey]*detailsEntry), questions: make(map[populationKey]*detailsQuestion),
		clears: make(map[graphhistory.Environment]*detailsClear), histories: make(map[detailsHistory]struct{}), compactedAt: "", clearingNow: atomic.Pointer[clearingSet]{},
		overflowed: make(map[graphhistory.Environment]struct{}), untracked: false, unreadableAt: "", notify: nil, changed: false, removed: make(map[detailsCover]detailsRemoved),
	}
	if root == nil {
		return record
	}
	if err := record.load(); err != nil {
		record.entries, record.questions, record.clears, record.compactedAt = make(map[detailsKey]*detailsEntry), make(map[populationKey]*detailsQuestion), make(map[graphhistory.Environment]*detailsClear), ""
		record.histories = make(map[detailsHistory]struct{})
		record.overflowed = make(map[graphhistory.Environment]struct{})
		record.removed = make(map[detailsCover]detailsRemoved)
		// The host cannot know which histories were being cleared, and it does not hold them all closed on the chance: it says that the record was lost.
		record.unreadableAt = graphhistory.InstantOf(time.Now())
		_, quarantineErr := root.Quarantine(graphHistoryDetailsFile)
		log.Errorw(context.Background(), "graph history could not read its record of details", "errorClass", telemetryutil.ErrorClass(err), "movedAside", quarantineErr == nil)
		record.saveQuietLocked()
	}
	return record
}

// load reads the file into the record. A file that is not there is an empty record. What is not a regular file, or is larger than the
// record may be, is not read: a pipe would wait for a writer, and a file of any size would be read whole.
func (d *GraphHistoryDetailsRecord) load() error {
	info, err := d.root.Stat(graphHistoryDetailsFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > graphHistoryDetailsFileBytes {
		return errDetailsRecord
	}
	file, err := d.root.OpenFile(graphHistoryDetailsFile, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, graphHistoryDetailsFileBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > graphHistoryDetailsFileBytes {
		return errDetailsRecord
	}
	repaired, err := d.adopt(raw)
	if err != nil {
		return err
	}
	if repaired > 0 {
		// What was repaired is written as it is now, so that the next start reads what this host would have written.
		d.log.Warnw(context.Background(), "graph history repaired its record of clearings that had ended", "repaired", repaired)
		d.saveQuietLocked()
	}
	return nil
}

// adopt takes the record that the bytes of a file hold, and says how many clearings it repaired (see detailsClear.repaired). A record it cannot read is
// refused whole, and the one the host has is as it was.
func (d *GraphHistoryDetailsRecord) adopt(raw []byte) (int, error) {
	var document detailsDocument
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return 0, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return 0, errDetailsRecord
	}
	repaired := 0
	for i := range document.Clears {
		if document.Clears[i].repaired() {
			repaired++
		}
	}
	entries, questions, clears, err := recordOf(&document)
	if err != nil {
		return 0, err
	}
	histories, err := historiesOf(&document)
	if err != nil {
		return 0, err
	}
	overflowed, err := overflowedOf(&document)
	if err != nil {
		return 0, err
	}
	removed, err := removedOf(&document)
	if err != nil {
		return 0, err
	}
	d.entries, d.questions, d.clears, d.histories, d.overflowed, d.compactedAt = entries, questions, clears, histories, overflowed, document.CompactedAt
	d.unreadableAt = document.UnreadableAt
	d.removed = removed
	d.pruneRemovedLocked()
	d.publishClearingLocked()
	return repaired, nil
}

// recordOf checks a document and returns what it holds.
func recordOf(document *detailsDocument) (map[detailsKey]*detailsEntry, map[populationKey]*detailsQuestion, map[graphhistory.Environment]*detailsClear, error) {
	if !readableVersion(document) || len(document.Connections) > graphHistoryDetailsConnections || len(document.Questions) > graphHistoryDetailsQuestions ||
		len(document.Clears) > graphHistoryDetailsClears || !validInstantOrNone(document.CompactedAt) || !validInstantOrNone(document.UnreadableAt) {
		return nil, nil, nil, errDetailsRecord
	}
	entries := make(map[detailsKey]*detailsEntry)
	for i := range document.Connections {
		connection := &document.Connections[i]
		if !graphquery.ValidText(connection.Plugin) || connection.Plugin == "" || !graphquery.ValidText(connection.Connection) || connection.Connection == "" ||
			len(connection.Types) > graphHistoryDetailsTypes {
			return nil, nil, nil, errDetailsRecord
		}
		for j := range connection.Types {
			entry := &connection.Types[j]
			key := detailsKey{plugin: connection.Plugin, connection: connection.Connection, typ: entry.Type}
			if _, repeated := entries[key]; repeated || !entry.valid() {
				return nil, nil, nil, errDetailsRecord
			}
			entries[key] = entry
		}
	}
	questions := make(map[populationKey]*detailsQuestion)
	for i := range document.Questions {
		question := &document.Questions[i]
		key := populationKey{environment: question.Environment, typ: question.Type}
		if _, repeated := questions[key]; repeated || !question.valid() {
			return nil, nil, nil, errDetailsRecord
		}
		questions[key] = question
	}
	clears := make(map[graphhistory.Environment]*detailsClear)
	for i := range document.Clears {
		cleared := &document.Clears[i]
		if _, repeated := clears[cleared.Environment]; repeated || !cleared.valid() {
			return nil, nil, nil, errDetailsRecord
		}
		clears[cleared.Environment] = cleared
	}
	return entries, questions, clears, nil
}

// readableVersion reports whether the host reads a document of its version: the current one, and the ones before it, which had none of what the later
// versions added.
func readableVersion(document *detailsDocument) bool {
	switch document.Version {
	case graphHistoryDetailsVersion:
		return true
	case graphHistoryDetailsVersionClears:
		return len(document.Removed) == 0
	case graphHistoryDetailsVersionEarlier:
		return len(document.Clears) == 0 && len(document.Histories) == 0 && len(document.Overflowed) == 0 && document.UnreadableAt == "" && len(document.Removed) == 0
	}
	return false
}

func validInstantOrNone(instant graphhistory.Instant) bool {
	_, err := instant.Micros()
	return err == nil
}

func validMode(mode GraphHistoryDetails) bool {
	switch mode {
	case GraphHistoryDetailsRecorded, GraphHistoryDetailsUndeclared, GraphHistoryDetailsSensitive:
		return true
	}
	return false
}

// valid reports whether an entry read from the file is one the host could have written.
func (e *detailsEntry) valid() bool {
	return e.Type != "" && graphquery.ValidText(e.Type) && graphquery.ValidText(e.Name) && e.Environment != "" && graphhistory.ValidText(string(e.Environment)) &&
		validMode(e.Mode) && validInstantOrNone(e.Since)
}

// valid reports whether a question read from the file is one the host could have written.
func (q *detailsQuestion) valid() bool {
	if q.Type == "" || !graphquery.ValidText(q.Type) || !graphquery.ValidText(q.Name) || q.Environment == "" || !graphhistory.ValidText(string(q.Environment)) ||
		len(q.Covers) > graphHistoryDetailsCovers || len(q.Past) > graphHistoryDetailsPast || !validInstantOrNone(q.Probe) {
		return false
	}
	if slices.ContainsFunc(q.Covers, func(c detailsCover) bool {
		return c.Plugin == "" || !graphquery.ValidText(c.Plugin) || c.Connection == "" || !graphquery.ValidText(c.Connection)
	}) {
		return false
	}
	if (q.Older != nil && !q.Older.valid()) || (q.Next != nil && (q.Older == nil || q.Older.State != GraphHistoryOlderDetailsRemoving || !q.Next.valid())) {
		return false
	}
	return !slices.ContainsFunc(q.Past, func(past olderDetails) bool { return !past.valid() })
}

func (o *olderDetails) valid() bool {
	switch o.State {
	case GraphHistoryOlderDetailsAwaiting, GraphHistoryOlderDetailsRemoving, GraphHistoryOlderDetailsRemoved, GraphHistoryOlderDetailsKept:
	default:
		return false
	}
	switch o.Failure {
	case "", GraphHistoryRemovalUnavailable, GraphHistoryRemovalLimit, GraphHistoryRemovalTimedOut, GraphHistoryRemovalFailed:
	default:
		return false
	}
	return (o.Recorded == "" || o.Recorded == GraphHistoryDetailsRecorded || o.Recorded == GraphHistoryDetailsUndeclared) && o.Removed >= 0 &&
		validInstantOrNone(o.Stopped) && validInstantOrNone(o.Decided) && validInstantOrNone(o.Before) && validInstantOrNone(o.Finished)
}

// documentLocked returns the file as the record stands, in an order that does not change from one write to the next.
func (d *GraphHistoryDetailsRecord) documentLocked() detailsDocument {
	byConnection := make(map[[2]string][]detailsEntry)
	for key, entry := range d.entries {
		pair := [2]string{key.plugin, key.connection}
		byConnection[pair] = append(byConnection[pair], *entry)
	}
	document := detailsDocument{
		Version: graphHistoryDetailsVersion, CompactedAt: d.compactedAt, Connections: make([]detailsConnection, 0, len(byConnection)), Questions: make([]detailsQuestion, 0, len(d.questions)),
		Clears: make([]detailsClear, 0, len(d.clears)), Histories: make([]detailsHistory, 0, len(d.histories)), Overflowed: environmentsOf(d.overflowed), UnreadableAt: d.unreadableAt,
		Removed: make([]detailsRemoved, 0, len(d.removed)),
	}
	for pair, types := range byConnection {
		slices.SortFunc(types, func(a, b detailsEntry) int { return cmp.Compare(a.Type, b.Type) })
		document.Connections = append(document.Connections, detailsConnection{Plugin: pair[0], Connection: pair[1], Types: types})
	}
	slices.SortFunc(document.Connections, func(a, b detailsConnection) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	for _, question := range d.questions {
		document.Questions = append(document.Questions, *question)
	}
	slices.SortFunc(document.Questions, func(a, b detailsQuestion) int {
		return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type))
	})
	for _, cleared := range d.clears {
		document.Clears = append(document.Clears, *cleared)
	}
	slices.SortFunc(document.Clears, func(a, b detailsClear) int { return cmp.Compare(a.Environment, b.Environment) })
	for history := range d.histories {
		document.Histories = append(document.Histories, history)
	}
	slices.SortFunc(document.Histories, func(a, b detailsHistory) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Environment, b.Environment))
	})
	for _, one := range d.removed {
		document.Removed = append(document.Removed, one)
	}
	slices.SortFunc(document.Removed, func(a, b detailsRemoved) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	return document
}

// unreadableSince is the instant the host found its record unreadable and began a new one, empty when it never did.
func (d *GraphHistoryDetailsRecord) unreadableSince() graphhistory.Instant {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.unlock()
	return d.unreadableAt
}

// withinLimitsLocked reports whether the record is within the limits a file is read with.
func (d *GraphHistoryDetailsRecord) withinLimitsLocked() bool {
	connections := make(map[[2]string]int)
	for key := range d.entries {
		connections[[2]string{key.plugin, key.connection}]++
	}
	if len(connections) > graphHistoryDetailsConnections || len(d.questions) > graphHistoryDetailsQuestions || len(d.clears) > graphHistoryDetailsClears || len(d.histories) > graphHistoryDetailsHistories || len(d.overflowed) > graphHistoryDetailsOverflowed || len(d.removed) > graphHistoryDetailsRemoved {
		return false
	}
	for _, types := range connections {
		if types > graphHistoryDetailsTypes {
			return false
		}
	}
	return !slices.ContainsFunc(slices.Collect(maps.Values(d.questions)), func(q *detailsQuestion) bool { return len(q.Covers) > graphHistoryDetailsCovers })
}

// trimLocked brings the record within its limits, and reports whether it changed. It drops what the host can observe again, in an order that
// does not change: the entries of the connections that sort last, which cost a question that the history is asked, and the markers
// that sort last, which cost the same. A question that is open is never dropped, and a connection past the limit of covers is not
// added to one.
func (d *GraphHistoryDetailsRecord) trimLocked() bool {
	changed := false
	byConnection := make(map[[2]string][]detailsKey)
	for key := range d.entries {
		pair := [2]string{key.plugin, key.connection}
		byConnection[pair] = append(byConnection[pair], key)
	}
	pairs := slices.SortedFunc(maps.Keys(byConnection), func(a, b [2]string) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	for i, pair := range pairs {
		keys := byConnection[pair]
		slices.SortFunc(keys, compareKeys)
		drop := i >= graphHistoryDetailsConnections
		for j, key := range keys {
			if drop || j >= graphHistoryDetailsTypes {
				delete(d.entries, key)
				changed = true
			}
		}
	}
	if len(d.questions) > graphHistoryDetailsQuestions {
		markers := make([]populationKey, 0, len(d.questions))
		for key, question := range d.questions {
			if question.Older == nil && question.Next == nil && len(question.Past) == 0 {
				markers = append(markers, key)
			}
		}
		slices.SortFunc(markers, comparePopulations)
		for len(d.questions) > graphHistoryDetailsQuestions && len(markers) > 0 {
			delete(d.questions, markers[len(markers)-1])
			markers = markers[:len(markers)-1]
			changed = true
		}
	}
	removed := d.trimRemovedLocked()
	cleared := d.trimClearsLocked()
	return removed || cleared || changed
}

func comparePopulations(a, b populationKey) int {
	return cmp.Or(cmp.Compare(a.environment, b.environment), cmp.Compare(a.typ, b.typ))
}

// saveLocked writes the record: whole, to a file of its own, flushed to disk and renamed over the old one, so that a crash
// leaves the old record or the new one and never half of either.
func (d *GraphHistoryDetailsRecord) saveLocked() error {
	d.touchLocked()
	if d.root == nil {
		return nil
	}
	if !d.withinLimitsLocked() {
		return errDetailsRecord
	}
	data, err := json.Marshal(d.documentLocked())
	if err != nil {
		return err
	}
	if len(data) > graphHistoryDetailsFileBytes {
		return errDetailsRecord
	}
	temporary := "graph-history-details-" + uuid.NewString() + ".tmp"
	file, err := d.root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, graphHistoryDetailsMode)
	if err != nil {
		return err
	}
	defer func() { _ = d.root.Remove(temporary) }()
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return d.root.Rename(temporary, graphHistoryDetailsFile)
}

// saveQuietLocked writes the record and logs a failure: for what the host can observe again if the write is lost, which is
// everything but a choice.
func (d *GraphHistoryDetailsRecord) saveQuietLocked() {
	if err := d.saveLocked(); err != nil {
		d.log.Warnw(context.Background(), "graph history could not write its record of details", "errorClass", telemetryutil.ErrorClass(err))
	}
}

// touchLocked says that the record changed. The caller holds the lock, and unlock tells whoever follows the record.
func (d *GraphHistoryDetailsRecord) touchLocked() {
	d.changed = true
}

// unlock releases the record's lock, and then tells whoever follows the record if it changed while the lock was held.
func (d *GraphHistoryDetailsRecord) unlock() {
	changed := d.changed
	d.changed = false
	d.mu.Unlock()
	if changed && d.notify != nil {
		d.notify()
	}
}
