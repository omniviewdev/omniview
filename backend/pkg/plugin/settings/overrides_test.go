package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	settingspb "github.com/omniviewdev/plugin-sdk/proto/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const bigCount = "9007199254740993" // 2^53+1: a float64 cannot hold it

// startFlux runs a plugin behind the real wire (SDK server, gRPC, SDK client): image, which its validator refuses to set to
// "bad", count, and a setting that connections may not override.
func startFlux(t *testing.T) (pkgsettings.Provider, *sdksettings.Client) {
	t.Helper()
	notBad := func(value any) pkgsettings.ValidationResult {
		return pkgsettings.ValidationResult{Valid: value != "bad"}
	}
	declared := map[string]pkgsettings.Setting{
		"image": {ID: "image", Type: pkgsettings.Text, Default: "base", ConnectionOverridable: true, Validator: notBad},
		"count": {ID: "count", Type: pkgsettings.Integer, Default: 1, ConnectionOverridable: true},
		"plain": {ID: "plain", Type: pkgsettings.Text, Default: "p"},
	}
	provider := pkgsettings.NewProvider(pkgsettings.ProviderOpts{PluginID: "flux", PluginSettings: []pkgsettings.Category{{ID: "plugin", Settings: declared}}})
	listener, server := bufconn.Listen(1<<20), grpc.NewServer()
	settingspb.RegisterSettingsPluginServer(server, &sdksettings.SettingsPluginServer{Impl: sdksettings.NewProviderWrapper(provider)})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///flux", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); server.Stop() })
	raw, err := (&sdksettings.SettingsPlugin{}).GRPCClient(t.Context(), nil, conn)
	require.NoError(t, err)
	client, ok := raw.(*sdksettings.Client)
	require.True(t, ok)
	return provider, client
}

type commitFunc func(context.Context, pkgsettings.Overrides, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error)

// tablePlugin is a plugin whose table commit is whatever the test says; it declares image overridable.
type tablePlugin struct {
	*mockSettingsProvider
	commit commitFunc
	calls  atomic.Int32
}

func newTablePlugin(commit commitFunc) *tablePlugin {
	declared := map[string]pkgsettings.Setting{"image": {ID: "image", Type: pkgsettings.Text, Value: "base", ConnectionOverridable: true}}
	return &tablePlugin{mockSettingsProvider: newMockProvider(declared), commit: commit}
}

func (p *tablePlugin) CommitOverrides(ctx context.Context, table pkgsettings.Overrides, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
	p.calls.Add(1)
	return p.commit(ctx, table, persist)
}

func accepts(_ context.Context, table pkgsettings.Overrides, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
	if err := persist(table); err != nil {
		return pkgsettings.CommitResult{}, err
	}
	return pkgsettings.CommitResult{Committed: true, Applied: true, Uncertain: false}, nil
}

type pluginBackend struct {
	internaltypes.PluginBackend
	client any
}

func (b pluginBackend) Dispense(string) (any, error) { return b.client, nil }
func (pluginBackend) NegotiatedVersion() int         { return 1 }

func overridesController(t *testing.T, clients map[string]Provider) (*controller, *logtest.RecordingSink) {
	t.Helper()
	ctrl, sink := recordingController(t, openTestStore(t))
	maps.Copy(ctrl.clients, clients)
	return ctrl, sink
}

func try(t *testing.T, ctrl *controller, plugin, connection string, patch map[string]any) (OverrideResult, error) {
	t.Helper()
	return ctrl.ChangeOverrides(t.Context(), plugin, OverrideChange{Connection: connection, Patch: patch})
}

func mustChange(t *testing.T, ctrl *controller, plugin, connection string, patch map[string]any) OverrideResult {
	t.Helper()
	result, err := try(t, ctrl, plugin, connection, patch)
	require.NoError(t, err)
	return result
}

func storedTable(t *testing.T, ctrl *controller, plugin string) pkgsettings.Overrides {
	t.Helper()
	table, err := ctrl.store.LoadOverrides(plugin)
	require.NoError(t, err)
	return table
}

func held(t *testing.T, provider pkgsettings.Provider, connection string) (string, int) {
	t.Helper()
	reader := pkgsettings.ForConnection(provider, connection)
	image, err := reader.GetString("image")
	require.NoError(t, err)
	count, err := reader.GetInt("count")
	require.NoError(t, err)
	return image, count
}

