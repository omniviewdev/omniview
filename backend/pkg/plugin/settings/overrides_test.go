package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	settingspb "github.com/omniviewdev/plugin-sdk/proto/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

const (
	bigCount   = "9007199254740993" // 2^53+1: a float64 cannot hold it
	notInPlace = "connection settings are not in the plugin; they stay stored and go with the next change or start"
)

type (
	tbl        = pkgsettings.Overrides
	violations = []pkgsettings.FieldViolation
)

// fluxSettings is what the real plugin declares: image and count, which connections may override (it refuses the image "bad" and a negative count), and plain.
// A strict version refuses every value but the default.
func fluxSettings(strict bool) map[string]pkgsettings.Setting {
	check := func(bad func(any) bool, dflt any) func(any) pkgsettings.ValidationResult {
		return func(value any) pkgsettings.ValidationResult {
			return pkgsettings.ValidationResult{Valid: !bad(value) && (!strict || value == dflt)}
		}
	}
	return map[string]pkgsettings.Setting{
		"image": {ID: "image", Label: "Image", Type: pkgsettings.Text, Default: "base", ConnectionOverridable: true, Validator: check(func(v any) bool { return v == "bad" }, "base")},
		"count": {ID: "count", Type: pkgsettings.Integer, Default: 1, ConnectionOverridable: true, Validator: check(func(v any) bool { n, _ := v.(int); return n < 0 }, 1)},
		"plain": {ID: "plain", Type: pkgsettings.Text, Default: "p"},
	}
}

// startFlux runs a plugin with the declared settings behind the real wire: SDK server, gRPC, SDK client.
func startFlux(t *testing.T, declared map[string]pkgsettings.Setting, dial ...grpc.DialOption) (pkgsettings.Provider, *sdksettings.Client) {
	t.Helper()
	provider := pkgsettings.NewProvider(pkgsettings.ProviderOpts{PluginID: "flux", PluginSettings: []pkgsettings.Category{{ID: "plugin", Settings: declared}}})
	listener, server := bufconn.Listen(1<<20), grpc.NewServer()
	settingspb.RegisterSettingsPluginServer(server, &sdksettings.SettingsPluginServer{Impl: sdksettings.NewProviderWrapper(provider)})
	go func() { _ = server.Serve(listener) }()
	dialer := grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) })
	conn, err := grpc.NewClient("passthrough:///flux", append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials()), dialer}, dial...)...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); server.Stop() })
	raw, err := (&sdksettings.SettingsPlugin{}).GRPCClient(t.Context(), nil, conn)
	require.NoError(t, err)
	client, ok := raw.(*sdksettings.Client)
	require.True(t, ok)
	return provider, client
}

type commitFunc func(context.Context, tbl, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error)

// tablePlugin is a plugin whose table commit is whatever the test says; it declares image overridable and plain not.
type tablePlugin struct {
	*mockSettingsProvider
	commit commitFunc
	calls  atomic.Int32
}

func newTablePlugin(commit commitFunc) *tablePlugin {
	declared := map[string]pkgsettings.Setting{
		"image": {ID: "image", Type: pkgsettings.Text, Value: "base", ConnectionOverridable: true},
		"plain": {ID: "plain", Type: pkgsettings.Text, Value: "p"},
	}
	return &tablePlugin{mockSettingsProvider: newMockProvider(declared), commit: commit}
}

func (p *tablePlugin) CommitOverrides(ctx context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
	p.calls.Add(1)
	return p.commit(ctx, sent, persist)
}

// accepts is a plugin that takes what it is sent as it is.
func accepts(_ context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
	return pkgsettings.CommitResult{Committed: true, Applied: true, Uncertain: false}, persist(sent)
}

type pluginBackend struct {
	internaltypes.PluginBackend
	client any
}

func (b pluginBackend) Dispense(string) (any, error) { return b.client, nil }
func (pluginBackend) NegotiatedVersion() int         { return 1 }

func newController(t *testing.T) (*controller, *logtest.RecordingSink) {
	t.Helper()
	return recordingController(t, openTestStore(t))
}

// startPlugin starts a plugin through the controller, as the host does: it hydrates, then its stored table is sent.
func startPlugin(t *testing.T, ctrl *controller, id string, client any) {
	t.Helper()
	require.NoError(t, ctrl.OnPluginStart(id, config.PluginMeta{ID: id}, pluginBackend{client: client}))
}

// install makes a plugin the controller's running, hydrated one without starting it.
func install(ctrl *controller, id string, plugin Provider) {
	ctrl.mu.Lock()
	defer ctrl.mu.Unlock()
	ctrl.clients[id], ctrl.hydrated[id], ctrl.schemaCache[id] = plugin, true, plugin.ListSettings()
}

func try(ctrl *controller, plugin, connection string, patch map[string]any) (ConnectionView, error) {
	return ctrl.ChangeOverrides(context.Background(), plugin, OverrideChange{Connection: connection, Patch: patch})
}

