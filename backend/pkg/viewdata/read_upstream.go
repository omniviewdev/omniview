package viewdata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// readUpstream is what the readers of one key share: the action's description, what it follows, the answer of its last run and the state of its runs. It runs under a principal of its own, and
// its views are the readers'.
//
// LOCKS. mu guards everything below it, and the state of the views (readView), which are told what the upstream holds. It is taken after the arm's lock and before nothing: no call of the host,
// of the delivery or of a follower is made while it is held.
type readUpstream struct {
	arm     *ReadArm
	key     Key
	id      upstreamKey // the name of the upstream in the arm: key, and the window that reads it when it follows types
	plugin  string
	binding ReadBinding
	// ctx is the upstream's: it carries the principal that it runs under, and it ends with the upstream. followCtx is what the watch of the followed types is made under: ctx, for an upstream that
	// the audience shares, and for one that is a window's the principal and the transport's stamp of the call that opened it, which the hub asks of a window that follows a source. It ends with
	// the upstream as well.
	ctx           context.Context
	followCtx     context.Context
	cancel        context.CancelFunc
	openingWindow string
	auditStart    sync.Once

	mu sync.Mutex
	// The request's descriptor pointer identifies the pin, including across in-flight runs.
	request  resourcev2.ActionRequest
	interval time.Duration
	// Readers attached before a pin changed must qualify again before the replacement run.
	recheck []*readView
	// plan is what the upstream follows, and stops the means to stop each follow. followGen counts the plans that were started, so that a follow of an old plan that tells is let go.
	plan         followPlan
	stops        []func()
	followGen    uint64
	cancelFollow context.CancelFunc
	// followIssue explains why the current answer is no longer followed in full.
	followIssue *StateError
	views       map[string]*readView
	closing     bool

	// The answer of the last run that ended with one, as its canonical JSON, and when it ended. failure is the code of the last run's failure, empty when the last run answered.
	answered   bool
	value      resourcev2.Value
	answerJSON []byte
	version    uint64
	asOf       time.Time
	failure    string
	// redeliver says that the next answer is told though it equals the last: a run failed since. A reader that saw the state leave ready has no other way to know that what it holds is current again. While nothing
	// of the kind happened (a refresh in steady state included) an equal answer is told to nobody.
	redeliver bool
	// state is what the readers are told of the runs now.
	state DataState

	// running says that a run is in flight, and owed that another is wanted; immediate that the one that is wanted does not wait for the interval (a first run, a refresh), and timer stops the
	// timer that waits for it, which exists only then. lastStart is when the last run began.
	running, owed, immediate bool
	lastStart                time.Time
	timer                    func() bool
}

// requestOf is the request that runs the action, pinned to the description that was checked.
func (u *readUpstream) requestOf() resourcev2.ActionRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.request
}

// mode says how the upstream reads its source: a run, and the runs that what the action follows asks for, or a run alone.
func (u *readUpstream) mode() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.modeLocked()
}

func (u *readUpstream) modeLocked() string {
	if u.plan.any() {
		return modeSnapshotAndUpdates
	}
	return modeSnapshot
}

func (u *readUpstream) audit(started bool) {
	u.arm.host.AuditRead(u.ctx, ReadAudit{
		Audience: u.key.Audience(), Window: u.openingWindow, Plugin: u.plugin,
		Connection: u.binding.Target.Route.Connection, Action: u.binding.Action, Started: started,
	})
}

func (u *readUpstream) followIssueLocked(ctx context.Context, err error) {
	message := "Changes to the resources this action follows are unavailable."
	if capacity, ok := errors.AsType[*graphquery.FollowCapacityError](err); ok {
		message = "This window is following too many live sources."
		go u.retryFollow(ctx, u.followGen, capacity)
	} else if errors.Is(err, graphquery.ErrFollowNotCovered) {
		message = "Changes to a followed resource type are not being recorded."
	}
	u.followIssue = &StateError{Code: "UNAVAILABLE", Message: message, Reason: ""}
	u.recomputeLocked()
}

