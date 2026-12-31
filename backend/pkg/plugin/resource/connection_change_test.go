package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func profileFenceFixture(t *testing.T) (*controller, *mockProvider, ResolvedReference) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(profileTestConnection("route", "A"))
	provider.setCatalog(lifecycleTestCatalog("objects"))
	registerMockPlugin(ctrl, "plugin", provider)
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{profileTestConnection("route", "A")})
	require.NoError(t, err)
	ref, err := ctrl.ResolveReference(testInvocationContext(), "plugin", ResolveReferenceRequest{Route: resourcev2.AccessRoute{Connection: "route"}, Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "record", Representation: "native"})
	require.NoError(t, err)
	return ctrl, provider, ref
}

func TestNoopConnectionRefreshDoesNotRetireBorrowedCalls(t *testing.T) {
	ctrl, provider, _ := profileFenceFixture(t)
	var retired atomic.Int32
	ctrl.AddConnectionChangeHook(func(string, string) { retired.Add(1) })
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{profileTestConnection("route", "A")})
	require.NoError(t, err)
	_, err = ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
	require.NoError(t, err)
	require.Zero(t, retired.Load())
}

// Who borrows the connection is told before the change waits for the starts and stops that run: one of those can be waiting for a borrower.
func TestAProfileChangeEndsTheCallsThatBorrowTheConnection(t *testing.T) {
	ctrl, _, _ := lifecycleCallFixture(t)
	lock, err := ctrl.profileLocks.take(t.Context(), "p1")
	require.NoError(t, err)
	told := make(chan string, 1)
	ctrl.AddConnectionChangeHook(func(_, connection string) { told <- connection })
	save := saveCall(ctrl, "p1", cachedConnection(t, ctrl, "p1", "p1-native"))
	saved := make(chan error, 1)
	go func() { saved <- save() }()
	select {
	case connection := <-told:
		require.Equal(t, "p1-native", connection)
	case <-time.After(callTimeout):
		t.Error("nobody was told while the change waited")
	}
	ctrl.AddConnectionChangeHook(nil)
	lock.release()
	require.NoError(t, <-saved)
}

// Every retirement of a source tells the change hook, outside the resource locks: a native rediscovery and the removal of a watched
// connection advance the source epoch as a stop does, and a question that waits on the borrowed route ends with them.
func TestEverySourceRetirementTellsTheChangeHook(t *testing.T) {
	ctrl, _, _ := profileFenceFixture(t)
	told := make(chan [2]string, 4)
	ctrl.AddConnectionChangeHook(func(plugin, connection string) {
		// The hook reads the controller as the host's own hook may; it runs outside the resource locks, so this cannot deadlock.
		ctrl.pluginsMu.RLock()
		_, running := ctrl.plugins[plugin]
		ctrl.pluginsMu.RUnlock()
		if running {
			told <- [2]string{plugin, connection}
		}
	})
	ctrl.pluginsMu.Lock()
	err := ctrl.invalidateSourceRoutesLocked("plugin", []string{"route"}, false)
	ctrl.pluginsMu.Unlock()
	require.NoError(t, err)
	require.Equal(t, [2]string{"plugin", "route"}, <-told)
}

// A watched list that keeps a connection's id and changes where its client goes retires the route, though no credential source is attached to say so: what was read through it
// before is stale. A change of how the connection is shown retires nothing.
func TestAWatchedConnectionThatPointsElsewhereIsRetired(t *testing.T) {
	ctrl, provider, ref := profileFenceFixture(t)
	listed := profileTestConnection("route", "A")
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{listed}, nil }
	refresh := func() {
		t.Helper()
		_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
		require.NoError(t, err)
	}
	refresh()
	admitted, err := ctrl.AdmitReference(testInvocationContext(), "signals.Read", "plugin", ref.Route, ref.Reference)
	require.NoError(t, err)
	told := make(chan [2]string, 4)
	stop := ctrl.OnCatalogRetired(func(plugin, connection string) { told <- [2]string{plugin, connection} })
	t.Cleanup(stop)

	listed.Name = "another name"
	refresh()
	require.NoError(t, ctrl.ReferenceCurrent(admitted), "a name is not where a client goes")

	listed = profileTestConnection("route", "B")
	refresh()
	require.Error(t, ctrl.ReferenceCurrent(admitted))
	require.Equal(t, [2]string{"plugin", "route"}, <-told)
}

