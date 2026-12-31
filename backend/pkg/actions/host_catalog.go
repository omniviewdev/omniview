package actions

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const hostCatalogObserveSpan = "actions.host_catalog.observe"

// HostRunner says who runs a host entry.
type HostRunner int

const (
	// RunnerFamily is an agent-only handler of a family: no window runs it.
	RunnerFamily HostRunner = iota
	// RunnerHub is an entry the hub runs itself: a window may.
	RunnerHub
)

// EventHostCatalogChanged says that the list a window reads through Service.ListHost changed. It carries nothing, and a window that shows the list reads it again.
// An audit session is sent none: it cannot call ListHost.
const EventHostCatalogChanged = "action/host-catalog/changed"

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[application.Void](EventHostCatalogChanged)
}

// AnnounceHostCatalogChanges calls emit with EventHostCatalogChanged and no data each time the catalog's list changes, and answers the function that stops it.
func AnnounceHostCatalogChanges(c *HostCatalog, emit func(name string, data any)) func() {
	return c.Subscribe(func() { emit(EventHostCatalogChanged, nil) })
}

// HostRevision counts the changes of a host catalog's list. It moves when an entry is added, dropped or declared differently, and never otherwise.
type HostRevision uint64

// HostEntry is one host action or tool, observed once and validated as a plugin's action is.
type HostEntry struct {
	// ID is the host form of Descriptor.ID.
	ID ident.HostActionID
	// Descriptor is the entry's own copy: its ID member holds ID.String().
	Descriptor sdkaction.Descriptor
	// Digest is sdkaction.DescriptorDigest of Descriptor.
	Digest string
	// Family is the ID of the family the entry came from, and empty for an entry the hub runs itself.
	Family string
	Runner HostRunner
}

// HubEntry declares an action the hub runs itself, as a window asks it to. The host's delete is one. A window runs it through the lane of Service.Run
// that the entry's feature owns: the catalog lists it and runs nothing.
type HubEntry struct {
	Descriptor sdkaction.Descriptor
	// Run is what the host lane runs the entry with. An entry without it is run on a lane of its own.
	Run HubRun
	// NoConnection declares that what Run changes belongs to no connection.
	NoConnection bool
}

var (
	errHostEntryID        = errors.New("host entry id is not a host id")
	errHostEntryInvalid   = errors.New("host entry descriptor is invalid")
	errHostEntryPalette   = errors.New("host entry must keep itself out of the palette")
	errHostEntryEffect    = errors.New("host entry that the host lane runs must write")
	errHostEntryStreaming = errors.New("host entry cannot stream")
	errHostEntryTransport = errors.New("host entry does not fit the window's transport")
	errHostEntryDuplicate = errors.New("host entry id or name is already registered")
	errHostCatalogClosed  = errors.New("host catalog is closed")
)

// HostCatalog is the one list of the host's own entries: the entries the hub runs itself and every tool of every host family. An entry is checked as a
// plugin's descriptor is, and one that fails is not listed. The list moves when a family says its tools changed, and never on a timer.
//
// The list is a slice that is replaced as a whole, so a read is a copy of its header under a lock. An entry shares its descriptor's schemas with the
// catalog: nothing that reads the list changes them.
type HostCatalog struct {
	mu sync.RWMutex
	// observed says the families were read once. The first read waits for the first use of the list (observe): a family that is asked at construction
	// can hold a snapshot of a host that has not loaded its plugins yet.
	observed bool
	// ready is closed when the first read ends. It is set while that read goes on.
	ready chan struct{}
	// reading says one caller is reading the families: the first read, or the loop that reads the families named in queued. A change told meanwhile, by
	// another caller or by a family during its own read, is queued and read by that caller, so no read waits for another and none is lost. No lock is held
	// while a family is read or a listener is told.
	reading  bool
	queued   []*hostFamilyState
	families []*hostFamilyState
	hub      []HostEntry
	// runs holds what the host lane runs, by entry id.
	runs map[string]hostRunEntry
	list []HostEntry
	// dropped is the number of family entries that passed their own checks and were left out of the list.
	dropped   int
	revision  HostRevision
	listeners map[uint64]func()
	nextID    uint64
	stops     []func()
	closed    bool
}

