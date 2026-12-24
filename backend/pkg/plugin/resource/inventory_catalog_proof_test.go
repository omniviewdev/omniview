package resource

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"weak"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A catalog proves its own input whatever members it has: an integer (the count of declarations a decoder dropped, a
// presentation column's priority) is part of the proof like any other value, so the same catalog gives the same proof
// and a different count gives another.
func TestInventoryCatalogFingerprintProvesIntegerMembers(t *testing.T) {
	catalog := epochTestCatalog("hint")
	catalog.Types[0].Presentation = &resourcev2.TypePresentation{Columns: []resourcev2.ColumnHint{
		{ID: "name", Title: "Name", Path: resourcev2.FieldPath{"metadata", "name"}, Cell: resourcev2.CellKindText, Priority: 1},
	}}
	first, proved := inventoryCatalogFingerprint(catalog)
	require.True(t, proved, "a catalog with integer members is proved")
	again, _ := inventoryCatalogFingerprint(catalog)
	require.Equal(t, first, again)

	catalog.Dropped.Presentation = 1
	dropped, proved := inventoryCatalogFingerprint(catalog)
	require.True(t, proved)
	require.NotEqual(t, first, dropped, "a count is part of the proof")
}

func TestInventoryCatalogProofRevalidatesSameRevision(t *testing.T) {
	for _, tc := range []struct {
		name           string
		mutate         func(*resourcev2.Catalog)
		validationCode string
	}{
		{
			name: "reviewed Get capability withdrawn",
			mutate: func(catalog *resourcev2.Catalog) {
				catalog.Types[0].Capabilities[0].Operation = resourcev2.OperationAction
			},
		},
		{
			name: "unrelated descriptor is invalid",
			mutate: func(catalog *resourcev2.Catalog) {
				catalog.Types[1].Type = catalog.Types[0].Type
			},
			validationCode: "INVALID_REQUEST",
		},
		{
			name: "peer schema bound became nonfinite",
			mutate: func(catalog *resourcev2.Catalog) {
				*catalog.Types[1].NativeQueries[0].InputSchema.Properties["limit"].Minimum = "NaN"
			},
			validationCode: "INVALID_REQUEST",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, provider := estateTestProvider(t, "route")
			catalog := catalogWithInventoryPeer()
			provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
			calls := 0
			provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				calls++
				return estateTestPage(req, "first", new("continuation")), nil
			}
			estateTestStart(t, ctrl, "route")
			ctx, run, input := plannedInventoryCatalogRead(t, ctrl, estateTestPolicy(estateTestRule()))
			page, admission, err := ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
			require.NoError(t, err)
			require.EqualValues(t, 1, admission.Admitted)
			input.Request.Cursor = page.NextCursor

			// Reuse the backing slices and provider revision, changing only their contents.
			tc.mutate(&catalog)
			_, _, err = ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
			require.ErrorIs(t, err, errInventoryCatalogChanged)
			if tc.validationCode != "" {
				var joined interface{ Unwrap() []error }
				require.ErrorAs(t, err, &joined)
				require.True(t, slices.ContainsFunc(joined.Unwrap(), func(cause error) bool {
					return resourcev2.ErrorCode(cause) == tc.validationCode
				}), "changed catalog must retain its classified validation error: %v", err)
			}
			require.Equal(t, 1, calls, "the old cursor must not dispatch against changed content")
		})
	}
}

