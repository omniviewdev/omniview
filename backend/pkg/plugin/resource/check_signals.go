package resource

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// CheckSignals is what the checks read signals from. With no Hub no check that binds a signal loads.
type CheckSignals struct {
	Hub signalbind.Hub
	// Saved are the sources that a person saved for connections. It may be nil.
	Saved signalbind.Saved
	// Serves says whether a plugin serves signals.
	Serves func(pluginID string) bool
	// Connected says whether the host reads a connection, the subject's or a saved source's.
	Connected func(access.Key) bool
	// OnRetired has its argument told of every retirement that the hub is told: of a connection of a plugin, and of all
	// of them with no connection.
	OnRetired func(func(pluginID, connection string))
}

// CheckSourceCoverage is a source of signals that keeps something from the checks of a connection.
type CheckSourceCoverage struct {
	// Check and Binding are the binding that reads nothing, and are empty in the entry of a saved source that is not
	// connected.
	Check, Binding string
	Kind           check.Kind
	Reason         CheckCoverageReason
	// Subjects is how many objects the reason keeps a value from.
	Subjects int
	Since    time.Time
	// Plugin and Connection name the saved source that is not connected.
	Plugin, Connection string
}

// signalHost is the checks' host as the reader of their signals asks it.
type signalHost struct {
	*CheckHost
	signals CheckSignals
}

var _ signalbind.Host = (*signalHost)(nil)

// Route implements signalbind.Host. A connection that checks do not read has none.
func (s signalHost) Route(connection string) (signalbind.Route, bool) {
	var none signalbind.Route
	s.mu.Lock()
	key := s.ids[connection]
	var observed *checks.Connection
	if c := s.liveLocked(key); c != nil {
		observed = c.observed
	}
	s.mu.Unlock()
	if observed == nil || !s.enabled(key) {
		return none, false
	}
	return signalbind.Route{Connection: *observed, Key: access.Key{Plugin: key.pluginID, Connection: key.connection}}, true
}

// Connected implements signalbind.Host, with the one rule of the hub's policy.
func (s signalHost) Connected(key access.Key) bool { return s.signals.Connected(key) }

// Serves implements signalbind.Host.
func (s signalHost) Serves(pluginID string) bool { return s.signals.Serves(pluginID) }

// Population returns a function that fails once the objects of a type of a connection are no longer those that are
// followed now.
func (h *CheckHost) Population(connection, typ string) func() error {
	var follower *checkFollower
	h.mu.Lock()
	if c := h.liveLocked(h.ids[connection]); c != nil && c.table[typ] != nil {
		follower = c.table[typ].follower
	}
	h.mu.Unlock()
	return func() error {
		if follower == nil || !follower.stands() {
			return errGraphCheckUnlisted
		}
		return nil
	}
}

// LastRound is the time that the signals held for a check of a connection are read to, and zero while some have not
// been read.
func (h *CheckHost) LastRound(pluginID, connection, checkID string) time.Time {
	held := h.tableOf(ingestConnectionKey{pluginID: pluginID, connection: connection})
	if h.binder == nil || held.observed == nil {
		return time.Time{}
	}
	return h.binder.LastRound(held.observed.ID, checkID)
}

// dropSignalsLocked drops the readings and ends the sessions of a connection that checks read no more, before what
// narrowed it returns. h.mu is held.
func (h *CheckHost) dropSignalsLocked(c *checkConnection) {
	if h.binder != nil && c.observed != nil {
		h.binder.Stopped(c.observed.ID)
	}
}

// sourcesOf is what the reader of the signals says keeps them from the checks of a connection of the engine.
func (h *CheckHost) sourcesOf(connection string) []CheckSourceCoverage {
	if h.binder == nil {
		return nil
	}
	sources := h.binder.Sources(connection)
	out := make([]CheckSourceCoverage, len(sources))
	for i, source := range sources {
		out[i] = CheckSourceCoverage{
			Check: source.Check, Binding: source.Binding, Kind: source.Kind, Reason: CheckCoverageReason(source.Reason),
			Subjects: source.Subjects, Since: source.Since, Plugin: source.Source.Plugin, Connection: source.Source.Connection,
		}
	}
	return out
}