func mustChange(t *testing.T, ctrl *controller, plugin, connection string, patch map[string]any) ConnectionView {
	t.Helper()
	view, err := try(ctrl, plugin, connection, patch)
	require.NoError(t, err)
	return view
}

func stored(t *testing.T, ctrl *controller, plugin string) tbl {
	t.Helper()
	overrides, err := ctrl.store.LoadOverrides(plugin)
	require.NoError(t, err)
	return overrides
}

func seed(t *testing.T, ctrl *controller, plugin string, overrides tbl) {
	t.Helper()
	_, err := ctrl.store.ReplaceOverrides(plugin, overrides)
	require.NoError(t, err)
}

// holds is the image and the count that the real plugin gives a connection.
func holds(t *testing.T, provider pkgsettings.Provider, connection string) (string, int) {
	t.Helper()
	reader := pkgsettings.ForConnection(provider, connection)
	image, err := reader.GetString("image")
	require.NoError(t, err)
	count, err := reader.GetInt("count")
	require.NoError(t, err)
	return image, count
}

// warnings counts the records that say a started plugin did not get its table.
func warnings(sink *logtest.RecordingSink) int {
	n := 0
	for _, record := range sink.Records() {
		if record.Message == notInPlace && record.Level == logging.LevelWarn {
			n++
		}
	}
	return n
}

// await fails the test, naming what, if nothing arrives on ch in time: a regression then reports the step that blocked, not the package's timeout.
func await[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		var none T
		return none
	}
}

// within fails the test, naming what, if op has not returned in time.
func within(t *testing.T, what string, op func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); op() }()
	await(t, what+" to return", done)
}

// drainGate is a plugin that holds the change queued for it while it starts, so that the start can be read in the middle.
type drainGate struct {
	*tablePlugin
	commits atomic.Int32
	reached chan struct{}
	gate    chan struct{}
}

func (g *drainGate) CommitSettings(ctx context.Context, values map[string]any, persist pkgsettings.PersistFunc) (pkgsettings.CommitResult, error) {
	if g.commits.Add(1) == 2 { // the first is the hydration's own, the second the queued change
		close(g.reached)
		<-g.gate
	}
	return g.tablePlugin.CommitSettings(ctx, values, persist)
}

func TestChangesSetAndClearAndStoreWhatThePluginEchoes(t *testing.T) {
	provider, client := startFlux(t, fluxSettings(false))
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)

	view := mustChange(t, ctrl, "flux", "a", map[string]any{"image": "x", "count": json.Number(bigCount)})
	assert.Equal(t, ConnectionView{Running: true, InSync: true, Withheld: 0, Settings: []settingsservice.ConnectionSetting{
		{ID: "count", Type: pkgsettings.Integer, Inherited: json.Number("1"), Value: json.Number(bigCount)},
		{ID: "image", Label: "Image", Type: pkgsettings.Text, Inherited: "base", Value: "x"},
	}}, view, "the view is the plugin's echo, with the plugin-level value beside it")
	image, count := holds(t, provider, "a")
	assert.Equal(t, "x", image)
	assert.Equal(t, 9007199254740993, count, "the plugin holds the number exactly")

	mustChange(t, ctrl, "flux", "b", map[string]any{"count": float64(7)})
	assert.Equal(t, tbl{"a": {"image": "x", "count": json.Number(bigCount)}, "b": {"count": json.Number("7")}}, stored(t, ctrl, "flux"))
	mustChange(t, ctrl, "flux", "a", map[string]any{"image": nil})
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "base", image, "a cleared setting is the plugin-level value again")

	view, err := ctrl.ChangeOverrides(t.Context(), "flux", OverrideChange{Connection: "a", Clear: true})
	require.NoError(t, err)
	assert.Nil(t, view.Settings[0].Value)
	assert.Equal(t, tbl{"b": {"count": json.Number("7")}}, stored(t, ctrl, "flux"))
	_, count = holds(t, provider, "a")
	assert.Equal(t, 1, count)
}

func TestARefusalNamesOnlyWhatTheChangeAskedForAndStoresNothing(t *testing.T) {
	provider, client := startFlux(t, fluxSettings(false))
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)
	was := tbl{"a": {"image": "x"}, "other": {"image": "bad"}} // the plugin refuses the second entry too, and names it
	seed(t, ctrl, "flux", was)

	for name, tc := range map[string]struct {
		connection string
		patch      map[string]any
		want       violations
	}{
		"sorted":     {"a", map[string]any{"image": "bad", "count": -1}, violations{{Field: "count", Description: "invalid value"}, {Field: "image", Description: "invalid value"}}},
		"one":        {"a", map[string]any{"count": -1}, violations{{Field: "count", Description: "invalid value"}}},
		"connection": {"", map[string]any{"image": "x"}, violations{{Field: "", Description: "invalid connection ID"}}},
	} {
		_, err := try(ctrl, "flux", tc.connection, tc.patch)
		var invalid *pkgsettings.ValidationError
		require.ErrorAs(t, err, &invalid, name)
		assert.Equal(t, tc.want, invalid.Violations, name)
	}
	_, err := try(ctrl, "flux", "a", map[string]any{"count": -1})
	assert.NotContains(t, err.Error(), "image", "what the plugin said of another connection's entry is not the caller's")
	assert.Equal(t, was, stored(t, ctrl, "flux"))
	_, count := holds(t, provider, "a")
	assert.Equal(t, 1, count)
}

