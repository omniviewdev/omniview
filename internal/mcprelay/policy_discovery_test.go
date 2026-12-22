package mcprelay

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestPolicyChangesProjectWhileDiscoveryIsBlocked(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	h.hub.stateHook = func() {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
	}
	h.relay.requestDiscovery()
	<-started
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	changed := make(chan error, 1)
	go func() {
		for i := range 20 {
			if err := h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(i%2 == 0)}); err != nil {
				changed <- err
				return
			}
		}
		changed <- nil
	}()
	select {
	case err := <-changed:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("policy update waited for resource discovery")
	}
	require.NotContains(t, toolNames(t, session), "alpha_ping")
	text, failed := callText(t, session, "alpha_ping", nil)
	require.True(t, failed)
	require.Equal(t, "tool alpha_ping is disabled in Omniview AI Tools settings", text)
	close(release)
	require.Eventually(t, func() bool {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return !h.relay.discoveryRunning
	}, 5*time.Second, time.Millisecond)
	require.NotContains(t, toolNames(t, session), "alpha_ping", "old discovery must not restore old policy")
	require.EqualValues(t, 1, calls.Load(), "policy changes must not trigger resource rediscovery")
}

func TestDiscoveryTriggerBurstCoalescesAndRefreshesDisabledInventory(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetEnabled(t.Context(), false))
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	h.hub.stateHook = func() {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
	}
	h.relay.requestDiscovery()
	<-started
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	h.hub.mu.Lock()
	h.hub.declared["alpha"][0].Description = "disabled inventory replacement"
	h.hub.mu.Unlock()
	for range 100 {
		h.relay.inventoryChanged()
	}
	close(release)
	require.Eventually(t, func() bool {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return !h.relay.discoveryRunning
	}, 5*time.Second, time.Millisecond)
	require.EqualValues(t, 2, calls.Load(), "burst must request only one follow-up discovery")
	views, err := h.service.ListTools(Scope{})
	require.NoError(t, err)
	found := false
	for _, view := range views {
		if view.MCPName == "alpha_ping" {
			found = true
			require.False(t, view.Listed)
		}
	}
	require.True(t, found, "disabled settings must retain fresh inventory")
	require.NoError(t, h.service.SetEnabled(h.settingsCtx, true))
	h.url = h.service.GetStatus().Endpoint
	session := h.connect(t, nil)
	tools, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		if tool.Name == "alpha_ping" {
			require.Equal(t, "disabled inventory replacement", tool.Description)
			return
		}
	}
	t.Fatal("re-enabled relay did not publish refreshed inventory")
}

// A discovery pass that holds a copy of the descriptors is overtaken by a change: the copy is never published, whatever the pass does after it, and the next pass reads the current ones.
func TestDirtyDiscoveryDoesNotPublishIntermediateInventory(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	copied, secondStarted := make(chan struct{}), make(chan struct{})
	firstRelease, secondRelease := make(chan struct{}), make(chan struct{})
	defer func() {
		for _, release := range []chan struct{}{firstRelease, secondRelease} {
			select {
			case <-release:
			default:
				close(release)
			}
		}
	}()
	var once sync.Once
	h.hub.mu.Lock()
	h.hub.copied = func(plugin string, route resourcev2.AccessRoute) {
		if plugin == "alpha" && route.Connection == "" {
			once.Do(func() {
				close(copied)
				<-firstRelease
			})
		}
	}
	h.hub.mu.Unlock()
	var calls atomic.Int32
	h.hub.stateHook = func() {
		if calls.Add(1) == 2 {
			close(secondStarted)
			<-secondRelease
		}
	}
	replace := func(description string) {
		h.hub.mu.Lock()
		defer h.hub.mu.Unlock()
		list := slices.Clone(h.hub.declared["alpha"])
		list[0].Description = description
		h.hub.declared["alpha"] = list
	}
	description := func() string {
		result, err := session.ListTools(context.Background(), nil)
		require.NoError(t, err)
		for _, tool := range result.Tools {
			if tool.Name == "alpha_ping" {
				return tool.Description
			}
		}
		t.Fatal("alpha_ping missing")
		return ""
	}
	replace("intermediate inventory")
	h.relay.requestDiscovery()
	<-copied // the first pass holds the descriptors as they are declared now
	replace("current inventory")
	h.relay.requestDiscovery()
	close(firstRelease)
	<-secondStarted // the first pass ended with its copy, which is not published; the second has begun
	require.Equal(t, "pings", description(), "dirty discovery must not publish intermediate descriptors")
	close(secondRelease)
	require.Eventually(t, func() bool {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return !h.relay.discoveryRunning
	}, 5*time.Second, time.Millisecond)
	require.Equal(t, "current inventory", description())
}

// A host family withdraws its tools and every session loses them at once, while a resource discovery is blocked: the family's tools are
// not read by discovery, and the removal is not queued behind it.
func TestToolRemovalRetiresWhileResourceDiscoveryIsBlocked(t *testing.T) {
	family := &fakeFamily{offered: true}
	h := newHarnessWith(t, func(o *Options) { o.HostTools = []toolcatalog.HostTools{family} })
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, fakeEchoName, ToolOverride{Enabled: new(true)}))
	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), fakeEchoName)
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	var calls atomic.Int32
	h.hub.stateHook = func() {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
	}
	h.relay.requestDiscovery()
	<-started
	changed := make(chan struct{})
	go func() {
		family.offer(false)
		close(changed)
	}()
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("tool retirement waited for resource discovery")
	}
	require.NotContains(t, toolNames(t, session), fakeEchoName)
	text, failed := callText(t, session, fakeEchoName, map[string]any{"word": "late"})
	require.True(t, failed)
	require.Equal(t, "tool "+fakeEchoName+" is disabled in Omniview AI Tools settings", text)
	_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "never_offered"})
	require.ErrorContains(t, err, "unknown tool", "the SDK still handles names the relay never offered")
	close(release)
	require.Eventually(t, func() bool {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return !h.relay.discoveryRunning
	}, 5*time.Second, time.Millisecond)
	require.NotContains(t, toolNames(t, session), fakeEchoName, "stale discovery must not restore removed tool")
}
