package resource

import (
	"context"
	"fmt"
	"io/fs"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Override mock framing so these tests exercise exact SDK tokens, including
// deliberately invalid revisions, without a fixture repairing the input.
type bindingTestProvider struct {
	*mockProvider
	catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
}

func (p *bindingTestProvider) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return p.catalog(ctx, request)
}

func bindingTestEpoch(t *testing.T) string {
	t.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	return epoch
}

func bindingTestCatalog(t *testing.T, epoch, revision, hint string) resourcev2.Catalog {
	t.Helper()
	catalog := epochTestCatalog(hint)
	var err error
	catalog.Revision, err = resourcev2.BindCatalogRevision(epoch, revision)
	require.NoError(t, err)
	return catalog
}

type bindingInventoryProvider struct {
	*bindingTestProvider
	status types.ConnectionStatus
}

func (p *bindingInventoryProvider) GetConnectionStatus(context.Context, string) (types.ConnectionStatus, error) {
	return p.status, nil
}

func TestCatalogBindingConnectPreservesConfiguredInventory(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx := testInvocationContext()
	connection := types.Connection{ID: "binding-route", Name: "Configured cluster"}
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "native", "hintA")
	provider := &bindingInventoryProvider{
		bindingTestProvider: &bindingTestProvider{
			mockProvider: &mockProvider{},
			catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return catalog, nil
			},
		},
		status: types.ConnectionStatus{Status: types.ConnectionStatusDisconnected},
	}
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		return []types.Connection{connection}, nil
	}
	provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		catalog = bindingTestCatalog(t, bindingTestEpoch(t), "native", "hintB")
		provider.status = types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}
		return provider.status, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	_, err := ctrl.LoadConnections(ctx, "p1")
	require.NoError(t, err)
	states, err := ctrl.GetAllConnectionStates(ctx)
	require.NoError(t, err)
	require.Len(t, states["p1"], 1)
	require.Equal(t, types.ConnectionStatusDisconnected, states["p1"][0].Readiness)
	old, err := ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
	require.NoError(t, err)

	status, err := ctrl.StartConnection(ctx, "p1", connection.ID)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
	require.NotZero(t, ctrl.plugins["p1"].sourceEpoch[connection.ID], "Connect bootstrap must exercise native binding retirement")
	configured, err := ctrl.GetConnection(ctx, "p1", connection.ID)
	require.NoError(t, err)
	require.Equal(t, connection.Name, configured.Name)
	all, err := ctrl.ListAllConnections(ctx)
	require.NoError(t, err)
	require.Len(t, all["p1"], 1)
	states, err = ctrl.GetAllConnectionStates(ctx)
	require.NoError(t, err)
	require.Len(t, states["p1"], 1)
	require.Equal(t, connection.Name, states["p1"][0].Connection.Name)
	require.Equal(t, types.ConnectionStatusConnected, states["p1"][0].Readiness)
	fresh, err := ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
	require.NoError(t, err)
	require.NotEqual(t, old.Target.Authority, fresh.Target.Authority, "configured metadata must not preserve retired authority")

	provider.status = types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}
	states, err = ctrl.GetAllConnectionStates(ctx)
	require.NoError(t, err)
	require.Len(t, states["p1"], 1)
	require.Equal(t, types.ConnectionStatusDisconnected, states["p1"][0].Readiness)
}

func bindingTestRequest() ResolveTargetRequest {
	return ResolveTargetRequest{Route: resourcev2.AccessRoute{Connection: "binding-route"}, Type: "objects", Representation: "native"}
}

func TestCatalogBindingMetadataChurnPreservesAuthority(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	epoch := bindingTestEpoch(t)
	catalog := bindingTestCatalog(t, epoch, "native-1", "hintA")
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }})
	request := bindingTestRequest()
	first, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	disk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	catalog = bindingTestCatalog(t, epoch, "native-2-CRD-added", "hintA")
	other := catalog.Types[0]
	other.Type = "new-crd"
	catalog.Types = append(catalog.Types, other)
	second, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.Equal(t, first.Target.Authority, second.Target.Authority)
	require.NotEqual(t, first.CatalogRevision, second.CatalogRevision)
	require.Equal(t, uint64(0), ctrl.plugins["p1"].sourceEpoch[request.Route.Connection])
	// Removing the CRD still must not retire the existing type.
	catalog = bindingTestCatalog(t, epoch, "native-3-CRD-removed", "hintA")
	third, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.Equal(t, first.Target.Authority, third.Target.Authority)
	requireCurrentAuthoritySurvivesRestart(t, ctrl, request.Route, catalog, third.Target.Authority, authorityDiskBytes(t, ctrl, request.Route.Connection))
	require.NotEmpty(t, disk)
}

