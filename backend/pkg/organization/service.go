package organization

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/systemdigest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

const (
	// flagCategory is where the settings keep that there is a document, and of which revision: a document that is gone or old is told from a new
	// install by it.
	flagCategory = "organization-v1"
	flagChannel  = "channel"
	flagRevision = "revision"

	// flagEvery is how often the flag is written at most. It may lag behind the file, never lead it.
	flagEvery = time.Second
	// tryAgain is how long after a failure evidence that could not be saved is written again.
	tryAgain = time.Minute
)

// Settings is the part of the settings store that keeps the flag.
type Settings interface {
	LoadCategory(id string) (map[string]any, error)
	SaveCategory(id string, values map[string]any) error
}

// Options are what the service needs of the host.
type Options struct {
	// Dir is the state root, and Channel the release channel that it is of.
	Dir     string
	Channel string
	// Settings is nil when the host has none: then a document that is gone is taken for one that never was.
	Settings Settings
	Logger   logging.Logger
	// AppName is what a person reads for a plugin, empty when nobody knows: it is asked for once Installed was told. ConnectionName is what they read for a connection that
	// the plugin calls source. Both answer from memory. Nil: the names are as they were listed.
	AppName        func(plugin string) string
	ConnectionName func(plugin, connection, source string) string
	// Keepers are the plugins that keep what is said of their connections themselves: nothing is said of those here.
	Keepers []string
}

// State is how the document was found at the start.
type State string

const (
	// StateNew: nothing was ever saved here.
	StateNew State = "new"
	// StateSound: the last document that was saved.
	StateSound State = "sound"
	// StateRecovered: the last document that was saved is damaged, gone, or an older one is in its place. What was changed after the one that was used
	// is lost.
	StateRecovered State = "recovered"
	// StateLost: there was a document, and nothing of it can be read.
	StateLost State = "lost"
	// StateNewer: a newer build wrote it. It is shown and never written over.
	StateNewer State = "newer"
	// StateMissing is only of a Recovery: the settings came from another channel, and its document did not.
	StateMissing State = "missing"
)

// Opening is what is to be told of the start.
type Opening struct {
	State State
	// From is the file that was used, and AsOf when it was written.
	From string
	AsOf time.Time
	// Revision is that of the file, and Known the last one that the settings know of.
	Revision, Known uint64
	// Damaged are the files that could not be read as a document. They are set aside and kept. Unread are the copies that could not be read at all.
	Damaged, Unread []string
	// OtherChannel names the channel whose document did not come with its settings: an older build copied the profile.
	OtherChannel string
}

// recovery is what the start has to tell a person until they confirm it, if there is something.
func (o *Opening) recovery() (Recovery, bool) {
	state := o.State
	if o.OtherChannel != "" {
		state = StateMissing
	}
	return Recovery{
		State: state, From: o.From, AsOf: o.AsOf, Revision: o.Revision, Known: o.Known, At: time.Time{}, Noted: 0, Channel: o.OtherChannel, Unknown: nil,
	}, state == StateRecovered || state == StateLost || state == StateMissing
}

// recovered notes a recovery in a document that is not published yet.
func (d *document) recovered(r Recovery, revision uint64, at time.Time) {
	r.At, r.Noted, d.Revision = at, revision, revision
	d.Recoveries = append(slices.Clip(d.Recoveries), r)
	d.unproven(revision)
}

// Version is the version of what a client reads: the revision of what is stored, and the epoch of what is derived of it and of what the host knows besides. An epoch is of one
// run.
type Version struct {
	Revision uint64 `json:"revision"`
	Epoch    uint64 `json:"epoch"`
}

