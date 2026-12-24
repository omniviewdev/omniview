package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// DefaultEstateInventoryWorkers is the normal cross-route concurrency.
	DefaultEstateInventoryWorkers = 3
	// MaxEstateInventoryWorkers caps concurrent native operations.
	MaxEstateInventoryWorkers = 8
	// DefaultEstateInventoryPageSize is the normal native page size.
	DefaultEstateInventoryPageSize = 128
	// MaxEstateInventoryPageSize caps the records processed by a page commit.
	MaxEstateInventoryPageSize = resourcev2.MaxPageRecords
	// DefaultEstateInventoryPagePace is the normal gap between route operations.
	DefaultEstateInventoryPagePace = 10 * time.Millisecond
	// MinEstateInventoryPagePace keeps a native route paced even at the fastest setting.
	MinEstateInventoryPagePace = time.Millisecond
	// MaxEstateInventoryPagePace caps configured idle time between route operations.
	MaxEstateInventoryPagePace = time.Second
	// DefaultEstateInventoryPageWait is how long the first scan of a connection waits for a page to load through it.
	DefaultEstateInventoryPageWait = 10 * time.Second

	estateInventoryMaxBatches      = 256 // window × started route
	estateInventoryMaxScopes       = 2048
	estateInventoryMaxOwnerBatches = estateInventoryMaxBatches / 2
	estateInventoryMaxOwnerScopes  = estateInventoryMaxScopes / 2
	estateInventoryMaxPages        = 2048
	estateInventoryBackoff         = 100 * time.Millisecond
	estateInventoryPageLimit       = 10 * time.Second // A page that has not loaded by then no longer pauses the scan.
	estateInventoryMaxBackoff      = time.Minute
	estateInventoryRefresh         = 2 * time.Minute
	estateInventoryMinScanDuration = 2 * time.Minute
	estateInventoryPruneInterval   = 30 * time.Second
	estateInventoryTimeout         = 8 * time.Second
	estateInventoryRetries         = 2
)

// EstateInventoryRule optionally narrows acquisition for one exact type.
// Scope explicitly binds all dimensions except PartitionDimension, if set. That
// dimension is split into singleton selections of the advertised scope values;
// an explicit OneOf constraint on it intersects, never expands, those values.
// Query-only dimensions may explicitly use Any. A partition or fixed singleton
// must bind a dimension verified by native record identity.
type EstateInventoryRule struct {
	PluginID, ResourceType, Representation, PartitionDimension string
	Scope                                                      resourcev2.QueryScope
}

// EstateInventoryPolicy optionally narrows the catalog defaults for a plugin.
// A nil policy or nil result uses the catalog. An explicit empty result denies
// background acquisition for that plugin. Nonempty results replace its defaults.
// Policies read host state only and return immutable rules.
type EstateInventoryPolicy func(pluginID string) []EstateInventoryRule

// EstateInventoryOptions tunes native acquisition within host limits. Zero
// selects the default for each field but PageWait, where it waits for no page.
type EstateInventoryOptions struct {
	Workers  int
	PageSize int
	PagePace time.Duration
	// PageWait is how long the first scan of a connection waits for a page to load through it.
	PageWait time.Duration
}

func normalizedEstateInventoryOptions(options []EstateInventoryOptions) EstateInventoryOptions {
	out := EstateInventoryOptions{Workers: DefaultEstateInventoryWorkers, PageSize: DefaultEstateInventoryPageSize, PagePace: DefaultEstateInventoryPagePace, PageWait: 0}
	if len(options) != 0 {
		option := options[0]
		if option.Workers > 0 {
			out.Workers = min(option.Workers, MaxEstateInventoryWorkers)
		}
		if option.PageSize > 0 {
			out.PageSize = min(option.PageSize, MaxEstateInventoryPageSize)
		}
		if option.PagePace > 0 {
			out.PagePace = min(max(option.PagePace, MinEstateInventoryPagePace), MaxEstateInventoryPagePace)
		}
		out.PageWait = max(0, option.PageWait)
	}
	return out
}

