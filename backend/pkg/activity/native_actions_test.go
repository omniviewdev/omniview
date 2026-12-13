package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const nativeAttemptOwner = "native:alpha"

func nativeAttemptSpec() sdk.Spec {
	spec := taskSpec("Restart")
	spec.Source = &sdk.Source{PluginID: "alpha", ConnectionID: "cluster", Resource: nil}
	return spec
}

func nativeAttemptPin(scope sdkaction.Scope) sdk.ActionPin {
	return sdk.ActionPin{
		ID: "restart", Label: "Restart", Streaming: false, Effect: sdkaction.EffectWrite,
		Scope: string(scope), Digest: strings.Repeat("a", 64),
	}
}

func finishNativeAttempt(t *testing.T, s *Service, record sdk.Record, state string) {
	t.Helper()
	_, err := s.FinishOwnedTask(nativeAttemptOwner, sdk.FinishTaskRequest{
		ID: record.ID, State: state, Presentation: nil, Data: nil,
	})
	require.NoError(t, err)
}

func nativeActionView(t *testing.T, snapshot Snapshot, id string) Record {
	t.Helper()
	for _, record := range snapshot.Records {
		if record.ID == id {
			return record
		}
	}
	t.Fatalf("record %s missing at revision %d", id, snapshot.Revision)
	return Record{}
}

func TestNativeActionRetryPersistsLineageAndTypeQuery(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec := nativeAttemptSpec()
	pin := nativeAttemptPin(sdkaction.ScopeType)
	zones := []string{"b", "a"}
	target := resourcev2.TypeActionTarget{
		Provider: "provider", Authority: "authority", Type: "type", Scope: resourcev2.QueryScope{
			{Dimension: "zone", Match: resourcev2.ScopeOneOf, Values: &zones},
			{Dimension: "namespace", Match: resourcev2.ScopeAny, Values: nil},
		},
	}
	first, err := s.BeginUserTypeActionAttempt(nativeAttemptOwner, spec, pin, target, "")
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateDenied)
	zones[0] = "changed"
	view := nativeActionView(t, s.Snapshot(), first.ID)
	require.Equal(t, &Actor{Kind: "you", SessionLabel: ""}, view.Actor)
	require.True(t, view.RetryEligible)
	_, err = s.BeginUserTypeActionAttempt(nativeAttemptOwner, spec, pin, target, first.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	zones = []string{"a", "b"}
	target.Scope[0], target.Scope[1] = target.Scope[1], target.Scope[0]
	originView := nativeActionView(t, reopened.Snapshot(), first.ID)
	require.Equal(t, &target, originView.TypeTarget)
	(*originView.TypeTarget.Scope[1].Values)[0] = "mutated snapshot"

	var changes []Change
	watchActionBaseline(t, reopened, func(_ string, c Change) { changes = append(changes, c) })
	second, err := reopened.BeginUserTypeActionAttempt(nativeAttemptOwner, spec, pin, target, first.ID)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID)
	require.Empty(t, second.ParentID)
	require.Len(t, changes, 1)
	require.Len(t, changes[0].Records, 2)
	require.False(t, changes[0].Records[0].RetryEligible)
	require.Equal(t, first.ID, changes[0].Records[1].RetryRootID)
	finishNativeAttempt(t, reopened, second, stateFailed)

	loaded, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, loaded.LoadFailure())
	got := nativeActionView(t, loaded.Snapshot(), second.ID)
	require.Equal(t, first.ID, got.RetryRootID)
	require.EqualValues(t, 2, got.Attempt)
	require.Equal(t, &pin, got.Action)
	require.Equal(t, &target, got.TypeTarget)
	require.True(t, got.RetryEligible)
	require.Nil(t, got.Source.Resource)
	require.Nil(t, got.Data)
}

