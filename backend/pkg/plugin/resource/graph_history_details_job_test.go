package resource

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The removal of older details is paced work of the loop that maintains the history: one bounded step, then a wait that grows with
// what the step cost, on a clock the test steps. Nothing is removed before a person chooses, and what the host did is in its record.

// removalStep is what the history answers to one step of a removal.
type removalStep struct {
	result graphhistory.RedactResult
	err    error
	// during runs inside the step, as another goroutine would act while it runs.
	during func()
	// hold makes the step wait until its context ends, as a step that is cut by the end of the host does.
	hold bool
	// noInstant makes the step answer with no instant, as an implementation that breaks its contract does.
	noInstant bool
}

// removalBackend is a history that answers each step of a removal as the test scripted it, and remembers what it was asked.
type removalBackend struct {
	*maintenanceBackend
	removalMu sync.Mutex
	script    []removalStep
	redacted  []graphhistory.RedactRequest
	flushErr  error
	flushHold bool
}

func (b *removalBackend) Redact(ctx context.Context, request graphhistory.RedactRequest) (graphhistory.RedactResult, error) {
	b.removalMu.Lock()
	b.redacted = append(b.redacted, request)
	var step removalStep
	if len(b.script) > 0 {
		step, b.script = b.script[0], b.script[1:]
	}
	b.removalMu.Unlock()
	b.note("redact")
	if step.during != nil {
		step.during()
	}
	if step.hold {
		<-ctx.Done()
		return graphhistory.RedactResult{}, ctx.Err()
	}
	b.clock.advance(b.cost)
	result := step.result
	if result.Before == "" && !step.noInstant {
		// The first call of a pass leaves the instant to the history, whose own clock is not the host's.
		result.Before = request.Before
		if result.Before == "" {
			result.Before = removalInstant
		}
	}
	return result, step.err
}

// removalInstant is the instant the fake history names when a pass leaves it to it: not the clock of the host.
const removalInstant graphhistory.Instant = "1772400000000000"

func (b *removalBackend) Flush(ctx context.Context) error {
	b.note("flush")
	if b.flushHold {
		<-ctx.Done()
		return ctx.Err()
	}
	return b.flushErr
}

func (b *removalBackend) requests() []graphhistory.RedactRequest {
	b.removalMu.Lock()
	defer b.removalMu.Unlock()
	return append([]graphhistory.RedactRequest(nil), b.redacted...)
}

func (b *removalBackend) push(steps ...removalStep) {
	b.removalMu.Lock()
	b.script = append(b.script, steps...)
	b.removalMu.Unlock()
}

// removalRig is a service over a history that removes details as scripted, a record of the details in a state root of the test, and
// the clock the loop waits on.
type removalRig struct {
	service  *GraphHistoryAdminService
	history  *removalBackend
	clock    *maintenanceClock
	activity *activityRecord
	ingest   *GraphIngest
	details  *GraphHistoryDetailsRecord
	root     *appstate.ScopedRoot
}

func newRemovalRig(t *testing.T, root *appstate.ScopedRoot, now time.Time, realm invocation.ContextScope) *removalRig {
	t.Helper()
	settings := maintenanceSettings{retentionDays: 30, maxSize: 1 << 30}
	clock := &maintenanceClock{now: now}
	history := &removalBackend{maintenanceBackend: &maintenanceBackend{historyBackend: newHistoryBackend(), clock: clock, cost: 2 * time.Second}}
	activity := &activityRecord{}
	ingest := newGraphIngest(nil, newIngestSink(), settings, logging.NewNop(), clock)
	details := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	ingest.details = details
	service := NewGraphHistoryAdminService(NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		realm, invocation.NewBoundary(nil), history, settings, ingest, logging.NewNop()), activity)
	service.clock = clock
	return &removalRig{service: service, history: history, clock: clock, activity: activity, ingest: ingest, details: details, root: root}
}

