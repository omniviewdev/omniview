package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A person can give a connection a name of their own. The host keeps it by itself, in the plugin's store, and says it in every list
// a window reads, in place of the name its source gave: nothing else of the connection is the host's to change, so what the source
// says of the connection goes on being the source's, the connection stays as connected as it was, and what the host last knew of it
// stays. The name is the person's text: it goes to windows and to nothing else.

const (
	namesPlugin = "p"
	namesFact   = "kubernetes.server_version"
)

// namesSource is what the backend of a plugin lists as its connections: a test changes it between two loads.
type namesSource struct {
	mu          sync.Mutex
	connections []types.Connection
}

func (s *namesSource) set(connections ...types.Connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connections = connections
}

func (s *namesSource) load(context.Context) ([]types.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	listed := make([]types.Connection, len(s.connections))
	for i, connection := range s.connections {
		listed[i] = resourcev2.CloneConnection(connection)
	}
	return listed, nil
}

func sourceConnection(id, name, description, server string, labels map[string]any) types.Connection {
	return types.Connection{ID: id, Name: name, Description: description, Data: map[string]any{"server": server}, Labels: labels}
}

// namesHost is a host controller on a real SDK controller that lists what the source says, answers one fact for each connection, and
// counts the clients it makes and destroys.
type namesHost struct {
	ctrl      *controller
	emitter   *recordingEmitter
	created   atomic.Int32
	destroyed atomic.Int32
}

func startNamesHost(t *testing.T, svc *appstate.Service, source *namesSource) *namesHost {
	t.Helper()
	h := &namesHost{}
	at := time.Now().UTC().Truncate(time.Millisecond)
	provider, err := resourcev2.NewController(resourcev2.Config[struct{}]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return resourcev2.Catalog{Provider: "sdk-fixture", Revision: "1", Types: []resourcev2.ResourceType{}, Coverage: resourcev2.Coverage{Kind: "complete"}}, nil
		},
		Lifecycle: &resourcev2.Lifecycle[struct{}]{
			LoadConnections: source.load,
			CreateClient:    func(context.Context, types.Connection) (*struct{}, error) { h.created.Add(1); return &struct{}{}, nil },
			DestroyClient:   func(context.Context, *struct{}) error { h.destroyed.Add(1); return nil },
		},
		ConnectionMetadata: func(context.Context, types.Connection, *struct{}) (resourcev2.ConnectionMetadataUpdate, error) {
			return resourcev2.ConnectionMetadataUpdate{Set: map[string]resourcev2.ConnectionMetadataObservation{
				namesFact: {State: "success", Value: "v1.30.1", ObservedAt: at},
			}, Remove: nil}, nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	backend, err := plugintypes.ComposeNativeBackend(plugintypes.NativeProviders{Resource: provider})
	require.NoError(t, err)
	ctrl, _ := newLastKnownController(t, svc)
	emitter, ok := ctrl.emitter.(*recordingEmitter)
	require.True(t, ok)
	h.ctrl, h.emitter = ctrl, emitter
	ctrl.OnPluginInit(namesPlugin, defaultMeta())
	require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect(namesPlugin, defaultMeta(), backend))
	t.Cleanup(func() { _ = ctrl.OnPluginStop(namesPlugin, defaultMeta()) })
	return h
}

func (h *namesHost) listed(t *testing.T, id string) types.Connection {
	t.Helper()
	return listedByID(t, h.ctrl, namesPlugin, id)
}

func (h *namesHost) readiness(t *testing.T, id string) types.ConnectionStatusCode {
	t.Helper()
	all, err := h.ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	for _, state := range all[namesPlugin] {
		if state.Connection.ID == id {
			return state.Readiness
		}
	}
	require.FailNow(t, "the connection is not in the plugin's list", id)
	return ""
}

// fact is the answer of the plugin's backend about "c1" that the host serves.
func (h *namesHost) fact(t *testing.T) resourcev2.ConnectionMetadataEntry {
	t.Helper()
	got, err := h.ctrl.GetConnectionMetadata(testInvocationContext(), namesPlugin, "c1")
	require.NoError(t, err)
	require.NotNil(t, got.Snapshot)
	return got.Snapshot.Entries[namesFact]
}

func (h *namesHost) awaitFact(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		got, err := h.ctrl.GetConnectionMetadata(testInvocationContext(), namesPlugin, "c1")
		return err == nil && got.Snapshot != nil && got.Snapshot.Entries[namesFact].State == metadataStateCurrent
	}, 10*time.Second, 5*time.Millisecond)
}

func listedByID(t *testing.T, ctrl *controller, plugin, id string) types.Connection {
	t.Helper()
	listed, err := ctrl.ListConnections(testInvocationContext(), plugin)
	require.NoError(t, err)
	for _, connection := range listed {
		if connection.ID == id {
			return connection
		}
	}
	require.FailNow(t, "the connection is not in the plugin's list", id)
	return types.Connection{}
}

// namesOf is what a list of connections calls each of them.
func namesOf(connections []types.Connection) map[string]string {
	names := make(map[string]string, len(connections))
	for _, connection := range connections {
		names[connection.ID] = connection.Name
	}
	return names
}

// syncedNames is what the latest <plugin>/connection/sync event calls each connection.
func syncedNames(t *testing.T, emitter *recordingEmitter, plugin string) map[string]string {
	t.Helper()
	events := emitter.EventsWithKey(plugin + "/connection/sync")
	require.NotEmpty(t, events, "no connection/sync event of %s was emitted", plugin)
	payload, ok := events[len(events)-1].Data[0].([]types.Connection)
	require.True(t, ok, "the payload of a connection/sync event is a list of connections, not %T", events[len(events)-1].Data[0])
	return namesOf(payload)
}

func namesFilePath(t *testing.T, ctrl *controller, plugin string) string {
	t.Helper()
	root, err := ctrl.pluginStoreFn(plugin)
	require.NoError(t, err)
	return root.ResolvePath(connectionNamesStoreName)
}

