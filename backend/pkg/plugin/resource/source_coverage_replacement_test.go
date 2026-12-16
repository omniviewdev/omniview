package resource

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func openCoverageView(ctx context.Context, t *testing.T, ctrl *controller, target ResolvedTarget) (HostSourceViewOpened, *sourceSession) {
	t.Helper()
	view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, view.Mode)
	require.NoError(t, ctrl.SyncSourceView(ctx, "p1", view.ViewID))
	session := retryTestSession(ctrl, view.ViewID)
	t.Cleanup(session.close)
	return view, session
}

func finishCoverageSnapshot(t *testing.T, events *recordingEmitter, view HostSourceViewOpened, stream *scriptedSourceStream, enumeration, limitation string, observations ...resourcev2.SourceObservation) viewdata.Event {
	t.Helper()
	if len(observations) != 0 {
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	}
	boundary := sourceBoundary(enumeration)
	boundary.SnapshotEnd.Coverage.Limitations = []string{limitation}
	sourceSend(stream, boundary)
	return waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.Coverage != nil &&
			e.Status.Coverage.Enumeration == enumeration && len(e.Status.Coverage.Limitations) == 1 && e.Status.Coverage.Limitations[0] == limitation
	})
}

func requireCoverageRows(t *testing.T, events *recordingEmitter, view HostSourceViewOpened, end viewdata.Event, want ...string) map[string]ExtensionRootProof {
	t.Helper()
	count := strconv.Itoa(len(want))
	require.Equal(t, resourcev2.Count{Kind: "exact", Value: &count}, end.Status.Count)
	rows := make(map[string]ExtensionRootProof, len(want))
	var ids []string
	for _, emitted := range events.Events() {
		if emitted.Key != view.ViewID {
			continue
		}
		e := requireSourceViewEvent(t, emitted)
		if e.Kind != "snapshot" || e.ViewGeneration != end.ViewGeneration {
			continue
		}
		require.Len(t, e.MemberRevisions, len(e.Records))
		for i, row := range e.Records {
			require.NotEmpty(t, e.MemberRevisions[i])
			id := row.Record.Reference.Address.ID
			ids = append(ids, id)
			rows[id] = ExtensionRootProof{Owner: "p1", Connection: row.Route.Connection, Reference: row.Record.Reference,
				ViewID: view.ViewID, ViewGeneration: e.ViewGeneration + ":" + e.MemberRevisions[i], RowKey: row.Key}
		}
	}
	require.ElementsMatch(t, want, ids)
	return rows
}

func coverageObservation(target resourcev2.ReadTarget, id, incarnation, revision string) resourcev2.SourceObservation {
	record := sourceTestRecord(target, id, incarnation)
	record.SourceRevision = &revision
	return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
}

func coverageAddress(t *testing.T, observation resourcev2.SourceObservation) string {
	t.Helper()
	key, err := sourceReferenceKey(observation.Record.Reference)
	require.NoError(t, err)
	return key
}

func requireCoverageEvidence(t *testing.T, member sourceMember, original sourceMember, source *sourceSession, opened scriptedSourceOpen, observed resourcev2.SourceObservation, coverage *resourcev2.SourceCoverage) {
	t.Helper()
	require.Same(t, original.ref, member.ref)
	require.Same(t, original.header, member.header)
	stamp := member.ref.provenance
	require.NotNil(t, stamp)
	require.Equal(t, source.key, stamp.bindingKey)
	require.Equal(t, source.pluginGeneration.generationID, stamp.pluginGeneration)
	require.Equal(t, opened.request.SessionID, stamp.sessionID)
	require.Equal(t, opened.request.Generation, stamp.generation)
	require.Equal(t, *coverage, stamp.coverage)
	got, err := materializeSourceMember(member)
	require.NoError(t, err)
	require.Equal(t, observed.Record, got.Record)
	require.Equal(t, observed.DocumentCoverage.KnownAbsent, got.DocumentCoverage.KnownAbsent)
}

