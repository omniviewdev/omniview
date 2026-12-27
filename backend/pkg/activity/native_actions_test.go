package activity

import (
	"context"
	"encoding/json"
	"errors"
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

	"github.com/omniviewdev/omniview/backend/pkg/access"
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
	first, err := s.BeginUserTypeActionAttempt(nativeAttemptOwner, spec, pin, target, "", nil)
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateDenied)
	zones[0] = "changed"
	view := nativeActionView(t, s.Snapshot(), first.ID)
	require.Equal(t, &Actor{Kind: "you", SessionLabel: ""}, view.Actor)
	require.True(t, view.RetryEligible)
	_, err = s.BeginUserTypeActionAttempt(nativeAttemptOwner, spec, pin, target, first.ID, nil)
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
	second, err := reopened.BeginUserTypeActionAttempt(nativeAttemptOwner, spec, pin, target, first.ID, nil)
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

// A run that a finding started is bound to what the person approved then. A retry would repeat it without that, so none is offered.
func TestNativeActionRetryIsNotOfferedForARunWithAnOrigin(t *testing.T) {
	s, _ := newActionBaselineService(t)
	pin := nativeAttemptPin(sdkaction.ScopeConnection)
	spec := nativeAttemptSpec()
	origin := &access.Origin{Kind: "fix", CheckID: "check", CheckVersion: "1", FindingID: "finding", FixID: "repair", EvidenceHash: strings.Repeat("a", 64), OfRun: ""}
	for _, outcome := range []string{stateFailed, stateDenied, stateCancelled} {
		record, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", origin)
		require.NoError(t, err)
		finishNativeAttempt(t, s, record, outcome)

		require.False(t, nativeActionView(t, s.Snapshot(), record.ID).RetryEligible, outcome)
		before := s.Snapshot()
		_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, record.ID, nil)
		require.ErrorIs(t, err, ErrActionRetryUnavailable, outcome)
		require.Equal(t, before, s.Snapshot(), outcome)
		fromOrigin, owned := s.OwnedActionAttempt(nativeAttemptOwner, record.ID)
		require.True(t, fromOrigin && owned, outcome)
		fromOrigin, owned = s.OwnedActionAttempt("native:beta", record.ID)
		require.False(t, fromOrigin || owned, "another owner's run")
	}

	plain, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", nil)
	require.NoError(t, err)
	finishNativeAttempt(t, s, plain, stateFailed)
	require.True(t, nativeActionView(t, s.Snapshot(), plain.ID).RetryEligible)
	fromOrigin, owned := s.OwnedActionAttempt(nativeAttemptOwner, plain.ID)
	require.False(t, fromOrigin)
	require.True(t, owned)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, plain.ID, nil)
	require.NoError(t, err)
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
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", nil)
	require.NoError(t, err)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	finishNativeAttempt(t, s, first, stateFailed)
	before := s.Snapshot()

	other := spec
	other.Source = &sdk.Source{PluginID: "beta", ConnectionID: "cluster", Resource: nil}
	_, err = s.BeginUserActionAttempt("native:beta", other, nativeAttemptPin(sdkaction.ScopeConnection), first.ID, nil)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	wrong := pin
	wrong.Digest = strings.Repeat("b", 64)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, wrong, first.ID, nil)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	*spec.Source.Resource.Reference.Incarnation = "new"
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
	*spec.Source.Resource.Reference.Incarnation = "old"
	spec.ParentID = first.ID
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
	require.Error(t, err)
	spec.ParentID = ""
	require.Equal(t, before, s.Snapshot())

	for _, outcome := range []string{stateUnknown, stateSucceeded} {
		record, startErr := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", nil)
		require.NoError(t, startErr)
		finishNativeAttempt(t, s, record, outcome)
		_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, record.ID, nil)
		require.ErrorIs(t, err, ErrActionRetryUnavailable)
	}
	legacy, err := s.BeginUserActionTask(nativeAttemptOwner, spec, nil)
	require.NoError(t, err)
	finishNativeAttempt(t, s, legacy, stateFailed)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, legacy.ID, nil)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)

	pluginOwner := "plugin:alpha:generation"
	require.NoError(t, s.ActivateProducer(pluginOwner))
	_, err = s.BeginUserActionAttempt(pluginOwner, spec, pin, "", nil)
	require.Error(t, err)
	wrong.Digest = "invalid"
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, wrong, "", nil)
	require.Error(t, err)
}