func TestCatalogBindingAppliedBeforeGetRejectsOldAuthority(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "native", "hintA")
	var gets atomic.Int32
	provider := &bindingTestProvider{mockProvider: &mockProvider{GetFunc: func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		gets.Add(1)
		t.Fatal("old authority must not reach native Get after source replacement")
		return resourcev2.Record{}, nil
	}}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }}
	registerMockPlugin(ctrl, "p1", provider)
	request := bindingTestRequest()
	old, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	// Native B is already active, but the host has not observed B yet.
	catalog = bindingTestCatalog(t, bindingTestEpoch(t), "native", "hintA")
	rejected, err := ctrl.Get(testInvocationContext(), "p1", HostGetRequest{TargetID: old.TargetID, Request: resourcev2.GetRequest{
		Route: request.Route, Representation: "native", Reference: canonicalTestRecord(old.Target.Provider, old.Target.Authority, request.Type, "id").Reference,
	}})
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	require.Zero(t, gets.Load())
	require.Empty(t, rejected.Key)
	require.Empty(t, rejected.Record.Body.Kind, "retired native data must not reach the caller")
	fresh, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.NotEqual(t, old.Target.Authority, fresh.Target.Authority)
}

func TestCatalogBindingBlockedOldCatalogCannotRevertNewBinding(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	a := bindingTestCatalog(t, bindingTestEpoch(t), "nativeA", "hintA")
	b := bindingTestCatalog(t, bindingTestEpoch(t), "nativeB", "hintA")
	var current atomic.Pointer[resourcev2.Catalog]
	current.Store(&a)
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	var block atomic.Bool
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		captured := *current.Load()
		if block.CompareAndSwap(true, false) {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return resourcev2.Catalog{}, ctx.Err()
			}
		}
		return captured, nil
	}})
	request := bindingTestRequest()
	_, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	block.Store(true)
	finished := make(chan error, 1)
	go func() { _, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request); finished <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("catalog did not block")
	}
	current.Store(&b)
	_, err = ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	fresh, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	disk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	unblock.Do(func() { close(release) })
	select {
	case err := <-finished:
		require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	case <-time.After(time.Second):
		t.Fatal("stale catalog did not return")
	}
	binding, err := resourcev2.CatalogBindingEpoch(b.Revision)
	require.NoError(t, err)
	require.Equal(t, binding, ctrl.plugins["p1"].catalogBindings[request.Route.Connection].active)
	requireCurrentAuthoritySurvivesRestart(t, ctrl, request.Route, b, fresh.Target.Authority, disk)
}

func TestCatalogBindingUniqueReturnAndRetiredEpochRejection(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	a := bindingTestCatalog(t, bindingTestEpoch(t), "nativeA", "hintA")
	catalog := a
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }})
	request := bindingTestRequest()
	first, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	authorities := []string{first.Target.Authority}
	for _, native := range []string{"nativeB", "nativeA"} {
		catalog = bindingTestCatalog(t, bindingTestEpoch(t), native, "hintA")
		_, err = ctrl.ResolveTarget(testInvocationContext(), "p1", request)
		require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
		fresh, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
		require.NoError(t, err)
		for _, previous := range authorities {
			require.NotEqual(t, previous, fresh.Target.Authority)
		}
		authorities = append(authorities, fresh.Target.Authority)
	}
	current := catalog
	disk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	catalog = a
	_, err = ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	requireCurrentAuthoritySurvivesRestart(t, ctrl, request.Route, current, authorities[2], disk)
}

