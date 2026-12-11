package resource

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/query"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

const (
	finiteFixturePlugin = "finite-host-fixture"
	finiteFixtureType   = "fixture/object"
	finiteFixtureSchema = `{"type":"object","properties":{"score":{"type":"integer","format":"int64"},"enabled":{"type":"boolean"},"label":{"type":["string","null"]},"outside":{"type":"string"}},"required":["score","enabled","outside"],"additionalProperties":false}`
	finiteFixtureSecret = "unprojected-body-marker"
)

type finiteFixtureProvider struct {
	*resourcev2.Controller[struct{}]
	schema        string
	beforeResolve func()
}

func (p finiteFixtureProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := p.Controller.Features(ctx)
	features.Traits = append(features.Traits, resourcev2.FeatureSchemaResolver)
	return features, err
}

func (p finiteFixtureProvider) ResolveSchema(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
	if p.beforeResolve != nil {
		p.beforeResolve()
	}
	return resourcev2.SchemaBinding{
		State: "available", Revision: new("schema-fixture-1"), Dialect: resourcev2.DialectJSONSchema202012,
		Document: json.RawMessage(p.schema),
	}, nil
}

type finiteFixtureHooks struct {
	beforeResolve       func()
	beforeSourceCatalog func(context.Context) error
	editCatalog         func(resourcev2.Catalog) resourcev2.Catalog
	get                 func(context.Context, *struct{}, resourcev2.GetRequest) (resourcev2.Record, error)
	source              func(context.Context, *struct{}, resourcev2.SourceRequest, resourcev2.SourceEmitter) error
	beforeClose         func()
}

type finiteFixtureClient struct {
	*resourceplugin.Client
	opens               *atomic.Int32
	beforeSourceCatalog func(context.Context) error
	beforeClose         func()
}

func (c finiteFixtureClient) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	if _, producer := ctx.Value(sourceBindingKey{}).(sourceBinding); producer && c.beforeSourceCatalog != nil {
		if err := c.beforeSourceCatalog(ctx); err != nil {
			return resourcev2.Catalog{}, err
		}
	}
	return c.Client.Catalog(ctx, request)
}

func (c finiteFixtureClient) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	c.opens.Add(1)
	stream, err := c.Client.OpenSourceStream(ctx, request)
	if err != nil {
		return nil, err
	}
	if c.beforeClose == nil {
		return stream, nil
	}
	return finiteFixtureSlowCloseStream{SourceStream: stream, beforeClose: c.beforeClose}, nil
}

type finiteFixtureSlowCloseStream struct {
	resourcev2.SourceStream
	beforeClose func()
}

func (s finiteFixtureSlowCloseStream) Close() {
	s.beforeClose()
	s.SourceStream.Close()
}

type finiteQueryFixture struct {
	ctrl    *controller
	wrapper ServiceWrapper
	ctx     context.Context
	spec    query.QuerySpec
	pages   *atomic.Int32
	opens   *atomic.Int32
	events  *recordingEmitter
}

// The real SDK controller paginates and serves the native gRPC source. The
// fixture supplies only the provider's catalog, schema and enumeration callback.
func newFiniteQueryFixture(t *testing.T, schema string, modify func(context.Context, int, *resourcev2.SourcePage) error, hooks ...finiteFixtureHooks) finiteQueryFixture {
	t.Helper()
	var hook finiteFixtureHooks
	if len(hooks) != 0 {
		hook = hooks[0]
	}
	catalog := canonicalTestCatalog("finite-provider", finiteFixtureType)
	catalog.Types[0].Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationEnumerate}}
	if hook.get != nil {
		catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationGet})
	}
	calls := new(atomic.Int32)
	provider, err := resourcev2.NewController(resourcev2.Config[struct{}]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if hook.editCatalog != nil {
				return hook.editCatalog(catalog), nil
			}
			return catalog, nil
		},
		Registrations: []resourcev2.Registration[struct{}]{{
			Type: finiteFixtureType,
			Get:  hook.get,
			Enumerate: func(ctx context.Context, _ *struct{}, r resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				calls.Add(1)
				makeRow := func(id, score string, enabled bool) resourcev2.Record {
					row := canonicalTestRecord(r.Target.Provider, r.Target.Authority, r.Target.Type, id)
					row.Representation.ID = r.Target.Representation
					row.Body.Map = map[string]resourcev2.Value{
						"score": {Kind: "int64", Int: score}, "enabled": {Kind: "bool", Bool: enabled},
						"outside": {Kind: "string", String: finiteFixtureSecret},
					}
					return row
				}
				page := resourcev2.SourcePage{
					Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete"},
					Consistency: resourcev2.ConsistencyPointInTime, SourceRevision: new("native-population-revision"),
				}
				n := 1
				switch {
				case r.Cursor == nil:
					page.Records = []resourcev2.Record{makeRow("first-page", "9007199254740992", true)}
					page.NextCursor = new("native-second-page")
				case *r.Cursor == "native-second-page":
					n = 2
					page.Records = []resourcev2.Record{makeRow("z-last", "9007199254740993", true), makeRow("a-first", "9007199254740993", true)}
					page.Records[0].Body.Map["label"] = resourcev2.Value{Kind: "null"}
					page.NextCursor = new("native-third-page")
				case *r.Cursor == "native-third-page":
					n = 3
					page.Records = []resourcev2.Record{makeRow("third-nonmatch", "5", false)}
				default:
					return resourcev2.SourcePage{}, resourcev2.NewError("INVALID_REQUEST", "Unexpected native cursor.")
				}
				if modify != nil {
					if err := modify(ctx, n, &page); err != nil {
						return resourcev2.SourcePage{}, err
					}
				}
				return page, nil
			},
			Source: hook.source,
		}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	ctrl, events := newTestControllerWithEmitter(t)
	client := setupGRPCProvider(t, finiteFixtureProvider{Controller: provider, schema: schema, beforeResolve: hook.beforeResolve})
	opens := new(atomic.Int32)
	transport := finiteFixtureClient{Client: client, opens: opens, beforeSourceCatalog: hook.beforeSourceCatalog, beforeClose: hook.beforeClose}
	registerMockPlugin(ctrl, finiteFixturePlugin, transport)
	wrapper := ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewWindowRealm(ctrl.RetireSourceOwner)}
	ctx := context.WithValue(context.Background(), application.WindowKey, &graphPageWindow{id: 1})
	route := resourcev2.AccessRoute{Connection: "fixture-route"}
	representation := catalog.Types[0].Representations[0]
	resolved, err := wrapper.ResolveTarget(ctx, finiteFixturePlugin, ResolveTargetRequest{
		Route: route, Type: finiteFixtureType, Representation: representation.ID,
	})
	require.NoError(t, err)
	score := query.DocumentFieldPath{{Kind: "member", Name: new("score")}}
	return finiteQueryFixture{ctrl: ctrl, wrapper: wrapper, ctx: ctx, pages: calls, opens: opens, events: events, spec: query.QuerySpec{
		Version: "omniview.query.v1",
		Targets: []query.Target{{
			TargetID: resolved.TargetID, Provider: resolved.Target.Provider, Authority: resolved.Target.Authority,
			Type: resolved.Target.Type, AccessRoute: route, Scope: resolved.Target.Scope,
			Representation: query.RepresentationSelector{ID: representation.ID, Revision: representation.Revision},
		}},
		Predicate:    query.Predicate{Language: "cel", Profile: "omniview.resource-predicate.v1", Source: "resource.enabled == wanted"},
		Declarations: map[string]query.BindingType{"wanted": {Kind: "bool"}},
		Bindings:     map[string]resourcev2.Value{"wanted": {Kind: "bool", Bool: true}},
		Projection:   []query.Projection{{ID: "score", Path: score}, {ID: "label", Path: query.DocumentFieldPath{{Kind: "member", Name: new("label")}}}},
		Order:        []query.OrderTerm{{Path: score, Direction: "desc", Missing: "last", Null: "last"}},
		Delivery:     query.Delivery{Mode: "once", PageSize: 2},
	}}
}