func TestInventoryCatalogProofRetiresOnlyChangedWindowEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		owner, other := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		ordinary := provider.currentCatalog()
		var ownerCatalogs atomic.Int32
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := ordinary(ctx, req)
			if caller, ok := invocation.FromContext(ctx); ok && caller.Principal() == owner.Principal() && ownerCatalogs.Add(1) > 2 {
				out.Types[0].Capabilities = out.Types[0].Capabilities[1:]
			}
			return out, err
		})
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Cursor != nil {
				return estateTestPage(req, "second", nil), nil
			}
			return estateTestPage(req, "first", new("continuation")), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(other.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		_, err = inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		// This window sees one catalog for planning and its first page. The
		// next response withdraws Get without changing the revision.
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Resets == 1 })
		require.EqualValues(t, 3, inv.Report().Pages)
		ownerSearch := NewObservedResourceSearch(ctrl, owner)
		otherSearch := NewObservedResourceSearch(ctrl, other)
		scope := ObservedResourceScope{ID: "first"}
		require.Empty(t, searchObserved(t, ownerSearch, "first", scope).Hits)
		require.Len(t, searchObserved(t, otherSearch, "first", scope).Hits, 1)
	})
}

func TestInventoryCatalogProofFencesConcurrentProfileReset(t *testing.T) {
	ctrl, provider := estateTestProvider(t, "route")
	estateTestStart(t, ctrl, "route")
	ctx, run, input := plannedInventoryCatalogRead(t, ctrl, estateTestPolicy(estateTestRule()))
	ordinary := provider.currentCatalog()
	entered, release := make(chan struct{}), make(chan struct{})
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		close(entered)
		select {
		case <-release:
			return ordinary(ctx, request)
		case <-ctx.Done():
			return resourcev2.Catalog{}, ctx.Err()
		}
	})
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		t.Error("page dispatched after profile retirement")
		return estateTestPage(req, "stale", nil), nil
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("enumeration stopped before acquiring its catalog: %v", err)
	}
	err := ctrl.invalidateProfileRoutes(estateTestPlugin, []string{"route"})
	close(release)
	require.NoError(t, err)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(<-done))
}

type oversizedInventoryCatalogBacking [4096]resourcev2.ResourceType

func TestInventoryCatalogProofDoesNotRetainProviderOrAuthoritySnapshot(t *testing.T) {
	ctrl, provider := estateTestProvider(t, "route")
	catalog := catalogWithInventoryPeer()
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	estateTestStart(t, ctrl, "route")
	ordinary := provider.currentCatalog()
	var retained weak.Pointer[oversizedInventoryCatalogBacking]
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		backing := new(oversizedInventoryCatalogBacking)
		copy(backing[:], catalog.Types)
		backing[len(backing)-1].DisplayName = strings.Repeat("unpublished", 1<<16)
		retained = weak.Make(backing)
		borrowed := catalog
		borrowed.Types = backing[:len(catalog.Types)]
		return borrowed, nil
	})
	ctx, run, input := plannedInventoryCatalogRead(t, ctrl, estateTestPolicy(estateTestRule()))
	resolver := ctrl.finite.authorities[estateTestPlugin]
	publication := weak.Make(resolver.snapshot(estateTestPlugin, "route"))

	// A different observation removes the peer without replacing the selected
	// type's authority. Re-admit the original whole catalog before fetching.
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		narrow := catalog
		narrow.Types = narrow.Types[:1]
		return narrow, nil
	})
	_, err := ctrl.ResolveTarget(testInvocationContext(), estateTestPlugin, ResolveTargetRequest{Route: input.Request.Target.Route, Type: estateTestKind, Representation: "native"})
	require.NoError(t, err)
	_, found := resolver.Bound(estateTestPlugin, "route", estateTestPlugin, catalog.Types[1].Type)
	require.False(t, found)
	var peerAuthority string
	provider.setCatalog(ordinary)
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		peerAuthority, found = resolver.Bound(estateTestPlugin, "route", estateTestPlugin, catalog.Types[1].Type)
		return estateTestPage(req, "admitted", nil), nil
	}
	_, admission, err := ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
	require.NoError(t, err)
	require.EqualValues(t, 1, admission.Admitted)
	require.True(t, found, "the current full hint cohort must be observed before dispatch")
	require.Equal(t, input.Request.Target.Authority, peerAuthority)

	runtime.GC()
	require.Nil(t, retained.Value(), "a live plan must not retain unused provider capacity")
	require.Nil(t, publication.Value(), "a live plan must not retain an obsolete authority map")
	runtime.KeepAlive(run)
}