func TestStoredEntriesThePluginRefusesOrNoLongerDeclaresAreWithheldNotDropped(t *testing.T) {
	provider, client := startFlux(t, fluxSettings(false))
	ctrl, _ := newController(t)
	was := tbl{"good": {"image": "x"}, "refused": {"image": "bad"}, "retired": {"plain": "p"}}
	seed(t, ctrl, "flux", was)

	startPlugin(t, ctrl, "flux", client)

	assert.Equal(t, was, stored(t, ctrl, "flux"), "the plugin was given what it accepts, and the rest is kept as it was")
	image, _ := holds(t, provider, "refused")
	assert.Equal(t, "base", image)
	view, err := ctrl.ConnectionSettings("flux", "refused")
	require.NoError(t, err)
	assert.Equal(t, 2, view.Withheld)
	assert.Nil(t, view.Settings[1].Value, "the view does not claim an override the plugin does not hold")

	mustChange(t, ctrl, "flux", "new", map[string]any{"count": 5})
	was["new"] = map[string]any{"count": json.Number("5")}
	assert.Equal(t, was, stored(t, ctrl, "flux"), "a change to another connection leaves them alone")
	view = mustChange(t, ctrl, "flux", "refused", map[string]any{"image": nil}) // the person clears one
	delete(was, "refused")
	assert.Equal(t, was, stored(t, ctrl, "flux"))
	assert.Equal(t, 1, view.Withheld)
}

func TestAPluginRefusingEveryStoredValueLeavesTheTableAsItWasEvenWhenTheRoundsRunOut(t *testing.T) {
	for name, tc := range map[string]struct {
		entries int
		reached bool // the plugin was given the (empty) table it accepts
	}{"refuses all three": {3, true}, "refuses more than the rounds cover": {150, false}} { // 16 offenders are named a round, and 8 rounds are made: 128 are covered, and 16 more are named
		ctrl, sink := newController(t)
		was := tbl{}
		for i := range tc.entries {
			was[fmt.Sprintf("conn-%03d", i)] = map[string]any{"image": "old"}
		}
		seed(t, ctrl, "flux", was)
		provider, client := startFlux(t, fluxSettings(true))

		startPlugin(t, ctrl, "flux", client)

		assert.Equal(t, was, stored(t, ctrl, "flux"), name)
		image, _ := holds(t, provider, "conn-000")
		assert.Equal(t, "base", image, name)
		assert.Equal(t, map[bool]int{true: 0, false: 1}[tc.reached], warnings(sink), name)
		_, err := try(ctrl, "flux", "fresh", map[string]any{"image": "new"})
		if tc.reached {
			var invalid *pkgsettings.ValidationError
			require.ErrorAs(t, err, &invalid, name)
		} else {
			require.ErrorContains(t, err, "still refuses", name)
			assert.NotContains(t, err.Error(), "image", "the text is fixed: it names no entry")
		}
		assert.Equal(t, was, stored(t, ctrl, "flux"), "nor does the change that failed touch it: "+name)
	}
}

func TestAPluginThatStopsDeclaringASettingKeepsItsEntryAndGetsItBackWhenItDeclaresItAgain(t *testing.T) {
	ctrl, _ := newController(t)
	seed(t, ctrl, "flux", tbl{"a": {"image": "x", "count": json.Number("5")}})
	older := fluxSettings(false)
	older["image"] = pkgsettings.Setting{ID: "image", Type: pkgsettings.Text, Default: "base"} // no longer overridable
	provider, client := startFlux(t, older)

	startPlugin(t, ctrl, "flux", client)

	image, count := holds(t, provider, "a")
	assert.Equal(t, "base", image)
	assert.Equal(t, 5, count, "what it still declares is sent")
	assert.Equal(t, tbl{"a": {"image": "x", "count": json.Number("5")}}, stored(t, ctrl, "flux"), "and the other entry stays")
	require.NoError(t, ctrl.OnPluginStop("flux", config.PluginMeta{ID: "flux"}))

	provider, client = startFlux(t, fluxSettings(false))
	startPlugin(t, ctrl, "flux", client)

	image, _ = holds(t, provider, "a")
	assert.Equal(t, "x", image)
}

