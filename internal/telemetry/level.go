package telemetry

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// LevelEvent is the page event that carries the effective consent level as a [LevelState].
const LevelEvent = "telemetry/level"

// envTelemetry caps the level at the level it names (plan 01 §2.1). The SDK resolver reads
// only its value off.
const envTelemetry = "OMNIVIEW_TELEMETRY"

// What decided an effective level, named as the hub's LevelSource names them.
const (
	LevelSourceSettings = "settings"
	LevelSourcePolicy   = "policy"
	LevelSourceEnv      = "env"
)

// LevelState is the effective consent level and what decided it, as the page receives it.
type LevelState struct {
	// Level is off, local, crash, error or all.
	Level string `json:"level"`
	// Locked is true when the machine policy fixes the level, so the user cannot change it.
	Locked bool `json:"locked"`
	// Source is what decided the level: settings, policy or env.
	Source string `json:"source"`
}

// LevelPolicy is the part of the machine policy file that the level model reads.
type LevelPolicy struct {
	// Level is the highest level the user may choose; empty means no cap.
	Level privacy.Level
	// Locked fixes the level at Level, whatever the user chose.
	Locked bool
}

// LevelInputs are what the effective level is resolved from besides the user's setting.
// The zero value reads no environment and has no policy.
type LevelInputs struct {
	Getenv func(string) string
	Policy *LevelPolicy
}

// SystemLevelInputs reads the process environment and the platform's machine policy file.
// A policy that cannot be read or is invalid is ignored, and the error says why.
func SystemLevelInputs() (LevelInputs, error) {
	policy, err := LoadLevelPolicy(privacy.MachinePolicyPath())
	return LevelInputs{Getenv: os.Getenv, Policy: policy}, err
}

// LoadLevelPolicy reads the level cap and lock from the policy file at path. A missing file
// returns (nil, nil). Other policy fields are left to the SDK and later work.
func LoadLevelPolicy(path string) (*LevelPolicy, error) {
	policy, err := privacy.LoadMachinePolicy(path)
	if err != nil || policy == nil {
		return nil, err
	}
	// The SDK's policy type has no lock yet, so the lock is read from the same file.
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lock struct {
		LockLevel bool `json:"lockLevel"`
	}
	if err = json.Unmarshal(raw, &lock); err != nil {
		return nil, fmt.Errorf("telemetry: policy %s: %w", path, err)
	}
	return &LevelPolicy{Level: policy.TelemetryLevel, Locked: lock.LockLevel && policy.TelemetryLevel != ""}, nil
}

// ResolveLevel applies plan 01 §2.1, strongest first: DO_NOT_TRACK and OMNIVIEW_TELEMETRY=off
// give off; OMNIVIEW_TELEMETRY=<level> caps the level; the machine policy caps it, or fixes it
// when locked; then the user's setting, or [privacy.DefaultLevel] when it is empty or unknown.
func ResolveLevel(user privacy.Level, in LevelInputs) LevelState {
	if !user.Valid() {
		user = privacy.DefaultLevel
	}
	getenv := in.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	var policy *privacy.MachinePolicy
	locked := false
	if p := in.Policy; p != nil && p.Level.Valid() {
		policy = &privacy.MachinePolicy{TelemetryLevel: p.Level, Endpoint: ""}
		if p.Locked {
			user, locked = p.Level, true
		}
	}
	level := privacy.ResolveLevel(user, policy, getenv)
	source := LevelSourceSettings
	switch {
	case privacy.ResolveLevel(privacy.LevelAll, nil, getenv) == privacy.LevelOff:
		source = LevelSourceEnv
	case locked || level != user:
		source = LevelSourcePolicy
	}
	if limit, err := privacy.ParseLevel(getenv(envTelemetry)); err == nil && !limit.AtLeast(level) {
		level, source = limit, LevelSourceEnv
	}
	return LevelState{Level: string(level), Locked: locked, Source: source}
}

// levelPublisher sends the effective level to the page, and to the host's own listeners,
// when it changes.
type levelPublisher struct {
	mu        sync.Mutex
	publish   func(name string, data any)
	listeners []func(LevelState)
	published LevelState
	started   bool
}

// PublishLevel sends the effective level to publish now, as [LevelEvent], and again after
// each ApplyConfig that changes it. publish runs outside the service's locks.
func (s *Service) PublishLevel(publish func(name string, data any)) {
	s.level.mu.Lock()
	defer s.level.mu.Unlock()
	s.level.publish = publish
	s.level.published, s.level.started = s.Config().Level(), true
	publish(LevelEvent, s.level.published)
}

// OnLevel calls fn with the effective level now, and again after each ApplyConfig that
// changes it, in order. fn must not block: it runs under the publisher's lock, which keeps
// the calls in the order of the changes.
func (s *Service) OnLevel(fn func(LevelState)) {
	s.level.mu.Lock()
	defer s.level.mu.Unlock()
	s.level.listeners = append(s.level.listeners, fn)
	if !s.level.started {
		s.level.published, s.level.started = s.Config().Level(), true
	}
	fn(s.level.published)
}

// publishLevelChange sends the effective level if it differs from the last one sent.
func (s *Service) publishLevelChange() {
	s.level.mu.Lock()
	defer s.level.mu.Unlock()
	if !s.level.started {
		return
	}
	state := s.Config().Level()
	if state == s.level.published {
		return
	}
	s.level.published = state
	if s.level.publish != nil {
		s.level.publish(LevelEvent, state)
	}
	for _, fn := range s.level.listeners {
		fn(state)
	}
}
