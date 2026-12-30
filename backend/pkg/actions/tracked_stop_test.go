package actions

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTrackedStreamStopBelongsToInitiatingWindow(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	started := f.start(f.owner)
	dispatch := receiveConsentTest(t, f.dispatched)

	beforeReady := f.view(f.owner, t)
	require.Equal(t, "starting", beforeReady.Task.State)
	require.Equal(t, "unsupported", beforeReady.Task.Cancellation)
	_, err := f.frontend.RequestCancellation(f.owner, beforeReady.ID)
	require.Error(t, err, "an uncommitted stream cannot be stopped through activity")

	close(f.ready)
	result := receiveConsentTest(t, started)
	require.NoError(t, result.err)
	require.Equal(t, beforeReady.ID, result.record.ID)
	require.Equal(t, result.record.ID, dispatch.operationID)
	require.NotEmpty(t, dispatch.invocationID)

	running := f.awaitChange(t, func(record hostactivity.Record) bool { return record.Task.State == "running" })
	require.Equal(t, result.record.ID, running.ID)
	require.Equal(t, "available", running.Task.Cancellation, "ready publication must include the stop control")
	require.Equal(t, "stop", running.Task.CancelEffect)
	require.Equal(t, "unsupported", f.view(f.other, t).Task.Cancellation)
	_, err = f.frontend.RequestCancellation(f.other, running.ID)
	require.Error(t, err)
	_, err = f.frontend.RequestCancellation(f.fallback, running.ID)
	require.Error(t, err, "a host call with only a Wails fallback window cannot stop native work")
	_, err = f.frontend.Service.RequestCancellation(running.ID)
	require.Error(t, err, "the ownerless activity API cannot stop native work")
	require.Empty(t, f.stopped)

	for range 2 {
		requested, cancelErr := f.frontend.RequestCancellation(f.owner, running.ID)
		require.NoError(t, cancelErr)
		require.Equal(t, "requested", requested.Task.Cancellation)
		require.Equal(t, "running", requested.Task.State)
		require.Empty(t, requested.FinishedAt)
	}
	require.Equal(t, dispatch.trackedStopCorrelation, receiveConsentTest(t, f.stopped))
	require.Empty(t, f.stopped, "repeated requests must not call the provider again")
	require.NoError(t, dispatch.ctx.Err(), "requesting a stop must keep observing the provider")
	requested := f.awaitChange(t, func(record hostactivity.Record) bool { return record.Task.Cancellation == "requested" })
	require.Equal(t, running.ID, requested.ID)
	other := f.view(f.other, t)
	require.Equal(t, "unsupported", other.Task.Cancellation)
	require.Empty(t, other.Task.CancelEffect)
	require.Empty(t, other.FinishedAt)

	// The provider acknowledged the stop RPC but finished its work first.
	close(f.finish)
	terminal := f.awaitChange(t, func(record hostactivity.Record) bool { return record.FinishedAt != "" })
	require.Equal(t, running.ID, terminal.ID)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), terminal.Task.State)
	require.Equal(t, "unsupported", terminal.Task.Cancellation)
	_, err = f.frontend.RequestCancellation(f.owner, terminal.ID)
	require.Error(t, err)
	require.Empty(t, f.stopped)
}

func TestTrackedStreamFalseStopAcknowledgementLeavesOutcomeToProvider(t *testing.T) {
	f := newTrackedStopFixture(t, sdkaction.CancellationStop, true)
	f.stopAccepted = false
	started := f.start(f.owner)
	dispatch := receiveConsentTest(t, f.dispatched)
	close(f.ready)
	result := receiveConsentTest(t, started)
	require.NoError(t, result.err)
	f.awaitChange(t, func(record hostactivity.Record) bool { return record.Task.State == "running" })

	for range 2 {
		requested, err := f.frontend.RequestCancellation(f.owner, result.record.ID)
		require.NoError(t, err)
		require.Equal(t, "requested", requested.Task.Cancellation)
		require.Empty(t, requested.FinishedAt)
	}
	require.Equal(t, dispatch.trackedStopCorrelation, receiveConsentTest(t, f.stopped))
	require.Empty(t, f.stopped)
	require.NoError(t, dispatch.ctx.Err())

	close(f.finish)
	terminal := f.awaitChange(t, func(record hostactivity.Record) bool { return record.FinishedAt != "" })
	require.Equal(t, result.record.ID, terminal.ID)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), terminal.Task.State)
}

