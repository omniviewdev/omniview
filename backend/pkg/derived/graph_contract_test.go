package derived

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// One surface from the SDK's schema/contract/index/v1.json, not a build index.
type visualPackSurface struct {
	ID        string           `json:"id"`
	Native    string           `json:"native"`
	Revision  int              `json:"revision"`
	Kind      []string         `json:"kind"`
	Direction string           `json:"direction"`
	Items     []visualPackItem `json:"items"`
}

type visualPackItem struct {
	Key   string `json:"key"`
	Since int    `json:"since"`
}

func TestVisualPackContract(t *testing.T) {
	const path = "contract/snapshots/sdk-visuals@1.json"
	const update = "OMNIVIEW_UPDATE_VISUAL_CONTRACT"

	data, err := os.ReadFile(path)
	var previous visualPackSurface
	if errors.Is(err, os.ErrNotExist) {
		// Bootstrap from the document accepted before the optional graph section.
		previous = visualPackSnapshot(false)
	} else {
		require.NoError(t, err)
		require.NoError(t, strictDecode(data, &previous))
	}

	next := visualPackSnapshot(true)
	next.advance(t, previous)
	want := next.encode(t)
	if bytes.Equal(data, want) {
		return
	}
	if os.Getenv(update) != "1" {
		t.Fatalf("%s is missing or stale; review the changes and rerun TestVisualPackContract with %s=1", path, update)
	}
	// Missing required fields (including a zero since) must not silently decode
	// as history. Only extend a canonical generated snapshot.
	if data != nil && !bytes.Equal(data, previous.encode(t)) {
		t.Fatalf("%s is not a valid generated snapshot; restore it before updating", path)
	}
	require.NoError(t, os.WriteFile(path, want, 0o644))
}

func (s *visualPackSurface) encode(t *testing.T) []byte {
	t.Helper()
	data, err := json.MarshalIndent(s, "", "  ")
	require.NoError(t, err)
	return append(data, '\n')
}

func visualPackSnapshot(includeGraph bool) visualPackSurface {
	s := visualPackSurface{
		ID:        "sdk/visuals@1",
		Native:    strings.TrimPrefix(visuals.PackSchema, "omniview."),
		Kind:      []string{"wire-json"},
		Direction: "produced",
	}
	s.collect(reflect.TypeFor[visuals.Document](), "json:", includeGraph)
	slices.SortFunc(s.Items, func(a, b visualPackItem) int { return strings.Compare(a.Key, b.Key) })
	return s
}

func (s *visualPackSurface) collect(typ reflect.Type, prefix string, includeGraph bool) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return
	}
	for i := range typ.NumField() {
		field := typ.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "" || name == "-" {
			continue
		}
		child := field.Type
		switch child {
		case reflect.TypeFor[json.RawMessage]():
			continue // Opaque author provenance is not consumed by the host.
		case reflect.TypeFor[[]json.RawMessage]():
			child = reflect.TypeFor[visuals.Rule]() // resourceRules calls decodeRule for each entry.
		case reflect.TypeFor[visuals.GraphSection]():
			if !includeGraph {
				continue
			}
			child = reflect.TypeFor[visuals.GraphHints]() // graphSection.UnmarshalJSON decodes this directly.
		case reflect.TypeFor[*visuals.PluginTarget]():
			continue // Pack rules and graph hints only accept the resource form of Target.
		}
		key := prefix + name
		s.Items = append(s.Items, visualPackItem{Key: key})
		s.collect(child, key+".", includeGraph)
	}
}

func (s *visualPackSurface) advance(t *testing.T, previous visualPackSurface) {
	t.Helper()
	if previous.ID != s.ID || previous.Native != s.Native || previous.Direction != s.Direction || !slices.Equal(previous.Kind, s.Kind) {
		t.Fatalf("cannot change the identity or wire contract of %s in place", s.ID)
	}
	var last string
	var highest int
	for _, item := range previous.Items {
		if item.Key <= last || item.Since < 0 {
			t.Fatalf("invalid or out-of-order %s item: %+v", s.ID, item)
		}
		last, highest = item.Key, max(highest, item.Since)
	}
	if len(previous.Items) == 0 || previous.Revision != highest {
		t.Fatalf("%s revision does not match its item history", s.ID)
	}

	// Both lists are sorted. Every previous item must survive in order; all
	// unmatched new keys share one revision, regardless of declaration order.
	s.Revision = previous.Revision
	remaining := previous.Items
	for i, item := range s.Items {
		if strings.IndexFunc(item.Key, unicode.IsSpace) >= 0 || (i > 0 && item.Key == s.Items[i-1].Key) {
			t.Fatalf("invalid or duplicate %s item key %q", s.ID, item.Key)
		}
		if len(remaining) > 0 && remaining[0].Key == item.Key {
			s.Items[i].Since = remaining[0].Since
			remaining = remaining[1:]
		} else {
			s.Revision = previous.Revision + 1
			s.Items[i].Since = s.Revision
		}
	}
	if len(remaining) != 0 {
		t.Fatalf("cannot remove or rename %s from %s", remaining[0].Key, s.ID)
	}
}
