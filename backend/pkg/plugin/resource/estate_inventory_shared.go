package resource

import (
	"context"
	"crypto/sha256"
	"slices"
	"sync"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Every window keeps a private index of what its connections list, but the provider is read once for all of them. A route (one connection of one plugin) holds one estateInventoryShare: the answers
// that the provider gave while the route's windows were scanning it. The pages live for one pass, which is from the moment a window of the route has work until none has, and are dropped then, so that
// the next pass reads the provider again. The catalog and the values of a dimension live for one planning wave, which is while any window of the route is planning: a plan that comes alone, such as
// the periodic check of the catalog, reads the provider as it is now.
//
// A window plans, asks for its own admission and writes its own rows, for every page, whoever read the page from the provider. What it does not do is ask the provider again for a page that another
// window has read in the pass, and what it does not do either is stop a read that another window waits for: a read of the provider ends when the route has no window left, not when the window
// that started it leaves. A failure of a read is kept like a page, so that each window takes it as its own failure, and a window that retries reads again. A window that comes to a page after
// another has read it, as one that attaches while the pass is under way does, is given the page as it was read: what the provider changed since is the change of the next pass.

// estateInventorySharedRows bounds the rows that the pages held for one pass may name. A page that would go past it is read again by each window that needs it, which costs the provider and nothing else.
const estateInventorySharedRows = 1 << 16

// estateInventoryPageKey names a page by everything the provider is asked: the same key is the same request, whichever window makes it. The digest of the catalog plan stands for the shape of the
// type that the window planned from.
type estateInventoryPageKey struct {
	scope          observedSearchScopeKey
	representation string
	proof          [sha256.Size]byte
	cursor         [sha256.Size]byte
	pageSize       uint32
	continued      bool
}

// estateInventoryPage is what is kept of one answer: the references of its rows, which is all a window indexes, and what a window needs to follow the chain, and no body.
type estateInventoryPage struct {
	seq         uint64
	descriptor  resourcev2.ResourceType
	refs        []resourcev2.ResourceReference
	next        *string
	count       resourcev2.Count
	coverage    resourcev2.Coverage
	consistency string
	revision    *string
	err         error
	invalid     bool // The host refused the page; the provider did not fail.
}

func (page *estateInventoryPage) sourcePage() resourcev2.SourcePage {
	records := make([]resourcev2.Record, len(page.refs))
	for i := range page.refs {
		records[i].Reference = page.refs[i]
	}
	return resourcev2.SourcePage{Records: records, NextCursor: page.next, Count: page.count, Coverage: page.coverage, Consistency: page.consistency, SourceRevision: page.revision}
}

type estateInventoryCatalogKey struct {
	generation string
	epoch      uint64
}

type estateInventorySharedCatalog struct {
	catalog   resourcev2.Catalog
	refreshed bool
}

type estateInventoryValuesKey struct {
	generation, revision, dimension string
	epoch                           uint64
}

type estateInventoryShare struct {
	parent context.Context

	mu       sync.Mutex
	live     context.Context
	end      context.CancelFunc
	pass     uint64
	wave     uint64
	serial   uint64
	rows     int
	pages    map[estateInventoryPageKey]*estateInventoryPage
	catalogs map[estateInventoryCatalogKey]estateInventorySharedCatalog
	values   map[estateInventoryValuesKey][]string
}

func newEstateInventoryShare(parent context.Context) *estateInventoryShare {
	share := new(estateInventoryShare)
	share.parent = parent
	share.live, share.end = context.WithCancel(parent)
	return share
}

// reset ends the pass: what it holds is let go, and an answer that is still being read is not kept.
func (share *estateInventoryShare) reset() {
	share.mu.Lock()
	defer share.mu.Unlock()
	share.pass++
	share.rows = 0
	share.pages = nil
	share.endPlanningLocked()
}

// endPlanning ends the planning wave: the next plan reads the catalog and the values from the provider.
func (share *estateInventoryShare) endPlanning() {
	share.mu.Lock()
	defer share.mu.Unlock()
	share.endPlanningLocked()
}

func (share *estateInventoryShare) endPlanningLocked() {
	share.wave++
	share.catalogs, share.values = nil, nil
}

// rearm is the route's last window leaving: a read of the provider that is under way has nobody to wait for it, and ends.
func (share *estateInventoryShare) rearm() {
	share.mu.Lock()
	share.end()
	share.live, share.end = context.WithCancel(share.parent)
	share.mu.Unlock()
	share.reset()
}

// close is the route going away.
func (share *estateInventoryShare) close() {
	share.mu.Lock()
	share.end()
	share.mu.Unlock()
	share.reset()
}

// reach is the context of a read of the provider that the windows of the route share. It carries what ctx carries and ends at ctx's deadline, with the plugin, and when the route has no window
// left, but not with the window that asked for it: another window may wait for the answer.
func (share *estateInventoryShare) reach(ctx, plugin context.Context) (context.Context, context.CancelFunc) {
	share.mu.Lock()
	live := share.live
	share.mu.Unlock()
	base, stopDeadline := context.WithoutCancel(ctx), context.CancelFunc(func() {})
	if deadline, ok := ctx.Deadline(); ok {
		base, stopDeadline = context.WithDeadline(base, deadline)
	}
	reach, cancel := context.WithCancel(base)
	stopLive, stopPlugin := context.AfterFunc(live, cancel), context.AfterFunc(plugin, cancel)
	return reach, func() {
		stopLive()
		stopPlugin()
		cancel()
		stopDeadline()
	}
}

// lookup returns the answer kept for key, unless it is one that the caller has taken already or has put behind it: the caller names the number of the last answer it takes into account, and
// reads the provider again when the one it finds is that or older.
func (share *estateInventoryShare) lookup(key estateInventoryPageKey, floor uint64) (*estateInventoryPage, uint64) {
	share.mu.Lock()
	defer share.mu.Unlock()
	page := share.pages[key]
	if page != nil && page.seq <= floor {
		page = nil
	}
	return page, share.pass
}

// mark is the number of the last answer kept. A scan that starts again after the provider reset its cursor puts what is kept behind it.
func (share *estateInventoryShare) mark() uint64 {
	share.mu.Lock()
	defer share.mu.Unlock()
	return share.serial
}

// keep holds an answer of the pass the caller looked in, and returns its number, which is zero when it is not held.
func (share *estateInventoryShare) keep(pass uint64, key estateInventoryPageKey, page *estateInventoryPage) uint64 {
	share.mu.Lock()
	defer share.mu.Unlock()
	if share.pass != pass {
		return 0
	}
	if old := share.pages[key]; old != nil {
		share.rows -= len(old.refs)
		delete(share.pages, key)
	}
	if share.rows+len(page.refs) > estateInventorySharedRows {
		return 0
	}
	if share.pages == nil {
		share.pages = make(map[estateInventoryPageKey]*estateInventoryPage)
	}
	share.serial++
	page.seq = share.serial
	share.rows += len(page.refs)
	share.pages[key] = page
	return page.seq
}

func (share *estateInventoryShare) keepPage(pass uint64, key estateInventoryPageKey, descriptor resourcev2.ResourceType, page resourcev2.SourcePage) uint64 {
	kept := new(estateInventoryPage)
	kept.descriptor, kept.next, kept.count, kept.coverage = descriptor, page.NextCursor, page.Count, page.Coverage
	kept.consistency, kept.revision = page.Consistency, page.SourceRevision
	kept.refs = make([]resourcev2.ResourceReference, len(page.Records))
	for i := range page.Records {
		kept.refs[i] = page.Records[i].Reference
	}
	return share.keep(pass, key, kept)
}

func (share *estateInventoryShare) keepFailure(pass uint64, key estateInventoryPageKey, descriptor resourcev2.ResourceType, err error, invalid bool) uint64 {
	kept := new(estateInventoryPage)
	kept.descriptor, kept.err, kept.invalid = descriptor, err, invalid
	return share.keep(pass, key, kept)
}

// readCatalog reads the catalog of the route for a window that planned: the provider is asked once in the pass. A window that asks for the provider to refresh its catalog is not answered by a read
// that did not.
func (share *estateInventoryShare) readCatalog(ctx, plugin context.Context, key estateInventoryCatalogKey, refresh bool, read func(context.Context) (resourcev2.Catalog, error)) (resourcev2.Catalog, error) {
	if share == nil {
		return read(ctx)
	}
	share.mu.Lock()
	wave := share.wave
	held, ok := share.catalogs[key]
	share.mu.Unlock()
	if ok && (held.refreshed || !refresh) {
		return held.catalog, nil
	}
	reach, release := share.reach(ctx, plugin)
	defer release()
	catalog, err := read(reach)
	if err != nil {
		return catalog, err
	}
	share.mu.Lock()
	if share.wave == wave {
		if share.catalogs == nil {
			share.catalogs = make(map[estateInventoryCatalogKey]estateInventorySharedCatalog)
		}
		share.catalogs[key] = estateInventorySharedCatalog{catalog: catalog, refreshed: refresh}
	}
	share.mu.Unlock()
	return catalog, nil
}

// catalogObserved drops a catalog read that is not the one the route now has.
func (share *estateInventoryShare) catalogObserved(revision string) {
	share.mu.Lock()
	defer share.mu.Unlock()
	for key, held := range share.catalogs {
		if held.catalog.Revision != revision {
			delete(share.catalogs, key)
		}
	}
}

// readValues discovers the values of a dimension for a window that planned: the provider is asked once in the pass. A failure is not kept, so that a window that plans again asks again.
func (share *estateInventoryShare) readValues(ctx, plugin context.Context, key estateInventoryValuesKey, read func(context.Context) ([]string, error)) ([]string, error) {
	if share == nil {
		return read(ctx)
	}
	share.mu.Lock()
	wave := share.wave
	held, ok := share.values[key]
	share.mu.Unlock()
	if ok {
		return slices.Clone(held), nil
	}
	reach, release := share.reach(ctx, plugin)
	defer release()
	values, err := read(reach)
	if err != nil {
		return values, err
	}
	share.mu.Lock()
	if share.wave == wave {
		if share.values == nil {
			share.values = make(map[estateInventoryValuesKey][]string)
		}
		share.values[key] = slices.Clone(values)
	}
	share.mu.Unlock()
	return values, nil
}

// estateInventoryShared is what one page of a window's scan shares with the route's other windows: the key it is known by, the pass it was looked up in, and the answer if the pass has one.
type estateInventoryShared struct {
	key  estateInventoryPageKey
	pass uint64
	page *estateInventoryPage
	ok   bool
}

func (run *inventorySearchRun) pageKey(request resourcev2.EnumerateRequest) (estateInventoryPageKey, bool) {
	var key estateInventoryPageKey
	if run == nil || run.share == nil || run.proof == nil {
		return key, false
	}
	key.scope, key.representation = run.scope.key, run.scope.representation
	key.scope.inventoryEpoch = 0
	key.proof, key.pageSize = run.proof.digest, request.PageSize
	if request.Cursor != nil {
		key.cursor, key.continued = sha256.Sum256([]byte(*request.Cursor)), true
	}
	return key, true
}

// reach gives the context in which the scan of this window reads the provider.
func (run *inventorySearchRun) reach(ctx context.Context, generation *pluginState) (context.Context, context.CancelFunc) {
	if run == nil || run.share == nil || generation == nil || generation.ctx == nil {
		return ctx, func() {}
	}
	return run.share.reach(ctx, generation.ctx)
}

// sharedInventoryPage looks for the page in what the route's windows have read in this pass. It is used where the scan of the window is current for the plan it was made from. Whether this window
// may have it is decided by the caller, by the admission that every window passes for every page.
func (c *controller) sharedInventoryPage(ctx context.Context, pluginID string, run *inventorySearchRun, request resourcev2.EnumerateRequest) estateInventoryShared {
	var shared estateInventoryShared
	key, ok := run.pageKey(request)
	if !ok {
		return shared
	}
	shared.key, shared.ok = key, true
	page, pass := run.share.lookup(key, run.sharedFloor)
	shared.pass = pass
	if page == nil {
		return shared
	}
	c.pluginsMu.RLock()
	generation := c.plugins[pluginID]
	c.pluginsMu.RUnlock()
	if current, err := c.inventoryCatalogAuthorityCurrent(ctx, generation, run); err == nil && current {
		shared.page = page
	}
	return shared
}

// keepPage keeps what this window has read from the provider for the windows that come to the page after it.
func (search *enumerationObservation) keepPage(descriptor resourcev2.ResourceType, page resourcev2.SourcePage) {
	if search.shared.ok {
		search.inventory.share.keepPage(search.shared.pass, search.shared.key, descriptor, page)
	}
}

// keepFailure keeps the failure of a read, unless it was cut short: that is not what the provider said.
func (search *enumerationObservation) keepFailure(cut bool, descriptor resourcev2.ResourceType, err error, invalid bool) {
	if search.shared.ok && !cut {
		if seq := search.inventory.share.keepFailure(search.shared.pass, search.shared.key, descriptor, err, invalid); seq != 0 {
			search.inventory.sharedFloor = seq
		}
	}
}

// handOffPage gives this window the page that another window read: the same checks and the same write as for a page it read itself, and no call to the provider.
func (c *controller) handOffPage(ctx context.Context, pluginID string, generation *pluginState, request resourcev2.EnumerateRequest, search *enumerationObservation, admission *inventoryPageAdmission) (HostSourcePage, error) {
	var empty HostSourcePage
	shared, run := search.shared.page, search.inventory
	if shared.err != nil {
		run.sharedFloor = shared.seq
		if !shared.invalid {
			search.failure(ctx, c, pluginID, generation, request.Target, shared.err)
		}
		return empty, shared.err
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return empty, err
	}
	page := shared.sourcePage()
	var err error
	*admission, err = c.observeInventoryPage(ctx, run, page)
	if err != nil {
		return empty, err
	}
	return HostSourcePage{Records: nil, SourcePage: sourcePageMetadata(page)}, nil
}
