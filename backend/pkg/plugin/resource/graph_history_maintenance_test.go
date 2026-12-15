package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The service trims the history on a clock the test steps, and the steps of one deletion are told apart from each other by
// the waits between them.

type maintenanceSettings struct {
	retentionDays int
	maxSize       int64
}

func (s maintenanceSettings) Active() bool                        { return true }
func (s maintenanceSettings) Enabled(string, string) bool         { return true }
func (s maintenanceSettings) NeighbourhoodDepth() int             { return 2 }
func (s maintenanceSettings) RetentionDays() int                  { return s.retentionDays }
func (s maintenanceSettings) MaxSizeBytes() int64                 { return s.maxSize }
func (s maintenanceSettings) Promptness() graphhistory.Promptness { return graphhistory.PromptnessLive }

// maintenanceClock is a clock that tells the time the test set, and waits until the test says so.
type maintenanceClock struct {
	ingestFakeClock
	timeMu sync.Mutex
	now    time.Time
}

func (c *maintenanceClock) Now() time.Time {
	c.timeMu.Lock()
	defer c.timeMu.Unlock()
	return c.now
}

func (c *maintenanceClock) advance(by time.Duration) {
	c.timeMu.Lock()
	c.now = c.now.Add(by)
	c.timeMu.Unlock()
}

func (c *maintenanceClock) delaysSoFar() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.delays...)
}

// maintenanceBackend is a history that says how large it is, and answers each deletion step as the test scripted it.
type maintenanceBackend struct {
	*historyBackend
	clock *maintenanceClock
	cost  time.Duration
	// compactDuring runs inside a compaction, as another goroutine would act while it runs.
	compactDuring func()

	mu       sync.Mutex
	usage    graphhistory.Usage
	script   []graphhistory.ExpireResult
	requests []graphhistory.ExpireRequest
	calls    []string
}

func (b *maintenanceBackend) note(call string) {
	b.mu.Lock()
	b.calls = append(b.calls, call)
	b.mu.Unlock()
}

func (b *maintenanceBackend) called() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

func (b *maintenanceBackend) Usage(context.Context) (graphhistory.Usage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.usage, nil
}

func (b *maintenanceBackend) Expire(_ context.Context, request graphhistory.ExpireRequest) (graphhistory.ExpireResult, error) {
	b.mu.Lock()
	b.requests = append(b.requests, request)
	b.calls = append(b.calls, "expire")
	var result graphhistory.ExpireResult
	if len(b.script) > 0 {
		result, b.script = b.script[0], b.script[1:]
	}
	b.mu.Unlock()
	b.clock.advance(b.cost)
	return result, nil
}

func (b *maintenanceBackend) Compact(context.Context) error {
	b.note("compact")
	if b.compactDuring != nil {
		b.compactDuring()
	}
	return nil
}

func (b *maintenanceBackend) Flush(context.Context) error  { b.note("flush"); return nil }
func (b *maintenanceBackend) Resume(context.Context) error { b.note("resume"); return nil }
func (b *maintenanceBackend) Close(context.Context) error  { b.note("close"); return nil }

type activityRecord struct {
	mu    sync.Mutex
	begun []string
	ended []bool
}

func (a *activityRecord) Begin(title string) func(bool) {
	a.mu.Lock()
	a.begun = append(a.begun, title)
	a.mu.Unlock()
	return func(succeeded bool) {
		a.mu.Lock()
		a.ended = append(a.ended, succeeded)
		a.mu.Unlock()
	}
}

type maintenanceRig struct {
	service  *GraphHistoryAdminService
	backend  *maintenanceBackend
	clock    *maintenanceClock
	activity *activityRecord
	ingest   *GraphIngest
}

func maintenanceNow() time.Time { return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC) }

func newMaintenanceRig(t *testing.T, settings maintenanceSettings, realm invocation.ContextScope) *maintenanceRig {
	t.Helper()
	clock := &maintenanceClock{now: maintenanceNow()}
	backend := &maintenanceBackend{historyBackend: newHistoryBackend(), clock: clock, cost: 2 * time.Second}
	activity := &activityRecord{}
	ingest := newGraphIngest(nil, newIngestSink(), settings, logging.NewNop(), clock)
	service := NewGraphHistoryAdminService(NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		realm, invocation.NewBoundary(nil), backend, settings, ingest, logging.NewNop()), activity)
	service.clock = clock
	return &maintenanceRig{service: service, backend: backend, clock: clock, activity: activity, ingest: ingest}
}

