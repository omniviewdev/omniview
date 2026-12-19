package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func envOf(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestResolveLevelPrecedence(t *testing.T) {
	capError := &Policy{Level: privacy.LevelError, LockLevel: false}
	lockCrash := &Policy{Level: privacy.LevelCrash, LockLevel: true}
	for _, tc := range []struct {
		name   string
		user   privacy.Level
		env    map[string]string
		policy *Policy
		want   LevelState
	}{
		{"default is local", "", nil, nil, LevelState{Level: "local", Locked: false, Source: LevelSourceSettings}},
		{"unknown setting is the default", "loud", nil, nil, LevelState{Level: "local", Locked: false, Source: LevelSourceSettings}},
		{"user setting", privacy.LevelError, nil, nil, LevelState{Level: "error", Locked: false, Source: LevelSourceSettings}},
		{"user off", privacy.LevelOff, nil, nil, LevelState{Level: "off", Locked: false, Source: LevelSourceSettings}},
		{"policy caps", privacy.LevelAll, nil, capError, LevelState{Level: "error", Locked: false, Source: LevelSourcePolicy}},
		{"policy cap above the user's choice", privacy.LevelCrash, nil, capError, LevelState{Level: "crash", Locked: false, Source: LevelSourceSettings}},
		{"policy lock raises", privacy.LevelLocal, nil, lockCrash, LevelState{Level: "crash", Locked: true, Source: LevelSourcePolicy}},
		{"policy lock lowers", privacy.LevelAll, nil, lockCrash, LevelState{Level: "crash", Locked: true, Source: LevelSourcePolicy}},
		{"env caps below the policy", privacy.LevelAll, map[string]string{envTelemetry: "local"}, capError, LevelState{Level: "local", Locked: false, Source: LevelSourceEnv}},
		{"env cap above the level changes nothing", privacy.LevelCrash, map[string]string{envTelemetry: "all"}, nil, LevelState{Level: "crash", Locked: false, Source: LevelSourceSettings}},
		{"env cap is case-insensitive", privacy.LevelAll, map[string]string{envTelemetry: " Error "}, nil, LevelState{Level: "error", Locked: false, Source: LevelSourceEnv}},
		{"unknown env value is ignored", privacy.LevelAll, map[string]string{envTelemetry: "quiet"}, nil, LevelState{Level: "all", Locked: false, Source: LevelSourceSettings}},
		{"env off beats a lock", privacy.LevelAll, map[string]string{envTelemetry: "off"}, lockCrash, LevelState{Level: "off", Locked: true, Source: LevelSourceEnv}},
		{"DO_NOT_TRACK", privacy.LevelAll, map[string]string{"DO_NOT_TRACK": "1"}, nil, LevelState{Level: "off", Locked: false, Source: LevelSourceEnv}},
		{"DO_NOT_TRACK beats a lock and an env cap", privacy.LevelAll, map[string]string{"DO_NOT_TRACK": "1", envTelemetry: "all"}, lockCrash, LevelState{Level: "off", Locked: true, Source: LevelSourceEnv}},
		{"DO_NOT_TRACK=0 is no request", privacy.LevelAll, map[string]string{"DO_NOT_TRACK": "0"}, nil, LevelState{Level: "all", Locked: false, Source: LevelSourceSettings}},
		{"policy without a level", privacy.LevelAll, nil, &Policy{Level: "", LockLevel: true}, LevelState{Level: "all", Locked: false, Source: LevelSourceSettings}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveLevel(tc.user, LevelInputs{Getenv: envOf(tc.env), Policy: tc.policy})
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestResolveLevelWithoutGetenv(t *testing.T) {
	t.Setenv("DO_NOT_TRACK", "1")
	assert.Equal(t, "all", ResolveLevel(privacy.LevelAll, LevelInputs{Getenv: nil, Policy: nil}).Level,
		"zero inputs read no environment")
}

func writePolicy(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func TestLevelSettingSetsTheUserLevel(t *testing.T) {
	for _, tc := range []struct {
		name      string
		values    map[string]any
		level     privacy.Level
		exporting bool
	}{
		{"absent keeps the default", map[string]any{}, privacy.LevelLocal, false},
		{"all", map[string]any{"level": "all"}, privacy.LevelAll, true},
		{"error", map[string]any{"level": "error"}, privacy.LevelError, false},
		{"off", map[string]any{"level": "off"}, privacy.LevelOff, false},
		{"unknown level is ignored", map[string]any{"level": "everything"}, privacy.LevelLocal, false},
		{"wrong type is ignored", map[string]any{"level": true}, privacy.LevelLocal, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, isDev := range []bool{false, true} {
				cfg := DefaultConfig(isDev).WithSettings(tc.values)
				assert.Equal(t, tc.level, cfg.UserLevel)
				assert.Equal(t, string(tc.level), cfg.Level().Level)
				assert.Equal(t, tc.exporting, cfg.Exporting())
			}
		})
	}
}

func TestExportingNeedsTheUsersChoiceAndTheEffectiveLevel(t *testing.T) {
	doNotTrack := LevelInputs{Getenv: envOf(map[string]string{"DO_NOT_TRACK": "1"}), Policy: nil}
	capped := LevelInputs{Getenv: nil, Policy: &Policy{Level: privacy.LevelError, LockLevel: false}}
	lockedAll := LevelInputs{Getenv: nil, Policy: &Policy{Level: privacy.LevelAll, LockLevel: true}}

	assert.False(t, Config{UserLevel: privacy.LevelAll, LevelInputs: doNotTrack}.Exporting(), "DO_NOT_TRACK stops the exporters")
	assert.False(t, Config{UserLevel: privacy.LevelAll, LevelInputs: capped}.Exporting(), "a policy below all stops them")

	locked := Config{UserLevel: privacy.LevelLocal, LevelInputs: lockedAll}
	assert.Equal(t, "all", locked.Level().Level)
	assert.False(t, locked.Exporting(), "a lock never turns on exporters the user did not turn on")
	assert.True(t, Config{UserLevel: privacy.LevelAll, LevelInputs: lockedAll}.Exporting())

	// Settings changes keep the inputs the config was resolved with.
	withSettings := Config{UserLevel: privacy.LevelLocal, LevelInputs: doNotTrack}.WithSettings(map[string]any{"level": "all"})
	assert.Equal(t, "off", withSettings.Level().Level)
}

type levelEvents struct {
	mu     sync.Mutex
	names  []string
	states []LevelState
}

func (e *levelEvents) publish(name string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.names = append(e.names, name)
	state, _ := data.(LevelState)
	e.states = append(e.states, state)
}

func (e *levelEvents) received() ([]string, []LevelState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.names...), append([]LevelState(nil), e.states...)
}

func TestLevelEventOnStartAndOnChange(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	ctx := context.Background()
	svc := New(Config{UserLevel: privacy.LevelLocal}, "test", "abc", "2026-01-01", true, t.TempDir())
	require.NoError(t, svc.Init(ctx))
	defer func() { _ = svc.Shutdown(ctx) }()

	events := &levelEvents{}
	svc.PublishLevel(events.publish)
	names, states := events.received()
	require.Equal(t, []string{"telemetry/level"}, names)
	require.Equal(t, []LevelState{{Level: "local", Locked: false, Source: LevelSourceSettings}}, states)

	// A change that keeps the level sends nothing.
	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"profiling": true})))
	_, states = events.received()
	require.Len(t, states, 1)

	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"level": "all"})))
	_, states = events.received()
	require.Equal(t, LevelState{Level: "all", Locked: false, Source: LevelSourceSettings}, states[len(states)-1])
	require.Len(t, states, 2)

	// A config that fails to apply leaves the level, so nothing is sent.
	bad := svc.Config().WithSettings(map[string]any{"level": "local"})
	bad.ClientID = "not a valid id!"
	require.Error(t, svc.ApplyConfig(ctx, bad))
	_, states = events.received()
	require.Len(t, states, 2)

	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"level": "local"})))
	names, states = events.received()
	require.Equal(t, []string{"telemetry/level", "telemetry/level", "telemetry/level"}, names)
	require.Equal(t, LevelState{Level: "local", Locked: false, Source: LevelSourceSettings}, states[2])

	assert.Equal(t, states[2], NewTelemetryBinding(svc).Level(), "the page can read the level it missed")
}

