// Package settings keeps what a person set for the checks of each connection, in the settings database.
//
// One rule. Every change asked for has its place in one order, taken when it is asked, and one writer at a time takes
// them in that order. A change that narrows what checks do (off, a check disabled, a suppression added) is in force from
// that moment, whether or not its write lands. Every other change (which widens, or erases) is in force once written.
// What is in force is always the written document with every narrowing not yet written replayed over it, in order. A
// call returns nil only once a document that holds its change is written: the last one asked wins.
package settings

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// Category is where the documents are kept in the settings database.
const Category = "checks-v1"

// Database is what the store uses of the settings database.
type Database interface {
	LoadCategory(categoryID string) (map[string]any, error)
	SaveCategory(categoryID string, values map[string]any) error
}

// WriteError is a write the database refused. Its text is fixed, because the cause names files of the person's machine;
// trusted callers may unwrap the cause.
type WriteError struct{ cause error }

func (e *WriteError) Error() string { return "the check settings could not be saved" }

// Unwrap returns what the database answered.
func (e *WriteError) Unwrap() error { return e.cause }

// noDocument is what a connection that nothing was set for has.
func noDocument() Document {
	return Document{Off: false, Checks: map[string]Check{}, Suppressions: nil}
}

// offDocument is what a connection whose settings cannot be known has.
func offDocument() Document { return Document{Off: true, Checks: nil, Suppressions: nil} }

type key struct{ plugin, connection string }

// String is the key of the document in the category. The length keeps two pairs from spelling one key.
func (k key) String() string { return fmt.Sprintf("%d:%s%s", len(k.plugin), k.plugin, k.connection) }

// parseKey reads the one spelling of a key that String writes.
func parseKey(s string) (key, bool) {
	none := key{plugin: "", connection: ""}
	length, rest, ok := strings.Cut(s, ":")
	n, err := strconv.Atoi(length)
	if !ok || err != nil || n < 1 || n >= len(rest) {
		return none, false
	}
	k := key{plugin: rest[:n], connection: rest[n:]}
	if !k.valid() || k.String() != s {
		return none, false
	}
	return k, true
}

// valid says that the store can hold the settings of the pair: whatever names a host gives its connections.
func (k key) valid() bool {
	return k.plugin != "" && len(k.plugin) <= ident.MaxPluginIDBytes && utf8.ValidString(k.plugin) &&
		k.connection != "" && len(k.connection) <= ident.MaxConnectionIDBytes && utf8.ValidString(k.connection)
}

type entry struct {
	// written is what the database holds.
	written Document
	// unwritten are the narrowings whose write failed, in the order they were asked for. The next write takes them.
	unwritten []*request
	damaged   bool
}

// request is a change that was asked for.
type request struct {
	// key is the document of an edit.
	key key
	// erases, when set, says which documents an erasure forgets. An edit has apply instead.
	erases func(key) bool
	apply  func(*Document)
	// added is what the edit can add to a document, for the bounds.
	added   addition
	narrows bool
	// atOnce marks an erasure of key that is in force from the moment it has its place (EraseLater).
	atOnce bool
	// off is what an edit that turns the connection off or on sets.
	off *bool
	// one marks an erasure of the single document of key; another takes every document of key's plugin.
	one bool
	// since, when set, is the count of erasures of key that the request still has to see (Store.Since).
	since *uint64
	// check and change are of an edit of one check.
	check  string
	change func(Check) Check
	// holds, when set, says that the document is still what the edit was asked about.
	holds func(Document) bool

	// done, failed and erased are the outcome, under the writing token.
	done   bool
	failed error
	erased []key
}

// Store holds the documents in memory and writes them through.
type Store struct {
	db Database

	// writing holds one token and is held by the one writer. mu is never held across a write: nothing asked of the store
	// waits for the disk to be in force. A channel, so that a test's bubble sees a writer that waits.
	writing chan struct{}
	// stored is the category as the database holds it, under writing. What this version cannot read stays in it.
	stored map[string]any

	mu      sync.Mutex
	down    bool
	entries map[key]*entry
	// queue holds the requests not yet written, in the order they were asked. The one at the head is the one the writer
	// has; it leaves the queue in the same hold of mu that takes its outcome into entries.
	queue    []*request
	watchers map[int]func(plugin, connection string)
	next     int
	// erased and erasedPlugins count the erasures asked for, of one connection and of a plugin, for [Store.Since].
	erased        map[key]uint64
	erasedPlugins map[string]uint64
}