// A refresh or a load that fails empties the list the host holds. The last list that was listed successfully is still what was read through, so a connection that
// points elsewhere, or is gone, when the listing works again is retired all the same.
func TestAWatchedConnectionThatMovedWhileListingFailedIsRetired(t *testing.T) {
	failures := map[string]func(t *testing.T, ctrl *controller, provider *mockProvider){
		"failed refreshes": func(t *testing.T, ctrl *controller, provider *mockProvider) {
			t.Helper()
			listing := provider.ListConnectionsFunc
			provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("listing failed") }
			for range 2 {
				_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
				require.Error(t, err)
			}
			provider.ListConnectionsFunc = listing
		},
		"a failed load": func(_ *testing.T, ctrl *controller, _ *mockProvider) {
			ctrl.settleFailedList("plugin", ctrl.plugins["plugin"], false, nil, nil)
		},
	}
	for name, fail := range failures {
		for after, listedAfter := range map[string][]types.Connection{
			"points elsewhere": {profileTestConnection("route", "B")},
			"is gone":          {},
		} {
			t.Run(name+", then the connection "+after, func(t *testing.T) {
				ctrl, provider, ref := profileFenceFixture(t)
				listed := []types.Connection{profileTestConnection("route", "A")}
				provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return listed, nil }
				refresh := func() {
					t.Helper()
					_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
					require.NoError(t, err)
				}
				refresh()
				admitted, err := ctrl.AdmitReference(testInvocationContext(), "signals.Read", "plugin", ref.Route, ref.Reference)
				require.NoError(t, err)
				fail(t, ctrl, provider)
				require.Empty(t, ctrl.getConnections("plugin"), "the failure emptied the list")

				listed = listedAfter
				refresh()

				require.Error(t, ctrl.ReferenceCurrent(admitted))
			})
		}
	}
}

// What is read of a connection needs no reference of it (a signal of the whole connection), so a connection that left while the list was empty is retired by the
// load that no longer lists it, and not only by a watch.
func TestAConnectionThatALoadNoLongerListsAfterAFailureIsRetired(t *testing.T) {
	failures := map[string]func(t *testing.T, ctrl *controller, provider *mockProvider){
		"a failed refresh": func(t *testing.T, ctrl *controller, provider *mockProvider) {
			t.Helper()
			listing := provider.ListConnectionsFunc
			provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("listing failed") }
			_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])
			require.Error(t, err)
			provider.ListConnectionsFunc = listing
		},
		"a failed load": func(t *testing.T, ctrl *controller, provider *mockProvider) {
			t.Helper()
			loading := provider.LoadConnectionsFunc
			provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("load failed") }
			_, err := ctrl.loadConfiguredConnections(testInvocationContext(), "plugin")
			require.Error(t, err)
			provider.LoadConnectionsFunc = loading
		},
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			ctrl, provider := listedFixture(t, profileTestConnection("route", "A"))
			told := make(chan [2]string, 4)
			ctrl.OnCatalogRetired(func(plugin, connection string) { told <- [2]string{plugin, connection} })
			fail(t, ctrl, provider.mock)
			require.Empty(t, ctrl.getConnections("plugin"), "the failure emptied the list")
			epoch := ctrl.plugins["plugin"].connectionLifecycleEpoch["route"]

			provider.listed = nil
			_, err := ctrl.loadConfiguredConnections(testInvocationContext(), "plugin")
			require.NoError(t, err)

			require.Greater(t, ctrl.plugins["plugin"].connectionLifecycleEpoch["route"], epoch)
			require.Equal(t, [2]string{"plugin", "route"}, <-told)
		})
	}
}

