package activity

import (
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func queueActionProgress(t *testing.T, s *Service, req sdk.ReportTaskRequest) sdk.Record {
	t.Helper()
	r, err := s.ReportActionProgress(actionBaselineOwner, req)
	return mustRecord(t, r, err)
}

func currentActionProgress(t *testing.T, s *Service, id string) sdk.Record {
	t.Helper()
	r, err := s.CurrentOwnedTask(actionBaselineOwner, id)
	return mustRecord(t, r, err)
}

func advanceActionTimers(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func TestActionProgressTrailingNewestPerRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		runs := startActionBaselineRuns(t, s, 2)
		first, second := runs[0], runs[1]
		assertPublished := watchDurableActionBaseline(t, s, root, len(runs))
		before := s.Snapshot()
		queued := queueActionProgress(t, s, first.reports[0])
		if durable := actionBaselineRecord(t, before, first.id); !reflect.DeepEqual(queued, durable) {
			t.Fatalf("queued report returned non-durable state: got %+v, want %+v", queued, durable)
		}
		queued.Task.State = "failed"

		advanceActionTimers(100 * time.Millisecond)
		queueActionProgress(t, s, first.reports[1])
		queueActionProgress(t, s, second.reports[0])
		advanceActionTimers(149 * time.Millisecond)
		if disk := readActionBaselineSnapshot(t, root); !reflect.DeepEqual(disk, before) {
			t.Fatalf("progress changed disk before 250 ms: got %+v, want %+v", disk, before)
		}
		if snap := s.Snapshot(); !reflect.DeepEqual(snap, before) {
			t.Fatalf("snapshot exposed pending progress: got %+v, want %+v", snap, before)
		}

		advanceActionTimers(time.Millisecond)
		got := currentActionProgress(t, s, first.id)
		if got.Revision != before.Revision+1 || got.Task.State != "running" ||
			!reflect.DeepEqual(got.Presentation, first.reports[1].Presentation) {
			t.Fatalf("first timer did not publish newest queued progress: %+v", got)
		}
		assertPublished(got)
		queueActionProgress(t, s, first.reports[2])

		advanceActionTimers(100 * time.Millisecond)
		got = currentActionProgress(t, s, second.id)
		if got.Revision != before.Revision+2 || !reflect.DeepEqual(got.Presentation, second.reports[0].Presentation) {
			t.Fatalf("second run did not keep its own window: %+v", got)
		}
		assertPublished(got)
		advanceActionTimers(149 * time.Millisecond)
		if revision := s.Snapshot().Revision; revision != before.Revision+2 {
			t.Fatalf("first run committed twice within 250 ms: revision %d", revision)
		}
		advanceActionTimers(time.Millisecond)
		got = currentActionProgress(t, s, first.id)
		if got.Revision != before.Revision+3 || !reflect.DeepEqual(got.Presentation, first.reports[2].Presentation) {
			t.Fatalf("next progress window did not commit: %+v", got)
		}
		if disk := readActionBaselineSnapshot(t, root); disk.Revision != got.Revision-1 {
			t.Fatalf("progress in the same state was written at once: disk revision %d", disk.Revision)
		}
	})
}

