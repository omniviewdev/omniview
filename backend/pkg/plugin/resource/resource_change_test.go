//go:build darwin && !ios && cgo && !server

package resource

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const changeDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// Distinct fixture data for source, fresh Get, and provider prediction detects substitution.
const changeBaseline = "native-rv/18446744073709551615"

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
	wrapper ServiceWrapper
	ctx     context.Context
	input   resourceChangeInput
	view    HostSourceViewOpened
	stream  *scriptedSourceStream
	events  *recordingEmitter
	ctrl    *controller
	p       *changeFixtureProvider
}

func newChangeFixture(t *testing.T, kind string, configure func(*changeFixtureProvider)) changeFixture {
	t.Helper()
	ctrl, events := newTestControllerWithEmitter(t)
	ctx := changeWindowContext()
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
	target, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: "conn-1"}, Type: kind, Representation: "native", Scope: all,
	})
	require.NoError(t, err)
	view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, view.Mode)
	t.Cleanup(func() {
		ctrl.changes.clear()
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
	})
	require.NoError(t, ctrl.SyncSourceView(ctx, "p1", view.ViewID))
	stream := sourceNextOpen(t, provider.scriptedSourceProvider).stream
	row := sourceTestRecord(target.Target, "selected", "original-uid")
	revision := changeBaseline
	row.SourceRevision = &revision
	row.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespaces[0]}}
	sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(row)}}}})
	sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
	snapshot := waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshot" && len(e.Records) == 1 })
	waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshotEnd" })
	member := snapshot.Records[0]
	input := resourceChangeInput{ReviewID: uuid.NewString(), Root: ExtensionRootProof{Owner: "p1", Connection: member.Route.Connection,
		Reference: member.Record.Reference, ViewID: view.ViewID, ViewGeneration: snapshot.ViewGeneration + ":" + snapshot.MemberRevisions[0], RowKey: member.Key},
		ExpectedRevision: changeBaseline, Representation: row.Representation,
		Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"exact":        {Kind: "uint64", Uint: "18446744073709551615"},
			"negativeZero": {Kind: "double", Double: math.Copysign(0, -1)},
		}},
	}
	return changeFixture{wrapper: ServiceWrapper{Ctrl: ctrl}, ctx: ctx, input: input, view: view, stream: stream, events: events, ctrl: ctrl, p: provider}
}

func changeWindowContext() context.Context {
	ctx := context.WithValue(context.Background(), application.WindowKey, &application.WebviewWindow{})
	return invocation.NewScope(invocation.TrustedUI).Context(ctx)
}

func (f changeFixture) reserve(t *testing.T) {
	t.Helper()
	require.NoError(t, f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Reserve: f.input.ReviewID})))
}

func (f changeFixture) prepare(t *testing.T) *preparedResourceChange {
	t.Helper()
	f.reserve(t)
	var decoded resourceChangeReviewRequest
	require.NoError(t, transportjson.Decode(reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input}), &decoded))
	out, err := f.ctrl.prepareResourceChange(f.ctx, decoded.Prepare)
	require.NoError(t, err)
	return out
}

func (f changeFixture) confirm(ctx context.Context, prepared *preparedResourceChange) error {
	return publicResourceChangeError(f.ctrl.confirmResourceChange(ctx, prepared.review))
}

func reviewJSON(t *testing.T, r resourceChangeReviewRequest) string {
	t.Helper()
	encoded, err := json.Marshal(r)
	require.NoError(t, err)
	return string(encoded)
}

func requireChangeError(t *testing.T, code string, err error) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, code, problem.Code)
}