// A connection that was started again while the listing failed is read through what the start answered, and through what was listed before: a listing that agrees with
// only one of them retires it, and so does one that no longer lists it.
func TestAConnectionStartedWhileListingFailedIsJudgedByEveryConfiguration(t *testing.T) {
	for name, test := range map[string]struct {
		started  types.Connection
		route    string
		listed   []types.Connection
		failures int
	}{
		"listed as before the failure": {
			started: profileTestConnection("route", "B"), route: "route", failures: 0,
			listed: []types.Connection{profileTestConnection("route", "A")},
		},
		"listed as it was started": {
			started: profileTestConnection("route", "B"), route: "route", failures: 0,
			listed: []types.Connection{profileTestConnection("route", "B")},
		},
		"gone after a second failure": {
			started: profileTestConnection("other", "A"), route: "other", failures: 1,
			listed: []types.Connection{profileTestConnection("route", "A")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, provider := listedFixture(t, profileTestConnection("route", "A"))
			fail := func() {
				t.Helper()
				listing := provider.mock.ListConnectionsFunc
				provider.mock.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("listing failed") }
				_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider.mock, ctrl.plugins["plugin"])
				require.Error(t, err)
				provider.mock.ListConnectionsFunc = listing
			}
			fail()
			// A start puts the connection it answers in the list, whatever the list held.
			ctrl.connsMu.Lock()
			ctrl.connections["plugin"] = upsertEffectiveConnectionStatus(ctrl.connections["plugin"], test.started)
			ctrl.connsMu.Unlock()
			for range test.failures {
				fail()
			}
			epoch := ctrl.plugins["plugin"].sourceEpoch[test.route]

			provider.listed = test.listed
			_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider.mock, ctrl.plugins["plugin"])
			require.NoError(t, err)

			require.Greater(t, ctrl.plugins["plugin"].sourceEpoch[test.route], epoch)
		})
	}
}

type listedProvider struct {
	mock   *mockProvider
	listed []types.Connection
}

// listedFixture is a plugin whose native list, effective list and load all answer listed, which the host has listed once.
func listedFixture(t *testing.T, listed ...types.Connection) (*controller, *listedProvider) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &listedProvider{mock: connectionOverlayTestProvider(), listed: listed}
	answer := func(context.Context) ([]types.Connection, error) { return slices.Clone(provider.listed), nil }
	provider.mock.ListConnectionsFunc = answer
	provider.mock.NativeConnectionsFunc = answer
	provider.mock.LoadConnectionsFunc = answer
	provider.mock.setCatalog(lifecycleTestCatalog("objects"))
	registerMockPlugin(ctrl, "plugin", provider.mock)
	_, err := ctrl.loadConfiguredConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	return ctrl, provider
}

func fenceGet(ref ResolvedReference) HostGetRequest {
	return HostGetRequest{TargetID: ref.TargetID, Request: resourcev2.GetRequest{Route: ref.Route, Reference: ref.Reference, Representation: ref.Representation}}
}

func waitProfileFence(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("profile fence operation did not settle")
		return nil
	}
}