func newRemovalRigOf(t *testing.T) *removalRig {
	t.Helper()
	return newRemovalRig(t, appstate.NewTestService(t).RootDir(), maintenanceNow(), invocation.NewScope(invocation.KindWindow))
}

// ask makes the plugin of the connection declare each type sensitive after the host recorded its details, as a new release of it
// does: what the person is then asked about.
func (r *removalRig) ask(types ...string) {
	for _, mode := range []GraphHistoryDetails{GraphHistoryDetailsRecorded, GraphHistoryDetailsSensitive} {
		seen := make([]detailsSeen, 0, len(types))
		for _, typ := range types {
			seen = append(seen, detailsSeen{typ: typ, name: typ, environment: "env-1", mode: mode})
		}
		minutes := -60
		if mode == GraphHistoryDetailsSensitive {
			minutes = -30
		}
		r.details.observe("acme", "east", seen, r.clock.Now().Add(time.Duration(minutes)*time.Minute))
	}
}

func (r *removalRig) choose(choice detailsChoice, types ...string) {
	r.clock.advance(time.Minute)
	if err := decideAs(r.details, "acme", "east", types, choice, r.clock.Now()); err != nil {
		panic(err)
	}
}

func (r *removalRig) older(typ string) *GraphHistoryOlderDetails {
	return r.details.olderOf("acme", "east", typ)
}

// run does the maintenance of the details in a goroutine, ends the first `pauses` waits it makes, and returns when it is done.
func (r *removalRig) run(ctx context.Context, t *testing.T, pauses int) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.service.maintainDetails(ctx)
	}()
	for range pauses {
		require.Eventually(t, func() bool { return r.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits between two steps")
		r.clock.fire()
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the removal did not end")
	}
}

func TestRemovalGoesOnInBoundedPacedStepsUntilTheHistorySaysItIsDone(t *testing.T) {
	for name, cost := range map[string]time.Duration{"a step that costs a few seconds": 2 * time.Second, "a step that costs a tenth of a second": 100 * time.Millisecond} {
		rig := newRemovalRigOf(t)
		rig.history.cost = cost
		rig.ask("secrets")
		rig.choose(detailsRemove, "secrets")
		started := rig.clock.Now().Add(-24 * time.Hour)
		// A step may find none to remove and still say that more is left: it stopped at a bound of its own.
		rig.history.push(
			removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}},
			removalStep{result: graphhistory.RedactResult{Removed: 0, More: true}},
			removalStep{result: graphhistory.RedactResult{Removed: 40, More: false}},
		)

		rig.run(context.Background(), t, 2)

		requests := rig.history.requests()
		require.Len(t, requests, 3, name+": a removal goes on while the history says there is more, and a step that removed none is not the end")
		for i, request := range requests {
			assert.Equal(t, graphhistory.Population{Environment: "env-1", Type: "secrets", Scope: ""}, request.Population, name+": every scope of the type")
			assert.Equal(t, graphhistory.DefaultRedactVersions, request.MaxVersions, name+": a bounded step")
			wanted := removalInstant
			if i == 0 {
				wanted = ""
			}
			assert.Equal(t, wanted, request.Before, name+": the first step leaves the instant to the history, and every other step of the pass carries the one it named")
			require.NoError(t, request.Validate(), name)
		}
		assert.NotEqual(t, graphhistory.InstantOf(started), requests[1].Before, name+": whatever the clock of the host says")
		assert.Equal(t, []string{"flush", "redact", "redact", "redact"}, rig.history.called(), name+": what the sink holds is written before the instant is taken, once")
		pause := max(graphHistoryPauseLeast, graphHistoryPauseFactor*cost)
		assert.Equal(t, []time.Duration{pause, pause}, rig.clock.delaysSoFar(), name+": the writers are given back three times the cost of a step, and at least a second, and no wait follows the last step")
		older := rig.older("secrets")
		assert.Equal(t, GraphHistoryOlderDetailsRemoved, older.State)
		assert.Equal(t, 1040, older.Removed)
		assert.Equal(t, removalInstant, older.Before, name+": the history names the instant, not the clock of the host")
		assert.Equal(t, graphhistory.InstantOf(rig.clock.Now()), older.Finished)
		assert.Equal(t, []string{graphHistoryRemovalTitle}, rig.activity.begun, name+": a removal is in the activity list, once")
		assert.Equal(t, []bool{true}, rig.activity.ended)
	}
}