// hostFamilyState is what the catalog last read of a family: the entries that passed their own checks, and the count that did not.
type hostFamilyState struct {
	family   toolcatalog.HostTools
	entries  []HostEntry
	rejected int
	// isQueued says the family is in the catalog's queue.
	isQueued bool
}

// NewHostCatalog subscribes to each family's changes and reads nothing: the families are read at the first use of the list, so that a family that
// answers from the host's state is asked when that state is loaded. Close the catalog to stop the subscriptions.
func NewHostCatalog(families ...toolcatalog.HostTools) *HostCatalog {
	catalog := &HostCatalog{
		mu: sync.RWMutex{}, observed: false, ready: nil, reading: false, queued: nil, families: make([]*hostFamilyState, 0, len(families)), hub: nil, runs: nil, list: nil,
		dropped: 0, revision: 0, listeners: nil, nextID: 0, stops: nil, closed: false,
	}
	for _, family := range families {
		state := &hostFamilyState{family: family, entries: nil, rejected: 0, isQueued: false}
		catalog.families = append(catalog.families, state)
		// The subscription comes before any read. A change that it tells during a read is queued for it, and is read again after it: none is lost.
		catalog.stops = append(catalog.stops, family.Subscribe(func() { catalog.reread(state) }))
	}
	return catalog
}

// observe reads every family once, at the first use of the list. It publishes the first list without telling the listeners: nothing has read a list before it.
func (c *HostCatalog) observe() {
	c.mu.Lock()
	if c.observed {
		// A change that an earlier call left queued, after its passes were spent, is read now.
		if len(c.queued) == 0 || c.reading || c.closed {
			c.mu.Unlock()
			return
		}
		c.reading = true
		c.mu.Unlock()
		c.drain()
		return
	}
	if c.ready != nil {
		// Another caller reads. A family that is asked to read the catalog during its own read waits for itself here, which no family does: it is told
		// of changes by Subscribe, and does not ask for the list.
		ready := c.ready
		c.mu.Unlock()
		<-ready
		return
	}
	c.ready = make(chan struct{})
	c.reading = true
	c.mu.Unlock()

	ctx, end := telemetryutil.StartOp(context.Background(), resourceTracer(), hostCatalogObserveSpan)
	var err error
	read := make([]hostFamilyState, len(c.families))
	for i, state := range c.families {
		read[i].entries, read[i].rejected = observeFamily(state.family)
	}
	c.mu.Lock()
	for i, state := range c.families {
		state.entries, state.rejected = read[i].entries, read[i].rejected
	}
	c.observed = true
	c.republishLocked()
	c.recordLocked(ctx)
	close(c.ready)
	c.mu.Unlock()
	end(&err)
	// A change told during the read is read now, and the listeners are told of what it changed.
	c.drain()
}

// Close stops the subscriptions to the families. The list stays as it was last read.
func (c *HostCatalog) Close() {
	c.mu.Lock()
	c.closed = true
	stops := c.stops
	c.stops = nil
	c.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}

