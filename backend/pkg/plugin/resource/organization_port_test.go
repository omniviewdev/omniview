package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// systems is who is told which system is behind each connection.
type systems struct {
	mu     sync.Mutex
	listed [][]Listed
	seen   [][]link.ConnectionKey
}

func hearSystems(ctrl *controller) *systems {
	s := &systems{}
	ctrl.OnConnectionsListed(func(_ string, listed []Listed) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.listed = append(s.listed, listed)
	})
	ctrl.OnSystemSeen(func(_, _ string, keys []link.ConnectionKey) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.seen = append(s.seen, keys)
	})
	return s
}

func (s *systems) last(t *testing.T) []Listed {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotEmpty(t, s.listed)
	return s.listed[len(s.listed)-1]
}

func (s *systems) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.listed), len(s.seen)
}

func publish(ctrl *controller, generation *pluginState, native, listed []types.Connection) error {
	lock, err := ctrl.profileLocks.take(testInvocationContext(), "plugin")
	if err != nil {
		return err
	}
	defer lock.release()
	return ctrl.publishListedConnections(testInvocationContext(), "plugin", generation, native, listed)
}

func TestAListingIsToldBeforeAnybodyCanReadIt(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider()
	registerMockPlugin(ctrl, "plugin", provider)
	key := link.ConnectionKey{Kind: link.KindHTTPOrigin, Value: "https://a.example.com"}
	connection := types.Connection{ID: "c", Name: "prod", FormerIDs: types.FormerIDs{"was-c"}, Target: "t1", Keys: []link.ConnectionKey{key}}
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{connection}, nil }
	var told []Listed
	ctrl.OnConnectionsListed(func(pluginID string, listed []Listed) {
		assert.Equal(t, "plugin", pluginID)
		over, end := context.WithCancel(t.Context())
		end()
		_, err := ctrl.profileLocks.take(over, pluginID)
		require.Error(t, err, "a second listing could overtake this one")
		assert.Empty(t, ctrl.getConnections("plugin"), "the listing is published already")
		assert.Empty(t, emitter.EventsWithKey("plugin/connection/sync"))
		told = listed
	})

	_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])

	require.NoError(t, err)
	assert.Equal(t, []Listed{{ID: "c", Name: "prod", Former: []string{"was-c"}, Target: "t1", Keys: []link.ConnectionKey{key}}}, told)
	assert.Len(t, ctrl.getConnections("plugin"), 1)
}

// What the plugin reads itself is not the system that a profile of a person has the connection reach.
func TestAProfileThatHidesASystemSaysSo(t *testing.T) {
	key := []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: "https://a.example.com"}}
	profile := func(id, endpoint string) types.Connection {
		c := profileTestConnection(id, endpoint)
		c.Name = "typed name"
		return c
	}
	stating := func(c types.Connection) types.Connection {
		c.Name, c.Target, c.Keys = "own name", "t1", key
		return c
	}
	silent := profileTestConnection("silent", "A")
	native := []types.Connection{stating(profileTestConnection("changed", "A")), stating(profileTestConnection("renamed", "A")), silent, profileTestConnection("rerouted", "A")}
	renamed := profile("renamed", "A")
	kept := renamed
	kept.Target, kept.Keys = "t1", key
	laid := []types.Connection{profile("changed", "B"), renamed, profile("silent", "A"), profile("rerouted", "B"), profile("added", "B")}
	out := listedOf(native, []types.Connection{profile("changed", "B"), kept, profile("silent", "A"), profile("rerouted", "B"), profile("added", "B")}, laid)

	hidden := map[string]bool{}
	for _, one := range out {
		hidden[one.ID] = !one.Override.IsZero()
		if hidden[one.ID] {
			assert.Empty(t, one.Target)
			assert.Empty(t, one.Keys)
		}
	}
	assert.Equal(t, map[string]bool{"changed": true, "renamed": false, "silent": false, "rerouted": true, "added": true}, hidden)
	assert.Equal(t, "own name", out[0].Name)
	assert.Equal(t, "t1", out[1].Target)
	again := listedOf(native, []types.Connection{profile("changed", "C")}, []types.Connection{profile("changed", "C")})
	assert.NotEqual(t, out[0].Override, again[0].Override, "another way is told apart")

	secret := func(held map[string]any) Listed {
		with := profile("changed", "B")
		with.SetSensitiveData(held)
		return listedOf(native, []types.Connection{with}, []types.Connection{with})[0]
	}
	one, two, none := secret(map[string]any{"token": "one"}), secret(map[string]any{"token": "two"}), secret(nil)
	assert.Equal(t, one.Override, two.Override, "what is stored says nothing of a secret")
	assert.NotEqual(t, one.Override, none.Override, "but that there is one")
	assert.NotEqual(t, one.Secrets, two.Secrets)
}

