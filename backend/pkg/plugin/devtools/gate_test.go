package devtools

import (
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// countingPlugins counts the lists the service asks of the plugin manager.
type countingPlugins struct {
	*fakeHost
	lists atomic.Int32
}

func (c *countingPlugins) ListPlugins() []plugintypes.PluginInfo {
	c.lists.Add(1)
	return c.fakeHost.ListPlugins()
}

// The relay asks for the tools each time the tools of the host change: the service answers from the snapshot it holds, and the host's events keep it current.
func TestTheToolsAreOfferedFromTheSnapshotTheServiceHolds(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	counted := &countingPlugins{fakeHost: host}
	service := New(counted, host, nil)
	t.Cleanup(service.Close)
	tools := service.MCPTools()

	require.Len(t, tools.Tools(), 7)
	asked := counted.lists.Load()
	for range 5 {
		require.Len(t, tools.Tools(), 7)
	}
	assert.Equal(t, asked, counted.lists.Load(), "the manager is not asked again for each answer")

	host.set(func(h *fakeHost) { delete(h.plugins, "p"); delete(h.states, "p") })
	service.List()
	assert.Empty(t, tools.Tools(), "a plugin unlinked is no plugin to offer tools for, once the host's events say so")
}

// The user's switch for a plugin (Settings, AI Tools) holds for the tools that act on it: a plugin kept from agents is neither listed nor acted on.
func TestAPluginTheUserKeepsFromAgentsIsNeitherListedNorActedOn(t *testing.T) {
	host := newFakeHost(devPlugin("a", "Alpha", "resource"), devPlugin("b", "Beta", "resource"))
	host.states["a"], host.states["b"] = ready("a", "g1"), ready("b", "g1")
	service, _ := newService(t, host)
	tools := service.MCPTools()
	tools.SetPluginGate(func(id string) bool { return id != "b" })

	var snapshot Snapshot
	require.NoError(t, json.Unmarshal(call(t, tools, "dev_plugins", `{}`).StructuredContent, &snapshot))
	assert.Equal(t, []string{"a"}, ids(snapshot))
	assert.Equal(t, PhaseReady, snapshot.Worst)

	for _, name := range []string{"dev_load", "dev_unload", "dev_reload", "dev_rebuild", "dev_logs", "dev_problems"} {
		result := call(t, tools, name, `{"plugin_id":"b"}`)
		assert.True(t, result.IsError, name)
		assert.Equal(t, "Cannot reach b: the user has switched this plugin off for agents.", text(result), name)
	}
	assert.Empty(t, host.madeCalls(), "nothing was asked of the plugin kept from agents")

	reloaded := call(t, tools, "dev_reload", `{"plugin_id":"a"}`)
	assert.False(t, reloaded.IsError, text(reloaded))
	for _, made := range host.madeCalls() {
		assert.Contains(t, made, " a", "only the plugin agents may reach was asked for")
	}
}