func (f finiteQueryFixture) encode(t *testing.T) string {
	t.Helper()
	encoded, err := json.Marshal(f.spec)
	require.NoError(t, err)
	return string(encoded)
}

func (f finiteQueryFixture) call(t *testing.T) (FiniteQueryResult, error) {
	t.Helper()
	return f.wrapper.QueryOnce(f.ctx, finiteFixturePlugin, f.encode(t))
}

func (f finiteQueryFixture) sourceRequest(retainOnly bool) HostSourceViewRequest {
	selection := f.spec.Targets[0]
	return HostSourceViewRequest{
		TargetID: selection.TargetID, Updates: "none", RetainOnly: retainOnly,
		Target: resourcev2.ReadTarget{Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
			Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID},
	}
}

func (f finiteQueryFixture) retain(t *testing.T) HostSourceViewOpened {
	t.Helper()
	opened, err := f.wrapper.OpenSourceView(f.ctx, finiteFixturePlugin, f.sourceRequest(true))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, f.wrapper.CloseSourceView(f.ctx, finiteFixturePlugin, opened.ViewID))
	})
	return opened
}

func (f finiteQueryFixture) retainedSession(t *testing.T, id string) *sourceSession {
	t.Helper()
	interest := f.ctrl.retainedSource(f.wrapper.realmContext(f.ctx), finiteFixturePlugin, id)
	require.NotNil(t, interest)
	return interest.session
}

func facetFixtureSchema() string {
	return strings.Replace(finiteFixtureSchema, `"label":{"type":["string","null"]}`, `"label":{"type":["string","null"],"x-omniview-facet-values":["Running","Pending","Unknown"]}`, 1)
}

func TestQueryOnceRetainedFacetWindowAcrossNativePages(t *testing.T) {
	var refresh, revoked atomic.Bool
	running := resourcev2.Value{Kind: "string", String: "Running"}
	pending := resourcev2.Value{Kind: "string", String: "Pending"}
	unknown := resourcev2.Value{Kind: "string", String: "Unknown"}
	const future = "unlisted-provider-value"
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), func(_ context.Context, page int, p *resourcev2.SourcePage) error {
		switch page {
		case 1:
			p.Records[0].Body.Map["label"] = running
			if refresh.Load() {
				p.Records[0].Body.Map["label"] = unknown
			}
		case 2:
			p.Records[0].Body.Map["label"] = running
			p.Records[1].Body.Map["label"] = pending
		case 3:
			p.Records[0].Body.Map["label"] = pending
			for _, name := range []string{"missing", "null", "unlisted", "text-excluded"} {
				row := p.Records[0]
				row.Reference.Address.ID = name
				row.Body.Map = maps.Clone(row.Body.Map)
				row.Body.Map["enabled"] = resourcev2.Value{Kind: "bool", Bool: true}
				switch name {
				case "missing":
					delete(row.Body.Map, "label")
				case "null":
					row.Body.Map["label"] = resourcev2.Value{Kind: "null"}
				case "unlisted":
					row.Body.Map["label"] = resourcev2.Value{Kind: "string", String: future}
				case "text-excluded":
					row.Body.Map["outside"] = resourcev2.Value{Kind: "string", String: "does not match"}
				}
				p.Records = append(p.Records, row)
			}
		}
		return nil
	})
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "resource.Enumerate" && revoked.Load() {
			return errors.New("read revoked")
		}
		return nil
	}))
	held := fixture.retain(t)
	require.Equal(t, resourcev2.SourceModeSnapshot, held.Mode)
	require.Empty(t, held.Topic)
	err := fixture.wrapper.SyncSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID)
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
	fixture.spec.SourceViewID = &held.ViewID
	fixture.spec.Delivery.PageSize = 1
	fixture.spec.Text = &query.TextConstraint{
		Term: "unprojected", Fields: []query.DocumentFieldPath{{{Kind: "member", Name: new("outside")}}},
		Match: "substring", Case: "sensitive", Combine: "any",
	}
	facet := &query.Facet{ID: "label", Path: fixture.spec.Projection[1].Path, Selected: []resourcev2.Value{}}
	fixture.spec.Facet = facet
	base, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, "6", *base.Count.Value)
	require.True(t, base.Truncated)
	require.Equal(t, &query.FiniteFacetResult{
		ID: "label", Buckets: []query.FiniteFacetBucket{
			{Value: running, Count: "2"}, {Value: pending, Count: "1"}, {Value: unknown, Count: "0"},
		},
		MissingCount: "1", NullCount: "1", OtherCount: "1",
	}, base.Facet)

	facet.Selected = []resourcev2.Value{running}
	filtered, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, "2", *filtered.Count.Value)
	require.True(t, filtered.Truncated)
	require.Len(t, filtered.Rows, 1)
	require.Equal(t, "z-last", filtered.Rows[0].Reference.Address.ID)
	require.Equal(t, base.Facet, filtered.Facet)
	search := NewObservedResourceSearch(fixture.ctrl, fixture.wrapper.Realm)
	matches, err := search.SearchObservedResources(fixture.ctx, "z-last", 1, ObservedResourceScope{ID: "z-last"})
	require.NoError(t, err)
	require.Empty(t, matches.Hits, "retained-only rows do not become palette evidence")
	require.Equal(t, base.Source, filtered.Source)
	wire, err := json.Marshal(filtered)
	require.NoError(t, err)
	require.NotContains(t, string(wire), future)
	require.NotContains(t, string(wire), finiteFixtureSecret)

	facet.Selected = append(facet.Selected, pending)
	union, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, "3", *union.Count.Value)
	require.Len(t, union.Rows, 1)
	require.Equal(t, "a-first", union.Rows[0].Reference.Address.ID)
	basePredicate := fixture.spec.Predicate
	fixture.spec.Facet = nil
	fixture.spec.Predicate.Source += ` && has(resource.label) && resource.label in ["Running", "Pending"]`
	equivalent, err := fixture.call(t)
	require.NoError(t, err)
	require.Nil(t, equivalent.Facet)
	require.Equal(t, union.Rows, equivalent.Rows)
	require.Equal(t, union.Count, equivalent.Count)
	require.Equal(t, filtered.Source, equivalent.Source)
	require.EqualValues(t, 3, fixture.pages.Load(), "faceting and toggles must not relist")
	require.EqualValues(t, 1, fixture.opens.Load())

	facet.Selected = facet.Selected[:1]
	fixture.spec.Predicate, fixture.spec.Facet = basePredicate, facet
	revoked.Store(true)
	denied, err := fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, denied)
	require.EqualValues(t, 3, fixture.pages.Load())
	require.Equal(t, "FORBIDDEN", requireAppError(t, fixture.wrapper.RefreshSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID)).Code)
	require.EqualValues(t, 1, fixture.opens.Load())
	revoked.Store(false)
	refresh.Store(true)
	require.NoError(t, fixture.wrapper.RefreshSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID))
	replacement, err := fixture.call(t)
	require.NoError(t, err)
	require.NotEqual(t, filtered.Source.Attempt, replacement.Source.Attempt)
	require.NotEqual(t, filtered.Source.Revision, replacement.Source.Revision)
	require.Equal(t, "1", *replacement.Count.Value)
	require.False(t, replacement.Truncated)
	require.Equal(t, "1", replacement.Facet.Buckets[0].Count)
	require.Equal(t, "1", replacement.Facet.Buckets[2].Count)
	require.EqualValues(t, 6, fixture.pages.Load())
	require.EqualValues(t, 2, fixture.opens.Load())

	require.NoError(t, fixture.wrapper.CloseSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID))
	require.Empty(t, fixture.events.EventsWithKey("resource/source-view/"), "retain-only views must never emit materialized row events")
	closed, err := fixture.call(t)
	require.Equal(t, "NOT_FOUND", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, closed)
	require.EqualValues(t, 6, fixture.pages.Load(), "closed holder must not fall back to a new acquisition")
	fresh := fixture.retain(t)
	fixture.spec.SourceViewID = &fresh.ViewID
	reopened, err := fixture.call(t)
	require.NoError(t, err)
	require.NotEqual(t, replacement.Source.Epoch, reopened.Source.Epoch)
	require.EqualValues(t, 9, fixture.pages.Load(), "last close must release the previous snapshot")
	require.EqualValues(t, 3, fixture.opens.Load())
}

