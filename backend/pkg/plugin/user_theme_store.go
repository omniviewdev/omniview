package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const (
	userThemeDirectory     = "themes"
	userThemeSuffix        = ".theme.json"
	maxUserThemes          = 32
	maxUserThemeFiles      = 256
	maxUserThemeNameBytes  = utf8.UTFMax * 80
	privateProfileFileMode = 0o600
	userThemeDirectoryMode = 0o700
)

//nolint:revive,staticcheck // These binding errors return stable codes followed by complete user-facing sentences.
var (
	errUserThemeConflict = errors.New("user_theme_conflict: The theme changed. Reopen it before saving.")
	errUserThemeNotFound = errors.New("user_theme_not_found: The theme does not exist.")
	errUserThemeStorage  = errors.New("user_theme_storage: Could not access the theme folder.")
	errUserThemeLimit    = errors.New("user_theme_limit: The theme folder holds too many files.")
)

var errUserThemeInvalid = errors.New("user_theme_invalid")

// UserThemeRecord is an editable author document and its opaque write precondition.
// The revision belongs to this host session, not to the portable file.
type UserThemeRecord struct {
	ID       string          `json:"id"`
	Revision string          `json:"revision"`
	Family   json.RawMessage `json:"family"`
}

type userThemeEntry struct {
	document themepack.Family
	info     fs.FileInfo
	revision string
}

func (e userThemeEntry) record(id string) UserThemeRecord {
	return UserThemeRecord{ID: id, Revision: e.revision, Family: bytes.Clone(e.document.JSON)}
}

// UserThemeStore serializes the host's editors. Files are the source of truth;
// catalog readers see immutable documents, not filesystem paths or handles.
type UserThemeStore struct {
	manager *pluginManager
	mu      sync.Mutex
	entries map[string]userThemeEntry
}

// NewUserThemeStore loads the profile's copied and previously saved files before
// the first document boot. The store can still reopen a repaired directory.
func NewUserThemeStore(manager Manager) (*UserThemeStore, error) {
	pm, ok := manager.(*pluginManager)
	if !ok {
		panic("user themes require the host plugin manager")
	}
	s := &UserThemeStore{manager: pm, mu: sync.Mutex{}, entries: nil}
	return s, s.withFiles(context.Background(), nil)
}

// Get reads the current editable family, including files copied into the profile.
func (s *UserThemeStore) Get(id string) (UserThemeRecord, error) {
	if err := validateUserFamilyID(id); err != nil {
		return UserThemeRecord{}, err
	}
	var record UserThemeRecord
	err := s.withFiles(context.Background(), func(*os.Root) error {
		entry, ok := s.entries[id]
		if !ok {
			return errUserThemeNotFound
		}
		record = entry.record(id)
		return nil
	})
	return record, err
}

func (s *UserThemeStore) list(ctx context.Context) ([]UserThemeRecord, error) {
	var records []UserThemeRecord
	err := s.withFiles(ctx, func(*os.Root) error {
		records = make([]UserThemeRecord, 0, len(s.entries))
		for _, id := range slices.Sorted(maps.Keys(s.entries)) {
			records = append(records, s.entries[id].record(id))
		}
		return nil
	})
	return records, err
}

func (s *UserThemeStore) save(ctx context.Context, familyJSON, revision string) (UserThemeRecord, error) {
	if len(familyJSON) > theme.MaxFileSize {
		return UserThemeRecord{}, fmt.Errorf("%w: Theme family exceeds %d bytes.", errUserThemeInvalid, theme.MaxFileSize) //nolint:revive,staticcheck // The binding returns a stable code followed by user-facing copy.
	}
	id, document, parseErr := themepack.ParseUserFamily([]byte(familyJSON))
	if parseErr != nil {
		return UserThemeRecord{}, fmt.Errorf("%w: %w", errUserThemeInvalid, parseErr)
	}
	var record UserThemeRecord
	err := s.withFiles(ctx, func(root *os.Root) error {
		prior := s.entries[id]
		if prior.revision != revision {
			return errUserThemeConflict
		}
		if revision == "" && len(s.entries) >= maxUserThemes {
			return errUserThemeLimit
		}
		if prior.revision != "" && bytes.Equal(prior.document.JSON, document.JSON) {
			record = prior.record(id)
			return nil
		}
		var writeErr error
		record, writeErr = s.write(ctx, root, id, document, prior)
		return writeErr
	})
	return record, err
}