// Open reads the documents of db. Without one that can be read, every connection is off and nothing is written.
func Open(db Database) *Store {
	s := new(Store)
	s.db, s.writing = db, make(chan struct{}, 1)
	s.entries, s.watchers = map[key]*entry{}, map[int]func(string, string){}
	s.erased, s.erasedPlugins = map[key]uint64{}, map[string]uint64{}
	if db == nil {
		s.down = true
		return s
	}
	stored, err := db.LoadCategory(Category)
	if err != nil {
		s.down = true
		return s
	}
	s.stored = maps.Clone(stored)
	if s.stored == nil {
		s.stored = map[string]any{}
	}
	for name, value := range s.stored {
		k, ok := parseKey(name)
		if !ok {
			continue
		}
		document, decodeErr := decode(value)
		if decodeErr != nil {
			document = noDocument()
		}
		s.entries[k] = &entry{written: document, unwritten: nil, damaged: decodeErr != nil}
	}
	return s
}

// For returns the document of a connection. It is off for one whose settings cannot be known: the database or the
// document cannot be read, or the store cannot hold the pair.
func (s *Store) For(plugin, connection string) Document {
	k := key{plugin, connection}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.entries[k]; s.down || !k.valid() || (e != nil && e.damaged && !s.gone(k)) {
		return offDocument()
	}
	return s.inForce(k)
}

// Off reports whether a connection is off, as For does, without copying its document.
func (s *Store) Off(plugin, connection string) bool {
	k := key{plugin, connection}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[k]
	if s.down || !k.valid() || (e != nil && e.damaged && !s.gone(k)) {
		return true
	}
	off := false
	if e != nil {
		off = e.written.Off
		for _, r := range e.unwritten {
			if r.off != nil {
				off = *r.off
			}
		}
	}
	for _, r := range s.queue {
		switch {
		case r.atOnce && r.key == k:
			off = false
		case r.erases == nil && r.narrows && r.key == k && r.off != nil:
			off = *r.off
		}
	}
	return off
}

// gone says that an erasure that is in force at once waits for the document. mu is held.
func (s *Store) gone(k key) bool {
	return slices.ContainsFunc(s.queue, func(r *request) bool { return r.atOnce && r.key == k })
}

// inForce is the written document with every narrowing not yet written replayed over it. mu is held.
func (s *Store) inForce(k key) Document {
	d := noDocument()
	if e := s.entries[k]; e != nil {
		d = e.written.clone()
		for _, r := range e.unwritten {
			r.apply(&d)
		}
	}
	for _, r := range s.queue {
		switch {
		case r.atOnce && r.key == k:
			d = noDocument()
		case r.erases == nil && r.narrows && r.key == k:
			r.apply(&d)
		}
	}
	return d
}

// asked is the document as it would be if every request so far were written. mu is held.
func (s *Store) asked(k key) Document {
	d := noDocument()
	if e := s.entries[k]; e != nil {
		d = e.written.clone()
		for _, r := range e.unwritten {
			r.apply(&d)
		}
	}
	for _, r := range s.queue {
		switch {
		case r.erases != nil && r.erases(k):
			d = noDocument()
		case r.erases == nil && r.key == k:
			r.apply(&d)
		}
	}
	return d
}

// Damaged says that the document of a connection is there and cannot be read: the connection is off, and only erasing
// the document gets it back.
func (s *Store) Damaged(plugin, connection string) bool {
	k := key{plugin, connection}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[k]
	return !s.down && e != nil && e.damaged && !s.gone(k)
}

// SetOff turns every check of a connection off, or back on. Off is taken whatever the document holds.
func (s *Store) SetOff(plugin, connection string, off bool) error {
	return s.setOff(plugin, connection, off, nil)
}

func (s *Store) setOff(plugin, connection string, off bool, since *uint64) error {
	r := edit(plugin, connection, func(d *Document) { d.Off = off })
	r.narrows, r.off, r.since = off, &off, since
	return s.submit(r, nil)
}