func TestActionProgressPreservesFreshnessAndIndependentEdits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		cancelled := 0
		began, beginErr := s.BeginOwnedTask(actionBaselineOwner, taskSpec("work"), func() error { cancelled++; return nil })
		mustRecord(t, began, beginErr)
		const observed = "2026-01-01T00:00:05Z"
		const stale = "2026-01-01T00:00:04Z"
		progress := &resourcev2.ActivityProgress{Kind: "steps", Label: "Steps", Current: "4", Total: "5"}
		report := sdk.ReportTaskRequest{ID: began.ID, ObservedAt: observed, Presentation: resourcev2.ActivityPresentation{Title: "work", Progress: progress}}
		queueActionProgress(t, s, report)
		// An untimed update should not erase the freshest timestamp.
		report.ObservedAt = ""
		progress.Current = "5"
		queueActionProgress(t, s, report)
		progress.Current = "1"
		report.ObservedAt = stale
		queueActionProgress(t, s, report)
		if _, err := s.ReportActionProgress("native:other", report); err == nil {
			t.Fatal("wrong owner could publish progress")
		}
		forged := report
		forged.ObservedAt = ""
		forged.Presentation = resourcev2.ActivityPresentation{}
		if _, err := s.ReportActionProgress(actionBaselineOwner, forged); !errors.Is(err, ErrTaskPresentation) {
			t.Fatalf("invalid presentation was not rejected: %v", err)
		}

		read := true
		if _, err := s.SetPresentation(sdk.SetPresentationRequest{ID: began.ID, Read: &read}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RequestCancellation(began.ID); err != nil {
			t.Fatal(err)
		}
		advanceActionTimers(250 * time.Millisecond)
		got := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), began.ID)
		if got.Presentation.Progress == nil || got.Presentation.Progress.Current != "5" || got.ObservedAt != observed ||
			!got.Visibility.Read || got.Task.Cancellation != "requested" || cancelled != 1 {
			t.Fatalf("queued progress lost freshness or independent edits: %+v", got)
		}

		report.ObservedAt = "2026-01-01T00:00:06Z"
		queueActionProgress(t, s, report)
		explicit := sdk.ReportTaskRequest{ID: began.ID, State: "paused", Presentation: resourcev2.ActivityPresentation{Title: "explicit"}}
		immediate, err := s.ReportOwnedTask(actionBaselineOwner, explicit)
		mustRecord(t, immediate, err)
		disk := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), began.ID)
		if !reflect.DeepEqual(immediate, disk) || disk.Task.State != "paused" || disk.Presentation.Title != "explicit" || disk.ObservedAt != report.ObservedAt {
			t.Fatalf("explicit report did not durably supersede pending progress: %+v", disk)
		}
		advanceActionTimers(250 * time.Millisecond)
		if current := currentActionProgress(t, s, began.ID); !reflect.DeepEqual(current, disk) {
			t.Fatalf("old timer regressed explicit report: got %+v, want %+v", current, disk)
		}
	})
}

func TestActionProgressDoesNotDeferProducerReports(t *testing.T) {
	s, root := newActionBaselineService(t)
	ctx := t.Context()
	reporter := s.Reporter("alpha", "progress")
	began, beginErr := reporter.BeginTask(ctx, sdk.BeginTaskRequest{Spec: taskSpec("producer")})
	mustRecord(t, began, beginErr)
	req := sdk.ReportTaskRequest{ID: began.ID, Presentation: resourcev2.ActivityPresentation{Title: "explicit"}}
	if _, err := s.ReportActionProgress("plugin:alpha:progress", req); err == nil {
		t.Fatal("plugin-owned task entered the native coalescer")
	}
	got, err := reporter.ReportTask(ctx, req)
	mustRecord(t, got, err)
	if disk := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), began.ID); !reflect.DeepEqual(disk, got) || disk.Revision != began.Revision+1 {
		t.Fatalf("producer report did not commit immediately: got %+v, want %+v", disk, got)
	}
}

func TestActionProgressFlushesWithTerminalObservation(t *testing.T) {
	for _, tt := range []struct {
		name, outcome string
		end           func(*Service, string) error
	}{
		{"finish", "succeeded", func(s *Service, id string) error {
			_, err := s.FinishOwnedTask(actionBaselineOwner, sdk.FinishTaskRequest{ID: id, State: "succeeded"})
			return err
		}},
		{"lost", "unknown", func(s *Service, id string) error {
			_, err := s.FinishOwnedTask(actionBaselineOwner, sdk.FinishTaskRequest{ID: id, State: "unknown"})
			return err
		}},
		{"retire", "unknown", func(s *Service, _ string) error { return s.retire(actionBaselineOwner) }},
		{"shutdown", "unknown", func(s *Service, _ string) error { return s.Shutdown() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, root := newActionBaselineService(t)
				run := startActionBaselineRuns(t, s, 1)[0]
				assertPublished := watchDurableActionBaseline(t, s, root, 1)
				before := s.Snapshot().Revision
				if err := reportActionBaselineRun(s.ReportActionProgress, run); err != nil {
					t.Fatal(err)
				}
				if err := tt.end(s, run.id); err != nil {
					t.Fatal(err)
				}
				disk := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), run.id)
				assertTerminalActionProgress(t, run, disk, before+1, tt.outcome)
				assertPublished(disk)
				if _, err := s.ReportActionProgress(actionBaselineOwner, run.reports[0]); err == nil {
					t.Fatal("terminal observation accepted late progress")
				}
				advanceActionTimers(250 * time.Millisecond)
				if current := currentActionProgress(t, s, run.id); !reflect.DeepEqual(current, disk) {
					t.Fatalf("late timer changed terminal record: got %+v, want %+v", current, disk)
				}
			})
		})
	}
}