func TestASavedProfileAndItsResetAreTold(t *testing.T) {
	native := profileTestConnection("native", "A")
	native.Target = "t1"
	h := newBindingHarness(t, native)
	heard := hearSystems(h.ctrl)
	_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, profileTestConnection("native", "B"), nil)
	require.NoError(t, err)
	told := heard.last(t)
	require.Len(t, told, 1)
	assert.Empty(t, told[0].Target)
	assert.False(t, told[0].Override.IsZero())
	_, err = h.ctrl.ResetConnectionProfile(testInvocationContext(), failurePlugin, "native")
	require.NoError(t, err)
	told = heard.last(t)
	assert.Equal(t, "t1", told[0].Target)
	assert.True(t, told[0].Override.IsZero())
}

func TestAListingOfARetiredProcessIsNotTold(t *testing.T) {
	listed := []types.Connection{{ID: "c", Target: "t1"}}
	for name, retire := range map[string]func(t *testing.T, ctrl *controller){
		"another process runs": func(_ *testing.T, ctrl *controller) {
			registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
		},
		"the plugin stopped": func(t *testing.T, ctrl *controller) {
			require.NoError(t, ctrl.OnPluginStop("plugin", config.PluginMeta{}))
		},
		"its context ended": func(_ *testing.T, ctrl *controller) { ctrl.plugins["plugin"].cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
			heard := hearSystems(ctrl)
			earlier := ctrl.plugins["plugin"]
			require.NoError(t, publish(ctrl, earlier, nil, listed))
			retire(t, ctrl)

			require.Error(t, publish(ctrl, earlier, nil, []types.Connection{{ID: "c", Target: "t2"}}))

			told, _ := heard.counts()
			assert.Equal(t, 1, told)
			assert.Equal(t, "t1", heard.last(t)[0].Target)
		})
	}
}

func TestAListingSaysWhichVersionOfThePluginMadeIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	heard := hearSystems(ctrl)
	provider := connectionOverlayTestProvider(types.Connection{ID: "c", Target: "t1"})
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		return []types.Connection{{ID: "c", Target: "t1"}}, nil
	}
	provider.LoadConnectionsFunc = provider.ListConnectionsFunc
	meta := defaultMeta()
	meta.Version = "1.2.3"
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]any{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart("plugin", meta, backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("plugin", meta)) })
	_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)

	assert.Equal(t, "1.2.3", heard.last(t)[0].Version)
}

func TestAListingThatFailedIsNotTold(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider()
	registerMockPlugin(ctrl, "plugin", provider)
	heard := hearSystems(ctrl)
	provider.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("the file is half written") }

	_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "plugin", provider, ctrl.plugins["plugin"])

	require.Error(t, err)
	told, _ := heard.counts()
	assert.Zero(t, told, "an empty list would say that every connection is gone")
}

const clusterUID = "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"

// signsIn has the catalogs of a connected plugin declare these keys.
func signsIn(r *reaching, kinds []link.KindSpec, keys ...link.ConnectionKey) {
	catalogOf := lifecycleTestCatalog("objects")
	r.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := catalogOf(ctx, request)
		catalog.Provider, catalog.KeyKinds, catalog.ConnectionKeys = "plugin", kinds, keys
		return catalog, err
	})
}

