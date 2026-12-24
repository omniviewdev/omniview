package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksettings "github.com/omniviewdev/plugin-sdk/pkg/v1/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// What a page sees of connection settings is the binding's answer as JSON: numbers as digits, a refusal as a word, and the setting's own words for a value it refused.

const (
	negative = "-9007199254740993" // beyond -2^53
	words    = "A count cannot be negative."
	secret   = "registry.example/never-logged:1"
)

// page starts flux, with an Integer `offset` that takes any number and a count that says why it refuses, behind the real wire. It returns what a page calls: the binding over the controller as main.go builds it, and the events the service emits.
func page(t *testing.T, ctrl *controller) (pkgsettings.Provider, *settingsservice.Binding, chan settingsservice.Change) {
	t.Helper()
	declared := fluxSettings(false)
	declared["offset"] = pkgsettings.Setting{ID: "offset", Label: "Offset", Type: pkgsettings.Integer, Default: 0, ConnectionOverridable: true}
	count := declared["count"]
	count.Validator = func(value any) pkgsettings.ValidationResult {
		number, _ := value.(int)
		return pkgsettings.ValidationResult{Valid: number >= 0, Code: "negative", Message: words}
	}
	declared["count"] = count
	provider, client := startFlux(t, declared)
	startPlugin(t, ctrl, "flux", client)
	service, err := settingsservice.Initialize(settingsservice.Options{Store: ctrl.store, Categories: nil, Migrations: nil, Logger: nil})
	require.NoError(t, err)
	service.AttachPlugins(ctrl)
	told := make(chan settingsservice.Change, 32)
	service.SetChangeHandler(func(change settingsservice.Change) { told <- change })
	return provider, &settingsservice.Binding{Service: service}, told
}

// unreadable is a controller over a store whose table for "flux" cannot be read, and the flux plugin to start on it.
func unreadable(t *testing.T) (*controller, *sdksettings.Client) {
	t.Helper()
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
	ctrl, _ := recordingController(t, store)
	_, client := startFlux(t, fluxSettings(false))
	return ctrl, client
}

func TestNumbersCrossAsDigitsBeyondWhatAFloatHolds(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding, _ := page(t, ctrl)

	for id, digits := range map[string]string{"count": bigCount, "offset": negative} {
		written := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{id: digits}, nil, false)
		require.Empty(t, written.Refusal, id)
		for way, answer := range map[string]settingsservice.ConnectionResult{"write": written, "read": binding.GetConnectionSettings("flux", "a")} {
			text, err := json.Marshal(answer)
			require.NoError(t, err)
			assert.Regexp(t, `"id":"`+id+`"[^}]*"value":"`+digits+`"`, string(text), id+" "+way+": a string, which JSON.parse does not round")
		}
		exact, err := pkgsettings.ForConnection(provider, "a").GetInt(id)
		require.NoError(t, err)
		assert.Equal(t, digits, strconv.Itoa(exact), id+": the plugin holds the number exactly")
	}
}

func TestOnlyANumberIsSaidAsDigits(t *testing.T) {
	for _, c := range []struct{ in, out any }{
		{json.Number("9007199254740993"), "9007199254740993"}, {1, "1"}, {2.5, "2.5"}, {-3, "-3"},
		{"a text stored before the setting became a number", "a text stored before the setting became a number"}, {true, true}, {nil, nil}, {[]string{"a"}, []string{"a"}},
	} {
		assert.Equal(t, c.out, digits(c.in), fmt.Sprint(c.in))
	}
}

func TestATextThatIsNoJSONNumberIsRefusedAsInvalidWithItsFieldAndNothingIsStored(t *testing.T) {
	ctrl, _ := newController(t)
	_, binding, _ := page(t, ctrl)

	for _, text := range []string{"+5", ".5", "5.", "00012", "NaN", "Inf", "0x1p4", "1_0", " 5", "5 ", "12x", ""} { // an empty text is not a zero: json.Number("") is
		refused := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"offset": text}, nil, false)

		assert.Equal(t, "invalid", refused.Refusal, text)
		assert.Contains(t, refused.Fields, "offset", text)
	}

	assert.Empty(t, stored(t, ctrl, "flux"))
}

func TestAValueTheSettingRefusesIsRefusedInItsOwnWordsAndNothingIsStored(t *testing.T) {
	ctrl, _ := newController(t)
	_, binding, _ := page(t, ctrl)

	refused := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"count": "-3", "image": "x"}, nil, false)

	assert.Equal(t, "invalid", refused.Refusal)
	assert.Equal(t, map[string]string{"count": words}, refused.Fields, "the setting's words, for the setting alone, and not the SDK's `invalid value`")
	assert.Empty(t, stored(t, ctrl, "flux"), "the value that was fine is not stored either")
}

