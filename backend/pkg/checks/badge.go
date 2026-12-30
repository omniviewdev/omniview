package checks

import (
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Badge counts confirmed open findings on a subject and its parts. Severity is the
// highest effective severity among them, or empty when Count is zero.
type Badge struct {
	Count    int
	Severity severity.Severity
}

// OpenBadge reports only findings confirmed on the caller's current Subject.Version and reference.
// The source can publish a new version before evaluation catches up.
func (e *Engine) OpenBadge(connection, key string, reference resourcev2.ResourceReference, version uint64) Badge {
	return e.store.OpenBadge(connection, key, reference, version)
}

// OpenBadge reads only the findings indexed under key on this connection. During a relist
// even a finding confirmed early in the pass waits for the whole type to settle.
func (s *Store) OpenBadge(connection, key string, reference resourcev2.ResourceReference, version uint64) Badge {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var badge Badge
	p := s.parts[connection]
	if s.closed || p == nil {
		return badge
	}
	if _, relisting := p.relisting[reference.Address.Type]; relisting {
		return badge
	}
	for _, f := range p.bySubject[key] {
		if f.State != StateOpen || f.IsStale() || f.inputVersion != version || !sameBadgeReference(&f.Reference, &reference) {
			continue
		}
		badge.Count++
		if f.Severity.Rank() > badge.Severity.Rank() {
			badge.Severity = f.Severity
		}
	}
	return badge
}

// A key can outlive the authority or incarnation. Also check that the caller paired
// it with the right address. Scope order is immaterial and neither slice is ours to sort.
func sameBadgeReference(held, requested *resourcev2.ResourceReference) bool {
	a, b := &held.Address, &requested.Address
	if referenceChanged(*held, *requested) || a.Provider != b.Provider || a.Type != b.Type || a.ID != b.ID || len(a.Scope) != len(b.Scope) {
		return false
	}
	for i, entry := range a.Scope {
		if entry != b.Scope[i] && !inScope(b.Scope, entry.Dimension, entry.Value) {
			return false
		}
	}
	return true
}
