package activity

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func alertRequest(key, details string) sdk.AlertRequest {
	spec := messageSpec(key, "error")
	spec.Presentation.Details = details
	return sdk.AlertRequest{Spec: spec, Key: key, ObservedAt: now()}
}

func holds(s *Service, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.state.Records[id]
	return ok
}

func reopen(t *testing.T, root *appstate.ScopedRoot) *Service {
	t.Helper()
	s, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, s.LoadFailure())
	return s
}

func TestTheFailedRunsOfOnePluginLeaveTheFailureOfAnother(t *testing.T) {
	const more = fullSources*unseenShare + 50
	for name, flood := range map[string]func(t *testing.T, s *Service){
		"runs": func(t *testing.T, s *Service) {
			t.Helper()
			fillHistory(s, "native:noisy", more, stateFailed, "")
			endedTask(t, s, "native:noisy", "one more", stateFailed)
		},
		"its own tasks": func(t *testing.T, s *Service) {
			t.Helper()
			fillHistory(s, "plugin:noisy:1", more, stateFailed, "")
			endedTask(t, s, "plugin:noisy:1", "one more", stateFailed)
		},
		"batches": func(t *testing.T, s *Service) {
			t.Helper()
			first := failedBatch(t, s, "native:noisy", maxActionBatchChildren, "")
			fillHistory(s, "native:noisy", more, stateFailed, "")
			last := failedBatch(t, s, "native:noisy", 3, "")
			members := map[string]int{}
			for _, record := range s.Snapshot().Records {
				members[record.ParentID]++
			}
			require.False(t, holds(s, first))
			require.Zero(t, members[first], "a batch goes as a whole")
			require.True(t, holds(s, last))
			require.Equal(t, 3, members[last])
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newActionBaselineService(t)
			s.Reporter("noisy", "1")
			unseen := endedTask(t, s, "native:alpha", "not seen", stateFailed)
			seen := endedTask(t, s, "native:alpha", "seen", stateFailed)
			done := endedTask(t, s, "native:alpha", "done", stateSucceeded)
			require.NoError(t, s.markRead([]string{seen}))
			flood(t, s)
			for _, id := range []string{unseen, seen, done} {
				require.True(t, holds(s, id))
			}
			require.LessOrEqual(t, len(s.Snapshot().Records), fullSources*unseenShare+2)
			require.Greater(t, len(s.Snapshot().Records), fullSources*unseenShare-maxActionBatchChildren)
		})
	}
}

// failedBatch is a batch whose members all failed. Each end has the details, and goes without where they do not fit.
func failedBatch(t *testing.T, s *Service, owner string, count int, details string) string {
	t.Helper()
	parent, members, err := s.BeginUserActionBatch(owner, taskSpec("batch"), batchSpecs()[:count], nil)
	require.NoError(t, err)
	for _, member := range append(members, parent) {
		presentation := taskSpec("ended").Presentation
		presentation.Details = details
		_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: member.ID, State: stateFailed, Presentation: &presentation})
		if err != nil {
			require.ErrorIs(t, err, ErrTaskPresentation)
			_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: member.ID, State: stateFailed})
			require.NoError(t, err, "the outcome is kept without its text")
		}
	}
	return parent.ID
}

// fillHistory adds runs that ended, as if they had been recorded before, and returns their IDs.
func fillHistory(s *Service, owner string, count int, state, details string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	template := persistedValidationFixture().Records[strings.Repeat("a", 32)]
	template.Owner = owner
	template.Record.Source.PluginID, _ = persistedOwnerPlugin(owner)
	template.Record.Task = &sdk.Task{State: state, Cancellation: cancellationUnsupported}
	ids := make([]string, 0, count)
	for i := range count {
		s.state.Revision++
		v := template
		v.Record.ID, v.Record.Revision = fmt.Sprintf("%032x", s.state.Revision), s.state.Revision
		v.Record.Presentation = taskSpec(strconv.Itoa(i)).Presentation
		v.Record.Presentation.Details = details
		s.state.Records[v.Record.ID] = v
		s.tally = nil
		ids = append(ids, v.Record.ID)
	}
	return ids
}