func TestNativeActionRetryFencesIdentityAndOutcome(t *testing.T) {
	s, _ := newActionBaselineService(t)
	pin := nativeAttemptPin(sdkaction.ScopeInstance)
	spec := nativeAttemptSpec()
	spec.Source.Resource = &resourcev2.ResourceNavigationIntent{
		PluginID: "alpha", TargetID: "type", Representation: "default", Route: resourcev2.AccessRoute{Connection: "cluster"},
		Reference: resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: "provider", Authority: "authority", Type: "type", Scope: nil, ID: "item"},
			Incarnation: new("old"),
		},
	}
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "")
	require.NoError(t, err)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	finishNativeAttempt(t, s, first, stateFailed)
	before := s.Snapshot()

	other := spec
	other.Source = &sdk.Source{PluginID: "beta", ConnectionID: "cluster", Resource: nil}
	_, err = s.BeginUserActionAttempt("native:beta", other, nativeAttemptPin(sdkaction.ScopeConnection), first.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	wrong := pin
	wrong.Digest = strings.Repeat("b", 64)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, wrong, first.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	*spec.Source.Resource.Reference.Incarnation = "new"
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	*spec.Source.Resource.Reference.Incarnation = "old"
	spec.ParentID = first.ID
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	require.Error(t, err)
	spec.ParentID = ""
	require.Equal(t, before, s.Snapshot())

	for _, outcome := range []string{stateUnknown, stateSucceeded} {
		record, startErr := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "")
		require.NoError(t, startErr)
		finishNativeAttempt(t, s, record, outcome)
		_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, record.ID)
		require.ErrorIs(t, err, ErrActionRetryUnavailable)
	}
	legacy, err := s.BeginUserActionTask(nativeAttemptOwner, spec)
	require.NoError(t, err)
	finishNativeAttempt(t, s, legacy, stateFailed)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, legacy.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)

	pluginOwner := "plugin:alpha:generation"
	require.NoError(t, s.ActivateProducer(pluginOwner))
	_, err = s.BeginUserActionAttempt(pluginOwner, spec, pin, "")
	require.Error(t, err)
	wrong.Digest = "invalid"
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, wrong, "")
	require.Error(t, err)
}

func TestNativeActionRetryAllowsOnlyOneConcurrentSuccessor(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec, pin := nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection)
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "")
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateFailed)

	var retries sync.WaitGroup
	start := make(chan struct{})
	accepted := make(chan sdk.Record, 2)
	failures := make(chan error, 2)
	for range 2 {
		retries.Go(func() {
			<-start
			if next, retryErr := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID); retryErr != nil {
				failures <- retryErr
			} else {
				accepted <- next
			}
		})
	}
	close(start)
	retries.Wait()
	require.Len(t, accepted, 1)
	require.Len(t, failures, 1)
	require.ErrorIs(t, <-failures, ErrActionRetryUnavailable)
	second := <-accepted

	// A wall-clock correction or a presentation edit can make the first attempt
	// newer in history order than its successor. Trimming must not revive it.
	firstStored := s.state.Records[first.ID]
	firstStored.Record.UpdatedAt = "9999-01-01T00:00:00Z"
	s.state.Records[first.ID] = firstStored
	for i := range historyLimit - 1 {
		id := fmt.Sprintf("%032x", i)
		s.state.Revision++
		var message sdk.Record
		message.ID, message.Revision = id, s.state.Revision
		message.Kind, message.Severity = kindMessage, "info"
		message.CreatedAt, message.UpdatedAt = "9999-01-01T00:00:00Z", "9999-01-01T00:00:00Z"
		message.Presentation = taskSpec("Retained history").Presentation
		s.state.Records[id] = storedRecord{Owner: "ui", Actor: nil, NativeAction: nil, Record: message}
	}
	finishNativeAttempt(t, s, second, stateCancelled)
	_, err = s.CurrentOwnedTask(nativeAttemptOwner, second.ID)
	require.Error(t, err)
	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	superseded := nativeActionView(t, reopened.Snapshot(), first.ID)
	require.False(t, superseded.RetryEligible)
	require.True(t, superseded.RetrySuperseded)
	_, err = reopened.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
}

