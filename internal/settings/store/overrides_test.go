package store

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// overridable is the schema of a plugin that lets connections override two settings and not two others.
func overridable() map[string]settings.Setting {
	return map[string]settings.Setting{
		"image": {ID: "image", Type: settings.Text, ConnectionOverridable: true},
		"count": {ID: "count", Type: settings.Integer, ConnectionOverridable: true},
		"plain": {ID: "plain", Type: settings.Text},
		"token": {ID: "token", Type: settings.Text, Sensitive: true, ConnectionOverridable: true},
	}
}

func patchOverrides(t *testing.T, s *Store, connection string, patch map[string]any) settings.Overrides {
	t.Helper()
	table, err := s.PatchOverrides("flux", overridable(), connection, patch)
	require.NoError(t, err)
	return table
}

func loadOverrides(t *testing.T, s *Store) settings.Overrides {
	t.Helper()
	table, err := s.LoadOverrides("flux")
	require.NoError(t, err)
	return table
}

// overridesEntry plants raw bytes as the entry of plugin flux when put is set, and returns what the entry holds.
func overridesEntry(t *testing.T, s *Store, put string) string {
	t.Helper()
	var raw string
	require.NoError(t, s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte(overridesBucketName))
		if put != "" {
			require.NoError(t, bucket.Put([]byte("flux"), []byte(put)))
		}
		raw = string(bucket.Get([]byte("flux")))
		return nil
	}))
	return raw
}