// RegisterHub adds an entry the hub runs itself. It is refused when its id is not a host id, its descriptor fails the checks a plugin's does, it streams
// (the hub's entries are finite), another hub entry holds its id or its MCP name, or it does not keep itself out of the palette: that collects no input
// for one that the host lane runs, and can run no other. A family's tool that holds the id or the name is dropped from the list, whatever came first: the hub's
// entry is the host's own.
func (c *HostCatalog) RegisterHub(entry HubEntry) error {
	checked, err := checkHostDescriptor(entry.Descriptor, "", RunnerHub)
	if err != nil {
		return err
	}
	// Where a descriptor does not say, the window's palette lists the actions of a type and of a connection.
	scope := checked.Descriptor.Scope
	listed := entry.Run != nil || scope == sdkaction.ScopeType || scope == sdkaction.ScopeConnection
	if shown := checked.Descriptor.Presentation; shown != nil && shown.Palette != nil {
		listed = *shown.Palette
	}
	if listed {
		return errHostEntryPalette
	}
	// A run of the host lane is recorded as a change.
	if effect := checked.Descriptor.Effect; entry.Run != nil && effect != sdkaction.EffectWrite && effect != sdkaction.EffectDestructive {
		return errHostEntryEffect
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errHostCatalogClosed
	}
	for i := range c.hub {
		if c.hub[i].ID == checked.ID || c.hub[i].ID.MCPName() == checked.ID.MCPName() {
			c.mu.Unlock()
			return errHostEntryDuplicate
		}
	}
	c.hub = append(c.hub, checked)
	if entry.Run != nil {
		if c.runs == nil {
			c.runs = make(map[string]hostRunEntry)
		}
		c.runs[checked.Descriptor.ID] = hostRunEntry{descriptor: checked.Descriptor, digest: checked.Digest, run: entry.Run, noConnection: entry.NoConnection}
	}
	var listeners []func()
	if c.observed && c.republishLocked() {
		listeners = c.listenersLocked()
	}
	c.mu.Unlock()
	notify(listeners)
	return nil
}

// hostRunEntry is a hub entry that the host lane runs. It is not changed after it is registered.
type hostRunEntry struct {
	descriptor   sdkaction.Descriptor
	digest       string
	run          HubRun
	noConnection bool
}

// pin is what a record of a run of the entry holds of it. Its scope is the one of what the run names: a connection, or the plugin.
func (e hostRunEntry) pin(scope sdkaction.Scope) *sdkactivity.ActionPin {
	d := &e.descriptor
	return &sdkactivity.ActionPin{ID: d.ID, Label: d.Label, Streaming: d.Streaming, Effect: d.Effect, Scope: string(scope), Digest: e.digest}
}

// hubRun is the hub entry of id that the host lane runs.
func (c *HostCatalog) hubRun(id string) (hostRunEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, found := c.runs[id]
	return entry, found
}

// List is the entries now: the hub's entries in the order they were registered, then each family's by id. The revision says which list it is.
func (c *HostCatalog) List() ([]HostEntry, HostRevision) {
	c.observe()
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.list), c.revision
}

// Visible is the entries a caller of this kind may see: the hub's entries, and a family's tool only when its descriptor sets Presentation.Palette, since a
// handler of a family is not one that a window can run. Only the host's own call and a window's may ask; every other kind is refused.
func (c *HostCatalog) Visible(kind invocation.Kind) ([]HostEntry, HostRevision, error) {
	if !localKind(kind) {
		return nil, 0, resourcev2.NewError("FORBIDDEN", "Host entries are listed to windows only.")
	}
	c.observe()
	c.mu.RLock()
	defer c.mu.RUnlock()
	visible := make([]HostEntry, 0, len(c.list))
	for i := range c.list {
		entry := &c.list[i]
		if entry.Runner == RunnerHub || paletteDeclared(&entry.Descriptor) {
			visible = append(visible, *entry)
		}
	}
	return visible, c.revision, nil
}

func paletteDeclared(d *sdkaction.Descriptor) bool {
	return d.Presentation != nil && d.Presentation.Palette != nil && *d.Presentation.Palette
}

// Subscribe calls changed after the list changed, and answers the function that stops it. A call carries no data: the listener reads the list again.
func (c *HostCatalog) Subscribe(changed func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listeners == nil {
		c.listeners = map[uint64]func(){}
	}
	id := c.nextID
	c.nextID++
	c.listeners[id] = changed
	return func() {
		c.mu.Lock()
		delete(c.listeners, id)
		c.mu.Unlock()
	}
}

