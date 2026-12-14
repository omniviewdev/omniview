package actions

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type controlledActionTimer struct {
	stopped bool
	fn      func()
}

func (timer *controlledActionTimer) Stop() bool {
	was := !timer.stopped
	timer.stopped = true
	return was
}

func TestActionRegistryExpiryReleasesOwnershipAndWork(t *testing.T) {
	registry := newRuns(nil)
	defer registry.StopAll()
	var timers []*controlledActionTimer
	registry.afterFunc = func(_ time.Duration, fn func()) actionTimer {
		timer := &controlledActionTimer{fn: fn}
		timers = append(timers, timer)
		return timer
	}
	scope := invocation.NewScope(invocation.KindWindow)
	ctx, err := invocation.NewBoundary(nil).Admit(scope.Context(context.Background()), "resource.StreamAction", invocation.Target{Provider: "container"})
	if err != nil {
		t.Fatal(err)
	}
	request, _ := invocation.FromContext(ctx)
	canceled := false
	reservation, err := registry.reserve(request, func() { canceled = true })
	if err != nil {
		t.Fatal(err)
	}
	handle, err := registry.commit(ctx, reservation)
	if err != nil {
		t.Fatal(err)
	}
	if registry.Count() != 1 {
		t.Fatal("accepted stream not retained")
	}
	timers[0].fn()
	if !canceled || registry.Count() != 0 {
		t.Fatal("unattached expiry leaked state/work")
	}
	if _, ownedErr := registry.owned(scope.Context(context.Background()), handle.id); ownedErr == nil {
		t.Fatal("expired handle remained usable")
	}
}

func TestActionRegistryForeignAccessDoesNotReleaseOwner(t *testing.T) {
	registry := newRuns(nil)
	ctx, request := admitRunTestRequest(t)
	reservation, err := registry.reserve(request, func() {})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := registry.commit(ctx, reservation)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.StopAll()
	foreign := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	if _, err = registry.owned(foreign, handle.id); err == nil {
		t.Fatal("foreign owner acquired handle")
	}
	if registry.Count() != 1 {
		t.Fatal("foreign access changed owner state")
	}
}

func admitRunTestRequest(t *testing.T) (context.Context, invocation.Request) {
	t.Helper()
	ctx, err := invocation.NewBoundary(nil).Admit(invocation.HostContext(context.Background()), "resource.StreamAction", invocation.Target{Provider: "flat"})
	if err != nil {
		t.Fatal(err)
	}
	request, _ := invocation.FromContext(ctx)
	return ctx, request
}

func TestTerminalSnapshotCannotBecomeLateLifetimeTimeout(t *testing.T) {
	registry := newRuns(nil)
	defer registry.StopAll()
	var timers []*controlledActionTimer
	registry.afterFunc = func(_ time.Duration, fn func()) actionTimer {
		timer := &controlledActionTimer{fn: fn}
		timers = append(timers, timer)
		return timer
	}
	ctx, request := admitRunTestRequest(t)
	reservation, err := registry.reserve(request, func() {})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := registry.commit(ctx, reservation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.attach(ctx, handle.id); err != nil {
		t.Fatal(err)
	}
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventComplete}, true)
	timers[1].fn()
	snapshot, err := registry.attach(ctx, handle.id)
	if err != nil || snapshot.Event.Type != sdkaction.EventComplete || !snapshot.Terminal {
		t.Fatal("late lifetime timer overwrote or removed terminal result")
	}
	timers[2].fn()
	if registry.Count() != 0 {
		t.Fatal("terminal retention leaked state")
	}
}

func TestSuccessfulAttachSurvivesAlreadyStartedAttachmentExpiry(t *testing.T) {
	registry := newRuns(nil)
	defer registry.StopAll()
	var timers []*controlledActionTimer
	registry.afterFunc = func(_ time.Duration, fn func()) actionTimer {
		timer := &controlledActionTimer{fn: fn}
		timers = append(timers, timer)
		return timer
	}
	ctx, request := admitRunTestRequest(t)
	producer, cancel := context.WithCancel(context.Background())
	defer cancel()
	reservation, err := registry.reserve(request, cancel)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := registry.commit(producer, reservation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.attach(ctx, handle.id); err != nil {
		t.Fatal(err)
	}
	// AfterFunc may already have started: Stop cannot prevent this stale callback.
	timers[0].fn()
	if _, err = registry.owned(ctx, handle.id); err != nil {
		t.Fatal("stale attachment callback removed an attached handle")
	}
	if producer.Err() != nil {
		t.Fatal("stale attachment callback cancelled accepted work")
	}
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventComplete}, true)
	timers[len(timers)-1].fn()
	if registry.Count() != 0 {
		t.Fatal("attachment guard disabled legitimate terminal retention expiry")
	}
}