func TestASignInTellsTheKeysThatOneSystemAloneHas(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	heard := hearSystems(ctrl)
	r := newReaching(t, ctrl, "one")
	signsIn(r, []link.KindSpec{
		{Name: "plugin.serial", Form: link.FormLower, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong},
		{Name: "plugin.zone", Form: link.FormLower, Prefix: "", Cardinality: link.Shared, Strength: link.Strong},
	},
		link.ConnectionKey{Kind: link.KindK8sCluster, Value: "7D1E1A54-8BB3-4B1A-9F4A-0B6F5C2D3E10"},
		link.ConnectionKey{Kind: link.KindHTTPOrigin, Value: "https://a.example.com"},
		link.ConnectionKey{Kind: "plugin.serial", Value: "ABC"},
		link.ConnectionKey{Kind: "plugin.zone", Value: "eu"})
	r.says(t, "one", "one")
	r.untilKept()

	_, _, err := ctrl.routeCatalog(testInvocationContext(), "plugin", resourcev2.AccessRoute{Connection: "route"})

	require.NoError(t, err)
	heard.mu.Lock()
	defer heard.mu.Unlock()
	require.NotEmpty(t, heard.seen, "the catalog that the host reads for itself is one too")
	assert.Equal(t, []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: clusterUID}, {Kind: "plugin.serial", Value: "abc"}}, heard.seen[len(heard.seen)-1])
}

// The client of the earlier system can still answer after the listing says another one. Its id is not of the new system.
func TestWhatTheEarlierSystemAnswersIsNotToldOfTheNextOne(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	heard := hearSystems(ctrl)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	_, _, err := ctrl.routeCatalog(testInvocationContext(), "plugin", resourcev2.AccessRoute{Connection: "route"})
	require.NoError(t, err)
	generation := ctrl.plugins["plugin"]
	admitted := func() catalogAdmission {
		ctrl.pluginsMu.RLock()
		defer ctrl.pluginsMu.RUnlock()
		return catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: "route", Epoch: generation.sourceEpoch["route"]}}
	}
	// told says whether a catalog of that admission is, by an id that no other one has.
	order := uint64(math.MaxUint64)
	told := func(admission catalogAdmission, id string) bool {
		key := link.ConnectionKey{Kind: link.KindK8sCluster, Value: id}
		catalog := resourcev2.Catalog{Provider: "plugin", ConnectionKeys: []link.ConnectionKey{key}}
		ctrl.tellSystemSeen(testInvocationContext(), "plugin", "route", admission, &catalog, order)
		heard.mu.Lock()
		defer heard.mu.Unlock()
		return slices.ContainsFunc(heard.seen, func(keys []link.ConnectionKey) bool { return slices.Contains(keys, key) })
	}
	before := admitted()
	require.True(t, told(before, clusterUID))

	ctrl.pluginsMu.Lock()
	generation.sourceEpoch = map[string]uint64{"route": before.epoch.Epoch + 1}
	ctrl.pluginsMu.Unlock()
	assert.False(t, told(before, "00000000-0000-4000-8000-000000000001"), "it was asked for before the connection changed")
	assert.True(t, told(admitted(), "00000000-0000-4000-8000-000000000002"))

	ctrl.presentationMu.Lock()
	order = ctrl.hintRoutes[schemaRoute{pluginID: "plugin", connection: "route"}].order - 1
	ctrl.presentationMu.Unlock()
	assert.False(t, told(admitted(), "00000000-0000-4000-8000-000000000004"), "a read that began later was here first")
	order = math.MaxUint64

	r.says(t, "two", "two")
	require.True(t, ctrl.targetMoved("plugin", "route"))
	assert.False(t, told(admitted(), "00000000-0000-4000-8000-000000000003"), "the connection waits for a person")
}

// What a person accepted is kept as a digest in the files of the plugins: one that is made in another way holds every connection.
func TestTheDigestOfATargetIsTheOneOfTheFilesThatAreThere(t *testing.T) {
	targets := targetsOf([]types.Connection{{ID: "c", Target: "sha256:0a1b2c"}, {ID: "silent"}})
	assert.Equal(t, map[string]string{"c": "7f0e0a119e7339e8714c9d09c863de17"}, targets)
	assert.Equal(t, systemdigest.Of("sha256:0a1b2c").Hex(), targets["c"])
}

