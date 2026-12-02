package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
func page(t *testing.T, ctrl *controller) (pkgsettings.Provider, *settingsservice.Binding, chan settingsservice.Scope) {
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
	told := make(chan settingsservice.Scope, 8)
	service.SetChangeHandler(func(scope settingsservice.Scope) { told <- scope })
	return provider, &settingsservice.Binding{Service: service}, told
}

func TestNumbersCrossAsDigitsBeyondWhatAFloatHolds(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding, _ := page(t, ctrl)

	for id, digits := range map[string]string{"count": bigCount, "offset": negative} {
		written := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{id: digits}, nil)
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

func TestAValueTheSettingRefusesIsRefusedInItsOwnWordsAndNothingIsStored(t *testing.T) {
	ctrl, _ := newController(t)
	_, binding, _ := page(t, ctrl)

	refused := binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"count": "-3", "image": "x"}, nil)

	assert.Equal(t, "invalid", refused.Refusal)
	assert.Equal(t, map[string]string{"count": words}, refused.Fields, "the setting's words, for the setting alone, and not the SDK's `invalid value`")
	for _, text := range []string{"12x", ""} { // an empty text is not a zero: json.Number("") is
		assert.Contains(t, binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"count": text}, nil).Fields, "count", text)
	}
	assert.Empty(t, stored(t, ctrl, "flux"), "the value that was fine is not stored either")
}

func TestAWriteAClearARefusalAndAResetAreEachToldAndAResetEmptiesEveryConnection(t *testing.T) {
	ctrl, _ := newController(t)
	provider, binding, told := page(t, ctrl)
	scope := settingsservice.Scope{Kind: "connection", PluginID: "flux"}

	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil)
	assert.Equal(t, scope, await(t, "the write", told), "every window hears of it, for the plugin and not for a connection")
	binding.CommitConnectionSettings(t.Context(), "flux", "a", nil, []string{"image"})
	assert.Equal(t, scope, await(t, "the clear", told))
	image, _ := holds(t, provider, "a")
	assert.Equal(t, "base", image, "a cleared setting is the plugin-level value again")
	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "bad"}, nil)
	assert.Equal(t, scope, await(t, "the refusal", told), "a refusal is told too")
	binding.GetConnectionSettings("flux", "a")
	assert.Empty(t, told, "a read tells no one")

	binding.CommitConnectionSettings(t.Context(), "flux", "a", map[string]any{"image": "x"}, nil)
	binding.CommitConnectionSettings(t.Context(), "flux", "b", map[string]any{"image": "y"}, nil)
	await(t, "the write of a", told)
	await(t, "the write of b", told)
	reset := binding.ResetConnectionSettings(t.Context(), "flux", "a")
	assert.Equal(t, scope, await(t, "the reset", told))
	assert.True(t, reset.Running && reset.InSync && reset.Refusal == "")
	for _, connection := range []string{"a", "b"} {
		image, _ = holds(t, provider, connection)
		assert.Equal(t, "base", image, connection)
	}
	assert.Empty(t, stored(t, ctrl, "flux"))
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
	ctrl, sink := newController(t)
	page(t, ctrl)

	ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": secret, "count": "-1"}, nil)
	ctrl.WriteConnection(t.Context(), "flux", "a", map[string]any{"image": secret}, nil)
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
	ctrl.WriteConnection(t.Context(), "slow", "a", map[string]any{"image": "x"}, nil)
	assert.Equal(t, 1, moves(), "the plugin may not hold the table: no longer in step")
	uncertain.Store(false)
	ctrl.WriteConnection(t.Context(), "slow", "a", map[string]any{"image": "y"}, nil)
	assert.Equal(t, 1, moves(), "a send that is acknowledged: in step again")
	ctrl.ResetConnections(t.Context(), "slow", "a")
	assert.Equal(t, 2, moves(), "a reset sends the emptied table: out of step, then in step")
	_, plain := startFlux(t, map[string]pkgsettings.Setting{"plain": {ID: "plain", Type: pkgsettings.Text, Default: "p"}})
	startPlugin(t, ctrl, "plain", plain)
	assert.Equal(t, 2, moves(), "a plugin that declares nothing overridable has nothing to send: running, then in step")
}