func TestGraphHistoryDeletesWhatIsPastTheRetentionInPacedSteps(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	rig.backend.usage = graphhistory.Usage{UsedBytes: 1 << 20, HistoryStart: graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -90))}
	rig.backend.script = []graphhistory.ExpireResult{{Removed: 1000, More: true}, {Removed: 1000, More: true}, {Removed: 40, More: false}}
	go func() {
		// The waits between steps end when the test says so.
		for range 40 {
			time.Sleep(5 * time.Millisecond)
			rig.clock.fire()
		}
	}()

	rig.service.trim(context.Background())

	require.Len(t, rig.backend.requests, 3, "a deletion goes on while the history says there is more")
	horizon := graphhistory.InstantOf(maintenanceNow().Add(-30 * 24 * time.Hour))
	for _, request := range rig.backend.requests {
		assert.Equal(t, horizon, request.Horizon, "what ended before the retention is what expires")
		assert.Equal(t, graphhistory.DefaultExpireRows, request.MaxRows)
	}
	assert.Equal(t, []time.Duration{6 * time.Second, 6 * time.Second}, rig.clock.delaysSoFar(), "a wait of three times the cost of a step, and none after the last")
	assert.Equal(t, []string{"Deleting old resource history"}, rig.activity.begun, "a deletion of more than one step is in the activity list, once")
	assert.Equal(t, []bool{true}, rig.activity.ended)
}

func TestGraphHistoryDeletesTheOldestPartOfAHistoryThatIsOverItsSizeLimit(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 365, maxSize: 1 << 20}, invocation.NewScope(invocation.KindWindow))
	start := maintenanceNow().AddDate(0, 0, -80)
	rig.backend.usage = graphhistory.Usage{UsedBytes: 2 << 20, HistoryStart: graphhistory.InstantOf(start)}

	rig.service.trim(context.Background())

	require.Len(t, rig.backend.requests, 1)
	assert.Equal(t, graphhistory.InstantOf(start.Add(maintenanceNow().Sub(start)/graphHistoryTrimShare)), rig.backend.requests[0].Horizon,
		"the oldest eighth goes, though it is newer than the retention")

	young := newMaintenanceRig(t, maintenanceSettings{retentionDays: 365, maxSize: 1 << 20}, invocation.NewScope(invocation.KindWindow))
	young.backend.usage = graphhistory.Usage{UsedBytes: 2 << 20, HistoryStart: graphhistory.InstantOf(maintenanceNow().Add(-30 * time.Minute))}
	young.service.trim(context.Background())
	require.Len(t, young.backend.requests, 1)
	assert.Equal(t, graphhistory.InstantOf(maintenanceNow().Add(-time.Hour)), young.backend.requests[0].Horizon, "the last hour is never deleted for its size")
}

func TestGraphHistoryTrimsAHistoryYoungerThanItsRetentionFromItsFirstWrite(t *testing.T) {
	// The retention is thirty days and the history began two days ago. The horizon of the retention lies before the first
	// write, where nothing was recorded, and the history starts at its first write and not at that horizon: the part to
	// delete for the size is reckoned from the start that the history reports.
	now := maintenanceNow()
	first := now.AddDate(0, 0, -2)
	retention := now.AddDate(0, 0, -30)
	micros := func(instant graphhistory.Instant) int64 {
		value, err := instant.Micros()
		require.NoError(t, err)
		return value
	}

	over := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 20}, invocation.NewScope(invocation.KindWindow))
	over.backend.usage = graphhistory.Usage{UsedBytes: 2 << 20, HistoryStart: graphhistory.InstantOf(first)}
	over.service.trim(context.Background())
	require.Len(t, over.backend.requests, 1)
	horizon := over.backend.requests[0].Horizon
	assert.Equal(t, graphhistory.InstantOf(first.Add(now.Sub(first)/graphHistoryTrimShare)), horizon, "the oldest eighth of what is recorded goes, reckoned from the first write")
	assert.Greater(t, micros(horizon), micros(graphhistory.InstantOf(first)), "so the horizon reaches into what was recorded")

	within := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	within.backend.usage = graphhistory.Usage{UsedBytes: 1 << 20, HistoryStart: graphhistory.InstantOf(first)}
	within.service.trim(context.Background())
	require.Len(t, within.backend.requests, 1)
	assert.Equal(t, graphhistory.InstantOf(retention), within.backend.requests[0].Horizon, "a history within its size is kept for the retention, which here is all of it")
	assert.Less(t, micros(within.backend.requests[0].Horizon), micros(graphhistory.InstantOf(first)), "the history is asked all the same, and a horizon before its first write moves no start")

	empty := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 20}, invocation.NewScope(invocation.KindWindow))
	empty.backend.usage = graphhistory.Usage{UsedBytes: 2 << 20, HistoryStart: ""}
	empty.service.trim(context.Background())
	require.Len(t, empty.backend.requests, 1)
	assert.Equal(t, graphhistory.InstantOf(retention), empty.backend.requests[0].Horizon, "a history that has recorded nothing has no start to reckon a share from")
}

