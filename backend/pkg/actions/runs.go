package actions

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	actionAttachTimeout       = 10 * time.Second
	actionTerminalRetention   = 30 * time.Second
	actionObservationLifetime = 10 * time.Minute
	actionStartupTimeout      = 30 * time.Second
	// A write's first event waits on the server's own admission, which may be as slow as any write that is one call.
	actionWriteStartupTimeout = time.Minute
	actionSnapshotBudget      = 64 * 1024
	actionRealmQuota          = 32
	actionTotalQuota          = 64
	// outlivedQuota is how many members of batches go on without their batch, over all windows. They take no place of the two above.
	outlivedQuota = 2 * maxBulkTargets
	// actionGrantQuota is the most runs one grant has in flight at once, from the hub's admission of a run to its outcome, whatever scopes make the runs. A grant is
	// for one connection, and a runner that wants more than this waits for a run to end.
	actionGrantQuota = 8

	maxActionSnapshotSequence     = 1<<53 - 1 // Largest safe JavaScript integer.
	actionObservationLostRecovery = "none"
)

// accessRealmQuota is the most provider access calls one caller has running at once, counted until the provider returns
// and not until the host stops waiting: a provider that never answers can hold this many and no more. It is separate
// from the previews' bound, so that open menus cannot take a preview's slot.
const accessRealmQuota = 4

// ActionEventDTO is a validated event safe to deliver to an action observer.
type ActionEventDTO struct {
	Type     sdkaction.EventType              `json:"type"`
	Data     *resourcev2.Value                `json:"data,omitempty"`
	Error    *apperror.AppError               `json:"error,omitempty"`
	Activity *resourcev2.ActivityPresentation `json:"activity,omitempty"`
	// Run is how the run stands, apart from Activity: only the activity of the action takes it. It is in no JSON, so that no window,
	// agent or store that a snapshot is sent to gets a producer's log.
	Run *resourcev2.ActivityRun `json:"-"`
	// refused says that the event is the provider's refusal of the action, made before the run reported anything ([refusedRun]). The activity of the action says it; no window reads it here.
	refused bool
	// wroteNothing says that the end of a run carries the plugin's proof that nothing was written.
	wroteNothing bool
	// notSent says that the error is the host's own refusal to send the action, whose words the record keeps ([apperror.NotSent]).
	notSent bool
}

// ActionSnapshot is the latest event and its position in an action stream.
type ActionSnapshot struct {
	Sequence uint64         `json:"sequence"`
	Event    ActionEventDTO `json:"event"`
	Terminal bool           `json:"terminal"`

	// ResultUnavailable reports a host snapshot failure after a finite action
	// succeeded. Only host-owned activity tracking uses it.
	ResultUnavailable bool `json:"-"`
}

type actionTimer interface{ Stop() bool }

type actionAffectedObserver interface {
	observeAffected(*sdkaction.AffectedFrame)
}

type actionReservation struct {
	request       invocation.Request
	provider      string
	cancel        context.CancelFunc
	closing       bool
	recordDone    chan struct{} // Set once under Runs.mu before recording begins.
	requestCancel func() error
	private       bool
	detachOnly    bool
	leave         func() *resourcev2.ActivityPresentation // What a run that can only be left says when it is.
	observer      func(ActionSnapshot)
	record        func(ActionSnapshot)
	affected      actionAffectedObserver
	ready         *resourcev2.ActivityPresentation
	stoppable     *stoppableRun // Nil for a run that an end does not ask about.
}

type actionHandle struct {
	// delivery fences callbacks against completed removal. Never wait for it
	// while holding the registry mutex, or reenter removal from a callback.
	delivery        sync.Mutex
	id              string
	request         invocation.Request
	closing         bool
	provider        string
	cancel          context.CancelFunc
	requestCancel   func() error
	attached        bool
	detached        bool
	detachOnly      bool
	leave           func() *resourcev2.ActivityPresentation
	outlived        bool // Its batch goes on without it.
	snapshot        ActionSnapshot
	attachTimer     actionTimer
	lifetimeTimer   actionTimer
	terminalTimer   actionTimer
	observer        func(ActionSnapshot)
	record          func(ActionSnapshot)
	affected        actionAffectedObserver
	observationDone chan struct{}
	stoppable       *stoppableRun
}