func TestActionDispatchFencedAcrossOverlappingRemovalAndShutdown(t *testing.T) {
	t.Run("cancel then service stop", func(t *testing.T) {
		checkDispatchShutdownFence(t, func(ctx context.Context, registry *Runs, handle *actionHandle) error {
			return registry.cancelOwned(ctx, handle.id)
		})
	})
	t.Run("plugin then service stop", func(t *testing.T) {
		checkDispatchShutdownFence(t, func(_ context.Context, registry *Runs, handle *actionHandle) error {
			registry.StopPlugin(handle.provider)
			return nil
		})
	})
	t.Run("timeout then service stop", func(t *testing.T) {
		checkDispatchShutdownFence(t, nil)
	})
}

func checkDispatchShutdownFence(t *testing.T, remove func(context.Context, *Runs, *actionHandle) error) {
	t.Helper()
	registry := newRuns(nil)
	t.Cleanup(registry.StopAll)
	ctx, request := admitRunTestRequest(t)
	producer, cancel := context.WithCancel(context.Background())
	defer cancel()
	reservation, err := registry.reserve(request, cancel)
	require.NoError(t, err)
	handle, err := registry.commit(producer, reservation)
	require.NoError(t, err)
	_, err = registry.attach(ctx, handle.id)
	require.NoError(t, err)

	dispatching, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	var emitted atomic.Int32
	registry.emit = func(_ string, snapshot ActionSnapshot) {
		if remove == nil && (!snapshot.Terminal || snapshot.Event.Type != sdkaction.EventUnknown) {
			t.Errorf("observation timeout reported an unproved outcome: %+v", snapshot)
		}
		close(dispatching)
		<-gate
		emitted.Add(1)
	}
	dispatched := make(chan struct{})
	go func() {
		defer close(dispatched)
		if remove == nil {
			registry.expire(handle, true)
		} else {
			registry.update(handle, ActionEventDTO{Type: sdkaction.EventProgress}, false)
		}
	}()
	waitForRunSignal(t, dispatching, "dispatch did not start")

	first := make(chan error, 1)
	if remove == nil {
		require.NoError(t, producer.Err(), "observation timeout canceled execution")
		first <- nil
	} else {
		go func() { first <- remove(ctx, registry, handle) }()
		waitForRunSignal(t, producer.Done(), "removal did not cancel producer")
	}
	stopped := make(chan struct{})
	go func() { registry.StopAll(); close(stopped) }()
	waitForRunShutdown(t, registry)
	select {
	case <-stopped:
		t.Fatal("overlapping service stop missed a still-delivering handle")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	select {
	case removeErr := <-first:
		require.NoError(t, removeErr)
	case <-time.After(time.Second):
		t.Fatal("first removal did not finish")
	}
	waitForRunSignal(t, stopped, "service stop did not finish")
	waitForRunSignal(t, dispatched, "dispatch did not finish")

	registry.update(handle, ActionEventDTO{Type: sdkaction.EventProgress}, false)
	require.EqualValues(t, 1, emitted.Load(), "completed shutdown allowed another dispatch")
	require.Zero(t, registry.Count(), "completed shutdown retained a handle")
}

func waitForRunSignal(t *testing.T, done <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal(failure)
	}
}

func waitForRunShutdown(t *testing.T, registry *Runs) {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		registry.mu.Lock()
		stopping := registry.closed
		registry.mu.Unlock()
		if stopping {
			return
		}
		select {
		case <-deadline:
			t.Fatal("service stop did not enter")
		default:
			runtime.Gosched()
		}
	}
}

