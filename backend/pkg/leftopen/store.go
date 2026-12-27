// Package leftopen keeps what was paused, suspended, cordoned or stopped through this host and is still so.
//
// An action whose plugin names the one that takes it back (action.Descriptor.ReversedBy) leaves one entry when a run of it
// succeeds, or ends unknown. The entry closes when the opposite ran and succeeded here, when a held record proves that the
// opposite is not offered any more, or when the object is another incarnation or gone. Nothing here asks a provider or opens
// a connection: the store judges what the host already holds.
//
// WHEN IN DOUBT KEEP THE ROW. It can be dismissed; a missing one cannot be found.
//
// Until a held record has shown the state, only a record newer than the run (read after it, with another revision than the
// one held before it) that offers the opening action again closes the entry: a state still on its way looks like one that is
// over, and a read begun after a run can still hold what was there before it. Where nothing held before the run is known, a
// read that did not show the state itself closes only with a record confirmed cacheDoubt or more after the state was last
// known to hold (the end of the run, or a record that showed it), or in a later start of the host. An action that declares no
// conditions of its own, as a drain does, closes on a newer record that does not offer the opposite, with a new revision
// where one is known. A run opens nothing only where a session that follows its source held the state before it was sent and
// no session held that it was absent: that state is somebody else's doing.
package leftopen

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// Category is where the entries are kept in the settings database, and DamagedCategory where what could not be read is put aside.
	Category        = "left-open-v1"
	DamagedCategory = "left-open-v1-damaged"
	stateKey        = "state"
	// maxEntries bounds what is kept: past it the oldest goes, and the list says how many went.
	maxEntries = 500
	// verdictGrain is how old the time of the last proof may get before it is written again.
	verdictGrain = time.Minute
	// cacheDoubt is how long after the state was last known to hold a cache of a plugin can still answer with what was there
	// before the run.
	cacheDoubt = 10 * time.Minute
	// maxBefore bounds the revisions from before a run that are kept: the newest are the ones that a cache still holds.
	maxBefore = 16
	// writeRetry is how long after a write that failed the next one is made.
	writeRetry = 30 * time.Second
)

// Database is what the store uses of the settings database.
type Database interface {
	LoadCategory(categoryID string) (map[string]any, error)
	SaveCategory(categoryID string, values map[string]any) error
}

// Descriptors answers the declaration of an action of a type in the list that the host last read. listed says that there is
// a list, and the descriptor is zero where it lacks the action. It asks no plugin.
type Descriptors func(plugin string, route resourcev2.AccessRoute, typ, id string) (found sdkaction.Descriptor, listed bool)

// Reach is what the host knows of a connection without asking anyone.
type Reach struct {
	// Target is the digest of what a person last had the connection connected to, empty for one that says nothing.
	Target string
	// Moved says that the connection waits for a person because it reaches another system.
	Moved bool
}

// Connections answers from what the host holds.
type Connections interface {
	// Name is what a window calls a connection, empty where the host has it under none.
	Name(plugin, connection string) string
	// Reach is asked under a session's lock: it takes no lock of a session or a plugin.
	Reach(plugin, connection string) Reach
	// Look answers what the sessions of a connection hold of the watched objects, one sighting of each object for each session.
	Look(plugin, connection string, watches []Watch) []Sighting
	// Held is what the sessions hold of a watched object. It is asked while a run is sent, so it waits for no session: a
	// busy one is left out, and all is false then.
	Held(plugin, connection string, watch Watch) (held []Sighting, all bool)
}

// Watcher is told by the sessions of the objects that entries are about. Neither method calls back.
type Watcher interface {
	Watches(plugin, connection string) []Watch
	// Saw is told under a session's lock.
	Saw(plugin, connection string, sightings []Sighting)
	// Lost says that a session stopped holding what it held of a connection.
	Lost(plugin, connection string)
}

// Watch is one object that an entry is about.
type Watch struct {
	ID      string
	Address resourcev2.ResourceAddress
	// Representation is the one that the opposite's conditions read, empty while they are not known.
	Representation string
	// Since is when the run ended: a session whose read began after it holds nothing from before the run. Zero while the run goes on.
	Since time.Time
}