// EstateInventoryReport contains counts only. Exhausted is cursor exhaustion
// without a known acquisition/retention limit, not proof of resource absence.
// Pages and Records count accepted page responses, including omitted records.
// Partial includes route batches omitted by scheduler limits.
type EstateInventoryReport struct {
	Enabled                                                                 bool
	Windows, Routes, Pending, Running, Exhausted, Partial, Denied, Retained int
	PeakRunning, PeakRouteRunning                                           int
	Pages, Records, Omitted, Retries, Resets, Refreshes, Canceled, Limited  uint64
	Saturations                                                             uint64
}

// EstateInventory runs bounded native work for attached window principals. One
// worker slot is released after each setup or page, not after a cursor chain.
// A route keeps its slot until canceled work returns, including across restart.
type EstateInventory struct {
	ctrl         *controller
	policy       EstateInventoryPolicy
	options      EstateInventoryOptions
	scanDuration time.Duration
	ctx          context.Context
	cancel       context.CancelFunc

	// Attachments serialize epoch activation/deactivation outside mu. mu never
	// enters controller lifecycle or admission locks; route retirement can call
	// into this scheduler while holding the native route fence.
	attachments              sync.Mutex
	mu                       sync.Mutex
	windows                  map[string]*estateInventoryWindow
	lanes                    map[observedSearchRouteKey]*estateInventoryLane
	pages                    map[observedSearchRouteKey][]*estateInventoryPageLoad
	shared                   estateInventoryBudget
	serial                   uint64
	batches, scopes, running int
	closed                   bool
	saturatedUntil           time.Time
	counts                   EstateInventoryReport
	changed                  chan struct{}
	discover, wake, prune    chan struct{}
	unsubscribe              func()
}

type estateInventoryWindow struct {
	principal                        invocation.Principal
	epoch                            uint64
	ctx                              context.Context
	cancel                           context.CancelFunc
	stop                             func() bool
	batches, scopes, omittedBatches  int
	saturatedUntil, reportedPressure time.Time
}

type estateInventoryLane struct {
	key            observedSearchRouteKey
	batches        map[string]*estateInventoryBatch
	active         *estateInventoryJob
	ready          time.Time
	held           time.Time // The first scan starts then, or once a page has loaded.
	backoff        time.Duration
	created, turn  uint64
	start          uint64
	stopped        bool
	catalogRefresh estateInventoryCatalogRefresh
	// refused names the types whose whole scope the provider refused to list, so they are listed by the values of their scope. It is replaced, never changed.
	refused map[string]struct{}
	// share is what the provider answered to the windows of this route in the pass that is under way.
	share *estateInventoryShare
}

type estateInventoryBatch struct {
	window                   *estateInventoryWindow
	lane                     *estateInventoryLane
	share                    *estateInventoryShare // Pinned until this batch's last dispatched job returns.
	admission                catalogAdmission
	rules                    []EstateInventoryRule
	ctx                      context.Context
	cancel                   context.CancelFunc
	planner                  estateInventoryJob
	jobs                     []*estateInventoryJob
	catalog                  estateInventoryCatalogLifecycle
	refresh                  time.Time
	timedRefresh             bool
	replans, partial, denied int
	scopeBudget              int
	floor                    uint64 // The last answer of the route's pass that a scan of this window has put behind it.
	typeTurn                 estateInventoryTypeTurn
	cold                     estateInventoryColdCoverage
	partitionCursors         map[string]estateInventoryPartitionCursor
	refreshOnly              bool
	refused                  map[string]struct{} // The lane's when the planner was dispatched.
}

type estateInventoryState uint8

const (
	estateInventoryIdle estateInventoryState = iota
	estateInventoryPending
	estateInventoryRunning
	estateInventoryExhausted
	estateInventoryPartial
	estateInventoryDenied
)

type estateInventoryJob struct {
	scope                                estateInventoryScope
	state                                estateInventoryState
	ready                                time.Time
	turn                                 uint64
	start                                uint64
	cursor                               *string
	seen                                 [][32]byte
	pages, retries, resets               int
	position, lastAdmitted, refreshLimit int
	incomplete                           bool
	run                                  *inventorySearchRun
}

