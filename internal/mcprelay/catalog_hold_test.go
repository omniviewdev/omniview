package mcprelay

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"runtime/pprof"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// holdService is a connections service with one connected connection of one type, which counts the reads of its types.
type holdService struct {
	*retiringService
	types atomic.Int32
	// entered is told of each read of types; blocked, where set, keeps the read until the test closes it or its context ends.
	entered chan struct{}
	blocked chan struct{}
	// listing keeps each read of the connections until the test closes it.
	listing atomic.Pointer[chan struct{}]
}

func (s *holdService) ListConnectionIdentities(ctx context.Context) (map[string][]resource.ConnectionIdentity, error) {
	if gate := s.listing.Load(); gate != nil {
		<-*gate
	}
	return s.retiringService.ListConnectionIdentities(ctx)
}

func (s *holdService) Catalog(ctx context.Context, plugin string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	s.types.Add(1)
	select {
	case s.entered <- struct{}{}:
	default:
	}
	if s.blocked != nil {
		select {
		case <-s.blocked:
		case <-ctx.Done():
			return resourcev2.Catalog{}, ctx.Err()
		}
	}
	catalog, err := s.retiringService.Catalog(ctx, plugin, request)
	// An operation besides the actions, of which there are none, so that the type has an entry.
	catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationEnumerate})
	return catalog, err
}

type holdRig struct {
	relay    *Relay
	service  *holdService
	settings *ServiceWrapper
	ctx      context.Context
}

func newHoldRig(t *testing.T, configure func(*Options, *holdService)) holdRig {
	t.Helper()
	connection := sdktypes.Connection{ID: "c1", Name: "One"}
	service := &holdService{
		retiringService: &retiringService{hubFake: &hubFake{
			declared: map[string][]sdkaction.Descriptor{"widgets": nil}, fakeConnections: &fakeConnections{
				connections: map[string][]sdktypes.Connection{"widgets": {connection}},
				states: map[string][]resource.ConnectionState{"widgets": {{
					Connection: connection, Readiness: sdktypes.ConnectionStatusConnected,
				}}},
			},
		}},
		entered: make(chan struct{}, 1),
	}
	options := Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test",
		Broker: actions.NewBroker(withSettingsApproval(newControlledConsent())),
	}
	if configure != nil {
		configure(&options, service)
	}
	relay := New(options)
	relay.listenAddr = "127.0.0.1:0"
	settings, ctx := testSettingsService(t, relay)
	require.NoError(t, relay.loadConfig())
	relay.resync()
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	relay.Catalog().Wait()
	return holdRig{relay: relay, service: service, settings: settings, ctx: ctx}
}

func (h holdRig) turn(t *testing.T, on bool) {
	t.Helper()
	require.NoError(t, h.settings.SetEnabled(h.ctx, on))
}

func resourceEntryCount(builder *toolcatalog.Builder) int {
	count := 0
	for _, entry := range builder.Snapshot().Entries {
		if entry.Lane == toolcatalog.LaneOp || entry.Lane == toolcatalog.LaneAction {
			count++
		}
	}
	return count
}

// settled waits for the catalog, and answers the reads of types and the resource entries.
func (h holdRig) settled() (int32, int) {
	h.relay.Catalog().Wait()
	return h.service.types.Load(), resourceEntryCount(h.relay.Catalog())
}

// The relay holds the resource entries exactly while it listens: off reads no type, a restart for another port or token keeps
// what was read, and the entries are gone when the call that turns the server off returns.
func TestTheRelayHoldsTheResourceFillWhileItListens(t *testing.T) {
	h := newHoldRig(t, nil)
	reads, entries := h.settled()
	require.Zero(t, reads, "off reads no type")
	require.Zero(t, entries)

	h.turn(t, true)
	reads, entries = h.settled()
	require.EqualValues(t, 1, reads)
	require.NotZero(t, entries)

	// The test's listener takes a free port whatever the port says.
	h.relay.mu.Lock()
	port := h.relay.cfg.Port
	h.relay.mu.Unlock()
	require.NoError(t, h.settings.SetPort(h.ctx, port+1))
	require.NotZero(t, resourceEntryCount(h.relay.Catalog()), "a restart drops nothing")
	require.NoError(t, h.settings.RotateToken(h.ctx))
	reads, entries = h.settled()
	require.EqualValues(t, 1, reads, "a restart reads no type again")
	require.NotZero(t, entries)

	h.turn(t, false)
	require.Zero(t, resourceEntryCount(h.relay.Catalog()), "gone when the call returns")
	h.relay.Catalog().Build(t.Context())
	reads, entries = h.settled()
	require.EqualValues(t, 1, reads, "off reads no type")
	require.Zero(t, entries)
}

