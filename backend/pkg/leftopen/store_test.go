package leftopen_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type database struct {
	mu     sync.Mutex
	values map[string]map[string]any
	// refuse counts the writes that fail.
	refuse int
}

func (d *database) LoadCategory(id string) (map[string]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.values[id], nil
}

func (d *database) SaveCategory(id string, values map[string]any) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuse > 0 {
		d.refuse--
		return errors.New("disk full")
	}
	d.values[id] = values
	return nil
}

type host struct {
	mu          sync.Mutex
	declared    map[string]sdkaction.Descriptor
	reach       leftopen.Reach
	sightings   []leftopen.Sighting
	db          *database
	store       *leftopen.Store
	time        time.Time
	runs        int
	incarnation string
	unlisted    bool
	// reading is run while the store reads what is held for a run that is sent.
	reading func()
}

func (h *host) Reach(string, string) leftopen.Reach { return h.reach }

func (h *host) Name(string, string) string { return "prod-eu" }

func (h *host) Held(_, _ string, _ leftopen.Watch) ([]leftopen.Sighting, bool) {
	if h.reading != nil {
		h.reading()
	}
	held := slices.Clone(h.sightings)
	for i := range held {
		held[i].Representation = "native"
	}
	return held, true
}

func (h *host) Look(_, _ string, watches []leftopen.Watch) []leftopen.Sighting {
	var out []leftopen.Sighting
	for _, watch := range watches {
		for _, seen := range h.sightings {
			seen.ID = watch.ID
			out = append(out, seen)
		}
	}
	return out
}

func suspended() *sdkaction.Availability {
	value := sdkaction.Scalar{Kind: "bool", Bool: true}
	return &sdkaction.Availability{Representation: "native", Reason: "no", When: []sdkaction.Condition{{Field: []string{"suspend"}, Op: sdkaction.ConditionEquals, Value: &value}}}
}

// running is what suspend declares: it is offered while the flag says false, and neither action is while the flag says anything else.
func running() *sdkaction.Availability {
	value := sdkaction.Scalar{Kind: "bool", Bool: false}
	return &sdkaction.Availability{Representation: "native", Reason: "no", When: []sdkaction.Condition{{Field: []string{"suspend"}, Op: sdkaction.ConditionEquals, Value: &value}}}
}

func newHost(t *testing.T) *host {
	t.Helper()
	h := &host{
		declared: map[string]sdkaction.Descriptor{
			"suspend": {ID: "suspend", Label: "Suspend", ReversedBy: "resume", Availability: running()},
			"resume": {
				ID: "resume", Label: "Resume", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Availability: suspended(),
			},
			"cordon": {ID: "cordon", Label: "Cordon", ReversedBy: "resume"},
			// drain declares no conditions of its own.
			"drain": {ID: "drain", Label: "Drain", ReversedBy: "resume"},
		},
		db: &database{values: map[string]map[string]any{}}, time: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), incarnation: "first",
	}
	h.open(t)
	return h
}

func (h *host) open(t *testing.T) {
	t.Helper()
	h.store = leftopen.Open(leftopen.Config{
		Database: h.db, Connections: h,
		Descriptors: func(_ string, _ resourcev2.AccessRoute, _, id string) (sdkaction.Descriptor, bool) {
			return h.declared[id], !h.unlisted
		},
		Now: func() time.Time { h.mu.Lock(); defer h.mu.Unlock(); h.time = h.time.Add(time.Second); return h.time },
	})
	t.Cleanup(h.store.Close)
}

func (h *host) reference(object string) resourcev2.ResourceReference {
	incarnation := h.incarnation
	return resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "cronjob", ID: object}, Incarnation: &incarnation}
}

func (h *host) bind(action, object string) (actions.RunObserver, *bool) {
	h.runs++
	dispatched := new(bool)
	*dispatched = true
	return h.store.BindActionRun(context.Background(), actions.RunStart{
		RunID: "run" + strconv.Itoa(h.runs), PluginID: "k8s", ActorKind: "person", Started: h.time,
		Request:    resourcev2.ActionRequest{Route: resourcev2.AccessRoute{Connection: "prod"}, Reference: h.reference(object), Action: action},
		Dispatched: func() bool { return *dispatched },
	}), dispatched
}