// storedNames is what the file of a plugin holds; nothing when there is no file.
func storedNames(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}
	}
	require.NoError(t, err)
	var doc struct {
		Version int               `json:"version"`
		Names   map[string]string `json:"names"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	require.Equal(t, 1, doc.Version)
	return doc.Names
}

func writeNamesFile(t *testing.T, ctrl *controller, plugin, content string) string {
	t.Helper()
	path := namesFilePath(t, ctrl, plugin)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// newLoggedController is a controller whose log a test reads. No plugin is started on it.
func newLoggedController(t *testing.T) (*controller, *logtest.RecordingSink) {
	t.Helper()
	sink, logger := recordingLogger()
	svc := appstate.NewTestService(t)
	ctrl, ok := NewController(logger, nil, svc.PluginStore, nil).(*controller)
	require.True(t, ok)
	ctrl.emitter = newRecordingEmitter()
	t.Cleanup(ctrl.Hub.Runs().StopAll)
	t.Cleanup(ctrl.lastKnownMetadata.close)
	return ctrl, sink
}

// startPlugin starts the plugin "p1" as the host does when it loads it, on a backend whose source lists the connections given.
func startPlugin(t *testing.T, ctrl *controller, listed ...types.Connection) {
	t.Helper()
	provider := integrationProvider("pods")
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		loaded := make([]types.Connection, len(listed))
		for i, connection := range listed {
			loaded[i] = resourcev2.CloneConnection(connection)
		}
		return loaded, nil
	}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart(failurePlugin, defaultMeta(), backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop(failurePlugin, defaultMeta())) })
}

// namesLogged is the lines of the log that are about the names the host keeps.
func namesLogged(sink *logtest.RecordingSink) []string {
	var lines []string
	for _, line := range loggedLines(sink) {
		if strings.Contains(line, "connection names") {
			lines = append(lines, line)
		}
	}
	return lines
}

// A question names a connection as a window does, and says that its id is needed where another one is drawn the same.
func TestAQuestionNamesAConnectionByTheNamesAWindowSays(t *testing.T) {
	source := &namesSource{}
	source.set(sourceConnection("c1", "kind-dev", "", "https://one.example.com", nil), sourceConnection("c2", "kind-two", "", "https://two.example.com", nil))
	h := startNamesHost(t, appstate.NewTestService(t), source)
	host := actionHost{ctrl: h.ctrl}
	label, needsID := host.ConsentConnectionLabel(namesPlugin, "c1")
	require.Equal(t, "kind-dev", label)
	require.False(t, needsID)

	require.NoError(t, h.ctrl.RenameConnection(testInvocationContext(), namesPlugin, "c2", "Kind-Dev"))
	for _, id := range []string{"c1", "c2", "gone"} {
		_, needsID = host.ConsentConnectionLabel(namesPlugin, id)
		require.True(t, needsID, id)
	}
	source.set(sourceConnection("c1", "prod", "", "https://one.example.com", nil), sourceConnection("c3", "prod\u200b", "", "https://two.example.com", nil))
	_, err := h.ctrl.LoadConnections(testInvocationContext(), namesPlugin)
	require.NoError(t, err)
	label, needsID = host.ConsentConnectionLabel(namesPlugin, "c1")
	require.Equal(t, "prod", label)
	require.True(t, needsID)
}

func TestARenamedConnectionKeepsItsNameWhileItsSourceChanges(t *testing.T) {
	svc := appstate.NewTestService(t)
	source := &namesSource{}
	first := sourceConnection("c1", "kind-dev", "the dev cluster", "https://old.example.com", map[string]any{"env": "dev"})
	second := sourceConnection("c2", "kind-two", "", "https://two.example.com", nil)
	source.set(first, second)
	h := startNamesHost(t, svc, source)
	ctx := testInvocationContext()
	_, err := h.ctrl.StartConnection(ctx, namesPlugin, "c1")
	require.NoError(t, err)
	h.awaitFact(t)
	factsKept := keptEntries(h.ctrl, namesPlugin, "c1")
	require.Contains(t, factsKept, namesFact)

	require.NoError(t, h.ctrl.RenameConnection(ctx, namesPlugin, "c1", "  North prod "))

	// The name is the person's. What else the list says of the connection is the source's.
	shown := h.listed(t, "c1")
	require.Equal(t, "North prod", shown.Name)
	require.Equal(t, "the dev cluster", shown.Description)
	require.Equal(t, "https://old.example.com", shown.Data["server"])
	require.Equal(t, "kind-two", h.listed(t, "c2").Name)

	// Nothing was done to the connection: no client was made or destroyed, it reads connected, and what was known of it is kept.
	require.EqualValues(t, 1, h.created.Load())
	require.Zero(t, h.destroyed.Load())
	require.Equal(t, types.ConnectionStatusConnected, h.readiness(t, "c1"))
	require.Equal(t, metadataStateCurrent, h.fact(t).State)
	require.Equal(t, factsKept, keptEntries(h.ctrl, namesPlugin, "c1"))

	// The source says other things of the connection: what it labels and describes it with first, and then where it is.
	relabelled := sourceConnection("c1", "kind-dev-renamed", "the dev cluster, moved", "https://old.example.com", map[string]any{"env": "prod"})
	source.set(relabelled, second)
	_, err = h.ctrl.LoadConnections(ctx, namesPlugin)
	require.NoError(t, err)
	shown = h.listed(t, "c1")
	require.Equal(t, "North prod", shown.Name)
	require.Equal(t, "the dev cluster, moved", shown.Description)
	require.Equal(t, map[string]any{"env": "prod"}, shown.Labels)
	require.Equal(t, types.ConnectionStatusConnected, h.readiness(t, "c1"))
	require.EqualValues(t, 1, h.created.Load())

	source.set(sourceConnection("c1", "kind-dev-renamed", "the dev cluster, moved", "https://new.example.com", map[string]any{"env": "prod"}), second)
	_, err = h.ctrl.LoadConnections(ctx, namesPlugin)
	require.NoError(t, err)
	shown = h.listed(t, "c1")
	require.Equal(t, "North prod", shown.Name)
	require.Equal(t, "https://new.example.com", shown.Data["server"])
	require.Equal(t, "North prod", syncedNames(t, h.emitter, namesPlugin)["c1"])

	// An empty name gives the source's own back, the one it says now, and the host keeps nothing.
	require.NoError(t, h.ctrl.RenameConnection(ctx, namesPlugin, "c1", ""))
	require.Equal(t, "kind-dev-renamed", h.listed(t, "c1").Name)
	require.Equal(t, "kind-dev-renamed", syncedNames(t, h.emitter, namesPlugin)["c1"])
	require.Empty(t, storedNames(t, namesFilePath(t, h.ctrl, namesPlugin)))
}

// Every place the host answers a window with a connection says the name, from one place: a list read, a start, a stop, a check, and
// each event that carries a list or a name. The person's name is in none of the others.
func TestEveryAnswerToAWindowSaysTheName(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	h.base.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) { return h.connected(id), nil }
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "zzz north"))
	say := map[string]string{"c1": "zzz north", "c2": "kind-two"}

	lists := []struct {
		exit string
		read func(t *testing.T) map[string]string
	}{
		{"ListConnections", func(t *testing.T) map[string]string {
			listed, err := h.ctrl.ListConnections(ctx, failurePlugin)
			require.NoError(t, err)
			return namesOf(listed)
		}},
		{"ListAllConnections", func(t *testing.T) map[string]string {
			all, err := h.ctrl.ListAllConnections(ctx)
			require.NoError(t, err)
			return namesOf(all[failurePlugin])
		}},
		{"GetAllConnectionStates", func(t *testing.T) map[string]string {
			all, err := h.ctrl.GetAllConnectionStates(ctx)
			require.NoError(t, err)
			names := map[string]string{}
			for _, state := range all[failurePlugin] {
				names[state.Connection.ID] = state.Connection.Name
			}
			return names
		}},
		{"LoadConnections", func(t *testing.T) map[string]string {
			loaded, err := h.ctrl.LoadConnections(ctx, failurePlugin)
			require.NoError(t, err)
			return namesOf(loaded)
		}},
		{"the event of the rename", func(t *testing.T) map[string]string { return syncedNames(t, h.emitter, failurePlugin) }},
		{"the event of a refresh of the source", func(t *testing.T) map[string]string {
			h.emitter.Reset()
			h.watchRefresh()
			return syncedNames(t, h.emitter, failurePlugin)
		}},
	}
	for _, list := range lists {
		t.Run(list.exit, func(t *testing.T) { require.Equal(t, say, list.read(t)) })
	}

	// The list a window reads is in the order its names sort in.
	listed, listErr := h.ctrl.ListConnections(ctx, failurePlugin)
	require.NoError(t, listErr)
	require.Equal(t, []string{"c2", "c1"}, []string{listed[0].ID, listed[1].ID})

	t.Run("StartConnection and its event", func(t *testing.T) {
		started, err := h.ctrl.StartConnection(ctx, failurePlugin, "c1")
		require.NoError(t, err)
		require.Equal(t, "zzz north", started.Connection.Name)
		events := h.statusEvents()
		require.Equal(t, "zzz north", events[len(events)-1].Name)
		other, err := h.ctrl.StartConnection(ctx, failurePlugin, "c2")
		require.NoError(t, err)
		require.Equal(t, "kind-two", other.Connection.Name)
	})
	t.Run("CheckConnection", func(t *testing.T) {
		checked, err := h.ctrl.CheckConnection(ctx, failurePlugin, "c1")
		require.NoError(t, err)
		require.Equal(t, "zzz north", checked.Connection.Name)
	})
	t.Run("StopConnection and its event", func(t *testing.T) {
		stopped, err := h.ctrl.StopConnection(ctx, failurePlugin, "c1")
		require.NoError(t, err)
		require.Equal(t, "zzz north", stopped.Name)
		events := h.statusEvents()
		require.Equal(t, "zzz north", events[len(events)-1].Name)
	})
	t.Run("the event of a start that failed", func(t *testing.T) {
		h.failWith(errors.New("the server did not answer"))
		require.Error(t, h.startErr("c1"))
		events := h.statusEvents()
		require.Equal(t, types.ConnectionStatusFailed, types.ConnectionStatusCode(events[len(events)-1].Status))
		require.Equal(t, "zzz north", events[len(events)-1].Name)
	})
}

// GetAllConnectionStates says a connection's source name only while a person's name is shown in its place: none for a connection nobody
// named, once the name is given back, or for a name typed equal to the source's. No other answer says it: each has the person's name.
func TestAConnectionSaysItsSourceNameOnlyWhileAPersonsNameIsShownInItsPlace(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	require.Empty(t, h.state("c1").SourceName, "nobody named a connection")

	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North prod"))
	require.Equal(t, "kind-dev", h.state("c1").SourceName)
	require.Contains(t, marshalled(t, h.state("c1")), `"sourceName":"kind-dev"`)

	h.setList(listedConnection("c1", "kind-dev-2", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	h.load()
	require.Equal(t, "kind-dev-2", h.state("c1").SourceName, "it follows the source")

	h.base.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) { return h.connected(id), nil }
	answers := map[string]func() (any, error){
		"ListConnections":    func() (any, error) { return h.ctrl.ListConnections(ctx, failurePlugin) },
		"ListAllConnections": func() (any, error) { return h.ctrl.ListAllConnections(ctx) },
		"LoadConnections":    func() (any, error) { return h.ctrl.LoadConnections(ctx, failurePlugin) },
		"GetConnection":      func() (any, error) { return h.ctrl.GetDisplayedConnection(ctx, failurePlugin, "c1") },
		"StartConnection":    func() (any, error) { return h.ctrl.StartConnection(ctx, failurePlugin, "c1") },
		"CheckConnection":    func() (any, error) { return h.ctrl.CheckConnection(ctx, failurePlugin, "c1") },
		"StopConnection":     func() (any, error) { return h.ctrl.StopConnection(ctx, failurePlugin, "c1") },
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			got, err := answer()
			require.NoError(t, err)
			require.NotContains(t, marshalled(t, got), "kind-dev-2")
		})
	}
	for _, key := range []string{failurePlugin + "/connection/sync", EventConnectionStatus} {
		for _, event := range h.emitter.EventsWithKey(key) {
			require.NotContains(t, marshalled(t, event.Data), "kind-dev-2", key)
		}
	}

	for _, typed := range []string{"", "kind-dev-2"} {
		require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", typed))
		require.Empty(t, h.state("c1").SourceName, "typed %q", typed)
	}
}

func TestConnectionNamesSurviveARestartAndAreInTheFirstList(t *testing.T) {
	svc := appstate.NewTestService(t)
	source := &namesSource{}
	source.set(sourceConnection("c1", "kind-dev", "", "https://one", nil), sourceConnection("c2", "kind-two", "", "https://two", nil))
	first := startNamesHost(t, svc, source)
	require.NoError(t, first.ctrl.RenameConnection(testInvocationContext(), namesPlugin, "c1", "North prod"))
	require.NoError(t, first.ctrl.ServiceShutdown())

	restarted := startNamesHost(t, svc, source)
	require.Equal(t, map[string]string{"c1": "North prod", "c2": "kind-two"}, namesOf(listAll(t, restarted.ctrl, namesPlugin)))
	require.Equal(t, map[string]string{"c1": "North prod", "c2": "kind-two"}, syncedNames(t, restarted.emitter, namesPlugin),
		"the event of the start says the names too")
}

func listAll(t *testing.T, ctrl *controller, plugin string) []types.Connection {
	t.Helper()
	listed, err := ctrl.ListConnections(testInvocationContext(), plugin)
	require.NoError(t, err)
	return listed
}

func TestConnectionNamesAreErasedByRemoveConnectionAndByUninstall(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	path := namesFilePath(t, h.ctrl, failurePlugin)
	require.Equal(t, map[string]string{"c1": "North", "c2": "South"}, storedNames(t, path))

	// The connection is removed from the plugin's list and its name goes with it: when it is restored it has the source's.
	require.NoError(t, h.ctrl.RemoveConnection(ctx, failurePlugin, "c1"))
	require.Equal(t, map[string]string{"c2": "South"}, storedNames(t, path))
	_, err := h.ctrl.ResetConnectionProfile(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.Equal(t, "kind-dev", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
	require.Equal(t, "South", listedByID(t, h.ctrl, failurePlugin, "c2").Name)

	// An uninstall, which follows the stop of the plugin, erases its names, in memory and on disk. Nothing writes them until the plugin
	// starts again, and a plugin of the same ID installed again starts with none.
	require.NoError(t, h.ctrl.OnPluginStop(failurePlugin, defaultMeta()))
	require.NoError(t, h.ctrl.OnPluginUninstalled(failurePlugin))
	require.NoFileExists(t, path)
	_, err = h.ctrl.identities.names.set(ctx, failurePlugin, "c2", "East", func() bool { return true })
	require.ErrorIs(t, err, errStoreStopped, "a rename that was on its way when the plugin stopped does not bring the file back")
	require.NoFileExists(t, path)
	h.register()
	h.ctrl.identities.names.start(failurePlugin)
	h.load()
	require.Equal(t, map[string]string{"c1": "kind-dev", "c2": "kind-two"}, namesOf(listAll(t, h.ctrl, failurePlugin)))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North again"))
	require.Equal(t, map[string]string{"c1": "North again"}, storedNames(t, path))
}

func TestAConnectionNameIsChecked(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	path := namesFilePath(t, h.ctrl, failurePlugin)
	rename := func(id, name string) error { return h.ctrl.RenameConnection(ctx, failurePlugin, id, name) }
	long := strings.Repeat("雪", 120)
	family := "\U0001F468\u200d\U0001F469\u200d\U0001F467"
	persian := "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"

	for _, accepted := range []struct{ given, stored string }{
		{"North prod", "North prod"},
		{"  a  b \n", "a  b"},
		{"\u00a0North\u00a0", "North"},
		{long, long},
		{"e\u0301", "\u00e9"},
		{strings.Repeat("e\u0301", 120), strings.Repeat("\u00e9", 120)},
		{family, family},
		{persian, persian},
		{"x", "x"},
	} {
		t.Run(fmt.Sprintf("accepts %q", accepted.given), func(t *testing.T) {
			require.NoError(t, rename("c1", accepted.given))
			require.Equal(t, accepted.stored, listedByID(t, h.ctrl, failurePlugin, "c1").Name)
			require.Equal(t, map[string]string{"c1": accepted.stored}, storedNames(t, path))
		})
	}

	events := h.emitter.CountEvents(failurePlugin + "/connection/sync")
	for _, refused := range []string{
		strings.Repeat("雪", 121), strings.Repeat("e\u0301", 121),
		"SECRET two\nlines", "SECRET tab\there", "SECRET nul\x00", "SECRET del\x7f", "SECRET bell\a",
		"SECRET csi\u009b", "SECRET line\u2028separator", "SECRET paragraph\u2029separator", "SECRET invalid\xffutf8",
		"SECRET \u202eoverride", "SECRET \u2066isolate", "SECRET\u200emark", "SECRET zero\u200bwidth", "\ufeffSECRET",
		"SECRET\u2060joiner", "SECRET soft\u00adhyphen", "SECRET tag\U000E0041",
		"\u3164", "\u2800", "\u200d", "\u0301", "\ufe0f", "   ", " \u00a0\u3000 ", "\u3164 \u3164", "\u115f\u1160", "\uffa0",
	} {
		t.Run(fmt.Sprintf("refuses %q", refused), func(t *testing.T) {
			var app *apperror.AppError
			require.ErrorAs(t, rename("c1", refused), &app)
			require.Equal(t, "INVALID_REQUEST", app.Code)
			require.Equal(t, "Name not accepted", app.Title)
			require.NotEmpty(t, app.Detail)
			require.NotContains(t, app.Error()+app.Detail+app.Title, "SECRET", "an error sentence is the host's and never the person's text")
		})
	}
	t.Run("the length is read before the text is", func(t *testing.T) {
		var app *apperror.AppError
		require.ErrorAs(t, rename("c1", strings.Repeat("\xff", 4097)), &app)
		require.Contains(t, app.Detail, "120 characters", "a name of more than 4 KiB is refused for its length, before its bytes are read as text")
		require.ErrorAs(t, rename("c1", strings.Repeat("\xff", 4096)), &app)
		require.Contains(t, app.Detail, "valid text")
	})
	for _, id := range []string{"", "invalid\xffutf8"} {
		var app *apperror.AppError
		require.ErrorAs(t, rename(id, "North"), &app, "%q", id)
		require.Equal(t, "INVALID_REQUEST", app.Code, "%q", id)
	}
	var missing *apperror.AppError
	require.ErrorAs(t, rename("c9", "North"), &missing)
	require.Equal(t, 404, missing.Status, "a connection the plugin does not list has no name to give")
	h.ctrl.identities.names.start("nobody") // its names are heard of and not stopped: that is a plugin that is not running, not one that is restarting
	require.ErrorAs(t, h.ctrl.RenameConnection(ctx, "nobody", "c1", "North"), &missing)
	require.Equal(t, 404, missing.Status, "nor does a plugin that is not running")

	// A name that was refused changed nothing and told no window.
	require.Equal(t, "x", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
	require.Equal(t, map[string]string{"c1": "x"}, storedNames(t, path))
	require.Equal(t, events, h.emitter.CountEvents(failurePlugin+"/connection/sync"))
}

// A file that cannot be used never costs a window its list: the list says the source's names, one line of the log says why, and the
// next name given is saved over what was left, which is moved aside and not lost.
func TestAnUnusableNamesFileFailsClosedToTheSourceNames(t *testing.T) {
	tooMany := make(map[string]string, 4097)
	for i := range 4097 {
		tooMany[fmt.Sprintf("x%d", i)] = "n"
	}
	tooManyJSON, err := json.Marshal(map[string]any{"version": 1, "names": tooMany})
	require.NoError(t, err)
	deepest := strings.Repeat("[", 10001) + strings.Repeat("]", 10001)
	for _, tc := range []struct{ name, content string }{
		{"not JSON", "not json at all"},
		{"another version", `{"version":2,"names":{"c1":"North"}}`},
		{"a field it does not know", `{"version":1,"names":{"c1":"North"},"colour":"red"}`},
		{"more than one document", `{"version":1,"names":{"c1":"North"}} {"version":1,"names":{}}`},
		{"more names than the host keeps", string(tooManyJSON)},
		{"a value nested past what the decoder reads", `{"version":1,"names":{"c1":"North","c2":` + deepest + `}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, sink := newLoggedController(t)
			path := writeNamesFile(t, ctrl, failurePlugin, tc.content)
			startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"))

			for range 3 {
				require.Equal(t, "kind-dev", listedByID(t, ctrl, failurePlugin, "c1").Name)
			}
			said := namesLogged(sink)
			require.Len(t, said, 1, "one line, however often it is listed")
			require.NotContains(t, said[0], "North", "the file's text is never logged")

			moved, globErr := filepath.Glob(path + ".invalid.*")
			require.NoError(t, globErr)
			require.Len(t, moved, 1)
			require.NoFileExists(t, path)

			require.NoError(t, ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "North prod"))
			require.Equal(t, "North prod", listedByID(t, ctrl, failurePlugin, "c1").Name)
			require.Equal(t, map[string]string{"c1": "North prod"}, storedNames(t, path))
		})
	}
}