func TestNativeActionRetryAllowsOnlyOneConcurrentSuccessor(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec, pin := nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection)
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", nil)
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateFailed)

	var retries sync.WaitGroup
	start := make(chan struct{})
	accepted := make(chan sdk.Record, 2)
	failures := make(chan error, 2)
	for range 2 {
		retries.Go(func() {
			<-start
			if next, retryErr := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil); retryErr != nil {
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

	// A presentation edit makes the first attempt newer in history order than
	// its successor. Trimming must not revive it.
	finishNativeAttempt(t, s, second, stateCancelled)
	_, err = s.SetPresentation(sdk.SetPresentationRequest{ID: first.ID, Read: new(true)})
	require.NoError(t, err)
	firstStored := s.state.Records[first.ID]
	for i := range historyLimit - 2 {
		id := fmt.Sprintf("%032x", i)
		s.state.Revision++
		run := firstStored.Record
		run.ID, run.Revision, run.Task = id, s.state.Revision, &sdk.Task{State: stateSucceeded, Cancellation: cancellationUnsupported}
		run.Action, run.Presentation = nil, taskSpec("Retained history").Presentation
		s.state.Records[id] = storedRecord{Owner: nativeAttemptOwner, Actor: nil, NativeAction: nil, Record: run}
		s.tally = nil
	}
	endedTask(t, s, nativeAttemptOwner, "later", stateSucceeded)
	_, err = s.CurrentOwnedTask(nativeAttemptOwner, second.ID)
	require.Error(t, err)
	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	superseded := nativeActionView(t, reopened.Snapshot(), first.ID)
	require.False(t, superseded.RetryEligible)
	require.True(t, superseded.RetrySuperseded)
	_, err = reopened.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
	require.ErrorIs(t, err, ErrActionRetryUnavailable)
}

func TestNativeActionRetryWriteFailureLeavesPredecessorEligible(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec, pin := nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection)
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", nil)
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateFailed)

	before := s.Snapshot()
	restore := obstructActionProgressStore(t, root)
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
	restore()
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrActionRetryUnavailable)
	require.Equal(t, before, s.Snapshot())
	require.Equal(t, before, readActionBaselineSnapshot(t, root))
	_, err = s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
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
			_, err = s.BeginUserActionTask(owner, forged, nil)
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
			s.tally = nil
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

func admitNativeActionStopCaller(ctx context.Context, t *testing.T) invocation.Request {
	t.Helper()
	// Admit the same operation for an external agent so registration, not admission, rejects it.
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
		return nil
	}))
	admitted, err := boundary.Admit(ctx, "resource.StreamAction",
		invocation.Target{Provider: "alpha", Connection: "cluster", ResourceType: "", Object: "", Action: "restart", Scope: nil})
	require.NoError(t, err)
	caller, ok := invocation.FromContext(admitted)
	require.True(t, ok)
	return caller
}

func beginNativeStreamingAttempt(t *testing.T, s *Service) sdk.Record {
	t.Helper()
	pin := nativeAttemptPin(sdkaction.ScopeConnection)
	pin.Streaming = true
	attempt, err := s.BeginUserActionAttempt(nativeAttemptOwner, nativeAttemptSpec(), pin, "", nil)
	require.NoError(t, err)
	return attempt
}

func reportNativeAttemptRunning(t *testing.T, s *Service, attempt sdk.Record) {
	t.Helper()
	_, err := s.ReportOwnedTask(nativeAttemptOwner, sdk.ReportTaskRequest{
		ID: attempt.ID, Presentation: attempt.Presentation, State: stateRunning, ObservedAt: "", Data: nil,
	})
	require.NoError(t, err)
}