func TestWithRoomNothingUnseenGoes(t *testing.T) {
	const owner = "native:kubernetes"
	s, root := newActionBaselineService(t)
	mine := endedTask(t, s, owner, "Upgrade checkout", stateFailed)
	batch := failedBatch(t, s, owner, maxActionBatchChildren, "")
	unseen := append([]string{mine, batch}, fillHistory(s, owner, 600, stateFailed, "")...)
	unseen = append(unseen, fillHistory(s, owner, 20, stateFailed, strings.Repeat("x", 60_000))...)
	fillHistory(s, owner, 300, stateSucceeded, "")
	unseen = append(unseen, endedTask(t, s, owner, "last", stateFailed))
	for _, s := range []*Service{s, reopen(t, root)} {
		for _, id := range unseen {
			require.True(t, holds(s, id))
		}
		require.NotContains(t, titles(s.Snapshot()), "Older activity was removed")
	}
}

func TestTheRunsOfAnAgentGoBeforeThoseOfThePerson(t *testing.T) {
	s, _ := newActionBaselineService(t)
	const owner = "native:kubernetes"
	mine := endedTask(t, s, owner, "Upgrade checkout", stateFailed)
	agents := fillHistory(s, owner, fullSources*unseenShare, stateFailed, "")
	for _, id := range agents {
		v := s.state.Records[id]
		v.Actor = &storedActor{Kind: actorAgent, SessionID: "11111111-1111-4111-8111-111111111111"}
		s.state.Records[id] = v
		s.tally = nil
	}
	last := endedTask(t, s, owner, "also mine", stateFailed)
	require.True(t, holds(s, mine))
	require.True(t, holds(s, last))
	require.False(t, holds(s, agents[0]))
	require.False(t, holds(s, agents[1]))
	require.True(t, holds(s, agents[2]))
}

func TestInformationOfAnotherGoesBeforeAFailure(t *testing.T) {
	s, _ := newActionBaselineService(t)
	quiet := s.Reporter("quiet", "1")
	publish(t, quiet, "done", "info")
	publish(t, quiet, "careful", "warning")
	runs := fillHistory(s, "native:kubernetes", fullSources*unseenShare-2, stateFailed, "")
	endedTask(t, s, "native:kubernetes", "last", stateFailed)
	require.True(t, holds(s, runs[0]))
	require.NotContains(t, titles(s.Snapshot()), "done")
	require.Contains(t, titles(s.Snapshot()), "careful")
}

func TestReportsLeaveRoomForTheNextRun(t *testing.T) {
	s, _ := newActionBaselineService(t)
	const owner = "native:kubernetes"
	begin := func() string {
		began, err := s.BeginOwnedTask(owner, taskSpec("work"), nil)
		require.NoError(t, err)
		return began.ID
	}
	refused := 0
	for range 8 {
		text := taskSpec("work").Presentation
		text.Details = strings.Repeat("x", 60_000)
		_, err := s.ReportOwnedTask(owner, sdk.ReportTaskRequest{ID: begin(), Presentation: text})
		require.NoError(t, err)
	}
	// The rest that a large text does not fill is filled by smaller ones.
	for _, size := range []int{60_000, 6_000, 600, 60} {
		for range 10 {
			text := taskSpec("work").Presentation
			text.Details = strings.Repeat("x", size)
			if _, err := s.ReportOwnedTask(owner, sdk.ReportTaskRequest{ID: begin(), Presentation: text}); err != nil {
				require.ErrorIs(t, err, ErrTaskPresentation)
				refused++
			}
		}
	}
	require.Positive(t, refused)
}

func TestASourcePaysWithWhatWasSeenFirst(t *testing.T) {
	s, _ := newActionBaselineService(t)
	const owner = "native:alpha"
	seen := endedTask(t, s, owner, "seen", stateFailed)
	first := endedTask(t, s, owner, "first", stateFailed)
	require.NoError(t, s.markRead([]string{seen}))
	fillHistory(s, owner, historyLimit-1, stateSucceeded, "")
	endedTask(t, s, owner, "one more", stateSucceeded)
	require.Len(t, s.Snapshot().Records, historyLimit+1, "what nobody saw takes no room from the rest")
	require.NotContains(t, titles(s.Snapshot()), "0")
	require.True(t, holds(s, seen))
	require.True(t, holds(s, first))
}