func TestQueryOnceRetainedSourceRejectsOtherOwnerAndScope(t *testing.T) {
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil, finiteFixtureHooks{editCatalog: func(c resourcev2.Catalog) resourcev2.Catalog {
		c.Types[0].QueryDimensions = []resourcev2.Dimension{{Name: "region"}}
		c.Types[0].Capabilities[0].Scope = resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeAny}}
		return c
	}})
	held := fixture.retain(t)
	fixture.spec.SourceViewID = &held.ViewID
	_, err := fixture.call(t)
	require.NoError(t, err)
	otherWindow := context.WithValue(context.Background(), application.WindowKey, &graphPageWindow{id: 2})
	result, err := fixture.wrapper.QueryOnce(otherWindow, finiteFixturePlugin, fixture.encode(t))
	require.Equal(t, "NOT_FOUND", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)

	fixture.spec.Targets[0].Scope = resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeOneOf, Values: new([]string{"other"})}}
	result, err = fixture.call(t)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.EqualValues(t, 3, fixture.pages.Load(), "mismatched holder must not open a source")
	require.EqualValues(t, 1, fixture.opens.Load())
}

func TestQueryOnceRetainedSourceRetiresOnRouteInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		recovery bool
	}{{"stop", false}, {"binding recovery", true}} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil)
			held := fixture.retain(t)
			fixture.spec.SourceViewID = &held.ViewID
			_, err := fixture.call(t)
			require.NoError(t, err)

			ctrl := fixture.ctrl
			connection := fixture.spec.Targets[0].AccessRoute.Connection
			ctrl.pluginsMu.Lock()
			generation := ctrl.plugins[finiteFixturePlugin]
			if generation.sourceEpoch == nil {
				generation.sourceEpoch = make(map[string]uint64)
			}
			generation.sourceEpoch[connection]++
			epoch := generation.sourceEpoch[connection]
			ctrl.pluginsMu.Unlock()
			if tc.recovery {
				ctrl.sources.recoverBinding(finiteFixturePlugin, connection, generation, epoch)
			} else {
				ctrl.sources.invalidate(finiteFixturePlugin, connection)
			}

			require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(fixture.wrapper.RefreshSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID)))
			result, err := fixture.call(t)
			require.Equal(t, "NOT_FOUND", requireAppError(t, err).Code)
			require.Equal(t, FiniteQueryResult{}, result)
			ctrl.sources.mu.Lock()
			views, viewInterests, interests := len(ctrl.sources.views), len(ctrl.sources.viewInterests), len(ctrl.sources.interests)
			ctrl.sources.mu.Unlock()
			require.Zero(t, views)
			require.Zero(t, viewInterests)
			require.Zero(t, interests)
			require.EqualValues(t, 1, fixture.opens.Load())
		})
	}
}

func TestQueryOnceRetainedSourcePreservesProfileDenialWhileWaiting(t *testing.T) {
	enumerating := make(chan struct{})
	started := sync.OnceFunc(func() { close(enumerating) })
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), func(ctx context.Context, _ int, _ *resourcev2.SourcePage) error {
		started()
		<-ctx.Done()
		return ctx.Err()
	})
	held := fixture.retain(t)
	session := fixture.retainedSession(t, held.ViewID)
	waitSourceViewTransient(t, enumerating)
	fixture.spec.SourceViewID = &held.ViewID
	encoded := fixture.encode(t)
	type outcome struct {
		result FiniteQueryResult
		err    error
	}
	replied := make(chan outcome, 1)
	go func() {
		result, err := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, encoded)
		replied <- outcome{result: result, err: err}
	}()
	require.Eventually(t, func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		for interest := range session.readers {
			if interest.viewID == held.ViewID {
				return true
			}
		}
		return false
	}, time.Second, time.Millisecond, "the dependent QueryOnce must have joined the pending snapshot")

	ctrl := fixture.ctrl
	ctrl.pluginsMu.Lock()
	err := ctrl.invalidateSourceRoutesLocked(finiteFixturePlugin, []string{session.target.Route.Connection}, true)
	ctrl.pluginsMu.Unlock()
	require.NoError(t, err)
	select {
	case got := <-replied:
		require.Equal(t, "FORBIDDEN", requireAppError(t, got.err).Code)
		require.Equal(t, FiniteQueryResult{}, got.result)
	case <-time.After(2 * time.Second):
		t.Fatal("profile retirement did not unblock the retained query")
	}
	require.EqualValues(t, 1, fixture.opens.Load())
}

