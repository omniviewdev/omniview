package resourceauthoring

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type unitVector struct {
	Name       string   `json:"name"`
	Source     string   `json:"source"`
	Boundaries [][3]int `json:"boundaries"`
}

func loadUnitVectors(t testing.TB) []unitVector {
	t.Helper()
	raw, err := os.ReadFile("testdata/units.json")
	require.NoError(t, err)
	var file struct {
		Cases []unitVector `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.NotEmpty(t, file.Cases)
	return file.Cases
}

// The vectors are written by hand: each boundary is (byte, scalar, UTF-16).
func TestOffsetsAreScalarBoundaries(t *testing.T) {
	for _, vector := range loadUnitVectors(t) {
		t.Run(vector.Name, func(t *testing.T) {
			boundaries := map[int]bool{}
			for _, boundary := range vector.Boundaries {
				boundaries[boundary[0]] = true
			}
			// Outside the source is rejected, never clamped.
			for offset := -1; offset <= len(vector.Source)+1; offset++ {
				if boundaries[offset] {
					assert.NoError(t, ValidateOffset(vector.Source, offset), "byte %d", offset)
				} else {
					assert.Error(t, ValidateOffset(vector.Source, offset), "byte %d", offset)
				}
			}
		})
	}
}
