package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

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

// wordy is fluxSettings with an Integer `offset` that takes any number, and a count that says why it refuses.
func wordy() map[string]pkgsettings.Setting {
	declared := fluxSettings(false)
	declared["offset"] = pkgsettings.Setting{ID: "offset", Label: "Offset", Type: pkgsettings.Integer, Default: 0, ConnectionOverridable: true}
	count := declared["count"]
	count.Validator = func(value any) pkgsettings.ValidationResult {
		number, _ := value.(int)
		return pkgsettings.ValidationResult{Valid: number >= 0, Code: "negative", Message: words}
	}
	declared["count"] = count
	return declared
}

// bound is the binding a page calls, over the controller, as main.go builds it.
func bound(t *testing.T, ctrl *controller) (*settingsservice.Binding, chan settingsservice.Scope) {
	t.Helper()
	service, err := settingsservice.Initialize(settingsservice.Options{Store: ctrl.store, Categories: nil, Migrations: nil, Logger: nil})
	require.NoError(t, err)
	service.AttachPlugins(ctrl)
	told := make(chan settingsservice.Scope, 8)
	service.SetChangeHandler(func(scope settingsservice.Scope) { told <- scope })
	return &settingsservice.Binding{Service: service}, told
}

// unreadable is a store whose table for "flux" cannot be read.
func unreadable(t *testing.T) *settingsstore.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.db")
	first, err := settingsstore.Open(path)
	require.NoError(t, err)
	require.NoError(t, first.Close())
	db, err := bolt.Open(path, 0o600, nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("connection-settings")).Put([]byte("flux"), []byte("{broken"))
	}))
	require.NoError(t, db.Close())
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func valueOf(result settingsservice.ConnectionResult, id string) (any, any) {
	for _, setting := range result.Settings {
		if setting.ID == id {
			return setting.Inherited, setting.Value
		}
	}
	return nil, nil
}

func TestAPageWritesAndReadsIntegersAsDigitsBeyondWhatAFloatHolds(t *testing.T) {
	provider, client := startFlux(t, wordy())
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)
	binding, _ := bound(t, ctrl)

	written := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"count": bigCount, "offset": negative, "image": "x"}, nil)

	require.Empty(t, written.Refusal)
	inherited, count := valueOf(written, "count")
	assert.Equal(t, "1", inherited, "the plugin-level value is digits too")
	assert.Equal(t, bigCount, count)
	_, offset := valueOf(written, "offset")
	assert.Equal(t, negative, offset)
	text, err := json.Marshal(written)
	require.NoError(t, err)
	assert.Contains(t, string(text), `"value":"`+bigCount+`"`, "on the wire a string, which JSON.parse does not round")
	_, held := holds(t, provider, "a")
	assert.Equal(t, 9007199254740993, held, "the plugin holds the number exactly")
	exact, err := pkgsettings.ForConnection(provider, "a").GetInt("offset")
	require.NoError(t, err)
	assert.Equal(t, -9007199254740993, exact)

	read := binding.GetConnectionSettings("flux", "a")
	_, count = valueOf(read, "count")
	assert.Equal(t, bigCount, count, "a read says the digits that were stored")
	_, other := valueOf(binding.GetConnectionSettings("flux", "b"), "count")
	assert.Nil(t, other, "another connection holds none")
}

func TestAValueTheSettingRefusesIsRefusedInItsOwnWordsAndNothingIsStored(t *testing.T) {
	_, client := startFlux(t, wordy())
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)
	binding, _ := bound(t, ctrl)

	refused := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"count": "-3", "image": "x"}, nil)

	assert.Equal(t, "invalid", refused.Refusal)
	assert.Equal(t, map[string]string{"count": words}, refused.Fields, "the setting's words, for the setting that was refused alone, and not the SDK's `invalid value`")
	assert.Empty(t, stored(t, ctrl, "flux"), "the value that was fine is not stored either")
	for _, text := range []string{"12x", ""} { // an empty text is not a zero: json.Number("") is
		notANumber := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"count": text}, nil)
		assert.Equal(t, "invalid", notANumber.Refusal, text)
		assert.Contains(t, notANumber.Fields, "count", text)
	}
	assert.Empty(t, stored(t, ctrl, "flux"))
}

