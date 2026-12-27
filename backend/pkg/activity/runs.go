package activity

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// runsFile is beside the history and not in it: a host from before runs refuses a history with a member it does not know.
	runsFile         = "activity-runs.json"
	runsFileVersion  = 1
	privateFileMode  = 0o600
	maxRunsFileBytes = 4 << 20
	// maxHeldRunBytes bounds the runs in memory, as JSON. It holds the largest runs of a producer with every active task it may have, twice.
	maxHeldRunBytes = 16 << 20
)

// RunSummary says in a record that there is a run to read, and what a list shows of it.
type RunSummary struct {
	// Revision changes with every new run of the record, also over a restart of the host.
	Revision uint64 `json:"revision"`
	// Phase is the title of the phase the work is in.
	Phase string `json:"phase,omitempty"`
	// Failed counts what failed so far: the items, or the groups or phases where no item says it.
	Failed int `json:"failed,omitempty"`
	// Blocked says that a part of the run waits for something that does not come by itself.
	Blocked bool `json:"blocked,omitempty"`
	// Stalled says that a part of the run is held up and may go on by itself: see [Stalled].
	Stalled bool `json:"stalled,omitempty"`
	// Unknown says that a part of the run got no answer.
	Unknown bool `json:"unknown,omitempty"`
}

// RunDetail is a run as the page of one activity reads it. Run is nil when the activity has none.
type RunDetail struct {
	Revision uint64                  `json:"revision"`
	Run      *resourcev2.ActivityRun `json:"run,omitempty"`
}

// heldRun is never changed once it is held, so that it is read and written outside the lock.
type heldRun struct {
	run     *resourcev2.ActivityRun
	summary RunSummary
	size    int
}

type savedRuns struct {
	Version uint32                             `json:"version"`
	Runs    map[string]*resourcev2.ActivityRun `json:"runs"`
}

// takeRunLocked moves the run of a presentation out of it: it is in no record, so that nothing that reads records can tell it to an
// agent, a file or another window. The caller has bounded and validated it. A presentation without one leaves the run of the activity as it is.
func (s *Service) takeRunLocked(id, owner string, presentation *resourcev2.ActivityPresentation) {
	if presentation.Run == nil {
		return
	}
	run := redactRun(presentation.Run)
	presentation.Run = nil
	if s.runLogs[id].ended {
		run = new(*run)
		run.Log = nil
	}
	s.holdRunLocked(id, owner, run)
	s.armRunsLocked()
}

func (s *Service) holdRunLocked(id, owner string, run *resourcev2.ActivityRun) {
	data, err := json.Marshal(run)
	if err != nil {
		return // The presentation was validated, which encodes it.
	}
	// A run that goes on and is stalled no more changes no record that says so.
	if was := s.runs[id].summary.Stalled; was && s.troubleChanged != nil && !Stalled(run) {
		s.troubleChanged()
	}
	s.dropRunLocked(id)
	if s.runBytes+len(data) > maxHeldRunBytes {
		s.evictRunsLocked(owner, maxHeldRunBytes-len(data))
	}
	if s.runBytes+len(data) > maxHeldRunBytes {
		return
	}
	s.runRevision++
	s.runBytes += len(data)
	s.runs[id] = heldRun{run: run, summary: summaryOf(run, s.runRevision), size: len(data)}
}

// reasonStalled is the reason of a blocked part that nothing in particular holds, such as a rollout past its deadline. What waits for
// something that has a name says that instead.
const reasonStalled = "Stalled"

// reasonPaused is the reason of a part that a person has paused.
const reasonPaused = "Paused"

// Stalled says whether a producer calls a part of its run stalled.
func Stalled(run *resourcev2.ActivityRun) bool {
	return hasPart(run, func(state resourcev2.ActivityState, reason string) bool {
		return state == resourcev2.ActivityBlocked && reason == reasonStalled
	})
}

// Held says whether a run may stand still for as long as nobody does anything: a part of it is stalled or paused.
func Held(run *resourcev2.ActivityRun) bool {
	return Stalled(run) || hasPart(run, func(state resourcev2.ActivityState, reason string) bool {
		return (state == resourcev2.ActivityWaiting || state == resourcev2.ActivityBlocked) && reason == reasonPaused
	})
}

func hasPart(run *resourcev2.ActivityRun, is func(resourcev2.ActivityState, string) bool) bool {
	return run != nil &&
		(slices.ContainsFunc(run.Phases, func(v resourcev2.ActivityPhase) bool { return is(v.State, v.Reason) }) ||
			slices.ContainsFunc(run.Groups, func(v resourcev2.ActivityGroup) bool { return is(v.State, v.Reason) }) ||
			slices.ContainsFunc(run.Items, func(v resourcev2.ActivityItem) bool { return is(v.State, v.Reason) }))
}