// An entry that is not a name is left out, and the others are shown: the file is not moved aside, which would cost a person every name
// for one that a later version of the rules does not keep.
func TestOnlyTheEntriesThatAreNotNamesAreLeftOut(t *testing.T) {
	ctrl, sink := newLoggedController(t)
	names := mustJSON(t, map[string]any{
		"c1": "North", "c2": "two\nlines", "c3": "", "c4": " padded ", "c5": "\u202e", "c6": "雪", "c7": "\u3164", "c8": "e\u0301", "": "no ID",
		"c9": 42, "c10": []string{"x"}, "c11": nil,
	})
	// Valid JSON that a marshaller does not write, and that a decoder reading a value as a number, or as a nest of lists, stops at.
	deep := strings.Repeat("[", 9990) + strings.Repeat("]", 9990)
	path := writeNamesFile(t, ctrl, failurePlugin, `{"version":1,"names":`+strings.TrimSuffix(names, "}")+`,"c12":1e999,"c13":-1e999,"c14":`+deep+`}}`)
	startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c6", "kind-six", "https://six"))

	require.Equal(t, map[string]string{"c1": "North", "c6": "雪"}, ctrl.identities.names.of(failurePlugin))
	require.Equal(t, map[string]string{"c1": "North", "c6": "雪"}, namesOf(listAll(t, ctrl, failurePlugin)))
	said := namesLogged(sink)
	require.Len(t, said, 1)
	require.Contains(t, said[0], "leftOut=13")
	require.NotContains(t, said[0], "North")
	moved, err := filepath.Glob(path + ".invalid.*")
	require.NoError(t, err)
	require.Empty(t, moved)
	require.FileExists(t, path)

	// The next change writes what is kept and nothing else.
	require.NoError(t, ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c6", "Far"))
	require.Equal(t, map[string]string{"c1": "North", "c6": "Far"}, storedNames(t, path))
}

// A file that cannot be read at all (here the name is taken by a directory) is not moved aside and is not replaced: the list says the
// source's names, one line says why however often it is read, and a name given is refused, so that what is there is never lost.
func TestANamesFileThatCannotBeReadIsLeftAlone(t *testing.T) {
	ctrl, sink := newLoggedController(t)
	path := namesFilePath(t, ctrl, failurePlugin)
	require.NoError(t, os.MkdirAll(path, 0o700))
	startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"))

	for range 3 {
		require.Equal(t, "kind-dev", listedByID(t, ctrl, failurePlugin, "c1").Name)
		var app *apperror.AppError
		require.ErrorAs(t, ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "North"), &app)
		require.Equal(t, "UNAVAILABLE", app.Code)
		require.Equal(t, "The name could not be saved", app.Title)
		require.Contains(t, app.Detail, "could not be read")
	}
	require.Len(t, namesLogged(sink), 1)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, info.IsDir())
}

