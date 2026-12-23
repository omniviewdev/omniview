package resource

import (
	"context"
	"crypto/sha256"
	"reflect"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/metadata"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// Only equivalent provider requests can share answers. The SDK wire client
// sends the connection and diagnostic IDs, not the window or its host grants.
// Extra outgoing metadata or an in-process provider can distinguish owners.
// In that case require a provider attestation covering the effective grant,
// including its scope set, or read separately. Host admission is always local.
func estateInventoryGrant(ctx context.Context, provider any, route resourcev2.AccessRoute) ([sha256.Size]byte, bool) {
	var digest [sha256.Size]byte
	switch p := provider.(type) {
	case *resourceplugin.Client, *extensionread.Client:
		md, _ := metadata.FromOutgoingContext(ctx)
		return digest, len(md) == 0
	case interface {
		InventoryGrantDigest(context.Context, resourcev2.AccessRoute) ([sha256.Size]byte, bool)
	}:
		return p.InventoryGrantDigest(ctx, route)
	default:
		return digest, false
	}
}

// One budget covers all lanes. Charge every answer, including empty pages
// and failures, plus the references and variable-length data it keeps.
const (
	estateInventorySharedEntries = 1 << 16
	estateInventorySharedBytes   = 16 << 20
	estateInventoryEntryBytes    = 768 // Map entry, key, metadata and allocation overhead.
	estateInventoryRefBytes      = 128 // Reference and incarnation header.
	estateInventoryScopeBytes    = 32  // Two string headers per identity dimension.
	estateInventoryValueBytes    = 16  // One string header per discovered value.
)

type estateInventoryCost struct{ entries, bytes int }

type estateInventoryBudget struct {
	mu   sync.Mutex
	used estateInventoryCost
}

// The lane lock owns the subtotal; the budget lock only protects the total.
func (b *estateInventoryBudget) reserve(subtotal *estateInventoryCost, cost estateInventoryCost) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cost.entries > estateInventorySharedEntries-b.used.entries || cost.bytes > estateInventorySharedBytes-b.used.bytes {
		return false
	}
	b.used.entries += cost.entries
	b.used.bytes += cost.bytes
	subtotal.entries += cost.entries
	subtotal.bytes += cost.bytes
	return true
}

func (b *estateInventoryBudget) release(subtotal *estateInventoryCost, cost estateInventoryCost) {
	if cost.entries == 0 {
		return
	}
	b.mu.Lock()
	b.used.entries -= cost.entries
	b.used.bytes -= cost.bytes
	b.mu.Unlock()
	subtotal.entries -= cost.entries
	subtotal.bytes -= cost.bytes
}

// estateInventoryPageKey names a page by everything the provider is asked: the same key is the same request, whichever window makes it. The digest of the catalog plan stands for the shape of the
// type that the window planned from.
type estateInventoryPageKey struct {
	scope          observedSearchScopeKey
	representation string
	grant          [sha256.Size]byte
	proof          [sha256.Size]byte
	cursor         [sha256.Size]byte
	pageSize       uint32
	continued      bool
}

// The first dispatch, not delivery or a later cursor read, dates a chain.
type estateInventoryReadPoint struct {
	run uint64
	at  time.Time
}

// Only identity headers and continuation state survive the provider call.
type estateInventoryPage struct {
	seq      uint64
	point    estateInventoryReadPoint
	cost     estateInventoryCost
	refs     []resourcev2.ResourceReference
	next     *string
	coverage string
	failure  string
	invalid  bool // The host refused the page; the provider did not fail.
}

func (page *estateInventoryPage) sourcePage() resourcev2.SourcePage {
	var out resourcev2.SourcePage
	out.Records = make([]resourcev2.Record, len(page.refs))
	for i := range page.refs {
		out.Records[i].Reference = page.refs[i]
	}
	out.NextCursor, out.Coverage.Kind = page.next, page.coverage
	return out
}

