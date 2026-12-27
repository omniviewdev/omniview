package resource

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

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
	beforeResolve func()
	editCatalog   func(resourcev2.Catalog) resourcev2.Catalog
	beforeClose   func()
}

type finiteFixtureSlowCloseClient struct {
	*resourceplugin.Client
	beforeClose func()
}

func (c finiteFixtureSlowCloseClient) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	stream, err := c.Client.OpenSourceStream(ctx, request)
	if err != nil {
		return nil, err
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
	wrapper *ServiceWrapper
	ctx     context.Context
	spec    query.QuerySpec
	pages   *atomic.Int32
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
			Enumerate: func(ctx context.Context, _ *struct{}, r resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				calls.Add(1)
				makeRow := func(id, score string, enabled bool) resourcev2.Record {
					row := canonicalTestRecord(r.Target.Provider, r.Target.Authority, r.Target.Type, id)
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
		}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	ctrl, _ := newTestControllerWithEmitter(t)
	client := setupGRPCProvider(t, finiteFixtureProvider{Controller: provider, schema: schema, beforeResolve: hook.beforeResolve})
	var transport resourcev2.Provider = client
	if hook.beforeClose != nil {
		transport = finiteFixtureSlowCloseClient{Client: client, beforeClose: hook.beforeClose}
	}
	registerMockPlugin(ctrl, finiteFixturePlugin, transport)
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewWindowRealm(ctrl.RetireSourceOwner)}
	ctx := context.WithValue(context.Background(), application.WindowKey, &graphPageWindow{id: 1})
	route := resourcev2.AccessRoute{Connection: "fixture-route"}
	representation := catalog.Types[0].Representations[0]
	resolved, err := wrapper.ResolveTarget(ctx, finiteFixturePlugin, ResolveTargetRequest{
		Route: route, Type: finiteFixtureType, Representation: representation.ID,
	})
	require.NoError(t, err)
	score := query.DocumentFieldPath{{Kind: "member", Name: new("score")}}
	return finiteQueryFixture{ctrl: ctrl, wrapper: wrapper, ctx: ctx, pages: calls, spec: query.QuerySpec{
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
		if p.Kind() != invocation.KindWindow || operation == "resource.Enumerate" && (revoked.Load() || target.Connection != "fixture-route") {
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
	opened, err := fixture.ctrl.openView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, HostSourceViewRequest{
		TargetID: selection.TargetID, Updates: "none",
		Target: resourcev2.ReadTarget{Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
			Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, fixture.ctrl.closeView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, opened.ViewID))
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

func TestQueryOnceDeliversItsPinnedSnapshotWhenTheSessionIsRefreshedDuringDelivery(t *testing.T) {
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
			refreshResult <- fixture.ctrl.refreshView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, <-viewID)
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
	opened, err := fixture.ctrl.openView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, HostSourceViewRequest{
		TargetID: selection.TargetID, Updates: "none",
		Target: resourcev2.ReadTarget{Provider: selection.Provider, Authority: selection.Authority, Type: selection.Type,
			Route: selection.AccessRoute, Scope: selection.Scope, Representation: selection.Representation.ID},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, fixture.ctrl.closeView(fixture.wrapper.realmContext(fixture.ctx), finiteFixturePlugin, opened.ViewID))
	})
	viewID <- opened.ViewID
	committed = true
	close(commitAllowed)
	select {
	case o := <-completed:
		require.NoError(t, o.err, "the rows were read at one revision, pinned under the session's lock: a refresh after it does not withdraw them")
		require.Equal(t, resourcev2.Count{Kind: "exact", Value: new("3")}, o.result.Count)
		require.Equal(t, "a-first", o.result.Rows[0].Reference.Address.ID)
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