func (h *host) run(action, object string, outcome sdkaction.Outcome) {
	if observer, _ := h.bind(action, object); observer != nil {
		observer.Finish(outcome)
	}
}

func (h *host) record(flag bool, newer bool, source string) leftopen.Sighting {
	return leftopen.Sighting{
		Source: source, Newer: newer, Reference: h.reference("nightly"), Coverage: resourcev2.Coverage{Kind: "complete"},
		Body: func() (resourcev2.Value, error) {
			return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"suspend": {Kind: "bool", Bool: flag}}}, nil
		},
	}
}

func (h *host) states() []string {
	states := []string{}
	for _, row := range h.store.List().Entries {
		states = append(states, row.Action.ID+" "+row.State)
	}
	return states
}

func TestARunOpensAnEntryOnlyWhenItSucceededOrItsEndIsUnknown(t *testing.T) {
	for outcome, want := range map[sdkaction.Outcome][]string{
		sdkaction.OutcomeSucceeded: {"suspend not_read"}, sdkaction.OutcomeUnknown: {"suspend not_known"},
		// A stopped run may have done a part. A failed one that is not a partial result was refused.
		sdkaction.OutcomeCancelled: {"suspend not_known"},
		sdkaction.OutcomeFailed:    {}, sdkaction.OutcomeDenied: {},
	} {
		h := newHost(t)
		h.run("suspend", "nightly", outcome)
		assert.Equal(t, want, h.states(), outcome)
	}
	h := newHost(t)
	observer, dispatched := h.bind("suspend", "nightly")
	*dispatched = false
	observer.Finish(sdkaction.OutcomeUnknown)
	assert.Empty(t, h.states(), "a run that never reached the provider")
}

func TestAPluginThatNamesNoOppositeLeavesNothing(t *testing.T) {
	h := newHost(t)
	h.declared["suspend"] = sdkaction.Descriptor{ID: "suspend"}
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Empty(t, h.states())
}

func TestTwoActionsThatNameEachOtherLeaveNothing(t *testing.T) {
	h := newHost(t)
	resume := h.declared["resume"]
	resume.ReversedBy = "suspend"
	h.declared["resume"] = resume
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Empty(t, h.states())
}

func TestAnOppositeThatRightsLeaveOutKeepsTheEntryAndIsLearntLater(t *testing.T) {
	h := newHost(t)
	resume := h.declared["resume"]
	delete(h.declared, "resume")
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.record(false, true, "s")}
	assert.Equal(t, []string{"suspend not_read"}, h.states())
	h.declared["resume"], h.sightings = resume, []leftopen.Sighting{h.record(true, true, "s")}
	assert.Equal(t, []string{"suspend open"}, h.states())
}

func TestAnEntryDoesNotCloseOnWhatWasReadBeforeTheRun(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.record(false, false, "old")}
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Equal(t, []string{"suspend not_read"}, h.states())

	h.sightings = []leftopen.Sighting{h.record(true, false, "live")}
	assert.Equal(t, []string{"suspend open"}, h.states())
	// Another session that lags behind never showed it open and proves nothing.
	h.sightings = []leftopen.Sighting{h.record(false, false, "old")}
	assert.Equal(t, []string{"suspend not_read"}, h.states())
	h.store.Saw("k8s", "prod", []leftopen.Sighting{{ID: h.store.List().Entries[0].ID, Source: "live", Reference: h.reference("nightly"), Coverage: resourcev2.Coverage{Kind: "complete"}, Body: h.record(false, false, "").Body}})
	h.sightings = nil
	assert.Empty(t, h.states())
}

func TestANewerReadClosesWithoutHavingShownTheObjectOpen(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "1")}
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "new", "2")}
	assert.Empty(t, h.states())
}

func TestWhatASessionShowsBeforeTheRunEndsCounts(t *testing.T) {
	h := newHost(t)
	observer, _ := h.bind("suspend", "nightly")
	dispatch(t, observer)
	seen := h.record(true, false, "live")
	seen.ID = h.store.Watches("k8s", "prod")[0].ID
	h.store.Saw("k8s", "prod", []leftopen.Sighting{seen})
	observer.Finish(sdkaction.OutcomeSucceeded)
	seen = h.record(false, false, "live")
	seen.ID = h.store.Watches("k8s", "prod")[0].ID
	h.store.Saw("k8s", "prod", []leftopen.Sighting{seen})
	assert.Empty(t, h.states())
}

