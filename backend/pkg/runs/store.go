package runs

import (
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	folderName    = "runs"
	keyName       = "runs.key" // Outside the folder, so that who copies the runs has not the key as well.
	dismissedName = "dismissed.json"
	fileSuffix    = ".json"
	partSuffix    = ".tmp" // Of ReplaceFile.
	folderMode    = 0o700
	keyBytes      = 32

	keptAfterEnd = 24 * time.Hour
	keptUnknown  = 30 * 24 * time.Hour // Also how long a file that cannot be read warns.
)

var (
	// ErrKnown is why Begin saved nothing: the press has a file.
	ErrKnown = errors.New("the press has a run already")
	// ErrLeft is joined to the error of a Begin whose file could not be taken back: a line of it can be seen after a restart.
	ErrLeft = errors.New("the file of the run could not be removed")
	// ErrNoRun is why Change changed nothing.
	ErrNoRun = errors.New("there is no such run")
	// ErrOpen is why DismissOne dismissed nothing: the run goes on.
	ErrOpen = errors.New("the run is open")
)

// files is what the store needs of the state folder. A test stops it after any of its steps.
type files interface {
	ReadFile(name string) ([]byte, error)
	ReadDir(name string) ([]fs.DirEntry, error)
	Lstat(name string) (fs.FileInfo, error)
	MkdirAll(name string, mode fs.FileMode) error
	Remove(name string) error
	ReplaceFile(name string, data []byte) error
	SyncDirectory(name string) error
}

// Store holds the runs of the state folder. Only the instance that holds the lock of that folder may have one.
type Store struct {
	files files
	// beginning is held by what adds, removes or dismisses files.
	beginning sync.Mutex
	key       []byte
	keySaved  bool // Guarded by beginning.

	// mu guards everything below and the entries, but never a call to the disk or to a listener.
	mu        sync.Mutex
	broken    error // Why the presses of all plugins are unknown.
	closed    error // Why nobody knows which plugins have runs.
	plugins   map[string]*folder
	runs      map[string]*entry // By run ID, only those that this version reads.
	listeners []*listener
}

// folder has the runs of one plugin. Its name is the hash of the plugin.
type folder struct {
	broken  error // Why the presses of this plugin are unknown.
	synced  bool  // It was made and synced by this process.
	entries map[string]*entry
}

type kind int

const (
	readable kind = iota
	unreadable
	later // Made by a newer Omniview. It is never written.
)

type entry struct {
	// saving is held while the run changes, so that one slow save delays no other run.
	saving sync.Mutex
	path   string
	kind   kind
	file   File // Of a readable one.
	newer  Newer
	at     time.Time // Of a file that is not readable.
	warns  bool
	// forgotten: its plugin was removed, so no later answer brings a handle or a reference back.
	forgotten bool
	gone      bool // The file is no more. Its press stays known.
	untold    []File
	telling   bool
}

type listener struct{ told func(File) }

// Known is what became of a press that was used.
type Known struct {
	File       File // Zero where one of the others is true.
	Unreadable bool
	Later      bool // Made by a newer Omniview.
	Newer      Newer
}

// Newer is what can be read of a file of a later version.
type Newer struct {
	ID                                string // The name of the file, for DismissOne.
	RunID, By, Connection, Type, Name string
	// Warns: the question of a create of this type on this connection says that this one can have made the object.
	Warns bool
}

// Unread is a file that warns each question of its plugin, since it does not say what it made. DismissOne ends that.
type Unread struct {
	ID    string // The name of the file. A page may read it.
	Newer bool   // Made by a newer Omniview, else it cannot be read at all.
}

// Asked is the content of a press. The authority is not in it, since it changes at each start.
type Asked struct {
	Connection string                `json:"connection"`
	Provider   string                `json:"provider"`
	Type       string                `json:"type"`
	Name       string                `json:"name"`
	Scope      resourcev2.QueryScope `json:"scope"`
	Object     resourcev2.Value      `json:"object"`
}

// Open reads the runs of the state folder. After an error the store can be used, and it refuses every Begin. A run of
// LaneMutate that is open ended with the earlier process: nobody can ask for it. One of LaneWrite waits for a look.
func Open(root *appstate.ScopedRoot) (*Store, error) { return open(root, time.Now()) }