// ConfigureEstateInventory installs one scheduler for this controller. Host
// composition calls it at startup; a second call returns the original instance.
func (c *controller) ConfigureEstateInventory(policy EstateInventoryPolicy, options ...EstateInventoryOptions) *EstateInventory {
	if existing := c.estateInventory.Load(); existing != nil {
		return existing
	}
	s := new(EstateInventory)
	s.ctrl, s.policy = c, policy
	s.options = normalizedEstateInventoryOptions(options)
	s.scanDuration = max(estateInventoryMinScanDuration, estateInventoryPacedScan(estateInventoryMaxPages, s.options.PagePace)+estateInventoryTimeout)
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.windows = make(map[string]*estateInventoryWindow)
	s.lanes = make(map[observedSearchRouteKey]*estateInventoryLane)
	s.pages = make(map[observedSearchRouteKey][]*estateInventoryPageLoad)
	s.discover, s.wake, s.prune = make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	s.attachments.Lock()
	defer s.attachments.Unlock()
	if !c.estateInventory.CompareAndSwap(nil, s) {
		s.cancel()
		return c.estateInventory.Load()
	}
	st := &c.searchObservations
	st.mu.Lock()
	st.inventoryMaintenance = s.prune
	st.mu.Unlock()
	s.unsubscribe = c.OnInventoryChange(func() { signalEstateInventory(s.discover) })
	go s.loop()
	go s.maintain()
	return s
}

// Attach takes a native window's lifetime context, not a renderer request.
// The returned release is idempotent; closing the context also retires the work.
func (s *EstateInventory) Attach(ctx context.Context) (func(), error) {
	if s == nil {
		return func() {}, nil
	}
	var target invocation.Target
	ctx, err := s.ctrl.admit(ctx, inventoryAttachOperation, target)
	if err != nil {
		return nil, err
	}
	request, _ := invocation.FromContext(ctx)
	principal := request.Principal()
	if principal.Kind() != invocation.KindWindow {
		return nil, resourcev2.NewError("FORBIDDEN", "Inventory requires a native window principal.")
	}
	s.attachments.Lock()
	defer s.attachments.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, resourcev2.NewError("UNAVAILABLE", "Inventory is closed.")
	}
	if w := s.windows[principal.Owner()]; w != nil {
		s.mu.Unlock()
		return func() { s.detach(w) }, nil
	}
	s.serial++
	epoch := s.serial
	s.mu.Unlock()
	if ctx.Err() != nil || !s.ctrl.setInventorySearchEpoch(principal, epoch, true) {
		if !s.ctrl.searchObservations.inventoryReady() {
			return nil, errInventoryStorage
		}
		return nil, resourcev2.NewError("UNAVAILABLE", "Window inventory has retired.")
	}
	ctx, cancel := context.WithCancel(ctx)
	w := new(estateInventoryWindow)
	w.principal, w.epoch, w.ctx, w.cancel = principal, epoch, ctx, cancel
	s.mu.Lock()
	s.windows[principal.Owner()] = w
	w.stop = context.AfterFunc(ctx, func() { s.detach(w) })
	s.changedLocked()
	s.mu.Unlock()
	signalEstateInventory(s.discover)
	return func() { s.detach(w) }, nil
}

func (s *EstateInventory) retireOwner(owner string) {
	if s == nil {
		return
	}
	s.attachments.Lock()
	defer s.attachments.Unlock()
	s.mu.Lock()
	w := s.windows[owner]
	s.mu.Unlock()
	if w != nil {
		s.detachLocked(w)
	}
}

func (s *EstateInventory) detach(w *estateInventoryWindow) {
	s.attachments.Lock()
	defer s.attachments.Unlock()
	s.detachLocked(w)
}

func (s *EstateInventory) detachLocked(w *estateInventoryWindow) {
	s.mu.Lock()
	owner := w.principal.Owner()
	if s.windows[owner] != w {
		s.mu.Unlock()
		return
	}
	w.stop()
	w.cancel()
	delete(s.windows, owner)
	for _, lane := range s.lanes {
		if batch := lane.batches[owner]; batch != nil {
			s.removeBatchLocked(batch)
		}
	}
	s.changedLocked()
	s.mu.Unlock()
	s.ctrl.setInventorySearchEpoch(w.principal, w.epoch, false)
	signalEstateInventory(s.discover)
}

