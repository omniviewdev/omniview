package knownnames

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestWhatAConnectionIsKnownByIsKeptAndOutlivesARenameAndARemoval(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	listed := []types.Connection{{
		ID: "c-1", Name: "acme-live", Target: "https://api.acme.example:6443",
		Data: map[string]any{
			"yard": "payments", "userToken": "opaque-value", "n": 7,
			"server": "svc:pw0rd@db.acme.example:5432",
		},
		Labels: map[string]any{"acme.account.id": "acme-account", "acme.region": "far-away"},
		Keys:   []link.ConnectionKey{{Kind: "k", Value: "origin.acme.example"}},
	}}

	kept, changed := Merge(File{}, listed, now)
	require.True(t, changed)
	_, changed = Merge(kept, listed, now)
	require.False(t, changed)
	require.False(t, kept.Cut)

	// Renamed: the old name stands in older lines.
	listed[0].Name = "acme-new"
	kept, changed = Merge(kept, listed, now)
	require.True(t, changed)

	state := t.TempDir()
	write(t, state, "demo", FileName, kept)
	write(t, state, "demo", "connection-names-v1", map[string]any{"version": 1, "names": map[string]string{"c-1": "My Billing"}})
	require.NoError(t, os.WriteFile(filepath.Join(state, "plugins", ".DS_Store"), []byte{0, 1}, 0o600))
	known := Read(state, "")
	require.True(t, known.Complete)
	require.Equal(t, []string{"demo"}, known.Words)
	require.Equal(t, []string{
		"My Billing", "acme-account", "acme-live", "acme-new", "api.acme.example", "api.acme.example:6443", "c-1",
		"db.acme.example:5432", "https://api.acme.example:6443", "origin.acme.example", "payments",
	}, known.Names)

	// Removed: kept for a while, then dropped when the application starts, without a listing.
	kept, _ = Merge(kept, nil, now)
	write(t, state, "demo", FileName, kept)
	Prune(state, now.Add(24*time.Hour))
	require.Contains(t, Read(state, "").Names, "payments")
	Prune(state, now.Add(keptAfterRemoval))
	require.Equal(t, []string{"My Billing"}, Read(state, "").Names)
}

// A plugin cannot make the file, or the search, as large as it likes.
func TestWhatIsKeptOfOnePluginIsBounded(t *testing.T) {
	var listed []types.Connection
	for i := range maxNames + 10 {
		listed = append(listed, types.Connection{ID: fmt.Sprintf("id-%05d", i), Name: ""})
	}
	kept, _ := Merge(File{}, listed, time.Now())
	require.Len(t, kept.Names, maxNames)
	require.True(t, kept.Cut)

	var large []types.Connection
	for i := range 2000 {
		large = append(large, types.Connection{ID: fmt.Sprintf("%04d-%s", i, strings.Repeat("y", 500)), Name: ""})
	}
	kept, _ = Merge(File{}, large, time.Now())
	require.True(t, kept.Cut)
	require.LessOrEqual(t, len(kept.Names)*505, maxPluginBytes)

	long, _ := Merge(File{}, []types.Connection{{ID: strings.Repeat("x", maxNameBytes+1), Name: "kept-name"}}, time.Now())
	require.Equal(t, map[string]int64{"kept-name": 0}, long.Names)
	require.True(t, long.Cut)

	state := t.TempDir()
	write(t, state, "demo", FileName, long)
	require.False(t, Read(state, "").Complete)
}

func TestNamesThatCannotBeHadAreSaidToBeMissing(t *testing.T) {
	require.True(t, Read(t.TempDir(), "").Complete, "no plugin, no connection")

	state := t.TempDir()
	write(t, state, "quiet", "settings", 1)
	require.True(t, Read(state, "").Complete, "a plugin that never had a connection")

	write(t, state, "older", "resource-authorities-v1", []int{})
	require.False(t, Read(state, "").Complete, "connections that an earlier version listed")

	// The plugin whose log is asked for has nothing kept: it is gone, or has not listed since the update. One that is
	// installed and has no connections at all has nothing to keep.
	require.False(t, Read(state, "uninstalled").Complete)
	chosen := t.TempDir()
	write(t, chosen, "plain", "settings", 1)
	require.NoError(t, os.WriteFile(filepath.Join(chosen, "plugins", "plain", "plugin.yaml"), []byte("capabilities: [ui]\n"), 0o600))
	require.True(t, Read(chosen, "plain").Complete)
	write(t, chosen, "demo", "settings", 1)
	require.False(t, Read(chosen, "demo").Complete)
	write(t, chosen, "demo", FileName, File{Version: version, Names: nil, Cut: false})
	require.True(t, Read(chosen, "demo").Complete)

	damaged := t.TempDir()
	write(t, damaged, "demo", FileName, "cut")
	require.False(t, Read(damaged, "").Complete)
}