func TestNativeActionRetryWriteFailureLeavesPredecessorEligible(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec, pin := nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection)
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "")
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateFailed)

	before := s.Snapshot()
	restore := obstructActionProgressStore(t, root)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	restore()
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrActionRetryUnavailable)
	require.Equal(t, before, s.Snapshot())
	require.Equal(t, before, readActionBaselineSnapshot(t, root))
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	require.NoError(t, err)
}

func TestNativeActionBatchCommitsOnceAndRejectsRelinking(t *testing.T) {
	s, root := newActionBaselineService(t)
	var emitted []Change
	watchActionBaseline(t, s, func(_ string, change Change) {
		emitted = append(emitted, change)
		disk := readActionBaselineSnapshot(t, root)
		require.Equal(t, change.Records, disk.Records)
		require.Equal(t, change.Revision, disk.Revision)
	})
	parent, children, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"),
		[]sdk.Spec{taskSpec("First"), taskSpec("Second")}, nil)
	require.NoError(t, err)
	require.Len(t, emitted, 1)
	require.Len(t, children, 2)
	require.Equal(t, len(children), emitted[0].Records[0].BatchSize)
	require.Empty(t, parent.ParentID)
	require.Equal(t, parent.Revision+1, children[0].Revision)
	require.Equal(t, children[0].Revision+1, children[1].Revision)
	for i, child := range children {
		require.Equal(t, parent.ID, child.ParentID)
		require.True(t, emitted[0].Records[i+1].BatchChild)
		require.Equal(t, &Actor{Kind: "you", SessionLabel: ""}, emitted[0].Records[i+1].Actor)
	}
	for _, id := range []string{parent.ID, children[0].ID} {
		for _, owner := range []string{nativeAttemptOwner, "native:beta"} {
			forged := taskSpec("Late child")
			forged.ParentID = id
			_, err = s.BeginOwnedTask(owner, forged, nil)
			require.Error(t, err)
			_, err = s.BeginUserActionTask(owner, forged)
			require.Error(t, err)
		}
	}
	require.Len(t, emitted, 1)
}

func TestNativeActionBatchFailureLeavesNoPartialAdmission(t *testing.T) {
	s, root := newActionBaselineService(t)
	var changes []Change
	watchActionBaseline(t, s, func(_ string, c Change) { changes = append(changes, c) })
	before := s.Snapshot()
	spec := taskSpec("Batch")
	cancel := func() error { t.Error("aborted batch left a cancellation callback"); return nil }

	for _, children := range [][]sdk.Spec{
		nil,
		make([]sdk.Spec, 51),
		{taskSpec("First"), taskSpec("")},
		{nativeAttemptSpec()},
	} {
		parent, recorded, err := s.BeginUserActionBatch(nativeAttemptOwner, spec, children, cancel)
		require.Error(t, err)
		require.Empty(t, parent.ID)
		require.Empty(t, recorded)
	}
	children := []sdk.Spec{taskSpec("First")}
	children[0].ParentID = strings.Repeat("a", 32)
	_, _, err := s.BeginUserActionBatch(nativeAttemptOwner, spec, children, cancel)
	require.Error(t, err)
	children[0].ParentID = ""
	restore := obstructActionProgressStore(t, root)
	parent, recorded, err := s.BeginUserActionBatch(nativeAttemptOwner, spec, children, cancel)
	restore()
	require.Error(t, err)
	require.Empty(t, parent.ID)
	require.Empty(t, recorded)
	require.Empty(t, s.cancellations)
	require.Equal(t, before, s.Snapshot())
	require.Equal(t, before, readActionBaselineSnapshot(t, root))
	require.Empty(t, changes)
}