func TestARefusalNamesAtMost16SettingsAndEachInAtMost256Characters(t *testing.T) {
	var named []pkgsettings.FieldViolation
	for i := range 20 {
		named = append(named, pkgsettings.FieldViolation{Field: fmt.Sprintf("setting-%02d", i), Description: strings.Repeat("é", 300)})
	}

	result := resultOf(ConnectionView{Settings: nil, Running: false, InSync: false, Withheld: 0}, &pkgsettings.ValidationError{Err: errors.New("refused"), Violations: named})

	assert.Len(t, result.Fields, 16)
	for field, said := range result.Fields {
		assert.Equal(t, 256, utf8.RuneCountInString(said), field)
	}
}

func TestACancelledCallAsksThePluginNothingAndStoresNothing(t *testing.T) {
	var asked atomic.Int32
	declared := fluxSettings(false)
	count := declared["count"]
	count.Validator = func(any) pkgsettings.ValidationResult {
		asked.Add(1)
		return pkgsettings.ValidationResult{Valid: true}
	}
	declared["count"] = count
	_, client := startFlux(t, declared)
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)
	asked.Store(0) // the start asked for the values it hydrated
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	result := ctrl.WriteConnection(ctx, "flux", "a", map[string]any{"count": "5", "image": "x"}, nil, false)

	assert.Equal(t, "failed", result.Refusal)
	assert.Zero(t, asked.Load())
	assert.Empty(t, stored(t, ctrl, "flux"))
}

func TestAWriteAClearARefusalAndAResetAreEachToldAndAResetEmptiesEveryConnection(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding, told := page(t, ctrl)
	change := settingsservice.Change{Scope: settingsservice.Scope{Kind: "connection", PluginID: "flux"}}

	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil, false)
	assert.Equal(t, change, await(t, "the write", told), "every window hears of it, for the plugin and not for a connection, and no category is named")
	binding.CommitConnectionSettings(t.Context(), "flux", "a", nil, []string{"image"}, false)
	assert.Equal(t, change, await(t, "the clear", told))
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "base", image, "a cleared setting is the plugin-level value again")
	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "bad"}, nil, false)
	assert.Equal(t, change, await(t, "the refusal", told), "a refusal is told too")
	binding.GetConnectionSettings("flux", "a")
	assert.Empty(t, told, "a read tells no one")

	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil, false)
	binding.CommitConnectionSettings(t.Context(), "flux", "b", map[string]any{"image": "y"}, nil, false)
	await(t, "the write of a", told)
	await(t, "the write of b", told)
	assert.Empty(t, binding.ResetConnectionSettings(t.Context(), "flux").Refusal)
	assert.Equal(t, change, await(t, "the reset", told))
	for _, connection := range []string{"a", "b"} {
		image, _ = holds(t, provider, connection)
		assert.Equal(t, "base", image, connection)
	}
	assert.Empty(t, stored(t, ctrl, "flux"))
}

func TestClearAllClearsEverythingOneConnectionHoldsTheWithheldToo(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding, _ := page(t, ctrl)
	_, err := ctrl.store.ReplaceOverrides("flux", tbl{"a": {"image": "x", "gone": "g"}, "b": {"image": "y"}}) // "gone" is no setting of the plugin: withheld, which no `clear` can name
	require.NoError(t, err)
	assert.Equal(t, 1, binding.GetConnectionSettings("flux", "a").Withheld)

	cleared := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "not sent"}, []string{"count"}, true)

	require.Empty(t, cleared.Refusal)
	assert.Zero(t, cleared.Withheld)
	assert.Equal(t, tbl{"b": {"image": "y"}}, stored(t, ctrl, "flux"), "the other connection keeps its value, and `set` is not done with `clearAll`")
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "base", image)
}

func TestAResetOfAPluginThatNeverRanAndHoldsNothingIsNotFoundAndWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	ctrl, _ := recordingController(t, store)
	_, err = store.ReplaceOverrides("left-behind", tbl{"a": {"image": "x"}})
	require.NoError(t, err)

	assert.Equal(t, "notRunning", ctrl.ResetConnections(t.Context(), "never-ran").Refusal)
	assert.Empty(t, ctrl.ResetConnections(t.Context(), "left-behind").Refusal, "what a plugin that is not running holds is reset")

	require.NoError(t, store.Close())
	db, err := bolt.Open(path, 0o600, &bolt.Options{ReadOnly: true})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.View(func(tx *bolt.Tx) error {
		assert.Equal(t, 1, tx.Bucket([]byte("connection-settings")).Stats().KeyN, "the key of the plugin that held a table, and none for the one that never ran")
		return nil
	}))
}

func TestAReaderThatReadsAtEachEventEndsOnWhatAReadSaysNowWhenTheStoredTableIsUnreadable(t *testing.T) {
	ctrl, client := unreadable(t)
	var last settingsservice.ConnectionResult
	ctrl.OnConnectionSettingsChange(func(plugin string) { last = ctrl.ReadConnection(plugin, "a") })

	startPlugin(t, ctrl, "flux", client)

	assert.Equal(t, "corrupt", ctrl.ReadConnection("flux", "a").Refusal)
	assert.Equal(t, "corrupt", last.Refusal, "the last event was told once the plugin was running, and the reader read what is there now")
}