// Runs manages pending and accepted action streams and their owner-bound handles.
type Runs struct {
	mu       sync.Mutex
	pending  map[*actionReservation]struct{}
	entries  map[string]*actionHandle
	blocked  map[string]bool
	grants   map[string]int // The runs in flight of each grant of an automation, by the grant's id.
	previews map[invocation.Principal]int
	accesses map[string]int             // The provider access calls in flight of each caller, by grant or by owner.
	awaited  map[*stoppableRun]struct{} // The writes that are sent and not answered, of the lanes that no reservation tracks.
	ending   map[*endHold]struct{}
	tracked  uint64
	changed  chan struct{} // Closed and made anew when a run that an end cuts off starts, is accepted or ends.
	// idle is closed and made anew when an end that waits for nothing to be lost may go on: with changed, and when the windows hold other drafts.
	idle      chan struct{}
	closed    bool
	afterFunc func(time.Duration, func()) actionTimer
	// Remote Wails cancellation cannot synchronously reenter delivery.
	emit func(string, ActionSnapshot)
}

func newRuns(emit func(string, ActionSnapshot)) *Runs {
	return &Runs{
		mu:        sync.Mutex{},
		pending:   make(map[*actionReservation]struct{}),
		entries:   make(map[string]*actionHandle),
		blocked:   make(map[string]bool),
		grants:    make(map[string]int),
		previews:  make(map[invocation.Principal]int),
		accesses:  make(map[string]int),
		awaited:   make(map[*stoppableRun]struct{}),
		ending:    make(map[*endHold]struct{}),
		tracked:   0,
		changed:   make(chan struct{}),
		idle:      make(chan struct{}),
		closed:    false,
		afterFunc: func(d time.Duration, fn func()) actionTimer { return time.AfterFunc(d, fn) },
		emit:      emit,
	}
}

// Count reports pending and accepted streams, including retained terminal handles.
func (r *Runs) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending) + len(r.entries)
}

// Blocked reports whether the registry has stopped admitting this provider.
func (r *Runs) Blocked(provider string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed || r.blocked[provider]
}

// blockedRefusal is Blocked with the reason, for a caller that answers with it.
func (r *Runs) blockedRefusal(provider string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.blocked[provider] {
		return r.noRunLocked()
	}
	return nil
}

// SetEmitter changes the callback for future public snapshots.
func (r *Runs) SetEmitter(emit func(string, ActionSnapshot)) {
	r.mu.Lock()
	r.emit = emit
	r.mu.Unlock()
}

// SetTimerFactory controls scheduling in controller integration tests.
// The factory must not run callbacks inline.
func (r *Runs) SetTimerFactory(afterFunc func(time.Duration, func()) *time.Timer) {
	r.mu.Lock()
	r.afterFunc = func(delay time.Duration, fn func()) actionTimer { return afterFunc(delay, fn) }
	r.mu.Unlock()
}

func unavailableAction() error {
	return apperror.Forbidden("Access denied", "The action handle is not available to this invocation.")
}

// noRunLocked is why a run that is not had yet, or no longer, is not given. Where the host stops, the send is called off: that
// refuses nobody, and a record must not say it did. The caller holds r.mu.
func (r *Runs) noRunLocked() error {
	if r.closed {
		return context.Canceled
	}
	return unavailableAction()
}

// reserveAccess counts one provider access call as in flight for the caller, and returns what gives it back, or false when
// the caller already has accessRealmQuota in flight. The count is the grant's for an automation and the owner's for any
// other kind. A call holds its slot until the provider returns, not until the host stops waiting for it, so a provider that
// never answers can hold the caller's few slots and no more. The bound is its own: it takes no preview's slot.
func (r *Runs) reserveAccess(ctx context.Context) (func(), bool) {
	request, _ := invocation.FromContext(ctx)
	owner := request.Principal()
	key, _, _ := owner.Grant()
	if key == "" {
		// The holder, not the owner: every call of an agent is a principal of its own, and the session is what holds the slots.
		key = string(owner.Kind()) + ":" + owner.Holder()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.accesses[key] >= accessRealmQuota {
		return nil, false
	}
	r.accesses[key]++
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.accesses[key]--; r.accesses[key] <= 0 {
			delete(r.accesses, key)
		}
	}, true
}

