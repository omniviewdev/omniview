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
			"namespace": "payments", "userToken": "opaque-value", "colour": "teal-blue", "n": 7,
			"server": "svc:pw0rd@db.acme.example:5432",
		},
		Labels: map[string]any{"cloud.account.id": "acme-account", "cloud.region": "far-away"},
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
	require.Equal(t, []string{"demo"}, known.PluginIDs)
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

	// The plugin whose log is asked for has nothing kept: it is gone, or has not listed since the update.
	require.False(t, Read(state, "uninstalled").Complete)
	chosen := t.TempDir()
	write(t, chosen, "demo", "settings", 1)
	require.False(t, Read(chosen, "demo").Complete)
	write(t, chosen, "demo", FileName, File{Version: version, Names: nil, Cut: false})
	require.True(t, Read(chosen, "demo").Complete)

	damaged := t.TempDir()
	write(t, damaged, "demo", FileName, "cut")
	require.False(t, Read(damaged, "").Complete)
}

func TestAnOrdinaryWordIsHiddenOnlyAsTheValueOfAConnection(t *testing.T) {
	m := NewMatcher([]string{"admin", "default", "kubernetes", "payments", "acme-live", "demo-plugin", "info", "ab"}, []string{"demo-plugin"})
	for text, want := range map[string]string{
		"the admin of kubernetes is default":                   "the admin of kubernetes is default",
		"plugin demo-plugin started, info":                     "plugin demo-plugin started, info",
		"context=admin cluster: kubernetes":                    "context=* cluster: *",
		`{"connectionID":"admin","namespace_name": "default"}`: `{"connectionID":"*","namespace_name": "*"}`,
		"GET /api/v1/namespaces/default/pods":                  "GET /api/v1/namespaces/*/pods",
		"labels kubeconfig.cluster=kubernetes":                 "labels kubeconfig.cluster=*",
		"connection \"admin\" failed for user admin":           "connection \"*\" failed for user *",
		"Payments of ACME-live, acme-livelier stays ab":        "* of *, acme-livelier stays ab",
		"cluster demo-plugin of plugin demo-plugin":            "cluster * of plugin demo-plugin",
		"file kubeconfig_acme-live and acme-live_old":          "file kubeconfig_* and *_old",
	} {
		require.Equal(t, want, m.Hide(text, "*"), text)
	}
	require.True(t, m.Value("context", "admin"))
	require.True(t, m.Value("namespaces", "Default"))
	require.False(t, m.Value("level", "info"))
	require.False(t, m.Value("id", "demo-plugin"))
	require.True(t, m.In([]byte("\x00xxACME-LIVEyy")))
	require.False(t, m.In([]byte("main.admin default")), "an ordinary word would take every binary file")
}

// BenchmarkHide hides the names of 500 connections in 5,000 records.
func BenchmarkHide(b *testing.B) {
	var names []string
	for i := range 500 {
		for _, kind := range []string{"ctx", "cluster-of-ctx", "api.ctx", "team", "svc-account", "https://api.ctx"} {
			names = append(names, fmt.Sprintf("%s-%03d.acme.example", kind, i))
		}
	}
	record := "2026-12-26T10:00:00Z refreshed the list of resources for connection cluster-of-ctx-007.acme.example in 12ms, ctx-499.acme.examplf kept"
	b.ResetTimer()
	for range b.N {
		m := NewMatcher(names, nil)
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