// A relay that is turned off holds nothing while the requests of its listener drain; one that restarts keeps what it holds.
func TestTurningTheRelayOffReleasesBeforeTheDrain(t *testing.T) {
	h := newHoldRig(t, nil)
	held := -1
	drain := h.relay.drain
	h.relay.drain = func(ctx context.Context, server *http.Server, closeSessions func()) error {
		held = resourceEntryCount(h.relay.Catalog())
		return drain(ctx, server, closeSessions)
	}
	h.turn(t, true)
	_, entries := h.settled()
	require.NotZero(t, entries)

	require.NoError(t, h.settings.RotateToken(h.ctx))
	require.Equal(t, entries, held, "a restart keeps them")

	h.turn(t, false)
	require.Zero(t, held)
}

// A listener that could not be had holds nothing, and the retry that has it holds.
func TestAFailedListenHoldsNothing(t *testing.T) {
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = taken.Close() })
	h := newHoldRig(t, nil)
	h.relay.mu.Lock()
	h.relay.listenAddr = taken.Addr().String()
	h.relay.mu.Unlock()

	h.turn(t, true)
	require.False(t, h.settings.statusView().Running)
	reads, entries := h.settled()
	require.Zero(t, reads)
	require.Zero(t, entries)

	require.NoError(t, taken.Close())
	h.turn(t, true)
	reads, entries = h.settled()
	require.EqualValues(t, 1, reads)
	require.NotZero(t, entries)
}

// A serve loop that ends by itself leaves no listener, and so no hold.
func TestAServeLoopThatDiesReleasesTheHold(t *testing.T) {
	h := newHoldRig(t, nil)
	h.turn(t, true)
	_, entries := h.settled()
	require.NotZero(t, entries)

	h.relay.mu.Lock()
	listener := h.relay.listener
	h.relay.mu.Unlock()
	require.NoError(t, listener.Close())

	require.Eventually(t, func() bool { return resourceEntryCount(h.relay.Catalog()) == 0 }, 10*time.Second, 10*time.Millisecond)
}

// A hundred turns on and off leave no resource entry, no fill that runs and no read while the server is off.
func TestTogglingTheRelayLeavesNoHold(t *testing.T) {
	h := newHoldRig(t, nil)
	for range 100 {
		h.turn(t, true)
		h.turn(t, false)
	}
	reads, entries := h.settled()
	require.Zero(t, entries)
	var stacks bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&stacks, 1))
	require.NotContains(t, stacks.String(), "toolcatalog.(*Builder).fill")
	h.relay.Catalog().Build(t.Context())
	after, _ := h.settled()
	require.Equal(t, reads, after)
}

// Turning the server on and off while the fill reads and the catalog is built ends with no entry. Run with -race.
func TestTogglingTheRelayDuringAFill(t *testing.T) {
	h := newHoldRig(t, nil)
	var group sync.WaitGroup
	done := make(chan struct{})
	group.Add(1)
	go func() {
		defer group.Done()
		for {
			select {
			case <-done:
				return
			default:
				h.relay.Catalog().Invalidate("widgets", "c1")
				h.relay.Catalog().Build(t.Context())
			}
		}
	}()
	for range 10 {
		h.turn(t, true)
		h.turn(t, false)
	}
	h.turn(t, true)
	close(done)
	group.Wait()
	h.relay.Catalog().Build(t.Context())
	_, entries := h.settled()
	require.NotZero(t, entries)
	h.turn(t, false)
	require.Zero(t, resourceEntryCount(h.relay.Catalog()))
}

// A shutdown ends a read of types that the provider never answers.
func TestShutdownEndsABlockedTypeRead(t *testing.T) {
	h := newHoldRig(t, func(_ *Options, service *holdService) { service.blocked = make(chan struct{}) })
	h.turn(t, true)
	select {
	case <-h.service.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("no type was read")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- h.relay.ServiceShutdown() }()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the shutdown waits for the read")
	}
	require.Zero(t, resourceEntryCount(h.relay.Catalog()))
}

// A generation that changed resource entries alone is projected to no MCP tool; a change of a host family is, also while a
// read of the source is held.
func TestOnlyAChangedSourceOrFamilyIsProjected(t *testing.T) {
	family := &fakeFamily{}
	var projections atomic.Int32
	h := newHoldRig(t, func(options *Options, _ *holdService) {
		options.HostTools = []toolcatalog.HostTools{family}
		// Each projection asks for the refused ids once.
		options.RefusedPluginIDs = func() ([]string, error) {
			projections.Add(1)
			return nil, nil
		}
	})
	before := projections.Load()
	require.Positive(t, before)

	release := h.relay.Catalog().HoldResources()
	_, entries := h.settled()
	require.NotZero(t, entries)
	release()
	h.relay.Catalog().Wait()
	require.Equal(t, before, projections.Load(), "resource entries alone")

	gate := make(chan struct{})
	h.service.listing.Store(&gate)
	offered := func() bool {
		h.relay.mu.Lock()
		defer h.relay.mu.Unlock()
		_, ok := h.relay.hostCalls[fakeEchoName]
		return ok
	}
	require.False(t, offered())
	family.offer(true)
	require.True(t, offered(), "the family's change is published before the slow read ends")
	require.Greater(t, projections.Load(), before)
	close(gate)
	h.relay.Catalog().Wait()
}