func TestSourceCoverageReplacementKeepsOnlyCurrentAuthority(t *testing.T) {
	schema := resourcev2.SchemaDocumentReference{ID: "coverage-projection", Revision: "r1"}
	ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		p.ResolveSchemaFunc = referencedSchema(schema)
		p.GetSchemaDocumentFunc = func(_ context.Context, _ resourcev2.AccessRoute, ref resourcev2.SchemaDocumentReference) (resourcev2.SchemaDocument, error) {
			return resourcev2.SchemaDocument{Reference: ref, Dialect: resourcev2.DialectJSONSchema202012, Document: []byte(observedProjectionSchema)}, nil
		}
	})
	ctx := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	otherCtx := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	view, s := openCoverageView(ctx, t, ctrl, target)
	ctrl.sources.mu.Lock()
	interest := ctrl.sources.viewInterests[view.ViewID]
	ctrl.sources.mu.Unlock()
	require.NoError(t, ctrl.sources.attachReadInterest(interest))
	first := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, "A", "uid-a", "opaque:z/a")
	absent := "unlisted.field"
	a.DocumentCoverage.KnownAbsent = []resourcev2.DocumentFieldPath{{Segments: []resourcev2.FieldPathSegment{{Member: &absent}}}}
	b := coverageObservation(target.Target, "B", "uid-b", "opaque:z/b")
	firstEnd := finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "initial", a, b)
	firstRows := requireCoverageRows(t, events, view, firstEnd, "A", "B")
	_, err := ctrl.lookupExtensionRoot(ctx, firstRows["B"], nil, nil)
	require.NoError(t, err)
	keyA, keyB := coverageAddress(t, a), coverageAddress(t, b)
	s.mu.Lock()
	originalA, originalB := s.members[keyA], s.members[keyB]
	s.mu.Unlock()

	// Another connection's session is independent of the first's coverage.
	otherTarget := admittedReadTarget(t, ctrl, "p1", "conn-2", "native::Pod")
	other, _ := openCoverageView(otherCtx, t, ctrl, otherTarget)
	second := sourceNextOpen(t, provider)
	otherA := coverageObservation(otherTarget.Target, "A", "uid-a", "opaque:other")
	otherA.Record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "other visibility"}
	otherEnd := finishCoverageSnapshot(t, events, other, second.stream, resourcev2.EnumerationExhausted, "independent", otherA)
	requireCoverageRows(t, events, other, otherEnd, "A")
	otherGuard, err := ctrl.GuardObservedReference(otherCtx, "metric.Query", "p1", otherTarget.Target.Route, otherA.Record.Reference)
	require.NoError(t, err)

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	partial := sourceNextOpen(t, provider)
	b2 := coverageObservation(target.Target, "B", "uid-b2", "opaque:a/b")
	c := coverageObservation(target.Target, "C", "uid-c", "opaque:c")
	partialEnd := finishCoverageSnapshot(t, events, view, partial.stream, resourcev2.EnumerationPartial, "partial", b2, c)
	partialRows := requireCoverageRows(t, events, view, partialEnd, "B", "C")
	keyC := coverageAddress(t, c)
	s.mu.Lock()
	staleA, currentB, currentC, staleCount := s.stale[keyA], s.members[keyB], s.members[keyC], len(s.stale)
	s.mu.Unlock()
	require.Equal(t, 1, staleCount)
	requireCoverageEvidence(t, staleA, originalA, s, first, a, firstEnd.Status.Coverage)
	require.NotSame(t, originalB.ref, currentB.ref)
	require.NotEqual(t, originalB.header.memberRevision, currentB.header.memberRevision)
	require.Equal(t, b2.Record.SourceRevision, currentB.header.sourceRevision)
	_, err = ctrl.lookupExtensionRoot(ctx, partialRows["B"], nil, nil)
	require.NoError(t, err)
	replayed := partialRows["B"]
	replayed.ViewGeneration = partialEnd.ViewGeneration + ":" + originalB.header.memberRevision
	_, err = ctrl.lookupExtensionRoot(ctx, replayed, nil, nil)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	staleProof := firstRows["A"]
	staleProof.ViewGeneration = partialEnd.ViewGeneration + ":" + originalA.header.memberRevision
	_, err = ctrl.lookupExtensionRoot(ctx, staleProof, nil, nil)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	body, guard, err := ctrl.ReadObservedResource(ctx, "p1", target.Target.Route, a.Record.Reference, []string{"/name"})
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Nil(t, guard)
	require.Nil(t, body)
	body, _, err = ctrl.ReadObservedResource(otherCtx, "p1", otherTarget.Target.Route, otherA.Record.Reference, []string{"/name"})
	require.NoError(t, err)
	require.Equal(t, "other visibility", body.Map["name"].String)

	// Coverage-only progress changes the graph gate, not members, their
	// receipts or the observation-time coverage that will become stale.
	progress := &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationExhausted, Consistency: resourcev2.ConsistencyBestEffort, Limitations: []string{"progress"}}
	sourceSend(partial.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: progress}})
	waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "changes" && e.ViewGeneration == partialEnd.ViewGeneration
	})
	assertCoverageGraph(ctx, t, ctrl, interest, "B", "C")
	_, err = ctrl.lookupExtensionRoot(ctx, partialRows["B"], nil, nil)
	require.NoError(t, err, "coverage progress does not replace a current member receipt")
	s.mu.Lock()
	progressStamp := s.provenance
	s.mu.Unlock()
	require.Equal(t, partial.request.Generation, progressStamp.generation)
	require.Equal(t, *progress, progressStamp.coverage)

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	unknown := sourceNextOpen(t, provider)
	unknownEnd := finishCoverageSnapshot(t, events, view, unknown.stream, resourcev2.EnumerationUnknown, "unknown")
	requireCoverageRows(t, events, view, unknownEnd)
	s.mu.Lock()
	staleA, staleB, staleC := s.stale[keyA], s.stale[keyB], s.stale[keyC]
	unknownStamp := s.provenance
	s.mu.Unlock()
	requireCoverageEvidence(t, staleA, originalA, s, first, a, firstEnd.Status.Coverage)
	requireCoverageEvidence(t, staleB, currentB, s, partial, b2, partialEnd.Status.Coverage)
	requireCoverageEvidence(t, staleC, currentC, s, partial, c, partialEnd.Status.Coverage)
	require.Equal(t, unknown.request.SessionID, unknownStamp.sessionID)
	require.Equal(t, unknown.request.Generation, unknownStamp.generation)

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	complete := sourceNextOpen(t, provider)
	completeEnd := finishCoverageSnapshot(t, events, view, complete.stream, resourcev2.EnumerationExhausted, "empty commit")
	requireCoverageRows(t, events, view, completeEnd)
	assertCoverageGraph(ctx, t, ctrl, interest)
	s.mu.Lock()
	completeStamp, staleCount := s.provenance, len(s.stale)
	s.mu.Unlock()
	require.Zero(t, staleCount)
	require.Equal(t, complete.request.Generation, completeStamp.generation)
	require.NotEqual(t, unknownStamp.generation, completeStamp.generation)
	require.NotEqual(t, unknownEnd.ViewGeneration, completeEnd.ViewGeneration)
	require.NoError(t, otherGuard(otherCtx))
	require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
	waitCoverageViewClosed(t, events, view)
	endLingers(ctrl)
	require.Zero(t, sourceCoverageLedgerBytes(s))
}