func TestAdoptedActionCancellationRetainsObservation(t *testing.T) {
	registry := newRuns(nil)
	defer registry.StopAll()
	ctx, request := admitRunTestRequest(t)
	canceled := false
	reservation, err := registry.reserve(request, func() { canceled = true })
	if err != nil {
		t.Fatal(err)
	}
	var updates []ActionSnapshot
	reservation.observer = func(snapshot ActionSnapshot) {
		updates = append(updates, snapshot)
	}
	handle, err := registry.commit(ctx, reservation)
	if err != nil {
		t.Fatal(err)
	}

	if handle.attachTimer != nil {
		t.Fatal("host observation must not require a frontend attach")
	}
	if cancelErr := registry.requestCancellation(handle.id); cancelErr != nil {
		t.Fatal(cancelErr)
	}
	if !canceled || registry.Count() != 1 || len(updates) != 0 {
		t.Fatal("cancellation discarded observation or invented an outcome")
	}

	presentation := &resource.ActivityPresentation{Title: "Provider phase"}
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventProgress, Activity: presentation}, false)
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventComplete}, true)
	if len(updates) != 2 || updates[0].Event.Activity.Title != presentation.Title || !updates[1].Terminal {
		t.Fatal("observer lost typed presentation or actual outcome")
	}
}

func TestAdoptedActionRetirementReportsUnknownOutcome(t *testing.T) {
	registry := newRuns(nil)
	defer registry.StopAll()
	ctx, request := admitRunTestRequest(t)
	reservation, err := registry.reserve(request, func() {})
	if err != nil {
		t.Fatal(err)
	}
	var updates []ActionSnapshot
	reservation.observer = func(snapshot ActionSnapshot) {
		updates = append(updates, snapshot)
	}
	if _, err = registry.commit(ctx, reservation); err != nil {
		t.Fatal(err)
	}

	registry.StopPlugin("flat")
	if len(updates) != 1 || !updates[0].Terminal || updates[0].Event.Type != sdkaction.EventUnknown ||
		updates[0].Event.Error == nil || updates[0].Event.Error.Code != "ACTIVITY_OBSERVATION_LOST" {
		t.Fatal("producer loss must report an unknown outcome")
	}
}

func TestActionEventPreservesTypedActivityWithoutBusinessOutput(t *testing.T) {
	event, err := actionEvent(sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{
		Type:     sdkaction.EventProgress,
		Activity: &resource.ActivityPresentation{Title: "Expanding"},
	}, actionEventValidators{}, "request")
	if err != nil {
		t.Fatal(err)
	}
	if event.Activity == nil || event.Activity.Title != "Expanding" || event.Data != nil {
		t.Fatal("typed presentation was lost or business output invented")
	}
}

func TestRecordedStreamOutlivesPublicObservation(t *testing.T) {
	t.Run("unattached expiry", func(t *testing.T) { checkRecordedPublicExpiry(t, false) })
	t.Run("attached expiry", func(t *testing.T) { checkRecordedPublicExpiry(t, true) })
}

func checkRecordedPublicExpiry(t *testing.T, attach bool) {
	t.Helper()
	var emitted, recorded []ActionSnapshot
	registry := newRuns(func(_ string, snapshot ActionSnapshot) { emitted = append(emitted, snapshot) })
	defer registry.StopAll()
	timers := make(map[time.Duration]*controlledActionTimer)
	registry.afterFunc = func(delay time.Duration, fn func()) actionTimer {
		timer := &controlledActionTimer{fn: fn}
		timers[delay] = timer
		return timer
	}
	ctx, request := admitRunTestRequest(t)
	producer, cancel := context.WithCancel(context.Background())
	defer cancel()
	reservation, err := registry.reserve(request, cancel)
	require.NoError(t, err)
	reservation.ready = &resource.ActivityPresentation{Title: "Established"}
	reservation.record = func(snapshot ActionSnapshot) { recorded = append(recorded, snapshot) }
	handle, err := registry.commit(producer, reservation)
	require.NoError(t, err)
	registry.observeReady(handle)
	if attach {
		snapshot, attachErr := registry.attach(ctx, handle.id)
		require.NoError(t, attachErr)
		require.NotNil(t, snapshot.Event.Activity, "public attachment lost readiness")
		require.Equal(t, "Established", snapshot.Event.Activity.Title)
		timers[actionObservationLifetime].fn()
		require.Len(t, emitted, 1)
		require.True(t, emitted[0].Terminal)
		require.Equal(t, sdkaction.EventUnknown, emitted[0].Event.Type, "public lifetime misreported observation loss")
	} else {
		timers[actionAttachTimeout].fn()
		require.Empty(t, emitted, "unattached stream emitted snapshots")
	}
	_, err = registry.attach(ctx, handle.id)
	require.Error(t, err, "expired public handle remained usable")
	require.NoError(t, producer.Err(), "expiry interrupted tracked execution")
	require.Equal(t, 1, registry.Count())
	require.Len(t, recorded, 1)
	require.False(t, recorded[0].Terminal)
	require.Equal(t, sdkaction.EventReady, recorded[0].Event.Type)

	count := len(emitted)
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventProgress}, false)
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventComplete}, true)
	require.Len(t, emitted, count, "expired frontend received another snapshot")
	require.Len(t, recorded, 3)
	require.Equal(t, sdkaction.EventProgress, recorded[1].Event.Type)
	require.True(t, recorded[2].Terminal)
	require.Equal(t, sdkaction.EventComplete, recorded[2].Event.Type)
	require.Zero(t, registry.Count(), "terminal action leaked a handle")
}

