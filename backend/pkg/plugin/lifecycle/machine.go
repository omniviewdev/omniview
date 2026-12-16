package lifecycle

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// transitionLogger receives Debug transition records and Warn rejections.
// Unset, state machines log nothing.
//
//nolint:gochecknoglobals // Transition logging is configured process-wide and read concurrently.
var transitionLogger atomic.Pointer[logging.Logger]

// SetLogger installs the process-wide logger for state machine transitions.
// A nil logger disables transition logging.
func SetLogger(l logging.Logger) {
	if l == nil {
		transitionLogger.Store(nil)
		return
	}
	transitionLogger.Store(&l)
}

func logTransition(pluginID string, t Transition, forced bool) {
	p := transitionLogger.Load()
	if p == nil {
		return
	}
	// The reason of a failure transition carries the error text of the failure,
	// which may include remote content; only the phases are logged for it.
	if t.To == PhaseFailed {
		(*p).Debugw(context.Background(), "plugin lifecycle transition",
			"pluginID", pluginID, "from", string(t.From), "to", string(t.To), "forced", forced)
		return
	}
	(*p).Debugw(context.Background(), "plugin lifecycle transition",
		"pluginID", pluginID, "from", string(t.From), "to", string(t.To), "reason", t.Reason, "forced", forced)
}

const (
	maxHistory     = 50
	maxRetries     = 5
	initialBackoff = 1 * time.Second
	maxBackoff     = 60 * time.Second
)

// Observer is called on every state transition.
type Observer func(pluginID string, t Transition)

// RetryState tracks exponential backoff for crash recovery.
type RetryState struct {
	Attempts    int
	NextBackoff time.Duration
	LastAttempt time.Time
}

// Reset clears retry state after a successful recovery.
func (r *RetryState) Reset() {
	r.Attempts = 0
	r.NextBackoff = initialBackoff
	r.LastAttempt = time.Time{}
}

// Advance increments the retry counter and doubles the backoff (capped).
func (r *RetryState) Advance() {
	r.Attempts++
	r.LastAttempt = time.Now()
	r.NextBackoff *= 2
	if r.NextBackoff > maxBackoff {
		r.NextBackoff = maxBackoff
	}
}

// CanRetry returns true if we haven't exhausted retries.
func (r *RetryState) CanRetry() bool {
	return r.Attempts < maxRetries
}

// PluginStateMachine manages the lifecycle phase for a single plugin.
// It is thread-safe and notifies observers on every transition.
type PluginStateMachine struct {
	mu        sync.RWMutex
	pluginID  string
	phase     PluginPhase
	history   []Transition
	observers []Observer
	Retry     RetryState
}

// NewPluginStateMachine creates a state machine starting at the given phase.
func NewPluginStateMachine(pluginID string, initial PluginPhase) *PluginStateMachine {
	return &PluginStateMachine{
		mu:        sync.RWMutex{},
		pluginID:  pluginID,
		phase:     initial,
		history:   make([]Transition, 0, maxHistory),
		observers: nil,
		Retry: RetryState{
			Attempts:    0,
			NextBackoff: initialBackoff,
			LastAttempt: time.Time{},
		},
	}
}

// Phase returns the current phase (thread-safe).
func (sm *PluginStateMachine) Phase() PluginPhase {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.phase
}

// TransitionNotice snapshots the observers at commit. Call Notify after
// releasing any locks held around the transition. Its zero value is empty.
type TransitionNotice struct {
	pluginID   string
	transition Transition
	observers  []Observer
}

func (n TransitionNotice) Notify() {
	for _, observe := range n.observers {
		observe(n.pluginID, n.transition)
	}
}

// TransitionTo attempts a state transition. Returns an error if the
// transition is not valid.
func (sm *PluginStateMachine) TransitionTo(next PluginPhase, reason string) error {
	notice, err := sm.CollectTransition(next, reason)
	notice.Notify()
	return err
}

// CollectTransition commits a valid transition but leaves notification to
// the caller so it can commit a matching plugin record under its own lock.
func (sm *PluginStateMachine) CollectTransition(next PluginPhase, reason string) (TransitionNotice, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if !IsValidTransition(sm.phase, next) {
		if p := transitionLogger.Load(); p != nil {
			(*p).Warnw(context.Background(), "plugin lifecycle transition rejected",
				"pluginID", sm.pluginID, "from", string(sm.phase), "to", string(next))
		}
		return TransitionNotice{}, fmt.Errorf("invalid transition %s → %s for plugin %s", sm.phase, next, sm.pluginID)
	}
	return sm.recordLocked(next, reason, false), nil
}

// ForcePhase sets the phase without validation. Use only during
// reconciliation or initial load from persisted state.
func (sm *PluginStateMachine) ForcePhase(phase PluginPhase, reason string) {
	sm.CollectForcedPhase(phase, reason).Notify()
}

// CollectForcedPhase is ForcePhase with notification left to the caller.
func (sm *PluginStateMachine) CollectForcedPhase(phase PluginPhase, reason string) TransitionNotice {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return sm.recordLocked(phase, "force: "+reason, true)
}

func (sm *PluginStateMachine) recordLocked(phase PluginPhase, reason string, forced bool) TransitionNotice {
	t := Transition{From: sm.phase, To: phase, Reason: reason, Timestamp: time.Now()}
	sm.phase = phase
	if len(sm.history) >= maxHistory {
		sm.history = sm.history[1:]
	}
	sm.history = append(sm.history, t)
	logTransition(sm.pluginID, t, forced)
	// AddObserver only appends; the captured prefix is immutable.
	return TransitionNotice{pluginID: sm.pluginID, transition: t, observers: sm.observers}
}

// AddObserver registers a callback for state transitions.
func (sm *PluginStateMachine) AddObserver(obs Observer) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.observers = append(sm.observers, obs)
}

// History returns a copy of the transition history.
func (sm *PluginStateMachine) History() []Transition {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	out := make([]Transition, len(sm.history))
	copy(out, sm.history)
	return out
}