// SetCheck replaces what a person set for one check. The zero Check removes it.
func (s *Store) SetCheck(plugin, connection, id string, choice Check) error {
	choice = choice.clone()
	return s.changeCheck(plugin, connection, id, nil, func(Check) Check { return choice }, nil)
}

// changeCheck makes change of what holds for one check once every request before it is written, so that two changes of
// one check keep what each says. change sets the members it is about and nothing else, answers the same however often it
// is asked, and keeps nothing of what it is given. A change that leaves the zero Check removes it. holds, when set, says
// that the check is still what the change was asked about.
func (s *Store) changeCheck(plugin, connection, id string, holds func(Check) bool, change func(Check) Check, since *uint64) error {
	r := edit(plugin, connection, func(d *Document) {
		// Each document it is applied to gets its own: For hands documents out.
		next := change(d.Checks[id].clone()).clone()
		if next.zero() {
			delete(d.Checks, id)
			return
		}
		d.Checks[id] = next
	})
	// What turns the check off whatever it was narrows.
	alone := change(Check{Enabled: nil, Params: nil, Severity: ""})
	r.narrows, r.since = alone.Enabled != nil && !*alone.Enabled, since
	r.check, r.change = id, change
	if holds != nil {
		r.holds = func(d Document) bool { return holds(d.Checks[id].clone()) }
	}
	return s.submit(r, nil)
}

func (c Check) zero() bool { return c.Enabled == nil && len(c.Params) == 0 && c.Severity == "" }

// PutSuppression adds a suppression, or replaces the one with its id. A replacement may hide less than what it
// replaces, so only an addition narrows.
func (s *Store) PutSuppression(plugin, connection string, suppression Suppression) error {
	return s.putSuppression(plugin, connection, suppression, nil)
}

func (s *Store) putSuppression(plugin, connection string, suppression Suppression, since *uint64) error {
	if err := validateSuppression(suppression); err != nil {
		return err
	}
	r := edit(plugin, connection, func(d *Document) {
		at, found := d.suppression(suppression.ID)
		if found {
			d.Suppressions[at] = suppression
			return
		}
		d.Suppressions = slices.Insert(d.Suppressions, at, suppression)
	})
	r.added, r.since = addedSuppression(suppression), since
	return s.submit(r, func() {
		now, later := s.inForce(r.key), s.asked(r.key)
		_, present := now.suppression(suppression.ID)
		_, coming := later.suppression(suppression.ID)
		r.narrows = !present && !coming
	})
}

// RemoveSuppression removes a suppression.
func (s *Store) RemoveSuppression(plugin, connection, id string) error {
	return s.submit(removal(plugin, connection, id), nil)
}

func removal(plugin, connection, id string) *request {
	return edit(plugin, connection, func(d *Document) {
		if at, found := d.suppression(id); found {
			d.Suppressions = slices.Delete(d.Suppressions, at, at+1)
		}
	})
}

// Erase forgets what was set for a connection, whether or not it can be read.
func (s *Store) Erase(plugin, connection string) error {
	return s.submit(connectionErasure(key{plugin, connection}), nil)
}

func connectionErasure(of key) *request {
	r := erasure(func(k key) bool { return k == of })
	r.key, r.one = of, true
	return r
}

// Since is the settings of one connection as they were when it was taken: its writes are refused with [ErrRemoved] once
// the connection's settings were erased, by its removal or by the plugin's. It is for a change that a person is asked
// about, during which the connection may be removed and another be made under its id.
type Since struct {
	store              *Store
	plugin, connection string
	erased             uint64
}

// Since takes the settings of a connection as they are now.
func (s *Store) Since(plugin, connection string) Since {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Since{store: s, plugin: plugin, connection: connection, erased: s.erasures(key{plugin, connection})}
}

// erasures counts the erasures that took the document. mu is held.
func (s *Store) erasures(k key) uint64 { return s.erased[k] + s.erasedPlugins[k.plugin] }

// SetOff is [Store.SetOff].
func (at Since) SetOff(off bool) error {
	return at.store.setOff(at.plugin, at.connection, off, &at.erased)
}

// ChangeCheck makes change of what holds for one check, inside the store's own order of writes. holds, when set, is
// asked there whether the check is still what the change was about: if not, nothing is written and the answer is
// [ErrChanged].
func (at Since) ChangeCheck(id string, holds func(Check) bool, change func(Check) Check) error {
	return at.store.changeCheck(at.plugin, at.connection, id, holds, change, &at.erased)
}