// A stalled run goes on, so it is no history: nothing that ends pushes it out.
func TestAFloodLeavesAStalledRunAndItsEnd(t *testing.T) {
	s, _ := testService(t)
	require.NoError(t, s.ActivateProducer(checkpointOwner))
	id := beginRunTask(t, s)
	reportRun(t, s, id, &resourcev2.ActivityRun{Groups: []resourcev2.ActivityGroup{{ID: "g", Title: "G", State: resourcev2.ActivityBlocked, Reason: reasonStalled}}})
	fillHistory(s, checkpointOwner, 3*historyLimit, stateFailed, "")
	endedTask(t, s, checkpointOwner, "one more", stateFailed)
	require.True(t, holds(s, id))
	require.True(t, s.runs[id].summary.Stalled)

	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	fillHistory(s, checkpointOwner, 3*historyLimit, stateSucceeded, "")
	endedTask(t, s, checkpointOwner, "and one", stateSucceeded)
	require.True(t, holds(s, id))
}

// Nothing about how a run ends is read or cleared before it ended, whoever asks and however: a page can ask both ways.
func TestAnEndIsUnreadWhateverWasMarkedBefore(t *testing.T) {
	yes := true
	for name, mark := range map[string]func(*Service, string) error{
		"MarkRead": func(s *Service, id string) error { return s.markRead([]string{id}) },
		"SetPresentation": func(s *Service, id string) error {
			_, err := s.SetPresentation(sdk.SetPresentationRequest{ID: id, Read: &yes, ToastDismissed: &yes})
			return err
		},
	} {
		for _, end := range []string{"finish", "restart"} {
			t.Run(name+" "+end, func(t *testing.T) {
				s, root := newActionBaselineService(t)
				began, err := s.BeginOwnedTask("native:alpha", taskSpec("work"), nil)
				require.NoError(t, err)
				require.NoError(t, mark(s, began.ID))
				if end == "restart" {
					s = reopen(t, root)
				} else {
					_, err = s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: began.ID, State: stateFailed})
					require.NoError(t, err)
				}
				seen := titles(s.Snapshot())["work"].Visibility
				require.False(t, seen.Read || seen.ToastDismissed, "%+v", seen)

				require.NoError(t, mark(s, began.ID))
				require.True(t, titles(s.Snapshot())["work"].Visibility.Read, "it ended")
			})
		}
	}
}

// A member that ended later than its batch counts as one that outlived it, and none did when all were lost at once.
func TestWhatIsLostAtOnceEndsAtOneTime(t *testing.T) {
	for name, owner := range map[string]string{"the plugin stops": "native:alpha", "the host stops": ""} {
		t.Run(name, func(t *testing.T) {
			s, _ := newActionBaselineService(t)
			_, _, err := s.BeginUserActionBatch("native:alpha", taskSpec("batch"), batchSpecs()[:8], nil)
			require.NoError(t, err)
			require.NoError(t, s.retire(owner))
			ends := map[string]bool{}
			for _, r := range s.Snapshot().Records {
				require.Equal(t, stateUnknown, r.Task.State)
				ends[r.FinishedAt] = true
			}
			require.Len(t, ends, 1)
		})
	}
}

func TestWhatOnePluginHoldsOpenLeavesRoomForAnother(t *testing.T) {
	s, root := newActionBaselineService(t)
	unseen := endedTask(t, s, "native:alpha", "not seen", stateFailed)
	large := strings.Repeat("x", 60_000)
	refused := 0
	for plugin := range 5 {
		noisy := s.Reporter(fmt.Sprint("noisy", plugin), "1")
		for i := range 40 {
			if _, err := noisy.UpsertAlert(t.Context(), alertRequest(strconv.Itoa(i), large)); err != nil {
				require.ErrorIs(t, err, ErrLimit)
				refused++
				break
			}
			// Small as it begins, and large in its first report.
			spec := messageSpec("task", "")
			task, err := noisy.BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: spec})
			if err != nil {
				require.ErrorIs(t, err, ErrLimit)
				break
			}
			spec.Presentation.Details = large
			_, _ = noisy.ReportTask(t.Context(), sdk.ReportTaskRequest{ID: task.ID, Presentation: spec.Presentation})
		}
	}
	require.Positive(t, refused)
	require.True(t, holds(s, unseen))
	run := endedTask(t, s, "native:alpha", "next run", stateSucceeded)
	require.True(t, holds(s, run))
	_, err := s.Reporter("quiet", "1").UpsertAlert(t.Context(), alertRequest("one", ""))
	require.NoError(t, err)

	reopened := reopen(t, root)
	require.True(t, holds(reopened, unseen))
	endedTask(t, reopened, "native:alpha", "after the start", stateSucceeded)
}

