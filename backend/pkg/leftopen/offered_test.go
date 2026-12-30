package leftopen_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The window runs the same table (ui-next/plugins/host/actions/availability.table.test.ts).
func TestJudgeAgreesWithTheTableThatTheWindowRuns(t *testing.T) {
	data, err := os.ReadFile("testdata/conditions.json")
	require.NoError(t, err)
	var rows []struct {
		Name           string                `json:"name"`
		Representation string                `json:"representation"`
		When           []sdkaction.Condition `json:"when"`
		Record         struct {
			Representation string           `json:"representation"`
			Body           resourcev2.Value `json:"body"`
			Coverage       struct {
				Kind          string   `json:"kind"`
				Paths         []string `json:"paths"`
				ProjectedFrom string   `json:"projectedFrom"`
			} `json:"coverage"`
		} `json:"record"`
		Verdict leftopen.Verdict `json:"verdict"`
	}
	require.NoError(t, json.Unmarshal(data, &rows))
	require.NotEmpty(t, rows)
	for _, row := range rows {
		got := leftopen.Unknown
		// The representation is chosen before a record is judged.
		if row.Record.Representation == row.Representation {
			got = leftopen.Judge(row.When, row.Record.Body, resourcev2.Coverage{Kind: row.Record.Coverage.Kind, Paths: row.Record.Coverage.Paths}, row.Record.Coverage.ProjectedFrom)
		}
		assert.Equal(t, row.Verdict, got, row.Name)
	}
}