func TestResourceChangeConfirmsOnlyOriginalInputOnce(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	var preview, commit resourcev2.ApplyRequest
	f.p.apply = func(ctx context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		call, ok := invocation.FromContext(ctx)
		require.True(t, ok)
		require.Equal(t, resourceApplyOperation, call.Operation())
		target := call.Target()
		require.Equal(t, "apply", target.Action)
		require.Equal(t, "selected", target.Object)
		require.Contains(t, target.Scope["query-scope"], "test-namespace")
		if req.Mode == resourcev2.ApplyPreview {
			preview = req
		} else {
			commit = req
			// Acknowledgement can follow the source update produced by the write itself.
			record := changeResult(req).Record
			sourceSend(f.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
				Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)},
			}}}})
			waitSourceView(t, f.events, f.view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "changes" })
		}
		return changeResult(req), nil
	}
	out := f.prepare(t)
	require.Equal(t, "selected", out.before.Map["name"].String)
	require.Equal(t, "predicted", out.preview.Map["name"].String)
	requireChangeError(t, "UNAVAILABLE", f.confirm(changeWindowContext(), out))
	requireChangeError(t, "UNAVAILABLE", f.confirm(testInvocationContext(), out))
	require.Zero(t, f.p.commits.Load())

	f.input.Input.Map["exact"] = resourcev2.Value{Kind: "uint64", Uint: "5"}
	require.NoError(t, f.confirm(f.ctx, out))
	requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))
	require.EqualValues(t, 1, f.p.commits.Load())
	require.Equal(t, "18446744073709551615", commit.Input.Map["exact"].Uint)
	require.True(t, math.Signbit(commit.Input.Map["negativeZero"].Double))
	require.Empty(t, preview.IntentDigest)
	require.Equal(t, changeDigest, commit.IntentDigest)
	preview.Mode, preview.IntentDigest = resourcev2.ApplyCommit, changeDigest
	require.Equal(t, preview, commit)
}

func TestResourceChangeBindingNeedsTrustedNativeConsent(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	f.reserve(t)
	requireChangeError(t, "INVALID_REQUEST", f.wrapper.ReviewResourceChange(f.ctx, `{"approve":true}`))
	var asked int
	f.ctrl.resourceChangePrompt = func(_ context.Context, prepared *preparedResourceChange, _ func() error) error {
		asked++
		require.Equal(t, "selected", prepared.review.plan.request.Reference.Address.ID)
		require.Equal(t, "predicted", prepared.preview.Map["name"].String)
		return context.Canceled
	}
	prepare := reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})
	requireChangeError(t, "REVIEW_CANCELLED", f.wrapper.ReviewResourceChange(f.ctx, prepare))
	require.Equal(t, 1, asked)
	require.Zero(t, f.p.commits.Load())

	f.input.ReviewID = uuid.NewString()
	f.reserve(t)
	require.NoError(t, f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Discard: f.input.ReviewID})))
	requireChangeError(t, "REVIEW_CANCELLED", f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})))
	require.Equal(t, 1, asked, "a late prepare must not reopen cancelled consent")
	require.EqualValues(t, 1, f.p.previews.Load(), "a discarded reservation must not dry-run")
	require.Zero(t, f.p.commits.Load())
}

func TestResourceChangeRetiresReservationWhenPrepareRejects(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	f.reserve(t)
	invalid := f.input
	invalid.Root.ViewGeneration += "1"
	requireChangeError(t, "UNAVAILABLE", f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &invalid})))
	requireChangeError(t, "REVIEW_CANCELLED", f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})))
	require.Zero(t, f.p.previews.Load())
}

func TestResourceChangeWithdrawalWinsQueuedAssent(t *testing.T) {
	for _, withdrawal := range []string{"close", "discard"} {
		t.Run(withdrawal, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			f.ctrl.resourceChangePrompt = func(ctx context.Context, prepared *preparedResourceChange, confirm func() error) error {
				answer := make(chan bool, 1)
				answer <- true
				review := prepared.review
				if withdrawal == "discard" {
					require.NoError(t, f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Discard: f.input.ReviewID})))
				} else {
					f.ctrl.changes.finish(review.owner, review)
				}
				if err := waitResourceReviewAssent(ctx, review, answer); err != nil {
					return err
				}
				return confirm()
			}
			f.reserve(t)
			requireChangeError(t, "REVIEW_CANCELLED", f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})))
			require.Zero(t, f.p.commits.Load())
		})
	}
}