func TestRemovalIsNeverStartedBeforeAPersonChooses(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("awaiting", "kept", "chosen")
	rig.choose(detailsKeep, "kept")
	rig.choose(detailsRemove, "chosen")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 5, More: false}})

	rig.run(context.Background(), t, 0)

	requests := rig.history.requests()
	require.Len(t, requests, 1, "only the type the person chose to remove is reached")
	assert.Equal(t, "chosen", requests[0].Population.Type)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("awaiting").State, "a type that awaits a choice is left as it is: nothing is removed before the person has been told")
	assert.Equal(t, GraphHistoryOlderDetailsKept, rig.older("kept").State)
	assert.Zero(t, rig.older("awaiting").Removed)

	again := newRemovalRigOf(t)
	again.ask("awaiting")
	again.run(context.Background(), t, 0)
	assert.Empty(t, again.history.called(), "a history that holds older details that nobody chose about is not even written")
}

func TestRemovalWaitsWhileASourceStillRecordsTheDetailsOfTheType(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	key := ingestConnectionKey{pluginID: "acme", connection: "east"}
	held := rig.ingest.newConnection(key)
	held.sources["secrets"] = &ingestSource{env: "env-1", typ: ingestType{typ: "secrets", details: GraphHistoryDetailsRecorded}}
	rig.ingest.mu.Lock()
	rig.ingest.connections[key] = held
	rig.ingest.mu.Unlock()
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 3, More: false}})

	rig.run(context.Background(), t, 0)

	assert.Empty(t, rig.history.called(), "while a source sends details of the type, no instant is fixed and nothing is removed: what it sends next would not be reached")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, rig.older("secrets").State)
	assert.Empty(t, rig.older("secrets").Failure, "waiting is not a failure")
	assert.Empty(t, rig.activity.begun, "and it is not work")

	held.sources["secrets"] = &ingestSource{env: "env-1", typ: ingestType{typ: "secrets", details: GraphHistoryDetailsSensitive}}
	rig.run(context.Background(), t, 0)

	assert.Equal(t, []string{"flush", "redact"}, rig.history.called(), "once the source records none, the removal goes on at the next look")
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State)
}

func TestRemovalGoesOnAfterARestartWithTheInstantItHadFixed(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	first := newRemovalRig(t, root, maintenanceNow(), invocation.NewScope(invocation.KindWindow))
	first.ask("secrets")
	first.choose(detailsRemove, "secrets")
	fixed := removalInstant
	first.history.push(removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}}, removalStep{hold: true})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		first.service.maintainDetails(ctx)
	}()
	require.Eventually(t, func() bool { return first.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits after the first step")
	first.clock.fire()
	require.Eventually(t, func() bool { return len(first.history.requests()) == 2 }, 10*time.Second, time.Millisecond, "and makes the second after it, which the end of the host cuts")
	stop()
	<-done

	older := first.older("secrets")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, older.State, "the end of the host is not the end of the removal")
	assert.Empty(t, older.Failure, "and it is no failure of it")
	assert.Equal(t, 1000, older.Removed)
	assert.Equal(t, []bool{false}, first.activity.ended, "the activity list says it did not end")

	// The host starts again, an hour later, and reads what it wrote.
	second := newRemovalRig(t, root, maintenanceNow().Add(time.Hour), invocation.NewScope(invocation.KindWindow))
	second.history.push(removalStep{result: graphhistory.RedactResult{Removed: 500, More: false}})
	second.run(context.Background(), t, 0)

	requests := second.history.requests()
	require.Len(t, requests, 1)
	assert.Equal(t, fixed, requests[0].Before, "it goes on with the instant the first step fixed: what a writer recorded since is not reached by it")
	assert.Equal(t, []string{"redact"}, second.history.called(), "and it does not fix it again, so it writes nothing first")
	done2 := second.older("secrets")
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, done2.State)
	assert.Equal(t, 1500, done2.Removed, "what the first run removed and what the second did are counted together")
}

