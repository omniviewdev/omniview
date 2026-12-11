package store

import (
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"

	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	auditSelectionsBucketName = "audit-selections"
	auditSelectionVersion     = 1
	// Connection IDs cannot contain a NUL. An absent receipt uses this revision.
	auditAbsentRevisionKey = "\x00"
)

// ErrAuditSelectionChanged means the caller's selection snapshot no longer matches the store.
var ErrAuditSelectionChanged = errors.New("stored audit selection changed")

var (
	errAuditSelectionCorrupt = errors.New("stored audit selection is unreadable")
	errAuditSelectionInvalid = errors.New("audit selection is invalid")
)

// AuditSelection is a host-only receipt for exactly one source, resource type and scope.
// Empty Scope means unscoped. Empty SourceID means off, but Revision still fences stale writes.
// It holds no provider settings, credentials or file paths.
type AuditSelection struct {
	Revision     string `json:"revision"`
	SourceID     string `json:"sourceID,omitempty"`
	ConnectorID  string `json:"connectorID,omitempty"`
	Authority    string `json:"authority,omitempty"`
	ResourceType string `json:"resourceType,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

type auditSelectionDocument struct {
	Version int `json:"v"`
	AuditSelection
}

// AuditSelection returns the private receipt without reading the provider override table.
func (s *Store) AuditSelection(pluginID, connection string) (AuditSelection, error) {
	if s == nil || s.db == nil {
		return AuditSelection{}, ErrUnavailable
	}
	var selection AuditSelection
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		selection, err = loadAuditSelection(tx.Bucket([]byte(auditSelectionsBucketName)).Bucket([]byte(pluginID)), connection)
		return err
	})
	return selection, err
}

// LoadOverridesWithAuditSelection takes one snapshot of the private receipt and provider override table.
func (s *Store) LoadOverridesWithAuditSelection(pluginID, connection string) (settings.Overrides, AuditSelection, error) {
	if s == nil || s.db == nil {
		return nil, AuditSelection{}, ErrUnavailable
	}
	var table settings.Overrides
	var selection AuditSelection
	err := s.db.View(func(tx *bolt.Tx) error {
		key := []byte(pluginID)
		var err error
		table, err = decodeOverrides(tx.Bucket([]byte(overridesBucketName)).Get(key))
		if err != nil {
			return err
		}
		selection, err = loadAuditSelection(tx.Bucket([]byte(auditSelectionsBucketName)).Bucket(key), connection)
		return err
	})
	if err != nil {
		return nil, AuditSelection{}, err
	}
	return table, selection, nil
}

// ReplaceOverridesWithAuditSelection replaces the override table and commits a new receipt in the same transaction.
// Nil next disconnects. The store assigns the revision independently of any provider value or caller-supplied revision.
func (s *Store) ReplaceOverridesWithAuditSelection(pluginID string, table settings.Overrides, connection, expectedRevision string, next *AuditSelection) (settings.Overrides, error) {
	if !validStoredID(connection) || (next != nil && !validAuditSelection(*next)) {
		return nil, errAuditSelectionInvalid
	}
	return s.replaceOverrides(pluginID, table, func(tx *bolt.Tx, key []byte) error {
		root := tx.Bucket([]byte(auditSelectionsBucketName))
		bucket := root.Bucket(key)
		prior, err := loadAuditSelection(bucket, connection)
		if err != nil {
			return err
		}
		if prior.Revision != expectedRevision {
			return ErrAuditSelectionChanged
		}
		if bucket == nil {
			bucket, err = root.CreateBucket(key)
			if err != nil {
				return err
			}
		}
		var selection AuditSelection
		if next != nil {
			selection = *next
		}
		selection.Revision = uuid.NewString()
		return putAuditSelection(bucket, connection, selection)
	})
}

// ResetOverrides clears the entire override table and revokes all selections for the plugin.
// Generic edits use ReplaceOverrides and do not change host receipts.
func (s *Store) ResetOverrides(pluginID string) error {
	_, err := s.replaceOverrides(pluginID, nil, resetAuditSelections)
	return err
}

func loadAuditSelection(bucket *bolt.Bucket, connection string) (AuditSelection, error) {
	var off AuditSelection
	if bucket == nil {
		return off, nil
	}
	if data := bucket.Get([]byte(connection)); data != nil && connection != auditAbsentRevisionKey {
		return decodeAuditSelection(data)
	}
	if data := bucket.Get([]byte(auditAbsentRevisionKey)); data != nil {
		revision := string(data)
		if !validAuditRevision(revision) {
			return AuditSelection{}, errAuditSelectionCorrupt
		}
		off.Revision = revision
		return off, nil
	}
	return off, nil
}

func decodeAuditSelection(data []byte) (AuditSelection, error) {
	var record auditSelectionDocument
	if json.Unmarshal(data, &record) != nil || record.Version != auditSelectionVersion || !validAuditRevision(record.Revision) {
		return AuditSelection{}, errAuditSelectionCorrupt
	}
	selection := record.AuditSelection
	if selection.SourceID == "" {
		var off AuditSelection
		off.Revision = selection.Revision
		if selection != off {
			return AuditSelection{}, errAuditSelectionCorrupt
		}
	} else if !validAuditSelection(selection) {
		return AuditSelection{}, errAuditSelectionCorrupt
	}
	return selection, nil
}

func validAuditSelection(selection AuditSelection) bool {
	return validStoredID(selection.SourceID) &&
		validStoredID(selection.ConnectorID) &&
		validStoredID(selection.Authority) &&
		validStoredID(selection.ResourceType) &&
		(selection.Scope == "" || validStoredID(selection.Scope))
}

func validAuditRevision(revision string) bool {
	id, err := uuid.Parse(revision)
	return err == nil && id.Version() == 4 && id.String() == revision
}

func putAuditSelection(bucket *bolt.Bucket, connection string, selection AuditSelection) error {
	key := []byte(connection)
	if bucket.Get(key) == nil {
		writeRecord, reserveErr := reserveAuditSelectionSlot(bucket, selection.Revision, selection.SourceID != "")
		if reserveErr != nil || !writeRecord {
			return reserveErr
		}
	}
	data, err := json.Marshal(auditSelectionDocument{Version: auditSelectionVersion, AuditSelection: selection})
	if err != nil {
		return err
	}
	return bucket.Put(key, data)
}

// reserveAuditSelectionSlot reports whether a new selection gets a record.
// An off selection can use the fallback revision when every record is active.
func reserveAuditSelectionSlot(bucket *bolt.Bucket, revision string, selected bool) (bool, error) {
	absent := []byte(auditAbsentRevisionKey)
	count := bucket.Stats().KeyN
	if bucket.Get(absent) != nil {
		count--
	}
	if count < settings.MaxOverrideConnections {
		return true, nil
	}
	reclaimed, err := reclaimAuditTombstone(bucket)
	if err != nil {
		return false, err
	}
	if !reclaimed && selected {
		return false, ErrOverridesLimit
	}
	// Rotate the fallback revision so forgetting an off record cannot revive
	// an old empty revision.
	return reclaimed, bucket.Put(absent, []byte(revision))
}

func reclaimAuditTombstone(bucket *bolt.Bucket) (bool, error) {
	cursor := bucket.Cursor()
	for key, data := cursor.First(); key != nil; key, data = cursor.Next() {
		if string(key) == auditAbsentRevisionKey {
			continue
		}
		selection, err := decodeAuditSelection(data)
		if err != nil {
			return false, err
		}
		if selection.SourceID == "" {
			return true, cursor.Delete()
		}
	}
	return false, nil
}

func resetAuditSelections(tx *bolt.Tx, key []byte) error {
	root := tx.Bucket([]byte(auditSelectionsBucketName))
	if root.Bucket(key) != nil {
		if err := root.DeleteBucket(key); err != nil {
			return err
		}
	}
	bucket, err := root.CreateBucket(key)
	if err != nil {
		return err
	}
	return bucket.Put([]byte(auditAbsentRevisionKey), []byte(uuid.NewString()))
}
