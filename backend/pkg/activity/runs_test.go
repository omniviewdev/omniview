package activity

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// logSecret is a line of a log as its producer wrote it, and logShown as the host shows it.
const (
	logSecret = "token=hunter2"
	logShown  = "token=[REDACTED]"
)

func importRun(reason string) *resourcev2.ActivityRun {
	return &resourcev2.ActivityRun{
		Phases: []resourcev2.ActivityPhase{
			{ID: "read", Title: "Read", State: resourcev2.ActivityDone},
			{ID: "write", Title: "Write", State: resourcev2.ActivityRunning},
		},
		Items: []resourcev2.ActivityItem{{ID: "812", Title: "Row 812", State: resourcev2.ActivityFailed, Reason: reason}},
		Log:   []string{logSecret},
	}
}

func reportRun(t *testing.T, s *Service, id string, run *resourcev2.ActivityRun) sdk.Record {
	t.Helper()
	r, err := s.ReportOwnedTask(checkpointOwner, sdk.ReportTaskRequest{ID: id, Presentation: resourcev2.ActivityPresentation{Title: "Import", Run: run}})
	return mustRecord(t, r, err)
}

func beginRunTask(t *testing.T, s *Service) string {
	t.Helper()
	r, err := s.BeginOwnedTask(checkpointOwner, taskSpec("Import"), nil)
	return mustRecord(t, r, err).ID
}

func stateFiles(t *testing.T, root *appstate.ScopedRoot) string {
	t.Helper()
	var all strings.Builder
	for _, name := range []string{historyFile, runsFile} {
		file, err := root.OpenFile(name, os.O_RDONLY, 0)
		if os.IsNotExist(err) {
			continue
		}
		require.NoError(t, err)
		data, err := io.ReadAll(file)
		require.NoError(t, err)
		require.NoError(t, file.Close())
		all.Write(data)
	}
	return all.String()
}

// The page of a run asks for it. A record, a change and a snapshot say only that there is one.
func TestARunIsAnsweredToItsPageAndIsInNoRecord(t *testing.T) {
	s, _ := testService(t)
	var changes []Change
	watchActionBaseline(t, s, func(_ string, change Change) { changes = append(changes, change) })
	id := beginRunTask(t, s)
	record := reportRun(t, s, id, importRun("Invalid\tdate"))
	require.Nil(t, record.Presentation.Run)

	snapshot := s.Snapshot()
	for name, told := range map[string]any{"record": record, "snapshot": snapshot, "changes": changes} {
		data, err := json.Marshal(told)
		require.NoError(t, err)
		require.NotContains(t, string(data), logSecret, name)
		require.NotContains(t, string(data), logShown, name)
		require.NotContains(t, string(data), "Row 812", name)
	}
	seen := snapshot.Records[0].Run
	require.NotNil(t, seen)
	require.Equal(t, "Write", seen.Phase)
	require.Equal(t, 1, seen.Failed, "a failed item is counted while the task runs")
	require.Equal(t, seen, changes[len(changes)-1].Records[0].Run, "the window hears of a new run with the change of its record")

	got, ok := s.Run(id)
	require.True(t, ok)
	require.Equal(t, seen.Revision, got.Revision)
	require.Equal(t, "Invalid date", got.Run.Items[0].Reason, "the host cleans the text itself")
	require.Equal(t, []string{logShown}, got.Run.Log)

	reportRun(t, s, id, nil)
	kept, _ := s.Run(id)
	require.Equal(t, got, kept, "a report without a run leaves it")
	reportRun(t, s, id, importRun("Duplicate"))
	next, _ := s.Run(id)
	require.Greater(t, next.Revision, got.Revision)
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	ended, ok := s.Run(id)
	require.True(t, ok)
	require.Equal(t, next.Run.Items, ended.Run.Items, "the run stays after the end")
	require.Equal(t, resourcev2.ActivityRunning, ended.Run.Phases[1].State, "the producer said nothing after that")
}

