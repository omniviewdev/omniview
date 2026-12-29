package derived

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// Visual key prefixes. Keys are built here and in the runtime helpers only.
const (
	ResourceKeyPrefix   = "res:"
	TypeKeyPrefix       = "type:"
	ConnectionKeyPrefix = "conn:"
	FolderKeyPrefix     = "folder:"
)

// workerBudget bounds the resolutions one worker turn makes under the lock.
const workerBudget = 4096

// Options configure an Engine.
type Options struct {
	// Assets stores pack images and resolves uploaded ones.
	Assets visualassets.Store
	// Artwork resolves chart icons when the person enabled it; nil disables it.
	Artwork visualassets.RemoteArtwork
	// UnsavedRules says the person's rules are not the saved ones (the settings
	// store could not be opened): their images are not retained under
	// visualassets.UserRoot, so the store never collects saved images on the
	// word of a document it did not read.
	UnsavedRules bool
	Logger       logging.Logger
}

// Sink receives every binding change, in order, under the engine lock. It must
// not call the engine.
type Sink interface {
	Changed(change Change)
}

// Change is one binding change. Style nil is the default binding.
type Change struct {
	// Key is the visual key: "res:<addressKey>[#<category>/<name>]", "type:…",
	// "conn:…" or "folder:…".
	Key string
	// Entity is the entity's own visual key for a resource or part change.
	Entity string
	Style  *VisualStyle
	// Shared changes (types, connections, folders) concern every window.
	Shared  bool
	holders []*Holder
	route   route
}

type route uint8

const (
	routeAll      route = iota // holders' windows and watchers
	routeHolders               // only the holders' windows
	routeWatchers              // only the watchers
)

// Owners visits the owners of the sessions with open views that hold the entity: every owner that reads a session that holds it, for a session that several windows
// share. An owner that two of the sessions have views for is visited once for each.
func (c *Change) Owners(visit func(owner string)) {
	if c.route == routeWatchers {
		return
	}
	for _, holder := range c.holders {
		for _, owner := range holder.owners {
			visit(owner)
		}
	}
}

// Watched reports whether windows watching the key receive the change.
func (c *Change) Watched() bool { return c.route != routeHolders }

// Observed is one admitted source member as the store reads it. Every field is
// immutable and owned by the member; the store keeps references, not copies.
type Observed struct {
	Key       string
	Reference *resourcev2.ResourceReference
	Name      string
	Labels    map[string]string
	HasLabels bool
	Facts     *FactSet
	// Version is the representation the object was served in.
	Version string
}

// Engine is the derived-metadata store and its visual projection.
type Engine struct {
	mu   sync.RWMutex
	opts Options
	sink Sink

	entities map[string]*entity
	byType   map[typeKey]map[*entity]struct{}
	children map[string][]*entity
	members  map[string][]memberRef
	releases map[*entity]struct{}
	// logos are the entities whose own facts name a logo; providers are those that a plugin brought.
	logos     map[*entity]struct{}
	providers map[string]struct{}
	pins      map[string]int
	// checkSaid is what each connection says of the findings on its objects, and checked what that comes to for each
	// address key that has one, an entity held or not.
	checkSaid map[checkConnection]map[string][]CheckFinding
	checked   map[string]checkSummary

	user      *ruleset
	pack      *ruleset
	rules     map[typeKey]*typeRules
	userRules Rules
	// changes are the person's changes of pack rules that are in force.
	changes map[string]packChange
	// The images that each of the person's documents named when it was last read.
	rulePictures, typePictures heldPictures
	settingsUnread             bool
	// userRead are the problems of the person's document, and userIssues those and what its rules met here.
	userRead   []Issue
	userIssues []Issue
	packs      map[string][]*loadedPack
	disabled   []string
	entries    []typeEntry
	// exact and wide index entries: by the one type that an entry names, and those that cover more than one.
	exact      map[typeKey][]*typeEntry
	wide       []*typeEntry
	graphHints graphIndex
	defaults   map[typeKey]*typeDefault
	known      map[typeKey]*typeInfo
	typeKeys   map[string]*typeInfo
	named      map[string]*namedEntity
	// saved are the looks that the host has on file of connections, by key: those of a connection that is not in named are told.
	saved map[string]*namedEntity
	art   map[string]*assetRef
	// borrowed counts the described things that name a logo, by its address.
	borrowed map[string]int
	catalogs map[catalogRoute]string
	// folderSource reads a plugin's folders; folderReads orders its reads.
	folderSource func(plugin string) []NamedInput
	folderReads  map[string]uint64
	// document and remoteArtwork are the settings last applied.
	document      string
	overrides     string
	remoteArtwork bool
	// reading counts the open sessions that read a whole type, by it.
	reading map[typeKey]int

	styles styles
	pass   uint64
	walk   uint64

	// watches are those told of a key's labels, and told the ones to tell at the next unlock (labels.go).
	watches map[string]map[*watcher]struct{}
	told    []func()

	local   []*entity
	queue   []*entity
	head    int
	graph   []*entity
	path    []*entity
	wake    chan struct{}
	stop    chan struct{}
	stopped sync.WaitGroup
	cancel  func()
}

