// Package activity owns durable activity observations independently of their views.
package activity

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	historyLimit                   = 500
	MaxNonterminalActivities       = 2000
	maxActiveTasksPerProducer      = 128
	maxUnresolvedAlertsPerProducer = 128
	// automationTaskHeadroom is how many of a producer's active tasks, and of the host's non-terminal activities, an automation never takes: the next action a person
	// starts on a plugin begins whatever the runs of grants hold. It is half of maxActiveTasksPerProducer, which leaves room for one batch of the most resources a person
	// may act on at once (a parent and fifty children) beside the person's other runs.
	automationTaskHeadroom   = maxActiveTasksPerProducer / 2
	maxSubscriptions         = 256
	maxSubscriptionsPerOwner = 16
	maxProducerOwners        = 512
	maxAlertKeyBytes         = 1024
	recordIDBytes            = 16

	// checkpointInterval is the longest that published progress waits to be written.
	checkpointInterval = 5 * time.Second
	// maxUnwrittenRevisions bounds the revisions published after the last write. A page can outlive the host that published them, and
	// keeps a record only over a lower revision: after a crash the next host starts this far above the history it reads.
	maxUnwrittenRevisions = 1 << 16

	kindMessage = "message"
	kindTask    = "task"
	kindAlert   = "alert"

	stateStarting  = "starting"
	stateRunning   = "running"
	statePaused    = "paused"
	stateSucceeded = string(sdkaction.OutcomeSucceeded)
	stateFailed    = string(sdkaction.OutcomeFailed)
	stateCancelled = string(sdkaction.OutcomeCancelled)
	stateDenied    = string(sdkaction.OutcomeDenied)
	stateUnknown   = string(sdkaction.OutcomeUnknown)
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
	Record       sdk.Record          `json:"record"`
	Owner        string              `json:"owner"`
	Actor        *storedActor        `json:"actor,omitempty"`
	Origin       *access.Origin      `json:"origin,omitempty"`
	PreImage     *PreImage           `json:"preImage,omitempty"`
	NativeAction *storedNativeAction `json:"nativeAction,omitempty"`
}

const (
	actorAgent      = "agent"
	actorAutomation = "automation"
	actorYou        = "you"
	actorLabelBytes = 8
)

type storedActor struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionID,omitempty"`
}

type diskState struct {
	Version  uint32                  `json:"version"`
	Revision uint64                  `json:"revision"`
	Records  map[string]storedRecord `json:"records"`
}

type subscription struct {
	owner     string
	armed     bool
	principal invocation.Principal
	current   func() bool
}

type taskCancellation struct {
	run         func() error
	caller      invocation.Principal
	actionState string // Nonempty only for a native attempt's process-local grant.
}

type activityStore interface {
	OpenFile(name string, flag int, perm os.FileMode) (*os.File, error)
	Remove(name string) error
	Rename(oldpath, newpath string) error
}

// Service serializes persistence and publication. An event never precedes its durable commit, except the progress of a task that stays
// in its state: that is published from memory and written within checkpointInterval, or with the next change that is written.
type Service struct {
	mu            sync.Mutex
	root          activityStore
	state         diskState
	subscriptions map[string]subscription
	producers     map[string]bool
	cancellations map[string]taskCancellation
	// leaves are the tasks whose stop ends only the following of the work: see [Service.StopLeavesWork].
	leaves map[string]bool
	// stopWaits are the questions of stops that are open in a window of the host's.
	stopWaits map[*stopWait]struct{}
	// asking holds the tasks whose question is open, each with the id of its question.
	asking      map[string]string
	emit        func(string, Change)
	loadFailure *LoadFailure
	stopping    bool
	// writtenRevision is the revision the file holds. roomBytes and roomNodes are what progress may still add to the state before it
	// could pass the replay limits, and checkpoint is the timer that writes it: nil while nothing is unwritten.
	writtenRevision      uint64
	roomBytes, roomNodes int
	checkpoint           *time.Timer
	// hostWindows says which viewers are windows the host created itself, which are shown the label of the session of an agent. It is nil for a service that
	// shows no viewer one.
	hostWindows invocation.HostWindows
	// alertsChanged is told of each change of an alert, see [Service.OnAlertsChange]. It is read under mu.
	alertsChanged func()

	// runs are the details of activities by record ID, held apart from the records: see takeRunLocked. runsWrite orders the writes of
	// their file and is taken before mu.
	runs        map[string]heldRun
	runBytes    int
	runRevision uint64
	runsTimer   *time.Timer
	runsWrite   sync.Mutex
	runLogs     map[string]runLog
	runNotices  map[string]runNotice
	// answered is when the question of each run was answered.
	answered map[string]string

	actionProgress        map[string]*pendingActionProgress
	afterActionProgress   func(time.Duration, func()) actionProgressTimer
	onActionProgressError func(owner, id string, err error)
}