func TestChangeOverridesSetsAndClearsAndStoresWhatThePluginEchoes(t *testing.T) {
	provider, client := startFlux(t)
	ctrl, _ := overridesController(t, map[string]Provider{"flux": client})

	result := mustChange(t, ctrl, "flux", "a", map[string]any{"image": "x", "count": json.Number(bigCount)})
	assert.True(t, result.Applied)
	assert.Equal(t, []ConnectionSetting{
		{ID: "count", Inherited: float64(1), Value: json.Number(bigCount)},
		{ID: "image", Inherited: "base", Value: "x"},
	}, result.Settings, "the view is the stored echo, in order, with the plugin-level value beside it")
	image, count := held(t, provider, "a")
	assert.Equal(t, "x", image)
	assert.Equal(t, 9007199254740993, count, "the plugin holds the number exactly")

	mustChange(t, ctrl, "flux", "b", map[string]any{"count": float64(7)})
	assert.Equal(t, pkgsettings.Overrides{
		"a": {"image": "x", "count": json.Number(bigCount)}, "b": {"count": json.Number("7")},
	}, storedTable(t, ctrl, "flux"), "a is sent again with b, and the plugin's normalized echo is what is stored")

	mustChange(t, ctrl, "flux", "a", map[string]any{"image": nil})
	image, _ = held(t, provider, "a")
	assert.Equal(t, "base", image, "a cleared setting is the plugin-level value again")

	result, err := ctrl.ChangeOverrides(t.Context(), "flux", OverrideChange{Connection: "a", Clear: true})
	require.NoError(t, err)
	assert.Equal(t, pkgsettings.Overrides{"b": {"count": json.Number("7")}}, storedTable(t, ctrl, "flux"))
	assert.Equal(t, ConnectionSetting{ID: "count", Inherited: float64(1), Value: nil}, result.Settings[0])
	_, count = held(t, provider, "a")
	assert.Equal(t, 1, count)
}

func TestChangeOverridesRefusedByThePluginNamesTheSettingAndStoresNothing(t *testing.T) {
	provider, client := startFlux(t)
	ctrl, _ := overridesController(t, map[string]Provider{"flux": client})
	mustChange(t, ctrl, "flux", "a", map[string]any{"image": "x"})

	_, err := try(t, ctrl, "flux", "a", map[string]any{"image": "bad", "count": 3})

	var invalid *pkgsettings.ValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, []pkgsettings.FieldViolation{{Field: "image", Description: "invalid value"}}, invalid.Violations)
	assert.Equal(t, pkgsettings.Overrides{"a": {"image": "x"}}, storedTable(t, ctrl, "flux"))
	_, count := held(t, provider, "a")
	assert.Equal(t, 1, count, "count was fine, but the change as a whole is refused")

	_, err = try(t, ctrl, "flux", "", map[string]any{"image": "x"})
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, []pkgsettings.FieldViolation{{Field: "", Description: "invalid connection ID"}}, invalid.Violations, "the connection itself, by an empty setting ID")
	assert.Equal(t, pkgsettings.Overrides{"a": {"image": "x"}}, storedTable(t, ctrl, "flux"))
}

func TestChangeOverridesDropsStoredEntriesThePluginNoLongerAcceptsAndCountsThem(t *testing.T) {
	provider, client := startFlux(t)
	ctrl, sink := overridesController(t, map[string]Provider{"flux": client})
	old := pkgsettings.Overrides{"kept-connection": {"image": "kept-value"}}
	for i := range 20 { // more than the 16 offenders a refusal names, of both kinds
		old[fmt.Sprintf("retired-%02d", i)] = map[string]any{"plain": "p"}
		old[fmt.Sprintf("invalid-%02d", i)] = map[string]any{"image": "bad"}
	}
	_, err := ctrl.store.ReplaceOverrides("flux", old)
	require.NoError(t, err)

	result := mustChange(t, ctrl, "flux", "a", map[string]any{"count": 5})

	assert.Equal(t, 40, result.Dropped)
	assert.Equal(t, pkgsettings.Overrides{"kept-connection": {"image": "kept-value"}, "a": {"count": json.Number("5")}}, storedTable(t, ctrl, "flux"))
	image, _ := held(t, provider, "kept-connection")
	assert.Equal(t, "kept-value", image)
	var counted bool
	for _, record := range sink.Records() {
		if record.Message == "dropped stored connection settings that the plugin no longer accepts" {
			assert.EqualValues(t, 40, record.ToMap()["count"])
			counted = true
		}
		assert.NotRegexp(t, "retired|invalid-|kept|bad", fmt.Sprint(record.Message, record.Fields), "no connection ID or value is logged")
	}
	assert.True(t, counted, "the count of dropped entries is logged")
}

