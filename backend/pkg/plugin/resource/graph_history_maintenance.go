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
	// graphHistoryCompactionRoom is how many times the size of the file the free disk space is that compacting may need, as
	// [graphhistory.Maintenance.Compact] says.
	graphHistoryCompactionRoom = 2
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

// graphHistoryMaintenance is the loop of the service and what ends it. A person's choice about older details wakes it, so that a
// removal does not wait for the next look.
type graphHistoryMaintenance struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	wake   chan struct{}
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
		case <-s.maintenance.wake:
		}
		s.trim(ctx)
		wait = graphHistoryLookEvery
		// A clearing goes before a removal of details: it takes the questions of the history it clears out of the record, which cancels a
		// removal of that history before the removal takes another step.
		clearing := s.maintainClears(ctx)
		if s.maintainDetails(ctx) || clearing {
			// A clearing or a removal gave the loop back after its budget: the retention and the size limit were looked at, and it goes on after the shortest pause.
			wait = graphHistoryPauseLeast
		}
		// A clearing whose last look failed is tried again on its own, sooner than the next look and after longer each time it fails again (see
		// graphHistoryClearRetryFirst): a lock or a slow disk goes away without a person pressing Retry.
		if retry := s.details().clearRetryIn(); retry > 0 && retry < wait {
			wait = retry
		}
	}
}

// trim deletes the history that is older than the retention, and, when the history uses more than the size limit, the
// oldest part of it too. It does nothing while the history is not open. When the deletion ran to its end it forgets the removed connections whose
// recordings the retention was to delete (see forgetRemoved).
func (s *GraphHistoryService) trim(ctx context.Context) {
	if info, err := s.backend.Info(ctx); err != nil || !info.Available {
		return
	}
	usage, err := s.backend.Usage(ctx)
	if err != nil {
		return
	}
	now := s.clock.Now()
	retention := now.Add(-time.Duration(s.settings.RetentionDays()) * graphHistoryDay)
	horizon := retention
	if usage.UsedBytes > s.settings.MaxSizeBytes() {
		horizon = laterTime(horizon, sizeHorizon(usage.HistoryStart, now))
	}
	if s.expire(ctx, graphhistory.ExpireRequest{Horizon: graphhistory.InstantOf(horizon), MaxRows: graphhistory.DefaultExpireRows}, usage.HistoryStart) {
		s.forgetRemoved(ctx, retention)
	}
}

