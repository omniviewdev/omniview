package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The bundle reads an installed plugin's manifest as the host does: of one the host would not load, its folder is listed
// as refused and nothing the manifest says, and of an earlier release that it loads, the name and version.
func TestInstalledPluginsAreReadAsTheHostReadsThem(t *testing.T) {
	dir := t.TempDir()
	manifest := func(id, more string) {
		writeFile(t, filepath.Join(dir, "plugins", id, "plugin.yaml"), "id: "+id+"\nversion: 1.2.3\nname: "+id+" name\n"+more)
	}
	manifest("widgets", "")
	manifest("earlier", "capabilities: [tools]\n")
	manifest("unknown-key", "surprise: true\n")
	manifest("too-large", "description: "+string(bytes.Repeat([]byte("a"), 1<<20))+"\n")
	writeFile(t, filepath.Join(dir, "plugins", "other-id", "plugin.yaml"), "name: No id\nversion: 1.0.0\n")
	// One that the host knew before is listed from its record, whatever its manifest says now.
	manifest("recorded", "surprise: true\n")
	writeFile(t, filepath.Join(dir, "plugin_state.json"), `[{"id":"recorded","phase":"Failed","errorCount":2,"metadata":{"name":"As loaded","version":"1.0.0"}}]`)

	// A folder with no manifest is no plugin.
	writeFile(t, filepath.Join(dir, "plugins", "empty", "notes.txt"), "x")
	// Nor is what the host keeps beside the plugins for an install that is under way.
	manifest(".archive-widgets-1", "")

	b, err := Build(context.Background(), Options{StateDir: dir, Category: CategoryBug, Include: []ItemID{ItemPlugins}, Identity: fakeIdentity(), Now: time.Now})
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, b.WriteZip(&out))
	var plugins struct {
		Plugins []pluginDoc `json:"plugins"`
	}
	require.NoError(t, json.Unmarshal(zipEntries(t, out.Bytes())["plugins.json"], &plugins))

	listed := map[string]string{}
	for _, one := range plugins.Plugins {
		require.True(t, one.Installed, one.ID)
		if one.ID == "recorded" {
			require.Equal(t, "Failed", one.Phase)
			require.Equal(t, 2, *one.ErrorCount)
		}
		listed[one.ID] = strings.Join([]string{one.Name, one.Version, one.Manifest}, "|")
	}
	require.Equal(t, map[string]string{
		"widgets": "widgets name|1.2.3|", "earlier": "earlier name|1.2.3|", "recorded": "As loaded|1.0.0|refused",
		"unknown-key": "||refused", "too-large": "||refused", "other-id": "||refused",
	}, listed)
}