func TestTheOppositeThatSucceedsHereCloses(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.run("resume", "nightly", sdkaction.OutcomeUnknown)
	h.run("resume", "nightly", sdkaction.OutcomeFailed)
	require.Len(t, h.states(), 1)
	h.run("cordon", "nightly", sdkaction.OutcomeSucceeded)
	require.Len(t, h.states(), 2, "two actions on one object are two rows")
	h.run("resume", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.record(true, false, "late")}
	assert.Empty(t, h.states(), "a late record does not bring it back")
}

func TestTheSameActionAgainIsOneRowAndAFailedRerunKeepsIt(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	first := h.store.List().Entries[0]
	h.run("suspend", "nightly", sdkaction.OutcomeFailed)
	assert.Equal(t, first, h.store.List().Entries[0])
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	entries := h.store.List().Entries
	require.Len(t, entries, 1)
	assert.Greater(t, entries[0].At, first.At)
}

func TestADismissedRowComesBackOnlyAfterItClosed(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	require.True(t, h.store.Dismiss(h.store.List().Entries[0].ID))
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Empty(t, h.states())
	h.run("resume", "nightly", sdkaction.OutcomeSucceeded)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Len(t, h.states(), 1)
}

func TestAnotherIncarnationClosesAndAnotherClusterIsNotRead(t *testing.T) {
	h := newHost(t)
	h.reach.Target = "one"
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.incarnation = "second"
	h.sightings = []leftopen.Sighting{h.record(true, true, "new")}
	h.reach.Target = "two"
	rows := h.store.List().Entries
	require.Len(t, rows, 1)
	assert.Equal(t, "not_read", rows[0].State)
	assert.Equal(t, "moved", rows[0].Note)
	assert.Nil(t, rows[0].Target)
	h.reach = leftopen.Reach{Target: "one", Moved: true}
	assert.Len(t, h.states(), 1)
	h.reach.Moved = false
	assert.Empty(t, h.states())
}

func TestARemovedConnectionAndAnUninstalledPluginLeaveNoEntry(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.store.Forget("k8s", "other")
	require.Len(t, h.states(), 1)
	h.store.Forget("k8s", "prod")
	assert.Empty(t, h.states())
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.store.Forget("k8s", "")
	assert.Empty(t, h.states())
}

func TestTheOldestIsDroppedPastTheBoundAndTheListSaysSo(t *testing.T) {
	h := newHost(t)
	for i := range 501 {
		h.run("suspend", "job"+strconv.Itoa(i), sdkaction.OutcomeSucceeded)
	}
	list := h.store.List()
	assert.Len(t, list.Entries, 500)
	assert.EqualValues(t, 1, list.Dropped)
	assert.Equal(t, "job1", list.Entries[499].Object.Name)
}

func TestEntriesSurviveAStartAndARunThatWasNotSeenToEndIsNotKnown(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	observer, _ := h.bind("cordon", "node")
	dispatch(t, observer)
	h.store.Close()
	h.open(t)
	assert.Equal(t, []string{"cordon not_known", "suspend not_read"}, h.states())
}

func TestWhatCannotBeReadIsPutAsideAndSaid(t *testing.T) {
	h := newHost(t)
	h.store.Close()
	h.db.values[leftopen.Category] = map[string]any{"state": "{broken"}
	h.open(t)
	list := h.store.List()
	assert.True(t, list.Damaged)
	assert.Empty(t, list.Entries)
	assert.Equal(t, "{broken", h.db.values[leftopen.DamagedCategory]["state"])
}