func TestAnOrdinaryWordIsHiddenOnlyAsTheValueOfAConnection(t *testing.T) {
	// A made-up plugin: its type kinds are anvil and rocket, and a connection of it holds a yard and a bay.
	m := NewMatcher(
		[]string{"admin", "default", "anvil", "rockets", "yard", "payments", "coyote-live", "acme-demo", "info", "ab"},
		[]string{"acme-demo", "Acme", "Anvil", "rocket"}, []string{"yard", "bay"})
	for text, want := range map[string]string{
		"the admin of anvils and rockets is default":        "the admin of anvils and rockets is default",
		"plugin acme-demo started, info, in the yard":       "plugin acme-demo started, info, in the yard",
		"bay=admin yard: anvil":                             "bay=* yard: *",
		`{"connectionID":"admin","yard_name": "default"}`:   `{"connectionID":"*","yard_name": "*"}`,
		"GET /api/v1/yards/default/anvils":                  "GET /api/v1/yards/*/anvils",
		"labels acme.bay=rockets":                           "labels acme.bay=*",
		"connection \"admin\" failed for user admin":        "connection \"*\" failed for user *",
		"Payments of COYOTE-live, coyote-livelier stays ab": "* of *, coyote-livelier stays ab",
		"yard acme-demo of plugin acme-demo":                "yard * of plugin acme-demo",
		"file config_coyote-live and coyote-live_old":       "file config_* and *_old",
	} {
		require.Equal(t, want, m.Hide(text, "*"), text)
	}
	require.True(t, m.Value("bay", "admin"))
	require.True(t, m.Value("yards", "Default"))
	require.False(t, m.Value("level", "info"))
	require.False(t, m.Value("id", "acme-demo"))
	require.True(t, m.In([]byte("\x00xxCOYOTE-LIVEyy")))
	require.False(t, m.In([]byte("main.admin default")), "an ordinary word would take every binary file")
	short := NewMatcher([]string{"ops"}, nil, nil)
	require.False(t, short.In([]byte("loopstack")), "three letters within a word say nothing")
	require.True(t, short.In([]byte("\x00ops\x00")))
}

// What a plugin calls its things is kept with its names, for when it does not run.
func TestAPluginsOwnWordsAreKept(t *testing.T) {
	// A value that looks made up by a machine is no name and is not written down, and a key that every record has is no
	// key of a connection.
	listed := []types.Connection{{ID: "c-1", Name: "coyote-live", Data: map[string]any{
		"yard": "anvil", "id": "x-1", "name": "x-2", "level": "x-3", "colour": "q9f8a7s6d5f4g3h2j1k0zz",
	}}}
	kept, changed := Merge(File{}, listed, time.Now())
	require.True(t, changed)
	require.Equal(t, []string{"colour", "yard"}, kept.Keys)
	require.NotContains(t, kept.Names, "q9f8a7s6d5f4g3h2j1k0zz")
	kept, changed = MergeWords(kept, []string{"Anvil", "rocket", "Anvil"})
	require.True(t, changed)
	_, changed = MergeWords(kept, []string{"rocket"})
	require.False(t, changed)
	// A later listing keeps them.
	kept, _ = Merge(kept, nil, time.Now())
	require.Equal(t, []string{"Anvil", "rocket"}, kept.Words)

	state := t.TempDir()
	write(t, state, "acme-demo", FileName, kept)
	require.NoError(t, os.WriteFile(filepath.Join(state, "plugins", "acme-demo", "plugin.yaml"), []byte("id: acme-demo\nname: Acme Works\n"), 0o600))
	known := Read(state, "")
	require.ElementsMatch(t, []string{"acme-demo", "Acme Works", "Anvil", "rocket"}, known.Words)
	require.Equal(t, []string{"colour", "yard"}, known.Keys)
}

// BenchmarkHide hides the names of 500 connections in 5,000 records.
func BenchmarkHide(b *testing.B) {
	var names []string
	for i := range 500 {
		for _, kind := range []string{"link", "yard-of-link", "api.link", "team", "svc-account", "https://api.link"} {
			names = append(names, fmt.Sprintf("%s-%03d.acme.example", kind, i))
		}
	}
	record := "2026-12-26T10:00:00Z refreshed the list of things for connection yard-of-link-007.acme.example in 12ms, link-499.acme.examplf kept"
	b.ResetTimer()
	for range b.N {
		m := NewMatcher(names, nil, nil)
		for range 5000 {
			m.Hide(record, "<redacted>")
		}
	}
}

func write(t *testing.T, state, plugin, name string, v any) {
	t.Helper()
	store := filepath.Join(state, "plugins", plugin, "store")
	require.NoError(t, os.MkdirAll(store, 0o700))
	data, err := json.Marshal(v)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(store, name), data, 0o600))
}