// Service is the one writer of the document. All of it is in memory.
//
// Two things write: a change of a person, which is on the disk before it returns, and evidence, which changes memory only and is saved by the one
// goroutine of the service. A change therefore never waits under a lock that evidence takes.
type Service struct {
	files   files
	options Options
	now     func() time.Time
	opening Opening

	// writing is held by who makes a document and writes it. It is taken before mu.
	writing sync.Mutex
	// saved is the revision of the file, settled whether the folder is flushed too, copied the file of the newest copy, and copiedOf its revision when
	// this run wrote it. Under writing.
	saved    uint64
	settled  bool
	copied   string
	copiedOf uint64
	// written is the document that the file holds, when this run wrote it.
	written *document
	// aside are the files that could not be read and are still in their place. None of them is written over or dropped.
	aside []string

	// mu guards what decides the next revision and the publication of a snapshot. Nothing waits under it.
	mu      sync.Mutex
	last    uint64 // the last revision that was given away
	pending uint64 // that of the change that is made now, the end of time when there is none
	closed  bool
	// versions are those of the plugins that listed connections in this run, and listings what each listed last: listed as it was, and by connection.
	versions map[string]string
	listings map[string]lastListing
	// absent are the plugins that are not installed, once known says that the host told which are.
	known  bool
	caps   limits
	absent map[string]bool
	// turn counts what may make room: evidence, changes, listings and uninstalls.
	turn uint64
	// back are the connections that are listed again and whose cards are put away.
	back map[AddressKey]bool
	// limits are what was told already, by plugin and what it is of, and untold what the goroutine is to tell.
	limits map[limited]bool
	untold []limited
	told   map[int]func(Version)
	// toldEpoch is the epoch that the followers know of.
	toldEpoch uint64
	nextID    int

	// fresh says that the cache does not hold what is known, foreignCache that a newer build wrote it, and cachedAt is when it was written.
	fresh, foreignCache bool
	// urgent says that the cache is written at once.
	urgent   bool
	cachedAt time.Time

	current atomic.Pointer[Snapshot]
	// around is what Home needs beside the snapshot. It is replaced under mu.
	around atomic.Pointer[known]
	// asking is held while the host says how its plugins run, so that the last answer is of the last change. It is taken before mu.
	asking sync.Mutex
	// deriving is held while Home is made of homeOf and homeWith. It is taken before every other lock but writing.
	deriving sync.Mutex
	// worked is how Home looked by itself when every plugin had last said what it has in this run. Of deriving.
	worked    worked
	home      *Home
	homeOf    *Snapshot
	homeWith  *known
	shows     func(plugin string) []Shown
	epoch     uint64
	startedAt time.Time

	wake  chan struct{}
	stop  chan struct{}
	done  chan struct{}
	close sync.Once
	// flagged is the revision that the flag holds, and flaggedAt when it was written. Of the goroutine, and of Close after it.
	flagged   uint64
	flaggedAt time.Time
}

type lastListing struct {
	listed []Listed
	by     map[string]*Listed
	// skipped are how many of them were not taken: they are when there is room. tried is the turn at which that was looked at last.
	skipped int
	tried   uint64
}

// limited says that something of the connections of a plugin is not kept.
type limited struct{ plugin, what string }

const (
	unnamable     = "connections without a usable id"
	overAddresses = "connections over the limit"
	overAlike     = "systems like those of a card over the limit"
	overStored    = "earlier systems over the limit"
)

// Open reads the document, or starts with an empty one. What was damaged is set aside and kept, and Opening says so. An error says that a file is
// there and nobody can say what it is: the host then runs without what a person organized, and nothing is written.
func Open(options Options) (*Service, error) {
	return open(options, filesIn(options.Dir), time.Now)
}

func open(options Options, in files, now func() time.Time) (*Service, error) {
	s := &Service{ //nolint:exhaustruct // The locks and what is first written later start empty.
		files: in, options: options, now: func() time.Time { return now().UTC().Round(0) }, settled: true, pending: math.MaxUint64, told: map[int]func(Version){}, versions: map[string]string{},
		listings: map[string]lastListing{}, back: map[AddressKey]bool{}, limits: map[limited]bool{}, absent: map[string]bool{}, turn: 1, caps: limits{maxSightings, maxStored, pluginShare},
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	known := s.flag()
	held, err := in.find(known.revision)
	if err != nil {
		if known.there {
			// This run keeps nothing. The settings then know of more than the file holds, so the next start says so. If they cannot, nothing does.
			_ = options.Settings.SaveCategory(flagCategory, map[string]any{flagChannel: known.channel, flagRevision: known.revision + 1})
		}
		return nil, err
	}
	s.opening = openingOf(held, options.Channel, known)
	if s.opening.State != StateNewer {
		s.aside = slices.Concat(held.damaged, held.unread)
		if err = s.setAside(); err != nil {
			s.warn("an organization file that cannot be read could not be set aside", err)
		}
	}
	doc := held.best
	if doc == nil {
		doc = emptyDocument()
	}
	s.saved, s.last, s.flagged = doc.Revision, max(doc.Revision, s.opening.Known), 0
	if known.channel == options.Channel {
		s.flagged = known.revision
	}
	if recovery, is := s.opening.recovery(); is {
		s.last++
		doc.recovered(recovery, s.last, s.now())
	}
	s.copied = in.newestCopy()
	s.current.Store(&Snapshot{doc: doc})
	s.startedAt = s.now()
	k, err := in.readCache()
	if err != nil {
		s.foreignCache = errors.Is(err, errNewerCache)
		s.warn("what Home shows before a plugin runs could not be read", err)
	}
	s.around.Store(k)
	s.logOpening()
	s.stir() // The flag may be behind the file.
	go s.run(s.Snapshot())
	return s, nil
}

// flag is what the settings know of the document: the channel that wrote it and its revision.
type flag struct {
	there    bool
	channel  string
	revision uint64
}

func (s *Service) flag() flag {
	var none flag
	if s.options.Settings == nil {
		return none
	}
	values, err := s.options.Settings.LoadCategory(flagCategory)
	if err != nil {
		s.warn("what the settings know of the organization file could not be read", err)
		return none
	}
	channel, there := values[flagChannel].(string)
	revision, _ := values[flagRevision].(float64)
	return flag{there: there, channel: channel, revision: uint64(max(revision, 0))}
}

// setAside sets the files aside that could not be read. One that cannot be stays in its place. The caller holds writing, or is the only one.
func (s *Service) setAside() error {
	var failed []error
	s.aside = slices.DeleteFunc(s.aside, func(name string) bool {
		err := s.files.setAside(name, s.now())
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return true
		}
		failed = append(failed, err)
		return false
	})
	return errors.Join(failed...)
}

