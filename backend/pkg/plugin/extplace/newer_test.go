package extplace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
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
