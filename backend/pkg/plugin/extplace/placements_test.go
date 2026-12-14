package extplace

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// The catalogue file is the one source of the placements: placements_gen.go is written from it by scripts/gen-placements.mjs. A placement
// added to the file, or a limit changed in it, without regenerating leaves the table behind, and this test fails. So does a placement
// that was added without the facts of what its offers may carry (actions), whether they may ask for a read (read) and whether an outlet
// there has a scope key (scoped): a member the file lacks decodes to nothing here, and nothing is not a fact.
func TestTheGeneratedTableIsTheCatalogueFile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "placements.v1.json"))
	require.NoError(t, err)
	var document struct {
		SchemaVersion int `json:"schemaVersion"`
		Placements    []struct {
			Placement string   `json:"placement"`
			Kind      string   `json:"kind"`
			Actions   []string `json:"actions"`
			Read      *bool    `json:"read"`
			Scoped    *bool    `json:"scoped"`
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
		require.NotNil(t, want.Actions, "%s has no actions member", want.Placement)
		require.NotNil(t, want.Read, "%s has no read member", want.Placement)
		require.NotNil(t, want.Scoped, "%s has no scoped member", want.Placement)
		require.Equal(t, want.Actions, got.Actions, want.Placement)
		require.Equal(t, *want.Read, got.Read, want.Placement)
		require.Equal(t, *want.Scoped, got.Scoped, want.Placement)
		// An entry takes the actions the file lists and no other.
		for _, action := range []string{ActionInfo, ActionOpenView, ActionCommand, ActionAction, "", "Command", "run"} {
			require.Equal(t, slices.Contains(want.Actions, action), got.Takes(action), "%s takes %q", want.Placement, action)
		}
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

// The actions of an entry are a slice, and a copy of a struct shares its slice: what a caller does to the actions it was given is not done to the catalogue.
func TestChangingTheActionsOfAnEntryDoesNotChangeTheCatalogue(t *testing.T) {
	want := All()
	taking := 0
	for i := range want {
		want[i].Actions = slices.Clone(want[i].Actions)
		taking += len(want[i].Actions)
	}
	require.NotZero(t, taking, "no placement takes an action: the copy is not tried")

	for _, entry := range All() {
		for i := range entry.Actions {
			entry.Actions[i] = "changed"
		}
	}
	for _, entry := range want {
		found, ok := Lookup(entry.Placement)
		require.True(t, ok)
		for i := range found.Actions {
			found.Actions[i] = "changed"
		}
	}
	require.Equal(t, want, All())
}
