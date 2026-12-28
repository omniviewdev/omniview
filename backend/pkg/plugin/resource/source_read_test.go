package resource

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func acquireNativeRead(ctx context.Context, t *testing.T, ctrl *controller, target ResolvedTarget, mode string) *sourceInterest {
	t.Helper()
	admitted, err := ctrl.admit(ctx, "viewdata.Open", readTarget("p1", target.Target))
	require.NoError(t, err)
	interest, err := ctrl.sources.acquire(admitted, "p1", target.Target, mode)
	require.NoError(t, err)
	t.Cleanup(func() { ctrl.sources.releaseInterest(interest) })
	require.NoError(t, ctrl.sources.attachReadInterest(interest))
	return interest
}

func awaitNativeRead(ctx context.Context, t *testing.T, interest *sourceInterest, ready func(*sourceReadSnapshot) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	changes := interest.changes()
	for {
		found := false
		require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			found = ready(snapshot)
			return nil
		}))
		if found {
			return
		}
		select {
		case _, open := <-changes:
			require.True(t, open, "interest retired before expected read")
		case <-ctx.Done():
			t.Fatal("source did not publish expected revision")
		}
	}
}

func awaitNativeRow(ctx context.Context, t *testing.T, interest *sourceInterest, key, revision string) {
	t.Helper()
	awaitNativeRead(ctx, t, interest, func(snapshot *sourceReadSnapshot) bool {
		row, ok, err := snapshot.get(key)
		require.NoError(t, err)
		return ok && row.provenance.sourceRevision != nil && *row.provenance.sourceRevision == revision
	})
}

func nativeBaseline(ctx context.Context, t *testing.T, interest *sourceInterest, want ...string) sourceReadWatermark {
	t.Helper()
	var watermark sourceReadWatermark
	var addresses []string
	require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
		watermark = snapshot.revision()
		return snapshot.rangeRows(ctx, func(row sourceReadRow) error {
			addresses = append(addresses, row.addressKey)
			return nil
		})
	}))
	require.ElementsMatch(t, want, addresses)
	return watermark
}

func nativeChanges(ctx context.Context, t *testing.T, interest *sourceInterest, baseline sourceReadWatermark) (sourceReadWatermark, map[string]sourceReadChange) {
	t.Helper()
	var watermark sourceReadWatermark
	changes := make(map[string]sourceReadChange)
	require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
		watermark = snapshot.revision()
		return snapshot.changed(baseline, func(change sourceReadChange) error {
			require.NotContains(t, changes, change.addressKey)
			changes[change.addressKey] = change
			return nil
		})
	}))
	return watermark, changes
}

func sourceReadUpserts(observations ...resourcev2.SourceObservation) resourcev2.SourceFrame {
	changes := make([]resourcev2.SourceChange, len(observations))
	for i := range observations {
		changes[i] = resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &observations[i]}
	}
	return resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes}}
}