// The run is written with the checkpoints in a file of its own: a host from before it reads the history as ever, and no line of a log
// is in any file.
func TestARunIsKeptOverARestartWithoutItsLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		id := beginRunTask(t, s)
		reportRun(t, s, id, importRun("Duplicate"))
		require.NotContains(t, stateFiles(t, root), "Duplicate")
		advanceActionTimers(checkpointInterval)
		files := stateFiles(t, root)
		require.Contains(t, files, "Duplicate")
		require.NotContains(t, files, logSecret)
		require.NotContains(t, files, logShown)
		history, err := root.OpenFile(historyFile, os.O_RDONLY, 0)
		require.NoError(t, err)
		data, err := io.ReadAll(history)
		require.NoError(t, err)
		require.NoError(t, history.Close())
		require.NotContains(t, string(data), `"run"`)

		// The first host is never shut down.
		reopened, err := NewService(root, nil)
		require.NoError(t, err)
		require.Nil(t, reopened.LoadFailure())
		before, _ := s.Run(id)
		got, ok := reopened.Run(id)
		require.True(t, ok)
		require.Equal(t, "Duplicate", got.Run.Items[0].Reason)
		require.Empty(t, got.Run.Log)
		require.NotEqual(t, before.Revision, got.Revision, "a page that outlived the host reads it again")
		require.Equal(t, stateUnknown, reopened.Snapshot().Records[0].Task.State)
		require.NoError(t, s.Shutdown())
		require.NoError(t, reopened.Shutdown())
	})
}

func TestShutdownWritesTheLastRun(t *testing.T) {
	s, root := testService(t)
	reportRun(t, s, beginRunTask(t, s), importRun("Duplicate"))
	require.NoError(t, s.Shutdown())
	require.Contains(t, stateFiles(t, root), "Duplicate")
}

func TestAClearedRunLeavesTheDisk(t *testing.T) {
	s, root := testService(t)
	id := beginRunTask(t, s)
	reportRun(t, s, id, importRun("Duplicate"))
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	s.writeRuns()
	require.Contains(t, stateFiles(t, root), "Duplicate")
	require.NoError(t, s.ClearHistory())
	_, ok := s.Run(id)
	require.False(t, ok)
	require.NotContains(t, stateFiles(t, root), "Duplicate")
}

// Whatever is in the file of the runs, the history opens.
func TestAnUnreadableRunsFileCostsOnlyTheRuns(t *testing.T) {
	for name, content := range map[string]string{
		"no JSON": "{", "another version": `{"version":9,"runs":{}}`, "a null": `{"version":1,"runs":{"x":null}}`,
		"a run of another shape": `{"version":1,"runs":{"ID":{"phases":{"p":1}}}}`,
		"a run of no record":     `{"version":1,"runs":{"0123456789abcdef0123456789abcdef":{"phases":[{"id":"p","title":"P","state":"done"}]}}}`,
		"too large":              strings.Repeat(" ", maxRunsFileBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			s, root := testService(t)
			id := beginRunTask(t, s)
			require.NoError(t, s.Shutdown())
			file, err := root.OpenFile(runsFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
			require.NoError(t, err)
			_, err = file.WriteString(strings.ReplaceAll(content, "ID", id))
			require.NoError(t, err)
			require.NoError(t, file.Close())
			reopened, err := NewService(root, nil)
			require.NoError(t, err)
			require.Nil(t, reopened.LoadFailure())
			require.Len(t, reopened.Snapshot().Records, 1)
			require.Nil(t, reopened.Snapshot().Records[0].Run)
			require.NoError(t, reopened.Shutdown())
		})
	}
}

func largeRun() *resourcev2.ActivityRun {
	run := &resourcev2.ActivityRun{}
	for i := range resourcev2.MaxActivityItems {
		run.Items = append(run.Items, resourcev2.ActivityItem{ID: strconv.Itoa(i), Title: strings.Repeat("x", 250), State: resourcev2.ActivityDone})
	}
	return run
}

// A producer that floods the host with runs loses its own old ones, and another producer keeps its.