func TestAnEchoThatDoesNotMatchWhatWasSentIsNotStored(t *testing.T) {
	for name, echo := range map[string]tbl{
		"an extra setting":          {"a": {"image": "x", "plain": "y"}},
		"an extra connection":       {"a": {"image": "x"}, "b": {"image": "y"}},
		"a connection with nothing": {"a": {}},
		"a different entry":         {"a": {"plain": "x"}},
		"an empty echo":             {},
	} {
		ctrl, _ := newController(t)
		install(ctrl, "p", newTablePlugin(func(_ context.Context, _ tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
			return pkgsettings.CommitResult{}, persist(echo)
		}))
		_, err := try(ctrl, "p", "a", map[string]any{"image": "x"})
		require.ErrorContains(t, err, "does not hold the entries it was sent", name)
		assert.Empty(t, stored(t, ctrl, "p"), name)
	}
	ctrl, _ := newController(t)
	install(ctrl, "p", newTablePlugin(func(_ context.Context, _ tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{Committed: true, Applied: true, Uncertain: false}, persist(tbl{"a": {"image": "X"}})
	}))
	view := mustChange(t, ctrl, "p", "a", map[string]any{"image": "x"})
	assert.Equal(t, tbl{"a": {"image": "X"}}, stored(t, ctrl, "p"), "a normalised value is the plugin's to give")
	assert.Equal(t, "X", view.Settings[0].Value)
}

// cutAcks makes the next cuts commits lose their acknowledgement, as a stream that breaks after the echo does.
func cutAcks(cuts, streams *atomic.Int32) grpc.DialOption {
	return grpc.WithStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		stream, err := streamer(ctx, desc, cc, method, opts...)
		streams.Add(1)
		return &cutStream{ClientStream: stream, cuts: cuts, sends: 0}, err
	})
}

type cutStream struct {
	grpc.ClientStream
	cuts  *atomic.Int32
	sends int
}

func (s *cutStream) SendMsg(m any) error {
	if s.sends++; s.sends == 2 && s.cuts.Add(-1) >= 0 { // the first message is the proposal, the second the acknowledgement
		return errors.New("the stream broke")
	}
	return s.ClientStream.SendMsg(m)
}

func TestACommitBrokenBetweenTheEchoAndTheAckIsSentOnceMoreAndSaysWhenItIsNotInSync(t *testing.T) {
	var cuts, streams atomic.Int32
	provider, client := startFlux(t, fluxSettings(false), cutAcks(&cuts, &streams))
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)

	streams.Store(0)
	cuts.Store(1)
	view := mustChange(t, ctrl, "flux", "a", map[string]any{"image": "x"})
	assert.True(t, view.InSync, "the second send reached the plugin")
	assert.EqualValues(t, 2, streams.Load())
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "x", image)

	streams.Store(0)
	cuts.Store(2)
	view = mustChange(t, ctrl, "flux", "a", map[string]any{"image": "y"})
	assert.False(t, view.InSync)
	assert.EqualValues(t, 2, streams.Load(), "sent once more, and no more")
	assert.Equal(t, tbl{"a": {"image": "y"}}, stored(t, ctrl, "flux"), "the table is stored")
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "x", image, "the plugin kept the table it had")
	view, err := ctrl.ConnectionSettings("flux", "a")
	require.NoError(t, err)
	assert.False(t, view.InSync, "the view says so too")

	cuts.Store(0)
	assert.True(t, mustChange(t, ctrl, "flux", "a", map[string]any{"image": "z"}).InSync, "the next change converges")
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "z", image)
}

func TestATableThePluginStoredButDidNotApplyIsNotInSync(t *testing.T) {
	ctrl, _ := newController(t)
	install(ctrl, "p", newTablePlugin(func(_ context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{Committed: true, Applied: false, Uncertain: false}, persist(sent)
	}))
	assert.False(t, mustChange(t, ctrl, "p", "a", map[string]any{"image": "x"}).InSync)
}

func TestAStoredChangeIsNotInSyncUntilThePluginAcknowledgesIt(t *testing.T) {
	ctrl, _ := newController(t)
	stored, gate := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(letGo)
	install(ctrl, "p", newTablePlugin(func(_ context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		err := persist(sent) // the table is stored; the plugin has not been told so
		close(stored)
		<-gate
		return pkgsettings.CommitResult{Committed: true, Applied: true, Uncertain: false}, err
	}))
	done := make(chan ConnectionView, 1)
	go func() { view, _ := try(ctrl, "p", "a", map[string]any{"image": "y"}); done <- view }()
	await(t, "the table to be stored", stored)

	view, err := ctrl.ConnectionSettings("p", "a")
	require.NoError(t, err)
	assert.Equal(t, "y", view.Settings[0].Value)
	assert.False(t, view.InSync, "stored, and not yet acknowledged by the plugin")
	letGo()
	assert.True(t, await(t, "the change", done).InSync)
}

