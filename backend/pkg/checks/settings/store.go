// Package settings keeps what a person set for the checks of each connection, in the settings database.
//
// A change that narrows what checks do (off, a check disabled, a suppression added) holds in memory at once, is told, and
// is then written: when the write fails it still holds. Every other change widens, and holds only once it is written.
package settings

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Category is where the documents are kept in the settings database.
const Category = "checks-v1"

// Database is what the store uses of the settings database.
type Database interface {
	LoadCategory(categoryID string) (map[string]any, error)
	SaveCategory(categoryID string, values map[string]any) error
}

// noDocument is what a connection that nothing was set for has.
func noDocument() Document { return Document{Off: false, Checks: nil, Suppressions: nil} }

// change is one edit of a document.
type change func(*Document)

// narrowing is a change that no write has taken yet, and its place among all the changes asked for.
type narrowing struct {
	asked uint64
	apply change
}

type key struct{ plugin, connection string }

// String is the key of the document in the category. The length keeps two pairs from spelling one key.
func (k key) String() string { return fmt.Sprintf("%d:%s%s", len(k.plugin), k.plugin, k.connection) }

func parseKey(s string) (key, bool) {
	length, rest, ok := strings.Cut(s, ":")
	n, err := strconv.Atoi(length)
	if !ok || err != nil || n < 1 || n >= len(rest) {
		return key{plugin: "", connection: ""}, false
	}
	return key{plugin: rest[:n], connection: rest[n:]}, true
}

func (k key) valid() bool {
	return isText(k.plugin, 1, maxAuthorBytes) && isText(k.connection, 1, maxSubjectBytes)
}

type entry struct {
	// written is what the database holds.
	written Document
	// pending are the narrowings that no write has taken yet, in the order they were asked for.
	pending []narrowing
	// current is written with pending applied. It is replaced and never changed.
	current Document
	damaged bool
}

// Store holds the documents in memory and writes them through.
type Store struct {
	db Database

	// writing holds one token and is held across a write, so that writes land in the order they read the documents. mu is
	// never held across one: a narrowing does not wait for the disk to hold. A channel, so that a test's bubble sees a
	// writer that waits.
	writing chan struct{}
	// stored is the category as the database holds it, under writing. What this version cannot read stays in it.
	stored map[string]any

	mu       sync.Mutex
	asked    uint64
	down     bool
	entries  map[key]*entry
	watchers map[int]func(plugin, connection string)
	next     int
}

// Open reads the documents of db. Without one that can be read, every connection is off and nothing is written.
func Open(db Database) *Store {
	s := new(Store)
	s.db, s.writing = db, make(chan struct{}, 1)
	s.entries, s.watchers = map[key]*entry{}, map[int]func(string, string){}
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
		e := new(entry)
		e.written, e.current, e.damaged = document, document, decodeErr != nil
		s.entries[k] = e
	}
	return s
}

// For returns the document of a connection.
func (s *Store) For(plugin, connection string) Document {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key{plugin, connection}]
	switch {
	case s.down || (e != nil && e.damaged):
		return Document{Off: true, Checks: nil, Suppressions: nil}
	case e == nil:
		return noDocument()
	}
	return e.current.clone()
}

// SetOff turns every check of a connection off, or back on.
func (s *Store) SetOff(plugin, connection string, off bool) error {
	apply := func(d *Document) { d.Off = off }
	if off {
		return s.narrow(key{plugin, connection}, apply)
	}
	return s.widen(key{plugin, connection}, apply)
}

// SetCheck replaces what a person set for one check. The zero Check removes it.
func (s *Store) SetCheck(plugin, connection, id string, choice Check) error {
	if err := validateCheck(id, choice); err != nil {
		return err
	}
	choice = choice.clone()
	apply := func(d *Document) {
		if choice.Enabled == nil && len(choice.Params) == 0 && choice.Severity == "" {
			delete(d.Checks, id)
			return
		}
		d.Checks[id] = choice
	}
	if choice.Enabled != nil && !*choice.Enabled {
		return s.narrow(key{plugin, connection}, apply)
	}
	return s.widen(key{plugin, connection}, apply)
}

// PutSuppression adds a suppression, or replaces the one with its id. A replacement may hide less than what it
// replaces, so it holds once written.
func (s *Store) PutSuppression(plugin, connection string, suppression Suppression) error {
	if err := validateSuppression(suppression); err != nil {
		return err
	}
	apply := func(d *Document) {
		at, found := d.suppression(suppression.ID)
		if found {
			d.Suppressions[at] = suppression
			return
		}
		d.Suppressions = slices.Insert(d.Suppressions, at, suppression)
	}
	k := key{plugin, connection}
	adds := func(d Document) bool {
		_, found := d.suppression(suppression.ID)
		return !found
	}
	if err := s.hold(k, adds, apply); !errors.Is(err, errReplaces) {
		return s.held(k, err)
	}
	return s.widen(k, apply)
}

// RemoveSuppression removes a suppression.
func (s *Store) RemoveSuppression(plugin, connection, id string) error {
	return s.widen(key{plugin, connection}, func(d *Document) {
		if at, found := d.suppression(id); found {
			d.Suppressions = slices.Delete(d.Suppressions, at, at+1)
		}
	})
}