// reread is told that a family's tools changed. A change before the first read needs no read: the first read is later than it. A change told while another
// caller reads, or by a family during its own read, is queued for that caller. Otherwise this caller reads.
func (c *HostCatalog) reread(state *hostFamilyState) {
	c.mu.Lock()
	if c.closed || (!c.observed && c.ready == nil) {
		c.mu.Unlock()
		return
	}
	if !state.isQueued {
		state.isQueued = true
		c.queued = append(c.queued, state)
	}
	if c.reading {
		c.mu.Unlock()
		return
	}
	c.reading = true
	c.mu.Unlock()
	c.drain()
}

// maxDrainPasses is how many times one call reads the queued families again. A family that reports a change on every read keeps itself queued: after
// the passes the call returns and the family stays queued for the next call (it is not dropped), so that no caller waits on it.
const maxDrainPasses = 2

// drain reads the queued families, at most maxDrainPasses times, and tells the listeners of each change after the read, with no lock held. A listener that
// causes another change queues it, and the next pass reads it. A read that answers what the family answered before moves no revision and tells nobody. The
// caller has set reading.
func (c *HostCatalog) drain() {
	for pass := 0; ; pass++ {
		c.mu.Lock()
		if len(c.queued) == 0 || c.closed || pass == maxDrainPasses {
			c.reading = false
			c.mu.Unlock()
			return
		}
		batch := c.queued
		c.queued = nil
		for _, state := range batch {
			state.isQueued = false
		}
		c.mu.Unlock()

		ctx, end := telemetryutil.StartOp(context.Background(), resourceTracer(), hostCatalogObserveSpan)
		var err error
		read := make([]hostFamilyState, len(batch))
		for i, state := range batch {
			read[i].entries, read[i].rejected = observeFamily(state.family)
		}
		c.mu.Lock()
		for i, state := range batch {
			state.entries, state.rejected = read[i].entries, read[i].rejected
		}
		changed := c.republishLocked()
		c.recordLocked(ctx)
		var listeners []func()
		if changed {
			listeners = c.listenersLocked()
		}
		c.mu.Unlock()
		end(&err)
		notify(listeners)
	}
}

// recordLocked puts on the read's span how many entries the list holds and how many family entries were left out. It carries no id and no name.
func (c *HostCatalog) recordLocked(ctx context.Context) {
	refused := c.dropped
	for _, state := range c.families {
		refused += state.rejected
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.Int("entries", len(c.list)), attribute.Int("refused", refused))
}

// republishLocked makes the list again and moves the revision when it differs from the last. It says whether it moved.
func (c *HostCatalog) republishLocked() bool {
	list, dropped := c.composeLocked()
	c.dropped = dropped
	if slices.EqualFunc(list, c.list, sameHostEntry) {
		return false
	}
	c.list = list
	c.revision++
	return true
}

func (c *HostCatalog) listenersLocked() []func() {
	if len(c.listeners) == 0 {
		return nil
	}
	listeners := make([]func(), 0, len(c.listeners))
	for _, changed := range c.listeners {
		listeners = append(listeners, changed)
	}
	return listeners
}

func notify(listeners []func()) {
	for _, changed := range listeners {
		changed()
	}
}

func sameHostEntry(a, b HostEntry) bool {
	return a.ID == b.ID && a.Digest == b.Digest && a.Family == b.Family && a.Runner == b.Runner
}