func open(disk files, now time.Time) (*Store, error) {
	s := &Store{
		files: disk, beginning: sync.Mutex{}, key: nil, keySaved: false,
		mu: sync.Mutex{}, broken: nil, closed: nil, plugins: map[string]*folder{}, runs: map[string]*entry{}, listeners: nil,
	}
	key := s.openKey()
	s.closed = s.openFolders(now)
	s.broken = errors.Join(key, s.closed)
	return s, s.broken
}

// openKey makes a new key where there is none. It is saved with the first run. With another key every old press counts as
// used for other content.
func (s *Store) openKey() error {
	key, err := s.files.ReadFile(keyName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(key) == keyBytes {
		s.key, s.keySaved = key, true
		return nil
	}
	s.key = make([]byte, keyBytes)
	_, _ = rand.Read(s.key) // It never fails.
	entries, err := s.files.ReadDir(".")
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), keyName+".") && strings.HasSuffix(e.Name(), partSuffix) {
			_ = s.files.Remove(e.Name()) // The next start tries again.
		}
	}
	return err
}

func (s *Store) openFolders(now time.Time) error {
	entries, err := s.files.ReadDir(folderName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		switch name := e.Name(); {
		case strings.HasSuffix(name, partSuffix):
			_ = s.files.Remove(folderName + "/" + name)
		case isHash(name):
			s.plugins[name] = s.openFolder(name, now)
		}
	}
	return nil
}

func (s *Store) openFolder(name string, now time.Time) *folder {
	path := folderName + "/" + name + "/"
	f := &folder{broken: nil, synced: false, entries: map[string]*entry{}}
	list, err := s.files.ReadDir(folderName + "/" + name)
	if err != nil {
		f.broken = err
		return f
	}
	dismissed := map[string]int64{}
	if raw, readErr := s.files.ReadFile(path + dismissedName); readErr == nil {
		_ = jsonv2.Unmarshal(raw, &dismissed) // Without it the warning is there again.
	}
	for _, item := range list {
		if strings.HasSuffix(item.Name(), partSuffix) {
			_ = s.files.Remove(path + item.Name())
			continue
		}
		press, ok := strings.CutSuffix(item.Name(), fileSuffix)
		if !ok || !isHash(press) {
			continue
		}
		e := s.openFile(path+item.Name(), name, now)
		if at, was := dismissed[press]; was && at == e.at.UnixMilli() {
			e.warns = false
		}
		f.entries[press] = e
	}
	return f
}

func (s *Store) openFile(path, plugin string, now time.Time) *entry {
	e := newEntry(path)
	raw, err := s.files.ReadFile(path)
	if err != nil {
		e.kind = unreadable
	} else {
		e.file, e.newer, e.kind = read(raw, plugin)
	}
	if e.kind == readable && (pathOf(e.file) != path || s.runs[e.file.RunID] != nil) { // It is a copy of another one.
		e.kind, e.file = unreadable, zero[File]()
	}
	if e.kind != readable {
		e.at = now
		if info, statErr := s.files.Lstat(path); statErr == nil {
			e.at = info.ModTime()
		}
		e.warns = now.Sub(e.at) <= keptUnknown
		return e
	}
	s.runs[e.file.RunID] = e
	e.forgotten = e.file.Forgotten()
	switch f := e.file; {
	case f.Open && f.Lane == LaneMutate:
		f.Open, f.Paused, f.Waits = false, "", nil
		f.Outcome, f.Effect = string(resourcev2.Unknown), string(resourcev2.EffectUnknown)
		f.Code, f.Ended, f.EndedBy = CodeClosed, now.UnixMilli(), EndedByHost
		_, _ = s.save(e, f) // Expire tries again, and another start finds the same.
		e.untold = nil      // Nobody listens yet.
	case f.Open:
		e.file.Paused = PausedRestart // Each start says so again, so it needs no save.
	}
	return e
}

func newEntry(path string) *entry {
	return &entry{
		saving: sync.Mutex{}, path: path, kind: readable, file: zero[File](), newer: zero[Newer](),
		at: time.Time{}, warns: false, forgotten: false, gone: false, untold: nil, telling: false,
	}
}

func zero[T any]() T {
	var none T
	return none
}