// The button is offered only for an opposite that is, as it is declared now, a write of the same scope that a person is offered.
func TestAButtonNeedsAnOppositeThatAPersonCanRun(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.record(true, false, "live")}
	good := h.declared["resume"]
	button := func() (bool, string) {
		rows := h.store.List().Entries
		require.Len(t, rows, 1)
		assert.Equal(t, "open", rows[0].State)
		return rows[0].Target != nil, rows[0].Reverse.Label
	}
	shown, label := button()
	assert.True(t, shown)
	assert.Equal(t, "Resume", label)
	for name, change := range map[string]func(*sdkaction.Descriptor){
		"a read":     func(d *sdkaction.Descriptor) { d.Effect = sdkaction.EffectRead },
		"for agents": func(d *sdkaction.Descriptor) { d.Presentation = &sdkaction.Presentation{AgentOnly: true} },
		"hidden":     func(d *sdkaction.Descriptor) { d.Hidden = true },
		"of a type":  func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeType },
	} {
		changed := good
		change(&changed)
		h.declared["resume"] = changed
		shown, _ = button()
		assert.False(t, shown, name)
	}
	delete(h.declared, "resume")
	shown, _ = button()
	assert.False(t, shown, "left out of the list")
	// Nothing listed is no refusal: the window's own path lists, checks and says why not.
	h.unlisted = true
	shown, label = button()
	assert.True(t, shown, "no list")
	assert.Equal(t, "Resume", label)
}

// flagged is a record of the object with the flag as given, at a revision of the source.
func (h *host) flagged(flag resourcev2.Value, newer bool, source, revision string) leftopen.Sighting {
	seen := h.record(false, newer, source)
	seen.Revision = revision
	seen.Body = func() (resourcev2.Value, error) {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"suspend": flag}}, nil
	}
	return seen
}

func on() resourcev2.Value  { return resourcev2.Value{Kind: "bool", Bool: true} }
func off() resourcev2.Value { return resourcev2.Value{Kind: "bool", Bool: false} }

// between is neither on nor off: neither action is offered.
func between() resourcev2.Value { return resourcev2.Value{Kind: "string", String: "stopping"} }

func dispatch(t *testing.T, observer actions.RunObserver) {
	t.Helper()
	told, ok := observer.(interface{ Dispatched() })
	require.True(t, ok)
	told.Dispatched()
}

// shows gives the store what a session holds, of every watched object.
func (h *host) shows(sightings ...leftopen.Sighting) {
	for _, watch := range h.store.Watches("k8s", "prod") {
		for _, seen := range sightings {
			seen.ID = watch.ID
			h.store.Saw("k8s", "prod", []leftopen.Sighting{seen})
		}
	}
}

// A drain that times out is failed and one that is stopped is cancelled, and the node is cordoned all the same.
func TestARunThatFailedAfterShowingTheStateIsKept(t *testing.T) {
	for _, outcome := range []sdkaction.Outcome{sdkaction.OutcomeFailed, sdkaction.OutcomeCancelled} {
		h := newHost(t)
		observer, _ := h.bind("suspend", "nightly")
		dispatch(t, observer)
		h.shows(h.flagged(on(), false, "live", ""))
		observer.Finish(outcome)
		assert.Equal(t, []string{"suspend not_read"}, h.states(), outcome)
		h.shows(h.flagged(off(), false, "live", ""))
		assert.Empty(t, h.states(), outcome)
	}
}

func TestAFailedRunThatChangedNothingIsJudgedByTheNextRead(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "1")}
	h.run("suspend", "nightly", sdkaction.OutcomeCancelled)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "new", "2")}
	assert.Empty(t, h.states())
}

// Start is offered only at stopped: a read at stopping offers neither Start nor Stop.
func TestAStateOnItsWayClosesNothing(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(between(), true, "new", "")}
	assert.Equal(t, []string{"suspend not_read"}, h.states())
	h.sightings = []leftopen.Sighting{h.flagged(on(), true, "new", "")}
	assert.Equal(t, []string{"suspend open"}, h.states())
	h.sightings = []leftopen.Sighting{h.flagged(between(), true, "new", "")}
	assert.Empty(t, h.states(), "once the state was shown, leaving it closes")
}

func TestAReadBegunAfterTheRunWithTheRevisionFromBeforeItIsNotNewer(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "1")}
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "1")}
	assert.Equal(t, []string{"suspend not_read"}, h.states())
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "3")}
	assert.Empty(t, h.states())
}

// Suspend, resume and suspend again faster than the watch: what it delivers late is of the first two.
func TestALateResumedDoesNotCloseTheNextSuspend(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(on(), false, "live", "2")}
	h.run("resume", "nightly", sdkaction.OutcomeSucceeded)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = nil
	h.shows(h.flagged(off(), false, "live", "3"))
	assert.Equal(t, []string{"suspend not_read"}, h.states())
}