func tooManyActions() error {
	return apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", "Too many active actions.")
}

// notBegun is the error of a run that its record refused. The limit is what the plugin, or all of them, still have open, and nothing that the provider did.
func notBegun(err error) error {
	if errors.Is(err, hostactivity.ErrHostLimit) {
		return apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", "Too much is still running.")
	}
	if errors.Is(err, hostactivity.ErrLimit) {
		return apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", "Too much is still running for this plugin.")
	}
	return err
}

// reserveGrant counts one run of the grant of an automation as in flight, and returns what gives the run back, or refuses it with the limit error when the grant
// already has actionGrantQuota in flight. The count is the grant's, not its principal's: each scope of a grant is a principal of its own, so a quota for each
// principal would leave a runner that makes a scope for each run unbounded. A caller of any other kind holds no grant and has nothing counted. Every run of an
// automation takes it before the hub does anything for it, the unary lane's as well as the tracked ones, which take no reservation of the registry.
func (r *Runs) reserveGrant(ctx context.Context) (func(), error) {
	request, _ := invocation.FromContext(ctx)
	id, _, _ := request.Principal().Grant()
	if id == "" {
		return func() {}, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.grants[id] >= actionGrantQuota {
		return nil, tooManyActions()
	}
	r.grants[id]++
	return sync.OnceFunc(func() { r.leaveGrant(id) }), nil
}

func (r *Runs) leaveGrant(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.grants[id] > 1 {
		r.grants[id]--
		return
	}
	delete(r.grants, id)
}

func (r *Runs) reserve(request invocation.Request, cancel context.CancelFunc) (*actionReservation, error) {
	provider := request.Target().Provider
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.blocked[provider] {
		return nil, r.noRunLocked()
	}
	if err := r.endingLocked(provider, "", request.Target().Connection); err != nil {
		return nil, err
	}
	count := 0
	for pending := range r.pending {
		if pending.request.Principal() == request.Principal() {
			count++
		}
	}
	total := len(r.pending)
	for _, handle := range r.entries {
		if handle.outlived {
			continue
		}
		total++
		if handle.request.Principal() == request.Principal() {
			count++
		}
	}
	if count >= actionRealmQuota || total >= actionTotalQuota {
		return nil, tooManyActions()
	}
	reservation := new(actionReservation)
	reservation.request = request
	reservation.provider = provider
	reservation.cancel = cancel
	r.pending[reservation] = struct{}{}
	return reservation, nil
}

// letGo has a batch go on without a member that runs, which then takes no place of its window. It refuses while too many do, and for one that has ended,
// and answers a channel that closes when a run starts, is accepted or ends.
func (r *Runs) letGo(id string) (bool, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	handle, outlived := r.entries[id], 0
	for _, other := range r.entries {
		if other.outlived && !other.closing && !other.snapshot.Terminal {
			outlived++
		}
	}
	if handle == nil || handle.closing || handle.snapshot.Terminal || outlived >= outlivedQuota {
		return false, r.changed
	}
	handle.outlived = true
	if handle.stoppable != nil {
		handle.stoppable.within = nil
		r.changedLocked()
	}
	return true, nil
}

func (r *Runs) after(d time.Duration, fn func()) actionTimer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.afterFunc(d, fn)
}

// beginRecord enrolls a pending run immediately before durable admission. Run
// shutdown waits for release or transfer, not for the provider to exit.
func (r *Runs) beginRecord(reservation *actionReservation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[reservation]; !ok || reservation.closing {
		return r.noRunLocked()
	}
	reservation.recordDone = make(chan struct{})
	return nil
}

func (r *Runs) release(reservation *actionReservation) {
	r.mu.Lock()
	if _, ok := r.pending[reservation]; ok {
		r.releaseLocked(reservation)
	}
	r.mu.Unlock()
}

func (r *Runs) releaseLocked(reservation *actionReservation) {
	delete(r.pending, reservation)
	r.changedLocked()
	if reservation.recordDone != nil {
		close(reservation.recordDone)
	}
}