// read says what a file is. It is a run only if this version knows every member at every depth, by its exact name.
func read(raw []byte, plugin string) (File, Newer, kind) {
	var f File
	if err := jsonv2.Unmarshal(raw, &f, jsonv2.RejectUnknownMembers(true)); err == nil && f.Format == format &&
		(f.Lane == LaneMutate || f.Lane == LaneWrite) && f.Head.Verb == resourcev2.VerbCreate {
		if f.valid() != nil {
			return zero[File](), zero[Newer](), unreadable
		}
		return f, zero[Newer](), readable
	}
	var some struct {
		Format int    `json:"format"`
		RunID  string `json:"runId"`
		Plugin string `json:"plugin"`
		By     string `json:"by"`
		Head   struct {
			Route struct { // The SDK's own type reads strictly.
				Connection string `json:"connection"`
			} `json:"route"`
			Target struct {
				Type string `json:"type"`
			} `json:"target"`
			Name string `json:"name"`
		} `json:"head"`
	}
	if !json.Valid(raw) {
		return zero[File](), zero[Newer](), unreadable
	}
	_ = json.Unmarshal(raw, &some) // A member of another form costs itself.
	if some.Format < 1 || hash(some.Plugin) != plugin {
		return zero[File](), zero[Newer](), unreadable
	}
	return zero[File](), Newer{
		ID: "", RunID: some.RunID, By: some.By, Connection: some.Head.Route.Connection, Type: some.Head.Target.Type, Name: some.Head.Name, Warns: false,
	}, later
}

func (f File) valid() error {
	switch {
	case f.RunID == "" || f.Press == "" || f.Plugin == "" || f.By == "":
		return errors.New("a run needs its ID, its press, its plugin and who asked")
	case f.Asked == "":
		return errors.New("the content of the run cannot be told from another")
	case f.Lane != LaneMutate && f.Lane != LaneWrite:
		return fmt.Errorf("a run has no lane %q", f.Lane)
	case f.Head.Verb != resourcev2.VerbCreate:
		return fmt.Errorf("a run cannot %q", f.Head.Verb)
	}
	return nil
}

func hash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func isHash(name string) bool {
	raw, err := hex.DecodeString(name)
	return err == nil && len(raw) == sha256.Size && name == strings.ToLower(name)
}

// pressName is the name of a press without its suffix. A press has no zero byte, so no two pairs meet.
func pressName(by, press string) string { return hash(by + "\x00" + press) }

func pathOf(f File) string {
	return folderName + "/" + hash(f.Plugin) + "/" + pressName(f.By, f.Press) + fileSuffix
}

// Ready says why no create of the plugin can be saved now. It is asked before a create is offered.
func (s *Store) Ready(plugin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready(hash(plugin))
}

func (s *Store) ready(name string) error {
	if s.broken != nil {
		return s.broken
	}
	if f := s.plugins[name]; f != nil {
		return f.broken
	}
	return nil
}

// Press says what became of a press, by the name of its file.
func (s *Store) Press(plugin, by, press string) (Known, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.plugins[hash(plugin)]
	if f == nil {
		return zero[Known](), false
	}
	e := f.entries[pressName(by, press)]
	if e == nil {
		return zero[Known](), false
	}
	known := Known{File: zero[File](), Unreadable: e.kind == unreadable, Later: e.kind == later, Newer: e.named()}
	if e.kind == readable {
		known.File = e.file.clone()
	}
	return known, true
}

// named is what the file of a later version says of itself.
func (e *entry) named() Newer {
	n := e.newer
	n.ID = e.id()
	n.Warns = e.warns && n.Connection != "" && n.Type != ""
	return n
}

// Asked is a keyed digest of the content of a press. It is empty for a content that cannot be encoded.
func (s *Store) Asked(in Asked) string {
	raw, err := json.Marshal(in)
	if err != nil {
		return ""
	}
	sum := hmac.New(sha256.New, s.key)
	_, _ = sum.Write(raw)
	return hex.EncodeToString(sum.Sum(nil))
}

// Begin saves a new run: when it answers nil, the file and its folder are on the disk. After an error there is no run and
// the press is as new as before, but for ErrKnown.
func (s *Store) Begin(f File) error {
	f = f.clone()
	f.Format, f.unsaved = format, false
	f.boundHandle(nil)
	if err := f.valid(); err != nil {
		return err
	}
	e, err := s.begin(f)
	if err != nil {
		return err
	}
	s.tell(e)
	return nil
}

