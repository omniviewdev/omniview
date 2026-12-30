package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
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
	hold := newHolds()
	h := hostHarness(t, family, nil, hold.option)
	session := h.connect(t, nil)
	text, failed := callText(t, session, fakeEchoName, map[string]any{"word": "hello"})
	require.False(t, failed, text)

	hold.armed.Store(1)
	h.relay.Catalog().Request()
	release := <-hold.held // the relay is publishing a generation that holds the tool
	family.offer(false)
	text, failed = callText(t, session, fakeEchoName, map[string]any{"word": "hello"})
	close(release)
	h.relay.Catalog().Wait()

	require.True(t, failed, "the tool is gone from the catalog: %s", text)
	require.NotContains(t, text, "hello")
	require.NotContains(t, toolNames(t, session), fakeEchoName)
}

// A generation that no read of the loaded host is behind publishes nothing: no tool, no authority, no listing, no
// quarantine. It is one that was built before the relay loaded its document, or one of a family's change before any read.
func TestAGenerationWithNoReadOfTheLoadedHostPublishesNothing(t *testing.T) {
	for name, build := range map[string]func(t *testing.T, relay *Relay, family *fakeFamily){
		"read before the relay loaded": func(t *testing.T, relay *Relay, family *fakeFamily) {
			t.Helper()
			family.offer(true)
			relay.Catalog().Wait()
			require.NoError(t, relay.loadConfig())
		},
		"a family's change before any read": func(t *testing.T, relay *Relay, family *fakeFamily) {
			t.Helper()
			require.NoError(t, relay.loadConfig())
			held := &heldSource{release: make(chan struct{})}
			relay.builder.Close()
			relay.builder = toolcatalog.New(toolcatalog.Options{Source: held, Families: []toolcatalog.HostTools{family}})
			t.Cleanup(relay.builder.Close)
			t.Cleanup(func() { close(held.release) })
			family.offer(true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			family := &fakeFamily{}
			var quarantines atomic.Int32
			relay := New(Options{
				Log: logging.NewNop(), Store: &memoryStore{}, Connections: &fakeConnections{}, Version: "test",
				HostTools:        []toolcatalog.HostTools{family},
				RefusedPluginIDs: func() ([]string, error) { quarantines.Add(1); return nil, nil },
			})
			t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
			build(t, relay, family)
			revision := func() uint64 {
				relay.authority.mu.Lock()
				defer relay.authority.mu.Unlock()
				return relay.authority.catalog
			}
			before := revision()

			relay.project()

			relay.mu.Lock()
			defer relay.mu.Unlock()
			require.Empty(t, relay.catalog)
			require.Empty(t, relay.hostCalls)
			require.Empty(t, relay.published)
			require.Equal(t, before, revision())
			require.False(t, relay.inventoryReady)
			require.Zero(t, quarantines.Load())
		})
	}
}

// heldSource is a host whose connections cannot be read until release is closed.
type heldSource struct {
	emptySource
	release chan struct{}
}

func (s *heldSource) Inventory(context.Context) toolcatalog.Inventory {
	<-s.release
	return toolcatalog.Inventory{Complete: true}
}

// holds is a refused-ids read of the relay that keeps publications: each of the next armed ones is told of on held, by
// the channel that releases it.
type holds struct {
	armed atomic.Int32
	held  chan chan struct{}
}

func newHolds() *holds {
	return &holds{held: make(chan chan struct{}, 4)}
}

func (h *holds) option(o *Options) {
	o.RefusedPluginIDs = func() ([]string, error) {
		if h.armed.Add(-1) >= 0 {
			release := make(chan struct{})
			h.held <- release
			<-release
		}
		return nil, nil
	}
}

// A tool that its family withdrew and offered again, unchanged, is a new offering: a consent asked for the one before runs
// nothing, whether the person answers while the relay's publications wait or after they have landed, when it is over.
func TestAToolThatLeftAndReturnedRunsNoEarlierConsent(t *testing.T) {
	for name, published := range map[string]bool{"answered while the publications wait": false, "the publications land first": true} {
		t.Run(name, func(t *testing.T) {
			family := &fakeFamily{offered: true}
			hold := newHolds()
			h := hostHarness(t, family, nil, hold.option)
			enableTools(t, h, fakeWipeName)
			session := h.connect(t, nil)
			done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: fakeWipeName})
			shown := h.presenter.nextForCall(t.Context(), t, done)

			hold.armed.Store(1)
			h.relay.Catalog().Request()
			release := <-hold.held
			family.offer(false)
			family.offer(true)
			if published {
				close(release)
				h.relay.Catalog().Wait()
				receiveRelay(t, shown.ctx.Done())
			} else {
				shown.decide <- true
			}
			reply := receiveRelay(t, done)
			if !published {
				close(release)
				h.relay.Catalog().Wait()
			}
			if reply.err == nil {
				require.True(t, reply.result.IsError)
			}
			family.mu.Lock()
			defer family.mu.Unlock()
			require.Zero(t, family.writes)
		})
	}
}