func TestNativeActionStopProjectsOnlyToItsAuthenticatedWindow(t *testing.T) {
	for _, tc := range []struct {
		outcome      string
		cancellation string
	}{
		{stateCancelled, cancellationAcknowledged},
		{stateSucceeded, cancellationUnsupported},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			s, root := newActionBaselineService(t)
			realm := invocation.NewWindowRealm(nil)
			frontend := &FrontendService{Service: s, Realm: realm}
			fallback := batchTestCaller(1)
			owner := invocation.WithNativeWindowID(fallback, 1)
			other := invocation.WithNativeWindowID(batchTestCaller(2), 2)
			caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(owner), t)
			attempt := beginNativeStreamingAttempt(t, s)

			ownerSub, err := frontend.Subscribe(owner)
			require.NoError(t, err)
			otherSub, err := frontend.Subscribe(other)
			require.NoError(t, err)
			_, err = frontend.Attach(owner, ownerSub.ID)
			require.NoError(t, err)
			_, err = frontend.Attach(other, otherSub.ID)
			require.NoError(t, err)
			changes := make(map[string]Change)
			s.emit = func(topic string, change Change) { changes[topic] = change }
			emitted := func(sub Subscription) Record {
				t.Helper()
				change := changes["activity/change/"+sub.ID]
				return nativeActionView(t, Snapshot{Revision: change.Revision, Records: change.Records}, attempt.ID)
			}

			calls := 0
			stop := func() error { calls++; return nil }
			require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
			reportNativeAttemptRunning(t, s, attempt)
			offer := emitted(ownerSub)
			require.Equal(t, stateRunning, offer.Task.State)
			require.Equal(t, cancellationAvailable, offer.Task.Cancellation)
			require.Equal(t, cancelEffectStop, offer.Task.CancelEffect)
			require.Equal(t, cancellationUnsupported, emitted(otherSub).Task.Cancellation)
			require.Empty(t, emitted(otherSub).Task.CancelEffect)

			for _, observer := range []struct {
				ctx          context.Context
				cancellation string
				effect       string
			}{
				{owner, cancellationAvailable, cancelEffectStop},
				{other, cancellationUnsupported, ""},
				{fallback, cancellationUnsupported, ""},
			} {
				view, snapshotErr := frontend.Snapshot(observer.ctx)
				require.NoError(t, snapshotErr)
				fresh, subscribeErr := frontend.Subscribe(observer.ctx)
				require.NoError(t, subscribeErr)
				attached, attachErr := frontend.Attach(observer.ctx, fresh.ID)
				require.NoError(t, attachErr)
				for _, snapshot := range []Snapshot{view, fresh.Snapshot, attached} {
					task := nativeActionView(t, snapshot, attempt.ID).Task
					require.Equal(t, observer.cancellation, task.Cancellation)
					require.Equal(t, observer.effect, task.CancelEffect)
				}
			}

			assertNoDurableStop := func() {
				t.Helper()
				data, readErr := root.ReadFile("activity-history.json")
				require.NoError(t, readErr)
				disk, _, decodeErr := decodePersistedState(data)
				require.NoError(t, decodeErr)
				require.Contains(t, disk.Records, attempt.ID)
				task := disk.Records[attempt.ID].Record.Task
				require.Equal(t, cancellationUnsupported, task.Cancellation)
				require.Empty(t, task.CancelEffect)
				require.NotContains(t, string(data), caller.ID())
				require.NotContains(t, string(data), caller.Principal().Owner())
			}
			assertNoDurableStop()
			for _, ctx := range []context.Context{other, fallback} {
				_, err = frontend.RequestCancellation(ctx, attempt.ID)
				require.Error(t, err)
			}
			_, err = s.RequestCancellation(attempt.ID)
			require.Error(t, err, "a generic Go caller cannot request the window's stop")
			require.Zero(t, calls)

			requested, err := frontend.RequestCancellation(owner, attempt.ID)
			require.NoError(t, err)
			require.Equal(t, stateRunning, requested.Task.State)
			require.Empty(t, requested.FinishedAt)
			require.Equal(t, cancellationRequested, requested.Task.Cancellation)
			require.Equal(t, cancelEffectStop, requested.Task.CancelEffect)
			require.Greater(t, requested.Revision, offer.Revision)
			require.Equal(t, cancellationRequested, emitted(ownerSub).Task.Cancellation)
			require.Equal(t, cancellationUnsupported, emitted(otherSub).Task.Cancellation)
			require.Empty(t, emitted(otherSub).Task.CancelEffect)
			assertNoDurableStop()

			again, err := frontend.RequestCancellation(owner, attempt.ID)
			require.NoError(t, err)
			require.Equal(t, requested.Revision, again.Revision)
			require.Equal(t, cancellationRequested, again.Task.Cancellation)
			require.Equal(t, 1, calls)

			reportNativeAttemptRunning(t, s, attempt)
			require.Equal(t, cancellationRequested, emitted(ownerSub).Task.Cancellation)
			require.Equal(t, cancellationUnsupported, emitted(otherSub).Task.Cancellation)
			require.Equal(t, cancellationUnsupported, nativeActionView(t, s.Snapshot(), attempt.ID).Task.Cancellation)

			finishNativeAttempt(t, s, attempt, tc.outcome)
			for _, sub := range []Subscription{ownerSub, otherSub} {
				terminal := emitted(sub)
				require.Equal(t, tc.outcome, terminal.Task.State)
				require.NotEmpty(t, terminal.FinishedAt)
				require.Equal(t, tc.cancellation, terminal.Task.Cancellation)
				require.Empty(t, terminal.Task.CancelEffect)
			}
			_, err = frontend.RequestCancellation(owner, attempt.ID)
			require.Error(t, err)
			require.Error(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
			require.Equal(t, 1, calls)
		})
	}
}