func openingOf(held found, channel string, known flag) Opening {
	out := Opening{State: StateSound, From: held.from, AsOf: held.asOf, Revision: 0, Known: 0, Damaged: held.damaged, Unread: held.unread, OtherChannel: ""}
	// The settings of another channel know of the document that came with them, until this one is saved for the first time.
	if known.there && (known.channel == channel || held.best != nil && !held.best.justRecovered()) {
		out.Known = known.revision
	}
	if held.best == nil {
		out.State = StateNew
		switch {
		case len(held.damaged)+len(held.unread) != 0 || held.wasSetAside || known.there && known.channel == channel:
			out.State = StateLost
		case known.there:
			out.OtherChannel = known.channel
		}
		return out
	}
	out.Revision = held.best.Revision
	switch {
	case held.best.Format > format:
		out.State = StateNewer
	case held.from != FileName || out.Revision < out.Known:
		out.State = StateRecovered
	}
	return out
}

// justRecovered says that the document says of itself that it is not the last one, and that nothing was saved after that.
func (d *document) justRecovered() bool {
	return len(d.Recoveries) != 0 && d.Recoveries[len(d.Recoveries)-1].Noted == d.Revision
}

func (s *Service) logOpening() {
	o := s.opening
	state, message := o.State, "the organization file is not the one that was saved last"
	switch {
	case o.OtherChannel != "":
		state, message = StateMissing, "the organization file of the other channel did not come with its settings"
	case state == StateNewer:
		message = "the organization file was written by a newer build; it is shown and not changed"
	case (state == StateNew || state == StateSound) && len(o.Damaged)+len(o.Unread) == 0:
		return
	case state == StateSound:
		message = "a copy of the organization file cannot be read"
	}
	s.options.Logger.Warnw(context.Background(), message,
		"state", string(state), "file", o.From, "damagedFiles", len(o.Damaged), "unreadFiles", len(o.Unread), "revision", o.Revision, "knownRevision", o.Known)
}

func (s *Service) warn(message string, err error) {
	s.options.Logger.Warnw(context.Background(), message, "errorClass", telemetryutil.ErrorClass(err), "cause", Cause(err))
}

// Opening is how the document was found.
func (s *Service) Opening() Opening { return s.opening }

// Snapshot is what is stored now.
func (s *Service) Snapshot() *Snapshot { return s.current.Load() }

// Subscribe has told called after each change of what Snapshot or Home answers, one call after the other and with no lock held. Changes that follow one
// another at once are told as one. The answer ends it.
func (s *Service) Subscribe(told func(Version)) func() {
	now := s.Home().Version.Epoch
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.told) == 0 {
		s.toldEpoch = now // Who begins to follow reads what is there, or later.
	}
	id := s.nextID
	s.nextID++
	s.told[id] = told
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.told, id)
	}
}

func (s *Service) readOnly() bool { return s.opening.State == StateNewer }

