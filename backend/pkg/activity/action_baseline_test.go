package activity

import (
	"bytes"
	"fmt"
	"io/fs"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	actionBaselineOwner          = "native:action-baseline"
	actionBaselineFile           = "activity-history.json"
	actionBaselineReports        = 16
	actionBaselineConcurrentRuns = 4
)

type actionBaselineRun struct {
	id      string
	reports []sdk.ReportTaskRequest
}

func newActionBaselineService(tb testing.TB) (*Service, *appstate.ScopedRoot) {
	tb.Helper()
	state, stateErr := appstate.New(appstate.WithRoot(tb.TempDir()))
	if stateErr != nil {
		tb.Fatal(stateErr)
	}
	tb.Cleanup(func() {
		if err := state.Close(); err != nil {
			tb.Error(err)
		}
	})
	root := state.RootDir()
	s, err := NewService(root, nil)
	if err != nil {
		tb.Fatal(err)
	}
	return s, root
}

func startActionBaselineRuns(tb testing.TB, s *Service, count int) []actionBaselineRun {
	tb.Helper()
	runs := make([]actionBaselineRun, count)
	for i := range runs {
		presentation := resourcev2.ActivityPresentation{Title: "Restart", Message: fmt.Sprintf("Synthetic target %d", i)}
		r, err := s.BeginOwnedTask(actionBaselineOwner, sdk.Spec{Presentation: presentation}, nil)
		if err != nil {
			tb.Fatal(err)
		}
		run := actionBaselineRun{id: r.ID, reports: make([]sdk.ReportTaskRequest, actionBaselineReports)}
		for step := range run.reports {
			p := presentation
			p.Progress = &resourcev2.ActivityProgress{
				Kind: "steps", Label: "Steps", Current: strconv.Itoa(step + 1), Total: strconv.Itoa(actionBaselineReports),
			}
			// Native action progress arrives in producer order, without an ObservedAt timestamp.
			run.reports[step] = sdk.ReportTaskRequest{ID: run.id, State: "running", Presentation: p}
		}
		runs[i] = run
	}
	return runs
}

type actionTaskReport func(string, sdk.ReportTaskRequest) (sdk.Record, error)

func reportActionBaselineRun(reportTask actionTaskReport, run actionBaselineRun) error {
	for _, report := range run.reports {
		if _, err := reportTask(actionBaselineOwner, report); err != nil {
			return err
		}
	}
	return nil
}

func reportActionBaselineBurst(reportTask actionTaskReport, runs []actionBaselineRun) error {
	if len(runs) == 1 {
		return reportActionBaselineRun(reportTask, runs[0])
	}
	var group sync.WaitGroup
	var first sync.Once
	var burstErr error
	start := make(chan struct{})
	for _, run := range runs {
		group.Go(func() {
			<-start
			if err := reportActionBaselineRun(reportTask, run); err != nil {
				first.Do(func() { burstErr = err })
			}
		})
	}
	close(start)
	group.Wait()
	return burstErr
}

func watchActionBaseline(tb testing.TB, s *Service, emit func(string, Change)) {
	tb.Helper()
	s.emit = emit
	sub, subscribeErr := s.Subscribe("action-baseline-view")
	if subscribeErr != nil {
		tb.Fatal(subscribeErr)
	}
	if _, err := s.Attach("action-baseline-view", sub.ID); err != nil {
		tb.Fatal(err)
	}
}

// Observe successful replacements after the real filesystem rename. Multiple
// writes before a single publication, or with no publication, still count.
type actionBaselineCommitStore struct {
	*appstate.ScopedRoot
	replaced func()
}

func (r *actionBaselineCommitStore) Rename(from, to string) error {
	if err := r.ScopedRoot.Rename(from, to); err != nil {
		return err
	}
	if to == actionBaselineFile {
		r.replaced()
	}
	return nil
}

type actionBaselineCommits struct {
	last    fs.FileInfo
	commits int
	bytes   int64
}

