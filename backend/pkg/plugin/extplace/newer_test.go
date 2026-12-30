package extplace

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// What a manifest from a later Omniview is to this one, by the cases the window reads too (newer.test.ts).
func TestAManifestFromALaterHostByTheCasesTheWindowReads(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "newer.cases.json"))
	require.NoError(t, err)
	var shared struct {
		Cases []struct {
			Name     string          `json:"name"`
			Manifest json.RawMessage `json:"manifest"`
			Unread   []string        `json:"unread"`
			Kept     struct {
				Points   []string `json:"points"`
				Offers   []string `json:"offers"`
				Bindings int      `json:"bindings"`
			} `json:"kept"`
		} `json:"cases"`
		Refused []struct {
			Name     string          `json:"name"`
			Manifest json.RawMessage `json:"manifest"`
		} `json:"refused"`
	}
	require.NoError(t, json.Unmarshal(data, &shared))
	require.NotEmpty(t, shared.Cases)
	require.NotEmpty(t, shared.Refused)

	for _, c := range shared.Cases {
		manifest, unread, refused := Read(c.Manifest)
		require.NoError(t, refused, c.Name)
		places := []string{}
		for _, left := range unread {
			places = append(places, left.Place)
		}
		require.Equal(t, c.Unread, places, c.Name)
		points, offers := []string{}, []string{}
		for i := range manifest.Points {
			points = append(points, manifest.Points[i].ID)
		}
		for i := range manifest.Offers {
			offers = append(offers, manifest.Offers[i].ID)
		}
		require.Equal(t, c.Kept.Points, points, c.Name)
		require.Equal(t, c.Kept.Offers, offers, c.Name)
		require.Len(t, manifest.Bindings, c.Kept.Bindings, c.Name)
	}
	for _, c := range shared.Refused {
		_, _, refused := Read(c.Manifest)
		require.Error(t, refused, c.Name)
	}
}

// generated are the parts of the generator of newer.cases.json, which the window's test reads too: the same seed draws the same rounds in both.
type generated struct {
	Seed     int64                                   `json:"seed"`
	Rounds   int                                     `json:"rounds"`
	Manifest json.RawMessage                         `json:"manifest"`
	Needs    map[string][]string                     `json:"needs"`
	Writes   map[string][]map[string]json.RawMessage `json:"writes"`
}

// parts are the ids of the parts of a manifest, and a binding's offer, as they are written.
type parts struct {
	Points []struct {
		ID string `json:"id"`
	} `json:"points"`
	Offers []struct {
		ID string `json:"id"`
	} `json:"offers"`
	Bindings []struct {
		Offer string `json:"offer"`
	} `json:"bindings"`
}

// name is what a part of a list is called where it is written into or needed.
func (p parts) name(list string, at int) string {
	switch list {
	case memberPoints:
		return "points." + p.Points[at].ID
	case memberOffers:
		return "offers." + p.Offers[at].ID
	}
	return "offers." + p.Bindings[at].Offer
}

// without are the ids of the points, the offers and the offers of the bindings that need no part that was written into.
func (p parts) without(touched map[string]bool) [3][]string {
	left := [3][]string{{}, {}, {}}
	for list, count := range [3]int{len(p.Points), len(p.Offers), len(p.Bindings)} {
		for at := range count {
			name := p.name([3]string{memberPoints, memberOffers, memberBindings}[list], at)
			if !touched[name] {
				_, id, _ := strings.Cut(name, ".")
				left[list] = append(left[list], id)
			}
		}
	}
	return left
}

// keptOf are the ids of the points, the offers and the offers of the bindings that were read.
func keptOf(manifest *extmanifest.Manifest) [3][]string {
	kept := [3][]string{{}, {}, {}}
	for i := range manifest.Points {
		kept[0] = append(kept[0], manifest.Points[i].ID)
	}
	for i := range manifest.Offers {
		kept[1] = append(kept[1], manifest.Offers[i].ID)
	}
	for i := range manifest.Bindings {
		kept[2] = append(kept[2], manifest.Bindings[i].Offer)
	}
	return kept
}

// A later version writes into one to three parts at a time. Whatever it writes there takes those parts and what needs them, and nothing else.
func TestALaterVersionTakesOnlyThePartsItWroteInto(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "newer.cases.json"))
	require.NoError(t, err)
	var shared struct {
		Generated generated `json:"generated"`
	}
	require.NoError(t, json.Unmarshal(data, &shared))
	draw := lehmer(shared.Generated.Seed)
	var base parts
	require.NoError(t, json.Unmarshal(shared.Generated.Manifest, &base))

	for round := range shared.Generated.Rounds {
		written, touched, why := writeInto(t, shared.Generated, base, draw)
		spread(touched, shared.Generated.Needs)
		why = "round " + strconv.Itoa(round) + ": " + why
		manifest, _, refused := Read(written)
		require.NoError(t, refused, why)
		require.Equal(t, base.without(touched), keptOf(manifest), why)
	}
}

// spread marks what needs a part that was written into, and what needs that.
func spread(touched map[string]bool, needs map[string][]string) {
	for grown := true; grown; {
		grown = false
		for part, on := range needs {
			if !touched[part] && slices.ContainsFunc(on, func(one string) bool { return touched[one] }) {
				touched[part], grown = true, true
			}
		}
	}
}

// lehmer draws below a bound, as the window's test does.
func lehmer(seed int64) func(below int) int {
	return func(below int) int {
		seed = seed * 48271 % 2147483647
		return int(seed % int64(below))
	}
}

// writeInto is one round: the manifest with the additions of a later version written into one to three parts, the parts written into, and what was written where.
func writeInto(t *testing.T, from generated, base parts, draw func(int) int) ([]byte, map[string]bool, string) {
	t.Helper()
	var document map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(from.Manifest, &document))
	lists := map[string][]map[string]json.RawMessage{}
	for _, name := range []string{memberPoints, memberOffers, memberBindings} {
		var list []map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(document[name], &list))
		lists[name] = list
	}
	touched := map[string]bool{}
	var done []string
	members := []string{memberPoints, memberOffers, memberBindings, rootPath}
	for range 1 + draw(3) {
		member := members[draw(len(members))]
		write := from.Writes[member][draw(len(from.Writes[member]))]
		part, at := document, 0
		if member != rootPath {
			at = draw(len(lists[member]))
			part = lists[member][at]
			touched[base.name(member, at)] = true
		}
		maps.Copy(part, write)
		text, err := json.Marshal(write)
		require.NoError(t, err)
		done = append(done, member+"["+strconv.Itoa(at)+"] "+string(text))
	}
	for name, list := range lists {
		written, err := json.Marshal(list)
		require.NoError(t, err)
		document[name] = written
	}
	data, err := json.Marshal(document)
	require.NoError(t, err)
	return data, touched, strings.Join(done, ", ")
}

// The host keeps some ids to itself: no plugin's manifest has one.
func TestAManifestOfAReservedOwnerIsRefused(t *testing.T) {
	for _, owner := range reservedOwners {
		_, _, refused := Read([]byte(`{"schemaVersion":2,"id":"` + owner + `","points":[],"offers":[],"bindings":[]}`))
		require.Error(t, refused, owner)
	}
}