func (r *Runs) commit(ctx context.Context, reservation *actionReservation) (*actionHandle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.pending[reservation]; !ok || reservation.closing {
		return nil, unavailableAction()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.releaseLocked(reservation)
	ready, run := splitRun(reservation.ready)
	handle := &actionHandle{
		delivery:      sync.Mutex{},
		id:            uuid.NewString(),
		request:       reservation.request,
		closing:       false,
		provider:      reservation.provider,
		cancel:        reservation.cancel,
		requestCancel: reservation.requestCancel,
		attached:      false,
		detached:      reservation.private,
		detachOnly:    reservation.detachOnly,
		leave:         reservation.leave,
		outlived:      false,
		snapshot: ActionSnapshot{
			Sequence:          1,
			Event:             ActionEventDTO{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: ready, Run: run},
			Terminal:          false,
			ResultUnavailable: false,
		},
		attachTimer:     nil,
		lifetimeTimer:   nil,
		terminalTimer:   nil,
		observer:        reservation.observer,
		record:          reservation.record,
		affected:        reservation.affected,
		observationDone: make(chan struct{}),
		stoppable:       reservation.stoppable,
	}
	r.entries[handle.id] = handle
	if !handle.detached && handle.observer == nil {
		handle.attachTimer = r.afterFunc(actionAttachTimeout, func() { r.expireUnattached(handle) })
		handle.lifetimeTimer = r.afterFunc(actionObservationLifetime, func() { r.expire(handle, true) })
	}
	return handle, nil
}

func (r *Runs) ownedLocked(ctx context.Context, id string) *actionHandle {
	handle := r.entries[id]
	if handle == nil || handle.closing || handle.detached || !handle.request.OwnedBy(ctx) {
		return nil
	}
	return handle
}

func (r *Runs) owned(ctx context.Context, id string) (*actionHandle, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	handle := r.ownedLocked(ctx, id)
	if handle == nil {
		return nil, unavailableAction()
	}
	return handle, nil
}

func (r *Runs) attach(ctx context.Context, id string) (ActionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	handle := r.ownedLocked(ctx, id)
	if handle == nil {
		return ActionSnapshot{}, unavailableAction()
	}
	if err := ctx.Err(); err != nil {
		return ActionSnapshot{}, err
	}
	handle.attached = true
	stopActionTimer(&handle.attachTimer)
	return handle.snapshot, nil
}

func (r *Runs) cancelOwned(ctx context.Context, id string) error {
	r.mu.Lock()
	handle := r.ownedLocked(ctx, id)
	if handle == nil {
		r.mu.Unlock()
		return unavailableAction()
	}
	if handle.snapshot.Terminal || (!handle.tracksOutcome() && !handle.detachOnly && handle.requestCancel == nil) {
		r.removeLocked(handle)
		r.mu.Unlock()
		handle.cancel()
		r.finishRemoval(handle, "")
		return nil
	}

	// Public cancellation releases the handle, not host observation. Only a
	// provider terminal event can establish that an interrupt stopped the work.
	r.detachLocked(handle)
	r.mu.Unlock()
	var err error
	if !handle.detachOnly {
		err = handle.interrupt()
	}
	// Fence any public emit that read the attachment before it was dropped.
	handle.delivery.Lock()
	defer handle.delivery.Unlock()
	return err
}

func (handle *actionHandle) tracksOutcome() bool {
	return handle.observer != nil || handle.record != nil
}

func (handle *actionHandle) observe(snapshot ActionSnapshot) {
	if handle.record != nil {
		handle.record(snapshot)
	}
	snapshot.Event.Run = nil // For the activity of the action only.
	if handle.observer != nil && (snapshot.Event.Type != sdkaction.EventReady || snapshot.Event.Activity != nil) {
		handle.observer(snapshot)
	}
}

// observeReady delivers the committed readiness to host observers before
// processing newer events. The frontend gets readiness through its attachment.
func (r *Runs) observeReady(handle *actionHandle) {
	if !handle.tracksOutcome() {
		return
	}
	handle.delivery.Lock()
	defer handle.delivery.Unlock()
	r.mu.Lock()
	if handle.closing {
		r.mu.Unlock()
		return
	}
	snapshot := handle.snapshot
	r.mu.Unlock()
	handle.observe(snapshot)
}

// observeAffected shares the terminal delivery fence without changing the public snapshot.
func (r *Runs) observeAffected(ctx context.Context, handle *actionHandle, frame *sdkaction.AffectedFrame, verify func(context.Context) error) error {
	if handle.affected == nil {
		return verify(ctx)
	}
	handle.delivery.Lock()
	defer handle.delivery.Unlock()
	if err := verify(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	active := r.entries[handle.id] == handle && !handle.closing && !handle.snapshot.Terminal
	r.mu.Unlock()
	if active {
		handle.affected.observeAffected(frame)
	}
	return nil
}

func (r *Runs) update(handle *actionHandle, event ActionEventDTO, terminal bool) {
	handle.delivery.Lock()
	defer handle.delivery.Unlock()
	r.mu.Lock()
	if r.entries[handle.id] != handle || handle.closing || handle.snapshot.Terminal {
		r.mu.Unlock()
		return
	}
	if !terminal && handle.snapshot.Sequence >= maxActionSnapshotSequence-1 {
		event = actionObservationLostEvent(handle.request.ID())
		terminal = true
	}
	handle.snapshot = ActionSnapshot{Sequence: handle.snapshot.Sequence + 1, Event: event, Terminal: terminal, ResultUnavailable: false}
	remove := terminal && handle.detached
	if remove {
		r.removeLocked(handle)
	} else if terminal {
		stopActionTimer(&handle.lifetimeTimer)
		handle.terminalTimer = r.afterFunc(actionTerminalRetention, func() { r.expire(handle, false) })
	}
	if terminal {
		r.changedLocked()
	}
	snapshot, attached, emit := handle.snapshot, handle.attached, r.emit
	r.mu.Unlock()
	handle.observe(snapshot)
	if terminal {
		handle.cancel()
	}
	if attached && emit != nil {
		emit(handle.id, snapshot)
	}
	if remove {
		r.mu.Lock()
		delete(r.entries, handle.id)
		r.mu.Unlock()
	}
}

func stopActionTimer(timer *actionTimer) {
	if *timer != nil {
		(*timer).Stop()
		*timer = nil
	}
}

func (r *Runs) detachLocked(handle *actionHandle) {
	handle.attached = false
	handle.detached = true
	stopActionTimer(&handle.attachTimer)
	stopActionTimer(&handle.lifetimeTimer)
}

func (r *Runs) removeLocked(handle *actionHandle) {
	if handle.closing {
		return
	}
	// Keep closing handles discoverable by concurrent stop calls until fenced.
	handle.closing = true
	r.changedLocked()
	close(handle.observationDone)
	r.detachLocked(handle)
	stopActionTimer(&handle.terminalTimer)
}

// finishRemoval ends the observation of a handle that was removed. why is what a person is told of a run whose end is not known, or nothing.
func (r *Runs) finishRemoval(handle *actionHandle, why string) {
	handle.delivery.Lock()
	defer handle.delivery.Unlock()
	r.mu.Lock()
	if r.entries[handle.id] != handle {
		r.mu.Unlock()
		return
	}
	if !handle.snapshot.Terminal && handle.tracksOutcome() {
		handle.snapshot = actionObservationLost(handle)
		if why != "" {
			handle.snapshot.Event.Error.Detail = why
		}
		snapshot := handle.snapshot
		r.mu.Unlock()
		handle.observe(snapshot)
		r.mu.Lock()
	}
	delete(r.entries, handle.id)
	r.mu.Unlock()
}

func (r *Runs) expireUnattached(handle *actionHandle) {
	r.mu.Lock()
	if handle.closing || handle.detached || handle.attached {
		r.mu.Unlock()
		return
	}
	if !handle.snapshot.Terminal && (handle.tracksOutcome() || handle.detachOnly) {
		r.detachLocked(handle)
		r.mu.Unlock()
		return
	}
	r.removeLocked(handle)
	r.mu.Unlock()
	handle.cancel()
	r.finishRemoval(handle, "")
}

func (r *Runs) expire(handle *actionHandle, observationTimeout bool) {
	handle.delivery.Lock()
	defer handle.delivery.Unlock()
	r.mu.Lock()
	if handle.closing {
		r.mu.Unlock()
		return
	}
	if observationTimeout {
		if handle.snapshot.Terminal || !handle.attached {
			r.mu.Unlock()
			return
		}
		// The UI lease expired. Keep dispatching to host observers until the
		// producer reports a terminal event or the host loses observation.
		r.detachLocked(handle)
		emit := r.emit
		snapshot := actionObservationLost(handle)
		r.mu.Unlock()
		if emit != nil {
			emit(handle.id, snapshot)
		}
		return
	}
	r.removeLocked(handle)
	delete(r.entries, handle.id)
	r.mu.Unlock()
}

func actionObservationLost(handle *actionHandle) ActionSnapshot {
	return ActionSnapshot{Sequence: handle.snapshot.Sequence + 1, Terminal: true, Event: actionObservationLostEvent(handle.request.ID()), ResultUnavailable: false}
}

// observationLostCode is of the end that the host makes for a run it can no longer see.
const observationLostCode = "ACTIVITY_OBSERVATION_LOST"

func actionObservationLostEvent(requestID string) ActionEventDTO {
	return ActionEventDTO{
		Type: sdkaction.EventUnknown,
		Data: nil,
		Error: &apperror.AppError{
			Err:         nil,
			Type:        apperror.TypeResourcePartial,
			Title:       "Action outcome unknown",
			Status:      http.StatusUnprocessableEntity,
			Detail:      "The host can no longer observe the action outcome.",
			Instance:    "",
			Suggestions: nil,
			Actions:     nil,
			Code:        observationLostCode,
			RequestID:   requestID,
			Recovery:    actionObservationLostRecovery,
			Location:    nil,
		},
		Activity: nil,
	}
}

func (r *Runs) requestCancellation(id string) error {
	r.mu.Lock()
	handle := r.entries[id]
	if handle == nil || handle.closing {
		r.mu.Unlock()
		return unavailableAction()
	}
	terminal := handle.snapshot.Terminal
	r.mu.Unlock()
	if terminal {
		return nil
	}
	if handle.detachOnly {
		// The work is not the plugin's to stop: only the following of it ends.
		var said *resourcev2.ActivityPresentation
		if handle.leave != nil {
			said = handle.leave()
		}
		r.update(handle, ActionEventDTO{Type: sdkaction.EventCancelled, Data: nil, Error: nil, Activity: said, Run: nil}, true)
		return nil
	}
	return handle.interrupt()
}

func (handle *actionHandle) interrupt() error {
	if handle.requestCancel != nil {
		return handle.requestCancel()
	}
	handle.cancel()
	return nil
}

// StartPlugin allows this provider to admit actions again after retirement.
func (r *Runs) StartPlugin(provider string) {
	r.mu.Lock()
	delete(r.blocked, provider)
	r.mu.Unlock()
}

// StopPlugin blocks admission and fences observation for this provider.
func (r *Runs) StopPlugin(provider string) { r.stop(provider, false) }

// StopAll closes admission and fences observation across all providers.
func (r *Runs) StopAll() { r.stop("", true) }

func (r *Runs) stop(provider string, all bool) {
	var pending []*actionReservation
	var handles []*actionHandle
	r.mu.Lock()
	if all {
		r.closed = true
	} else {
		r.blocked[provider] = true
	}
	for reservation := range r.pending {
		if all || reservation.provider == provider {
			if reservation.recordDone == nil {
				delete(r.pending, reservation)
			} else {
				// An overlapping stop must also fence the durable terminal write.
				reservation.closing = true
			}
			pending = append(pending, reservation)
		}
	}
	for _, handle := range r.entries {
		if all || handle.provider == provider {
			r.removeLocked(handle)
			handles = append(handles, handle)
		}
	}
	r.mu.Unlock()
	for _, reservation := range pending {
		reservation.cancel()
	}
	for _, handle := range handles {
		handle.cancel()
	}
	why := hostactivity.PluginStopped
	if all {
		why = hostactivity.HostStopped
	}
	for _, handle := range handles {
		r.finishRemoval(handle, why)
	}
	for _, reservation := range pending {
		if reservation.recordDone != nil {
			<-reservation.recordDone
		}
	}
}