func countActionBaselineCommits(tb testing.TB, s *Service, root *appstate.ScopedRoot, run func() error) actionBaselineCommits {
	tb.Helper()
	var physical actionBaselineCommits
	var statErr error
	store := &actionBaselineCommitStore{ScopedRoot: root, replaced: func() {
		physical.commits++
		if statErr == nil {
			physical.last, statErr = root.Stat(actionBaselineFile)
			if statErr == nil {
				physical.bytes += physical.last.Size()
			}
		}
	}}
	s.mu.Lock()
	original := s.root
	s.root = store
	s.mu.Unlock()
	err := run()
	s.mu.Lock()
	s.root = original
	s.mu.Unlock()
	if err != nil {
		tb.Fatal(err)
	}
	if physical.last == nil && statErr == nil {
		physical.last, statErr = root.Stat(actionBaselineFile)
	}
	if statErr != nil {
		tb.Fatal(statErr)
	}
	return physical
}

func BenchmarkActionBaselineProgressPersistence(b *testing.B) {
	for _, count := range []int{1, actionBaselineConcurrentRuns} {
		b.Run(fmt.Sprintf("runs=%d", count), func(b *testing.B) {
			s, root := newActionBaselineService(b)
			runs := startActionBaselineRuns(b, s, count)
			emit := func(string, Change) {}
			watchActionBaseline(b, s, emit)
			report := s.ReportOwnedTask
			if err := reportActionBaselineBurst(report, runs); err != nil {
				b.Fatal(err)
			}

			// Count one warm burst separately so stat calls do not affect timings.
			progress := countActionBaselineCommits(b, s, root, func() error {
				return reportActionBaselineBurst(report, runs)
			})

			b.ReportAllocs()
			for b.Loop() {
				if err := reportActionBaselineBurst(report, runs); err != nil {
					b.Fatal(err)
				}
			}
			finish, shutdown := measureActionBaselineTermination(b, s, root, report, runs[0].id)

			b.ReportMetric(float64(count*actionBaselineReports), "reports/burst")
			b.ReportMetric(float64(progress.commits), "file-commits/burst")
			b.ReportMetric(float64(progress.bytes), "commit-B/burst")
			b.ReportMetric(float64(progress.last.Size()), "state-B")
			b.ReportMetric(float64(finish.commits), "file-commits/finish")
			b.ReportMetric(float64(shutdown.commits), "file-commits/shutdown")
			b.ReportMetric(float64(count), "runs/shutdown")
		})
	}
}

type actionProgressBenchmarkTimer struct {
	fire func()
}

func (t *actionProgressBenchmarkTimer) Stop() bool {
	running := t.fire != nil
	t.fire = nil
	return running
}

type actionProgressBenchmarkClock struct {
	timers []*actionProgressBenchmarkTimer
}

func (c *actionProgressBenchmarkClock) afterFunc(_ time.Duration, fire func()) actionProgressTimer {
	timer := &actionProgressBenchmarkTimer{fire: fire}
	c.timers = append(c.timers, timer)
	return timer
}

func (c *actionProgressBenchmarkClock) advanceWindow() {
	for _, timer := range c.timers {
		if fire := timer.fire; fire != nil {
			timer.fire = nil
			fire()
		}
	}
	clear(c.timers)
	c.timers = c.timers[:0]
}