func TestNativeActionStopRetriesAfterWriteFailureAndPreservesProviderOutcome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		realm := invocation.NewWindowRealm(nil)
		frontend := &FrontendService{Service: s, Realm: realm}
		window := invocation.WithNativeWindowID(batchTestCaller(1), 1)
		caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(window), t)
		attempt := beginNativeStreamingAttempt(t, s)
		stops := 0
		require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, func() error {
			stops++
			_, finishErr := s.FinishOwnedTask(nativeAttemptOwner, sdk.FinishTaskRequest{
				ID: attempt.ID, State: stateSucceeded, Presentation: nil, Data: nil,
			})
			return finishErr
		}))
		reportNativeAttemptRunning(t, s, attempt)
		before, err := frontend.Snapshot(window)
		require.NoError(t, err)

		restore := obstructActionProgressStore(t, root)
		_, err = frontend.RequestCancellation(window, attempt.ID)
		restore()
		require.Error(t, err)
		require.Zero(t, stops)
		after, err := frontend.Snapshot(window)
		require.NoError(t, err)
		require.Equal(t, before, after)

		_, err = frontend.RequestCancellation(window, attempt.ID)
		require.NoError(t, err)
		require.Equal(t, 1, stops)
		view, err := frontend.Snapshot(window)
		require.NoError(t, err)
		terminal := nativeActionView(t, view, attempt.ID)
		require.Equal(t, stateSucceeded, terminal.Task.State)
		require.Equal(t, cancellationUnsupported, terminal.Task.Cancellation)
		_, err = frontend.RequestCancellation(window, attempt.ID)
		require.Error(t, err)
		require.Equal(t, 1, stops)
	})
}

