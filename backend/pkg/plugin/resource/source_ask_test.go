package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// askedSource answers what the plugin is asked for a person's refresh: each team on its own, and "" for a list that is asked for whole.
type askedSource struct {
	mu     sync.Mutex
	fails  map[string]error
	asked  []string
	memory bool
	// hold keeps each answer back until it is closed.
	hold chan struct{}
}

func (a *askedSource) say(fails map[string]error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.fails, a.asked = fails, nil
}

func (a *askedSource) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	asked := slices.Sorted(slices.Values(a.asked))
	a.asked = nil
	return asked
}

func newAskedRig(t *testing.T) (*audienceRig, *askedSource) {
	t.Helper()
	return newAskedRigOf(t, teamsCatalog)
}

func newAskedRigOf(t *testing.T, catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)) (*audienceRig, *askedSource) {
	t.Helper()
	rig := newAudienceRig(t, catalog)
	source := new(askedSource)
	rig.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if source.hold != nil {
			<-source.hold
		}
		source.mu.Lock()
		defer source.mu.Unlock()
		team := ""
		if values := request.Target.Scope[0].Values; values != nil {
			team = (*values)[0]
		}
		source.asked = append(source.asked, team)
		page := emptySourcePage()
		if source.memory {
			page.SourceRevision = nil
		}
		if failure := source.fails[team]; failure != nil {
			return resourcev2.SourcePage{}, failure
		}
		return page, nil
	}
	return rig, source
}

func forbidden() error { return resourcev2.NewError("FORBIDDEN", "no") }

// answerTeams answers an upstream with one row of each team that it was asked for, named after it.
func answerTeams(open scriptedSourceOpen, teams ...string) {
	rows := make([]resourcev2.SourceObservation, len(teams))
	for i, team := range teams {
		rows[i] = inTeam(open.request.Target, team, team)
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: rows}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
}

// recordedTeams is the list of every team that the host records and a page reads.
func (r *audienceRig) recordedTeams(ctx context.Context, t *testing.T) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	r.target.Target.Scope = teamScope()
	require.NoError(t, r.ctrl.sources.attachReadInterest(r.ingest(t)))
	view := r.openTeams(ctx, t, teamScope())
	opens := r.reads()
	require.Len(t, opens, 1)
	answerTeams(opens[0], "blue", "red")
	synctest.Wait()
	require.Equal(t, []string{"blue", "red"}, r.rows(t, view))
	return view, opens[0]
}

func TestARefreshOfAListWhoseRightWasTakenAwayTakesItsRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		view, upstream := rig.recordedTeams(ctx, t)
		time.Sleep(sourceRunRefreshInterval)

		source.say(map[string]error{"": forbidden()})
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		synctest.Wait()
		require.Equal(t, []string{""}, source.take(), "once, for the page and the record")
		require.Empty(t, rig.rows(t, view))
		require.Equal(t, viewdata.PhaseDenied, rig.phase(t, view))
		require.EqualValues(t, 1, rig.told(t, view).Answers)
		require.True(t, streamClosed(upstream), "another reader of the plugin's watch is no answer")
		require.Empty(t, rig.reads())

		// The right comes back: one refresh reads the rows again and follows them.
		time.Sleep(sourceRunRefreshInterval)
		source.say(nil)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		opens := rig.reads()
		require.Len(t, opens, 1)
		require.EqualValues(t, 1, rig.told(t, view).Answers, "the rows are on their way: the refusal is not the answer")
		answerTeams(opens[0], "blue")
		synctest.Wait()
		require.EqualValues(t, 2, rig.told(t, view).Answers)
		require.Equal(t, []string{"blue"}, rig.rows(t, view))
		upserted(opens[0], inTeam(opens[0].request.Target, "red", "red"))
		synctest.Wait()
		require.Equal(t, []string{"blue", "red"}, rig.rows(t, view))
	})
}

// Only a refusal takes rows away.
func TestARefreshThatIsNotAnsweredKeepsTheRowsAndFails(t *testing.T) {
	for name, failure := range map[string]error{
		"no answer":     context.DeadlineExceeded,
		"busy":          resourcev2.NewError("UNAVAILABLE", "try again"),
		"broken":        errors.New("500"),
		"no such reads": resourcev2.NewError("UNSUPPORTED", "no"),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, source := newAskedRig(t)
				_, ctx := rig.window(t)
				view, upstream := rig.recordedTeams(ctx, t)
				time.Sleep(sourceRunRefreshInterval)
				source.say(map[string]error{"": failure})
				require.Error(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
				synctest.Wait()
				require.Equal(t, []string{"blue", "red"}, rig.rows(t, view))
				require.Equal(t, viewdata.PhaseReady, rig.phase(t, view))
				require.False(t, streamClosed(upstream))
				require.Error(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID), "it is asked again at once")
			})
		})
	}
}

func TestARefusalCountsForTheScopeItWasAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		view := rig.openTeams(ctx, t, teamScope("blue", "green", "red"))
		opens := rig.reads()
		require.Len(t, opens, 1)
		answerTeams(opens[0], "blue", "green", "red")
		synctest.Wait()
		time.Sleep(sourceRunRefreshInterval)

		read := rig.sessionOf(view).confirmedAt()
		source.say(map[string]error{"green": forbidden()})
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		opens = rig.reads()
		require.Equal(t, []string{"blue", "green", "red"}, source.take())
		require.Len(t, opens, 1)
		require.Equal(t, teamScope("blue", "red"), opens[0].request.Target.Scope, "it is followed without what was refused")
		require.Equal(t, []string{"blue", "red"}, rig.rows(t, view), "the others stay while they are read")
		answerTeams(opens[0], "blue", "red")
		synctest.Wait()
		told := rig.told(t, view)
		require.Equal(t, &viewdata.RefusedScope{Dimension: "team", Values: []string{"green"}}, told.Refused)
		require.Equal(t, viewdata.CoveragePartial, lastBindingEvent(t, rig, view).State.Coverage)
		require.Equal(t, sourceRunRefreshInterval, lastBindingEvent(t, rig, view).State.AsOf.Sub(read), "the source confirmed the rows of the rest")

		// Another is refused, and one is not answered: what was refused stays so.
		time.Sleep(sourceRunRefreshInterval)
		source.say(map[string]error{"red": forbidden(), "green": context.DeadlineExceeded})
		require.Error(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		opens = rig.reads()
		require.Len(t, opens, 1)
		require.Equal(t, teamScope("blue"), opens[0].request.Target.Scope)
		answerTeams(opens[0], "blue")
		synctest.Wait()
		require.Equal(t, []string{"green", "red"}, rig.told(t, view).Refused.Values)

		// Both rights come back.
		time.Sleep(sourceRunRefreshInterval)
		source.say(nil)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		opens = rig.reads()
		require.Len(t, opens, 1)
		require.Equal(t, teamScope("blue", "green", "red"), opens[0].request.Target.Scope)
		answerTeams(opens[0], "blue", "green", "red")
		synctest.Wait()
		require.Equal(t, []string{"blue", "green", "red"}, rig.rows(t, view))
		require.Nil(t, rig.told(t, view).Refused)
		require.Equal(t, viewdata.CoverageComplete, lastBindingEvent(t, rig, view).State.Coverage)
	})
}

// A source that refuses one of several values fails as a whole: the list is opened again without that value.
func TestAListOfWhichASourceRefusesOneScopeIsOpenedWithoutIt(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "one", true: "all"}[all], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig, source := newAskedRig(t)
				_, ctx := rig.window(t)
				source.say(map[string]error{"green": forbidden()})
				if all {
					source.say(map[string]error{"green": forbidden(), "blue": forbidden()})
				}
				view := rig.openTeams(ctx, t, teamScope("blue", "green"))
				opens := rig.reads()
				require.Len(t, opens, 1)
				sourceSend(opens[0].stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "no"}})
				opens = rig.reads()
				if all {
					require.Empty(t, opens)
					require.Equal(t, viewdata.PhaseDenied, rig.phase(t, view))
					return
				}
				require.Len(t, opens, 1)
				require.Equal(t, teamScope("blue"), opens[0].request.Target.Scope)
				answerTeams(opens[0], "blue")
				synctest.Wait()
				require.Equal(t, []string{"blue"}, rig.rows(t, view))
				require.Equal(t, []string{"green"}, rig.told(t, view).Refused.Values)
			})
		})
	}
}

// A page that names no revision can be of the plugin's memory: the rows are not newer for it.
func TestAnAnswerThatNamesNoRevisionConfirmsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, source := newAskedRig(t)
		_, ctx := rig.window(t)
		view, _ := rig.recordedTeams(ctx, t)
		read := rig.sessionOf(view).confirmedAt()
		time.Sleep(sourceRunRefreshInterval)
		source.memory = true
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		synctest.Wait()
		require.Equal(t, read, lastBindingEvent(t, rig, view).State.AsOf)
		time.Sleep(sourceRunRefreshInterval)
		source.memory = false
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		synctest.Wait()
		require.Equal(t, 2*sourceRunRefreshInterval, lastBindingEvent(t, rig, view).State.AsOf.Sub(read))
	})
}

