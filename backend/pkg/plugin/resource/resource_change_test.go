package resource

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	changeDigest   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	changeBaseline = "native-rv/18446744073709551615"
)

type changeFixtureProvider struct {
	*scriptedSourceProvider
	negotiated bool
	commits    atomic.Int32
	previews   atomic.Int32
	apply      func(context.Context, resourcev2.ApplyRequest) (resourcev2.ApplyResult, error)
}

func (p *changeFixtureProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := p.scriptedSourceProvider.Features(ctx)
	if p.negotiated {
		features.Traits = append(features.Traits, resourcev2.FeatureApply)
	}
	return features, err
}

func (p *changeFixtureProvider) Apply(ctx context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
	if req.Mode == resourcev2.ApplyCommit {
		p.commits.Add(1)
	} else {
		p.previews.Add(1)
	}
	if p.apply != nil {
		return p.apply(ctx, req)
	}
	return changeResult(req), nil
}

func changeResult(req resourcev2.ApplyRequest) resourcev2.ApplyResult {
	record := changeGet(resourcev2.GetRequest{Reference: req.Reference})
	record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "predicted"}
	result := resourcev2.ApplyResult{Record: record}
	if req.Mode == resourcev2.ApplyPreview {
		result.IntentDigest = changeDigest
	} else {
		revision := "after-apply"
		result.Record.SourceRevision = &revision
	}
	return result
}

func changeGet(req resourcev2.GetRequest) resourcev2.Record {
	record := rootTestGet(req)
	revision := changeBaseline
	record.SourceRevision = &revision
	return record
}

type changeFixture struct {
	ctx    context.Context
	proof  ExtensionRootProof
	view   HostSourceViewOpened
	stream *scriptedSourceStream
	events *recordingEmitter
	ctrl   *controller
	p      *changeFixtureProvider
}

func newChangeFixture(t *testing.T, kind string, configure func(*changeFixtureProvider)) changeFixture {
	t.Helper()
	ctrl, events := newTestControllerWithEmitter(t)
	ctx := changeWindowContext(t.Context())
	all := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	namespaces := []string{"test-namespace"}
	allowed := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespaces}}
	provider := &changeFixtureProvider{scriptedSourceProvider: &scriptedSourceProvider{mockProvider: &mockProvider{}, opens: make(chan scriptedSourceOpen, 1)}, negotiated: true}
	provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", kind)
		descriptor := &catalog.Types[0]
		descriptor.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
		descriptor.QueryDimensions = descriptor.IdentityDimensions
		for i := range descriptor.Capabilities {
			descriptor.Capabilities[i].Scope = all
		}
		descriptor.Capabilities = append(descriptor.Capabilities,
			resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: all, Guarantee: resourcev2.ContinuityBestEffort},
			resourcev2.Capability{Operation: resourcev2.OperationApply, Scope: allowed})
		return catalog, nil
	}
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return changeGet(req), nil
	}
	if configure != nil {
		configure(provider)
	}
	registerMockPlugin(ctrl, "p1", provider)
	return (changeFixture{ctx: ctx, ctrl: ctrl, p: provider, events: events}).follow(t, kind, "conn-1")
}