func TestCatalogBindingInvalidRevisionFailsClosed(t *testing.T) {
	for _, revision := range []string{"", "native-revision", "ovc1.invalid.invalid"} {
		t.Run(fmt.Sprintf("revision=%q", revision), func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			catalog := epochTestCatalog("hintA")
			catalog.Revision = revision
			registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }})
			route := bindingTestRequest().Route
			generation := ctrl.plugins["p1"]
			_, err := ctrl.resolveCatalogAuthoritySet(testInvocationContext(), "p1", route, catalog, ctrl.readNow(catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: route.Connection}}), nil)
			require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
			require.Empty(t, generation.catalogBindings)
			require.Empty(t, ctrl.finite.authorities)
		})
	}
}

func TestCatalogBindingRetiredProofLimitNeverEvicts(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "nativeA", "hintA")
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }})
	request := bindingTestRequest()
	_, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	generation := ctrl.plugins["p1"]
	state := generation.catalogBindings[request.Route.Connection]
	state.retired = make(map[string]struct{}, maxAuthorityBindings-1)
	for i := range maxAuthorityBindings - 1 {
		state.retired[fmt.Sprintf("retired-%d", i)] = struct{}{}
	}
	generation.catalogBindings[request.Route.Connection] = state
	disk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	catalog = bindingTestCatalog(t, bindingTestEpoch(t), "nativeB", "hintA")
	_, err = ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	after := generation.catalogBindings[request.Route.Connection]
	require.Equal(t, state.active, after.active)
	require.Len(t, after.retired, maxAuthorityBindings-1)
	require.Equal(t, disk, authorityDiskBytes(t, ctrl, request.Route.Connection))
	require.Zero(t, generation.sourceEpoch[request.Route.Connection])
}

type authorityRemovalGate struct {
	authorityFileStore
	target      string
	beforeGuard bool
	entered     chan struct{}
	release     chan struct{}
}

func (g authorityRemovalGate) Stat(path string) (fs.FileInfo, error) {
	if g.beforeGuard && g.target == path {
		close(g.entered)
		<-g.release
	}
	return g.authorityFileStore.Stat(path)
}

func (g authorityRemovalGate) Remove(path string) error {
	if !g.beforeGuard && g.target == path {
		close(g.entered)
		<-g.release
	}
	return g.authorityFileStore.Remove(path)
}

func TestCatalogAuthorityReturnAcrossRemovalFence(t *testing.T) {
	t.Run("staging permits a superseding observation", func(t *testing.T) {
		testCatalogAuthorityReturnAcrossRemovalFence(t, true)
	})
	t.Run("namespace mutation excludes an unchanged plan", func(t *testing.T) {
		testCatalogAuthorityReturnAcrossRemovalFence(t, false)
	})
}

func testCatalogAuthorityReturnAcrossRemovalFence(t *testing.T, beforeGuard bool) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	epoch := bindingTestEpoch(t)
	original := bindingTestCatalog(t, epoch, "original", "hint")
	withdrawn := bindingTestCatalog(t, epoch, "withdrawn", "hint")
	withdrawn.Types = []resourcev2.ResourceType{}
	catalog := original
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	}})
	request := bindingTestRequest()
	ctx := testInvocationContext()
	initial, err := ctrl.ResolveTarget(ctx, "p1", request)
	require.NoError(t, err)
	initialDisk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	resolver := ctrl.finite.authorities["p1"]
	gate := authorityRemovalGate{
		authorityFileStore: resolver.root, target: authorityRoutePath(authorityConnection{"p1", request.Route.Connection}),
		beforeGuard: beforeGuard, entered: make(chan struct{}), release: make(chan struct{}),
	}
	resolver.root = gate
	resume := sync.OnceFunc(func() { close(gate.release) })
	defer resume()

	catalog = withdrawn
	removed := make(chan error, 1)
	go func() {
		_, _, observeErr := ctrl.ObserveCatalog(ctx, "p1", request.Route)
		removed <- observeErr
	}()
	select {
	case <-gate.entered:
	case observeErr := <-removed:
		t.Fatalf("withdrawal did not reach removal: %v", observeErr)
	case <-time.After(time.Second):
		t.Fatal("withdrawal did not reach removal")
	}
	catalog = original
	type result struct {
		authority string
		err       error
	}
	returned := make(chan result, 1)
	go func() {
		admission, restored, acquireErr := ctrl.routeCatalog(ctx, "p1", request.Route)
		if acquireErr != nil {
			returned <- result{authority: "", err: acquireErr}
			return
		}
		var expected *observedSearchCatalog
		if !beforeGuard {
			ctrl.pluginsMu.RLock()
			stamp := admission.generation.catalogBindings[request.Route.Connection].stamp()
			ctrl.pluginsMu.RUnlock()
			expected = &stamp
		}
		set, resolveErr := ctrl.resolveCatalogAuthoritySet(ctx, "p1", request.Route, restored, admission, expected)
		returned <- result{set.byType[request.Type].Authority, resolveErr}
	}()
	var attempt result
	select {
	case attempt = <-returned:
	case <-time.After(time.Second):
		t.Fatal("catalog read waited on a parked authority write")
	}
	resume()
	var removalErr error
	select {
	case removalErr = <-removed:
	case <-time.After(time.Second):
		t.Fatal("authority write did not finish")
	}
	if beforeGuard {
		require.NoError(t, attempt.err)
		require.Equal(t, initial.Target.Authority, attempt.authority)
		require.ErrorIs(t, removalErr, errCatalogRevisionChanged)
		requireCurrentAuthoritySurvivesRestart(t, ctrl, request.Route, original, attempt.authority, initialDisk)
		return
	}
	require.ErrorIs(t, attempt.err, errAuthorityCatalogConflict)
	require.NoError(t, removalErr)
	replacement, err := ctrl.ResolveTarget(ctx, "p1", request)
	require.NoError(t, err)
	require.NotEqual(t, initial.Target.Authority, replacement.Target.Authority)
	disk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	requireCurrentAuthoritySurvivesRestart(t, ctrl, request.Route, original, replacement.Target.Authority, disk)
}

