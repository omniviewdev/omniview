package activity

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// closableWindow is a window of the host that a test can close.
type closableWindow struct {
	activityTestWindow
	closing func(*application.WindowEvent)
}

func (w *closableWindow) OnWindowEvent(_ events.WindowEventType, closing func(*application.WindowEvent)) func() {
	w.closing = closing
	return func() {}
}

const saidYes = "the question of the run"

// judge says yes to the answer of its question, and is told of each stop that it was asked about.
type judge func(record *Record)

func (j judge) JudgeStop(_ context.Context, record *Record, question string) (StopVerdict, error) {
	if j != nil {
		j(record)
	}
	if question != saidYes {
		return StopVerdict{Yes: false, Question: &StopQuestion{ID: saidYes, Apart: false}}, nil
	}
	return StopVerdict{Yes: true, Question: nil}, nil
}

type hostWindowsFixture struct {
	service  *Service
	frontend *FrontendService
	realm    *invocation.WindowRealm
	first    *closableWindow
	// starter and other are calls of two windows of the host.
	starter, other context.Context
}

func newHostWindowsFixture(t *testing.T) *hostWindowsFixture {
	t.Helper()
	s, _ := newActionBaselineService(t)
	first, second := &closableWindow{activityTestWindow: activityTestWindow{id: 1}}, &closableWindow{activityTestWindow: activityTestWindow{id: 2}}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
		add(first)
		add(second)
	}))
	s.hostWindows = realm
	call := func(window application.Window) context.Context {
		return invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	}
	return &hostWindowsFixture{
		service: s, frontend: &FrontendService{Service: s, Realm: realm, Stops: judge(nil)}, realm: realm, first: first, starter: call(first), other: call(second),
	}
}

// stop is a stop that the person at a window said yes to.
func (f *hostWindowsFixture) stop(ctx context.Context, id string) (Record, error) {
	answer, err := f.frontend.StopRun(ctx, id, saidYes)
	if err != nil {
		return Record{}, err
	}
	return *answer.Record, nil
}

// started is a run that the first window started, with the stop of its plugin.
func (f *hostWindowsFixture) started(t *testing.T, stop func() error) sdk.Record {
	t.Helper()
	attempt := beginNativeStreamingAttempt(t, f.service)
	caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(f.realm).Context(f.starter), t)
	require.NoError(t, f.service.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
	reportNativeAttemptRunning(t, f.service, attempt)
	return attempt
}

func (f *hostWindowsFixture) cancellation(ctx context.Context, t *testing.T, id string) string {
	t.Helper()
	view, err := f.frontend.Snapshot(ctx)
	require.NoError(t, err)
	return nativeActionView(t, view, id).Task.Cancellation
}

func TestAnyWindowOfTheHostStopsARunOnce(t *testing.T) {
	f := newHostWindowsFixture(t)
	calls := 0
	attempt := f.started(t, func() error { calls++; return nil })
	require.Equal(t, cancellationAvailable, f.cancellation(f.other, t, attempt.ID))

	for _, window := range []context.Context{f.other, f.starter, f.other} {
		record, err := f.stop(window, attempt.ID)
		require.NoError(t, err)
		require.Equal(t, cancellationRequested, record.Task.Cancellation)
	}
	require.Equal(t, 1, calls)
	require.Equal(t, cancellationRequested, f.cancellation(f.starter, t, attempt.ID))

	finishNativeAttempt(t, f.service, attempt, stateSucceeded)
	_, err := f.stop(f.other, attempt.ID)
	require.Error(t, err, "a run that has ended has nothing to stop")
	require.Equal(t, 1, calls)
}

func TestAnyWindowOfTheHostHearsThatARunCanBeStopped(t *testing.T) {
	f := newHostWindowsFixture(t)
	sub, err := f.frontend.Subscribe(f.other)
	require.NoError(t, err)
	_, err = f.frontend.Attach(f.other, sub.ID)
	require.NoError(t, err)
	var heard []string
	f.service.emit = func(_ string, change Change) {
		for _, record := range change.Records {
			heard = append(heard, record.Task.Cancellation)
		}
	}
	attempt := f.started(t, func() error { return nil })
	_, err = f.stop(f.starter, attempt.ID)
	require.NoError(t, err)
	require.Equal(t, []string{cancellationUnsupported, cancellationAvailable, cancellationRequested}, heard)
}

func TestTwoWindowsThatStopAtTheSameMomentStopOnce(t *testing.T) {
	f := newHostWindowsFixture(t)
	calls := make(chan struct{}, 2)
	attempt := f.started(t, func() error { calls <- struct{}{}; return nil })
	answers := make(chan error, 2)
	for _, window := range []context.Context{f.starter, f.other} {
		go func() {
			_, err := f.stop(window, attempt.ID)
			answers <- err
		}()
	}
	require.NoError(t, <-answers)
	require.NoError(t, <-answers)
	require.Len(t, calls, 1)
}

func TestAClosedWindowLeavesItsRunToTheOthers(t *testing.T) {
	for name, closed := range map[string]bool{"before the run was ready": true, "while it runs": false} {
		t.Run(name, func(t *testing.T) {
			f := newHostWindowsFixture(t)
			calls := 0
			stop := func() error { calls++; return nil }
			caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(f.realm).Context(f.starter), t)
			attempt := beginNativeStreamingAttempt(t, f.service)
			if closed {
				f.first.closing(nil)
			}
			require.NoError(t, f.service.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
			reportNativeAttemptRunning(t, f.service, attempt)
			if !closed {
				f.first.closing(nil)
			}
			require.Equal(t, cancellationAvailable, f.cancellation(f.other, t, attempt.ID))
			_, err := f.stop(f.starter, attempt.ID)
			require.Error(t, err, "a closed window stops nothing")
			require.Zero(t, calls)
			_, err = f.stop(f.other, attempt.ID)
			require.NoError(t, err)
			require.Equal(t, 1, calls)
		})
	}
}

