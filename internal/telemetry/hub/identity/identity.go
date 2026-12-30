// Package identity keeps the telemetry hub's local identity and consent state (plan 01 §2.2
// and §2.4, contract §3 and §8): the install id and its rotations, the effective level and
// where it came from, the person's consent answer, and the process's session id.
//
// The state lives in state.json in the telemetry root, mode 0600, written atomically: a synced
// temp file renamed over the old one. A state file that cannot be read or parsed is moved aside
// to state.json.corrupt and the store starts fresh; [Store.Recovered] reports that so the caller
// can log it.
//
// The install id is a random UUIDv4, created the first time [Store.InstallID] is asked for it.
// It is retired when the effective level moves between {off, local} and {crash, error, all},
// and by [Store.Reset] ("Delete shared data"); the next [Store.InstallID] creates a new one.
// Retired ids are kept, with their gateway tokens, for [RetiredKeep] so a deletion request
// still covers them after the person opts out.
//
// The gateway token fields are part of the file but are not filled by this package: the
// uploader registers with the ingest gateway and stores the token in later work.
//
// Install and session ids are pseudonymous data (registry class pseudonymous). They go only
// where contract §3 allows: never on metrics and never into log lines.
package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const (
	// StateFileName is the state file's name in the telemetry root.
	StateFileName = "state.json"
	// SchemaVersion is the version of state.json this build writes.
	SchemaVersion = 1
	// RetiredKeep is how long a retired install id and its token are kept (plan 01 §2.4).
	RetiredKeep = 30 * 24 * time.Hour
	// MaxRetired bounds the retired list; the oldest entries go first beyond it.
	MaxRetired = 32
)

// ErrCorrupt marks a state file that could not be read or parsed and was moved aside.
var ErrCorrupt = errors.New("telemetry state file unreadable")

// LevelSource says where the recorded level came from (plan 01 §2.4: user, policy, env,
// remote).
type LevelSource string

// Level sources.
const (
	// SourceUser is the person's setting, or the default level while they have not chosen.
	SourceUser LevelSource = "user"
	// SourcePolicy is the machine policy file.
	SourcePolicy LevelSource = "policy"
	// SourceEnv is OMNIVIEW_TELEMETRY or DO_NOT_TRACK.
	SourceEnv LevelSource = "env"
	// SourceRemote is a gateway directive.
	SourceRemote LevelSource = "remote"
)

// Valid reports whether s is a known source.
func (s LevelSource) Valid() bool {
	switch s {
	case SourceUser, SourcePolicy, SourceEnv, SourceRemote:
		return true
	}
	return false
}

// Consent is the recorded level and consent answer.
type Consent struct {
	// Level is the effective level last recorded; a fresh state holds [privacy.DefaultLevel].
	Level privacy.Level
	// Source is where Level came from.
	Source LevelSource
	// Version is the consent_version of the catalogue the person last answered; 0 means never.
	Version int
	// At is when the person last answered; zero means never.
	At time.Time
	// PromptedAt is when the consent sheet was last shown; zero means never.
	PromptedAt time.Time
	// PromptCount is how many times the sheet was dismissed with "Not now".
	PromptCount int
	// CrashAutoSend is the person's "Send crash reports without asking" choice.
	CrashAutoSend bool
}

// Choice is the person's answer on the consent sheet or the Privacy page.
type Choice struct {
	// Level is the effective level after the answer.
	Level privacy.Level
	// Source is where Level comes from: [SourceUser], or the source that capped the person's
	// choice. Empty means SourceUser.
	Source LevelSource
	// Version is the consent_version of the catalogue the person answered.
	Version int
}

// Retired is an install id that was rotated away.
type Retired struct {
	InstallID string
	RetiredAt time.Time
}

// Options configures [Open]. Zero fields take the defaults.
type Options struct {
	// Now is the clock for creation, consent and retirement times. Defaults to time.Now.
	Now func() time.Time
}

// Store is the identity state of one telemetry root. Its methods are safe for concurrent use.
// One process owns a telemetry root; two processes writing the same state.json would each
// keep their own view and the last write would win.
type Store struct {
	path string
	now  func() time.Time
	// rename publishes a written temp file; tests replace it to fail a write.
	rename func(oldpath, newpath string) error

	mu sync.Mutex
	st state
	// extra holds fields written by a newer build, kept so a downgrade does not drop them.
	extra     map[string]json.RawMessage
	recovered error
}