func TestCatalogAuthorityForegroundWaitHonorsAdmissionDeadline(t *testing.T) {
	for _, tc := range []struct {
		name         string
		atSync       bool
		nativeRebind bool
	}{
		{name: "commit fence held through directory sync", atSync: true},
		{name: "route writer staging"},
		{name: "native retirement waiting for writer", nativeRebind: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.atSync && runtime.GOOS == "windows" {
				t.Skip("Unix-only by nature: Windows syncs no directory (syncStoreDirectory), so no commit is held there")
			}
			testCatalogAuthorityForegroundWaitHonorsAdmissionDeadline(t, tc.atSync, tc.nativeRebind)
		})
	}
}

func testCatalogAuthorityForegroundWaitHonorsAdmissionDeadline(t *testing.T, atSync, nativeRebind bool) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	epoch := bindingTestEpoch(t)
	original := bindingTestCatalog(t, epoch, "original", "hint")
	withdrawn := bindingTestCatalog(t, epoch, "withdrawn", "hint")
	withdrawn.Types = []resourcev2.ResourceType{}
	var catalog atomic.Pointer[resourcev2.Catalog]
	var catalogCalls atomic.Int32
	catalog.Store(&original)
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalogCalls.Add(1)
		return *catalog.Load(), nil
	}})

	request, ctx := bindingTestRequest(), testInvocationContext()
	first, err := ctrl.ResolveTarget(ctx, "p1", request)
	require.NoError(t, err)
	oldDisk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	resolver := ctrl.finite.authorities["p1"]
	store := resolver.root
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	if atSync {
		park := sync.OnceFunc(func() { close(entered); <-release })
		resolver.root = &authorityStoreFault{authorityFileStore: store, beforeOpen: func(name string) {
			if name == authorityRouteDir {
				park()
			}
		}}
	} else {
		resolver.root = authorityRemovalGate{
			authorityFileStore: store, target: authorityRoutePath(authorityConnection{"p1", request.Route.Connection}),
			beforeGuard: true, entered: entered, release: release,
		}
	}
	var pending sync.WaitGroup
	defer func() { resume(); pending.Wait() }()

	catalog.Store(&withdrawn)
	written := make(chan error, 1)
	pending.Go(func() {
		_, _, observeErr := ctrl.ObserveCatalog(ctx, "p1", request.Route)
		written <- observeErr
	})
	select {
	case <-entered:
	case err = <-written:
		t.Fatalf("writer stopped before reaching the gate: %v", err)
	case <-time.After(time.Second):
		t.Fatal("writer did not reach the gate")
	}

	if nativeRebind {
		rotated := bindingTestCatalog(t, bindingTestEpoch(t), "rotated", "hint")
		catalog.Store(&rotated)
	}
	calls := catalogCalls.Load()
	waitCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	admitted := make(chan error, 1)
	pending.Go(func() {
		_, _, admitErr := ctrl.admitConnectionCatalog(waitCtx, "p1", request.Route)
		admitted <- admitErr
	})
	select {
	case err = <-admitted:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, calls+1, catalogCalls.Load(), "foreground admission fetched the catalog before its deadline")
	case <-time.After(time.Second):
		t.Fatal("foreground admission waited for the writer after its deadline")
	}

	// Expiring the waiter must never release either of the writer's locks.
	resume()
	select {
	case err = <-written:
	case <-time.After(time.Second):
		t.Fatal("writer did not complete after release")
	}
	resolver.root = store
	if nativeRebind {
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
		require.Equal(t, oldDisk, authorityDiskBytes(t, ctrl, request.Route.Connection), "the expired rebind fenced the staging writer")
		_, _, err = ctrl.admitConnectionCatalog(ctx, "p1", request.Route)
		require.NoError(t, err)
	} else {
		require.NoError(t, err)
		require.Empty(t, authorityDiskBytes(t, ctrl, request.Route.Connection))
		catalog.Store(&original)
	}
	replacement, err := ctrl.ResolveTarget(ctx, "p1", request)
	require.NoError(t, err)
	require.NotEqual(t, first.Target.Authority, replacement.Target.Authority)
}