// PutSuppression is [Store.PutSuppression].
func (at Since) PutSuppression(suppression Suppression) error {
	return at.store.putSuppression(at.plugin, at.connection, suppression, &at.erased)
}

// RemoveSuppression is [Store.RemoveSuppression] of a suppression that is there: [ErrChanged] for one that is gone.
func (at Since) RemoveSuppression(id string) error {
	r := removal(at.plugin, at.connection, id)
	r.since = &at.erased
	r.holds = func(d Document) bool {
		_, found := d.suppression(id)
		return found
	}
	return at.store.submit(r, nil)
}

// Erase is [Store.Erase].
func (at Since) Erase() error {
	r := connectionErasure(key{at.plugin, at.connection})
	r.since = &at.erased
	return at.store.submit(r, nil)
}

// EraseLater erases what was set for a connection from what is in force, at once, and returns what writes that down. It
// does no I/O itself: for a connection that is removed, under whose id another may be made before the write. What is
// asked of the store afterwards follows the erasure. It is in force also when it cannot be written.
func (s *Store) EraseLater(plugin, connection string) func() error {
	r := connectionErasure(key{plugin, connection})
	r.atOnce = true
	if err := s.place(r, nil); err != nil {
		return func() error { return err }
	}
	return func() error {
		s.write(r)
		for _, k := range r.erased {
			s.tell(k)
		}
		return r.failed
	}
}

// ErasePlugin forgets what was set for every connection of a plugin.
func (s *Store) ErasePlugin(plugin string) error {
	r := erasure(func(k key) bool { return k.plugin == plugin })
	r.key.plugin = plugin
	return s.submit(r, nil)
}

func edit(plugin, connection string, apply func(*Document)) *request {
	r := new(request)
	r.key, r.apply = key{plugin, connection}, apply
	return r
}

func erasure(erases func(key) bool) *request {
	r := new(request)
	r.erases = erases
	return r
}

// Watch calls changed when the document of a connection changes, until the returned function is called. It is called
// with no lock held, and may call the store. Calls may run at once and in another order than the changes: a watcher
// reads For for what is in force.
func (s *Store) Watch(changed func(plugin, connection string)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.next
	s.next++
	s.watchers[id] = changed
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, id)
	}
}

func (s *Store) tell(k key) {
	s.mu.Lock()
	watchers := slices.Collect(maps.Values(s.watchers))
	s.mu.Unlock()
	for _, changed := range watchers {
		changed(k.plugin, k.connection)
	}
}

// submit gives a request its place, and returns once it has been written or refused. classify, when set, runs as the
// place is taken, under mu.
func (s *Store) submit(r *request, classify func()) error {
	if err := s.place(r, classify); err != nil {
		return err
	}
	// Read before the writer has the request: a narrowing is told as soon as it is in force.
	narrows := r.erases == nil && r.narrows
	if narrows {
		s.tell(r.key)
	}
	s.write(r)
	switch {
	case r.erases != nil:
		for _, k := range r.erased {
			s.tell(k)
		}
	case !narrows && r.failed == nil:
		s.tell(r.key)
	}
	return r.failed
}

// place puts a request at the end of the order, or refuses it.
func (s *Store) place(r *request, classify func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return ErrUnavailable
	}
	if r.since != nil && *r.since != s.erasures(r.key) {
		return ErrRemoved
	}
	if r.erases == nil {
		if !r.key.valid() {
			return ErrInvalid
		}
		if e := s.entries[r.key]; e != nil && e.damaged && !s.erasing(r.key) {
			return ErrDamaged
		}
		if r.holds != nil && !r.holds(s.asked(r.key)) {
			return ErrChanged
		}
		if r.change != nil {
			// What the change comes to on what is asked for so far is what has to be valid and to fit.
			next := r.change(s.asked(r.key).Checks[r.check])
			if err := validateCheck(r.check, next); err != nil {
				return err
			}
			if !next.zero() {
				r.added = addedCheck(r.check, next)
			}
		}
		if !s.fits(r) {
			return ErrInvalid
		}
		if classify != nil {
			classify()
		}
	}
	s.queue = append(s.queue, r)
	switch {
	case r.erases == nil:
	case r.one:
		s.erased[r.key]++
	default:
		s.erasedPlugins[r.key.plugin]++
	}
	return nil
}