// Change makes a change, whole or not at all. It is on the disk when Change returns without an error and without a conflict.
func (s *Service) Change(ctx context.Context, c Change) (Result, error) {
	if len(c.Steps) == 0 || len(c.Steps) > maxSteps {
		return Result{}, RefusalError(fmt.Sprintf("A change has 1 to %d steps.", maxSteps))
	}
	return s.operate(ctx, c.Operation, c.Seen, c.Steps, func(d *draft) ([]Conflict, error) {
		if err := s.keptElsewhere(d.base, c.Steps); err != nil {
			return nil, err
		}
		if of := d.base.ofEarlier(c.Seen, c.Steps); len(of) != 0 {
			return of, nil
		}
		conflicts, err := d.steps(c.Steps)
		if err == nil {
			d.did = d.noted()
		}
		return conflicts, err
	})
}

// Undo takes back the change that made a revision. It is a change of its own, with an id of its own.
func (s *Service) Undo(ctx context.Context, operation string, revision uint64) (Result, error) {
	return s.operate(ctx, operation, revision, map[string]uint64{"undo": revision}, func(d *draft) ([]Conflict, error) {
		d.undoes = revision
		err := d.undo(revision)
		if later, is := errors.AsType[laterError](err); is {
			return nil, later.refusal(s.now())
		}
		return nil, err
	})
}

