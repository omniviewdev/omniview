package resource

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

func requireSourceViewEvent(t *testing.T, emitted emittedEvent) viewdata.Event {
	t.Helper()
	require.Len(t, emitted.Data, 1)
	event, ok := emitted.Data[0].(viewdata.Event)
	require.True(t, ok, "unexpected source view payload: %T", emitted.Data[0])
	return event
}

func requireSourceAccessEnd(t *testing.T, events *recordingEmitter, topic, priorGeneration, code string, start int) viewdata.Event {
	t.Helper()
	end := waitSourceView(t, events, topic, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.ViewGeneration != priorGeneration && e.Status != nil && e.Status.State == "failed"
	})
	require.Equal(t, "1", end.Sequence)
	require.Equal(t, resourcev2.Count{Kind: "unknown"}, end.Status.Count)
	require.Nil(t, end.Status.Coverage)
	require.Empty(t, end.Status.Continuity)
	require.Equal(t, &resourcev2.ResourceOperationError{Code: code, Message: "Source session failed."}, end.Status.Error)
	// A refresh may have published authorized rows before the denial was
	// observed. Inspect only the generation started by the denial's reset.
	delivered := events.Events()[start:]
	lastReset, endIndex := -1, -1
	for i, emitted := range delivered {
		if emitted.Key != topic {
			continue
		}
		e := requireSourceViewEvent(t, emitted)
		if e.Kind == "reset" {
			lastReset = i
		}
		if e.Kind == "snapshotEnd" && e.ViewGeneration == end.ViewGeneration {
			endIndex = i
			break
		}
	}
	require.GreaterOrEqual(t, lastReset, 0, "replace the previous snapshot through a reset")
	require.Greater(t, endIndex, lastReset)
	for _, emitted := range delivered[lastReset+1 : endIndex+1] {
		if emitted.Key != topic {
			continue
		}
		e := requireSourceViewEvent(t, emitted)
		require.Empty(t, e.Records)
		require.Empty(t, e.Upserts)
		require.Empty(t, e.Removes)
		require.Empty(t, e.MemberRevisions)
	}
	return end
}