// Removing a connection ends what its history covers and deletes none of it, and the last state seen of what it recorded does not expire: that the retention
// has deleted everything that ended before the removal does not say that nothing of the connection is left, so it stays listed under its name.
func TestARemovedConnectionStaysListedWithItsNameWhenTheRetentionHasDeletedWhatEndedBeforeItsRemoval(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	details := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	rig.ingest.details = details
	now := maintenanceNow()
	recordsInto(details, "acme", "east", "env-shared", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(details, "acme", "west", "env-shared", GraphHistoryDetailsRecorded, "secrets")
	details.forget("acme", "east", "East cluster", now.AddDate(0, 0, -400))
	rig.backend.script = []graphhistory.ExpireResult{{Removed: 10, More: false}}

	rig.service.trim(context.Background())

	require.Equal(t, []string{"expire"}, rig.backend.called(), "the control: the deletion of what the retention keeps ran to its end")
	listed := details.clearListing()
	assert.True(t, isListed(listed, "acme", "east"), "what it recorded is not gone because it was removed long ago")
	assert.Equal(t, "East cluster", clearListed(listed, "acme", "east").Name)
	assert.Len(t, clearListed(listed, "acme", "west").Also, 1, "and a connection that shares its history is told of it")
}

func TestGraphHistoryLetsTheSinkRecordAgainAfterItFreedRoom(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	rig.backend.usage = graphhistory.Usage{UsedBytes: 1, HistoryStart: graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -90))}
	rig.backend.script = []graphhistory.ExpireResult{{Removed: 10, More: false}}

	rig.service.trim(context.Background())
	assert.Equal(t, []string{"expire"}, rig.backend.called(), "a history that did not stop is not resumed")

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventStopped})
	rig.backend.script = []graphhistory.ExpireResult{{Removed: 10, More: false}}
	rig.service.trim(context.Background())
	assert.Equal(t, []string{"expire", "expire", "resume"}, rig.backend.called(), "it records again once a deletion freed room")
}

func TestGraphHistoryLoopLooksOnTheClockAndNotBackToBack(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	rig.backend.usage = graphhistory.Usage{UsedBytes: 1, HistoryStart: graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -90))}
	require.NoError(t, rig.service.ServiceStartup(context.Background(), application.ServiceOptions{}))

	require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	assert.Empty(t, rig.backend.requests, "nothing is looked at before the first look")
	rig.clock.fire()
	require.Eventually(t, func() bool { return len(rig.clock.delaysSoFar()) == 2 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, []time.Duration{graphHistoryFirstLook, graphHistoryLookEvery}, rig.clock.delaysSoFar())
	assert.Len(t, rig.backend.requests, 1)

	require.NoError(t, rig.service.ServiceShutdown())
	assert.Equal(t, []string{"expire", "flush", "close"}, rig.backend.called(), "the loop ends, then what is queued is written, then the history closes")
}

func TestGraphHistoryCompactsOnlyWhenAWindowAsks(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))

	require.NoError(t, rig.service.Compact(context.Background()))

	assert.Equal(t, []string{"compact"}, rig.backend.called())
	assert.Equal(t, []string{"Compacting resource history"}, rig.activity.begun, "compaction is always in the activity list, as it holds writers off")
	assert.Equal(t, []bool{true}, rig.activity.ended)

	host := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindHost))
	err := host.service.Compact(context.Background())
	assert.Equal(t, "FORBIDDEN", codeOf(t, err), "a caller that is not a window of the host cannot compact")
	assert.Empty(t, host.backend.called())
}