func TestTheSameNameInAnotherClusterIsAnotherRow(t *testing.T) {
	h := newHost(t)
	h.reach.Target = "one"
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.reach.Target = "two"
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	require.Len(t, h.states(), 2)
	h.run("resume", "nightly", sdkaction.OutcomeSucceeded)
	h.reach.Target = "one"
	assert.Len(t, h.states(), 1, "the opposite ran in one cluster")
}

func TestADismissedRowDoesNotHideAnotherObject(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	require.True(t, h.store.Dismiss(h.store.List().Entries[0].ID))
	h.incarnation = "second"
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Len(t, h.states(), 1)
}

func TestNullEntriesInTheStoreAreSkipped(t *testing.T) {
	h := newHost(t)
	h.store.Close()
	h.db.values[leftopen.Category] = map[string]any{"state": `{"entries":[null],"pending":[null]}`}
	h.open(t)
	assert.Empty(t, h.states())
}

func TestAWriteThatFailedIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHost(t)
		h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
		synctest.Wait()
		// One write, and it fails.
		h.db.refuse = 1
		require.True(t, h.store.Dismiss(h.store.List().Entries[0].ID))
		synctest.Wait()
		require.False(t, h.store.List().Saved)
		time.Sleep(time.Minute)
		synctest.Wait()
		assert.True(t, h.store.List().Saved)
		h.store.Close()
	})
}

func TestTheOppositeClosesWhenTheClockWasSetBack(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.time = h.time.Add(-time.Hour)
	h.run("resume", "nightly", sdkaction.OutcomeSucceeded)
	assert.Empty(t, h.states())
}

// A refusal is settled as failed and did nothing. A partial result did a part.
func TestOnlyAPartlyDoneFailedRunLeavesARow(t *testing.T) {
	for code, want := range map[string]int{"PARTIAL_RESULT": 1, "FORBIDDEN": 0, "CONFLICT": 0} {
		h := newHost(t)
		service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
		require.NoError(t, err)
		ctx, run, err := actions.NewAgentRecorder(service, h.store).Begin(t.Context(), access.Confirmation{
			MCPName: "k8s_drain", PluginID: "k8s", ConnectionID: "prod", SessionID: "123e4567-e89b-42d3-a456-426614174000",
			Effect: string(sdkaction.EffectWrite),
		})
		require.NoError(t, err)
		run.BindEvidence(ctx, "k8s", resourcev2.ActionRequest{
			Route: resourcev2.AccessRoute{Connection: "prod"}, Reference: h.reference("node"), Action: "suspend",
			ExpectedDescriptor: &sdkaction.Descriptor{ID: "suspend", Label: "Suspend", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite},
		})
		actions.MarkDeleteDispatched(ctx, nil)
		run.Observe(actions.ActionSnapshot{Terminal: true, Event: actions.ActionEventDTO{Type: sdkaction.EventError, Error: &apperror.AppError{Code: code}}})
		assert.Len(t, h.states(), want, code)
	}
}

// An agent's run is bound before its question is asked: what is from before the run is what is held when it is sent.
func TestTheRevisionsFromBeforeTheRunAreReadWhenItIsSent(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "10")}
	observer, _ := h.bind("suspend", "nightly")
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "11")}
	dispatch(t, observer)
	observer.Finish(sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "11")}
	assert.Equal(t, []string{"suspend not_read"}, h.states())
}

func TestARevisionSeenWithoutTheStateWhileTheRunGoesOnIsFromBeforeIt(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "10")}
	observer, _ := h.bind("suspend", "nightly")
	dispatch(t, observer)
	h.sightings = nil
	h.shows(h.flagged(off(), false, "live", "11"))
	observer.Finish(sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "11")}
	assert.Equal(t, []string{"suspend not_read"}, h.states())
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "13")}
	assert.Empty(t, h.states())
}

// A node that somebody else cordoned is not listed as this person's by a drain, with a button that ends their cordon.
func TestAStateThatWasThereBeforeTheRunIsNotOurs(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.followed(on(), "1")}
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Empty(t, h.states())
	h.incarnation = "second"
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	assert.Len(t, h.states(), 1, "what was held is of another object")
}

func TestARowOfOurOwnStaysAsItIsWhenTheRunRepeats(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	first := h.store.List().Entries[0]
	h.sightings = []leftopen.Sighting{h.followed(on(), "1")}
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	rows := h.store.List().Entries
	require.Len(t, rows, 1)
	assert.Equal(t, first.RunID, rows[0].RunID)
	assert.Equal(t, first.At, rows[0].At)
}