func TestNativeActionStopRestoresAvailabilityAfterCallbackFailure(t *testing.T) {
	for _, tc := range []struct {
		name         string
		failStore    bool
		cancellation string
	}{
		{"explicit retry", false, cancellationAvailable},
		{"restoration write fails", true, cancellationUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, root := newActionBaselineService(t)
			realm := invocation.NewWindowRealm(nil)
			frontend := &FrontendService{Service: s, Realm: realm}
			window := invocation.WithNativeWindowID(batchTestCaller(1), 1)
			caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(window), t)
			attempt := beginNativeStreamingAttempt(t, s)
			sub, err := frontend.Subscribe(window)
			require.NoError(t, err)
			_, err = frontend.Attach(window, sub.ID)
			require.NoError(t, err)
			var changes []Change
			s.emit = func(_ string, change Change) { changes = append(changes, change) }

			providerErr := errors.New("temporary stop failure")
			var restore func()
			stops := 0
			stop := func() error {
				stops++
				if stops != 1 {
					return nil
				}
				if tc.failStore {
					restore = obstructActionProgressStore(t, root)
				}
				return providerErr
			}
			require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
			reportNativeAttemptRunning(t, s, attempt)
			changes = nil

			_, err = frontend.RequestCancellation(window, attempt.ID)
			if restore != nil {
				restore()
			}
			require.ErrorIs(t, err, providerErr)
			if tc.failStore {
				require.ErrorContains(t, err, "restore action stop availability")
			}
			require.Equal(t, 1, stops)
			require.Len(t, changes, 2)
			require.Len(t, changes[0].Records, 1)
			require.Len(t, changes[1].Records, 1)
			requested, afterFailure := changes[0].Records[0], changes[1].Records[0]
			require.Equal(t, cancellationRequested, requested.Task.Cancellation)
			require.Equal(t, stateRunning, afterFailure.Task.State)
			require.Equal(t, tc.cancellation, afterFailure.Task.Cancellation)
			view, err := frontend.Snapshot(window)
			require.NoError(t, err)
			require.Equal(t, afterFailure, nativeActionView(t, view, attempt.ID))
			require.Equal(t, cancellationUnsupported, nativeActionView(t, s.Snapshot(), attempt.ID).Task.Cancellation)

			if tc.failStore {
				require.Empty(t, afterFailure.Task.CancelEffect)
				require.Equal(t, requested.Revision, afterFailure.Revision)
				_, err = frontend.RequestCancellation(window, attempt.ID)
				require.Error(t, err)
				require.Error(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
				require.Equal(t, 1, stops)
				return
			}
			require.Equal(t, cancelEffectStop, afterFailure.Task.CancelEffect)
			require.Greater(t, afterFailure.Revision, requested.Revision)
			retried, err := frontend.RequestCancellation(window, attempt.ID)
			require.NoError(t, err)
			require.Equal(t, cancellationRequested, retried.Task.Cancellation)
			require.Greater(t, retried.Revision, afterFailure.Revision)
			require.Equal(t, 2, stops)
		})
	}
}

func TestNativeActionStopCallbackFailureCannotRestoreEndedAttempt(t *testing.T) {
	for _, outcome := range []string{stateSucceeded, stateUnknown} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := newActionBaselineService(t)
				realm := invocation.NewWindowRealm(nil)
				frontend := &FrontendService{Service: s, Realm: realm}
				window := invocation.WithNativeWindowID(batchTestCaller(1), 1)
				caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(window), t)
				attempt := beginNativeStreamingAttempt(t, s)
				providerErr := errors.New("stop failed after the attempt ended")
				var endedRevision uint64
				require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, func() error {
					if outcome == stateUnknown {
						require.NoError(t, s.Shutdown())
					} else {
						finishNativeAttempt(t, s, attempt, outcome)
					}
					endedRevision = s.Snapshot().Revision
					return providerErr
				}))
				reportNativeAttemptRunning(t, s, attempt)

				_, err := frontend.RequestCancellation(window, attempt.ID)
				require.ErrorIs(t, err, providerErr)
				view, err := frontend.Snapshot(window)
				require.NoError(t, err)
				require.Equal(t, endedRevision, view.Revision)
				record := nativeActionView(t, view, attempt.ID)
				require.Equal(t, outcome, record.Task.State)
				require.Equal(t, cancellationUnsupported, record.Task.Cancellation)
				require.Empty(t, record.Task.CancelEffect)
				_, err = frontend.RequestCancellation(window, attempt.ID)
				require.Error(t, err)
			})
		})
	}
}