func TestProfileChangeBlocksNewReadsAndRetiresInFlightGetAndCatalog(t *testing.T) {
	ctrl, provider, ref := profileFenceFixture(t)
	getEntered, getResume := make(chan struct{}), make(chan struct{})
	catalogEntered, catalogResume := make(chan struct{}), make(chan struct{})
	applyEntered, applyResume := make(chan struct{}), make(chan struct{})
	var getRelease, catalogRelease, applyRelease sync.Once
	t.Cleanup(func() {
		getRelease.Do(func() { close(getResume) })
		catalogRelease.Do(func() { close(catalogResume) })
		applyRelease.Do(func() { close(applyResume) })
	})
	var reads, catalogues, hookBegin, hookEnd atomic.Int32
	provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		reads.Add(1)
		close(getEntered)
		<-getResume
		row := canonicalTestRecord(ref.Reference.Address.Provider, request.Reference.Address.Authority, "objects", "record")
		row.Body.Map["endpoint"] = resourcev2.Value{Kind: "string", String: "A"}
		return row, nil
	}
	oldGet := make(chan error, 1)
	oldGetRecord := make(chan viewdata.HostRecord, 1)
	go func() {
		record, err := ctrl.Get(testInvocationContext(), "plugin", fenceGet(ref))
		oldGetRecord <- record
		oldGet <- err
	}()
	<-getEntered
	var blockCatalog atomic.Bool
	blockCatalog.Store(true)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalogues.Add(1)
		if blockCatalog.Load() {
			close(catalogEntered)
			<-catalogResume
		}
		return canonicalTestCatalog(ref.Reference.Address.Provider, "objects"), nil
	})
	oldCatalog := make(chan error, 1)
	go func() {
		_, err := ctrl.ResolveReference(testInvocationContext(), "plugin", ResolveReferenceRequest{Route: ref.Route, Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "record", Representation: "native"})
		oldCatalog <- err
	}()
	<-catalogEntered
	ctrl.SetConnectionChangeHook(func(plugin, route string) func() {
		require.Equal(t, "plugin", plugin)
		require.Equal(t, "route", route)
		// This read lock would deadlock if the external hook ran under the writer.
		ctrl.pluginsMu.RLock()
		require.True(t, ctrl.plugins[plugin].sourceChanging[route])
		require.Greater(t, ctrl.plugins[plugin].sourceEpoch[route], uint64(0))
		ctrl.pluginsMu.RUnlock()
		hookBegin.Add(1)
		return func() {
			root, err := ctrl.pluginStoreFn(plugin)
			require.NoError(t, err)
			state, err := readDesiredConnections(root)
			require.NoError(t, err)
			require.Equal(t, "B", state.Profiles[0].Configuration.Data["endpoint"])
			hookEnd.Add(1)
		}
	})
	provider.ApplyConnectionOverlayFunc = func(_ context.Context, overlay resourcev2.ConnectionOverlay) error {
		close(applyEntered)
		<-applyResume
		provider.connectionOverlayMu.Lock()
		provider.connectionOverlay = overlay
		provider.connectionOverlayMu.Unlock()
		return nil
	}
	change := make(chan error, 1)
	go func() {
		result, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", profileTestConnection("route", "B"), nil)
		if err == nil && !result.Applied {
			err = errors.New("successful save was not applied")
		}
		change <- err
	}()
	<-applyEntered
	beforeCatalogues := catalogues.Load()
	_, err := ctrl.Get(testInvocationContext(), "plugin", fenceGet(ref))
	require.Equal(t, "UNAVAILABLE", requireAppError(t, err).Code)
	_, err = ctrl.ResolveReference(testInvocationContext(), "plugin", ResolveReferenceRequest{Route: ref.Route, Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "record", Representation: "native"})
	require.Equal(t, "UNAVAILABLE", requireAppError(t, err).Code)
	require.Equal(t, int32(1), reads.Load())
	require.Equal(t, beforeCatalogues, catalogues.Load())
	blockCatalog.Store(false)
	catalogRelease.Do(func() { close(catalogResume) })
	getRelease.Do(func() { close(getResume) })
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, waitProfileFence(t, oldGet)).Code)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, waitProfileFence(t, oldCatalog)).Code)
	retired := <-oldGetRecord
	require.Empty(t, retired.Key)
	require.Empty(t, retired.Record.Body.Kind, "retired endpoint A must not reach the caller")
	require.Equal(t, int32(1), hookBegin.Load())
	require.Equal(t, int32(0), hookEnd.Load())
	applyRelease.Do(func() { close(applyResume) })
	require.NoError(t, waitProfileFence(t, change))
	require.Equal(t, int32(1), hookEnd.Load())
	_, err = ctrl.Get(testInvocationContext(), "plugin", fenceGet(ref))
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	require.Equal(t, int32(1), reads.Load(), "old authority must not dispatch against B")
}

