package actions

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A run goes on when the window that started it closes, before its plugin was ready or after, and another window of the host stops it once.
func TestAnotherWindowStopsARunWhoseWindowClosed(t *testing.T) {
	for name, early := range map[string]bool{"while it runs": false, "before it was ready": true} {
		t.Run(name, func(t *testing.T) {
			sent, ready := make(chan struct{}), make(chan struct{})
			stopped := make(chan struct{})
			service, _, provider, _ := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(ctx context.Context, out chan<- actionStreamEvent) error {
				close(sent)
				<-ready
				out <- actionStreamEvent{Type: sdkaction.EventReady}
				select {
				case <-stopped:
					out <- actionStreamEvent{Type: sdkaction.EventCancelled}
				case <-ctx.Done():
				}
				return ctx.Err()
			})
			controller, ok := service.controller.(pageStreamController)
			require.True(t, ok)
			first, second := &commandTestWindow{id: 1}, &commandTestWindow{id: 2}
			realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
				add(first)
				add(second)
			}))
			records, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil, hostactivity.WithHostWindows(realm))
			require.NoError(t, err)
			controller.hub.SetRecorder(NewRecorder(records, nil, nil))
			t.Cleanup(func() {
				controller.hub.Runs().StopAll()
				require.NoError(t, records.Shutdown())
			})
			windows := invocation.NewAuthenticatedWindows(realm)
			service = NewService(controller, windows, nil, NewHostCatalog())
			call := func(window application.Window) context.Context {
				return invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
			}

			request := pageLaneRequestJSON(t, nil)
			answered := make(chan error, 1)
			go func() {
				_, runErr := service.Run(call(first), "p1", laneRun, request)
				answered <- runErr
			}()
			receiveConsentTest(t, sent)
			if early {
				first.closing(nil)
				close(ready)
			} else {
				close(ready)
				require.NoError(t, receiveConsentTest(t, answered))
				first.closing(nil)
			}
			requireOneState(t, records, "running")

			front := hostactivity.FrontendService{Service: records, Realm: windows, Stops: controller.hub.Stops()}
			id := records.Snapshot().Records[0].ID
			_, err = front.RequestCancellation(call(second), id)
			require.Error(t, err)
			asked, err := front.AskStop(call(second), id)
			require.NoError(t, err)
			require.True(t, asked.Apart, "another window started it")
			require.Empty(t, provider.stops)
			for range 2 {
				answer, stopErr := front.StopRun(call(second), id, asked.ID)
				require.NoError(t, stopErr)
				require.NotNil(t, answer.Record)
			}
			require.Equal(t, id, receiveConsentTest(t, provider.stops))
			require.Empty(t, provider.stops)
			close(stopped)
			requireOneState(t, records, "cancelled")
			require.Equal(t, hostactivity.StoppedByPerson, records.Snapshot().Records[0].Presentation.Message)
		})
	}
}

type stopsRig struct {
	*askedRig
	stops *Stops
	other context.Context
	yes   bool
	by    hostactivity.StopCaller
}

func newStopsRig(t *testing.T) *stopsRig {
	t.Helper()
	rig := &stopsRig{askedRig: newAskedRig(t, sdkaction.EffectWrite, false), yes: true, by: hostactivity.StopCaller{OfHost: true, Elsewhere: false, Watching: false}}
	rig.stops = rig.hub.Stops()
	rig.hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, question access.Confirmation) (bool, error) {
		rig.apart++
		require.Equal(t, "Stop “Copy”?", question.Title)
		require.Equal(t, "web", question.Subject.Name)
		require.False(t, question.ProviderDeclared)
		return rig.yes, nil
	})))
	rig.window = invocation.NewScope(invocation.KindWindow).Context(t.Context())
	rig.other = invocation.NewScope(invocation.KindWindow).Context(t.Context())
	return rig
}

func stopRecord(id string) *hostactivity.Record {
	var record hostactivity.Record
	record.ID, record.Presentation.Title = id, "Copy"
	record.Source.PluginID, record.Source.ConnectionID = pipelineGuardPlugin, "conn-1"
	record.Source.Resource = &resourcev2.ResourceNavigationIntent{Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Type: "widget", ID: "web"}}}
	return &record
}

// ask is the question of a run, and answer what its yes came to.
func (r *stopsRig) ask(ctx context.Context, t *testing.T, id string) *hostactivity.StopQuestion {
	t.Helper()
	question, err := r.stops.AskStop(ctx, stopRecord(id), r.by)
	require.NoError(t, err)
	return &question
}

func (r *stopsRig) answer(ctx context.Context, t *testing.T, id, question string) hostactivity.StopVerdict {
	t.Helper()
	verdict, err := r.stops.AnswerStop(ctx, stopRecord(id), r.by, question)
	require.NoError(t, err)
	return verdict
}