func assertTerminalActionProgress(t *testing.T, run actionBaselineRun, record sdk.Record, revision uint64, outcome string) {
	t.Helper()
	if record.Revision != revision || record.Task == nil || record.Task.State != outcome || record.FinishedAt == "" ||
		(outcome == "unknown" && record.Task.UnknownReason != "observation-lost") {
		t.Fatalf("terminal state and progress were not committed together: %+v", record)
	}
	assertActionBaselineProgress(t, run, record)
}

func obstructActionProgressStore(t *testing.T, root *appstate.ScopedRoot) func() {
	t.Helper()
	const backup = "activities-before-progress.json"
	if err := root.Rename(actionBaselineFile, backup); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll(actionBaselineFile, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := root.Remove(actionBaselineFile); err != nil {
			t.Fatal(err)
		}
		if err := root.Rename(backup, actionBaselineFile); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActionProgressWriteFailureKeepsPendingWithoutTimerRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		runs := startActionBaselineRuns(t, s, 2)
		assertPublished := watchDurableActionBaseline(t, s, root, len(runs))
		before := s.Snapshot()
		type failure struct {
			record sdk.Record
			err    error
		}
		failures := make(chan failure, 8)
		s.SetActionProgressErrorHandler(func(owner, id string, err error) {
			r, lookupErr := s.CurrentOwnedTask(owner, id)
			failures <- failure{record: r, err: errors.Join(err, lookupErr)}
		})
		for _, run := range runs {
			queueActionProgress(t, s, run.reports[0])
		}
		restore := obstructActionProgressStore(t, root)
		advanceActionTimers(250 * time.Millisecond)
		if len(failures) != len(runs) || !reflect.DeepEqual(s.Snapshot(), before) {
			t.Fatalf("failed writes did not roll back and notify once per run: failures=%d", len(failures))
		}
		for range runs {
			f := <-failures
			if f.record.ID == "" || f.err == nil || f.record.Task.State != "starting" {
				t.Fatalf("bad write failure notification: %+v", f)
			}
		}
		advanceActionTimers(time.Second)
		if len(failures) != 0 {
			t.Fatal("idle runs retried failed writes in the background")
		}
		restore()

		queueActionProgress(t, s, runs[0].reports[1])
		finished, err := s.FinishOwnedTask(actionBaselineOwner, sdk.FinishTaskRequest{ID: runs[1].id, State: "succeeded"})
		mustRecord(t, finished, err)
		if !reflect.DeepEqual(finished.Presentation, runs[1].reports[0].Presentation) {
			t.Fatalf("terminal commit lost its failed pending progress: %+v", finished)
		}
		assertPublished(finished)
		advanceActionTimers(250 * time.Millisecond)
		got := currentActionProgress(t, s, runs[0].id)
		if got.Revision != before.Revision+2 || !reflect.DeepEqual(got.Presentation, runs[0].reports[1].Presentation) {
			t.Fatalf("new report did not re-arm a failed window: %+v", got)
		}
		assertPublished(got)
	})
}

func TestActionProgressFailedTerminalKeepsPendingAndStopsTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		run := startActionBaselineRuns(t, s, 1)[0]
		before := s.Snapshot()
		assertPublished := watchDurableActionBaseline(t, s, root, 1)
		if err := reportActionBaselineRun(s.ReportActionProgress, run); err != nil {
			t.Fatal(err)
		}
		restore := obstructActionProgressStore(t, root)
		presentation := resourcev2.ActivityPresentation{Title: "valid"}
		finish := sdk.FinishTaskRequest{ID: run.id, State: "succeeded", Presentation: &presentation}
		if _, err := s.FinishOwnedTask(actionBaselineOwner, finish); err == nil || errors.Is(err, ErrTaskPresentation) {
			t.Fatalf("finish did not surface an I/O error: %v", err)
		}
		restore()

		advanceActionTimers(250 * time.Millisecond)
		if disk := readActionBaselineSnapshot(t, root); !reflect.DeepEqual(disk, before) {
			t.Fatalf("timer published running progress after terminal write failed: %+v", disk)
		}
		finish.Presentation = nil
		done, err := s.FinishOwnedTask(actionBaselineOwner, finish)
		mustRecord(t, done, err)
		assertTerminalActionProgress(t, run, done, before.Revision+1, "succeeded")
		assertPublished(done)
	})
}