func TestTheNamesOfRenamesAtOnceAreAllKept(t *testing.T) {
	const connections = 8
	listed := make([]types.Connection, connections)
	for i := range listed {
		listed[i] = listedConnection(fmt.Sprintf("c%d", i), fmt.Sprintf("kind-%d", i), "https://one")
	}
	h := newFailureHarness(t, listed...)
	ctx := testInvocationContext()
	var start, done sync.WaitGroup
	start.Add(1)
	// Each connection is renamed twice at once, to two names.
	for i := range connections {
		for _, prefix := range []string{"a", "b"} {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				assert.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, fmt.Sprintf("c%d", i), fmt.Sprintf("%s%d", prefix, i)))
			}()
		}
	}
	start.Done()
	done.Wait()

	// Whichever of the two came last, no rename took another's place in the file: what is listed is what is on disk and what the
	// last event said.
	listedNames := namesOf(listAll(t, h.ctrl, failurePlugin))
	require.Len(t, listedNames, connections)
	for i := range connections {
		id := fmt.Sprintf("c%d", i)
		require.Contains(t, []string{fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i)}, listedNames[id])
	}
	require.Equal(t, listedNames, storedNames(t, namesFilePath(t, h.ctrl, failurePlugin)))
	require.Equal(t, listedNames, syncedNames(t, h.emitter, failurePlugin))
}

func TestARenameDuringARefreshOfTheSourceDoesNotWaitForItAndKeepsBoth(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://old"))
	ctx := testInvocationContext()
	entered, release := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo)
	var once sync.Once
	h.base.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		once.Do(func() { close(entered) })
		<-release
		h.mu.Lock()
		defer h.mu.Unlock()
		return append([]types.Connection(nil), h.listed...), nil
	}
	h.ctrl.pluginsMu.RLock()
	state := h.ctrl.plugins[failurePlugin]
	h.ctrl.pluginsMu.RUnlock()
	browser, ok := state.provider.(resourcev2.ConnectionBrowser)
	require.True(t, ok)
	refreshed := make(chan error, 1)
	go func() {
		_, err := h.ctrl.refreshWatchedConnections(ctx, failurePlugin, browser, state)
		refreshed <- err
	}()
	<-entered

	// The refresh holds the profile lock and waits for the plugin; a rename does not need either.
	renamed := make(chan error, 1)
	go func() { renamed <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North prod") }()
	select {
	case err := <-renamed:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the rename waited for the refresh of the source")
	}
	require.Equal(t, "North prod", listedByID(t, h.ctrl, failurePlugin, "c1").Name)

	h.setList(listedConnection("c1", "kind-dev", "https://new"))
	letGo()
	require.NoError(t, <-refreshed)
	shown := listedByID(t, h.ctrl, failurePlugin, "c1")
	require.Equal(t, "North prod", shown.Name)
	require.Equal(t, "https://new", shown.Data["endpoint"])
	events := h.emitter.EventsWithKey(failurePlugin + "/connection/sync")
	last, ok := events[len(events)-1].Data[0].([]types.Connection)
	require.True(t, ok)
	require.Equal(t, "North prod", last[0].Name, "the last event says the name the person gave")
	require.Equal(t, "https://new", last[0].Data["endpoint"], "and what the source says now")
}