// The work of a run that can only be left goes on: a stop ends the following of it, and asks the plugin nothing.
func TestAStopOfARunThatCanOnlyBeLeftEndsItsFollowing(t *testing.T) {
	for _, negotiated := range []bool{true, false} {
		f := newTrackedStopFixture(t, sdkaction.CancellationDetach, negotiated)
		started := f.start(f.owner)
		dispatch := receiveConsentTest(t, f.dispatched)
		close(f.ready)
		result := receiveConsentTest(t, started)
		require.NoError(t, result.err)
		running := f.awaitChange(t, func(record hostactivity.Record) bool { return record.Task.State == "running" })
		require.Equal(t, "available", running.Task.Cancellation)
		require.EqualValues(t, sdkaction.CancellationDetach, running.Task.CancelEffect)
		_, err := f.frontend.RequestCancellation(f.owner, running.ID)
		require.NoError(t, err)
		ended := f.awaitChange(t, func(record hostactivity.Record) bool { return record.FinishedAt != "" })
		require.Equal(t, string(sdkaction.OutcomeCancelled), ended.Task.State)
		require.True(t, ended.Unfollowed)
		require.Equal(t, "What it started goes on.", ended.Presentation.Message)
		receiveConsentTest(t, dispatch.ctx.Done())
		require.Empty(t, f.stopped)
	}
}

func TestAStopOfABatchSaysThatWhatHasBegunGoesOn(t *testing.T) {
	f := detachedBulkFixture(t, 2)
	var sent atomic.Int32
	f.provider.stream = followsUntilLeft(&sent, resourcev2.ActivityRunning, "")
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	owner, _ := commandWindow(t, windows, 1)
	frontend := &hostactivity.FrontendService{Service: f.activity, Realm: windows}
	batch := receiveConsentTest(t, f.start(owner)).record
	f.awaitState(t, func(record hostactivity.Record) bool {
		return record.ParentID == batch.ID && record.Task.State == "running"
	})
	asked, err := frontend.RequestCancellation(owner, batch.ID)
	require.NoError(t, err)
	require.EqualValues(t, sdkaction.CancellationDetach, asked.Task.CancelEffect)
	parent := f.terminal(t, batch)
	require.Contains(t, parent.Presentation.Message, "Stopped by you.")
	unfollowed := 0
	for _, record := range f.activity.Snapshot().Records {
		if record.Unfollowed {
			unfollowed++
		}
	}
	require.Equal(t, 1, unfollowed, "the one under way, and neither the batch nor the one that was not sent")
}

// A person who stops a batch halfway is not told that it failed, unless a member did by itself. What nobody knows the end of is unknown.
func TestABatchStoppedHalfwayIsStopped(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		byPerson            bool
		state               sdkaction.Outcome
	}{
		{"by a person", "", "CANCELLED", true, sdkaction.OutcomeCancelled},
		{"by a person, after one failed", "CONFLICT", "CANCELLED", true, sdkaction.OutcomeFailed},
		{"by a person, and one gave no answer", "", "UNKNOWN", true, sdkaction.OutcomeUnknown},
		{"by the host", "", "CANCELLED", false, sdkaction.OutcomeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBulkTestFixture(t, 3, false, nil)
			f.catalog.list[0].Cancellation = sdkaction.CancellationStop
			for i := range f.input.Requests {
				f.input.Requests[i].ExpectedDescriptor = new(f.catalog.list[0].Clone())
			}
			f.approve()
			entered, reply := make(chan struct{}), make(chan struct{})
			answer := func(code string) (resourcev2.Value, error) {
				switch code {
				case "":
					return resourcev2.Value{Kind: "null"}, nil
				case "UNKNOWN":
					return resourcev2.Value{}, errors.New("reply lost")
				}
				said := resourcev2.NewError(code, "It says "+code+".")
				if code == "CANCELLED" {
					// A plugin that stopped before it wrote says so.
					return resourcev2.Value{}, resourcev2.WriteRefused(said)
				}
				return resourcev2.Value{}, said
			}
			f.provider.unary = func(_ context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
				if request.Reference.Address.ID == "deployment-0" {
					return answer(tc.first)
				}
				close(entered)
				<-reply
				return answer(tc.second)
			}
			f.provider.stop = func(context.Context, string) (bool, error) { close(reply); return true, nil }
			windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
			owner, _ := commandWindow(t, windows, 1)
			batch := receiveConsentTest(t, f.start(owner)).record
			receiveConsentTest(t, entered)
			if tc.byPerson {
				frontend := &hostactivity.FrontendService{Service: f.activity, Realm: windows}
				_, err := frontend.RequestCancellation(owner, batch.ID)
				require.NoError(t, err)
			} else {
				f.hub.StopConsent()
			}
			parent := f.terminal(t, batch)
			require.Equal(t, string(tc.state), parent.Task.State, parent.Presentation.Message)
			require.Equal(t, tc.state == sdkaction.OutcomeCancelled, strings.HasPrefix(parent.Presentation.Message, hostactivity.StoppedByPerson), parent.Presentation.Message)
			require.Equal(t, []string{"deployment-2"}, f.skippedChildren(parent.ID))
		})
	}
}