func TestEachObserverOfRemovalsIsTold(t *testing.T) {
	h := newBindingHarness(t)
	manualConnection(t, h, "route", "one")
	first, second := hearRemovals(h.ctrl), hearRemovals(h.ctrl)
	first.fail = errors.New("disk")

	require.Error(t, h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "route"))

	for _, heard := range []*removals{first, second} {
		gone, saved := heard.heard()
		assert.Equal(t, []string{"route"}, gone)
		assert.Equal(t, gone, saved)
	}
}

// A window is told of the connections of every plugin, whatever one of them does.
func TestAPluginThatFailsHidesNoConnectionOfAnother(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "fails", &readinessTestProvider{mockProvider: &mockProvider{}, statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resourcev2.NewError("INTERNAL", "no")
	}})
	registerMockPlugin(ctrl, "answers", &readinessTestProvider{mockProvider: &mockProvider{}, statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}})
	ctrl.connections["fails"] = []types.Connection{{ID: "c", Name: "c"}}
	ctrl.connections["answers"] = []types.Connection{{ID: "d", Name: "d"}}

	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	require.Len(t, states["fails"], 1)
	assert.Equal(t, types.ConnectionStatusFailed, states["fails"][0].Readiness)
	require.NotNil(t, states["fails"][0].ReadinessError)
	assert.True(t, states["fails"][0].Unanswered, "no start failed")
	require.Len(t, states["answers"], 1)
	assert.Equal(t, types.ConnectionStatusConnected, states["answers"][0].Readiness)
	assert.False(t, states["answers"][0].Unanswered)

	found, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "")
	require.NoError(t, err)
	assert.NotContains(t, found, "fails", "nothing is known to be ready there")
	assert.Contains(t, found, "answers")
}

// A person can sign in whether the plugin answers for the state or not.
func TestAPluginThatFailsHidesNoLoginThatIsRefused(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "fails", &readinessTestProvider{mockProvider: &mockProvider{}, statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resourcev2.NewError("INTERNAL", "no")
	}})
	ctrl.connections["fails"] = []types.Connection{{ID: "start", Name: "a"}, {ID: "since", Name: "b"}}
	refused := func() *apperror.AppError { return apperror.ForResource(resourcev2.NewError("UNAUTHORIZED", ""), "") }
	start, since := refused(), refused()
	ctrl.startFailures = map[string]map[string]*apperror.AppError{"fails": {"start": start}}
	ctrl.health.entries = map[healthKey]*healthEntry{{"fails", "since"}: {lost: since}}

	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	require.Len(t, states["fails"], 2)
	assert.Same(t, start, states["fails"][0].ReadinessError)
	assert.Same(t, since, states["fails"][1].ReadinessError, "its login is refused since it was started")
}

func TestAListingThatFailsAndARenameAreTold(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(types.Connection{ID: "c", Name: "c"})
	registerMockPlugin(ctrl, "plugin", provider)
	var unread, renamed []string
	ctrl.OnConnectionsUnread(func(plugin string) { unread = append(unread, plugin) })
	ctrl.OnConnectionRenamed(func(plugin string) {
		assert.Equal(t, "mine", ctrl.displayedName(plugin, "c", "c"), "the host says the new name already")
		renamed = append(renamed, plugin)
	})
	fails := false
	native := provider.NativeConnectionsFunc
	provider.NativeConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		if fails {
			return nil, errors.New("no")
		}
		return native(ctx)
	}
	_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	assert.Empty(t, unread)
	require.Len(t, ctrl.getConnections("plugin"), 1)
	require.NoError(t, ctrl.RenameConnection(testInvocationContext(), "plugin", "c", "mine"))
	assert.Equal(t, []string{"plugin"}, renamed)
	fails = true
	_, err = ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.Error(t, err)
	assert.Equal(t, []string{"plugin"}, unread)
}

// The host gave up waiting for a listing and goes on with the list that it has. Only a list that is emptied is told as not read.
func TestAListThatIsKeptIsNotToldAsUnread(t *testing.T) {
	ctrl := newTestController()
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	generation := ctrl.plugins["plugin"]
	stays, taken := types.Connection{ID: "stays"}, types.Connection{ID: "taken"}
	unread := 0
	ctrl.OnConnectionsUnread(func(string) { unread++ })

	ctrl.connections["plugin"] = []types.Connection{stays}
	ctrl.settleFailedList("plugin", generation, true, []types.Connection{stays, taken}, []types.Connection{stays, taken})
	assert.Len(t, ctrl.getConnections("plugin"), 2, "what the failed change took out is back")
	assert.Zero(t, unread)

	ctrl.settleFailedList("plugin", generation, false, nil, nil)
	assert.Empty(t, ctrl.getConnections("plugin"))
	assert.Equal(t, 1, unread)
}

