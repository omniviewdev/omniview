package resource

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
)

func (f changeFixture) advance(t *testing.T) ExtensionRootProof {
	t.Helper()
	revision := uuid.NewString()
	fresh := func(ref resourcev2.ResourceReference) resourcev2.Record {
		record := changeGet(resourcev2.GetRequest{Reference: ref})
		record.SourceRevision = &revision
		record.Body.Map["status"] = resourcev2.Value{Kind: "string", String: "Healthy"}
		return record
	}
	f.p.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return fresh(req.Reference), nil
	}
	sourceSend(f.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
		Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(fresh(f.proof.Reference))},
	}}}})
	change := waitSourceView(t, f.events, f.view.Topic, func(e HostSourceViewEvent) bool {
		if len(e.Upserts) != 1 {
			return false
		}
		r := e.Upserts[0].Record.SourceRevision
		return r != nil && *r == revision
	})
	proof := f.proof
	proof.ViewGeneration = change.ViewGeneration + ":" + change.MemberRevisions[0]
	return proof
}

func TestResourceEditorRebindRetainsOnlyTheOriginalView(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	surface := s.surface.(*changeSurface)
	oldPacket := resourceEditorPacketFor(s, "apply", "name: old draft")
	old := s.snapshot
	checkpoint := f.advance(t)
	require.ErrorIs(t, context.Cause(old.ctx), errResourceEditorAdvanced)
	require.NoError(t, s.ctx.Err(), "ordinary updates must not dispose the protected model")
	s.handle(oldPacket)
	require.Equal(t, "REVIEW_CANCELLED", nextEditorEvent(t, events)["code"])
	s.layoutMu.Lock()
	s.ready = true
	s.layoutMu.Unlock()
	require.NoError(t, s.rebind(f.ctx, checkpoint))
	updated := nextEditorEvent(t, events)
	require.Equal(t, "session", updated["event"])
	require.Equal(t, checkpoint.ViewGeneration, updated["sourceReceipt"])
	require.Contains(t, updated["text"], "status: Healthy")
	require.Zero(t, surface.closes.Load())
	dirty := true
	s.handle(resourceEditorPacket{Op: "draftState", SnapshotID: old.id, Dirty: &dirty})
	rows := f.ctrl.editors.status(s.key, 0)
	for _, row := range rows {
		require.NotEqual(t, "draft", row.Command, "old snapshot packet must not reach the shell")
	}
	s.handle(resourceEditorPacket{Op: "draftState", SnapshotID: updated["snapshotId"].(string), Dirty: &dirty})
	rows = f.ctrl.editors.status(s.key, 0)
	require.Equal(t, "draft", rows[len(rows)-1].Command)
	require.Equal(t, checkpoint.ViewGeneration, rows[len(rows)-1].Receipt)
	s.visibility(true)
	require.NotEqual(t, oldPacket.Lease, resourceEditorPacketFor(s, "apply", "").Lease)

	// A second valid live view of the exact object is not the original visit.
	// Keep the source session itself alive through release of the original view.
	current := s.snapshot
	view, err := f.ctrl.OpenSourceView(f.ctx, "p1", HostSourceViewRequest{TargetID: current.plan.member.targetID,
		Target: current.watch.view.session.target, Updates: "ifSupported"})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.ctrl.CloseSourceView(context.WithoutCancel(f.ctx), "p1", view.ViewID)) })
	require.NoError(t, f.ctrl.SyncSourceView(f.ctx, "p1", view.ViewID))
	waitSourceView(t, f.events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshotEnd" })
	_ = f.advance(t)
	require.ErrorIs(t, context.Cause(current.ctx), errResourceEditorAdvanced)
	change := waitSourceView(t, f.events, view.Topic, func(e HostSourceViewEvent) bool { return len(e.Upserts) == 1 })
	foreign := checkpoint
	foreign.ViewID = view.ViewID
	foreign.ViewGeneration = change.ViewGeneration + ":" + change.MemberRevisions[0]
	require.NoError(t, f.ctrl.CloseSourceView(f.ctx, "p1", f.view.ViewID))
	require.ErrorIs(t, s.ctx.Err(), context.Canceled, "closing the original view retires the hidden draft")
	_, err = f.ctrl.extensionRootMember(f.ctx, foreign, nil)
	require.NoError(t, err, "the competing proof must be otherwise valid")
	require.Error(t, s.rebind(f.ctx, foreign))
	s.visibility(true)
	require.Empty(t, resourceEditorPacketFor(s, "apply", "").Lease)
	require.Empty(t, events, "another visit must not retrieve the retained document")
	require.Zero(t, f.p.commits.Load())
}