func (s *UserThemeStore) rename(ctx context.Context, id, name, revision string) (UserThemeRecord, error) {
	if err := validateUserFamilyID(id); err != nil {
		return UserThemeRecord{}, err
	}
	if len(name) > maxUserThemeNameBytes {
		return UserThemeRecord{}, fmt.Errorf("%w: Use a name no longer than 80 characters.", errUserThemeInvalid) //nolint:revive,staticcheck // The binding returns a stable code followed by user-facing copy.
	}
	var record UserThemeRecord
	err := s.withFiles(ctx, func(root *os.Root) error {
		prior, updateErr := s.editable(id, revision)
		if updateErr != nil {
			return updateErr
		}
		// Rewrite just the display name. An existing selection and all variant
		// IDs continue to refer to the same family.
		var members map[string]json.RawMessage
		if decodeErr := json.Unmarshal(prior.document.JSON, &members); decodeErr != nil {
			return errUserThemeStorage
		}
		// json.Marshal cannot fail for a string.
		value, _ := json.Marshal(name)
		if bytes.Equal(value, members["name"]) {
			record = prior.record(id)
			return nil
		}
		members["name"] = value
		data, marshalErr := json.Marshal(members)
		if marshalErr != nil {
			return errUserThemeStorage
		}
		_, document, parseErr := themepack.ParseUserFamily(data)
		if parseErr != nil {
			return fmt.Errorf("%w: %w", errUserThemeInvalid, parseErr)
		}
		record, updateErr = s.write(ctx, root, id, document, prior)
		return updateErr
	})
	return record, err
}

func (s *UserThemeStore) delete(ctx context.Context, id, revision string) error {
	if err := validateUserFamilyID(id); err != nil {
		return err
	}
	return s.withFiles(ctx, func(root *os.Root) error {
		entry, err := s.editable(id, revision)
		if err != nil {
			return err
		}
		if !entry.matches(root) {
			return errUserThemeConflict
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = root.Remove(entry.document.Path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return errUserThemeConflict
			}
			return errUserThemeStorage
		}
		delete(s.entries, id)
		return syncUserThemeDirectory(root)
	})
}

func validateUserFamilyID(id string) error {
	if !theme.ValidUserFamilyID(id) {
		return fmt.Errorf("%w: Invalid theme family ID.", errUserThemeInvalid) //nolint:revive,staticcheck // The binding returns a stable code followed by user-facing copy.
	}
	return nil
}

// editable checks only the caller's precondition. withFiles has already read
// the current bytes and refused unsafe paths.
func (s *UserThemeStore) editable(id, revision string) (userThemeEntry, error) {
	if entry := s.entries[id]; revision != "" && entry.revision == revision {
		return entry, nil
	}
	return userThemeEntry{}, errUserThemeConflict
}

func (e userThemeEntry) matches(root *os.Root) bool {
	data, info, err := readUserThemeFile(root, e.document.Path)
	return err == nil && os.SameFile(e.info, info) && bytes.Equal(e.document.JSON, data)
}

func (s *UserThemeStore) write(ctx context.Context, root *os.Root, id string, doc themepack.Family, prior userThemeEntry) (UserThemeRecord, error) {
	revision := uuid.NewString()
	stage := ".theme-" + revision + ".tmp"
	f, err := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateProfileFileMode)
	if err != nil {
		return UserThemeRecord{}, errUserThemeStorage
	}
	defer func() {
		if stage != "" {
			_ = root.Remove(stage)
		}
	}()
	_, err = f.Write(doc.JSON)
	if err == nil {
		err = f.Sync()
	}
	info, statErr := f.Stat()
	if err = errors.Join(err, statErr, f.Close()); err != nil {
		return UserThemeRecord{}, errUserThemeStorage
	}
	if err = ctx.Err(); err != nil {
		return UserThemeRecord{}, err
	}
	if prior.revision == "" {
		// A copied file, directory or symlink claiming the slug must never be
		// overwritten by create, even if it arrived after the directory scan.
		err = root.Link(stage, doc.Path)
	} else {
		if !prior.matches(root) {
			return UserThemeRecord{}, errUserThemeConflict
		}
		err = root.Rename(stage, doc.Path)
	}
	if errors.Is(err, fs.ErrExist) {
		return UserThemeRecord{}, errUserThemeConflict
	}
	if err != nil {
		return UserThemeRecord{}, errUserThemeStorage
	}
	entry := userThemeEntry{document: doc, info: info, revision: revision}
	s.entries[id] = entry
	if prior.revision != "" || root.Remove(stage) == nil {
		stage = ""
	}
	return entry.record(id), syncUserThemeDirectory(root)
}