const (
	historyFile = "activity-history.json"
	// earlierHistoryFile is where v0.36.0 keeps its history. It reads version 1 and no other, and does not start on
	// anything else, so this build takes it over once, while it has no history of its own, and never writes it.
	earlierHistoryFile = "activities.json"
)

// LoadFailure records that the history in File could not be read at startup, and
// that the service started with empty history. A file of this build was moved
// aside under Quarantine, in the same directory and with its original mode. The
// file of an earlier release stays where it is, and Quarantine is then empty.
type LoadFailure struct {
	File       string
	Quarantine string
	Cause      error
}

// LoadFailure returns the startup load failure, or nil when history loaded.
func (s *Service) LoadFailure() *LoadFailure {
	return s.loadFailure
}

// ServiceOption sets what the host knows of the service beyond its store.
type ServiceOption func(*Service)

// WithHostWindows names the realm whose host windows may stop each other's runs, and are shown the label of the agent session that made an action: the label is the start of the session's
// identifier, and a window that shows it to a person at the host is the only one it is shown to. A page of a browser and a session of the audit gateway read the
// same records, and read them without the label, as does every viewer that is not a window of this realm. Without this option no viewer is shown a label.
func WithHostWindows(windows invocation.HostWindows) ServiceOption {
	return func(s *Service) { s.hostWindows = windows }
}