func TestSourceReadConcurrentApplyAndIndependentAck(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, _, provider, target := sourceTestFixture(t)
	first := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	second := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	open := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, "A", "uid1", "opaque/z")
	b := coverageObservation(target.Target, "B", "original", "opaque/b")
	c := coverageObservation(target.Target, "C", "new", "opaque/c")
	keyA, keyB, keyC := coverageAddress(t, a), coverageAddress(t, b), coverageAddress(t, c)
	absent := "unlisted"
	a.Record.Body.Map["exact"] = resourcev2.Value{Kind: "uint64", Uint: "18446744073709551615"}
	a.DocumentCoverage.KnownAbsent = []resourcev2.DocumentFieldPath{{Segments: []resourcev2.FieldPathSegment{{Member: &absent}}}}
	a.Metadata = &resourcev2.ResourceMetadata{Labels: map[string]string{"label": "original"}}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{a, b}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	awaitNativeRow(ctx, t, first, keyA, "opaque/z") // Get does not establish a baseline.
	var firstBaseline sourceReadWatermark
	require.NoError(t, first.view(ctx, func(snapshot *sourceReadSnapshot) error {
		firstBaseline = snapshot.revision()
		return nil
	}))
	require.ErrorIs(t, first.view(ctx, func(snapshot *sourceReadSnapshot) error {
		return snapshot.changed(firstBaseline, func(sourceReadChange) error { return nil })
	}), errSourceReadResetRequired)
	firstBaseline = nativeBaseline(ctx, t, first, keyA, keyB)
	secondBaseline := nativeBaseline(ctx, t, second, keyA, keyB)
	notifications := first.changes()
	require.Equal(t, notifications, first.changes())

	middle := coverageObservation(target.Target, "A", "uid2", "opaque/a")
	last := coverageObservation(target.Target, "A", "uid3", "opaque/0")
	var readRows []string
	require.NoError(t, first.view(ctx, func(snapshot *sourceReadSnapshot) error {
		require.Equal(t, firstBaseline, snapshot.revision())
		require.ErrorIs(t, first.view(ctx, func(*sourceReadSnapshot) error { return nil }), errSourceReadLimit)
		return snapshot.rangeRows(ctx, func(row sourceReadRow) error {
			readRows = append(readRows, row.addressKey)
			if len(readRows) != 1 {
				return nil
			}
			sourceSend(open.stream, sourceReadUpserts(middle))
			batch := sourceReadUpserts(last, c)
			batch.Changes.Changes = append(batch.Changes.Changes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &b.Record.Reference})
			sourceSend(open.stream, batch)
			awaitNativeRow(ctx, t, second, keyA, "opaque/0")
			old, ok, err := snapshot.get(keyA)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, a.Record.Body.Map["exact"], old.observation.Record.Body.Map["exact"])
			require.Equal(t, "opaque/z", *old.provenance.sourceRevision)
			require.Equal(t, open.request.Generation, old.provenance.generation)
			old.observation.Record.Body.Map["exact"] = resourcev2.Value{Kind: "null"}
			old.observation.Metadata.Labels["label"] = "changed"
			*old.observation.DocumentCoverage.KnownAbsent[0].Segments[0].Member = "changed"
			*old.provenance.sourceRevision = "changed"
			freshCopy, ok, err := snapshot.get(keyA)
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, "opaque/z", *freshCopy.provenance.sourceRevision)
			require.Equal(t, "original", freshCopy.observation.Metadata.Labels["label"])
			require.Equal(t, absent, *freshCopy.observation.DocumentCoverage.KnownAbsent[0].Segments[0].Member)
			require.Equal(t, a.Record.Body.Map["exact"], freshCopy.observation.Record.Body.Map["exact"])
			_, ok, err = snapshot.get(keyC)
			require.NoError(t, err)
			require.False(t, ok)
			return nil
		})
	}))
	require.ElementsMatch(t, []string{keyA, keyB}, readRows)
	require.Len(t, notifications, 1, "all later mutations coalesce and survive the older ack")

	failure := errors.New("consumer rejected change")
	require.NoError(t, first.view(ctx, func(snapshot *sourceReadSnapshot) error {
		err := snapshot.changed(firstBaseline, func(sourceReadChange) error { return failure })
		require.ErrorIs(t, err, failure)
		return nil // An ignored visitor error still cannot acknowledge.
	}))
	require.NoError(t, first.view(ctx, func(snapshot *sourceReadSnapshot) error {
		require.NoError(t, snapshot.changed(firstBaseline, func(sourceReadChange) error { return nil }))
		require.ErrorIs(t, snapshot.rangeRows(ctx, func(sourceReadRow) error { return failure }), failure)
		return nil
	}))
	require.NoError(t, first.view(ctx, func(snapshot *sourceReadSnapshot) error {
		require.PanicsWithValue(t, failure, func() {
			_ = snapshot.changed(firstBaseline, func(sourceReadChange) error { panic(failure) })
		})
		return nil
	}))
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	require.ErrorIs(t, first.view(cancelled, func(snapshot *sourceReadSnapshot) error {
		require.NoError(t, snapshot.changed(firstBaseline, func(sourceReadChange) error { return nil }))
		cancel()
		return nil
	}), context.Canceled)

	current, delta := nativeChanges(ctx, t, first, firstBaseline)
	require.Greater(t, current.revision, firstBaseline.revision)
	require.Equal(t, firstBaseline.epoch, current.epoch)
	require.Len(t, delta, 3)
	require.Equal(t, sourceReadUpsert, delta[keyA].cause)
	require.True(t, delta[keyA].incarnationChanged)
	require.Equal(t, "opaque/0", *delta[keyA].provenance.sourceRevision)
	require.Equal(t, sourceReadRemoved, delta[keyB].cause)
	require.Equal(t, "opaque/b", *delta[keyB].provenance.sourceRevision)
	require.Equal(t, sourceReadUpsert, delta[keyC].cause)
	require.Empty(t, notifications)
	_, secondDelta := nativeChanges(ctx, t, second, secondBaseline)
	require.Equal(t, delta, secondDelta, "one interest cannot consume another interest's changes")
}

