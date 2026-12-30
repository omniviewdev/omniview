package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	bolt "go.etcd.io/bbolt"
)

// coreBucket is the settings database bucket that holds the core categories, one JSON object
// per category id.
func coreBucket() []byte { return []byte("core") }

const (
	settingsOpenTimeout = time.Second
	settingsFileMode    = 0o600
	// maxSettingsDBBytes bounds the database file the reader copies.
	maxSettingsDBBytes = 64 << 20
)

// OpenSettingsFile reads the stored values of the core settings from the database file at path.
// It works on a copy of the file, opened read-only, because the running app holds the original
// locked and a reader must neither wait for it nor create buckets in it. The returned close
// function removes the copy.
func OpenSettingsFile(path string) (func(categoryID string) (map[string]any, error), func(), error) {
	src, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer src.Close()
	if fi, statErr := src.Stat(); statErr != nil || fi.Size() > maxSettingsDBBytes {
		return nil, nil, errors.New("the settings database is missing or too large to read")
	}
	tmp, err := os.CreateTemp("", "ovbundle-settings-*.db")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(tmp.Name()) }
	if _, err = io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		cleanup()
		return nil, nil, err
	}
	if err = tmp.Close(); err != nil {
		cleanup()
		return nil, nil, err
	}
	db, err := bolt.Open(tmp.Name(), settingsFileMode, &bolt.Options{ReadOnly: true, Timeout: settingsOpenTimeout})
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("open the settings database: %w", err)
	}
	return func(categoryID string) (map[string]any, error) {
			out := map[string]any{}
			viewErr := db.View(func(tx *bolt.Tx) error {
				b := tx.Bucket(coreBucket())
				if b == nil {
					return nil
				}
				raw := b.Get([]byte(categoryID))
				if raw == nil {
					return nil
				}
				return json.Unmarshal(raw, &out)
			})
			return out, viewErr
		}, func() {
			_ = db.Close()
			cleanup()
		}, nil
}