func TestResourceChangeReviewShowsRetainedListAndEscapesMarkup(t *testing.T) {
	const hostile = `<img src=x onerror=alert(1)>`
	container := func(name string) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"name": {Kind: "string", String: name},
		}}
	}
	manifest := func(containers ...resourcev2.Value) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"spec": {Kind: "map", Map: map[string]resourcev2.Value{
				"containers": {Kind: "list", List: containers},
			}},
		}}
	}
	saved := manifest(container("app"), container(hostile))
	draft := manifest(container("app"))
	page, err := buildResourceReviewPage(context.Background(), reviewPageFixture(saved, draft, saved))
	require.NoError(t, err)
	require.Empty(t, page.Changes)
	require.Len(t, page.DraftDifferences, 1)
	require.Equal(t, `"/spec/containers"`, page.DraftDifferences[0].Path)
	require.NotContains(t, page.DraftDifferences[0].Before, "onerror")
	require.Contains(t, page.DraftDifferences[0].After, "onerror")
	html, err := renderResourceReviewPage(&page)
	require.NoError(t, err)
	require.NotContains(t, html, hostile)
	require.Contains(t, html, "onerror=alert(1)")
}

func reviewPageFixture(before, draft, preview resourcev2.Value) *preparedResourceChange {
	return &preparedResourceChange{
		review: &resourceChangeReview{
			lifetime: context.Background(),
			plan:     &resourceChangePlan{request: resourcev2.ApplyRequest{Input: draft}},
		},
		before: before, preview: preview,
	}
}

func TestResourceChangeReviewShowsExactWideDoubles(t *testing.T) {
	draft := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"positive": {Kind: "double", Double: 1 << 60},
		"negative": {Kind: "double", Double: -(1 << 60)},
	}}
	predicted := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"positive": {Kind: "int64", Int: "1152921504606846976"},
		"negative": {Kind: "int64", Int: "-1152921504606846976"},
	}}
	page, err := buildResourceReviewPage(context.Background(), reviewPageFixture(predicted, draft, predicted))
	require.NoError(t, err)
	require.Contains(t, page.Draft, `"positive": 1152921504606846976.0`)
	require.Contains(t, page.Draft, `"negative": -1152921504606846976.0`)
	require.Equal(t, []resourceReviewDifference{
		{Path: `"/negative"`, Before: "-1152921504606846976.0", After: "-1152921504606846976"},
		{Path: `"/positive"`, Before: "1152921504606846976.0", After: "1152921504606846976"},
	}, page.DraftDifferences)
}

func TestResourceChangeReviewDistinguishesWhitespaceInPointers(t *testing.T) {
	manifest := func(keys []string, value string) resourcev2.Value {
		fields := make(map[string]resourcev2.Value, len(keys))
		for _, key := range keys {
			fields[key] = resourcev2.Value{Kind: "string", String: value}
		}
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"branch/~": {Kind: "map", Map: fields},
		}}
	}
	keys := []string{"a b", "a  b", "a\tb", `a\tb`}
	saved := manifest(keys, "saved")
	draft := manifest(keys[:1], "requested")
	predicted := manifest(keys, "predicted")
	page, err := buildResourceReviewPage(context.Background(), reviewPageFixture(saved, draft, predicted))
	require.NoError(t, err)
	pointers := []string{`"/branch~1~0/a b"`, `"/branch~1~0/a  b"`, `"/branch~1~0/a\tb"`, `"/branch~1~0/a\\tb"`}
	rendered := make([]string, 0, len(page.Changes))
	for _, change := range page.Changes {
		rendered = append(rendered, change.Path)
	}
	require.ElementsMatch(t, pointers, rendered)
	require.ElementsMatch(t, pointers[1:], page.Retained)
	content, err := renderResourceReviewPage(&page)
	require.NoError(t, err)
	for _, pointer := range pointers {
		require.Contains(t, content, html.EscapeString(pointer))
	}
}

type reviewTraversalCancellation struct {
	context.Context
	cancel    context.CancelFunc
	remaining int
}