// Close cancels all work and releases its window epochs. It does not wait for
// wedged providers; canceled jobs cannot deliver or free a slot prematurely.
func (s *EstateInventory) Close() {
	if s == nil {
		return
	}
	s.attachments.Lock()
	defer s.attachments.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.cancel()
	windows := s.windows
	s.windows = nil
	for _, w := range windows {
		w.stop()
		w.cancel()
	}
	for _, lane := range s.lanes {
		for _, batch := range lane.batches {
			s.removeBatchLocked(batch)
		}
	}
	s.changedLocked()
	s.mu.Unlock()
	if s.unsubscribe != nil {
		s.unsubscribe()
	}
	for _, w := range windows {
		s.ctrl.setInventorySearchEpoch(w.principal, w.epoch, false)
	}
}

// Changed returns a channel closed by the next scheduler change. Native
// diagnostics can read this before Report to wait without polling providers.
func (s *EstateInventory) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.changed
}

func (r *EstateInventoryReport) add(state estateInventoryState, partial bool) {
	switch state {
	case estateInventoryPending:
		r.Pending++
	case estateInventoryExhausted:
		if !partial {
			r.Exhausted++
		} else {
			r.Partial++
		}
	case estateInventoryPartial:
		r.Partial++
	case estateInventoryDenied:
		r.Denied++
	case estateInventoryIdle, estateInventoryRunning:
		// Running work is counted across the whole scheduler, including retirement.
		return
	}
}

func signalEstateInventory(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *EstateInventory) changedLocked() {
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

// retireRoute returns whether inventory had already observed the route stop.
func (s *EstateInventory) retireRoute(pluginID, connection string) bool {
	if s == nil {
		return false
	}
	var stopped bool
	s.mu.Lock()
	if lane := s.lanes[observedSearchRouteKey{pluginID, connection}]; lane != nil {
		stopped = lane.stopped
		for _, batch := range lane.batches {
			s.removeBatchLocked(batch)
		}
		s.changedLocked()
	}
	s.mu.Unlock()
	signalEstateInventory(s.discover)
	return stopped
}

// Called at the host's successful start commit, under the native route fence.
func (s *EstateInventory) connectionReady(pluginID, connection string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[observedSearchRouteKey{pluginID, connection}]
	if lane == nil {
		return
	}
	lane.start++
	if lane.backoff != 0 {
		lane.backoff = 0
		lane.ready = time.Now().Add(s.options.PagePace)
		signalEstateInventory(s.wake)
	}
	// A page read before the start is not evidence after it, whoever asks.
	lane.share.reset()
	if !lane.stopped {
		return
	}
	lane.stopped = false
	s.beginLaneLocked(lane)
	var refresh estateInventoryCatalogRefresh
	lane.catalogRefresh = refresh
	for _, batch := range lane.batches {
		batch.replans = 0
		s.enqueuePlanLocked(batch, time.Time{})
	}
	s.changedLocked()
	signalEstateInventory(s.wake)
}

func (s *EstateInventory) removeBatchLocked(batch *estateInventoryBatch) {
	batch.cancel()
	s.saturatedUntil = time.Time{}
	batch.window.saturatedUntil = time.Time{}
	s.revokeBatchLocked(batch)
	s.scopes -= len(batch.jobs)
	s.batches--
	batch.window.scopes -= len(batch.jobs)
	batch.window.batches--
	lane := batch.lane
	delete(lane.batches, batch.window.principal.Owner())
	if len(lane.batches) == 0 {
		lane.share.close()
	} else {
		if len(lane.batches) == 1 {
			lane.share.setMultiple(false)
		}
		s.quietLaneLocked(lane)
	}
	s.dropLaneLocked(lane)
	s.counts.Canceled++
}

func (s *EstateInventory) dropLaneLocked(lane *estateInventoryLane) {
	if lane.active == nil && len(lane.batches) == 0 {
		delete(s.lanes, lane.key)
	}
}

// quietLaneLocked ends what a route's windows shared when none of them needs it any more: the planning wave when no window is planning, and the pass when none has work left, so that the next
// one reads the provider again.
func (s *EstateInventory) quietLaneLocked(lane *estateInventoryLane) {
	if lane.active != nil {
		return
	}
	planning, scanning := false, false
	for _, batch := range lane.batches {
		planning = planning || batch.planner.state == estateInventoryPending || batch.planner.state == estateInventoryRunning
		scanning = scanning || batch.planner.state == estateInventoryIdle && batch.hasScopeWork()
	}
	switch {
	case planning:
	case scanning:
		lane.share.endPlanning()
	default:
		lane.share.reset()
	}
}

func (s *EstateInventory) loop() {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		timer.Stop()
		next := s.dispatch()
		var tick <-chan time.Time
		if !next.IsZero() {
			timer.Reset(time.Until(next))
			tick = timer.C
		}
		select {
		case <-s.ctx.Done():
			return
		case <-s.discover:
			s.reconcile()
		case <-s.wake:
		case <-tick:
		}
	}
}

