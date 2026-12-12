// Package activity owns durable activity observations independently of their views.
package activity

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	historyLimit                   = 500
	maxNonterminalActivities       = 2000
	maxActiveTasksPerProducer      = 128
	maxUnresolvedAlertsPerProducer = 128
	maxSubscriptions               = 256
	maxSubscriptionsPerOwner       = 16
	maxProducerOwners              = 512
	maxAlertKeyBytes               = 1024
	recordIDBytes                  = 16

	kindMessage = "message"
	kindTask    = "task"
	kindAlert   = "alert"

	stateStarting  = "starting"
	stateRunning   = "running"
	statePaused    = "paused"
	stateSucceeded = "succeeded"
	stateFailed    = "failed"
	stateCancelled = "cancelled"
	stateUnknown   = "unknown"
	stateFiring    = "firing"
	stateResolved  = "resolved"

	cancellationUnsupported  = "unsupported"
	cancellationAvailable    = "available"
	cancellationRequested    = "requested"
	cancellationAcknowledged = "acknowledged"

	cancelEffectStop   = "stop"
	cancelEffectDetach = "detach"
)

type storedRecord struct {
	Record sdk.Record `json:"record"`
	Owner  string     `json:"owner"`
}

type diskState struct {
	Version  uint32                  `json:"version"`
	Revision uint64                  `json:"revision"`
	Records  map[string]storedRecord `json:"records"`
}

type subscription struct {
	owner string
	armed bool
}

// Service serializes persistence and publication. An event never precedes its durable commit.
type Service struct {
	mu            sync.Mutex
	root          *appstate.ScopedRoot
	state         diskState
	subscriptions map[string]subscription
	producers     map[string]bool
	cancellations map[string]func() error
	emit          func(string, sdk.Change)
	starter       func(context.Context, sdk.StartResourceActionRequest) (sdk.Record, error)
	loadFailure   *LoadFailure
}

// LoadFailure records that activities.json could not be read at startup. The
// file was moved aside under Quarantine, in the same directory and with its
// original mode, and the service started with empty history.
type LoadFailure struct {
	Quarantine string
	Cause      error
}

// LoadFailure returns the startup load failure, or nil when history loaded.
func (s *Service) LoadFailure() *LoadFailure {
	return s.loadFailure
}

func NewService(root *appstate.ScopedRoot, emit func(string, sdk.Change)) (*Service, error) {
	s := &Service{
		root:          root,
		state:         diskState{Version: 1, Records: map[string]storedRecord{}},
		subscriptions: map[string]subscription{},
		producers:     map[string]bool{},
		cancellations: map[string]func() error{},
		emit:          emit,
	}
	if err := s.load(); err != nil {
		// A history that cannot be read must not stop the host. Move it aside
		// (never copy it: it can hold sensitive text) and start empty.
		quarantine, quarantineErr := root.Quarantine("activities.json")
		if quarantineErr != nil {
			return nil, errors.Join(err, fmt.Errorf("quarantine activity history: %w", quarantineErr))
		}
		s.state = diskState{Version: 1, Records: map[string]storedRecord{}}
		s.loadFailure = &LoadFailure{Quarantine: quarantine, Cause: err}
	}
	recoveredAt := now()
	for id, v := range s.state.Records {
		lostTask := active(v.Record)
		lostAlert := v.Record.Alert != nil && v.Record.Alert.State == stateFiring
		changed := lostTask || lostAlert
		if uiOwned(v.Owner) {
			actions := v.Record.Presentation.Actions
			v.Record.Presentation.Actions = slices.DeleteFunc(actions, func(a resourcev2.ActivityAction) bool {
				return a.Kind == "cancel-task"
			})
			changed = changed || len(v.Record.Presentation.Actions) != len(actions)
		}
		if !changed {
			continue
		}
		if newer(recoveredAt, v.Record.UpdatedAt) {
			v.Record.UpdatedAt = recoveredAt
		}
		if lostTask {
			markObservationLost(v.Record.Task)
			v.Record.FinishedAt = v.Record.UpdatedAt
		}
		if lostAlert {
			v.Record.Alert.State = stateUnknown
		}
		s.state.Revision++
		v.Record.Revision = s.state.Revision
		s.state.Records[id] = v
	}
	s.pruneLocked()
	if _, err := s.persistFittedLocked(""); err != nil {
		return nil, err
	}
	return s, nil
}