// Each connection of a list of several is asked for its own rows.
func TestARefreshOfSeveralConnectionsLeavesTheOthersAsTheyAre(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b", "c")
		var refuse sync.Map
		r.provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			failure, _ := refuse.Load(request.Target.Route.Connection)
			err, _ := failure.(error)
			return emptySourcePage(), err
		}
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "b", "c")), map[string]bool{}
		r.streamed()
		for _, connection := range []string{"a", "b", "c"} {
			snapshot(r.streams[connection], "web")
			require.NoError(t, r.ctrl.sources.attachReadInterest(r.ingestOf(t, connection)))
		}
		require.Equal(t, "a:ready[web]1 b:ready[web]1 c:ready[web]1", r.says(window, t, list, synced))
		time.Sleep(sourceRunRefreshInterval)

		refuse.Store("a", forbidden())
		require.NoError(t, r.arm.Refresh(window, list.ViewID))
		require.Equal(t, "a:accessLost b:ready[web]1 c:ready[web]1", r.says(window, t, list, synced))
		require.Empty(t, r.streamed())

		time.Sleep(sourceRunRefreshInterval)
		refuse.Store("b", context.DeadlineExceeded)
		require.Error(t, r.arm.Refresh(window, list.ViewID), "one was not answered")
		require.Equal(t, "a:denied b:ready[web]1 c:ready[web]1", r.says(window, t, list, synced))

		time.Sleep(sourceRunRefreshInterval)
		refuse.Clear()
		require.NoError(t, r.arm.Refresh(window, list.ViewID))
		require.Equal(t, []string{"a"}, r.streamed())
		snapshot(r.streams["a"], "web")
		require.Equal(t, "a:ready[web]1 b:ready[web]1 c:ready[web]1", r.says(window, t, list, synced))
	})
}

// ingestOf is the host's own interest in the list of a connection.
func (r *unionRig) ingestOf(t *testing.T, connection string) *sourceInterest {
	t.Helper()
	target := r.target
	defer func() { r.target = target }()
	r.target = admittedReadTarget(t, r.ctrl, "p1", connection, "native::Pod")
	return r.ingest(t)
}

// The host records what a page reads through the same source: the record ends with the right and goes on with it, after one refresh.
func TestARefreshEndsAndBringsBackTheRecordOfAList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newIngestRig(t, resourcev2.QueryScope{})
		started(rig.provider)
		var refused atomic.Bool
		rig.provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if refused.Load() {
				return resourcev2.SourcePage{}, forbidden()
			}
			return emptySourcePage(), nil
		}
		streams := func() []scriptedSourceOpen { return rig.answerPods(t) }
		said := func() GraphHistoryTypeState {
			for _, recorded := range rig.ingest.recording("p1", "conn-1").Types {
				if recorded.Type == "pods" {
					return recorded.State
				}
			}
			return ""
		}
		_, err := rig.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
		require.NoError(t, err)
		require.Len(t, streams(), 1)
		require.Equal(t, GraphHistoryTypeRecording, said())
		ctx := testInvocationContext()
		view, err := rig.ctrl.ViewArm().Open(ctx, resourcesBindingOf(admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "pods")), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, rig.ctrl.ViewArm().Sync(ctx, view.ViewID))
		require.Empty(t, streams(), "they read one source")
		time.Sleep(sourceRunRefreshInterval)

		refused.Store(true)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		require.Empty(t, streams())
		require.Equal(t, GraphHistoryTypeStopped, said())

		time.Sleep(sourceRunRefreshInterval)
		refused.Store(false)
		require.NoError(t, rig.ctrl.ViewArm().Refresh(ctx, view.ViewID))
		require.NotEmpty(t, streams())
		require.Equal(t, GraphHistoryTypeRecording, said())
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, view.ViewID))
	})
}

// answerPods answers the sources of pods that were opened with one row, and returns them.
func (r *ingestRig) answerPods(t *testing.T) []scriptedSourceOpen {
	t.Helper()
	time.Sleep(2 * sourceRetrySpacing)
	synctest.Wait()
	opens, _ := (&requesterSourceProvider{scriptedSourceProvider: r.provider.scriptedSourceProvider}).drain()
	opens = slices.DeleteFunc(opens, func(open scriptedSourceOpen) bool { return open.request.Target.Type != "pods" })
	for _, open := range opens {
		snapshot(open, "web")
	}
	synctest.Wait()
	return opens
}