// Sighting is what one session holds of a watched object.
type Sighting struct {
	ID string
	// Source names the read of the session, and Newer says that it began after the run ended.
	Source string
	// Revision is the source's own of the record, empty where it gives none, and Representation the one that was read.
	Revision       string
	Representation string
	// Follows says that the session follows its source: what it holds is not from a list of some time ago.
	Follows bool
	// AsOf is when the record was last confirmed: now for a session that follows its source, else when it read its snapshot
	// to the end.
	AsOf  time.Time
	Newer bool
	// Gone says that the object of Reference was removed or replaced. Absent says that a whole listing does not have the address.
	Gone, Absent bool
	Reference    resourcev2.ResourceReference
	Coverage     resourcev2.Coverage
	Body         func() (resourcev2.Value, error)
}

// Who ran the action.
type Who struct {
	Kind  string `json:"kind"`
	Label string `json:"label,omitempty"`
}

// Rule is what the opposite action declares of when it is offered.
type Rule struct {
	Representation string                `json:"representation"`
	When           []sdkaction.Condition `json:"when"`
}

type entry struct {
	ID     string `json:"id"`
	Plugin string `json:"plugin"`
	// Owner is the plugin whose connection it is, when the run borrowed it.
	Owner        string                       `json:"owner,omitempty"`
	Connection   string                       `json:"connection"`
	Target       string                       `json:"target,omitempty"`
	Reference    resourcev2.ResourceReference `json:"reference"`
	Action       string                       `json:"action"`
	ActionLabel  string                       `json:"actionLabel"`
	Reverse      string                       `json:"reverse"`
	ReverseLabel string                       `json:"reverseLabel,omitempty"`
	Rule         *Rule                        `json:"rule,omitempty"`
	// Opening is what the action itself declares of when it is offered, and Before are the revisions that were held before
	// the run.
	Opening *Rule    `json:"opening,omitempty"`
	Before  []string `json:"before,omitempty"`
	// Dated says that every session of the connection answered when the run was sent, and that one held a revision: without
	// it a record from before the run cannot be told from a later one.
	Dated bool `json:"dated,omitempty"`
	// Order is the place of the run among the runs, which no clock changes.
	Order     uint64    `json:"order"`
	Who       Who       `json:"who"`
	At        time.Time `json:"at"`
	Since     time.Time `json:"since,omitzero"`
	RunID     string    `json:"runId"`
	Unknown   bool      `json:"unknown,omitempty"`
	Dismissed bool      `json:"dismissed,omitempty"`
	Verdict   time.Time `json:"verdict,omitzero"`
	// openIn are the reads that showed the object with the opposite offered: what they say later is after that.
	openIn map[string]bool
	// Shown is when the newest record that showed the state was last confirmed. Verdict is when it was looked at, which says
	// nothing of how old it is.
	Shown time.Time `json:"shown,omitzero"`
	// loaded says that the run was of an earlier start of the host.
	loaded bool
}

type state struct {
	Entries []*entry `json:"entries"`
	// Pending are runs that reached the provider and have not ended. One that is found at a start has an unknown outcome.
	Pending []*entry `json:"pending,omitempty"`
	Dropped uint64   `json:"dropped,omitempty"`
}

// Config is what a store is made of. Database may be nil: nothing is kept past the process then.
type Config struct {
	Database    Database
	Descriptors Descriptors
	Connections Connections
	// Changed is told after the list changed, with its revision, from the store's own goroutine.
	Changed func(revision uint64)
	Now     func() time.Time
}