func now() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func newID() string {
	var b [recordIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func active(r sdk.Record) bool {
	return r.Task != nil && (r.Task.State == stateStarting || r.Task.State == stateRunning || r.Task.State == statePaused)
}

const observationLost = "observation-lost"

func markObservationLost(task *sdk.Task) {
	task.State = stateUnknown
	task.UnknownReason = observationLost
	task.Cancellation = cancellationUnsupported
	task.CancelEffect = ""
}

func eligible(r sdk.Record) bool {
	return r.Kind == kindMessage || (r.Task != nil && !active(r)) || (r.Alert != nil && r.Alert.State == stateResolved)
}

var errStorageLimit = errors.New("activity history exceeds storage limit")

// persistFittedLocked preserves space for recorded work to end, evicting the
// oldest eligible history (never keep) before a write would exceed replay limits.
func (s *Service) persistFittedLocked(keep string) ([]string, error) {
	data, err := json.Marshal(s.state)
	if err != nil {
		return nil, err
	}
	nodes, depth := activityJSONShape(data)
	size, nodes := s.persistenceUsage(len(data), nodes)
	var removed []string
	if !activityFits(size, nodes) {
		removed, nodes, err = s.evictStorageHistoryLocked(keep, size, nodes)
		if err != nil {
			return nil, err
		}
		data, err = json.Marshal(s.state)
		if err != nil {
			return nil, err
		}
	}
	// The SDK validator owns admission. Reuse it on the nesting boundary or
	// near the aggregate node cap, without parsing every ordinary progress write.
	if depth >= resourcev2.MaxValueDepth || nodes >= maxActivityJSONNodes-maxNonterminalActivities*taskTerminalNodes {
		if err = resourcev2.ValidateJSON(data); err != nil {
			return nil, fmt.Errorf("write activities: %w", err)
		}
	}
	return removed, s.persistLocked(data)
}

func activityFits(size, nodes int) bool {
	return size <= maxActivityFileBytes && nodes <= maxActivityJSONNodes
}

func (s *Service) evictStorageHistoryLocked(keep string, size, nodes int) ([]string, int, error) {
	type candidate struct{ id, updatedAt string }
	var candidates []candidate
	for id, v := range s.state.Records {
		if id != keep && eligible(v.Record) {
			candidates = append(candidates, candidate{id: id, updatedAt: v.Record.UpdatedAt})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].updatedAt < candidates[j].updatedAt
	})
	const keyPunctuationBytes = len(`"":`)
	var removed []string
	for _, c := range candidates {
		if activityFits(size, nodes) {
			break
		}
		entry, err := json.Marshal(s.state.Records[c.id])
		if err != nil {
			return nil, nodes, err
		}
		size -= len(entry) + len(c.id) + keyPunctuationBytes
		if len(s.state.Records) > 1 {
			size-- // comma separating members
		}
		entryNodes, _ := activityJSONShape(entry)
		nodes -= entryNodes
		delete(s.state.Records, c.id)
		removed = append(removed, c.id)
	}
	if !activityFits(size, nodes) {
		return nil, nodes, errStorageLimit
	}
	return removed, nodes, nil
}

func (s *Service) persistenceUsage(size, nodes int) (int, int) {
	count := len(s.state.Records)
	if size+count*taskTerminalBytes+revisionGrowthBytes <= maxActivityFileBytes &&
		nodes+count*taskTerminalNodes <= maxActivityJSONNodes {
		return size, nodes
	}
	baseSize := size
	for _, v := range s.state.Records {
		switch {
		case active(v.Record):
			size += taskTerminalBytes
			nodes += taskTerminalNodes
		case v.Record.Alert != nil && v.Record.Alert.State == stateFiring:
			size += alertRecoveryBytes
		}
	}
	if size > baseSize {
		size += revisionGrowthBytes
	}
	return size, nodes
}

func (s *Service) persistLocked(data []byte) error {
	name := "activities-" + newID() + ".tmp"
	f, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer s.root.Remove(name)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return s.root.Rename(name, "activities.json")
}

func (s *Service) pruneLocked() []string {
	var records []sdk.Record
	for _, v := range s.state.Records {
		if eligible(v.Record) {
			records = append(records, v.Record)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].UpdatedAt < records[j].UpdatedAt
	})
	var removed []string
	for len(records) > historyLimit {
		r := records[0]
		records = records[1:]
		delete(s.state.Records, r.ID)
		removed = append(removed, r.ID)
	}
	return removed
}