func TestSourceAccessLossRetiresSharedViewsAndGuards(t *testing.T) {
	ref := resourcev2.SchemaDocumentReference{ID: "observed-source", Revision: "r1"}
	gets := 0
	ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		p.ResolveSchemaFunc = referencedSchema(ref)
		p.GetSchemaDocumentFunc = func(_ context.Context, _ resourcev2.AccessRoute, ref resourcev2.SchemaDocumentReference) (resourcev2.SchemaDocument, error) {
			return resourcev2.SchemaDocument{Reference: ref, Dialect: resourcev2.DialectJSONSchema202012, Document: []byte(observedProjectionSchema)}, nil
		}
		p.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			gets++
			return rootTestGet(request), nil
		}
	})
	ctx := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	proof, first, stream := openRootFixture(ctx, t, ctrl, events, provider, target, "ifSupported", "uid")
	// The second view is another window's: the two windows are one audience and read one session.
	siblingCtx := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	second, err := ctrl.openView(siblingCtx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ctrl.closeView(siblingCtx, "p1", second.ViewID)) })
	require.NoError(t, ctrl.syncView(siblingCtx, "p1", second.ViewID))
	secondSnapshot := waitSourceView(t, events, second.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshot" })
	require.Len(t, secondSnapshot.Records, 1)
	require.Equal(t, proof.Reference, secondSnapshot.Records[0].Record.Reference)
	waitSourceView(t, events, second.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })

	// Another connection's session is independent of the failure.
	otherCtx := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	otherTarget := admittedReadTarget(t, ctrl, "p1", "conn-2", "native::Pod")
	otherProof, other, otherStream := openRootFixture(otherCtx, t, ctrl, events, provider, otherTarget, "ifSupported", "uid")
	otherGuard, err := ctrl.GuardObservedReference(otherCtx, "metric.Query", "p1", otherTarget.Target.Route, otherProof.Reference)
	require.NoError(t, err)

	_, _, rootGuard, err := ctrl.AdmitExtensionRoot(ctx, "p1", proof)
	require.NoError(t, err)
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	unwatch, err := ctrl.watchExtensionRoot(ctx, "p1", proof, cancel)
	require.NoError(t, err)
	defer unwatch()
	identityGuard, err := ctrl.GuardObservedReference(ctx, "metric.Query", "p1", target.Target.Route, proof.Reference)
	require.NoError(t, err)
	paths := []string{"/name"}
	body, bodyGuard, err := ctrl.ReadObservedResource(ctx, "p1", target.Target.Route, proof.Reference, paths)
	require.NoError(t, err)
	require.Equal(t, "same-name", body.Map["name"].String)

	ctrl.sources.mu.Lock()
	interest := ctrl.sources.viewInterests[first.ViewID]
	ctrl.sources.mu.Unlock()
	require.NoError(t, ctrl.sources.attachReadInterest(interest))
	var rows []string
	population, err := ctrl.sources.graphPopulation(ctx, interest, func(member sourceMember) error {
		rows = append(rows, member.header.reference.Address.ID)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{proof.Reference.Address.ID}, rows)

	start := len(events.Events())
	sourceSend(stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "private provider detail"}})
	firstGeneration, _, _ := strings.Cut(proof.ViewGeneration, ":")
	firstEnd := requireSourceAccessEnd(t, events, first.ViewID, firstGeneration, "FORBIDDEN", start)
	requireSourceAccessEnd(t, events, second.ViewID, secondSnapshot.ViewGeneration, "FORBIDDEN", start)
	waitSourceViewTransient(t, readCtx.Done())
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(rootGuard(ctx)))
	require.Equal(t, 1, gets, "an old receipt cannot dispatch another Get")
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(identityGuard(ctx)))
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(bodyGuard(ctx)))
	body, guard, err := ctrl.ReadObservedResource(ctx, "p1", target.Target.Route, proof.Reference, paths)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Nil(t, body)
	require.Nil(t, guard)
	require.Equal(t, 1, gets, "observed reads cannot recover an old body through Get")
	waitSourceViewTransient(t, population.changed)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(ctrl.sources.graphPopulationCurrent(population)))
	_, err = ctrl.sources.graphPopulation(ctx, interest, func(sourceMember) error {
		t.Fatal("denied population exposed a member")
		return nil
	})
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))

	start = len(events.Events())
	require.NoError(t, ctrl.syncView(ctx, "p1", first.ViewID))
	requireSourceAccessEnd(t, events, first.ViewID, firstEnd.ViewGeneration, "FORBIDDEN", start)
	require.NoError(t, otherGuard(otherCtx))
	otherRecord := sourceTestRecord(otherTarget.Target, "still-live", "uid-other")
	sourceSend(otherStream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
		Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(otherRecord)},
	}}}})
	change := waitSourceView(t, events, other.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" })
	require.Len(t, change.Upserts, 1)
	require.Equal(t, otherRecord.Reference, change.Upserts[0].Record.Reference)
	states, err := ctrl.GetSourceStates(otherCtx, "p1", otherTarget.Target.Route)
	require.NoError(t, err)
	otherStatus := states.Types[otherTarget.Target.Type]
	require.Equal(t, "following", otherStatus.State)
	require.Equal(t, "exact", otherStatus.Count.Kind)
	require.NotNil(t, otherStatus.Count.Value)
	require.Equal(t, "2", *otherStatus.Count.Value)

	require.NoError(t, ctrl.refreshView(ctx, "p1", first.ViewID))
	reopened := sourceNextOpen(t, provider)
	s := interest.session
	s.mu.Lock()
	count := s.status.Count
	s.mu.Unlock()
	require.Equal(t, resourcev2.Count{Kind: "unknown"}, count, "opening cannot establish a count")
	fresh := sourceTestRecord(target.Target, proof.Reference.Address.ID, *proof.Reference.Incarnation)
	fresh.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "fresh"}
	sourceSend(reopened.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(fresh)}}}})
	sourceSend(reopened.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	freshSnapshot := waitSourceView(t, events, first.ViewID, func(e viewdata.Event) bool {
		return len(e.Records) == 1 && viewdatatest.Exact(e.Records[0].Record).Map["name"].String == "fresh"
	})
	waitSourceView(t, events, first.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.ViewGeneration == freshSnapshot.ViewGeneration
	})
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(rootGuard(ctx)), "reacquisition of the same address and incarnation cannot revive a receipt")
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(bodyGuard(ctx)))
	body, _, err = ctrl.ReadObservedResource(ctx, "p1", target.Target.Route, proof.Reference, paths)
	require.NoError(t, err)
	require.Equal(t, "fresh", body.Map["name"].String)
}