func NewService(root *appstate.ScopedRoot, emit func(string, Change), options ...ServiceOption) (*Service, error) {
	s := &Service{
		root:          root,
		state:         diskState{Version: activityDiskVersion, Revision: 0, Records: map[string]storedRecord{}},
		subscriptions: map[string]subscription{},
		producers:     map[string]bool{},
		cancellations: map[string]taskCancellation{},
		runs:          map[string]heldRun{},
		runRevision:   uint64(time.Now().UnixMicro()), // Above that of every earlier host.
		asking:        map[string]string{},
		emit:          emit,
		afterActionProgress: func(delay time.Duration, flush func()) actionProgressTimer {
			return time.AfterFunc(delay, flush)
		},
	}
	for _, option := range options {
		option(s)
	}
	if err := s.restore(root); err != nil {
		return nil, err
	}
	for id, v := range s.state.Records {
		// An earlier host kept the text of a plugin as it came. What is cleaned here is written below.
		v.Record.Presentation = storedPresentation(v.Record.Presentation)
		s.state.Records[id] = v
	}
	recoveredAt := time.Now().UTC()
	recoveredTimestamp := recoveredAt.Format(time.RFC3339Nano)
	for _, v := range s.state.Records {
		if active(v.Record) {
			// The host that wrote this file did not shut down, and may have published progress above its revision.
			s.state.Revision += min(maxUnwrittenRevisions, math.MaxUint64-uint64(len(s.state.Records))-s.state.Revision)
			break
		}
	}
	for id, v := range s.state.Records {
		lostTask := active(v.Record)
		lostAlert := v.Record.Alert != nil && v.Record.Alert.State == stateFiring
		if !lostTask && !lostAlert {
			continue
		}
		if newerThanTimestamp(recoveredAt, v.Record.UpdatedAt) {
			v.Record.UpdatedAt = recoveredTimestamp
		}
		if lostTask {
			markObservationLost(v.Record.Task)
			v.Record.Presentation = LostPresentation(v.Record.Presentation, HostStopped)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadRuns()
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
	if depth >= resourcev2.MaxValueDepth || nodes >= maxActivityJSONNodes-MaxNonterminalActivities*taskTerminalNodes {
		if err = resourcev2.ValidateJSON(data); err != nil {
			return nil, fmt.Errorf("write activities: %w: %w", errStorageLimit, err)
		}
	}
	if err = s.persistLocked(data); err != nil {
		return nil, err
	}
	s.writtenRevision = s.state.Revision
	s.roomBytes = maxActivityFileBytes - len(data) - len(s.state.Records)*taskTerminalBytes - revisionGrowthBytes
	s.roomNodes = maxActivityJSONNodes - nodes - MaxNonterminalActivities*taskTerminalNodes
	if s.checkpoint != nil {
		s.checkpoint.Stop()
		s.checkpoint = nil
	}
	return removed, nil
}

// commitProgressLocked publishes a task report and leaves its write to a checkpoint. A report that changes the state of the task, or
// that the file might not have room for, is written first, as every other change is.
func (s *Service) commitProgressLocked(v storedRecord) (sdk.Record, error) {
	held := s.state.Records[v.Record.ID]
	if v.Record.Task.State != held.Record.Task.State || s.state.Revision-s.writtenRevision >= maxUnwrittenRevisions {
		return s.persistAndPublishLocked(v)
	}
	if err := s.prepareCommitLocked(&v, s.state.Revision+1, time.Now().UTC()); err != nil {
		return sdk.Record{}, err
	}
	before, err := json.Marshal(held)
	if err != nil {
		return sdk.Record{}, err
	}
	after, err := json.Marshal(v)
	if err != nil {
		return sdk.Record{}, err
	}
	const envelopeDepth = 2 // The state and its records.
	beforeNodes, _ := activityJSONShape(before)
	afterNodes, depth := activityJSONShape(after)
	roomBytes, roomNodes := s.roomBytes-(len(after)-len(before)), s.roomNodes-(afterNodes-beforeNodes)
	if roomBytes < 0 || roomNodes < 0 || depth+envelopeDepth >= resourcev2.MaxValueDepth {
		return s.persistAndPublishLocked(v)
	}
	s.roomBytes, s.roomNodes = roomBytes, roomNodes
	s.state.Revision = v.Record.Revision
	s.state.Records[v.Record.ID] = v
	s.armCheckpointLocked()
	s.publishLocked(nil, &v)
	return v.Record, nil
}

// armCheckpointLocked runs the interval from the first report that waits; a later one does not move it.
func (s *Service) armCheckpointLocked() {
	if s.checkpoint != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(checkpointInterval, func() { s.writeCheckpoint(&timer) })
	s.checkpoint = timer
}

// writeCheckpoint reads the timer it was called by under the lock that armed it.
func (s *Service) writeCheckpoint(timer **time.Timer) {
	s.mu.Lock()
	if s.checkpoint != *timer {
		s.mu.Unlock()
		return // Another write took the progress with it.
	}
	s.checkpoint = nil
	removed, err := s.persistFittedLocked("")
	s.dropRunsLocked(removed)
	if err != nil {
		// The progress was published, so nothing is rolled back.
		s.armCheckpointLocked()
	}
	s.mu.Unlock()
	if err != nil {
		slog.Warn("Activity progress could not be written; it will be tried again", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		slog.Debug("Activity progress could not be written; it will be tried again", telemetryutil.LogKeyErrorText, err)
	}
}

func activityFits(size, nodes int) bool {
	return size <= maxActivityFileBytes && nodes <= maxActivityJSONNodes
}

func (s *Service) evictStorageHistoryLocked(keep string, size, nodes int) ([]string, int, error) {
	candidates := s.historyOrder(keep)
	sortActivityTimes(candidates)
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
	return replaceFile(s.root, historyFile, data)
}

// replaceFile puts data in the place of a file of the root, whole or not at all.
func replaceFile(root activityStore, target string, data []byte) error {
	name := "activities-" + newID() + ".tmp"
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFileMode)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(name) }()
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
	return root.Rename(name, target)
}

type activityTimeOrder struct {
	id       string
	at       time.Time
	revision uint64
}

func orderedActivityTime(id, timestamp string, revision uint64) activityTimeOrder {
	// Records in state have passed timestamp validation.
	at, _ := time.Parse(time.RFC3339Nano, timestamp)
	return activityTimeOrder{id: id, at: at, revision: revision}
}

func sortActivityTimes(order []activityTimeOrder) {
	sort.Slice(order, func(i, j int) bool {
		if cmp := order[i].at.Compare(order[j].at); cmp != 0 {
			return cmp < 0
		}
		return order[i].revision < order[j].revision
	})
}

func (s *Service) historyOrder(keep string) []activityTimeOrder {
	var order []activityTimeOrder
	for id, v := range s.state.Records {
		if id != keep && eligible(v.Record) {
			order = append(order, orderedActivityTime(id, v.Record.UpdatedAt, v.Record.Revision))
		}
	}
	return order
}

func (s *Service) pruneLocked() []string {
	if len(s.state.Records) <= historyLimit {
		return nil
	}
	count := 0
	for _, v := range s.state.Records {
		if eligible(v.Record) {
			count++
		}
	}
	if count <= historyLimit {
		return nil
	}
	records := s.historyOrder("")
	sortActivityTimes(records)
	removed := make([]string, 0, count-historyLimit)
	for _, r := range records[:count-historyLimit] {
		delete(s.state.Records, r.id)
		removed = append(removed, r.id)
	}
	return removed
}

func (s *Service) publishLocked(removed []string, records ...*storedRecord) {
	s.dropRunsLocked(removed)
	s.endStopWaitsLocked()
	if s.alertsChanged != nil && (len(removed) > 0 || slices.ContainsFunc(records, func(v *storedRecord) bool { return v.Record.Alert != nil })) {
		s.alertsChanged()
	}
	if s.emit == nil {
		return
	}
	checkCaller := false
	for _, v := range records {
		if v.NativeAction != nil && active(v.Record) && s.cancellations[v.Record.ID].caller.Owner() != "" {
			checkCaller = true
			break
		}
	}
	for id, sub := range s.subscriptions {
		if !sub.armed {
			continue
		}
		principal := sub.principal
		if checkCaller && sub.current != nil && !sub.current() {
			principal = invocation.Principal{}
		}
		s.emit(changeTopic(id), s.viewChangeLocked(principal, records, removed))
	}
}

func changeTopic(subscription string) string {
	return "activity/change/" + subscription
}

func (s *Service) commitLocked(v storedRecord) (sdk.Record, error) {
	r, err := s.persistAndPublishLocked(v)
	if err != nil {
		return sdk.Record{}, err
	}
	return cloneRecord(r), nil
}

func (s *Service) commitViewLocked(v storedRecord, principal invocation.Principal) (Record, error) {
	r, err := s.persistAndPublishLocked(v)
	if err != nil {
		return Record{}, err
	}
	v.Record = r
	return s.viewRecordLocked(v, principal, asReply), nil
}

var errActivityRevisionExhausted = errors.New("activity revision exhausted")

// persistAndPublishLocked returns a record borrowed from the service.
func (s *Service) persistAndPublishLocked(v storedRecord) (sdk.Record, error) {
	if s.state.Revision == math.MaxUint64 {
		return sdk.Record{}, errActivityRevisionExhausted
	}
	if err := s.prepareCommitLocked(&v, s.state.Revision+1, time.Now().UTC()); err != nil {
		return sdk.Record{}, err
	}
	if err := s.commitPreparedLocked(v.Record.ID, &v); err != nil {
		return sdk.Record{}, err
	}
	return v.Record, nil
}

func (s *Service) prepareCommitLocked(v *storedRecord, revision uint64, at time.Time) error {
	v.Record.Revision = revision
	previous := s.state.Records[v.Record.ID].Record
	// A wall-clock correction must not move an observation before its prior
	// revision (or before its creation when committing the first revision).
	v.Record.UpdatedAt = previous.UpdatedAt
	if v.Record.UpdatedAt == "" {
		v.Record.UpdatedAt = v.Record.CreatedAt
	}
	if newerThanTimestamp(at, v.Record.UpdatedAt) {
		v.Record.UpdatedAt = at.Format(time.RFC3339Nano)
	}
	if v.Record.Task != nil && !active(v.Record) && active(previous) {
		v.Record.FinishedAt = v.Record.UpdatedAt
	}
	if err := validatePersistedRecord(v.Record.ID, *v, revision); err != nil {
		return fmt.Errorf("invalid activity record: %w", err)
	}
	return nil
}

// commitPreparedLocked persists validated changes in revision order and emits
// only records retained by history and storage limits.
func (s *Service) commitPreparedLocked(keep string, records ...*storedRecord) error {
	revision := records[len(records)-1].Record.Revision
	if revision == math.MaxUint64 {
		return errActivityRevisionExhausted
	}
	old := diskState{Version: s.state.Version, Revision: s.state.Revision, Records: maps.Clone(s.state.Records)}
	s.state.Revision = revision
	for _, v := range records {
		s.state.Records[v.Record.ID] = *v
	}
	removed := s.pruneLocked()
	if uint64(len(s.state.Records)) > math.MaxUint64-revision {
		s.state = old
		return errActivityRevisionExhausted
	}
	fitted, err := s.persistFittedLocked(keep)
	if err != nil {
		s.state = old
		return err
	}
	removed = append(removed, fitted...)
	retained := records[:0]
	for _, v := range records {
		if _, ok := s.state.Records[v.Record.ID]; ok {
			retained = append(retained, v)
		}
	}
	s.publishLocked(removed, retained...)
	return nil
}

func (s *Service) snapshotLocked(principal invocation.Principal) Snapshot {
	order := make([]activityTimeOrder, 0, len(s.state.Records))
	for id, v := range s.state.Records {
		order = append(order, orderedActivityTime(id, v.Record.CreatedAt, v.Record.Revision))
	}
	sortActivityTimes(order)
	out := Snapshot{Revision: s.state.Revision, Records: make([]Record, 0, len(order))}
	for _, entry := range order {
		out.Records = append(out.Records, s.viewRecordLocked(s.state.Records[entry.id], principal, asReply))
	}
	return out
}

// OnAlertsChange has changed told when an alert is reported, resolved or changes, and when records are forgotten. It is
// called with the service held: it must not block or call back. The host has one such observer.
func (s *Service) OnAlertsChange(changed func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alertsChanged = changed
}

func (s *Service) Snapshot() Snapshot {
	return s.snapshotFor(invocation.Principal{})
}

func (s *Service) snapshotFor(principal invocation.Principal) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(principal)
}