// forgetRemoved forgets the removed connections whose recordings the retention has deleted: the ones removed a day before the retention horizon, or earlier,
// the day being what a source that the removal ended may still write after it, when it resets what it wrote. Size is no reason to: what the limit deleted
// does not say what is left of a connection.
func (s *GraphHistoryService) forgetRemoved(ctx context.Context, retention time.Time) {
	if gone := s.details().forgetRemovedBefore(graphhistory.InstantOf(retention.Add(-graphHistoryDay))); len(gone) > 0 {
		s.log.Infow(ctx, "graph history forgot removed connections whose history the retention deleted", "connections", len(gone))
	}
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
// takes more than one step is reported to the activity list. The start is the history start that was read before the pass. It reports whether the deletion
// ran to its last step.
//
// The windows are told twice for a pass, and not for each of its steps: when the first step that moved the history start or deleted something has, and
// when a pass of more than one step ends. The first step raises the history start to the horizon ([graphhistory.Maintenance.Expire]), whether or not it
// deletes anything (a history of long-lived resources has nothing older, and its start moves all the same), so from then on a read returns what it
// returns when the pass is over, and what is deleted after that is what no read reaches: only the size of the history, and the figures that say it,
// change as the pass goes on. A signal for each step would tell every window, once for every second of a long pass, that something expired somewhere,
// and the number of them would say how much.
func (s *GraphHistoryService) expire(ctx context.Context, request graphhistory.ExpireRequest, start graphhistory.Instant) bool {
	var finish func(bool)
	end := func(done bool) {
		if finish != nil {
			finish(done)
		}
	}
	removed, steps, told := 0, 0, false
	defer func() {
		if steps > 1 && removed > 0 {
			s.ingest.infoChanged()
		}
	}()
	for {
		began := s.clock.Now()
		result, err := s.backend.Expire(ctx, request)
		if err != nil {
			s.log.Warnw(ctx, "graph history could not delete old history", "errorClass", telemetryutil.ErrorClass(err))
			end(false)
			return false
		}
		steps++
		if !told && movedHistory(result, start) {
			// Every read of the history may return less, and what Info says of its start changed.
			told = true
			s.ingest.historyMoved()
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
			end(false)
			return false
		case <-s.clock.After(pause):
		}
	}
	end(true)
	if removed > 0 {
		s.resumeAfterRoom(ctx)
	}
	return true
}

// movedHistory says whether a step of an expiry pass changed what a read of the history returns: it deleted something, or it raised the history start
// from the one that was read before the pass.
func movedHistory(result graphhistory.ExpireResult, start graphhistory.Instant) bool {
	return result.Removed > 0 || result.HistoryStart != start
}

// resumeAfterRoom lets the history record again when it stopped for want of disk and some was freed.
func (s *GraphHistoryService) resumeAfterRoom(ctx context.Context) {
	if s.ingest.stoppedForRoom() {
		if err := s.backend.Resume(ctx); err != nil && !errors.Is(err, graphhistory.ErrUnavailable) && !errors.Is(err, graphhistory.ErrClosed) {
			s.log.Warnw(ctx, "graph history could not record again", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
}

// Compact gives the space of deleted history back to the operating system, and removes from its files the bytes of details that
// were removed from it. It holds the writers of the history off for as long as it takes and needs free disk of up to twice the
// size of the file, so it is done when a person asks, and the activity list shows it while it runs.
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
			// The instant a compaction began is what the record keeps: a removal step that writes after it began may be behind the rewrite.
			began := s.clock.Now()
			err := s.backend.Compact(ctx)
			finish(err == nil)
			if err != nil {
				return s.backendError(ctx, call.operation, err)
			}
			s.details().compacted(began)
			s.ingest.infoChanged()
			return nil
		})
}

// GraphHistoryCompactionCost says what compacting the history asks of the disk, for a window to say it before a person starts one.
type GraphHistoryCompactionCost struct {
	// FileBytes is the size of the history's main file.
	FileBytes int64 `json:"fileBytes"`
	// NeededBytes is the free space compacting may need: up to twice FileBytes, as [graphhistory.Maintenance.Compact] says.
	NeededBytes int64 `json:"neededBytes"`
	// FreeBytes is the space still free on the disk that holds the history. It says nothing while FreeKnown is false.
	FreeBytes uint64 `json:"freeBytes"`
	// FreeKnown is false when the host could not read the free space of the disk, which it then does not guess.
	FreeKnown bool `json:"freeKnown"`
}

// GraphHistoryOption sets what the host knows of the service beyond its settings.
type GraphHistoryOption func(*GraphHistoryService)

// WithDiskSpace gives the service the way to read the free space of the disk that holds the history, which is what the cost of a
// compaction is set against. Without it the free space is unknown.
func WithDiskSpace(free func() (uint64, error)) GraphHistoryOption {
	return func(s *GraphHistoryService) {
		s.diskFree = free
	}
}

// CompactionCost says what compacting the history asks of the disk, so that a window says it before a person starts a compaction that
// holds recording off for as long as it takes: the size of the history's file, the free space compacting may need (up to twice that
// size, as Compact says) and the free space the disk has, when the host can read it. It compacts nothing.
func (s *GraphHistoryService) CompactionCost(ctx context.Context) (GraphHistoryCompactionCost, error) {
	var cost GraphHistoryCompactionCost
	err := s.serve(ctx, "graphhistory.CompactionCost", GraphHistoryTarget{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}, s.readTimeout, false,
		func(ctx context.Context, call *graphHistoryCall) error {
			if err := s.available(ctx, call.target); err != nil {
				return s.backendError(ctx, call.operation, err)
			}
			usage, err := s.backend.Usage(ctx)
			if err != nil {
				return s.backendError(ctx, call.operation, err)
			}
			cost = GraphHistoryCompactionCost{FileBytes: usage.FileBytes, NeededBytes: graphHistoryCompactionRoom * usage.FileBytes, FreeBytes: 0, FreeKnown: false}
			if s.diskFree == nil {
				return nil
			}
			free, freeErr := s.diskFree()
			if freeErr != nil {
				s.log.Warnw(ctx, "the free space of the disk that holds the graph history could not be read", "errorClass", telemetryutil.ErrorClass(freeErr))
				return nil
			}
			cost.FreeBytes, cost.FreeKnown = free, true
			return nil
		})
	return cost, err
}
