package resource

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type leftOpenRig struct {
	t       *testing.T
	ctrl    *controller
	session *sourceSession
	record  resourcev2.Record
	store   *leftopen.Store
	// setBack is how far the clock of the store was set back.
	setBack time.Duration
}

// newLeftOpenRig is a store over a real session: what it is told is what the session commits.
func newLeftOpenRig(t *testing.T) *leftOpenRig {
	t.Helper()
	ctrl, _, session, record, _, _ := observedProjectionFixture(t)
	session.opened = time.Now().Add(-time.Hour)
	session.hasSnapshot = true
	session.status.State = sourceStateFollowing
	connections, watch, err := LeftOpen(ctrl)
	require.NoError(t, err)
	value := sdkaction.Scalar{Kind: "bool", Bool: true}
	rig := &leftOpenRig{t: t, ctrl: ctrl, session: session, record: record}
	store := leftopen.Open(leftopen.Config{
		Now:         func() time.Time { return time.Now().Add(-rig.setBack) },
		Connections: connections,
		Descriptors: func(_ string, _ resourcev2.AccessRoute, _, id string) (sdkaction.Descriptor, bool) {
			if id == "suspend" {
				off := sdkaction.Scalar{Kind: "bool", Bool: true}
				return sdkaction.Descriptor{ID: id, ReversedBy: "resume", Availability: &sdkaction.Availability{
					Representation: record.Representation.ID, Reason: "no",
					When: []sdkaction.Condition{{Field: []string{"suspend"}, Op: sdkaction.ConditionNotEquals, Value: &off}},
				}}, true
			}
			return sdkaction.Descriptor{ID: id, Availability: &sdkaction.Availability{
				Representation: record.Representation.ID, Reason: "no",
				When: []sdkaction.Condition{{Field: []string{"suspend"}, Op: sdkaction.ConditionEquals, Value: &value}},
			}}, true
		},
	})
	t.Cleanup(store.Close)
	watch(store)
	rig.store = store
	return rig
}

func (r *leftOpenRig) suspend() {
	reference := r.record.Reference
	// The authority of the run is that of an earlier connect.
	reference.Address.Authority = "earlier"
	// The run began before the reads that the test opens after it, also on a clock as coarse as Windows'.
	observer := r.store.BindActionRun(context.Background(), actions.RunStart{
		RunID: "run", PluginID: "p1", Started: time.Now().Add(-time.Second), Dispatched: func() bool { return true },
		Request: resourcev2.ActionRequest{Route: r.session.target.Route, Reference: reference, Action: "suspend"},
	})
	observer.Finish(sdkaction.OutcomeSucceeded)
}

// readAfterTheRun makes the session's read one that began after the run ended, also on a clock as coarse as Windows', where the run that just ended and a read opened now get one instant, and that is not after it.
func (r *leftOpenRig) readAfterTheRun() {
	later := time.Now().Add(time.Second)
	r.session.opened = later
	r.session.confirmed.Store(later.UnixNano())
}

func (r *leftOpenRig) upsert(flag bool, incarnation string) {
	record := r.record
	record.Reference.Incarnation = &incarnation
	record.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"suspend": {Kind: "bool", Bool: flag}}}
	replaceObservedProjection(r.t, r.session, record)
}

func (r *leftOpenRig) states() []string {
	states := []string{}
	for _, row := range r.store.List().Entries {
		states = append(states, row.State)
	}
	return states
}

func TestASessionsCommitsOpenAndCloseWhatIsLeftOpen(t *testing.T) {
	rig := newLeftOpenRig(t)
	rig.suspend()
	require.Equal(t, []string{"not_read"}, rig.states(), "the record from before the run closes nothing")
	rig.upsert(true, "uid-pod")
	require.Equal(t, []string{"open"}, rig.states())
	rig.upsert(false, "uid-pod")
	require.Empty(t, rig.states())
}

func TestAReadThatBeganAfterTheRunClosesAtOnce(t *testing.T) {
	rig := newLeftOpenRig(t)
	revision := "1"
	rig.record.SourceRevision = &revision
	rig.upsert(false, "uid-pod")
	rig.suspend()
	revision = "2"
	rig.upsert(false, "uid-pod")
	rig.readAfterTheRun()
	require.Empty(t, rig.states())
}

// A cache of the plugin can answer a read that began after the run with what it held before.
func TestAReadWithTheRevisionFromBeforeTheRunIsNotNewer(t *testing.T) {
	rig := newLeftOpenRig(t)
	revision := "7"
	rig.record.SourceRevision = &revision
	rig.upsert(false, "uid-pod")
	rig.suspend()
	rig.readAfterTheRun()
	require.Equal(t, []string{"not_read"}, rig.states())
	revision = "9"
	rig.upsert(false, "uid-pod")
	require.Empty(t, rig.states())
}

// The list of a connection can be slow: a run does not wait for it.
func TestSendingARunDoesNotWaitForABusySession(t *testing.T) {
	rig := newLeftOpenRig(t)
	observer := rig.store.BindActionRun(context.Background(), actions.RunStart{
		RunID: "run", PluginID: "p1", Dispatched: func() bool { return true },
		Request: resourcev2.ActionRequest{Route: rig.session.target.Route, Reference: rig.record.Reference, Action: "suspend"},
	})
	rig.session.mu.Lock()
	defer rig.session.mu.Unlock()
	told, ok := observer.(interface{ Dispatched() })
	require.True(t, ok)
	told.Dispatched()
}