// NewEngine returns a stopped engine; Start runs its propagation worker.
func NewEngine(opts Options) *Engine {
	return &Engine{
		mu: sync.RWMutex{}, opts: opts, sink: nil,
		entities: map[string]*entity{}, byType: map[typeKey]map[*entity]struct{}{}, children: map[string][]*entity{},
		members: map[string][]memberRef{}, releases: map[*entity]struct{}{}, logos: map[*entity]struct{}{}, providers: map[string]struct{}{}, pins: map[string]int{},
		checkSaid: map[checkConnection]map[string][]CheckFinding{}, checked: map[string]checkSummary{},
		user: newRuleset(), pack: newRuleset(), rules: map[typeKey]*typeRules{},
		userRules: Rules{revision: 0, rules: nil, index: nil, disabled: nil, overrides: Overrides{types: nil, packs: nil, issues: nil, unread: nil, unreadable: false, left: nil}, unreadable: false, left: nil},
		changes:   nil, rulePictures: heldPictures{named: nil, read: false}, typePictures: heldPictures{named: nil, read: false}, settingsUnread: false, userRead: nil, userIssues: nil,
		packs: map[string][]*loadedPack{}, disabled: nil, entries: nil, exact: nil, wide: nil, graphHints: nil,
		defaults: map[typeKey]*typeDefault{}, known: map[typeKey]*typeInfo{}, typeKeys: map[string]*typeInfo{},
		named: map[string]*namedEntity{}, saved: map[string]*namedEntity{}, art: map[string]*assetRef{}, borrowed: map[string]int{}, catalogs: map[catalogRoute]string{},
		folderSource: nil, folderReads: map[string]uint64{}, document: "", overrides: "", remoteArtwork: false, reading: map[typeKey]int{},
		styles: styles{byKey: nil, next: 0}, pass: 0, walk: 0,
		local: nil, queue: nil, head: 0, graph: nil, path: nil, watches: nil, told: nil,
		wake: make(chan struct{}, 1), stop: nil, stopped: sync.WaitGroup{}, cancel: nil,
	}
}

// catalogRoute names the route a catalog revision was observed through.
type catalogRoute struct {
	plugin     string
	connection string
}

// SetSink installs the change sink. Call before Start.
func (e *Engine) SetSink(sink Sink) {
	e.mu.Lock()
	e.sink = sink
	e.mu.Unlock()
}

// Start runs the propagation worker and follows chart artwork.
func (e *Engine) Start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stop != nil {
		return
	}
	e.stop = make(chan struct{})
	if e.opts.Artwork != nil {
		e.cancel = e.opts.Artwork.Subscribe(e.artworkArrived)
	}
	e.stopped.Add(1)
	go e.run(e.stop)
}

// Stop ends the worker.
func (e *Engine) Stop() {
	e.mu.Lock()
	stop, cancel := e.stop, e.cancel
	e.stop, e.cancel = nil, nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stop != nil {
		close(stop)
		e.stopped.Wait()
	}
}