func TestRetainedSourceOpenRequiresEveryFiniteGrant(t *testing.T) {
	for _, denied := range []string{openSourceViewOperation, finiteQueryOperation, "resource.Enumerate", finiteSchemaOperation, "stale authority"} {
		t.Run(denied, func(t *testing.T) {
			fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil)
			fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
				if operation == denied {
					return errors.New("independent denial")
				}
				return nil
			}))
			request := fixture.sourceRequest(true)
			code := "FORBIDDEN"
			if denied == "stale authority" {
				request.Target.Authority = "stale"
				code = "RESET_REQUIRED"
			}
			opened, err := fixture.wrapper.OpenSourceView(fixture.ctx, finiteFixturePlugin, request)
			require.Equal(t, code, requireAppError(t, err).Code)
			require.Equal(t, HostSourceViewOpened{}, opened)
			require.Zero(t, fixture.opens.Load())
			fixture.ctrl.sources.mu.Lock()
			retained := len(fixture.ctrl.sources.interests)
			fixture.ctrl.sources.mu.Unlock()
			require.Zero(t, retained)
		})
	}
}

func TestRetainedSourceRechecksOpenGrantBeforeDispatch(t *testing.T) {
	atCatalog, resume := make(chan struct{}), make(chan struct{})
	entered := sync.OnceFunc(func() { close(atCatalog) })
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil, finiteFixtureHooks{
		beforeSourceCatalog: func(ctx context.Context) error {
			entered()
			select {
			case <-resume:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	var revoked atomic.Bool
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
		if op == openSourceViewOperation && revoked.Load() {
			return errors.New("source access revoked")
		}
		return nil
	}))
	held := fixture.retain(t) // The renderer RPC succeeds before revocation.
	waitSourceViewTransient(t, atCatalog)
	session := fixture.retainedSession(t, held.ViewID)
	session.mu.Lock()
	producerDone := session.done
	session.mu.Unlock()
	revoked.Store(true)
	release()
	waitSourceViewTransient(t, producerDone)

	// Restore authorization to inspect the producer's terminal outcome, not
	// a denial from QueryOnce's independent invocation grants.
	revoked.Store(false)
	fixture.spec.SourceViewID = &held.ViewID
	result, err := fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.Zero(t, fixture.opens.Load())
	require.Zero(t, fixture.pages.Load())
}

func TestRetainedSourceGrantDistinguishesRepresentations(t *testing.T) {
	raw := canonicalTestRepresentation()
	narrow := raw
	narrow.ID = "fixture-summary"
	var schemaReads, gets atomic.Int32
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), func(_ context.Context, page int, p *resourcev2.SourcePage) error {
		if page == 1 {
			p.Records[0].Body.Map["label"] = resourcev2.Value{Kind: "string", String: "Running"}
		}
		return nil
	}, finiteFixtureHooks{
		beforeResolve: func() { schemaReads.Add(1) },
		get: func(_ context.Context, _ *struct{}, req resourcev2.GetRequest) (resourcev2.Record, error) {
			gets.Add(1)
			a := req.Reference.Address
			row := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
			row.Representation.ID = req.Representation
			return row, nil
		},
		editCatalog: func(c resourcev2.Catalog) resourcev2.Catalog {
			c.Types[0].Representations = []resourcev2.Representation{raw, narrow}
			c.Types[0].DefaultRepresentation = raw.ID
			return c
		},
	})
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		switch operation {
		case finiteQueryOperation, finiteSchemaOperation, openSourceViewOperation, "resource.Get", "resource.Enumerate", "resource.NativeQuery", "resource.ResolveSchema":
			if target.Scope[representationScope] != narrow.ID {
				return errors.New("raw representation denied")
			}
			if operation == "resource.Get" && gets.Load() > 1 {
				return errors.New("narrow Get revoked during the provider call")
			}
		}
		return nil
	}))
	rawRequest := fixture.sourceRequest(false)
	fixture.spec.Targets[0].Representation.ID = narrow.ID
	held := fixture.retain(t)
	fixture.spec.SourceViewID = &held.ViewID
	fixture.spec.Facet = &query.Facet{ID: "label", Path: fixture.spec.Projection[1].Path,
		Selected: []resourcev2.Value{{Kind: "string", String: "Running"}},
	}
	result, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, "1", *result.Count.Value)
	require.Equal(t, "1", result.Facet.Buckets[0].Count)
	require.Len(t, result.Rows, 1)
	require.Equal(t, narrow.ID, result.Rows[0].Representation.ID)
	resolves := schemaReads.Load()
	require.Positive(t, resolves)

	_, err = fixture.wrapper.Enumerate(fixture.ctx, finiteFixturePlugin, HostEnumerateRequest{
		TargetID: rawRequest.TargetID, Request: resourcev2.EnumerateRequest{Target: rawRequest.Target},
	})
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	encodedNative, err := json.Marshal(HostNativeQueryRequest{
		TargetID: rawRequest.TargetID,
		Request: resourcev2.NativeQueryRequest{
			Target: rawRequest.Target, Language: "fixture.native.v1", Query: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}},
		},
	})
	require.NoError(t, err)
	_, err = fixture.wrapper.NativeQuery(fixture.ctx, finiteFixturePlugin, string(encodedNative))
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	fixture.spec.Targets[0].Representation.ID = raw.ID
	denied, err := fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, denied)

	schemaRequest := resourcev2.SchemaRequest{
		Route: rawRequest.Target.Route, Type: rawRequest.Target.Type,
		Target: resourcev2.SchemaTarget{Representation: &raw},
	}
	_, err = fixture.wrapper.ResolveSchema(fixture.ctx, finiteFixturePlugin, schemaRequest)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	_, err = fixture.wrapper.GetSchemaFields(fixture.ctx, finiteFixturePlugin, SchemaFieldsRequest{Request: schemaRequest})
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, resolves, schemaReads.Load())
	get := HostGetRequest{TargetID: rawRequest.TargetID, Request: resourcev2.GetRequest{
		Route: rawRequest.Target.Route, Reference: result.Rows[0].Reference, Representation: raw.ID,
	}}
	_, err = fixture.wrapper.Get(fixture.ctx, finiteFixturePlugin, get)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Zero(t, gets.Load())
	get.Request.Representation = narrow.ID
	row, err := fixture.wrapper.Get(fixture.ctx, finiteFixturePlugin, get)
	require.NoError(t, err)
	require.Equal(t, narrow.ID, row.Record.Representation.ID)
	require.EqualValues(t, 1, gets.Load())
	row, err = fixture.wrapper.Get(fixture.ctx, finiteFixturePlugin, get)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, HostRecord{}, row)
	require.EqualValues(t, 2, gets.Load())
	require.EqualValues(t, 3, fixture.pages.Load())
	require.EqualValues(t, 1, fixture.opens.Load())
}