func (s *EstateInventory) maintain() {
	ticker := time.NewTicker(estateInventoryPruneInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-ticker.C:
			s.pruneInventory(now)
		case <-s.prune:
			s.pruneInventory(time.Now())
		}
	}
}

func (s *EstateInventory) pruneInventory(now time.Time) {
	st := &s.ctrl.searchObservations
	st.mu.Lock()
	if !st.inventoryReadyLocked() {
		st.mu.Unlock()
		return
	}
	st.pruneInventoryScopesLocked(now)
	disk := st.inventory
	retired := st.inventoryRetired
	st.inventoryRetired = nil
	st.mu.Unlock()
	if len(retired) != 0 {
		err := disk.RetirePartitions(s.ctx, retired)
		st.mu.Lock()
		switch {
		case st.inventory != disk:
		case err == nil:
			st.inventoryRetiring -= len(retired)
		case errors.Is(err, namesearch.ErrDiskQuota):
			st.inventoryRetired = append(st.inventoryRetired, retired...)
		case s.ctx.Err() == nil:
			st.failInventoryLocked()
		}
		ready := st.inventoryReadyLocked()
		st.mu.Unlock()
		if !ready {
			return
		}
	}
	if err := disk.Prune(s.ctx, now); err != nil && !errors.Is(err, namesearch.ErrDiskQuota) && s.ctx.Err() == nil {
		st.mu.Lock()
		if st.inventory == disk {
			st.failInventoryLocked()
		}
		st.mu.Unlock()
	}
}

func (s *EstateInventory) reconcile() {
	s.mu.Lock()
	idle := s.closed || len(s.windows) == 0
	s.mu.Unlock()
	if idle {
		return
	}
	c := s.ctrl
	routes := c.estateInventoryRoutes(s.policy)
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.retireStaleBatchesLocked(routes)
	for _, w := range s.windows {
		w.omittedBatches = 0
	}
	for _, route := range routes {
		if c.estateInventoryStartedLocked(route.key, route.admission) {
			for owner, w := range s.windows {
				s.addBatchLocked(route, owner, w)
			}
		}
	}
	for _, w := range s.windows {
		s.ctrl.setEstateInventoryBatchLimited(w.principal, w.epoch, w.omittedBatches != 0)
	}
	s.changedLocked()
}

// Called with the plugin and scheduler fences held, in that order.
func (s *EstateInventory) retireStaleBatchesLocked(routes []estateInventoryRoute) {
	for _, lane := range s.lanes {
		index, eligible := slices.BinarySearchFunc(routes, lane.key, func(route estateInventoryRoute, key observedSearchRouteKey) int {
			return compareEstateInventoryRoutes(route.key, key)
		})
		for _, batch := range lane.batches {
			if !eligible || batch.ctx.Err() != nil || !s.ctrl.estateInventoryStartedLocked(lane.key, batch.admission) ||
				routes[index].admission != batch.admission || !slices.EqualFunc(routes[index].rules, batch.rules, sameEstateInventoryRule) {
				s.removeBatchLocked(batch)
			}
		}
	}
}

