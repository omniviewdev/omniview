package resource

import (
	"context"
	"encoding/json"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	lifecyclePlugin = "p1"
	lifecycleRoute  = "binding-route"
	// lifecycleClusterFact stands in for a fact about the target itself (for
	// Kubernetes, the kube-system namespace UID). It never changes in these tests.
	lifecycleClusterFact = "cluster-uid-A"
)

// authorityLifecycleFixture drives the real controller through connection
// stop/start, profile edits and a host restart. Its provider behaves like an SDK
// controller: every started native client owns a fresh catalog binding epoch,
// while the target behind the route never changes.
type authorityLifecycleFixture struct {
	t        *testing.T
	ctrl     *controller
	provider *mockProvider
	epoch    atomic.Value
}

// currentEpoch is the catalog binding epoch of the native client that is running now.
func (f *authorityLifecycleFixture) currentEpoch() string {
	f.t.Helper()
	epoch, ok := f.epoch.Load().(string)
	require.True(f.t, ok, "the fixture stores its epoch as a string")
	return epoch
}

// newAuthorityLifecycleFixture builds a controller and a plugin. A non-nil store
// makes the controller reuse that persisted plugin state, as a restarted host does.
func newAuthorityLifecycleFixture(t *testing.T, store func(string) (*appstate.ScopedRoot, error)) *authorityLifecycleFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	if store != nil {
		ctrl.pluginStoreFn = store
	}
	f := &authorityLifecycleFixture{t: t, ctrl: ctrl}
	f.epoch.Store(bindingTestEpoch(t))
	connection := types.Connection{ID: lifecycleRoute, Name: lifecycleRoute, Data: map[string]any{"endpoint": "A"}}
	f.provider = connectionOverlayTestProvider(connection)
	f.provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return bindingTestCatalog(t, f.currentEpoch(), "native", lifecycleClusterFact), nil
	}
	f.provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		f.rotateNativeClient()
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}, nil
	}
	f.provider.StopConnectionFunc = func(context.Context, string) (types.Connection, error) {
		return connection, nil
	}
	registerMockPlugin(ctrl, lifecyclePlugin, f.provider)
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), lifecyclePlugin, []types.Connection{connection})
	require.NoError(t, err)
	return f
}

// rotateNativeClient models the SDK creating a new client, and so a new binding
// epoch, for the same cluster.
func (f *authorityLifecycleFixture) rotateNativeClient() { f.epoch.Store(bindingTestEpoch(f.t)) }

func (f *authorityLifecycleFixture) resolve() (ResolvedReference, error) {
	return f.ctrl.ResolveReference(testInvocationContext(), lifecyclePlugin, ResolveReferenceRequest{
		Route: resourcev2.AccessRoute{Connection: lifecycleRoute}, Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "record", Representation: "native",
	})
}

func (f *authorityLifecycleFixture) mustResolve() ResolvedReference {
	f.t.Helper()
	reference, err := f.resolve()
	require.NoError(f.t, err)
	return reference
}

// persisted returns the authorities the store holds for the route, read from disk.
func (f *authorityLifecycleFixture) persisted() []string {
	f.t.Helper()
	data := authorityDiskBytes(f.t, f.ctrl, lifecycleRoute)
	if len(data) == 0 {
		return nil
	}
	var record authorityRouteRecord
	require.NoError(f.t, json.Unmarshal(data, &record))
	require.Equal(f.t, lifecyclePlugin, record.Plugin)
	require.Equal(f.t, lifecycleRoute, record.Connection)
	authorities := make([]string, 0, len(record.Bindings))
	for _, entry := range record.Bindings {
		authorities = append(authorities, entry.Authority)
	}
	return authorities
}

func (f *authorityLifecycleFixture) saveProfile(name, endpoint string) {
	f.t.Helper()
	connection := types.Connection{ID: lifecycleRoute, Name: name, Data: map[string]any{"endpoint": endpoint}}
	result, err := f.ctrl.SaveConnectionProfile(testInvocationContext(), lifecyclePlugin, connection, nil)
	require.NoError(f.t, err)
	require.True(f.t, result.Applied)
}