// A run is only shown: whatever is in it, the report counts, and a state of a later SDK is one that nobody knows.
func TestWhatIsInARunNeverRefusesAReport(t *testing.T) {
	s, _ := testService(t)
	id := beginRunTask(t, s)
	later := &resourcev2.ActivityRun{Phases: []resourcev2.ActivityPhase{{ID: "p", Title: "P", State: "paused"}, {Title: "no ID"}}}
	record, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed, Presentation: &resourcev2.ActivityPresentation{Title: "Import", Run: later}})
	require.NoError(t, err)
	require.Equal(t, stateFailed, record.Task.State)
	got, ok := s.Run(id)
	require.True(t, ok)
	require.Len(t, got.Run.Phases, 1)
	require.Equal(t, resourcev2.ActivityUnknown, got.Run.Phases[0].State)
	require.True(t, s.Snapshot().Records[0].Run.Unknown)
}

func TestTheSummaryNamesThePhaseThatHasTheWorkNow(t *testing.T) {
	phase := func(title string, state resourcev2.ActivityState) resourcev2.ActivityPhase {
		return resourcev2.ActivityPhase{ID: title, Title: title, State: state}
	}
	for want, phases := range map[string][]resourcev2.ActivityPhase{
		"Rollback": {phase("Upgrade", resourcev2.ActivityFailed), phase("Rollback", resourcev2.ActivityRunning)},
		"Upgrade":  {phase("Read", resourcev2.ActivityDone), phase("Upgrade", resourcev2.ActivityUnknown), phase("Check", resourcev2.ActivityWaiting)},
	} {
		summary := summaryOf(&resourcev2.ActivityRun{Phases: phases}, 1)
		require.Equal(t, want, summary.Phase)
		require.True(t, summary.Failed > 0 || summary.Blocked || summary.Unknown)
	}
}

func TestOnlyAWindowReadsARun(t *testing.T) {
	s, _ := testService(t)
	id := beginRunTask(t, s)
	reportRun(t, s, id, importRun("Duplicate"))
	frontend := &FrontendService{Service: s, Realm: invocation.NewScope(invocation.KindWindow)}
	_, err := frontend.ReadRun(context.Background(), id)
	require.Error(t, err)
	got, err := frontend.ReadRun(frontendCaller(1), id)
	require.NoError(t, err)
	require.Equal(t, []string{logShown}, got.Run.Log)
	none, err := frontend.ReadRun(frontendCaller(1), "none")
	require.NoError(t, err)
	require.Nil(t, none.Run)
}

func TestNoTextOfARunIsLogged(t *testing.T) {
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug - 8})))
	t.Cleanup(func() { slog.SetDefault(before) })
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		id := beginRunTask(t, s)
		reportRun(t, s, id, importRun("Duplicate"))
		s.mu.Lock()
		s.root = &failingRunsStore{ScopedRoot: root}
		s.mu.Unlock()
		advanceActionTimers(checkpointInterval)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		s.mu.Lock()
		s.root = root
		s.mu.Unlock()
		require.NoError(t, s.Shutdown())
	})
	require.Contains(t, out.String(), "could not be written")
	require.NotContains(t, out.String(), logSecret)
	require.NotContains(t, out.String(), logShown)
	require.NotContains(t, out.String(), "Duplicate")
}

type failingRunsStore struct{ *appstate.ScopedRoot }

func (*failingRunsStore) Rename(string, string) error { return os.ErrPermission }