func (s *EstateInventory) addBatchLocked(route estateInventoryRoute, owner string, w *estateInventoryWindow) {
	lane := s.lanes[route.key]
	if w.ctx.Err() != nil || (lane != nil && lane.batches[owner] != nil) {
		return
	}
	if s.batches == estateInventoryMaxBatches || w.batches == estateInventoryMaxOwnerBatches {
		w.omittedBatches++
		s.counts.Limited++
		return
	}
	if lane == nil {
		s.serial++
		lane = new(estateInventoryLane)
		lane.key, lane.created = route.key, s.serial
		lane.batches = make(map[string]*estateInventoryBatch)
		s.lanes[route.key] = lane
	}
	// A canceled job can still own the worker slot when a new window joins.
	// It must never inherit the new window's provider lifetime.
	switch len(lane.batches) {
	case 0:
		lane.share = newEstateInventoryShare(s.ctx, &s.shared)
		s.beginLaneLocked(lane)
	case 1:
		lane.share.setMultiple(true)
	}
	batch := new(estateInventoryBatch)
	batch.share = lane.share
	batch.window, batch.lane, batch.admission, batch.rules = w, lane, route.admission, route.rules
	batch.ctx, batch.cancel = context.WithCancel(w.ctx)
	lane.batches[owner] = batch
	s.batches++
	w.batches++
	if lane.stopped {
		batch.planner.state = estateInventoryPartial
		s.ctrl.markEstateInventoryLimited(w.principal, w.epoch)
		return
	}
	s.enqueueLocked(&batch.planner, time.Time{})
}

func (s *EstateInventory) enqueueLocked(j *estateInventoryJob, ready time.Time) {
	s.serial++
	j.turn, j.ready, j.state = s.serial, ready, estateInventoryPending
}

func (s *EstateInventory) enqueuePlanLocked(batch *estateInventoryBatch, ready time.Time) {
	var fresh estateInventoryJob
	batch.planner = fresh
	batch.catalog.checkOnly = false
	s.enqueueLocked(&batch.planner, ready)
}

func (s *EstateInventory) dispatch() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	for !s.closed && s.running < s.options.Workers {
		now := time.Now()
		batch, job, next := s.nextLocked(now)
		if job == nil {
			return next
		}
		s.serial++
		batch.lane.turn, batch.lane.active = s.serial, job
		job.state, job.start = estateInventoryRunning, batch.lane.start
		if job == &batch.planner {
			batch.scopeBudget = min(estateInventoryScopesPerRoute, estateInventoryMaxScopes/s.batches, estateInventoryMaxOwnerScopes/batch.window.batches)
			batch.refreshOnly = s.pressureUntilLocked(batch.window).After(now)
			batch.refused = batch.lane.refused
			batch.catalog.checkAt = now.Add(estateInventoryCatalogInterval)
		}
		s.running++
		s.counts.PeakRunning = max(s.counts.PeakRunning, s.running)
		s.counts.PeakRouteRunning = 1
		s.changedLocked()
		go s.work(batch, job)
	}
	return time.Time{}
}

// Choose the least recently served ready route, then its oldest queued job.
// Throttled routes and backing-off partitions do not block other lanes.
func (s *EstateInventory) nextLocked(now time.Time) (*estateInventoryBatch, *estateInventoryJob, time.Time) {
	var pick estateInventoryPick
	for _, lane := range s.lanes {
		if lane.active != nil || lane.stopped {
			continue
		}
		pick.held = s.heldLocked(lane)
		for _, batch := range lane.batches {
			s.considerBatchLocked(batch, now, &pick)
		}
	}
	return pick.batch, pick.job, pick.next
}

type estateInventoryPick struct {
	batch *estateInventoryBatch
	job   *estateInventoryJob
	next  time.Time
	held  time.Time // Until then the lane under consideration gives way to its pages, but not in its catalog checks.
}