// readUntilStopped reads each object again until the delete is stopped, but the second one, which the server refuses where refused says why.
func readUntilStopped(reading chan<- struct{}, refused error) func(context.Context, int) (DeleteRecheck, error) {
	return func(ctx context.Context, place int) (DeleteRecheck, error) {
		reading <- struct{}{}
		if place == 1 && refused != nil {
			return DeleteRecheck{}, refused
		}
		<-ctx.Done()
		return DeleteRecheck{}, ctx.Err()
	}
}

// A stop while the objects are read again takes back what is not sent. An object that the server refused before it is still a failure.
func TestADeleteStoppedWhileItsObjectsAreReadAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first error
		state sdkaction.Outcome
	}{
		{"all only read", nil, sdkaction.OutcomeCancelled},
		{"one refused", resourcev2.NewError("CONFLICT", "It is held."), sdkaction.OutcomeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBulkTestFixture(t, 2, false, nil)
			f.approve()
			windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
			owner, _ := commandWindow(t, windows, 1)
			input := DeleteBatchRequest{Route: f.input.Requests[0].Route, Targets: nil, Token: strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString()}
			for _, request := range f.input.Requests {
				input.Targets = append(input.Targets, DeleteBatchTarget{Reference: request.Reference})
			}
			reading := make(chan struct{}, 2)
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = f.hub.RunNativeDeleteBatch(owner, pipelineGuardPlugin, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (NativeDeletePlan, error) {
					lifetime, release := context.WithCancel(t.Context())
					return NativeDeletePlan{
						Context: ctx, Lifetime: lifetime, Generation: "generation", Digest: "descriptor", Revision: 1, Evidence: make([]*DeleteEvidence, len(requests)), Release: release,
						Recheck: readUntilStopped(reading, tc.first),
						Dispatch: func(context.Context, resourcev2.MutationRequest, DeleteDispatchGate) (resourcev2.ResourceReference, error) {
							t.Error("a stopped delete was sent")
							return resourcev2.ResourceReference{}, context.Canceled
						},
					}, nil
				})
			}()
			ended := func(record hostactivity.Record) bool {
				return tc.first == nil || record.ParentID != "" && record.FinishedAt != ""
			}
			receiveConsentTest(t, reading)
			receiveConsentTest(t, reading)
			require.Eventually(t, func() bool { return slices.ContainsFunc(f.activity.Snapshot().Records, ended) }, time.Minute, time.Millisecond)
			records := f.activity.Snapshot().Records
			batch := records[slices.IndexFunc(records, func(record hostactivity.Record) bool { return record.ParentID == "" })]
			frontend := &hostactivity.FrontendService{Service: f.activity, Realm: windows}
			_, err := frontend.RequestCancellation(owner, batch.ID)
			require.NoError(t, err)
			receiveConsentTest(t, done)
			parent := f.terminal(t, batch.Record)
			require.Equal(t, string(tc.state), parent.Task.State, parent.Presentation.Message)
			if tc.first != nil {
				require.Contains(t, parent.Presentation.Message, "(deployment-1).")
			}
		})
	}
}