func TestAnUnreadableTableIsCorruptAndOnlyAResetOfEveryConnectionClearsIt(t *testing.T) {
	ctrl, client := unreadable(t)
	startPlugin(t, ctrl, "flux", client)

	assert.Equal(t, "corrupt", ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil, false).Refusal)
	assert.Equal(t, "corrupt", ctrl.WriteConnection(t.Context(), "flux", "a", nil, nil, true).Refusal, "a clear of one connection reads the table too")

	assert.Empty(t, ctrl.ResetConnections(t.Context(), "flux").Refusal)
	read := ctrl.ReadConnection("flux", "a")
	assert.True(t, read.Running && read.InSync && read.Refusal == "")
	assert.Empty(t, ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil, false).Refusal)
}

func TestAnErrorIsOneWordAndNothingOfItsTextIsSaid(t *testing.T) {
	invalid := &pkgsettings.ValidationError{Err: errors.New("refused " + secret), Violations: []pkgsettings.FieldViolation{{Field: "image", Description: "invalid value"}}}
	for name, tc := range map[string]struct {
		err     error
		refusal string
	}{
		"a value the plugin refused":            {invalid, "invalid"},
		"a plugin that is not there":            {apperror.PluginNotFound(secret), "notRunning"},
		"a plugin that went away":               {fmt.Errorf("calling %s: %w", secret, status.Error(codes.Unavailable, secret)), "notRunning"},
		"a plugin from before the SDK table":    {sdksettings.ErrOverridesUnsupported, "unsupported"},
		"a setting that is not overridable":     {fmt.Errorf("%s: %w", secret, settingsstore.ErrNotOverridable), "unsupported"},
		"a stored table that cannot be read":    {settingsstore.ErrOverridesCorrupt, "corrupt"},
		"a table over a limit":                  {settingsstore.ErrOverridesLimit, "failed"},
		"a caller that gave up":                 {context.Canceled, "failed"},
		"anything else, which may name a value": {errors.New("write " + secret), "failed"},
	} {
		result := resultOf(ConnectionView{Settings: nil, Running: false, InSync: false, Withheld: 0}, tc.err)
		assert.Equal(t, tc.refusal, result.Refusal, name)
		text, err := json.Marshal(result)
		require.NoError(t, err)
		assert.NotContains(t, string(text), secret, name)
	}
	assert.Equal(t, map[string]string{"image": "invalid value"}, resultOf(ConnectionView{Settings: nil, Running: false, InSync: false, Withheld: 0}, invalid).Fields, "the plugin's words for each setting, by its ID")
}

func TestNothingAPageWritesIsLogged(t *testing.T) {
	ctrl, sink := newController(t)
	page(t, ctrl)

	ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": secret, "count": "-1"}, nil, false)
	ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": secret}, nil, false)
	ctrl.ReadConnection("flux", "a")

	for _, record := range sink.Records() {
		assert.NotContains(t, fmt.Sprintf("%+v", record), secret)
	}
}

func TestEveryMoveOfRunningAndInStepIsToldOnce(t *testing.T) {
	ctrl, _ := newController(t)
	told := make(chan string, 16)
	ctrl.OnConnectionSettingsChange(func(plugin string) { told <- plugin })
	moves := func() int {
		n := len(told)
		for range n {
			<-told
		}
		return n
	}

	_, client := startFlux(t, fluxSettings(false))
	startPlugin(t, ctrl, "flux", client)
	assert.Equal(t, 2, moves(), "running, then in step once the stored table is sent")
	require.NoError(t, ctrl.OnPluginStop("flux", config.PluginMeta{ID: "flux"}))
	assert.Equal(t, 1, moves(), "no longer running")
	read := ctrl.ReadConnection("flux", "a")
	assert.False(t, read.Running || read.Refusal != "", "a stopped plugin is read from the store")

	var uncertain atomic.Bool
	install(ctrl, "slow", newTablePlugin(func(_ context.Context, sent tbl, persist pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{Committed: true, Applied: !uncertain.Load(), Uncertain: uncertain.Load()}, persist(sent)
	}))
	uncertain.Store(true)
	ctrl.WriteConnection(t.Context(), "slow", "a", map[string]any{"image": "x"}, nil, false)
	assert.Equal(t, 1, moves(), "the plugin may not hold the table: no longer in step")
	uncertain.Store(false)
	ctrl.WriteConnection(t.Context(), "slow", "a", map[string]any{"image": "y"}, nil, false)
	assert.Equal(t, 1, moves(), "a send that is acknowledged: in step again")
	ctrl.ResetConnections(t.Context(), "slow")
	assert.Equal(t, 2, moves(), "a reset sends the emptied table: out of step, then in step")
	_, plain := startFlux(t, map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text, Default: "p"}})
	startPlugin(t, ctrl, "plain", plain)
	assert.Equal(t, 2, moves(), "a plugin that declares nothing overridable has nothing to send: running, then in step")
}
