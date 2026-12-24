package memports

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// settingKey names a check on a connection.
type settingKey struct {
	connection, check string
}

// override is what a test set for one check on one connection. A nil enabled leaves the default of its maturity.
type override struct {
	enabled  *bool
	params   map[string]json.RawMessage
	severity severity.Severity
}

// Settings is a checks.Settings that holds what a test set in memory. A check that nothing was set for is on or off as its
// maturity says: stable checks are on, incubating ones off, and sandbox ones on only in developer mode. Each change calls the
// engine that watches, as the host's settings do.
type Settings struct {
	mu           sync.Mutex
	developer    bool
	overrides    map[settingKey]override
	suppressions map[string][]checks.Suppression
	watchers     map[int]func(connection string)
	nextWatcher  int
	failure      error
}

var _ checks.Settings = (*Settings)(nil)

// NewSettings returns settings that hold the defaults.
func NewSettings() *Settings {
	s := new(Settings)
	s.overrides = make(map[settingKey]override)
	s.suppressions = make(map[string][]checks.Suppression)
	s.watchers = make(map[int]func(string))
	return s
}

// Check implements checks.Settings.
func (s *Settings) Check(_ context.Context, connection string, info checks.CheckInfo) (checks.CheckSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return checks.CheckSettings{Enabled: false, Params: nil, Severity: ""}, s.failure
	}
	set := s.overrides[settingKey{connection: connection, check: info.ID}]
	enabled := info.Maturity == check.MaturityStable || (info.Maturity == check.MaturitySandbox && s.developer)
	if set.enabled != nil {
		enabled = *set.enabled
	}
	return checks.CheckSettings{Enabled: enabled, Params: set.params, Severity: set.severity}, nil
}

// Suppressions implements checks.Settings.
func (s *Settings) Suppressions(_ context.Context, connection string) ([]checks.Suppression, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return nil, s.failure
	}
	return slices.Clone(s.suppressions[connection]), nil
}

// Watch implements checks.Settings.
func (s *Settings) Watch(_ context.Context, changed func(connection string)) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextWatcher
	s.nextWatcher++
	s.watchers[id] = changed
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, id)
	}, nil
}

// notify calls the watchers with a connection, or with the empty text for all of them.
func (s *Settings) notify(connection string) {
	s.mu.Lock()
	watchers := make([]func(string), 0, len(s.watchers))
	for _, id := range slices.Sorted(keys(s.watchers)) {
		watchers = append(watchers, s.watchers[id])
	}
	s.mu.Unlock()
	for _, changed := range watchers {
		changed(connection)
	}
}

func keys[V any](m map[int]V) func(yield func(int) bool) {
	return func(yield func(int) bool) {
		for key := range m {
			if !yield(key) {
				return
			}
		}
	}
}

// update changes the override of a check on a connection and tells the watchers.
func (s *Settings) update(connection, checkID string, change func(o *override)) {
	s.mu.Lock()
	key := settingKey{connection: connection, check: checkID}
	set := s.overrides[key]
	change(&set)
	s.overrides[key] = set
	s.mu.Unlock()
	s.notify(connection)
}

// Enable turns a check on or off on a connection.
func (s *Settings) Enable(connection, checkID string, on bool) {
	s.update(connection, checkID, func(o *override) { o.enabled = &on })
}

// SetParams sets the values of the parameters of a check on a connection.
func (s *Settings) SetParams(connection, checkID string, params map[string]json.RawMessage) {
	s.update(connection, checkID, func(o *override) { o.params = params })
}

// SetSeverity gives a check another severity on a connection. The empty severity gives it back.
func (s *Settings) SetSeverity(connection, checkID string, level severity.Severity) {
	s.update(connection, checkID, func(o *override) { o.severity = level })
}

// SetSuppressions sets the suppressions of a connection.
func (s *Settings) SetSuppressions(connection string, list ...checks.Suppression) {
	s.mu.Lock()
	s.suppressions[connection] = slices.Clone(list)
	s.mu.Unlock()
	s.notify(connection)
}

// SetDeveloperMode turns developer mode on or off for every connection.
func (s *Settings) SetDeveloperMode(on bool) {
	s.mu.Lock()
	s.developer = on
	s.mu.Unlock()
	s.notify("")
}

// Fail makes every read return err, until it is called with nil. It does not tell the watchers.
func (s *Settings) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failure = err
}

// Touch tells the watchers that the settings of a connection changed, or of every connection for the empty text, with
// nothing changed.
func (s *Settings) Touch(connection string) { s.notify(connection) }