// However full it is, how a run ended is recorded, with the text that was there.
func TestAFullShareStillTakesEveryOutcome(t *testing.T) {
	s, _ := newActionBaselineService(t)
	const owner = "native:alpha"
	large := strings.Repeat("x", 60_000)
	spec := taskSpec("work")
	spec.Presentation.Details = "x"
	var ids []string
	for range 25 {
		began, err := s.BeginOwnedTask(owner, spec, nil)
		require.NoError(t, err)
		ids = append(ids, began.ID)
	}
	grown := spec.Presentation
	grown.Details = large
	refused := ""
	for _, id := range ids {
		if _, err := s.ReportOwnedTask(owner, sdk.ReportTaskRequest{ID: id, Presentation: grown}); err != nil {
			require.ErrorIs(t, err, ErrTaskPresentation)
			refused = id
		}
	}
	require.NotEmpty(t, refused)
	for _, id := range ids {
		done, err := s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
		require.NoError(t, err)
		require.Equal(t, stateFailed, done.Task.State)
		require.NotEmpty(t, done.FinishedAt)
		if id == refused {
			require.Equal(t, "x", done.Presentation.Details)
		}
	}
}

func TestSmallOpenRecordsOfManyPluginsLeaveRoomForAnother(t *testing.T) {
	s, _ := newActionBaselineService(t)
	template := s.state
	template.Records = map[string]storedRecord{}
	for i := range MaxNonterminalActivities / 2 {
		id := fmt.Sprintf("%032x", i+1)
		plugin := fmt.Sprint("noisy", i/100) // Below the limit of one plugin.
		record := persistedValidationFixture().Records[strings.Repeat("a", 32)]
		record.Owner, record.Record.ID, record.Record.Revision = "plugin:"+plugin+":1", id, uint64(i+1)
		record.Record.Source.PluginID = plugin
		template.Records[id] = record
	}
	template.Revision = MaxNonterminalActivities
	s.state = template
	noisy := s.Reporter("noisy0", "1")
	_, err := noisy.BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: messageSpec("more", "")})
	require.ErrorIs(t, err, ErrLimit)
	require.ErrorIs(t, err, ErrHostLimit)
	_, err = s.Reporter("quiet", "1").BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: messageSpec("first", "")})
	require.NoError(t, err)
	_, _, err = s.BeginUserActionBatch("native:alpha", taskSpec("batch"), batchSpecs(), nil)
	require.NoError(t, err)
}

func batchSpecs() []sdk.Spec {
	children := make([]sdk.Spec, maxActionBatchChildren)
	for i := range children {
		children[i] = taskSpec("member")
	}
	return children
}

func TestAResolvedAlertThatFiresAgainIsAdmittedAgain(t *testing.T) {
	s, _ := newActionBaselineService(t)
	reporter := s.Reporter("alpha", "1")
	_, err := reporter.UpsertAlert(t.Context(), alertRequest("again", ""))
	require.NoError(t, err)
	_, err = reporter.ResolveAlert(t.Context(), sdk.ResolveAlertRequest{Key: "again", ObservedAt: now()})
	require.NoError(t, err)
	for i := range maxUnresolvedAlertsPerProducer {
		_, err = reporter.UpsertAlert(t.Context(), alertRequest(strconv.Itoa(i), ""))
		require.NoError(t, err)
	}
	_, err = reporter.UpsertAlert(t.Context(), alertRequest("again", ""))
	require.ErrorIs(t, err, ErrLimit)
}