func (c *reviewTraversalCancellation) Err() error {
	c.remaining--
	if c.remaining == 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestResourceChangeReviewAbandonsTraversalOnSourceWithdrawal(t *testing.T) {
	body := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"items": {Kind: "list", List: []resourcev2.Value{{Kind: "string", String: "item"}}},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prepared := reviewPageFixture(body, body, body)
	prepared.review.lifetime = &reviewTraversalCancellation{Context: ctx, cancel: cancel, remaining: 5}
	_, err := buildResourceReviewPage(context.Background(), prepared)
	require.ErrorIs(t, err, context.Canceled)
}

func BenchmarkResourceChangeReviewPaths(b *testing.B) {
	for _, size := range []int{8, 4096} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			fields := make(map[string]resourcev2.Value, 384)
			for i := range 384 {
				fields[strconv.Itoa(i)] = resourcev2.Value{Kind: "string", String: "unchanged"}
			}
			body := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
				strings.Repeat("x", size): {Kind: "map", Map: fields},
			}}
			prepared := reviewPageFixture(body, body, body)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := buildResourceReviewPage(context.Background(), prepared); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestResourceChangeRechecksAfterNativeAssent(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	f.ctrl.resourceChangePrompt = func(_ context.Context, _ *preparedResourceChange, confirm func() error) error {
		f.p.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			record := changeGet(req)
			revision := "changed-during-question"
			record.SourceRevision = &revision
			return record, nil
		}
		return confirm()
	}
	f.reserve(t)
	requireChangeError(t, "CONFLICT", f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})))
	require.Zero(t, f.p.commits.Load())
}

func TestResourceChangeRejectsWrongOrUnreadableEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		edit func(*changeFixture)
	}{
		{"forged receipt", "UNAVAILABLE", func(f *changeFixture) { f.input.Root.ViewGeneration += "1" }},
		{"different window", "UNAVAILABLE", func(f *changeFixture) { f.ctx = changeWindowContext() }},
		{"older revision", "CONFLICT", func(f *changeFixture) { f.input.ExpectedRevision += "-old" }},
		{"different representation", "CONFLICT", func(f *changeFixture) { f.input.Representation.Revision += "-old" }},
		{"unsupported provider", "UNSUPPORTED", func(f *changeFixture) { f.p.negotiated = false }},
		{"partially readable Get", "UNAVAILABLE", func(f *changeFixture) {
			f.p.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				record := changeGet(req)
				record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/data"}, Reason: "Redacted."}
				return record, nil
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			tc.edit(&f)
			f.reserve(t)
			err := f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input}))
			requireChangeError(t, tc.code, err)
			require.Zero(t, f.p.previews.Load())
			require.Zero(t, f.p.commits.Load())
		})
	}

	f := newChangeFixture(t, "k8s:/secrets", nil)
	f.input.Input.Map["data"] = resourcev2.Value{Kind: "string", String: "a2VlcC1zZWNyZXQ="}
	f.reserve(t)
	err := f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input}))
	requireChangeError(t, "UNAVAILABLE", err)
	require.Zero(t, f.p.previews.Load())
}

func TestResourceChangeRequiresFreshRightsAndRevision(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		edit func(*changeFixture)
	}{
		{"write withdrawn", "FORBIDDEN", func(f *changeFixture) {
			f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
				if op == resourceApplyOperation && target.Scope["query-scope"] != "" {
					return errors.New("denied scoped write")
				}
				return nil
			}))
		}},
		{"read withdrawn", "FORBIDDEN", func(f *changeFixture) {
			f.p.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", "read denied")
			}
		}},
		{"new revision not seen by source", "CONFLICT", func(f *changeFixture) {
			f.p.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				row := changeGet(req)
				revision := "newer"
				row.SourceRevision = &revision
				return row, nil
			}
		}},
		{"catalog changed", "RESET_REQUIRED", func(f *changeFixture) {
			catalog := f.p.CatalogFunc
			f.p.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				out, err := catalog(ctx, req)
				out.Revision = "new-catalog"
				return out, err
			}
		}},
		{"source generation retired", "RESET_REQUIRED", func(f *changeFixture) {
			f.ctrl.pluginsMu.Lock()
			generation := f.ctrl.plugins["p1"]
			generation.sourceEpoch = map[string]uint64{"conn-1": 1}
			f.ctrl.pluginsMu.Unlock()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			out := f.prepare(t)
			tc.edit(&f)
			requireChangeError(t, tc.code, f.confirm(f.ctx, out))
			requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))
			require.Zero(t, f.p.commits.Load())
		})
	}
}