// The name is the person's text, for windows. It is not given to the plugin's backend, which is given every connection it works for
// by the lookup that builds its context (GetConnection, and the profile it applies), nor to what else reads a connection to act on
// it (the connections another plugin borrows, the profile a person edits, the signature that decides to start one again).
func TestTheNameIsNotGivenToThePluginsBackend(t *testing.T) {
	const secret = "SECRET-DISPLAY-NAME"
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	var mu sync.Mutex
	var given []string
	record := func(what string, value any) {
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		mu.Lock()
		defer mu.Unlock()
		given = append(given, what+" "+string(encoded))
	}
	h.base.ApplyConnectionOverlayFunc = func(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
		record("overlay", overlay)
		return h.base.applyConnectionOverlay(ctx, overlay)
	}
	h.base.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		record("start", id)
		return h.connected(id), nil
	}
	h.base.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		record("stop", id)
		return h.connection(id), nil
	}
	h.base.CheckConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		record("check", id)
		return h.connected(id), nil
	}
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", secret))

	_, err := h.ctrl.StartConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	_, err = h.ctrl.CheckConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	_, err = h.ctrl.StopConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	h.watchRefresh()
	// A profile of another connection is applied: the plugin is given the desired profiles, the connection that was named among the
	// connections it lists and not as one of them.
	_, err = h.ctrl.SaveConnectionProfile(ctx, failurePlugin, listedConnection("c2", "kind-two", "https://two-moved"), nil)
	require.NoError(t, err)
	mu.Lock()
	require.NotEmpty(t, given)
	for _, line := range given {
		require.NotContains(t, line, secret)
	}
	mu.Unlock()

	// The lookup the host builds the plugin's context from, and the ones that act on a connection, say the source's name.
	connection, err := h.ctrl.GetConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.Equal(t, "kind-dev", connection.Name)
	for _, connection := range h.ctrl.BorrowableConnections(failurePlugin) {
		if connection.ID == "c1" {
			require.Equal(t, "kind-dev", connection.Name)
		}
	}
	profiles, err := h.ctrl.ListConnectionProfiles(ctx, failurePlugin)
	require.NoError(t, err)
	for _, profile := range profiles {
		encoded, marshalErr := json.Marshal(profile)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(encoded), secret, "a person who edits a profile edits the source's configuration")
	}
}

// A connection whose plugin asks to start it again when it changes is judged by what the source said of it: a name a person gave is no
// change of the connection, so the host does not start it again for one. What decides it is the signature of the connection, which the
// host records when it schedules the start, at the start of the plugin and at each refresh of the source's list.
func TestAnAutomaticConnectionIsJudgedByWhatTheSourceSaid(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	var starts atomic.Int32
	frame := make(chan struct{})
	connection := types.Connection{ID: "c1", Name: "kind-dev", Lifecycle: types.ConnectionLifecycle{AutoConnect: &types.ConnectionAutoConnect{
		Enabled:  true,
		Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart, types.ConnectionAutoConnectTriggerConnectionDiscovered},
		Retry:    types.ConnectionAutoConnectRetryOnChange,
	}}}
	provider := integrationProvider("pods")
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return []types.Connection{connection}, nil }
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		starts.Add(1)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id, Name: "kind-dev"}}, nil
	}
	provider.WatchConnectionsFunc = func(ctx context.Context, stream chan<- []types.Connection) error {
		for {
			select {
			case <-frame:
				stream <- []types.Connection{connection}
			case <-ctx.Done():
				return nil
			}
		}
	}
	signature := func() string {
		ctrl.autoConnectMu.Lock()
		defer ctrl.autoConnectMu.Unlock()
		return ctrl.autoConnectAttempts["p1::c1"]
	}
	// The person named it in an earlier run: the host starts with the name.
	writeNamesFile(t, ctrl, "p1", `{"version":1,"names":{"c1":"North prod"}}`)
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta())) })
	require.Eventually(t, func() bool { return starts.Load() == 1 }, 10*time.Second, 5*time.Millisecond)
	require.Equal(t, "North prod", syncedNames(t, emitter, "p1")["c1"])
	require.Equal(t, autoConnectConnectionSignature(connection), signature(), "the start of the plugin judged the connection as the source said it")

	// The source says its list twice: the second event comes after the first refresh ended, which judged the connection again.
	frame <- struct{}{}
	frame <- struct{}{}
	emitter.WaitForNEvents(t, "p1/connection/sync", 3, 10*time.Second)
	require.Equal(t, "North prod", syncedNames(t, emitter, "p1")["c1"])
	require.Equal(t, autoConnectConnectionSignature(connection), signature(), "and so did the refresh of the list")
}

func TestTheHostKeepsAtMostAsManyNamesAsItsLimit(t *testing.T) {
	ctrl, _ := newLoggedController(t)
	ctx := testInvocationContext()
	names := make(map[string]string, 4096)
	for i := range 4095 {
		names[fmt.Sprintf("gone-%d", i)] = "kept"
	}
	names["c2"] = "South"
	writeNamesFile(t, ctrl, failurePlugin, mustJSON(t, map[string]any{"version": 1, "names": names}))
	startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	require.Equal(t, "South", listedByID(t, ctrl, failurePlugin, "c2").Name, "a file at the limit is read")

	var app *apperror.AppError
	require.ErrorAs(t, ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"), &app, "one name more is one too many")
	require.Equal(t, "RESOURCE_LIMIT", app.Code)
	require.Equal(t, "Too many names", app.Title)
	require.Contains(t, app.Detail, "4,096")
	require.Equal(t, "kind-dev", listedByID(t, ctrl, failurePlugin, "c1").Name)
	require.Len(t, storedNames(t, namesFilePath(t, ctrl, failurePlugin)), 4096)

	// A name that is kept is changed, and one that is cleared makes room.
	require.NoError(t, ctrl.RenameConnection(ctx, failurePlugin, "c2", "Far south"))
	require.NoError(t, ctrl.RenameConnection(ctx, failurePlugin, "c2", ""))
	require.NoError(t, ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.Equal(t, "North", listedByID(t, ctrl, failurePlugin, "c1").Name)
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

// A write that fails changes nothing: not the list, not the file, and no window is told. A rename that took effect is a name saved,
// though the directory it is in could not be synced.
func TestAWriteThatFailsChangesNothing(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	path := namesFilePath(t, h.ctrl, failurePlugin)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	events := h.emitter.CountEvents(failurePlugin + "/connection/sync")

	h.ctrl.identities.names.write = func(*appstate.ScopedRoot, string, []byte, func() bool) (bool, error) {
		return false, errors.New("the disk is full")
	}
	var app *apperror.AppError
	require.ErrorAs(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "South"), &app)
	require.Equal(t, "UNAVAILABLE", app.Code)
	require.Equal(t, "The name could not be saved", app.Title)
	require.Contains(t, app.Detail, "Check that the disk has room")
	require.NotContains(t, app.Detail, "the disk is full", "the cause is for the log and is not shown")
	require.Equal(t, "North", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Equal(t, events, h.emitter.CountEvents(failurePlugin+"/connection/sync"))

	h.ctrl.identities.names.write = func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
		committed, writeErr := writeStoreFileUnless(root, name, data, cancelled)
		require.True(t, committed)
		require.NoError(t, writeErr)
		return true, errors.New("the directory could not be synced")
	}
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "South"))
	require.Equal(t, "South", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
	require.Equal(t, map[string]string{"c1": "South"}, storedNames(t, path))
}

// The file has a size limit. A file of exactly the limit is read, and a good document that is a byte past it is moved aside, as a
// name that would make the file past it is refused. The limit is lowered so that the smallest input that crosses it is small.
func TestTheNamesFileHasALimitOfSize(t *testing.T) {
	const document = `{"version":1,"names":{"c1":"North"}}`
	for _, tc := range []struct {
		name    string
		padding int
		shown   string
		moved   int
	}{
		{"a file of exactly the limit is read", 100 - len(document), "North", 0},
		{"a file a byte past it is moved aside", 101 - len(document), "kind-dev", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _ := newLoggedController(t)
			ctrl.identities.names.maxFileBytes = 100
			path := writeNamesFile(t, ctrl, failurePlugin, document+strings.Repeat(" ", tc.padding))
			startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"))
			require.Equal(t, tc.shown, listedByID(t, ctrl, failurePlugin, "c1").Name)
			moved, err := filepath.Glob(path + ".invalid.*")
			require.NoError(t, err)
			require.Len(t, moved, tc.moved)
		})
	}
	t.Run("a name that would make the file past it is refused", func(t *testing.T) {
		ctrl, _ := newLoggedController(t)
		ctrl.identities.names.maxFileBytes = 100
		startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"))
		var app *apperror.AppError
		require.ErrorAs(t, ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", strings.Repeat("雪", 100)), &app)
		require.Equal(t, "RESOURCE_LIMIT", app.Code)
		require.NoFileExists(t, namesFilePath(t, ctrl, failurePlugin))
		require.NoError(t, ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "North"))
	})
}

// gateNameWrites makes the writes of a plugin's names wait, before they write anything, until the test lets them go; they then write
// as the host does. entered closes when the first has begun.
func gateNameWrites(t *testing.T, ctrl *controller) (<-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo)
	var once sync.Once
	ctrl.identities.names.write = func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
		once.Do(func() { close(entered) })
		<-release
		return writeStoreFileUnless(root, name, data, cancelled)
	}
	return entered, letGo
}