func BenchmarkActivityProgressPersist(b *testing.B) {
	for _, count := range []int{1, actionBaselineConcurrentRuns} {
		b.Run(fmt.Sprintf("runs=%d", count), func(b *testing.B) {
			s, root := newActionBaselineService(b)
			runs := startActionBaselineRuns(b, s, count)
			clock := actionProgressBenchmarkClock{timers: make([]*actionProgressBenchmarkTimer, 0, count)}
			s.afterActionProgress = clock.afterFunc
			watchActionBaseline(b, s, func(string, Change) {})
			var flushErr error
			s.SetActionProgressErrorHandler(func(_, _ string, err error) { flushErr = err })
			report := s.ReportActionProgress
			burst := func() error {
				if err := reportActionBaselineBurst(report, runs); err != nil {
					return err
				}
				// Deliver one window of actual callbacks without including
				// the intentional wait in persistence measurements.
				clock.advanceWindow()
				return flushErr
			}
			if err := burst(); err != nil {
				b.Fatal(err)
			}
			progress := countActionBaselineCommits(b, s, root, burst)

			b.ReportAllocs()
			for b.Loop() {
				if err := burst(); err != nil {
					b.Fatal(err)
				}
			}
			// Retain one pending report per run to measure terminal folding.
			if err := reportActionBaselineBurst(report, runs); err != nil {
				b.Fatal(err)
			}
			finish, shutdown := measureActionBaselineTermination(b, s, root, report, runs[0].id)

			b.ReportMetric(float64(count*actionBaselineReports), "reports/burst")
			b.ReportMetric(float64(progress.commits), "file-commits/burst")
			b.ReportMetric(float64(progress.commits)/float64(count), "file-commits/run/window")
			b.ReportMetric(float64(progress.bytes), "commit-B/burst")
			b.ReportMetric(float64(progress.last.Size()), "state-B")
			b.ReportMetric(float64(finish.commits), "file-commits/finish")
			b.ReportMetric(float64(shutdown.commits), "file-commits/shutdown")
			b.ReportMetric(float64(count), "runs/shutdown")
		})
	}
}

func measureActionBaselineTermination(b *testing.B, s *Service, root *appstate.ScopedRoot, reportTask actionTaskReport, finishedID string) (actionBaselineCommits, actionBaselineCommits) {
	b.Helper()
	finish := countActionBaselineCommits(b, s, root, func() error {
		_, err := s.FinishOwnedTask(actionBaselineOwner, sdk.FinishTaskRequest{ID: finishedID, State: "succeeded"})
		return err
	})
	// Restore the active run count for shutdown, including the single-run case.
	replacement := startActionBaselineRuns(b, s, 1)
	if err := reportActionBaselineRun(reportTask, replacement[0]); err != nil {
		b.Fatal(err)
	}
	shutdown := countActionBaselineCommits(b, s, root, s.Shutdown)
	for _, record := range readActionBaselineSnapshot(b, root).Records {
		if record.ID != finishedID && (record.Task == nil || record.Task.State != "unknown" ||
			record.Task.UnknownReason != "observation-lost" || record.FinishedAt == "") {
			b.Fatalf("shutdown did not record observation loss: %+v", record)
		}
	}
	return finish, shutdown
}

func readActionBaselineSnapshot(t testing.TB, root *appstate.ScopedRoot) Snapshot {
	t.Helper()
	// Unlike NewService, reading the file does not rewrite active observations.
	reader := Service{root: root}
	if _, _, err := reader.load(); err != nil {
		t.Fatal(err)
	}
	return reader.snapshotLocked(invocation.Principal{})
}

func actionBaselineRecord(t *testing.T, snapshot Snapshot, id string) sdk.Record {
	t.Helper()
	for _, r := range snapshot.Records {
		if r.ID == id {
			return r.Record
		}
	}
	t.Fatalf("activity %s missing at revision %d", id, snapshot.Revision)
	return sdk.Record{}
}

func assertActionBaselineProgress(t *testing.T, run actionBaselineRun, record sdk.Record) {
	t.Helper()
	want := run.reports[len(run.reports)-1].Presentation
	// What it said last is no news of a run that was lost.
	if why := record.Presentation.Message; why == HostStopped || why == PluginStopped {
		want.Message, want.Details = why, "Last message: "+want.Message
	}
	if !reflect.DeepEqual(record.Presentation, want) {
		t.Fatalf("activity %s lost its final progress: got %+v (%+v), want %+v (%+v)",
			run.id, record.Presentation, record.Presentation.Progress, want, want.Progress)
	}
}

