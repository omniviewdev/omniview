package mcprelay

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The relay's list is a projection of the tool catalog: a generation that the catalog publishes reaches the sessions.
func TestAPublishedGenerationReachesTheSessionsList(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	description := func() string {
		listed, err := session.ListTools(context.Background(), nil)
		require.NoError(t, err)
		for _, tool := range listed.Tools {
			if tool.Name == "alpha_ping" {
				return tool.Description
			}
		}
		t.Fatal("alpha_ping is not listed")
		return ""
	}
	require.Equal(t, "pings", description())
	h.hub.mu.Lock()
	changed := slices.Clone(h.hub.declared["alpha"])
	changed[0].Description = "pings again"
	h.hub.declared["alpha"] = changed
	h.hub.mu.Unlock()
	h.relay.Catalog().Request()
	h.relay.Catalog().Wait()
	require.Equal(t, "pings again", description())
}

// A host tool that its family withdrew runs nothing from the moment that the catalog holds the withdrawal, also while the
// relay's own publication of it waits for another publication to end.
func TestAWithdrawnHostToolRunsNothingWhileItsPublicationWaits(t *testing.T) {
	family := &fakeFamily{offered: true}
	var armed atomic.Bool
	held, release := make(chan struct{}), make(chan struct{})
	h := hostHarness(t, family, nil, func(o *Options) {
		o.RefusedPluginIDs = func() ([]string, error) {
			if armed.CompareAndSwap(true, false) {
				close(held)
				<-release
			}
			return nil, nil
		}
	})
	session := h.connect(t, nil)
	text, failed := callText(t, session, fakeEchoName, map[string]any{"word": "hello"})
	require.False(t, failed, text)

	armed.Store(true)
	h.relay.Catalog().Request()
	<-held // the relay is publishing a generation that holds the tool
	family.offer(false)
	text, failed = callText(t, session, fakeEchoName, map[string]any{"word": "hello"})
	close(release)
	h.relay.Catalog().Wait()

	require.True(t, failed, "the tool is gone from the catalog: %s", text)
	require.NotContains(t, text, "hello")
	require.NotContains(t, toolNames(t, session), fakeEchoName)
}

// A build that the catalog made before the relay had loaded its document read nothing: the relay takes no connections from
// it, and its inventory stays unread.
func TestABuildFromBeforeTheRelayLoadedIsNoInventory(t *testing.T) {
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: &fakeConnections{}, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	relay.Catalog().Request()
	relay.Catalog().Wait()
	require.NoError(t, relay.loadConfig())

	relay.project()

	relay.mu.Lock()
	defer relay.mu.Unlock()
	require.False(t, relay.inventoryReady)
}

// The catalog reads a borrower's actions on a connection lent to it only when the person allows the loan: no other borrowed
// id reaches the borrower's plugin.
func TestABlockedBorrowedConnectionNeverReachesTheBorrower(t *testing.T) {
	declared := map[string][]sdkaction.Descriptor{"flux": {pluginAction("reconcile", sdkaction.ScopeConnection, "kubernetes")}}
	lent := map[string][]sdktypes.Connection{"flux/kubernetes": {{ID: "lent", Name: "Lent"}}}
	h, hub := newHubHarnessWith(t, declared, lent, nil)
	routes := func() []string {
		rediscover(h.relay)
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return slices.Clone(hub.routes)
	}
	borrowed := "flux/" + resourcev2.AccessRoute{Connection: "lent"}.Connection
	require.NotContains(t, routes(), borrowed)
	allowBorrowedDirectly(t, h.relay, Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "lent"})
	require.Contains(t, routes(), borrowed)
}