func TestRequestNativeCancellationSharesFailureAndRetriesOnlyOnRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const operationID = "tracked-attempt"
		producer, stopProducer := context.WithCancel(t.Context())
		defer stopProducer()
		generation, retire := context.WithCancel(t.Context())
		defer retire()
		reply := make(chan struct{})
		release := sync.OnceFunc(func() { close(reply) })
		defer release()
		calls := make(chan string, 4)
		provider := &bulkTestProvider{stop: func(ctx context.Context, id string) (bool, error) {
			calls <- id
			if err := ctx.Err(); err != nil {
				return false, err
			}
			select {
			case <-reply:
				return false, nil
			default:
				<-reply
				return false, resourcev2.NewError("UNAVAILABLE", "Provider stop temporarily unavailable")
			}
		}}
		stop := requestNativeCancellation(producer, generation, provider, operationID, "stream-invocation")
		var first, concurrent error
		go func() { first = stop() }()
		synctest.Wait()
		require.Len(t, calls, 1)

		go func() { concurrent = stop() }()
		synctest.Wait()
		require.Len(t, calls, 1, "another stop must share the in-flight request")

		release()
		synctest.Wait()
		requirePipelineCode(t, first, "UNAVAILABLE")
		requirePipelineCode(t, concurrent, "UNAVAILABLE")
		require.Equal(t, operationID, <-calls)
		require.Empty(t, calls, "an RPC failure must not retry on its own")

		stopProducer()
		require.NoError(t, stop(), "an explicit retry belongs to the generation, not the producer context")
		require.Equal(t, operationID, receiveConsentTest(t, calls))
		require.NoError(t, stop())
		require.Empty(t, calls, "a nil RPC error must be remembered even when no stop was accepted")
	})
}

func TestRequestNativeCancellationRejectsRetryAfterGenerationRetirement(t *testing.T) {
	generation, retire := context.WithCancel(t.Context())
	defer retire()
	calls := 0
	provider := &bulkTestProvider{stop: func(context.Context, string) (bool, error) {
		calls++
		return false, resourcev2.NewError("UNAVAILABLE", "Provider stop temporarily unavailable")
	}}
	stop := requestNativeCancellation(t.Context(), generation, provider, "tracked-attempt", "stream-invocation")
	requirePipelineCode(t, stop(), "UNAVAILABLE")
	retire()
	requirePipelineCode(t, stop(), "CANCELLED")
	require.Equal(t, 1, calls)
}

func TestTrackedStreamStopRequiresNegotiatedNativeUserStop(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mode       sdkaction.Cancellation
		negotiated bool
		host       bool
	}{
		{name: "no stop offer", mode: "", negotiated: true, host: false},
		{name: "no negotiated cancellation", mode: sdkaction.CancellationStop, negotiated: false, host: false},
		{name: "host initiated", mode: sdkaction.CancellationStop, negotiated: true, host: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTrackedStopFixture(t, tc.mode, tc.negotiated)
			caller := f.owner
			if tc.host {
				caller = invocation.HostContext(t.Context())
			}
			started := f.start(caller)
			dispatch := receiveConsentTest(t, f.dispatched)
			close(f.ready)
			result := receiveConsentTest(t, started)
			require.NoError(t, result.err)
			running := f.awaitChange(t, func(record hostactivity.Record) bool { return record.Task.State == "running" })
			require.Equal(t, result.record.ID, running.ID)
			require.Equal(t, "unsupported", running.Task.Cancellation)
			require.Empty(t, running.Task.CancelEffect)
			_, err := f.frontend.RequestCancellation(f.owner, running.ID)
			require.Error(t, err)
			require.Empty(t, f.stopped)
			require.NoError(t, dispatch.ctx.Err())
			close(f.finish)
			terminal := f.awaitChange(t, func(record hostactivity.Record) bool { return record.FinishedAt != "" })
			require.Equal(t, running.ID, terminal.ID)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), terminal.Task.State)
		})
	}
}

// This provider still implements CancelAction. A matching descriptor alone must
// not make that RPC usable without the negotiated feature.
type trackedStopWithoutNegotiation struct{ *bulkTestProvider }

