package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func TestInstalledReadmeFollowsTheSelectedRevisionNotItsID(t *testing.T) {
	t.Parallel()
	pm := newTestManager(t)
	const id = "sample"
	const packageReadme = "# Installed release\n"
	const manifest = "id: sample\nversion: 1.0.0\n"
	require.NoError(t, pm.pluginsRoot.MkdirAll(id, 0o755))
	require.NoError(t, pm.pluginsRoot.WriteFile(id+"/README.md", []byte(packageReadme), 0o644))
	require.NoError(t, pm.pluginsRoot.WriteFile(id+"/plugin.yaml", []byte(manifest), 0o644))
	packaged := plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id}, lifecycle.PhaseInstalled)
	pm.records[id] = packaged
	got, err := pm.GetInstalledPluginReadme(id, packaged.Revision)
	require.NoError(t, err)
	require.Equal(t, packageReadme, got)

	path, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	const ownReadme = "# Local fork\n\n- A different package with the same ID.\n"
	require.NoError(t, os.WriteFile(filepath.Join(path, "README.md"), []byte(ownReadme), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(path, "plugin.yaml"), []byte(manifest), 0o644))
	linked := plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id}, lifecycle.PhaseInstalled)
	linked.DevMode, linked.DevPath = true, path
	pm.records[id] = linked
	got, err = pm.GetInstalledPluginReadme(id, packaged.Revision)
	require.ErrorIs(t, err, errReadmeStale)
	require.Empty(t, got)
	got, err = pm.GetInstalledPluginReadme(id, linked.Revision)
	require.NoError(t, err)
	require.Equal(t, ownReadme, got)
	require.NoError(t, os.Remove(filepath.Join(path, "README.md")))
	got, err = pm.GetInstalledPluginReadme(id, linked.Revision)
	require.NoError(t, err)
	require.Empty(t, got, "a link without a README does not read the installed or marketplace copy")
}

func TestInstalledReadmeIsBoundedAndDoesNotFollowLinks(t *testing.T) {
	t.Parallel()
	pm := newTestManager(t)
	path, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	record := plugintypes.NewPluginRecord("sample", config.PluginMeta{ID: "sample"}, lifecycle.PhaseInstalled)
	record.DevMode = true
	record.DevPath = filepath.Join(path, "source", "child")
	pm.records[record.ID] = record
	require.NoError(t, os.MkdirAll(record.DevPath, 0o755))
	name := filepath.Join(record.DevPath, "README.md")
	data := bytes.Repeat([]byte{'x'}, installedReadmeLimit+1)
	require.NoError(t, os.WriteFile(name, data, 0o644))
	got, err := pm.GetInstalledPluginReadme(record.ID, record.Revision)
	require.ErrorIs(t, err, errReadmeUnavailable)
	require.Empty(t, got)
	require.NoError(t, os.WriteFile(name, data[:installedReadmeLimit], 0o644))
	got, err = pm.GetInstalledPluginReadme(record.ID, record.Revision)
	require.NoError(t, err)
	require.Equal(t, string(data[:installedReadmeLimit]), got)

	require.NoError(t, os.Remove(name))
	require.NoError(t, os.Mkdir(name, 0o755))
	got, err = pm.GetInstalledPluginReadme(record.ID, record.Revision)
	require.ErrorIs(t, err, errReadmeUnavailable)
	require.Empty(t, got)

	require.NoError(t, os.Remove(name))
	other := filepath.Join(path, "other", "child")
	require.NoError(t, os.MkdirAll(other, 0o755))
	otherReadme := filepath.Join(other, "README.md")
	require.NoError(t, os.WriteFile(otherReadme, []byte("# Another folder\n"), 0o644))
	if linkErr := os.Symlink(otherReadme, name); linkErr != nil {
		t.Skipf("symlinks unavailable: %v", linkErr)
	}
	got, err = pm.GetInstalledPluginReadme(record.ID, record.Revision)
	require.ErrorIs(t, err, errReadmeUnavailable)
	require.Empty(t, got)

	parent := filepath.Dir(record.DevPath)
	require.NoError(t, os.Rename(parent, filepath.Join(path, "displaced")))
	require.NoError(t, os.Symlink(filepath.Dir(other), parent))
	got, err = pm.GetInstalledPluginReadme(record.ID, record.Revision)
	require.ErrorIs(t, err, errReadmeUnavailable)
	require.Empty(t, got)
}