func (f changeFixture) follow(t *testing.T, kind, connection string) changeFixture {
	t.Helper()
	all := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	target, err := f.ctrl.ResolveTarget(f.ctx, "p1", ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: connection}, Type: kind, Representation: "native", Scope: all,
	})
	require.NoError(t, err)
	view, err := f.ctrl.OpenSourceView(f.ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, view.Mode)
	t.Cleanup(func() { require.NoError(t, f.ctrl.CloseSourceView(context.WithoutCancel(f.ctx), "p1", view.ViewID)) })
	require.NoError(t, f.ctrl.SyncSourceView(f.ctx, "p1", view.ViewID))
	stream := sourceNextOpen(t, f.p.scriptedSourceProvider).stream
	row := sourceTestRecord(target.Target, "selected", "original-uid")
	revision := changeBaseline
	row.SourceRevision = &revision
	row.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "test-namespace"}}
	sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(row)}}}})
	sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
	snapshot := waitSourceView(t, f.events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshot" && len(e.Records) == 1 })
	waitSourceView(t, f.events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshotEnd" })
	member := snapshot.Records[0]
	f.proof = ExtensionRootProof{Owner: "p1", Connection: member.Route.Connection, Reference: member.Record.Reference,
		ViewID: view.ViewID, ViewGeneration: snapshot.ViewGeneration + ":" + snapshot.MemberRevisions[0], RowKey: member.Key}
	f.stream, f.view = stream, view
	return f
}

func changeWindowContext(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, application.WindowKey, &application.WebviewWindow{})
	return invocation.NewScope(invocation.TrustedUI).Context(ctx)
}

type changeSurface struct {
	events         chan map[string]any
	hides          atomic.Int32
	closes         atomic.Int32
	refuseGeometry bool
}

func (s *changeSurface) place(rect *resourceEditorRect) int {
	if rect == nil {
		s.hides.Add(1)
	} else if s.refuseGeometry {
		return 0
	}
	return 1
}

func (s *changeSurface) close() { s.closes.Add(1) }

func (s *changeSurface) send(packet any, current func() bool) bool {
	if current != nil && !current() {
		return false
	}
	s.events <- packet.(map[string]any)
	return true
}

func nextEditorEvent(t *testing.T, events <-chan map[string]any) map[string]any {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(3 * time.Second):
		t.Fatal("private editor did not report its result")
		return nil
	}
}

func (f changeFixture) session(t *testing.T) (*resourceEditorSession, <-chan map[string]any) {
	t.Helper()
	lifetime, cancel := context.WithCancel(f.ctx)
	surface := &changeSurface{events: make(chan map[string]any, 8)}
	s := &resourceEditorSession{ctrl: f.ctrl, ctx: lifetime, cancel: cancel, surface: surface,
		key: resourceEditorKey{"proof-window", uuid.NewString()}, wake: func() {}, changed: make(chan struct{}, 1)}
	require.NoError(t, f.ctrl.editors.add(s))
	b, initial, policy, err := s.loadSnapshot(lifetime, f.proof, nil)
	require.NoError(t, err)
	s.snapshot, s.initial, s.policy = b, initial, policy
	s.watchSnapshot(b)
	t.Cleanup(func() { cancel(); s.dispose(); f.ctrl.editors.remove(s) })
	s.visibility(true)
	return s, surface.events
}

var editorTestRequestID atomic.Uint32

func resourceEditorPacketFor(s *resourceEditorSession, operation, draft string) resourceEditorPacket {
	s.mu.Lock()
	defer s.mu.Unlock()
	action := "review"
	if !s.policy.decision.RequireReview {
		action = "direct"
	}
	return resourceEditorPacket{Op: operation, Lease: s.lease, Draft: draft, Action: action,
		PolicyStamp: s.policy.stamp, RequestID: editorTestRequestID.Add(1), activated: true}
}