func TestProfileRollbackKeepsFenceAndNeverResurrectsOldAuthority(t *testing.T) {
	ctrl, provider, ref := profileFenceFixture(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	rollbackEntered, rollbackResume := make(chan struct{}), make(chan struct{})
	var rollbackRelease sync.Once
	t.Cleanup(func() { rollbackRelease.Do(func() { close(rollbackResume) }) })
	var applies, released atomic.Int32
	ctrl.SetConnectionChangeHook(func(string, string) func() { return func() { released.Add(1) } })
	provider.ApplyConnectionOverlayFunc = func(_ context.Context, overlay resourcev2.ConnectionOverlay) error {
		n := applies.Add(1)
		if n == 1 {
			require.NoError(t, root.MkdirAll(connectionProfileStoreName, 0o700))
		} else {
			close(rollbackEntered)
			<-rollbackResume
		}
		provider.connectionOverlayMu.Lock()
		provider.connectionOverlay = overlay
		provider.connectionOverlayMu.Unlock()
		return nil
	}
	change := make(chan error, 1)
	go func() {
		_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", profileTestConnection("route", "B"), nil)
		change <- err
	}()
	<-rollbackEntered
	_, err = ctrl.Get(testInvocationContext(), "plugin", fenceGet(ref))
	require.Equal(t, "UNAVAILABLE", requireAppError(t, err).Code)
	require.Zero(t, released.Load(), "rollback must retain the metric/source fence")
	rollbackRelease.Do(func() { close(rollbackResume) })
	require.Equal(t, "CONFLICT", requireAppError(t, waitProfileFence(t, change)).Code)
	require.Equal(t, int32(1), released.Load())
	current, err := provider.ListConnections(context.Background())
	require.NoError(t, err)
	require.Equal(t, "A", current[0].Data["endpoint"])
	fresh, err := ctrl.ResolveReference(testInvocationContext(), "plugin", ResolveReferenceRequest{Route: ref.Route, Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "record", Representation: "native"})
	require.NoError(t, err)
	require.NotEqual(t, ref.Reference.Address.Authority, fresh.Reference.Address.Authority)
}

func TestDisplayOnlyProfileRenamePreservesAuthorityAndSourceEpoch(t *testing.T) {
	ctrl, provider, ref := profileFenceFixture(t)
	var began, ended atomic.Int32
	ctrl.SetConnectionChangeHook(func(string, string) func() { began.Add(1); return func() { ended.Add(1) } })
	ctrl.pluginsMu.RLock()
	before := ctrl.plugins["plugin"].sourceEpoch["route"]
	ctrl.pluginsMu.RUnlock()
	connection := profileTestConnection("route", "A")
	connection.Name = "new display name"
	result, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", connection, nil)
	require.NoError(t, err)
	require.True(t, result.Applied)
	ctrl.pluginsMu.RLock()
	after := ctrl.plugins["plugin"].sourceEpoch["route"]
	ctrl.pluginsMu.RUnlock()
	require.Equal(t, before, after)
	fresh, err := ctrl.ResolveReference(testInvocationContext(), "plugin", ResolveReferenceRequest{Route: ref.Route, Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "record", Representation: "native"})
	require.NoError(t, err)
	require.Equal(t, ref.Reference.Address.Authority, fresh.Reference.Address.Authority)
	actual, err := provider.ListConnections(context.Background())
	require.NoError(t, err)
	require.Equal(t, "new display name", actual[0].Name)
	require.Equal(t, int32(1), began.Load())
	require.Equal(t, int32(1), ended.Load())
}

func TestDiscoveryAndOverlayReplayKeepOuterConfigurationFence(t *testing.T) {
	ctrl, provider, ref := profileFenceFixture(t)
	loadEntered, loadResume := make(chan struct{}), make(chan struct{})
	overlayEntered, overlayResume := make(chan struct{}), make(chan struct{})
	var loadRelease, overlayRelease sync.Once
	t.Cleanup(func() {
		loadRelease.Do(func() { close(loadResume) })
		overlayRelease.Do(func() { close(overlayResume) })
	})
	var sourceMu sync.Mutex
	source := profileTestConnection("route", "A")
	provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		sourceMu.Lock()
		defer sourceMu.Unlock()
		return []types.Connection{source}, nil
	}
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		close(loadEntered)
		<-loadResume
		sourceMu.Lock()
		defer sourceMu.Unlock()
		source = profileTestConnection("route", "B")
		return []types.Connection{source}, nil
	}
	provider.ApplyConnectionOverlayFunc = func(_ context.Context, overlay resourcev2.ConnectionOverlay) error {
		close(overlayEntered)
		<-overlayResume
		provider.connectionOverlayMu.Lock()
		provider.connectionOverlay = overlay
		provider.connectionOverlayMu.Unlock()
		return nil
	}
	var began, ended, reads atomic.Int32
	ctrl.SetConnectionChangeHook(func(string, string) func() { began.Add(1); return func() { ended.Add(1) } })
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		reads.Add(1)
		return resourcev2.Record{}, errors.New("must not dispatch")
	}
	done := make(chan error, 1)
	go func() {
		connections, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
		if err == nil && (len(connections) != 1 || connections[0].Data["endpoint"] != "B") {
			err = errors.New("wrong effective source")
		}
		done <- err
	}()
	<-loadEntered
	_, err := ctrl.Get(testInvocationContext(), "plugin", fenceGet(ref))
	require.Equal(t, "UNAVAILABLE", requireAppError(t, err).Code)
	loadRelease.Do(func() { close(loadResume) })
	<-overlayEntered
	require.Equal(t, int32(1), began.Load())
	require.Zero(t, ended.Load())
	_, err = ctrl.Get(testInvocationContext(), "plugin", fenceGet(ref))
	require.Equal(t, "UNAVAILABLE", requireAppError(t, err).Code)
	overlayRelease.Do(func() { close(overlayResume) })
	require.NoError(t, waitProfileFence(t, done))
	require.Zero(t, reads.Load())
	require.Equal(t, int32(1), ended.Load())
}

