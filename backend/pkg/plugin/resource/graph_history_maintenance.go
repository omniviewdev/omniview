package resource

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The service looks after the size of the history it reads, and the ingest never does: it holds the settings that say how
// long the history is kept and how large it may grow, and a loop that deletes what is over either, a step at a time and
// never one step straight after another. Compacting the files is not part of the loop. It needs up to twice the disk the
// file uses and holds writers off while it runs, so it is done only when a person asks for it.

const (
	// graphHistoryFirstLook is how long after the host starts the loop first looks at the history, so that the work of
	// starting is done by then.
	graphHistoryFirstLook = time.Minute
	// graphHistoryLookEvery is how often the loop looks at the history.
	graphHistoryLookEvery = 10 * time.Minute
	// graphHistoryPauseLeast is the shortest wait between two steps of one deletion, and graphHistoryPauseFactor how many
	// times as long as the step took a step is followed by a wait, whichever is longer: the more a step costs, the more the
	// writers of the history are given back.
	graphHistoryPauseLeast  = time.Second
	graphHistoryPauseFactor = 3
	// graphHistoryTrimShare is the share of what is recorded that is deleted, oldest first, in one pass over the size limit:
	// the whole of it divided by this number. Another pass follows the next time the loop looks, if there is still too much.
	graphHistoryTrimShare = 8
	// graphHistoryKeepAtLeast is the history the size limit never deletes.
	graphHistoryKeepAtLeast = time.Hour
	// graphHistoryDay is the length of a day of retention.
	graphHistoryDay = 24 * time.Hour
	// graphHistoryCompactTimeout bounds one compaction, which grows with the size of the file.
	graphHistoryCompactTimeout = 30 * time.Minute
	// graphHistoryActivityOwner owns the activities of the history in the host's activity list.
	graphHistoryActivityOwner = "native:graph-history"
	// graphHistoryTaskSucceeded and graphHistoryTaskFailed are the states that end an activity.
	graphHistoryTaskSucceeded = "succeeded"
	graphHistoryTaskFailed    = "failed"
)

// graphHistoryClock is the time the service reads and waits on, so that a test can step it.
type graphHistoryClock interface {
	Now() time.Time
	After(delay time.Duration) <-chan time.Time
}

type graphHistorySystemClock struct{}

func (graphHistorySystemClock) Now() time.Time                             { return time.Now() }
func (graphHistorySystemClock) After(delay time.Duration) <-chan time.Time { return time.After(delay) }

// GraphHistoryActivity reports work of the history that takes long to the host's activity list. The service has none
// when nothing is told.
type GraphHistoryActivity interface {
	// Begin starts an activity of the title, and returns what ends it: true when the work was done.
	Begin(title string) func(succeeded bool)
}

type graphHistoryActivity struct{ service *hostactivity.Service }

// NewGraphHistoryActivity reports the long work of the history to the activity list of the host.
func NewGraphHistoryActivity(service *hostactivity.Service) GraphHistoryActivity {
	return graphHistoryActivity{service: service}
}

func (a graphHistoryActivity) Begin(title string) func(bool) {
	record, err := a.service.BeginOwnedTask(graphHistoryActivityOwner, sdkactivity.Spec{
		Presentation: resourcev2.ActivityPresentation{
			Title: title, Message: "", Details: "", Progress: &resourcev2.ActivityProgress{Kind: "indeterminate", Message: "", Current: "", Total: "", Unit: "", Label: ""},
			Metrics: nil, Actions: nil,
		},
		Source: nil, Severity: "", ParentID: "",
	}, nil)
	if err != nil {
		// The work goes on without a line in the list.
		return func(bool) {}
	}
	return func(succeeded bool) {
		state := graphHistoryTaskFailed
		if succeeded {
			state = graphHistoryTaskSucceeded
		}
		_, _ = a.service.FinishOwnedTask(graphHistoryActivityOwner, sdkactivity.FinishTaskRequest{ID: record.ID, State: state, Presentation: nil})
	}
}

// graphHistoryMaintenance is the loop of the service and what ends it.
type graphHistoryMaintenance struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// ServiceStartup starts the loop that keeps the history within the retention and the size the person set.
func (s *GraphHistoryService) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	s.startMaintenance()
	return nil
}

func (s *GraphHistoryService) startMaintenance() {
	s.maintenance.mu.Lock()
	defer s.maintenance.mu.Unlock()
	if s.maintenance.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.maintenance.cancel, s.maintenance.done = cancel, make(chan struct{})
	go s.maintain(ctx, s.maintenance.done)
}