func TestLevelEventCarriesTheLock(t *testing.T) {
	inputs := LevelInputs{Getenv: nil, Policy: &Policy{Level: privacy.LevelCrash, LockLevel: true}}
	svc := New(Config{UserLevel: privacy.LevelAll, LevelInputs: inputs}, "test", "abc", "2026-01-01", true, t.TempDir())
	events := &levelEvents{}
	svc.PublishLevel(events.publish)
	_, states := events.received()
	require.Equal(t, []LevelState{{Level: "crash", Locked: true, Source: LevelSourcePolicy}}, states)
}

func TestOnLevelHearsTheLevelNowAndOnEachChange(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	ctx := context.Background()
	svc := New(Config{UserLevel: privacy.LevelLocal}, "test", "abc", "2026-01-01", true, t.TempDir())
	require.NoError(t, svc.Init(ctx))
	defer func() { _ = svc.Shutdown(ctx) }()

	var levels []string
	svc.OnLevel(func(state LevelState) { levels = append(levels, state.Level) })
	require.Equal(t, []string{"local"}, levels, "a listener hears the level it starts at")

	// Without a page publisher, a change still reaches the listener, and a change that
	// keeps the level does not.
	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"profiling": true})))
	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"level": "all"})))
	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"level": "local"})))
	require.Equal(t, []string{"local", "all", "local"}, levels)

	// The page publisher, added later, and the listener hear the same changes.
	events := &levelEvents{}
	svc.PublishLevel(events.publish)
	require.NoError(t, svc.ApplyConfig(ctx, svc.Config().WithSettings(map[string]any{"level": "all"})))
	_, states := events.received()
	require.Equal(t, []string{"local", "all"}, []string{states[0].Level, states[1].Level})
	require.Equal(t, []string{"local", "all", "local", "all"}, levels)
}