func TestStopCannotOverlapProfileMutationOrReleaseItsMetricFence(t *testing.T) {
	ctrl, provider, _ := profileFenceFixture(t)
	applyEntered, applyResume := make(chan struct{}), make(chan struct{})
	var applyRelease sync.Once
	t.Cleanup(func() { applyRelease.Do(func() { close(applyResume) }) })
	provider.ApplyConnectionOverlayFunc = func(_ context.Context, overlay resourcev2.ConnectionOverlay) error {
		close(applyEntered)
		<-applyResume
		provider.connectionOverlayMu.Lock()
		provider.connectionOverlay = overlay
		provider.connectionOverlayMu.Unlock()
		return nil
	}
	stopEntered := make(chan struct{})
	provider.StopConnectionFunc = func(context.Context, string) (types.Connection, error) {
		close(stopEntered)
		return profileTestConnection("route", "B"), nil
	}
	var blocked atomic.Int32
	ctrl.SetConnectionChangeHook(func(string, string) func() { blocked.Add(1); return func() { blocked.Add(-1) } })
	saveDone := make(chan error, 1)
	go func() {
		_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", profileTestConnection("route", "B"), nil)
		saveDone <- err
	}()
	<-applyEntered
	stopDone, stopRequested := make(chan error, 1), make(chan struct{})
	go func() {
		close(stopRequested)
		_, err := ctrl.StopConnection(testInvocationContext(), "plugin", "route")
		stopDone <- err
	}()
	<-stopRequested
	select {
	case <-stopEntered:
		t.Fatal("Stop bypassed the configuration transaction")
	case <-time.After(25 * time.Millisecond):
	}
	require.Equal(t, int32(1), blocked.Load())
	applyRelease.Do(func() { close(applyResume) })
	require.NoError(t, waitProfileFence(t, saveDone))
	require.NoError(t, waitProfileFence(t, stopDone))
	require.Zero(t, blocked.Load())
}

func TestQueuedConnectionSnapshotCannotResurrectDisabledNativeProfile(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	old := profileTestConnection("removed", "old-endpoint")
	old.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{Enabled: true, Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerConnectionDiscovered}, Retry: types.ConnectionAutoConnectRetryNone}
	provider := connectionOverlayTestProvider(old)
	registerMockPlugin(ctrl, "plugin", provider)
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{old})
	require.NoError(t, err)
	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), "plugin", old.ID))
	provider.WatchConnectionsFunc = func(ctx context.Context, stream chan<- []types.Connection) error {
		stream <- []types.Connection{old}
		close(stream)
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctrl.listenForConnectionEvents(ctx, "plugin", provider, ctrl.plugins["plugin"])
	listed, err := ctrl.ListConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	require.Empty(t, listed)
	_, err = ctrl.GetConnection(testInvocationContext(), "plugin", old.ID)
	require.Error(t, err)
	ctrl.autoConnectMu.Lock()
	require.Empty(t, ctrl.autoConnectAttempts)
	ctrl.autoConnectMu.Unlock()
	require.Len(t, emitter.EventsWithKey("plugin/connection/sync"), 1)
}

