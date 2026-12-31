package graphquery

import (
	"cmp"
	"context"
	"crypto/sha256"
	"hash/maphash"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The registry of watches. It is one for the hub, and it decides, for every surface alike (a window, the host's checks, an agent), that something a watch follows moved.
//
// WHAT IT KEEPS. A watch is one interest of one principal: it has a token, an owner, a page load and, for the part that follows changes, an entry. An entry is what the watches
// that follow the same thing share: the same changes, reach key and projection of action runs. Windows share only within
// one owner, since the admitting boundary can distinguish owners. Each entry holds the reach used by the wake index.
//
// WHO HOLDS IT. The owner of a watch is the holder of the principal that took it (see [invocation.Principal.Holder]): the owner for every kind but an agent, whose every call is a principal of
// its own and whose holder is its session. A token taken in one call of an agent is read, and let go of, in another call of its session and in no other caller's; the places of a session (its
// watches, its reservations and the state admissions it has under way) are counted together; and the nudges and the retirement of an owner (see [Upkeep.RetireOwner]) are the session's. What a
// session keeps besides its watches is [agentWatches].
//
// WHAT WAKES IT. The inputs of [Upkeep] are called from a goroutine of a sink or a source of the ingest, or under the locks of the ingest: Committed (the sink's notice of
// populations), ReachChanged (what a connection observes changed), Maintained (what a read returns changed, with no write), StateChanged (what the host says of the history of a connection
// changed), HistoryChanged (the history as a whole, as when it fails), LinksChanged (the live key index) and FindingsChanged (live badges). Each is non-blocking, takes only the registry's lock, reads nothing of any caller and
// waits for nothing; with no watch each returns after one atomic load, and LinksChanged with no watch that follows links. The wake index maps a population to the entries whose reach holds
// it (an empty scope is every scope of its type), the environments of the reach to the entries for an overflow, and a connection to the entries and the state watches that name it. The
// entries that follow links are held on a list of their own, which LinksChanged walks: the index of keys changes by connection and kind, and no entry is held by a kind. A population that the
// history does not record has no commit: the entry that names it holds an interest in its source (see [Ticks]), and each change of the source marks that entry alone (see watch_live.go).
//
// WHEN IT SPEAKS. One goroutine, the pump, and at most one armed timer for the registry, never one for each watch. The pump asks nobody anything that a plugin answers: the reach of
// an entry that must be computed again is computed by a few workers off the pump (MaxReachWorkers), which hand what they computed back to be applied by a later turn, so that a slow
// plugin holds up no nudge and no wake of a watch it has nothing to do with. An entry that was marked is produced when its interval allows:
// the first mark after a quiet interval goes at once, and the marks that come while the interval runs are merged and go when it ends. A watch is told, in its own interval, by one
// nudge for everything that was marked meanwhile, so that however many entries and parts a watch follows, it is told at most four times a second. Between commits nothing runs. The
// nudges leave by goroutines of their own, one for each owner that has any to tell, so that a window that does not hear holds up its own nudges and nobody's.
//
// WHAT IT TELLS. A watch is told of what it reads and of nothing else: a commit or maintenance of a population that its reach holds, a reach of its own that is another, the state it
// follows, and, when it follows links, a change of the keys of a connection that its reach reads, of a kind that a rule it follows joins. What happens to a connection that the watch
// cannot read (a listing, a stop, a switch of recording, a key that appears) marks nothing for it and moves no nudge and no wake, not even by the time at which it comes: a nudge that the
// watch could not have had without that connection would tell it of the connection. A change of the live key index is no change that the history holds, so the nudge it makes is a reset
// (see [ResetLinks]): the delta of the watch holds no link of the index, and what the watcher follows is read again.
//
// WHAT IT HOLDS BACK. The registry's lock is a leaf: only the access rule itself is consulted under it, never the sources,
// the history or the emitter. A hook that is called under the locks of the ingest never waits for another.

// pumpReadTimeout is how long one call of the pump into the history or the host (a read of the history, the computation of a reach) may take before the pump goes on: a history or a
// host that does not answer is not waited for by every watch.
const pumpReadTimeout = 5 * time.Second

// health is what a watch remembers of the history it follows between two reads, so that a history that goes off, or is being cleared, is told once and never in a storm.
type health uint8

const (
	healthUnavailable health = 1 << iota
	healthClearing
)

// StateDigest is the part of a connection's state a watch may read. A zero digest means there is nothing to show.
type StateDigest struct {
	Recording, Record [sha256.Size]byte
}

// StateProjection gives a watch its view of a connection. An every-connection watch sees only real connections, not names
// other windows asked about. The host must check each additional connection mentioned in the view with permits.
type StateProjection func(every bool, permits func(access.Key) bool) StateDigest

// StateReader samples the requested connections once, omitting those deferred until their own interval ends.
// The returned projections are used only for this pass. A watch retains only the digests of its own view.
type StateReader func(StateInterest, map[access.Key]struct{}) map[access.Key]StateProjection

// The admission belongs to this watch, not to a reach key: two windows can have different boundaries and host access.
// The reservation owns the baseline until admission. After that the single state feed alone advances it.
type stateTarget struct {
	key       access.Key
	global    bool
	admission invocation.Request
	one       StateDigest
	many      map[access.Key]StateDigest
}

// watch is one interest of one principal. Its owner is the holder of the principal (see [invocation.Principal.Holder]), which is the principal's own owner for every kind but an agent.
type watch struct {
	token     string
	principal invocation.Principal
	owner     string
	load      string
	notify    bool
	detail    Detail
	entry     *entry
	state     *stateTarget
	// start is where the watch was taken, which a call of Next with no cursor continues from, and base the signature of the reach it was taken under, which such a call compares the
	// reach of the moment to: a call that gives a cursor compares to the reach the cursor was made under. The call that took the watch sets start, once, before it returns the token.
	start graphhistory.Instant
	base  uint64

	// Everything below is guarded by the lock of the registry.
	live bool
	// narrowed fences a read that was already in flight when the relay removed part of this watch's reach.
	narrowed uint64
	// order and seen count the calls of the page load that took it, so that the load heard from longest ago is the likeliest to be gone: order is when the watch was taken, and
	// seen is when its load was last heard from, by a call of the page that carried the load's identifier.
	order, seen uint64
	// nudge are the flags that wait to be told, and queued says that the watch is on the registry's list of those.
	nudge  flags
	queued bool
	// unread are the flags of the state part that no read has taken yet, and resets the causes of a reset that none has.
	unread flags
	resets resets
	// An environment-only commit is not proof of a guest-visible change.
	// Keep its origins until a projected read can confirm it.
	overflow *overflowBatch
	// Unread marks and unsent nudges have independent lifetimes. Each carries its own immutable origins.
	links, telling *linkBatch
	// Unread live marks retain their population through a reach change and a concurrent read.
	ticks   []string
	tickSeq uint64
	// last is when the watch was last told. lastReach is the reach of its most recent successful read, initially the cursor's.
	last      time.Time
	lastReach uint64
	// waiters are the calls of Next that wait for the watch, and wake is what tells every one of them: it is closed when the watch has something to read or ends, and the next call
	// that waits makes another.
	waiters int
	wake    chan struct{}
	// cleared is what the history said of the last clearing of what the watch reads at its last read, and health what the history was then.
	cleared graphhistory.Instant
	health  health
}

// interested says that the watch is told when it has something: its page hears a nudge, or a call of Next waits for it. A watch that neither reads nor listens is not told.
func (w *watch) interested() bool { return w.notify || w.waiters > 0 }

// entry is what the watches that follow the same changes share.
type entry struct {
	key       string
	changes   WatchChanges
	targets   []invocation.Target
	admission *invocation.Request
	linking   bool
	// findings says that the watches of the entry are told when the open findings of what they follow change. Only the person's own window asks it, and it is in the key.
	findings bool

	// Everything below is guarded by the lock of the registry.
	live bool
	// principal is the principal of one of the watches of the entry, which the reach is computed for: every watch of an entry has the reach of its key.
	principal invocation.Principal
	watches   []*watch
	// reach is the last computed reach. While suspended its index can collect marks, but cannot produce notifications.
	reach     access.Reach
	signature uint64
	// root is the resource of a watch of a neighbourhood in the history's terms, and rooted says that the reach names it: a root whose connection does not observe its type is
	// followed once it does.
	root   graphhistory.Ref
	rooted bool
	// marked says that the entry is on the registry's list of what was marked, dirty that it is on the list of what must have its reach computed again, and computing that a
	// worker computes it now: an entry that is made dirty meanwhile waits for that computation and is computed once more, whatever number of times the host said that it changed.
	marked, dirty, computing bool
	// committed distinguishes a commit coalesced with a reset from maintenance alone, which cannot replace a root.
	committed bool
	// Marks from the old index are provisional. Retain their origin until we know which ones still apply.
	deferred map[graphhistory.Population]resets
	// Live marks keep their origin until publication, including across reach changes. They never delay a data mark.
	linkMarks []linkMark
	lastLinks time.Time
	// generation counts invalidations, resolved the latest one covered by a successful refresh.
	generation, resolved uint64
	// applied counts all successful refreshes, including retries that raced a read without an invalidation.
	applied uint64
	// A failed refresh stays dirty, with a bounded delay until it can take a worker again.
	retryAt time.Time
	backoff time.Duration
	// last is when the entry was last produced: the zero time when it was not.
	last time.Time
	// peeked is the Settled of the last read that was made for the entry, which a watch of a neighbourhood asks the history what changed after, and peekedAt its microseconds, zero
	// when none was read. A notice of the history that is not later than it adds nothing.
	peeked   graphhistory.Instant
	peekedAt int64
	// failing says that the last read failed: a history that does not answer is told once.
	failing bool
	// Only the host and an authenticated, host-created window get a live registry.
	// The pointer is immutable; its contents are guarded by the registry lock.
	ticks *liveSources
}

// A partial reach stays live during retries. Only an invalidation suspends it until a fresh answer is applied.
func (e *entry) suspended() bool { return e.generation != e.resolved }

// typeIndex holds the entries that read one type of one environment, by the scopes of their reach.
type typeIndex struct {
	// every are the entries that read every scope of the type.
	every  []*entry
	scoped map[string][]*entry
}

type typeKey struct {
	environment graphhistory.Environment
	typ         string
}

// connIndex holds what names a connection: the entries whose reach it is part of, and the state watches that follow it.
type connIndex struct {
	entries []*entry
	state   []*watch
}

// ownerWatches counts reservations as well as live watches of one owner: the holder of the principals that took them. A retirement during admission remains pinned
// here until the last reservation returns, independently of the bounded list of recent retirements.
type ownerWatches struct {
	watches        []*watch
	admitting      int
	stateAdmitting int
	retired        bool
}

// An agent is a new principal, with a new owner, on each call, and its holder is its session: its watches, reservations and state admissions are the session's, counted in its [ownerWatches]. What
// the registry keeps of a session besides them is here. waits counts the follows of the session that wait, which a watch can outlive until its call of Next observes the wake and returns, and
// ended fences reservations in flight when the session ended. The record is held while the session has an owner record or a wait.
type agentWatches struct {
	waits int
	ended bool
}

// registry is the registry of watches of a hub.
type registry struct {
	hub   *Hub
	clock Clock
	// Tentative agent wakes must not take a slot from an observable call.
	probes chan struct{}
	// nudge tells the window of an owner of a watch. It is called by the goroutine of the owner's outbox alone, so that the nudges of a watch leave in order and the goroutines of the
	// sink never wait for a window.
	nudge     func(owner string, nudge Nudge)
	readState StateReader
	seed      maphash.Seed
	// manual says that the pump is not started: a test steps it.
	manual bool

	// listening is the number of watches held, and of those that a call is taking: a call counts its watch before the registry holds it (see reserve). At zero every input returns at
	// once: nothing runs for a history nobody follows.
	listening atomic.Int64
	// stateWatches is the number of watches that follow state, which the host's feed of the state reads before it does any work: at zero nothing compares the state of any connection.
	stateWatches atomic.Int64
	// turns counts the times the pump ran: the cost of the watches when something wakes them often.
	turns atomic.Uint64

	mu      sync.Mutex
	closed  bool
	pumping bool
	// ctx ends with the registry: the pump and the workers that compute reaches run under it.
	ctx    context.Context
	cancel context.CancelFunc
	// wg is the pump, and workers the computations of reaches that run off it.
	wg      sync.WaitGroup
	workers sync.WaitGroup
	// wake wakes the pump: something was marked, a timer is due, or a worker has a reach to hand back.
	wake chan struct{}

	tokens map[string]*watch
	// held counts watches and outstanding reservations of each kind, which its budget bounds (see WatchBudget).
	held           map[invocation.Kind]int
	liveSlots      int
	liveWindows    map[string]int
	liveWaiting    map[*entry]struct{}
	liveReturned   chan struct{} // a refused follow waits for room without keeping its watch
	stateAdmitting int
	owners         map[string]*ownerWatches
	agents         map[string]*agentWatches
	stopAgents     func()
	retired        []string
	entries        map[string]*entry
	seq            uint64

	// The wake index: populations, environments and connections.
	types map[typeKey]*typeIndex
	envs  map[graphhistory.Environment][]*entry
	conns map[access.Key]*connIndex
	// every are the entries that name no connection: they read every connection the caller may, so a change of any connection concerns them. stateAll are the state watches of
	// every connection.
	every    []*entry
	stateAll []*watch
	// linking are the entries that follow links, which LinksChanged walks, and linkers their number, which it reads before it takes the lock.
	linking []*entry
	linkers atomic.Int64
	// joining contains only live state watches that still need their post-admission comparison.
	joining map[*watch]struct{}

	// What waits for the pump: the entries that were marked, the entries whose reach must be computed again, the watches that have something to be told, and the state that changed by
	// connection.
	marked      []*entry
	linkPending []*entry
	dirty       []*entry
	pending     []*watch
	stateMarks  map[access.Key]stateMark
	// wholeHistory is the order of the newest watch held when the history as a whole last changed, zero when no such change waits.
	wholeHistory uint64
	// reaching counts the computations of reaches that run, and reached holds what they computed until a turn of the pump applies it.
	reaching int
	reached  []reachDone

	// reachGen counts the times the host said that what a connection observes changed, whether or not a watch was held then. A call that takes a watch reads it before it computes the
	// reach, and the registry compares it when it holds the watch.
	reachGen atomic.Uint64
	// grantGen fences all agent cursors and reservations on a change of the relay's graph grants, including when no watch is held.
	grantGen atomic.Uint64

	// What waits to be told to a window: the nudges of each owner (an outbox counts how many of its nudges are the end of a watch, so that an owner that does not hear is refused room
	// for what it lets go of, and no other owner is). senders counts the goroutines that tell them. Nothing waits for these goroutines but a test: a registry that is closed does not.
	outboxes map[string]*outbox
	senders  sync.WaitGroup

	// The timer is the pump's alone: the pump keeps at most one armed, for the nearest time something is due.
	timer   Timer
	armed   bool
	armedAt time.Time
}

func newRegistry(hub *Hub, clock Clock, nudge func(string, Nudge), state StateReader) *registry {
	if clock == nil {
		clock = systemClock{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &registry{
		hub: hub, clock: clock, probes: make(chan struct{}, MaxReachWorkers), nudge: nudge, readState: state, seed: maphash.MakeSeed(), manual: false,
		listening: atomic.Int64{}, stateWatches: atomic.Int64{}, turns: atomic.Uint64{},
		mu: sync.Mutex{}, closed: false, pumping: false, ctx: ctx, cancel: cancel, wg: sync.WaitGroup{}, workers: sync.WaitGroup{}, wake: make(chan struct{}, 1),
		tokens: make(map[string]*watch), held: make(map[invocation.Kind]int), liveSlots: 0, liveWindows: nil, liveWaiting: nil, liveReturned: nil, stateAdmitting: 0, owners: make(map[string]*ownerWatches),
		agents: make(map[string]*agentWatches), stopAgents: nil, retired: nil, entries: make(map[string]*entry), seq: 0,
		types: make(map[typeKey]*typeIndex), envs: make(map[graphhistory.Environment][]*entry), conns: make(map[access.Key]*connIndex), every: nil, stateAll: nil, linking: nil,
		linkers: atomic.Int64{}, joining: nil,
		marked: nil, linkPending: nil, dirty: nil, pending: nil, stateMarks: nil, wholeHistory: 0, reaching: 0, reached: nil, reachGen: atomic.Uint64{}, grantGen: atomic.Uint64{},
		outboxes: make(map[string]*outbox), senders: sync.WaitGroup{},
		timer: nil, armed: false, armedAt: time.Time{},
	}
}

// signal wakes the pump. It never waits.
func (r *registry) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// The inputs of the host that wake the registry.

// Upkeep is what the host tells the registry of watches of a hub for its own upkeep, and no caller's: that the history committed, that what a connection observes changed, that
// maintenance changed what a read returns, that what the host says of a connection changed, that a scope was retired, and that it is closing. It names no principal and reads
// nothing, so it is not part of the [Hub], whose every call names the principal it is made for (a test holds the hub's methods to it): it is a type of its own, as [Presence] is,
// returned by [New] with the hub, so that it is held by the caller that builds the hub, which hands it to what hooks the ingest and the sink, and by nothing that serves a window.
//
// The notification hooks are non-blocking: they take only the registry's lock, read nothing and wait for nothing. CompareState runs separately on the host's state feed.
type Upkeep struct{ registry *registry }

// Committed tells the registry that populations were committed, or that more populations were committed in some environments than a notice names: the seam's EventCommitted.
// Every entry whose reach holds one of them, or an environment of the overflow, is marked. It runs on a goroutine of the sink and under no lock of the host. The instant of the
// event stays here: it belongs to the history as a whole and is told to no caller.
func (u *Upkeep) Committed(event graphhistory.Event) {
	if u.registry.listening.Load() == 0 || event.Kind != graphhistory.EventCommitted {
		return
	}
	u.registry.committed(event.Populations, event.Overflow, event.At)
}

// ReachChanged tells the registry that what a connection observes changed: a source of it took a listing, or stopped, or the plan changed, or the person turned its recording on
// or off. Every entry that names the connection, and every expanded entry permitted to read it, has its reach computed again: the watches of an entry whose reach is another are told (a listing
// can commit while the connection observes nothing of it, and is told when the connection comes to observe it), and the watches of one whose reach is the same are told nothing,
// so that what happens to a connection that a watch cannot read moves nothing for it. The host calls it after the change. The call is counted whether or not a watch is held, so
// that a watch that is being taken while it is made is computed again (see newWatchFor).
func (u *Upkeep) ReachChanged(plugin, connection string) {
	u.registry.reachGen.Add(1)
	if u.registry.listening.Load() == 0 {
		return
	}
	u.registry.reachChanged(&access.Key{Plugin: plugin, Connection: connection}, "")
}

// AgentReachChanged retires a closed session's watches without notifying it. A change to the relay
// settings names no session: the registry rechecks the connection rules for every agent.
func (u *Upkeep) AgentReachChanged(session string) {
	if session == "" {
		u.registry.grantGen.Add(1)
	}
	if u.registry.listening.Load() != 0 {
		u.registry.reachChanged(nil, session)
	}
}

// LinksChanged tells the registry that what the host's live key index holds of a connection changed: keys of some kinds began or ended on its resources, or a list of one of its types
// ended or failed (state), so that what the index says of how far its links are known changed as well. It is the index's own change, which no commit of the history says: a resource that no
// history holds has its links from the index alone.
//
// It names the connection and the kinds, and nothing else: no value, no digest, no resource and no type, so that what the registry knows of a change is not what a read would tell, and
// nothing that a nudge could carry. A watch that follows links is told when it may read the connection (its reach lists it, as one that reads, is not observed now or has nothing recorded:
// the reach of this watch and no other's, which the boundary of the window that took it has narrowed) and when a rule that it follows joins one of the kinds: the strong rules of the
// relationships it names, and the weak ones too for a watch of a read that crosses them ([WatchChanges.Links]), and every one of them when only the state of a list changed. A watch that
// cannot read the connection is told nothing, not even by the time at which the change
// comes. It is called from the goroutine of the source that fed the index, after the index let go of its locks; it takes the rules in force, which the host holds ready, and the registry's
// lock, and waits for nothing.
func (u *Upkeep) LinksChanged(plugin, connection string, kinds []string, state bool) {
	if u.registry.linkers.Load() == 0 || (len(kinds) == 0 && !state) {
		return
	}
	u.registry.linksChanged(access.Key{Plugin: plugin, Connection: connection}, kinds, state)
}

// FindingsChanged invalidates only live graph watches that named this route.
// The registry receives no subject, check, count or severity. Use the live
// index's coalescing, boundary checks and outbox, even for a walk without links.
func (u *Upkeep) FindingsChanged(plugin, connection string) {
	r := u.registry
	if r.listening.Load() == 0 {
		return
	}
	key := access.Key{Plugin: plugin, Connection: connection}
	r.mu.Lock()
	woke := false
	if index := r.conns[key]; index != nil {
		for _, e := range index.entries {
			if e.followsFindings(key) && (e.suspended() || e.reads(key)) {
				woke = r.holdLinkLocked(e, linkMark{key: key, order: 0, liveOrder: r.seq}) || woke
			}
		}
	}
	r.mu.Unlock()
	if woke {
		r.signal()
	}
}

// Entries are partitioned by whether they follow findings, which only an
// authenticated host window is granted, and by owner. That is no detail of the
// runs a read is told. A weak-link walk watches whole named connections
// instead of a root. A scoped or typed feed cannot be invalidated by a
// connection-only mark: it might concern something outside that feed.
func (e *entry) followsFindings(key access.Key) bool {
	if !e.findings {
		return false
	}
	if root := e.changes.Root; root != nil {
		if rootKey(root) == key {
			return true
		}
		if !root.Links {
			return false
		}
	}
	return slices.ContainsFunc(e.changes.Connections, func(c WatchConnection) bool {
		return c.PluginID == key.Plugin && c.Connection == key.Connection && len(c.Types) == 0 && len(c.Scope) == 0
	})
}

// Maintained tells the registry that maintenance changed what a read returns with no write: history was expired, redacted or compacted, an environment was cleared, or the rules
// that join keys changed. Every watch whose reach holds what it touched is told to read again, with the cause.
func (u *Upkeep) Maintained(change Maintenance) {
	if u.registry.listening.Load() == 0 {
		return
	}
	u.registry.maintained(&change)
}

// StateChanged tells the registry that what the host says of the history of a connection changed: recording, the record, or both. The state watches of the connection are told,
// and so are the state watches of every connection that may read it.
func (u *Upkeep) StateChanged(plugin, connection string, state StateFlags) {
	if !u.StateWatched() || (!state.Recording && !state.Record) {
		return
	}
	u.registry.stateChanged(access.Key{Plugin: plugin, Connection: connection}, state)
}

// HistoryChanged tells the registry that what the host says of the history as a whole changed, as when it fails: every state watch is told that recording changed, whether or not the host
// observes the connection that it follows, or any. A watch that names a connection is told only while its window may read it.
func (u *Upkeep) HistoryChanged() {
	if !u.StateWatched() {
		return
	}
	r := u.registry
	r.mu.Lock()
	r.wholeHistory = r.seq
	r.mu.Unlock()
	r.signal()
}

// StateInterest says which connections the state watches follow, so that the host compares what it says of a connection only when a watch follows it.
type StateInterest struct {
	// All says that a watch follows the state of every connection.
	All bool
	// Connections are the connections that watches name, each once.
	Connections []WatchedConnection
}

// StateWatched says whether any watch follows state. It is one atomic load, so that every hook of the host may ask it.
func (u *Upkeep) StateWatched() bool { return u.registry.stateWatches.Load() > 0 }

// StateFollowed says whether a watch follows the state of the connection: one that names it, or one that follows every connection.
func (u *Upkeep) StateFollowed(plugin, connection string) bool {
	r := u.registry
	if r.stateWatches.Load() == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	index := r.conns[access.Key{Plugin: plugin, Connection: connection}]
	return len(r.stateAll) > 0 || (index != nil && len(index.state) > 0)
}

// StateInterest lists what the state watches follow.
func (u *Upkeep) StateInterest() StateInterest {
	r := u.registry
	if r.stateWatches.Load() == 0 {
		return StateInterest{All: false, Connections: nil}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	interest := StateInterest{All: len(r.stateAll) > 0, Connections: nil}
	for key, index := range r.conns {
		if len(index.state) > 0 {
			interest.Connections = append(interest.Connections, WatchedConnection{Plugin: key.Plugin, Connection: key.Connection})
		}
	}
	return interest
}

// permitsState applies the admitting window's own boundary again, including for a named watch. The host's
// rule and the boundary need no observation, catalog or history read. Neither is called under the registry lock.
func (r *registry) permitsState(ctx context.Context, target *stateTarget, key access.Key) bool {
	principal := target.admission.Principal()
	return r.hub.policy.Permits(principal, key) &&
		(principal.Kind() != invocation.KindWindow || target.admission.PermitsConnection(ctx, key.Plugin, key.Connection))
}

// CompareAdmissions closes the gap between a reservation's baseline and publication of the watch.
// Only the joining watches participate: opening a window cannot flush or delay a different window's changes.
func (u *Upkeep) CompareAdmissions() {
	r := u.registry
	var interest StateInterest
	r.mu.Lock()
	followers := make([]*watch, 0, len(r.joining))
	for w := range r.joining {
		target := w.state
		followers = append(followers, w)
		if target.global {
			interest.All = true
		} else {
			interest.Connections = append(interest.Connections, WatchedConnection{Plugin: target.key.Plugin, Connection: target.key.Connection})
		}
	}
	clear(r.joining)
	r.mu.Unlock()
	r.compareFollowers(followers, interest, nil)
}

// CompareState runs on the host's single state feed, with no ingest lock held. Take the audience before sampling:
// a watch that joins during the read has its own, possibly newer baseline and a comparison of its own due.
func (u *Upkeep) CompareState(interest StateInterest, deferred map[access.Key]struct{}) {
	r := u.registry
	r.mu.Lock()
	followers := slices.Clone(r.stateAll)
	for _, each := range interest.Connections {
		if index := r.conns[access.Key{Plugin: each.Plugin, Connection: each.Connection}]; index != nil {
			followers = append(followers, index.state...)
		}
	}
	r.mu.Unlock()
	r.compareFollowers(followers, interest, deferred)
}

func (r *registry) compareFollowers(followers []*watch, interest StateInterest, deferred map[access.Key]struct{}) {
	if len(followers) == 0 {
		return
	}
	snapshot := r.readState(interest, deferred)
	wake := false
	for _, w := range followers {
		var narrowed uint64
		if w.state.global && w.principal.Kind() == invocation.KindAgent {
			r.mu.Lock()
			narrowed = w.narrowed
			r.mu.Unlock()
		}
		bits := r.compareState(r.ctx, w.state, snapshot, interest.All, deferred)
		if bits == 0 {
			continue
		}
		r.mu.Lock()
		if w.live && w.narrowed == narrowed {
			r.stateLocked(w, bits)
			wake = true
		}
		r.mu.Unlock()
	}
	if wake {
		r.signal()
	}
}

// compareState advances only this watch's projection. A complete pass also notices connections that
// disappeared; an omitted or denied connection must never be mistaken for a visible removal.
func (r *registry) compareState(ctx context.Context, target *stateTarget, snapshot map[access.Key]StateProjection, complete bool, deferred map[access.Key]struct{}) flags {
	permits := func(key access.Key) bool { return r.permitsState(ctx, target, key) }
	if !target.global {
		view := snapshot[target.key]
		if view == nil || !permits(target.key) {
			return 0
		}
		next := view(false, permits)
		bits := target.one.changed(next)
		target.one = next
		return bits
	}

	var bits flags
	var empty StateDigest
	for key, view := range snapshot {
		if !permits(key) {
			delete(target.many, key)
			continue
		}
		next := view(true, permits)
		bits |= target.many[key].changed(next)
		if next == empty {
			delete(target.many, key)
		} else {
			target.many[key] = next
		}
	}
	if complete {
		for key, previous := range target.many {
			if _, waiting := deferred[key]; waiting || snapshot[key] != nil {
				continue
			}
			if permits(key) {
				bits |= previous.changed(empty)
			}
			delete(target.many, key)
		}
	}
	return bits
}

func (d StateDigest) changed(next StateDigest) flags {
	return StateFlags{Recording: d.Recording != next.Recording, Record: d.Record != next.Record}.bits()
}

// RetireOwner drops the owner's handle keys, lets go of every watch and keeps it from taking another. An owner is a holder (see [invocation.Principal.Holder]): a plugin generation, a window, or the
// session of an agent, whose watches are let go of whichever of its calls took them.
func (u *Upkeep) RetireOwner(owner string) { u.registry.retireOwner(owner) }

// Close ends the registry: its watches are let go of, its pump ends and nothing is told afterwards. A hub that is closed takes no watch. It does not wait for a nudge that is being told
// to a window: the goroutine that tells it ends when the emitter returns.
func (u *Upkeep) Close() { u.registry.close() }

// Batches are immutable while a reader is outside the lock. A later notice
// for the same environment must survive that reader acknowledging its batch.
type overflowBatch map[graphhistory.Environment]int64

func (w *watch) holdOverflow(environment graphhistory.Environment, at int64) {
	next := make(overflowBatch)
	if w.overflow != nil {
		maps.Copy(next, *w.overflow)
		if prior, ok := next[environment]; ok {
			if prior == 0 || at == 0 {
				at = 0
			} else {
				at = max(at, prior)
			}
		}
	}
	next[environment] = at
	w.overflow = &next
}

// committed marks the entries that a notice of the sink concerns.
func (r *registry) committed(populations []graphhistory.Population, overflow []graphhistory.Environment, at graphhistory.Instant) {
	if len(populations) > graphhistory.MaxAllow {
		// The seam says at most MaxAllow: a notice with more is read as the overflow of the environments it names.
		overflow = append(slices.Clone(overflow), graphhistory.EnvironmentsOf(populations)...)
		populations = nil
	}
	instant, _ := at.Micros()
	r.mu.Lock()
	woke := false
	for _, population := range populations {
		woke = r.reachingLocked(population, instant, 0) || woke
	}
	for _, environment := range overflow {
		for _, e := range r.envs[environment] {
			reset := ResetOverflow.bit()
			if e.principal.Kind() == invocation.KindAgent || e.principal.Kind() == invocation.KindPlugin {
				for _, w := range e.watches {
					w.holdOverflow(environment, instant)
				}
				reset = 0
			}
			woke = r.noticeLocked(e, graphhistory.Population{Environment: environment, Type: "", Scope: ""}, reset) || woke
		}
	}
	r.mu.Unlock()
	if woke {
		r.signal()
	}
}

// reachingLocked marks the entries whose reach holds the population, and adds a reset to the watches of the entries when the notice is one of maintenance. An entry that holds the
// Settled of a read that was made after the instant of the notice has nothing to learn from it: the read holds every change stamped at or before that Settled.
func (r *registry) reachingLocked(population graphhistory.Population, at int64, reset resets) bool {
	index := r.types[typeKey{environment: population.Environment, typ: population.Type}]
	if index == nil {
		return false
	}
	woke := false
	visit := func(e *entry) {
		if at != 0 && e.peekedAt >= at {
			return
		}
		woke = r.noticeLocked(e, population, reset) || woke
	}
	for _, e := range index.every {
		visit(e)
	}
	if population.Scope == "" {
		for _, entries := range index.scoped {
			for _, e := range entries {
				visit(e)
			}
		}
		return woke
	}
	for _, e := range index.scoped[population.Scope] {
		visit(e)
	}
	return woke
}

// markEnvironmentLocked marks the entries whose reach holds something of the environment.
func (r *registry) markEnvironmentLocked(environment graphhistory.Environment, reset resets) bool {
	woke := false
	for _, e := range r.envs[environment] {
		woke = r.noticeLocked(e, graphhistory.Population{Environment: environment, Type: "", Scope: ""}, reset) || woke
	}
	return woke
}

// noticeLocked defers notices from a suspended index, merging repeats. As with the sink, once a batch is
// full it holds only an overflow for each further environment, bounded by the environments in the old reach.
func (r *registry) noticeLocked(e *entry, population graphhistory.Population, reset resets) bool {
	if !e.suspended() {
		return r.markLocked(e, reset)
	}
	if e.deferred == nil {
		e.deferred = make(map[graphhistory.Population]resets)
	}
	if _, seen := e.deferred[population]; !seen && len(e.deferred) >= MaxAllow && population.Type != "" {
		population.Type, population.Scope = "", ""
		reset |= ResetOverflow.bit()
	}
	e.deferred[population] |= reset
	return false
}

// markLocked marks an entry to be produced, and puts the reset on its watches. It says whether the entry was not marked before: the pump is woken for it, and never for an entry that
// is marked already, which waits for its interval or for the pump.
func (r *registry) markLocked(e *entry, reset resets) bool {
	e.committed = (e.marked && e.committed) || reset == 0 || reset&ResetOverflow.bit() != 0
	if reset != 0 {
		for _, w := range e.watches {
			w.resets |= reset
		}
	}
	if e.principal.Kind() == invocation.KindAgent || e.principal.Kind() == invocation.KindPlugin {
		// A tentative wake must not spend the notification interval: doing
		// so would delay a visible commit immediately following a hidden one.
		notify := false
		for _, w := range e.watches {
			if !w.notify && w.waiters > 0 {
				r.wakeLocked(w)
			}
			notify = notify || w.notify
		}
		if !notify {
			return false
		}
	}
	if e.marked {
		return false
	}
	e.marked = true
	r.marked = append(r.marked, e)
	return true
}

// Both live indexes share one mark per connection. Keep separate arrival
// orders so a joining watch hears neither kind of change retroactively.
type linkMark struct {
	key              access.Key
	order, liveOrder uint64
}

type liveKey struct {
	key   access.Key
	cause resets
}

type linkBatch struct{ keys []liveKey }

// linksChanged runs on the source goroutine. Only the pump can publish a reset, after the interval
// and the owner's boundary checks. A named target being gained can have no recorded population at all.
func (r *registry) linksChanged(key access.Key, kinds []string, state bool) {
	if r.hub.links == nil {
		return
	}
	rules := r.hub.links.Rules()
	r.mu.Lock()
	woke := false
	for _, e := range r.linking {
		if !e.reads(key) && (!e.suspended() || !e.names(key)) {
			continue
		}
		var relationships []string
		if root := e.changes.Root; root != nil {
			relationships = root.Relationships
		}
		if followsKinds(rules, e.changes.Links, relationships, kinds, state) {
			woke = r.holdLinkLocked(e, linkMark{key: key, order: r.seq, liveOrder: 0}) || woke
		}
	}
	r.mu.Unlock()
	if woke {
		r.signal()
	}
}

func (e *entry) names(key access.Key) bool {
	return slices.ContainsFunc(e.targets, func(t invocation.Target) bool {
		return t.Provider == key.Plugin && t.Connection == key.Connection
	})
}

func (r *registry) holdLinkLocked(e *entry, mark linkMark) bool {
	for i := range e.linkMarks {
		if held := &e.linkMarks[i]; held.key == mark.key {
			held.order = max(held.order, mark.order)
			held.liveOrder = max(held.liveOrder, mark.liveOrder)
			return false
		}
	}
	if len(e.linkMarks) == 0 {
		r.linkPending = append(r.linkPending, e)
	}
	e.linkMarks = append(e.linkMarks, mark)
	return len(e.linkMarks) == 1
}

func (e *entry) reads(key access.Key) bool { return readsConnection(e.reach, key) }

// Live-only connections are absent from the population signature. Keep checking their actual reach.
func readsConnection(reach access.Reach, key access.Key) bool {
	for _, connection := range reach.Connections() {
		if connection.Key == key {
			return readsReason(connection.Reason)
		}
	}
	return false
}

// readsReason says whether a connection that a reach lists is one the caller may read as far as keys go: it is open and not refused by the rules or the boundary, and the call was not cut
// before it. The history of what it observes may not be read just now, or hold nothing: the keys of its live types are read from the index.
func readsReason(reason access.Reason) bool {
	return reason == access.Reads || reason == access.NotObserved || reason == access.NeverRecorded
}

// followsKinds says whether a watch that follows the links of a mode, over the relationships it names, crosses a rule over one of the kinds, or, for a change of how far a list is known,
// any rule: with no rule in force, or none that the watch follows, a read follows no link, and a change of the index is nothing to it.
func followsKinds(rules []graphhistory.KeyLinkRule, mode LinkMode, relationships, kinds []string, state bool) bool {
	for i := range rules {
		rule := &rules[i]
		if !followed(rule, mode, relationships) {
			continue
		}
		if state || slices.Contains(kinds, rule.Kind) || (rule.Join == graphhistory.JoinPair && slices.Contains(kinds, rule.With)) ||
			(rule.Join == graphhistory.JoinHolders && slices.ContainsFunc(rule.Agree, func(kind string) bool { return slices.Contains(kinds, kind) })) {
			return true
		}
	}
	return false
}

// A nil connection is a change of the relay's policy, not a change in what a source observes.
func (r *registry) reachChanged(key *access.Key, session string) {
	r.mu.Lock()
	var woke bool
	if key == nil {
		woke = r.agentChangedLocked(session)
	} else {
		woke = r.connectionChangedLocked(*key)
	}
	r.mu.Unlock()
	if woke {
		r.signal()
	}
}

func (r *registry) connectionChangedLocked(key access.Key) bool {
	woke := false
	if index := r.conns[key]; index != nil {
		for _, e := range index.entries {
			woke = r.dirtyLocked(e) || woke
		}
	}
	for _, e := range r.every {
		if !r.hub.policy.Permits(e.principal, key) || slices.ContainsFunc(e.reach.Connections(), func(c access.Connection) bool {
			return c.Key == key && c.Reason == access.NotPermitted
		}) {
			continue
		}
		woke = r.dirtyLocked(e) || woke
	}
	return woke
}

// Do not use the connection-change filter here: the connection that just became forbidden
// is precisely the one whose old index must stop producing. A lost root ends a watch.
// A list or an expanded watch can keep other connections, and gain new ones. Suspend its index until
// the usual reach worker has intersected provisional commit and maintenance marks with the new reach.
func (r *registry) agentChangedLocked(ended string) bool {
	if len(r.agents) == 0 {
		return false
	}
	if ended != "" {
		r.endSessionLocked(ended)
		return false
	}
	for _, w := range r.tokens {
		if w.state != nil && w.principal.Kind() == invocation.KindAgent {
			r.refreshAgentStateLocked(w)
		}
	}
	woke := false
	for _, e := range r.entries {
		if e.principal.Kind() == invocation.KindAgent {
			woke = r.refreshAgentEntryLocked(e) || woke
		}
	}
	return woke
}

func (r *registry) endSessionLocked(ended string) {
	session := r.agents[ended]
	if session == nil {
		return
	}
	session.ended = true
	if held := r.owners[ended]; held != nil {
		for _, w := range slices.Clone(held.watches) {
			if w.principal.Kind() == invocation.KindAgent {
				r.endLocked(w, "")
			}
		}
	}
}

func (r *registry) refreshAgentStateLocked(w *watch) {
	if !w.state.global {
		if !r.hub.policy.Permits(w.principal, w.state.key) {
			r.endLocked(w, "")
		}
		return
	}
	// An aggregate flag has no origin with which to check a narrower policy.
	w.narrowed++
	w.unread, w.nudge = 0, w.nudge&^flagsState
	r.forgetLocked(w)
}

func (r *registry) refreshAgentEntryLocked(e *entry) bool {
	allowed, lost := false, false
	for _, connection := range e.reach.Connections() {
		if r.hub.policy.Permits(e.principal, connection.Key) {
			allowed = true
		} else if connection.Reason == access.Reads {
			lost = true
		}
	}
	// A neighbourhood is one request, not a list of independent feeds.
	// Losing one of its routes also invalidates any pending cause on the root.
	if !allowed || e.changes.Root != nil && (lost || !r.hub.policy.Permits(e.principal, rootKey(e.changes.Root))) {
		r.endEntryLocked(e, "")
		return false
	}
	if lost {
		for _, w := range e.watches {
			w.narrowed++
			w.resets, w.nudge, w.overflow = 0, w.nudge&^flagData, nil
			r.forgetLocked(w)
		}
	}
	return r.dirtyLocked(e)
}

// dirtyLocked supersedes even an answer awaiting application. A change may refresh a partial reach
// immediately (each failed connection keeps its own delay), but cannot bypass a failed walk's backoff.
func (r *registry) dirtyLocked(e *entry) bool {
	partial := e.dirty && !e.suspended() && e.backoff == 0
	e.generation++
	if partial {
		e.retryAt = time.Time{}
	}
	if e.dirty {
		return partial
	}
	e.dirty = true
	r.dirty = append(r.dirty, e)
	return true
}

// retryPartialLocked shares the pump's timer without suspending the healthy connections.
func (r *registry) retryPartialLocked(e *entry) bool {
	if at := e.reach.RetryAt(); !at.IsZero() {
		e.retryAt, e.dirty = at, true
		r.dirty = append(r.dirty, e)
		return true
	}
	return false
}

func (r *registry) maintained(change *Maintenance) {
	reset := change.Kind.cause().bit()
	r.mu.Lock()
	woke := false
	if len(change.Populations) == 0 && len(change.Environments) == 0 {
		for _, e := range r.entries {
			if e.principal.Kind() == invocation.KindPlugin {
				// A global retention pass is not evidence that this cursor expired.
				// Wake a parked reader to check its own coverage and clearing epoch.
				if len(e.reach.Allow()) != 0 && change.Kind != MaintenanceRules {
					for _, w := range e.watches {
						r.wakeLocked(w)
					}
				}
				continue
			}
			woke = r.markLocked(e, reset) || woke
		}
	}
	for _, population := range change.Populations {
		woke = r.reachingLocked(population, 0, reset) || woke
	}
	for _, environment := range change.Environments {
		woke = r.markEnvironmentLocked(environment, reset) || woke
	}
	r.mu.Unlock()
	if woke {
		r.signal()
	}
}

// A discrete event (such as the first write) is for watches already held when it arrived.
// Keep a separate cutoff for each flag: a watch can join between two events in the same batch.
type stateMark struct {
	recording, record uint64
}

func (r *registry) stateChanged(key access.Key, state StateFlags) {
	r.mu.Lock()
	index := r.conns[key]
	woke := false
	if (index != nil && len(index.state) > 0) || len(r.stateAll) > 0 {
		woke = len(r.stateMarks) == 0
		if r.stateMarks == nil {
			r.stateMarks = make(map[access.Key]stateMark)
		}
		mark := r.stateMarks[key]
		if state.Recording {
			mark.recording = r.seq
		}
		if state.Record {
			mark.record = r.seq
		}
		r.stateMarks[key] = mark
	}
	r.mu.Unlock()
	if woke {
		r.signal()
	}
}

// The wake index.

// signatureOf is a number that says what a reach holds: the sum of a keyed hash of each population, which is the same for the same populations in any order, and which the
// seed of the registry makes a number that nobody can make two reaches alike by.
func (r *registry) signatureOf(allow []graphhistory.Population) uint64 {
	var hash maphash.Hash
	hash.SetSeed(r.seed)
	var sum uint64
	for i := range allow {
		hash.Reset()
		_, _ = hash.WriteString(string(allow[i].Environment))
		_ = hash.WriteByte(0)
		_, _ = hash.WriteString(allow[i].Type)
		_ = hash.WriteByte(0)
		_, _ = hash.WriteString(allow[i].Scope)
		sum += hash.Sum64()
	}
	return sum + uint64(len(allow))
}

// indexLocked holds the entry by the populations and the environments of its reach.
func (r *registry) indexLocked(e *entry) {
	for _, population := range e.reach.Allow() {
		key := typeKey{environment: population.Environment, typ: population.Type}
		index := r.types[key]
		if index == nil {
			index = &typeIndex{every: nil, scoped: nil}
			r.types[key] = index
		}
		if population.Scope == "" {
			index.every = append(index.every, e)
		} else {
			if index.scoped == nil {
				index.scoped = make(map[string][]*entry)
			}
			index.scoped[population.Scope] = append(index.scoped[population.Scope], e)
		}
		if !slices.Contains(r.envs[population.Environment], e) {
			r.envs[population.Environment] = append(r.envs[population.Environment], e)
		}
	}
}

// unindexLocked lets go of the entry by the populations and the environments of the reach it was held by.
func (r *registry) unindexLocked(e *entry, allow []graphhistory.Population) {
	for _, population := range allow {
		key := typeKey{environment: population.Environment, typ: population.Type}
		if index := r.types[key]; index != nil {
			if population.Scope == "" {
				index.every = without(index.every, e)
			} else if entries := without(index.scoped[population.Scope], e); len(entries) > 0 {
				index.scoped[population.Scope] = entries
			} else {
				delete(index.scoped, population.Scope)
			}
			if len(index.every) == 0 && len(index.scoped) == 0 {
				delete(r.types, key)
			}
		}
		if entries := without(r.envs[population.Environment], e); len(entries) > 0 {
			r.envs[population.Environment] = entries
		} else {
			delete(r.envs, population.Environment)
		}
	}
}

// without takes the first of an item out of a list that does not hold it twice, in no order, and keeps no memory for it.
func without[T comparable](list []T, item T) []T {
	i := slices.Index(list, item)
	if i < 0 {
		return list
	}
	last := len(list) - 1
	list[i] = list[last]
	var none T
	list[last] = none
	return list[:last]
}

// reindexLocked holds the entry by a reach that was computed again, and says whether it is another: the same reach costs nothing. The entry keeps no baseline of a read that was made
// for another reach.
func (r *registry) reindexLocked(e *entry, reach access.Reach, signature uint64) bool {
	if signature == e.signature {
		e.reach = reach
		return false
	}
	r.unindexLocked(e, e.reach.Allow())
	e.reach, e.signature = reach, signature
	r.indexLocked(e)
	e.peeked, e.peekedAt = "", 0
	e.root, e.rooted = e.resolveRoot(&reach)
	return true
}

// resolveRoot names the root of a watch of a neighbourhood in the history's terms, through the reach.
func (e *entry) resolveRoot(reach *access.Reach) (graphhistory.Ref, bool) {
	root := e.changes.Root
	if root == nil || root.Target.Reference == nil {
		return graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, false
	}
	ref, why := reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
	return ref, why == access.Reads
}

// Taking and letting go of watches.

// newWatchFor holds the reservation and what the call works out before it takes a watch.
type newWatchFor struct {
	principal invocation.Principal
	request   *WatchRequest
	state     *stateTarget
	detail    Detail
	reach     access.Reach
	admission *invocation.Request
	linking   bool
	// findings is what the request asked of findings, for a caller that may be told them.
	findings bool
	// base is the signature of the reach that the watch is held against: the one the call computed, or the one of the cursor that it continues. gen is what the registry counted of the
	// changes of what connections observe (see reachGen) when the call began to compute the reach, which the registry compares when it holds the watch: if the host said that a
	// connection changed meanwhile, the reach may be from before the change, and no input of the host reaches an entry that was not held then.
	base uint64
	gen  uint64
	// agentGen fences a reservation whose session or permissions changed while a source was being asked.
	agentGen uint64
	// start is where a watch that continues a cursor begins, and cleared what the history said of its clearing at the time of the call.
	start   graphhistory.Instant
	cleared graphhistory.Instant
	// resumed says that the watch continues one that ended: it is told at once.
	resumed bool
	// swap borrows an existing place rather than charging another against a full owner or kind.
	swap bool
}

// reserve takes the owner's place and one of its kind's budget before the call asks a source anything.
// Count the call before comparing reachGen so a concurrent change cannot miss the first watch.
func (r *registry) reserve(n *newWatchFor) error {
	r.listening.Add(1)
	r.mu.Lock()
	err := r.reserveLocked(n)
	r.mu.Unlock()
	if err != nil {
		r.listening.Add(-1)
	}
	return err
}

func (r *registry) reserveLocked(n *newWatchFor) error {
	owner, kind := n.principal.Holder(), n.principal.Kind()
	if err := r.admissionErrorLocked(owner); err != nil {
		return err
	}
	if kind == invocation.KindAgent && !r.agentCurrentLocked(owner) {
		return historyForbidden()
	}
	held := r.owners[owner]
	if n.request.Changes == nil && (r.stateAdmitting >= MaxStateAdmissions || (held != nil && held.stateAdmitting >= MaxStateAdmissionsOwner)) {
		return watchLimit()
	}
	if kind == invocation.KindAgent && (r.held[kind] >= WatchBudget(kind) || r.ownedLocked(owner) >= WatchLimit(kind)) {
		// A session that holds as many watches as it may lets go of none of them for another: no page load of an agent replaces another's.
		return watchLimit()
	}
	n.swap = r.ownedLocked(owner) >= WatchLimit(kind) || r.held[kind] >= WatchBudget(kind)
	if n.swap {
		// At most one admission can borrow a place from a load that is still live.
		if held == nil || held.admitting != 0 {
			return watchLimit()
		}
		if _, _, err := r.roomLocked(n, held); err != nil {
			return err
		}
	} else {
		r.held[kind]++
	}
	if held == nil {
		held = &ownerWatches{watches: nil, admitting: 0, stateAdmitting: 0, retired: false}
		r.owners[owner] = held
	}
	if kind == invocation.KindAgent {
		if r.agents[owner] == nil {
			r.agents[owner] = new(agentWatches)
		}
		n.agentGen = r.grantGen.Load()
	}
	if n.request.Changes == nil {
		r.stateAdmitting++
		held.stateAdmitting++
	}
	held.admitting++
	return nil
}

// agentCurrentLocked also covers the interval before the relay's notification arrives, including state watches that name no connection.
func (r *registry) agentCurrentLocked(session string) bool {
	if r.hub.policy.AgentCurrent(session) {
		return true
	}
	r.endSessionLocked(session)
	return false
}

func (r *registry) currentLocked(w *watch) bool {
	return w.live && (w.principal.Kind() != invocation.KindAgent || r.agentCurrentLocked(w.owner))
}

func (r *registry) admissionErrorLocked(owner string) error {
	if r.closed {
		return resourcev2.NewError("UNAVAILABLE", "Graph watches are closed.")
	}
	if held := r.owners[owner]; (held != nil && held.retired) || slices.Contains(r.retired, owner) {
		return resourcev2.NewError("NOT_FOUND", "Graph watch owner retired.")
	}
	return nil
}

// finishAdmission exchanges a reservation for a live watch, or gives it back on every refusal.
func (r *registry) finishAdmission(n *newWatchFor, err error) (*watch, error) {
	owner := n.principal.Holder()
	r.mu.Lock()
	held := r.owners[owner]
	if n.principal.Kind() == invocation.KindAgent && (r.agents[owner].ended || r.grantGen.Load() != n.agentGen || !r.agentCurrentLocked(owner)) {
		err = historyForbidden()
	}
	if err == nil {
		err = r.admissionErrorLocked(owner)
	}
	if err == nil {
		var victim string
		var cause EndCause
		victim, cause, err = r.roomLocked(n, held)
		if err == nil && (victim != "" || cause == EndRoom) {
			r.releaseLoadLocked(owner, victim, cause)
		}
	}
	held.admitting--
	if n.request.Changes == nil {
		r.stateAdmitting--
		held.stateAdmitting--
	}
	if err != nil {
		r.listening.Add(-1)
		if len(held.watches) == 0 && held.admitting == 0 {
			delete(r.owners, owner)
		}
		if !n.swap {
			r.releasePlaceLocked(n.principal)
		}
		r.mu.Unlock()
		return nil, err
	}
	if n.swap {
		r.held[n.principal.Kind()]++
	}
	w, wake := r.takeLocked(n, held)
	r.mu.Unlock()
	if wake {
		r.signal()
	}
	return w, nil
}

// started records where a watch that gave no cursor begins, which the call that took it asked the history after the watch was held: a call that the registry refuses costs the
// history no read, and a commit that comes while the history is asked is told to the watch. The entry that the watch made reads after that instant, when it has read nothing yet.
func (r *registry) started(w *watch, start graphhistory.Instant) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if w.principal.Kind() == invocation.KindAgent && (!r.currentLocked(w) || w.narrowed != 0) {
		r.endLocked(w, "")
		return false
	}
	w.start = start
	if e := w.entry; e != nil && e.live && e.signature == w.base && e.peeked == "" {
		e.peeked = start
		e.peekedAt, _ = start.Micros()
	}
	return true
}

// abandon lets go of a watch whose call failed after the watch was held: its caller was never given the token.
func (r *registry) abandon(w *watch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.endLocked(w, "")
}

func (r *registry) takeLocked(n *newWatchFor, held *ownerWatches) (*watch, bool) {
	owner, request := n.principal.Holder(), n.request
	r.seq++
	w := &watch{
		token: uuid.NewString(), principal: n.principal, owner: owner, load: request.Load, notify: request.Notify, detail: n.detail, entry: nil, state: n.state, start: n.start, base: n.base,
		live: true, narrowed: 0, order: r.seq, seen: r.seq, nudge: 0, queued: false, unread: 0, resets: 0, overflow: nil, links: nil, telling: nil, ticks: nil, tickSeq: 0,
		last: time.Time{}, lastReach: n.base, waiters: 0, wake: nil,
		cleared: n.cleared, health: 0,
	}
	r.tokens[w.token] = w
	held.watches = append(held.watches, w)
	r.heardFromLocked(owner, request.Load)
	wake := false
	if request.Changes != nil {
		w.entry, wake = r.entryForLocked(n, w)
	}
	if w.state != nil {
		r.addStateLocked(w)
	}
	if n.resumed && w.interested() {
		w.nudge |= flagData
		r.queueLocked(w)
		wake = true
	}
	r.ensureRunningLocked()
	return w, wake
}

// entryForLocked finds the entry that the watch shares, or makes it, and puts the watch in it. It says whether the pump has something to do for the watch: a reach to compute, or a
// nudge to tell.
func (r *registry) entryForLocked(n *newWatchFor, w *watch) (*entry, bool) {
	key := n.request.Changes.key(reachKeyOf(n.principal), n.detail, n.findings)
	if n.admission != nil {
		// A window's boundary can distinguish owners even when their access rules are identical.
		key += n.principal.Owner()
		if n.linking {
			key += ":links"
		}
	}
	e := r.entries[key]
	wake := false
	if e == nil {
		changes := cloneChanges(n.request.Changes)
		e = &entry{
			key: key, changes: changes, targets: changes.targets(), admission: n.admission,
			linking: n.linking && (changes.Root == nil || changes.Root.Links), findings: n.findings,
			live: true, principal: n.principal, watches: nil, reach: n.reach, signature: r.signatureOf(n.reach.Allow()),
			root: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, rooted: false, marked: false, dirty: false, computing: false, committed: false, last: time.Time{},
			deferred: nil, linkMarks: nil, lastLinks: time.Time{}, generation: 0, resolved: 0, applied: 0, retryAt: time.Time{}, backoff: 0, peeked: n.start, peekedAt: 0, failing: false,
			ticks: nil,
		}
		// Links and ticks have the same caller boundary, but a root can opt out of links without opting out of ticks.
		if n.linking && r.hub.ticks != nil {
			e.ticks = new(liveSources)
		}
		e.root, e.rooted = e.resolveRoot(&n.reach)
		e.peekedAt, _ = e.peeked.Micros()
		r.entries[key] = e
		r.indexLocked(e)
		r.indexConnectionsLocked(e)
		if e.linking {
			r.linking = append(r.linking, e)
			r.linkers.Add(1)
		}
		// The entry is held by the reach the call computed. If the host said that a connection changed since the call began, that reach may be from before it, and nothing else would
		// compute it again: it is computed now, and the watches are told if it is another.
		if n.gen != r.reachGen.Load() {
			wake = r.dirtyLocked(e)
		} else {
			wake = r.retryPartialLocked(e)
		}
	}
	e.watches = append(e.watches, w)
	if !e.suspended() && w.base != e.signature && w.interested() {
		// The watch is held against a reach that is not the one its entry holds: the reach changed since its caller computed it, or since the cursor it continues was made. Its next
		// read says so, and it is told to read.
		w.nudge |= flagData
		r.queueLocked(w)
		wake = true
	}
	return e, wake
}

// indexConnectionsLocked holds the entry by the connections that it names, once each, and by none for an entry that names none.
func (r *registry) indexConnectionsLocked(e *entry) {
	if len(e.targets) == 0 {
		r.every = append(r.every, e)
		return
	}
	var done []access.Key
	for i := range e.targets {
		key := access.Key{Plugin: e.targets[i].Provider, Connection: e.targets[i].Connection}
		if slices.Contains(done, key) {
			continue
		}
		done = append(done, key)
		index := r.conns[key]
		if index == nil {
			index = &connIndex{entries: nil, state: nil}
			r.conns[key] = index
		}
		index.entries = append(index.entries, e)
	}
}

func (r *registry) addStateLocked(w *watch) {
	if r.readState != nil {
		if r.joining == nil {
			r.joining = make(map[*watch]struct{})
		}
		r.joining[w] = struct{}{}
	}
	r.stateWatches.Add(1)
	if w.state.global {
		r.stateAll = append(r.stateAll, w)
		return
	}
	key := w.state.key
	index := r.conns[key]
	if index == nil {
		index = &connIndex{entries: nil, state: nil}
		r.conns[key] = index
	}
	index.state = append(index.state, w)
}

// cloneChanges copies what a request follows, so that the registry holds nothing the caller may change.
func cloneChanges(changes *WatchChanges) WatchChanges {
	clone := WatchChanges{Connections: make([]WatchConnection, len(changes.Connections)), Root: nil, Links: changes.Links, Recorded: changes.Recorded}
	for i := range changes.Connections {
		clone.Connections[i] = WatchConnection{
			PluginID: changes.Connections[i].PluginID, Connection: changes.Connections[i].Connection, Types: slices.Clone(changes.Connections[i].Types),
			Scope: cloneWatchScope(changes.Connections[i].Scope),
		}
	}
	if root := changes.Root; root != nil {
		target := root.Target
		if target.Reference != nil {
			reference := *target.Reference
			reference.Address.Scope = slices.Clone(reference.Address.Scope)
			if reference.Incarnation != nil {
				incarnation := *reference.Incarnation
				reference.Incarnation = &incarnation
			}
			target.Reference = &reference
		}
		clone.Root = &WatchRoot{Target: target, Up: root.Up, Down: root.Down, Relationships: slices.Clone(root.Relationships), Links: root.Links}
	}
	return clone
}

// ownedLocked counts the watches and reservations of an owner.
func (r *registry) ownedLocked(owner string) int {
	if held := r.owners[owner]; held != nil {
		return len(held.watches) + held.admitting
	}
	return 0
}

// roomLocked checks where a watch can fit without ending anything. Check again at admission:
// while the reach was computed a load might have left or been heard from.
func (r *registry) roomLocked(n *newWatchFor, held *ownerWatches) (string, EndCause, error) {
	owner, kind := n.principal.Holder(), n.principal.Kind()
	request := n.request
	if replaces := request.Replaces; replaces != "" && replaces != request.Load &&
		slices.ContainsFunc(held.watches, func(w *watch) bool { return w.load == replaces }) {
		return replaces, "", nil
	}
	if len(held.watches) >= WatchLimit(kind) {
		victim, found := r.leastHeardLoadLocked(owner, request.Load)
		if !found || r.endedWaitingLocked(owner)+r.loadSizeLocked(owner, victim) > maxEndedPending {
			return "", "", watchLimit()
		}
		return victim, EndRoom, nil
	}
	if n.swap && r.held[kind] >= WatchBudget(kind) {
		return "", "", watchLimit()
	}
	return "", "", nil
}

// leastHeardLoadLocked picks the page load of the owner to let go of for the asking one: of the loads whose watches are all older than the asker's, the one that was heard from
// longest ago, and of those the one whose newest watch is the oldest. A page that has been gone without saying so has made no call since it went; one that is there has asked or
// let go of something more lately than that, unless it has been idle, in which case it asks again when it is told. Nothing is asked of a page to prove that it is there: a call
// that reads carries no page load, and a keep-alive would be a poll.
func (r *registry) leastHeardLoadLocked(owner, asking string) (string, bool) {
	type heardLoad struct{ newest, heard uint64 }
	others := make(map[string]heardLoad)
	askerOldest := r.seq + 1
	if held := r.owners[owner]; held != nil {
		for _, w := range held.watches {
			if w.load == asking {
				askerOldest = min(askerOldest, w.order)
				continue
			}
			other := others[w.load]
			others[w.load] = heardLoad{newest: max(other.newest, w.order), heard: max(other.heard, w.seen)}
		}
	}
	candidates := make([]string, 0, len(others))
	for name, other := range others {
		if other.newest < askerOldest {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}
	return slices.MinFunc(candidates, func(a, b string) int {
		return cmp.Or(cmp.Compare(others[a].heard, others[b].heard), cmp.Compare(others[a].newest, others[b].newest), cmp.Compare(a, b))
	}), true
}

// loadSizeLocked counts the watches of a page load that are told when they are let go of.
func (r *registry) loadSizeLocked(owner, load string) int {
	size := 0
	if held := r.owners[owner]; held != nil {
		for _, w := range held.watches {
			if w.load == load && w.notify {
				size++
			}
		}
	}
	return size
}

// heardFromLocked records that a page load was heard from now. Whoever holds the lock calls it after counting the call in seq.
func (r *registry) heardFromLocked(owner, load string) {
	if held := r.owners[owner]; held != nil {
		for _, w := range held.watches {
			if w.load == load {
				w.seen = r.seq
			}
		}
	}
}

// releaseLoadLocked lets go of every watch the owner took in a page load, and tells the pages that hold them why when it says a cause.
func (r *registry) releaseLoadLocked(owner, load string, cause EndCause) {
	held := r.owners[owner]
	if held == nil {
		return
	}
	for _, w := range slices.Clone(held.watches) {
		if w.load == load {
			r.endLocked(w, cause)
		}
	}
}

func (r *registry) endEntryLocked(e *entry, cause EndCause) {
	for len(e.watches) > 0 {
		r.endLocked(e.watches[len(e.watches)-1], cause)
	}
}

// endLocked lets go of a watch, once, and tells its page that it did when a cause is given and the watch is told of things.
func (r *registry) endLocked(w *watch, cause EndCause) {
	if !w.live {
		return
	}
	r.removeLocked(w)
	if cause != "" && w.notify && r.endedWaitingLocked(w.owner) < maxEndedPending {
		r.tellLocked(w, Nudge{Token: w.token, Data: false, Recording: false, Record: false, Ended: cause}, nil, false)
	}
}

// removeLocked takes a watch out of the registry, and its entry when it was the last to follow it.
func (r *registry) removeLocked(w *watch) {
	w.live = false
	delete(r.tokens, w.token)
	if held := r.owners[w.owner]; held != nil {
		held.watches = without(held.watches, w)
		if len(held.watches) == 0 && held.admitting == 0 {
			delete(r.owners, w.owner)
		}
	}
	if e := w.entry; e != nil {
		e.watches = without(e.watches, w)
		switch {
		case len(e.watches) == 0:
			r.dropEntryLocked(e)
		case e.principal == w.principal:
			e.principal = e.watches[0].principal
		}
	}
	if w.state != nil {
		r.removeStateLocked(w)
	}
	r.releasePlaceLocked(w.principal)
	r.listening.Add(-1)
	r.wakeLocked(w)
	r.forgetLocked(w)
}

func (r *registry) releasePlaceLocked(principal invocation.Principal) {
	r.held[principal.Kind()]--
	if principal.Kind() == invocation.KindAgent {
		r.releaseAgentLocked(principal.Holder())
	}
}

// releaseAgentLocked forgets what the registry keeps of a session once it holds nothing: no watch, no reservation and no wait. A waiter can outlive its watch until Next observes the wake and
// returns, so the wait holds the record that its call gives back.
func (r *registry) releaseAgentLocked(holder string) {
	if session := r.agents[holder]; session != nil && session.waits == 0 && r.owners[holder] == nil {
		delete(r.agents, holder)
	}
}

// forgetLocked takes the nudge that waits for a watch out of the queue of its owner: a watch that is gone is told nothing but its end, so that what an owner has waiting is bounded by
// the watches it holds, however fast it takes and lets go of them while its emitter does not hear.
func (r *registry) forgetLocked(w *watch) {
	box := r.outboxes[w.owner]
	if box == nil || r.closed {
		return
	}
	if queued, found := box.nudges[w.token]; found && queued.Ended == "" {
		delete(box.nudges, w.token)
		box.tokens = slices.DeleteFunc(box.tokens, func(token string) bool { return token == w.token })
	}
}

// wakeLocked wakes every call of Next that waits for the watch, by closing the channel that they wait on: the next call that waits makes another.
func (r *registry) wakeLocked(w *watch) {
	if w.wake != nil {
		close(w.wake)
		w.wake = nil
	}
}

func (r *registry) removeStateLocked(w *watch) {
	delete(r.joining, w)
	r.stateWatches.Add(-1)
	if w.state.global {
		r.stateAll = without(r.stateAll, w)
		return
	}
	if index := r.conns[w.state.key]; index != nil {
		index.state = without(index.state, w)
		if len(index.state) == 0 && len(index.entries) == 0 {
			delete(r.conns, w.state.key)
		}
	}
}

// dropEntryLocked takes an entry out of the index.
func (r *registry) dropEntryLocked(e *entry) {
	e.live = false
	r.wantLocked(e, nil)
	delete(r.entries, e.key)
	r.unindexLocked(e, e.reach.Allow())
	if len(e.linkMarks) > 0 {
		r.linkPending = without(r.linkPending, e)
	}
	if e.linking {
		r.linking = without(r.linking, e)
		r.linkers.Add(-1)
	}
	if len(e.targets) == 0 {
		r.every = without(r.every, e)
		return
	}
	for i := range e.targets {
		key := access.Key{Plugin: e.targets[i].Provider, Connection: e.targets[i].Connection}
		if index := r.conns[key]; index != nil {
			index.entries = without(index.entries, e)
			if len(index.entries) == 0 && len(index.state) == 0 {
				delete(r.conns, key)
			}
		}
	}
}

// queueLocked puts a watch among those that have something to be told.
func (r *registry) queueLocked(w *watch) {
	if !w.queued {
		w.queued = true
		r.pending = append(r.pending, w)
	}
}

// heldBy says that a principal is a holder of the watch: it has the holder of the principal that took the watch, and its kind. For every kind but an agent that is the principal that took the
// watch; for an agent it is any call of the session that took it, and no call of another session.
func (w *watch) heldBy(principal invocation.Principal) bool {
	return w.owner == principal.Holder() && w.principal.Kind() == principal.Kind()
}

// find returns the watch a principal holds under a token. A token that names none, and one that another holder has, are the same: nothing is said of who holds what.
func (r *registry) find(principal invocation.Principal, token string) (*watch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := r.tokens[token]
	if w == nil || !w.heldBy(principal) {
		return nil, unknownWatch()
	}
	return w, nil
}

// Watching says that the principal holds the watch of the token: one that was let go of, it does not.
func (h *Hub) Watching(principal invocation.Principal, token string) bool {
	_, err := h.watches.find(principal, token)
	return err == nil
}

func unknownWatch() error { return resourcev2.NewError("NOT_FOUND", "No such graph watch.") }

func watchLimit() error {
	return apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Graph watch limit reached."))
}

// Unwatch lets go of a watch. A token that names none, or that another holder has, is no error and has no effect: a call of the session that took the watch lets go of it, as it reads it.
func (h *Hub) Unwatch(ctx context.Context, principal invocation.Principal, token string) error {
	if err := owned(ctx, principal, OperationWatch); err != nil {
		return err
	}
	r := h.watches
	r.mu.Lock()
	defer r.mu.Unlock()
	if w := r.tokens[token]; w != nil && w.heldBy(principal) {
		r.endLocked(w, "")
		r.seq++
		r.heardFromLocked(w.owner, w.load)
	}
	return nil
}

func (r *registry) retireOwner(owner string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hub.handles.retire(owner)
	if !slices.Contains(r.retired, owner) {
		r.retired = append(r.retired, owner)
		if over := len(r.retired) - MaxRetiredOwners; over > 0 {
			r.retired = slices.Delete(r.retired, 0, over)
		}
	}
	if held := r.owners[owner]; held != nil {
		held.retired = true
		for _, w := range slices.Clone(held.watches) {
			cause := EndRetired
			if w.principal.Kind() == invocation.KindAgent {
				cause = ""
			}
			r.endLocked(w, cause)
		}
	}
}

// ensureRunningLocked starts the pump when the first watch is taken. Nothing runs before: a history nobody follows has no goroutine.
func (r *registry) ensureRunningLocked() {
	if r.pumping || r.manual {
		return
	}
	r.pumping = true
	r.wg.Add(1)
	go r.run(r.ctx)
}

func (r *registry) close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	clear(r.hub.handles.keys)
	for _, w := range slices.Collect(maps.Values(r.tokens)) {
		r.removeLocked(w)
	}
	r.marked, r.dirty, r.pending, r.stateMarks, r.reached = nil, nil, nil, nil, nil
	r.outboxes = nil
	r.mu.Unlock()
	if r.stopAgents != nil {
		r.stopAgents()
	}
	r.cancel()
	r.wg.Wait()
	r.workers.Wait()
	if r.timer != nil {
		r.timer.Stop()
	}
}