func TestActionProgressFailedShutdownKeepsPendingAndStopsTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		runs := startActionBaselineRuns(t, s, 2)
		before := s.Snapshot()
		assertPublished := watchDurableActionBaseline(t, s, root, len(runs))
		var lateFailure atomic.Bool
		s.SetActionProgressErrorHandler(func(_, _ string, _ error) { lateFailure.Store(true) })
		if err := reportActionBaselineBurst(s.ReportActionProgress, runs); err != nil {
			t.Fatal(err)
		}
		restore := obstructActionProgressStore(t, root)
		if err := s.Shutdown(); err == nil {
			t.Fatal("shutdown accepted a failing durable store")
		}
		advanceActionTimers(500 * time.Millisecond)
		if lateFailure.Load() || !reflect.DeepEqual(s.Snapshot(), before) {
			t.Fatal("failed shutdown leaked a state change or left progress timers running")
		}
		if _, err := s.ReportActionProgress(actionBaselineOwner, runs[0].reports[0]); err == nil {
			t.Fatal("late progress re-armed a timer after shutdown began")
		}
		restore()
		if err := s.Shutdown(); err != nil {
			t.Fatal(err)
		}
		disk := readActionBaselineSnapshot(t, root)
		if disk.Revision != before.Revision+uint64(len(runs)) {
			t.Fatalf("retry did not commit one terminal update per run: %+v", disk)
		}
		for _, run := range runs {
			r := actionBaselineRecord(t, disk, run.id)
			if r.Task.State != "unknown" || r.Task.UnknownReason != "observation-lost" {
				t.Fatalf("retry did not record lost observation: %+v", r)
			}
			assertActionBaselineProgress(t, run, r)
			assertPublished(r)
		}
	})
}

func TestActionProgressReplayBudgetDoesNotBlockTerminalCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const owner = "native:alpha"
		s, root := newActionBaselineService(t)
		began, beginErr := s.BeginOwnedTask(owner, taskSpec("durable"), nil)
		mustRecord(t, began, beginErr)
		assertPublished := watchDurableActionBaseline(t, s, root, 1)
		input := resourcev2.Value{Kind: "null"}
		for range 28 {
			input = resourcev2.Value{Kind: "list", List: []resourcev2.Value{input}}
		}
		tooDeep := actionIntentPresentation(input)
		if _, err := s.ReportActionProgress(owner, sdk.ReportTaskRequest{ID: began.ID, Presentation: tooDeep}); err != nil {
			t.Fatalf("fixture did not pass presentation admission: %v", err)
		}
		var omitted error
		s.SetActionProgressErrorHandler(func(gotOwner, id string, err error) {
			if gotOwner != owner || id != began.ID {
				t.Errorf("omitted progress notification names wrong run: %s/%s", gotOwner, id)
			}
			omitted = err
		})
		finish := sdk.FinishTaskRequest{ID: began.ID, State: "succeeded", Presentation: &tooDeep}
		if _, err := s.FinishOwnedTask(owner, finish); !errors.Is(err, ErrTaskPresentation) || !errors.Is(err, errStorageLimit) {
			t.Fatalf("explicit terminal presentation exceeded replay budget without validation error: %v", err)
		}
		finish.Presentation = nil
		done, err := s.FinishOwnedTask(owner, finish)
		mustRecord(t, done, err)
		if done.Task.State != "succeeded" || done.Revision != began.Revision+1 ||
			!reflect.DeepEqual(done.Presentation, began.Presentation) || !errors.Is(omitted, errStorageLimit) {
			t.Fatalf("unfittable progress blocked terminal commit or was silently dropped: %+v, progress error %v", done, omitted)
		}
		assertPublished(done)
		advanceActionTimers(250 * time.Millisecond)
		if disk := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), began.ID); !reflect.DeepEqual(disk, done) {
			t.Fatalf("unfittable progress changed terminal record: %+v", disk)
		}
	})
}