func TestCatalogBindingReservesCapacityDuringDurableRetirement(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	initial := bindingTestCatalog(t, bindingTestEpoch(t), "initial", "hint")
	rotated := bindingTestCatalog(t, bindingTestEpoch(t), "rotated", "hint")
	var replacement atomic.Bool
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if replacement.Load() {
			return rotated, nil
		}
		return initial, nil
	}})
	first, peer := bindingTestRequest(), bindingTestRequest()
	peer.Route.Connection = "peer"
	ctx := testInvocationContext()
	_, err := ctrl.ResolveTarget(ctx, "p1", first)
	require.NoError(t, err)
	_, err = ctrl.ResolveTarget(ctx, "p1", peer)
	require.NoError(t, err)
	generation := ctrl.plugins["p1"]
	state := generation.catalogBindings[first.Route.Connection]
	state.retired = make(map[string]struct{}, maxAuthorityBindings-3)
	for i := range maxAuthorityBindings - 3 {
		state.retired[fmt.Sprintf("retired-%d", i)] = struct{}{}
	}
	generation.catalogBindings[first.Route.Connection] = state
	resolver := ctrl.finite.authorities["p1"]
	gate := authorityRemovalGate{
		authorityFileStore: resolver.root, target: authorityRoutePath(authorityConnection{"p1", first.Route.Connection}),
		entered: make(chan struct{}), release: make(chan struct{}),
	}
	resolver.root = gate
	resume := sync.OnceFunc(func() { close(gate.release) })
	defer resume()
	replacement.Store(true)
	done := make(chan error, 1)
	go func() {
		_, resolveErr := ctrl.ResolveTarget(ctx, "p1", first)
		done <- resolveErr
	}()
	select {
	case <-gate.entered:
	case <-time.After(time.Second):
		t.Fatal("first binding did not reach durable retirement")
	}
	peerDisk := authorityDiskBytes(t, ctrl, peer.Route.Connection)
	_, err = ctrl.ResolveTarget(ctx, "p1", peer)
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	require.Equal(t, peerDisk, authorityDiskBytes(t, ctrl, peer.Route.Connection))
	resume()
	select {
	case err = <-done:
		require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	case <-time.After(time.Second):
		t.Fatal("first retirement did not complete")
	}
}

func TestCatalogBindingExplicitAdmissionEpochRejectsLateObservation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	a := bindingTestCatalog(t, bindingTestEpoch(t), "nativeA", "hintA")
	catalog := a
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }})
	request := bindingTestRequest()
	_, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	admission, stale, err := ctrl.routeCatalog(testInvocationContext(), "p1", request.Route)
	require.NoError(t, err)
	catalog = bindingTestCatalog(t, bindingTestEpoch(t), "nativeB", "hintA")
	_, err = ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	fresh, err := ctrl.ResolveTarget(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	disk := authorityDiskBytes(t, ctrl, request.Route.Connection)
	// This caller has no sourceEpochKey: only the explicit captured admission
	// can prevent an observation from reacquiring the current route epoch.
	_, err = ctrl.resolveCatalogAuthoritySet(testInvocationContext(), "p1", request.Route, stale, admission, nil)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	requireCurrentAuthoritySurvivesRestart(t, ctrl, request.Route, catalog, fresh.Target.Authority, disk)
}