func TestOverrideOperationsReturnTheWholeTableAndAreDurable(t *testing.T) {
	s := openPatchStore(t)
	patchOverrides(t, s, "a", map[string]any{"image": "x", "count": json.Number("3")})
	patchOverrides(t, s, "b", map[string]any{"image": "y"})
	table := patchOverrides(t, s, "a", map[string]any{"image": nil}) // "use default"
	want := settings.Overrides{"a": {"count": json.Number("3")}, "b": {"image": "y"}}
	assert.Equal(t, want, table)
	require.NoError(t, s.Close())
	s, err := Open(s.path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	assert.Equal(t, want, loadOverrides(t, s), "a restart reads what the write returned; b, which nobody edited, stays")

	table, err = s.ClearConnectionOverrides("flux", "a")
	require.NoError(t, err)
	assert.Equal(t, settings.Overrides{"b": {"image": "y"}}, table)
	other, err := s.LoadOverrides("other")
	require.NoError(t, err)
	assert.Empty(t, other, "a plugin's table is its own")

	table, err = s.ReplaceOverrides("flux", settings.Overrides{"c": {"image": "z"}, "d": {}})
	require.NoError(t, err)
	assert.Equal(t, settings.Overrides{"c": {"image": "z"}}, table, "a connection with no override holds nothing")
}

func TestOverrideNumbersAreStoredExactly(t *testing.T) {
	s := openPatchStore(t)
	const beyondFloat64 = "9007199254740993" // 2^53+1
	patchOverrides(t, s, "a", map[string]any{"count": json.Number(beyondFloat64)})
	patchOverrides(t, s, "b", map[string]any{"count": int64(9007199254740993), "image": []any{json.Number(beyondFloat64), 0.5}})
	table := loadOverrides(t, s)
	assert.Equal(t, json.Number(beyondFloat64), table["a"]["count"])
	assert.Equal(t, json.Number(beyondFloat64), table["b"]["count"])
	assert.Equal(t, []any{json.Number(beyondFloat64), json.Number("0.5")}, table["b"]["image"])
}

func TestOnlySettingsDeclaredOverridableAreStored(t *testing.T) {
	s := openPatchStore(t)
	for _, id := range []string{"plain", "token", "unknown", ""} {
		_, err := s.PatchOverrides("flux", overridable(), "c", map[string]any{"image": "x", id: "y"})
		require.ErrorIs(t, err, ErrNotOverridable, id)
	}
	assert.Empty(t, loadOverrides(t, s), "a refused patch stores none of its settings")

	// An entry the schema no longer declares overridable can still be cleared.
	_, err := s.ReplaceOverrides("flux", settings.Overrides{"c": {"gone": "x", "image": "y"}})
	require.NoError(t, err)
	assert.Equal(t, settings.Overrides{"c": {"image": "y"}}, patchOverrides(t, s, "c", map[string]any{"gone": nil}))
}

func TestApplyOverridePatchLeavesTheTableAsItIs(t *testing.T) {
	table := settings.Overrides{"a": {"image": "x"}}
	next, err := ApplyOverridePatch(table, overridable(), "a", map[string]any{"image": nil, "count": 2})
	require.NoError(t, err)
	assert.Equal(t, settings.Overrides{"a": {"count": 2}}, next)
	assert.Equal(t, settings.Overrides{"a": {"image": "x"}}, table, "a proposal does not touch the table it was made from")
}

func TestAnOverrideEqualToThePluginLevelValueIsKeptAsAPin(t *testing.T) {
	s := openPatchStore(t)
	require.NoError(t, s.SavePluginSettings("flux", map[string]any{"image": "alpine"}))
	pin := settings.Overrides{"c": {"image": "alpine"}}
	assert.Equal(t, pin, patchOverrides(t, s, "c", map[string]any{"image": "alpine"}))
	require.NoError(t, s.SavePluginSettings("flux", map[string]any{"image": "busybox"}))
	assert.Equal(t, pin, loadOverrides(t, s), "the pin does not follow the plugin-level value")
}

func TestOverrideLimits(t *testing.T) {
	s := openPatchStore(t)
	full := make(settings.Overrides)
	for i := range settings.MaxOverrideConnections {
		full[fmt.Sprintf("conn-%04d", i)] = map[string]any{"image": "x"}
	}
	_, err := s.ReplaceOverrides("flux", full)
	require.NoError(t, err)

	_, err = s.PatchOverrides("flux", overridable(), "one-too-many", map[string]any{"image": "y"})
	require.ErrorIs(t, err, ErrOverridesLimit)
	table := patchOverrides(t, s, "conn-0000", map[string]any{"image": "z"})
	assert.Len(t, table, settings.MaxOverrideConnections, "at the limit a connection can still change, and none is evicted")
	patchOverrides(t, s, "conn-0001", map[string]any{"image": nil})
	table = patchOverrides(t, s, "one-more", map[string]any{"image": "y"})
	assert.Len(t, table, settings.MaxOverrideConnections, "a connection whose last override is cleared gives its slot back")

	_, err = s.ReplaceOverrides("flux", nil)
	require.NoError(t, err)
	for name, id := range map[string]string{"empty": "", "too long": strings.Repeat("a", 257), "control character": "a\nb", "not UTF-8": "a\xffb"} {
		_, err = s.PatchOverrides("flux", overridable(), id, map[string]any{"image": "x"})
		require.ErrorIs(t, err, ErrOverridesLimit, name)
	}
	for _, id := range []string{strings.Repeat("é", 128), "Prod APSE2.9f67716557", "prod-apse2-9f67716557"} {
		assert.Contains(t, patchOverrides(t, s, id, map[string]any{"image": "x"}), id, "kept exactly as given")
	}
}

func TestCorruptOverridesAreRefusedWholeAndNeverReset(t *testing.T) {
	const good = `"c":{"image":"x"}`
	for name, raw := range map[string]string{
		"not JSON":                           `garbage`,
		"another version":                    `{"v":2,"connections":{` + good + `}}`,
		"no connections":                     `{"v":1}`,
		"trailing data":                      `{"v":1,"connections":{` + good + `}} x`,
		"a value of the wrong type":          `{"v":1,"connections":{` + good + `,"d":5}}`,
		"a connection ID the plugin refuses": `{"v":1,"connections":{` + good + `,"":{"image":"y"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := openPatchStore(t)
			overridesEntry(t, s, raw)
			_, err := s.LoadOverrides("flux")
			require.ErrorIs(t, err, ErrOverridesCorrupt)
			_, err = s.PatchOverrides("flux", overridable(), "c", map[string]any{"image": "z"})
			require.ErrorIs(t, err, ErrOverridesCorrupt)
			_, err = s.ClearConnectionOverrides("flux", "c")
			require.ErrorIs(t, err, ErrOverridesCorrupt)
			assert.Equal(t, raw, overridesEntry(t, s, ""), "the entry is left as it was: no partial use, no reset")

			_, err = s.ReplaceOverrides("flux", settings.Overrides{"c": {"image": "w"}}) // the deliberate way out
			require.NoError(t, err)
			assert.Equal(t, settings.Overrides{"c": {"image": "w"}}, loadOverrides(t, s))
		})
	}
}

func TestConcurrentOverrideWritersLoseNoUpdate(t *testing.T) {
	s := openPatchStore(t)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			_, err := s.PatchOverrides("flux", overridable(), "conn-"+strconv.Itoa(i), map[string]any{"count": json.Number(strconv.Itoa(i))})
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	assert.Len(t, loadOverrides(t, s), 32)
}

func TestUninstallKeepsTheOverrides(t *testing.T) {
	s := openPatchStore(t)
	require.NoError(t, s.SavePluginSettings("flux", map[string]any{"image": "alpine", "token": "s3cret"}))
	want := patchOverrides(t, s, "c", map[string]any{"image": "x"})
	_, err := s.ErasePluginSettings("flux", &DeclaredSettings{Ordinary: []string{"image"}})
	require.NoError(t, err)
	assert.Equal(t, want, loadOverrides(t, s))
}

func TestRefusalsNameNoValueOrConnectionID(t *testing.T) {
	sink := &logtest.RecordingSink{}
	s := openPatchStore(t)
	s.SetLogger(logging.New(logging.Config{Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)}))
	overridesEntry(t, s, "secret-conn secret-value")
	_, corrupt := s.PatchOverrides("flux", overridable(), "secret-conn", map[string]any{"image": "secret-value"})
	_, refused := s.PatchOverrides("other", overridable(), "secret-conn", map[string]any{"plain": "secret-value"})
	_, limit := s.PatchOverrides("other", overridable(), "secret-conn\n", map[string]any{"image": "secret-value"})
	for _, err := range []error{corrupt, refused, limit} {
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "secret")
	}
	failures := 0
	for _, record := range sink.Records() {
		for _, field := range record.Fields {
			assert.NotContains(t, fmt.Sprint(field.Value), "secret")
		}
		if record.Message == "settings persist failed" {
			failures++
		}
	}
	assert.Equal(t, 3, failures, "each refusal is logged once, by its class")
}