// A tool that two families declare is no family's. A consent asked for the one family's runs nothing of either: while both
// declare it, and after the one handed it to the other.
func TestAToolThatAnotherFamilyClaimsRunsNoEarlierConsent(t *testing.T) {
	for name, tc := range map[string]struct{ handedOver, published bool }{
		"both declare it, answered while the publications wait": {handedOver: false, published: false},
		"both declare it, and the publications land":            {handedOver: false, published: true},
		"handed over, answered while the publications wait":     {handedOver: true, published: false},
		"handed over, and the publications land first":          {handedOver: true, published: true},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := &fakeFamily{offered: true}, &fakeFamily{}
			hold := newHolds()
			h := hostHarness(t, first, nil, hold.option, func(o *Options) { o.HostTools = []toolcatalog.HostTools{first, second} })
			enableTools(t, h, fakeWipeName)
			session := h.connect(t, nil)
			done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: fakeWipeName})
			shown := h.presenter.nextForCall(t.Context(), t, done)

			hold.armed.Store(1)
			h.relay.Catalog().Request()
			release := <-hold.held
			second.offer(true)
			if tc.handedOver {
				first.offer(false)
			}
			if tc.published {
				close(release)
				h.relay.Catalog().Wait()
				if !tc.handedOver {
					receiveRelay(t, shown.ctx.Done()) // the consent is over while both declare the tool
				}
			}
			shown.decide <- true
			reply := receiveRelay(t, done)
			if !tc.published {
				close(release)
				h.relay.Catalog().Wait()
			}

			if reply.err == nil {
				require.True(t, reply.result.IsError)
			}
			for _, family := range []*fakeFamily{first, second} {
				family.mu.Lock()
				require.Zero(t, family.writes)
				family.mu.Unlock()
			}
		})
	}
}

// A publication that a newer one overtook changes nothing.
func TestAPublicationThatANewerOneOvertookChangesNothing(t *testing.T) {
	family := &fakeFamily{offered: true}
	hold := newHolds()
	h := hostHarness(t, family, nil, hold.option)
	session := h.connect(t, nil)
	hold.armed.Store(2)
	h.relay.Catalog().Request()
	delivery := <-hold.held
	// A second publication of the same generation, which waits while newer ones are published.
	done := make(chan struct{})
	go func() { defer close(done); h.relay.project() }()
	late := <-hold.held
	family.offer(false)
	close(delivery)
	h.relay.Catalog().Wait()
	require.NotContains(t, toolNames(t, session), fakeEchoName)

	close(late)
	<-done

	require.NotContains(t, toolNames(t, session), fakeEchoName)
}

// A family's change makes a generation with no new read of the connections: it does not renew how long they are trusted.
func TestAFamilysChangeDoesNotRenewTheTrustInTheConnections(t *testing.T) {
	family := &fakeFamily{offered: true}
	clock := newFakeClock()
	var holding atomic.Bool
	release := make(chan struct{})
	h := hostHarness(t, family, nil, func(o *Options) { o.Clock = clock })
	h.hub.stateHook = func() {
		if holding.Load() {
			<-release
		}
	}
	until := func() time.Time {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		return h.relay.inventoryUntil
	}
	before := until()
	clock.Advance(time.Minute)
	holding.Store(true)
	family.offer(false) // published before it returns; the read of the connections that it asks for is held
	during := until()
	close(release)
	settle(h.relay)
	require.Equal(t, before, during)
}

// A change that a settings edit reads is published before resync returns, also while the builder tells of an earlier one.
func TestResyncPublishesWhileAnEarlierPublicationWaits(t *testing.T) {
	hold := newHolds()
	h := newHarnessWith(t, hold.option)
	hold.armed.Store(1)
	h.relay.Catalog().Request()
	release := <-hold.held
	h.hub.mu.Lock()
	changed := slices.Clone(h.hub.declared["alpha"])
	changed[0].Description = "pings again"
	h.hub.declared["alpha"] = changed
	h.hub.mu.Unlock()

	h.relay.resync()

	h.relay.mu.Lock()
	var description string
	for _, tool := range h.relay.catalog {
		if tool.MCPName == "alpha_ping" {
			description = tool.Description
		}
	}
	h.relay.mu.Unlock()
	close(release)
	h.relay.Catalog().Wait()
	require.Equal(t, "pings again", description)
}