func TestCatalogBindingChangingSourceRejectsObservation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "nativeA", "hintA")
	registerMockPlugin(ctrl, "p1", &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }})
	request := bindingTestRequest()
	generation := ctrl.plugins["p1"]
	generation.sourceChanging = map[string]bool{request.Route.Connection: true}
	_, err := ctrl.resolveCatalogAuthoritySet(testInvocationContext(), "p1", request.Route, catalog, ctrl.readNow(catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: request.Route.Connection}}), nil)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Empty(t, generation.catalogBindings)
	require.Empty(t, ctrl.finite.authorities)
	require.Empty(t, generation.sourceEpoch)
}

func TestCatalogBindingRestartRetiresUnprovenPersistedAuthorities(t *testing.T) {
	for _, continuity := range []string{"unknown", resourcev2.ContinuityConnectionLocal, resourcev2.ContinuityStableNative} {
		t.Run(continuity, func(t *testing.T) {
			before, _ := newTestControllerWithEmitter(t)
			catalog := bindingTestCatalog(t, bindingTestEpoch(t), "nativeA", "hintA")
			if continuity == "unknown" {
				catalog.Types[0].NativeAuthorityHint = nil
			} else {
				catalog.Types[0].NativeAuthorityHint.Continuity = continuity
			}
			absent := catalog.Types[0]
			absent.Type = "absent-after-restart"
			catalog.Types = append(catalog.Types, absent)
			provider := &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }}
			registerMockPlugin(before, "p1", provider)
			request := bindingTestRequest()
			old, err := before.ResolveTarget(testInvocationContext(), "p1", request)
			require.NoError(t, err)
			missingRequest := request
			missingRequest.Type = absent.Type
			missing, err := before.ResolveTarget(testInvocationContext(), "p1", missingRequest)
			require.NoError(t, err)

			// A new controller uses the actual prior authority store, but no
			// source binding admission state survives the process restart.
			after, _ := newTestControllerWithEmitter(t)
			after.pluginStoreFn = before.pluginStoreFn
			catalog.Types = catalog.Types[:1]
			if continuity == "unknown" {
				// Actual source B replaced A while the host was stopped.
				catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "nativeB")
				require.NoError(t, err)
			}
			var gets atomic.Int32
			provider.mockProvider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
				gets.Add(1)
				return resourcev2.Record{}, nil
			}
			registerMockPlugin(after, "p1", provider)
			rejected, err := after.Get(testInvocationContext(), "p1", HostGetRequest{TargetID: old.TargetID, Request: resourcev2.GetRequest{
				Route: request.Route, Representation: "native", Reference: canonicalTestRecord(old.Target.Provider, old.Target.Authority, request.Type, "id").Reference,
			}})
			require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
			require.Zero(t, gets.Load())
			require.Empty(t, rejected.Key)
			require.Empty(t, rejected.Record.Body.Kind, "restart must not return data under an unproven authority")
			resolver := after.finite.authorities["p1"]
			require.NotNil(t, resolver)
			require.False(t, resolver.Matches("p1", request.Route.Connection, old.Target.Provider, absent.Type, missing.Target.Authority), "restart must retire even types absent from the new catalog")
			fresh, err := after.ResolveTarget(testInvocationContext(), "p1", request)
			require.NoError(t, err)
			require.NotEqual(t, old.Target.Authority, fresh.Target.Authority, "neither unchanged connectionLocal nor a provider stableNative claim proves restart continuity")
			require.Equal(t, resourcev2.ContinuityConnectionLocal, fresh.Authority.Continuity)
		})
	}
}

