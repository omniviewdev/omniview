package actions

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type originKey struct{}

// batchOriginsKey holds the origin of each member of a batch, in their order, for its record.
type batchOriginsKey struct{}

// WithOrigin attaches the host's reason for running a fix or rollback. It is not an action
// argument: neither a plugin nor a window can supply an origin through the wire lanes.
func WithOrigin(ctx context.Context, origin access.Origin) context.Context {
	return context.WithValue(ctx, originKey{}, &origin)
}

// HasRunOrigin lets the relay require personal consent even when ordinary
// calls of the same tool are exempt. It exposes no evidence to the tool.
func HasRunOrigin(ctx context.Context) bool { return originOf(ctx) != nil }

func originOf(ctx context.Context) *access.Origin {
	origin, _ := ctx.Value(originKey{}).(*access.Origin)
	return origin
}

func unattributedOrigin() error {
	return resourcev2.NewError("INVALID_REQUEST", "A run origin requires a window, an automation grant or a recorded agent attempt.")
}

// A lifecycle call has neither a question nor an actor. Never let a fix fall through
// to that lane. The relay, unlike the hub, has already started its attributed row.
func validateRunOrigin(ctx context.Context, request *resourcev2.ActionRequest) error {
	origin := originOf(ctx)
	if origin == nil {
		return nil
	}
	caller, ok := invocation.FromContext(ctx)
	if !ok || !caller.OwnedBy(ctx) {
		return unattributedOrigin()
	}
	kind := caller.Principal().Kind()
	if run := agentRunFromContext(ctx); run != nil {
		if kind != invocation.KindAgent || run.origin == nil || *run.origin != *origin ||
			!run.consumeApproval(caller.Principal().Session(), caller.Target(), request.Reference.Incarnation) {
			return unattributedOrigin()
		}
	} else if !askedKind(kind) {
		return unattributedOrigin()
	}
	return validateOrigin(origin, request.ExpectedDescriptor.Effect)
}

func validateOrigin(origin *access.Origin, effect sdkaction.Effect) error {
	if effect == sdkaction.EffectRead || effect == sdkaction.EffectOpenUI {
		return resourcev2.NewError("INVALID_REQUEST", "Only an action that changes its target can have a run origin.")
	}
	if err := origin.Validate(); err != nil {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid action run origin.")
	}
	return nil
}

// RunHistory optionally binds an admitted action to history before dispatch.
// BindActionRun is synchronous; nil means the run is outside recorded history.
type RunHistory interface {
	BindActionRun(context.Context, RunStart) RunObserver
}

// RunObserver receives borrowed, validated frames before the first terminal
// outcome. Neither callback runs under the recording mutex.
//
// An observer that closes unfinished runs on shutdown can also implement
// ReserveFinish. The method must preserve the first outcome without waiting on
// storage. It can be called more than once with the same outcome.
//
// BindResultReference optionally accepts a validated Delete reply before
// terminal observation. It can only supply the missing UID of the exact target.
type RunObserver interface {
	Affected(*sdkaction.AffectedFrame)
	Finish(outcome sdkaction.Outcome)
}

// runDispatchObserver is told once that its run reached the provider, before the outcome. It does no I/O.
type runDispatchObserver interface{ Dispatched() }

// runPartialObserver is told, before the outcome, that a run that failed had done a part (PARTIAL_RESULT). A failure
// without it was refused.
type runPartialObserver interface{ Partial() }

// partialResult is the code of a run that did a part of what it was asked.
const partialResult = "PARTIAL_RESULT"

func (r *ownedRecording) notePartial(event *ActionEventDTO) {
	// A run that did nothing of what it was asked ends so too, and says it with its proof.
	if event.Error == nil || event.Error.Code != partialResult || event.refused || event.wroteNothing {
		return
	}
	r.mu.Lock()
	observer := r.observer
	r.mu.Unlock()
	if told, ok := observer.(runPartialObserver); ok {
		told.Partial()
	}
}

type runFinishReserver interface {
	ReserveFinish(sdkaction.Outcome)
}