func TestAlternateRepresentationViewsAndQueriesDoNotPublishAddressSidecars(t *testing.T) {
	raw := canonicalTestRepresentation()
	narrow := raw
	narrow.ID = "fixture-summary"
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), func(_ context.Context, _ int, page *resourcev2.SourcePage) error {
		for i := range page.Records {
			page.Records[i].Derived = &resourcev2.DerivedFacts{
				Facts: map[string]resourcev2.FactValue{"tier": resourcev2.StringFact("gold")},
			}
		}
		return nil
	}, finiteFixtureHooks{
		editCatalog: func(c resourcev2.Catalog) resourcev2.Catalog {
			c.Types[0].Representations = []resourcev2.Representation{raw, narrow}
			c.Types[0].DefaultRepresentation = raw.ID
			c.Types[0].Facts = []resourcev2.FactField{{Name: "tier", Kind: resourcev2.FactKindString}}
			return c
		},
	})
	engine := derived.NewEngine(derived.Options{})
	engine.Start()
	fixture.ctrl.SetDerived(engine)
	t.Cleanup(func() {
		fixture.ctrl.visualDemand.stop()
		engine.Stop()
	})
	fixture.spec.Targets[0].Representation.ID = narrow.ID
	result, err := fixture.call(t) // No facet or retained-view hint.
	require.NoError(t, err)
	require.Equal(t, "3", *result.Count.Value)
	require.Empty(t, fixture.events.EventsWithKey(EventSourceState))

	request := fixture.sourceRequest(false)
	view, err := fixture.wrapper.OpenSourceView(fixture.ctx, finiteFixturePlugin, request)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, fixture.wrapper.CloseSourceView(fixture.ctx, finiteFixturePlugin, view.ViewID))
	})
	require.NoError(t, fixture.wrapper.SyncSourceView(fixture.ctx, finiteFixturePlugin, view.ViewID))
	snapshot := waitSourceView(t, fixture.events, view.Topic, func(e HostSourceViewEvent) bool {
		return e.Kind == "snapshot" && len(e.Records) != 0
	})
	for _, row := range snapshot.Records {
		require.Equal(t, narrow.ID, row.Record.Representation.ID)
		require.Nil(t, row.Visuals)
		_, held := engine.Facts(row.AddressKey)
		require.False(t, held)
	}
	search := NewObservedResourceSearch(fixture.ctrl, fixture.wrapper.Realm)
	firstID := snapshot.Records[0].Record.Reference.Address.ID
	matches, err := search.SearchObservedResources(fixture.ctx, firstID, 1, ObservedResourceScope{ID: firstID})
	require.NoError(t, err)
	require.Empty(t, matches.Hits, "an alternate renderer does not publish palette evidence")
	states, err := fixture.wrapper.GetSourceStates(fixture.ctx, finiteFixturePlugin, request.Target.Route)
	require.NoError(t, err)
	require.Empty(t, states.Types)
	require.Empty(t, fixture.events.EventsWithKey(EventSourceState))
}

func TestAlternateCELRechecksGrantsBeforeProviderDispatch(t *testing.T) {
	for _, denied := range []string{"resource.Enumerate", finiteSchemaOperation} {
		t.Run(denied, func(t *testing.T) {
			testAlternateCELLateRevocation(t, denied)
		})
	}
}

func testAlternateCELLateRevocation(t *testing.T, denied string) {
	t.Helper()
	raw := canonicalTestRepresentation()
	narrow := raw
	narrow.ID = "fixture-summary"
	var schemaBound, armed, revoked atomic.Bool
	var catalogCalls atomic.Int32
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil, finiteFixtureHooks{
		beforeResolve: func() { schemaBound.Store(true) },
		editCatalog: func(c resourcev2.Catalog) resourcev2.Catalog {
			// Revoke during the producer's final catalog lookup, after prepare.
			if armed.Load() && catalogCalls.Add(1) == 2 {
				revoked.Store(true)
			}
			c.Types[0].Representations = []resourcev2.Representation{raw, narrow}
			c.Types[0].DefaultRepresentation = raw.ID
			return c
		},
	})
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
		if target.Scope[representationScope] != narrow.ID {
			return nil
		}
		if op == "resource.Enumerate" && schemaBound.Load() {
			armed.Store(true)
		}
		if op == denied && revoked.Load() {
			return errors.New("alternate source access revoked")
		}
		return nil
	}))
	fixture.spec.Targets[0].Representation.ID = narrow.ID
	result, err := fixture.call(t)
	require.True(t, revoked.Load(), "the test must revoke during the acquisition")
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.Zero(t, fixture.opens.Load())
	require.Zero(t, fixture.pages.Load())
}

func TestRetainedSourceOwnerCanCloseAfterGrantRevocation(t *testing.T) {
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil)
	var revoked atomic.Bool
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
		if revoked.Load() && op == openSourceViewOperation {
			return errors.New("source view grant revoked")
		}
		return nil
	}))
	held := fixture.retain(t)
	fixture.spec.SourceViewID = &held.ViewID
	_, err := fixture.call(t)
	require.NoError(t, err)

	otherWindow := context.WithValue(context.Background(), application.WindowKey, &graphPageWindow{id: 2})
	require.NoError(t, fixture.wrapper.CloseSourceView(otherWindow, finiteFixturePlugin, held.ViewID))
	_, err = fixture.call(t)
	require.NoError(t, err, "another window must not release the owner's demand")

	revoked.Store(true)
	result, err := fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	err = fixture.wrapper.RefreshSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.NoError(t, fixture.wrapper.CloseSourceView(fixture.ctx, finiteFixturePlugin, held.ViewID))
	sc := fixture.ctrl.sources
	sc.mu.Lock()
	interests, sessions := len(sc.interests), len(sc.sessions)
	sc.mu.Unlock()
	sc.readRouteMu.Lock()
	readRoutes := len(sc.readRoutes)
	sc.readRouteMu.Unlock()
	require.Zero(t, interests)
	require.Zero(t, sessions)
	require.Zero(t, readRoutes)
	require.EqualValues(t, 1, fixture.opens.Load())
	fixture.spec.SourceViewID = nil
	result, err = fixture.call(t)
	require.NoError(t, err, "standalone QueryOnce does not require OpenSourceView")
	require.Equal(t, "3", *result.Count.Value)
}

func TestRetainedQueryDoesNotMaskDeniedLiveSource(t *testing.T) {
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), nil, finiteFixtureHooks{
		editCatalog: func(c resourcev2.Catalog) resourcev2.Catalog {
			c.Types[0].Capabilities = append(c.Types[0].Capabilities, resourcev2.Capability{
				Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityBestEffort,
			})
			return c
		},
		source: func(context.Context, *struct{}, resourcev2.SourceRequest, resourcev2.SourceEmitter) error {
			return resourcev2.NewError("FORBIDDEN", "watch denied")
		},
	})
	request := fixture.sourceRequest(false)
	request.Updates = "ifSupported"
	watch, err := fixture.wrapper.OpenSourceView(fixture.ctx, finiteFixturePlugin, request)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, fixture.wrapper.CloseSourceView(fixture.ctx, finiteFixturePlugin, watch.ViewID))
	})
	require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, watch.Mode)
	require.NoError(t, fixture.wrapper.SyncSourceView(fixture.ctx, finiteFixturePlugin, watch.ViewID))
	waitSourceView(t, fixture.events, watch.Topic, func(e HostSourceViewEvent) bool {
		return e.Status != nil && e.Status.Error != nil && e.Status.Error.Code == "FORBIDDEN"
	})

	held := fixture.retain(t)
	fixture.spec.SourceViewID = &held.ViewID
	result, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, "3", *result.Count.Value)
	states, err := fixture.wrapper.GetSourceStates(fixture.ctx, finiteFixturePlugin, request.Target.Route)
	require.NoError(t, err)
	status := states.Types[finiteFixtureType]
	require.Equal(t, "failed", status.State)
	require.NotNil(t, status.Error)
	require.Equal(t, "FORBIDDEN", status.Error.Code)
	for _, event := range fixture.events.EventsWithKey(EventSourceState) {
		state, ok := event.Data[0].(HostSourceStateEvent)
		require.True(t, ok)
		require.NotEqual(t, sourceStateFinished, state.Status.State, "private query status must not reach the connection summary")
	}
}