// A history of any number is read. What goes that nobody saw is told, once.
func TestAHistoryOverTheLimitsIsTrimmedAtStart(t *testing.T) {
	_, root := newActionBaselineService(t)
	template := persistedValidationFixture().Records[strings.Repeat("a", 32)]
	state := diskState{Version: activityDiskVersion, Revision: 0, Records: map[string]storedRecord{}}
	add := func(owner, plugin string, change func(*sdk.Record)) string {
		state.Revision++
		v := template
		v.Owner, v.Record.ID, v.Record.Revision, v.Record.Source.PluginID = owner, fmt.Sprintf("%032x", state.Revision), state.Revision, plugin
		change(&v.Record)
		state.Records[v.Record.ID] = v
		return v.Record.ID
	}
	unseen := add("native:alpha", "alpha", func(r *sdk.Record) {
		r.Task, r.FinishedAt = &sdk.Task{State: stateFailed, Cancellation: cancellationUnsupported}, r.UpdatedAt
	})
	for i := range 3000 {
		plugin := fmt.Sprint("p", i%10)
		add("plugin:"+plugin+":1", plugin, func(r *sdk.Record) {
			if i%2 == 0 {
				r.Kind, r.Task, r.ObservedAt = kindAlert, nil, r.CreatedAt
				r.Alert = &sdk.Alert{Key: strconv.Itoa(i), State: stateFiring, Occurrences: 1}
			}
		})
	}
	data, err := json.Marshal(state)
	require.NoError(t, err)
	require.NoError(t, root.WriteFile(historyFile, data, 0o600))
	for range 2 {
		s := reopen(t, root)
		require.True(t, holds(s, unseen))
		snapshot := s.Snapshot()
		alerts, rows := 0, 0
		for _, record := range snapshot.Records {
			if record.Alert != nil {
				alerts++
			} else if record.Presentation.Title == "Older activity was removed" {
				rows++
				require.Equal(t, "860 activities that nobody had seen were not kept.", record.Presentation.Message)
			}
		}
		require.Equal(t, 5*maxUnresolvedAlertsPerProducer, alerts, "five plugins have alerts")
		require.Equal(t, 1, rows)
		endedTask(t, s, "native:beta", "next", stateSucceeded)
	}
}

func TestAnErrorAboveTheRateIsNewsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		noisy := s.Reporter("noisy", "1")
		for i := range 10 {
			publish(t, noisy, strconv.Itoa(i), "info")
		}
		read := func() {
			row := titles(s.Snapshot())["Too many messages"]
			dismissed := true
			_, err := s.SetPresentation(sdk.SetPresentationRequest{ID: row.ID, Read: &dismissed, ToastDismissed: &dismissed})
			require.NoError(t, err)
		}
		read()
		for _, title := range []string{"database gone", "disk gone"} {
			publish(t, noisy, title, "error")
			row := titles(readActionBaselineSnapshot(t, root))["Too many messages"]
			require.False(t, row.Visibility.Read)
			require.False(t, row.Visibility.ToastDismissed)
			require.Equal(t, title, row.Presentation.Details)
			read()
		}
		publish(t, noisy, "calm", "info")
		row := titles(s.Snapshot())["Too many messages"]
		require.True(t, row.Visibility.Read, "information is no news")
	})
}

func TestTheTimeOfTheDayChangesOnlyWhatIsShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newActionBaselineService(t)
		// As if the clock had been far ahead, and was set back.
		ahead := func() {
			for id, v := range s.state.Records {
				v.Record.CreatedAt, v.Record.UpdatedAt = "2999-01-01T00:00:00Z", "2999-01-01T00:00:00Z"
				s.state.Records[id] = v
				s.tally = nil
			}
		}
		reporter := s.Reporter("alpha", "1")
		first := publish(t, reporter, "same", "error")
		ahead()
		time.Sleep(3 * time.Hour)
		require.NotEqual(t, first.ID, publish(t, reporter, "same", "error").ID, "three hours are more than a minute")
		for i := range messageLimit {
			time.Sleep(calmly)
			publish(t, reporter, strconv.Itoa(i), "error")
			ahead()
		}
		time.Sleep(calmly)
		fresh := publish(t, reporter, "fresh", "error")
		time.Sleep(calmly)
		publish(t, reporter, "after it", "error")
		require.True(t, holds(s, fresh.ID))
		// As if the clock had run ahead a year.
		time.Sleep(365 * 24 * time.Hour)
		publish(t, reporter, "a year later", "info")
		require.True(t, holds(s, fresh.ID))
	})
}