func TestChangeOverridesThatStoreNothing(t *testing.T) {
	declaresNothing := newTablePlugin(accepts)
	declaresNothing.settings = map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text}}
	noTable := newTablePlugin(func(context.Context, pkgsettings.Overrides, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{}, sdksettings.ErrOverridesUnsupported
	})
	acceptsImage := newTablePlugin(accepts)
	acceptsImage.settings["plain"] = pkgsettings.Setting{ID: "plain", Type: pkgsettings.Text}
	ctrl, _ := overridesController(t, map[string]Provider{"declares-nothing": declaresNothing, "no-table": noTable, "accepts": acceptsImage})
	patch := map[string]any{"image": "x"}

	_, err := try(t, ctrl, "stopped", "a", patch)
	var missing *apperror.AppError
	require.ErrorAs(t, err, &missing, "a plugin that is not running has nothing to validate with")
	assert.Equal(t, apperror.TypePluginNotFound, missing.Type)

	_, err = try(t, ctrl, "declares-nothing", "a", patch)
	require.ErrorIs(t, err, sdksettings.ErrOverridesUnsupported)
	assert.Zero(t, declaresNothing.calls.Load(), "a plugin with nothing to override is not called")

	_, err = try(t, ctrl, "no-table", "a", patch)
	require.ErrorIs(t, err, sdksettings.ErrOverridesUnsupported)

	_, err = try(t, ctrl, "accepts", "a", map[string]any{"plain": "x"})
	require.ErrorIs(t, err, settingsstore.ErrNotOverridable)
	assert.Zero(t, acceptsImage.calls.Load())

	for _, plugin := range []string{"stopped", "declares-nothing", "no-table", "accepts"} {
		assert.Empty(t, storedTable(t, ctrl, plugin), plugin)
	}
}

func TestAnUnreadableTableIsReportedAndLeftAsItIsAtStartAndAtChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	require.NoError(t, store.Close())
	db, err := bolt.Open(path, 0o600, nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("connection-settings")).Put([]byte("p"), []byte("{broken"))
	}))
	require.NoError(t, db.Close())
	plugin := newTablePlugin(accepts)
	ctrl, sink := overridesController(t, nil)
	ctrl.store, err = settingsstore.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctrl.store.Close() })

	require.NoError(t, ctrl.OnPluginStart("p", config.PluginMeta{ID: "p"}, pluginBackend{client: plugin}))
	_, err = try(t, ctrl, "p", "a", map[string]any{"image": "x"})
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt)
	_, err = ctrl.ConnectionSettings("p", "a")
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt)

	assert.Zero(t, plugin.calls.Load(), "the plugin runs without a table")
	var reported bool
	for _, record := range sink.Records() {
		if record.Level == logging.LevelWarn && record.Message == "connection settings were not sent to the plugin, or it may not hold them" {
			assert.Contains(t, fmt.Sprint(record.ToMap()["error"]), "unreadable")
			reported = true
		}
	}
	assert.True(t, reported, "start says so where plugin settings errors are said")
	_, err = ctrl.store.LoadOverrides("p")
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt, "nothing replaced the unreadable entry")
}

func TestChangeOverridesStoresWhatThePluginEchoesAndSaysWhenItIsUncertain(t *testing.T) {
	plugin := newTablePlugin(func(_ context.Context, table pkgsettings.Overrides, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		echo := pkgsettings.Overrides{}
		for connection, values := range table {
			echo[connection] = map[string]any{"image": strings.ToUpper(fmt.Sprint(values["image"]))}
		}
		require.NoError(t, persist(echo))
		return pkgsettings.CommitResult{Committed: true, Applied: false, Uncertain: true}, nil
	})
	ctrl, _ := overridesController(t, map[string]Provider{"p": plugin})

	result := mustChange(t, ctrl, "p", "a", map[string]any{"image": "x"})

	assert.True(t, result.Uncertain)
	assert.False(t, result.Applied)
	assert.Equal(t, pkgsettings.Overrides{"a": {"image": "X"}}, storedTable(t, ctrl, "p"), "the ack was lost after the store: the plugin's echo is kept, and sent again")
	assert.Equal(t, "X", result.Settings[0].Value)
}

