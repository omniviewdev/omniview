package mcprelay

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// heldHost is a host whose plugin widgets owns one connection and borrows lent from gadgets.
type heldHost struct{}

func (heldHost) PluginName(plugin string) (string, bool) {
	return plugin, plugin == "widgets" || plugin == "gadgets"
}

func (heldHost) Name(plugin, connection string) (string, bool) {
	return connection, plugin == "widgets" && connection == "c1" || plugin == "gadgets" && connection == "lent"
}

func (heldHost) Owners(string) []string { return nil }

func (heldHost) Follow(func()) func() { return func() {} }

func (heldHost) Facts(context.Context, agentcontext.SignalRequest) agentcontext.SignalFacts {
	return agentcontext.SignalFacts{}
}

// Findings is one open finding of whatever is asked.
func (heldHost) Findings(plugin, _, _, _, _ string, named func(string) bool) agentcontext.Findings {
	var found agentcontext.Findings
	found.Open, found.Worst = 1, severity.Error
	if named(plugin) {
		var one agentcontext.Finding
		one.Check, one.Title, one.Severity = plugin+"/check-canary", "finding-canary", severity.Error
		found.Listed = []agentcontext.Finding{one}
	}
	return found
}

func (heldHost) HeldType(string, string, string) (resourcev2.ResourceType, bool) {
	var declared resourcev2.ResourceType
	return declared, true
}

func (heldHost) Workspaces() []agentcontext.Workspace {
	return []agentcontext.Workspace{{Name: "main", Visible: true}}
}

// The person's rules say nothing of a connection they have not ruled, so with no block by default the relay's gate
// lets an id that names nothing be read. What the host holds is asked first: each of these reads as a blocked one.
func TestPageContextAsksTheHostWhatExistsBeforeTheRelaysGate(t *testing.T) {
	gate := gateOf(t, func(cfg *Config) { require.False(t, cfg.BlockConnectionsByDefault) })
	require.True(t, gate.ReadsResources("widgets", "nowhere"), "the gate alone allows it")
	require.True(t, gate.ReadsResources("flanges", "c1"))
	require.True(t, gate.ReadsResources("widgets", "lent"))
	blocked := gateOf(t, func(cfg *Config) {
		cfg.ids = listedAs(map[string][]string{"widgets": {"c1"}})
		require.NoError(t, cfg.SetConnectionAccess(Scope{PluginID: "widgets", ConnectionID: "c1"}, actions.AccessBlocked))
	})

	store := agentcontext.NewStore()
	store.SetSharing(SharingSelection)
	view := agentcontext.NewView(store, heldHost{}, heldHost{}, heldHost{}, heldHost{}, heldHost{}, func() time.Time { return time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC) })
	t.Cleanup(view.Close)
	answer := func(gate agentcontext.Gate, plugin, connection string) string {
		record := `{"v":1,"visit":1,"unsaved":false,"connection":"` + connection + `","page":{"plugin":"` + plugin +
			`","contribution":"widgets","kind":"detail","title":"title-canary","crumbs":[]},"subject":{"kind":"resource","route":{"connection":"` +
			connection + `"},"reference":{"address":{"provider":"p","authority":"a","type":"t","scope":[],"id":"id-canary"}}}}`
		window := agentcontext.Window{Name: "main", Scope: invocation.NewScope(invocation.KindWindow)}
		require.NoError(t, store.Publish(window, record, func() bool { return true }))
		body, err := view.Read(t.Context(), gate, "", func([]byte) bool { return true })
		require.NoError(t, err)
		return string(body)
	}

	want := answer(blocked, "widgets", "c1")
	require.Contains(t, want, `"withheld":{"page":1,"subjects":0}`)
	require.NotContains(t, want, "canary")
	require.Equal(t, want, answer(gate, "widgets", "nowhere"), "a connection that does not exist")
	require.Equal(t, want, answer(gate, "flanges", "c1"), "a plugin that does not exist")
	require.Equal(t, want, answer(gate, "widgets", "lent"), "a borrowed connection asked as the borrower's own")
	require.Contains(t, answer(gate, "widgets", "c1"), "id-canary", "and the plugin's own is shown")
	require.NotContains(t, want, "health", "nothing of what the checks found leaves a blocked connection")
	require.Contains(t, answer(gate, "widgets", "c1"), "widgets/check-canary")

	// With the plugin's content off its checks are counted and not named.
	quiet := gateOf(t, func(cfg *Config) { cfg.AgentContent = map[string]bool{"widgets": false} })
	silent := answer(quiet, "widgets", "c1")
	require.Contains(t, silent, `"health":{"checked":true,"open":1,"severity":"error"}`)
	require.NotContains(t, silent, "check-canary")
}
