package agentcontext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The corpus holds records that the deriver of the window makes (ui-next/shell/core/context/corpus.test.ts holds that
// half) and the address keys that the runtime writes for their resources.
type corpusCase struct {
	Name        string            `json:"name"`
	Record      json.RawMessage   `json:"record"`
	AddressKeys map[string]string `json:"addressKeys"`
}

func corpus(t testing.TB) []corpusCase {
	t.Helper()
	data, err := os.ReadFile("testdata/pagecontext.json")
	require.NoError(t, err)
	var cases []corpusCase
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	return cases
}

// sent is the text that a window sends for a record: its JSON with no space.
func sent(t testing.TB, record json.RawMessage) string {
	t.Helper()
	var compact bytes.Buffer
	require.NoError(t, json.Compact(&compact, record))
	return compact.String()
}

// wire writes a decoded record as the window wrote it, so that a member that the decoder lost or changed shows.
func wire(record *Record) map[string]any {
	out := map[string]any{"v": 1, "visit": record.Visit, "unsaved": record.Unsaved, "page": map[string]any{
		"plugin": record.Page.Plugin, "contribution": record.Page.Contribution, "kind": record.Page.Kind,
		"title": record.Page.Title, "crumbs": append([]string{}, record.Page.Crumbs...),
	}}
	if record.Connection != "" {
		out["connection"] = record.Connection
	}
	if record.Subject != nil {
		out["subject"] = wireSubject(record.Subject)
	}
	if record.Focus != nil {
		out["focus"] = wireSubject(record.Focus)
	}
	if record.Selection != nil {
		subjects := []map[string]any{}
		for i := range record.Selection.Subjects {
			subjects = append(subjects, wireSubject(&record.Selection.Subjects[i]))
		}
		out["selection"] = map[string]any{"count": record.Selection.Count, "subjects": subjects}
	}
	if record.Scope != nil {
		out["scope"] = wireScope(record.Scope)
	}
	if record.Panel != nil {
		panel := map[string]any{"tool": record.Panel.Tool}
		if record.Panel.Subject != nil {
			panel["subject"] = wireSubject(record.Panel.Subject)
		}
		out["panel"] = panel
	}
	return out
}

func wireSubject(s *Subject) map[string]any {
	out := map[string]any{"kind": s.Kind, "route": s.Route}
	if s.Reference != nil {
		// The SDK writes a scope in the order of its dimensions; the record keeps the order that was sent.
		address := s.Reference.Address
		scope := []any{}
		for _, entry := range address.Scope {
			scope = append(scope, entry)
		}
		reference := map[string]any{"address": map[string]any{
			"provider": address.Provider, "authority": address.Authority, "type": address.Type, "scope": scope, "id": address.ID,
		}}
		if s.Reference.Incarnation != nil {
			reference["incarnation"] = *s.Reference.Incarnation
		}
		out["reference"] = reference
	}
	if s.Part != nil {
		out["part"] = s.Part
	}
	if s.Kind == SubjectType {
		out["plugin"], out["provider"], out["type"] = s.Plugin, s.Provider, s.Type
	}
	if s.Label != "" {
		out["label"] = s.Label
	}
	return out
}

func wireScope(dimensions []ScopeDimension) []map[string]any {
	scope := []map[string]any{}
	for _, dimension := range dimensions {
		entry := map[string]any{"dimension": dimension.Dimension, "values": append([]string{}, dimension.Values...)}
		if dimension.Omitted > 0 {
			entry["omitted"] = dimension.Omitted
		}
		scope = append(scope, entry)
	}
	return scope
}

func addressKeys(record *Record) map[string]string {
	keys := map[string]string{}
	note := func(at string, subject *Subject) {
		if subject != nil && subject.AddressKey != "" {
			keys[at] = subject.AddressKey
		}
	}
	note("subject", record.Subject)
	note("focus", record.Focus)
	if record.Panel != nil {
		note("panel", record.Panel.Subject)
	}
	if record.Selection != nil {
		for i := range record.Selection.Subjects {
			note(fmt.Sprintf("selection.%d", i), &record.Selection.Subjects[i])
		}
	}
	return keys
}

func TestDecodeTakesTheRecordsThatTheDeriverMakes(t *testing.T) {
	for _, item := range corpus(t) {
		t.Run(item.Name, func(t *testing.T) {
			record, err := Decode(sent(t, item.Record))
			require.NoError(t, err)

			taken, err := json.Marshal(wire(record))
			require.NoError(t, err)
			assert.JSONEq(t, string(item.Record), string(taken))
			assert.Equal(t, item.AddressKeys, addressKeys(record))
		})
	}
}

// FuzzDecode holds that no input stops the decoder, and that what it takes is within the bounds.
func FuzzDecode(f *testing.F) {
	for _, item := range corpus(f) {
		f.Add(sent(f, item.Record))
	}
	f.Add(`{"v":1,"visit":1,"page":{},"unsaved":false}`)
	f.Fuzz(func(t *testing.T, encoded string) {
		record, err := Decode(encoded)
		if err != nil {
			require.Nil(t, record)
			return
		}
		require.LessOrEqual(t, len(encoded), MaxRecordBytes)
		require.LessOrEqual(t, len(record.Page.Crumbs), maxCrumbs)
		require.LessOrEqual(t, len(record.Scope), maxDimensions)
		if record.Selection != nil {
			require.LessOrEqual(t, len(record.Selection.Subjects), maxSubjects)
			require.GreaterOrEqual(t, record.Selection.Count, int64(len(record.Selection.Subjects)))
		}
	})
}