func TestRecordedStreamCancellationRetainsAuthoritativeOutcome(t *testing.T) {
	denied := errors.New("provider rejected cancellation")
	for _, test := range []struct {
		name       string
		detachOnly bool
		legacy     bool
		requests   int
		requestErr error
		outcome    sdkaction.EventType
	}{
		{name: "requested stop", requests: 1, outcome: sdkaction.EventCancelled},
		{name: "denied stop", requests: 1, requestErr: denied, outcome: sdkaction.EventComplete},
		{name: "legacy stop", legacy: true, outcome: sdkaction.EventComplete},
		{name: "detach", detachOnly: true, outcome: sdkaction.EventComplete},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := newRuns(func(_ string, snapshot ActionSnapshot) {
				t.Errorf("detached frontend received snapshot: %+v", snapshot)
			})
			defer registry.StopAll()
			ctx, request := admitRunTestRequest(t)
			producer, cancel := context.WithCancel(context.Background())
			defer cancel()
			reservation, err := registry.reserve(request, cancel)
			require.NoError(t, err)
			var recorded []ActionSnapshot
			var requested int
			if !test.legacy {
				reservation.requestCancel = func() error {
					requested++
					return test.requestErr
				}
			}
			reservation.detachOnly = test.detachOnly
			reservation.record = func(snapshot ActionSnapshot) { recorded = append(recorded, snapshot) }
			handle, err := registry.commit(producer, reservation)
			require.NoError(t, err)
			_, err = registry.attach(ctx, handle.id)
			require.NoError(t, err)

			require.ErrorIs(t, registry.cancelOwned(ctx, handle.id), test.requestErr)
			require.Equal(t, test.requests, requested)
			require.Equal(t, test.legacy, producer.Err() != nil, "unexpected producer interruption")
			require.Empty(t, recorded, "public cancellation reported an unproved outcome")
			require.Equal(t, 1, registry.Count(), "public cancellation lost observation")
			require.Error(t, registry.cancelOwned(ctx, handle.id), "public cancellation left a reusable handle")

			registry.update(handle, ActionEventDTO{Type: test.outcome}, true)
			registry.update(handle, actionObservationLostEvent(request.ID()), true)
			require.Len(t, recorded, 1)
			require.True(t, recorded[0].Terminal)
			require.Equal(t, test.outcome, recorded[0].Event.Type, "cancellation changed the provider's actual outcome")
			require.Zero(t, registry.Count())
		})
	}
}