func TestNativeActionBatchRetainsChildrenWhenHistoryIsCleared(t *testing.T) {
	s, root := newActionBaselineService(t)
	children := make([]sdk.Spec, 50)
	for i := range children {
		children[i] = taskSpec(fmt.Sprint("Child ", i+1))
	}
	parent, started, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"), children, nil)
	require.NoError(t, err)
	require.Len(t, started, len(children))
	finishNativeAttempt(t, s, parent, stateCancelled)
	require.NoError(t, s.ClearHistory())

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	retained := reopened.Snapshot().Records
	require.Len(t, retained, len(children))
	for _, member := range retained {
		require.True(t, member.BatchChild)
		require.Equal(t, parent.ID, member.ParentID)
		require.Equal(t, stateUnknown, member.Task.State)
	}
}

func TestNativeActionBatchCountsEveryActivityAgainstCapacity(t *testing.T) {
	s, _ := newActionBaselineService(t)
	fixture := persistedValidationFixture()
	for _, template := range fixture.Records {
		for i := range maxActiveTasksPerProducer - 1 {
			id := fmt.Sprintf("%032x", i)
			s.state.Revision++
			record := template
			record.Record.ID = id
			record.Record.Revision = s.state.Revision
			s.state.Records[id] = record
		}
	}
	before := s.Snapshot()
	_, _, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"), []sdk.Spec{taskSpec("First")}, nil)
	require.Error(t, err)
	require.Equal(t, before, s.Snapshot())
}

type batchTestWindow struct{ activityTestWindow }

func (batchTestWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

func batchTestCaller(id uint) context.Context {
	window := batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: id}}
	return context.WithValue(context.Background(), application.WindowKey, window)
}

func TestNativeActionBatchCancellationRequiresItsAuthenticatedWindow(t *testing.T) {
	s, _ := newActionBaselineService(t)
	realm := invocation.NewWindowRealm(nil)
	var frontend FrontendService
	frontend.Service, frontend.Realm = s, realm
	fallback := batchTestCaller(1)
	first := invocation.WithNativeWindowID(fallback, 1)
	other := invocation.WithNativeWindowID(batchTestCaller(2), 2)
	ctx, err := invocation.NewBoundary(nil).Admit(invocation.NewAuthenticatedWindows(realm).Context(first), "actions.bulk", invocation.Target{})
	require.NoError(t, err)
	caller, ok := invocation.FromContext(ctx)
	require.True(t, ok)
	firstSub, err := frontend.Subscribe(first)
	require.NoError(t, err)
	otherSub, err := frontend.Subscribe(other)
	require.NoError(t, err)
	_, err = frontend.Attach(first, firstSub.ID)
	require.NoError(t, err)
	_, err = frontend.Attach(other, otherSub.ID)
	require.NoError(t, err)
	events := make(map[string]Change)
	s.emit = func(topic string, change Change) { events[topic] = change }
	calls := 0
	parent, children, err := s.BeginUserActionBatchForCaller(nativeAttemptOwner, caller, taskSpec("Batch"),
		[]sdk.Spec{taskSpec("First")}, func() error { calls++; return nil })
	require.NoError(t, err)
	require.Equal(t, cancellationAvailable, events["activity/change/"+firstSub.ID].Records[0].Task.Cancellation)
	otherTask := events["activity/change/"+otherSub.ID].Records[0].Task
	require.Equal(t, cancellationUnsupported, otherTask.Cancellation)
	require.Empty(t, otherTask.CancelEffect)
	view, err := frontend.Snapshot(first)
	require.NoError(t, err)
	require.Equal(t, cancellationAvailable, nativeActionView(t, view, parent.ID).Task.Cancellation)
	fresh, err := frontend.Subscribe(other)
	require.NoError(t, err)
	require.Equal(t, cancellationUnsupported, nativeActionView(t, fresh.Snapshot, parent.ID).Task.Cancellation)
	attached, err := frontend.Attach(other, fresh.ID)
	require.NoError(t, err)
	require.Equal(t, cancellationUnsupported, nativeActionView(t, attached, parent.ID).Task.Cancellation)
	var mark sdk.SetPresentationRequest
	mark.ID, mark.Read = parent.ID, new(true)
	updated, err := frontend.SetPresentation(other, mark)
	require.NoError(t, err)
	require.Equal(t, cancellationUnsupported, updated.Task.Cancellation)
	_, err = frontend.RequestCancellation(other, parent.ID)
	require.Error(t, err)
	_, err = frontend.RequestCancellation(fallback, parent.ID)
	require.Error(t, err, "Wails fallback is not an authenticated window")
	_, err = s.RequestCancellation(parent.ID)
	require.Error(t, err, "Go cancellation without the admitting caller is not authorized")
	_, err = frontend.RequestCancellation(first, children[0].ID)
	require.Error(t, err)
	require.Zero(t, calls)
	for range 2 {
		got, cancelErr := frontend.RequestCancellation(first, parent.ID)
		require.NoError(t, cancelErr)
		require.Equal(t, cancellationRequested, got.Task.Cancellation)
	}
	require.Equal(t, 1, calls)
}

