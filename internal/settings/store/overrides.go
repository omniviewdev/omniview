package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"

	"github.com/omniviewdev/plugin-sdk/settings"
)

const (
	// overridesBucketName holds, per plugin ID, that plugin's whole table (overridesDocument). A connection ID is the
	// plugin's own key for the connection (Connection.ID), kept as given.
	overridesBucketName = "connection-settings"
	overridesVersion    = 1
	// overrideWireOverhead bounds what protobuf adds to a setting entry on the wire (the plugin's size limit) beyond its bytes here.
	overrideWireOverhead = 70
)

// Refusals: unreadable stored data (never used, never replaced), a table the plugin would refuse, a setting not declared overridable.
var (
	ErrOverridesCorrupt = errors.New("stored connection settings are unreadable")
	ErrOverridesLimit   = errors.New("connection settings are over a limit")
	ErrNotOverridable   = errors.New("setting is not overridable per connection")
)

// overridesDocument is the stored table. Numbers stay json.Number, never float64; another version than overridesVersion is refused.
type overridesDocument struct {
	Version     int                `json:"v"`
	Connections settings.Overrides `json:"connections"`
}

// LoadOverrides returns the plugin's whole table: empty when it holds none, ErrOverridesCorrupt when it cannot be read.
func (s *Store) LoadOverrides(pluginID string) (settings.Overrides, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	var table settings.Overrides
	err := s.db.View(func(tx *bolt.Tx) error {
		var decodeErr error
		table, decodeErr = decodeOverrides(tx.Bucket([]byte(overridesBucketName)).Get([]byte(pluginID)))
		return decodeErr
	})
	return table, err
}

// ApplyOverridePatch returns table with patch applied to one connection: a nil value clears a setting, any other sets it, even when equal to the plugin-level value (a pin).
func ApplyOverridePatch(table settings.Overrides, schema map[string]settings.Setting, connection string, patch map[string]any) (settings.Overrides, error) {
	next, values := make(settings.Overrides, len(table)+1), make(map[string]any, len(table[connection])+len(patch))
	maps.Copy(next, table)
	maps.Copy(values, table[connection])
	for id, value := range patch {
		switch {
		case value == nil:
			delete(values, id)
		case !schema[id].Overridable():
			return nil, ErrNotOverridable
		default:
			values[id] = value
		}
	}
	next[connection] = values
	return next, nil
}

// PatchOverrides applies a patch to the plugin's stored table (one setting of one connection, or several) and returns the new table.
func (s *Store) PatchOverrides(pluginID string, schema map[string]settings.Setting, connection string, patch map[string]any) (settings.Overrides, error) {
	return s.updateOverrides(pluginID, false, func(table settings.Overrides) (settings.Overrides, error) {
		return ApplyOverridePatch(table, schema, connection, patch)
	})
}

// ClearConnectionOverrides removes every override of one connection and returns the table as stored.
func (s *Store) ClearConnectionOverrides(pluginID, connection string) (settings.Overrides, error) {
	return s.updateOverrides(pluginID, false, func(table settings.Overrides) (settings.Overrides, error) {
		delete(table, connection)
		return table, nil
	})
}

// ReplaceOverrides stores table as the plugin's whole table (the persist step of the plugin's commit) and returns it as
// stored. It does not read what it replaces, so it also replaces an unreadable entry.
func (s *Store) ReplaceOverrides(pluginID string, table settings.Overrides) (settings.Overrides, error) {
	return s.updateOverrides(pluginID, true, func(settings.Overrides) (settings.Overrides, error) { return table, nil })
}

// updateOverrides stores what edit makes of the plugin's table in one write transaction: bbolt admits one writer at a
// time, so no update is lost, and the call returns once it is durable. An unreadable entry is refused unless replace is set.
func (s *Store) updateOverrides(pluginID string, replace bool, edit func(settings.Overrides) (settings.Overrides, error)) (settings.Overrides, error) {
	if s == nil || s.db == nil {
		return nil, ErrUnavailable
	}
	var stored settings.Overrides
	err := s.persistOperation("settings.Overrides", "", pluginID, func() error {
		return s.db.Update(func(tx *bolt.Tx) error {
			bucket, key := tx.Bucket([]byte(overridesBucketName)), []byte(pluginID)
			table, err := decodeOverrides(bucket.Get(key))
			if err != nil && !replace {
				return err
			}
			if table, err = edit(table); err != nil {
				return err
			}
			data, err := encodeOverrides(table)
			if err != nil {
				return err
			}
			if err = bucket.Put(key, data); err == nil {
				stored, err = decodeOverrides(data)
			}
			return err
		})
	})
	return stored, err
}

// encodeOverrides checks a table against the plugin's limits and encodes it, leaving out a connection with no override.
func encodeOverrides(table settings.Overrides) ([]byte, error) {
	live, entries := make(settings.Overrides, len(table)), 0
	for connection, values := range table {
		if len(values) > 0 {
			live[connection], entries = values, entries+len(values)
		}
	}
	data, err := json.Marshal(overridesDocument{Version: overridesVersion, Connections: live})
	if err == nil && (!validConnections(live) || len(data)+overrideWireOverhead*entries > settings.MaxOverridesBytes) {
		err = ErrOverridesLimit
	}
	return data, err
}

// decodeOverrides reads a stored table with its numbers exact; no entry is an empty table.
func decodeOverrides(data []byte) (settings.Overrides, error) {
	if data == nil {
		return settings.Overrides{}, nil
	}
	var document overridesDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&document) != nil || decoder.InputOffset() != int64(len(data)) || document.Version != overridesVersion ||
		document.Connections == nil || !validConnections(document.Connections) {
		return nil, ErrOverridesCorrupt
	}
	return document.Connections, nil
}

func validConnections(table settings.Overrides) bool {
	return len(table) <= settings.MaxOverrideConnections && !slices.ContainsFunc(slices.Collect(maps.Keys(table)), func(id string) bool {
		return id == "" || len(id) > settings.MaxConnectionIDBytes || !utf8.ValidString(id) || strings.ContainsFunc(id, unicode.IsControl)
	})
}