func TestResolveLevelRemoteOnlyLowers(t *testing.T) {
	lockAll := &Policy{Level: privacy.LevelAll, LockLevel: true}
	for _, tc := range []struct {
		name   string
		user   privacy.Level
		remote privacy.Level
		policy *Policy
		want   LevelState
	}{
		{"lowers", privacy.LevelAll, privacy.LevelCrash, nil, LevelState{Level: "crash", Source: LevelSourceRemote}},
		{"lowers a lock", privacy.LevelLocal, privacy.LevelOff, lockAll, LevelState{Level: "off", Locked: true, Source: LevelSourceRemote}},
		{"cannot raise", privacy.LevelCrash, privacy.LevelAll, nil, LevelState{Level: "crash", Source: LevelSourceSettings}},
		{"cannot raise a policy cap", privacy.LevelAll, privacy.LevelAll, &Policy{Level: privacy.LevelError}, LevelState{Level: "error", Source: LevelSourcePolicy}},
		{"unknown directive is ignored", privacy.LevelAll, "paused", nil, LevelState{Level: "all", Source: LevelSourceSettings}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ResolveLevel(tc.user, LevelInputs{Remote: tc.remote, Policy: tc.policy}))
		})
	}
}

func TestResolveLevelCarriesThePolicyWarning(t *testing.T) {
	got := ResolveLevel(privacy.LevelAll, LevelInputs{PolicyWarning: PolicyWarningText})
	assert.Equal(t, LevelState{Level: "all", Source: LevelSourceSettings, PolicyWarning: PolicyWarningText}, got,
		"a refused policy file lowers nothing and says so")
}