func TestResourceEditorCommitsOnlyOriginalVisibleDraftOnce(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	notifications := make(chan struct{}, 3)
	s.wake = func() { notifications <- struct{}{} }
	go s.run()
	var dryRun, commit resourcev2.ApplyRequest
	f.p.apply = func(ctx context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		call, _ := invocation.FromContext(ctx)
		require.Equal(t, resourceApplyOperation, call.Operation())
		require.Contains(t, call.Target().Scope["query-scope"], "test-namespace")
		if req.Mode == resourcev2.ApplyPreview {
			dryRun = req
		} else {
			commit = req
			// A source update caused by the write is not grounds to replay it.
			record := changeResult(req).Record
			sourceSend(f.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
				Kind: resourcev2.SourceChangeRemove, Reference: &record.Reference,
			}}}})
			waitSourceView(t, f.events, f.view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "changes" })
		}
		return changeResult(req), nil
	}
	const draft = "exact: 18446744073709551615\nnegativeZero: -0.0\n"
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	review := nextEditorEvent(t, events)
	require.Equal(t, "preview", review["event"], "%v", review)
	packet := resourceEditorPacketFor(s, "confirm", draft)
	packet.PreviewID = review["previewId"].(string)
	// An exact snapshot which was not activated cannot consume the preview.
	forged := packet
	forged.activated = false
	s.handle(forged)
	require.Zero(t, f.p.commits.Load())
	require.Equal(t, "REVIEW_CANCELLED", nextEditorEvent(t, events)["code"])
	packet.RequestID = editorTestRequestID.Add(1)
	s.handle(packet)
	for range 3 {
		select {
		case <-notifications:
		case <-time.After(3 * time.Second):
			t.Fatal("missing terminal receipt or withdrawal")
		}
	}
	statuses := f.ctrl.editors.status(s.key, 0)
	require.Len(t, statuses, 3)
	require.Equal(t, "writePending", statuses[0].Command)
	require.Equal(t, "applied", statuses[1].Command)
	require.Equal(t, packet.RequestID, statuses[1].Attempt)
	require.Equal(t, "withdrawn", statuses[2].Command)
	s.handle(packet)
	require.EqualValues(t, 1, f.p.commits.Load())
	require.Equal(t, "18446744073709551615", commit.Input.Map["exact"].Uint)
	require.True(t, math.Signbit(commit.Input.Map["negativeZero"].Double))
	require.Empty(t, dryRun.IntentDigest)
	require.Equal(t, changeDigest, commit.IntentDigest)
	dryRun.Mode, dryRun.IntentDigest = resourcev2.ApplyCommit, changeDigest
	require.Equal(t, dryRun, commit)
}

func TestResourceEditorDifferentDraftAndHiddenLeaseCannotConfirm(t *testing.T) {
	for _, withdraw := range []string{"draft changed", "hidden", "expired"} {
		t.Run(withdraw, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			s, events := f.session(t)
			s.handle(resourceEditorPacketFor(s, "apply", "name: draft"))
			review := nextEditorEvent(t, events)
			require.Equal(t, "preview", review["event"], "%v", review)
			packet := resourceEditorPacketFor(s, "confirm", "name: draft")
			packet.PreviewID = review["previewId"].(string)
			switch withdraw {
			case "draft changed":
				packet.Draft += "\n"
			case "hidden":
				s.visibility(false)
				s.visibility(true)
			case "expired":
				s.mu.Lock()
				s.preview.expires = time.Time{}
				s.mu.Unlock()
			}
			a, _, _ := s.begin(packet)
			require.Nil(t, a)
			require.Zero(t, f.p.commits.Load())
		})
	}
}

func TestResourceEditorWithdrawalCancelsFinalGet(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	const draft = "name: draft"
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	review := nextEditorEvent(t, events)
	entered, interrupted := make(chan struct{}), make(chan struct{})
	f.p.GetFunc = func(ctx context.Context, _ resourcev2.GetRequest) (resourcev2.Record, error) {
		close(entered)
		<-ctx.Done()
		close(interrupted)
		return resourcev2.Record{}, ctx.Err()
	}
	packet := resourceEditorPacketFor(s, "confirm", draft)
	packet.PreviewID = review["previewId"].(string)
	s.handle(packet)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("confirmation never reached final Get")
	}
	sourceSend(f.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
		Kind: resourcev2.SourceChangeRemove, Reference: &f.proof.Reference,
	}}}})
	select {
	case <-interrupted:
	case <-time.After(3 * time.Second):
		t.Fatal("source withdrawal did not cancel final Get")
	}
	require.Zero(t, f.p.commits.Load())
}