// A stop that the plugin refused can be asked for again, though the window that asked has closed.
func TestARefusedStopIsOfferedAgainAfterItsWindowClosed(t *testing.T) {
	f := newHostWindowsFixture(t)
	refusal := errors.New("not now")
	attempt := f.started(t, func() error {
		f.first.closing(nil)
		return refusal
	})
	_, err := f.stop(f.starter, attempt.ID)
	require.ErrorIs(t, err, refusal)
	require.Equal(t, cancellationAvailable, f.cancellation(f.other, t, attempt.ID))
}

func TestOnlyTheHostsInterfaceStopsTheRunOfAnotherWindow(t *testing.T) {
	f := newHostWindowsFixture(t)
	attempt := f.started(t, func() error { t.Error("a refused stop ran"); return nil })

	_, err := f.frontend.RequestCancellation(f.other, attempt.ID)
	require.Error(t, err, "what a plugin reaches stops no run of another window")

	agent := invocation.ForAgent(actorTestSession).Context(t.Context())
	_, err = f.stop(agent, attempt.ID)
	require.Error(t, err, "an agent has no window")
	fallback := context.WithValue(agent, application.WindowKey, application.Window(f.first))
	_, err = f.stop(fallback, attempt.ID)
	require.Error(t, err, "the window that Wails falls back to is not the caller's")

	elsewhere := invocation.NewWindowRealm(nil)
	page := &FrontendService{Service: f.service, Realm: elsewhere}
	_, err = page.StopRun(f.other, attempt.ID, saidYes)
	require.Error(t, err, "a window that this host did not make is not its own")

	_, err = f.service.RequestCancellation(attempt.ID)
	require.Error(t, err)
}

func TestAnyWindowOfTheHostStopsABatch(t *testing.T) {
	f := newHostWindowsFixture(t)
	calls := 0
	caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(f.realm).Context(f.starter), t)
	parent, children, err := f.service.BeginUserActionBatchForCaller(nativeAttemptOwner, caller, taskSpec("Batch"),
		[]sdk.Spec{taskSpec("First")}, func() error { calls++; return nil })
	require.NoError(t, err)
	require.Equal(t, cancellationAvailable, f.cancellation(f.other, t, parent.ID))
	_, err = f.stop(f.other, children[0].ID)
	require.Error(t, err)
	for _, window := range []context.Context{f.other, f.starter} {
		_, err = f.stop(window, parent.ID)
		require.NoError(t, err)
	}
	require.Equal(t, 1, calls)

	unowned, _, err := f.service.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"), []sdk.Spec{taskSpec("First")}, func() error { return nil })
	require.NoError(t, err)
	require.Equal(t, cancellationUnsupported, f.cancellation(f.other, t, unowned.ID))
	_, err = f.stop(f.other, unowned.ID)
	require.Error(t, err, "a batch that no window started has no stop for one")
}

func TestTheRecordSaysThatAPersonStoppedTheRun(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stopped bool
		state   string
		says    string
	}{
		{"stopped", true, stateCancelled, StoppedByPerson},
		{"ended by itself", false, stateCancelled, "Waiting for 4 objects."},
		{"done before the stop", true, stateSucceeded, "Waiting for 4 objects."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHostWindowsFixture(t)
			attempt := f.started(t, func() error { return nil })
			if tc.stopped {
				_, err := f.stop(f.other, attempt.ID)
				require.NoError(t, err)
			}
			said := resourcev2.ActivityPresentation{Title: attempt.Presentation.Title, Message: "Waiting for 4 objects."}
			record, err := f.service.FinishOwnedTask(nativeAttemptOwner, sdk.FinishTaskRequest{ID: attempt.ID, State: tc.state, Presentation: &said})
			require.NoError(t, err)
			require.Equal(t, tc.says, record.Presentation.Message)
			if tc.says == StoppedByPerson {
				require.Equal(t, "Last message: Waiting for 4 objects.", record.Presentation.Details)
			}
		})
	}
}

func TestAStopOfTheHostsInterfaceIsAskedFirst(t *testing.T) {
	f := newHostWindowsFixture(t)
	calls, asked := 0, 0
	f.frontend.Stops = judge(func(*Record) { asked++ })
	attempt := f.started(t, func() error { calls++; return nil })
	for _, window := range []context.Context{f.starter, f.other} {
		answer, err := f.frontend.StopRun(window, attempt.ID, "")
		require.NoError(t, err)
		require.Equal(t, StopAnswer{Record: nil, Question: &StopQuestion{ID: saidYes, Apart: false}}, answer)
	}
	require.Zero(t, calls)
	_, err := f.stop(f.other, attempt.ID)
	require.NoError(t, err)
	require.Equal(t, 1, calls)

	before := asked
	_, err = f.frontend.StopRun(f.starter, attempt.ID, "")
	require.NoError(t, err)
	finishNativeAttempt(t, f.service, attempt, stateCancelled)
	_, err = f.frontend.StopRun(f.starter, attempt.ID, "")
	require.Error(t, err)
	require.Equal(t, before, asked, "nobody is asked about a run that is stopping or has ended")
}

func TestAHostThatCannotAskStopsNothing(t *testing.T) {
	f := newHostWindowsFixture(t)
	f.frontend.Stops = nil
	attempt := f.started(t, func() error { t.Error("a stop that nobody was asked about ran"); return nil })
	_, err := f.frontend.StopRun(f.other, attempt.ID, saidYes)
	require.Error(t, err)
}