// A list says what is saved and never waits for a write that is running.
func TestAListDoesNotWaitForAWriteThatIsRunning(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	entered, letGo := gateNameWrites(t, h.ctrl)
	renamed := make(chan error, 1)
	go func() { renamed <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North") }()
	<-entered

	var listed []types.Connection
	var listErr error
	returnsWithin(t, "the list", func() { listed, listErr = h.ctrl.ListConnections(ctx, failurePlugin) })
	require.NoError(t, listErr)
	require.Equal(t, map[string]string{"c1": "kind-dev"}, namesOf(listed))
	letGo()
	require.NoError(t, <-renamed)
	require.Equal(t, "North", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
}

// gatedEmitter holds the first event whose key ends in hold until the test lets it go, after the payload of that event was built.
type gatedEmitter struct {
	*recordingEmitter
	hold    string
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (e *gatedEmitter) Emit(key string, data ...any) {
	if strings.HasSuffix(key, e.hold) {
		held := false
		e.once.Do(func() { held = true })
		if held {
			close(e.entered)
			<-e.release
		}
	}
	e.recordingEmitter.Emit(key, data...)
}

// Two events that carry the list cannot cross: a refresh of the source builds its event, a rename gives a name while that event waits
// to be emitted, and the event that comes last is the one that says the name.
func TestTheLastOfTwoEventsThatCrossSaysTheLatestName(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	gate := &gatedEmitter{recordingEmitter: h.emitter, hold: "/connection/sync", entered: make(chan struct{}), release: make(chan struct{}), once: sync.Once{}}
	h.ctrl.emitter = gate
	letGo := sync.OnceFunc(func() { close(gate.release) })
	t.Cleanup(letGo)
	h.ctrl.pluginsMu.RLock()
	state := h.ctrl.plugins[failurePlugin]
	h.ctrl.pluginsMu.RUnlock()
	browser, ok := state.provider.(resourcev2.ConnectionBrowser)
	require.True(t, ok)
	refreshed := make(chan error, 1)
	go func() {
		_, err := h.ctrl.refreshWatchedConnections(ctx, failurePlugin, browser, state)
		refreshed <- err
	}()
	<-gate.entered

	renamed := make(chan error, 1)
	go func() { renamed <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North prod") }()
	require.Eventually(t, func() bool { return h.ctrl.identities.names.of(failurePlugin)["c1"] == "North prod" }, 10*time.Second, time.Millisecond)
	letGo()
	require.NoError(t, <-refreshed)
	require.NoError(t, <-renamed)
	require.Equal(t, "North prod", syncedNames(t, h.emitter, failurePlugin)["c1"], "the event that came last says the name the person gave")
}

// The bound GetConnection is what windows read (the old UI's resource browser, the plugin's own hook): it says the name a person gave,
// as every list does, and the one a plugin's context is built from says the source's.
func TestTheBoundGetConnectionSaysTheNameAndAPluginContextDoesNot(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	wrapper := &ServiceWrapper{Ctrl: h.ctrl}
	require.NoError(t, wrapper.RenameConnection(ctx, failurePlugin, "c1", "North prod"))

	bound, err := wrapper.GetConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.Equal(t, "North prod", bound.Name)
	require.Equal(t, "https://one", bound.Data["endpoint"])
	pluginSide, err := h.ctrl.GetConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.Equal(t, "kind-dev", pluginSide.Name)

	var app *apperror.AppError
	_, err = wrapper.GetConnection(ctx, failurePlugin, "c9")
	require.ErrorAs(t, err, &app)
	require.Equal(t, 404, app.Status)

	require.NoError(t, wrapper.RenameConnection(ctx, failurePlugin, "c1", ""))
	bound, err = wrapper.GetConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.Equal(t, "kind-dev", bound.Name)
}

// Two connections may carry the same name, because the ID is the key: a list puts them in the order of their IDs.
func TestTwoConnectionsMayHaveTheSameNameAndAListOrdersThemByID(t *testing.T) {
	h := newFailureHarness(t, listedConnection("b", "kind-b", "https://b"), listedConnection("a", "kind-a", "https://a"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "a", "twin"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "b", "twin"), "a name another connection has is a name")

	listed := listAll(t, h.ctrl, failurePlugin)
	require.Equal(t, []string{"a", "b"}, []string{listed[0].ID, listed[1].ID})
	require.Equal(t, map[string]string{"a": "twin", "b": "twin"}, namesOf(listed))
}

// A list names whatever plugin it is asked about, and the host makes nothing for one it has not heard of.
func TestAListMakesNothingForAPluginItHasNotHeardOf(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	known := func() int {
		h.ctrl.identities.names.mu.Lock()
		defer h.ctrl.identities.names.mu.Unlock()
		return len(h.ctrl.identities.names.plugins)
	}
	before := known()
	for i := range 50 {
		id := fmt.Sprintf("made-up-%d", i)
		_, err := h.ctrl.ListConnections(ctx, id)
		require.NoError(t, err)
		_, err = h.ctrl.GetDisplayedConnection(ctx, id, "c1")
		require.Error(t, err)
		require.Error(t, h.ctrl.RenameConnection(ctx, id, "c1", "North"))
		h.ctrl.emitConnectionStatus(ConnectionStatusPayload{PluginID: id, ConnectionID: "c1", Status: "CONNECTED", Name: "kind", Error: nil})
	}
	_, err := h.ctrl.ListAllConnections(ctx)
	require.NoError(t, err)
	require.Equal(t, before, known())
	require.Equal(t, "North", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
}

// requireRestarting says err is what a rename answers while its plugin is stopped: the host's own words, and not that the plugin was
// not found.
func requireRestarting(t *testing.T, err error) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, "UNAVAILABLE", app.Code)
	require.Equal(t, "Plugin is restarting", app.Title)
	require.Equal(t, failurePlugin+" is restarting; try again in a moment.", app.Detail)
}

// returnsWithin runs f and fails the test when it has not returned in 10 seconds: a wait with no bound is a wait for ever.
func returnsWithin(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		require.FailNow(t, what+" waited for a disk that hangs")
	}
}

// The stop of a plugin, which its update follows by moving its store, settles its names.
func TestTheStopOfAPluginSettlesItsNames(t *testing.T) {
	t.Run("it waits for the write that is running, which it discards, and refuses the ones after it", func(t *testing.T) {
		h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
		ctx := testInvocationContext()
		path := namesFilePath(t, h.ctrl, failurePlugin)
		require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
		entered, letGo := gateNameWrites(t, h.ctrl)
		renamed := make(chan error, 1)
		go func() { renamed <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "South") }()
		<-entered

		stopped := make(chan error, 1)
		go func() { stopped <- h.ctrl.OnPluginStop(failurePlugin, defaultMeta()) }()
		require.Eventually(t, func() bool { return h.ctrl.identities.names.existing(failurePlugin).stopped.Load() }, 10*time.Second, time.Millisecond)
		select {
		case early := <-stopped:
			require.FailNow(t, "the stop returned while a name was being written under the plugin's store", "it returned %v", early)
		case <-time.After(100 * time.Millisecond):
		}
		letGo()
		requireRestarting(t, <-renamed)
		require.NoError(t, <-stopped)
		require.Equal(t, map[string]string{"c1": "North"}, storedNames(t, path), "a write that ends after the stop changes nothing")

		// None begins until the plugin starts again, and a person who tries is told so, whether the controller has let the plugin go or not.
		requireRestarting(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "South"))
		h.register()
		requireRestarting(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "South"))
		require.Equal(t, map[string]string{"c1": "North"}, storedNames(t, path))
		h.ctrl.identities.names.start(failurePlugin)
		h.load()
		require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "East"))
		require.Equal(t, map[string]string{"c1": "East"}, storedNames(t, path))
	})

	t.Run("it does not wait for ever on a disk that hangs, and the write that ends after it changes nothing", func(t *testing.T) {
		h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
		h.ctrl.identities.names.quitWait = 20 * time.Millisecond
		path := namesFilePath(t, h.ctrl, failurePlugin)
		entered, letGo := gateNameWrites(t, h.ctrl)
		renamed := make(chan error, 1)
		go func() { renamed <- h.ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "North") }()
		<-entered

		var stopErr error
		returnsWithin(t, "the stop", func() { stopErr = h.ctrl.OnPluginStop(failurePlugin, defaultMeta()) })
		require.NoError(t, stopErr)
		letGo()
		requireRestarting(t, <-renamed)
		require.NoFileExists(t, path)
		leftOver, err := filepath.Glob(path + ".*.tmp")
		require.NoError(t, err)
		require.Empty(t, leftOver, "the temporary file of a write that was called off is removed")
		require.Empty(t, h.ctrl.identities.names.of(failurePlugin))
	})
}