func TestActionAffectedSurvivesLiveCancellation(t *testing.T) {
	for _, lane := range []string{"ordinary", "prepared"} {
		t.Run(lane, func(t *testing.T) {
			catalog := newRegistryFixture(t, 1, 1)
			descriptor := &catalog.list[0]
			descriptor.Streaming, descriptor.Effect, descriptor.Cancellation = true, sdkaction.EffectWrite, sdkaction.CancellationStop
			ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
			first := actionTestAffectedFrame(1, "private-first-pod")
			second := actionTestAffectedFrame(2, "private-second-pod")
			final := &sdkaction.AffectedFrame{Sequence: 3, Final: true, Resources: []sdkaction.AffectedResource{}}
			progress := &resource.Value{Kind: "string", String: "Waiting for pods"}
			start, finish := make(chan struct{}), make(chan struct{})
			stopped := make(chan string, 1)
			provider := &bulkTestProvider{registryTestProvider: &catalog.p}
			provider.stop = func(_ context.Context, operationID string) (bool, error) {
				stopped <- operationID
				return true, nil
			}
			provider.stream = func(ctx context.Context, _ resource.ActionRequest, out chan<- actionStreamEvent) error {
				out <- actionStreamEvent{Type: sdkaction.EventReady}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-start:
				}
				out <- actionStreamEvent{Type: sdkaction.EventAffected, Affected: first}
				out <- actionStreamEvent{Type: sdkaction.EventProgress, Data: progress}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-finish:
				}
				out <- actionStreamEvent{Type: sdkaction.EventAffected, Affected: second}
				out <- actionStreamEvent{Type: sdkaction.EventAffected, Affected: final}
				out <- actionStreamEvent{Type: sdkaction.EventCancelled}
				return nil
			}

			source := catalog.source(ctx)
			source.Provider = provider
			if lane == "prepared" {
				source.Provider = preparedAffectedTestProvider{provider}
			}
			public := make(chan ActionSnapshot, 8)
			hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, func(_ string, snapshot ActionSnapshot) {
				public <- snapshot
			})
			activity, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
			require.NoError(t, err)
			t.Cleanup(func() {
				hub.Runs().StopAll()
				require.NoError(t, activity.Shutdown())
			})
			history := &actionAffectedTestHistory{
				frames:   make(chan *sdkaction.AffectedFrame, 4),
				outcomes: make(chan sdkaction.Outcome, 2),
			}
			hub.SetRecorder(NewRecorder(activity, nil, history))

			id, err := hub.StreamAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(catalog))
			require.NoError(t, err)
			ready, err := hub.AttachStreamAction(ctx, id)
			require.NoError(t, err)
			require.Equal(t, ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady}}, ready)
			close(start)
			require.Equal(t, first, receiveConsentTest(t, history.frames))
			require.Equal(t, ActionSnapshot{Sequence: 2, Event: ActionEventDTO{Type: sdkaction.EventProgress, Data: progress}}, receiveConsentTest(t, public))

			require.NoError(t, hub.CancelStreamAction(ctx, id))
			operationID := receiveConsentTest(t, stopped)
			require.Empty(t, history.outcomes, "stop acknowledgement is not a terminal outcome")
			close(finish)

			require.Equal(t, second, receiveConsentTest(t, history.frames))
			require.Equal(t, final, receiveConsentTest(t, history.frames))
			require.Equal(t, sdkaction.OutcomeCancelled, receiveConsentTest(t, history.outcomes))
			require.Empty(t, public)

			record, err := activity.CurrentOwnedTask(nativeActionOwnerPrefix+pipelineGuardPlugin, operationID)
			require.NoError(t, err)
			require.Equal(t, string(sdkaction.OutcomeCancelled), record.Task.State)
			encoded, err := json.Marshal(record)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), first.Resources[0].ID)
			require.NotContains(t, string(encoded), second.Resources[0].ID)
		})
	}
}

type preparedAffectedTestProvider struct{ *bulkTestProvider }

func (p preparedAffectedTestProvider) Features(ctx context.Context) (resource.FeatureSet, error) {
	features, err := p.bulkTestProvider.Features(ctx)
	features.Traits = append(features.Traits, resource.FeaturePreparedActions)
	return features, err
}

func (preparedAffectedTestProvider) StreamAction(context.Context, resource.ActionRequest, chan<- actionStreamEvent) error {
	return errors.New("prepared action dispatched through the ordinary stream")
}

func (p preparedAffectedTestProvider) StreamActionPrepared(ctx context.Context, request resource.ActionRequest, _ resource.ResourceType, out chan<- actionStreamEvent) error {
	return p.bulkTestProvider.StreamAction(ctx, request, out)
}

type actionAffectedTestHistory struct {
	frames   chan *sdkaction.AffectedFrame
	outcomes chan sdkaction.Outcome
}

