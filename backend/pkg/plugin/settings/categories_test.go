package settings

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// pagedProvider is a provider that also lists its pages, as an SDK that implements CategoryLister does.
type pagedProvider struct {
	*mockSettingsProvider
	pages []pkgsettings.Category
	err   error
}

func (p *pagedProvider) ListCategories() ([]pkgsettings.Category, error) {
	if p.err != nil {
		return nil, p.err
	}
	out := make([]pkgsettings.Category, len(p.pages))
	for i := range p.pages {
		out[i] = p.pages[i].Clone()
	}
	return out, nil
}

func pagedFixture() (*pagedProvider, map[string]pkgsettings.Setting) {
	truthy := true
	schema := map[string]pkgsettings.Setting{
		"mode":  {ID: "mode", Label: "Mode", Type: pkgsettings.Text, Default: "fast"},
		"fast":  {ID: "fast", Label: "Fast path", Type: pkgsettings.Toggle, Default: true, Group: "tuning", Order: 2, VisibleWhen: &pkgsettings.Condition{Setting: "mode", Equals: "fast"}},
		"token": {ID: "token", Type: pkgsettings.Password, Sensitive: true, Default: "hunter2"},
		"extra": {ID: "extra", Label: "Extra", Type: pkgsettings.Text, Default: "x", Advanced: true},
		"gated": {ID: "gated", Label: "Gated", Type: pkgsettings.Text, Default: "", VisibleWhen: &pkgsettings.Condition{Setting: "token", Equals: "hunter2"}, EnabledWhen: &pkgsettings.Condition{All: []pkgsettings.Condition{{Setting: "mode", Truthy: &truthy}, {Setting: "token", Equals: "hunter2"}}}},
	}
	pages := []pkgsettings.Category{
		{
			ID: "plugin", Label: "Cluster", Order: 1, Keywords: []string{"k8s"},
			Groups: []pkgsettings.Group{
				{ID: "tuning", Label: "Tuning", Order: 1},
				{ID: "secret-only", Label: "Secret Only", VisibleWhen: &pkgsettings.Condition{Setting: "token", Equals: "hunter2"}},
			},
			Settings: map[string]pkgsettings.Setting{"mode": schema["mode"], "fast": schema["fast"], "token": schema["token"], "gated": schema["gated"]},
		},
		{ID: "advanced", Label: "Advanced", Parent: "plugin", Order: 2, Page: "plugin:adv", Settings: map[string]pkgsettings.Setting{"extra": schema["extra"]}},
	}
	return &pagedProvider{mockSettingsProvider: newMockProvider(schema), pages: pages}, schema
}

func hydrated(t *testing.T, provider Provider) *controller {
	t.Helper()
	ctrl, ok := NewController(logging.NewNop(), openTestStore(t)).(*controller)
	require.True(t, ok)
	ctrl.clients["fixture"] = provider
	ctrl.hydratePlugin(context.Background(), "fixture", provider, ctrl.logger)
	return ctrl
}

func TestSnapshotReturnsEveryDeclaredPageInOrder(t *testing.T) {
	provider, _ := pagedFixture()
	ctrl := hydrated(t, provider)
	require.NoError(t, ctrl.store.SavePluginSettings("fixture", map[string]any{"extra": "saved"}))

	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	require.Len(t, pages, 2)
	root, child := pages[0], pages[1]
	assert.Equal(t, "plugin", root.ID)
	assert.Equal(t, "Cluster", root.Label)
	assert.Equal(t, int32(1), root.Order)
	assert.Equal(t, []string{"k8s"}, root.Keywords)
	require.Len(t, root.Groups, 2)
	assert.Equal(t, "tuning", root.Groups[0].ID)
	assert.Equal(t, "tuning", root.Settings["fast"].Group)
	assert.Equal(t, int32(2), root.Settings["fast"].Order)
	assert.ElementsMatch(t, []string{"mode", "fast", "token", "gated"}, keysOf(root.Settings))

	assert.Equal(t, "advanced", child.ID)
	assert.Equal(t, "plugin", child.Parent)
	assert.Equal(t, "plugin:adv", child.Page)
	assert.Equal(t, []string{"extra"}, keysOf(child.Settings))
	assert.Equal(t, "saved", child.Settings["extra"].Value, "a value lands on the page that declares it")
	assert.True(t, child.Settings["extra"].Advanced)
}

func TestSnapshotFallsBackToOnePluginPage(t *testing.T) {
	for name, provider := range map[string]Provider{
		"no CategoryLister": newMockProvider(map[string]pkgsettings.Setting{"a": {ID: "a", Type: pkgsettings.Text, Default: "1"}}),
		"ListCategories fails": func() Provider {
			p, _ := pagedFixture()
			p.err = errors.New("boom")
			return p
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := hydrated(t, provider)
			pages, err := ctrl.Snapshot("fixture")
			require.NoError(t, err)
			require.Len(t, pages, 1)
			assert.Equal(t, "plugin", pages[0].ID)
			assert.Equal(t, "Plugin", pages[0].Label)
			assert.Len(t, pages[0].Settings, len(provider.ListSettings()))
			assert.Empty(t, pages[0].Groups)
		})
	}
}

func TestSnapshotPutsUndeclaredStoredValuesOnTheRootPageAsSecrets(t *testing.T) {
	provider, _ := pagedFixture()
	ctrl := hydrated(t, provider)
	require.NoError(t, ctrl.store.SavePluginSettings("fixture", map[string]any{"ghost": "private"}))

	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	assert.Equal(t, "[REDACTED]", pages[0].Settings["ghost"].Value)
	assert.True(t, pages[0].Settings["ghost"].Sensitive)
	assert.NotContains(t, pages[1].Settings, "ghost")
}