type batchPageWindow struct {
	batchTestWindow
	client string
}

func (w *batchPageWindow) ClientID() string { return w.client }

func TestNativeActionBatchCancellationProjectionFencesReplacedSocket(t *testing.T) {
	s, _ := newActionBaselineService(t)
	synctest.Test(t, func(t *testing.T) {
		const client = "page"
		var current atomic.Pointer[batchPageWindow]
		first := &batchPageWindow{
			batchTestWindow: batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: 1}},
			client:          client,
		}
		current.Store(first)
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(id string) application.Window {
			if window := current.Load(); id == client && window != nil {
				return window
			}
			return nil
		}, time.Second))
		t.Cleanup(func() {
			current.Store(nil)
			time.Sleep(3 * time.Second) // Advance the realm's two retirement sweeps on the virtual clock.
		})
		var frontend FrontendService
		frontend.Service, frontend.Realm = s, realm
		ctx := invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, first), client)
		admitted, err := invocation.NewBoundary(nil).Admit(invocation.NewAuthenticatedWindows(realm).Context(ctx), "actions.bulk", invocation.Target{})
		require.NoError(t, err)
		caller, ok := invocation.FromContext(admitted)
		require.True(t, ok)
		sub, err := frontend.Subscribe(ctx)
		require.NoError(t, err)
		_, err = frontend.Attach(ctx, sub.ID)
		require.NoError(t, err)
		var latest Change
		s.emit = func(_ string, change Change) { latest = change }
		parent, _, err := s.BeginUserActionBatchForCaller(nativeAttemptOwner, caller, taskSpec("Batch"),
			[]sdk.Spec{taskSpec("First")}, func() error { return nil })
		require.NoError(t, err)
		require.Equal(t, cancellationAvailable, latest.Records[0].Task.Cancellation)

		replacement := &batchPageWindow{
			batchTestWindow: batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: 2}},
			client:          client,
		}
		current.Store(replacement)
		require.NoError(t, caller.Principal().WindowLifetime().Err(), "socket replacement precedes the retirement sweep")
		_, err = s.ReportOwnedTask(nativeAttemptOwner, sdk.ReportTaskRequest{
			ID: parent.ID, Presentation: parent.Presentation, State: stateRunning, ObservedAt: "", Data: nil,
		})
		require.NoError(t, err)
		require.Equal(t, cancellationUnsupported, latest.Records[0].Task.Cancellation)

		reopened := invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, replacement), client)
		newCall, err := invocation.NewBoundary(nil).Admit(invocation.NewAuthenticatedWindows(realm).Context(reopened), "actions.bulk", invocation.Target{})
		require.NoError(t, err)
		newCaller, ok := invocation.FromContext(newCall)
		require.True(t, ok)
		require.NotEqual(t, caller.Principal(), newCaller.Principal())
		newParent, _, err := s.BeginUserActionBatchForCaller(nativeAttemptOwner, newCaller, taskSpec("New batch"),
			[]sdk.Spec{taskSpec("First")}, func() error { return nil })
		require.NoError(t, err)
		before := latest.Records[0]
		require.Equal(t, newParent.ID, before.ID)
		require.Equal(t, cancellationUnsupported, before.Task.Cancellation, "the batch can commit before the subscription rebinds")

		view, err := frontend.Snapshot(reopened)
		require.NoError(t, err)
		require.Equal(t, cancellationUnsupported, nativeActionView(t, view, parent.ID).Task.Cancellation)
		nowOwned := nativeActionView(t, view, newParent.ID)
		require.Equal(t, before.Revision, nowOwned.Revision)
		require.Equal(t, cancellationAvailable, nowOwned.Task.Cancellation, "rebind changes view authority, not durable history")
		require.Equal(t, cancelEffectStop, nowOwned.Task.CancelEffect)

		require.NoError(t, frontend.Heartbeat(ctx, sub.ID), "a stale socket can renew its document lease but not rebind the view")
		_, err = s.ReportOwnedTask(nativeAttemptOwner, sdk.ReportTaskRequest{
			ID: newParent.ID, Presentation: newParent.Presentation, State: stateRunning, ObservedAt: "", Data: nil,
		})
		require.NoError(t, err)
		require.Equal(t, cancellationAvailable, latest.Records[0].Task.Cancellation, "the existing subscription follows its document")
		_, err = frontend.RequestCancellation(reopened, parent.ID)
		require.Error(t, err, "rebind does not transfer an earlier batch's cancellation capability")
		got, err := frontend.RequestCancellation(reopened, newParent.ID)
		require.NoError(t, err)
		require.Equal(t, cancellationRequested, got.Task.Cancellation)
	})
}

