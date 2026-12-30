package identity

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func open(t *testing.T, dir string, clock *fakeClock) *Store {
	t.Helper()
	s, err := Open(dir, Options{Now: clock.Now})
	require.NoError(t, err)
	return s
}

func readState(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, StateFileName))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	return m
}

func writeRaw(t *testing.T, dir, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, StateFileName), []byte(content), 0o600))
}

func TestOpenFreshWritesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "telemetry")
	s := open(t, dir, newClock())

	require.NoError(t, s.Recovered())
	c := s.Consent()
	assert.Equal(t, privacy.LevelLocal, c.Level)
	assert.Equal(t, SourceUser, c.Source)
	assert.Zero(t, c.Version)
	assert.True(t, c.At.IsZero())
	assert.True(t, c.PromptedAt.IsZero())
	assert.Empty(t, s.Retired())
	_, err := os.Stat(filepath.Join(dir, StateFileName))
	require.ErrorIs(t, err, os.ErrNotExist)

	if runtime.GOOS != "windows" {
		fi, statErr := os.Stat(dir)
		require.NoError(t, statErr)
		assert.Equal(t, os.FileMode(0o700), fi.Mode().Perm())
	}
}

func TestOpenRejectsEmptyDir(t *testing.T) {
	_, err := Open("", Options{})
	require.Error(t, err)
}

func TestInstallIDCreatedOncePersistedAndPrivate(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)

	id, err := s.InstallID()
	require.NoError(t, err)
	u, err := uuid.Parse(id)
	require.NoError(t, err)
	assert.Equal(t, uuid.Version(4), u.Version())

	again, err := s.InstallID()
	require.NoError(t, err)
	assert.Equal(t, id, again)

	m := readState(t, dir)
	assert.InDelta(t, float64(SchemaVersion), m["version"], 0)
	assert.Equal(t, id, m["install_id"])
	assert.Equal(t, clock.Now().Format(time.RFC3339), m["install_id_created_at"])
	assert.Empty(t, m["token"], "the token is a placeholder until the uploader registers")
	assert.Equal(t, "local", m["level"])
	assert.Equal(t, "user", m["level_source"])

	if runtime.GOOS != "windows" {
		fi, statErr := os.Stat(filepath.Join(dir, StateFileName))
		require.NoError(t, statErr)
		assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	}

	reopened := open(t, dir, clock)
	got, err := reopened.InstallID()
	require.NoError(t, err)
	assert.Equal(t, id, got)
}

func TestSessionIDPerProcess(t *testing.T) {
	id := SessionID()
	assert.Len(t, id, 2*sessionIDBytes)
	for _, r := range id {
		assert.True(t, strings.ContainsRune("0123456789abcdef", r), "hex: %q", id)
	}
	assert.Equal(t, id, SessionID())
	s := open(t, t.TempDir(), newClock())
	assert.Equal(t, id, s.SessionID())
	assert.NotEqual(t, id, newSessionID())
}

func TestWriteIsAtomic(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)
	id, err := s.InstallID()
	require.NoError(t, err)
	before, err := os.ReadFile(filepath.Join(dir, StateFileName))
	require.NoError(t, err)

	// A write whose rename fails leaves the old file and the in-memory state as they were,
	// and no temp file behind.
	s.rename = func(string, string) error { return errors.New("disk gone") }
	_, err = s.SetLevel(privacy.LevelAll, SourceUser)
	require.ErrorContains(t, err, "disk gone")
	assert.Equal(t, privacy.LevelLocal, s.Consent().Level)
	got, err := s.InstallID()
	require.NoError(t, err)
	assert.Equal(t, id, got)
	after, err := os.ReadFile(filepath.Join(dir, StateFileName))
	require.NoError(t, err)
	assert.Equal(t, before, after)
	temps, err := filepath.Glob(filepath.Join(dir, tempPattern))
	require.NoError(t, err)
	assert.Empty(t, temps)

	// Once writes work again the next change goes through.
	s.rename = renameFile
	_, err = s.SetLevel(privacy.LevelAll, SourceUser)
	require.NoError(t, err)
	assert.Equal(t, privacy.LevelAll, open(t, dir, clock).Consent().Level)
}

