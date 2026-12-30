package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const (
	dirMode  = 0o700
	fileMode = 0o600
	// tempPattern names in-progress state files; the janitor skips the ".tmp" suffix too.
	tempPattern = ".state-*.tmp"
	// corruptSuffix is appended to a state file that is moved aside.
	corruptSuffix = ".corrupt"
	// uuidLength is the length of a UUID in its canonical text form.
	uuidLength = 36
	// uuidVersion is the UUID version of an install id.
	uuidVersion = 4
)

// state is state.json. Field names follow plan 01 §2.4.
type state struct {
	Version int `json:"version"`

	InstallID          string    `json:"install_id,omitempty"`
	InstallIDCreatedAt time.Time `json:"install_id_created_at,omitzero"`
	// RotatedAt is when an install id was last retired.
	RotatedAt time.Time `json:"rotated_at,omitzero"`
	// Token and TokenExpiresAt hold the gateway token for InstallID. The uploader fills them
	// when it registers with the ingest gateway; this package only keeps them and moves the
	// token to the retired list with its id.
	Token          string    `json:"token"`
	TokenExpiresAt time.Time `json:"token_expires_at,omitzero"`
	Retired        []retired `json:"retired,omitempty"`

	Level          privacy.Level `json:"level"`
	LevelSource    LevelSource   `json:"level_source"`
	ConsentVersion int           `json:"consent_version"`
	ConsentAt      time.Time     `json:"consent_at,omitzero"`
	PromptedAt     time.Time     `json:"prompted_at,omitzero"`
	// PromptCount is how many times the consent sheet was dismissed with "Not now". The sheet
	// comes back once after a "Not now", so the count tells the first dismissal from the second.
	PromptCount   int  `json:"prompt_count,omitempty"`
	CrashAutoSend bool `json:"crash_auto_send"`
}

// retired is a rotated install id, kept with its token so a deletion request still covers it.
type retired struct {
	InstallID string    `json:"install_id"`
	Token     string    `json:"token"`
	RetiredAt time.Time `json:"retired_at"`
}

func freshState() state {
	return state{ //nolint:exhaustruct // The other fields start at their zero values.
		Version:     SchemaVersion,
		Level:       privacy.DefaultLevel,
		LevelSource: SourceUser,
	}
}

func (st *state) clone() state {
	c := *st
	c.Retired = append([]retired(nil), st.Retired...)
	return c
}

// applyLevel records l and src and retires the install id when the level crosses between the
// local-only and the upload-capable groups. It reports whether an id was retired.
func (st *state) applyLevel(l privacy.Level, src LevelSource, now time.Time) bool {
	crosses := uploads(st.Level) != uploads(l)
	st.Level, st.LevelSource = l, src
	if !crosses {
		return false
	}
	return st.retire(now)
}

// retire moves the install id and its token to the retired list. It reports whether there was
// an id to retire.
func (st *state) retire(now time.Time) bool {
	if st.InstallID == "" {
		return false
	}
	st.Retired = append(st.Retired, retired{InstallID: st.InstallID, Token: st.Token, RetiredAt: now})
	st.InstallID, st.Token = "", ""
	st.InstallIDCreatedAt, st.TokenExpiresAt = time.Time{}, time.Time{}
	st.RotatedAt = now
	return true
}

// pruneRetired drops retired ids older than RetiredKeep and keeps at most MaxRetired.
func (st *state) pruneRetired(now time.Time) {
	cutoff := now.Add(-RetiredKeep)
	kept := st.Retired[:0]
	for _, r := range st.Retired {
		if r.RetiredAt.After(cutoff) {
			kept = append(kept, r)
		}
	}
	if len(kept) > MaxRetired {
		kept = kept[len(kept)-MaxRetired:]
	}
	st.Retired = kept
}