func TestASendThatMayNotHaveReachedThePluginAtStartIsSaidAndTheViewKeepsSayingItUntilTheNextChange(t *testing.T) {
	for name, tc := range map[string]struct {
		err   error
		calls int32
	}{"the stream broke after the echo": {nil, 2}, "the plugin is gone": {status.Error(codes.Unavailable, "gone"), 1}} { // the first is sent once more, and no more
		var certain atomic.Bool
		plugin := newTablePlugin(func(ctx context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
			if certain.Load() {
				return accepts(ctx, sent, persist)
			}
			if tc.err != nil {
				return pkgsettings.CommitResult{}, tc.err
			}
			return pkgsettings.CommitResult{Committed: true, Applied: false, Uncertain: true}, persist(sent)
		})
		ctrl, sink := newController(t)
		seed(t, ctrl, "p", tbl{"a": {"image": "x"}})

		startPlugin(t, ctrl, "p", plugin)

		assert.Equal(t, tc.calls, plugin.calls.Load(), name)
		assert.Equal(t, 1, warnings(sink), name)
		view, err := ctrl.ConnectionSettings("p", "a")
		require.NoError(t, err, name)
		assert.False(t, view.InSync, name)
		certain.Store(true)
		assert.True(t, mustChange(t, ctrl, "p", "b", map[string]any{"image": "y"}).InSync, name)
	}
}

func TestAReadWhileAStartingPluginDrainsItsQueueIsNotInSync(t *testing.T) {
	ctrl, _ := newController(t)
	seed(t, ctrl, "p", tbl{"a": {"image": "x"}})
	plugin := &drainGate{tablePlugin: newTablePlugin(accepts), commits: atomic.Int32{}, reached: make(chan struct{}), gate: make(chan struct{})}
	letGo := sync.OnceFunc(func() { close(plugin.gate) })
	t.Cleanup(letGo)
	ctrl.pendingChanges["p"] = []pendingChange{{ctx: t.Context(), settings: map[string]any{}, persist: func(map[string]any) error { return nil }, done: make(chan commitOutcome, 1)}}
	started := make(chan error, 1)
	go func() { started <- ctrl.OnPluginStart("p", config.PluginMeta{ID: "p"}, pluginBackend{client: plugin}) }()
	await(t, "the queued change to reach the plugin", plugin.reached)

	view, err := ctrl.ConnectionSettings("p", "a")
	require.NoError(t, err)
	assert.Equal(t, "x", view.Settings[0].Value)
	assert.False(t, view.InSync, "the plugin has not been given its table")
	letGo()
	require.NoError(t, await(t, "the start", started))
	view, err = ctrl.ConnectionSettings("p", "a")
	require.NoError(t, err)
	assert.True(t, view.InSync)
}

func TestAPluginVersionThatDeclaresNothingOverridableLeavesNothingOutOfSync(t *testing.T) {
	ctrl, sink := newController(t)
	seed(t, ctrl, "p", tbl{"a": {"image": "x"}})
	startPlugin(t, ctrl, "p", newTablePlugin(func(context.Context, tbl, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{}, status.Error(codes.Unavailable, "gone")
	}))
	require.Equal(t, 1, warnings(sink), "the first version could not be sent its table")

	plain := newTablePlugin(accepts)
	plain.settings = map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text}}
	startPlugin(t, ctrl, "p", plain)

	view, err := ctrl.ConnectionSettings("p", "a")
	require.NoError(t, err)
	assert.True(t, view.InSync, "every entry is withheld: there is nothing to be out of sync")
	assert.Equal(t, 1, view.Withheld)
}

func TestTheInheritedValueIsReadAsItWasStoredNotThroughAFloat(t *testing.T) {
	ctrl, _ := newController(t)
	plugin := newTablePlugin(accepts)
	plugin.settings["count"] = pkgsettings.Setting{ID: "count", Type: pkgsettings.Integer, Default: 1, ConnectionOverridable: true}
	plugin.settings["limit"] = pkgsettings.Setting{ID: "limit", Type: pkgsettings.Integer, Default: 5, ConnectionOverridable: true}
	install(ctrl, "p", plugin)
	require.NoError(t, ctrl.store.SavePluginSettings("p", map[string]any{"count": json.Number(bigCount)}))

	view, err := ctrl.ConnectionSettings("p", "a")
	require.NoError(t, err)
	assert.Equal(t, json.Number(bigCount), view.Settings[0].Inherited, "a saved integer beyond 2^53")
	assert.Equal(t, 5, view.Settings[2].Inherited, "a default is what the plugin declared")
}