func (h *actionAffectedTestHistory) BindActionRun(context.Context, RunStart) RunObserver { return h }
func (h *actionAffectedTestHistory) Affected(frame *sdkaction.AffectedFrame)             { h.frames <- frame }
func (h *actionAffectedTestHistory) Finish(outcome sdkaction.Outcome)                    { h.outcomes <- outcome }

func TestRecordedRetirementDeliveryFencesOverlappingShutdown(t *testing.T) {
	registry := newRuns(nil)
	t.Cleanup(registry.StopAll)
	ctx, request := admitRunTestRequest(t)
	reservation, err := registry.reserve(request, func() {})
	if err != nil {
		t.Fatal(err)
	}
	delivering, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	var terminals atomic.Int32
	reservation.record = func(snapshot ActionSnapshot) {
		if !snapshot.Terminal || snapshot.Event.Type != sdkaction.EventUnknown {
			t.Errorf("retirement invented an outcome: %+v", snapshot)
		}
		if terminals.Add(1) == 1 {
			close(delivering)
		}
		<-gate
	}
	handle, err := registry.commit(ctx, reservation)
	if err != nil {
		t.Fatal(err)
	}
	retired := make(chan struct{})
	go func() { registry.StopPlugin("flat"); close(retired) }()
	select {
	case <-delivering:
	case <-time.After(time.Second):
		t.Fatal("retirement did not deliver the terminal snapshot")
	}
	stopped := make(chan struct{})
	go func() { registry.StopAll(); close(stopped) }()
	waitForRunShutdown(t, registry)
	select {
	case <-stopped:
		t.Fatal("overlapping shutdown missed active retirement delivery")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	for _, done := range []chan struct{}{stopped, retired} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("shutdown did not finish after terminal delivery")
		}
	}
	registry.update(handle, ActionEventDTO{Type: sdkaction.EventComplete}, true)
	if terminals.Load() != 1 || registry.Count() != 0 {
		t.Fatal("retirement delivered more than one outcome or retained the handle")
	}
}

func TestPendingRecordingFencesRetirementAndShutdown(t *testing.T) {
	registry := newRuns(nil)
	defer registry.StopAll()
	ctx, request := admitRunTestRequest(t)
	producer, cancel := context.WithCancel(context.Background())
	defer cancel()
	reservation, err := registry.reserve(request, cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.release(reservation)
	require.NoError(t, registry.beginRecord(reservation))

	retired := make(chan struct{})
	go func() { registry.StopPlugin("flat"); close(retired) }()
	select {
	case <-producer.Done():
	case <-time.After(time.Second):
		t.Fatal("plugin stop did not cancel the pending opener")
	}

	// Admission can restart, but the retiring reservation cannot be accepted.
	// Probe from another goroutine so the test can unwind if stop held the lock.
	probed := make(chan error, 1)
	go func() {
		registry.StartPlugin("flat")
		_, commitErr := registry.commit(ctx, reservation)
		probed <- commitErr
	}()
	select {
	case commitErr := <-probed:
		require.Error(t, commitErr, "restart accepted a retiring reservation")
	case <-time.After(time.Second):
		t.Fatal("plugin stop held the registry lock while waiting")
	}

	stopped := make(chan struct{})
	go func() { registry.StopAll(); close(stopped) }()
	waitForRunShutdown(t, registry)
	select {
	case <-retired:
		t.Fatal("plugin stop returned before the pending recording completed")
	case <-stopped:
		t.Fatal("overlapping shutdown missed the pending recording")
	case <-time.After(20 * time.Millisecond):
	}

	registry.release(reservation)
	for _, done := range []chan struct{}{retired, stopped} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("stop did not finish after releasing the pending recording")
		}
	}
}