func (s *Store) begin(f File) (*entry, error) {
	s.beginning.Lock()
	defer s.beginning.Unlock()
	plugin, press := hash(f.Plugin), pressName(f.By, f.Press)
	s.mu.Lock()
	home := s.plugins[plugin]
	if home == nil {
		home = &folder{broken: nil, synced: false, entries: map[string]*entry{}}
		s.plugins[plugin] = home
	}
	err := s.ready(plugin)
	if err == nil && (home.entries[press] != nil || s.runs[f.RunID] != nil) {
		err = ErrKnown
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	raw, err := f.fit()
	if err != nil {
		return nil, err
	}
	if err = s.prepare(home, plugin); err != nil {
		return nil, err
	}
	e := newEntry(pathOf(f))
	if err = s.files.ReplaceFile(e.path, raw); err != nil {
		home.synced = false
		return nil, errors.Join(err, s.takeBack(e.path, plugin))
	}
	e.file = f
	s.mu.Lock()
	defer s.mu.Unlock()
	home.entries[press], s.runs[f.RunID] = e, e
	e.untold = append(e.untold, f)
	return e, nil
}

// prepare puts the key and the folder of the plugin on the disk.
func (s *Store) prepare(home *folder, plugin string) error {
	if !s.keySaved {
		if err := s.files.ReplaceFile(keyName, s.key); err != nil {
			return err
		}
		s.keySaved = true
	}
	if home.synced {
		return nil
	}
	if err := s.files.MkdirAll(folderName+"/"+plugin, folderMode); err != nil {
		return err
	}
	for _, name := range []string{".", folderName} {
		if err := s.files.SyncDirectory(name); err != nil {
			return err
		}
	}
	home.synced = true
	return nil
}

// takeBack removes the file of a run that is not sent.
func (s *Store) takeBack(path, plugin string) error {
	err := s.files.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = s.files.SyncDirectory(folderName + "/" + plugin)
	}
	if err != nil {
		return errors.Join(ErrLeft, err)
	}
	return nil
}

// Change saves a run and then shows it. The closure gets a copy that it may keep; what the run is and what the question
// said stay as they were. If the save fails, the answer is the changed run and the error: the change is true all the same,
// so it is shown, and the next Change or Expire saves it.
func (s *Store) Change(runID string, change func(*File)) (File, error) {
	s.mu.Lock()
	e := s.runs[runID]
	s.mu.Unlock()
	if e == nil {
		return zero[File](), ErrNoRun
	}
	f, err := s.change(e, change)
	s.tell(e)
	return f, err
}

func (s *Store) change(e *entry, change func(*File)) (File, error) {
	e.saving.Lock()
	defer e.saving.Unlock()
	s.mu.Lock()
	was, gone, forgotten := e.file, e.gone, e.forgotten
	s.mu.Unlock()
	if gone {
		return zero[File](), ErrNoRun
	}
	next := was.clone()
	change(&next)
	kept := was.clone()
	next.Format, next.RunID, next.Press, next.Asked, next.Plugin = kept.Format, kept.RunID, kept.Press, kept.Asked, kept.Plugin
	next.By, next.Began, next.Lane, next.Head, next.Effects = kept.By, kept.Began, kept.Lane, kept.Head, kept.Effects
	next.System, next.Hint, next.Moved, next.unsaved = kept.System, kept.Hint, kept.Moved, kept.unsaved
	next.boundHandle(kept.Handle)
	// Objects that the file had no room for and that this change brings again are not missing any more. One that has all of them leaves none out.
	next.Cut = count(len(kept.Objects) + int(kept.Cut) - len(next.Objects))
	if next.Complete {
		next.Cut = 0
	}
	// Another end is news, and so is more that was made, or one more object that costs.
	next.Dismissed = next.Dismissed && !next.Open && next.Outcome == kept.Outcome && next.made() <= kept.made() && next.costing() <= kept.costing()
	if forgotten {
		next.forget()
	}
	if !was.unsaved && reflect.DeepEqual(was, next) {
		return next, nil
	}
	saved, err := s.save(e, next.clone())
	return saved.clone(), err
}

// made orders the effects by how much of the object is known to be made.
func (f File) made() int {
	return slices.Index([]resourcev2.Effect{resourcev2.EffectSome, resourcev2.EffectAll}, resourcev2.Effect(f.Effect))
}

// costing counts the objects of a declared side effect that costs. A join takes none away, so a new one makes them more.
func (f File) costing() int {
	n := 0
	for _, o := range f.Objects {
		if effect, declared := f.declared(o.Effect); declared && effect.Costs == resourcev2.Yes {
			n++
		}
	}
	return n
}