func assertCoverageGraph(ctx context.Context, t *testing.T, ctrl *controller, interest *sourceInterest, want ...string) {
	t.Helper()
	var ids []string
	_, err := ctrl.sources.graphPopulation(ctx, interest, func(member sourceMember) error {
		ids = append(ids, member.header.reference.Address.ID)
		return nil
	})
	require.NoError(t, err)
	require.ElementsMatch(t, want, ids)
}

func TestSourceCoverageReplacementSparseRetiresOnlyTouchedEvidence(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, s := openCoverageView(ctx, t, ctrl, target)
	a := coverageObservation(target.Target, "A", "a", "a:old")
	b := coverageObservation(target.Target, "B", "b", "b:old")
	c := coverageObservation(target.Target, "C", "c", "c:old")
	d := coverageObservation(target.Target, "D", "d", "d:old")
	first := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "initial", a, b, c, d)
	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	partial := sourceNextOpen(t, provider)
	partialEnd := finishCoverageSnapshot(t, events, view, partial.stream, resourcev2.EnumerationPartial, "empty partial")
	keyA, keyB, keyC := coverageAddress(t, a), coverageAddress(t, b), coverageAddress(t, c)
	s.mu.Lock()
	beforeC := s.stale[keyC]
	s.mu.Unlock()

	mismatch := a.Record.Reference
	uid := "a:other"
	mismatch.Incarnation = &uid
	sourceSend(partial.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &mismatch}}}})
	firstChange := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "changes" && e.ViewGeneration == partialEnd.ViewGeneration
	})
	require.Empty(t, firstChange.Removes)
	s.mu.Lock()
	_, stillA := s.stale[keyA]
	s.mu.Unlock()
	require.True(t, stillA)

	fresh := coverageObservation(target.Target, "B", "b", "b:new")
	fresh.Record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "new B"}
	sourceSend(partial.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
		{Kind: resourcev2.SourceChangeRemove, Reference: &a.Record.Reference},
		{Kind: resourcev2.SourceChangeUpsert, Observation: &fresh},
	}}})
	change := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
	require.Empty(t, change.Removes, "stale retirement cannot emit a removal of a current row")
	require.Equal(t, "new B", change.Upserts[0].Record.Body.Map["name"].String)
	s.mu.Lock()
	staleCount, untouched, current := len(s.stale), s.stale[keyC], s.members[keyB]
	s.mu.Unlock()
	require.Equal(t, 2, staleCount)
	require.Same(t, beforeC.ref, untouched.ref)
	require.Equal(t, fresh.Record.SourceRevision, current.header.sourceRevision)

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	overlap := sourceNextOpen(t, provider)
	end := finishCoverageSnapshot(t, events, view, overlap.stream, resourcev2.EnumerationPartial, "overlap", fresh, d)
	requireCoverageRows(t, events, view, end, "B", "D")
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.stale, 1)
	require.Same(t, beforeC.ref, s.stale[keyC].ref)
	require.Equal(t, 1, s.stalePeak, "the boundary releases the disproportionately large stale table")
}