func TestSourceReadRemovalProvenanceFollowsBatchOrder(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, _ := openCoverageView(ctx, t, ctrl, target)
	interest := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	first := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, "A", "old-a", "r1")
	b := coverageObservation(target.Target, "B", "old-b", "r1")
	keyA, keyB := coverageAddress(t, a), coverageAddress(t, b)
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "before refresh", a, b)
	require.NoError(t, interest.session.refresh(ctx))
	second := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, second.stream, resourcev2.EnumerationPartial, "kept stale")
	baseline := nativeBaseline(ctx, t, interest, keyA, keyB)

	newA := coverageObservation(target.Target, "A", "new-a", "r2")
	newB := coverageObservation(target.Target, "B", "new-b", "r2")
	combined := sourceReadUpserts(newA)
	combined.Changes.Changes = append(combined.Changes.Changes, resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &newA.Record.Reference})
	sourceSend(second.stream, combined)
	sourceSend(second.stream, sourceReadUpserts(newB))
	sourceSend(second.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &newB.Record.Reference}}}})
	awaitNativeRead(ctx, t, interest, func(snapshot *sourceReadSnapshot) bool {
		_, foundA, errA := snapshot.get(keyA)
		_, foundB, errB := snapshot.get(keyB)
		require.NoError(t, errA)
		require.NoError(t, errB)
		return !foundA && !foundB
	})

	_, delta := nativeChanges(ctx, t, interest, baseline)
	require.Len(t, delta, 2)
	for _, key := range []string{keyA, keyB} {
		change := delta[key]
		require.Equal(t, sourceReadRemoved, change.cause)
		require.NotNil(t, change.provenance.sourceRevision)
		require.Equal(t, "r2", *change.provenance.sourceRevision)
		require.Equal(t, second.request.SessionID, change.provenance.sessionID)
		require.Equal(t, second.request.Generation, change.provenance.generation)
	}
}

func TestSourceReadStaleEvidenceAndFreshness(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, events, provider, target := sourceTestFixture(t)
	view, _ := openCoverageView(ctx, t, ctrl, target)
	interest := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	first := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, "A", "a", "old")
	b := coverageObservation(target.Target, "B", "b", "new")
	keyA, keyB := coverageAddress(t, a), coverageAddress(t, b)
	finishCoverageSnapshot(t, events, view, first.stream, resourcev2.EnumerationExhausted, "complete", a)
	baseline := nativeBaseline(ctx, t, interest, keyA)
	require.NoError(t, interest.session.refresh(ctx))
	second := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, second.stream, resourcev2.EnumerationPartial, "partial", b)
	var refreshed time.Time
	require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
		require.NoError(t, snapshot.err())
		coverage := snapshot.coverage()
		require.Equal(t, "partial", coverage.state)
		require.Equal(t, resourcev2.ContinuityBestEffort, coverage.continuity)
		coverage.limitations[0] = "mutated"
		require.Equal(t, []string{"partial"}, snapshot.coverage().limitations)
		fresh := snapshot.freshness()
		require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, fresh.mode)
		require.True(t, fresh.synchronized)
		require.False(t, fresh.lastRefreshAt.IsZero())
		require.Equal(t, fresh.lastRefreshAt, fresh.observedAt)
		refreshed = fresh.lastRefreshAt
		stale, ok, err := snapshot.get(keyA)
		require.NoError(t, err)
		require.True(t, ok && stale.stale)
		require.Equal(t, first.request.SessionID, stale.provenance.sessionID)
		current, ok, err := snapshot.get(keyB)
		require.NoError(t, err)
		require.True(t, ok && !current.stale)
		require.Equal(t, second.request.SessionID, current.provenance.sessionID)
		return nil
	}))
	current, delta := nativeChanges(ctx, t, interest, baseline)
	require.Equal(t, sourceReadStaled, delta[keyA].cause)
	require.Equal(t, first.request.SessionID, delta[keyA].provenance.sessionID)
	require.Equal(t, sourceReadUpsert, delta[keyB].cause)

	sourceSend(second.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationUnknown, Consistency: resourcev2.ConsistencyUnknown}}})
	awaitNativeRead(ctx, t, interest, func(snapshot *sourceReadSnapshot) bool {
		return snapshot.coverage().state == resourcev2.EnumerationUnknown && snapshot.freshness().lastRefreshAt.Equal(refreshed)
	})
	next, delta := nativeChanges(ctx, t, interest, current)
	require.Greater(t, next.revision, current.revision)
	require.Empty(t, delta, "coverage progress is not a membership change")

	require.NoError(t, interest.session.refresh(ctx))
	third := sourceNextOpen(t, provider)
	finishCoverageSnapshot(t, events, view, third.stream, resourcev2.EnumerationExhausted, "complete again", b)
	_, delta = nativeChanges(ctx, t, interest, next)
	require.Equal(t, sourceReadRetired, delta[keyA].cause)
	require.Equal(t, first.request.SessionID, delta[keyA].provenance.sessionID)
}