// erasing says that an erasure of the document waits. mu is held.
func (s *Store) erasing(k key) bool {
	return slices.ContainsFunc(s.queue, func(r *request) bool { return r.erases != nil && r.erases(k) })
}

// fits says that the document stays within its bounds whichever of the requests before this one land: everything any of
// them adds is counted, each at its largest. A request that adds nothing, off among them, always fits. mu is held.
func (s *Store) fits(r *request) bool {
	if r.added.empty() {
		return true
	}
	total := newSizes()
	if e := s.entries[r.key]; e != nil && !e.damaged {
		total.document(e.written)
		for _, earlier := range e.unwritten {
			total.add(earlier.added)
		}
	}
	for _, earlier := range s.queue {
		if earlier.erases == nil && earlier.key == r.key {
			total.add(earlier.added)
		}
	}
	total.add(r.added)
	return total.within()
}

// write takes requests from the head of the order until r has been taken.
func (s *Store) write(r *request) {
	s.writing <- struct{}{}
	defer func() { <-s.writing }()
	for !r.done {
		s.writeHead()
	}
}

// writeHead writes the request at the head of the order. writing is held.
func (s *Store) writeHead() {
	s.mu.Lock()
	r := s.queue[0]
	values, settle, err := s.prepare(r)
	s.mu.Unlock()

	if err == nil && values != nil {
		if saveErr := s.db.SaveCategory(Category, maps.Clone(values)); saveErr != nil {
			err = &WriteError{cause: saveErr}
		} else {
			s.stored = values
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	settle(err == nil)
	s.queue = slices.Delete(s.queue, 0, 1)
	r.done, r.failed = true, err
}

// prepare is the category with the request written, nil when there is nothing to write, and what to do under mu once it
// is known whether the write landed. mu is held, and writing.
func (s *Store) prepare(r *request) (map[string]any, func(landed bool), error) {
	if r.erases != nil {
		values, settle := s.prepareErasure(r)
		return values, settle, nil
	}
	return s.prepareEdit(r)
}

func nothing(bool) {}

func (s *Store) prepareErasure(r *request) (map[string]any, func(landed bool)) {
	values := maps.Clone(s.stored)
	var erased []key
	for k := range s.entries {
		if r.erases(k) {
			erased = append(erased, k)
			delete(values, k.String())
		}
	}
	if len(erased) == 0 {
		return nil, nothing
	}
	return values, func(landed bool) {
		if !landed && !r.atOnce {
			return
		}
		// An erasure that was in force at once stays so: the next write of the category carries it.
		if !landed {
			for _, k := range erased {
				delete(s.stored, k.String())
			}
		}
		for _, k := range erased {
			delete(s.entries, k)
		}
		r.erased = erased
	}
}

func (s *Store) prepareEdit(r *request) (map[string]any, func(landed bool), error) {
	values := maps.Clone(s.stored)
	e := s.entries[r.key]
	if e == nil {
		e = &entry{written: noDocument(), unwritten: nil, damaged: false}
	}
	// The erasure it waited behind did not land.
	if e.damaged {
		return nil, nothing, ErrDamaged
	}
	next := e.written.clone()
	for _, earlier := range e.unwritten {
		earlier.apply(&next)
	}
	// A request before this one that did not land leaves another document than the one that was asked about.
	if r.holds != nil && !r.holds(next) {
		return nil, nothing, ErrChanged
	}
	r.apply(&next)
	// What has ended takes no room.
	next.prune(time.Now())
	// A narrowing that is not written stays in force.
	keep := func() {
		if r.narrows {
			e.unwritten = append(e.unwritten, r)
			s.entries[r.key] = e
		}
	}
	text, err := next.encode()
	if err != nil {
		return nil, func(bool) { keep() }, err
	}
	if next.empty() {
		delete(values, r.key.String())
	} else {
		values[r.key.String()] = text
	}
	return values, func(landed bool) {
		switch {
		case !landed:
			keep()
		case next.empty():
			delete(s.entries, r.key)
		default:
			e.written, e.unwritten = next, nil
			s.entries[r.key] = e
		}
	}, nil
}