func TestFailedInstallIDIsNotReturned(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, newClock())
	s.rename = func(string, string) error { return errors.New("read-only") }
	id, err := s.InstallID()
	require.Error(t, err)
	assert.Empty(t, id)
	_, statErr := os.Stat(filepath.Join(dir, StateFileName))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestOpenRemovesStaleTemps(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, ".state-123.tmp")
	require.NoError(t, os.WriteFile(stale, []byte("half"), 0o600))
	open(t, dir, newClock())
	_, err := os.Stat(stale)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestCorruptStateIsKeptAsideAndStartsFresh(t *testing.T) {
	validID := uuid.NewString()
	cases := map[string]string{
		"not json":           "{not json",
		"empty":              "",
		"missing version":    `{"level":"all"}`,
		"unknown level":      `{"version":1,"level":"everything"}`,
		"unknown source":     `{"version":1,"level":"all","level_source":"neighbour"}`,
		"negative consent":   `{"version":1,"consent_version":-1}`,
		"malformed id":       `{"version":1,"install_id":"not-a-uuid-but-a-secret-value-123456"}`,
		"uuid v1":            `{"version":1,"install_id":"6ba7b810-9dad-11d1-80b4-00c04fd430c8"}`,
		"malformed retired":  `{"version":1,"retired":[{"install_id":"x","retired_at":"2026-12-01T00:00:00Z"}]}`,
		"wrong install type": `{"version":1,"install_id":42}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeRaw(t, dir, content)
			s := open(t, dir, newClock())

			err := s.Recovered()
			require.ErrorIs(t, err, ErrCorrupt)
			assert.Contains(t, err.Error(), StateFileName+corruptSuffix)
			assert.NotContains(t, err.Error(), "secret-value", "errors never carry ids")
			assert.NotContains(t, err.Error(), validID)
			kept, readErr := os.ReadFile(filepath.Join(dir, StateFileName+corruptSuffix))
			require.NoError(t, readErr)
			assert.Equal(t, content, string(kept))
			_, statErr := os.Stat(filepath.Join(dir, StateFileName))
			require.ErrorIs(t, statErr, os.ErrNotExist)

			assert.Equal(t, privacy.LevelLocal, s.Consent().Level)
			id, idErr := s.InstallID()
			require.NoError(t, idErr)
			assert.NotEmpty(t, id)
			require.NoError(t, open(t, dir, newClock()).Recovered(), "the fresh state reads back")
		})
	}
}

func TestUnreadableStateIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	// A directory where the file should be cannot be read as one, even by root.
	require.NoError(t, os.Mkdir(filepath.Join(dir, StateFileName), 0o700))
	s := open(t, dir, newClock())
	require.ErrorIs(t, s.Recovered(), ErrCorrupt)
	fi, err := os.Stat(filepath.Join(dir, StateFileName+corruptSuffix))
	require.NoError(t, err)
	assert.True(t, fi.IsDir())
	_, err = s.InstallID()
	require.NoError(t, err)
}

func TestMissingLevelFieldsTakeDefaults(t *testing.T) {
	dir := t.TempDir()
	writeRaw(t, dir, `{"version":1}`)
	s := open(t, dir, newClock())
	require.NoError(t, s.Recovered())
	assert.Equal(t, privacy.DefaultLevel, s.Consent().Level)
	assert.Equal(t, SourceUser, s.Consent().Source)
}

func TestLevelChangesRotateAcrossUploadBoundary(t *testing.T) {
	steps := []struct {
		to      privacy.Level
		src     LevelSource
		rotates bool
	}{
		{privacy.LevelAll, SourceUser, true},      // local -> all
		{privacy.LevelError, SourceRemote, false}, // all -> error: both upload
		{privacy.LevelCrash, SourcePolicy, false}, // error -> crash
		{privacy.LevelOff, SourceEnv, true},       // crash -> off
		{privacy.LevelLocal, SourceUser, false},   // off -> local: neither uploads
		{privacy.LevelCrash, SourceUser, true},    // local -> crash
		{privacy.LevelLocal, SourceUser, true},    // crash -> local
	}
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)
	for i, step := range steps {
		clock.Advance(time.Hour)
		before, err := s.InstallID()
		require.NoError(t, err)

		rotated, err := s.SetLevel(step.to, step.src)
		require.NoError(t, err)
		assert.Equal(t, step.rotates, rotated, "step %d to %s", i, step.to)
		assert.Equal(t, step.to, s.Consent().Level)
		assert.Equal(t, step.src, s.Consent().Source)

		after, err := s.InstallID()
		require.NoError(t, err)
		if step.rotates {
			assert.NotEqual(t, before, after, "step %d", i)
			retired := s.Retired()
			require.NotEmpty(t, retired)
			last := retired[len(retired)-1]
			assert.Equal(t, before, last.InstallID)
			assert.True(t, last.RetiredAt.Equal(clock.Now()))
		} else {
			assert.Equal(t, before, after, "step %d", i)
		}
	}
	assert.Len(t, s.Retired(), 4)

	m := readState(t, dir)
	assert.Equal(t, clock.Now().Format(time.RFC3339), m["rotated_at"])
	reopened := open(t, dir, clock)
	assert.Equal(t, s.Retired(), reopened.Retired())
	assert.Equal(t, s.Consent(), reopened.Consent())
}

func TestRotationWithoutInstallIDRetiresNothing(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, newClock())
	rotated, err := s.SetLevel(privacy.LevelAll, SourceUser)
	require.NoError(t, err)
	assert.False(t, rotated)
	assert.Empty(t, s.Retired())
}

func TestSetLevelSameValueWritesNothing(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, newClock())
	rotated, err := s.SetLevel(privacy.LevelLocal, SourceUser)
	require.NoError(t, err)
	assert.False(t, rotated)
	_, statErr := os.Stat(filepath.Join(dir, StateFileName))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestSetLevelRejectsUnknownValues(t *testing.T) {
	s := open(t, t.TempDir(), newClock())
	_, err := s.SetLevel("everything", SourceUser)
	require.Error(t, err)
	_, err = s.SetLevel(privacy.LevelAll, "")
	require.Error(t, err)
	_, err = s.SetConsent(Choice{Level: privacy.LevelAll, Source: SourceUser, Version: -1})
	require.Error(t, err)
	_, err = s.SetConsent(Choice{Level: "", Source: "", Version: 1})
	require.Error(t, err)
	assert.Equal(t, privacy.LevelLocal, s.Consent().Level)
}

func TestConsentFieldsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)

	// Not now twice: each dismissal is counted and stamped, and neither is an answer.
	require.NoError(t, s.MarkPrompted())
	clock.Advance(15 * 24 * time.Hour)
	require.NoError(t, s.MarkPrompted())
	c := s.Consent()
	assert.Equal(t, 2, c.PromptCount)
	assert.True(t, c.PromptedAt.Equal(clock.Now()))
	assert.True(t, c.At.IsZero())
	assert.Zero(t, c.Version)

	clock.Advance(time.Hour)
	_, err := s.SetConsent(Choice{Level: privacy.LevelCrash, Source: SourceUser, Version: 2})
	require.NoError(t, err)
	want := s.Consent()
	assert.Equal(t, 2, want.Version)
	assert.Equal(t, 2, want.PromptCount, "an answer does not count as a dismissal")

	m := readState(t, dir)
	assert.InDelta(t, 2, m["consent_version"], 0)
	assert.InDelta(t, 2, m["prompt_count"], 0)
	assert.Contains(t, m, "consent_at")
	assert.Contains(t, m, "prompted_at")

	assert.Equal(t, want, open(t, dir, clock).Consent())
	peeked, err := Peek(dir)
	require.NoError(t, err)
	assert.Equal(t, want, peeked)
}

func TestSetConsentRecordsAnswer(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)
	first, err := s.InstallID()
	require.NoError(t, err)

	clock.Advance(time.Minute)
	rotated, err := s.SetConsent(Choice{Level: privacy.LevelError, Source: "", Version: 3})
	require.NoError(t, err)
	assert.True(t, rotated)
	c := s.Consent()
	assert.Equal(t, privacy.LevelError, c.Level)
	assert.Equal(t, SourceUser, c.Source)
	assert.Equal(t, 3, c.Version)
	assert.True(t, c.At.Equal(clock.Now()))
	assert.True(t, c.PromptedAt.Equal(clock.Now()))
	second, err := s.InstallID()
	require.NoError(t, err)
	assert.NotEqual(t, first, second)

	// A policy that caps the person's choice records the capped level and its source.
	clock.Advance(time.Minute)
	rotated, err = s.SetConsent(Choice{Level: privacy.LevelCrash, Source: SourcePolicy, Version: 4})
	require.NoError(t, err)
	assert.False(t, rotated)
	assert.Equal(t, SourcePolicy, s.Consent().Source)

	m := readState(t, dir)
	assert.InDelta(t, 4, m["consent_version"], 0)
	assert.Equal(t, clock.Now().Format(time.RFC3339), m["consent_at"])
	assert.Equal(t, "crash", m["level"])
	assert.Equal(t, "policy", m["level_source"])
}

func TestMarkPromptedAndCrashAutoSend(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)
	require.NoError(t, s.MarkPrompted())
	require.NoError(t, s.SetCrashAutoSend(true))
	c := s.Consent()
	assert.True(t, c.PromptedAt.Equal(clock.Now()))
	assert.True(t, c.At.IsZero(), "Not now is not an answer")
	assert.True(t, c.CrashAutoSend)

	reopened := open(t, dir, clock)
	assert.Equal(t, c, reopened.Consent())
}

func TestResetRetiresInstallID(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)

	require.NoError(t, s.Reset())
	_, statErr := os.Stat(filepath.Join(dir, StateFileName))
	require.ErrorIs(t, statErr, os.ErrNotExist, "nothing to retire, nothing written")

	first, err := s.InstallID()
	require.NoError(t, err)
	_, err = s.SetConsent(Choice{Level: privacy.LevelAll, Source: SourceUser, Version: 1})
	require.NoError(t, err)
	second, err := s.InstallID()
	require.NoError(t, err)

	clock.Advance(time.Hour)
	require.NoError(t, s.Reset())
	third, err := s.InstallID()
	require.NoError(t, err)
	assert.NotEqual(t, second, third)
	ids := []string{}
	for _, r := range s.Retired() {
		ids = append(ids, r.InstallID)
	}
	assert.Equal(t, []string{first, second}, ids)
	assert.Equal(t, privacy.LevelAll, s.Consent().Level, "reset keeps the consent answer")
}

func TestLateRegistrationCannotReplaceNewInstallToken(t *testing.T) {
	s := open(t, t.TempDir(), newClock())
	first, err := s.InstallID()
	require.NoError(t, err)
	require.NoError(t, s.Reset())
	second, err := s.InstallID()
	require.NoError(t, err)
	expires := time.Now().UTC().Add(time.Hour)
	require.NoError(t, s.SetTokenFor(second, "current", expires))
	require.Error(t, s.SetTokenFor(first, "late", expires))
	require.Error(t, s.SetTokenFor(first, "", time.Time{}))
	_, _, current := s.TokenFor(first)
	assert.False(t, current)
	token, until := s.Token()
	assert.Equal(t, "current", token)
	assert.Equal(t, expires, until)
}

func TestRotationMovesTokenWithItsID(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	id := uuid.NewString()
	writeRaw(t, dir, `{"version":1,"install_id":"`+id+`","token":"tok-1","token_expires_at":"2027-01-10T00:00:00Z","level":"all","level_source":"user"}`)
	s := open(t, dir, clock)
	require.NoError(t, s.Recovered())

	rotated, err := s.SetLevel(privacy.LevelLocal, SourceUser)
	require.NoError(t, err)
	require.True(t, rotated)

	m := readState(t, dir)
	assert.Empty(t, m["token"])
	assert.NotContains(t, m, "token_expires_at")
	assert.NotContains(t, m, "install_id")
	retired, ok := m["retired"].([]any)
	require.True(t, ok)
	require.Len(t, retired, 1)
	entry, ok := retired[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, id, entry["install_id"])
	assert.Equal(t, "tok-1", entry["token"])
}

func TestRetiredIDsExpireAndAreBounded(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)
	_, err := s.InstallID()
	require.NoError(t, err)
	require.NoError(t, s.Reset())
	require.Len(t, s.Retired(), 1)

	clock.Advance(RetiredKeep - time.Minute)
	require.Len(t, open(t, dir, clock).Retired(), 1, "kept until 30 days")
	clock.Advance(2 * time.Minute)
	require.Empty(t, open(t, dir, clock).Retired(), "dropped on open after 30 days")
	_, err = s.InstallID()
	require.NoError(t, err)
	assert.Empty(t, s.Retired(), "dropped on the next write")

	for range MaxRetired + 5 {
		clock.Advance(time.Minute)
		_, err = s.InstallID()
		require.NoError(t, err)
		require.NoError(t, s.Reset())
	}
	assert.Len(t, s.Retired(), MaxRetired)
}

func TestNewerFieldsAndVersionAreKept(t *testing.T) {
	dir := t.TempDir()
	writeRaw(t, dir, `{"version":3,"level":"crash","level_source":"user","migrated_settings_v1":true,"uploads":{"last":"2026-12-01T00:00:00Z"}}`)
	s := open(t, dir, newClock())
	require.NoError(t, s.Recovered())
	assert.Equal(t, privacy.LevelCrash, s.Consent().Level)

	require.NoError(t, s.SetCrashAutoSend(true))
	m := readState(t, dir)
	assert.InDelta(t, 3, m["version"], 0, "a newer schema version is not lowered")
	assert.Equal(t, true, m["migrated_settings_v1"])
	assert.Equal(t, map[string]any{"last": "2026-12-01T00:00:00Z"}, m["uploads"])
	assert.Equal(t, true, m["crash_auto_send"])
}

func TestConcurrentUse(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	s := open(t, dir, clock)
	levels := []privacy.Level{privacy.LevelOff, privacy.LevelLocal, privacy.LevelCrash, privacy.LevelError, privacy.LevelAll}

	const workers = 8
	const rounds = 25
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range rounds {
				switch (w + i) % 5 {
				case 0:
					_, err := s.InstallID()
					assert.NoError(t, err)
				case 1:
					_, err := s.SetLevel(levels[(w+i)%len(levels)], SourceUser)
					assert.NoError(t, err)
				case 2:
					assert.NoError(t, s.Reset())
				case 3:
					assert.NoError(t, s.SetCrashAutoSend(i%2 == 0))
				default:
					_ = s.Consent()
					_ = s.Retired()
					_ = s.SessionID()
				}
			}
		}()
	}
	wg.Wait()

	// Many callers asking at once get one id.
	require.NoError(t, s.Reset())
	ids := make([]string, workers)
	var idWG sync.WaitGroup
	for w := range workers {
		idWG.Add(1)
		go func() {
			defer idWG.Done()
			id, err := s.InstallID()
			assert.NoError(t, err)
			ids[w] = id
		}()
	}
	idWG.Wait()
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}

	reopened := open(t, dir, clock)
	require.NoError(t, reopened.Recovered())
	assert.Equal(t, s.Consent(), reopened.Consent())
	assert.Equal(t, s.Retired(), reopened.Retired())
	got, err := reopened.InstallID()
	require.NoError(t, err)
	assert.Equal(t, ids[0], got)
}