func TestChangesOfOnePluginSerialiseAndWaitOnlyAsLongAsTheirContextWhileOthersAndReadsDoNotWait(t *testing.T) {
	entered, gate := make(chan struct{}, 8), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(letGo) // a failed assertion must not leave the first change held in the plugin
	var sent []tbl
	slow := newTablePlugin(nil)
	slow.commit = func(ctx context.Context, overrides tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		sent = append(sent, maps.Clone(overrides))
		entered <- struct{}{}
		<-gate
		return accepts(ctx, overrides, persist)
	}
	ctrl, _ := newController(t)
	install(ctrl, "slow", slow)
	install(ctrl, "other", newTablePlugin(accepts))
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = try(ctrl, "slow", "a", map[string]any{"image": "a"}) })
	await(t, "the first change to reach the plugin", entered) // it holds the table

	giveUp := func() context.Context {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	var changed, reset, other, read error
	within(t, "a change that gives up with its context", func() {
		_, changed = ctrl.ChangeOverrides(giveUp(), "slow", OverrideChange{Connection: "x", Patch: map[string]any{"image": "x"}})
	})
	within(t, "a reset that gives up with its context", func() { reset = ctrl.ResetOverrides(giveUp(), "slow") })
	within(t, "another plugin's change", func() { _, other = try(ctrl, "other", "c", map[string]any{"image": "c"}) })
	within(t, "a read", func() { _, read = ctrl.ConnectionSettings("slow", "a") })
	require.ErrorIs(t, changed, context.DeadlineExceeded, "a change waits only as long as its context")
	require.ErrorIs(t, reset, context.DeadlineExceeded, "so does a reset")
	require.NoError(t, other)
	require.NoError(t, read)

	wg.Go(func() { _, _ = try(ctrl, "slow", "b", map[string]any{"image": "b"}) })
	letGo()
	wg.Wait()
	require.Len(t, sent, 2, "the change that gave up never reached the plugin")
	assert.Equal(t, tbl{"a": {"image": "a"}, "b": {"image": "b"}}, sent[1], "the second was built on the first one's table")
}

// askedDone is a context that says when it is first asked whether it is done, as a change does when it waits for the plugin's lock: by then the
// change has done everything it does before the lock.
type askedDone struct {
	context.Context
	asked chan struct{}
	once  sync.Once
}

func (c *askedDone) Done() <-chan struct{} {
	c.once.Do(func() { close(c.asked) })
	return c.Context.Done()
}

func TestAChangeThatWaitedThroughAReloadIsAppliedToThePluginAsItIsThen(t *testing.T) {
	oldPlugin, newPlugin := newTablePlugin(accepts), newTablePlugin(accepts)
	ctrl, _ := newController(t)
	install(ctrl, "p", oldPlugin)
	slot := ctrl.slot("p")
	require.NoError(t, slot.lock.Acquire(t.Context(), 1)) // another change holds the table
	waiter := &askedDone{Context: t.Context(), asked: make(chan struct{}), once: sync.Once{}}
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.ChangeOverrides(waiter, "p", OverrideChange{Connection: "a", Patch: map[string]any{"image": "x"}})
		done <- err
	}()
	await(t, "the change to ask for the plugin's lock", waiter.asked)
	install(ctrl, "p", newPlugin) // the plugin is reloaded while it waits
	slot.lock.Release(1)

	require.NoError(t, await(t, "the change", done))
	assert.Zero(t, oldPlugin.calls.Load(), "not the plugin it was in front of when it began to wait")
	assert.EqualValues(t, 1, newPlugin.calls.Load())
}

// refuses is the status a plugin answers a table with when it refuses entries, naming them in the order given.
func refuses(fields ...string) error {
	bad := &errdetails.BadRequest{}
	for _, field := range fields {
		bad.FieldViolations = append(bad.FieldViolations, &errdetails.BadRequest_FieldViolation{Field: field, Description: "refused"})
	}
	refusal, _ := status.New(codes.InvalidArgument, "refused "+fields[0]).WithDetails(bad)
	return refusal.Err()
}

func TestARefusalIsReadFromItsDetailsWhateverTheirOrder(t *testing.T) {
	ctrl, _ := newController(t)
	seed(t, ctrl, "p", tbl{"old": {"image": "z"}})
	plugin := newTablePlugin(func(ctx context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		if _, stale := sent["old"]; stale {
			return pkgsettings.CommitResult{}, refuses(pkgsettings.ConnectionField("old")) // the whole connection
		}
		if sent["b"]["image"] == "bad" {
			return pkgsettings.CommitResult{}, refuses(pkgsettings.OverrideField("b", "image"), pkgsettings.OverrideField("b", "count"))
		}
		return accepts(ctx, sent, persist)
	})
	plugin.settings["count"] = pkgsettings.Setting{ID: "count", Type: pkgsettings.Integer, ConnectionOverridable: true}
	install(ctrl, "p", plugin)

	_, err := try(ctrl, "p", "b", map[string]any{"image": "bad", "count": 1}) // the connection "old" is withheld first

	var invalid *pkgsettings.ValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, violations{{Field: "count", Description: "refused"}, {Field: "image", Description: "refused"}}, invalid.Violations, "sorted whatever the plugin's order")
	view := mustChange(t, ctrl, "p", "b", map[string]any{"image": "ok"})
	assert.Equal(t, 1, view.Withheld, "a stored connection the plugin refuses is withheld whole")
	assert.Equal(t, tbl{"old": {"image": "z"}, "b": {"image": "ok"}}, stored(t, ctrl, "p"))
}