func TestARemovedOrReplacedObjectCloses(t *testing.T) {
	for _, change := range []string{"removed", "replaced", "not listed", "not listed, and another part is refused"} {
		t.Run(change, func(t *testing.T) {
			rig := newLeftOpenRig(t)
			rig.suspend()
			rig.session.mu.Lock()
			var err error
			switch change {
			case "removed":
				reference := rig.record.Reference
				_, err = rig.session.applyLocked(resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &reference}}}})
			case "not listed", "not listed, and another part is refused":
				if change != "not listed" {
					rig.session.refuseLocked("team", sourceRefusals{"other": {err: forbidden(), since: time.Now()}})
				}
				_, err = rig.session.applyLocked(resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: nil}})
				if err == nil {
					_, err = rig.session.applyLocked(sourceBoundary(resourcev2.EnumerationExhausted))
				}
			}
			rig.session.mu.Unlock()
			require.NoError(t, err)
			if change == "replaced" {
				rig.upsert(true, "another")
			}
			require.Empty(t, rig.states())
		})
	}
}

// Each entry is looked up by its key: the time does not grow with the records that a session holds.
func BenchmarkLeftOpenLook(b *testing.B) {
	for _, records := range []int{500, 50_000} {
		b.Run(strconv.Itoa(records), func(b *testing.B) {
			target := resourcev2.ReadTarget{Provider: "p", Authority: "a", Type: "pod", Route: resourcev2.AccessRoute{Connection: "c"}}
			session := &sourceSession{pluginID: "p1", target: target, ctx: context.Background(), hasSnapshot: true, members: map[string]sourceMember{}}
			session.status.State = sourceStateFollowing
			var watches []leftopen.Watch
			for i := range records {
				address := resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "pod", ID: strconv.Itoa(i)}
				key, err := resourcev2.AddressKey(address)
				require.NoError(b, err)
				session.members[key] = sourceMember{header: &sourceMemberHeader{reference: resourcev2.ResourceReference{Address: address}}}
				if i < 500 {
					watches = append(watches, leftopen.Watch{ID: key, Address: address})
				}
			}
			connections := leftOpenConnections{&controller{sources: &sourceCoordinator{sessions: map[string]*sourceSession{"s": session}}}}
			b.ReportAllocs()
			for b.Loop() {
				if len(connections.Look("p1", "c", watches)) != 500 {
					b.Fatal("not all found")
				}
			}
		})
	}
}

// A list that was opened soon after the run and follows its source confirms what it holds for as long as it follows.
func TestAFollowedListThatBeganSoonAfterTheRunStillCloses(t *testing.T) {
	rig := newLeftOpenRig(t)
	rig.upsert(false, "uid-pod")
	rig.suspend()
	rig.session.opened = time.Now().Add(2 * time.Minute)
	rig.session.confirmed.Store(rig.session.opened.UnixNano())
	rig.session.status.Continuity = resourcev2.ContinuityGapFree
	rig.ctrl.sources.now = func() time.Time { return time.Now().Add(3 * time.Minute) }
	require.Equal(t, []string{"not_read"}, rig.states(), "soon after the run")
	rig.ctrl.sources.now = func() time.Time { return time.Now().Add(8 * time.Hour) }
	require.Empty(t, rig.states())
}

// A follower that may have missed a change, or whose server is silent, confirms nothing now.
func TestAFollowerThatCannotVouchForItsRowsClosesNothing(t *testing.T) {
	for name, silence := range map[string]func(s *sourceSession, at time.Time){
		"best effort": func(s *sourceSession, _ time.Time) { s.status.Continuity = resourcev2.ContinuityBestEffort },
		"quiet server": func(s *sourceSession, at time.Time) {
			s.status.Continuity, s.quiet, s.answered = resourcev2.ContinuityGapFree, true, at
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newLeftOpenRig(t)
			rig.upsert(false, "uid-pod")
			rig.suspend()
			rig.session.opened = time.Now().Add(2 * time.Minute)
			rig.session.confirmed.Store(rig.session.opened.UnixNano())
			silence(rig.session, rig.session.opened)
			rig.ctrl.sources.now = func() time.Time { return time.Now().Add(8 * time.Hour) }
			require.Equal(t, []string{"not_read"}, rig.states())
		})
	}
}

// The sessions tell what is newer than a run by when it ended: a clock set back must not make a list of before it newer.
func TestAClockSetBackMakesNoOldListNewer(t *testing.T) {
	for _, continuity := range []string{resourcev2.ContinuityBestEffort, resourcev2.ContinuityGapFree} {
		t.Run(continuity, func(t *testing.T) {
			rig := newLeftOpenRig(t)
			rig.upsert(false, "uid-pod")
			rig.session.status.Continuity = continuity
			rig.session.confirmed.Store(rig.session.opened.UnixNano())
			rig.suspend()
			rig.setBack = 3 * time.Hour
			require.Equal(t, []string{"not_read"}, rig.states())
			require.Equal(t, []string{"not_read"}, rig.states())
		})
	}
}

// Whether the connection of an object that is left open reaches another system now is read with where a person last had it connected to.
func TestTheReachOfALeftOpenObjectSaysThatItsConnectionMoved(t *testing.T) {
	ctrl := newJoinedController()
	ctrl.acceptedTargets = map[string]map[string]string{"p1": {"c": "one", "stays": "two"}}
	ctrl.waitingMoves = map[[2]string]connectionMove{{"p1", "c"}: {target: "other", id: "move", cause: ""}}
	connections := leftOpenConnections{ctrl}
	require.Equal(t, leftopen.Reach{Target: "one", Moved: true}, connections.Reach("p1", "c"))
	require.Equal(t, leftopen.Reach{Target: "two", Moved: false}, connections.Reach("p1", "stays"))
}