func catalogWithInventoryPeer() resourcev2.Catalog {
	catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	peer := canonicalTestCatalog(estateTestPlugin, "native::Peer")
	hint := &resourcev2.NativeAuthorityHint{Scheme: "fixture", ID: "cohort", Continuity: resourcev2.ContinuityConnectionLocal}
	catalog.Types[0].NativeAuthorityHint, peer.Types[0].NativeAuthorityHint = hint, hint
	peer.Types[0].NativeQueries = []resourcev2.NativeQueryDescriptor{{
		Language: "fixture",
		InputSchema: sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{
			"limit":    {Type: sdkaction.SchemaNumber, Minimum: sdkaction.Number("0")},
			"selector": {Type: sdkaction.SchemaString},
		}},
	}}
	catalog.Types = append(catalog.Types, peer.Types[0])
	return catalog
}

func plannedInventoryCatalogRead(t testing.TB, ctrl *controller, policy EstateInventoryPolicy) (context.Context, *inventorySearchRun, HostEnumerateRequest) {
	t.Helper()
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(t.Context())
	const epoch = 1
	require.True(t, ctrl.setInventorySearchEpoch(window.Principal(), epoch, true))
	routes := ctrl.estateInventoryRoutes(policy)
	require.Len(t, routes, 1)
	route := routes[0]
	batch := &estateInventoryBatch{
		window: &estateInventoryWindow{principal: window.Principal(), epoch: epoch},
		lane:   &estateInventoryLane{key: route.key}, admission: route.admission, rules: route.rules, ctx: ctx, scopeBudget: 1,
	}
	plan, err := ctrl.planEstateInventory(ctx, batch)
	require.NoError(t, err)
	require.Len(t, plan.scopes, 1)
	scope := plan.scopes[0]
	resolved := scope.resolved
	run, err := ctrl.beginInventorySearch(ctx, route.key.pluginID, resolved.Target, route.admission, scope.stamp, scope.kindName, epoch, scope.proof, scope.shape)
	require.NoError(t, err)
	t.Cleanup(run.Close)
	return ctx, run, HostEnumerateRequest{TargetID: resolved.TargetID, Request: resourcev2.EnumerateRequest{Target: resolved.Target, PageSize: 1}}
}

func BenchmarkInventoryCatalogAdmission(b *testing.B) {
	for _, width := range []int{64, 512} {
		b.Run(strconv.Itoa(width), func(b *testing.B) {
			fixture := newEstatePerfFixture(b, estatePerfConfig{routes: 1, rowsPerRoute: 1, catalogTypes: width})
			useInventoryTestDisk(b, fixture.ctrl)
			ctx, run, input := plannedInventoryCatalogRead(b, fixture.ctrl, estatePerfPolicy)
			request := input.Request
			provider, generation, ctx, cleanup, err := fixture.ctrl.operationGeneration(ctx, estatePerfPlugin, request.Target.Route)
			require.NoError(b, err)
			defer cleanup()
			for _, mode := range []struct {
				name string
				run  *inventorySearchRun
			}{{name: "full"}, {name: "certified", run: run}} {
				b.Run(mode.name, func(b *testing.B) {
					if mode.run != nil {
						require.NotNil(b, mode.run.proof, "certified admission needs a catalog proof")
						require.NotNil(b, mode.run.proof.publication)
						current, currentErr := fixture.ctrl.inventoryCatalogAuthorityCurrent(ctx, generation, mode.run)
						require.NoError(b, currentErr)
						require.True(b, current, "certified admission needs the current authority publication")
					}
					b.ReportAllocs()
					for b.Loop() {
						if _, _, admitErr := fixture.ctrl.admitEnumerationCatalog(ctx, estatePerfPlugin, provider, generation, request, mode.run); admitErr != nil {
							b.Fatal(admitErr)
						}
					}
				})
			}
		})
	}
}