func TestAnActionWithoutConditionsClosesOnANewRevisionReadAfterIt(t *testing.T) {
	h := newHost(t)
	h.sightings = []leftopen.Sighting{h.flagged(off(), false, "old", "1")}
	h.run("drain", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "1")}
	assert.Len(t, h.states(), 1)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "2")}
	assert.Empty(t, h.states())
}

// followed is a record of a session that follows its source.
func (h *host) followed(flag resourcev2.Value, revision string) leftopen.Sighting {
	seen := h.flagged(flag, false, "live", revision)
	seen.Follows = true
	return seen
}

// A list that sends no updates, as of EC2, can say "stopped" of an instance that was started long since.
func TestARecordThatCanBeOldHidesNoRow(t *testing.T) {
	for name, held := range map[string]func(h *host) []leftopen.Sighting{
		"a list that does not follow": func(h *host) []leftopen.Sighting {
			return []leftopen.Sighting{h.flagged(on(), false, "list", "1")}
		},
		"beside one that says it is not so": func(h *host) []leftopen.Sighting {
			return []leftopen.Sighting{h.followed(on(), "1"), h.flagged(off(), false, "page", "2")}
		},
	} {
		h := newHost(t)
		h.sightings = held(h)
		h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
		assert.Len(t, h.states(), 1, name)
	}
}

// A run can end while what was held is still being read.
func TestARunThatEndsWhileWhatWasHeldIsReadOpensItsEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHost(t)
		observer, _ := h.bind("suspend", "nightly")
		release := make(chan struct{})
		h.reading = func() { <-release }
		told, ok := observer.(interface{ Dispatched() })
		require.True(t, ok)
		go told.Dispatched()
		synctest.Wait()
		go observer.Finish(sdkaction.OutcomeSucceeded)
		synctest.Wait()
		close(release)
		synctest.Wait()
		assert.Len(t, h.states(), 1)
		h.store.Close()
	})
}

// No record was held when the run was sent, as when the session was busy: any read after it may be of before it.
func TestWithNothingKnownFromBeforeTheRunOnlyAShownStateCloses(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "1")}
	assert.Len(t, h.states(), 1)
	h.sightings = []leftopen.Sighting{h.flagged(on(), true, "cache", "2")}
	assert.Equal(t, []string{"suspend open"}, h.states())
	h.sightings = []leftopen.Sighting{h.flagged(off(), true, "cache", "3")}
	assert.Empty(t, h.states())
}

// The doubt about a record of nothing known from before is of a cache from around the run: it ends.
func TestWithNothingKnownFromBeforeALaterReadStillCloses(t *testing.T) {
	for _, action := range []string{"suspend", "drain"} {
		h := newHost(t)
		h.run(action, "nightly", sdkaction.OutcomeSucceeded)
		read := h.flagged(off(), true, "new", "")
		read.AsOf = h.time.Add(9 * time.Minute)
		h.sightings = []leftopen.Sighting{read}
		assert.Len(t, h.states(), 1, "%s: a read soon after the run", action)
		read.AsOf = h.time.Add(11 * time.Minute)
		h.sightings = []leftopen.Sighting{read}
		assert.Empty(t, h.states(), "%s: a read long after it", action)

		h = newHost(t)
		h.run(action, "nightly", sdkaction.OutcomeSucceeded)
		h.store.Close()
		h.open(t)
		h.sightings = []leftopen.Sighting{h.flagged(off(), true, "new", "")}
		assert.Empty(t, h.states(), "%s: a read of a later start of the host", action)
	}
}

// EC2 at "stopping": Stop is not offered, so no lapse of time closes the row.
func TestAStateStillOnItsWayLongAfterTheRunStays(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	read := h.flagged(between(), true, "new", "")
	read.AsOf = h.time.Add(11 * time.Minute)
	h.sightings = []leftopen.Sighting{read}
	assert.Len(t, h.states(), 1)
}