// A generation is published once: resync does not publish again what the builder's delivery just did.
func TestResyncPublishesItsGenerationOnce(t *testing.T) {
	var publications atomic.Int32
	h := newHarnessWith(t, func(o *Options) {
		o.RefusedPluginIDs = func() ([]string, error) { publications.Add(1); return nil, nil }
	})
	// The resource fill runs beside a build and publishes a generation of its own: without the hold none runs.
	h.relay.releaseHold()
	settle(h.relay)
	publications.Store(0)

	h.relay.resync()

	require.Equal(t, int32(1), publications.Load())
}

// Shutdown returns only once the read that the catalog has under way is over.
func TestShutdownWaitsForTheReadUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		connections := &fakeConnections{}
		relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: connections, Version: "test"})
		require.NoError(t, relay.loadConfig())
		connections.stateHook = func() { <-release }
		relay.Catalog().Request()
		synctest.Wait()
		done := make(chan error, 1)
		go func() { done <- relay.ServiceShutdown() }()
		synctest.Wait()
		select {
		case err := <-done:
			assert.Fail(t, "shutdown returned while a read was under way", "%v", err)
			close(release)
		default:
			close(release)
			assert.NoError(t, <-done)
		}
	})
}

// A saved override of a borrowed tool, loaded by another relay, runs the action as its plugin declares it: what is
// listed, what the person is asked about and what is dispatched are that declaration's, on the owner's connection.
func TestASavedOwnerScopedOverrideRunsTheBorrowedActionAsDeclared(t *testing.T) {
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}
	owner := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}
	declared := hubDeclared()["gadgets"][0]
	digest, err := sdkaction.DescriptorDigest(declared)
	require.NoError(t, err)
	listed := func(session *mcp.ClientSession) string {
		list, listErr := session.ListTools(t.Context(), nil)
		require.NoError(t, listErr)
		for _, tool := range list.Tools {
			if tool.Name == "gadgets_borrow" {
				encoded, encodeErr := json.Marshal(tool)
				require.NoError(t, encodeErr)
				return string(encoded)
			}
		}
		t.Fatal("gadgets_borrow is not listed")
		return ""
	}
	first, _ := newHubHarnessLending(t, hubDeclared(), lent)
	require.NoError(t, first.service.SetToolOverride(first.settingsCtx, owner, "gadgets_borrow", ToolOverride{Enabled: new(true)}))
	rediscover(first.relay)
	saved := listed(first.connect(t, nil))

	h, hub := newHubHarnessWith(t, hubDeclared(), lent, func(o *Options) { o.Store = first.store })
	session := h.connect(t, nil)
	require.Equal(t, saved, listed(session))
	done := asyncRelayTool(t.Context(), session, borrowCall("c1"))
	shown := h.presenter.nextForCall(t.Context(), t, done)
	require.Equal(t, digest, shown.request.DescriptorDigest)
	require.Equal(t, "c1", shown.request.ConnectionID)
	require.True(t, strings.HasSuffix(shown.request.PluginName, " via widgets"), shown.request.PluginName)
	shown.decide <- true
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, text)

	calls := hub.received()
	require.Len(t, calls, 1)
	require.Equal(t, "gadgets", calls[0].plugin)
	require.Equal(t, resourcev2.AccessRoute{Connection: "c1"}, calls[0].request.Route)
	require.Equal(t, "widgets", calls[0].request.ExpectedDescriptor.ConnectionOwner)
	dispatched, err := sdkaction.DescriptorDigest(*calls[0].request.ExpectedDescriptor)
	require.NoError(t, err)
	require.Equal(t, digest, dispatched)
}

// The catalog counts no room for a host tool past its bounds, and the relay lists it: a tool that is listed runs.
func TestAHostToolPastTheCatalogsRoomRuns(t *testing.T) {
	const past = 16384 + 1 // one more than the catalog holds of one plugin
	declared := make([]toolcatalog.HostTool, past)
	for i := range declared {
		declared[i] = hostToolOf(fmt.Sprintf("omniview/fixture.t%05d.v1", i), sdkaction.EffectRead)
	}
	family := idFamily{declared: declared}
	catalog, calls := catalogOf([]toolcatalog.HostTools{family})
	relay := &Relay{hostCalls: calls, builder: indexOf(t, family)}
	require.Equal(t, 1, relay.builder.Snapshot().Omitted[ident.HostPlugin])
	stampOfferings(catalog, relay.builder.Snapshot())

	_, err := relay.callHost(t.Context(), catalog[past-1], []byte(`{}`))

	require.NoError(t, err)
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