func TestQueryOnceFacetRejectsUndeclaredOrSensitiveBuckets(t *testing.T) {
	for _, tc := range []struct {
		name, schema, selected, code string
	}{
		{"unapproved", finiteFixtureSchema, "", "UNSUPPORTED"},
		{"unknown selection", facetFixtureSchema(), "not-declared", "INVALID_REQUEST"},
		{"duplicate declaration", strings.Replace(facetFixtureSchema(), `"Running","Pending"`, `"Running","Running"`, 1), "", "INVALID_REQUEST"},
		{"sensitive parent", strings.Replace(facetFixtureSchema(), `"type":"object"`, `"type":"object","writeOnly":true`, 1), "", "FORBIDDEN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newFiniteQueryFixture(t, tc.schema, nil)
			facet := &query.Facet{ID: "label", Path: fixture.spec.Projection[1].Path, Selected: []resourcev2.Value{}}
			if tc.selected != "" {
				facet.Selected = append(facet.Selected, resourcev2.Value{Kind: "string", String: tc.selected})
			}
			fixture.spec.Facet = facet
			result, err := fixture.call(t)
			require.Equal(t, tc.code, requireAppError(t, err).Code)
			require.Equal(t, FiniteQueryResult{}, result)
			require.Zero(t, fixture.pages.Load())
		})
	}
}

func TestQueryOnceFacetRejectsMaskedAbsenceOutsideSelection(t *testing.T) {
	fixture := newFiniteQueryFixture(t, facetFixtureSchema(), func(_ context.Context, page int, p *resourcev2.SourcePage) error {
		if page == 3 {
			p.Records[0].Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/label"}, Reason: "Field masked."}
		}
		return nil
	})
	fixture.spec.Facet = &query.Facet{ID: "label", Path: fixture.spec.Projection[1].Path,
		Selected: []resourcev2.Value{{Kind: "string", String: "Running"}},
	}
	result, err := fixture.call(t)
	require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.EqualValues(t, 3, fixture.pages.Load())
}

func TestQueryOnceGlobalWindowAcrossNativePages(t *testing.T) {
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil)
	celResult, err := fixture.call(t)
	require.NoError(t, err)
	require.EqualValues(t, 3, fixture.pages.Load())
	require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("3")}, celResult.Count)
	require.True(t, celResult.Truncated)
	require.Equal(t, "complete", celResult.Source.Coverage)
	require.Equal(t, resourcev2.ConsistencyPointInTime, celResult.Source.Consistency)
	require.NotEmpty(t, celResult.Source.Attempt)
	require.Len(t, celResult.Rows, 2)
	require.Equal(t, "a-first", celResult.Rows[0].Reference.Address.ID)
	require.Equal(t, "z-last", celResult.Rows[1].Reference.Address.ID)
	require.Equal(t, resourcev2.Value{Kind: "int64", Int: "9007199254740993"}, *celResult.Rows[0].Values["score"].Value)
	require.Equal(t, "absent", celResult.Rows[0].Values["label"].State)
	require.Equal(t, "null", celResult.Rows[1].Values["label"].State)
	wire, err := json.Marshal(celResult)
	require.NoError(t, err)
	require.NotContains(t, string(wire), finiteFixtureSecret)
	require.NotContains(t, string(wire), "native-third-page")

	fixture.spec.Predicate = query.Predicate{Language: "builder", Version: "omniview.builder.v1", Document: json.RawMessage(`{"version":"omniview.builder.v1","root":{"kind":"value","path":{"root":"resource","segments":[{"kind":"member","name":"enabled"}]},"op":"equal","operand":{"kind":"parameter","name":"wanted"}}}`)}
	builderResult, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, celResult.Rows, builderResult.Rows)
	require.Equal(t, celResult.Count, builderResult.Count)
	require.Equal(t, celResult.Truncated, builderResult.Truncated)
}

func TestQueryOnceRefusesIncompleteOrInvalidSource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   string
		mutate func(*resourcev2.SourcePage) error
	}{
		{"late invalid nonmatch", "INVALID_REQUEST", func(p *resourcev2.SourcePage) error {
			p.Records[0].Body.Map["score"] = resourcev2.Value{Kind: "string", String: finiteFixtureSecret}
			return nil
		}},
		{"late unavailable body", "UNSUPPORTED", func(p *resourcev2.SourcePage) error {
			delete(p.Records[0].Body.Map, "outside")
			p.Records[0].Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/outside"}, Reason: "Projected field."}
			return nil
		}},
		{"complete best effort", "UNSUPPORTED", func(p *resourcev2.SourcePage) error {
			p.Consistency = resourcev2.ConsistencyBestEffort
			return nil
		}},
		{"partial enumeration", "UNSUPPORTED", func(p *resourcev2.SourcePage) error {
			p.Coverage = resourcev2.Coverage{Kind: "partial", Reason: "Not exhausted."}
			return nil
		}},
		{"late provider denial", "FORBIDDEN", func(*resourcev2.SourcePage) error {
			return resourcev2.NewError("FORBIDDEN", finiteFixtureSecret)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(_ context.Context, page int, p *resourcev2.SourcePage) error {
				if page == 3 {
					return tc.mutate(p)
				}
				return nil
			})
			result, err := fixture.call(t)
			require.Equal(t, tc.code, requireAppError(t, err).Code)
			require.Equal(t, FiniteQueryResult{}, result)
			require.NotContains(t, err.Error(), finiteFixtureSecret)
			require.EqualValues(t, 3, fixture.pages.Load())
		})
	}
}

func TestQueryOnceRejectsUnissuedAndRevokedReadGrants(t *testing.T) {
	var revoked atomic.Bool
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(_ context.Context, page int, _ *resourcev2.SourcePage) error {
		if page == 3 {
			revoked.Store(true)
		}
		return nil
	})
	result, err := fixture.wrapper.QueryOnce(invocation.HostContext(context.Background()), finiteFixturePlugin, fixture.encode(t))
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.Zero(t, fixture.pages.Load())

	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		if p.Origin() != invocation.TrustedUI || operation == "resource.Enumerate" && (revoked.Load() || target.Connection != "fixture-route") {
			return errors.New("private grant refusal")
		}
		return nil
	}))
	result, err = fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.EqualValues(t, 3, fixture.pages.Load())
	require.NotContains(t, err.Error(), "private grant refusal")
}