type sourceFailureOpener func(context.Context, resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error)

func (f sourceFailureOpener) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	return f(ctx, request)
}

type sourceFailureStream struct {
	*scriptedSourceStream
	failure <-chan error
}

func (s *sourceFailureStream) Recv() (resourcev2.SourceFrame, error) {
	select {
	case frame := <-s.frames:
		return frame, nil
	case err := <-s.failure:
		return resourcev2.SourceFrame{}, err
	case <-s.closed:
		return resourcev2.SourceFrame{}, io.EOF
	}
}

func sourceRecvFailureOpener(provider *scriptedSourceProvider, failure <-chan error) sourceFailureOpener {
	return func(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
		stream, err := provider.OpenSourceStream(ctx, request)
		if err != nil {
			return nil, err
		}
		scripted, ok := stream.(*scriptedSourceStream)
		if !ok {
			return nil, fmt.Errorf("test opener returned %T, want *scriptedSourceStream", stream)
		}
		return &sourceFailureStream{scriptedSourceStream: scripted, failure: failure}, nil
	}
}

type sourceFailureCase struct {
	code, path string
	stage      bool
	denied     bool
}

func TestSourceAccessLossAcrossFailurePaths(t *testing.T) {
	for _, tc := range []sourceFailureCase{
		{"PROVIDER_ERROR", "frame", false, false},
		{"RESOURCE_LIMIT", "frame", false, false},
		{"UNAVAILABLE", "recv", true, false},
		{"PERMISSION_DENIED", "frame", true, true},
		{"GRANT_DENIED", "open", false, true},
		{"UNAUTHORIZED", "rpc", true, true},
		{"DELEGATION_NOT_ACTIVE", "rpc", true, true},
	} {
		t.Run(tc.code, tc.run)
	}
}

func (tc sourceFailureCase) run(t *testing.T) {
	t.Helper()
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	t.Cleanup(func() { require.NoError(t, ctrl.closeView(ctx, "p1", view.ViewID)) })
	stream := sourceNextOpen(t, provider).stream
	record := sourceTestRecord(target.Target, "committed", "uid-committed")
	sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
	sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
	before := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })
	start := len(events.Events())
	session := retryTestSession(ctrl, view.ViewID)
	failure := resourcev2.NewError(tc.code, "private provider detail")

	var recvFailure chan error
	var opener resourcev2.SourceStreamOpener
	switch tc.path {
	case "open":
		opener = sourceFailureOpener(func(context.Context, resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
			return nil, failure
		})
	case "recv", "rpc":
		recvFailure = make(chan error, 1)
		opener = sourceRecvFailureOpener(provider, recvFailure)
	}
	if opener != nil {
		session.mu.Lock()
		session.opener = opener
		session.mu.Unlock()
	}
	if tc.stage || tc.path == "open" {
		require.NoError(t, ctrl.refreshView(ctx, "p1", view.ViewID))
	}
	if tc.stage {
		stream = sourceNextOpen(t, provider).stream
		staged := sourceTestRecord(target.Target, "uncommitted", "uid-uncommitted")
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(staged)}}}})
		require.Eventually(t, func() bool {
			session.mu.Lock()
			defer session.mu.Unlock()
			return len(session.staging) == 1 && session.stagingBytes > 0
		}, time.Second, time.Millisecond)
	}
	switch tc.path {
	case "frame":
		sourceSend(stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: tc.code, Message: "private provider detail"}})
	case "recv":
		recvFailure <- failure
	case "rpc":
		// This is the SDK's post-Begin transport failure shape.
		tracker := resourcev2.NewSourcePhaseTracker(stream.request, resourcev2.ContinuityBestEffort)
		recvFailure <- tracker.TransportError(resourceplugin.ResourceRPCError(failure))
	}
	if tc.denied {
		end := requireSourceAccessEnd(t, events, view.ViewID, before.ViewGeneration, tc.code, start)
		states, err := ctrl.GetSourceStates(ctx, "p1", target.Target.Route)
		require.NoError(t, err)
		told := *end.Status
		told.Answers = 0 // The view's own: the state of a session is told to every window.
		require.Equal(t, told, states.Types[target.Target.Type])
	} else {
		failed := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
			return e.Kind == "status" && e.Status != nil && e.Status.State == "failed"
		})
		require.NotNil(t, failed.Status.Error)
		require.Equal(t, tc.code, failed.Status.Error.Code)
		require.Equal(t, "exact", failed.Status.Count.Kind)
		require.NotNil(t, failed.Status.Count.Value)
		require.Equal(t, "1", *failed.Status.Count.Value)
		require.NoError(t, ctrl.syncView(ctx, "p1", view.ViewID))
		retained := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
			return e.Kind == "snapshot" && e.ViewGeneration != failed.ViewGeneration && e.ViewGeneration != before.ViewGeneration
		})
		require.Len(t, retained.Records, 1)
		require.Equal(t, record.Reference, retained.Records[0].Record.Reference)
		require.Equal(t, record.Body, viewdatatest.Exact(retained.Records[0].Record))
		boundary := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
			return e.Kind == "snapshotEnd" && e.ViewGeneration == retained.ViewGeneration
		})
		require.False(t, boundary.ViewSyncFailed)
	}
	session.mu.Lock()
	staged, bytes := len(session.staging), session.stagingBytes
	session.mu.Unlock()
	require.Zero(t, staged)
	require.Zero(t, bytes)
}