func (key *estateInventoryPageKey) cost(page resourcev2.SourcePage) estateInventoryCost {
	scope := &key.scope
	cost := estateInventoryCost{entries: 1 + len(page.Records), bytes: estateInventoryEntryBytes +
		len(scope.pluginID) + len(scope.connectionID) + len(scope.resourceKey) + len(scope.authority) +
		len(scope.provider) + len(scope.operation) + len(scope.queryScope) + len(scope.generationID) +
		len(scope.kindName) + len(scope.catalog.revision) + len(key.representation) + len(page.Coverage.Kind)}
	if page.NextCursor != nil {
		cost.bytes += len(*page.NextCursor)
	}
	for i := range page.Records {
		ref := &page.Records[i].Reference
		addr := &ref.Address
		cost.bytes += estateInventoryRefBytes + len(addr.Provider) + len(addr.Authority) + len(addr.Type) + len(addr.ID)
		if ref.Incarnation != nil {
			cost.bytes += len(*ref.Incarnation)
		}
		cost.bytes += estateInventoryScopeBytes * cap(addr.Scope)
		if cost.bytes > estateInventorySharedBytes {
			break
		}
		for _, entry := range addr.Scope {
			cost.bytes += len(entry.Dimension) + len(entry.Value)
		}
	}
	return cost
}

type estateInventoryCatalogKey struct {
	generation string
	epoch      uint64
	grant      [sha256.Size]byte
}

type estateInventorySharedCatalog struct {
	catalog   resourcev2.Catalog
	read      uint64 // the number of the read that got it
	refreshed bool
}

type estateInventoryValuesKey struct {
	estateInventoryCatalogKey
	catalog   [sha256.Size]byte
	dimension string
}

type estateInventoryShare struct {
	live   context.Context
	end    context.CancelFunc
	budget *estateInventoryBudget

	mu       sync.Mutex
	multiple bool
	pass     uint64
	wave     uint64
	serial   uint64
	pageCost estateInventoryCost
	planCost estateInventoryCost
	pages    map[estateInventoryPageKey]*estateInventoryPage
	catalogs map[estateInventoryCatalogKey]estateInventorySharedCatalog
	values   map[estateInventoryValuesKey][]string
}

func newEstateInventoryShare(parent context.Context, budget *estateInventoryBudget) *estateInventoryShare {
	share := new(estateInventoryShare)
	share.live, share.end = context.WithCancel(parent)
	share.budget = budget
	return share
}

func (share *estateInventoryShare) setMultiple(multiple bool) {
	share.mu.Lock()
	defer share.mu.Unlock()
	share.multiple = multiple
	if !multiple {
		share.resetLocked()
	}
}

func (share *estateInventoryShare) reset() {
	share.mu.Lock()
	defer share.mu.Unlock()
	share.resetLocked()
}

func (share *estateInventoryShare) resetLocked() {
	share.pass++
	share.budget.release(&share.pageCost, share.pageCost)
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
	share.budget.release(&share.planCost, share.planCost)
	share.catalogs, share.values = nil, nil
}

func (share *estateInventoryShare) close() {
	share.end()
	share.setMultiple(false)
}

