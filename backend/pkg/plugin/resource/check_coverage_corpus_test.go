package resource

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// The findings section of a resource decides by the same two rules (ui-next/plugins/host/checks/coverage.ts), and its
// test reads the same cases.
func TestCoverageIsDecidedAsTheFindingsSectionDecidesIt(t *testing.T) {
	data, err := os.ReadFile("testdata/check_coverage_corpus.json")
	require.NoError(t, err)
	var cases []struct {
		Name     string
		Type     string
		Coverage struct {
			Off       bool
			Unread    CheckCoverageReason
			Types     []CheckTypeCoverage
			TurnedOff []string
			Rows      []checks.CoverageRow `json:"rows"`
		}
		Found    []string
		Gap      CheckCoverageReason
		Unjudged int
	}
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	for _, one := range cases {
		t.Run(one.Name, func(t *testing.T) {
			var coverage CheckConnectionCoverage
			coverage.Off, coverage.Unread = one.Coverage.Off, one.Coverage.Unread
			coverage.Types, coverage.TurnedOff = one.Coverage.Types, one.Coverage.TurnedOff
			coverage.Engine.Rows = one.Coverage.Rows
			assert.Equal(t, one.Gap, coverage.Uncovered(one.Type))
			if one.Gap == "" {
				judged := func(id string) bool { return slices.Contains(one.Found, id) }
				assert.Equal(t, one.Unjudged, coverage.Unjudged(one.Type, judged))
			}
		})
	}
	// A row of the corpus that the decoder read as nothing would pass for one of a check that judged nothing.
	var reason map[check.Reason]uint64
	require.NoError(t, json.Unmarshal([]byte(`{"missing":2}`), &reason))
	require.Equal(t, uint64(2), reason[check.ReasonMissing])
}