func (s *Service) publishLocked(change sdk.Change) {
	if s.emit == nil {
		return
	}
	for id, sub := range s.subscriptions {
		if sub.armed {
			s.emit("activity/change/"+id, cloneChange(change))
		}
	}
}

func (s *Service) commitLocked(v storedRecord) (sdk.Record, error) {
	if s.state.Revision == math.MaxUint64 {
		return sdk.Record{}, errors.New("activity revision exhausted")
	}
	v.Record.Revision = s.state.Revision + 1
	v.Record.UpdatedAt = now()
	if v.Record.Task != nil && !active(v.Record) && active(s.state.Records[v.Record.ID].Record) {
		v.Record.FinishedAt = v.Record.UpdatedAt
	}
	if err := validatePersistedRecord(v.Record.ID, v, v.Record.Revision, false); err != nil {
		return sdk.Record{}, fmt.Errorf("invalid activity record: %w", err)
	}
	old := diskState{Version: s.state.Version, Revision: s.state.Revision, Records: maps.Clone(s.state.Records)}
	s.state.Revision = v.Record.Revision
	s.state.Records[v.Record.ID] = v
	removed := s.pruneLocked()
	fitted, err := s.persistFittedLocked(v.Record.ID)
	if err != nil {
		s.state = old
		return sdk.Record{}, err
	}
	change := sdk.Change{Revision: s.state.Revision, Records: nil, RemovedIDs: append(removed, fitted...)}
	if _, retained := s.state.Records[v.Record.ID]; retained {
		change.Records = []sdk.Record{v.Record}
	}
	s.publishLocked(change)
	return cloneRecord(v.Record), nil
}

func (s *Service) snapshotLocked() sdk.Snapshot {
	out := sdk.Snapshot{Revision: s.state.Revision, Records: []sdk.Record{}}
	for _, v := range s.state.Records {
		out.Records = append(out.Records, cloneRecord(v.Record))
	}
	sort.Slice(out.Records, func(i, j int) bool {
		return out.Records[i].CreatedAt < out.Records[j].CreatedAt
	})
	return out
}

func (s *Service) Snapshot() sdk.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Service) Subscribe(owner string) (sdk.Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subscriptions) >= maxSubscriptions {
		return sdk.Subscription{}, errors.New("activity subscription limit reached")
	}
	count := 0
	for _, subscription := range s.subscriptions {
		if subscription.owner == owner {
			count++
		}
	}
	if count >= maxSubscriptionsPerOwner {
		return sdk.Subscription{}, errors.New("producer subscription limit reached")
	}
	id := newID()
	s.subscriptions[id] = subscription{owner: owner}
	return sdk.Subscription{ID: id, Snapshot: s.snapshotLocked()}, nil
}

func (s *Service) Attach(owner, id string) (sdk.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if !ok || sub.owner != owner {
		return sdk.Snapshot{}, errors.New("subscription unavailable")
	}
	sub.armed = true
	s.subscriptions[id] = sub
	return s.snapshotLocked(), nil
}

func (s *Service) Unsubscribe(owner, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if ok && sub.owner != owner {
		return errors.New("subscription unavailable")
	}
	delete(s.subscriptions, id)
	return nil
}

