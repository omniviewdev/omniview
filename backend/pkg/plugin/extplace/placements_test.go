package extplace

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The catalogue file is the one source of the placements: placements_gen.go is written from it by scripts/gen-placements.mjs. A placement
// added to the file, or a limit changed in it, without regenerating leaves the table behind, and this test fails.
func TestTheGeneratedTableIsTheCatalogueFile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "placements.v1.json"))
	require.NoError(t, err)
	var document struct {
		SchemaVersion int `json:"schemaVersion"`
		Placements    []struct {
			Placement string `json:"placement"`
			Kind      string `json:"kind"`
			Caps      struct {
				Surface     int `json:"surface"`
				Contributor int `json:"contributor"`
				EdgeWindow  int `json:"edgeWindow"`
			} `json:"caps"`
			Load      string `json:"load"`
			Orderable bool   `json:"orderable"`
			Hideable  bool   `json:"hideable"`
		} `json:"placements"`
	}
	// A member the table does not carry is a change the generator has not been taught.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&document))
	require.Equal(t, 1, document.SchemaVersion)

	table := All()
	require.Len(t, table, len(document.Placements))
	for i, want := range document.Placements {
		got := table[i]
		require.Equal(t, want.Placement, got.Placement)
		require.Equal(t, want.Kind, got.Kind, want.Placement)
		require.Equal(t, Caps{Surface: want.Caps.Surface, Contributor: want.Caps.Contributor, EdgeWindow: want.Caps.EdgeWindow}, got.Caps, want.Placement)
		require.Equal(t, want.Load, got.Load, want.Placement)
		require.Equal(t, want.Orderable, got.Orderable, want.Placement)
		require.Equal(t, want.Hideable, got.Hideable, want.Placement)
	}
}

func TestAPlacementIsLookedUpByItsIDAndNothingElseIsOne(t *testing.T) {
	for _, entry := range All() {
		found, ok := Lookup(entry.Placement)
		require.True(t, ok, entry.Placement)
		require.Equal(t, entry, found)
	}
	for _, name := range []string{"", "Context-Menu", "menu", "context-menu ", "host/status-bar"} {
		_, ok := Lookup(name)
		require.False(t, ok, name)
	}
}

func TestChangingWhatAllReturnsDoesNotChangeTheCatalogue(t *testing.T) {
	first := All()
	require.NotEmpty(t, first)
	original := first[0]
	first[0].Caps.Surface++
	first[0].Placement = "changed"

	found, ok := Lookup(original.Placement)
	require.True(t, ok)
	require.Equal(t, original, found)
	require.Equal(t, original, All()[0])
}
