package store

import (
	"bytes"
	"errors"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// signalsBucketName names the bucket of the host's saved documents of signals, apart from the settings that the settings calls read and write.
const signalsBucketName = "signals"

var errDocumentTooLong = errors.New("the document is longer than its limit")

// LoadSignalDocument reads a document of signals, and nil for one that was never saved. One longer than limit is refused before it is read.
func (s *Store) LoadSignalDocument(name string, limit int) ([]byte, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	var out []byte
	err := s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket([]byte(signalsBucketName)).Get([]byte(name))
		if len(data) > limit {
			return errDocumentTooLong
		}
		out = bytes.Clone(data)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load signals document %q: %w", name, err)
	}
	return out, nil
}

// SaveSignalDocument saves a document of signals, whole or not at all.
func (s *Store) SaveSignalDocument(name string, document []byte) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	return s.persistSave(signalsBucketName, "", func() error {
		return s.db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket([]byte(signalsBucketName)).Put([]byte(name), document)
		})
	})
}