// TestAuthorityLifecycleCharacterization pins when the host-issued authority,
// and therefore the canonical address key, changes for one unchanged target. It
// records current behaviour that the durable-identity work must leave alone.
func TestAuthorityLifecycleCharacterization(t *testing.T) {
	f := newAuthorityLifecycleFixture(t, nil)
	_, err := f.ctrl.StartConnection(testInvocationContext(), lifecyclePlugin, lifecycleRoute)
	require.NoError(t, err)
	first := f.mustResolve()
	require.True(t, f.ctrl.finite.authorities[lifecyclePlugin].Matches(lifecyclePlugin, lifecycleRoute, first.Reference.Address.Provider, "objects", first.Reference.Address.Authority))
	require.Equal(t, []string{first.Reference.Address.Authority}, f.persisted(), "the binding is created and persisted by the first catalog observation")

	// A display-only profile edit blocks transient publication but keeps the binding.
	f.saveProfile("renamed", "A")
	renamed := f.mustResolve()
	require.Equal(t, first.AddressKey, renamed.AddressKey, "a display-only profile edit keeps the canonical key")
	require.Equal(t, []string{first.Reference.Address.Authority}, f.persisted())

	// An endpoint edit changes the client configuration: the persisted binding is
	// deleted by the edit itself, before any later observation can issue another.
	f.saveProfile("renamed", "B")
	require.Empty(t, f.persisted(), "an endpoint or credential edit deletes the persisted binding")
	edited := f.mustResolve()
	require.NotEqual(t, first.AddressKey, edited.AddressKey, "the next observation issues a fresh authority")
	require.False(t, f.ctrl.finite.authorities[lifecyclePlugin].Matches(lifecyclePlugin, lifecycleRoute, first.Reference.Address.Provider, "objects", first.Reference.Address.Authority))

	// Stopping deletes the binding even though the native client generation that
	// the catalog reports has not changed yet.
	_, err = f.ctrl.StopConnection(testInvocationContext(), lifecyclePlugin, lifecycleRoute)
	require.NoError(t, err)
	require.Empty(t, f.persisted(), "stop deletes the persisted binding")
	unchangedClient := f.mustResolve()
	require.NotEqual(t, edited.AddressKey, unchangedClient.AddressKey, "stop alone is enough to change the canonical key")

	// Starting creates a new native client, so the catalog reports a new binding
	// epoch and the connection-start admission retires the binding once more.
	_, err = f.ctrl.StartConnection(testInvocationContext(), lifecyclePlugin, lifecycleRoute)
	require.NoError(t, err)
	restartedConnection := f.mustResolve()
	require.NotEqual(t, unchangedClient.AddressKey, restartedConnection.AddressKey)

	// A host restart keeps the persisted binding but no admission state: the first
	// fenced catalog observation retires it and demands a fresh catalog.
	require.Len(t, f.persisted(), 1)
	restarted := newAuthorityLifecycleFixture(t, f.ctrl.pluginStoreFn)
	require.Len(t, restarted.persisted(), 1, "the new process sees the old binding on disk")
	_, err = restarted.resolve()
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err), "the first observation after a restart retires the persisted binding")
	require.Empty(t, restarted.persisted())
	afterRestart := restarted.mustResolve()
	require.NotEqual(t, restartedConnection.AddressKey, afterRestart.AddressKey)
}

func TestAuthorityInvalidationRetryPreservesOnlyCurrentStart(t *testing.T) {
	for _, scenario := range []string{"retry", "stop", "configuration removal", "provider replacement"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAuthorityLifecycleFixture(t, nil)
			ctx := testInvocationContext()
			policy := func(string) []EstateInventoryRule {
				return []EstateInventoryRule{{PluginID: lifecyclePlugin, ResourceType: "objects", Representation: "native"}}
			}
			_, err := f.ctrl.StartConnection(ctx, lifecyclePlugin, lifecycleRoute)
			require.NoError(t, err)
			first := f.mustResolve()
			require.Len(t, f.ctrl.estateInventoryRoutes(policy), 1)

			store, err := f.ctrl.pluginStoreFn(lifecyclePlugin)
			require.NoError(t, err)
			file := authorityRoutePath(authorityConnection{lifecyclePlugin, lifecycleRoute})
			oldBytes := authorityDiskBytes(t, f.ctrl, lifecycleRoute)
			require.NoError(t, store.Remove(file))
			require.NoError(t, store.MkdirAll(file, 0o700))
			f.rotateNativeClient()
			for range 2 {
				_, err = f.resolve()
				require.Error(t, err, "authority retirement must fail while the store cannot be replaced")
				require.Empty(t, f.ctrl.estateInventoryRoutes(policy), "a failed retirement cannot publish readiness")
			}
			if scenario == "configuration removal" {
				// Even if durable cleanup blocks removal of the configured
				// entry, its former start cannot be carried into recovery.
				require.Error(t, f.ctrl.invalidateProfileRoutes(lifecyclePlugin, []string{lifecycleRoute}))
			}
			require.NoError(t, store.Remove(file))
			require.NoError(t, store.WriteFile(file, oldBytes, 0o600))
			switch scenario {
			case "stop":
				_, err = f.ctrl.StopConnection(ctx, lifecyclePlugin, lifecycleRoute)
				require.NoError(t, err)
			case "provider replacement":
				registerMockPlugin(f.ctrl, lifecyclePlugin, f.provider)
			}

			_, err = f.resolve()
			require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err), "recovery must reacquire under the new binding")
			require.Empty(t, f.persisted(), "successful recovery retired the old authority durably")
			fresh := f.mustResolve()
			require.NotEqual(t, first.Reference.Address.Authority, fresh.Reference.Address.Authority)
			if scenario == "retry" {
				require.Len(t, f.ctrl.estateInventoryRoutes(policy), 1, "inventory must resume without another start")
			} else {
				require.Empty(t, f.ctrl.estateInventoryRoutes(policy), "retired starts must not resume")
			}
		})
	}
}

func TestAuthorityCatalogRetryAdmitsReconciledBinding(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not flush read-only directory handles")
	}
	f := newAuthorityLifecycleFixture(t, nil)
	first := f.mustResolve()
	f.provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return bindingTestCatalog(t, f.currentEpoch(), "new-hint", lifecycleClusterFact+"-new"), nil
	}
	resolver := f.ctrl.finite.authorities[lifecyclePlugin]
	fault := &authorityStoreFault{authorityFileStore: resolver.root, denyOpen: authorityRouteDir}
	resolver.root = fault
	_, err := f.resolve()
	require.Error(t, err)
	persisted := f.persisted()
	require.Len(t, persisted, 1)
	require.NotEqual(t, first.Reference.Address.Authority, persisted[0])
	_, admitted := resolver.Bound(lifecyclePlugin, lifecycleRoute, first.Reference.Address.Provider, "objects")
	require.False(t, admitted)

	fault.denyOpen = ""
	recovered := f.mustResolve()
	require.Equal(t, persisted[0], recovered.Reference.Address.Authority)
}