func (s *UserThemeStore) withFiles(ctx context.Context, op func(*os.Root) error) error {
	s.mu.Lock()
	var changed themeCatalogChange
	defer func() {
		s.mu.Unlock()
		s.manager.emitThemesChanged(userThemeOwnerID, changed)
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := openUserThemeDirectory(s.manager.stateRoot, true)
	if err != nil {
		s.entries = nil
		changed = s.publish()
		return errUserThemeStorage
	}
	defer root.Close()
	if err = s.refresh(root); err != nil {
		s.entries = nil
		changed = s.publish()
		return err
	}
	if op != nil {
		if err = ctx.Err(); err == nil {
			err = op(root)
		}
	}
	changed = s.publish()
	return err
}

func (s *UserThemeStore) refresh(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return errUserThemeStorage
	}
	entries, err := directory.ReadDir(maxUserThemeFiles + 1)
	directory.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return errUserThemeStorage
	}
	if len(entries) > maxUserThemeFiles {
		return errUserThemeLimit
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	next := make(map[string]userThemeEntry, min(len(entries), maxUserThemes))
	for _, entry := range entries {
		if len(next) == maxUserThemes {
			break
		}
		id, named := strings.CutSuffix(entry.Name(), userThemeSuffix)
		if !named || !theme.ValidUserFamilyID(id) || !entry.Type().IsRegular() {
			continue
		}
		data, info, readErr := readUserThemeFile(root, entry.Name())
		if readErr != nil {
			continue
		}
		if prior, ok := s.entries[id]; ok && os.SameFile(prior.info, info) && bytes.Equal(prior.document.JSON, data) {
			next[id] = prior
			continue
		}
		fileID, doc, parseErr := themepack.ParseUserFamily(data)
		if parseErr == nil && fileID == id {
			next[id] = userThemeEntry{document: doc, info: info, revision: uuid.NewString()}
		}
	}
	s.entries = next
	return nil
}

func (s *UserThemeStore) publish() themeCatalogChange {
	families := make([]themepack.Family, 0, len(s.entries))
	for _, id := range slices.Sorted(maps.Keys(s.entries)) {
		families = append(families, s.entries[id].document)
	}
	pm := s.manager
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	if pm.themeWatchesClosed {
		return themeUnchanged
	}
	return pm.replaceThemeFamiliesLocked(userThemeCatalogKey, families)
}

func openUserThemeDirectory(state *appstate.ScopedRoot, create bool) (*os.Root, error) {
	profile, err := state.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer profile.Close()
	info, err := profile.Lstat(userThemeDirectory)
	if create && errors.Is(err, fs.ErrNotExist) {
		err = profile.Mkdir(userThemeDirectory, userThemeDirectoryMode)
		if err == nil {
			if err = syncUserThemeDirectory(profile); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		info, err = profile.Lstat(userThemeDirectory)
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errUserThemeStorage
	}
	root, err := profile.OpenRoot(userThemeDirectory)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errUserThemeStorage
	}
	return root, nil
}

func readUserThemeFile(root *os.Root, name string) ([]byte, fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > theme.MaxFileSize {
		return nil, nil, errUserThemeStorage
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() > theme.MaxFileSize {
		return nil, nil, errUserThemeStorage
	}
	data, err := io.ReadAll(io.LimitReader(file, theme.MaxFileSize+1))
	if err != nil || len(data) > theme.MaxFileSize {
		return nil, nil, errUserThemeStorage
	}
	return data, opened, nil
}

func syncUserThemeDirectory(root *os.Root) error {
	if runtime.GOOS == goosWindows {
		return nil
	}
	dir, err := root.Open(".")
	if err != nil {
		return errUserThemeStorage
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return errUserThemeStorage
	}
	return nil
}