func TestSourceReadOverflowAfterPinnedBaseline(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, _, provider, target := sourceTestFixture(t)
	interest := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	open := sourceNextOpen(t, provider)
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	awaitNativeRead(ctx, t, interest, func(snapshot *sourceReadSnapshot) bool { return snapshot.freshness().synchronized })
	apply := func(start, count int) {
		for off := 0; off < count; off += defaultSourceMaxBatchItems {
			batch := make([]resourcev2.SourceObservation, min(defaultSourceMaxBatchItems, count-off))
			for i := range batch {
				batch[i] = coverageObservation(target.Target, strconv.Itoa(start+off+i), "incarnation", "r")
			}
			s := interest.session
			s.mu.Lock()
			_, err := s.applyLocked(sourceReadUpserts(batch...))
			s.mu.Unlock()
			require.NoError(t, err)
		}
	}
	var baseline sourceReadWatermark
	require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
		baseline = snapshot.revision()
		require.NoError(t, snapshot.rangeRows(ctx, func(sourceReadRow) error {
			return errors.New("the initial population must be empty")
		}))
		apply(0, maxSourceReadDirtyKeys+1)
		return nil
	}))
	require.ErrorIs(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
		return snapshot.changed(baseline, func(sourceReadChange) error { return nil })
	}), errSourceReadResetRequired, "an older Range cannot acknowledge later overflow")

	require.ErrorIs(t, interest.view(ctx, func(*sourceReadSnapshot) error {
		apply(maxSourceReadDirtyKeys+1, maxSourceReadPreimages+1)
		return nil
	}), errSourceReadLimit, "the lagging pin must fail, not the writer")
	require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
		row, ok, err := snapshot.get(coverageAddress(t, coverageObservation(target.Target, "0", "incarnation", "r")))
		require.NoError(t, err)
		require.True(t, ok && !row.stale)
		return nil
	}))
}

func TestSourceReadAuthorityEndsPinnedViewAndSubscription(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(fmt.Sprintf("revoked=%t", revoked), func(t *testing.T) {
			checkPinnedNativeReadRetirement(t, revoked)
		})
	}
}

func checkPinnedNativeReadRetirement(t *testing.T, revoked bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(invocation.NewScope(invocation.KindWindow).Context(context.Background()), 3*time.Second)
	defer cancel()
	ctrl, _, provider, target := sourceTestFixture(t)
	interest := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	open := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, strings.Repeat("a", 128), "uid", "r")
	key := coverageAddress(t, a)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{a}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	awaitNativeRow(ctx, t, interest, key, "r")
	resume, result := pauseNativeRead(ctx, t, interest, key)
	var expected error = errSourceReadTransition
	if revoked {
		expected = errSourceReadDenied
		require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{target.Target.Route.Connection}))
	} else {
		// Hold the session to force delayed cleanup. The second retirement
		// cannot change the reason carried by this interest's exact epoch.
		interest.session.mu.Lock()
		ctrl.pluginsMu.Lock()
		transErr := ctrl.invalidateSourceRoutesLocked("p1", []string{target.Target.Route.Connection}, false)
		revokeErr := ctrl.invalidateProfileRoutesLocked("p1", []string{target.Target.Route.Connection})
		ctrl.pluginsMu.Unlock()
		interest.session.mu.Unlock()
		require.NoError(t, transErr)
		require.NoError(t, revokeErr)
	}
	awaitNativeReadClosed(ctx, t, interest.changes())
	require.Zero(t, sourceCoverageLedgerBytes(interest.session), "the owned row cannot keep a packed member charged")
	ledger := &interest.reads().scratch
	ledger.mu.Lock()
	charged := ledger.used
	ledger.mu.Unlock()
	require.GreaterOrEqual(t, charged, len(key)+sourceReadKeyBytes, "the suspended range still owns its key vector")
	close(resume)
	select {
	case err := <-result:
		require.ErrorIs(t, err, expected)
	case <-ctx.Done():
		t.Fatal("retired view did not terminate")
	}
	require.ErrorIs(t, interest.view(ctx, func(*sourceReadSnapshot) error { return nil }), expected)
	ctrl.sources.mu.Lock()
	reserved := ctrl.sources.interests[interest.id] == interest
	ctrl.sources.mu.Unlock()
	require.True(t, reserved, "owner still must release the terminal interest")
	ctrl.sources.releaseInterest(interest)
	require.ErrorIs(t, interest.view(ctx, func(*sourceReadSnapshot) error { return nil }), errSourceReadClosed)
}