// Store is the list of what is left open.
type Store struct {
	config Config

	mu      sync.Mutex
	entries map[string]*entry // by key
	pending map[string]*entry // by run
	// lifted are, by object, the revisions held when an opposite was sent: what still shows the state at one of them is
	// from before that run.
	lifted   map[string][]string
	dropped  uint64
	revision uint64
	order    uint64
	damaged  bool
	unsaved  bool
	closed   bool
	// watched is the index by plugin and connection, rebuilt on each change of the entries and read without the lock.
	watched atomic.Pointer[map[[2]string][]Watch]

	// writing keeps the writes in the order of what they write.
	writing  sync.Mutex
	readOnly bool
	wake     chan struct{}
	tell     chan struct{}
	done     chan struct{}
}

// Open reads the entries and starts the writer.
func Open(config Config) *Store {
	if config.Now == nil {
		config.Now = time.Now
	}
	s := &Store{
		config: config, mu: sync.Mutex{}, entries: map[string]*entry{}, pending: map[string]*entry{}, lifted: map[string][]string{},
		dropped: 0, revision: 0, order: 0, damaged: false, unsaved: false, closed: false,
		watched: atomic.Pointer[map[[2]string][]Watch]{}, writing: sync.Mutex{}, readOnly: false,
		wake: make(chan struct{}, 1), tell: make(chan struct{}, 1), done: make(chan struct{}),
	}
	s.load()
	s.index()
	go s.write()
	return s
}

func (s *Store) load() {
	if s.config.Database == nil {
		return
	}
	values, err := s.config.Database.LoadCategory(Category)
	if err != nil {
		// What cannot be read is not written over.
		s.damaged, s.unsaved, s.readOnly = true, true, true
		return
	}
	text, held := values[stateKey]
	if !held {
		return
	}
	var kept state
	encoded, ok := text.(string)
	if !ok || json.Unmarshal([]byte(encoded), &kept) != nil {
		s.damaged = true
		if s.config.Database.SaveCategory(DamagedCategory, values) != nil {
			s.unsaved, s.readOnly = true, true
		}
		return
	}
	s.dropped = kept.Dropped
	for _, e := range kept.Entries {
		if e != nil {
			e.loaded = true
			s.entries[keyOf(e)] = e
			s.order = max(s.order, e.Order)
		}
	}
	// A run that the host did not see end.
	for _, e := range kept.Pending {
		if e == nil {
			continue
		}
		s.order = max(s.order, e.Order)
		e.Unknown, e.Since, e.loaded = true, e.At, true
		s.commitLocked(e)
	}
}

// Close writes what is not written yet and stops the writer.
func (s *Store) Close() {
	s.mu.Lock()
	closed := s.closed
	s.closed = true
	s.mu.Unlock()
	if closed {
		return
	}
	close(s.done)
	s.Flush()
}

func (s *Store) write() {
	var retry <-chan time.Time
	for {
		select {
		case <-s.wake:
			retry = s.flushAndRetry()
		case <-retry:
			retry = s.flushAndRetry()
		case <-s.tell:
			s.mu.Lock()
			revision := s.revision
			s.mu.Unlock()
			if s.config.Changed != nil {
				s.config.Changed(revision)
			}
		case <-s.done:
			return
		}
	}
}

// flushAndRetry writes, and answers when to write again where that failed.
func (s *Store) flushAndRetry() <-chan time.Time {
	s.Flush()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unsaved && !s.readOnly {
		return time.After(writeRetry)
	}
	return nil
}