func (s *Service) operate(ctx context.Context, id string, seen uint64, steps any, write func(*draft) ([]Conflict, error)) (Result, error) {
	var none Result
	actor, err := actorOf(ctx)
	if err != nil {
		return none, err
	}
	if id == "" || len(id) > maxIDBytes || !utf8.ValidString(id) {
		return none, errStep
	}
	digest, err := digestOfSteps(steps)
	if err != nil {
		return none, err
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.readOnly() {
		return none, ErrNewer
	}
	base := s.Snapshot().doc
	if i := slices.IndexFunc(base.Operations, func(o operation) bool { return o.ID == id }); i >= 0 {
		return s.answered(base, &base.Operations[i], digest)
	}
	if seen < base.Forgotten {
		return none, ErrReadAgain
	}
	if changed, is := steps.([]Step); is {
		s.recordNamed(changed)
	}
	d, err := s.begin(actor)
	if err != nil {
		return none, err
	}
	defer s.end()
	conflicts, err := write(d)
	if err != nil || len(conflicts) != 0 {
		return Result{Conflicts: conflicts}, err //nolint:exhaustruct // Nothing was made.
	}
	kept := d.record(id, digest)
	if err = s.commit(d); err != nil {
		return none, err
	}
	return Result{Revision: d.by.Rev, Conflicts: nil, Again: false, Made: d.made, Final: !kept, Nothing: len(d.cells) == 0, Count: d.did.moved()}, nil
}

// answered is the first answer to a change that was made. Where the disk may still forget it, it is written again first.
func (s *Service) answered(base *document, was *operation, digest string) (Result, error) {
	if was.Steps != digest {
		return Result{}, ErrOtherSteps
	}
	if !s.settled {
		if err := s.save(); err != nil {
			return Result{}, err
		}
	}
	count := 0
	if i := slices.IndexFunc(base.Undo, func(u undoable) bool { return u.Revision == was.Revision }); i >= 0 {
		count = base.Undo[i].Did.moved()
	}
	return Result{Revision: was.Revision, Conflicts: nil, Again: true, Made: was.Made, Final: !was.Kept, Nothing: was.Nothing, Count: count}, nil
}

// begin gives a change its revision, over the document of now. The caller holds writing, and ends it.
func (s *Service) begin(actor Actor) (*draft, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	s.last++
	s.pending = s.last
	return newDraft(s.Snapshot().doc, s.last, actor, s.now()), nil
}

func (s *Service) end() {
	s.mu.Lock()
	s.pending = math.MaxUint64
	s.mu.Unlock()
}

// commit writes the document of a draft and publishes it. Evidence that came meanwhile is newer than the draft and stays. The caller holds writing.
func (s *Service) commit(d *draft) error {
	if err := overLimits(d.base, d.doc); err != nil {
		return err
	}
	if err := d.overCardBytes(); err != nil {
		return err
	}
	if err := d.keepWords(); err != nil {
		return err
	}
	d.doc.Revision = d.by.Rev
	written, err := s.write(d.doc)
	if errors.Is(err, errDangling) || errors.Is(err, errRow) {
		return errUsed
	}
	if !written {
		return err
	}
	s.mu.Lock()
	next := *d.doc
	now := s.Snapshot().doc
	next.Addresses, next.Dropped, next.DroppedAt = now.Addresses, now.Dropped, now.DroppedAt
	next.Revision = max(now.Revision, d.by.Rev)
	s.current.Store(&Snapshot{doc: &next})
	s.turn++
	s.mu.Unlock()
	s.stir()
	return err
}

// write puts a document in the file, if the next start would read it. It is there when written is true, also beside an error that says that the folder is not flushed. The caller
// holds writing.
func (s *Service) write(doc *document) (bool, error) {
	if err := doc.validate(); err != nil {
		return false, err
	}
	raw, err := encode(doc)
	if err != nil {
		return false, err
	}
	if err = s.setAside(); err != nil && slices.Contains(s.aside, FileName) {
		return false, err // The new document would take the place of the damaged one.
	}
	err = s.files.write(raw, !slices.Contains(s.aside, previousName))
	if err != nil && !errors.Is(err, errUnsettled) {
		return false, err
	}
	s.saved, s.settled, s.written = doc.Revision, err == nil, doc
	return true, err
}

// save writes what memory holds and the file does not. The caller holds writing.
func (s *Service) save() error {
	doc := s.Snapshot().doc
	if s.readOnly() || doc.Revision <= s.saved && s.settled {
		return nil
	}
	_, err := s.write(doc)
	return err
}

// Listed takes what a listing of a plugin says of its connections, as evidence of which system is behind each. It changes memory only and waits for
// no disk: the caller holds the locks of the listing. The caller does not write to listed afterwards.
func (s *Service) Listed(plugin string, listed []Listed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if len(listed) != 0 {
		s.versions[plugin] = listed[0].Version
		delete(s.absent, plugin)
	}
	s.learnListed(plugin, listed)
	last := s.listings[plugin]
	if last.listed != nil && (last.skipped == 0 || last.tried == s.turn) && slices.EqualFunc(listed, last.listed, func(a, b Listed) bool { return a.same(&b) }) {
		return
	}
	now := make(map[string]*Listed, len(listed))
	for i := range listed {
		key := AddressKey{Plugin: plugin, Connection: listed[i].Connection}
		if !validAddress(key) {
			s.limit(plugin, unnamable)
			continue
		}
		now[key.Connection] = &listed[i]
		if id, there := s.Snapshot().doc.at[key]; there && !s.Snapshot().doc.Things[id].PutAway.IsZero() {
			s.back[key] = true
			s.stir()
		}
	}
	s.listings[plugin] = lastListing{listed: listed, by: now, skipped: 0, tried: 0}
	s.take(plugin, last)
	s.noteWords(plugin)
}

// take takes what the listing of a plugin says that the one before did not, and what was not taken then. The caller holds mu.
func (s *Service) take(plugin string, last lastListing) {
	if s.readOnly() {
		return
	}
	now := s.listings[plugin].by
	s.turn++
	skipped := s.note(plugin, func(e *notes) {
		e.listed(listing{plugin: plugin, all: now, before: last.by, again: last.skipped != 0})
	})
	is := s.listings[plugin] // Some of them may have gone for others.
	is.skipped += skipped
	if s.pending == math.MaxUint64 {
		is.tried = s.turn
	}
	s.listings[plugin] = is
}

// recordNamed takes the evidence of the connections that steps name and of which none was kept, before the change gets its revision: a mark needs the
// system that was there when it was said.
func (s *Service) recordNamed(steps []Step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.note("", func(e *notes) {
		for _, step := range steps {
			if step.At == nil {
				continue
			}
			key := *step.At
			now := s.listings[key.Plugin].by[key.Connection]
			if _, known := e.next.Addresses[key]; now == nil || known {
				continue
			}
			var fresh Address
			is, _ := fresh.listing(now, true, e.noting)
			e.put(key, is, true)
		}
	})
}

// SystemSeen takes the keys that a sign-in read of a connection, each of a kind that one system alone has and written as its kind writes it. It waits
// for no disk either.
func (s *Service) SystemSeen(plugin, connection string, keys []link.ConnectionKey) {
	key := AddressKey{Plugin: plugin, Connection: connection}
	ids := make([]KeyDigest, 0, len(keys))
	for _, k := range keys {
		if k.Kind != "" && utf8.ValidString(k.Kind) {
			ids = append(ids, KeyDigest{Kind: k.Kind, Digest: systemdigest.Of(k.Value)})
		}
	}
	ids = sortedKeys(ids)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.readOnly() {
		return
	}
	if !validAddress(key) {
		s.limit(plugin, unnamable)
		return
	}
	s.note(plugin, func(e *notes) { e.signedIn(key, ids, s.versions[plugin]) })
}

// note publishes evidence, if there is any, has it saved, and says how many connections were not taken. The caller holds mu.
func (s *Service) note(plugin string, take func(*notes)) int {
	e := s.Snapshot().doc.notes(noting{revision: s.last + 1, pending: s.pending, at: s.now()}, presence{limits: s.caps, known: s.known, gone: s.isGone, absent: func(plugin string) bool { return s.absent[plugin] }})
	take(e)
	e.settle()
	if e.skipped != 0 {
		s.limit(plugin, overAddresses)
	}
	for _, cut := range e.cut {
		s.limit(cut.plugin, cut.what)
	}
	for _, key := range e.taken {
		is := s.listings[key.Plugin]
		is.skipped++
		s.listings[key.Plugin] = is
	}
	if e.changed {
		s.turn++
		s.last++
		s.current.Store(&Snapshot{doc: e.next})
		s.stir()
	}
	return e.skipped
}

// limit has it told, once in a run, that something of a plugin is not kept. The caller holds mu.
func (s *Service) limit(plugin, what string) {
	if of := (limited{plugin, what}); !s.limits[of] {
		s.limits[of] = true
		s.untold = append(s.untold, of)
		s.stir()
	}
}

func (s *Service) tellLimits() {
	s.mu.Lock()
	untold := s.untold
	s.untold = nil
	s.mu.Unlock()
	for _, of := range untold {
		s.options.Logger.Warnw(context.Background(), "not everything of the connections of a plugin is recorded", "pluginID", of.plugin, "what", of.what)
	}
}

// Removed notes that a person removed a connection. Its card stays, with everything said of it, and is put away by what Removed answers, which waits for
// the disk. A connection that is listed again by then is another matter: its card stays where it is.
func (s *Service) Removed(plugin, connection string) func() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, there := s.listings[plugin]; there {
		by := maps.Clone(last.by)
		delete(by, connection)
		s.listings[plugin] = lastListing{listed: nil, by: by, skipped: last.skipped, tried: 0}
		s.turn++
	}
	key := AddressKey{Plugin: plugin, Connection: connection}
	s.learnRemoved(key)
	return func() error { return s.putAway(key) }
}