// Erase forgets what was set for a connection, whether or not it can be read.
func (s *Store) Erase(plugin, connection string) error {
	return s.erase(func(k key) bool { return k == key{plugin, connection} })
}

// ErasePlugin forgets what was set for every connection of a plugin.
func (s *Store) ErasePlugin(plugin string) error {
	return s.erase(func(k key) bool { return k.plugin == plugin })
}

// Watch calls changed when the document of a connection changes, until the returned function is called. It is called
// with no lock held, and may call the store.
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

// open returns the entry a change is made to. mu is held.
func (s *Store) open(k key) (*entry, error) {
	if s.down {
		return nil, ErrUnavailable
	}
	if !k.valid() {
		return nil, ErrInvalid
	}
	e := s.entries[k]
	if e == nil {
		e = new(entry)
		s.entries[k] = e
	}
	if e.damaged {
		return nil, ErrDamaged
	}
	return e, nil
}

func (s *Store) narrow(k key, apply change) error {
	return s.held(k, s.hold(k, nil, apply))
}

// held tells and writes a narrowing that memory took.
func (s *Store) held(k key, err error) error {
	if err != nil {
		return err
	}
	s.tell(k)
	return s.write(k, nil)
}

var errReplaces = errors.New("the change replaces rather than narrows")

// hold applies a narrowing to memory, when the document stays within its bounds with it. narrows, when set, says of the
// document the change is made to whether it narrows it.
func (s *Store) hold(k key, narrows func(Document) bool, apply change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, err := s.open(k)
	if err != nil {
		return err
	}
	if narrows != nil && !narrows(e.current) {
		return errReplaces
	}
	next := e.current.clone()
	apply(&next)
	if _, boundErr := next.bounded(); boundErr != nil {
		return boundErr
	}
	s.asked++
	e.pending = append(e.pending, narrowing{asked: s.asked, apply: apply})
	e.current = next
	return nil
}

func (s *Store) widen(k key, apply change) error {
	s.mu.Lock()
	s.asked++
	asked := s.asked
	s.mu.Unlock()
	if err := s.write(k, &narrowing{asked: asked, apply: apply}); err != nil {
		return err
	}
	s.tell(k)
	return nil
}

// bounded is the document as it would be written, when it is within every bound.
func (d Document) bounded() (string, error) {
	if err := d.validate(); err != nil {
		return "", err
	}
	return d.encode()
}

// write writes the pending narrowings of a document and widening, which is nil when there is none, each in its place:
// a widening never undoes a narrowing asked for after it.
func (s *Store) write(k key, widening *narrowing) error {
	s.writing <- struct{}{}
	defer func() { <-s.writing }()

	s.mu.Lock()
	e, err := s.open(k)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	taken := e.pending
	next := e.written.clone()
	s.mu.Unlock()

	// An earlier write took them.
	if widening == nil && len(taken) == 0 {
		return nil
	}
	due := widening
	for _, n := range taken {
		if due != nil && due.asked < n.asked {
			due.apply(&next)
			due = nil
		}
		n.apply(&next)
	}
	if due != nil {
		due.apply(&next)
	}
	text, err := next.bounded()
	if err != nil {
		return err
	}
	values := maps.Clone(s.stored)
	if next.empty() {
		delete(values, k.String())
	} else {
		values[k.String()] = text
	}
	if saveErr := s.db.SaveCategory(Category, maps.Clone(values)); saveErr != nil {
		return fmt.Errorf("write the check settings: %w", saveErr)
	}
	s.stored = values

	s.mu.Lock()
	defer s.mu.Unlock()
	e.written = next
	s.settle(e, len(taken))
	return nil
}

// settle drops the narrowings a write took and puts the others, made while it ran, back over what was written. mu is
// held.
func (s *Store) settle(e *entry, taken int) {
	e.pending = slices.Delete(e.pending, 0, taken)
	current := e.written.clone()
	for _, n := range e.pending {
		n.apply(&current)
	}
	e.current = current
}

func (s *Store) erase(matches func(key) bool) error {
	erased, err := s.remove(matches)
	for _, k := range erased {
		s.tell(k)
	}
	return err
}

// remove writes the category without the documents that match and then forgets them.
func (s *Store) remove(matches func(key) bool) ([]key, error) {
	s.writing <- struct{}{}
	defer func() { <-s.writing }()

	s.mu.Lock()
	if s.down {
		s.mu.Unlock()
		return nil, ErrUnavailable
	}
	taken := map[key]int{}
	for k, e := range s.entries {
		if matches(k) {
			taken[k] = len(e.pending)
		}
	}
	s.mu.Unlock()
	if len(taken) == 0 {
		return nil, nil
	}

	values := maps.Clone(s.stored)
	for k := range taken {
		delete(values, k.String())
	}
	if err := s.db.SaveCategory(Category, maps.Clone(values)); err != nil {
		return nil, fmt.Errorf("erase the check settings: %w", err)
	}
	s.stored = values

	s.mu.Lock()
	defer s.mu.Unlock()
	for k, n := range taken {
		e := s.entries[k]
		e.written, e.damaged = noDocument(), false
		s.settle(e, n)
	}
	return slices.Collect(maps.Keys(taken)), nil
}