// Open loads the state in dir (the telemetry root), creating dir if needed. A missing state
// file starts a fresh state; nothing is written until the state changes. A state file that
// cannot be read or parsed is moved aside and the store starts fresh: Open still succeeds and
// [Store.Recovered] returns the reason. Open fails only when dir cannot be created.
func Open(dir string, opts Options) (*Store, error) {
	if dir == "" {
		return nil, errors.New("identity: empty telemetry directory")
	}
	if err := ensureDir(dir); err != nil {
		return nil, fmt.Errorf("identity: create telemetry directory: %w", err)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &Store{
		path:      statePath(dir),
		now:       now,
		rename:    renameFile,
		mu:        sync.Mutex{},
		st:        freshState(),
		extra:     nil,
		recovered: nil,
	}
	removeStaleTemps(dir)
	st, extra, err := load(s.path)
	if err != nil {
		s.recovered = keepAside(s.path, err)
	} else {
		s.st, s.extra = st, extra
	}
	s.st.pruneRetired(s.utcNow())
	return s, nil
}

// Recovered returns nil, or an error wrapping [ErrCorrupt] when Open found a state file it could
// not read or parse and started fresh. The error names the file the bad state was kept as and
// never holds an id.
func (s *Store) Recovered() error {
	return s.recovered
}

// SessionID returns this process's session id, the same value as the package's [SessionID].
func (s *Store) SessionID() string {
	return SessionID()
}

// InstallID returns the install id, creating and saving a new one when there is none. It
// returns an error, and no id, when the new id cannot be saved: an id that is not on disk would
// change at the next start.
func (s *Store) InstallID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.InstallID != "" {
		return s.st.InstallID, nil
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("identity: generate install id: %w", err)
	}
	next := s.st.clone()
	next.InstallID = id.String()
	next.InstallIDCreatedAt = s.utcNow()
	if err = s.commitLocked(next); err != nil {
		return "", err
	}
	return next.InstallID, nil
}

// Consent returns the recorded level and consent answer.
func (s *Store) Consent() Consent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Consent{
		Level:         s.st.Level,
		Source:        s.st.LevelSource,
		Version:       s.st.ConsentVersion,
		At:            s.st.ConsentAt,
		PromptedAt:    s.st.PromptedAt,
		PromptCount:   s.st.PromptCount,
		CrashAutoSend: s.st.CrashAutoSend,
	}
}

// Retired returns the retired install ids still kept, oldest first.
func (s *Store) Retired() []Retired {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Retired, 0, len(s.st.Retired))
	for _, r := range s.st.Retired {
		out = append(out, Retired{InstallID: r.InstallID, RetiredAt: r.RetiredAt})
	}
	return out
}

// SetLevel records a change of the effective level that the person did not make (policy, env,
// remote directive) or a settings change outside the consent flow. When the level moves
// between {off, local} and {crash, error, all}, the install id is retired; the result reports
// whether an id was retired. Recording the same level and source again writes nothing.
func (s *Store) SetLevel(l privacy.Level, src LevelSource) (bool, error) {
	if err := checkLevel(l, src); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Level == l && s.st.LevelSource == src {
		return false, nil
	}
	next := s.st.clone()
	retired := next.applyLevel(l, src, s.utcNow())
	if err := s.commitLocked(next); err != nil {
		return false, err
	}
	return retired, nil
}

// SetConsent records the person's answer: the catalogue version they answered, when, and the
// effective level that follows from it. It also counts as the sheet being shown. The install
// id is retired as in [Store.SetLevel]; the result reports whether an id was retired.
func (s *Store) SetConsent(c Choice) (bool, error) {
	if c.Source == "" {
		c.Source = SourceUser
	}
	if err := checkLevel(c.Level, c.Source); err != nil {
		return false, err
	}
	if c.Version < 0 {
		return false, errors.New("identity: negative consent version")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.utcNow()
	next := s.st.clone()
	retired := next.applyLevel(c.Level, c.Source, now)
	next.ConsentVersion = c.Version
	next.ConsentAt = now
	next.PromptedAt = now
	if err := s.commitLocked(next); err != nil {
		return false, err
	}
	return retired, nil
}

// MarkPrompted records that the consent sheet was shown and dismissed without an answer
// ("Not now"), and counts the dismissal.
func (s *Store) MarkPrompted() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.st.clone()
	next.PromptedAt = s.utcNow()
	next.PromptCount++
	return s.commitLocked(next)
}