func TestSourceCoverageReplacementPublishesLimitationPresence(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, _ := openCoverageView(ctx, t, ctrl, target)
	stream := sourceNextOpen(t, provider).stream
	sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
	end := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })
	require.Nil(t, end.Status.Coverage.Limitations)

	sequence := end.Sequence
	for _, limitations := range [][]string{{}, nil} {
		coverage := *end.Status.Coverage
		coverage.Limitations = limitations
		want := *end.Status
		want.Coverage = &coverage
		start := len(events.Events())
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &coverage}})
		change := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
			return e.Kind == "changes" && e.Sequence != sequence
		})
		sequence = change.Sequence

		states, err := ctrl.GetSourceStates(ctx, "p1", target.Target.Route)
		require.NoError(t, err)
		require.Equal(t, want, states.Types[target.Target.Type])
		var published []viewdata.HostSourceStatus
		for _, e := range events.Events()[start:] {
			if e.Key == EventSourceState {
				event, ok := e.Data[0].(HostSourceStateEvent)
				require.True(t, ok)
				published = append(published, event.Status)
			}
		}
		require.Equal(t, []viewdata.HostSourceStatus{want}, published)
	}
}

func TestSourceCoverageReplacementRefreshesFullPopulationWithLatePin(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, s := openCoverageView(ctx, t, ctrl, target)
	const populationLimit = 2
	s.mu.Lock()
	s.memberLedger.itemsPerPopulation = populationLimit
	s.mu.Unlock()
	a := coverageObservation(target.Target, "A", "a", "old-a")
	b := coverageObservation(target.Target, "B", "b", "old-b")
	first := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "full baseline", a, b)

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	refresh := sourceNextOpen(t, provider)
	fresh := coverageObservation(target.Target, "A", "a", "new-a")
	fresh.Record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "refreshed A"}
	batch := resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{fresh, b}}}
	sourceSend(refresh.stream, batch)
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.staging) == populationLimit
	}, time.Second, time.Millisecond)

	keyA := coverageAddress(t, a)
	s.mu.Lock()
	pinned := s.members[keyA]
	pinned.retain()
	s.mu.Unlock()
	defer func() { pinned.release() }()
	require.Equal(t, a.Record.SourceRevision, pinned.header.sourceRevision, "staging must leave committed rows unchanged")
	require.Equal(t, populationLimit+populationLimit, sourceCoverageLedgerItems(s))

	end := finishCoverageSnapshot(t, events, view, refresh.stream, resourcev2.EnumerationExhausted, "full refresh")
	requireCoverageRows(t, events, view, end, "A", "B")
	var names []string
	for _, emitted := range events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		if event.Kind != "snapshot" || event.ViewGeneration != end.ViewGeneration {
			continue
		}
		for _, row := range event.Records {
			if row.Record.Reference.Address.ID == "A" {
				names = append(names, row.Record.Body.Map["name"].String)
			}
		}
	}
	require.Equal(t, []string{"refreshed A"}, names)
	require.Equal(t, populationLimit+1, sourceCoverageLedgerItems(s), "the late pin still owns its retired row")

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	blocked := sourceNextOpen(t, provider)
	sourceSend(blocked.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{fresh}}})
	sourceSend(blocked.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{b}}})
	failure := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "status" && e.Status != nil && e.Status.Error != nil
	})
	require.Equal(t, "RESOURCE_LIMIT", failure.Status.Error.Code)
	require.Equal(t, end.Status.Count, failure.Status.Count)
	require.Equal(t, populationLimit+1, sourceCoverageLedgerItems(s))

	pinned.release()
	pinned = sourceMember{}
	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	retry := sourceNextOpen(t, provider)
	end = finishCoverageSnapshot(t, events, view, retry.stream, resourcev2.EnumerationExhausted, "after pin release", fresh, b)
	requireCoverageRows(t, events, view, end, "A", "B")
}

