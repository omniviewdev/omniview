package mcprelay

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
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
	// The owner blocks a connection that the borrower was allowed: v0.36.0 decides it by the borrower's row.
	cfg.Connections["kubernetes"]["staging"] = ConnectionPolicy{Access: actions.AccessBlocked}
	cfg.BorrowedConnections["helm"]["kubernetes"]["staging"] = ConnectionPolicy{Access: actions.AccessAllowed}
	cfg.Token = "token-2"
	save(cfg)

	seen := onVersion036(t, path, nil)
	require.False(t, seen.Enabled, "the agent server stays off until a person turns it on in v0.36.0")
	require.Equal(t, "token-2", seen.Token, "a replaced token does not work again")
	require.Equal(t, actions.AccessBlocked, seen.Connections["kubernetes"]["prod"].Access)
	require.Equal(t, actions.AccessAllowed, seen.Connections["kubernetes"]["dev"].Access, "the person's own choices stay")
	require.Equal(t, actions.AccessBlocked, seen.Connections["helm"]["prod"].Access, "a blocked loan is blocked")
	require.Equal(t, actions.PresetReadOnly, seen.Connections["helm"]["prod"].Preset)
	require.Equal(t, actions.AccessBlocked, seen.Connections["helm"]["staging"].Access, "the owner's block holds through a loan")

	// A change made in v0.36.0 takes nothing from what this build holds.
	onVersion036(t, path, func(d *documentOf036) {
		d.Connections = map[string]map[string]ConnectionPolicy{}
	})
	again := loadedByThisBuild(t, path)
	require.Equal(t, actions.AccessBlocked, again.Connections["kubernetes"]["prod"].Access)
	require.Equal(t, actions.AccessBlocked, again.BorrowedConnections["helm"]["kubernetes"]["prod"].Access)
}

// loadedByThisBuild is the policy that the relay of this build starts with.
func loadedByThisBuild(t *testing.T, path string) Config {
	t.Helper()
	store, err := settingsstore.Open(path)
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()
	relay := New(Options{Log: logging.NewNop(), Store: store, Connections: &fakeConnections{}, Version: "test", Names: fixtureNames})
	require.NoError(t, relay.loadConfig())
	return relay.cfg
}

// savedForBoth is a profile whose agent document this build has saved, with the server on and everything allowed.
func savedForBoth(t *testing.T) (string, func(Config)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.db")
	save := func(cfg Config) {
		store, err := settingsstore.Open(path)
		require.NoError(t, err)
		defer func() { require.NoError(t, store.Close()) }()
		require.NoError(t, (&Relay{store: store}).save(cfg))
	}
	cfg := DefaultConfig("token-1")
	cfg.Enabled = true
	cfg.Global.Preset = actions.PresetAll
	cfg.UserPresets["Mine"] = UserPreset{Tools: []string{"a", "b"}}
	cfg.Connections["kubernetes"] = map[string]ConnectionPolicy{
		"prod": {Access: actions.AccessAllowed}, "test": {Access: actions.AccessBlocked},
	}
	save(cfg)
	return path, save
}

func toldOfTheEarlierBuild(c Config) bool {
	return c.connectionView(Scope{PluginID: "kubernetes", ConnectionID: "prod"}, "prod", func(id string) string { return id }).TakenFromEarlier
}

// Each thing that a person may take away in v0.36.0, alone: it holds here, with the server off, and the window is told of
// it at one start.
func TestEachRestrictionMadeInVersion036HoldsOnTheReturn(t *testing.T) {
	cases := []struct {
		name  string
		made  func(*documentOf036)
		holds func(*testing.T, Config)
	}{
		{"a block", func(d *documentOf036) {
			d.Connections["kubernetes"]["prod"] = ConnectionPolicy{Access: actions.AccessBlocked}
		}, func(t *testing.T, c Config) {
			require.Equal(t, actions.AccessBlocked, c.Connections["kubernetes"]["prod"].Access)
		}},
		{"a new token", func(d *documentOf036) { d.Token = "token-2" }, func(t *testing.T, c Config) {
			require.Equal(t, "token-2", c.Token, "the replaced token does not work again")
		}},
		{"the preset none", func(d *documentOf036) {
			d.Connections["kubernetes"]["prod"] = ConnectionPolicy{Access: actions.AccessAllowed, Policy: Policy{Preset: actions.PresetNone}}
		}, func(t *testing.T, c Config) {
			require.Equal(t, actions.PresetNone, c.Connections["kubernetes"]["prod"].Preset)
		}},
		{"block by default", func(d *documentOf036) { d.BlockConnectionsByDefault = true }, func(t *testing.T, c Config) {
			require.True(t, c.BlockConnectionsByDefault)
		}},
		{"a disabled tool", func(d *documentOf036) {
			d.Global.ToolOverrides = map[string]ToolOverride{"alpha_ping": {Enabled: new(false)}}
		}, func(t *testing.T, c Config) {
			require.Equal(t, new(false), c.Global.ToolOverrides["alpha_ping"].Enabled)
		}},
		{"a plugin off", func(d *documentOf036) { d.PluginEnabled = map[string]bool{"helm": false} }, func(t *testing.T, c Config) {
			require.False(t, c.PluginOn("helm"))
		}},
		{"a tool out of a preset", func(d *documentOf036) { d.UserPresets["Mine"] = UserPreset{Tools: []string{"a"}} }, func(t *testing.T, c Config) {
			require.Equal(t, []string{"a"}, c.UserPresets["Mine"].Tools)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := savedForBoth(t)
			onVersion036(t, path, func(d *documentOf036) {
				d.Enabled = true
				tc.made(d)
			})
			back := loadedByThisBuild(t, path)
			require.False(t, back.Enabled)
			tc.holds(t, back)
			require.True(t, toldOfTheEarlierBuild(back))

			again := loadedByThisBuild(t, path)
			require.False(t, again.Enabled)
			tc.holds(t, again)
			require.False(t, toldOfTheEarlierBuild(again), "it was said at the start that took it over")
		})
	}
}

func TestNoAllowanceMadeInVersion036IsTaken(t *testing.T) {
	path, save := savedForBoth(t)
	untouched := loadedByThisBuild(t, path)
	require.True(t, untouched.Enabled, "v0.36.0 saved nothing, so this build's policy is as it was")
	require.False(t, toldOfTheEarlierBuild(untouched))

	onVersion036(t, path, func(d *documentOf036) {
		d.Global.ToolOverrides = map[string]ToolOverride{"alpha_wipe": {Enabled: new(true)}}
		d.UserPresets["Mine"] = UserPreset{Tools: []string{"a", "b", "c"}}
		d.PluginEnabled = map[string]bool{"kubernetes": true}
		rows := d.Connections["kubernetes"]
		rows["test"] = ConnectionPolicy{Access: actions.AccessAllowed}
		rows["new"] = ConnectionPolicy{Access: actions.AccessAllowed}
	})
	back := loadedByThisBuild(t, path)
	require.False(t, back.Enabled)
	require.NotContains(t, back.Global.ToolOverrides, "alpha_wipe")
	require.Equal(t, []string{"a", "b"}, back.UserPresets["Mine"].Tools)
	require.Equal(t, actions.AccessBlocked, back.Connections["kubernetes"]["test"].Access)
	require.NotContains(t, back.Connections["kubernetes"], "new")

	// What the person decides here afterwards stands.
	back.Enabled = true
	save(back)
	require.True(t, loadedByThisBuild(t, path).Enabled)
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
