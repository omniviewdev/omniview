package knownnames

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestWhatAConnectionIsKnownByIsReadBackAndOutlivesItsRemoval(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	listed := []types.Connection{{
		ID: "c-1", Name: "acme-live", Target: "https://api.acme.example:6443",
		Data:   map[string]any{"team": "payments", "space": "default", "token": "opaque-value", "n": 7},
		Labels: map[string]any{"cloud.account.id": "acme-account", "cloud.region": "far-away"},
		Keys:   []link.ConnectionKey{{Kind: "k", Value: "origin.acme.example"}},
	}}

	kept, changed := Merge(File{}, listed, now)
	require.True(t, changed)
	_, changed = Merge(kept, listed, now)
	require.False(t, changed)
	// Removed a day ago and listed no more, then long ago.
	kept, changed = Merge(kept, nil, now)
	require.True(t, changed)
	kept, changed = Merge(kept, nil, now.Add(24*time.Hour))
	require.False(t, changed)

	state := t.TempDir()
	write(t, state, "demo", FileName, kept)
	write(t, state, "demo", "connection-names-v1", map[string]any{"version": 1, "names": map[string]string{"c-1": "My Billing"}})
	names, complete := Read(state)
	require.True(t, complete)
	require.Equal(t, []string{
		"My Billing", "acme-account", "acme-live", "api.acme.example", "api.acme.example:6443", "c-1",
		"https://api.acme.example:6443", "origin.acme.example", "payments",
	}, names)

	kept, changed = Merge(kept, nil, now.Add(keptAfterRemoval))
	require.True(t, changed)
	require.Empty(t, kept.Connections)
}

func TestNamesThatCannotBeHadAreSaidToBeMissing(t *testing.T) {
	_, complete := Read(t.TempDir())
	require.True(t, complete, "no plugin, no connection")

	state := t.TempDir()
	write(t, state, "quiet", "settings", 1)
	_, complete = Read(state)
	require.True(t, complete, "a plugin that never had a connection")

	write(t, state, "older", "resource-authorities-v1", []int{})
	_, complete = Read(state)
	require.False(t, complete, "connections that an earlier version listed")

	damaged := t.TempDir()
	write(t, damaged, "demo", FileName, "cut")
	_, complete = Read(damaged)
	require.False(t, complete)
}

func write(t *testing.T, state, plugin, name string, v any) {
	t.Helper()
	store := filepath.Join(state, "plugins", plugin, "store")
	require.NoError(t, os.MkdirAll(store, 0o700))
	data, err := json.Marshal(v)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(store, name), data, 0o600))
}
