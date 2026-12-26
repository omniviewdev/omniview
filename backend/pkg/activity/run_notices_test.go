package activity

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How a window that asks is had by the person.
func hidden() windowView  { return windowView{visible: false, focused: false} }
func visible() windowView { return windowView{visible: true, focused: false} }
func focused() windowView { return windowView{visible: true, focused: true} }

func aWindow() invocation.Principal { return invocation.NewScope(invocation.KindWindow).Principal() }

func endedRun(t *testing.T, s *Service, starter invocation.Principal) string {
	t.Helper()
	id := beginRunTask(t, s)
	s.StartedIn(id, starter)
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	return id
}

func mine(ids ...string) NoticeTurns  { return NoticeTurns{Mine: ids, Later: []string{}} }
func later(ids ...string) NoticeTurns { return NoticeTurns{Mine: []string{}, Later: ids} }
func none() NoticeTurns               { return NoticeTurns{Mine: []string{}, Later: []string{}} }

func TestTheWindowThatStartedARunTellsOfIt(t *testing.T) {
	s, _ := testService(t)
	starter, other := aWindow(), aWindow()
	id := endedRun(t, s, starter)
	require.Equal(t, later(id), s.takeNotices([]string{id}, false, focused(), other), "the focus of another window does not take it")
	require.Equal(t, mine(id), s.takeNotices([]string{id}, false, visible(), starter))
	for _, window := range []invocation.Principal{starter, other} {
		require.Equal(t, none(), s.takeNotices([]string{id}, false, focused(), window), "it is told once, also after a reload")
	}
}

func TestWithoutItsWindowTheFocusedOneTells(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := testService(t)
		defer func() { require.NoError(t, s.Shutdown()) }()
		one, two := aWindow(), aWindow()
		id := endedRun(t, s, invocation.Principal{})
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, visible(), one))
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), two))
		require.Equal(t, none(), s.takeNotices([]string{id}, false, focused(), one))

		id = endedRun(t, s, invocation.Principal{})
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, visible(), one))
		time.Sleep(focusWait)
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, visible(), two), "with the person in another app, one of them tells")

		id = endedRun(t, s, one)
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, focused(), two))
		time.Sleep(starterWait)
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), two), "a window that does not come does not lose it")
	})
}

func TestAWindowThatIsGoneTellsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pages := map[string]application.Window{"a": &batchPageWindow{batchTestWindow: batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: 1}}, client: "a"}}
		var closed atomic.Bool
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(client string) application.Window {
			if !closed.Load() {
				return pages[client]
			}
			return nil
		}, time.Second))
		starter := realm.ScopeForWindow(pages["a"]).Principal()
		s, _ := testService(t)
		defer func() { require.NoError(t, s.Shutdown()) }()
		id := endedRun(t, s, starter)
		closed.Store(true)
		time.Sleep(3 * time.Second)
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), aWindow()))
	})
}

func TestAQuestionAndAnEndAreToldEachOnce(t *testing.T) {
	s, _ := testService(t)
	window := aWindow()
	id := beginRunTask(t, s)
	require.Equal(t, none(), s.takeNotices([]string{id, "gone"}, true, focused(), window), "it asks nothing")
	require.Equal(t, none(), s.takeNotices([]string{id}, false, focused(), window), "it has not ended")
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, id, "question", 1))
	require.Equal(t, mine(id), s.takeNotices([]string{id}, true, focused(), window))
	require.Equal(t, none(), s.takeNotices([]string{id}, true, focused(), window))
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), window))
}

// A run that stalls and goes on again and again is told of once, and its end on its own.
func TestAStallIsToldOnce(t *testing.T) {
	s, _ := testService(t)
	window := aWindow()
	id := beginRunTask(t, s)
	stands := func(state resourcev2.ActivityState, reason string) {
		reportRun(t, s, id, &resourcev2.ActivityRun{Groups: []resourcev2.ActivityGroup{{ID: "g", Title: "G", State: state, Reason: reason}}})
	}
	stands(resourcev2.ActivityBlocked, "DisruptionBudget")
	require.Equal(t, none(), s.takeNotices([]string{id}, false, focused(), window), "it waits for something")
	stands(resourcev2.ActivityBlocked, reasonStalled)
	require.Equal(t, none(), s.takeNotices([]string{id}, true, focused(), window), "it asks nothing")
	require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), window))
	stands(resourcev2.ActivityRunning, "")
	stands(resourcev2.ActivityBlocked, reasonStalled)
	require.Equal(t, none(), s.takeNotices([]string{id}, false, focused(), window))
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), window))
}