// A producer that floods the host with runs loses its own old ones, and another producer keeps its.
func TestRunsAreBoundedAndAFloodTakesItsOwnRoom(t *testing.T) {
	s, root := testService(t)
	hold := func(id, owner, finishedAt string) {
		run := resourcev2.BoundActivityRun(*largeRun())
		task := &sdk.Task{State: stateSucceeded}
		if finishedAt == "" {
			task.State = stateRunning
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.state.Records[id] = storedRecord{Owner: owner, Record: sdk.Record{ID: id, Kind: "task", FinishedAt: finishedAt, Task: task}}
		s.tally = nil
		s.holdRunLocked(id, owner, &run)
	}
	hold("other", "native:beta", "2026-01-01T00:00:00Z")
	hold("open", checkpointOwner, "")
	const flood = maxHeldRunBytes / (32 << 10)
	for i := range flood {
		hold(strconv.Itoa(i), checkpointOwner, "2026-01-02T00:00:00Z")
	}
	require.LessOrEqual(t, s.runBytes, maxHeldRunBytes)
	require.Less(t, len(s.runs), flood)
	for _, id := range []string{"other", "open", strconv.Itoa(flood - 1)} {
		_, ok := s.Run(id)
		require.True(t, ok, id)
	}
	_, ok := s.Run("0")
	require.False(t, ok)
	s.writeRuns()
	saved, err := readRunsFile(root)
	require.NoError(t, err)
	require.Contains(t, saved.Runs, "open", "an open run is written before the ended ones")
	require.Contains(t, saved.Runs, strconv.Itoa(flood-1))
	require.Contains(t, saved.Runs, "other", "a producer has its share")
}

// A list says how many failed. A group counts what its run left out, and no item is counted twice.
func TestTheSummaryOfARunCountsWhatFailed(t *testing.T) {
	const failed, done = resourcev2.ActivityFailed, resourcev2.ActivityDone
	group := func(state resourcev2.ActivityState, count uint32) resourcev2.ActivityGroup {
		var g resourcev2.ActivityGroup
		g.ID, g.State, g.Failed = "g", state, count
		return g
	}
	item := func(state resourcev2.ActivityState) resourcev2.ActivityItem {
		var i resourcev2.ActivityItem
		i.State = state
		return i
	}
	phase := func(state resourcev2.ActivityState) resourcev2.ActivityPhase {
		var p resourcev2.ActivityPhase
		p.State = state
		return p
	}
	for name, test := range map[string]struct {
		phases []resourcev2.ActivityPhase
		groups []resourcev2.ActivityGroup
		items  []resourcev2.ActivityItem
		want   int
	}{
		"items of a group that counts them":  {items: []resourcev2.ActivityItem{item(failed), item(failed), item(done)}, groups: []resourcev2.ActivityGroup{group(failed, 2)}, want: 2},
		"a group with items that were cut":   {items: []resourcev2.ActivityItem{item(failed)}, groups: []resourcev2.ActivityGroup{group(failed, 40)}, want: 40},
		"a group that failed without counts": {phases: []resourcev2.ActivityPhase{phase(failed)}, groups: []resourcev2.ActivityGroup{group(failed, 0), group(done, 0)}, want: 1},
		"only a phase":                       {phases: []resourcev2.ActivityPhase{phase(failed), phase(done)}, want: 1},
		"nothing":                            {items: []resourcev2.ActivityItem{item(done)}, want: 0},
	} {
		var run resourcev2.ActivityRun
		run.Phases, run.Groups, run.Items = test.phases, test.groups, test.items
		require.Equal(t, test.want, summaryOf(&run, 1).Failed, name)
	}
}

const (
	leakyURL    = "pull https://user:hunter2@registry.example/app failed"
	leakySecret = "hunter2"
)

func leakyRun() *resourcev2.ActivityRun {
	return &resourcev2.ActivityRun{
		Phases: []resourcev2.ActivityPhase{{ID: "pull", Title: leakyURL, State: resourcev2.ActivityRunning}},
		Groups: []resourcev2.ActivityGroup{{ID: "https://user:hunter2@a", Phase: "pull", Title: leakyURL, State: resourcev2.ActivityRunning, Message: leakyURL}},
		Log:    []string{leakyURL, "ok"},
		Items:  []resourcev2.ActivityItem{{ID: "https://user:hunter2@b", Group: "https://user:hunter2@a", State: resourcev2.ActivityFailed, Reason: "token=hunter2", Message: leakyURL}},
	}
}

// What a plugin writes can hold a credential. The host takes it out before a record, a file or a page has it.
func TestACredentialInTheTextOfAnActivityIsKeptNowhere(t *testing.T) {
	s, root := testService(t)
	var changes []Change
	watchActionBaseline(t, s, func(_ string, change Change) { changes = append(changes, change) })
	id := beginRunTask(t, s)
	leaky := resourcev2.ActivityPresentation{
		Title: leakyURL, Message: leakyURL, Details: "password=hunter2", Run: leakyRun(),
		Progress: &resourcev2.ActivityProgress{Kind: "indeterminate", Message: leakyURL},
		Metrics:  []resourcev2.ActivityMetric{{ID: "m", Label: "Source", Value: "https://user:hunter2@c"}},
	}
	_, err := s.ReportOwnedTask(checkpointOwner, sdk.ReportTaskRequest{ID: id, Presentation: leaky})
	require.NoError(t, err)
	_, err = s.publishMessage(checkpointOwner, sdk.Spec{Presentation: resourcev2.ActivityPresentation{Title: leakyURL}})
	require.NoError(t, err)
	detail, ok := s.Run(id)
	require.True(t, ok)
	require.Equal(t, detail.Run.Groups[0].ID, detail.Run.Items[0].Group, "an item keeps its group")
	s.writeRuns()
	require.NoError(t, s.Shutdown())
	for name, told := range map[string]any{"page": detail, "snapshot": s.Snapshot(), "changes": changes} {
		data, marshalErr := json.Marshal(told)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(data), leakySecret, name)
	}
	require.NotContains(t, stateFiles(t, root), leakySecret)
	require.Equal(t, leakyURL, leaky.Title, "the caller's text is its own")
}

