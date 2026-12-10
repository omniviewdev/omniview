package resource

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/applypolicy"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
)

func TestResourceEditorEqualGeometryCannotSelectAnotherConnection(t *testing.T) {
	left := newChangeFixture(t, "native::Pod", nil)
	a, _ := left.session(t)
	right := left.follow(t, "native::Pod", "conn-2")
	require.Equal(t, left.proof.Reference.Address.ID, right.proof.Reference.Address.ID)
	require.NotEqual(t, left.proof.Connection, right.proof.Connection)
	// AppKit can present another document in the same aperture, but this
	// callback is not user consent to change the selected target.
	a.visibility(false)
	b, events := right.session(t)
	draft := "name: second-cluster"
	b.handle(resourceEditorPacketFor(b, "apply", draft))
	require.Equal(t, "UNAVAILABLE", nextEditorEvent(t, events)["code"])
	// Closing A, then repeatedly hiding and placing B must not restore the
	// first native visit privilege, even if only B remains registered.
	a.cancel()
	a.dispose()
	left.ctrl.editors.remove(a)
	for range 2 {
		b.visibility(false)
		b.visibility(true)
		b.handle(resourceEditorPacketFor(b, "apply", draft))
		require.Equal(t, "UNAVAILABLE", nextEditorEvent(t, events)["code"])
	}
	require.Zero(t, right.p.previews.Load())
	require.Zero(t, right.p.commits.Load())
	selected := resourceEditorPacketFor(b, "selectResource", "")
	b.handle(selected)
	b.handle(resourceEditorPacketFor(b, "apply", draft))
	preview := nextEditorEvent(t, events)
	require.Equal(t, "preview", preview["event"], "%v", preview)
	routes := make(chan string, 1)
	right.p.apply = func(_ context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		routes <- req.Route.Connection
		return changeResult(req), nil
	}
	confirm := resourceEditorPacketFor(b, "confirm", draft)
	confirm.PreviewID = preview["previewId"].(string)
	b.handle(confirm)
	require.Equal(t, "applied", nextEditorEvent(t, events)["code"])
	require.Equal(t, right.proof.Connection, <-routes)
	require.EqualValues(t, 1, right.p.commits.Load())
}

// Two native sessions observe one shared policy, independently of their
// provider fixtures. Production persistence and its CAS are exercised in applypolicy.
type editorPolicyPinFixture struct {
	mu       sync.Mutex
	decision applypolicy.Decision
}

func (p *editorPolicyPinFixture) Current(context.Context, applypolicy.Scope, applypolicy.GVR) applypolicy.Decision {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.decision
}

func (p *editorPolicyPinFixture) IfCurrent(ctx context.Context, scope applypolicy.Scope, gvr applypolicy.GVR, expected applypolicy.Decision, fn func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.decision != expected {
		return applypolicy.ErrChanged
	}
	return fn()
}

func (p *editorPolicyPinFixture) SetDefault(_ context.Context, _ applypolicy.Scope, _ applypolicy.GVR, expected applypolicy.Decision, direct bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.decision != expected {
		return applypolicy.ErrChanged
	}
	p.decision.RequireReview, p.decision.DirectByDefault = !direct, direct
	return nil
}

func (p *editorPolicyPinFixture) SetRule(context.Context, applypolicy.Scope, applypolicy.GVR, applypolicy.Decision, applypolicy.RuleMode) error {
	return errors.New("fixture accepts only the cluster default")
}

func (p *editorPolicyPinFixture) Invalidate(context.Context, applypolicy.Scope) error { return nil }

func TestResourceEditorPaintedPolicyNeverRebasesOnAnotherWindow(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "review was relaxed"
		if direct {
			name = "direct was tightened"
		}
		t.Run(name, func(t *testing.T) {
			store := &editorPolicyPinFixture{decision: applypolicy.Decision{
				RequireReview: !direct, DirectByDefault: direct, Editable: true, Rule: applypolicy.RuleInherit,
			}}
			first := newChangeFixture(t, "native::Pod", nil)
			second := newChangeFixture(t, "native::Pod", nil)
			first.ctrl.editors.policy, second.ctrl.editors.policy = store, store
			a, events := first.session(t)
			b, settings := second.session(t)
			oldApply := resourceEditorPacketFor(a, "apply", "name: drafted")
			oldSetter := resourceEditorPacketFor(a, "setDefault", "")
			oldSetter.Direct = &direct
			change := resourceEditorPacketFor(b, "setDefault", "")
			newDefault := !direct
			change.Direct = &newDefault
			b.handle(change)
			require.Equal(t, "policy", nextEditorEvent(t, settings)["event"])
			a.handle(oldApply)
			response := nextEditorEvent(t, events)
			require.Equal(t, "POLICY_CHANGED", response["code"])
			require.Equal(t, oldApply.RequestID, response["requestId"])
			a.handle(oldSetter)
			response = nextEditorEvent(t, events)
			require.Equal(t, "POLICY_CHANGED", response["code"])
			require.Equal(t, oldSetter.RequestID, response["requestId"])
			require.Equal(t, newDefault, store.Current(t.Context(), applypolicy.Scope{}, applypolicy.GVR{}).DirectByDefault)
			require.Zero(t, first.p.previews.Load())
			require.Zero(t, first.p.commits.Load())
		})
	}
}