// The host that stops while a run is stalled does not know how it ends, which is no failure.
func TestARunThatWasStalledAtARestartIsUnknown(t *testing.T) {
	s, root := testService(t)
	require.NoError(t, s.ActivateProducer(checkpointOwner))
	id := beginRunTask(t, s)
	reportRun(t, s, id, &resourcev2.ActivityRun{Groups: []resourcev2.ActivityGroup{{ID: "g", Title: "G", State: resourcev2.ActivityBlocked, Reason: reasonStalled}}})
	s.writeRuns()

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	record := reopened.state.Records[id].Record
	require.Equal(t, stateUnknown, record.Task.State)
	got, ok := reopened.Run(id)
	require.True(t, ok)
	require.Equal(t, resourcev2.ActivityBlocked, got.Run.Groups[0].State)
}

// The window of a run is in nothing that is told or written, and is forgotten with the record.
func TestTheWindowOfARunIsToldToNobody(t *testing.T) {
	s, root := testService(t)
	var changes []Change
	watchActionBaseline(t, s, func(_ string, change Change) { changes = append(changes, change) })
	window := aWindow()
	id := endedRun(t, s, window)
	told, err := json.Marshal([]any{s.Snapshot(), changes})
	require.NoError(t, err)
	require.NotContains(t, string(told), window.Owner())
	s.writeRuns()
	require.NotContains(t, stateFiles(t, root), window.Owner())
	require.NoError(t, s.ClearHistory())
	require.Empty(t, s.runNotices)
	s.StartedIn(id, window)
	require.Empty(t, s.runNotices)
}

func TestOnlyAWindowTakesNotices(t *testing.T) {
	s, _ := testService(t)
	f := &FrontendService{Service: s, Realm: invocation.NewScope(invocation.KindWindow)}
	_, err := f.TakeNotices(t.Context(), nil, false, true, true)
	require.Error(t, err)
	_, err = f.TakeNotices(frontendCaller(1), make([]string, maxNoticeRuns+1), false, true, true)
	require.ErrorIs(t, err, ErrLimit)
}

// A notice in a window that nobody can see is told to nobody.
func TestAHiddenWindowLeavesItsNoticeToOneInSight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := testService(t)
		defer func() { require.NoError(t, s.Shutdown()) }()
		starter, other := aWindow(), aWindow()

		id := endedRun(t, s, starter)
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, hidden(), starter))
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, focused(), other), "at once")

		id = endedRun(t, s, starter)
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, focused(), other), "the window that started it has not said that it is hidden")
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, hidden(), starter))
		time.Sleep(focusWait)
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, visible(), other), "one that is in sight will do")

		id = endedRun(t, s, starter)
		for _, window := range []invocation.Principal{starter, other} {
			require.Equal(t, later(id), s.takeNotices([]string{id}, false, hidden(), window))
		}
		time.Sleep(time.Hour)
		require.Equal(t, later(id), s.takeNotices([]string{id}, false, hidden(), other), "it waits for a window in sight, however long")
		require.Equal(t, mine(id), s.takeNotices([]string{id}, false, visible(), starter))
	})
}

// A run works from the answer to its question on. A window that comes later is told so too, and no file has it.
func TestARunSaysWhenItsQuestionWasAnswered(t *testing.T) {
	s, root := testService(t)
	view := func() Record {
		t.Helper()
		require.Len(t, s.Snapshot().Records, 1)
		return s.Snapshot().Records[0]
	}
	id := beginRunTask(t, s)
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, id, "question", 1))
	require.Empty(t, view().AnsweredAt)
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, id, "", 1))
	answered := view().AnsweredAt
	require.False(t, newer(view().CreatedAt, answered))
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: stateFailed})
	require.NoError(t, err)
	require.NotEmpty(t, answered)
	require.Equal(t, answered, view().AnsweredAt)
	s.writeRuns()
	require.NotContains(t, stateFiles(t, root), "answered")
	require.NoError(t, s.ClearHistory())
	require.Empty(t, s.answered)
}