// A returned slot is a reason to establish the watch again, not evidence that
// the previous answer is live. Recheck the target and run under the new watch.
func (u *readUpstream) retryFollow(ctx context.Context, generation uint64, capacity *graphquery.FollowCapacityError) {
	if !capacity.Wait(ctx) {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.closing && generation == u.followGen {
		u.oweLocked(false)
	}
}

// begin starts what the upstream follows, and its first run, which does not wait for the interval.
func (u *readUpstream) begin() {
	u.auditStart.Do(func() {
		u.audit(true)
		u.mu.Lock()
		if !u.closing {
			u.oweLocked(false)
			u.recomputeLocked()
		}
		u.mu.Unlock()
	})
}

// invalidateFollowLocked fences callbacks, including a capacity retry. Stopping
// the old interests can wait for a callback and must happen outside the lock.
func (u *readUpstream) invalidateFollowLocked() {
	u.followGen++
	if u.cancelFollow != nil {
		u.cancelFollow()
		u.cancelFollow = nil
	}
}

// follow makes the plan what the upstream follows: it lets go of what it followed, and starts the follows of the plan, before any run, so that a change while the run is in flight is a change
// that owes another. No lock is held while a follow starts or stops, which waits for the call that it makes.
func (u *readUpstream) follow(pin *sdkaction.Descriptor) bool {
	u.mu.Lock()
	if u.closing || u.request.ExpectedDescriptor != pin {
		u.mu.Unlock()
		return false
	}
	old, plan := u.stops, u.plan
	u.stops, u.followIssue = nil, nil
	u.invalidateFollowLocked()
	ctx, typesCtx := u.ctx, u.followCtx
	if plan.any() {
		var cancel, cancelTypes context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		typesCtx, cancelTypes = context.WithCancel(typesCtx)
		u.cancelFollow = func() {
			cancel()
			cancelTypes()
		}
	}
	generation := u.followGen
	u.mu.Unlock()
	for _, stop := range old {
		stop()
	}
	tell := func(err error) { u.followed(ctx, generation, err) }
	var stops []func()
	var issue error
	if plan.record != nil {
		stop, err := u.arm.host.FollowRecord(ctx, *plan.record, tell)
		if err != nil {
			issue = err
		} else {
			stops = append(stops, stop)
		}
	}
	if plan.types != nil {
		stop, err := u.arm.host.FollowChanges(typesCtx, *plan.types, tell)
		if err != nil {
			issue = err
		} else {
			stops = append(stops, stop)
		}
	}
	u.mu.Lock()
	if u.closing || generation != u.followGen {
		u.mu.Unlock()
		for _, stop := range stops {
			stop()
		}
		return false
	}
	u.stops = stops
	if issue != nil {
		u.followIssueLocked(ctx, issue)
	}
	// A repaired follow does not certify the previous answer. Let the next
	// completed run publish the live state.
	u.mu.Unlock()
	return true
}

// followed is what a follow says: that what it follows changed, which owes a run, or that it ended, which says that nothing keeps the answer current. A follow of a plan that was replaced is
// let go.
func (u *readUpstream) followed(ctx context.Context, generation uint64, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closing || generation != u.followGen {
		return
	}
	if err != nil {
		u.followIssueLocked(ctx, err)
		return
	}
	u.oweLocked(true)
}

// oweLocked makes a run owed and starts it when it may start. A run that a followed change caused waits for the interval since the last run began; one that a reader asked for, and the
// first, do not. A run that is owed while one is in flight starts when it ends.
func (u *readUpstream) oweLocked(followed bool) {
	u.owed = true
	u.immediate = u.immediate || !followed
	u.startLocked()
}

// startLocked starts the run that is owed, if none is in flight and the interval allows it, and otherwise arms the one timer that waits for it.
func (u *readUpstream) startLocked() {
	if u.closing || u.running || !u.owed {
		return
	}
	now := u.arm.now()
	if !u.immediate && !u.lastStart.IsZero() {
		if wait := u.interval - now.Sub(u.lastStart); wait > 0 {
			if u.timer == nil {
				u.timer = u.arm.after(wait, u.timerDue)
			}
			return
		}
	}
	if u.timer != nil {
		u.timer()
		u.timer = nil
	}
	establish := len(u.recheck) > 0 || u.plan.any() && (u.cancelFollow == nil || u.immediate && u.followIssue != nil)
	u.running, u.owed, u.immediate, u.lastStart = true, false, false, now
	go u.execute(u.request, establish)
}

// timerDue is the end of the wait that a run that is owed had.
func (u *readUpstream) timerDue() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.timer = nil
	u.startLocked()
}

// A recent run, successful or not, serves a refresh. Repair a broken follow only
// when the refresh can also obtain an answer under the new watch.
func (u *readUpstream) refresh() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closing || u.lastStart.IsZero() || u.arm.now().Sub(u.lastStart) < ReadRefreshInterval {
		return
	}
	u.oweLocked(false)
}

// execute runs the action once. A plugin that changed its description of the action since it was checked answers RESET_REQUIRED: the action is found and checked again, and run once more on the
// description that is current, if it is still a finite read that asks nothing.
func (u *readUpstream) execute(request resourcev2.ActionRequest, establish bool) {
	value, err := u.run(request, establish)
	if err != nil && runFailureCode(err) == codeResetRequired && u.ctx.Err() == nil {
		var repinned bool
		request, repinned, err = u.rediscover(request)
		if err == nil {
			value, err = u.run(request, repinned || establish && u.id.window != "")
		}
	}
	u.finish(request.ExpectedDescriptor, value, err)
}