// composeLocked is the list the hub entries and the families' entries make, and the number of family entries it left out. A family's entry that holds the
// id or the MCP name of a hub entry is left out, so is the reserved delete id whether or not the hub registered it yet, and so are all the family entries
// that share one MCP name: no name says which of them it means, and the relay refuses them all as a conflict.
func (c *HostCatalog) composeLocked() ([]HostEntry, int) {
	size := len(c.hub)
	for _, state := range c.families {
		size += len(state.entries)
	}
	held := make(map[string]struct{}, len(c.hub))
	for i := range c.hub {
		held[c.hub[i].ID.MCPName()] = struct{}{}
	}
	shared := make(map[string]int, size)
	for _, state := range c.families {
		for i := range state.entries {
			if !hostEntryHeld(&state.entries[i], held) {
				shared[state.entries[i].ID.MCPName()]++
			}
		}
	}
	list := make([]HostEntry, 0, size)
	list = append(list, c.hub...)
	for _, state := range c.families {
		for i := range state.entries {
			if !hostEntryHeld(&state.entries[i], held) && shared[state.entries[i].ID.MCPName()] == 1 {
				list = append(list, state.entries[i])
			}
		}
	}
	return list, size - len(list)
}

// hostEntryHeld says whether a family's entry may not be listed: it is the delete the hub runs, or it takes the name of a hub entry.
func hostEntryHeld(entry *HostEntry, held map[string]struct{}) bool {
	_, taken := held[entry.ID.MCPName()]
	return taken || entry.Descriptor.ID == DeleteActionID
}

// observeFamily reads a family's tools and keeps the ones that pass the checks a plugin's descriptor does, sorted by id. It counts the rest.
func observeFamily(family toolcatalog.HostTools) ([]HostEntry, int) {
	tools := family.Tools()
	entries := make([]HostEntry, 0, len(tools))
	rejected := 0
	for i := range tools {
		if tools[i].Handler == nil {
			rejected++
			continue
		}
		entry, err := checkHostDescriptor(tools[i].Descriptor, family.ID(), RunnerFamily)
		if err != nil {
			rejected++
			continue
		}
		entries = append(entries, entry)
	}
	slices.SortStableFunc(entries, func(a, b HostEntry) int { return cmp.Compare(a.Descriptor.ID, b.Descriptor.ID) })
	return entries, rejected
}

// checkHostDescriptor holds a host descriptor to the rules of a plugin's: its id is a host id in the form that ident writes, the SDK admits it, and its
// digest is made. It copies the descriptor, so a family cannot change what the catalog listed.
func checkHostDescriptor(d sdkaction.Descriptor, family string, runner HostRunner) (HostEntry, error) {
	id, err := ident.ParseHostActionID(d.ID)
	if err != nil || id.String() != d.ID {
		return HostEntry{}, errHostEntryID
	}
	// The host's entries are finite: a stream is refused here, before the names are settled, so that it cannot hold a name from a valid entry.
	if d.Streaming {
		return HostEntry{}, errHostEntryStreaming
	}
	if err = sdkaction.Validate(d); err != nil {
		return HostEntry{}, errHostEntryInvalid
	}
	digest, err := sdkaction.DescriptorDigest(d)
	if err != nil {
		return HostEntry{}, errHostEntryInvalid
	}
	entry := HostEntry{ID: id, Descriptor: d.Clone(), Digest: digest, Family: family, Runner: runner}
	// The SDK admits schemas that are deeper than the window's transport takes. One such entry would fail the whole list, so it is not listed.
	if _, err = encodeHostCatalog([]HostEntry{entry}, 0); err != nil {
		return HostEntry{}, errHostEntryTransport
	}
	return entry, nil
}

// encodeHostCatalog writes the entries as the pinned catalog of a plugin is written, in an object that holds the revision they were read at.
func encodeHostCatalog(entries []HostEntry, revision HostRevision) (string, error) {
	descriptors := make([]sdkaction.Descriptor, len(entries))
	for i := range entries {
		descriptors[i] = entries[i].Descriptor
	}
	encoded, err := encodePinnedActionCatalog(descriptors)
	if err != nil {
		return "", err
	}
	answer := `{"revision":` + strconv.FormatUint(uint64(revision), 10) + `,"entries":` + encoded + `}`
	if err = resourcev2.ValidateJSON([]byte(answer)); err != nil {
		return "", apperror.ForResource(err, "")
	}
	return answer, nil
}