func TestAWriteSetsAndClearsAndAPageIsToldOfEachChange(t *testing.T) {
	provider, client := startFlux(t, wordy())
	ctrl, _ := newController(t)
	startPlugin(t, ctrl, "flux", client)
	binding, told := bound(t, ctrl)

	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil)
	assert.Equal(t, settingsservice.Scope{Kind: "connection", PluginID: "flux"}, await(t, "the event of the change", told), "every window hears of a write, for the plugin and not for a connection")
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "x", image)

	cleared := binding.CommitConnectionSettings(t.Context(), "flux", "a", nil, []string{"image"})
	await(t, "the event of the change", told)
	_, value := valueOf(cleared, "image")
	assert.Nil(t, value)
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "base", image, "a cleared setting is the plugin-level value again")

	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "bad"}, nil)
	assert.Equal(t, settingsservice.Scope{Kind: "connection", PluginID: "flux"}, await(t, "the event of the change", told), "a refusal is told too: the sync state may have moved")
	binding.GetConnectionSettings("flux", "a")
	binding.ResetConnectionSettings(t.Context(), "flux", "a")
	assert.Equal(t, "connection", (await(t, "the event of the change", told)).Kind)
	assert.Empty(t, told, "a read tells no one")
}

func TestEachWayAWriteCannotBeDoneIsAWord(t *testing.T) {
	ctrl, _ := newController(t)
	install(ctrl, "crashed", newTablePlugin(func(context.Context, tbl, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{}, status.Error(codes.Unavailable, "the plugin at "+secret+" is gone")
	}))
	install(ctrl, "older", newTablePlugin(func(context.Context, tbl, pkgsettings.OverridesPersistFunc) (pkgsettings.CommitResult, error) {
		return pkgsettings.CommitResult{}, sdksettings.ErrOverridesUnsupported
	}))
	install(ctrl, "plain", newTablePlugin(accepts))
	install(ctrl, "stopped", newTablePlugin(accepts))
	require.NoError(t, ctrl.OnPluginStop("stopped", config.PluginMeta{ID: "stopped"}))
	set := map[string]any{"image": secret}

	for plugin, want := range map[string]string{"crashed": "notRunning", "stopped": "notRunning", "never-started": "notRunning", "older": "unsupported"} {
		assert.Equal(t, want, ctrl.WriteConnection(t.Context(), plugin, "a", set, nil).Refusal, plugin)
	}
	assert.Equal(t, "unsupported", ctrl.WriteConnection(t.Context(), "plain", "a", map[string]any{"plain": secret}, nil).Refusal, "a setting the plugin does not let a connection override")
	assert.Equal(t, "notRunning", ctrl.ReadConnection("never-started", "a").Refusal)
	assert.False(t, ctrl.ReadConnection("stopped", "a").Running, "a stopped plugin is read from the store")
	assert.Empty(t, ctrl.ReadConnection("stopped", "a").Refusal)
}

func TestAnUnreadableTableIsCorruptAndOnlyAResetClearsIt(t *testing.T) {
	provider, client := startFlux(t, wordy())
	ctrl, _ := recordingController(t, unreadable(t))
	startPlugin(t, ctrl, "flux", client)

	assert.Equal(t, "corrupt", ctrl.ReadConnection("flux", "a").Refusal)
	assert.Equal(t, "corrupt", ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil).Refusal)

	reset := ctrl.ResetConnections(t.Context(), "flux", "a")
	assert.Empty(t, reset.Refusal)
	assert.True(t, reset.InSync)
	assert.Empty(t, ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil).Refusal)
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "x", image)
	ctrl.ResetConnections(t.Context(), "flux", "b")
	image, _ = holds(t, provider, "a")
	assert.Equal(t, "base", image, "a reset empties every connection of the plugin")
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
		result := resultOf(ConnectionView{}, tc.err)
		assert.Equal(t, tc.refusal, result.Refusal, name)
		text, err := json.Marshal(result)
		require.NoError(t, err)
		assert.NotContains(t, string(text), secret, name)
	}
	assert.Equal(t, map[string]string{"image": "invalid value"}, resultOf(ConnectionView{}, invalid).Fields, "the plugin's words for each setting, by its ID")
}

func TestNothingAPageWritesIsLogged(t *testing.T) {
	_, client := startFlux(t, wordy())
	ctrl, sink := newController(t)
	startPlugin(t, ctrl, "flux", client)

	ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": secret, "count": "-1"}, nil)
	ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": secret}, nil)
	ctrl.ReadConnection("flux", "a")
	ctrl.ResetConnections(t.Context(), "flux", "a")

	for _, record := range sink.Records() {
		assert.NotContains(t, fmt.Sprintf("%+v", record), secret)
	}
}