// What an earlier host saved is cleaned when it is read, and the files with it.
func TestACredentialInTheSavedHistoryIsCleanedWhenItIsLoaded(t *testing.T) {
	s, root := testService(t)
	id := beginRunTask(t, s)
	s.mu.Lock()
	stored := s.state.Records[id]
	stored.Record.Presentation.Title = leakyURL
	stored.Record.Presentation.Message = strings.Repeat("token=hunter2 ", 290)
	stored.Record.Presentation.Details = "password=hunter2"
	s.state.Records[id] = stored
	s.tally = nil
	s.holdRunLocked(id, checkpointOwner, leakyRun())
	err := s.persistStateLocked()
	s.mu.Unlock()
	require.NoError(t, err)
	s.writeRuns()
	require.Contains(t, stateFiles(t, root), leakySecret)

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	require.Len(t, reopened.Snapshot().Records, 1)
	_, ok := reopened.Run(id)
	require.True(t, ok)
	reopened.writeRuns()
	require.NotContains(t, stateFiles(t, root), leakySecret)
	again, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, again.LoadFailure(), "a text that grew by its marker is still in its limit")
}

// One plugin's large runs leave the others their place in the file.
func TestAProducerThatFillsTheRunsFileLeavesTheOthersTheirs(t *testing.T) {
	s, root := testService(t)
	hold := func(id, owner string, run *resourcev2.ActivityRun) {
		bounded := resourcev2.BoundActivityRun(*run)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.state.Records[id] = storedRecord{Owner: owner, Record: sdk.Record{ID: id, Kind: "task", FinishedAt: "2026-01-01T00:00:00Z", Task: &sdk.Task{State: stateSucceeded}}}
		s.tally = nil
		s.holdRunLocked(id, owner, &bounded)
	}
	hold("small", "native:gamma", importRun("Duplicate"))
	for i := range 20 {
		hold("beta"+strconv.Itoa(i), "native:beta", largeRun())
	}
	const flood = 2 * maxRunsFileBytes / resourcev2.MaxActivityRunBytes
	for i := range flood {
		hold("alpha"+strconv.Itoa(i), checkpointOwner, largeRun())
	}
	s.writeRuns()
	saved, err := readRunsFile(root)
	require.NoError(t, err)
	counts := map[string]int{}
	for id := range saved.Runs {
		counts[strings.TrimRight(id, "0123456789")]++
	}
	require.Equal(t, 1, counts["small"])
	require.Equal(t, 20, counts["beta"], "less than its share, so all of it")
	require.Contains(t, saved.Runs, "alpha"+strconv.Itoa(flood-1), "the newest of the one that floods")
	require.Greater(t, counts["alpha"], 20, "what the others leave is its own")
}