func TestRemovalStopsWithoutAFailureWhenTheLoopEndsBetweenTwoSteps(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rig.service.maintainDetails(ctx)
	}()
	require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits between two steps")

	stop()
	<-done

	assert.Len(t, rig.history.requests(), 1, "no step is made after the end")
	older := rig.older("secrets")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, older.State, "the removal is where it was, to go on when the host starts again")
	assert.Equal(t, 1000, older.Removed)
	assert.Empty(t, older.Failure)
}

func TestAPersonCanStopARemovalThatIsUnderWayAndWhatItRemovedStaysRemoved(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(
		removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}, during: func() {
			// The person chooses to keep what is left while the step runs.
			if err := decideAs(rig.details, "acme", "east", []string{"secrets"}, detailsKeep, rig.clock.Now()); err != nil {
				panic(err)
			}
		}},
		removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}},
	)

	rig.run(context.Background(), t, 0)

	assert.Len(t, rig.history.requests(), 1, "no step is made after the person stopped it")
	older := rig.older("secrets")
	assert.Equal(t, GraphHistoryOlderDetailsKept, older.State)
	assert.Equal(t, 1000, older.Removed, "the versions of the step that was under way lost their details, and the record says so")
	assert.Empty(t, rig.clock.delaysSoFar(), "and the loop does not wait for a step it will not make")
}

func TestRemovalSaysWhyAStepFailedAndGoesOnAtTheNextLook(t *testing.T) {
	for name, test := range map[string]struct {
		err     error
		failure GraphHistoryRemovalFailure
	}{
		"the history is over a limit": {err: graphhistory.ErrLimit, failure: GraphHistoryRemovalLimit},
		"recording is stopped":        {err: graphhistory.ErrStopped, failure: GraphHistoryRemovalLimit},
		"the history is unavailable":  {err: graphhistory.Unavailable(graphhistory.ReasonFile), failure: GraphHistoryRemovalUnavailable},
		"the history is closed":       {err: graphhistory.ErrClosed, failure: GraphHistoryRemovalUnavailable},
		"the step took too long":      {err: context.DeadlineExceeded, failure: GraphHistoryRemovalTimedOut},
		"anything else":               {err: errors.New("a path /home/someone/graph.db"), failure: GraphHistoryRemovalFailed},
	} {
		rig := newRemovalRigOf(t)
		rig.ask("secrets")
		rig.choose(detailsRemove, "secrets")
		rig.history.push(removalStep{err: test.err})

		rig.run(context.Background(), t, 0)

		older := rig.older("secrets")
		assert.Equal(t, GraphHistoryOlderDetailsRemoving, older.State, name+": the type is still being removed, with the reason shown")
		assert.Equal(t, test.failure, older.Failure, name)
		assert.Len(t, rig.history.requests(), 1, name+": a step that failed is not tried again before the next look")
		assert.Equal(t, []bool{false}, rig.activity.ended, name)

		rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 12, More: false}})
		rig.run(context.Background(), t, 0)

		older = rig.older("secrets")
		assert.Equal(t, GraphHistoryOlderDetailsRemoved, older.State, name+": the next look goes on")
		assert.Empty(t, older.Failure, name+": and what failed is no longer said")
		assert.Equal(t, 12, older.Removed, name)
		assert.Empty(t, rig.history.requests()[1].Before, name+": the first step gave no instant back, so the next asks for everything written again")
	}
}