func TestAYesToAStopIsGoodForItsRunInItsWindowOnce(t *testing.T) {
	rig := newStopsRig(t)
	question := rig.ask(rig.window, t, "one")
	require.False(t, question.Apart)
	require.False(t, rig.answer(rig.window, t, "two", question.ID).Yes, "another run")
	question = rig.ask(rig.window, t, "one")
	require.False(t, rig.answer(rig.other, t, "one", question.ID).Yes, "another window")
	require.True(t, rig.answer(rig.window, t, "one", question.ID).Yes)
	again := rig.answer(rig.window, t, "one", question.ID)
	require.False(t, again.Yes, "it is spent")
	require.NotNil(t, again.Question)
	require.Zero(t, rig.apart)
}

func TestABurstOfStopsIsAskedInAWindowOfTheHosts(t *testing.T) {
	rig := newStopsRig(t)
	questions := make([]string, pageBurstLimit+1)
	for i := range questions {
		questions[i] = rig.ask(rig.window, t, strconv.Itoa(i)).ID
	}
	for i, question := range questions[:pageBurstLimit] {
		require.True(t, rig.answer(rig.window, t, strconv.Itoa(i), question).Yes)
	}
	require.Zero(t, rig.apart)
	require.True(t, rig.ask(rig.window, t, "next").Apart, "the window is told before it asks")
	rig.yes = false
	last := rig.answer(rig.window, t, strconv.Itoa(pageBurstLimit), questions[pageBurstLimit])
	require.Equal(t, hostactivity.StopVerdict{Yes: false, Question: nil}, last, "the person said no")
	require.Equal(t, 1, rig.apart)
	require.False(t, rig.ask(rig.other, t, "elsewhere").Apart, "another window has its own")
}

func TestAStopIsAskedApartWhileAPluginWithoutABackendRunsCode(t *testing.T) {
	rig := newStopsRig(t)
	early := rig.ask(rig.window, t, "one")
	rig.hub.SetUnbackedUI(func() bool { return true })
	require.True(t, rig.answer(rig.window, t, "one", early.ID).Yes)
	require.Equal(t, 1, rig.apart)
	question := rig.ask(rig.window, t, "two")
	require.True(t, question.Apart)
	rig.hub.SetUnbackedUI(nil)
	require.True(t, rig.answer(rig.window, t, "two", question.ID).Yes)
	require.Equal(t, 2, rig.apart, "a question said to be asked apart is asked apart")
}

func TestOnlyAWindowIsAskedAboutAStop(t *testing.T) {
	rig := newStopsRig(t)
	for name, scope := range map[string]*invocation.Scope{"agent": invocation.ForAgent("session"), "plugin": invocation.ForPlugin("p1")} {
		_, err := rig.stops.AskStop(scope.Context(t.Context()), stopRecord("one"), rig.by)
		require.Error(t, err, name)
		verdict, err := rig.stops.AnswerStop(scope.Context(t.Context()), stopRecord("one"), rig.by, "")
		require.Error(t, err, name)
		require.Equal(t, hostactivity.StopVerdict{Yes: false, Question: nil}, verdict)
	}
}

func TestTheRunOfAnotherWindowIsAskedInAWindowOfTheHosts(t *testing.T) {
	rig := newStopsRig(t)
	rig.by.Elsewhere = true
	question := rig.ask(rig.window, t, "one")
	require.True(t, question.Apart)
	rig.yes = false
	require.Equal(t, hostactivity.StopVerdict{Yes: false, Question: nil}, rig.answer(rig.window, t, "one", question.ID))
	rig.yes = true
	require.True(t, rig.answer(rig.window, t, "one", rig.ask(rig.window, t, "one").ID).Yes)
	require.Equal(t, 2, rig.apart, "one question for each press")

	// A served page has no window of the host's: its dialog is what asks.
	rig.by = hostactivity.StopCaller{OfHost: false, Elsewhere: false, Watching: false}
	served := rig.ask(rig.window, t, "two")
	require.False(t, served.Apart)
	require.True(t, rig.answer(rig.window, t, "two", served.ID).Yes)
	require.Equal(t, 2, rig.apart)
}

func TestTheQuestionOfAStopSaysWhatGoesOn(t *testing.T) {
	stops := newAskedRig(t, sdkaction.EffectWrite, false).hub.Stops()
	says := func(effect string, size int) []string {
		record := stopRecord("one")
		record.Task = &sdkactivity.Task{CancelEffect: effect}
		record.BatchSize = size
		c := stops.confirmation(stopTarget(record), record)
		return []string{c.Title, c.TitleParts[0].Text, c.Message, c.Label}
	}
	require.Equal(t, []string{"Stop “Copy”?", "Stop ", "What is done stays.", "Stop"}, says("stop", 0))
	require.Equal(t, []string{"Stop “Copy”?", "Stop ", "What has begun goes on.", "Stop"}, says("detach", 3))
}

