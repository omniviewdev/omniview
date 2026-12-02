package credentialstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// What a Record, a Summary and a Store render as: they carry plaintext, or stand
// for it, so no fmt verb, JSON, text, slog or gob shows more than their ids.
const redacted = "[REDACTED]"

// errNotSerializable is what the binary serializers of these types answer.
var errNotSerializable = errors.New("credentialstore: records and the store are never serialized")

// String shows the record's id, owner and kind, never its Meta or Secret.
func (r Record) String() string {
	return fmt.Sprintf("credentialstore.Record{id: %s, owner: %s, kind: %s, meta: %s, secret: %s}",
		r.ID, r.Owner, r.Kind, redacted, redacted)
}

// GoString is String.
func (r Record) GoString() string { return r.String() }

// Format writes String for every verb.
func (r Record) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, r.String()) }

// LogValue shows the id, the owner and the kind to slog.
func (r Record) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", r.ID), slog.String("owner", r.Owner),
		slog.String("kind", string(r.Kind)), slog.String("meta", redacted), slog.String("secret", redacted))
}

// MarshalJSON returns a placeholder.
func (Record) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }

// MarshalText returns a placeholder.
func (Record) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// MarshalBinary refuses.
func (Record) MarshalBinary() ([]byte, error) { return nil, errNotSerializable }

// GobEncode refuses.
func (Record) GobEncode() ([]byte, error) { return nil, errNotSerializable }

// String shows the summary's id, owner and kind, never its Meta.
func (s Summary) String() string {
	return fmt.Sprintf("credentialstore.Summary{id: %s, owner: %s, kind: %s, meta: %s}", s.ID, s.Owner, s.Kind, redacted)
}

// GoString is String.
func (s Summary) GoString() string { return s.String() }

// Format writes String for every verb.
func (s Summary) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.String()) }

// LogValue shows the id, the owner and the kind to slog.
func (s Summary) LogValue() slog.Value {
	return slog.GroupValue(slog.String("id", s.ID), slog.String("owner", s.Owner),
		slog.String("kind", string(s.Kind)), slog.String("meta", redacted))
}

// MarshalJSON returns a placeholder.
func (Summary) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }

// MarshalText returns a placeholder.
func (Summary) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// MarshalBinary refuses.
func (Summary) MarshalBinary() ([]byte, error) { return nil, errNotSerializable }

// GobEncode refuses.
func (Summary) GobEncode() ([]byte, error) { return nil, errNotSerializable }

// String shows the state of the store and nothing else of it.
func (s *Store) String() string { return "credentialstore.Store{state: " + string(s.State()) + "}" }

// GoString is String.
func (s *Store) GoString() string { return s.String() }

// Format writes String for every verb.
func (s *Store) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.String()) }

// LogValue shows the state to slog.
func (s *Store) LogValue() slog.Value { return slog.StringValue(string(s.State())) }

// MarshalJSON returns the state.
func (s *Store) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		State State `json:"state"`
	}{State: s.State()})
}

// MarshalText returns the state.
func (s *Store) MarshalText() ([]byte, error) { return []byte(s.State()), nil }

// MarshalBinary refuses.
func (*Store) MarshalBinary() ([]byte, error) { return nil, errNotSerializable }

// GobEncode refuses.
func (*Store) GobEncode() ([]byte, error) { return nil, errNotSerializable }