func TestSourceAccessLossDiscardsPendingView(t *testing.T) {
	t.Run("failed retry", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { assertPendingViewRetirement(t, false) })
	})
	t.Run("native close", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { assertPendingViewRetirement(t, true) })
	})
	for _, reason := range []string{"denied", "refused", "replaced"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { assertPendingWindowRetirement(t, reason) })
		})
	}
}

func assertPendingWindowRetirement(t *testing.T, reason string) {
	t.Helper()
	rig := newAudienceRig(t, nil)
	gate := rig.gate()
	owner, ctx := rig.window(t)
	rig.ctrl.sources.delivery = viewdata.NewDelivery(rig.ctrl.sources.resyncOwner, rig.ctrl.sources.announceOwner)
	rig.ctrl.SetViewWindows(testViewWindows{emitter: rig.events})
	view := rig.open(ctx, t)
	open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	require.Equal(t, 1, sourceViewEventCount(rig.events, view.ViewID, "snapshotEnd"))
	statuses := sourceViewEventCount(rig.events, view.ViewID, "status")

	time.Sleep(10 * time.Millisecond)
	upserted(open, observationsOf(open.request.Target, "queued")[0])
	synctest.Wait()
	session := retryTestSession(rig.ctrl, view.ViewID)
	session.mu.Lock()
	session.statusLocked(sourceStateFollowing, nil)
	session.mu.Unlock()
	synctest.Wait()
	require.Empty(t, rig.delivered(t, view))
	time.Sleep(10 * time.Millisecond)
	switch reason {
	case "denied":
		sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN"}})
	case "refused":
		gate.refuseType(owner, rig.target.Target.Type)
		upserted(open, observationsOf(open.request.Target, "refused")[0])
	case "replaced":
		require.NoError(t, rig.ctrl.syncView(ctx, "p1", view.ViewID))
	}
	synctest.Wait()
	time.Sleep(viewdata.BatchInterval - 20*time.Millisecond)
	synctest.Wait()
	require.Zero(t, sourceViewEventCount(rig.events, view.ViewID, "changes"), "a queued upsert must not precede the retirement")
	require.Equal(t, statuses, sourceViewEventCount(rig.events, view.ViewID, "status"), "the old count must not precede the retirement")
	require.Positive(t, sourceViewEventCount(rig.events, view.ViewID, "reset"))
	if reason == "replaced" {
		require.Equal(t, []string{"queued"}, rig.delivered(t, view), "the replacement alone can publish the current row")
	} else {
		require.Empty(t, rig.delivered(t, view))
	}
}