func TestLoadPublishesBeforeReleasingSerializedConfigurationTransaction(t *testing.T) {
	ctrl, provider, _ := profileFenceFixture(t)
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		return []types.Connection{profileTestConnection("route", "A")}, nil
	}
	releasing, resume := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(resume) }) })
	var hooks atomic.Int32
	ctrl.SetConnectionChangeHook(func(string, string) func() {
		if hooks.Add(1) != 1 {
			return nil
		}
		return func() {
			// Publication must already be complete while both source/metric
			// fences and the profile lock are held, not after helper return.
			ctrl.connsMu.RLock()
			require.Len(t, ctrl.connections["plugin"], 1)
			ctrl.connsMu.RUnlock()
			close(releasing)
			<-resume
		}
	})
	loaded := make(chan error, 1)
	go func() { _, err := ctrl.LoadConnections(testInvocationContext(), "plugin"); loaded <- err }()
	<-releasing
	removed, requested := make(chan error, 1), make(chan struct{})
	go func() { close(requested); removed <- ctrl.RemoveConnection(testInvocationContext(), "plugin", "route") }()
	<-requested
	select {
	case err := <-removed:
		t.Fatalf("mutation bypassed held Load transaction: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(resume) })
	require.NoError(t, waitProfileFence(t, loaded))
	require.NoError(t, waitProfileFence(t, removed))
	listed, err := ctrl.ListConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	require.Empty(t, listed)
	profiles, err := ctrl.ListConnectionProfiles(testInvocationContext(), "plugin")
	require.NoError(t, err)
	require.Equal(t, "disabled", profiles[0].Source)
}

func TestRetiredConnectionListenerCannotBorrowReplacementGeneration(t *testing.T) {
	for _, phase := range []string{"queued-before-fetch", "inflight-fetch"} {
		t.Run(phase, func(t *testing.T) {
			ctrl, emitter := newTestControllerWithEmitter(t)
			old := connectionOverlayTestProvider(profileTestConnection("route", "A"))
			registerMockPlugin(ctrl, "plugin", old)
			generationA := ctrl.plugins["plugin"]
			signal, entered, resume := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var resumeOnce sync.Once
			t.Cleanup(func() { resumeOnce.Do(func() { close(resume) }); generationA.cancel() })
			var reads atomic.Int32
			old.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
				reads.Add(1)
				close(entered)
				<-resume
				return []types.Connection{profileTestConnection("route", "A")}, nil
			}
			old.WatchConnectionsFunc = func(ctx context.Context, stream chan<- []types.Connection) error {
				<-signal
				stream <- []types.Connection{profileTestConnection("route", "A")}
				close(stream)
				<-ctx.Done()
				return ctx.Err()
			}
			done := make(chan error, 1)
			go func() { ctrl.listenForConnectionEvents(generationA.ctx, "plugin", old, generationA); done <- nil }()
			if phase == "inflight-fetch" {
				close(signal)
				<-entered
			}
			ctxB, cancelB := context.WithCancel(context.Background())
			defer cancelB()
			generationB := &pluginState{provider: connectionOverlayTestProvider(profileTestConnection("route", "B")), ctx: ctxB, cancel: cancelB, generationID: "replacement-B"}
			// Match actual replacement ordering: publish B before canceling A.
			ctrl.pluginsMu.Lock()
			ctrl.plugins["plugin"] = generationB
			ctrl.pluginsMu.Unlock()
			ctrl.connsMu.Lock()
			ctrl.connections["plugin"] = []types.Connection{profileTestConnection("route", "B")}
			ctrl.connsMu.Unlock()
			require.NoError(t, generationA.ctx.Err(), "old cancellation must not be the fence")
			if phase == "queued-before-fetch" {
				close(signal)
			}
			resumeOnce.Do(func() { close(resume) })
			require.NoError(t, waitProfileFence(t, done))
			if phase == "queued-before-fetch" {
				require.Zero(t, reads.Load())
			} else {
				require.Equal(t, int32(1), reads.Load())
			}
			listed, err := ctrl.ListConnections(testInvocationContext(), "plugin")
			require.NoError(t, err)
			require.Equal(t, "B", listed[0].Data["endpoint"])
			require.Empty(t, emitter.EventsWithKey("plugin/connection/sync"))
			ctrl.autoConnectMu.Lock()
			require.Empty(t, ctrl.autoConnectAttempts)
			ctrl.autoConnectMu.Unlock()
		})
	}
}

func TestRediscoverConnectionsPublishesNewAndRemovedConnectionsToWindows(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(profileTestConnection("kept", "A"), profileTestConnection("gone", "A"))
	registerMockPlugin(ctrl, "plugin", provider)
	_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	before := len(emitter.EventsWithKey("plugin/connection/sync"))

	discovered := []types.Connection{profileTestConnection("kept", "A"), profileTestConnection("added", "A")}
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return discovered, nil }
	// A real plugin's discovery also replaces the inventory it lists.
	provider.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) { return discovered, nil }
	require.NoError(t, ctrl.RediscoverConnections(testInvocationContext(), "plugin"))

	listed, err := ctrl.ListConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	ids := make([]string, 0, len(listed))
	for _, connection := range listed {
		ids = append(ids, connection.ID)
	}
	require.ElementsMatch(t, []string{"kept", "added"}, ids, "the removed connection is gone and the new one is listed")
	require.Len(t, emitter.EventsWithKey("plugin/connection/sync"), before+1, "the windows are told once")
}