func TestTheSameTextOfTheNextGenerationIsItsOwn(t *testing.T) {
	s, _ := newActionBaselineService(t)
	first := publish(t, s.Reporter("alpha", "1"), "no answer", "error")
	require.NoError(t, s.RetireProducer("alpha", "1"))
	require.Equal(t, first.ID, publish(t, s.Reporter("alpha", "2"), "no answer", "error").ID)
	require.Equal(t, "plugin:alpha:2", s.state.Records[first.ID].Owner)
	// Two texts that differ only in what is taken out of them are two.
	one := publish(t, s.Reporter("alpha", "2"), "password=one", "error")
	two := publish(t, s.Reporter("alpha", "2"), "password=two", "error")
	require.Equal(t, one.Presentation.Title, two.Presentation.Title)
	require.NotEqual(t, one.ID, two.ID)
}

func TestAMarkThatCannotBeKeptLeavesTheOthers(t *testing.T) {
	s, _ := newActionBaselineService(t)
	broken := endedTask(t, s, "native:alpha", "broken", stateFailed)
	fine := endedTask(t, s, "native:alpha", "fine", stateFailed)
	v := s.state.Records[broken]
	v.Record.Severity = ""
	s.state.Records[broken] = v
	s.tally = nil
	require.NoError(t, s.markRead([]string{broken, fine}))
	require.True(t, s.state.Records[fine].Record.Visibility.Read)
}

// noDisk takes every write and keeps none.
type noDisk struct{ *appstate.ScopedRoot }

func (d noDisk) OpenFile(string, int, os.FileMode) (*os.File, error) {
	return d.ScopedRoot.OpenFile("flood.tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, privateFileMode)
}
func (noDisk) Rename(string, string) error { return nil }
func (noDisk) Remove(string) error         { return nil }

// The suite has a short flood. A long one is run by hand, with other numbers here.
const floodSeeds, floodSteps = 1, 30

// flood is a random mix of kinds, sizes and sources.
type flood struct {
	*rand.Rand
	t      *testing.T
	s      *Service
	open   map[string][]string // The tasks of each owner.
	serial int
}

func (f *flood) text(title string) sdk.Spec {
	f.serial++
	spec := messageSpec(fmt.Sprint(title, " ", f.serial), []string{"info", "warning", "error"}[f.IntN(3)])
	spec.Presentation.Details = strings.Repeat("x", []int{0, 100, 10_000, 60_000}[f.IntN(4)])
	return spec
}

// step lets one source do one thing, and returns its owner. What is refused is refused to the one that asked.
func (f *flood) step() string {
	plugin := fmt.Sprint("noisy", f.IntN(1+f.IntN(4)))
	own, host := "plugin:"+plugin+":1", "native:"+plugin
	reporter := f.s.Reporter(plugin, "1")
	owner := own
	if f.IntN(2) == 0 {
		owner = host
	}
	var err error
	switch f.IntN(9) {
	case 0:
		owner = own
		_, err = reporter.PublishMessage(f.t.Context(), f.text("message"))
	case 1:
		owner = own
		req := alertRequest(strconv.Itoa(f.IntN(200)), strings.Repeat("x", f.IntN(60_000)))
		_, err = reporter.UpsertAlert(f.t.Context(), req)
	case 2:
		owner = own
		_, _ = reporter.ResolveAlert(f.t.Context(), sdk.ResolveAlertRequest{Key: strconv.Itoa(f.IntN(200)), ObservedAt: now()})
	case 3:
		owner = host
		var parent sdk.Record
		var members []sdk.Record
		parent, members, err = f.s.BeginUserActionBatch(host, taskSpec("batch"), batchSpecs()[:1+f.IntN(12)], nil)
		if err == nil {
			for _, member := range append(members, parent) {
				_, finishErr := f.s.FinishOwnedTask(host, sdk.FinishTaskRequest{ID: member.ID, State: []string{stateFailed, stateSucceeded}[f.IntN(2)]})
				require.NoError(f.t, finishErr)
			}
		}
	case 4:
		if ids := f.open[owner]; len(ids) > 0 {
			presentation := f.text("progress").Presentation
			_, err = f.s.ReportOwnedTask(owner, sdk.ReportTaskRequest{ID: ids[f.IntN(len(ids))], Presentation: presentation})
		}
	case 5:
		if ids := f.open[owner]; len(ids) > 0 {
			presentation := f.text("end").Presentation
			_, err = f.s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: ids[0], State: stateFailed, Presentation: &presentation})
			require.NoError(f.t, err)
			f.open[owner] = ids[1:]
		}
	case 6:
		// A run that begins and fails at once, as one in a loop does.
		spec := f.text("run")
		spec.Source = &sdk.Source{PluginID: plugin}
		var began sdk.Record
		if began, err = f.s.BeginOwnedTask(owner, spec, nil); err == nil {
			_, err = f.s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: began.ID, State: stateFailed})
			require.NoError(f.t, err)
		}
	default:
		spec := f.text("task")
		spec.Source = &sdk.Source{PluginID: plugin}
		var began sdk.Record
		if began, err = f.s.BeginOwnedTask(owner, spec, nil); err == nil {
			f.open[owner] = append(f.open[owner], began.ID)
		}
	}
	if err != nil {
		require.ErrorIs(f.t, err, ErrLimit)
	}
	return owner
}