func summaryOf(run *resourcev2.ActivityRun, revision uint64) RunSummary {
	summary := RunSummary{Revision: revision, Phase: "", Failed: 0, Blocked: false, Stalled: Stalled(run), Unknown: false}
	// The phase that has the work now comes before one that failed: a rollback runs after the upgrade failed.
	now := slices.IndexFunc(run.Phases, func(v resourcev2.ActivityPhase) bool {
		return v.State == resourcev2.ActivityRunning || v.State == resourcev2.ActivityBlocked
	})
	if now < 0 {
		now = slices.IndexFunc(run.Phases, func(v resourcev2.ActivityPhase) bool {
			return v.State == resourcev2.ActivityFailed || v.State == resourcev2.ActivityUnknown
		})
	}
	if now >= 0 {
		summary.Phase = run.Phases[now].Title
	}

	phases, groups, members, items := 0, 0, 0, 0
	count := func(state resourcev2.ActivityState, failed *int) {
		if state == resourcev2.ActivityFailed {
			*failed++
		}
		summary.Blocked = summary.Blocked || state == resourcev2.ActivityBlocked
		summary.Unknown = summary.Unknown || state == resourcev2.ActivityUnknown
	}
	for _, phase := range run.Phases {
		count(phase.State, &phases)
	}
	for _, group := range run.Groups {
		count(group.State, &groups)
		members += int(group.Failed)
	}
	for _, item := range run.Items {
		count(item.State, &items)
	}
	// A group also counts the items that the run left out, so the larger of the two is their number.
	summary.Failed = cmp.Or(max(items, members), groups, phases)
	return summary
}

// evictRunsLocked drops runs of ended activities, the producer's own first and the oldest of them first, until room bytes hold the rest.
func (s *Service) evictRunsLocked(owner string, room int) {
	type candidate struct {
		id       string
		foreign  int
		revision uint64
	}
	var ended []candidate
	for id, held := range s.runs {
		stored := s.state.Records[id]
		if active(stored.Record) {
			continue
		}
		foreign := 0
		if producer(stored.Owner) != producer(owner) {
			foreign = 1
		}
		ended = append(ended, candidate{id: id, foreign: foreign, revision: held.summary.Revision})
	}
	slices.SortFunc(ended, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.foreign, b.foreign), cmp.Compare(a.revision, b.revision))
	})
	for _, v := range ended {
		if s.runBytes <= room {
			return
		}
		s.dropRunLocked(v.id)
	}
}

func (s *Service) dropRunLocked(id string) {
	if held, ok := s.runs[id]; ok {
		s.runBytes -= held.size
		delete(s.runs, id)
	}
}

// dropRunsLocked forgets the runs of removed records, in memory and at once on the disk.
func (s *Service) dropRunsLocked(removed []string) {
	before := len(s.runs)
	for _, id := range removed {
		s.dropRunLocked(id)
		delete(s.runLogs, id)
		delete(s.runNotices, id)
		delete(s.leaves, id)
		delete(s.answered, id)
		delete(s.repeats, id)
		delete(s.refusals, id)
		delete(s.objects, id)
		s.dropPageLocked(id)
	}
	if len(s.runs) != before || s.newPages {
		s.armRunsLocked()
	}
}

func (s *Service) runSummaryLocked(id string) *RunSummary {
	held, ok := s.runs[id]
	if !ok {
		return nil
	}
	return new(held.summary)
}

// Run is the run of an activity for a person's screen, with the text and the log lines of its producer. No agent, file or log is given it.
func (s *Service) Run(id string) (RunDetail, bool) {
	s.mu.Lock()
	held, ok := s.runs[id]
	s.mu.Unlock()
	if !ok {
		return RunDetail{Revision: 0, Run: nil}, false
	}
	// A copy, since the caller may keep and change what it is given.
	return RunDetail{Revision: held.summary.Revision, Run: new(resourcev2.BoundActivityRun(*held.run))}, true
}

// ReadRun answers the run of one activity to the window that asks, and to no other: a change event can be heard by more than one.
func (f *FrontendService) ReadRun(ctx context.Context, id string) (RunDetail, error) {
	if _, err := f.caller(ctx); err != nil {
		return RunDetail{Revision: 0, Run: nil}, err
	}
	detail, _ := f.Service.Run(id)
	return detail, nil
}

// armRunsLocked writes the runs within a checkpoint interval, however many change in it.
func (s *Service) armRunsLocked() {
	if s.runsTimer != nil || s.stopping {
		return
	}
	s.runsTimer = time.AfterFunc(checkpointInterval, s.writeRuns)
}