func TestNativeActionDiskValidationRejectsSpoofedLineage(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec, pin := nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection)
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "")
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateFailed)
	second, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID)
	require.NoError(t, err)
	parent, children, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"), []sdk.Spec{taskSpec("Child")}, nil)
	require.NoError(t, err)
	data, err := root.ReadFile("activities.json")
	require.NoError(t, err)

	for name, spoof := range map[string]func(*diskState){
		"missing host actor": func(d *diskState) {
			entry := d.Records[second.ID]
			entry.Actor = nil
			d.Records[second.ID] = entry
		},
		"foreign owner": func(d *diskState) {
			entry := d.Records[second.ID]
			entry.Owner, entry.Record.Source.PluginID = "native:beta", "beta"
			d.Records[second.ID] = entry
		},
		"different digest": func(d *diskState) {
			d.Records[second.ID].Record.Action.Digest = strings.Repeat("b", 64)
		},
		"false retry root": func(d *diskState) {
			d.Records[second.ID].NativeAction.RetryRootID = parent.ID
		},
		"unconsumed predecessor": func(d *diskState) {
			d.Records[first.ID].NativeAction.Superseded = false
		},
		"typed payload": func(d *diskState) {
			entry := d.Records[second.ID]
			value := new(resourcev2.Value)
			value.Kind, value.String = "string", "not safe replay metadata"
			entry.Record.Data = value
			d.Records[second.ID] = entry
		},
		"foreign batch route": func(d *diskState) {
			entry := d.Records[children[0].ID]
			entry.Record.Source.ConnectionID = "other"
			d.Records[children[0].ID] = entry
		},
		"forged batch child": func(d *diskState) {
			entry := d.Records[children[0].ID]
			entry.NativeAction = nil
			d.Records[children[0].ID] = entry
		},
	} {
		t.Run(name, func(t *testing.T) {
			state, decodeErr := decodePersistedState(data)
			require.NoError(t, decodeErr)
			spoof(&state)
			bad, marshalErr := json.Marshal(state)
			require.NoError(t, marshalErr)
			_, reloadErr := decodePersistedState(bad)
			require.Error(t, reloadErr)
		})
	}
}