// Flush writes the entries as they are now.
func (s *Store) Flush() {
	if s.config.Database == nil || s.readOnly {
		return
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	s.mu.Lock()
	kept := state{Entries: slices.Collect(maps.Values(s.entries)), Pending: slices.Collect(maps.Values(s.pending)), Dropped: s.dropped}
	encoded, err := json.Marshal(kept)
	s.mu.Unlock()
	if err == nil {
		err = s.config.Database.SaveCategory(Category, map[string]any{stateKey: string(encoded)})
	}
	s.mu.Lock()
	s.unsaved = err != nil
	s.mu.Unlock()
}

// dirtyLocked has the entries indexed and written. It does no I/O.
func (s *Store) dirtyLocked() {
	s.index()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Store) index() {
	watched := map[[2]string][]Watch{}
	for _, held := range [...]map[string]*entry{s.entries, s.pending} {
		for _, e := range held {
			representation := ""
			if e.Rule != nil {
				representation = e.Rule.Representation
			}
			at := [2]string{e.Plugin, e.Connection}
			watched[at] = append(watched[at], Watch{ID: e.ID, Address: e.Reference.Address, Representation: representation, Since: e.Since})
		}
	}
	s.watched.Store(&watched)
}

// Watches is read without a lock: every commit of every session asks it.
func (s *Store) Watches(plugin, connection string) []Watch {
	return (*s.watched.Load())[[2]string{plugin, connection}]
}

// objectKey names an object of a connection. The same name in another system is another object.
func objectKey(plugin, connection, target string, address resourcev2.ResourceAddress) string {
	// The host names a connection's authority anew at every connect.
	address.Authority = "-"
	key, err := resourcev2.AddressKey(address)
	if err != nil {
		key = address.ID
	}
	return plugin + "\x00" + connection + "\x00" + target + "\x00" + key
}

func keyOf(e *entry) string {
	return objectKey(e.Plugin, e.Connection, e.Target, e.Reference.Address) + "\x00" + e.Action
}

func sameObject(a, b resourcev2.ResourceReference) bool {
	x, y := a.Address, b.Address
	x.Authority, y.Authority = "-", "-"
	first, firstErr := resourcev2.AddressKey(x)
	second, secondErr := resourcev2.AddressKey(y)
	return firstErr == nil && secondErr == nil && first == second && sameIncarnation(a.Incarnation, b.Incarnation)
}

func sameIncarnation(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// commitLocked puts an entry into the list. The same action on the same object is one entry with the newest run, and one that
// was dismissed stays so until it closes or the name is another object's.
func (s *Store) commitLocked(e *entry) {
	key := keyOf(e)
	if before := s.entries[key]; before != nil && sameIncarnation(before.Reference.Incarnation, e.Reference.Incarnation) {
		e.Dismissed = before.Dismissed
	}
	s.entries[key] = e
	for len(s.entries) > maxEntries {
		oldest := slices.MinFunc(slices.Collect(maps.Keys(s.entries)), func(a, b string) int {
			return cmp.Or(s.entries[a].At.Compare(s.entries[b].At), cmp.Compare(a, b))
		})
		delete(s.entries, oldest)
		s.dropped++
	}
}

// changed has the windows told. Its callers can hold a session's lock, so the telling is the writer's.
func (s *Store) changed() {
	s.mu.Lock()
	s.revision++
	s.mu.Unlock()
	select {
	case s.tell <- struct{}{}:
	default:
	}
}

// run is one run that may open an entry, close some, or both.
type run struct {
	store   *Store
	start   actions.RunStart
	opening *entry
	// order and target are of this run: see entry.Order and entry.Target.
	order  uint64
	target string
	began  atomic.Bool
	// read is closed when what the sessions held has been read and kept.
	read chan struct{}
	// partial says that a run that failed had done a part.
	partial atomic.Bool
}

// BindActionRun observes a run of an instance action that names its opposite, or that is the opposite of an entry.
func (s *Store) BindActionRun(_ context.Context, start actions.RunStart) actions.RunObserver {
	request := &start.Request
	if request.Scope() != sdkaction.ScopeInstance {
		return nil
	}
	o := &run{store: s, start: start, opening: s.opening(&start), order: 0, target: "", began: atomic.Bool{}, read: make(chan struct{}), partial: atomic.Bool{}}
	if o.opening == nil && !slices.ContainsFunc(s.Watches(start.PluginID, request.Route.Connection), func(w Watch) bool {
		return w.Address.ID == request.Reference.Address.ID
	}) {
		return nil
	}
	o.target = s.config.Connections.Reach(cmp.Or(start.ConnectionOwner, start.PluginID), request.Route.Connection).Target
	if e := o.opening; e != nil {
		e.Target = o.target
	}
	// No input is kept.
	var kept resourcev2.ActionRequest
	kept.Route, kept.Reference, kept.Action = request.Route, request.Reference, request.Action
	o.start.Request = kept
	return o
}

// declared answers the rule of the opposite, and false where the pair makes no entry: an opposite that is not declared with
// conditions can never be proven closed, and two that name each other say no direction.
func declared(opposite sdkaction.Descriptor, action string) (*Rule, bool) {
	availability := opposite.Availability
	if opposite.ReversedBy == action || availability == nil || len(availability.When) == 0 {
		return nil, false
	}
	return &Rule{Representation: availability.Representation, When: availability.When}, true
}

func (s *Store) opening(start *actions.RunStart) *entry {
	request := &start.Request
	plugin, typ := start.PluginID, request.Reference.Address.Type
	action, _ := s.config.Descriptors(plugin, request.Route, typ, request.Action)
	if action.ReversedBy == "" || action.ReversedBy == action.ID {
		return nil
	}
	e := new(entry)
	e.ID, e.RunID, e.Who = start.RunID, start.RunID, Who{Kind: start.ActorKind, Label: start.SessionLabel}
	e.Plugin, e.Owner, e.Connection, e.Reference = plugin, start.ConnectionOwner, request.Route.Connection, request.Reference
	e.Action, e.ActionLabel, e.Reverse = action.ID, action.Label, action.ReversedBy
	// A list that rights or an optional part made may lack the opposite: its rule is learnt later.
	if opposite, _ := s.config.Descriptors(plugin, request.Route, typ, action.ReversedBy); opposite.ID != "" {
		rule, ok := declared(opposite, action.ID)
		if !ok {
			return nil
		}
		e.Rule, e.ReverseLabel = rule, opposite.Label
	}
	if availability := action.Availability; availability != nil && len(availability.When) != 0 {
		e.Opening = &Rule{Representation: availability.Representation, When: availability.When}
	}
	return e
}

func (e *entry) connectionPlugin() string {
	return cmp.Or(e.Owner, e.Plugin)
}

func (*run) Affected(*sdkaction.AffectedFrame) {}

// Dispatched keeps the run from the moment it reaches the provider, so that what a session shows before the run ends counts,
// and so that a host that stops now knows of it. It does no I/O, which the writer does, and waits for no session.
func (r *run) Dispatched() {
	if !r.began.CompareAndSwap(false, true) {
		// The run can end while its sending is still being read: Finish waits for that.
		<-r.read
		return
	}
	defer close(r.read)
	s := r.store
	// What a session holds now is from before the run, whenever it is read again. A run can have waited on its question since
	// it was bound.
	request := &r.start.Request
	var running time.Time
	held, all := s.config.Connections.Held(r.start.PluginID, request.Route.Connection,
		Watch{ID: r.start.RunID, Address: request.Reference.Address, Representation: "", Since: running})
	s.mu.Lock()
	defer s.mu.Unlock()
	// The order of the runs is the order in which they were sent.
	s.order++
	r.order = s.order
	object := objectKey(r.start.PluginID, request.Route.Connection, r.target, request.Reference.Address)
	if s.isOppositeLocked(request, r.start.PluginID, r.target) {
		if len(s.lifted) >= maxEntries {
			clear(s.lifted)
		}
		var revisions []string
		for i := range held {
			revisions = append(revisions, held[i].Revision)
		}
		s.lifted[object] = revisions
	}
	if r.opening == nil || all && s.wasThereLocked(r.opening, object, held) {
		return
	}
	pending := *r.opening
	pending.Order, pending.At, pending.openIn = r.order, s.config.Now(), map[string]bool{}
	for i := range held {
		pending.seenBefore(held[i].Revision)
	}
	pending.Dated = all && len(pending.Before) != 0
	s.pending[pending.RunID] = &pending
	s.dirtyLocked()
}

// isOppositeLocked says that the run is the opposite of an entry.
func (s *Store) isOppositeLocked(request *resourcev2.ActionRequest, plugin, target string) bool {
	for _, held := range [...]map[string]*entry{s.entries, s.pending} {
		for _, e := range held {
			if e.Plugin == plugin && e.Connection == request.Route.Connection && e.Target == target &&
				e.Reverse == request.Action && sameObject(e.Reference, request.Reference) {
				return true
			}
		}
	}
	return false
}

// wasThereLocked says that the state was there before the run: a record of a session that follows its source showed it, and
// none held that it was absent. A list that is not followed can be of long ago.
func (s *Store) wasThereLocked(e *entry, object string, held []Sighting) bool {
	if e.Rule == nil {
		return false
	}
	before, lifted := s.lifted[object]
	there := false
	for i := range held {
		seen := &held[i]
		if seen.Body == nil || seen.Representation != e.Rule.Representation ||
			!sameIncarnation(e.Reference.Incarnation, seen.Reference.Incarnation) {
			continue
		}
		body, err := seen.Body()
		if err != nil {
			continue
		}
		switch Judge(e.Rule.When, body, seen.Coverage, "") {
		case Offered:
			stale := lifted && (seen.Revision == "" || slices.Contains(before, seen.Revision))
			there = there || seen.Follows && !stale
		case NotOffered:
			return false
		case Unknown:
		}
	}
	return there
}

// seenBefore keeps a revision that is from before the run.
func (e *entry) seenBefore(revision string) {
	if revision == "" || slices.Contains(e.Before, revision) {
		return
	}
	if len(e.Before) == maxBefore {
		e.Before = e.Before[1:]
	}
	e.Before = append(slices.Clip(e.Before), revision)
}

// Partial is told before Finish of a run that failed having done a part.
func (r *run) Partial() { r.partial.Store(true) }

// Finish opens the entry of a run that reached the provider and may have done something, and closes those whose opposite
// succeeded.
func (r *run) Finish(outcome sdkaction.Outcome) {
	dispatched := r.start.Dispatched != nil && r.start.Dispatched()
	if dispatched {
		r.Dispatched()
	}
	s := r.store
	s.mu.Lock()
	changed := false
	if dispatched && outcome == sdkaction.OutcomeSucceeded {
		request := &r.start.Request
		closes := func(_ string, e *entry) bool {
			return e.Order < r.order && e.Plugin == r.start.PluginID && e.Connection == request.Route.Connection &&
				e.Target == r.target && e.Reverse == request.Action && sameObject(e.Reference, request.Reference)
		}
		before := len(s.entries) + len(s.pending)
		maps.DeleteFunc(s.entries, closes)
		maps.DeleteFunc(s.pending, closes)
		changed = before != len(s.entries)+len(s.pending)
	}
	var opened *entry
	if pending := s.pending[r.start.RunID]; pending != nil {
		delete(s.pending, r.start.RunID)
		if s.keptLocked(pending, outcome, r.partial.Load()) {
			pending.Since = s.config.Now()
			s.commitLocked(pending)
			opened = pending
		}
		changed = true
	}
	if changed {
		s.dirtyLocked()
	}
	s.mu.Unlock()
	if !changed {
		return
	}
	// What is held already counts now.
	if opened != nil {
		s.look(opened.Plugin, opened.Connection)
	}
	s.changed()
}

// keptLocked says whether the run that ended leaves its entry, and marks one whose state is not known.
func (s *Store) keptLocked(pending *entry, outcome sdkaction.Outcome, partial bool) bool {
	switch outcome {
	case sdkaction.OutcomeSucceeded, sdkaction.OutcomeUnknown:
		pending.Unknown = outcome == sdkaction.OutcomeUnknown
		return true
	case sdkaction.OutcomeFailed, sdkaction.OutcomeCancelled:
		// A part of it may be done, as of a drain that cordoned and then timed out. A session that showed the state proves it.
		if !pending.Verdict.IsZero() {
			return true
		}
		// The host settles nothing as failed but a partial result and a refusal.
		if outcome == sdkaction.OutcomeFailed && !partial {
			return false
		}
		// A row that is there stays as it is, and a new one is not known until a read says.
		pending.Unknown = true
		before := s.entries[keyOf(pending)]
		return before == nil || !sameIncarnation(before.Reference.Incarnation, pending.Reference.Incarnation)
	case sdkaction.OutcomeDenied:
	}
	return false
}

// look judges what the host holds of a connection now.
func (s *Store) look(plugin, connection string) map[string]resourcev2.ResourceReference {
	watches := s.Watches(plugin, connection)
	if len(watches) == 0 {
		return nil
	}
	return s.saw(plugin, connection, s.config.Connections.Look(plugin, connection, watches))
}

// Saw judges what a session holds.
func (s *Store) Saw(plugin, connection string, sightings []Sighting) {
	s.saw(plugin, connection, sightings)
}

// Lost has the windows read again: what was held is not held any more.
func (s *Store) Lost(plugin, connection string) {
	if len(s.Watches(plugin, connection)) != 0 {
		s.changed()
	}
}

// saw closes what the sightings prove closed, and answers the entries that one of them shows open, by id.
func (s *Store) saw(plugin, connection string, sightings []Sighting) map[string]resourcev2.ResourceReference {
	if len(sightings) == 0 {
		return nil
	}
	reaches := s.reaches(plugin, connection)
	open := map[string]resourcev2.ResourceReference{}
	s.mu.Lock()
	byID := map[string]*entry{}
	for _, e := range s.ofLocked(plugin, connection) {
		byID[e.ID] = e
	}
	changed, dirty := false, false
	now := s.config.Now()
	for i := range sightings {
		e := byID[sightings[i].ID]
		if e == nil {
			continue
		}
		// One that an earlier sighting closed is not held any more.
		if _, _, held := s.heldLocked(e); !held {
			continue
		}
		// A connection that reaches another system says nothing of the object.
		if reach, known := reaches[e.connectionPlugin()]; !known || reach.Moved || e.Target != "" && reach.Target != e.Target {
			continue
		}
		moved, noted := s.judgeLocked(e, &sightings[i], now, open)
		changed, dirty = changed || moved, dirty || noted
	}
	if changed || dirty {
		s.dirtyLocked()
	}
	s.mu.Unlock()
	if changed {
		s.changed()
	}
	return open
}

// reaches asks the host, outside mu, of the connections of the entries of a plugin's connection.
func (s *Store) reaches(plugin, connection string) map[string]Reach {
	reaches := map[string]Reach{}
	var unasked Reach
	s.mu.Lock()
	for _, e := range s.ofLocked(plugin, connection) {
		reaches[e.connectionPlugin()] = unasked
	}
	s.mu.Unlock()
	for owner := range reaches {
		reaches[owner] = s.config.Connections.Reach(owner, connection)
	}
	return reaches
}

// ofLocked are the entries of a plugin's connection, those of runs that have not ended among them.
func (s *Store) ofLocked(plugin, connection string) []*entry {
	var of []*entry
	for _, held := range [...]map[string]*entry{s.entries, s.pending} {
		for _, e := range held {
			if e.Plugin == plugin && e.Connection == connection {
				of = append(of, e)
			}
		}
	}
	return of
}

// heldLocked is the list that holds e now and its key there, and false where neither does: a run that has not ended is
// held by its id.
func (s *Store) heldLocked(e *entry) (map[string]*entry, string, bool) {
	if key := keyOf(e); s.entries[key] == e {
		return s.entries, key, true
	}
	return s.pending, e.RunID, s.pending[e.RunID] == e
}

// judgeLocked applies one sighting to an entry: changed says that the list changed, noted that only what is written did.
func (s *Store) judgeLocked(e *entry, seen *Sighting, now time.Time, open map[string]resourcev2.ResourceReference) (bool, bool) {
	// A record held before the run says nothing of what the run did.
	old := seen.Revision != "" && slices.Contains(e.Before, seen.Revision)
	// A clock that was set back leaves a time to come in Shown: it counts as now. Since stays, as the sessions tell by it
	// what is newer than the run, so that the row can stay as long as the clock is behind. A machine that slept counts its
	// sleep as time that passed, so a cache that slept with it is trusted earlier.
	setBack := e.Shown.After(now.Round(0))
	if setBack {
		e.Shown = now.Round(0)
	}
	shown, closed := judge(e, seen)
	if shown {
		open[e.ID] = seen.Reference
	}
	// While the run goes on, a record without the state is from before it, or from on its way.
	if !shown && !closed && s.pending[e.RunID] == e && seen.Revision != "" {
		e.seenBefore(seen.Revision)
		return false, true
	}
	switch {
	case old:
	case shown:
		if !e.openIn[seen.Source] {
			if e.openIn == nil {
				e.openIn = map[string]bool{}
			}
			e.openIn[seen.Source] = true
		}
		if seen.AsOf.After(e.Shown) {
			e.Shown = seen.AsOf
		}
		if now.Sub(e.Verdict) >= verdictGrain {
			first := e.Verdict.IsZero()
			e.Verdict = now
			return first, true
		}
	case closed:
		held, key, _ := s.heldLocked(e)
		delete(held, key)
		delete(open, e.ID)
		return true, false
	}
	return false, setBack
}

// judge says what one sighting says of an entry: that it shows the state, or that the state is over. A read that did not
// show the state before says it only if it began after the run. A removal of the very object is proof by itself.
func judge(e *entry, seen *Sighting) (bool, bool) {
	same := sameIncarnation(e.Reference.Incarnation, seen.Reference.Incarnation)
	later := seen.Newer || e.openIn[seen.Source]
	switch {
	case seen.Gone:
		return false, same && (later || e.Reference.Incarnation != nil)
	case seen.Absent || !same:
		return false, later
	case e.Rule == nil || seen.Body == nil:
		return false, false
	}
	body, err := seen.Body()
	if err != nil {
		return false, false
	}
	// Where nothing from before the run is known, a cache from around the last time the state was known to hold is in doubt.
	// A cache of an earlier start of the host is gone.
	held := e.Since
	if e.Shown.After(held) {
		held = e.Shown
	}
	doubt := !e.Dated && (!e.loaded || len(e.openIn) != 0) && seen.AsOf.Sub(held) < cacheDoubt
	switch Judge(e.Rule.When, body, seen.Coverage, "") {
	case Offered:
		return true, false
	case NotOffered:
		if !e.Verdict.IsZero() {
			return false, e.openIn[seen.Source] || seen.Newer && !doubt
		}
		// Not shown yet: it may be on its way. It is over when the action that opened it is offered again. One without
		// conditions cannot say so: a revision that is new tells that the record is not one from before.
		if doubt {
			return false, false
		}
		if e.Opening == nil {
			return false, seen.Newer && (seen.Revision != "" || !e.Dated)
		}
		return false, seen.Newer && e.Opening.Representation == e.Rule.Representation &&
			Judge(e.Opening.When, body, seen.Coverage, "") == Offered
	case Unknown:
	}
	return false, false
}

// Forget drops the entries of a removed connection, and with no connection those of an uninstalled plugin.
func (s *Store) Forget(plugin, connection string) {
	gone := func(_ string, e *entry) bool {
		return (e.Plugin == plugin || e.Owner == plugin) && (connection == "" || e.Connection == connection && e.connectionPlugin() == plugin)
	}
	s.mu.Lock()
	before := len(s.entries) + len(s.pending)
	maps.DeleteFunc(s.entries, gone)
	maps.DeleteFunc(s.pending, gone)
	changed := before != len(s.entries)+len(s.pending)
	if changed {
		s.dirtyLocked()
	}
	s.mu.Unlock()
	if changed {
		s.changed()
	}
}

// Dismiss hides an entry until it has closed and is opened again.
func (s *Store) Dismiss(id string) bool {
	s.mu.Lock()
	found := false
	for _, e := range s.entries {
		if e.ID == id {
			e.Dismissed, found = true, true
		}
	}
	if found {
		s.dirtyLocked()
	}
	s.mu.Unlock()
	if found {
		s.changed()
	}
	return found
}