// An agent has one row for each call, also a call that the relay says in a group.
func TestEveryCordonOfAnAgentAppears(t *testing.T) {
	h := newHost(t)
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	recorder := actions.NewAgentRecorder(service, actions.JoinRunHistories(h.store, nothing{}))
	for _, node := range []string{"one", "two"} {
		ctx, run, beginErr := recorder.Begin(t.Context(), access.Confirmation{
			MCPName: "k8s_cordon", PluginID: "k8s", ConnectionID: "prod", SessionID: "123e4567-e89b-42d3-a456-426614174000",
			Effect: string(sdkaction.EffectWrite),
		})
		require.NoError(t, beginErr)
		run.BindEvidence(ctx, "k8s", resourcev2.ActionRequest{
			Route: resourcev2.AccessRoute{Connection: "prod"}, Reference: h.reference(node), Action: "cordon",
			ExpectedDescriptor: &sdkaction.Descriptor{ID: "cordon", Label: "Cordon", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite},
		})
		actions.MarkDeleteDispatched(ctx, nil)
		require.NoError(t, run.Finish(sdkaction.OutcomeSucceeded))
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		rows := h.store.List().Entries
		require.Len(c, rows, 2)
		assert.Equal(c, leftopen.Who{Kind: "agent", Label: "123e4567"}, rows[0].Who)
	}, 10*time.Second, time.Millisecond)
}

type nothing struct{}

func (nothing) BindActionRun(context.Context, actions.RunStart) actions.RunObserver { return nil }

// Nothing was known from before the run, and a record showed the state after it. A cache from around that record can
// still answer a new read with what was there before the run.
func TestALateCachedReadSoonAfterTheStateWasShownClosesNothing(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	// Long after the run, the state is confirmed.
	h.time = h.time.Add(time.Hour)
	shown := h.flagged(on(), true, "first", "")
	shown.AsOf = h.time
	h.shows(shown)
	cached := h.flagged(off(), true, "second", "")
	cached.AsOf = h.time.Add(2 * time.Minute)
	h.sightings = []leftopen.Sighting{cached}
	assert.Len(t, h.states(), 1, "a read soon after the state was shown")
	cached.AsOf = h.time.Add(11 * time.Minute)
	h.sightings = []leftopen.Sighting{cached}
	assert.Empty(t, h.states(), "a read long after it")
}

// An old list that is held goes on showing the state each time it is looked at. It confirms nothing by that: the state was
// last shown when the list was read.
func TestAnOldListJudgedAgainKeepsNoRowThatAFreshReadProvesOver(t *testing.T) {
	for _, order := range [][]int{{0, 1}, {1, 0}} {
		h := newHost(t)
		h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
		list := h.flagged(on(), false, "list", "")
		list.AsOf = h.time.Add(time.Minute)
		h.sightings = []leftopen.Sighting{list}
		require.Equal(t, []string{"suspend open"}, h.states())

		detail := h.flagged(off(), true, "detail", "")
		detail.AsOf = list.AsOf.Add(5 * time.Minute)
		both := []leftopen.Sighting{list, detail}
		h.sightings = []leftopen.Sighting{both[order[0]], both[order[1]]}
		require.Len(t, h.states(), 1, "%v: a read soon after the state was shown", order)

		h.time = h.time.Add(72 * time.Hour)
		detail.AsOf = h.time
		both = []leftopen.Sighting{list, detail}
		h.sightings = []leftopen.Sighting{both[order[0]], both[order[1]]}
		h.states()
		assert.Empty(t, h.states(), "%v: a read long after it", order)
	}
}

// Since, by which the sessions tell what is newer than the run, is not moved: the row stays until the clock is past the run
// and the doubt, or the host starts again.
func TestAfterAClockSetBackTheRowStaysUntilTheClockIsPastTheRun(t *testing.T) {
	h := newHost(t)
	h.run("suspend", "nightly", sdkaction.OutcomeSucceeded)
	ran := h.time
	read := h.flagged(off(), true, "new", "")
	for _, at := range []time.Time{ran.Add(-3 * time.Hour), ran.Add(-3*time.Hour + 11*time.Minute), ran.Add(9 * time.Minute)} {
		h.time, read.AsOf = at, at
		h.sightings = []leftopen.Sighting{read}
		assert.Len(t, h.states(), 1, at)
	}
	h.time, read.AsOf = ran.Add(11*time.Minute), ran.Add(11*time.Minute)
	h.sightings = []leftopen.Sighting{read}
	h.states()
	assert.Empty(t, h.states())
}