func TestInventoryCatalogFallbackPreservesNewerPassiveObservation(t *testing.T) {
	type delayedCatalogKey struct{}
	for _, tc := range []struct {
		name     string
		returned bool
		noProof  bool
	}{
		{name: "newer revision"},
		{name: "returned revision", returned: true},
		{name: "uncertified plan", noProof: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, provider := estateTestProvider(t, "route")
			initial := canonicalTestCatalog(estateTestPlugin, estateTestKind)
			delayed := canonicalTestCatalog(estateTestPlugin, estateTestKind)
			delayed.Revision = "r2"
			delayed.Types[0].NativeAuthorityHint = &resourcev2.NativeAuthorityHint{
				Scheme: "fixture", ID: "intermediate", Continuity: resourcev2.ContinuityConnectionLocal,
			}
			newer := canonicalTestCatalog(estateTestPlugin, estateTestKind)
			newer.Revision, newer.Types[0].DisplayName = "r3", "New Pod"
			var current atomic.Pointer[resourcev2.Catalog]
			current.Store(&initial)
			entered, release := make(chan struct{}), make(chan struct{})
			provider.setCatalog(func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				if ctx.Value(delayedCatalogKey{}) != true {
					return *current.Load(), nil
				}
				close(entered)
				select {
				case <-ctx.Done():
					return resourcev2.Catalog{}, ctx.Err()
				case <-release:
					return delayed, nil
				}
			})
			var pages atomic.Int32
			provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				pages.Add(1)
				return estateTestPage(request, "current-pod", nil), nil
			}
			estateTestStart(t, ctrl, "route")
			ctx, run, input := plannedInventoryCatalogRead(t, ctrl, estateTestPolicy(estateTestRule()))
			if tc.noProof {
				run.proof = nil
			}
			ctx, cancel := context.WithCancel(context.WithValue(ctx, delayedCatalogKey{}, true))
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, _, err := ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
				done <- err
			}()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("inventory stopped before fetching its catalog: %v", err)
			}

			owner := invocation.NewScope(invocation.KindWindow)
			foreground := owner.Context(t.Context())
			request := ResolveTargetRequest{Route: input.Request.Target.Route, Type: estateTestKind, Representation: "native"}
			current.Store(&newer)
			target, err := ctrl.ResolveTarget(foreground, estateTestPlugin, request)
			require.NoError(t, err)
			if tc.returned {
				current.Store(&initial)
				target, err = ctrl.ResolveTarget(foreground, estateTestPlugin, request)
				require.NoError(t, err)
			}
			_, err = ctrl.Enumerate(foreground, estateTestPlugin, HostEnumerateRequest{
				TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1},
			})
			require.NoError(t, err)
			search := NewObservedResourceSearch(ctrl, owner)
			scope := ObservedResourceScope{ID: "current-pod"}
			before := searchObserved(t, search, "current-pod", scope).Hits
			require.Len(t, before, 1)

			close(release)
			require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(<-done))
			require.EqualValues(t, 1, pages.Load(), "the retired plan must not dispatch a page")
			after := searchObserved(t, search, "current-pod", scope).Hits
			require.Len(t, after, 1, "the delayed catalog must not retire current passive evidence")
			require.Equal(t, before[0].AddressKey, after[0].AddressKey)
		})
	}
}

func TestInventoryCatalogFallbackReplansCurrentCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		owner := invocation.NewScope(invocation.KindWindow)
		originalRule, replacementRule := estateTestRule(), estateTestRule()
		replacementRule.ResourceType = "native::Replacement"
		original := canonicalTestCatalog(estateTestPlugin, originalRule.ResourceType)
		replacement := canonicalTestCatalog(estateTestPlugin, replacementRule.ResourceType)
		replacement.Revision = "r2"
		var catalogs atomic.Int32
		provider.setCatalog(func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if caller, ok := invocation.FromContext(ctx); ok && caller.Principal() == owner.Principal() && catalogs.Add(1) > 1 {
				return replacement, nil
			}
			return original, nil
		})
		provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if request.Target.Type != replacementRule.ResourceType {
				t.Errorf("retired type reached the provider: %s", request.Target.Type)
			}
			return estateTestPage(request, "replacement", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(func(string) []EstateInventoryRule {
			return []EstateInventoryRule{originalRule, replacementRule}
		})
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		require.EqualValues(t, 1, report.Resets)
		search := NewObservedResourceSearch(ctrl, owner)
		scope := ObservedResourceScope{ID: "replacement"}
		require.Len(t, searchObserved(t, search, "replacement", scope).Hits, 1)
	})
}