func TestPreReadyRejectionRecordsBeforeShutdownButDoesNotFenceVoluntaryObserver(t *testing.T) {
	hub := newDiagnosticHub(t, func(_ context.Context, _ resource.ActionRequest, events chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		events <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{
			Type:  sdkaction.EventError,
			Error: &resource.ResourceOperationError{Code: "NOT_FOUND", Message: "The resource no longer exists."},
		}
		return nil
	})
	entered := make(chan ActionSnapshot, 1)
	recorded := make(chan sdkactivity.Record, 1)
	recordGate, observerGate := make(chan struct{}), make(chan struct{})
	releaseRecord := sync.OnceFunc(func() { close(recordGate) })
	releaseObserver := sync.OnceFunc(func() { close(observerGate) })
	defer releaseRecord()
	defer releaseObserver()
	hub.SetRecorder(pendingGateRecorder{
		Recorder: hub.recorder, entered: entered, recorded: recorded, gate: recordGate,
	})
	observing, opened := make(chan struct{}), make(chan error, 1)
	go func() {
		ctx := invocation.HostContext(context.Background())
		_, err := hub.AdoptStreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"), func(ActionSnapshot) {
			close(observing)
			<-observerGate
		})
		opened <- err
	}()

	select {
	case snapshot := <-entered:
		if !snapshot.Terminal || snapshot.Event.Type != sdkaction.EventError || snapshot.Event.Error == nil || snapshot.Event.Error.Code != "NOT_FOUND" {
			t.Fatalf("rejection was not recognized: %+v", snapshot)
		}
	case <-time.After(time.Second):
		t.Fatal("pre-ready recorder did not receive the rejection")
	}
	stopped := make(chan struct{})
	go func() { hub.Runs().StopAll(); close(stopped) }()
	waitForRunShutdown(t, hub.Runs())
	select {
	case <-stopped:
		t.Fatal("shutdown returned before durable rejection")
	case <-time.After(20 * time.Millisecond):
	}

	releaseRecord()
	select {
	case record := <-recorded:
		if record.Task == nil || record.Task.State != "failed" {
			t.Fatalf("known rejection did not reach durable state: %+v", record.Task)
		}
	case <-time.After(time.Second):
		t.Fatal("pre-ready rejection was not recorded")
	}
	select {
	case <-observing:
	case <-time.After(time.Second):
		t.Fatal("voluntary observer missed the rejection")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("shutdown waited for the voluntary observer")
	}
	releaseObserver()
	select {
	case err := <-opened:
		if err == nil {
			t.Fatal("provider rejection became an accepted open")
		}
	case <-time.After(time.Second):
		t.Fatal("failed open did not return")
	}
}

func TestPreReadyShutdownDoesNotWaitForBlockedProducer(t *testing.T) {
	producing, producerGate := make(chan struct{}), make(chan struct{})
	hub := newDiagnosticHub(t, func(ctx context.Context, _ resource.ActionRequest, _ chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		close(producing)
		<-producerGate
		return ctx.Err()
	})
	defer close(producerGate)
	opened := make(chan error, 1)
	go func() {
		ctx := invocation.HostContext(context.Background())
		_, err := hub.StreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"))
		opened <- err
	}()
	select {
	case <-producing:
	case <-time.After(time.Second):
		t.Fatal("provider did not start")
	}
	stopped := make(chan struct{})
	go func() { hub.Runs().StopPlugin("p1"); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("plugin stop waited for the provider instead of recording observation loss")
	}
	select {
	case err := <-opened:
		if err == nil {
			t.Fatal("plugin stop accepted a pending producer")
		}
	case <-time.After(time.Second):
		t.Fatal("plugin stop did not release the pending open")
	}
}

type pendingGateRecorder struct {
	Recorder
	entered  chan<- ActionSnapshot
	recorded chan<- sdkactivity.Record
	gate     <-chan struct{}
}

func (r pendingGateRecorder) Begin(ctx context.Context, plugin string, input resource.ActionRequest, presentation *sdkactivity.Presentation, parentID string) (Recording, error) {
	record, err := r.Recorder.Begin(ctx, plugin, input, presentation, parentID)
	if err != nil {
		return nil, err
	}
	return pendingGateRecording{Recording: record, entered: r.entered, recorded: r.recorded, gate: r.gate}, nil
}

type pendingGateRecording struct {
	Recording
	entered  chan<- ActionSnapshot
	recorded chan<- sdkactivity.Record
	gate     <-chan struct{}
}

func (r pendingGateRecording) Observe(snapshot ActionSnapshot) {
	if snapshot.Terminal {
		r.entered <- snapshot
		<-r.gate
	}
	r.Recording.Observe(snapshot)
	if snapshot.Terminal {
		r.recorded <- r.Current()
	}
}