func TestResourceEditorCommitRechecksExactBodyAndPermission(t *testing.T) {
	for _, fault := range []string{"same revision different body", "scoped write withdrawn"} {
		t.Run(fault, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			s, events := f.session(t)
			const draft = "name: draft"
			s.handle(resourceEditorPacketFor(s, "apply", draft))
			review := nextEditorEvent(t, events)
			want := "CONFLICT"
			if fault == "same revision different body" {
				f.p.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					record := changeGet(req)
					record.Body.Map["name"] = resourcev2.Value{Kind: "string", String: "different"}
					return record, nil
				}
			} else {
				want = "FORBIDDEN"
				f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
					if op == resourceApplyOperation && target.Scope["query-scope"] != "" {
						return errors.New("denied scoped write")
					}
					return nil
				}))
			}
			packet := resourceEditorPacketFor(s, "confirm", draft)
			packet.PreviewID = review["previewId"].(string)
			s.handle(packet)
			require.Equal(t, want, nextEditorEvent(t, events)["code"])
			require.Zero(t, f.p.commits.Load())
		})
	}
}

func TestResourceEditorOutcomeUnknownNeverRetries(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	s, events := f.session(t)
	f.p.apply = func(_ context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		if req.Mode == resourcev2.ApplyCommit {
			return resourcev2.ApplyResult{}, errors.New("lost acknowledgement; do not display private details")
		}
		return changeResult(req), nil
	}
	const draft = "name: draft"
	s.handle(resourceEditorPacketFor(s, "apply", draft))
	review := nextEditorEvent(t, events)
	packet := resourceEditorPacketFor(s, "confirm", draft)
	packet.PreviewID = review["previewId"].(string)
	s.handle(packet)
	result := nextEditorEvent(t, events)
	require.Equal(t, "OUTCOME_UNKNOWN", result["code"])
	s.handle(packet)
	require.EqualValues(t, 1, f.p.commits.Load())
}

func TestResourceEditorRejectsForeignOrForgedSourceAndSecret(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	_, err := f.ctrl.resourceEditorPlan(changeWindowContext(t.Context()), f.proof, nil)
	require.Equal(t, "UNAVAILABLE", apperror.ForResource(err, "").Code)
	forged := f.proof
	forged.ViewGeneration += "1"
	_, err = f.ctrl.resourceEditorPlan(f.ctx, forged, nil)
	require.Equal(t, "UNAVAILABLE", apperror.ForResource(err, "").Code)
	secret := newChangeFixture(t, "k8s:/secrets", nil)
	_, err = secret.ctrl.resourceEditorPlan(secret.ctx, secret.proof, nil)
	require.Equal(t, "UNAVAILABLE", apperror.ForResource(err, "").Code)
}

func TestResourceEditorLayoutCannotCarryWriteAuthority(t *testing.T) {
	for _, payload := range []string{
		`{"confirm":{"previewId":"id","draft":"name: changed"}}`,
		`{"open":{"sessionId":"id","root":{},"draft":"name: omitted"}}`,
		`{"rect":{"sessionId":"id","required":false}}`,
		`{"rect":{"sessionId":"id","focus":true}}`,
	} {
		var request resourceEditorLayoutRequest
		require.Error(t, transportjson.Decode(payload, &request))
	}
	var request resourceEditorLayoutRequest
	require.NoError(t, transportjson.Decode(`{"rect":{"sessionId":"id","revision":2,"x":231,"y":127,"width":911,"height":500,"viewportWidth":1300,"viewportHeight":800,"inspector":false,"panelHeight":0}}`, &request))
	require.EqualValues(t, 2, request.Rect.Revision)
}