// A removal that cannot take its name away yet (the plugin is stopped, or the file could not be saved) is kept, and done when the plugin
// starts: once, and never to a name the person gave the connection after it was restored.
func TestARemovalThatCannotTakeItsNameAwayYetIsDoneWhenThePluginStarts(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"),
		listedConnection("c3", "kind-three", "https://three"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c3", "East"))
	path := namesFilePath(t, h.ctrl, failurePlugin)
	all := map[string]string{"c1": "North", "c2": "South", "c3": "East"}

	writer := h.ctrl.identities.names.write
	writes := 0
	h.ctrl.identities.names.write = func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
		writes++
		return writer(root, name, data, cancelled)
	}
	h.ctrl.identities.names.settle(failurePlugin)
	h.ctrl.identities.names.forget(failurePlugin, "c1") // what a removal records once its connection is out of the list
	h.ctrl.identities.names.forget(failurePlugin, "c2")
	h.ctrl.identities.names.flush(failurePlugin) // which it makes when the profile lock is let go
	require.Equal(t, all, storedNames(t, path), "a plugin that is stopped writes nothing")
	require.Zero(t, writes, "and does not so much as open a file under its store")

	// A start that cannot save leaves them waiting.
	h.ctrl.identities.names.write = func(*appstate.ScopedRoot, string, []byte, func() bool) (bool, error) {
		return false, errors.New("the disk is full")
	}
	h.ctrl.identities.names.start(failurePlugin)
	require.Equal(t, all, storedNames(t, path))
	require.Equal(t, all, h.ctrl.identities.names.of(failurePlugin))
	h.ctrl.identities.names.write = writer

	// c1 is restored and given a name before they are done: that name is its own. The name of c2 goes with the next start.
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "Restored"))
	h.ctrl.identities.names.settle(failurePlugin)
	h.ctrl.identities.names.start(failurePlugin)
	require.Equal(t, map[string]string{"c1": "Restored", "c3": "East"}, h.ctrl.identities.names.of(failurePlugin))
	require.Equal(t, map[string]string{"c1": "Restored", "c3": "East"}, storedNames(t, path))
}

// A write that hangs does not hold up the start or the uninstall of its plugin: each gives up its wait after quitWait and says so in the
// log, and nothing is left running. The uninstall says that it could not erase the names, so that it is tried again, and it is.
func TestAHungWriteDoesNotHoldUpTheStartOrTheUninstallOfAPlugin(t *testing.T) {
	t.Run("the start, and the write that began before the stop is called off though the plugin runs again", func(t *testing.T) {
		ctrl, sink := newLoggedController(t)
		ctrl.identities.names.quitWait = 20 * time.Millisecond
		startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"))
		path := namesFilePath(t, ctrl, failurePlugin)
		entered, letGo := gateNameWrites(t, ctrl)
		renamed := make(chan error, 1)
		go func() { renamed <- ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "North") }()
		<-entered

		returnsWithin(t, "the stop", func() { ctrl.identities.names.settle(failurePlugin) })
		returnsWithin(t, "the start", func() { ctrl.identities.names.start(failurePlugin) })
		require.Len(t, namesLogged(sink), 2, "one line for each wait that was given up")
		require.False(t, ctrl.identities.names.existing(failurePlugin).stopped.Load(), "the plugin runs again")
		letGo()
		requireRestarting(t, <-renamed)
		require.NoFileExists(t, path)
		require.NoError(t, ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "East"))
		require.Equal(t, map[string]string{"c1": "East"}, storedNames(t, path))
	})

	t.Run("the uninstall", func(t *testing.T) {
		ctrl, sink := newLoggedController(t)
		ctrl.identities.names.quitWait = 20 * time.Millisecond
		startPlugin(t, ctrl, listedConnection("c1", "kind-dev", "https://one"))
		path := namesFilePath(t, ctrl, failurePlugin)
		entered, letGo := gateNameWrites(t, ctrl)
		renamed := make(chan error, 1)
		go func() { renamed <- ctrl.RenameConnection(testInvocationContext(), failurePlugin, "c1", "North") }()
		<-entered

		var erased error
		returnsWithin(t, "the uninstall", func() { erased = ctrl.identities.names.erase(failurePlugin) })
		require.ErrorIs(t, erased, context.DeadlineExceeded, "an uninstall that could not erase the names is tried again")
		require.Len(t, namesLogged(sink), 1)
		letGo()
		require.NoError(t, <-renamed)
		require.FileExists(t, path)
		require.NoError(t, ctrl.identities.names.erase(failurePlugin))
		require.NoFileExists(t, path)
	})
}

// The name of a removed connection goes after the profile lock is let go, and the lock is not held while it does: a disk that is slow
// holds up the removal's own return and no other profile change. A connection that is restored and named again keeps its new name.
func TestTheNameOfARemovedConnectionGoesAfterTheProfileLockIsLetGo(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	entered, letGo := gateNameWrites(t, h.ctrl)
	removed := make(chan error, 1)
	go func() { removed <- h.ctrl.RemoveConnection(ctx, failurePlugin, "c1") }()
	<-entered
	free := h.ctrl.profileLocks.plugin("p1").TryLock()
	if free {
		h.ctrl.profileLocks.plugin("p1").Unlock()
	}
	require.True(t, free, "the profile lock is held while the name of the removed connection is taken away")
	letGo()
	require.NoError(t, <-removed)

	_, err := h.ctrl.ResetConnectionProfile(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North again"))
	require.Equal(t, map[string]string{"c1": "North again", "c2": "South"}, namesOf(listAll(t, h.ctrl, failurePlugin)))
	require.Equal(t, map[string]string{"c1": "North again", "c2": "South"}, storedNames(t, namesFilePath(t, h.ctrl, failurePlugin)))
}

// A removal is recorded when its connection is out of the list, and that waits for no lock that a write holds: it is there when the write
// that hangs ends, and the next flush takes the name away.
func TestARemovalIsRecordedWhileAWriteHangsAndDoneByTheNextFlush(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	h.ctrl.identities.names.quitWait = 20 * time.Millisecond
	p := h.ctrl.identities.names.pluginOf(failurePlugin)
	require.NoError(t, p.acquire(ctx)) // a write that hangs holds the lock

	returnsWithin(t, "the record of the removal", func() { h.ctrl.identities.names.forget(failurePlugin, "c1") })
	returnsWithin(t, "the flush", func() { h.ctrl.identities.names.flush(failurePlugin) })
	p.release()
	require.Equal(t, map[string]string{"c1": "North", "c2": "South"}, h.ctrl.identities.names.of(failurePlugin), "nothing could be done while the lock was held")

	h.ctrl.identities.names.flush(failurePlugin)
	require.Equal(t, map[string]string{"c2": "South"}, h.ctrl.identities.names.of(failurePlugin))
	require.Equal(t, map[string]string{"c2": "South"}, storedNames(t, namesFilePath(t, h.ctrl, failurePlugin)))
}

// A rename that looked at the list before a removal committed does not outrank it, though it is saved after the removal was recorded: its
// name is taken away. (A rename that looks after the connection has come back does the removal first, and its name stays.)
func TestARenameThatLookedBeforeARemovalIsOutrankedByIt(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	entered, letGo := gateNameWrites(t, h.ctrl)
	stale := make(chan error, 1)
	go func() { stale <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "Stale") }() // it has the lock, has seen c1 listed, and is writing
	<-entered
	removed := make(chan error, 1)
	go func() { removed <- h.ctrl.RemoveConnection(ctx, failurePlugin, "c1") }()
	p := h.ctrl.identities.names.existing(failurePlugin)
	require.Eventually(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		_, recorded := p.removed["c1"]
		return recorded
	}, 10*time.Second, time.Millisecond)
	letGo()
	require.NoError(t, <-stale)
	require.NoError(t, <-removed)
	require.Equal(t, map[string]string{"c2": "South"}, h.ctrl.identities.names.of(failurePlugin), "the name of the removed connection is gone")
	require.Equal(t, map[string]string{"c2": "South"}, storedNames(t, namesFilePath(t, h.ctrl, failurePlugin)))
}

// A rename that has to do a waiting removal first, and cannot, fails: the removal stays waiting and nothing is changed, so that the name
// the rename would have given is never taken away by the removal that comes after it.
func TestARenameThatCannotDoAWaitingRemovalFirstFailsAndLeavesItWaiting(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	h.ctrl.identities.names.forget(failurePlugin, "c1")
	writer := h.ctrl.identities.names.write
	failures := 1
	h.ctrl.identities.names.write = func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
		if failures > 0 {
			failures--
			return false, errors.New("the disk is full")
		}
		return writer(root, name, data, cancelled)
	}
	require.Error(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "New"))
	require.Equal(t, map[string]string{"c1": "North", "c2": "South"}, h.ctrl.identities.names.of(failurePlugin), "nothing was changed")

	h.ctrl.identities.names.flush(failurePlugin)
	require.Equal(t, map[string]string{"c2": "South"}, h.ctrl.identities.names.of(failurePlugin))
	require.Equal(t, map[string]string{"c2": "South"}, storedNames(t, namesFilePath(t, h.ctrl, failurePlugin)))
}