// writeRuns writes the runs without their logs, as many as fit: see fittingRuns.
func (s *Service) writeRuns() {
	s.runsWrite.Lock()
	defer s.runsWrite.Unlock()
	s.writePages()
	s.mu.Lock()
	if s.runsTimer != nil {
		s.runsTimer.Stop()
		s.runsTimer = nil
	}
	held := maps.Clone(s.runs)
	queues := map[string][]savedRun{}
	for id, v := range held {
		stored := s.state.Records[id]
		by := producer(stored.Owner)
		queues[by] = append(queues[by], savedRun{id: id, heldRun: v, open: active(stored.Record)})
	}
	root := s.root
	s.mu.Unlock()

	if err := writeRunsFile(root, queues); err != nil {
		slog.Warn("Activity runs could not be written; they will be tried again", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		s.mu.Lock()
		s.armRunsLocked()
		s.mu.Unlock()
	}
}

// savedRun is a run that waits for its place in the file.
type savedRun struct {
	heldRun

	id   string
	open bool
}

// fittingRuns chooses what the file has room for. The next place goes to the producer that has the least in the file, so one with many
// large runs takes only what the others leave. A producer's open runs come before its ended ones, and the newest first.
func fittingRuns(queues map[string][]savedRun, room int) []savedRun {
	const memberBytes = 40 // The ID of the record and its punctuation.
	type share struct {
		waiting []savedRun
		by      string
		used    int
	}
	shares := make([]share, 0, len(queues))
	for by, waiting := range queues {
		slices.SortFunc(waiting, func(a, b savedRun) int {
			if a.open != b.open {
				if a.open {
					return -1
				}
				return 1
			}
			return cmp.Compare(b.summary.Revision, a.summary.Revision)
		})
		shares = append(shares, share{waiting: waiting, by: by, used: 0})
	}
	var chosen []savedRun
	for len(shares) != 0 {
		least := slices.MinFunc(shares, func(a, b share) int {
			return cmp.Or(cmp.Compare(a.used, b.used), cmp.Compare(a.by, b.by))
		})
		at := slices.IndexFunc(shares, func(v share) bool { return v.by == least.by })
		next := least.waiting[0]
		if size := next.size + memberBytes; size <= room {
			room -= size
			shares[at].used += size
			chosen = append(chosen, next)
		}
		if shares[at].waiting = least.waiting[1:]; len(shares[at].waiting) == 0 {
			shares = slices.Delete(shares, at, at+1)
		}
	}
	return chosen
}

func writeRunsFile(root activityStore, queues map[string][]savedRun) error {
	if len(queues) == 0 {
		if err := root.Remove(runsFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	const envelope = 1024
	saved := savedRuns{Version: runsFileVersion, Runs: map[string]*resourcev2.ActivityRun{}}
	for _, v := range fittingRuns(queues, maxRunsFileBytes-envelope) {
		kept := *v.run
		kept.Log = nil
		saved.Runs[v.id] = &kept
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	return replaceFile(root, runsFile, data)
}

// loadRuns reads the runs of the records there are, the oldest record first, so that a revision still tells their age. A file that cannot be read costs the runs and nothing else.
func (s *Service) loadRuns() {
	saved, err := readRunsFile(s.root)
	if err != nil {
		slog.Warn("Activity runs could not be read", telemetryutil.LogKeyErrorType, telemetryutil.ErrorType(err))
		s.armRunsLocked() // The next write replaces it.
		return
	}
	order := make([]activityTimeOrder, 0, len(saved.Runs))
	for id, run := range saved.Runs {
		if stored, ok := s.state.Records[id]; ok && run != nil {
			order = append(order, orderedActivityTime(id, stored.Record.UpdatedAt, stored.Record.Revision))
		}
	}
	sortActivityTimes(order)
	for _, at := range order {
		id, run, stored := at.id, saved.Runs[at.id], s.state.Records[at.id]
		run.Log = nil
		read := resourcev2.ActivityPresentation{
			Title: "run", Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil, Run: run,
		}.WithReceivedRun().Run
		if read == nil {
			continue
		}
		clean := redactRun(read)
		if clean != read {
			s.armRunsLocked() // The file still has what was taken out.
		}
		s.holdRunLocked(id, stored.Owner, clean)
	}
	if len(s.runs) != len(saved.Runs) {
		s.armRunsLocked()
	}
}

func readRunsFile(root activityStore) (savedRuns, error) {
	var saved savedRuns
	file, err := root.OpenFile(runsFile, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRunsFileBytes+1))
	if err != nil {
		return saved, err
	}
	if len(data) > maxRunsFileBytes {
		return saved, errors.New("activity runs exceed the storage limit")
	}
	if err = json.Unmarshal(data, &saved); err != nil {
		return savedRuns{Version: 0, Runs: nil}, err
	}
	if saved.Version != runsFileVersion {
		return savedRuns{Version: 0, Runs: nil}, fmt.Errorf("unsupported activity runs version %d", saved.Version)
	}
	return saved, nil
}
