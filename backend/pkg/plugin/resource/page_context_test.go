package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// listConnections publishes a list of the plugin's as a listing that succeeded does.
func listConnections(c *controller, plugin string, ids ...string) {
	c.pluginsMu.RLock()
	generation := c.plugins[plugin]
	c.pluginsMu.RUnlock()
	listed := make([]types.Connection, len(ids))
	for i, id := range ids {
		listed[i] = types.Connection{ID: id, Name: "Source " + id}
	}
	c.profileLocks.plugin(plugin).Lock()
	defer c.profileLocks.plugin(plugin).Unlock()
	if err := c.publishListedConnections(context.Background(), plugin, generation, nil, listed); err != nil {
		panic(err)
	}
}

func pageContextOf(t *testing.T, c *controller) PageContext {
	t.Helper()
	page, err := NewPageContext(c, func(plugin string) (string, bool) { return "The " + plugin, plugin == "p1" })
	require.NoError(t, err)
	return page
}

func TestPageContextNamesAPluginsOwnConnections(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	registerMockPlugin(ctrl, "p2", &mockProvider{})
	listConnections(ctrl, "p1", "c1")
	listConnections(ctrl, "p2", "c2")
	page := pageContextOf(t, ctrl)

	plugin, ok := page.PluginName("p1")
	require.True(t, ok)
	assert.Equal(t, "The p1", plugin)
	name, ok := page.Name("p1", "c1")
	require.True(t, ok)
	assert.Equal(t, "Source c1", name)
	for _, other := range [][2]string{{"p1", "c2"}, {"p3", "c1"}, {"p1", ""}} {
		_, ok = page.Name(other[0], other[1])
		assert.False(t, ok, "%q", other)
	}
}

// An owner that is left out would let the others decide alone, so one that does not run, or whose list could not be
// loaded, is an owner all the same.
func TestPageContextOwnersIncludeThePluginsThatDoNotListTheirConnectionsNow(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	for _, plugin := range []string{"running", "stopped", "failed"} {
		registerMockPlugin(ctrl, plugin, &mockProvider{})
		listConnections(ctrl, plugin, "c1")
	}
	page := pageContextOf(t, ctrl)

	require.NoError(t, ctrl.OnPluginStop("stopped", config.PluginMeta{}))
	ctrl.pluginsMu.RLock()
	failed := ctrl.plugins["failed"]
	ctrl.pluginsMu.RUnlock()
	ctrl.settleFailedList("failed", failed, false, nil, nil)

	assert.ElementsMatch(t, []string{"running", "stopped", "failed"}, page.Owners("c1"))
	assert.Empty(t, page.Owners("c2"))
	_, ok := page.Name("stopped", "c1")
	assert.False(t, ok, "it is listed by nobody, so its page is withheld")

	require.NoError(t, ctrl.OnPluginStop("failed", config.PluginMeta{}))
	assert.ElementsMatch(t, []string{"running", "stopped", "failed"}, page.Owners("c1"), "a stop after a failed load forgets none")

	require.NoError(t, ctrl.OnPluginUninstalled("stopped"))
	assert.ElementsMatch(t, []string{"running", "failed"}, page.Owners("c1"), "an uninstalled plugin owns nothing")
}

func TestPageContextIsToldWhenWhatIsHeldOfAConnectionMayBeAnother(t *testing.T) {
	f := newHeldFixture(t)
	told := make(chan struct{}, 64)
	pageContextOf(t, f.ctrl).Observe(func() {
		select {
		case told <- struct{}{}:
		default:
		}
	})
	heard := func() bool {
		had := false
		for {
			select {
			case <-told:
				had = true
			default:
				return had
			}
		}
	}

	f.read(t)
	assert.True(t, heard(), "the connection is bound to a catalog, and its types are held")
	f.read(t)
	assert.False(t, heard(), "the same catalog again changes nothing")

	f.declared, f.revision = f.declared[:1], "r2"
	_, err := f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
		Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: []resource.ScopeEntry{}, ID: "w-1",
	})
	require.NoError(t, err)
	assert.True(t, heard(), "another catalog is held")

	_, err = f.ctrl.StopConnection(testInvocationContext(), "p1", "conn-1")
	require.NoError(t, err)
	<-told // Retirements are told on their own goroutine.
}

// Until a plugin that runs has listed its connections, nothing says which it owns: it owns any that another does. An id
// that nothing lists has no owner for that.
func TestPageContextAPluginThatHasNotListedYetOwnsEveryConnectionThatAnotherDoes(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "listing", &mockProvider{})
	listConnections(ctrl, "listing", "c1")
	page := pageContextOf(t, ctrl)

	registerMockPlugin(ctrl, "pending", &mockProvider{})
	assert.ElementsMatch(t, []string{"listing", "pending"}, page.Owners("c1"), "its first list is pending")
	assert.Empty(t, page.Owners("nowhere"))

	ctrl.pluginsMu.RLock()
	pending := ctrl.plugins["pending"]
	ctrl.pluginsMu.RUnlock()
	ctrl.settleFailedList("pending", pending, false, nil, nil)
	assert.ElementsMatch(t, []string{"listing", "pending"}, page.Owners("c1"), "its first list failed")

	listConnections(ctrl, "pending")
	assert.Equal(t, []string{"listing"}, page.Owners("c1"), "it listed none")

	registerMockPlugin(ctrl, "without", &mockProvider{})
	ctrl.pluginsMu.Lock()
	ctrl.plugins["without"].featuresReady = true
	ctrl.pluginsMu.Unlock()
	assert.Equal(t, []string{"listing"}, page.Owners("c1"), "a plugin that says it has no connections owns none")
}

func TestPageContextAStoppedPluginThatListsAgainOwnsWhatItListsNow(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	for _, plugin := range []string{"other", "p1"} {
		registerMockPlugin(ctrl, plugin, &mockProvider{})
		listConnections(ctrl, plugin, "c1")
	}
	page := pageContextOf(t, ctrl)
	require.NoError(t, ctrl.OnPluginStop("p1", config.PluginMeta{}))

	registerMockPlugin(ctrl, "p1", &mockProvider{})
	listConnections(ctrl, "p1")

	assert.Equal(t, []string{"other"}, page.Owners("c1"))
}

func TestPageContextIsToldWhenAStoppedPluginIsUninstalled(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	listConnections(ctrl, "p1", "c1")
	require.NoError(t, ctrl.OnPluginStop("p1", config.PluginMeta{}))
	told := 0
	pageContextOf(t, ctrl).Observe(func() { told++ })

	require.NoError(t, ctrl.OnPluginUninstalled("p1"))

	assert.Positive(t, told)
}