func TestResourceEditorIndependentReadDenialWithdrawsPrivateContent(t *testing.T) {
	for _, operation := range []string{"apply", "confirm"} {
		t.Run(operation, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			s, events := f.session(t)
			const draft = "name: draft"
			var preview string
			if operation == "confirm" {
				s.handle(resourceEditorPacketFor(s, "apply", draft))
				preview = nextEditorEvent(t, events)["previewId"].(string)
			}
			f.p.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", "the exact Get is no longer allowed")
			}
			packet := resourceEditorPacketFor(s, operation, draft)
			packet.PreviewID = preview
			s.handle(packet)
			response := nextEditorEvent(t, events)
			require.Equal(t, "FORBIDDEN", response["code"])
			require.Equal(t, packet.RequestID, response["requestId"])
			require.Positive(t, s.surface.(*changeSurface).hides.Load())
			status := f.ctrl.editors.status(s.key, 0)
			require.Equal(t, "readDenied", status[0].Command)
			require.Equal(t, f.proof.ViewGeneration, status[0].Receipt)
			_, err := f.ctrl.extensionRootMember(f.ctx, f.proof, nil)
			require.NoError(t, err, "list/watch still authenticates the member, not its readable body")
			require.Error(t, s.place(1, &resourceEditorRect{}))
			require.Error(t, s.rebind(f.ctx, f.proof))
			require.Zero(t, f.p.commits.Load())
		})
	}
}

func TestResourceEditorWriteOnlyRefusalRetainsReadableDraft(t *testing.T) {
	for code, want := range map[string]string{"FORBIDDEN": "FORBIDDEN", "CONFLICT": "APPLY_CONFLICT"} {
		t.Run(code, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			s, events := f.session(t)
			f.p.apply = func(context.Context, resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
				return resourcev2.ApplyResult{}, resourcev2.NewError(code, "Apply is not allowed")
			}
			packet := resourceEditorPacketFor(s, "apply", "name: draft")
			s.handle(packet)
			require.Equal(t, want, nextEditorEvent(t, events)["code"])
			require.True(t, s.currentLease(packet.Lease))
			require.Zero(t, s.surface.(*changeSurface).hides.Load())
			require.Empty(t, f.ctrl.editors.status(s.key, 0))
		})
	}
}

func TestResourceEditorUnknownCanReconcileUnchangedExactRead(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	f.p.apply = func(_ context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		if req.Mode == resourcev2.ApplyCommit {
			return resourcev2.ApplyResult{}, errResourceChangeUnknown
		}
		return changeResult(req), nil
	}
	const draft = "name: draft"
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	preview := nextEditorEvent(t, events)
	packet := resourceEditorPacketFor(s, "confirm", draft)
	packet.PreviewID = preview["previewId"].(string)
	s.handle(packet)
	require.Equal(t, "OUTCOME_UNKNOWN", nextEditorEvent(t, events)["code"])
	original := s.initial
	require.NoError(t, s.rebind(f.ctx, f.proof), "the fresh authorized Get can confirm unchanged state")
	require.Equal(t, original["text"], s.initial["text"])
	require.Equal(t, original["sourceReceipt"], s.initial["sourceReceipt"])
	require.NotEqual(t, original["snapshotId"], s.initial["snapshotId"])
	require.EqualValues(t, 1, f.p.commits.Load())
}

func TestResourceEditorHideDuringPreflightReturnsNotDispatched(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	const draft = "name: draft"
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	preview := nextEditorEvent(t, events)
	entered := make(chan struct{})
	f.p.GetFunc = func(ctx context.Context, _ resourcev2.GetRequest) (resourcev2.Record, error) {
		close(entered)
		<-ctx.Done()
		return resourcev2.Record{}, ctx.Err()
	}
	confirm := resourceEditorPacketFor(s, "confirm", draft)
	confirm.PreviewID = preview["previewId"].(string)
	s.handle(confirm)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("commit preflight did not begin")
	}
	s.visibility(false)
	response := nextEditorEvent(t, events)
	require.Equal(t, "REVIEW_CANCELLED", response["code"])
	require.Equal(t, confirm.RequestID, response["requestId"])
	require.Equal(t, confirm.Lease, response["lease"])
	require.Zero(t, f.p.commits.Load())
}

func TestResourceEditorLayoutFallbackRequiresLiveSnapshot(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, _ := f.session(t)
	s.surface.(*changeSurface).refuseGeometry = true
	rect := &resourceEditorRect{}
	code := func(revision uint32) string {
		var err *apperror.AppError
		require.ErrorAs(t, publicResourceChangeError(s.place(revision, rect)), &err)
		return err.Code
	}
	require.Equal(t, "LAYOUT_UNSUPPORTED", code(1))
	require.Equal(t, "UNAVAILABLE", code(1), "a replayed rectangle must not authorize fallback")
	f.advance(t)
	require.Equal(t, "UNAVAILABLE", code(2), "a hidden stale proof must not authorize fallback")
}