func TestSnapshotDropsConditionsThatNameASecretSetting(t *testing.T) {
	provider, _ := pagedFixture()
	ctrl := hydrated(t, provider)
	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	root := pages[0]

	assert.Nil(t, root.Settings["gated"].VisibleWhen, "an Equals value would show the secret")
	assert.Nil(t, root.Settings["gated"].EnabledWhen, "a combinator holding one secret leaf is dropped whole")
	assert.Nil(t, root.Groups[1].VisibleWhen)
	require.NotNil(t, root.Settings["fast"].VisibleWhen, "a condition on an ordinary sibling is kept")
	assert.Equal(t, "fast", root.Settings["fast"].VisibleWhen.Equals)
	assert.NotContains(t, mustJSON(t, pages), "hunter2")
}

func TestSnapshotKeepsDeclaredPagesOfAStoppedPlugin(t *testing.T) {
	provider, _ := pagedFixture()
	ctrl := hydrated(t, provider)
	require.NoError(t, ctrl.OnPluginStop("fixture", pluginMeta("fixture")))

	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, "tuning", pages[0].Groups[0].ID)
	assert.Equal(t, "Advanced", pages[1].Label)
}

func TestRedactSettingsSchemaCopiesTheNewFieldsWithoutAliasing(t *testing.T) {
	lo, hi := 1.0, 9.0
	source := map[string]pkgsettings.Setting{
		"n":   {ID: "n", Type: pkgsettings.Integer, Min: &lo, Max: &hi, Keywords: []string{"a"}, Unit: "s", Placeholder: "p", Display: pkgsettings.DisplaySlider, VisibleWhen: &pkgsettings.Condition{Setting: "m", In: []any{"x"}}},
		"m":   {ID: "m", Type: pkgsettings.Text},
		"pwd": {ID: "pwd", Type: pkgsettings.Password, Placeholder: "hunter2", Min: &lo},
	}
	out := RedactSettingsSchema(source)

	n := out["n"]
	assert.Equal(t, "s", n.Unit)
	assert.Equal(t, pkgsettings.DisplaySlider, n.Display)
	n.Keywords[0] = "mutated"
	*n.Min = 100
	n.VisibleWhen.In[0] = "mutated"
	assert.Equal(t, "a", source["n"].Keywords[0])
	assert.InDelta(t, 1.0, *source["n"].Min, 0)
	assert.Equal(t, "x", source["n"].VisibleWhen.In[0])
	assert.Empty(t, out["pwd"].Placeholder, "a placeholder of a secret may be the secret")
}

func keysOf(settings map[string]pkgsettings.Setting) []string {
	keys := make([]string, 0, len(settings))
	for id := range settings {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	return keys
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return string(data)
}

// rootSnapshot is the plugin's root page: where the settings of a plugin that declares no pages live.
func rootSnapshot(source interface {
	Snapshot(string) ([]pkgsettings.Category, error)
}, pluginID string) (pkgsettings.Category, error) {
	pages, err := source.Snapshot(pluginID)
	if err != nil {
		return pkgsettings.Category{}, err
	}
	return pages[0], nil
}

func TestRootPageIsTheOneWithIDPluginWhateverItsPosition(t *testing.T) {
	provider, _ := pagedFixture()
	provider.pages[0], provider.pages[1] = provider.pages[1], provider.pages[0]
	ctrl := hydrated(t, provider)
	require.NoError(t, ctrl.store.SavePluginSettings("fixture", map[string]any{"ghost": "private"}))
	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	assert.Equal(t, "plugin", pages[0].ID)
	assert.Equal(t, "advanced", pages[1].ID)
	assert.Contains(t, pages[0].Settings, "ghost")
}

func TestARootPageIsAddedWhenNoneIsDeclared(t *testing.T) {
	provider, _ := pagedFixture()
	provider.pages = provider.pages[1:]
	ctrl := hydrated(t, provider)
	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, "plugin", pages[0].ID)
	assert.Contains(t, pages[0].Settings, "mode", "settings no page declares fall back to the root")
	assert.Equal(t, "advanced", pages[1].ID)
}

func TestPagesWithEmptyOrDuplicateIDsAreSkipped(t *testing.T) {
	provider, _ := pagedFixture()
	provider.pages = append(provider.pages,
		pkgsettings.Category{ID: "", Settings: map[string]pkgsettings.Setting{"extra": {ID: "extra"}}},
		pkgsettings.Category{ID: "advanced", Label: "Dup", Settings: map[string]pkgsettings.Setting{"mode": {ID: "mode"}}},
	)
	ctrl := hydrated(t, provider)
	pages, err := ctrl.Snapshot("fixture")
	require.NoError(t, err)
	require.Len(t, pages, 2)
	assert.Equal(t, "Advanced", pages[1].Label)
	assert.Contains(t, pages[0].Settings, "mode")
}

func TestUninstallForgetsDeclaredPages(t *testing.T) {
	provider, _ := pagedFixture()
	ctrl := hydrated(t, provider)
	require.NoError(t, ctrl.OnPluginUninstalled("fixture"))
	ctrl.mu.RLock()
	defer ctrl.mu.RUnlock()
	assert.NotContains(t, ctrl.pageCache, "fixture")
}