// SetCrashAutoSend records the person's "Send crash reports without asking" choice.
func (s *Store) SetCrashAutoSend(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.CrashAutoSend == on {
		return nil
	}
	next := s.st.clone()
	next.CrashAutoSend = on
	return s.commitLocked(next)
}

// Token returns the gateway token of the install id and when it expires. The token is empty
// when none was stored, and always empty after the install id changes.
func (s *Store) Token() (string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Token, s.st.TokenExpiresAt
}

// SetToken stores the gateway token issued for the current install id. It fails when there is
// no install id yet: a token belongs to one id.
func (s *Store) SetToken(token string, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setTokenLocked(s.st.InstallID, token, expiresAt)
}

// TokenFor reads credentials only if an in-flight batch still belongs to the current install.
func (s *Store) TokenFor(installID string) (string, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if installID == "" || installID != s.st.InstallID {
		return "", time.Time{}, false
	}
	return s.st.Token, s.st.TokenExpiresAt, true
}

// SetTokenFor rejects a late gateway response if consent or deletion rotated the install id.
func (s *Store) SetTokenFor(installID, token string, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setTokenLocked(installID, token, expiresAt)
}

func (s *Store) setTokenLocked(installID, token string, expiresAt time.Time) error {
	if s.st.InstallID == "" {
		return errors.New("identity: token without install id")
	}
	if s.st.InstallID != installID {
		return errors.New("identity: install id changed during registration")
	}
	next := s.st.clone()
	next.Token, next.TokenExpiresAt = token, expiresAt.UTC()
	return s.commitLocked(next)
}

// Reset retires the install id, as "Delete shared data" does after its deletion request; the
// next [Store.InstallID] creates a new one. With no install id it writes nothing.
func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.InstallID == "" {
		return nil
	}
	next := s.st.clone()
	next.retire(s.utcNow())
	return s.commitLocked(next)
}

// commitLocked writes next and makes it the current state. On a failed write the current state
// stays as it was. The caller holds s.mu.
func (s *Store) commitLocked(next state) error {
	next.pruneRetired(s.utcNow())
	b, err := encode(next, s.extra)
	if err != nil {
		return fmt.Errorf("identity: encode state: %w", err)
	}
	if err = writeAtomic(s.path, b, s.rename); err != nil {
		return fmt.Errorf("identity: write state: %w", err)
	}
	s.st = next
	return nil
}

func (s *Store) utcNow() time.Time {
	return s.now().UTC()
}

func checkLevel(l privacy.Level, src LevelSource) error {
	if !l.Valid() {
		return fmt.Errorf("identity: unknown level %q", l)
	}
	if !src.Valid() {
		return fmt.Errorf("identity: unknown level source %q", src)
	}
	return nil
}

// uploads reports whether l is in the upload-capable group {crash, error, all}.
func uploads(l privacy.Level) bool {
	return l.AtLeast(privacy.LevelCrash)
}

// Peek reads the recorded level and consent answer of the telemetry root dir without changing
// anything on disk: it creates no directory and moves no file aside, unlike [Open]. A missing
// state file is a fresh state. It is for tools that run beside the app, such as the
// diagnostics bundle CLI, and must not disturb the running host.
func Peek(dir string) (Consent, error) {
	st, _, err := load(statePath(dir))
	if err != nil {
		return Consent{}, fmt.Errorf("identity: read state: %w", err)
	}
	return Consent{
		Level:         st.Level,
		Source:        st.LevelSource,
		Version:       st.ConsentVersion,
		At:            st.ConsentAt,
		PromptedAt:    st.PromptedAt,
		PromptCount:   st.PromptCount,
		CrashAutoSend: st.CrashAutoSend,
	}, nil
}