func TestALoginAloneHidesASystemAndARenameAloneDoesNot(t *testing.T) {
	native := profileTestConnection("silent", "A")
	native.Data["port"] = float64(6443)
	saved := func(port any, secrets map[string]any) Listed {
		with := profileTestConnection("silent", "A")
		with.Name = "typed name"
		with.Data["port"] = port
		if secrets != nil {
			with.SetSensitiveData(secrets)
		}
		return listedOf([]types.Connection{native}, []types.Connection{with}, []types.Connection{with})[0]
	}
	assert.True(t, saved(json.Number("6443"), nil).Override.IsZero(), "a rename, as a saved profile is read")
	assert.False(t, saved(float64(6443), map[string]any{"token": "another"}).Override.IsZero(), "another login")
	assert.False(t, saved(float64(6443), map[string]any{}).Override.IsZero(), "a login that was cleared")
}

func TestWhatTheWindowsShowOfAConnectionIsToldWhenItChanges(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider(types.Connection{ID: "a", Name: "a", Labels: map[string]any{"region": "eu"}}, types.Connection{ID: "b", Name: "b"})
	registerMockPlugin(ctrl, "plugin", provider)
	told := 0
	ShownConnectionsOf(ctrl).OnChange(func(plugin string) {
		assert.Equal(t, "plugin", plugin)
		told++
	})
	shown := func() []string {
		var out []string
		ShownConnectionsOf(ctrl).Visit("plugin", func(name string, connection *types.Connection, connected bool) {
			out = append(out, fmt.Sprint(connection.ID, " ", name, " ", connection.Labels["region"], " ", connected))
		})
		return out
	}
	_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
	require.NoError(t, err)
	assert.Positive(t, told)
	assert.Equal(t, []string{"a a eu false", "b b <nil> false"}, shown())
	require.NoError(t, ctrl.RenameConnection(testInvocationContext(), "plugin", "a", "mine"))

	say := func(status types.ConnectionStatusCode) int {
		before := told
		ctrl.emitConnectionStatus(ConnectionStatusPayload{PluginID: "plugin", ConnectionID: "a", Status: string(status)})
		return told - before
	}
	assert.Zero(t, say(types.ConnectionStatusPending), "it was not connected before")
	assert.Equal(t, 1, say(types.ConnectionStatusConnected))
	assert.Zero(t, say(types.ConnectionStatusConnected), "the windows were told so already")
	assert.Equal(t, []string{"a mine eu true", "b b <nil> false"}, shown())
	assert.Equal(t, 1, say(types.ConnectionStatusFailed))
	assert.Equal(t, []string{"a mine eu false", "b b <nil> false"}, shown())

	say(types.ConnectionStatusConnected)
	before := told
	require.NoError(t, ctrl.OnPluginStop("plugin", config.PluginMeta{}))
	assert.Greater(t, told, before)
	assert.Empty(t, shown())
}

func TestAListingTellsWhereAConnectionIsAndNoOtherLabel(t *testing.T) {
	placed := profileTestConnection("placed", "A")
	placed.Labels = map[string]any{"cloud.provider": "aws", "cloud.account.id": "1", "cloud.region": "eu", "connection.kind": "cloud-account", "server": "https://secret"}
	odd := profileTestConnection("odd", "A")
	odd.Labels = map[string]any{"cloud.account.id": 1}
	out := listedOf(nil, []types.Connection{placed, odd}, nil)
	assert.Equal(t, Facts{Provider: "aws", Account: "1", Region: "eu", Kind: "cloud-account"}, out[0].Facts)
	assert.NotContains(t, fmt.Sprintf("%+v", out[0]), "secret")
	assert.Equal(t, Facts{}, out[1].Facts, "a label that is no text says nothing")
}
