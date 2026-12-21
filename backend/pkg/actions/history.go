package actions

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

type runFinishReserver interface {
	ReserveFinish(sdkaction.Outcome)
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
	var bound []queuedRunObserver
	for i, history := range j.histories {
		q := &j.queues[i]
		if !q.reserve(ctx, i) {
			continue
		}
		if observer := history.BindActionRun(ctx, start); observer != nil {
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
	r.dispatched.Store(true)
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
	RunID            string
	PluginID         string
	ActorKind        string
	SessionLabel     string
	Origin           *access.Origin
	RetryOf          string
	ParentID         string
	DescriptorDigest string
	ParamsHash       string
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

type keyedRunHistory struct {
	RunHistory
	params func() *runParamsHasher
}

// WithRunParamsKey wraps a sink so recorders can share one ephemeral key.
// Create one wrapper for the process and pass it to both recorders.
func WithRunParamsKey(history RunHistory) RunHistory {
	if history == nil {
		return nil
	}
	return keyRunHistory(history)
}

func keyRunHistory(history RunHistory) *keyedRunHistory {
	switch keyed := history.(type) {
	case nil:
		return nil
	case *keyedRunHistory:
		return keyed
	default:
		return &keyedRunHistory{RunHistory: history, params: sync.OnceValue(newRunParamsHasher)}
	}
}

// SHA-256 of "omniview/native/action/v1:" + DeleteActionID, independent of catalog pins.
const deleteRunDigest = "dc4010592a668d6e3547f73d473598a32a4232f093196b5262a3914ec2749f67"

// SHA-256 of "omniview/native/action/v1:" + ApplyActionID, independent of catalog pins. An apply run carries no hash of its object.
const applyRunDigest = "6939b23a127c60407393913e7bf44bea021b83981bffbe93413052f67eefb4e8"

func (h *keyedRunHistory) digests(request *resourcev2.ActionRequest, pin *sdkactivity.ActionPin) (string, string) {
	descriptor := request.ExpectedDescriptor
	if descriptor == nil && request.Action == DeleteActionID {
		return deleteRunDigest, h.params().empty
	}
	if descriptor == nil && request.Action == ApplyActionID {
		return applyRunDigest, h.params().empty
	}
	if descriptor == nil || (descriptor.Effect != sdkaction.EffectWrite && descriptor.Effect != sdkaction.EffectDestructive) {
		return "", ""
	}

	var digest string
	if pin != nil {
		digest = pin.Digest
	} else {
		var err error
		digest, err = sdkaction.DescriptorDigest(*descriptor)
		if err != nil {
			return "", ""
		}
	}
	return digest, h.params().paramsHash(descriptor.ParamsSchema, request.Input)
}

func (h *keyedRunHistory) bind(ctx context.Context, activity sdkactivity.Record, start RunStart) RunObserver {
	if start.DescriptorDigest == "" {
		start.DescriptorDigest, start.ParamsHash = h.digests(&start.Request, activity.Action)
		if start.DescriptorDigest == "" {
			return nil
		}
	}
	start.RunID, start.ParentID = activity.ID, activity.ParentID
	start.Started, _ = time.Parse(time.RFC3339Nano, activity.CreatedAt)
	var noInput resourcev2.Value
	start.Request.Input = noInput
	start.RevokedOutcome = revokedRunOutcome(ctx, start.RunID)
	return h.BindActionRun(ctx, start)
}

type runParamsHasher struct {
	key   [sha256.Size]byte
	empty string
}

func newRunParamsHasher() *runParamsHasher {
	h := new(runParamsHasher)
	// crypto/rand.Read fills the key or terminates the process.
	_, _ = rand.Read(h.key[:])
	h.empty = h.hash([]byte("{}"))
	return h
}

func (h *runParamsHasher) paramsHash(schema *sdkaction.Schema, input resourcev2.Value) string {
	// The SDK has already admitted the input against this exact descriptor.
	if schema == nil || schema.AdditionalProperties == nil || *schema.AdditionalProperties || input.Kind != "map" {
		return h.empty
	}
	selected := auditedRunValues(schema.Properties, input.Map)
	if len(selected) == 0 {
		return h.empty
	}
	// Go orders map keys, and the SDK preserves exact tagged numbers.
	canonical, err := json.Marshal(selected)
	if err != nil {
		return h.empty
	}
	return h.hash(canonical)
}

// A schema type is not a privacy declaration. Only these known operational
// controls qualify. Leave every other name, string, and container out.
func auditedRunValues(schema map[string]sdkaction.SchemaProperty, input map[string]resourcev2.Value) map[string]resourcev2.Value {
	fields := [...]struct {
		name    string
		numeric bool
	}{
		{"count", true},
		{"deleteEmptyDirData", false},
		{"dryRun", false},
		{"force", false},
		{"gracePeriodSeconds", true},
		{"ignoreDaemonSets", false},
		{"replicas", true},
		{"reuse_values", false},
		{"revision", true},
		{"timeoutSeconds", true},
	}
	var selected map[string]resourcev2.Value
	for _, field := range fields {
		value := input[field.name]
		if !auditedRunScalar(field.numeric, schema[field.name].Type, value.Kind) {
			continue
		}
		if selected == nil {
			selected = make(map[string]resourcev2.Value)
		}
		selected[field.name] = value
	}
	return selected
}

func auditedRunScalar(numeric bool, declared sdkaction.SchemaType, kind string) bool {
	if !numeric {
		const valueBool = "bool"
		return declared == sdkaction.SchemaBoolean && kind == valueBool
	}
	if declared != sdkaction.SchemaInteger && declared != sdkaction.SchemaNumber {
		return false
	}
	return kind == "int64" || kind == "uint64" || kind == "double"
}

func (h *runParamsHasher) hash(canonical []byte) string {
	mac := hmac.New(sha256.New, h.key[:])
	_, _ = mac.Write(canonical)
	var sum [sha256.Size]byte
	return hex.EncodeToString(mac.Sum(sum[:0]))
}