func assertPendingViewRetirement(t *testing.T, retireOwner bool) {
	t.Helper()
	ctrl, events, provider, target := sourceTestFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	ctrl.sources.delivery = viewdata.NewDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner)
	ctrl.SetViewWindows(testViewWindows{emitter: emitterFunc(func(topic string, data ...any) {
		events.Emit(topic, data...)
		if len(data) != 1 {
			return
		}
		if e, ok := data[0].(viewdata.Event); ok && e.Kind == "changes" && len(e.Upserts) == 1 && e.Upserts[0].Record.Reference.Address.ID == "admitted" {
			close(entered)
			<-release
		}
	})})
	owner := invocation.NewScope(invocation.KindWindow)
	ctx := owner.Context(context.Background())
	view, openErr := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, openErr)
	t.Cleanup(func() { require.NoError(t, ctrl.closeView(ctx, "p1", view.ViewID)) })
	require.NoError(t, ctrl.syncView(ctx, "p1", view.ViewID))
	session := retryTestSession(ctrl, view.ViewID)
	stream := sourceNextOpen(t, provider).stream
	sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
	before := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })
	upsert := func(id string) {
		record := sourceTestRecord(target.Target, id, "")
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)},
		}}}})
	}
	// Let the first upsert enter the callback on the worker, not the timer.
	time.Sleep(viewdata.BatchInterval)
	upsert("admitted")
	waitSourceViewTransient(t, entered)
	start := len(events.Events())

	// The first callback already owns its event. Nothing still pending
	// may disclose a body or receipt after the access failure.
	resynced := make(chan error, 1)
	go func() { resynced <- ctrl.syncView(ctx, "p1", view.ViewID) }()
	select {
	case err := <-resynced:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("resync blocked behind an emitter callback")
	}
	upsert("queued")
	sourceSend(stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "denied"}})
	waitSourceViewTransient(t, stream.closed)
	if retireOwner {
		ctrl.RetireSourceOwner(owner.Principal().Owner())
	} else {
		// The retry's failure is current but cannot hide the queued denial.
		require.NoError(t, ctrl.refreshView(ctx, "p1", view.ViewID))
		retry := sourceNextOpen(t, provider).stream
		sourceSend(retry, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "PROVIDER_ERROR", Message: "retry failed"}})
		waitSourceViewTransient(t, retry.closed)
		states, err := ctrl.GetSourceStates(ctx, "p1", target.Target.Route)
		require.NoError(t, err)
		status := states.Types[target.Target.Type]
		require.NotNil(t, status.Error)
		require.Equal(t, "PROVIDER_ERROR", status.Error.Code)
		require.Equal(t, resourcev2.Count{Kind: "unknown"}, status.Count)
	}
	unblock.Do(func() { close(release) })
	denied := requireSourceAccessEnd(t, events, view.ViewID, before.ViewGeneration, "FORBIDDEN", start)
	if retireOwner {
		closed := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
			return e.Kind == "reset" && e.Reset != nil && e.Reset.Reason == "closed"
		})
		require.Equal(t, denied.ViewGeneration, closed.ViewGeneration)
		require.Equal(t, "2", closed.Sequence)
	} else {
		requireSourceAccessEnd(t, events, view.ViewID, denied.ViewGeneration, "PROVIDER_ERROR", start)
	}
	denialDelivered := false
	for _, emitted := range events.Events()[start:] {
		if emitted.Key != view.ViewID {
			continue
		}
		e := requireSourceViewEvent(t, emitted)
		require.Contains(t, []string{"reset", "snapshotEnd"}, e.Kind)
		if e.Kind == "snapshotEnd" && e.ViewGeneration == denied.ViewGeneration {
			denialDelivered = true
		}
		if e.Reset != nil && e.Reset.Reason == "closed" {
			require.True(t, denialDelivered, "closing cannot overtake revocation")
		}
	}
	require.True(t, session.memberLedger.reserve(maxSourceSessionBytes), "retirement releases pending and admitted member references")
	session.memberLedger.release(maxSourceSessionBytes)
	require.True(t, session.viewTransientLedger.reserve(maxSourceTransientBytes), "retirement releases queue and snapshot scratch")
	session.viewTransientLedger.release(maxSourceTransientBytes)
}