func TestChangesThatReachNoPluginStoreNothing(t *testing.T) {
	ctrl, _ := newController(t)
	crashed := newTablePlugin(func(context.Context, tbl, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{}, status.Error(codes.Unavailable, "the plugin is gone")
	})
	older := newTablePlugin(func(context.Context, tbl, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{}, sdksettings.ErrOverridesUnsupported
	})
	declaresNothing, plain := newTablePlugin(accepts), newTablePlugin(accepts)
	declaresNothing.settings = map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text}}
	cannotCommit := newMockProvider(map[string]pkgsettings.Setting{"image": {ID: "image", Type: pkgsettings.Text, ConnectionOverridable: true}})
	for id, plugin := range map[string]Provider{"crashed": crashed, "older": older, "none": declaresNothing, "plain": plain, "cannot": cannotCommit} {
		install(ctrl, id, plugin)
	}
	install(ctrl, "starting", newTablePlugin(accepts))
	delete(ctrl.schemaCache, "starting") // it has started and not hydrated yet
	ctrl.hydrated["starting"] = false
	patch := map[string]any{"image": "x"}

	_, err := try(ctrl, "never-started", "a", patch)
	var missing *apperror.AppError
	require.ErrorAs(t, err, &missing)
	assert.Equal(t, apperror.TypePluginNotFound, missing.Type)
	_, err = try(ctrl, "crashed", "a", patch)
	assert.Equal(t, codes.Unavailable, status.Code(err))
	require.NotErrorIs(t, err, sdksettings.ErrOverridesUnsupported, "a plugin that is gone is not one that cannot hold a table")
	for _, id := range []string{"older", "none", "cannot"} {
		_, err = try(ctrl, id, "a", patch)
		require.ErrorIs(t, err, sdksettings.ErrOverridesUnsupported, id)
	}
	_, err = try(ctrl, "starting", "a", patch)
	require.ErrorAs(t, err, &missing, "a plugin that is still starting is not running yet")
	_, err = try(ctrl, "plain", "a", map[string]any{"plain": "x"})
	require.ErrorIs(t, err, settingsstore.ErrNotOverridable)
	require.NoError(t, ctrl.ResetOverrides(t.Context(), "none"))
	assert.Zero(t, declaresNothing.calls.Load()+plain.calls.Load(), "nothing is sent to a plugin with nothing to hold or for a setting it does not allow")
	require.ErrorContains(t, ctrl.ResetOverrides(t.Context(), "crashed"), "gone")
	view, err := ctrl.ConnectionSettings("crashed", "a")
	require.NoError(t, err)
	assert.False(t, view.InSync, "a reset that did not reach the plugin leaves it out of sync")
	for _, id := range []string{"never-started", "older", "none", "plain", "cannot"} {
		assert.Empty(t, stored(t, ctrl, id), id)
	}
}

func TestAStoppedPluginsViewComesFromWhatItLastDeclaredAndSaysItIsNotRunning(t *testing.T) {
	ctrl, _ := newController(t)
	install(ctrl, "p", newTablePlugin(accepts))
	mustChange(t, ctrl, "p", "a", map[string]any{"image": "x"})
	require.NoError(t, ctrl.OnPluginStop("p", config.PluginMeta{ID: "p"}))

	view, err := ctrl.ConnectionSettings("p", "a")
	require.NoError(t, err)
	assert.Equal(t, ConnectionView{Running: false, InSync: false, Withheld: 0, Settings: []settingsservice.ConnectionSetting{{ID: "image", Type: pkgsettings.Text, Inherited: "base", Value: "x"}}}, view)
	_, err = try(ctrl, "p", "a", map[string]any{"image": "y"})
	var missing *apperror.AppError
	require.ErrorAs(t, err, &missing, "a change needs a running plugin")
	_, err = ctrl.ConnectionSettings("unknown", "a")
	require.ErrorAs(t, err, &missing)
}