// InList is what is known of a connection of the last listing of its plugin in this run.
type InList string

const (
	// ListUnread: the plugin has not listed its connections in this run.
	ListUnread InList = "unread"
	// ListHas: it lists the connection, whether or not something is stored of it.
	ListHas InList = "listed"
	// ListLacks: it does not, or it is not installed. One whose id cannot be stored is not found either.
	ListLacks InList = "not listed"
)

// InList says whether a plugin lists a connection in this run.
func (s *Service) InList(plugin, connection string) InList {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, read := s.listings[plugin]
	switch {
	case last.by[connection] != nil:
		return ListHas
	case read || s.absent[plugin]:
		return ListLacks
	default:
		return ListUnread
	}
}

// isListed says that a plugin lists a connection now. The caller holds mu.
func (s *Service) isListed(key AddressKey) bool {
	return s.listings[key.Plugin].by[key.Connection] != nil
}

// isGone says that a plugin is not installed, or that it listed its connections in this run and one is not among them. The caller holds mu.
func (s *Service) isGone(key AddressKey) bool {
	last, there := s.listings[key.Plugin]
	return s.known && (s.absent[key.Plugin] || there && last.by[key.Connection] == nil)
}

// Settled notes that the host has started its plugins, or failed to: one that does not run then is not about to.
func (s *Service) Settled() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.learn(func(k *known) { k.settled = true })
}