// runBatchHistory is a history that is also told when a batch has ended. The batch is bound before its members, whose
// ParentID is its id, and ends after each member that did not go on without it.
type runBatchHistory interface {
	BindActionBatch(ctx context.Context, id string) RunObserver
}

type runResultReferenceBinder interface {
	BindResultReference(resourcev2.ResourceReference)
}

// JoinRunHistories keeps binding, borrowed frames, result evidence and outcome
// reservations synchronous. Each joined history has its own FIFO for terminal
// callbacks. A slow sink cannot delay completion or another sink's notifications.
// A full sink skips the entire run, before binding. Shutdown drains queued
// terminals and abandons reservations for runs that still have no outcome.
func JoinRunHistories(histories ...RunHistory) RunHistory {
	var kept []RunHistory
	for _, history := range histories {
		if history != nil {
			kept = append(kept, history)
		}
	}
	switch len(kept) {
	case 0:
		return nil
	case 1:
		return kept[0]
	default:
		j := &joinedRunHistory{histories: kept, queues: make([]runFinishQueue, len(kept))}
		for i := range j.queues {
			j.queues[i].slots = make(chan struct{}, hostactivity.MaxNonterminalActivities)
		}
		return j
	}
}

// Reserve space at bind, not at completion. Completed callbacks can still
// occupy slots after Activity admits another run, so even a lane sized for
// every active task can fill up.
type runFinishQueue struct {
	mu      sync.Mutex
	slots   chan struct{} // running, queued and publishing; nil after shutdown
	skipped uint64
	warned  bool
	pending []finishedRun
	drained chan struct{}
}

func (q *runFinishQueue) reserve(ctx context.Context, lane int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.slots == nil {
		return false
	}
	select {
	case q.slots <- struct{}{}:
		return true
	default:
		q.skipped++
		if !q.warned {
			q.warned = true
			go warnSkippedHistory(context.WithoutCancel(ctx), lane, q.skipped)
		}
		return false
	}
}

func warnSkippedHistory(ctx context.Context, lane int, skipped uint64) {
	const message = "Action history lane full; skipping run observation until capacity is available"
	if diagnostic := actionDiagnosticFromContext(ctx); diagnostic != nil && diagnostic.host != nil {
		diagnostic.host.Log(ctx, logging.LevelWarn, message, logging.Int("lane", lane), logging.Any("skipped", skipped))
		return
	}
	slog.WarnContext(ctx, message, "lane", lane, "skipped", skipped)
}

func (q *runFinishQueue) releaseLocked() {
	if q.slots != nil {
		<-q.slots
		if len(q.slots) == 0 {
			q.warned = false
		}
	}
}

func (q *runFinishQueue) enqueue(finish finishedRun) {
	q.mu.Lock()
	if q.slots == nil {
		q.mu.Unlock()
		return
	}
	q.pending = append(q.pending, finish)
	if q.drained == nil {
		q.drained = make(chan struct{})
		go q.publish()
	}
	q.mu.Unlock()
}

func (q *runFinishQueue) publish() {
	q.mu.Lock()
	for len(q.pending) != 0 {
		next := q.pending[0]
		clear(q.pending[:1])
		q.pending = q.pending[1:]
		q.mu.Unlock()
		next.publish()
		q.mu.Lock()
		q.releaseLocked()
	}
	q.pending = nil
	close(q.drained)
	q.drained = nil
	q.mu.Unlock()
}

type joinedRunHistory struct {
	histories []RunHistory
	queues    []runFinishQueue
}