func watchDurableActionBaseline(t *testing.T, s *Service, root *appstate.ScopedRoot, count int) func(sdk.Record) {
	t.Helper()
	var mu sync.Mutex
	var publishErr error
	delivered := make(map[string]sdk.Record, count)
	watchActionBaseline(t, s, func(_ string, change Change) {
		mu.Lock()
		defer mu.Unlock()
		if publishErr != nil {
			return
		}
		reader := Service{root: root}
		if _, _, err := reader.load(); err != nil {
			publishErr = err
			return
		}
		if reader.state.Revision < change.Revision {
			publishErr = fmt.Errorf("published revision %d before durable commit (disk revision %d)", change.Revision, reader.state.Revision)
			return
		}
		for _, r := range change.Records {
			disk, ok := reader.state.Records[r.ID]
			if !ok || !reflect.DeepEqual(reader.viewRecordLocked(disk, invocation.Principal{}, asReply), r) {
				publishErr = fmt.Errorf("published activity differs from disk at revision %d: got %+v, want %+v", change.Revision, r, disk.Record)
				return
			}
			delivered[r.ID] = r.Record
		}
	})
	return func(want sdk.Record) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if publishErr != nil {
			t.Fatal(publishErr)
		}
		if got, ok := delivered[want.ID]; !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("subscriber did not receive durable outcome for %s: got %+v, want %+v", want.ID, got, want)
		}
	}
}

func TestActionBaselineProgressDurability(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		runs := startActionBaselineRuns(t, s, actionBaselineConcurrentRuns)
		assertPublished := watchDurableActionBaseline(t, s, root, len(runs))
		var commits, previous int
		s.root = &actionBaselineCommitStore{ScopedRoot: root, replaced: func() { commits++ }}
		assertCommits := func(stage string, want int, run func() error) {
			t.Helper()
			if err := run(); err != nil {
				t.Fatalf("%s: %v", stage, err)
			}
			s.mu.Lock()
			total := commits
			s.mu.Unlock()
			if got := total - previous; got != want {
				t.Fatalf("%s replaced %s %d times, want %d", stage, actionBaselineFile, got, want)
			}
			previous = total
		}
		report := func() error { return reportActionBaselineBurst(s.ReportActionProgress, runs) }

		assertCommits("first 249 ms", 0, func() error {
			if err := report(); err != nil {
				return err
			}
			advanceActionTimers(249 * time.Millisecond)
			return nil
		})
		assertCommits("250 ms flush", len(runs), func() error {
			advanceActionTimers(time.Millisecond)
			return nil
		})

		running := readActionBaselineSnapshot(t, root)
		for _, run := range runs {
			r := actionBaselineRecord(t, running, run.id)
			if r.Task == nil || r.Task.State != "running" {
				t.Fatalf("progress did not persist running activity %s: %+v", run.id, r.Task)
			}
			assertActionBaselineProgress(t, run, r)
			assertPublished(r)
			// The terminal commit must fold in new progress, not the prior window.
			run.reports[len(run.reports)-1].Presentation.Message = "Final progress before termination"
		}
		assertCommits("queue progress for the next window", 0, report)

		var finished sdk.Record
		assertCommits("finish with pending progress", 1, func() error {
			var err error
			finished, err = s.FinishOwnedTask(actionBaselineOwner, sdk.FinishTaskRequest{ID: runs[0].id, State: "succeeded"})
			return err
		})
		if finished.Task == nil || finished.Task.State != "succeeded" {
			t.Fatalf("finish returned the wrong outcome: %+v", finished.Task)
		}
		assertActionBaselineProgress(t, runs[0], finished)
		if onDisk := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), finished.ID); !reflect.DeepEqual(onDisk, finished) {
			t.Fatalf("finish returned before persisting terminal activity: got %+v, want %+v", onDisk, finished)
		}
		assertPublished(finished)

		assertCommits("shutdown with pending progress", len(runs)-1, s.Shutdown)
		assertCommits("after shutdown", 0, func() error {
			advanceActionTimers(500 * time.Millisecond)
			return nil
		})

		stopped := s.Snapshot()
		for _, run := range runs[1:] {
			r := actionBaselineRecord(t, stopped, run.id)
			if r.Task == nil || r.Task.State != "unknown" || r.Task.UnknownReason != "observation-lost" || r.FinishedAt == "" {
				t.Fatalf("shutdown claimed an outcome for live activity %s: %+v", run.id, r.Task)
			}
			assertActionBaselineProgress(t, run, r)
			assertPublished(r)
		}
		if r := actionBaselineRecord(t, stopped, finished.ID); !reflect.DeepEqual(r, finished) {
			t.Fatalf("shutdown changed finished activity: got %+v, want %+v", r, finished)
		}
		assertActionBaselineReopened(t, root, stopped, len(runs))
	})
}