func TestNativeActionStopWithdrawsWhenTerminalWriteFails(t *testing.T) {
	s, root := newActionBaselineService(t)
	realm := invocation.NewWindowRealm(nil)
	frontend := &FrontendService{Service: s, Realm: realm}
	window := invocation.WithNativeWindowID(batchTestCaller(1), 1)
	caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(window), t)
	attempt := beginNativeStreamingAttempt(t, s)
	sub, err := frontend.Subscribe(window)
	require.NoError(t, err)
	_, err = frontend.Attach(window, sub.ID)
	require.NoError(t, err)
	var changes []Change
	s.emit = func(_ string, change Change) { changes = append(changes, change) }

	stop := func() error { t.Error("stop ran after terminal observation"); return nil }
	require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
	reportNativeAttemptRunning(t, s, attempt)
	require.Len(t, changes, 1)
	running := changes[0]
	require.Len(t, running.Records, 1)
	require.Equal(t, cancellationAvailable, running.Records[0].Task.Cancellation)

	restore := obstructActionProgressStore(t, root)
	finish := sdk.FinishTaskRequest{ID: attempt.ID, State: stateSucceeded, Presentation: nil, Data: nil}
	_, err = s.FinishOwnedTask(nativeAttemptOwner, finish)
	restore()
	require.Error(t, err)
	require.Len(t, changes, 2)
	withdrawal := changes[1]
	require.Equal(t, running.Revision, withdrawal.Revision)
	require.Empty(t, withdrawal.RemovedIDs)
	require.Len(t, withdrawal.Records, 1)
	withdrawn := withdrawal.Records[0]
	require.Equal(t, attempt.ID, withdrawn.ID)
	require.Equal(t, running.Records[0].Revision, withdrawn.Revision)
	require.Equal(t, stateRunning, withdrawn.Task.State)
	require.Equal(t, cancellationUnsupported, withdrawn.Task.Cancellation)
	require.Empty(t, withdrawn.Task.CancelEffect)

	view, err := frontend.Snapshot(window)
	require.NoError(t, err)
	require.Equal(t, withdrawn, nativeActionView(t, view, attempt.ID))
	_, err = frontend.RequestCancellation(window, attempt.ID)
	require.Error(t, err)
	require.Error(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, stop))
	terminal, err := s.FinishOwnedTask(nativeAttemptOwner, finish)
	require.NoError(t, err)
	require.Equal(t, stateSucceeded, terminal.Task.State)
}

func TestNativeActionStopWithdrawsAfterPartialShutdownWriteFailure(t *testing.T) {
	s, root := newActionBaselineService(t)
	realm := invocation.NewWindowRealm(nil)
	frontend := &FrontendService{Service: s, Realm: realm}
	window := invocation.WithNativeWindowID(batchTestCaller(1), 1)
	caller := admitNativeActionStopCaller(invocation.NewAuthenticatedWindows(realm).Context(window), t)
	for range 2 {
		attempt := beginNativeStreamingAttempt(t, s)
		require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, func() error {
			t.Error("stop ran after shutdown")
			return nil
		}))
		reportNativeAttemptRunning(t, s, attempt)
	}
	sub, err := frontend.Subscribe(window)
	require.NoError(t, err)
	before, err := frontend.Attach(window, sub.ID)
	require.NoError(t, err)
	require.Len(t, before.Records, 2)
	for _, record := range before.Records {
		require.Equal(t, cancellationAvailable, record.Task.Cancellation)
	}

	var changes []Change
	var restore func()
	s.emit = func(_ string, change Change) {
		changes = append(changes, change)
		if len(changes) == 1 {
			restore = obstructActionProgressStore(t, root)
		}
	}
	err = s.Shutdown()
	require.NotNil(t, restore, "one terminal record must commit before storage is blocked")
	restore()
	require.Error(t, err)

	require.Len(t, changes, 2)
	committed, withdrawal := changes[0], changes[1]
	require.Len(t, committed.Records, 1)
	require.Equal(t, stateUnknown, committed.Records[0].Task.State)
	require.Equal(t, committed.Revision, withdrawal.Revision)
	require.Empty(t, withdrawal.RemovedIDs)
	require.Len(t, withdrawal.Records, 1)
	stillRunning := withdrawal.Records[0]
	require.NotEqual(t, committed.Records[0].ID, stillRunning.ID)
	original := nativeActionView(t, before, stillRunning.ID)
	require.Equal(t, original.Revision, stillRunning.Revision)
	require.Equal(t, stateRunning, stillRunning.Task.State)
	require.Equal(t, cancellationUnsupported, stillRunning.Task.Cancellation)
	require.Empty(t, stillRunning.Task.CancelEffect)

	view, err := frontend.Snapshot(window)
	require.NoError(t, err)
	require.Equal(t, stillRunning, nativeActionView(t, view, stillRunning.ID))
	_, err = frontend.RequestCancellation(window, stillRunning.ID)
	require.Error(t, err)
	require.NoError(t, s.Shutdown())
	require.Len(t, changes, 3)
	require.Len(t, changes[2].Records, 1)
	require.Equal(t, stillRunning.ID, changes[2].Records[0].ID)
	require.Equal(t, stateUnknown, changes[2].Records[0].Task.State)
}