func TestSourceCoverageReplacementRejectsOversizedCommittedUnion(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, s := openCoverageView(ctx, t, ctrl, target)
	const populationLimit = 2
	s.mu.Lock()
	s.memberLedger.itemsPerPopulation = populationLimit
	s.mu.Unlock()
	a := coverageObservation(target.Target, "A", "a", "old-a")
	b := coverageObservation(target.Target, "B", "b", "old-b")
	first := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "full baseline", a, b)
	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	partial := sourceNextOpen(t, provider)
	end := finishCoverageSnapshot(t, events, view, partial.stream, resourcev2.EnumerationPartial, "overlap fits", b)
	requireCoverageRows(t, events, view, end, "B")
	keyA, keyB := coverageAddress(t, a), coverageAddress(t, b)
	s.mu.Lock()
	stale, current, committed := s.stale[keyA], s.members[keyB], s.provenance
	s.mu.Unlock()

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	refresh := sourceNextOpen(t, provider)
	c := coverageObservation(target.Target, "C", "c", "new-c")
	sourceSend(refresh.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{c}}})
	sourceSend(refresh.stream, sourceBoundary(resourcev2.EnumerationUnknown))
	failure := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "status" && e.Status != nil && e.Status.Error != nil
	})
	require.Equal(t, "RESOURCE_LIMIT", failure.Status.Error.Code)
	require.Equal(t, end.Status.Count, failure.Status.Count)
	requireCoverageRollback(t, s, keyA, keyB, stale, current, committed)
	require.Equal(t, populationLimit, sourceCoverageLedgerItems(s))
}