func TestAnUnreadableTableIsReportedAtStartAndOnlyAResetReplacesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	planted, err := settingsstore.Open(path)
	require.NoError(t, err)
	require.NoError(t, planted.Close())
	db, err := bolt.Open(path, 0o600, nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("connection-settings")).Put([]byte("flux"), []byte("{broken"))
	}))
	require.NoError(t, db.Close())
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	ctrl, sink := recordingController(t, store)
	provider, client := startFlux(t, fluxSettings(false))

	startPlugin(t, ctrl, "flux", client)

	assert.Equal(t, 1, warnings(sink), "start reports it where plugin settings errors are reported")
	_, err = try(ctrl, "flux", "a", map[string]any{"image": "x"})
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt)
	view, err := ctrl.ConnectionSettings("flux", "a")
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt)
	assert.Equal(t, ConnectionView{}, view, "an error comes with no view")
	_, err = store.LoadOverrides("flux")
	require.ErrorIs(t, err, settingsstore.ErrOverridesCorrupt, "nothing but a reset replaces it")

	require.NoError(t, ctrl.ResetOverrides(t.Context(), "flux"))
	mustChange(t, ctrl, "flux", "a", map[string]any{"image": "x"})
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "x", image)
	require.NoError(t, ctrl.ResetOverrides(t.Context(), "flux"))
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "base", image, "a reset empties the running plugin's table too")
	assert.Empty(t, stored(t, ctrl, "flux"))
	require.NoError(t, ctrl.OnPluginStop("flux", config.PluginMeta{ID: "flux"}))
	require.NoError(t, ctrl.ResetOverrides(t.Context(), "flux"), "and works with the plugin stopped")
}

type flakyList struct {
	*sdksettings.Client
	failures atomic.Int32
}

func (f *flakyList) ListSettings() map[string]pkgsettings.Setting {
	if f.failures.Add(-1) >= 0 {
		return nil
	}
	return f.Client.ListSettings()
}

func TestStartSendsTheStoredTableAgainAtEachStartAndAfterAHydrationRetry(t *testing.T) {
	ctrl, sink := newController(t)
	require.NoError(t, ctrl.store.SavePluginSettings("flux", map[string]any{"image": "plugin-level"}))
	seed(t, ctrl, "flux", tbl{"a": {"image": "x", "count": json.Number(bigCount)}})
	provider, client := startFlux(t, fluxSettings(false))
	startPlugin(t, ctrl, "flux", client)
	_, count := holds(t, provider, "a")
	assert.Equal(t, 9007199254740993, count, "the table reached the plugin, numbers exact")
	view, err := ctrl.ConnectionSettings("flux", "a")
	require.NoError(t, err)
	assert.Equal(t, "plugin-level", view.Settings[1].Inherited, "the plugin-level value is the stored one")
	require.NoError(t, ctrl.OnPluginStop("flux", config.PluginMeta{ID: "flux"}))

	provider, client = startFlux(t, fluxSettings(false)) // a new process, with no table
	flaky := &flakyList{Client: client}
	flaky.failures.Store(1)
	startPlugin(t, ctrl, "flux", flaky) // hydration stops at once: no schema
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "base", image, "no table is sent before the plugin has hydrated")
	_, err = rootSnapshot(ctrl, "flux") // a snapshot retries the hydration
	require.NoError(t, err)
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "x", image, "which sends it")

	declaresNothing := newTablePlugin(accepts)
	declaresNothing.settings = map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text}}
	seed(t, ctrl, "old", tbl{"a": {"image": "x"}})
	startPlugin(t, ctrl, "old", declaresNothing)
	assert.Zero(t, declaresNothing.calls.Load(), "a plugin that declares nothing to override is not called")
	assert.Zero(t, warnings(sink), "nor is anything said of it")
	assert.Equal(t, tbl{"a": {"image": "x"}}, stored(t, ctrl, "old"))

	var sent tbl
	lenient := newTablePlugin(func(ctx context.Context, overrides tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		sent = overrides
		return accepts(ctx, overrides, persist)
	})
	seed(t, ctrl, "lenient", tbl{"a": {"image": "x", "plain": "y"}})
	startPlugin(t, ctrl, "lenient", lenient)
	assert.Equal(t, tbl{"a": {"image": "x"}}, sent, "an entry of a setting it does not allow is not sent, though this plugin would take it")
	assert.Equal(t, tbl{"a": {"image": "x", "plain": "y"}}, stored(t, ctrl, "lenient"))
}

func TestAStoreThatRefusesTheTableFailsTheChangeAndTheCallersContextReachesThePlugin(t *testing.T) {
	type ctxKey struct{}
	var seen context.Context
	ctrl, _ := newController(t)
	install(ctrl, "p", newTablePlugin(func(ctx context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		seen = ctx
		return accepts(ctx, sent, persist)
	}))

	_, err := ctrl.ChangeOverrides(context.WithValue(t.Context(), ctxKey{}, "caller"), "p", OverrideChange{Connection: "", Patch: map[string]any{"image": "x"}}) // this plugin takes a nameless connection, the store does not

	require.ErrorIs(t, err, settingsstore.ErrOverridesLimit)
	assert.Equal(t, "caller", seen.Value(ctxKey{}))
}
