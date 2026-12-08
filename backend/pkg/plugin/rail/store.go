package rail

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
)

// FileName is the file the order is kept in, in the host's state root.
const FileName = "plugin_rail.json"

// fileVersion is the version of the file's document. A file of another version is not read: it is kept aside, whole, and the rail starts from the plugins' own order.
const fileVersion = 1

const fileMode fs.FileMode = 0o600

// damagedSuffix is added to the name of a file that could not be read, which is kept aside under it.
const damagedSuffix = ".bak"

// Root is the part of the host's state root that the order's file needs. `*appstate.ScopedRoot` is one.
type Root interface {
	ReadFile(name string) ([]byte, error)
	OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error)
	Rename(oldpath, newpath string) error
	Remove(name string) error
}

// document is the file: one object, with the version first.
type document struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Store is the order, kept in a file. It is safe for concurrent use: every call takes the whole order, changes it as a whole and writes it before it answers, so
// two windows never see an order that was half made.
type Store struct {
	root   Root
	report func(error)

	mu     sync.Mutex
	loaded bool
	// unsaved: the order in memory is not the one in the file, for a write that failed; the next call writes it again.
	unsaved bool
	order   []Entry
}

// NewStore makes the store of the order kept in `root`; with no root it keeps the order in memory only. Nothing is read until it is first asked for. `report`,
// when it is given, is told of what the store carried on without: a file that could not be read and was kept aside (the rail starts over), and a place made for a
// new plugin that could not be written (it stands in the order and is written again on the next call).
func NewStore(root Root, report func(error)) *Store {
	return &Store{root: root, report: report, mu: sync.Mutex{}, loaded: false, unsaved: false, order: nil}
}

func (s *Store) tell(err error) {
	if s.report != nil {
		s.report(err)
	}
}

// Current answers the order as it is kept, and places no plugin: it is what a host that has not yet listed all of its plugins may say.
func (s *Store) Current() (Layout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return Layout{Entries: make([]Entry, 0)}, err
	}
	return layoutOf(s.order), nil
}

// Layout places the candidates that the order does not hold after those it does (see the package's rules), forgets the plugins that are gone beyond MaxRemembered
// and answers the order. `changed` says that the order was changed and written. When it could not be written the order is kept and answered all the same (a plugin that
// stands on the rail can be moved or hidden) and the failure is reported: the next call writes it again, for it is the file, not the answer, that failed.
func (s *Store) Layout(candidates []Candidate) (Layout, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return Layout{Entries: make([]Entry, 0)}, false, err
	}
	next := extended(s.order, candidates)
	if same(next, s.order) && !s.unsaved {
		return layoutOf(s.order), false, nil
	}
	s.order = next
	if err := s.write(next); err != nil {
		s.unsaved = true
		s.tell(err)
		return layoutOf(next), false, nil
	}
	s.unsaved = false
	return layoutOf(next), true, nil
}

// Move places `id` before `before`, or last when `before` is empty, and answers the order. A plugin that is already there changes nothing (`changed` is false).
// A plugin the order does not hold is ErrUnknown.
func (s *Store) Move(id, before string) (Layout, bool, error) {
	return s.change(func(order []Entry) ([]Entry, error) { return moved(order, id, before) })
}

// SetHidden takes `id` off the rail, or puts it back, and answers the order. It keeps its place either way. A plugin the order does not hold is ErrUnknown.
func (s *Store) SetHidden(id string, hidden bool) (Layout, bool, error) {
	return s.change(func(order []Entry) ([]Entry, error) { return shown(order, id, hidden) })
}

func (s *Store) change(edit func([]Entry) ([]Entry, error)) (Layout, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return Layout{Entries: make([]Entry, 0)}, false, err
	}
	next, err := edit(s.order)
	if err != nil {
		return layoutOf(s.order), false, err
	}
	if same(next, s.order) {
		return layoutOf(s.order), false, nil
	}
	if err = s.write(next); err != nil {
		return layoutOf(s.order), false, err
	}
	s.order, s.unsaved = next, false
	return layoutOf(next), true, nil
}

// layoutOf is a copy of the order for a caller to keep: the store's own is never handed out.
func layoutOf(order []Entry) Layout {
	entries := make([]Entry, len(order))
	copy(entries, order)
	return Layout{Entries: entries}
}

// load reads the file once. A file that is not there is an empty order. One that cannot be read (a permission) is an error, and is tried again on the next call.
// One that is not a document of this version, or holds a place that cannot be, is kept aside under FileName+".bak" and the order starts empty. The caller holds mu.
func (s *Store) load() error {
	if s.loaded {
		return nil
	}
	s.order = make([]Entry, 0)
	if s.root == nil {
		s.loaded = true
		return nil
	}

	data, err := s.root.ReadFile(FileName)
	if errors.Is(err, fs.ErrNotExist) {
		s.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the rail's order: %w", err)
	}

	order, err := decode(data)
	if err != nil {
		if keepErr := s.keepAside(); keepErr != nil {
			return fmt.Errorf("keep aside the rail's order (%w) that could not be read: %w", keepErr, err)
		}
		s.loaded = true
		s.tell(err)
		return nil
	}
	s.order = order
	s.loaded = true
	return nil
}

// decode reads a document. A place with no id is left out, and so is a second place of one plugin: an order that was edited by hand is repaired, not refused.
func decode(data []byte) ([]Entry, error) {
	var read document
	if err := json.Unmarshal(data, &read); err != nil {
		return nil, fmt.Errorf("the rail's order is not a document: %w", err)
	}
	if read.Version != fileVersion {
		return nil, fmt.Errorf("the rail's order is of version %d, and this host reads version %d", read.Version, fileVersion)
	}
	order := make([]Entry, 0, len(read.Entries))
	for _, entry := range read.Entries {
		if entry.ID == "" || indexOf(order, entry.ID) >= 0 {
			continue
		}
		order = append(order, entry)
	}
	return order, nil
}

func (s *Store) keepAside() error {
	aside := FileName + damagedSuffix
	if err := s.root.Remove(aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return s.root.Rename(FileName, aside)
}

// write replaces the file with the order: the new content is written and synced beside it, then renamed over it, so a file is whole or it is the one before.
// With no root there is nothing to write. The caller holds mu.
func (s *Store) write(order []Entry) error {
	if s.root == nil {
		return nil
	}
	data, err := json.MarshalIndent(document{Version: fileVersion, Entries: slices.Clone(order)}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the rail's order: %w", err)
	}
	data = append(data, '\n')

	temporary := FileName + ".tmp"
	file, err := s.root.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, fileMode)
	if err != nil {
		return fmt.Errorf("open the rail's order: %w", err)
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err = errors.Join(writeErr, file.Close()); err != nil {
		_ = s.root.Remove(temporary)
		return fmt.Errorf("write the rail's order: %w", err)
	}
	if err = s.root.Rename(temporary, FileName); err != nil {
		_ = s.root.Remove(temporary)
		return fmt.Errorf("replace the rail's order: %w", err)
	}
	return nil
}