func (s *Service) Subscribe(owner string) (Subscription, error) {
	return s.subscribeFor(owner, invocation.Principal{})
}

func (s *Service) subscribeFor(owner string, principal invocation.Principal) (Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subscriptions) >= maxSubscriptions {
		return Subscription{}, errors.New("activity subscription limit reached")
	}
	count := 0
	for _, subscription := range s.subscriptions {
		if subscription.owner == owner {
			count++
		}
	}
	if count >= maxSubscriptionsPerOwner {
		return Subscription{}, errors.New("producer subscription limit reached")
	}
	id := newID()
	s.subscriptions[id] = subscription{owner: owner, armed: false, principal: principal, current: nil}
	return Subscription{ID: id, Snapshot: s.snapshotLocked(principal)}, nil
}

func (s *Service) Attach(owner, id string) (Snapshot, error) {
	return s.attachFor(owner, id, invocation.Principal{}, nil)
}

func (s *Service) attachFor(owner, id string, principal invocation.Principal, current func() bool) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if !ok || sub.owner != owner {
		return Snapshot{}, errors.New("subscription unavailable")
	}
	sub.armed, sub.principal, sub.current = true, principal, current
	s.subscriptions[id] = sub
	return s.snapshotLocked(principal), nil
}

// rebindView says whether the view changed its principal.
func (s *Service) rebindView(owner, id string, principal invocation.Principal, current func() bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subscriptions[id]
	if !ok || !sub.armed || sub.owner != owner || sub.principal == principal || !current() {
		return false
	}
	sub.principal, sub.current = principal, current
	s.subscriptions[id] = sub
	return true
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

// ownedLocked borrows the current record. Mutators must detach it first.
func (s *Service) ownedLocked(owner, id string) (storedRecord, error) {
	v, ok := s.state.Records[id]
	if !ok || v.Owner != owner || s.producerUnavailableLocked(owner) {
		return storedRecord{}, errors.New("activity unavailable for producer")
	}
	return v, nil
}

// CurrentOwnedTask returns a detached copy of the owner's latest published task,
// including terminal tasks and excluding queued progress.
func (s *Service) CurrentOwnedTask(owner, id string) (sdk.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.ownedLocked(owner, id)
	if err != nil {
		return sdk.Record{}, err
	}
	if v.Record.Task == nil {
		return sdk.Record{}, errors.New("activity is not a task")
	}
	return cloneRecord(v.Record), nil
}

// CurrentOwnedTaskOr returns the current published task or a detached copy of
// the caller's last committed record if the task is no longer available.
func (s *Service) CurrentOwnedTaskOr(owner, id string, last sdk.Record) sdk.Record {
	if current, err := s.CurrentOwnedTask(owner, id); err == nil {
		return current
	}
	return cloneRecord(last)
}

func (s *Service) specLocked(owner string, spec sdk.Spec, createdAt string) (sdk.Record, error) {
	if _, err := persistedOwnerPlugin(owner); err != nil {
		return sdk.Record{}, err
	}
	if s.producerUnavailableLocked(owner) {
		return sdk.Record{}, errors.New("producer retired")
	}
	if err := validateSpec(spec, owner); err != nil {
		return sdk.Record{}, err
	}
	if spec.ParentID != "" {
		parent, ok := s.state.Records[spec.ParentID]
		if !ok || parent.NativeAction.isBatch() || (owner != parent.Owner && !strings.HasPrefix(owner, "native:")) {
			return sdk.Record{}, errors.New("parent activity unavailable")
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
	var record sdk.Record
	record.ID = newID()
	record.Source = source
	record.Severity = severity
	record.CreatedAt = createdAt
	record.Presentation = storedPresentation(spec.Presentation)
	record.ParentID = spec.ParentID
	return record, nil
}

// BeginAgentTask is the native admission path for a relay operation. Session
// identifies a host-issued MCP session, not a transport credential or tool arg.
func (s *Service) BeginAgentTask(owner string, source sdk.Source, title, sessionID string, origin *access.Origin) (sdk.Record, error) {
	return s.beginOwnedTask(owner, sdk.Spec{
		Presentation: resourcev2.ActivityPresentation{
			Title: title, Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil,
		},
		Source: &source, Severity: "", ParentID: "",
	}, nil, &storedActor{Kind: actorAgent, SessionID: sessionID}, origin, 0)
}

// BeginUserActionTask records a native action admitted for a local user.
func (s *Service) BeginUserActionTask(owner string, spec sdk.Spec, origin *access.Origin) (sdk.Record, error) {
	return s.beginOwnedTask(owner, spec, nil, &storedActor{Kind: actorYou, SessionID: ""}, origin, 0)
}

func (s *Service) BeginOwnedTask(owner string, spec sdk.Spec, cancel func() error) (sdk.Record, error) {
	return s.beginOwnedTask(owner, spec, cancel, nil, nil, 0)
}

// BeginAutomationTask records a run that a standing grant starts. It is admitted as any owned task is, except that the last automationTaskHeadroom of the
// producer's active tasks, and of the host's non-terminal activities, are never an automation's: a loop of automation runs, whatever scopes make them, cannot take
// the room that the next action of a person needs, and is refused with the limit the person would have met.
func (s *Service) BeginAutomationTask(owner string, spec sdk.Spec, grantID string, origin *access.Origin) (sdk.Record, error) {
	return s.beginOwnedTask(owner, spec, nil, &storedActor{Kind: actorAutomation, SessionID: grantID}, origin, automationTaskHeadroom)
}

// beginOwnedTask admits one task, and leaves reserve more of the limits free: the task is admitted only when it would still leave that many.
func (s *Service) beginOwnedTask(owner string, spec sdk.Spec, cancel func() error, actor *storedActor, origin *access.Origin, reserve int) (sdk.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.admitRecordsLocked(owner, kindTask, 1+reserve); err != nil {
		return sdk.Record{}, err
	}
	r, err := s.taskLocked(owner, spec, now(), cancel != nil)
	if err != nil {
		return r, err
	}
	id := r.ID
	s.takeRunLocked(id, owner, &spec.Presentation)
	r, err = s.commitLocked(storedRecord{Record: r, Owner: owner, Actor: actor, Origin: cloneOrigin(origin), PreImage: nil, NativeAction: nil})
	if err != nil {
		s.dropRunLocked(id)
	}
	if err == nil && cancel != nil {
		s.cancellations[r.ID] = taskCancellation{run: cancel, caller: invocation.Principal{}, actionState: ""}
	}
	return r, err
}

func (s *Service) taskLocked(owner string, spec sdk.Spec, createdAt string, cancellable bool) (sdk.Record, error) {
	spec.Presentation = spec.Presentation.WithReceivedRun()
	r, err := s.specLocked(owner, spec, createdAt)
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
	if cancellable {
		r.Task.Cancellation = cancellationAvailable
		r.Task.CancelEffect = cancelEffectStop
	}
	return r, nil
}

var errTaskDataUnsupported = errors.New("typed task data is not supported")

// ErrLimit identifies a record that was refused because a limit of the activity history is reached, not because it was invalid or the store failed.
var ErrLimit = errors.New("activity limit")

// ErrTaskPresentation identifies a task presentation rejected by validation or
// the replay budget, not an I/O failure.
var ErrTaskPresentation = errors.New("invalid task presentation")

func validateTaskPresentation(p resourcev2.ActivityPresentation, owner string) error {
	if err := validatePresentation(p, owner, false); err != nil {
		return fmt.Errorf("%w: %w", ErrTaskPresentation, err)
	}
	return nil
}

// prepareTaskReportLocked checks freshness against both durable and queued
// observations. Untimed reports use arrival order without erasing the watermark.
func (s *Service) prepareTaskReportLocked(owner string, req *sdk.ReportTaskRequest) (storedRecord, bool, error) {
	v, err := s.ownedLocked(owner, req.ID)
	if err != nil {
		return storedRecord{}, false, err
	}
	if !active(v.Record) {
		return storedRecord{}, false, errors.New("task is not active")
	}
	if req.State != "" && req.State != stateRunning && req.State != statePaused {
		return storedRecord{}, false, errors.New("invalid task state")
	}
	req.Presentation = req.Presentation.WithReceivedRun()
	if err = validateTaskPresentation(req.Presentation, owner); err != nil {
		return storedRecord{}, false, err
	}
	watermark := v.Record.ObservedAt
	if pending := s.actionProgress[req.ID]; pending != nil {
		watermark = pending.report.ObservedAt
	}
	if req.ObservedAt == "" {
		req.ObservedAt = watermark
	} else {
		at, parseErr := persistedTimestamp("observedAt", req.ObservedAt, true)
		if parseErr != nil {
			return storedRecord{}, false, parseErr
		}
		if watermark != "" && !newerThanTimestamp(at, watermark) {
			return v, false, nil
		}
	}
	if req.State == "" {
		req.State = stateRunning
	}
	s.takeRunLocked(req.ID, owner, &req.Presentation)
	req.Presentation = storedPresentation(req.Presentation)
	return v, true, nil
}

func applyTaskReport(v storedRecord, req sdk.ReportTaskRequest) storedRecord {
	v = detach(v)
	v.Record.Task.State = req.State
	v.Record.Presentation = req.Presentation
	v.Record.ObservedAt = req.ObservedAt
	return v
}

func (s *Service) ReportOwnedTask(owner string, req sdk.ReportTaskRequest) (sdk.Record, error) {
	if req.Data != nil {
		return sdk.Record{}, errTaskDataUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, fresh, err := s.prepareTaskReportLocked(owner, &req)
	if err != nil {
		return sdk.Record{}, err
	}
	if !fresh {
		return cloneRecord(v.Record), nil
	}
	r, err := s.commitProgressLocked(applyTaskReport(v, req))
	if err != nil {
		return sdk.Record{}, err
	}
	s.dropActionProgressLocked(req.ID)
	return cloneRecord(r), nil
}

func (s *Service) FinishOwnedTask(owner string, req sdk.FinishTaskRequest) (sdk.Record, error) {
	return s.finishOwnedTask(owner, req, false)
}

// FinishSkippedActionChild observes a batch target that never dispatched. Its
// SDK outcome remains cancelled; the host view distinguishes it from work
// the provider started and later stopped.
func (s *Service) FinishSkippedActionChild(owner, id string, presentation *resourcev2.ActivityPresentation) (sdk.Record, error) {
	return s.finishOwnedTask(owner, sdk.FinishTaskRequest{
		ID: id, State: stateCancelled, Presentation: presentation, Data: nil,
	}, true)
}

func (s *Service) finishOwnedTask(owner string, req sdk.FinishTaskRequest, skipped bool) (sdk.Record, error) {
	if req.Data != nil {
		return sdk.Record{}, errTaskDataUnsupported
	}
	s.mu.Lock()
	var progressErr error
	defer func() {
		handler := s.onActionProgressError
		s.mu.Unlock()
		notifyActionProgressError(handler, owner, req.ID, progressErr)
	}()
	v, err := s.ownedLocked(owner, req.ID)
	if err != nil {
		return sdk.Record{}, err
	}
	if !active(v.Record) {
		return sdk.Record{}, errors.New("task already terminal")
	}
	if !validTaskOutcome(owner, req.State) {
		return sdk.Record{}, errors.New("invalid terminal state")
	}
	if skipped {
		if v.NativeAction == nil || !v.NativeAction.BatchChild || v.Record.Task.State != stateStarting || s.actionProgress[req.ID] != nil {
			return sdk.Record{}, errors.New("only an unstarted batch child can be skipped")
		}
		meta := *v.NativeAction
		meta.BatchSkipped = true
		v.NativeAction = &meta
	}
	v = detach(v)
	if req.Presentation != nil {
		presentation := req.Presentation.WithReceivedRun()
		if err = validateTaskPresentation(presentation, owner); err != nil {
			return sdk.Record{}, err
		}
		progress := v.Record.Presentation.Progress
		s.takeRunLocked(req.ID, owner, &presentation)
		v.Record.Presentation = storedPresentation(presentation)
		// How far work was that did not reach its end is what a person asks next, and the last report has it.
		if v.Record.Presentation.Progress == nil && req.State != stateSucceeded {
			v.Record.Presentation.Progress = progress
		}
	}
	v.Record.Task.State = req.State
	why := ""
	switch req.State {
	case stateCancelled:
		if v.NativeAction != nil && (v.Record.Task.Cancellation == cancellationRequested || s.cancellations[req.ID].actionState == cancellationRequested) &&
			(!s.leaves[req.ID] || v.NativeAction.BatchSize != 0) {
			why = StoppedByPerson
		}
		v.Record.Task.Cancellation = cancellationAcknowledged
	case stateUnknown:
		s.dropRunLogLocked(req.ID) // The stream was lost, and its lines go with it.
		markObservationLost(v.Record.Task)
	}
	r, progressErr, err := s.commitObservationEndLocked(v, req.Presentation != nil, why)
	if err != nil {
		if v.isNativeStreamingAttempt() || s.cancellations[req.ID].actionState != "" {
			durable := s.state.Records[req.ID]
			s.withdrawActionStopLocked(&durable)
		}
		if req.Presentation != nil && errors.Is(err, errStorageLimit) {
			err = fmt.Errorf("%w: %w", ErrTaskPresentation, err)
		}
		return sdk.Record{}, err
	}
	delete(s.cancellations, req.ID)
	delete(s.asking, req.ID)
	return cloneRecord(r), nil
}

// questionOf is the question that a task waits for the answer to, or none.
func (s *Service) questionOf(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asking[id]
}

// askingTask is the task whose question is open, or none. The person is asked one question at a time.
func (s *Service) askingTask() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.asking {
		return id
	}
	return ""
}

// SetOwnedTaskAsking tells the windows that a task waits for the answer to a question, by its id, or with none that it no longer does. No file has it.
func (s *Service) SetOwnedTaskAsking(owner, id, question string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.ownedLocked(owner, id)
	if err != nil {
		return err
	}
	if !active(v.Record) || s.asking[id] == question {
		return nil
	}
	if question == "" {
		delete(s.asking, id)
		if s.answered == nil {
			s.answered = make(map[string]string)
		}
		s.answered[id] = now()
	} else {
		s.asking[id] = question
	}
	_, err = s.commitProgressLocked(v)
	return err
}

func newer(a, b string) bool {
	x, err := time.Parse(time.RFC3339Nano, a)
	return err == nil && newerThanTimestamp(x, b)
}

func newerThanTimestamp(at time.Time, previous string) bool {
	stamp, err := time.Parse(time.RFC3339Nano, previous)
	return err != nil || at.After(stamp)
}

// restore reads the saved history. One that cannot be read leaves the service empty and says so.
func (s *Service) restore(root *appstate.ScopedRoot) error {
	file, saved, err := s.load()
	if err == nil {
		// Builds before the release saved this schema under the earlier name. It is not v0.36.0's to read.
		if file == earlierHistoryFile && saved == activityDiskVersion {
			if err = root.Rename(earlierHistoryFile, historyFile); err != nil {
				return fmt.Errorf("move activity history: %w", err)
			}
		}
		return nil
	}
	// A history that cannot be read must not stop the host. Move it aside
	// (never copy it: it can hold sensitive text) and start empty.
	var quarantine string
	if file != earlierHistoryFile {
		var quarantineErr error
		if quarantine, quarantineErr = root.Quarantine(file); quarantineErr != nil {
			return errors.Join(err, fmt.Errorf("quarantine activity history: %w", quarantineErr))
		}
	}
	s.state = diskState{Version: activityDiskVersion, Revision: 0, Records: map[string]storedRecord{}}
	s.loadFailure = &LoadFailure{File: file, Quarantine: quarantine, Cause: err}
	return nil
}

// load reads the history of this build, or of an earlier one while there is none. It returns the name it read and the
// schema version that file was saved with.
func (s *Service) load() (string, uint32, error) {
	name := historyFile
	file, err := s.root.OpenFile(name, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		name = earlierHistoryFile
		file, err = s.root.OpenFile(name, os.O_RDONLY, 0)
		if errors.Is(err, os.ErrNotExist) {
			return name, 0, nil
		}
	}
	if err != nil {
		return name, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return name, 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxActivityFileBytes {
		return name, 0, errors.New("activity history exceeds storage limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxActivityFileBytes+1))
	if err != nil {
		return name, 0, err
	}
	if len(data) > maxActivityFileBytes {
		return name, 0, errors.New("activity history exceeds storage limit")
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return name, 0, fmt.Errorf("read activities: %w", err)
	}
	state, saved, err := decodePersistedState(data)
	if err != nil {
		return name, 0, fmt.Errorf("read activities: %w", err)
	}
	s.state = state
	return name, saved, nil
}

// ActivateProducer admits a live identity. Retirement removes the identity rather
// than retaining an unbounded blacklist; old callbacks fail closed thereafter.
func (s *Service) ActivateProducer(owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return errActivityStopping
	}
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

func (s *Service) admitRecordsLocked(owner, kind string, count int) error {
	if s.stopping {
		return errActivityStopping
	}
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
	if nonterminal+count > MaxNonterminalActivities {
		return fmt.Errorf("%w: active activity limit reached", ErrLimit)
	}
	if kind == kindTask && activeTasks+count > maxActiveTasksPerProducer {
		return fmt.Errorf("%w: producer active task limit reached", ErrLimit)
	}
	if kind == kindAlert && unresolvedAlerts+count > maxUnresolvedAlertsPerProducer {
		return fmt.Errorf("%w: producer unresolved alert limit reached", ErrLimit)
	}
	return nil
}