func (s *Service) SetActionStarter(fn func(context.Context, sdk.StartResourceActionRequest) (sdk.Record, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starter = fn
}

func (s *Service) StartResourceAction(ctx context.Context, r sdk.StartResourceActionRequest) (sdk.Record, error) {
	s.mu.Lock()
	fn := s.starter
	s.mu.Unlock()
	if fn == nil {
		return sdk.Record{}, errors.New("resource actions unavailable")
	}
	return fn(ctx, r)
}

func (s *Service) ownedLocked(owner, id string) (storedRecord, error) {
	v, ok := s.state.Records[id]
	if !ok || v.Owner != owner || s.producerUnavailableLocked(owner) {
		return storedRecord{}, errors.New("activity unavailable for producer")
	}
	return detach(v), nil
}

func (s *Service) specLocked(owner string, spec sdk.Spec) (sdk.Record, error) {
	if _, err := persistedOwnerPlugin(owner); err != nil {
		return sdk.Record{}, err
	}
	if s.producerUnavailableLocked(owner) {
		return sdk.Record{}, errors.New("producer retired")
	}
	if err := validateSpec(spec, owner, false); err != nil {
		return sdk.Record{}, err
	}
	if spec.ParentID != "" {
		if strings.HasPrefix(owner, "native:") {
			if _, ok := s.state.Records[spec.ParentID]; !ok {
				return sdk.Record{}, errors.New("parent activity unavailable")
			}
		} else {
			if _, err := s.ownedLocked(owner, spec.ParentID); err != nil {
				return sdk.Record{}, err
			}
		}
	}
	severity := spec.Severity
	if severity == "" {
		severity = "info"
	}
	source := sdk.Source{}
	if spec.Source != nil {
		source = cloneSource(*spec.Source)
	}
	return sdk.Record{
		ID:           newID(),
		Source:       source,
		Severity:     severity,
		CreatedAt:    now(),
		Presentation: clonePresentation(spec.Presentation),
		ParentID:     spec.ParentID,
	}, nil
}

func (s *Service) BeginOwnedTask(owner string, spec sdk.Spec, cancel func() error) (sdk.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.admitRecordLocked(owner, kindTask); err != nil {
		return sdk.Record{}, err
	}
	r, err := s.specLocked(owner, spec)
	if err != nil {
		return r, err
	}
	r.Kind = kindTask
	r.Task = &sdk.Task{
		State:         stateStarting,
		Cancellation:  cancellationUnsupported,
		CancelEffect:  "",
		UnknownReason: "",
	}
	if cancel != nil {
		r.Task.Cancellation = cancellationAvailable
		r.Task.CancelEffect = cancelEffectStop
	}
	r, err = s.commitLocked(storedRecord{Record: r, Owner: owner})
	if err == nil && cancel != nil {
		s.cancellations[r.ID] = cancel
	}
	return r, err
}

var errTaskDataUnsupported = errors.New("typed task data is not supported")

func (s *Service) ReportOwnedTask(owner string, req sdk.ReportTaskRequest) (sdk.Record, error) {
	if req.Data != nil {
		return sdk.Record{}, errTaskDataUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.ownedLocked(owner, req.ID)
	if err != nil {
		return sdk.Record{}, err
	}
	if !active(v.Record) {
		return sdk.Record{}, errors.New("task is not active")
	}
	if req.State != "" && req.State != stateRunning && req.State != statePaused {
		return sdk.Record{}, errors.New("invalid task state")
	}
	if err = validatePresentation(req.Presentation, owner, false); err != nil {
		return sdk.Record{}, err
	}
	if req.ObservedAt != "" {
		if _, err = time.Parse(time.RFC3339Nano, req.ObservedAt); err != nil {
			return sdk.Record{}, err
		}
		if v.Record.ObservedAt != "" && !newer(req.ObservedAt, v.Record.ObservedAt) {
			return cloneRecord(v.Record), nil
		}
		v.Record.ObservedAt = req.ObservedAt
	}
	v.Record.Presentation = clonePresentation(req.Presentation)
	if req.State != "" {
		v.Record.Task.State = req.State
	} else {
		v.Record.Task.State = stateRunning
	}
	return s.commitLocked(v)
}

func (s *Service) FinishOwnedTask(owner string, req sdk.FinishTaskRequest) (sdk.Record, error) {
	if req.Data != nil {
		return sdk.Record{}, errTaskDataUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.ownedLocked(owner, req.ID)
	if err != nil {
		return sdk.Record{}, err
	}
	if !active(v.Record) {
		return sdk.Record{}, errors.New("task already terminal")
	}
	switch req.State {
	case stateSucceeded, stateFailed, stateCancelled, stateUnknown:
	default:
		return sdk.Record{}, errors.New("invalid terminal state")
	}
	if req.Presentation != nil {
		if err = validatePresentation(*req.Presentation, owner, false); err != nil {
			return sdk.Record{}, err
		}
		v.Record.Presentation = clonePresentation(*req.Presentation)
	}
	v.Record.Task.State = req.State
	switch req.State {
	case stateCancelled:
		v.Record.Task.Cancellation = cancellationAcknowledged
	case stateUnknown:
		markObservationLost(v.Record.Task)
	}
	r, err := s.commitLocked(v)
	if err == nil {
		delete(s.cancellations, req.ID)
	}
	return r, err
}

func newer(a, b string) bool {
	x, err := time.Parse(time.RFC3339Nano, a)
	if err != nil {
		return false
	}
	y, err := time.Parse(time.RFC3339Nano, b)
	return err != nil || x.After(y)
}

func (s *Service) load() error {
	file, err := s.root.OpenFile("activities.json", os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxActivityFileBytes {
		return errors.New("activity history exceeds storage limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxActivityFileBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxActivityFileBytes {
		return errors.New("activity history exceeds storage limit")
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return fmt.Errorf("read activities: %w", err)
	}
	var state diskState
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("read activities: %w", err)
	}
	if err := validatePersistedState(state); err != nil {
		return fmt.Errorf("read activities: %w", err)
	}
	s.state = state
	return nil
}

// ActivateProducer admits a live identity. Retirement removes the identity rather
// than retaining an unbounded blacklist; old callbacks fail closed thereafter.
func (s *Service) ActivateProducer(owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := persistedOwnerPlugin(owner); err != nil {
		return err
	}
	if s.producers[owner] {
		return nil
	}
	if len(s.producers) >= maxProducerOwners {
		return errors.New("activity producer limit reached")
	}
	s.producers[owner] = true
	return nil
}

func (s *Service) producerUnavailableLocked(owner string) bool {
	if strings.HasPrefix(owner, "plugin:") || strings.HasPrefix(owner, "ui:") {
		return !s.producers[owner]
	}
	return false
}

func (s *Service) DropSubscriptions(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, subscription := range s.subscriptions {
		if subscription.owner == owner {
			delete(s.subscriptions, id)
		}
	}
}

func (s *Service) admitRecordLocked(owner, kind string) error {
	if s.producerUnavailableLocked(owner) {
		return errors.New("activity producer unavailable")
	}
	nonterminal := 0
	activeTasks := 0
	unresolvedAlerts := 0
	for _, stored := range s.state.Records {
		record := stored.Record
		if !eligible(record) {
			nonterminal++
		}
		if producer(stored.Owner) != producer(owner) {
			continue
		}
		if active(record) {
			activeTasks++
		}
		if record.Alert != nil && record.Alert.State != stateResolved {
			unresolvedAlerts++
		}
	}
	if nonterminal >= maxNonterminalActivities {
		return errors.New("active activity limit reached")
	}
	if kind == kindTask && activeTasks >= maxActiveTasksPerProducer {
		return errors.New("producer active task limit reached")
	}
	if kind == kindAlert && unresolvedAlerts >= maxUnresolvedAlertsPerProducer {
		return errors.New("producer unresolved alert limit reached")
	}
	return nil
}