// Installed asks which plugins are installed. What is known of the connections of the others stays, and goes first when the store is full.
func (s *Service) Installed(is func(plugin string) bool) {
	absent := map[string]bool{}
	ask := func(plugin string) {
		if _, asked := absent[plugin]; !asked {
			absent[plugin] = !is(plugin) // It may read the disk, so no lock is held.
		}
	}
	for key := range s.Snapshot().doc.Addresses {
		ask(key.Plugin)
	}
	for plugin := range s.around.Load().apps {
		ask(plugin)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.absent, s.known = absent, true
	for plugin := range s.listings {
		delete(absent, plugin) // It started meanwhile.
	}
	for plugin, gone := range absent {
		s.learnInstalled(plugin, !gone)
	}
	s.learn(func(*known) {}) // The plugins have names now.
	s.takeSkipped()
}

// Uninstalled notes that a plugin was uninstalled. It is installed again when it lists connections.
func (s *Service) Uninstalled(plugin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.absent[plugin] = true
	delete(s.listings, plugin)
	s.learnInstalled(plugin, false)
	if _, itself := s.around.Load().laid[plugin]; itself {
		s.learn(func(k *known) {
			k.laid[plugin] = laid{Rows: Rows{Words: nil, Marks: nil, Tags: nil, Unreadable: nil, Favourites: nil, Folders: nil, Opened: nil}, report: nil, ruled: false, stale: false}
		}) // What it kept went with it.
	}
	s.takeSkipped()
}

// Installing notes that a plugin is about to be installed: its connections are not read yet.
func (s *Service) Installing(plugin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.absent, plugin)
	s.learnInstalled(plugin, true)
	s.turn++
}

// takeSkipped takes what was not taken, now that there may be room. The caller holds mu.
func (s *Service) takeSkipped() {
	s.turn++
	if s.closed {
		return
	}
	for _, plugin := range slices.Sorted(maps.Keys(s.listings)) {
		if last := s.listings[plugin]; last.skipped != 0 {
			again := last
			again.skipped, again.tried = 0, 0
			s.listings[plugin] = again
			s.take(plugin, last)
		}
	}
}

// ErrListed refuses to take a connection off Home that its plugin lists.
var ErrListed = errors.New("the connection is listed")

// PutAway takes a connection that is not listed off Home, with all that is said of it, until it is listed again or it is brought back.
func (s *Service) PutAway(ctx context.Context, plugin, connection string, away bool) error {
	if _, err := actorOf(ctx); err != nil {
		return err
	}
	if s.readOnly() {
		return ErrNewer
	}
	key := AddressKey{Plugin: plugin, Connection: connection}
	if away {
		s.mu.Lock()
		listed := s.isListed(key)
		s.mu.Unlock()
		if listed {
			return ErrListed
		}
		return s.putAway(key)
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	id, there := s.Snapshot().doc.at[key]
	if !there || s.Snapshot().doc.Things[id].PutAway.IsZero() {
		return nil
	}
	return s.setPutAway(key, false)
}

func (s *Service) putAway(key AddressKey) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	s.mu.Lock()
	listed := s.isListed(key)
	s.mu.Unlock()
	_, there := s.Snapshot().doc.at[key]
	if !there && !s.around.Load().keeps(key) || listed || s.readOnly() {
		return nil
	}
	if err := s.setPutAway(key, true); err != nil {
		return err
	}
	// It may have come back while that was written.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.isListed(key) {
		s.back[key] = true
		s.stir()
	}
	return nil
}

// setPutAway makes the thing of a connection that has none: its plugin keeps itself what is said of it.
func (s *Service) setPutAway(key AddressKey, away bool) error {
	return s.hostChange(func(d *draft) error {
		id, err := d.thing(Step{At: &key}) //nolint:exhaustruct // Only the address is asked for.
		if err != nil {
			return err
		}
		thing := d.doc.Things[id]
		thing.PutAway = time.Time{}
		if away {
			thing.PutAway = d.by.At
		}
		d.doc.Things[id] = thing
		return nil
	})
}

// hostActor is who makes the changes that no person asked for.
const hostActor Actor = "host"

// hostChange makes a change that has no id and is not undone. The caller holds writing.
func (s *Service) hostChange(write func(*draft) error) error {
	d, err := s.begin(hostActor)
	if err != nil {
		return err
	}
	defer s.end()
	if err = write(d); err != nil {
		return err
	}
	return s.commit(d)
}

// bringBack takes the cards out of where they were put away whose connections are listed again. The caller holds writing.
func (s *Service) bringBack() error {
	s.mu.Lock()
	back := slices.Collect(maps.Keys(s.back))
	s.mu.Unlock()
	for _, key := range back {
		s.mu.Lock()
		listed := s.isListed(key)
		s.mu.Unlock()
		doc := s.Snapshot().doc
		if id, there := doc.at[key]; there && listed && !doc.Things[id].PutAway.IsZero() {
			if err := s.setPutAway(key, false); err != nil {
				return err
			}
		}
		s.mu.Lock()
		delete(s.back, key)
		s.mu.Unlock()
	}
	return nil
}