// forget takes out what finds the work or an object again.
func (f *File) forget() {
	f.Handle, f.Reference, f.Moved = nil, nil, movedForgotten
	f.Objects = slices.Clone(f.Objects)
	for i := range f.Objects {
		f.Objects[i].Reference = nil
	}
}

// save writes a run and then shows it. The caller holds the lock of the run, and tells the listeners after it.
func (s *Store) save(e *entry, f File) (File, error) {
	raw, err := f.fit()
	if err == nil {
		err = s.files.ReplaceFile(e.path, raw)
	}
	f.unsaved = err != nil
	s.mu.Lock()
	defer s.mu.Unlock()
	e.file = f
	e.untold = append(e.untold, f)
	return f, err
}

// Subscribe has told called with each run that began or changed, in order for each run and with no lock held. It may still
// be called once while cancel returns.
func (s *Store) Subscribe(told func(File)) (cancel func()) { //nolint:nonamedreturns // The name says what the function does.
	l := &listener{told: told}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners = append(slices.Clip(s.listeners), l)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.listeners = slices.DeleteFunc(slices.Clone(s.listeners), func(o *listener) bool { return o == l })
	}
}

// tell delivers what is not told yet. Only one goroutine tells of a run at a time: another one leaves its part to it.
func (s *Store) tell(e *entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.telling {
		return
	}
	e.telling = true
	for len(e.untold) > 0 {
		f, listeners := e.untold[0], s.listeners
		e.untold = e.untold[1:]
		s.mu.Unlock()
		for _, l := range listeners {
			l.told(f.clone())
		}
		s.mu.Lock()
	}
	e.untold, e.telling = nil, false
}

// Run is the run of this ID.
func (s *Store) Run(runID string) (File, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.runs[runID]
	if e == nil {
		return zero[File](), false
	}
	return e.file.clone(), true
}

// Runs are the runs of a plugin, or of all for the empty name, the oldest first. Those of a later version are not in it.
func (s *Store) Runs(plugin string) []File {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]File, 0, len(s.runs))
	for _, e := range s.runs {
		if plugin == "" || e.file.Plugin == plugin {
			out = append(out, e.file.clone())
		}
	}
	slices.SortFunc(out, func(a, b File) int { return cmp.Or(cmp.Compare(a.Began, b.Began), cmp.Compare(a.RunID, b.RunID)) })
	return out
}

// others are the files of a plugin that this version leaves alone.
func (s *Store) others(plugin string) []*entry {
	var out []*entry
	if f := s.plugins[hash(plugin)]; f != nil {
		for _, name := range sorted(f.entries) {
			if e := f.entries[name]; e.kind != readable && !e.gone {
				out = append(out, e)
			}
		}
	}
	return out
}

func sorted(entries map[string]*entry) []string {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Newer are the runs of a plugin that a newer Omniview made.
func (s *Store) Newer(plugin string) []Newer {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Newer
	for _, e := range s.others(plugin) {
		if e.kind == later {
			out = append(out, e.named())
		}
	}
	return out
}

// Unreadable says that each question of the plugin has the warning about an earlier write that cannot be read. It covers a
// file of a later version that does not say what it made.
func (s *Store) Unreadable(plugin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.others(plugin), (*entry).warnsAll)
}

// warnsAll: the file warns each question of its plugin, and not only those of a type that it names.
func (e *entry) warnsAll() bool { return e.warns && !e.named().Warns }

// Unread are the files that make Unreadable true.
func (s *Store) Unread(plugin string) []Unread {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Unread
	for _, e := range s.others(plugin) {
		if e.warnsAll() {
			out = append(out, Unread{ID: e.id(), Newer: e.kind == later})
		}
	}
	return out
}

// id is the name of the file without its suffix.
func (e *entry) id() string {
	return strings.TrimSuffix(e.path[strings.LastIndex(e.path, "/")+1:], fileSuffix)
}

// Dismiss ends the warnings of the files of a plugin that are there now. The files and their presses stay.
func (s *Store) Dismiss(plugin string) error {
	return s.dismiss(plugin, "")
}

