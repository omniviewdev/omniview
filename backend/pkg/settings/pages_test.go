package settings

import (
	"testing"

	"github.com/stretchr/testify/require"

	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

type pagedPlugin struct{ Plugins }

func (pagedPlugin) Snapshot(string) ([]pkgsettings.Category, error) {
	return []pkgsettings.Category{
		{ID: "plugin", Label: "Cluster", Order: 1, Settings: map[string]pkgsettings.Setting{"a": {ID: "a"}}},
		{ID: "advanced", Label: "Advanced", Parent: "plugin", Order: 2, Settings: map[string]pkgsettings.Setting{"b": {ID: "b"}}},
	}, nil
}

func TestPluginSnapshotCarriesEveryPageByID(t *testing.T) {
	s, err := Initialize(Options{Store: openStore(t), Categories: definitions()})
	require.NoError(t, err)
	s.AttachPlugins(pagedPlugin{})

	snapshot, err := s.GetSnapshot(Scope{Kind: "plugin", PluginID: "p"})
	require.NoError(t, err)
	require.Len(t, snapshot.Categories, 2)
	require.Equal(t, "Cluster", snapshot.Categories["plugin"].Label)
	require.Equal(t, "plugin", snapshot.Categories["advanced"].Parent)
	require.Contains(t, snapshot.Categories["advanced"].Settings, "b")
}

func TestHostSnapshotCarriesPageAndSettingMetadata(t *testing.T) {
	cats := []pkgsettings.Category{{
		ID: "core", Label: "Core", Parent: "root", Order: 3, Keywords: []string{"kw"}, Page: "host:core", PageOnly: true,
		Groups: []pkgsettings.Group{{ID: "g", Label: "Group", Order: 1}},
		Settings: map[string]pkgsettings.Setting{
			"name":   {ID: "name", Type: pkgsettings.Text, Default: "x", Group: "g", Order: 2, Unit: "s"},
			"secret": {ID: "secret", Type: pkgsettings.Password, Sensitive: true, Default: "private"},
			"gated":  {ID: "gated", Type: pkgsettings.Text, Default: "", VisibleWhen: &pkgsettings.Condition{Setting: "secret", Equals: "private"}},
		},
	}}
	s, err := Initialize(Options{Store: openStore(t), Categories: cats})
	require.NoError(t, err)

	snapshot, err := s.GetSnapshot(Scope{Kind: "host"})
	require.NoError(t, err)
	core := snapshot.Categories["core"]
	require.Equal(t, "root", core.Parent)
	require.Equal(t, int32(3), core.Order)
	require.Equal(t, []string{"kw"}, core.Keywords)
	require.Equal(t, "host:core", core.Page)
	require.True(t, core.PageOnly)
	require.Equal(t, "g", core.Groups[0].ID)
	require.Equal(t, "g", core.Settings["name"].Group)
	require.Equal(t, "s", core.Settings["name"].Unit)
	require.Nil(t, core.Settings["gated"].VisibleWhen, "a condition that names a secret setting would show its value")
}

func TestHostSnapshotClearsAPlaceholderOfASecret(t *testing.T) {
	cats := []pkgsettings.Category{{ID: "core", Label: "Core", Settings: map[string]pkgsettings.Setting{
		"secret": {ID: "secret", Type: pkgsettings.Password, Sensitive: true, Default: "private", Placeholder: "private"},
	}}}
	s, err := Initialize(Options{Store: openStore(t), Categories: cats})
	require.NoError(t, err)
	snapshot, err := s.GetSnapshot(Scope{Kind: "host"})
	require.NoError(t, err)
	require.Empty(t, snapshot.Categories["core"].Settings["secret"].Placeholder)
}