func assertActionBaselineReopened(t *testing.T, root *appstate.ScopedRoot, stopped Snapshot, count int) {
	t.Helper()
	reopened, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure := reopened.LoadFailure(); failure != nil {
		t.Fatalf("restart could not read durable history: %v", failure.Cause)
	}
	disk := reopened.Snapshot()
	if disk.Revision != stopped.Revision || len(disk.Records) != count {
		t.Fatalf("restart lost durable history: got revision %d with %d records, want revision %d with %d records",
			disk.Revision, len(disk.Records), stopped.Revision, count)
	}
	for _, want := range stopped.Records {
		if got := actionBaselineRecord(t, disk, want.ID); !reflect.DeepEqual(got, want.Record) {
			t.Fatalf("restart lost durable outcome or progress: got %+v, want %+v", got, want)
		}
	}
}

func TestActionBaselineShutdownRollback(t *testing.T) {
	s, root := newActionBaselineService(t)
	runs := startActionBaselineRuns(t, s, 1)
	if err := reportActionBaselineBurst(s.ReportOwnedTask, runs); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	var published bool
	watchActionBaseline(t, s, func(string, Change) { published = true })
	data, readErr := root.ReadFile(actionBaselineFile)
	if readErr != nil {
		t.Fatal(readErr)
	}

	// Preserve the last commit. A directory at the destination rejects the
	// rename after the real temp file has been opened, written and synced.
	const backup = "activities-before-shutdown.json"
	if err := root.Rename(actionBaselineFile, backup); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll(actionBaselineFile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(); err == nil {
		t.Fatal("shutdown accepted an obstructed commit destination")
	}
	if after := s.Snapshot(); published || !reflect.DeepEqual(after, before) {
		t.Fatalf("failed shutdown leaked an update (published %t): got %+v, want %+v", published, after, before)
	}
	if err := root.Remove(actionBaselineFile); err != nil {
		t.Fatal(err)
	}
	if err := root.Rename(backup, actionBaselineFile); err != nil {
		t.Fatal(err)
	}
	if restored, err := root.ReadFile(actionBaselineFile); err != nil {
		t.Fatal(err)
	} else if !bytes.Equal(restored, data) {
		t.Fatal("failed shutdown modified the last durable commit")
	}

	if err := s.Shutdown(); err != nil {
		t.Fatalf("shutdown could not retry after the destination was restored: %v", err)
	}
	after := readActionBaselineSnapshot(t, root)
	r := actionBaselineRecord(t, after, runs[0].id)
	if !published || after.Revision <= before.Revision || r.Task == nil || r.Task.State != "unknown" ||
		r.Task.UnknownReason != "observation-lost" || r.FinishedAt == "" || r.Presentation.Message != HostStopped {
		t.Fatalf("retry did not commit and publish the lost observation: %+v", after)
	}
	assertActionBaselineProgress(t, runs[0], r)
}