func (e *Engine) run(stop chan struct{}) {
	defer e.stopped.Done()
	for {
		select {
		case <-stop:
			return
		case <-e.wake:
		}
		for {
			e.mu.Lock()
			e.drain(workerBudget)
			more := e.head < len(e.queue)
			e.mu.Unlock()
			if !more {
				break
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	}
}

func (e *Engine) signal() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// unlockAndWake releases the lock and wakes the worker when work is queued.
func (e *Engine) unlockAndWake() {
	more := e.head < len(e.queue)
	told := e.told
	e.told = nil
	e.mu.Unlock()
	for _, changed := range told {
		go changed()
	}
	if more {
		e.signal()
	}
}

// Holder is one source session's membership in the store. A session is shared by
// every window of one audience, so the holder routes changes to a set of owners:
// the owners that have views open on the session.
type Holder struct {
	engine *Engine
	owners []string
	// says is whether the session ever said facts of anything. The format of one that never did has none: an index of names.
	says bool
	// labels is the same for labels: a format without metadata has none.
	labels bool
	// plugin and connection are the route the session reads, "" when nobody said (On).
	plugin     string
	connection string
	// reads is the type whose every resource the session read (Read).
	reads typeKey
}

// NewHolder returns the membership handle of one source session. It routes
// changes to nobody until SetOwners names the owners that read the session.
func (e *Engine) NewHolder() *Holder {
	return &Holder{engine: e, owners: nil, says: false, labels: false, plugin: "", connection: "", reads: typeKey{provider: "", typ: "", part: ""}}
}

// On names the route the session reads, so that a preview can say where a match is. Call it before the first batch.
func (h *Holder) On(plugin, connection string) *Holder {
	h.plugin, h.connection = plugin, connection
	return h
}

// Read says that the session has read its whole type, so that none of it is an
// answer and not a gap. Unread takes it back.
func (h *Holder) Read(provider, typ string) {
	h.reading(typeKey{provider: provider, typ: typ, part: ""})
}

// Unread says that the session reads nothing any more.
func (h *Holder) Unread() { h.reading(typeKey{provider: "", typ: "", part: ""}) }

func (h *Holder) reading(key typeKey) {
	e, none := h.engine, typeKey{provider: "", typ: "", part: ""}
	e.mu.Lock()
	defer e.mu.Unlock()
	if h.reads == key {
		return
	}
	if h.reads != none {
		if e.reading[h.reads]--; e.reading[h.reads] == 0 {
			delete(e.reading, h.reads)
		}
	}
	if h.reads = key; key != none {
		e.reading[key]++
	}
}

// readTypes are the types of which the store read something.
func (e *Engine) readTypes() []typeKey {
	out := make([]typeKey, 0, len(e.reading))
	for key := range e.reading {
		out = append(out, key)
	}
	for key, members := range e.byType {
		if e.reading[key] != 0 {
			continue
		}
		for n := range members {
			if !n.described {
				out = append(out, key)
				break
			}
		}
	}
	return out
}

// reachesRead reports whether a target names a type that was read. Connections
// and folders always are.
func reachesRead(target visuals.Target, read []typeKey) bool {
	return target.Connection != nil || target.Folder != nil ||
		slices.ContainsFunc(read, func(key typeKey) bool { return target.Provider == key.provider && matchesPattern(target.Type, key.typ) })
}

// SetOwners records the owners that have views open on the session; only they
// are sent its changes, and a session with no view sends them to nobody. The
// holder keeps the slice: the caller does not change it afterwards.
func (h *Holder) SetOwners(owners []string) {
	h.engine.mu.Lock()
	h.owners = owners
	h.engine.mu.Unlock()
}

// Tx is one locked batch of membership changes from a source session. The
// session lock is held; the batch resolves only its own entities, and the
// worker propagates to the entities they control.
type Tx struct {
	e *Engine
	h *Holder
}

// Begin locks the store for a batch.
func (h *Holder) Begin() Tx {
	h.engine.mu.Lock()
	return Tx{e: h.engine, h: h}
}

// Commit resolves the batch's own entities, unlocks and wakes the worker.
func (t Tx) Commit() {
	e := t.e
	for i, n := range e.local {
		e.local[i] = nil
		n.flags &^= flagLocal
		if !n.deleted {
			e.settle(n)
		}
	}
	e.local = e.local[:0]
	e.repairGraph()
	e.unlockAndWake()
}

// settle resolves n after any ancestor that is stale.
func (e *Engine) settle(n *entity) {
	e.walk++
	walk := e.walk
	path := e.path[:0]
	for at := n; at != nil && at.settled != walk; at = at.lineageParent() {
		at.settled = walk
		path = append(path, at)
	}
	for i := len(path) - 1; i >= 0; i-- {
		at := path[i]
		path[i] = nil
		if at.flags&needsResolve != 0 || at.lastParent != at.parentInherited() {
			e.resolve(at)
		}
	}
	e.path = path[:0]
}

func (e *Engine) drain(budget int) {
	for e.head < len(e.queue) && budget > 0 {
		n := e.queue[e.head]
		e.queue[e.head] = nil
		e.head++
		n.flags &^= flagQueued
		if n.deleted {
			continue
		}
		e.settle(n)
		budget--
		e.repairGraph()
	}
	if e.head == len(e.queue) {
		e.queue, e.head = e.queue[:0], 0
	}
}

func (e *Engine) enqueue(n *entity, flags uint8) {
	n.flags |= flags
	if n.flags&flagQueued != 0 || n.deleted {
		return
	}
	n.flags |= flagQueued
	e.queue = append(e.queue, n)
}

func (e *Engine) touchLocal(n *entity, flags uint8) {
	n.flags |= flags
	if n.flags&flagLocal == 0 {
		n.flags |= flagLocal
		e.local = append(e.local, n)
	}
}

// Upsert records one admitted member. An observation whose facts, name and
// labels did not change does no work and allocates nothing. Facts equal to the
// held ones (another session's set for the same resource) keep the held set.
func (t Tx) Upsert(o Observed) {
	e := t.e
	t.h.says, t.h.labels = t.h.says || o.Facts != nil, t.h.labels || o.HasLabels
	n := e.entities[o.Key]
	if n == nil {
		n = e.addEntity(o)
		e.changedAt(o.Key)
		n.holders = append(n.holders, t.h)
		e.touchLocal(n, flagUser|flagPack|flagParts|flagDirty)
		return
	}
	if len(n.holders) == 0 {
		e.changedAt(o.Key) // held again (Held)
	}
	if !slices.Contains(n.holders, t.h) {
		n.holders = append(n.holders, t.h)
	}
	if !t.h.says && slices.ContainsFunc(n.holders, func(h *Holder) bool { return h.says }) {
		o.Facts = n.facts // what another session says of it stays
	}
	if !t.h.labels && slices.ContainsFunc(n.holders, func(h *Holder) bool { return h.labels }) {
		o.Labels, o.HasLabels = n.labels, n.hasLabels
	}
	if o.Facts != n.facts && n.facts.equal(o.Facts) {
		o.Facts = n.facts
	}
	if n.hasLabels != o.HasLabels || !sameDict(n.labels, o.Labels) || n.name != o.Name || n.version != o.Version || incarnation(o.Reference) != n.uid || n.facts != o.Facts {
		e.changedAt(o.Key)
	}
	n.version = o.Version
	if n.name != o.Name || n.hasLabels != o.HasLabels || n.facts != o.Facts || !sameDict(n.labels, o.Labels) {
		if flags := e.observeChange(n, o); flags != 0 {
			e.touchLocal(n, flags)
		}
	} else {
		n.labels = o.Labels // the current member's equal map; the old one can go
	}
	if uid := incarnation(o.Reference); uid != n.uid {
		n.uid = uid
		e.relinkChildren(n)
	}
}

// Remove records that a source no longer has key: the resource is gone. The
// removing session's window, and every window watching the key, are told.
func (t Tx) Remove(key string) { t.e.drop(key, t.h, true) }

// Detach records that a session stopped holding key without saying the resource
// is gone (closed, rebound). Nothing is retracted from windows.
func (t Tx) Detach(key string) { t.e.drop(key, t.h, false) }

func (e *Engine) drop(key string, h *Holder, removed bool) {
	n := e.entities[key]
	if n == nil {
		return
	}
	at := slices.Index(n.holders, h)
	if at < 0 {
		return
	}
	if removed {
		e.retract(n, []*Holder{h}, routeHolders)
	}
	n.holders = slices.Delete(n.holders, at, at+1)
	if len(n.holders) != 0 {
		return
	}
	if e.pins[key] > 0 {
		if !removed {
			e.changedAt(key) // watched: keep the last values, which no session holds any more (Held)
			return
		}
		e.retract(n, nil, routeWatchers)
	}
	e.deleteEntity(n)
}

// retract tells the routed windows that n's bindings are gone.
func (e *Engine) retract(n *entity, holders []*Holder, to route) {
	if e.sink == nil {
		return
	}
	if n.style != nil {
		e.sink.Changed(Change{Key: n.visualKey, Entity: n.visualKey, Style: nil, Shared: false, holders: holders, route: to})
	}
	for _, part := range n.parts {
		if part.style != nil {
			e.sink.Changed(Change{Key: n.visualKey + "#" + part.key, Entity: n.visualKey, Style: nil, Shared: false, holders: holders, route: to})
		}
	}
}

func incarnation(reference *resourcev2.ResourceReference) string {
	if reference == nil || reference.Incarnation == nil {
		return ""
	}
	return *reference.Incarnation
}

func (e *Engine) addEntity(o Observed) *entity {
	address := o.Reference.Address
	n := &entity{
		key: o.Key, visualKey: ResourceKeyPrefix + o.Key, authority: address.Authority, provider: address.Provider, typ: address.Type, scope: address.Scope,
		uid: incarnation(o.Reference), name: o.Name, labels: o.Labels, hasLabels: o.HasLabels, facts: o.Facts, version: o.Version, checks: e.checked[o.Key],
		holders: nil, deleted: false, flags: 0,
		parentKey: "", parentUID: "", parent: nil, cycle: nil, graphWalk: 0, graphFrom: 0, settled: 0,
		user: nil, pack: nil, inherited: nil, lastParent: nil, style: nil, parts: nil, visuals: nil,
		layers: nil, described: false,
	}
	e.entities[o.Key] = n
	key := n.typeOf()
	members := e.byType[key]
	if members == nil {
		members = map[*entity]struct{}{}
		e.byType[key] = members
	}
	members[n] = struct{}{}
	e.knowType(n.provider, n.typ)
	e.updateParts(n)
	e.updateLinks(n, nil)
	e.followLogo(n)
	e.relinkChildren(n)
	return n
}

func (e *Engine) deleteEntity(n *entity) {
	n.deleted = true
	delete(e.entities, n.key)
	delete(e.logos, n)
	if n.described {
		e.giveBack(n)
	}
	e.changedAt(n.key)
	key := n.typeOf()
	if members := e.byType[key]; members != nil {
		delete(members, n)
		if len(members) == 0 {
			delete(e.byType, key)
		}
	}
	e.styles.release(n.style)
	n.style = nil
	for _, part := range n.parts {
		e.styles.release(part.style)
		part.style = nil
	}
	n.visuals = nil
	e.clearCycle(n)
	if n.parentKey != "" {
		e.unlinkChild(n.parentKey, n)
	}
	for _, child := range e.children[n.key] {
		if child.parent == n {
			e.setParent(child, nil)
		}
	}
	if _, release := e.releases[n]; release {
		e.indexMembers(n, n.facts, nil)
		delete(e.releases, n)
	}
}

// pin keeps resource keys' entities (and their last values) while a window
// watches them, even when no session holds them.
func (e *Engine) pin(keys []string) {
	for _, key := range keys {
		if address, ok := cutPinned(key); ok {
			e.pins[address]++
			e.describe(key)
		}
	}
}

func (e *Engine) unpin(keys []string) {
	for _, key := range keys {
		address, ok := cutPinned(key)
		if !ok || e.pins[address] == 0 {
			continue
		}
		if e.pins[address]--; e.pins[address] == 0 {
			delete(e.pins, address)
			if n := e.entities[address]; n != nil && len(n.holders) == 0 {
				e.deleteEntity(n)
			}
		}
	}
}

// cutPinned is what the pins of a key are counted by: a resource's address key, or a described thing's whole key.
func cutPinned(key string) (string, bool) {
	if strings.HasPrefix(key, DescribedKeyPrefix) {
		return key, true
	}
	return cutResource(key)
}

// cutResource returns the address key of a resource visual key (parts too).
func cutResource(key string) (string, bool) {
	rest, ok := cutPrefix(key, ResourceKeyPrefix)
	if !ok {
		return "", false
	}
	end := addressEnd(rest)
	if end <= 0 || (end < len(rest) && rest[end] != '#') {
		return "", false
	}
	return rest[:end], true
}

func cutPrefix(text, prefix string) (string, bool) {
	if len(text) < len(prefix) || text[:len(prefix)] != prefix {
		return "", false
	}
	return text[len(prefix):], true
}

// addressEnd is the length of the canonical address key (a JSON array) at the
// start of key, or -1. Strings may hold any character, so it scans quoting.
func addressEnd(key string) int {
	if key == "" || key[0] != '[' {
		return -1
	}
	depth, quoted, escaped := 0, false, false
	for i := range len(key) {
		c := key[i]
		switch {
		case escaped:
			escaped = false
		case quoted:
			switch c {
			case '\\':
				escaped = true
			case '"':
				quoted = false
			}
		case c == '"':
			quoted = true
		case c == '[':
			depth++
		case c == ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

func (e *Engine) artworkArrived(url string, asset visualassets.Asset) {
	e.mu.Lock()
	e.art[url] = &assetRef{id: asset.ID, url: asset.URL, mode: visuals.ModeImage}
	for release := range e.releases {
		if release.usesArtwork(url) {
			e.invalidateRelease(release)
		}
	}
	for n := range e.logos {
		if textOr(n, chartIconFact) == url {
			e.enqueue(n, flagDirty)
		}
	}
	e.unlockAndWake()
}

// artwork is the stored chart icon for url, when artwork is enabled and cached;
// borrow is for a described thing.
func (e *Engine) artwork(url string, borrow bool) *assetRef {
	if url == "" || e.opts.Artwork == nil {
		return nil
	}
	find := e.opts.Artwork.Resolve
	if borrow {
		find = e.opts.Artwork.Borrow
	}
	asset, ok := find(context.Background(), url)
	if !ok {
		return nil
	}
	if held := e.art[url]; held != nil && held.id == asset.ID {
		return held
	}
	ref := &assetRef{id: asset.ID, url: asset.URL, mode: visuals.ModeImage}
	e.art[url] = ref
	return ref
}

// ApplySettings applies the person's rule document, their overrides and the
// chart-icon switch. An unchanged pair of documents keeps the compiled rules; a changed switch reapplies
// every release's artwork.
func (e *Engine) ApplySettings(document, overrides string, remoteArtwork bool) {
	e.mu.RLock()
	same := e.document == document && e.overrides == overrides
	e.mu.RUnlock()
	if !same {
		var rules Rules
		var issues []Issue
		if document != "" {
			rules, issues = ParseUserRules([]byte(document))
		}
		changes, _ := ParseOverrides([]byte(overrides)) // the catalog tells its problems
		if e.opts.Logger != nil {
			for _, cause := range changes.unread {
				e.opts.Logger.Warnw(context.Background(), "a change of the visual packs cannot be read", "error.type", telemetryutil.ErrorClass(cause))
				// It names what the person wrote, so it stays on this computer.
				e.opts.Logger.Debugw(context.Background(), "a change of the visual packs cannot be read", "error", cause)
			}
		}
		e.SetUserRules(rules.With(changes), issues)
	}
	e.mu.Lock()
	e.document, e.overrides = document, overrides
	if e.remoteArtwork == remoteArtwork {
		e.mu.Unlock()
		return
	}
	e.remoteArtwork = remoteArtwork
	if !remoteArtwork && e.opts.Artwork != nil {
		// It learns here that it is off, also when nothing is shown that has a logo, and tries all again once it is on.
		e.opts.Artwork.Resolve(context.Background(), "")
	}
	clear(e.art)
	for release := range e.releases {
		e.invalidateRelease(release)
	}
	for n := range e.logos {
		e.enqueue(n, flagDirty)
	}
	e.unlockAndWake()
}