func TestSourceMemberLedgerRefreshHeadroom(t *testing.T) {
	const grossLimit = 65_536 + 65_536
	for _, population := range []int{32_769, 65_536} {
		t.Run(strconv.Itoa(population), func(t *testing.T) {
			var ledger sourceMemberLedger
			bytes := population * sourceMemberBaseBytes
			require.True(t, ledger.reserveMembers(bytes, population), "committed population")
			require.True(t, ledger.reserveMembers(bytes, population), "replacement staging")
			require.False(t, ledger.reserveMembers(1, grossLimit-population-population+1))
			require.Equal(t, population+population, ledger.items)
			require.Equal(t, bytes+bytes, ledger.used)
		})
	}
}

func sourceCoverageLedgerBytes(s *sourceSession) int {
	s.memberLedger.mu.Lock()
	defer s.memberLedger.mu.Unlock()
	return s.memberLedger.used
}

func sourceCoverageLedgerItems(s *sourceSession) int {
	s.memberLedger.mu.Lock()
	defer s.memberLedger.mu.Unlock()
	return s.memberLedger.items
}

func TestSourceCoverageReplacementBudgetRejectsAtomicallyAndRecovers(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, s := openCoverageView(ctx, t, ctrl, target)
	a := coverageObservation(target.Target, "A", "a", "old-a")
	oldB := coverageObservation(target.Target, "B", "b", "old-b")
	first := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "pinned baseline", a, oldB)
	keyA, keyB := coverageAddress(t, a), coverageAddress(t, oldB)
	s.mu.Lock()
	pinned := s.members[keyB]
	pinned.retain()
	s.mu.Unlock()
	t.Cleanup(func() { pinned.release() })

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	partial := sourceNextOpen(t, provider)
	newB := coverageObservation(target.Target, "B", "b", "new-b")
	const limitation = "current and stale"
	partialEnd := finishCoverageSnapshot(t, events, view, partial.stream, resourcev2.EnumerationPartial, limitation, newB)
	s.mu.Lock()
	stale, current, committed := s.stale[keyA], s.members[keyB], s.provenance
	s.mu.Unlock()
	before := sourceCoverageLedgerBytes(s)
	require.Equal(t, pinned.size+stale.size+current.size+pinned.ref.provenance.ownership.size+committed.ownership.size, before)
	beforeItems := sourceCoverageLedgerItems(s)
	require.Equal(t, 3, beforeItems, "stale, current and pinned members share the item budget")

	candidate := coverageObservation(target.Target, "C", "c", "new-c")
	size, err := sourceMemberEstimate(candidate, defaultSourceStagingBytes)
	require.NoError(t, err)
	seenGenerations := map[string]bool{partialEnd.ViewGeneration: true}
	// Leave one stage item's headroom and exactly enough bytes for its
	// member and a cohort with the same coverage shape as the previous one.
	exactBytes := maxSourceSessionBytes - before - size - committed.ownership.size
	exactItems := s.memberLedger.retainedItemLimit() - beforeItems - 1
	for _, tc := range []struct {
		bytes, items int
		reachCommit  bool
	}{
		{bytes: maxSourceSessionBytes - before - size + 1, items: exactItems},
		{bytes: exactBytes, items: exactItems + 1},
		{bytes: exactBytes, items: exactItems, reachCommit: true},
	} {
		require.True(t, s.memberLedger.reserveMembers(tc.bytes, tc.items))
		require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
		attempt := sourceNextOpen(t, provider)
		sourceSend(attempt.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{candidate}}})
		if tc.reachCommit {
			end := sourceBoundary(resourcev2.EnumerationPartial)
			end.SnapshotEnd.Coverage.Limitations = []string{strings.Repeat("x", 4096)}
			sourceSend(attempt.stream, end)
		}
		failure := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
			return !seenGenerations[e.ViewGeneration] && e.Kind == "status" && e.Status != nil && e.Status.Error != nil
		})
		seenGenerations[failure.ViewGeneration] = true
		require.Equal(t, "RESOURCE_LIMIT", failure.Status.Error.Code)
		require.Equal(t, partialEnd.Status.Count, failure.Status.Count)
		requireCoverageRollback(t, s, keyA, keyB, stale, current, committed)
		require.Equal(t, before+tc.bytes, sourceCoverageLedgerBytes(s))
		require.Equal(t, beforeItems+tc.items, sourceCoverageLedgerItems(s))
		s.memberLedger.releaseMembers(tc.bytes, tc.items)
	}

	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	retry := sourceNextOpen(t, provider)
	require.True(t, s.memberLedger.reserveMembers(exactBytes, exactItems))
	end := finishCoverageSnapshot(t, events, view, retry.stream, resourcev2.EnumerationPartial, strings.Repeat("y", len(limitation)), candidate)
	requireCoverageRows(t, events, view, end, "C")
	s.memberLedger.releaseMembers(exactBytes, exactItems)
	require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
	waitCoverageViewClosed(t, events, view)
	endLingers(ctrl)
	require.Equal(t, pinned.size+pinned.ref.provenance.ownership.size, sourceCoverageLedgerBytes(s))
	retiredRef := pinned.ref
	pinned.release()
	pinned = sourceMember{}
	require.Nil(t, retiredRef.provenance, "retired identity handles cannot keep coverage alive")
	require.Zero(t, sourceCoverageLedgerBytes(s))
	require.Zero(t, sourceCoverageLedgerItems(s))
}