func TestNativeActionStopProjectionFencesReplacedSocket(t *testing.T) {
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
		frontend := &FrontendService{Service: s, Realm: realm}
		ctx := invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, first), client)
		windows := invocation.NewAuthenticatedWindows(realm)
		caller := admitNativeActionStopCaller(windows.Context(ctx), t)
		sub, err := frontend.Subscribe(ctx)
		require.NoError(t, err)
		_, err = frontend.Attach(ctx, sub.ID)
		require.NoError(t, err)
		var latest Change
		s.emit = func(_ string, change Change) { latest = change }
		report := func(attempt sdk.Record, want string) {
			t.Helper()
			reportNativeAttemptRunning(t, s, attempt)
			task := nativeActionView(t, Snapshot{Revision: latest.Revision, Records: latest.Records}, attempt.ID).Task
			require.Equal(t, want, task.Cancellation)
		}
		var oldStops, newStops int
		attempt := beginNativeStreamingAttempt(t, s)
		require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, func() error {
			oldStops++
			return nil
		}))
		report(attempt, cancellationAvailable)

		replacement := &batchPageWindow{
			batchTestWindow: batchTestWindow{activityTestWindow: activityTestWindow{Window: nil, id: 2}},
			client:          client,
		}
		current.Store(replacement)
		require.NoError(t, caller.Principal().WindowLifetime().Err(), "replacement precedes retirement")
		_, err = frontend.RequestCancellation(ctx, attempt.ID)
		require.Error(t, err, "a replaced socket cannot stop even its own attempt")
		report(attempt, cancellationUnsupported)

		reopened := invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, replacement), client)
		newCaller := admitNativeActionStopCaller(windows.Context(reopened), t)
		fresh := beginNativeStreamingAttempt(t, s)
		require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, fresh.ID, newCaller, func() error {
			newStops++
			return nil
		}))
		report(fresh, cancellationUnsupported)

		require.NoError(t, frontend.Heartbeat(reopened, sub.ID))
		require.NoError(t, frontend.Heartbeat(ctx, sub.ID), "a stale heartbeat cannot recover view authority")
		report(fresh, cancellationAvailable)
		report(attempt, cancellationUnsupported)
		_, err = frontend.RequestCancellation(reopened, attempt.ID)
		require.Error(t, err, "rebind cannot transfer the original stop capability")
		_, err = frontend.RequestCancellation(ctx, fresh.ID)
		require.Error(t, err)
		got, err := frontend.RequestCancellation(reopened, fresh.ID)
		require.NoError(t, err)
		require.Equal(t, cancellationRequested, got.Task.Cancellation)
		require.Zero(t, oldStops)
		require.Equal(t, 1, newStops)

		time.Sleep(3 * time.Second)
		synctest.Wait()
		require.Error(t, caller.Principal().WindowLifetime().Err())
		unbound := beginNativeStreamingAttempt(t, s)
		require.Error(t, s.RegisterUserActionStop(nativeAttemptOwner, unbound.ID, caller, func() error {
			t.Error("retired socket registered a stop")
			return nil
		}))
	})
}