func TestARestartedPluginIsSentItsTableAgain(t *testing.T) {
	_, first := startFlux(t)
	ctrl, _ := overridesController(t, nil)
	require.NoError(t, ctrl.OnPluginStart("flux", config.PluginMeta{ID: "flux"}, pluginBackend{client: first}))
	mustChange(t, ctrl, "flux", "a", map[string]any{"image": "x"})
	require.NoError(t, ctrl.OnPluginStop("flux", config.PluginMeta{ID: "flux"}))

	provider, second := startFlux(t)
	require.NoError(t, ctrl.OnPluginStart("flux", config.PluginMeta{ID: "flux"}, pluginBackend{client: second}))

	image, _ := held(t, provider, "a")
	assert.Equal(t, "x", image, "the new process holds what the old one did, with no action from the person")
}

func TestChangesOfOnePluginSerialiseAndPluginsDoNotWaitForEachOther(t *testing.T) {
	entered, release := make(chan struct{}, 2), make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce)
	var sent []pkgsettings.Overrides
	slow := newTablePlugin(func(ctx context.Context, table pkgsettings.Overrides, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		sent = append(sent, maps.Clone(table))
		entered <- struct{}{}
		<-release
		return accepts(ctx, table, persist)
	})
	ctrl, _ := overridesController(t, map[string]Provider{"slow": slow, "other": newTablePlugin(accepts)})
	var wg sync.WaitGroup
	for _, connection := range []string{"a", "b"} {
		wg.Go(func() { _, _ = try(t, ctrl, "slow", connection, map[string]any{"image": connection}) })
	}
	<-entered
	select {
	case <-entered:
		t.Fatal("a second change reached the plugin while the first held its table")
	case <-time.After(100 * time.Millisecond):
	}

	done := make(chan struct{})
	go func() { _, _ = try(t, ctrl, "other", "c", map[string]any{"image": "c"}); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a change of another plugin waited for this one")
	}
	releaseOnce()
	wg.Wait()

	require.Len(t, sent, 2)
	assert.Len(t, sent[1], 2, "the second change was built on the first one's table, not on the stored one it started from")
	assert.Equal(t, pkgsettings.Overrides{"a": {"image": "a"}, "b": {"image": "b"}}, storedTable(t, ctrl, "slow"))
	assert.Equal(t, pkgsettings.Overrides{"c": {"image": "c"}}, storedTable(t, ctrl, "other"))
}

func TestPluginStartSendsTheStoredTableAndKeepsWhatItCannotSend(t *testing.T) {
	provider, client := startFlux(t)
	ctrl, sink := overridesController(t, nil)
	require.NoError(t, ctrl.store.SavePluginSettings("flux", map[string]any{"image": "plugin-level"}))
	_, err := ctrl.store.ReplaceOverrides("flux", pkgsettings.Overrides{
		"a": {"image": "x", "count": json.Number(bigCount)}, "refused": {"image": "bad"}, "retired": {"plain": "p"},
	})
	require.NoError(t, err)

	require.NoError(t, ctrl.OnPluginStart("flux", config.PluginMeta{ID: "flux"}, pluginBackend{client: client}))

	_, count := held(t, provider, "a")
	assert.Equal(t, 9007199254740993, count, "the table reached the new plugin, numbers exact")
	view, err := ctrl.ConnectionSettings("flux", "a")
	require.NoError(t, err)
	assert.Equal(t, []ConnectionSetting{
		{ID: "count", Inherited: float64(1), Value: json.Number(bigCount)},
		{ID: "image", Inherited: "plugin-level", Value: "x"},
	}, view)
	assert.Equal(t, pkgsettings.Overrides{"a": {"image": "x", "count": json.Number(bigCount)}}, storedTable(t, ctrl, "flux"), "what the plugin refused or no longer declares is dropped")
	for _, record := range sink.Records() {
		assert.NotRegexp(t, "refused|retired", fmt.Sprint(record.Message, record.Fields), "no connection ID is logged")
	}

	declaresNothing := newTablePlugin(accepts)
	declaresNothing.settings = map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text}}
	_, err = ctrl.store.ReplaceOverrides("old", pkgsettings.Overrides{"a": {"image": "x"}})
	require.NoError(t, err)
	require.NoError(t, ctrl.OnPluginStart("old", config.PluginMeta{ID: "old"}, pluginBackend{client: declaresNothing}))
	empty := newTablePlugin(accepts)
	require.NoError(t, ctrl.OnPluginStart("empty", config.PluginMeta{ID: "empty"}, pluginBackend{client: empty}))
	assert.Zero(t, declaresNothing.calls.Load()+empty.calls.Load(), "a plugin that declares nothing, or has no table, gets no call")
	assert.Equal(t, pkgsettings.Overrides{"a": {"image": "x"}}, storedTable(t, ctrl, "old"), "its table waits for a plugin that declares the setting again")
}