func TestGraphHistoryCompactionCostSaysWhatCompactingNeedsAndWhatTheDiskHas(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	// The space of the file that holds nothing is the history's own and reused by it: it is not the free space of the disk.
	rig.backend.usage = graphhistory.Usage{FileBytes: 3_000, LogBytes: 500, UsedBytes: 2_000, FreeBytes: 1_000}
	WithDiskSpace(func() (uint64, error) { return 10_000, nil })(rig.service)

	cost, err := rig.service.CompactionCost(context.Background())

	require.NoError(t, err)
	assert.Equal(t, GraphHistoryCompactionCost{FileBytes: 3_000, NeededBytes: 6_000, FreeBytes: 10_000, FreeKnown: true}, cost, "compacting may need up to twice the file, and the disk has what the host read of it")
	assert.Empty(t, rig.backend.called(), "reading what compacting costs compacts nothing")
	assert.Empty(t, rig.activity.begun, "and begins no activity")
}

func TestGraphHistoryCompactionCostDoesNotGuessTheFreeSpaceOfADiskItCannotRead(t *testing.T) {
	rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
	rig.backend.usage = graphhistory.Usage{FileBytes: 3_000}

	unwired, err := rig.service.CompactionCost(context.Background())
	require.NoError(t, err)
	assert.Equal(t, GraphHistoryCompactionCost{FileBytes: 3_000, NeededBytes: 6_000, FreeBytes: 0, FreeKnown: false}, unwired, "without a way to read the disk its free space is unknown")

	WithDiskSpace(func() (uint64, error) { return 99, errors.New("no such disk") })(rig.service)
	failed, err := rig.service.CompactionCost(context.Background())
	require.NoError(t, err, "the size of the file is still told")
	assert.Equal(t, GraphHistoryCompactionCost{FileBytes: 3_000, NeededBytes: 6_000, FreeBytes: 0, FreeKnown: false}, failed, "a figure that came with an error is not given")
}

// A pass of expiry that takes many steps raised a signal for each step to every window, so the number of signals said how much had expired, and a long
// pass kept every page that follows a connection reading again once a second. The first step raises the history start to the horizon, whether or not it
// deletes anything, so from then on a read returns what it returns when the pass is over: the windows are told when the first step that moved the start
// or deleted something has, and when a pass of more than one step ends.
func TestGraphHistoryAnExpiryPassIsToldToTheWindowsAtItsStartAndAtItsEnd(t *testing.T) {
	began := graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -90))
	moved := graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -30))
	for name, test := range map[string]struct {
		script []graphhistory.ExpireResult
		told   uint64
	}{
		"a pass of three steps": {[]graphhistory.ExpireResult{
			{HistoryStart: moved, Removed: 1000, More: true}, {HistoryStart: moved, Removed: 1000, More: true}, {HistoryStart: moved, Removed: 40, More: false},
		}, 2},
		"a pass of one step":                              {[]graphhistory.ExpireResult{{HistoryStart: moved, Removed: 10, More: false}}, 1},
		"a pass that deleted nothing and left the start":  {[]graphhistory.ExpireResult{{HistoryStart: began, Removed: 0, More: false}}, 0},
		"a pass that deleted nothing and moved the start": {[]graphhistory.ExpireResult{{HistoryStart: moved, Removed: 0, More: false}}, 1},
		"a pass whose first step only moved the start":    {[]graphhistory.ExpireResult{{HistoryStart: moved, Removed: 0, More: true}, {HistoryStart: moved, Removed: 500, More: false}}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newMaintenanceRig(t, maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}, invocation.NewScope(invocation.KindWindow))
			t.Cleanup(func() { _ = rig.ingest.Shutdown(context.Background()) })
			rig.backend.usage = graphhistory.Usage{UsedBytes: 1 << 20, HistoryStart: began}
			rig.backend.script = test.script
			_, err := rig.ingest.signals.subscribe("window", subscribeRequest{global: true, data: false, load: "load", replaces: ""})
			require.NoError(t, err)
			before := rig.ingest.signals.epoch.Load()
			go func() {
				for range 40 {
					time.Sleep(5 * time.Millisecond)
					rig.clock.fire()
				}
			}()

			rig.service.trim(context.Background())

			assert.Equal(t, before+test.told, rig.ingest.signals.epoch.Load(), "what Info says of every connection changed once when the pass began and once when it ended, and for no step between")
		})
	}
}