func TestResourceChangeRequiresScopeQualifiedCapability(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", func(provider *changeFixtureProvider) {
		catalog := provider.CatalogFunc
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := catalog(ctx, req)
			capabilities := out.Types[0].Capabilities
			other := []string{"other-namespace"}
			capabilities[len(capabilities)-1].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &other}}
			return out, err
		}
	})
	f.reserve(t)
	err := f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input}))
	requireChangeError(t, "UNSUPPORTED", err)
	require.Zero(t, f.p.previews.Load())
}

func TestResourceChangeCancelsSupersededAndExpiredReviews(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	now := time.Unix(100, 0)
	f.ctrl.changes.now = func() time.Time { return now }
	old := f.prepare(t)
	oldID := f.input.ReviewID
	f.input.ReviewID = uuid.NewString()
	out := f.prepare(t)
	err := f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Discard: oldID}))
	require.NoError(t, err)
	requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, old))
	foreign := changeWindowContext()
	discard := reviewJSON(t, resourceChangeReviewRequest{Discard: f.input.ReviewID})
	require.NoError(t, f.wrapper.ReviewResourceChange(foreign, discard))
	require.NoError(t, f.confirm(f.ctx, out))

	f.input.ReviewID = uuid.NewString()
	out = f.prepare(t)
	require.NoError(t, f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Discard: f.input.ReviewID})))
	requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))

	f.input.ReviewID = uuid.NewString()
	out = f.prepare(t)
	require.Equal(t, now.Add(2*time.Minute), out.review.expires)
	// The approval can expire during the final independently authorized Get.
	f.p.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		now = now.Add(2 * time.Minute)
		return changeGet(req), nil
	}
	requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))
	require.EqualValues(t, 1, f.p.commits.Load())
}

func TestResourceChangeDiscardsPreviewOnReadLossAndRedactsErrors(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	const private = "draft-credentials-deliberately-omitted"
	f.p.apply = func(context.Context, resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		return resourcev2.ApplyResult{}, resourcev2.NewError("CONFLICT", private)
	}
	encoded := reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})
	f.reserve(t)
	err := f.wrapper.ReviewResourceChange(f.ctx, encoded)
	requireChangeError(t, "CONFLICT", err)
	require.NotContains(t, err.Error(), private)

	f.p.apply = func(_ context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		f.p.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", private)
		}
		result := changeResult(req)
		result.Record.Body.Map["value"] = resourcev2.Value{Kind: "string", String: private}
		return result, nil
	}
	f.reserve(t)
	err = f.wrapper.ReviewResourceChange(f.ctx, encoded)
	requireChangeError(t, "FORBIDDEN", err)
	require.NotContains(t, err.Error(), private)
	require.Zero(t, f.p.commits.Load())
}