// stopMaintenance ends the loop, and waits for the step it is in.
func (s *GraphHistoryService) stopMaintenance() {
	s.maintenance.mu.Lock()
	cancel, done := s.maintenance.cancel, s.maintenance.done
	s.maintenance.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *GraphHistoryService) maintain(ctx context.Context, done chan struct{}) {
	defer close(done)
	wait := graphHistoryFirstLook
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.clock.After(wait):
		}
		s.trim(ctx)
		wait = graphHistoryLookEvery
	}
}

// trim deletes the history that is older than the retention, and, when the history uses more than the size limit, the
// oldest part of it too. It does nothing while the history is not open.
func (s *GraphHistoryService) trim(ctx context.Context) {
	if info, err := s.backend.Info(ctx); err != nil || !info.Available {
		return
	}
	usage, err := s.backend.Usage(ctx)
	if err != nil {
		return
	}
	now := s.clock.Now()
	horizon := now.Add(-time.Duration(s.settings.RetentionDays()) * graphHistoryDay)
	if usage.UsedBytes > s.settings.MaxSizeBytes() {
		horizon = laterTime(horizon, sizeHorizon(usage.HistoryStart, now))
	}
	s.expire(ctx, graphhistory.ExpireRequest{Horizon: graphhistory.InstantOf(horizon), MaxRows: graphhistory.DefaultExpireRows})
}

// sizeHorizon is the horizon that deletes the oldest share of what is recorded, and never reaches into the last hour.
func sizeHorizon(start graphhistory.Instant, now time.Time) time.Time {
	began, err := start.Time()
	if err != nil {
		return time.Time{}
	}
	horizon := began.Add(now.Sub(began) / graphHistoryTrimShare)
	if limit := now.Add(-graphHistoryKeepAtLeast); horizon.After(limit) {
		return limit
	}
	return horizon
}

func laterTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// expire runs a deletion step by step, with a wait after each step that grows with what the step cost. A deletion that
// takes more than one step is reported to the activity list.
func (s *GraphHistoryService) expire(ctx context.Context, request graphhistory.ExpireRequest) {
	var finish func(bool)
	removed := 0
	for {
		began := s.clock.Now()
		result, err := s.backend.Expire(ctx, request)
		if err != nil {
			s.log.Warnw(ctx, "graph history could not delete old history", "errorClass", telemetryutil.ErrorClass(err))
			if finish != nil {
				finish(false)
			}
			return
		}
		removed += result.Removed
		if !result.More {
			break
		}
		if finish == nil && s.activity != nil {
			finish = s.activity.Begin("Deleting old resource history")
		}
		pause := max(graphHistoryPauseLeast, graphHistoryPauseFactor*s.clock.Now().Sub(began))
		select {
		case <-ctx.Done():
			if finish != nil {
				finish(false)
			}
			return
		case <-s.clock.After(pause):
		}
	}
	if finish != nil {
		finish(true)
	}
	if removed > 0 {
		s.resumeAfterRoom(ctx)
	}
}

// resumeAfterRoom lets the history record again when it stopped for want of disk and some was freed.
func (s *GraphHistoryService) resumeAfterRoom(ctx context.Context) {
	if s.ingest.stoppedForRoom() {
		if err := s.backend.Resume(ctx); err != nil && !errors.Is(err, graphhistory.ErrUnavailable) && !errors.Is(err, graphhistory.ErrClosed) {
			s.log.Warnw(ctx, "graph history could not record again", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
}

// Compact gives the space of deleted history back to the operating system. It holds the writers of the history off for as
// long as it takes and needs free disk of up to twice the size of the file, so it is done when a person asks, and the
// activity list shows it while it runs.
func (s *GraphHistoryService) Compact(ctx context.Context) error {
	return s.serve(ctx, "graphhistory.Compact", GraphHistoryTarget{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}, graphHistoryCompactTimeout, false,
		func(ctx context.Context, call *graphHistoryCall) error {
			if err := s.available(ctx, call.target); err != nil {
				return s.backendError(ctx, call.operation, err)
			}
			finish := func(bool) {}
			if s.activity != nil {
				finish = s.activity.Begin("Compacting resource history")
			}
			err := s.backend.Compact(ctx)
			finish(err == nil)
			if err != nil {
				return s.backendError(ctx, call.operation, err)
			}
			return nil
		})
}