// switchedSettings is maintenanceSettings with the person's first switch in the test's hand.
type switchedSettings struct {
	maintenanceSettings
	off atomic.Bool
}

func (s *switchedSettings) Active() bool { return !s.off.Load() }

func TestGraphHistoryThatIsOffIsNotLookedAtByTheLoopAndIsLookedAtWhenItIsOn(t *testing.T) {
	settings := &switchedSettings{maintenanceSettings: maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}}
	settings.off.Store(true)
	clock := &maintenanceClock{now: maintenanceNow()}
	backend := &maintenanceBackend{historyBackend: newHistoryBackend(), clock: clock, cost: 2 * time.Second}
	backend.usage = graphhistory.Usage{UsedBytes: 1 << 20, HistoryStart: graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -90))}
	ingest := newGraphIngest(nil, newIngestSink(), settings, logging.NewNop(), clock)
	service := NewGraphHistoryAdminService(NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil), backend, settings, ingest, logging.NewNop()), &activityRecord{})
	service.clock = clock
	service.startMaintenance()
	t.Cleanup(service.stopMaintenance)
	waitForLooks := func(looks int) {
		t.Helper()
		require.Eventually(t, func() bool { return len(clock.delaysSoFar()) >= looks && clock.waiting() > 0 }, 5*time.Second, time.Millisecond, "the loop waits for its next look")
	}

	waitForLooks(1)
	clock.fire()
	waitForLooks(2)
	assert.Empty(t, backend.called(), "a history that is off is not asked what to delete")
	assert.Zero(t, backend.infoCount(), "nor whether it is open: its files are left alone")
	assert.Equal(t, graphHistoryLookEvery, clock.delaysSoFar()[1], "the loop looks again later, as it always does")

	settings.off.Store(false)
	clock.fire()
	require.Eventually(t, func() bool { return slices.Contains(backend.called(), "expire") }, 5*time.Second, time.Millisecond, "turned on, the history is looked at again")
}

// A history that was off is looked at when the switch is turned back on, and the loop does not wait for the end of its pause: the host tells the
// ingest that a setting changed, whichever one, and the ingest wakes the loop. The clock is never fired in this test, so only the wake can reach it.
func TestGraphHistoryIsLookedAtAtOnceWhenItsSwitchIsTurnedBackOn(t *testing.T) {
	settings := &switchedSettings{maintenanceSettings: maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}}
	settings.off.Store(true)
	clock := &maintenanceClock{now: maintenanceNow()}
	backend := &maintenanceBackend{historyBackend: newHistoryBackend(), clock: clock, cost: 2 * time.Second}
	backend.usage = graphhistory.Usage{UsedBytes: 1 << 20, HistoryStart: graphhistory.InstantOf(maintenanceNow().AddDate(0, 0, -90))}
	ingest := newGraphIngest(nil, newIngestSink(), settings, logging.NewNop(), clock)
	service := NewGraphHistoryAdminService(NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil), backend, settings, ingest, logging.NewNop()), &activityRecord{})
	service.clock = clock
	service.startMaintenance()
	t.Cleanup(service.stopMaintenance)
	waitForLooks := func(looks int) {
		t.Helper()
		require.Eventually(t, func() bool { return len(clock.delaysSoFar()) >= looks && clock.waiting() > 0 }, 5*time.Second, time.Millisecond, "the loop waits for its next look")
	}

	waitForLooks(1)
	// A setting changes while the history is off: the loop looks, finds nothing to do, and waits out its long pause.
	ingest.SettingsChanged()
	waitForLooks(2)
	assert.Empty(t, backend.called(), "a history that is off is not asked what to delete")

	settings.off.Store(false)
	ingest.SettingsChanged()
	require.Eventually(t, func() bool { return slices.Contains(backend.called(), "expire") }, 5*time.Second, time.Millisecond, "turned on, the history is looked at at once and not when the pause ends")
	assert.Len(t, clock.delaysSoFar(), 3, "the pause of the loop was not waited out: it only waits again")
}