// reach is the context of a read of the provider that the windows of the route share. It carries what ctx carries and ends at ctx's deadline, with the plugin, and when the route has no window
// left, but not with the window that asked for it: another window may wait for the answer.
func (share *estateInventoryShare) reach(ctx, plugin context.Context) (context.Context, context.CancelFunc) {
	base, stopDeadline := context.WithoutCancel(ctx), context.CancelFunc(func() {})
	if deadline, ok := ctx.Deadline(); ok {
		base, stopDeadline = context.WithDeadline(base, deadline)
	}
	reach, cancel := context.WithCancel(base)
	stopLive, stopPlugin := context.AfterFunc(share.live, cancel), context.AfterFunc(plugin, cancel)
	if share.live.Err() != nil || plugin.Err() != nil {
		cancel()
	}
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
	if page != nil && time.Since(page.point.at) >= estateInventoryRefresh {
		share.dropPageLocked(key, page)
		page = nil
	}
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

func (share *estateInventoryShare) dropPageLocked(key estateInventoryPageKey, page *estateInventoryPage) {
	delete(share.pages, key)
	share.budget.release(&share.pageCost, page.cost)
}

// Replace even an answer that no longer fits: the old answer is stale.
func (share *estateInventoryShare) keep(input estateInventoryShared, point estateInventoryReadPoint, page resourcev2.SourcePage, failure string, invalid bool) uint64 {
	share.mu.Lock()
	defer share.mu.Unlock()
	if !share.multiple || share.pass != input.pass {
		return 0
	}
	if old := share.pages[input.key]; old != nil {
		share.dropPageLocked(input.key, old)
	}
	if time.Since(point.at) >= estateInventoryRefresh {
		return 0
	}
	cost := input.key.cost(page)
	cost.bytes += len(failure)
	if !share.budget.reserve(&share.pageCost, cost) {
		return 0
	}
	kept := new(estateInventoryPage)
	kept.point, kept.cost = point, cost
	kept.next, kept.coverage = page.NextCursor, page.Coverage.Kind
	kept.failure, kept.invalid = strings.Clone(failure), invalid
	kept.refs = make([]resourcev2.ResourceReference, len(page.Records))
	for i := range page.Records {
		kept.refs[i] = page.Records[i].Reference
	}
	if share.pages == nil {
		share.pages = make(map[estateInventoryPageKey]*estateInventoryPage)
	}
	share.serial++
	kept.seq = share.serial
	share.pages[input.key] = kept
	return kept.seq
}

// A catalog contains nested slices and optional descriptors. Charge a
// conservative slot for each field plus text, including room for slice
// growth. Skip unbounded backing storage and maps rather than retaining
// provider data of unknown size. This walk never copies the catalog.
func (cost *estateInventoryCost) catalogFits(v reflect.Value, depth int) bool {
	const slot = 64
	cost.bytes += slot
	if cost.bytes > estateInventorySharedBytes || depth > inventoryCatalogProofDepth {
		return false
	}
	switch {
	case v.Kind() == reflect.String:
		cost.bytes += v.Len()
	case v.Kind() == reflect.Pointer && !v.IsNil():
		return cost.catalogFits(v.Elem(), depth+1)
	case v.Kind() == reflect.Struct:
		for i := range v.NumField() {
			if !cost.catalogFits(v.Field(i), depth+1) {
				return false
			}
		}
	case v.Kind() == reflect.Slice:
		if v.Cap()-v.Len() > v.Len() || v.Len() > (estateInventorySharedBytes-cost.bytes)/slot {
			return false
		}
		for i := range v.Len() {
			if !cost.catalogFits(v.Index(i), depth+1) {
				return false
			}
		}
	case v.Kind() == reflect.Map:
		return v.IsNil()
	}
	return cost.bytes <= estateInventorySharedBytes
}

// A refresh must never be answered by an ordinary observation.
func (share *estateInventoryShare) readCatalog(ctx, plugin context.Context, key estateInventoryCatalogKey, refresh bool, read func(context.Context) (resourcev2.Catalog, uint64, error)) (resourcev2.Catalog, uint64, error) {
	if share == nil {
		return read(ctx)
	}
	share.mu.Lock()
	held, ok := share.catalogs[key]
	if ok && refresh && !held.refreshed {
		share.endPlanningLocked()
		ok = false
	}
	wave := share.wave
	share.mu.Unlock()
	if ok {
		return held.catalog, held.read, nil
	}
	reach, release := share.reach(ctx, plugin)
	defer release()
	catalog, number, err := read(reach)
	if err != nil {
		return catalog, number, err
	}
	share.mu.Lock()
	eligible := share.multiple && share.wave == wave
	share.mu.Unlock()
	cost := estateInventoryCost{entries: 1, bytes: estateInventoryEntryBytes + len(key.generation)}
	if !eligible || !cost.catalogFits(reflect.ValueOf(catalog), 0) {
		return catalog, number, nil
	}
	share.mu.Lock()
	if share.wave == wave && share.budget.reserve(&share.planCost, cost) {
		if share.catalogs == nil {
			share.catalogs = make(map[estateInventoryCatalogKey]estateInventorySharedCatalog)
		}
		share.catalogs[key] = estateInventorySharedCatalog{catalog: catalog, read: number, refreshed: refresh}
	}
	share.mu.Unlock()
	return catalog, number, nil
}

// Discovery results are immutable. Do not copy an unbounded provider reply
// just to find out that it cannot be shared.
func (share *estateInventoryShare) readValues(ctx, plugin context.Context, key estateInventoryValuesKey, read func(context.Context) ([]string, error)) ([]string, error) {
	if share == nil {
		return read(ctx)
	}
	share.mu.Lock()
	wave := share.wave
	held, ok := share.values[key]
	share.mu.Unlock()
	if ok {
		return held, nil
	}
	reach, release := share.reach(ctx, plugin)
	defer release()
	values, err := read(reach)
	if err != nil {
		return values, err
	}
	if cap(values) > estateInventoryScopeValuesBudget/estateInventoryValueBytes {
		return values, nil
	}
	cost := estateInventoryCost{entries: 1 + len(values), bytes: estateInventoryEntryBytes + len(key.generation) + len(key.dimension) + cap(values)*estateInventoryValueBytes}
	for _, value := range values {
		cost.bytes += len(value)
		if cost.bytes > estateInventoryScopeValuesBudget {
			return values, nil
		}
	}
	share.mu.Lock()
	if share.multiple && share.wave == wave && share.budget.reserve(&share.planCost, cost) {
		if share.values == nil {
			share.values = make(map[estateInventoryValuesKey][]string)
		}
		share.values[key] = values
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

func (run *inventorySearchRun) pageKey(ctx context.Context, provider ResourceProvider, request resourcev2.EnumerateRequest) (estateInventoryPageKey, bool) {
	var key estateInventoryPageKey
	if run == nil || run.share == nil || run.proof == nil {
		return key, false
	}
	grant, ok := estateInventoryGrant(ctx, provider, request.Target.Route)
	if !ok {
		return key, false
	}
	key.grant = grant
	key.scope, key.representation = run.scope.key, run.scope.representation
	key.scope.inventoryEpoch = 0
	key.proof, key.pageSize = run.proof.digest, request.PageSize
	if request.Cursor != nil {
		key.cursor, key.continued = sha256.Sum256([]byte(*request.Cursor)), true
	}
	return key, true
}

// reach gives the context in which the scan of this window reads the provider.
func (search *enumerationObservation) reach(ctx context.Context, generation *pluginState) (context.Context, context.CancelFunc) {
	if !search.shared.ok {
		return ctx, func() {}
	}
	return search.inventory.share.reach(ctx, generation.ctx)
}

// sharedInventoryPage looks for the page in what the route's windows have read in this pass. It is used where the scan of the window is current for the plan it was made from. Whether this window
// may have it is decided by the caller, by the admission that every window passes for every page.
func (c *controller) sharedInventoryPage(ctx context.Context, provider ResourceProvider, generation *pluginState, run *inventorySearchRun, request resourcev2.EnumerateRequest) estateInventoryShared {
	var shared estateInventoryShared
	key, ok := run.pageKey(ctx, provider, request)
	if !ok {
		return shared
	}
	shared.key, shared.ok = key, true
	page, pass := run.share.lookup(key, run.sharedFloor)
	shared.pass = pass
	if page == nil || run.mutatedSince(page.point) {
		return shared
	}
	if current, err := c.inventoryCatalogAuthorityCurrent(ctx, generation, run); err == nil && current {
		shared.page = page
	}
	return shared
}

// keepPage keeps what this window has read from the provider for the windows that come to the page after it.
func (search *enumerationObservation) keepPage(page resourcev2.SourcePage) {
	if search.shared.ok {
		search.inventory.share.keep(search.shared, search.inventory.point, page, "", false)
	}
}

// Retain only the failure class used by admission and retries, never a
// provider error graph, response body or canceled read.
func (search *enumerationObservation) keepFailure(cut bool, err error, invalid bool) {
	if !search.shared.ok || cut {
		return
	}
	code := estateInventoryErrorCode(err)
	if !resourcev2.IsErrorCode(code) {
		return
	}
	var empty resourcev2.SourcePage
	if seq := search.inventory.share.keep(search.shared, search.inventory.point, empty, code, invalid); seq != 0 {
		search.inventory.sharedFloor = seq
	}
}

// handOffPage gives this window the page that another window read: the same checks and the same write as for a page it read itself, and no call to the provider.
func (c *controller) handOffPage(ctx context.Context, pluginID string, generation *pluginState, request resourcev2.EnumerateRequest, search *enumerationObservation, admission *inventoryPageAdmission) (HostSourcePage, error) {
	var empty HostSourcePage
	shared, run := search.shared.page, search.inventory
	run.replayed = true
	if shared.failure != "" {
		run.sharedFloor = shared.seq
		failure := resourcev2.NewError(shared.failure, "Inventory enumeration failed.")
		if !shared.invalid {
			search.failure(ctx, c, pluginID, generation, request.Target, failure)
		}
		return empty, failure
	}
	if err := c.currentGeneration(ctx, pluginID, generation); err != nil {
		return empty, err
	}
	// A continuation read by this window still follows the original cursor.
	if shared.point.run < run.point.run {
		run.point = shared.point
	}
	return c.admitInventoryPage(ctx, run, shared.sourcePage(), admission)
}

// admitInventoryPage writes the names of a page to the store of the window, wherever the page came from.
func (c *controller) admitInventoryPage(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage, admission *inventoryPageAdmission) (HostSourcePage, error) {
	var out HostSourcePage
	var err error
	if *admission, err = c.observeInventoryPage(ctx, run, page); err != nil {
		return out, err
	}
	out.SourcePage = sourcePageMetadata(page)
	return out, nil
}
