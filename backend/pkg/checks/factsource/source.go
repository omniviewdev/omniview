// Package factsource says to the derived store what the checks of each connection found on each object, for visual rules.
// It is told that a connection changed, and says all there is of it again, at most once in a while.
//
// What is said is the open and confirmed findings: not a suppressed one, not one that is stale, and nothing of a
// connection that is not served.
package factsource

import (
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// quiet is the least time between two rebuilds.
const quiet = 100 * time.Millisecond

// Host is what the source asks about connections. [resource.CheckHost] implements it: it answers no findings for a
// connection that is not served.
type Host interface {
	Findings(pluginID, connection string, query checks.Query) checks.Snapshot
}

// Store is where the source says it. [derived.Engine] implements it.
type Store interface {
	SetCheckFacts(plugin, connection string, byAddressKey map[string][]derived.CheckFinding)
}

type connection struct{ plugin, id string }

// Source says what the checks found.
type Source struct {
	host  Host
	store Store

	mu     sync.Mutex
	dirty  map[connection]bool
	timer  *time.Timer
	closed bool

	// flushing is held by the one rebuild that runs, and guards keys.
	flushing sync.Mutex
	// keys are the address keys of the findings last said, so that one that is the same is not encoded again.
	keys map[connection]map[*checks.Finding]string
}

// New returns a source over a host and a store. It says nothing until it is told of a change.
func New(host Host, store Store) *Source {
	return &Source{ //nolint:exhaustruct // The zero values are those of nothing said.
		host: host, store: store, dirty: map[connection]bool{}, keys: map[connection]map[*checks.Finding]string{},
	}
}

// Changed says that what the checks say of a connection may be another. It returns at once and does not ask the host.
func (s *Source) Changed(pluginID, connectionID string) {
	if connectionID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.dirty[connection{plugin: pluginID, id: connectionID}] = true
	if s.timer == nil {
		s.timer = time.AfterFunc(quiet, s.flush)
	}
}

// Close stops the rebuilds. It waits for one that runs.
func (s *Source) Close() {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
	s.flushing.Lock()
	defer s.flushing.Unlock()
}

func (s *Source) flush() {
	s.flushing.Lock()
	defer s.flushing.Unlock()
	s.mu.Lock()
	dirty := s.dirty
	s.dirty, s.timer = map[connection]bool{}, nil
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	for of := range dirty {
		s.rebuild(of)
	}
}

// rebuild says all there is of one connection. flushing is held.
func (s *Source) rebuild(of connection) {
	before := s.keys[of]
	next := map[*checks.Finding]string{}
	byAddressKey := map[string][]derived.CheckFinding{}
	var open checks.Query
	open.State = checks.StateOpen
	for f := range s.host.Findings(of.plugin, of.id, open).All() {
		if f.Stale != nil {
			continue
		}
		key, held := before[f]
		if !held {
			var err error
			// A reference that names no address has no key, and no object is styled by it.
			if key, err = resourcev2.AddressKey(f.Reference.Address); err != nil {
				continue
			}
		}
		next[f] = key
		byAddressKey[key] = append(byAddressKey[key], derived.CheckFinding{ID: f.ID, Severity: f.Severity})
	}
	if len(next) == 0 {
		delete(s.keys, of)
	} else {
		s.keys[of] = next
	}
	s.store.SetCheckFacts(of.plugin, of.id, byAddressKey)
}
