package store

import (
	"bytes"
	"context"
	"encoding/gob"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/settings"
)

func init() {
	// Register types that may appear inside GOB-encoded settings files.
	gob.Register(settings.Store{})
	var (
		category settings.Category
		setting  settings.Setting
		option   settings.SettingOption
	)
	gob.Register(category)
	gob.Register(setting)
	gob.Register(option)
	gob.Register([]any{})
	gob.Register(map[string]any{})
}

// MigrateFromGOB checks for old GOB settings files and migrates them to bbolt.
// stateRoot is the absolute path to the state directory (e.g., ~/.omniview).
// Old files are renamed to .gob.bak after successful migration, and a backup
// goes a week later (see backups.go).
// Corrupt or unreadable files are skipped and reported in a single aggregated log.
func MigrateFromGOB(stateRoot string, s *Store) error {
	// Backups of earlier migrations first, so that the ones this call makes are not
	// looked at.
	s.pruneMigrationBackups(stateRoot)

	var skipped []string

	// Migrate core settings.
	corePath := filepath.Join(stateRoot, "settings")
	if err := migrateCore(corePath, s, &skipped); err != nil {
		s.logger().Warnw(context.Background(), "settings migration: core migration failed",
			"errorClass", telemetryutil.ErrorClass(err), "errorType", fmt.Sprintf("%T", err))
	}

	// Migrate plugin settings.
	pluginsDir := filepath.Join(stateRoot, "plugins")
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		if os.IsNotExist(err) {
			if len(skipped) > 0 {
				s.logger().Warnw(context.Background(), "settings migration: skipped corrupt files", "count", len(skipped))
			}
			return nil
		}
		s.logger().Warnw(context.Background(), "settings migration: cannot read plugins dir",
			"errorClass", telemetryutil.ErrorClass(err), "errorType", fmt.Sprintf("%T", err))
		if len(skipped) > 0 {
			s.logger().Warnw(context.Background(), "settings migration: skipped corrupt files", "count", len(skipped))
		}
		return nil
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pluginID := entry.Name()
		pluginSettingsPath := filepath.Join(pluginsDir, pluginID, "settings")
		if migrateErr := migratePlugin(pluginSettingsPath, pluginID, s, &skipped); migrateErr != nil {
			s.logger().Warnw(context.Background(), "settings migration: plugin migration failed",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(migrateErr),
				"errorType", fmt.Sprintf("%T", migrateErr))
		}
	}

	if len(skipped) > 0 {
		s.logger().Warnw(context.Background(), "settings migration: skipped corrupt files", "count", len(skipped))
	}

	return nil
}

// migrateCore reads the core GOB settings file, extracts values, and saves them.
func migrateCore(path string, s *Store, skipped *[]string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read core settings: %w", err)
	}

	store, err := decodeGOB(data)
	if err != nil {
		*skipped = append(*skipped, path)
		return nil //nolint:nilerr // the file is reported in skipped
	}

	for catID, cat := range store {
		values := extractValues(cat)
		if len(values) == 0 {
			continue
		}
		if saveErr := s.SaveCategory(catID, values); saveErr != nil {
			return fmt.Errorf("save category %q: %w", catID, saveErr)
		}
	}

	return renameToBackup(path, s.cfg.clock())
}

// migratePlugin reads a plugin GOB settings file, extracts values from the
// "plugin" category key, and saves them.
func migratePlugin(path, pluginID string, s *Store, skipped *[]string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read plugin settings %q: %w", pluginID, err)
	}

	store, err := decodeGOB(data)
	if err != nil {
		*skipped = append(*skipped, path)
		return nil //nolint:nilerr // the file is reported in skipped
	}

	var values map[string]any
	if cat, ok := store["plugin"]; ok {
		values = extractValues(cat)
	} else {
		// No "plugin" category key — try migrating all categories into a flat map.
		values = make(map[string]any)
		for _, c := range store {
			maps.Copy(values, extractValues(c))
		}
	}
	if len(values) > 0 {
		if saveErr := s.SavePluginSettings(pluginID, values); saveErr != nil {
			return fmt.Errorf("save plugin settings %q: %w", pluginID, saveErr)
		}
	}

	return renameToBackup(path, s.cfg.clock())
}

// decodeGOB decodes a GOB-encoded settings.Store from raw bytes.
func decodeGOB(data []byte) (settings.Store, error) {
	var store settings.Store
	dec := gob.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&store); err != nil {
		return nil, fmt.Errorf("gob decode: %w", err)
	}
	return store, nil
}

// extractValues pulls setting ID → Value pairs from a Category.
func extractValues(cat settings.Category) map[string]any {
	if cat.Settings == nil {
		return nil
	}
	values := make(map[string]any, len(cat.Settings))
	for id, setting := range cat.Settings {
		values[id] = setting.Value
	}
	return values
}

// renameToBackup renames a file to .gob.bak, avoiding overwrites, and sets the
// backup's modification time to now: the week it is kept counts from its
// migration, not from the last time the old host wrote the file.
func renameToBackup(path string, now time.Time) error {
	backup := path + ".gob.bak"
	if _, err := os.Stat(backup); err == nil {
		// .gob.bak already exists, try numbered suffix.
		found := false
		for i := 1; i <= 100; i++ {
			candidate := fmt.Sprintf("%s.gob.bak.%d", path, i)
			if _, statErr := os.Stat(candidate); os.IsNotExist(statErr) {
				backup = candidate
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("too many backup files for %q (100 limit reached)", path)
		}
	}
	if err := os.Rename(path, backup); err != nil {
		return err
	}
	// Best effort: without it the backup is dated by the last write of the old host.
	_ = os.Chtimes(backup, now, now)
	return nil
}