func TestQueryOnceRevokedReadDoesNotRevealLateInvalidRow(t *testing.T) {
	var revoked atomic.Bool
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(_ context.Context, page int, p *resourcev2.SourcePage) error {
		if page == 3 {
			p.Records[0].Body.Map["score"] = resourcev2.Value{Kind: "string", String: finiteFixtureSecret}
			revoked.Store(true)
		}
		return nil
	})
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "resource.Enumerate" && revoked.Load() {
			return errors.New("private grant refusal")
		}
		return nil
	}))
	result, err := fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.EqualValues(t, 3, fixture.pages.Load())
	require.NotContains(t, err.Error(), finiteFixtureSecret)
}

func TestQueryOnceReadRevokedDuringSchemaDoesNotAcquire(t *testing.T) {
	var revoked atomic.Bool
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil, finiteFixtureHooks{beforeResolve: func() {
		revoked.Store(true)
	}})
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "resource.Enumerate" && revoked.Load() {
			return errors.New("private grant refusal")
		}
		return nil
	}))
	result, err := fixture.call(t)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	require.Zero(t, fixture.pages.Load())
}

func TestQueryOnceDeliveryDoesNotWaitForSourceClose(t *testing.T) {
	closing, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil, finiteFixtureHooks{beforeClose: func() {
		select {
		case closing <- struct{}{}:
		default:
		}
		<-release
	}})
	encoded := fixture.encode(t)
	type outcome struct {
		result FiniteQueryResult
		err    error
	}
	completed := make(chan outcome, 1)
	go func() {
		result, err := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, encoded)
		completed <- outcome{result, err}
	}()
	watchdog := time.NewTimer(3 * time.Second)
	defer watchdog.Stop()
	select {
	case <-closing:
	case <-watchdog.C:
		t.Fatal("native source did not reach the held close")
	}
	select {
	case o := <-completed:
		require.NoError(t, o.err)
		require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("3")}, o.result.Count)
	case <-watchdog.C:
		t.Fatal("exact finite delivery waited for native teardown")
	}
}

func TestQueryOnceReusesAdmittedSnapshotAfterUnrelatedCatalogChange(t *testing.T) {
	var changed atomic.Bool
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil, finiteFixtureHooks{editCatalog: func(c resourcev2.Catalog) resourcev2.Catalog {
		if changed.Load() {
			c.Revision = "r2"
			extra := canonicalTestCatalog(c.Provider, "unrelated/type").Types[0]
			extra.Capabilities = []resourcev2.Capability{}
			c.Types = append(c.Types, extra)
		}
		return c
	}})
	selection := fixture.spec.Targets[0]
	opened, err := fixture.wrapper.OpenSourceView(fixture.ctx, finiteFixturePlugin, HostSourceViewRequest{
		TargetID: selection.TargetID, Updates: "none",
		Target: resourcev2.ReadTarget{Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
			Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, fixture.wrapper.CloseSourceView(fixture.ctx, finiteFixturePlugin, opened.ViewID))
	})
	first, err := fixture.call(t)
	require.NoError(t, err)
	changed.Store(true)
	retry, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, first.Rows, retry.Rows)
	require.Equal(t, first.Count, retry.Count)
	require.Equal(t, first.Source.Attempt, retry.Source.Attempt)
	require.EqualValues(t, 3, fixture.pages.Load())
}

func TestQueryOnceRefusesSnapshotRefreshedDuringDelivery(t *testing.T) {
	awaitingCommit, commitAllowed := make(chan struct{}), make(chan struct{})
	committed := false
	defer func() {
		if !committed {
			close(commitAllowed)
		}
	}()
	var delivering, refreshed atomic.Bool
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(ctx context.Context, page int, _ *resourcev2.SourcePage) error {
		if refreshed.Load() {
			<-ctx.Done()
			return ctx.Err()
		}
		if page == 3 {
			close(awaitingCommit)
			select {
			case <-commitAllowed:
				delivering.Store(true)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	viewID, refreshResult := make(chan string, 1), make(chan error, 1)
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "resource.Enumerate" && delivering.Load() && refreshed.CompareAndSwap(false, true) {
			refreshResult <- fixture.wrapper.RefreshSourceView(fixture.ctx, finiteFixturePlugin, <-viewID)
		}
		return nil
	}))
	encoded := fixture.encode(t)
	type outcome struct {
		result FiniteQueryResult
		err    error
	}
	completed := make(chan outcome, 1)
	go func() {
		result, err := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, encoded)
		completed <- outcome{result, err}
	}()
	watchdog := time.NewTimer(3 * time.Second)
	defer watchdog.Stop()
	select {
	case <-awaitingCommit:
	case <-watchdog.C:
		t.Fatal("finite source did not request its final native page")
	}
	selection := fixture.spec.Targets[0]
	opened, err := fixture.wrapper.OpenSourceView(fixture.ctx, finiteFixturePlugin, HostSourceViewRequest{
		TargetID: selection.TargetID, Updates: "none",
		Target: resourcev2.ReadTarget{Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
			Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, fixture.wrapper.CloseSourceView(fixture.ctx, finiteFixturePlugin, opened.ViewID))
	})
	viewID <- opened.ViewID
	committed = true
	close(commitAllowed)
	select {
	case o := <-completed:
		require.Equal(t, "RESET_REQUIRED", requireAppError(t, o.err).Code)
		require.Equal(t, FiniteQueryResult{}, o.result)
		select {
		case refreshErr := <-refreshResult:
			require.NoError(t, refreshErr)
		default:
			t.Fatal("snapshot was not refreshed during delivery")
		}
	case <-watchdog.C:
		t.Fatal("finite query did not respond to snapshot replacement")
	}
}

func TestQueryOnceConcurrencyBudgetIncludesDecodeFailures(t *testing.T) {
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil)
	entered, release := make(chan struct{}, maxFiniteQueries), make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	var allow atomic.Bool
	fixture.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == finiteQueryOperation && !allow.Load() {
			entered <- struct{}{}
			<-release
			return errors.New("private grant refusal")
		}
		return nil
	}))
	encoded := fixture.encode(t)
	completed := make(chan error, maxFiniteQueries)
	for range maxFiniteQueries {
		go func() {
			_, err := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, encoded)
			completed <- err
		}()
	}
	watchdog := time.NewTimer(3 * time.Second)
	defer watchdog.Stop()
	for range maxFiniteQueries {
		select {
		case <-entered:
		case <-watchdog.C:
			t.Fatal("query slots did not fill")
		}
	}
	result, err := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, "{")
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	require.Equal(t, FiniteQueryResult{}, result)
	released = true
	close(release)
	for range maxFiniteQueries {
		select {
		case callErr := <-completed:
			require.Equal(t, "FORBIDDEN", requireAppError(t, callErr).Code)
		case <-watchdog.C:
			t.Fatal("denied queries did not release their slots")
		}
	}
	allow.Store(true)
	for range maxFiniteQueries {
		_, decodeErr := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, "{")
		require.Equal(t, "INVALID_REQUEST", requireAppError(t, decodeErr).Code)
	}
	result, err = fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("3")}, result.Count)
}

