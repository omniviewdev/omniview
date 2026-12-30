package activity

import (
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// maxActionBatchChildren is the most runs one batch records: a plan writes one for each of its objects, and the batch is
// recorded before its question is asked. A bulk run and a delete take fewer, by their own bounds.
const maxActionBatchChildren = resourcev2.MaxPlanTargets

// ErrActionRetryUnavailable does not distinguish missing, foreign, changed or
// ineligible attempts. A retry must resolve and authorize the target afresh.
var ErrActionRetryUnavailable = errors.New("action retry unavailable")

type storedNativeAction struct {
	RetryRootID  string                       `json:"retryRootId,omitempty"`
	Attempt      uint32                       `json:"attempt,omitempty"`
	Superseded   bool                         `json:"superseded,omitempty"`
	TypeTarget   *resourcev2.TypeActionTarget `json:"typeTarget,omitempty"`
	BatchSize    int                          `json:"batchSize,omitempty"`
	BatchChild   bool                         `json:"batchChild,omitempty"`
	BatchSkipped bool                         `json:"batchSkipped,omitempty"`
}

func (m *storedNativeAction) isBatch() bool {
	return m != nil && (m.BatchSize != 0 || m.BatchChild)
}

// BeginUserActionAttempt admits an independently tracked native user action.
// retryOf is empty for a first attempt, or names the last retryable attempt.
func (s *Service) BeginUserActionAttempt(owner string, spec sdk.Spec, pin sdk.ActionPin, retryOf string, origin *access.Origin) (sdk.Record, error) {
	return s.beginUserActionAttempt(owner, spec, pin, nil, retryOf, origin)
}

// BeginUserTypeActionAttempt pins the query target without inventing a resource
// reference or storing the action's input.
func (s *Service) BeginUserTypeActionAttempt(owner string, spec sdk.Spec, pin sdk.ActionPin, target resourcev2.TypeActionTarget, retryOf string, origin *access.Origin) (sdk.Record, error) {
	return s.beginUserActionAttempt(owner, spec, pin, &target, retryOf, origin)
}

func (s *Service) beginUserActionAttempt(owner string, spec sdk.Spec, pin sdk.ActionPin, target *resourcev2.TypeActionTarget, retryOf string, origin *access.Origin) (sdk.Record, error) {
	if !strings.HasPrefix(owner, "native:") || spec.ParentID != "" {
		return sdk.Record{}, errors.New("action attempt requires a native owner and no parent")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.admitRecordsLocked(owner, kindTask, 1); err != nil {
		return sdk.Record{}, err
	}
	r, err := s.taskLocked(owner, spec, now(), false)
	if err != nil {
		return sdk.Record{}, err
	}
	r.Action = &pin
	if resource := r.Source.Resource; resource != nil {
		slices.SortFunc(resource.Reference.Address.Scope, func(a, b resourcev2.ScopeEntry) int {
			return strings.Compare(a.Dimension, b.Dimension)
		})
	}
	target = cloneTypeTarget(target)
	if target != nil {
		slices.SortFunc(target.Scope, func(a, b resourcev2.ScopeConstraint) int {
			return strings.Compare(a.Dimension, b.Dimension)
		})
		for _, constraint := range target.Scope {
			if constraint.Values != nil {
				slices.Sort(*constraint.Values)
				*constraint.Values = slices.Compact(*constraint.Values)
			}
		}
	}
	current := storedRecord{
		Record: r, Owner: owner, Actor: &storedActor{Kind: actorYou, SessionID: ""}, Origin: cloneOrigin(origin), PreImage: nil,
		NativeAction: &storedNativeAction{
			RetryRootID: r.ID, Attempt: 1, Superseded: false, TypeTarget: target, BatchSize: 0, BatchChild: false, BatchSkipped: false,
		},
	}
	if err = s.fitOpenLocked(owner, &current); err != nil {
		return sdk.Record{}, err
	}
	if retryOf == "" {
		return s.commitLocked(current)
	}

	previous, ok := s.state.Records[retryOf]
	if !ok || !retryEligible(previous) || !sameRetryIdentity(previous, current) {
		return sdk.Record{}, ErrActionRetryUnavailable
	}
	const retryRevisions = 2 // Superseded predecessor and new attempt.
	if math.MaxUint64-s.state.Revision < retryRevisions {
		return sdk.Record{}, errActivityRevisionExhausted
	}
	current.NativeAction.RetryRootID = previous.NativeAction.RetryRootID
	current.NativeAction.Attempt = previous.NativeAction.Attempt + 1
	if err = s.prepareCommitLocked(&current, s.state.Revision+retryRevisions, time.Now().UTC()); err != nil {
		return sdk.Record{}, err
	}
	// Keep history ordering independent of supersession. A trim may remove
	// either attempt; the predecessor must never become eligible again.
	metadata := *previous.NativeAction
	metadata.Superseded = true
	previous.NativeAction = &metadata
	previous.Record.Revision = s.state.Revision + 1
	if err = s.commitPreparedLocked(current.Record.ID, &previous, &current); err != nil {
		return sdk.Record{}, err
	}
	return cloneRecord(current.Record), nil
}

// OwnedActionRetryRoot returns the first attempt ID for an owned action attempt.
func (s *Service) OwnedActionRetryRoot(owner, id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.state.Records[id]
	if !ok || record.Owner != owner || record.NativeAction == nil {
		return ""
	}
	return record.NativeAction.RetryRootID
}

// OwnedActionAttempt returns whether id, an action attempt of owner, was started with an origin (by a finding, as its fix or the
// rollback of one), and then whether it is such an attempt at all.
func (s *Service) OwnedActionAttempt(owner, id string) (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.state.Records[id]
	if !ok || record.Owner != owner || record.NativeAction == nil {
		return false, false
	}
	return record.Origin != nil, true
}

func retryableOutcome(state string) bool {
	return state == stateFailed || state == stateDenied || state == stateCancelled
}

func retryEligible(v storedRecord) bool {
	// A run of the host's own action is not retried: its lane takes none.
	if pin := v.Record.Action; pin != nil && strings.HasPrefix(pin.ID, ident.HostPlugin+"/") {
		return false
	}
	m := v.NativeAction
	// A run with an origin is bound to what was approved for its finding; repeating its request would drop that.
	return m != nil && m.Attempt > 0 && m.Attempt < math.MaxUint32 && !m.Superseded && v.Origin == nil &&
		v.Actor != nil && v.Actor.Kind == actorYou && v.Record.Action != nil &&
		v.Record.Task != nil && retryableOutcome(v.Record.Task.State) && v.Record.FinishedAt != ""
}

func sameRetryIdentity(a, b storedRecord) bool {
	if a.Owner != b.Owner || *a.Record.Action != *b.Record.Action {
		return false
	}
	as, bs := a.Record.Source, b.Record.Source
	if as.PluginID != bs.PluginID || as.ConnectionID != bs.ConnectionID {
		return false
	}
	ar, br := as.Resource, bs.Resource
	if ar == nil || br == nil {
		if ar != br {
			return false
		}
	} else if !sameActionReference(ar.Reference, br.Reference) {
		return false
	}
	at, bt := a.NativeAction.TypeTarget, b.NativeAction.TypeTarget
	if at == nil || bt == nil {
		return at == bt
	}
	return at.Provider == bt.Provider && at.Authority == bt.Authority && at.Type == bt.Type &&
		slices.EqualFunc(at.Scope, bt.Scope, sameActionScopeConstraint)
}

func sameActionReference(a, b resourcev2.ResourceReference) bool {
	aa, ba := a.Address, b.Address
	return aa.Provider == ba.Provider && aa.Authority == ba.Authority && aa.Type == ba.Type && aa.ID == ba.ID &&
		slices.Equal(aa.Scope, ba.Scope) && equalOptional(a.Incarnation, b.Incarnation)
}

func equalOptional[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameActionScopeConstraint(a, b resourcev2.ScopeConstraint) bool {
	if a.Dimension != b.Dimension || a.Match != b.Match {
		return false
	}
	if a.Values == nil || b.Values == nil {
		return a.Values == b.Values
	}
	return slices.Equal(*a.Values, *b.Values)
}

// StopLeavesWork says that what a task started goes on when the task is stopped, for as long as this host has its record.
func (s *Service) StopLeavesWork(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Records[id]; !ok {
		return
	}
	if s.leaves == nil {
		s.leaves = make(map[string]bool)
	}
	s.leaves[id] = true
}

// RegisterUserActionStop binds a negotiated stop to the initiating window after
// the native stream commits and before its readiness is published. The grant
// and its request state are projected from memory, never from durable history.
// A window that closed in the meantime leaves the stop to the host's others.
// A member of a batch gets one once its batch goes on without it.
func (s *Service) RegisterUserActionStop(owner, id string, caller invocation.Request, stop func() error) error {
	principal := caller.Principal()
	lifetime := principal.WindowLifetime()
	if stop == nil || caller.ID() == "" || caller.Operation() != "resource.StreamAction" ||
		principal.Kind() != invocation.KindWindow || lifetime.Done() == nil {
		return errCancellationUnavailable
	}
	target := caller.Target()

	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.ownedLocked(owner, id)
	_, tracked := s.cancellations[id]
	if err != nil || s.stopping || lifetime.Err() != nil && s.hostWindows == nil || !active(v.Record) || tracked ||
		target.Provider != v.Record.Source.PluginID || target.Connection != v.Record.Source.ConnectionID {
		return errCancellationUnavailable
	}
	member := v.NativeAction != nil && v.NativeAction.BatchChild
	if !member && (!v.isNativeStreamingAttempt() || target.Action != v.Record.Action.ID) {
		return errCancellationUnavailable
	}
	s.cancellations[id] = taskCancellation{run: stop, caller: principal, actionState: cancellationAvailable, ofHost: false}
	if member { // Its readiness was published long ago.
		if _, err = s.persistAndPublishLocked(v); err != nil {
			delete(s.cancellations, id)
		}
	}
	return err
}

func (v *storedRecord) isNativeStreamingAttempt() bool {
	return v.NativeAction != nil && v.NativeAction.Attempt != 0 && v.Record.Action.Streaming
}

// BeginUserActionBatch commits a native user's parent and all of its children
// together. If supplied, cancel is callable only by native Go code.
func (s *Service) BeginUserActionBatch(owner string, parent sdk.Spec, children []sdk.Spec, cancel func() error) (sdk.Record, []sdk.Record, error) {
	return s.beginUserActionBatch(owner, parent, children, taskCancellation{run: cancel, caller: invocation.Principal{}, actionState: "", ofHost: false})
}

// BeginUserActionBatchForCaller grants cancellation of the aggregate to the
// same authenticated window principal that admitted the batch. The hub asks
// first whether that caller may: a yes can outlive its window, and the stop of its
// batch is then of the host's other windows.
// origins, where given, are those of the children in their order.
func (s *Service) BeginUserActionBatchForCaller(owner string, caller invocation.Request, parent sdk.Spec, children []sdk.Spec, cancel func() error, origins ...*access.Origin) (sdk.Record, []sdk.Record, error) {
	principal := caller.Principal()
	if caller.ID() == "" || principal.Kind() != invocation.KindWindow {
		return sdk.Record{}, nil, errors.New("authenticated batch caller unavailable")
	}
	return s.beginUserActionBatch(owner, parent, children, taskCancellation{run: cancel, caller: principal, actionState: "", ofHost: false}, origins...)
}

// checkBatchShape refuses a batch that no host owns, that has a parent, or that names too few or too many children.
func checkBatchShape(owner string, parent sdk.Spec, children int) error {
	if !strings.HasPrefix(owner, "native:") || parent.ParentID != "" {
		return errors.New("action batch requires a native owner and no parent")
	}
	if children == 0 || children > maxActionBatchChildren {
		return errors.New("invalid action batch size")
	}
	return nil
}

// originAt is the origin of the child at i of a batch, nil where the batch names none.
func originAt(origins []*access.Origin, i int) *access.Origin {
	if i >= len(origins) {
		return nil
	}
	return cloneOrigin(origins[i])
}

func (s *Service) beginUserActionBatch(owner string, parent sdk.Spec, children []sdk.Spec, cancel taskCancellation, origins ...*access.Origin) (sdk.Record, []sdk.Record, error) {
	if err := checkBatchShape(owner, parent, len(children)); err != nil {
		return sdk.Record{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	count := len(children) + 1
	if err := s.admitRecordsLocked(owner, kindTask, count); err != nil {
		return sdk.Record{}, nil, err
	}
	if uint64(count) > math.MaxUint64-s.state.Revision {
		return sdk.Record{}, nil, errActivityRevisionExhausted
	}
	at := time.Now().UTC()
	createdAt := at.Format(time.RFC3339Nano)
	root, err := s.taskLocked(owner, parent, createdAt, cancel.run != nil)
	if err != nil {
		return sdk.Record{}, nil, err
	}
	actor := &storedActor{Kind: actorYou, SessionID: ""}
	staged := make([]storedRecord, count)
	staged[0] = storedRecord{
		Record: root, Owner: owner, Actor: actor, Origin: nil, PreImage: nil,
		NativeAction: &storedNativeAction{
			RetryRootID: "", Attempt: 0, Superseded: false, TypeTarget: nil, BatchSize: len(children), BatchChild: false, BatchSkipped: false,
		},
	}
	childMetadata := &storedNativeAction{
		RetryRootID: "", Attempt: 0, Superseded: false, TypeTarget: nil, BatchSize: 0, BatchChild: true, BatchSkipped: false,
	}
	for i, child := range children {
		if child.ParentID != "" {
			return sdk.Record{}, nil, errors.New("action batch child cannot supply a parent")
		}
		r, childErr := s.taskLocked(owner, child, createdAt, false)
		if childErr != nil {
			return sdk.Record{}, nil, childErr
		}
		if !sameBatchSource(root.Source, r.Source) {
			return sdk.Record{}, nil, errors.New("action batch child does not match its parent's source")
		}
		r.ParentID = root.ID
		staged[i+1] = storedRecord{Record: r, Owner: owner, Actor: actor, Origin: originAt(origins, i), PreImage: nil, NativeAction: childMetadata}
	}
	var pending [maxActionBatchChildren + 1]*storedRecord
	for i := range staged {
		entry := &staged[i]
		if err = s.prepareCommitLocked(entry, s.state.Revision+uint64(i+1), at); err != nil {
			return sdk.Record{}, nil, err
		}
		pending[i] = entry
	}
	if err = s.fitOpenLocked(owner, pending[:count]...); err != nil {
		return sdk.Record{}, nil, err
	}
	// The owner-specific view is projected during publication, after the
	// durable commit. Stage its callback under this same lock.
	if cancel.run != nil {
		s.cancellations[root.ID] = cancel
	}
	if err = s.commitPreparedLocked("", pending[:count]...); err != nil {
		delete(s.cancellations, root.ID)
		return sdk.Record{}, nil, err
	}
	result := make([]sdk.Record, len(children))
	for i := range result {
		result[i] = cloneRecord(staged[i+1].Record)
	}
	return cloneRecord(staged[0].Record), result, nil
}