func TestNativeActionStopRejectsUnauthorizedRegistration(t *testing.T) {
	s, _ := newActionBaselineService(t)
	realm := invocation.NewWindowRealm(nil)
	frontend := &FrontendService{Service: s, Realm: realm}
	window := invocation.WithNativeWindowID(batchTestCaller(1), 1)
	authenticated := invocation.NewAuthenticatedWindows(realm).Context(window)
	caller := admitNativeActionStopCaller(authenticated, t)
	foreign, err := invocation.NewBoundary(nil).Admit(authenticated, "resource.StreamAction",
		invocation.Target{Provider: "alpha", Connection: "other", ResourceType: "", Object: "", Action: "restart", Scope: nil})
	require.NoError(t, err)
	foreignCaller, ok := invocation.FromContext(foreign)
	require.True(t, ok)
	agentCaller := admitNativeActionStopCaller(invocation.NewScope(invocation.KindAgent).Context(t.Context()), t)
	unboundUI := admitNativeActionStopCaller(invocation.NewScope(invocation.KindWindow).Context(t.Context()), t)
	attempt := beginNativeStreamingAttempt(t, s)
	nonStreaming, err := s.BeginUserActionAttempt(nativeAttemptOwner, nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection), "", nil)
	require.NoError(t, err)
	agent, err := s.BeginAgentTask(nativeAttemptOwner, *nativeAttemptSpec().Source, "Restart", actorTestSession, nil)
	require.NoError(t, err)
	parent, children, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"), []sdk.Spec{taskSpec("Child")}, nil)
	require.NoError(t, err)

	rejected := func() error { t.Error("rejected callback ran"); return nil }
	for _, tc := range []struct {
		name   string
		id     string
		owner  string
		caller invocation.Request
	}{
		{"wrong producer", attempt.ID, "native:beta", caller},
		{"wrong route", attempt.ID, nativeAttemptOwner, foreignCaller},
		{"agent caller", attempt.ID, nativeAttemptOwner, agentCaller},
		{"agent activity", agent.ID, nativeAttemptOwner, caller},
		{"batch child", children[0].ID, nativeAttemptOwner, caller},
		{"batch parent", parent.ID, nativeAttemptOwner, caller},
		{"non-streaming", nonStreaming.ID, nativeAttemptOwner, caller},
		{"unbound UI", attempt.ID, nativeAttemptOwner, unboundUI},
		{"missing caller", attempt.ID, nativeAttemptOwner, invocation.Request{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Error(t, s.RegisterUserActionStop(tc.owner, tc.id, tc.caller, rejected))
			_, cancelErr := frontend.RequestCancellation(window, tc.id)
			require.Error(t, cancelErr)
		})
	}

	stops := 0
	require.Error(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, nil))
	require.NoError(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, func() error {
		stops++
		return nil
	}))
	require.Error(t, s.RegisterUserActionStop(nativeAttemptOwner, attempt.ID, caller, rejected))
	reportNativeAttemptRunning(t, s, attempt)
	_, err = frontend.RequestCancellation(window, attempt.ID)
	require.NoError(t, err)
	require.Equal(t, 1, stops, "duplicate registration cannot replace the original stop")
}

func TestNativeActionDiskValidationRejectsSpoofedLineage(t *testing.T) {
	s, root := newActionBaselineService(t)
	spec, pin := nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection)
	first, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, "", nil)
	require.NoError(t, err)
	finishNativeAttempt(t, s, first, stateFailed)
	second, err := s.BeginUserActionAttempt(nativeAttemptOwner, spec, pin, first.ID, nil)
	require.NoError(t, err)
	parent, children, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"), []sdk.Spec{taskSpec("Child")}, nil)
	require.NoError(t, err)
	data, err := root.ReadFile("activity-history.json")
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
			state, _, decodeErr := decodePersistedState(data)
			require.NoError(t, decodeErr)
			spoof(&state)
			bad, marshalErr := json.Marshal(state)
			require.NoError(t, marshalErr)
			_, _, reloadErr := decodePersistedState(bad)
			require.Error(t, reloadErr)
		})
	}
}

// A question that nobody answered is no failure of the work, which never began. A view says so, of a record that was saved before too.
func TestViewSaysThatAQuestionWasNotAnswered(t *testing.T) {
	s, root := newActionBaselineService(t)
	finish := func(state, details string) string {
		record, err := s.BeginUserActionAttempt(nativeAttemptOwner, nativeAttemptSpec(), nativeAttemptPin(sdkaction.ScopeConnection), "", nil)
		require.NoError(t, err)
		presentation := record.Presentation
		presentation.Details = details
		_, err = s.FinishOwnedTask(nativeAttemptOwner, sdk.FinishTaskRequest{ID: record.ID, State: state, Presentation: &presentation, Data: nil})
		require.NoError(t, err)
		return record.ID
	}
	declined, refused := finish(stateDenied, QuestionDeclined), finish(stateDenied, "The credential does not allow it.")
	expired, failed, done := finish(stateFailed, QuestionExpired), finish(stateFailed, "The operation exceeded its deadline."), finish(stateSucceeded, QuestionExpired)

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	for _, service := range []*Service{s, reopened} {
		require.True(t, nativeActionView(t, service.Snapshot(), expired).Unanswered)
		require.False(t, nativeActionView(t, service.Snapshot(), failed).Unanswered)
		require.False(t, nativeActionView(t, service.Snapshot(), done).Unanswered)
		require.True(t, nativeActionView(t, service.Snapshot(), declined).Declined)
		require.False(t, nativeActionView(t, service.Snapshot(), refused).Declined)
	}
}
