package resource

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

type corpusRow struct {
	Type        string                  `json:"type"`
	Check       string                  `json:"check"`
	Cleared     uint64                  `json:"cleared"`
	Fired       uint64                  `json:"fired"`
	Skipped     uint64                  `json:"skipped"`
	Unknown     map[check.Reason]uint64 `json:"unknown"`
	Quarantined bool                    `json:"quarantined"`
	Refused     []string                `json:"refused"`
}

type corpusCoverage struct {
	Off    bool                `json:"off"`
	Unread CheckCoverageReason `json:"unread"`
	Types  []struct {
		Type   string              `json:"type"`
		Reason CheckCoverageReason `json:"reason"`
	} `json:"types"`
	TurnedOff []string    `json:"turnedOff"`
	Rows      []corpusRow `json:"rows"`
	// Reads are the types that the checks that are on target, which the page is not told.
	Reads  []string `json:"reads"`
	NotRun []struct {
		Type  string `json:"type"`
		Check string `json:"check"`
	} `json:"notRun"`
}

func (c *corpusCoverage) host() CheckConnectionCoverage {
	var coverage CheckConnectionCoverage
	coverage.Off, coverage.Unread, coverage.TurnedOff = c.Off, c.Unread, c.TurnedOff
	for _, one := range c.Types {
		coverage.Types = append(coverage.Types, CheckTypeCoverage{Type: one.Type, Reason: one.Reason})
	}
	for _, one := range c.Rows {
		var row checks.CoverageRow
		row.Type, row.Check, row.Cleared, row.Fired, row.Skipped = one.Type, one.Check, one.Cleared, one.Fired, one.Skipped
		row.Unknown, row.Quarantined, row.Refused = one.Unknown, one.Quarantined, one.Refused
		coverage.Engine.Rows = append(coverage.Engine.Rows, row)
	}
	for i, typ := range c.Reads {
		var target checks.Target
		target.Check.ID, target.Type = "p/reads-"+strconv.Itoa(i), typ
		coverage.Reads = append(coverage.Reads, target)
	}
	for _, one := range c.NotRun {
		coverage.NotRun = append(coverage.NotRun, CheckNotRun{Check: one.Check, Plugin: "p", Type: one.Type, Reason: access.LendingNotAsked})
	}
	return coverage
}

// The findings section of a resource decides by the same two rules (ui-next/plugins/host/checks/coverage.ts), and its
// test reads the same cases.
func TestCoverageIsDecidedAsTheFindingsSectionDecidesIt(t *testing.T) {
	data, err := os.ReadFile("testdata/check_coverage_corpus.json")
	require.NoError(t, err)
	var cases []struct {
		Name     string              `json:"name"`
		Type     string              `json:"type"`
		Coverage corpusCoverage      `json:"coverage"`
		Found    []string            `json:"found"`
		Gap      CheckCoverageReason `json:"gap"`
		Unjudged int                 `json:"unjudged"`
	}
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	for _, one := range cases {
		t.Run(one.Name, func(t *testing.T) {
			coverage := one.Coverage.host()
			assert.Equal(t, one.Gap, coverage.Uncovered(one.Type))
			if one.Gap == "" {
				judged := func(id string) bool { return slices.Contains(one.Found, id) }
				assert.Equal(t, one.Unjudged, coverage.Unjudged(one.Type, judged))
			}
		})
	}
}
