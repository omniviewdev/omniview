package resource

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// checkPolicy answers the engine from the person's settings. The engine knows an opaque connection ID; the host knows
// the plugin and route it denotes. A check of a plugin runs on the connections of its own plugin, and on those of a plugin
// that its manifest asks something of, where the type is lent to it (check_lending.go).
type checkPolicy struct{ host *CheckHost }

var (
	_ checks.Settings = checkPolicy{host: nil}
	_ checks.Redactor = checkPolicy{host: nil}
)

func (p checkPolicy) key(connection string) (ingestConnectionKey, bool) {
	p.host.mu.Lock()
	defer p.host.mu.Unlock()
	key, ok := p.host.ids[connection]
	return key, ok
}

func (p checkPolicy) Check(ctx context.Context, connection string, info checks.CheckInfo) (checks.CheckSettings, error) {
	var off checks.CheckSettings
	if err := ctx.Err(); err != nil {
		return off, err
	}
	key, ok := p.key(connection)
	// The engine has already validated the ID and the pack's ownership.
	owner := checkOwner(info.ID)
	if !ok || !p.host.background() || owner != key.pluginID && !slices.Contains(p.host.Lenders(key.pluginID, key.connection), owner) {
		return off, nil
	}
	return p.host.store.For(key.pluginID, key.connection).Check(info, p.host.development), nil
}

func (p checkPolicy) Suppressions(ctx context.Context, connection string) ([]checks.Suppression, error) {
	key, ok := p.key(connection)
	if !ok {
		return nil, ctx.Err()
	}
	document := p.host.store.For(key.pluginID, key.connection)
	suppressions := make([]checks.Suppression, len(document.Suppressions))
	for i := range document.Suppressions {
		suppressions[i] = document.Suppressions[i].Suppression
	}
	return suppressions, ctx.Err()
}

// The engine installs one watch on its first observation and stops it on Close. The host tells it of the settings
// (settingsOf).
func (p checkPolicy) Watch(ctx context.Context, changed func(string)) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h := p.host
	h.mu.Lock()
	h.changed = changed
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.changed = nil
		h.mu.Unlock()
	}, nil
}

// Redact keeps no value of a sensitive subject, and takes the credentials out of any other, reading it under its name so
// that a name that says it holds a credential is heeded.
func (checkPolicy) Redact(_ context.Context, subject *checks.Subject, name string, value json.RawMessage) (json.RawMessage, error) {
	if subject.Sensitive {
		return nil, checks.ErrWithheld
	}
	document, err := json.Marshal(map[string]json.RawMessage{name: value})
	if err != nil {
		return nil, err
	}
	var redacted map[string]json.RawMessage
	if err = json.Unmarshal(agentout.RedactJSON(document), &redacted); err != nil {
		return nil, err
	}
	return redacted[name], nil
}

// checkSinks hears every transition of a finding: the host wakes what shows badges, and passes it on.
type checkSinks struct {
	host   *CheckHost
	others []checks.FindingSink
}

var (
	_ checks.FindingSink   = (*checkSinks)(nil)
	_ checks.FirstPassSink = (*checkSinks)(nil)
)

func (s *checkSinks) Transition(ctx context.Context, transition checks.Transition) {
	s.changed(transition.Finding.Connection, transition.Finding.Type)
	// A change of a sentence or a suppression says nothing of whether a fix worked, and a judgement can cause one.
	switch transition.Kind {
	case checks.TransitionOpened, checks.TransitionCleared, checks.TransitionReopened, checks.TransitionStale,
		checks.TransitionConfirmed, checks.TransitionSubjectGone, checks.TransitionWithdrawn:
		if key, held := s.keyOf(transition.Finding.Connection); held {
			s.host.fixes.Changed(key.pluginID, key.connection, transition.Finding.ID)
		}
	case checks.TransitionSuppressed, checks.TransitionUnsuppressed, checks.TransitionUpdated, checks.TransitionReread:
	}
	for _, sink := range s.others {
		sink.Transition(ctx, transition)
	}
}

func (s *checkSinks) Quarantined(ctx context.Context, quarantine checks.Quarantine) {
	s.changed(quarantine.Connection, "")
	if key, held := s.keyOf(quarantine.Connection); held {
		s.host.fixes.Quarantined(key.pluginID, key.connection, quarantine.Check)
	}
	for _, sink := range s.others {
		sink.Quarantined(ctx, quarantine)
	}
}

func (s *checkSinks) Released(ctx context.Context, release checks.Release) {
	s.changed(release.Connection, "")
	for _, sink := range s.others {
		sink.Released(ctx, release)
	}
}

// FirstPassed tells the windows and who follows the connection that what was not checked now is: a pass that found
// nothing tells no finding, and a window may show that the check had not run. It wakes no badge: none changed.
func (s *checkSinks) FirstPassed(_ context.Context, pass checks.FirstPass) {
	if key, held := s.keyOf(pass.Connection); held {
		s.host.announceCoverage(key)
	}
}

// keyOf is the plugin and connection of a connection of the engine.
func (s *checkSinks) keyOf(id string) (ingestConnectionKey, bool) {
	s.host.mu.Lock()
	defer s.host.mu.Unlock()
	key, held := s.host.ids[id]
	return key, held
}

// changed wakes what shows the badges of a connection, and remembers the type, so that its publication wakes again.
func (s *checkSinks) changed(id, typ string) {
	h := s.host
	h.mu.Lock()
	c := h.connections[h.ids[id]]
	if c == nil {
		h.mu.Unlock()
		return
	}
	if typ != "" {
		if c.pending == nil {
			c.pending = make(map[string]struct{})
		}
		c.pending[typ] = struct{}{}
	}
	h.mu.Unlock()
	h.findingsChanged(c.key)
}