// Confirm takes the word of a person that what is there now is right: the recoveries up to the one of a revision are no longer told.
func (s *Service) Confirm(ctx context.Context, noted uint64) error {
	if _, err := actorOf(ctx); err != nil {
		return err
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if s.readOnly() {
		return ErrNewer
	}
	left := slices.DeleteFunc(slices.Clone(s.Snapshot().doc.Recoveries), func(r Recovery) bool { return r.Noted <= noted })
	if len(left) == len(s.Snapshot().doc.Recoveries) {
		return nil
	}
	return s.hostChange(func(d *draft) error {
		d.doc.Recoveries = left
		return nil
	})
}

// stir has the goroutine look at what is new.
func (s *Service) stir() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// run tells of what is newer than seen, saves evidence, and writes the copy of the day and the flag.
func (s *Service) run(seen *Snapshot) {
	defer close(s.done)
	again := time.NewTimer(tryAgain)
	again.Stop()
	defer again.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-s.wake:
		case <-again.C:
		}
		seen = s.tell(seen)
		if wait := s.tidy(false); wait > 0 {
			again.Reset(wait)
		}
	}
}

// tell tells the followers of what is newer than seen, and answers what they know of now.
func (s *Service) tell(seen *Snapshot) *Snapshot {
	s.mu.Lock()
	followed, now := len(s.told) != 0, s.Snapshot() // Together: who begins to follow after this is told of what comes after it.
	s.mu.Unlock()
	if !followed {
		return now
	}
	version := Version{Revision: now.Revision(), Epoch: s.Home().Version.Epoch}
	s.mu.Lock()
	if now == seen && version.Epoch == s.toldEpoch {
		s.mu.Unlock()
		return now
	}
	s.toldEpoch = version.Epoch
	told := slices.Collect(maps.Values(s.told))
	s.mu.Unlock()
	for _, one := range told {
		one(version)
	}
	return now
}

// tidy saves evidence, the copy of the day and the flag, and says how long to wait before what is left is tried.
func (s *Service) tidy(ending bool) time.Duration {
	wait := s.tidyCache(ending)
	if s.readOnly() {
		return wait
	}
	s.tellLimits()
	s.writing.Lock()
	if err := s.bringBack(); err != nil && !ending {
		s.warn("the card of a connection that is back could not be saved", err)
		wait = tryAgain
	}
	if err := s.save(); err != nil {
		s.warn("what is known of the connections could not be saved", err)
		wait = tryAgain
	}
	if err := s.copyOfTheDay(ending); err != nil {
		s.warn("the organization file could not be copied", err)
		wait = tryAgain
	}
	saved := s.saved
	if now := s.Snapshot().doc.Revision; ending && saved != 0 && saved < now {
		// What this run could not save is gone with it. The settings then know of more than the file holds, so the next start says so.
		saved = now
	}
	s.writing.Unlock()
	if s.options.Settings == nil || saved <= s.flagged {
		return wait
	}
	if left := flagEvery - s.now().Sub(s.flaggedAt); left > 0 && left <= flagEvery && !ending {
		return left // It is sooner than all that waits.
	}
	err := s.options.Settings.SaveCategory(flagCategory, map[string]any{flagChannel: s.options.Channel, flagRevision: saved})
	s.flaggedAt = s.now()
	if err != nil {
		s.warn("the settings could not note the organization file", err)
		return tryAgain
	}
	s.flagged = saved
	return wait
}

// copyOfTheDay keeps one copy a day in which something was saved, of the document that the file holds: of the first change of the day, and at the end of the host of
// the last one. The caller holds writing.
func (s *Service) copyOfTheDay(ending bool) error {
	day := copyOf(s.now())
	if s.written == nil || !s.settled || slices.Contains(s.aside, day) || day == s.copied && (!ending || s.copiedOf == s.saved) {
		return nil
	}
	raw, err := encode(s.written)
	if err != nil {
		return err
	}
	if err = s.files.keepCopy(raw, s.now(), s.aside); err != nil {
		return err
	}
	s.copied, s.copiedOf = day, s.written.Revision
	return nil
}

// Closed is closed once the service begins to close. What is told after that is shown to nobody.
func (s *Service) Closed() <-chan struct{} { return s.stop }

// Close saves what is not saved yet. Nothing changes after it. It may be called more than once.
func (s *Service) Close() {
	s.close.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.stop)
		<-s.done
		s.tidy(true)
	})
}