func (s *EstateInventory) considerBatchLocked(batch *estateInventoryBatch, now time.Time, pick *estateInventoryPick) {
	if batch.ctx.Err() != nil {
		return
	}
	s.considerCatalogLocked(batch, now, pick)
	planner := &batch.planner
	if planner.state == estateInventoryPending {
		pick.consider(batch, planner, now)
		// A periodic check's retry backoff need not stop an existing scan.
		if !planner.ready.After(now) || !batch.catalogCheckPreservesPlan() {
			return
		}
	}
	if batch.refresh.After(now) {
		pick.next = earlierEstateInventory(pick.next, batch.refresh)
		return
	}
	until := s.pressureUntilLocked(batch.window)
	pressured := until.After(now)
	if planner.state != estateInventoryIdle && planner.state != estateInventoryPending {
		return
	}
	for _, candidate := range batch.jobs {
		if pressured && candidate.state == estateInventoryPending && candidate.position >= candidate.refreshLimit {
			s.limitForPressureLocked(batch, candidate, until)
			continue
		}
		pick.consider(batch, candidate, now)
	}
	s.finishBatchLocked(batch, now)
	if !batch.refresh.IsZero() {
		pick.next = earlierEstateInventory(pick.next, batch.refresh)
	}
}

func (pick *estateInventoryPick) consider(batch *estateInventoryBatch, candidate *estateInventoryJob, now time.Time) {
	if candidate.state != estateInventoryPending {
		return
	}
	lane := batch.lane
	ready := lane.ready
	if (candidate != &batch.planner || !batch.catalog.checkOnly) && pick.held.After(ready) {
		ready = pick.held
	}
	if candidate.ready.After(ready) {
		ready = candidate.ready
	}
	if ready.After(now) {
		pick.next = earlierEstateInventory(pick.next, ready)
		return
	}
	if pick.batch != nil {
		last := pick.batch.lane
		if lane.turn > last.turn || (lane.turn == last.turn && (lane.created > last.created || (lane == last && candidate.turn >= pick.job.turn))) {
			return
		}
	}
	pick.batch, pick.job = batch, candidate
}

func (s *EstateInventory) pressureUntilLocked(w *estateInventoryWindow) time.Time {
	if w.saturatedUntil.After(s.saturatedUntil) {
		return w.saturatedUntil
	}
	return s.saturatedUntil
}

func (s *EstateInventory) noteDiskPressureLocked(batch *estateInventoryBatch, job *estateInventoryJob, ownerOnly bool, now time.Time) {
	s.counts.Saturations++
	until := now.Add(estateInventoryRefresh)
	if ownerOnly {
		batch.window.saturatedUntil = until
	} else {
		s.saturatedUntil = until
	}
	s.limitForPressureLocked(batch, job, until)
}

func (s *EstateInventory) limitForPressureLocked(batch *estateInventoryBatch, job *estateInventoryJob, until time.Time) {
	s.counts.Limited++
	job.finish(estateInventoryPartial)
	w := batch.window
	if until.After(w.reportedPressure) {
		w.reportedPressure = until
		s.ctrl.markEstateInventoryLimited(w.principal, w.epoch)
	}
	s.changedLocked()
}

func earlierEstateInventory(current, candidate time.Time) time.Time {
	if current.IsZero() || candidate.Before(current) {
		return candidate
	}
	return current
}

func (s *EstateInventory) startRefreshLocked(batch *estateInventoryBatch, now time.Time) {
	// Continuations and retries are local. Only align ordinary scan timers;
	// never shorten another owner's pressure or planning backoff.
	normal := func(b *estateInventoryBatch) bool {
		// Another timer may have queued a catalog probe in this same
		// dispatch. A full plan subsumes the probe, but not a retry.
		probe := b.planner.state == estateInventoryPending && b.catalogCheckPreservesPlan() && b.planner.ready.IsZero()
		return b.timedRefresh && !b.refresh.IsZero() && (b.planner.state == estateInventoryIdle || probe) &&
			!s.pressureUntilLocked(b.window).After(now)
	}
	align := normal(batch)
	s.refreshBatchLocked(batch)
	if align {
		for _, other := range batch.lane.batches {
			if normal(other) {
				s.refreshBatchLocked(other)
			}
		}
	}
}

func (s *EstateInventory) refreshBatchLocked(batch *estateInventoryBatch) {
	batch.floor = batch.lane.share.mark()
	batch.refresh, batch.timedRefresh = time.Time{}, false
	batch.replans = 0
	s.enqueuePlanLocked(batch, time.Time{})
	s.counts.Refreshes++
	s.changedLocked()
}