// Cut off every lane before waiting for any of them, even if the caller's
// deadline expired. Late bind and finish calls cannot reclaim an abandoned
// reservation. Sinks own their own shutdown policy for unfinished runs.
func (j *joinedRunHistory) shutdown(ctx context.Context) error {
	for i := range j.queues {
		q := &j.queues[i]
		q.mu.Lock()
		q.slots = nil
		q.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return j.drain(ctx)
}

// drain waits for queued terminals, never for an unfinished run. If shutdown's
// deadline expires, the workers still drain independently of the waiting caller.
func (j *joinedRunHistory) drain(ctx context.Context) error {
	for i := range j.queues {
		q := &j.queues[i]
		q.mu.Lock()
		done := q.drained
		q.mu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return nil
}

func (j *joinedRunHistory) BindActionRun(ctx context.Context, start RunStart) RunObserver {
	return j.bind(ctx, func(history RunHistory) RunObserver { return history.BindActionRun(ctx, start) })
}

func (j *joinedRunHistory) BindActionBatch(ctx context.Context, id string) RunObserver {
	return j.bind(ctx, func(history RunHistory) RunObserver {
		if batches, ok := history.(runBatchHistory); ok {
			return batches.BindActionBatch(ctx, id)
		}
		return nil
	})
}

func (j *joinedRunHistory) bind(ctx context.Context, bindTo func(RunHistory) RunObserver) RunObserver {
	var bound []queuedRunObserver
	for i, history := range j.histories {
		q := &j.queues[i]
		if !q.reserve(ctx, i) {
			continue
		}
		if observer := bindTo(history); observer != nil {
			bound = append(bound, queuedRunObserver{RunObserver: observer, queue: q})
		} else {
			q.mu.Lock()
			q.releaseLocked()
			q.mu.Unlock()
		}
	}
	if len(bound) == 0 {
		return nil
	}
	return &joinedRunObserver{observers: bound, finish: sync.Once{}}
}

type queuedRunObserver struct {
	RunObserver
	queue *runFinishQueue
}

type joinedRunObserver struct {
	observers []queuedRunObserver
	finish    sync.Once
}

func (j *joinedRunObserver) Affected(frame *sdkaction.AffectedFrame) {
	for _, observer := range j.observers {
		observer.Affected(frame)
	}
}

func (j *joinedRunObserver) Finish(outcome sdkaction.Outcome) {
	j.finish.Do(func() {
		for _, observer := range j.observers {
			observer.queue.enqueue(finishedRun{observer: observer.RunObserver, outcome: outcome})
		}
	})
}

func (j *joinedRunObserver) Dispatched() {
	for _, observer := range j.observers {
		if told, ok := observer.RunObserver.(runDispatchObserver); ok {
			told.Dispatched()
		}
	}
}

func (j *joinedRunObserver) Partial() {
	for _, observer := range j.observers {
		if told, ok := observer.RunObserver.(runPartialObserver); ok {
			told.Partial()
		}
	}
}

func (j *joinedRunObserver) ReserveFinish(outcome sdkaction.Outcome) {
	for _, observer := range j.observers {
		if reserver, ok := observer.RunObserver.(runFinishReserver); ok {
			reserver.ReserveFinish(outcome)
		}
	}
}

func (j *joinedRunObserver) BindResultReference(reference resourcev2.ResourceReference) {
	for _, observer := range j.observers {
		if binder, ok := observer.RunObserver.(runResultReferenceBinder); ok {
			binder.BindResultReference(reference)
		}
	}
}

// markDispatched records the provider handoff independently of the outcome.
// For example, a cancellation can happen on either side of this point.
func markDispatched(recording Recording) {
	if r, ok := recording.(interface{ markDispatched() }); ok {
		r.markDispatched()
	}
}

func (r *ownedRecording) markDispatched() {
	if r.dispatched.Swap(true) {
		return
	}
	r.mu.Lock()
	observer := r.observer
	r.mu.Unlock()
	if told, ok := observer.(runDispatchObserver); ok {
		told.Dispatched()
	}
}

func deleteRecording(ctx context.Context, consent *DeleteConsent) Recording {
	if consent != nil {
		return consent.recording
	}
	return agentRecording(ctx)
}

// MarkDeleteDispatched records the native or relay Delete at its final gate.
func MarkDeleteDispatched(ctx context.Context, consent *DeleteConsent) {
	markDispatched(deleteRecording(ctx, consent))
}

// BindDeleteResultReference forwards only the reference of a successful native
// Delete after the host validates its exact address against the admitted request.
func BindDeleteResultReference(ctx context.Context, consent *DeleteConsent, reference resourcev2.ResourceReference) {
	recording := deleteRecording(ctx, consent)
	if recorder, ok := recording.(interface {
		bindResultReference(resourcev2.ResourceReference)
	}); ok {
		recorder.bindResultReference(reference)
	}
}

func (r *ownedRecording) bindResultReference(reference resourcev2.ResourceReference) {
	r.mu.Lock()
	binder, active := r.observer.(runResultReferenceBinder)
	r.mu.Unlock()
	if active {
		binder.BindResultReference(reference)
	}
}

// RunStart identifies one activity attempt and its exact admitted target.
// Request carries routing and descriptor evidence, not argument values.
type RunStart struct {
	RunID    string
	PluginID string
	// ConnectionOwner is the plugin whose connection a run borrowed, empty for a run on its own.
	ConnectionOwner  string
	ActorKind        string
	SessionLabel     string
	Origin           *access.Origin
	RetryOf          string
	ParentID         string
	DescriptorDigest string
	Started          time.Time
	Request          resourcev2.ActionRequest
	// RevokedOutcome reports a known terminal outcome after shutdown revokes
	// a pre-dispatch gate, or "" if dispatch may have committed. It never
	// blocks and retains neither caller context nor request input.
	RevokedOutcome func() sdkaction.Outcome
	// Dispatched reports whether this attempt reached the provider. Read at
	// Finish; no terminal outcome alone establishes that a call was made.
	Dispatched func() bool
}

const (
	runActorPerson     = "person"
	runActorAgent      = "agent"
	runActorAutomation = "automation"

	runOutcomeSkipped sdkaction.Outcome = "skipped" // Host-only: no dispatch was attempted.
)

type finishedRun struct {
	observer RunObserver
	outcome  sdkaction.Outcome
}

func (r finishedRun) publish() {
	if r.observer != nil {
		r.observer.Finish(r.outcome)
	}
}

// SHA-256 of "omniview/native/action/v1:" + DeleteActionID, independent of catalog pins.
const deleteRunDigest = "dc4010592a668d6e3547f73d473598a32a4232f093196b5262a3914ec2749f67"

// SHA-256 of "omniview/native/action/v1:" + ApplyActionID, independent of catalog pins.
const applyRunDigest = "6939b23a127c60407393913e7bf44bea021b83981bffbe93413052f67eefb4e8"

// descriptorDigest is the digest a run records of the descriptor it was admitted under, or "" for a
// request that leaves no history.
func descriptorDigest(request *resourcev2.ActionRequest, pin *sdkactivity.ActionPin) string {
	descriptor := request.ExpectedDescriptor
	if descriptor == nil && request.Action == DeleteActionID {
		return deleteRunDigest
	}
	if descriptor == nil && request.Action == ApplyActionID {
		return applyRunDigest
	}
	if descriptor == nil || (descriptor.Effect != sdkaction.EffectWrite && descriptor.Effect != sdkaction.EffectDestructive) {
		return ""
	}
	if pin != nil {
		return pin.Digest
	}
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	if err != nil {
		return ""
	}
	return digest
}

func bindRun(ctx context.Context, history RunHistory, activity sdkactivity.Record, start RunStart) RunObserver {
	if start.DescriptorDigest == "" {
		start.DescriptorDigest = descriptorDigest(&start.Request, activity.Action)
		if start.DescriptorDigest == "" {
			return nil
		}
	}
	start.RunID, start.ParentID = activity.ID, activity.ParentID
	start.Started, _ = time.Parse(time.RFC3339Nano, activity.CreatedAt)
	var noInput resourcev2.Value
	start.Request.Input = noInput
	start.RevokedOutcome = revokedRunOutcome(ctx, start.RunID)
	if lent := loanOf(ctx); lent != nil {
		start.ConnectionOwner = lent.record.owner
	} else if recorded, ok := ctx.Value(recordedOwnerKey{}).(recordedOwner); ok {
		start.ConnectionOwner = recorded.owner
	}
	return history.BindActionRun(ctx, start)
}
