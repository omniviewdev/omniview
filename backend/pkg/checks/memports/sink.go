package memports

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// Call is one call that a Sink took. Exactly one of the three fields is set.
type Call struct {
	// Transition is set for a call of Transition.
	Transition *checks.Transition
	// Quarantined is set for a call of Quarantined.
	Quarantined *checks.Quarantine
	// Released is set for a call of Released.
	Released *checks.Release
}

// Sink is a checks.FindingSink that records its calls in the order they came. The store tells a sink from one goroutine
// for each connection, so the order across connections is the order they happened to arrive in, and the order within
// one connection is the order of the store.
type Sink struct {
	mu    sync.Mutex
	calls []Call
}

// Transition records a transition.
func (s *Sink) Transition(_ context.Context, transition checks.Transition) {
	s.record(Call{Transition: &transition, Quarantined: nil, Released: nil})
}

// Quarantined records the start of a quarantine.
func (s *Sink) Quarantined(_ context.Context, quarantine checks.Quarantine) {
	s.record(Call{Transition: nil, Quarantined: &quarantine, Released: nil})
}

// Released records the end of a quarantine.
func (s *Sink) Released(_ context.Context, release checks.Release) {
	s.record(Call{Transition: nil, Quarantined: nil, Released: &release})
}

func (s *Sink) record(call Call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
}

// Calls returns every call taken so far, in order. The slice is the caller's.
func (s *Sink) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := make([]Call, len(s.calls))
	copy(calls, s.calls)
	return calls
}

// Transitions returns the transitions taken so far, in order.
func (s *Sink) Transitions() []checks.Transition {
	s.mu.Lock()
	defer s.mu.Unlock()
	var transitions []checks.Transition
	for i := range s.calls {
		if s.calls[i].Transition != nil {
			transitions = append(transitions, *s.calls[i].Transition)
		}
	}
	return transitions
}

// Kinds returns the kinds of the transitions taken so far for one connection, in order: the shape of what happened to
// the findings of that connection.
func (s *Sink) Kinds(connection string) []checks.TransitionKind {
	var kinds []checks.TransitionKind
	for _, transition := range s.Transitions() {
		if transition.Finding.Connection == connection {
			kinds = append(kinds, transition.Kind)
		}
	}
	return kinds
}
