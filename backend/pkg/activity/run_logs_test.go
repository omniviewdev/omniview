package activity

import (
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func beginOn(t *testing.T, s *Service, plugin, connection string) string {
	t.Helper()
	spec := taskSpec("Import")
	spec.Source = &sdk.Source{PluginID: plugin, ConnectionID: connection}
	r, err := s.BeginOwnedTask("native:"+plugin, spec, nil)
	id := mustRecord(t, r, err).ID
	sendLog(t, s, "native:"+plugin, id)
	return id
}

func sendLog(t *testing.T, s *Service, owner, id string) {
	t.Helper()
	_, err := s.ReportOwnedTask(owner, sdk.ReportTaskRequest{ID: id, Presentation: resourcev2.ActivityPresentation{Title: "Import", Run: importRun("Invalid")}})
	require.NoError(t, err)
}

func logOf(t *testing.T, s *Service, id string) []string {
	t.Helper()
	got, ok := s.Run(id)
	require.True(t, ok, "the rest of the run stays")
	require.Len(t, got.Run.Items, 1)
	return got.Run.Log
}

// The lines go with what they were read through, at once and for good, and the lines of others stay.
func TestTheLogOfARunEndsWithItsConnection(t *testing.T) {
	for name, test := range map[string]struct {
		plugin, connection string
		gone               []string
	}{
		"a connection":                {"alpha", "one", []string{"one", "ended"}},
		"a plugin":                    {"alpha", "", []string{"one", "ended", "two", "none"}},
		"the lender's connection":     {"beta", "lent", []string{"lent"}},
		"the lender":                  {"beta", "", []string{"lent", "same id"}},
		"the borrower":                {"alpha", "", []string{"one", "ended", "two", "none"}},
		"a connection nothing ran on": {"beta", "other", nil},
		"more than was counted":       {"", "", []string{"one", "ended", "two", "none", "lent", "same id"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testService(t)
			ids := map[string]string{
				"one": beginOn(t, s, "alpha", "one"), "ended": beginOn(t, s, "alpha", "one"), "two": beginOn(t, s, "alpha", "two"),
				"none": beginOn(t, s, "alpha", ""), "lent": beginOn(t, s, "gamma", ""), "same id": beginOn(t, s, "beta", "one"),
			}
			s.LendOwnedTask("native:gamma", ids["lent"], "beta", "lent")
			_, err := s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: ids["ended"], State: stateFailed})
			require.NoError(t, err)
			var told []Record
			watchActionBaseline(t, s, func(_ string, change Change) { told = append(told, change.Records...) })

			s.EndRunLogs(test.plugin, test.connection)
			require.Len(t, told, len(test.gone), "the window is told of each once")
			for of, id := range ids {
				if !slices.Contains(test.gone, of) {
					require.NotEmpty(t, logOf(t, s, id), of)
					continue
				}
				require.Empty(t, logOf(t, s, id), of)
				run, _ := s.Run(id)
				for _, record := range told {
					if record.ID == id {
						require.Equal(t, run.Revision, record.Run.Revision, "a new revision has the window read again")
					}
				}
			}
			s.EndRunLogs(test.plugin, test.connection)
			require.Len(t, told, len(test.gone), "nothing is left to tell")
		})
	}
}

// A run that had no line yet when its connection ended gets none afterwards, and neither does its last word. A new run of the connection does.
func TestLinesAfterTheEndAreDropped(t *testing.T) {
	s, _ := testService(t)
	spec := taskSpec("Import")
	spec.Source = &sdk.Source{PluginID: "alpha", ConnectionID: "one"}
	r, err := s.BeginOwnedTask("native:alpha", spec, nil)
	id := mustRecord(t, r, err).ID
	s.EndRunLogs("alpha", "one")
	sendLog(t, s, "native:alpha", id)
	require.Empty(t, logOf(t, s, id))
	_, err = s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{
		ID: id, State: stateFailed, Presentation: &resourcev2.ActivityPresentation{Title: "Import", Run: importRun("Invalid")},
	})
	require.NoError(t, err)
	require.Empty(t, logOf(t, s, id))
	require.NotEmpty(t, logOf(t, s, beginOn(t, s, "alpha", "one")))
}

// Whichever comes first, a report or the end of the connection, no line is left.
func TestAReportThatMeetsTheEndLeavesNoLine(t *testing.T) {
	s, _ := testService(t)
	for range 20 {
		id := beginOn(t, s, "alpha", "one")
		var both sync.WaitGroup
		both.Go(func() {
			for range 5 {
				sendLog(t, s, "native:alpha", id)
			}
		})
		both.Go(func() { s.EndRunLogs("alpha", "one") })
		both.Wait()
		require.Empty(t, logOf(t, s, id))
		_, err := s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: id, State: stateSucceeded})
		require.NoError(t, err)
	}
}

// The start of a plugin is told as its end is, after the new process may have begun a task: the log of that task stays, and that of the
// process before it is gone with the process.
func TestTheLogOfAPluginsTaskEndsWithItsProcess(t *testing.T) {
	s, _ := testService(t)
	begin := func(generation string) string {
		reporter := s.Reporter("alpha", generation)
		r, err := reporter.BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: sdk.Spec{
			Source: &sdk.Source{ConnectionID: "one"}, Presentation: resourcev2.ActivityPresentation{Title: "Import", Run: importRun("Invalid")},
		}})
		return mustRecord(t, r, err).ID
	}
	before := begin("first")
	require.NoError(t, s.RetireProducer("alpha", "first"))
	require.Empty(t, logOf(t, s, before))
	next := begin("second")
	s.EndRunLogs("alpha", "")
	require.NotEmpty(t, logOf(t, s, next))
	s.EndRunLogs("alpha", "one")
	require.Empty(t, logOf(t, s, next))
}

// A stream that is lost, by a crash or by its transport, leaves a run that nobody knows the end of, and none of its lines. A run that its
// producer ended keeps them: they say why.
func TestTheLogEndsWithALostStream(t *testing.T) {
	s, _ := testService(t)
	for state, kept := range map[string]bool{stateUnknown: false, stateFailed: true} {
		id := beginOn(t, s, "alpha", "one")
		_, err := s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: id, State: state})
		require.NoError(t, err)
		require.Equal(t, kept, len(logOf(t, s, id)) != 0, state)
	}
}

// The windows are told whose connection a run borrowed, which its source does not name: a stop of it says so.
func TestARunSaysTheConnectionThatItBorrowed(t *testing.T) {
	s, _ := testService(t)
	lent, own := beginOn(t, s, "gamma", ""), beginOn(t, s, "gamma", "one")
	var told []Record
	watchActionBaseline(t, s, func(_ string, change Change) { told = append(told, change.Records...) })
	s.LendOwnedTask("native:gamma", lent, "beta", "north")
	require.Len(t, told, 1)
	require.Equal(t, &sdk.Source{PluginID: "beta", ConnectionID: "north"}, told[0].Lender)
	require.Empty(t, told[0].Source.ConnectionID)
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Nil(t, s.lenderLocked(own))
}