func requireCoverageRollback(t *testing.T, s *sourceSession, keyA, keyB string, stale, current sourceMember, committed *sourceMemberProvenance) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Len(t, s.members, 1)
	require.Len(t, s.stale, 1)
	require.Same(t, stale.ref, s.stale[keyA].ref)
	require.Same(t, current.ref, s.members[keyB].ref)
	require.Same(t, committed, s.provenance)
	require.Empty(t, s.staging)
	require.Zero(t, s.stagingBytes)
}

func TestSourceCoverageReplacementRetiresOnDenialCloseAndUnload(t *testing.T) {
	for _, terminal := range []string{"denial", "close", "unload"} {
		t.Run(terminal, func(t *testing.T) {
			ctx := testInvocationContext()
			ctrl, events, provider, target := sourceTestFixture(t)
			view, s := openCoverageView(ctx, t, ctrl, target)
			a := coverageObservation(target.Target, "A", "a", "old-a")
			b := coverageObservation(target.Target, "B", "b", "new-b")
			first := sourceNextOpen(t, provider)
			finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "before retirement", a)
			require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
			partial := sourceNextOpen(t, provider)
			end := finishCoverageSnapshot(t, events, view, partial.stream, resourcev2.EnumerationPartial, "partially replaced", b)
			s.mu.Lock()
			staleCount, currentCount := len(s.stale), len(s.members)
			s.mu.Unlock()
			require.Equal(t, 1, staleCount)
			require.Equal(t, 1, currentCount)
			switch terminal {
			case "denial":
				start := len(events.Events())
				sourceSend(partial.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN"}})
				requireSourceAccessEnd(t, events, view.ViewID, end.ViewGeneration, "FORBIDDEN", start)
			case "close":
				require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
				waitCoverageViewClosed(t, events, view)
				endLingers(ctrl)
			case "unload":
				require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta()))
				waitCoverageViewClosed(t, events, view)
			}
			require.Zero(t, sourceCoverageLedgerBytes(s))
			s.mu.Lock()
			defer s.mu.Unlock()
			require.Empty(t, s.members)
			require.Empty(t, s.stale)
			require.Nil(t, s.provenance)
		})
	}
}