func (f *flood) unseen() map[string]unit {
	held := map[string]unit{}
	for _, u := range f.s.historyLocked("", func(v *storedRecord) bool { return eligible(v.Record) }) {
		if u.unseen() {
			held[u.id] = *u
		}
	}
	return held
}

// checkedStep returns how many went that nobody saw. But for information, they are of a source that had more than its share, when there was no room for all.
func (f *flood) checkedStep() int {
	before := f.unseen()
	f.step()
	requireTallied(f.t, f.s)
	requireNothingGoes(f.t, f.s)
	all := maps.Clone(before)
	maps.Copy(all, f.unseen())
	var total amount
	held, messages := map[string]amount{}, map[string]int{}
	for _, u := range all {
		held[u.source] = held[u.source].add(u.amount)
		total = total.add(u.amount)
		if u.message {
			messages[u.source]++
		}
	}
	share, room := amount{unseenShare, unseenShareWeight}, amount{fullSources * unseenShare, fullSources * unseenShareWeight}
	forgotten := 0
	for id, u := range before {
		if holds(f.s, id) || u.message && messages[u.source] > messageLimit {
			continue
		}
		forgotten++
		require.False(f.t, total.fits(room), "there was room")
		if u.rank == goesInformation {
			continue
		}
		require.False(f.t, held[u.source].fits(share), "it was within its share")
	}
	return forgotten
}

func TestAFloodOfAnythingKeepsThePromise(t *testing.T) {
	for seed := range uint64(floodSeeds) {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { floodAll(t, seed) })
		})
	}
}

func floodAll(t *testing.T, seed uint64) {
	t.Helper()
	s, root := newActionBaselineService(t)
	f := &flood{Rand: rand.New(rand.NewPCG(seed, 0)), t: t, s: s, open: map[string][]string{}, serial: 0}
	s.root = noDisk{root}
	var mine []string
	for i := range 4 {
		// There is no room left.
		fillHistory(s, fmt.Sprint("native:noisy", i), fullSources*unseenShare/4, stateFailed, "")
	}
	forgotten := 0
	for i := range floodSteps {
		time.Sleep(time.Duration(f.IntN(int(20 * time.Second))))
		forgotten += f.checkedStep()
		if i%20 == 0 {
			mine = append(mine, endedTask(t, s, "native:alpha", "mine", stateFailed))
			publish(t, s.Reporter("quiet", "1"), strconv.Itoa(i), "error")
			_, _, err := s.BeginUserActionBatch(fmt.Sprint("native:person", i/20), taskSpec("batch"), batchSpecs()[:5], nil)
			require.NoError(t, err)
		}
		for _, id := range mine {
			require.True(t, holds(s, id))
		}
	}
	require.Positive(t, forgotten, "it was no flood")
	s.root = root
	endedTask(t, s, "native:alpha", "written", stateSucceeded)
	info, err := root.Stat(historyFile)
	require.NoError(t, err)
	require.LessOrEqual(t, info.Size(), int64(maxActivityFileBytes))
	reopened := reopen(t, root)
	for _, id := range mine {
		require.True(t, holds(reopened, id))
	}
	require.NoError(t, s.Shutdown())
}