func TestResourceEditorPreviewOnlyInjectionIsMaterial(t *testing.T) {
	yaml := func(text string) resourcev2.Value {
		v, err := parseEditorYAML(t.Context(), text)
		require.NoError(t, err)
		return v
	}
	before := yaml("metadata: {resourceVersion: '1'}\nspec: {replicas: 1}\n")
	draft := yaml("metadata: {resourceVersion: '1'}\nspec: {replicas: 2}\n")
	prediction := yaml("metadata: {resourceVersion: '2', labels: {injected: yes}}\nspec: {replicas: 2}\n")
	material, err := resourcePreviewMaterial(t.Context(), before, draft, prediction)
	require.NoError(t, err)
	require.True(t, material)
	predictionWithoutInjection := yaml("metadata: {resourceVersion: '2'}\nspec: {replicas: 2}\n")
	material, err = resourcePreviewMaterial(t.Context(), before, draft, predictionWithoutInjection)
	require.NoError(t, err)
	require.False(t, material, "bookkeeping-only changes must not require extra approval")
	diff, err := buildResourceEditorDiff(t.Context(), before, draft, prediction)
	require.NoError(t, err)
	require.Equal(t, []resourceReviewDifference{{Path: `"/metadata/labels"`, Before: "(absent)", After: `{"injected": "yes"}`}}, diff.Differences)
	require.Len(t, diff.Changes, 2)
}

func TestResourceEditorYAMLPreservesWideValuesAndRefusesUnsafeInput(t *testing.T) {
	const mixed = "exact: 18446744073709551615\nnegativeZero: -0.0\nwide: 1152921504606846976.0\nquoted: 'true'\n"
	value, err := parseEditorYAML(t.Context(), mixed)
	require.NoError(t, err)
	text, err := formatEditorYAML(t.Context(), value)
	require.NoError(t, err)
	require.Contains(t, text, "18446744073709551615")
	require.Contains(t, text, "1152921504606846976.0")
	roundTrip, err := parseEditorYAML(t.Context(), text)
	require.NoError(t, err)
	walk := resourceReviewWalk{ctx: t.Context()}
	equal, err := walk.sameValue(value, roundTrip)
	require.NoError(t, err)
	require.True(t, equal)
	for _, invalid := range []string{"k: 1\nk: 2", "k: &x 1\na: *x", "k: 1\n---\nk: 2", "k: .nan", "k: 18446744073709551616", "1: value",
		"spec: {nested: {metadata: {annotations: {credential: private}}}}", "apiVersion: v1\nkind: Secret\ndata: {hidden: payload}"} {
		_, err := parseEditorYAML(t.Context(), invalid)
		require.Error(t, err, "%s", invalid)
	}
}

func TestResourceEditorPolicyContinuityTrustsOnlyExactCatalogIdentity(t *testing.T) {
	plan := resourceChangePlan{proof: ExtensionRootProof{Owner: "kubernetes"}, request: resourcev2.ApplyRequest{
		Route: resourcev2.AccessRoute{Connection: "conn"}, Representation: resourcev2.Representation{ID: "kubernetes.object.v1/apps/v1"},
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Authority: "canonical", Provider: "kubernetes", Type: "k8s:apps/deployments"}},
	}}
	uid := resourcev2.EnvironmentIdentity{Scheme: "kubernetes.namespace-uid.v1", ID: "cluster-a", Strength: resourcev2.EnvironmentStrong, Exclusive: true}
	descriptor := resourcev2.ResourceType{Environment: []resourcev2.EnvironmentIdentity{uid}}
	scope, gvr := resourceEditorPolicyTarget(&plan, descriptor)
	require.NotEmpty(t, scope.Continuity)
	require.Equal(t, "v1", gvr.Version)
	plan.request.Reference.Address.Authority = "rotated-on-restart"
	restarted, _ := resourceEditorPolicyTarget(&plan, descriptor)
	require.Equal(t, scope, restarted)
	uid.ID = "cluster-b"
	descriptor.Environment = append(descriptor.Environment, uid)
	ambiguous, _ := resourceEditorPolicyTarget(&plan, descriptor)
	require.Empty(t, ambiguous.Continuity)
	descriptor.Environment = descriptor.Environment[1:]
	retarget, _ := resourceEditorPolicyTarget(&plan, descriptor)
	require.NotEqual(t, scope.Continuity, retarget.Continuity)
}