func TestSourceCoverageReplacementCoveragePinSurvivesEmptyDelivery(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	block := release
	tellViewsTo(ctrl.sources, emitterFunc(func(topic string, data ...any) {
		events.Emit(topic, data...)
		if len(data) != 1 {
			return
		}
		if view, ok := data[0].(viewdata.Event); ok && view.Kind == "snapshotEnd" && view.Status.Coverage != nil {
			close(entered)
			<-block
		}
	}))
	view, s := openCoverageView(ctx, t, ctrl, target)
	stream := sourceNextOpen(t, provider).stream
	end := sourceBoundary(resourcev2.EnumerationUnknown)
	end.SnapshotEnd.Coverage.Limitations = []string{"provider witness"}
	sourceSend(stream, end)
	waitSourceViewTransient(t, entered)
	delivery := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" })
	states, err := ctrl.GetSourceStates(ctx, "p1", target.Target.Route)
	require.NoError(t, err)
	end.SnapshotEnd.Coverage.Limitations[0] = "provider input changed"
	delivery.Status.Coverage.Limitations[0] = "view copy changed"
	states.Types[target.Target.Type].Coverage.Limitations[0] = "getter copy changed"
	states, err = ctrl.GetSourceStates(ctx, "p1", target.Target.Route)
	require.NoError(t, err)
	require.Equal(t, []string{"provider witness"}, states.Types[target.Target.Type].Coverage.Limitations)
	s.mu.Lock()
	provenance := s.provenance
	s.mu.Unlock()
	require.Equal(t, []string{"provider witness"}, provenance.coverage.Limitations)
	require.Equal(t, provenance.ownership.size, sourceCoverageLedgerBytes(s))
	require.Zero(t, sourceCoverageLedgerItems(s))
	require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
	require.Equal(t, provenance.ownership.size, sourceCoverageLedgerBytes(s), "in-flight empty status still owns its coverage")
	close(release)
	release = nil
	waitCoverageViewClosed(t, events, view)
	endLingers(ctrl)
	require.Zero(t, sourceCoverageLedgerBytes(s))
}

func TestSourceCoverageReplacementSeparatesReloadedBindingIdentity(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, s := openCoverageView(ctx, t, ctrl, target)
	first := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, "A", "a", "before reload")
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "first plugin", a)
	key := coverageAddress(t, a)
	s.mu.Lock()
	pinned := s.members[key]
	pinned.retain()
	s.mu.Unlock()
	defer pinned.release()
	require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
	partial := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, partial.stream, resourcev2.EnumerationPartial, "now stale")
	connection := target.Target.Route.Connection
	ctrl.pluginsMu.RLock()
	catalogBinding := s.pluginGeneration.catalogBindings[connection]
	ctrl.pluginsMu.RUnlock()
	require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta()))
	registerMockPlugin(ctrl, "p1", provider)
	// Exercise reuse of an admitted lookup key even across native generations.
	// The usual restart path invalidates unproven bindings before opening a source.
	ctrl.pluginsMu.Lock()
	ctrl.plugins["p1"].catalogBindings = map[string]catalogBindingState{connection: catalogBinding}
	ctrl.pluginsMu.Unlock()
	target = admittedReadTarget(t, ctrl, "p1", target.Target.Route.Connection, target.Target.Type)
	newView, newSession := openCoverageView(ctx, t, ctrl, target)
	reloaded := sourceNextOpen(t, provider)
	fresh := coverageObservation(target.Target, "A", "a", "after reload")
	finishCoverageSnapshot(t, events, newView, reloaded.stream, resourcev2.EnumerationExhausted, "reloaded plugin", fresh)
	newSession.mu.Lock()
	current := newSession.provenance
	newSession.mu.Unlock()
	original := pinned.ref.provenance
	require.Equal(t, original.bindingKey, current.bindingKey, "reloading reuses the same lookup key")
	require.Equal(t, s.pluginGeneration.generationID, original.pluginGeneration)
	require.Equal(t, newSession.pluginGeneration.generationID, current.pluginGeneration)
	require.NotEqual(t, original.pluginGeneration, current.pluginGeneration)
	require.Equal(t, first.request.SessionID, original.sessionID)
	require.Equal(t, reloaded.request.SessionID, current.sessionID)
}

func waitCoverageViewClosed(t *testing.T, events *recordingEmitter, view HostSourceViewOpened) {
	t.Helper()
	waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "reset" && e.Reset.Reason == "closed"
	})
}