// With as many sources as have a full share, each with the heaviest that it may tell, nobody loses anything to another.
func TestTheHeaviestOfEverySourceFits(t *testing.T) {
	s, _ := newActionBaselineService(t)
	large := strings.Repeat("x", 60_000)
	var all []string
	for i := range fullSources - 1 {
		all = append(all, fillHistory(s, fmt.Sprint("native:p", i), 7, stateFailed, large)...)
	}
	parent := failedBatch(t, s, "native:batch", 10, large)
	for _, id := range append(all, parent) {
		require.True(t, holds(s, id))
	}
	s.mu.Lock()
	require.NoError(t, s.fitUnitsLocked(unseenShareWeight, new(s.state.Records[parent])))
	s.mu.Unlock()
	require.Len(t, s.Snapshot().Records, len(all)+11)
}

// Whatever nobody saw, the last 500 runs that somebody saw stay, whoever ran them.
func TestTheLastRunsThatWereSeenStay(t *testing.T) {
	for name, size := range map[string]struct{ unseen, details, seen int }{
		"many":  {unseen: unseenShare, details: 0, seen: 0},
		"heavy": {unseen: 7, details: 60_000, seen: 2_000},
	} {
		t.Run(name, func(t *testing.T) {
			s, root := newActionBaselineService(t)
			var unseen []string
			for i := range fullSources {
				unseen = append(unseen, fillHistory(s, fmt.Sprint("native:p", i), size.unseen, stateFailed, strings.Repeat("x", size.details))...)
			}
			seen := strings.Repeat("x", size.seen)
			fillHistory(s, "native:quiet", 600, stateSucceeded, seen)
			last := fillHistory(s, "native:busy", seenRuns-1, stateSucceeded, seen)
			last = append(last, endedTask(t, s, "native:busy", "the last", stateSucceeded))
			for _, s := range []*Service{s, reopen(t, root)} {
				for _, id := range append(unseen, last...) {
					require.True(t, holds(s, id))
				}
			}
		})
	}
}

func TestOnlyAMessageThatWasSeenHasAnAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newActionBaselineService(t)
		reporter := s.Reporter("alpha", "1")
		other := s.Reporter("beta", "1")
		unseen := []string{publish(t, reporter, "bad", "error").ID, publish(t, reporter, "told", "info").ID, endedTask(t, s, "native:alpha", "run", stateFailed)}
		run := endedTask(t, s, "native:alpha", "seen run", stateFailed)
		seen := publish(t, reporter, "seen", "error").ID
		require.NoError(t, s.markRead([]string{seen, run}))

		time.Sleep(seenAge)
		publish(t, other, "a week later", "info")
		require.True(t, holds(s, seen))
		time.Sleep(time.Second)
		publish(t, other, "and a second", "info")
		require.False(t, holds(s, seen))

		// The clock runs 30 days ahead, and is set back.
		time.Sleep(30 * 24 * time.Hour)
		ahead := publish(t, reporter, "told ahead", "info").ID
		readAhead := publish(t, reporter, "read ahead", "info").ID
		require.NoError(t, s.markRead([]string{readAhead}))
		for id, v := range s.state.Records {
			at := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
			v.Record.CreatedAt, v.Record.UpdatedAt = at, at
			s.state.Records[id] = v
			s.tally = nil
		}
		publish(t, other, "after it was set back", "info")
		for _, id := range append(unseen, run, ahead, readAhead) {
			require.True(t, holds(s, id))
		}
	})
}