func (st *state) validate() error {
	if st.Version < 1 {
		return fmt.Errorf("schema version %d", st.Version)
	}
	if st.Level == "" {
		st.Level = privacy.DefaultLevel
	}
	if st.LevelSource == "" {
		st.LevelSource = SourceUser
	}
	if err := checkLevel(st.Level, st.LevelSource); err != nil {
		return err
	}
	if st.ConsentVersion < 0 {
		return errors.New("negative consent version")
	}
	if st.PromptCount < 0 {
		return errors.New("negative prompt count")
	}
	if st.InstallID != "" && !validInstallID(st.InstallID) {
		return errors.New("malformed install id")
	}
	for _, r := range st.Retired {
		if !validInstallID(r.InstallID) {
			return errors.New("malformed retired install id")
		}
	}
	return nil
}

// validInstallID reports whether id is a canonical UUIDv4. The id itself is never put in an
// error.
func validInstallID(id string) bool {
	if len(id) != uuidLength {
		return false
	}
	u, err := uuid.Parse(id)
	return err == nil && u.Version() == uuidVersion && u.String() == id
}

// load reads and validates the state file. A missing file is a fresh state, not an error.
func load(path string) (state, map[string]json.RawMessage, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return freshState(), nil, nil
	}
	if err != nil {
		return state{}, nil, err
	}
	return decode(b)
}

func decode(b []byte) (state, map[string]json.RawMessage, error) {
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return state{}, nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return state{}, nil, err
	}
	if err := st.validate(); err != nil {
		return state{}, nil, err
	}
	for _, k := range knownKeys() {
		delete(raw, k)
	}
	if len(raw) == 0 {
		raw = nil
	}
	return st, raw, nil
}

// encode writes st with the fields of a newer build kept. A file from a newer build keeps its
// higher schema version, so that build does not take it for an older one.
func encode(st state, extra map[string]json.RawMessage) ([]byte, error) {
	if st.Version < SchemaVersion {
		st.Version = SchemaVersion
	}
	if len(extra) == 0 {
		return json.MarshalIndent(st, "", "  ")
	}
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	merged := make(map[string]json.RawMessage, len(extra))
	for k, v := range extra {
		merged[k] = v
	}
	var known map[string]json.RawMessage
	if err = json.Unmarshal(b, &known); err != nil {
		return nil, err
	}
	for k, v := range known {
		merged[k] = v
	}
	return json.MarshalIndent(merged, "", "  ")
}

// knownKeys lists the JSON names of state's fields.
func knownKeys() []string {
	t := reflect.TypeFor[state]()
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		keys = append(keys, name)
	}
	return keys
}

// writeAtomic writes b to path through a synced mode-0600 temp file in the same directory that
// rename then moves over path, so a crash leaves either the old file or the new one.
func writeAtomic(path string, b []byte, rename func(oldpath, newpath string) error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err = tmp.Chmod(fileMode); err != nil {
		return fail(err)
	}
	if _, err = tmp.Write(b); err != nil {
		return fail(err)
	}
	if err = tmp.Sync(); err != nil {
		return fail(err)
	}
	if err = tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err = rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	syncDir(dir)
	return nil
}

func renameFile(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

// syncDir flushes a rename to disk where the platform supports syncing a directory. It is best
// effort: the rename itself already happened.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// keepAside moves a state file that could not be read or parsed to path.corrupt, replacing an
// earlier one, and returns the error that Store.Recovered reports.
func keepAside(path string, cause error) error {
	kept := filepath.Base(path) + corruptSuffix
	if err := os.Rename(path, path+corruptSuffix); err != nil {
		return fmt.Errorf("%w (could not keep it as %s: %w): %w", ErrCorrupt, kept, err, cause)
	}
	return fmt.Errorf("%w (kept as %s): %w", ErrCorrupt, kept, cause)
}

// removeStaleTemps removes temp files a crashed write left behind.
func removeStaleTemps(dir string) {
	matches, err := filepath.Glob(filepath.Join(dir, tempPattern))
	if err != nil {
		return
	}
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

func ensureDir(dir string) error {
	return os.MkdirAll(dir, dirMode)
}

func statePath(dir string) string {
	return filepath.Join(dir, StateFileName)
}