func TestQueryOnceCancellationDoesNotDeliverFirstPage(t *testing.T) {
	pageReached, providerCancelled := make(chan struct{}), make(chan struct{})
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(ctx context.Context, page int, _ *resourcev2.SourcePage) error {
		if page == 2 {
			close(pageReached)
			<-ctx.Done()
			close(providerCancelled)
			return ctx.Err()
		}
		return nil
	})
	ctx, cancel := context.WithCancel(fixture.ctx)
	t.Cleanup(cancel)
	encoded := fixture.encode(t)
	type outcome struct {
		result FiniteQueryResult
		err    error
	}
	completed := make(chan outcome, 1)
	go func() {
		result, err := fixture.wrapper.QueryOnce(ctx, finiteFixturePlugin, encoded)
		completed <- outcome{result, err}
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-pageReached:
		cancel()
	case o := <-completed:
		t.Fatalf("query ended before the second native page reached its wait: %v", o.err)
	case <-timer.C:
		t.Fatal("query did not request the second native page")
	}
	select {
	case o := <-completed:
		require.Equal(t, "CANCELLED", requireAppError(t, o.err).Code)
		require.Equal(t, FiniteQueryResult{}, o.result)
	case <-timer.C:
		t.Fatal("query did not cancel")
	}
	select {
	case <-providerCancelled:
	case <-timer.C:
		t.Fatal("query cancellation did not reach the native source")
	}
}

func TestQueryOnceBoundsAndReducedSchema(t *testing.T) {
	t.Run("delivery variants", func(t *testing.T) {
		fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil)
		for _, tc := range []struct {
			delivery query.Delivery
			code     string
		}{
			{query.Delivery{Mode: "once", PageSize: 513}, "INVALID_REQUEST"},
			{query.Delivery{Mode: "follow", PageSize: 1}, "UNSUPPORTED"},
			{query.Delivery{Mode: "once", PageSize: 1, After: new("native-second-page")}, "UNSUPPORTED"},
			{query.Delivery{Mode: "once", PageSize: 1, AllowPartial: new(true)}, "UNSUPPORTED"},
		} {
			fixture.spec.Delivery = tc.delivery
			result, err := fixture.call(t)
			require.Equal(t, tc.code, requireAppError(t, err).Code)
			require.Equal(t, FiniteQueryResult{}, result)
		}
		require.Zero(t, fixture.pages.Load())
	})
	t.Run("request value budget", func(t *testing.T) {
		fixture := newFiniteQueryFixture(t, finiteFixtureSchema, nil)
		values := make([]string, 4097)
		for i := range values {
			values[i] = string(rune(0x1000 + i))
		}
		fixture.spec.Targets[0].Scope = resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeOneOf, Values: &values}}
		encoded := fixture.encode(t)
		require.Less(t, len(encoded), maxFiniteJSONBytes)
		result, err := fixture.wrapper.QueryOnce(fixture.ctx, finiteFixturePlugin, encoded)
		require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
		require.Equal(t, FiniteQueryResult{}, result)
		require.Zero(t, fixture.pages.Load())
	})
	t.Run("unprojected document depth", func(t *testing.T) {
		schema := strings.Replace(finiteFixtureSchema, `"properties":{`, `"properties":{"extra":{},`, 1)
		fixture := newFiniteQueryFixture(t, schema, func(_ context.Context, page int, p *resourcev2.SourcePage) error {
			if page == 3 {
				nested := resourcev2.Value{Kind: "string", String: "leaf"}
				for range maxFiniteDocumentDepth {
					nested = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"x": nested}}
				}
				p.Records[0].Body.Map["extra"] = nested
			}
			return nil
		})
		result, err := fixture.call(t)
		require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
		require.Equal(t, FiniteQueryResult{}, result)
		require.EqualValues(t, 3, fixture.pages.Load())
	})
	t.Run("expanded result", func(t *testing.T) {
		fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(_ context.Context, page int, p *resourcev2.SourcePage) error {
			if page == 1 {
				p.Records[0].Body.Map["label"] = resourcev2.Value{Kind: "string", String: strings.Repeat("x", 4096)}
				p.NextCursor = nil
			}
			return nil
		})
		projection := fixture.spec.Projection[1]
		fixture.spec.Projection = nil
		for id := 'a'; id <= 'q'; id++ {
			projection.ID = string(id)
			fixture.spec.Projection = append(fixture.spec.Projection, projection)
		}
		result, err := fixture.call(t)
		require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
		require.Equal(t, FiniteQueryResult{}, result)
		require.EqualValues(t, 1, fixture.pages.Load())
	})
	t.Run("encoded result fits despite conservative preflight", func(t *testing.T) {
		const size = 16
		fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(_ context.Context, _ int, p *resourcev2.SourcePage) error {
			base := p.Records[0]
			base.Body.Map["label"] = resourcev2.Value{Kind: "string", String: strings.Repeat("x", 3300)}
			p.Records = make([]resourcev2.Record, size)
			for i := range p.Records {
				row := base
				row.Reference.Address.ID = string(rune('a'+i/26)) + string(rune('a'+i%26))
				p.Records[i] = row
			}
			p.NextCursor = nil
			return nil
		})
		fixture.spec.Delivery.PageSize = size
		result, err := fixture.call(t)
		require.NoError(t, err)
		require.Len(t, result.Rows, size)
		require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("16")}, result.Count)
		wire, err := json.Marshal(result)
		require.NoError(t, err)
		require.LessOrEqual(t, len(wire), maxFiniteJSONBytes)
	})
	t.Run("reduced schema even with empty enumeration", func(t *testing.T) {
		reduced := strings.Replace(finiteFixtureSchema, `"properties":{`, `"properties":{"members":{"type":"array","items":{"type":"string"},"x-kubernetes-list-type":"set"},`, 1)
		fixture := newFiniteQueryFixture(t, reduced, func(_ context.Context, _ int, p *resourcev2.SourcePage) error {
			p.Records, p.NextCursor = []resourcev2.Record{}, nil
			return nil
		})
		result, err := fixture.call(t)
		require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
		require.Equal(t, FiniteQueryResult{}, result)
		require.Zero(t, fixture.pages.Load())
	})
}

func TestQueryOnceEmptyExactSnapshotCarriesAttempt(t *testing.T) {
	fixture := newFiniteQueryFixture(t, finiteFixtureSchema, func(_ context.Context, _ int, p *resourcev2.SourcePage) error {
		p.Records, p.NextCursor = []resourcev2.Record{}, nil
		return nil
	})
	result, err := fixture.call(t)
	require.NoError(t, err)
	require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("0")}, result.Count)
	require.False(t, result.Truncated)
	require.Equal(t, []FiniteQueryRow{}, result.Rows)
	require.NotEmpty(t, result.Source.Attempt)
	require.NotEmpty(t, result.Source.Epoch)
}
