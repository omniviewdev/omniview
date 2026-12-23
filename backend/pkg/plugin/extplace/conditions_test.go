package extplace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every placement of the real catalogue, and the tests of an outlet that an offer there may make, by the table the window
// reads too (wire.test.ts): what was taken before the host had its own points of a resource is taken still, and a refusal
// says the same words in both.
func TestEveryPlacementTakesTheTestsOfAnOutletThatTheTableTheWindowReadsSays(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "conditionPoints.cases.json"))
	require.NoError(t, err)
	var table struct {
		Placements map[string][]string `json:"placements"`
	}
	require.NoError(t, json.Unmarshal(data, &table))
	require.Len(t, table.Placements, len(All()), "the table has a line for every placement and no other")

	selector := []any{map[string]any{"provider": "acme", "type": "widgets:/cogs"}}
	tests := map[string]map[string]any{"type": {"type": selector}, "label": {"label": "tier"}, "serves": {"serves": selector}}
	contract := map[string]any{"package": "@acme/points", "version": "1.0.0", "export": "p"}

	for _, entry := range All() {
		takes, listed := table.Placements[entry.Placement]
		require.True(t, listed, "%s has no line in the table", entry.Placement)

		definition := map[string]any{"protocol": "owner/p@1", "fields": map[string]any{}}
		target := "owner/p"
		if entry.HostPoint != nil {
			definition = map[string]any{"protocol": entry.HostPoint.Protocol}
			target = HostOwner + "/" + entry.HostPoint.ID
		} else if entry.Kind == KindSection {
			definition["schema"] = map[string]any{"label": "string", "value": "string"}
		}

		for name, test := range tests {
			manifest := func(id string, ownPoint bool) []byte {
				offer := map[string]any{"id": "x", "label": "X", "kind": entry.Kind, "requests": []any{}}
				point := map[string]any{"id": "p", "label": "P", "kind": entry.Kind, "placement": entry.Placement, "contract": contract}
				for key, value := range definition {
					offer[key], point[key] = value, value
				}
				if entry.Kind == KindMenu {
					offer["action"] = map[string]any{"kind": "info"}
				}
				points := []any{}
				if ownPoint {
					points = append(points, point)
				}
				written, err := json.Marshal(map[string]any{
					"schemaVersion": 2, "id": id, "points": points, "offers": []any{offer},
					"bindings": []any{map[string]any{"offer": "x", "target": target, "when": []any{test}}},
				})
				require.NoError(t, err)
				return written
			}
			words := "a point of the host that names a resource"
			if name == "serves" {
				words = "a point with a connection, not a " + entry.Placement
			}

			manifests := map[string][]byte{"another plugin": manifest("peer", false)}
			if entry.HostPoint == nil {
				manifests["its own plugin"] = manifest("owner", true)
			}
			for whose, written := range manifests {
				_, unread, err := Read(written)
				require.NoError(t, err, "%s at %s of %s", name, entry.Placement, whose)
				// What is served is told of a point of another plugin by its kind alone.
				if slices.Contains(takes, name) || name == "serves" && entry.HostPoint == nil && whose == "another plugin" {
					require.Empty(t, unread, "%s at %s of %s", name, entry.Placement, whose)
					continue
				}
				require.NotEmpty(t, unread, "%s at %s of %s", name, entry.Placement, whose)
				require.EqualError(t, unread[0].Err, `Extension manifest condition 1 of offer "x": expected `+words, "%s at %s of %s", name, entry.Placement, whose)
			}
		}
	}
}