func TestRemovalDoesNotStartWhenWhatTheSinkHoldsCannotBeWritten(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.flushErr = graphhistory.ErrStopped

	rig.run(context.Background(), t, 0)

	assert.Equal(t, []string{"flush"}, rig.history.called(), "details the sink holds, and that were recorded before, would begin versions after a removal that did not wait for them")
	older := rig.older("secrets")
	assert.Equal(t, GraphHistoryRemovalLimit, older.Failure)
	assert.Empty(t, older.Before, "no instant was fixed")
	assert.Zero(t, older.Removed)

	rig.history.flushErr = nil
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 2, More: false}})
	rig.run(context.Background(), t, 0)
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State, "the control: it goes on when the sink can be written")
}

func TestRemovalOfOneTypeThatFailsDoesNotStopAnother(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets", "tokens")
	rig.choose(detailsRemove, "secrets", "tokens")
	rig.history.push(removalStep{err: graphhistory.ErrLimit}, removalStep{result: graphhistory.RedactResult{Removed: 9, More: false}})

	rig.run(context.Background(), t, 1)

	assert.Equal(t, GraphHistoryOlderDetailsRemoving, rig.older("secrets").State)
	assert.Equal(t, GraphHistoryRemovalLimit, rig.older("secrets").Failure)
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("tokens").State, "the other type is removed in the same look")
	assert.Equal(t, 9, rig.older("tokens").Removed)
	assert.Equal(t, []bool{false}, rig.activity.ended, "the activity list says that not all of it was done")
	require.Len(t, rig.history.requests(), 2)
	assert.Len(t, rig.clock.delaysSoFar(), 1, "a step after a step is paced, whether the first failed or not")
}

func TestRemovalOfAPopulationTheHistoryDoesNotHoldIsDone(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(removalStep{err: graphhistory.ErrNotFound})

	rig.run(context.Background(), t, 0)

	older := rig.older("secrets")
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, older.State, "there is nothing of it to remove")
	assert.Zero(t, older.Removed, "and the host says that none was")
	assert.Empty(t, older.Failure)
}

func TestRemovalIsDoneOnceAndNotRepeated(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 4, More: false}})
	rig.run(context.Background(), t, 0)
	require.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State)
	require.Len(t, rig.history.requests(), 1)

	rig.run(context.Background(), t, 0)
	rig.choose(detailsRemove, "secrets")
	rig.run(context.Background(), t, 0)

	assert.Len(t, rig.history.requests(), 1, "a removal that is done is not made again, at the next look or when the person chooses it again")
	assert.Equal(t, 4, rig.older("secrets").Removed)
}

func TestRemovalIsMarkedFailedWhenTheHistoryCannotBeUsedAndNotWhenTheHostIsEnding(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}

	rig.run(context.Background(), t, 0)

	assert.Equal(t, GraphHistoryRemovalUnavailable, rig.older("secrets").Failure, "the person is told that the removal cannot go on, and why")
	assert.Empty(t, rig.history.called())

	ending := newRemovalRigOf(t)
	ending.ask("secrets")
	ending.choose(detailsRemove, "secrets")
	ending.history.info = func() (graphhistory.Info, error) { return graphhistory.Info{}, context.Canceled }
	cancelled, stop := context.WithCancel(context.Background())
	stop()

	ending.run(cancelled, t, 0)

	assert.Empty(t, ending.older("secrets").Failure, "a host that is ending has not failed to remove anything")
}

// ---- Asking the history about a type the host has no record of ----