func (trackedStopWithoutNegotiation) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureActionCatalog, resourcev2.FeatureStreamingActions}}, nil
}

type trackedStopCorrelation struct{ operationID, invocationID string }

type trackedStopDispatch struct {
	trackedStopCorrelation
	ctx context.Context
}

type trackedStopFixture struct {
	hub                    *Hub
	frontend               *hostactivity.FrontendService
	request                sdkactivity.StartResourceActionRequest
	owner, other, fallback context.Context
	ready, finish          chan struct{}
	dispatched             chan trackedStopDispatch
	stopped                chan trackedStopCorrelation
	changes                chan hostactivity.Change
	stopAccepted           bool
}

func newTrackedStopFixture(t *testing.T, mode sdkaction.Cancellation, negotiated bool) *trackedStopFixture {
	t.Helper()
	f := &trackedStopFixture{
		ready: make(chan struct{}), finish: make(chan struct{}),
		dispatched: make(chan trackedStopDispatch, 1), stopped: make(chan trackedStopCorrelation, 4),
		changes: make(chan hostactivity.Change, 16), stopAccepted: true,
	}
	catalog := newRegistryFixture(t, 1, 1)
	descriptor := &catalog.list[0]
	descriptor.Streaming, descriptor.Effect, descriptor.Cancellation = true, sdkaction.EffectWrite, mode
	provider := &bulkTestProvider{registryTestProvider: &catalog.p}
	provider.stream = func(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		session, _ := resourcev2.SessionFromContext(ctx)
		f.dispatched <- trackedStopDispatch{trackedStopCorrelation{request.OperationID, session.RequestID}, ctx}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.ready:
		}
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.finish:
		}
		out <- actionStreamEvent{Type: sdkaction.EventComplete}
		return nil
	}
	provider.stop = func(ctx context.Context, operationID string) (bool, error) {
		session, _ := resourcev2.SessionFromContext(ctx)
		f.stopped <- trackedStopCorrelation{operationID, session.RequestID}
		return f.stopAccepted, nil
	}
	source := catalog.source(t.Context())
	source.Provider = provider
	if !negotiated {
		source.Provider = trackedStopWithoutNegotiation{provider}
	}
	f.hub = New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
	f.request = sdkactivity.StartResourceActionRequest{
		PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(catalog), Presentation: resourcev2.ActivityPresentation{Title: "Run native stream"},
	}
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), func(_ string, change hostactivity.Change) {
		f.changes <- change
	})
	require.NoError(t, err)
	f.hub.SetRecorder(NewRecorder(service, nil, nil))
	t.Cleanup(func() {
		f.hub.Runs().StopAll()
		require.NoError(t, service.Shutdown())
	})

	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	owner, window := commandWindow(t, windows, 1)
	f.owner = owner
	f.other, _ = commandWindow(t, windows, 2)
	f.fallback = context.WithValue(invocation.HostContext(t.Context()), application.WindowKey, window)
	f.frontend = &hostactivity.FrontendService{Service: service, Realm: windows}
	subscription, err := f.frontend.Subscribe(f.owner)
	require.NoError(t, err)
	_, err = f.frontend.Attach(f.owner, subscription.ID)
	require.NoError(t, err)
	return f
}

type trackedStopResult struct {
	record sdkactivity.Record
	err    error
}

func (f *trackedStopFixture) start(ctx context.Context) <-chan trackedStopResult {
	done := make(chan trackedStopResult, 1)
	go func() {
		record, err := f.hub.StartResourceAction(ctx, f.request)
		done <- trackedStopResult{record, err}
	}()
	return done
}

func (f *trackedStopFixture) view(caller context.Context, t *testing.T) hostactivity.Record {
	t.Helper()
	view, err := f.frontend.Snapshot(caller)
	require.NoError(t, err)
	require.Len(t, view.Records, 1)
	return view.Records[0]
}

func (f *trackedStopFixture) awaitChange(t *testing.T, match func(hostactivity.Record) bool) hostactivity.Record {
	t.Helper()
	for {
		for _, record := range receiveConsentTest(t, f.changes).Records {
			if match(record) {
				return record
			}
		}
	}
}