func TestResourceChangeCancelsPendingPreviewAndPreflight(t *testing.T) {
	t.Run("discard interrupts dry run", func(t *testing.T) {
		f := newChangeFixture(t, "native::Pod", nil)
		entered := make(chan struct{})
		f.p.apply = func(ctx context.Context, _ resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
			close(entered)
			<-ctx.Done()
			return resourcev2.ApplyResult{}, ctx.Err()
		}
		ctx, cancel := context.WithCancel(f.ctx)
		defer cancel()
		encoded := reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input})
		f.reserve(t)
		done := make(chan error, 1)
		go func() {
			done <- f.wrapper.ReviewResourceChange(ctx, encoded)
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("preview failed before dry run: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("dry run did not start")
		}
		require.NoError(t, f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Discard: f.input.ReviewID})))
		select {
		case err := <-done:
			requireChangeError(t, "REVIEW_CANCELLED", err)
		case <-time.After(5 * time.Second):
			t.Fatal("discard did not cancel dry run")
		}
		require.Zero(t, f.p.commits.Load())
	})

	t.Run("member retirement interrupts final Get", func(t *testing.T) {
		f := newChangeFixture(t, "native::Pod", nil)
		out := f.prepare(t)
		entered := make(chan struct{})
		f.p.GetFunc = func(ctx context.Context, _ resourcev2.GetRequest) (resourcev2.Record, error) {
			close(entered)
			<-ctx.Done()
			return resourcev2.Record{}, ctx.Err()
		}
		ctx, cancel := context.WithCancel(f.ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- f.confirm(ctx, out) }()
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("confirmation failed before final Get: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("final Get did not start")
		}
		sourceSend(f.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeRemove, Reference: &f.input.Root.Reference,
		}}}})
		select {
		case err := <-done:
			requireChangeError(t, "REVIEW_CANCELLED", err)
		case <-time.After(5 * time.Second):
			t.Fatal("source retirement did not cancel final Get")
		}
		require.Zero(t, f.p.commits.Load())
	})
}

func TestResourceChangeConcurrentLostAcknowledgementDoesNotReplay(t *testing.T) {
	f := newChangeFixture(t, "native::Pod", nil)
	entered, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	f.p.apply = func(ctx context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
		if req.Mode == resourcev2.ApplyPreview {
			return changeResult(req), nil
		}
		close(entered)
		select {
		case <-release:
			return resourcev2.ApplyResult{}, errors.New("transport lost after dispatch: do not display this text")
		case <-ctx.Done():
			return resourcev2.ApplyResult{}, ctx.Err()
		}
	}
	out := f.prepare(t)
	finished := make(chan error, 1)
	go func() { finished <- f.confirm(ctx, out) }()
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("confirmation failed before dispatch: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("confirmation did not dispatch")
	}
	requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))
	require.EqualValues(t, 1, f.p.commits.Load())
	// Removing this window's review after dispatch must not re-arm the consumed ticket.
	require.NoError(t, f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Discard: f.input.ReviewID})))
	close(release)
	select {
	case err := <-finished:
		requireChangeError(t, "OUTCOME_UNKNOWN", err)
		require.NotContains(t, err.Error(), "transport lost")
	case <-time.After(5 * time.Second):
		t.Fatal("confirmation did not report its ambiguous outcome")
	}
	requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))
	require.EqualValues(t, 1, f.p.commits.Load())
}

func TestResourceChangeUnknownOnBadAcknowledgementOrGeneration(t *testing.T) {
	for _, fault := range []string{"missing preview digest", "bad acknowledgement", "generation retired after dispatch"} {
		t.Run(fault, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			f.p.apply = func(_ context.Context, req resourcev2.ApplyRequest) (resourcev2.ApplyResult, error) {
				result := changeResult(req)
				if req.Mode == resourcev2.ApplyPreview && fault == "missing preview digest" {
					result.IntentDigest = ""
				}
				if req.Mode == resourcev2.ApplyCommit {
					switch fault {
					case "bad acknowledgement":
						result.Record.SourceRevision = nil
					case "generation retired after dispatch":
						f.ctrl.pluginsMu.Lock()
						f.ctrl.plugins["p1"].cancel()
						f.ctrl.pluginsMu.Unlock()
					}
				}
				return result, nil
			}
			if fault == "missing preview digest" {
				f.reserve(t)
				err := f.wrapper.ReviewResourceChange(f.ctx, reviewJSON(t, resourceChangeReviewRequest{Prepare: &f.input}))
				requireChangeError(t, "INTERNAL", err)
				return
			}
			out := f.prepare(t)
			err := f.confirm(f.ctx, out)
			requireChangeError(t, "OUTCOME_UNKNOWN", err)
			require.ErrorContains(t, err, "Refresh the resource")
			requireChangeError(t, "UNAVAILABLE", f.confirm(f.ctx, out))
			require.EqualValues(t, 1, f.p.commits.Load())
		})
	}
}