func TestResourceEditorHiddenBeforeBeginReturnsExactCancellation(t *testing.T) {
	for _, op := range []string{"apply", "confirm"} {
		t.Run(op, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			s, events := f.session(t)
			packet := resourceEditorPacketFor(s, op, "name: draft")
			s.visibility(false)
			// AppKit may still deliver the already queued private packet without
			// an activation, or Go may have queued it before the hide.
			if op == "apply" {
				packet.activated = false
			}
			s.handle(packet)
			response := nextEditorEvent(t, events)
			require.Equal(t, packet.Lease, response["lease"])
			require.Equal(t, packet.RequestID, response["requestId"])
			require.Equal(t, "REVIEW_CANCELLED", response["code"])
			require.Zero(t, f.p.previews.Load())
			require.Zero(t, f.p.commits.Load())
		})
	}
}

func TestResourceEditorDispatchedWriteKeepsTerminalAcrossHide(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.p.apply = func(ctx context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		if req.Mode == resourcev2.ApplyCommit {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return resourcev2.ApplyResult{}, errors.New("lost write acknowledgement")
		}
		return changeResult(req), nil
	}
	const draft = "name: draft"
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	preview := nextEditorEvent(t, events)
	packet := resourceEditorPacketFor(s, "confirm", draft)
	packet.PreviewID = preview["previewId"].(string)
	s.handle(packet)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("commit did not dispatch")
	}
	s.visibility(false)
	s.visibility(true)
	close(release)
	response := nextEditorEvent(t, events)
	require.Equal(t, packet.RequestID, response["requestId"])
	require.Equal(t, packet.Lease, response["lease"])
	require.Equal(t, "OUTCOME_UNKNOWN", response["code"])
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	require.Equal(t, "UNAVAILABLE", nextEditorEvent(t, events)["code"])
	require.EqualValues(t, 1, f.p.commits.Load())
}

func TestResourceEditorTerminalFactsOutlivePresentationChurn(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, _ := f.session(t)
	const receipt = "native-before"
	s.notice(ResourceEditorStatus{Command: "writePending", Receipt: receipt, Attempt: 3})
	s.notice(ResourceEditorStatus{Command: "outcomeUnknown", Receipt: receipt, Attempt: 3})
	for range maxResourceEditorStatusRows + 3 {
		s.notifyReceipt("relayout", "native-after")
	}
	rows := f.ctrl.editors.status(s.key, 0)
	require.Equal(t, ResourceEditorStatus{Sequence: 2, Command: "outcomeUnknown", Receipt: receipt, Attempt: 3}, rows[1])
	foreign := resourceEditorKey{owner: "another native window", id: s.key.id}
	require.Equal(t, []ResourceEditorStatus{{Sequence: 1, Command: "statusExpired"}}, f.ctrl.editors.status(foreign, 0))
	last := rows[len(rows)-1].Sequence
	require.Empty(t, f.ctrl.editors.status(s.key, last), "forged wake cannot create a terminal receipt")
	s.notice(ResourceEditorStatus{Command: "writePending", Receipt: receipt, Attempt: 4})
	f.ctrl.editors.remove(s)
	f.ctrl.editors.mu.Lock()
	s.log.retired = time.Now().Add(-resourceEditorStatusTTL)
	f.ctrl.editors.mu.Unlock()
	require.Equal(t, []ResourceEditorStatus{{Sequence: last + 1, Command: "expiredWrite", Receipt: receipt, Attempt: 4}}, f.ctrl.editors.status(s.key, last))
	require.Equal(t, []ResourceEditorStatus{{Sequence: last + 2, Command: "statusExpired"}}, f.ctrl.editors.status(s.key, last+1))
}

func TestResourceEditorExpirySeparatesMissedDispatchFromReadOnly(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, _ := f.session(t)
	pending := ResourceEditorStatus{Command: "writePending", Receipt: s.snapshot.receipt(), Attempt: 1}
	readonly := resourceEditorKey{owner: s.key.owner, id: "readonly"}
	f.ctrl.editors.mu.Lock()
	f.ctrl.editors.logs[readonly] = &resourceEditorLog{retired: time.Now().Add(-resourceEditorStatusTTL)}
	f.ctrl.editors.logs[readonly].record(ResourceEditorStatus{Command: "withdrawn", Receipt: s.snapshot.receipt()})
	f.ctrl.editors.mu.Unlock()
	require.Equal(t, []ResourceEditorStatus{{Sequence: 2, Command: "statusExpired"}}, f.ctrl.editors.status(readonly, 1))
	f.ctrl.editors.mu.Lock()
	// Exhaust compact retention without a live session or user interaction.
	for i := range maxResourceEditorTombstones + 1 {
		key := resourceEditorKey{owner: s.key.owner, id: strconv.Itoa(i)}
		log := new(resourceEditorLog)
		log.record(pending)
		f.ctrl.editors.expireLogLocked(key, log)
	}
	// Never-written retired IDs have no write evidence until retention loses
	// provability; a wrong window still sees no write or gap.
	oldKey := resourceEditorKey{owner: s.key.owner, id: "0"}
	f.ctrl.editors.mu.Unlock()
	require.Equal(t, []ResourceEditorStatus{{Sequence: 1, Command: "statusGap"}}, f.ctrl.editors.status(oldKey, 0))
	require.Equal(t, []ResourceEditorStatus{{Sequence: 1, Command: "statusExpired"}}, f.ctrl.editors.status(resourceEditorKey{"different native window", "0"}, 0))
}
