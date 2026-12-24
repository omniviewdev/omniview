package mcprelay

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
)

// documentOf036 is the relay document as v0.36.0 declares it: it reads it from, and saves it to, "relay" in the "mcp"
// bucket of settings.db, and a save keeps no key that is not here.
type documentOf036 struct {
	Enabled                   bool                                   `json:"enabled"`
	Port                      int                                    `json:"port"`
	Token                     string                                 `json:"token"`
	BlockConnectionsByDefault bool                                   `json:"blockConnectionsByDefault"`
	Global                    Policy                                 `json:"global"`
	PluginEnabled             map[string]bool                        `json:"pluginEnabled"`
	UserPresets               map[string]UserPreset                  `json:"userPresets"`
	Connections               map[string]map[string]ConnectionPolicy `json:"connections"`
}

// onVersion036 opens settings.db as v0.36.0 does and lets change rewrite its relay document.
func onVersion036(t *testing.T, path string, change func(*documentOf036)) documentOf036 {
	t.Helper()
	db, err := bolt.Open(path, 0o600, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	var document documentOf036
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("mcp"))
		if decodeErr := json.Unmarshal(bucket.Get([]byte("relay")), &document); decodeErr != nil {
			return decodeErr
		}
		if change == nil {
			return nil
		}
		change(&document)
		data, marshalErr := json.Marshal(document)
		if marshalErr != nil {
			return marshalErr
		}
		return bucket.Put([]byte("relay"), data)
	}))
	return document
}

func TestVersion036NeverServesAgentsOnAStaleOrWiderPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	save := func(cfg Config) {
		store, err := settingsstore.Open(path)
		require.NoError(t, err)
		defer func() { require.NoError(t, store.Close()) }()
		require.NoError(t, (&Relay{store: store}).save(cfg))
	}
	cfg := DefaultConfig("token-1")
	cfg.Enabled = true
	cfg.Connections["kubernetes"] = map[string]ConnectionPolicy{"prod": {Access: actions.AccessBlocked}, "dev": {Access: actions.AccessAllowed}}
	cfg.Connections["helm"] = map[string]ConnectionPolicy{"prod": {Access: actions.AccessAllowed, Policy: Policy{Preset: actions.PresetAll}}}
	cfg.BorrowedConnections["helm"] = map[string]map[string]ConnectionPolicy{"kubernetes": {
		"prod": {Access: actions.AccessBlocked, Policy: Policy{Preset: actions.PresetReadOnly}},
	}}
	cfg.Token = "token-2"
	save(cfg)

	seen := onVersion036(t, path, nil)
	require.False(t, seen.Enabled, "the agent server stays off until a person turns it on in v0.36.0")
	require.Equal(t, "token-2", seen.Token, "a replaced token does not work again")
	require.Equal(t, actions.AccessBlocked, seen.Connections["kubernetes"]["prod"].Access)
	require.Equal(t, actions.AccessAllowed, seen.Connections["kubernetes"]["dev"].Access, "the person's own choices stay")
	require.Equal(t, actions.AccessBlocked, seen.Connections["helm"]["prod"].Access, "a blocked loan is blocked")
	require.Equal(t, actions.PresetReadOnly, seen.Connections["helm"]["prod"].Preset)

	// A change made in v0.36.0 takes nothing from what this build holds.
	onVersion036(t, path, func(d *documentOf036) {
		d.Enabled = true
		d.Connections = map[string]map[string]ConnectionPolicy{}
	})
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	var again Config
	found, err := store.LoadMCPRelayConfig(&again)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, again.Enabled)
	require.Equal(t, actions.AccessBlocked, again.Connections["kubernetes"]["prod"].Access)
	require.Equal(t, actions.AccessBlocked, again.BorrowedConnections["helm"]["kubernetes"]["prod"].Access)
}

// A profile that this build has not saved yet is read from the document that v0.36.0 wrote, which stays as it is.
func TestRelayImportsTheDocumentOfVersion036(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	require.NoError(t, store.Close())
	db, err := bolt.Open(path, 0o600, nil)
	require.NoError(t, err)
	require.NoError(t, db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("mcp")).Put([]byte("relay"), []byte(`{"enabled":true,"port":9590,"token":"earlier"}`))
	}))
	require.NoError(t, db.Close())
	store, err = settingsstore.Open(path)
	require.NoError(t, err)
	var cfg Config
	found, err := store.LoadMCPRelayConfig(&cfg)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "earlier", cfg.Token)
	require.NoError(t, store.Close())
	require.True(t, onVersion036(t, path, nil).Enabled)
}