// A discovery that fails leaves the plugin running on the inventory it has: the host keeps listing it, and tells the windows so
// they do not go on showing a list the host has lost.
func TestARediscoveryThatFailsKeepsTheRetainedInventoryAndTellsTheWindows(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(profileTestConnection("kept", "A"))
	registerMockPlugin(ctrl, "plugin", provider)
	_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	before := len(emitter.EventsWithKey("plugin/connection/sync"))
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		return nil, errors.New("discovery failed")
	}

	require.Error(t, ctrl.RediscoverConnections(testInvocationContext(), "plugin"))

	listed, err := ctrl.ListConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	require.Len(t, listed, 1, "the retained inventory is still listed")
	require.Equal(t, "kept", listed[0].ID)
	require.Len(t, emitter.EventsWithKey("plugin/connection/sync"), before+1, "the windows are told what the host lists")
}

// A started connection whose source the rediscovery no longer finds is retired: its credential sources are revoked before
// the new list is published, and it leaves the list.
func TestARediscoveryThatLosesAStartedConnectionRetiresItAndRevokesItsSources(t *testing.T) {
	c1, c2 := listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two")
	h := newBindingHarness(t, c1, c2)
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.startErr("c2"))
	syncs := len(h.emitter.EventsWithKey(failurePlugin + "/connection/sync"))
	var listedWhenRevoked []string
	h.hook.revoke = func(string, []string) {
		for _, connection := range h.ctrl.getConnections(failurePlugin) {
			listedWhenRevoked = append(listedWhenRevoked, connection.ID)
		}
	}
	h.setList(c2)

	require.NoError(t, h.ctrl.RediscoverConnections(testInvocationContext(), failurePlugin))

	require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations())
	require.ElementsMatch(t, []string{"c1", "c2"}, listedWhenRevoked, "the sources were revoked before the new list was published")
	listed, err := h.ctrl.ListConnections(testInvocationContext(), failurePlugin)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, "c2", listed[0].ID)
	require.Empty(t, h.hook.revocations()[1:], "the connection that is still discovered keeps its sources")
	require.Greater(t, len(h.emitter.EventsWithKey(failurePlugin+"/connection/sync")), syncs)
}

// A failed discovery never shows the inventory empty, to the windows or to the relay: whoever is told that it changed reads the
// list the host still holds.
func TestAFailedRediscoveryNeverNotifiesAnEmptyInventory(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(profileTestConnection("kept", "A"))
	registerMockPlugin(ctrl, "plugin", provider)
	_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	var mu sync.Mutex
	var seenEmpty bool
	defer ctrl.OnInventoryChange(func() {
		listed, listErr := ctrl.ListConnections(testInvocationContext(), "plugin")
		mu.Lock()
		defer mu.Unlock()
		if listErr == nil && len(listed) == 0 {
			seenEmpty = true
		}
	})()
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("discovery failed") }

	require.Error(t, ctrl.RediscoverConnections(testInvocationContext(), "plugin"))

	mu.Lock()
	defer mu.Unlock()
	require.False(t, seenEmpty, "a subscriber read an empty inventory after a failed discovery")
}

// The plugin's own watch and the host's rediscovery both run after a setting changes, in either order. A started connection
// that no longer is discovered is retired by whichever comes first, and the second finds nothing left to retire.
func TestADroppedConnectionIsRetiredWhicheverDiscoveryRunsFirst(t *testing.T) {
	c1, c2 := listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two")
	for _, tc := range []struct {
		name  string
		first func(h *bindingHarness)
	}{
		{"the watch refresh first", func(h *bindingHarness) { h.watchRefresh() }},
		{"the rediscovery first", func(h *bindingHarness) {
			require.NoError(t, h.ctrl.RediscoverConnections(testInvocationContext(), failurePlugin))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, c1, c2)
			require.NoError(t, h.startErr("c1"))
			require.NoError(t, h.startErr("c2"))
			epoch, other := h.sourceEpoch("c1"), h.sourceEpoch("c2")
			h.setList(c2)

			tc.first(h)
			require.NoError(t, h.ctrl.RediscoverConnections(testInvocationContext(), failurePlugin))

			require.Greater(t, h.sourceEpoch("c1"), epoch, "the source epoch of the dropped connection moved: its routes were retired")
			require.Equal(t, other, h.sourceEpoch("c2"), "a connection that is still discovered keeps its source")
			listed, err := h.ctrl.ListConnections(testInvocationContext(), failurePlugin)
			require.NoError(t, err)
			require.Len(t, listed, 1)
		})
	}
}