func (u *readUpstream) run(request resourcev2.ActionRequest, establish bool) (resourcev2.Value, error) {
	if establish {
		// A Self baseline may wait for the first synchronized source snapshot.
		// Never block Open or Refresh on it; a new pin or Close cancels the wait.
		u.recheckReaders(request.ExpectedDescriptor)
		// A watch names a connection, not the authority of the action's target.
		// Do not follow a replacement authority on the strength of an old pin.
		if u.id.window != "" {
			if err := u.arm.host.CheckRead(u.ctx, u.plugin, request); err != nil {
				return resourcev2.Value{}, err
			}
		}
		if !u.follow(request.ExpectedDescriptor) {
			return resourcev2.Value{}, context.Canceled
		}
	}
	return u.arm.host.Run(u.ctx, u.plugin, request)
}

// rediscover permits one retry, but never overwrites a newer pin supplied by a join.
func (u *readUpstream) rediscover(request resourcev2.ActionRequest) (resourcev2.ActionRequest, bool, error) {
	desc, err := u.arm.discover(u.ctx, u.binding)
	if err != nil {
		return request, false, err
	}
	plan, err := u.arm.planFollows(u.ctx, u.binding, desc)
	if err != nil {
		return request, false, err
	}
	if windowed := plan.types != nil; windowed != (u.id.window != "") {
		// A newer join may already have superseded this run. Fence the pin
		// with the arm lock before closing every partition of the binding.
		a := u.arm
		a.mu.Lock()
		u.mu.Lock()
		current := !u.closing && request.ExpectedDescriptor == u.request.ExpectedDescriptor
		u.mu.Unlock()
		if current {
			a.switchModeLocked(u.key, a.groups[u.key], windowed)
		} else {
			a.mu.Unlock()
		}
		return request, false, context.Canceled
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closing || request.ExpectedDescriptor != u.request.ExpectedDescriptor {
		return request, false, context.Canceled
	}
	if sameDescriptor(*request.ExpectedDescriptor, desc) {
		return request, false, nil
	}
	request.ExpectedDescriptor = &desc
	u.repinLocked(request, plan)
	return request, true, nil
}

// repinLocked invalidates both the answer and the outstanding run. Only readers
// already attached need rechecking; later joins validate the new pin at Open.
func (u *readUpstream) repinLocked(request resourcev2.ActionRequest, plan followPlan) {
	u.request, u.interval, u.plan = request, request.ExpectedDescriptor.MinInterval(), plan
	u.invalidateFollowLocked()
	u.clearAnswerLocked()
	u.failure, u.followIssue = "", nil
	u.recheck = make([]*readView, 0, len(u.views))
	for _, v := range u.views {
		// Retire queued answers now, not after the new run completes. A
		// previously synced reader needs a fresh boundary even on failure.
		if v.synced {
			v.revision++
			v.wantSync = true
		}
		u.recheck = append(u.recheck, v)
	}
}

func (u *readUpstream) recheckReaders(pin *sdkaction.Descriptor) {
	u.mu.Lock()
	if u.request.ExpectedDescriptor != pin {
		u.mu.Unlock()
		return
	}
	readers := u.recheck
	u.recheck = nil
	u.mu.Unlock()
	for _, v := range readers {
		if v.detached.Load() {
			continue
		}
		u.arm.delivery.Cancel(v)
		request := requestOf(v.binding)
		request.ExpectedDescriptor = pin
		ctx, err := u.arm.host.Admit(context.WithoutCancel(v.ctx), readRunOperation, u.plugin, request)
		if err != nil || u.arm.host.CheckRead(ctx, u.plugin, request) != nil {
			u.arm.detachForPin(v, detachDenied, pin)
		}
	}
}

func (u *readUpstream) clearAnswerLocked() {
	var empty resourcev2.Value
	u.value, u.answerJSON = empty, nil
	u.answered, u.asOf = false, time.Time{}
}

// finish never publishes an obsolete run, even when it succeeded after a reader repinned the upstream.
func (u *readUpstream) finish(pin *sdkaction.Descriptor, value resourcev2.Value, err error) {
	var encoded []byte
	if err == nil {
		if encoded, err = json.Marshal(value); err == nil && len(encoded) > MaxReadAnswerBytes {
			err = resourcev2.NewError(codeResourceLimit, "The answer of the action is larger than a binding holds.")
		}
	}
	u.admitReaders(pin)
	u.mu.Lock()
	u.running = false
	if u.closing || pin != u.request.ExpectedDescriptor {
		u.startLocked()
		u.mu.Unlock()
		return
	}
	var stops []func()
	if err == nil {
		if !u.answered || u.redeliver || !bytes.Equal(u.answerJSON, encoded) {
			u.value, u.answerJSON, u.answered = value, encoded, true
			u.version++
		}
		u.failure, u.asOf, u.redeliver = "", u.arm.now(), false
	} else {
		u.failure, u.redeliver = runFailureCode(err), true
		if u.failure == codeNotFound {
			u.clearAnswerLocked()
		}
		if u.failure == codeResetRequired && u.id.window != "" {
			// Rediscovery did not repair the target. A later refresh must
			// qualify again before it takes a replacement watch.
			u.invalidateFollowLocked()
			stops, u.stops = u.stops, nil
		}
	}
	u.recomputeLocked()
	u.startLocked()
	u.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}

// admitReaders retires refused readers before publication. It holds no lock while it asks the host.
func (u *readUpstream) admitReaders(pin *sdkaction.Descriptor) {
	type reader struct {
		owner string
		ctx   context.Context
	}
	u.mu.Lock()
	if u.closing || pin != u.request.ExpectedDescriptor {
		u.mu.Unlock()
		return
	}
	var readers []reader
	seen := make(map[string]struct{}, len(u.views))
	for _, v := range u.views {
		if _, done := seen[v.owner]; !done {
			seen[v.owner] = struct{}{}
			readers = append(readers, reader{owner: v.owner, ctx: v.ctx})
		}
	}
	request := u.request
	u.mu.Unlock()
	for _, r := range readers {
		u.admitOwner(r.ctx, r.owner, request)
	}
}

// A hand-off can be the first refusal, even after the last run. Retire every view of
// this owner on the upstream, including queued deliveries, before returning to the sink.
func (u *readUpstream) admitOwner(ctx context.Context, owner string, request resourcev2.ActionRequest) bool {
	if _, err := u.arm.host.Admit(context.WithoutCancel(ctx), readRunOperation, u.plugin, request); err == nil {
		return true
	}
	u.mu.Lock()
	var denied []*readView
	for _, v := range u.views {
		if v.owner == owner {
			denied = append(denied, v)
		}
	}
	u.mu.Unlock()
	for _, v := range denied {
		u.arm.detach(v, detachDenied)
	}
	return false
}

// AdmitDelivery asks the host again whether the owner may be told what the upstream holds, as it was admitted for the publication: the delivery asks it when an event leaves for the owner's
// window.
func (u *readUpstream) AdmitDelivery(owner string) bool {
	u.mu.Lock()
	var ctx context.Context
	for _, v := range u.views {
		if v.owner == owner {
			ctx = v.ctx
			break
		}
	}
	request := u.request
	u.mu.Unlock()
	if ctx == nil {
		return false
	}
	return u.admitOwner(ctx, owner, request)
}

// runStatusLocked is what the runs say of the binding now.
func (u *readUpstream) runStatusLocked() RunStatus {
	switch {
	case u.failure != "":
		return RunStatus{State: RunFailed, Following: false, Code: u.failure}
	case u.answered:
		return RunStatus{State: RunAnswered, Following: u.plan.any() && u.followIssue == nil, Code: ""}
	}
	return RunStatus{State: RunLoading, Following: false, Code: ""}
}

// recomputeLocked maps the runs onto the state that the readers are told, and tells every view's worker that the upstream may hold something its view has not been told: a new answer, or
// a new state. A view tells nothing that its reader holds already.
func (u *readUpstream) recomputeLocked() {
	u.state = StateOfRun(u.key, u.runStatusLocked(), u.asOf)
	if u.state.Phase == PhaseReady {
		u.state.Error = u.followIssue
	}
	for _, v := range u.views {
		v.signal()
	}
}

// settledLocked says that the upstream holds an answer, or the failure of a run that never gave one, which a view that asks for its snapshot is told.
func (u *readUpstream) settledLocked() bool { return u.answered || u.failure != "" }

// stop ends the upstream: its runs, its follows and its timer. It is called once, when the last view left, and with no lock held, because stopping a follow waits for its call.
func (u *readUpstream) stop() {
	// Even if no open settled, the winning registration gets one ordered
	// audit pair for the original opener, without starting a run.
	u.auditStart.Do(func() { u.audit(true) })
	defer u.audit(false)
	u.mu.Lock()
	stops, timer := u.stops, u.timer
	u.stops, u.timer = nil, nil
	u.closing = true
	u.mu.Unlock()
	u.cancel()
	if timer != nil {
		timer()
	}
	for _, stop := range stops {
		stop()
	}
}

// sameDescriptor says that two descriptors are the one the plugin described.
func sameDescriptor(a, b sdkaction.Descriptor) bool {
	x, errX := sdkaction.DescriptorDigest(a)
	y, errY := sdkaction.DescriptorDigest(b)
	return errX == nil && errY == nil && x == y
}