// A removal that comes in while a flush is writing is not forgotten with the ones the flush saw.
func TestARemovalThatComesInDuringAFlushIsNotForgottenWithTheOnesItSaw(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"), listedConnection("c2", "kind-two", "https://two"),
		listedConnection("c3", "kind-three", "https://three"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c2", "South"))
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c3", "East"))
	h.ctrl.identities.names.forget(failurePlugin, "c1")
	entered, letGo := gateNameWrites(t, h.ctrl)
	flushed := make(chan struct{})
	go func() {
		h.ctrl.identities.names.flush(failurePlugin)
		close(flushed)
	}()
	<-entered // the flush is writing the names without c1
	h.ctrl.identities.names.forget(failurePlugin, "c2")
	letGo()
	<-flushed
	require.Equal(t, map[string]string{"c2": "South", "c3": "East"}, h.ctrl.identities.names.of(failurePlugin))

	h.ctrl.identities.names.flush(failurePlugin)
	require.Equal(t, map[string]string{"c3": "East"}, h.ctrl.identities.names.of(failurePlugin))
}

// A removal that commits goes with its name even when what it does after (here the cleanup of the credentials of the profile) fails.
func TestTheNameOfARemovedConnectionGoesEvenWhenTheCleanupOfTheRemovalFails(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider()
	registerMockPlugin(ctrl, "plugin", provider)
	ctx := testInvocationContext()
	token := "token"
	_, err := ctrl.SaveConnectionProfile(ctx, "plugin", profileTestConnection("route", "endpoint"), &ConnectionProfileCredentials{Token: &token})
	require.NoError(t, err)
	require.NoError(t, ctrl.RenameConnection(ctx, "plugin", "route", "North"))
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	state, err := readDesiredConnections(root)
	require.NoError(t, err)
	credentials := profileCredentialPrefix + state.Profiles[0].CredentialsRef
	provider.ApplyConnectionOverlayFunc = func(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
		if applyErr := provider.applyConnectionOverlay(ctx, overlay); applyErr != nil {
			return applyErr
		}
		require.NoError(t, root.Remove(credentials))
		require.NoError(t, root.MkdirAll(credentials, 0o700))
		return root.WriteFile(credentials+"/blocker", []byte("cleanup blocker"), 0o600)
	}

	require.Error(t, ctrl.RemoveConnection(ctx, "plugin", "route"), "the cleanup of the credentials fails")
	require.Empty(t, ctrl.identities.names.of("plugin"))
	require.NoFileExists(t, namesFilePath(t, ctrl, "plugin"))
}

// A wait for the plugin's lock ends with the request, and a request that is over takes the lock from nobody.
func TestAWaitForThePluginsLockEndsWithTheRequest(t *testing.T) {
	ctrl, _ := newLoggedController(t)
	p := ctrl.identities.names.pluginOf(failurePlugin)
	require.NoError(t, p.acquire(context.Background()))
	ctx, cancel := context.WithCancel(context.Background())
	waiting := make(chan error, 1)
	go func() { waiting <- p.acquire(ctx) }()
	cancel()
	select {
	case err := <-waiting:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "a request that was over kept waiting for the lock")
	}
	p.release()
	for range 64 {
		require.ErrorIs(t, p.acquire(ctx), context.Canceled, "the lock is free and the request is over: it is not taken")
	}
	require.NoError(t, p.acquire(context.Background()))
}

// A rename that took effect says so, whatever became of its request after.
func TestARenameThatTookEffectSaysSoWhateverBecameOfItsRequest(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	entered, letGo := gateNameWrites(t, h.ctrl)
	ctx, cancel := context.WithCancel(testInvocationContext())
	renamed := make(chan error, 1)
	go func() { renamed <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North") }()
	<-entered
	cancel()
	letGo()
	require.NoError(t, <-renamed)
	require.Equal(t, "North", listedByID(t, h.ctrl, failurePlugin, "c1").Name)
}

// A reset of the last name that meets a stop on its way to the file leaves the file and the name as they were.
func TestAResetThatMeetsAStopLeavesTheFileAndTheName(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	path := namesFilePath(t, h.ctrl, failurePlugin)
	h.ctrl.identities.names.quitWait = 20 * time.Millisecond
	entered, letGo := gateNameStore(t, h.ctrl)
	reset := make(chan error, 1)
	go func() { reset <- h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "") }()
	<-entered

	returnsWithin(t, "the stop", func() { h.ctrl.identities.names.settle(failurePlugin) })
	letGo()
	requireRestarting(t, <-reset)
	require.Equal(t, map[string]string{"c1": "North"}, storedNames(t, path))
	require.Equal(t, map[string]string{"c1": "North"}, h.ctrl.identities.names.of(failurePlugin))
}

// A file that cannot be used is moved aside, but not by a read that a stop has overtaken, and that read says nothing of the file: the
// store of a plugin that has stopped is not touched until it starts again, and then the file is moved aside as it is.
func TestAnUnusableFileIsNotMovedAsideByAReadThatAStopOvertook(t *testing.T) {
	ctrl, sink := newLoggedController(t)
	path := writeNamesFile(t, ctrl, failurePlugin, "not json at all")
	ctrl.identities.names.quitWait = 20 * time.Millisecond
	entered, letGo := gateNameStore(t, ctrl)
	changed := make(chan error, 1)
	go func() {
		_, err := ctrl.identities.names.set(testInvocationContext(), failurePlugin, "c1", "North", func() bool { return true })
		changed <- err
	}()
	<-entered

	returnsWithin(t, "the stop", func() { ctrl.identities.names.settle(failurePlugin) })
	letGo()
	require.ErrorIs(t, <-changed, errStoreStopped)
	require.FileExists(t, path)
	moved, err := filepath.Glob(path + ".invalid.*")
	require.NoError(t, err)
	require.Empty(t, moved)
	require.Len(t, namesLogged(sink), 1, "the wait that the stop gave up is the only line")

	ctrl.identities.names.start(failurePlugin)
	moved, err = filepath.Glob(path + ".invalid.*")
	require.NoError(t, err)
	require.Len(t, moved, 1, "the file is moved aside when the plugin starts")
}

// gateNameStore makes the first look-up of the plugin's store wait until the test lets it go.
func gateNameStore(t *testing.T, ctrl *controller) (<-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo)
	var once sync.Once
	store := ctrl.identities.names.storeFn
	ctrl.identities.names.storeFn = func(pluginID string) (*appstate.ScopedRoot, error) {
		once.Do(func() { close(entered) })
		<-release
		return store(pluginID)
	}
	return entered, letGo
}

// overtaken is told a status, and meanwhile another part of the host tells the next one.
type overtaken struct {
	*recordingEmitter
	next    func()
	told    atomic.Bool
	overlap sync.WaitGroup
}

func (e *overtaken) Emit(key string, data ...any) {
	if e.told.CompareAndSwap(false, true) {
		out := make(chan struct{})
		e.overlap.Go(func() { e.next(); close(out) })
		select {
		case <-out: // Only without an order: the later one is out before the first.
		case <-time.After(settleWindow):
		}
	}
	e.recordingEmitter.Emit(key, data...)
}

// Two statuses that are told at once reach the windows in the order in which the host notes them: the last one told is the one it goes by.
func TestTheHostGoesByTheStatusThatTheWindowsWereToldLast(t *testing.T) {
	ctrl, told := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	status := func(code types.ConnectionStatusCode) ConnectionStatusPayload {
		return ConnectionStatusPayload{PluginID: "p1", ConnectionID: "a", Status: string(code), Name: "a", Error: nil, Since: nil}
	}
	emitter := &overtaken{recordingEmitter: told, next: func() { ctrl.emitConnectionStatus(status(types.ConnectionStatusFailed)) }, told: atomic.Bool{}, overlap: sync.WaitGroup{}}
	ctrl.emitter = emitter
	ctrl.emitConnectionStatus(status(types.ConnectionStatusConnected))
	emitter.overlap.Wait()

	events := told.EventsWithKey(EventConnectionStatus)
	require.Len(t, events, 2)
	require.Equal(t, status(types.ConnectionStatusFailed), events[1].Data[0])
	require.False(t, ctrl.windowsToldConnected("p1", "a"))
}