func pauseNativeRead(ctx context.Context, t *testing.T, interest *sourceInterest, key string) (chan<- struct{}, <-chan error) {
	t.Helper()
	entered, resume := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			return snapshot.rangeRows(ctx, func(sourceReadRow) error {
				close(entered)
				select {
				case <-resume:
				case <-ctx.Done():
					return ctx.Err()
				}
				_, ok, err := snapshot.get(key)
				if ok {
					return errors.New("retired pin disclosed a body")
				}
				return err
			})
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("read callback did not start")
	}
	return resume, result
}

func awaitNativeReadClosed(ctx context.Context, t *testing.T, changes <-chan struct{}) {
	t.Helper()
	for {
		select {
		case _, open := <-changes:
			if !open {
				return
			}
		case <-ctx.Done():
			t.Fatal("retired read failed to close its notification")
		}
	}
}

func TestSourceReadSnapshotOnlyFailurePreservesClassAndEvidence(t *testing.T) {
	for _, code := range []string{"CONTINUATION_EXPIRED", "CONNECTION_ERROR"} {
		t.Run(code, func(t *testing.T) {
			ctx := testInvocationContext()
			ctrl, _, provider, target := sourceTestFixture(t)
			interest := acquireNativeRead(ctx, t, ctrl, target, "none")
			first := sourceNextOpen(t, provider)
			a := coverageObservation(target.Target, "A", "uid", "r")
			key := coverageAddress(t, a)
			sourceSend(first.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{a}}})
			boundary := sourceBoundary(resourcev2.EnumerationExhausted)
			boundary.SnapshotEnd.Continuity = resourcev2.ContinuityNotApplicable
			sourceSend(first.stream, boundary)
			awaitNativeRow(ctx, t, interest, key, "r")
			baseline := nativeBaseline(ctx, t, interest, key)
			require.NoError(t, interest.session.refresh(ctx))
			second := sourceNextOpen(t, provider)
			sourceSend(second.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: code, Message: "provider detail"}})
			awaitNativeRead(ctx, t, interest, func(snapshot *sourceReadSnapshot) bool { return snapshot.err() != nil })
			require.NoError(t, interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
				err := snapshot.err()
				require.Equal(t, code, resourcev2.ErrorCode(err))
				if code == "CONTINUATION_EXPIRED" {
					var classified *apperror.AppError
					require.ErrorAs(t, err, &classified)
					require.Equal(t, code, classified.Code)
					require.Equal(t, "restartQuery", classified.Recovery)
				} else {
					require.ErrorIs(t, err, errSourceReadUnavailable)
				}
				fresh := snapshot.freshness()
				require.Equal(t, resourcev2.SourceModeSnapshot, fresh.mode)
				require.False(t, fresh.synchronized)
				require.False(t, fresh.lastRefreshAt.IsZero())
				row, ok, err := snapshot.get(key)
				require.NoError(t, err)
				require.True(t, ok && !row.stale, "a failed snapshot-only refresh has not lost stream continuity")
				require.Equal(t, first.request.SessionID, row.provenance.sessionID)
				return nil
			}))
			_, delta := nativeChanges(ctx, t, interest, baseline)
			require.Empty(t, delta)
		})
	}
}

func (x *sourceReadSnapshot) get(key string) (sourceReadRow, bool, error) {
	row, err := x.getMember(key)
	if err != nil || row.member.header == nil {
		return sourceReadRow{}, false, err
	}
	defer row.member.release()
	result, err := x.materialize(row)
	return result, err == nil, err
}

func (x *sourceReadSnapshot) rangeRows(ctx context.Context, visit func(sourceReadRow) error) error {
	return x.visitKeys(ctx, func(key string) error {
		row, _, err := x.get(key)
		if err != nil {
			return err
		}
		return visit(row)
	})
}