// DismissOne closes what a page lists: one file with the ID of an Unread or a Newer, as Dismiss does, or one ended run. A
// run comes back when a later look finds another end, more that was made or a new object that costs. ErrNoRun says that the plugin has nothing of this ID.
func (s *Store) DismissOne(plugin, id string) error {
	if run, ok := s.Run(id); ok && run.Plugin == plugin {
		after, err := s.Change(id, func(f *File) { f.Dismissed = true }) // Change dismisses no open run.
		if err == nil && !after.Dismissed {
			return ErrOpen
		}
		return err
	}
	if !isHash(id) {
		return ErrNoRun
	}
	return s.dismiss(plugin, id)
}

// dismiss takes one file, or all for the empty name.
func (s *Store) dismiss(plugin, one string) error {
	s.beginning.Lock()
	defer s.beginning.Unlock()
	s.mu.Lock()
	others := s.others(plugin)
	found := one == ""
	others = slices.DeleteFunc(others, func(e *entry) bool {
		found = found || e.id() == one
		return one != "" && e.id() != one && e.warns // The others go on. Those that ended before are written again.
	})
	s.mu.Unlock()
	if !found {
		return ErrNoRun
	}
	if len(others) == 0 {
		return nil
	}
	dismissed := map[string]int64{}
	home := folderName + "/" + hash(plugin) + "/"
	for _, e := range others {
		dismissed[e.id()] = e.at.UnixMilli()
	}
	raw, err := json.Marshal(dismissed)
	if err != nil {
		return err
	}
	if err = s.files.ReplaceFile(home+dismissedName, raw); err != nil && !errors.Is(err, appstate.ErrDirectoryNotSynced) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range others {
		e.warns = false
	}
	return nil
}

// Expire removes the runs whose time is over and answers their IDs, saves what could not be saved before, and ends old
// warnings. A file that is not a run of this version is never removed.
func (s *Store) Expire(now time.Time) []string {
	s.beginning.Lock()
	defer s.beginning.Unlock()
	s.mu.Lock()
	var all []*entry
	for _, f := range s.plugins {
		for _, e := range f.entries {
			if e.kind == readable {
				all = append(all, e)
			} else if now.Sub(e.at) > keptUnknown {
				e.warns = false
			}
		}
	}
	s.mu.Unlock()
	var removed []string
	for _, e := range all {
		if s.expire(e, now) {
			removed = append(removed, e.file.RunID)
		}
		s.tell(e)
	}
	slices.Sort(removed)
	return removed
}

func (s *Store) expire(e *entry, now time.Time) bool {
	e.saving.Lock()
	defer e.saving.Unlock()
	f := e.file // Only a holder of the lock of the run writes it.
	if !f.expired(now) {
		if f.unsaved {
			_, _ = s.save(e, f.clone()) // The run says that it is not saved.
		}
		return false
	}
	if err := s.files.Remove(e.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.gone = true
	delete(s.runs, f.RunID)
	delete(s.plugins[hash(f.Plugin)].entries, pressName(f.By, f.Press))
	return true
}

func (f File) expired(now time.Time) bool {
	if f.Open {
		return false
	}
	kept := keptAfterEnd
	if f.Outcome == string(resourcev2.Unknown) {
		kept = keptUnknown
	}
	return now.Sub(time.UnixMilli(max(f.Ended, f.Heard, f.Began))) > kept
}

// Forget is the uninstall of a plugin, after its question. The handles and the references of its runs go, and
// the facts stay. A file that this
// version cannot read can have a handle, so it goes whole. Every press stays known to this process.
func (s *Store) Forget(plugin string) error {
	s.beginning.Lock()
	defer s.beginning.Unlock()
	name := hash(plugin)
	s.mu.Lock()
	home, others, err := s.plugins[name], s.others(plugin), s.closed // The key does not matter.
	var own []*entry
	if home != nil {
		err = home.broken
		for _, press := range sorted(home.entries) {
			if e := home.entries[press]; e.kind == readable {
				e.forgotten = true
				own = append(own, e)
			}
		}
	}
	s.mu.Unlock()
	if err != nil || home == nil {
		return err
	}
	var failed []error
	for _, e := range own {
		_, changeErr := s.change(e, (*File).forget)
		failed = append(failed, changeErr)
		s.tell(e)
	}
	for _, e := range others {
		if removeErr := s.files.Remove(e.path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			failed = append(failed, removeErr)
			continue
		}
		s.mu.Lock()
		e.gone, e.warns = true, false
		s.mu.Unlock()
	}
	if len(others) > 0 {
		failed = append(failed, s.files.SyncDirectory(folderName+"/"+name))
	}
	return errors.Join(failed...)
}