func TestTheHistoryIsAskedWhetherItHoldsASensitiveTypeTheHostHasNoRecordOf(t *testing.T) {
	probe := func(rig *removalRig) {
		rig.details.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), rig.clock.Now().Add(-time.Hour))
	}
	asked := graphhistory.InstantOf(maintenanceNow().Add(-time.Hour))

	for name, test := range map[string]struct {
		result   graphhistory.FindResult
		err      error
		question bool
		stands   bool
	}{
		"it holds a resource":                                      {result: graphhistory.FindResult{Matches: []graphhistory.Match{{Ref: graphhistory.Ref{Environment: "env-1", Type: "secrets", Name: "a"}}}}, question: true},
		"it holds none, and the read was whole":                    {result: graphhistory.FindResult{}},
		"the read was cut and found none, which rules out nothing": {result: graphhistory.FindResult{Next: "cursor"}, question: true},
		"it does not know the environment":                         {err: graphhistory.ErrNotFound},
		"the read failed":                                          {err: graphhistory.ErrLimit, stands: true},
	} {
		rig := newRemovalRigOf(t)
		probe(rig)
		var query graphhistory.FindQuery
		rig.history.find = func(q graphhistory.FindQuery) (graphhistory.FindResult, error) {
			query = q
			return test.result, test.err
		}

		rig.run(context.Background(), t, 0)

		assert.Equal(t, graphhistory.FindQuery{
			Environment: "env-1", Type: "secrets", Scope: "", Prefix: "", At: asked, Limit: 1, Cursor: "",
			Allow: []graphhistory.Population{{Environment: "env-1", Type: "secrets", Scope: ""}}, IncludeRemoved: true,
		}, query, name+": the history is asked, as of the instant the host first met the type, for one resource of it, existing or removed")
		older := rig.older("secrets")
		if test.question {
			require.NotNil(t, older, name)
			assert.Equal(t, GraphHistoryOlderDetailsAwaiting, older.State, name+": the person is asked")
			assert.Empty(t, older.Recorded, name+": and told that the host cannot say how the details were recorded")
		} else {
			assert.Nil(t, older, name+": nothing is asked of the person")
		}
		assert.Equal(t, test.stands, len(rig.details.probes()) == 1, name+": the history is asked again at the next look only when it could not answer")
	}
}

func TestTheHistoryIsAskedAgainAtTheNextLookWhenItCouldNotAnswer(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.details.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), rig.clock.Now().Add(-time.Hour))
	failing := true
	rig.history.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		if failing {
			return graphhistory.FindResult{}, graphhistory.ErrLimit
		}
		return graphhistory.FindResult{Matches: []graphhistory.Match{{}}}, nil
	}
	rig.run(context.Background(), t, 0)
	require.Nil(t, rig.older("secrets"))
	require.Len(t, rig.details.probes(), 1)

	failing = false
	rig.run(context.Background(), t, 0)

	require.NotNil(t, rig.older("secrets"))
	assert.Empty(t, rig.details.probes())
}

func TestTheHistoryIsNotAskedWhileItCannotBeUsed(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.details.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), rig.clock.Now().Add(-time.Hour))
	rig.history.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}
	rig.history.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
		t.Error("an unavailable history was asked")
		return graphhistory.FindResult{}, nil
	}

	rig.run(context.Background(), t, 0)

	assert.Len(t, rig.details.probes(), 1)
}

// ---- The loop ----

func TestAChoiceWakesTheLoopSoThatARemovalDoesNotWaitForTheNextLook(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.history.usage = graphhistory.Usage{UsedBytes: 1}
	rig.ask("secrets")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 6, More: false}})
	require.NoError(t, rig.service.ServiceStartup(context.Background(), application.ServiceOptions{}))
	require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	assert.Empty(t, rig.history.requests(), "nothing is removed at the first look: nobody has chosen")

	_, err := rig.service.RemoveOlderDetails(context.Background(), decisionOf("acme", "east", "secrets"))
	require.NoError(t, err)

	require.Eventually(t, func() bool { return rig.older("secrets").State == GraphHistoryOlderDetailsRemoved }, 10*time.Second, time.Millisecond,
		"the choice wakes the loop, which removes without the clock having reached the next look")
	require.Eventually(t, func() bool { return len(rig.clock.delaysSoFar()) == 2 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, []time.Duration{graphHistoryFirstLook, graphHistoryLookEvery}, rig.clock.delaysSoFar(), "and the loop looks on the clock again afterwards")
	require.NoError(t, rig.service.ServiceShutdown())
}
