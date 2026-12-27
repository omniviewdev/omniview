package views_test

import (
	"encoding/json"
	"maps"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/view"
)

// The TypeScript types of a view file and the reader of the format take and refuse the same samples: the vite plugin's
// tests give them to the types.
func TestTheTypesOfAViewFileAgreeWithTheFormat(t *testing.T) {
	raw, err := os.ReadFile("../../../packages/omniviewdev-vite-plugin/scripts/fixtures/view-samples.json")
	require.NoError(t, err)
	var samples struct {
		Good map[string]map[string]any `json:"good"`
		Bad  map[string]map[string]any `json:"bad"`
	}
	require.NoError(t, json.Unmarshal(raw, &samples))
	require.NotEmpty(t, samples.Good)
	require.NotEmpty(t, samples.Bad)
	read := func(sample map[string]any) []view.Issue {
		file := maps.Clone(sample)
		file["format"], file["kind"] = view.Format, view.KindDetail
		data, marshalErr := json.Marshal(file)
		require.NoError(t, marshalErr)
		_, issues := view.Decode(data)
		return issues
	}
	for name, sample := range samples.Good {
		assert.Empty(t, read(sample), name)
	}
	for name, sample := range samples.Bad {
		assert.NotEmpty(t, read(sample), name)
	}
}