// A stop that only ends the watching changes nothing: nobody is asked, in the window that started the run and in any other, in a burst and beside a plugin
// without a backend. Each other stop has its question in the same places.
func TestAStopThatOnlyEndsTheWatchingAsksNothing(t *testing.T) {
	for name, set := range map[string]func(*stopsRig){
		"its own window":              func(*stopsRig) {},
		"another window":              func(rig *stopsRig) { rig.by.Elsewhere = true },
		"a served page":               func(rig *stopsRig) { rig.by.OfHost = false },
		"beside code with no backend": func(rig *stopsRig) { rig.hub.SetUnbackedUI(func() bool { return true }) },
		"a burst": func(rig *stopsRig) {
			for range pageBurstLimit {
				rig.hub.burst(rig.window)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newStopsRig(t)
			set(rig)
			rig.by.Watching = true
			question := rig.ask(rig.window, t, "one")
			require.Equal(t, hostactivity.StopQuestion{ID: "", Apart: false, None: true}, *question)
			require.True(t, rig.answer(rig.window, t, "one", question.ID).Yes)
			require.Zero(t, rig.apart)

			rig.by.Watching = false
			question = rig.ask(rig.window, t, "two")
			require.False(t, question.None)
			require.NotEmpty(t, question.ID)
			require.False(t, rig.answer(rig.window, t, "two", "").Yes, "no question is no yes")
		})
	}
}

// Of a plugin that calls the stop of its action harmless, the host is as good as its word: its cancel is not called, and what is left without a watcher is its
// own stream. Another window needs no question for that, and the way that a plugin reaches still stops nothing there.
func TestAnotherWindowEndsTheWatchingOfARunAtOnce(t *testing.T) {
	left := make(chan struct{})
	service, _, provider, _ := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(ctx context.Context, out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		<-ctx.Done()
		close(left)
		return ctx.Err()
	})
	controller, ok := service.controller.(pageStreamController)
	require.True(t, ok)
	declared := provider.list
	provider.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		list, err := declared(ctx, route, typ)
		list = slices.Clone(list)
		list[0].Cancellation = sdkaction.CancellationDetach
		return list, err
	}
	first, second := &commandTestWindow{id: 1}, &commandTestWindow{id: 2}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
		add(first)
		add(second)
	}))
	records, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil, hostactivity.WithHostWindows(realm))
	require.NoError(t, err)
	controller.hub.SetRecorder(NewRecorder(records, nil, nil))
	t.Cleanup(func() {
		controller.hub.Runs().StopAll()
		require.NoError(t, records.Shutdown())
	})
	windows := invocation.NewAuthenticatedWindows(realm)
	service = NewService(controller, windows, nil, NewHostCatalog())
	call := func(window application.Window) context.Context {
		return invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	}
	request := pageLaneRequestJSON(t, nil)
	ran, err := service.Run(call(first), "p1", laneRun, request)
	require.NoError(t, err)
	controller.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		t.Error("the person was asked")
		return false, nil
	})))
	front := hostactivity.FrontendService{Service: records, Realm: windows, Stops: controller.hub.Stops()}
	_, err = front.RequestCancellation(call(second), ran.ActivityID)
	require.Error(t, err)
	question, err := front.AskStop(call(second), ran.ActivityID)
	require.NoError(t, err)
	require.True(t, question.None)
	answer, err := front.StopRun(call(second), ran.ActivityID, question.ID)
	require.NoError(t, err)
	require.NotNil(t, answer.Record)
	receiveConsentTest(t, left)
	requireOneState(t, records, "cancelled")
	require.True(t, records.Snapshot().Records[0].Unfollowed)
	require.Empty(t, provider.stops, "the plugin's cancel was called")
}

// The window draws this very request: consent-ui/ActionConfirm.test.tsx.
func TestTheStopOfARunOnABorrowedConnectionNamesTheLenders(t *testing.T) {
	stops := newAskedRig(t, sdkaction.EffectWrite, false).hub.Stops()
	record := stopRecord("one")
	record.Task = &sdkactivity.Task{CancelEffect: "stop"}
	record.Source.ConnectionID = ""
	record.Lender = &sdkactivity.Source{PluginID: "beta", ConnectionID: "north"}
	c := stops.confirmation(stopTarget(record), record)
	require.Equal(t, access.ConnectionRef{Plugin: "beta", Connection: "north"}, c.Connection)
	c.ID, c.SessionID, c.InvocationID = "question", "session", "invocation"
	encoded, err := json.MarshalIndent(c, "", "  ")
	require.NoError(t, err)
	want, err := os.ReadFile("testdata/stop-borrowed.json")
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(encoded))
}