// How the activity ended is said by its record. What was open in it then is kept as the producer left it, for the window to say.
func TestTheRunOfAnEndedActivityStaysAsItCame(t *testing.T) {
	parts := func() *resourcev2.ActivityRun {
		return &resourcev2.ActivityRun{
			Phases: []resourcev2.ActivityPhase{{ID: "a", Title: "Read", State: resourcev2.ActivityDone}, {ID: "b", Title: "Write", State: resourcev2.ActivityRunning}},
			Groups: []resourcev2.ActivityGroup{{ID: "g", Title: "G", State: resourcev2.ActivityWaiting}},
			Items:  []resourcev2.ActivityItem{{ID: "i", Title: "I", State: resourcev2.ActivityBlocked}},
		}
	}
	requireParts := func(s *Service, id string) {
		t.Helper()
		got, ok := s.Run(id)
		require.True(t, ok)
		require.Equal(t, []resourcev2.ActivityState{resourcev2.ActivityDone, resourcev2.ActivityRunning, resourcev2.ActivityWaiting, resourcev2.ActivityBlocked},
			[]resourcev2.ActivityState{got.Run.Phases[0].State, got.Run.Phases[1].State, got.Run.Groups[0].State, got.Run.Items[0].State})
	}
	s, root := testService(t)
	require.NoError(t, s.ActivateProducer(checkpointOwner))
	ended, lost := beginRunTask(t, s), beginRunTask(t, s)
	reportRun(t, s, ended, parts())
	reportRun(t, s, lost, parts())
	s.writeRuns()

	// The host that wrote the file did not shut down.
	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	requireParts(reopened, lost)

	_, err = s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: ended, State: stateFailed})
	require.NoError(t, err)
	requireParts(s, ended)
	require.NoError(t, s.retire(checkpointOwner))
	requireParts(s, lost)
}

func TestRunsAreLoadedOldestFirst(t *testing.T) {
	s, root := testService(t)
	var ids []string
	for i := range 12 {
		id := beginRunTask(t, s)
		reportRun(t, s, id, importRun(strconv.Itoa(i)))
		_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateSucceeded})
		require.NoError(t, err)
		ids = append(ids, id)
	}
	require.NoError(t, s.Shutdown())
	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	last := uint64(0)
	for _, id := range ids {
		got, ok := reopened.Run(id)
		require.True(t, ok)
		require.Greater(t, got.Revision, last)
		last = got.Revision
	}
}

// What is above the share of its source is forgotten, and its run with it.
func TestARecordThatWasForgottenHasNoRun(t *testing.T) {
	s, _ := testService(t)
	id := beginRunTask(t, s)
	reportRun(t, s, id, importRun("Duplicate"))
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateSucceeded})
	require.NoError(t, err)
	s.mu.Lock()
	for i := range 300 {
		big := s.state.Records[id]
		big.Record.ID = strings.Repeat("0", 29) + strconv.Itoa(100+i)
		s.state.Revision++
		big.Record.Revision = s.state.Revision
		big.Record.Presentation.Details = strings.Repeat("x", 65000)
		s.state.Records[big.Record.ID] = big
		s.tally = nil
	}
	s.mu.Unlock()
	_, err = s.publishMessage(checkpointOwner, taskSpec("told"))
	require.NoError(t, err)
	s.mu.Lock()
	_, kept := s.state.Records[id]
	s.mu.Unlock()
	require.False(t, kept, "the test needs a history above its share")
	_, ok := s.Run(id)
	require.False(t, ok)
}

// The runs have files of their own, by which their rows would come back.
func TestAClearThatCannotBeKeptClearsNothing(t *testing.T) {
	s, root := testService(t)
	s.followed = func(string) bool { return false }
	id := beginRunTask(t, s)
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	require.NoError(t, root.MkdirAll(clearedFile+"/x", 0o700))
	before := s.Snapshot()
	require.Error(t, s.ClearHistory())
	require.Equal(t, before, s.Snapshot())
	require.NoError(t, root.RemoveAll(clearedFile))
	require.NoError(t, s.ClearHistory())
	require.Empty(t, s.Snapshot().Records)
}
