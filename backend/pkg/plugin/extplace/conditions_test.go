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

	for _, entry := range All() {
		takes, listed := table.Placements[entry.Placement]
		require.True(t, listed, "%s has no line in the table", entry.Placement)
		for _, name := range []string{testType, "label", "serves"} {
			// What is served is told of a point of another plugin by its kind alone.
			held(t, entry, name, "peer", slices.Contains(takes, name) || name == "serves" && entry.HostPoint == nil)
			if entry.HostPoint == nil {
				held(t, entry, name, "owner", slices.Contains(takes, name))
			}
		}
	}
}

// held reads the offer of the plugin `id` with the test that name names, at the point of the host at the placement of entry
// or at a point of the plugin `owner` there, and holds it to whether it is taken.
func held(t *testing.T, entry Entry, name, id string, taken bool) {
	t.Helper()
	test := map[string]any{name: []any{map[string]any{"provider": "acme", "type": "widgets:/cogs"}}}
	if name == "label" {
		test = map[string]any{name: "tier"}
	}
	_, unread, err := Read(offerWith(t, entry, id, test))
	require.NoError(t, err, "%s at %s of %s", name, entry.Placement, id)
	if taken {
		require.Empty(t, unread, "%s at %s of %s", name, entry.Placement, id)
		return
	}
	words := "a point of the host that names a resource"
	if name == "serves" {
		words = "a point with a connection, not a " + entry.Placement
	}
	require.NotEmpty(t, unread, "%s at %s of %s", name, entry.Placement, id)
	require.EqualError(t, unread[0].Err, `Extension manifest condition 1 of offer "x": expected `+words, "%s at %s of %s", name, entry.Placement, id)
}

// offerWith is the manifest of the plugin `id` with one offer that makes test, and for the plugin `owner` the point it binds.
func offerWith(t *testing.T, entry Entry, id string, test map[string]any) []byte {
	t.Helper()
	definition := map[string]any{"protocol": "owner/p@1", "fields": map[string]any{}}
	target := "owner/p"
	if entry.HostPoint != nil {
		definition = map[string]any{"protocol": entry.HostPoint.Protocol}
		target = HostOwner + "/" + entry.HostPoint.ID
	} else if entry.Kind == KindSection {
		definition["schema"] = map[string]any{"label": "string", "value": "string"}
	}
	offer := map[string]any{"id": "x", "label": "X", "kind": entry.Kind, "requests": []any{}}
	contract := map[string]any{"package": "@acme/points", "version": "1.0.0", "export": "p"}
	point := map[string]any{"id": "p", "label": "P", "kind": entry.Kind, "placement": entry.Placement, "contract": contract}
	for key, value := range definition {
		offer[key], point[key] = value, value
	}
	if entry.Kind == KindMenu {
		offer["action"] = map[string]any{"kind": ActionInfo}
	}
	points := []any{}
	if id == "owner" {
		points = append(points, point)
	}
	when := []any{test}
	// A cell says where its value comes from, and names a type whatever else it tests, as a panel of a resource does; a panel says its size.
	if entry.Cell != nil {
		offer["value"] = cellValue(entry.Cell)
	}
	if entry.Panel != nil {
		offer["size"] = entry.Panel.Sizes[0]
	}
	if _, typed := test[testType]; !typed && (entry.Cell != nil || entry.Panel != nil && entry.Names != "") {
		when = append(when, typeTest())
	}
	written, err := json.Marshal(map[string]any{
		"schemaVersion": 2, "id": id, "points": points, "offers": []any{offer},
		"bindings": []any{map[string]any{"offer": "x", "target": target, "when": when}},
	})
	require.NoError(t, err)
	return written
}
