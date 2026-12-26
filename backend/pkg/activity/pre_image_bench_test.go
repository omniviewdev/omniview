package activity

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// Use the real JSON, rename and fsync path. Fill the other rows in memory
// rather than measuring 2,499 unrelated commits while building the dataset.
func BenchmarkFixRunPersist(b *testing.B) {
	const maxPersistedActivities = 2500
	s, root := newActionBaselineService(b)
	spec := taskSpec("Repair")
	spec.Source = &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "conn-1"}
	run, err := s.BeginUserActionTask(fixOwner, spec, preImageOrigin())
	require.NoError(b, err)
	initial := s.state.Records[run.ID]
	for i := 1; i < maxPersistedActivities; i++ {
		row := initial
		row.Record.ID = fmt.Sprintf("%032x", i)
		row.Record.Revision = uint64(i + 1)
		row.Origin = nil
		row.Owner = fmt.Sprintf("native:fixture-%d", i/maxActiveTasksPerProducer)
		row.Record.Source.PluginID = strings.TrimPrefix(row.Owner, "native:")
		if i >= MaxNonterminalActivities {
			row.Record.Task = new(*initial.Record.Task)
			row.Record.Task.State, row.Record.FinishedAt = stateSucceeded, row.Record.UpdatedAt
		}
		s.state.Records[row.Record.ID] = row
		s.tally = nil
	}
	s.state.Revision = maxPersistedActivities
	require.NoError(b, validatePersistedState(s.state))
	changes := largestPreImage(b)
	delete(s.state.Records, run.ID)
	s.tally = nil
	err = s.persistStateLocked()
	require.NoError(b, err)
	withoutRun, err := root.Stat(actionBaselineFile)
	require.NoError(b, err)
	s.state.Records[run.ID] = initial
	s.tally = nil
	err = s.persistStateLocked()
	require.NoError(b, err)
	before, err := root.Stat(actionBaselineFile)
	require.NoError(b, err)
	for b.Loop() {
		if err = s.SetActionPreImage(fixOwner, run.ID, changes, preImageInstant()); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		row := s.state.Records[run.ID]
		row.PreImage = nil
		s.state.Records[run.ID] = row
		s.tally = nil
		b.StartTimer()
	}
	after, err := root.Stat(actionBaselineFile)
	require.NoError(b, err)
	require.Len(b, s.state.Records, maxPersistedActivities)
	b.ReportMetric(float64(after.Size()-withoutRun.Size()), "bytes/fix-run")
	b.ReportMetric(float64(after.Size()-before.Size()), "bytes/image-update")
	b.ReportMetric(float64(after.Size()), "bytes/file")
}

func largestPreImage(b *testing.B) []sdkaction.Change {
	b.Helper()
	changes := make([]sdkaction.Change, maxPreImageEntries)
	for i := range changes {
		changes[i] = sdkaction.Change{Path: fmt.Sprintf("/field/%02d", i), Op: sdkaction.ChangeReplace, Before: `"` + strings.Repeat("x", 200) + `"`, After: "null"}
	}
	image, err := actionPreImage(changes, preImageInstant())
	require.NoError(b, err)
	encoded, err := json.Marshal(image)
	require.NoError(b, err)
	missing := maxPreImageBytes - len(encoded)
	for i := range changes {
		grow := min(missing, maxPreImageValue-len(changes[i].Before))
		changes[i].Before = `"` + strings.Repeat("x", 200+grow) + `"`
		missing -= grow
	}
	image, err = actionPreImage(changes, preImageInstant())
	require.NoError(b, err)
	encoded, err = json.Marshal(image)
	require.NoError(b, err)
	require.Len(b, encoded, maxPreImageBytes)
	require.False(b, image.Truncated)
	return changes
}
