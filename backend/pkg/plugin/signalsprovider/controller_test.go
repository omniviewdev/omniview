package signalsprovider_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	goplugin "github.com/hashicorp/go-plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/signalsprovider"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksignals "github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// backend dispenses what the test gives it under the name of the signals capability, and nothing else.
type backend struct {
	plugintypes.PluginBackend
	dispense func() (any, error)
}

func (b backend) Dispense(name string) (any, error) {
	if name != signalsplugin.PluginID {
		return nil, errors.New("not served")
	}
	return b.dispense()
}

func serving(provider any) backend {
	return backend{dispense: func() (any, error) { return provider, nil }}
}

// closable is a provider that says when the controller closed it, as the client of a plugin's process is closed.
type closable struct {
	*hubtest.Fake
	mu     sync.Mutex
	closes int
}

func (c *closable) Close(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closes++
	return nil
}

func (c *closable) closed() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closes
}

func newClosable() *closable { return &closable{Fake: hubtest.NewFake()} }

func found(t *testing.T, controller *signalsprovider.Controller, id string) sdksignals.Provider {
	t.Helper()
	provider, ok := controller.Provider(id)
	require.True(t, ok, "the plugin %q has a provider", id)
	return provider
}

func TestTheProviderOfARunningPluginIsFoundAndAStoppedOneIsNot(t *testing.T) {
	controller := signalsprovider.NewController(logging.NewNop())
	first, second := newClosable(), newClosable()

	_, ok := controller.Provider("fixture-plugin")
	assert.False(t, ok, "nothing has started")

	require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, serving(first)))
	require.NoError(t, controller.OnPluginStart("other-plugin", config.PluginMeta{}, serving(second)))
	assert.Same(t, first, found(t, controller, "fixture-plugin"))
	assert.Same(t, second, found(t, controller, "other-plugin"))
	assert.True(t, controller.HasPlugin("fixture-plugin"))
	ids, err := controller.ListPlugins()
	require.NoError(t, err)
	assert.Equal(t, []string{"fixture-plugin", "other-plugin"}, ids)

	require.NoError(t, controller.OnPluginStop("fixture-plugin", config.PluginMeta{}))
	_, ok = controller.Provider("fixture-plugin")
	assert.False(t, ok, "a stopped plugin has no provider")
	assert.False(t, controller.HasPlugin("fixture-plugin"))
	assert.Equal(t, 1, first.closed())
	assert.Same(t, second, found(t, controller, "other-plugin"), "the other plugin is untouched")

	// The manager shuts down every plugin with every controller, whether or not the plugin had the capability.
	require.NoError(t, controller.OnPluginShutdown("fixture-plugin", config.PluginMeta{}))
	require.NoError(t, controller.OnPluginShutdown("never-started", config.PluginMeta{}))
	require.NoError(t, controller.OnPluginShutdown("other-plugin", config.PluginMeta{}))
	_, ok = controller.Provider("other-plugin")
	assert.False(t, ok)
	assert.Equal(t, 1, first.closed(), "a provider is closed once")
	assert.Equal(t, 1, second.closed())
}

// The hub asks for providers from many goroutines while plugins start and stop: -race is what this test is for.
func TestProvidersAreReadWhilePluginsStartAndStop(t *testing.T) {
	controller := signalsprovider.NewController(logging.NewNop())
	provider := newClosable()
	done := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				if got, ok := controller.Provider("fixture-plugin"); ok {
					assert.Same(t, provider, got)
				}
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	for range 100 {
		require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, serving(provider)))
		require.NoError(t, controller.OnPluginStop("fixture-plugin", config.PluginMeta{}))
	}
	close(done)
	readers.Wait()
	_, ok := controller.Provider("fixture-plugin")
	assert.False(t, ok)
	assert.Equal(t, 100, provider.closed())
}

// heldClose is a provider whose close does not return until the test releases it.
type heldClose struct {
	*closable
	closing chan struct{}
	release chan struct{}
}

func (h *heldClose) Close(ctx context.Context) error {
	err := h.closable.Close(ctx)
	h.closing <- struct{}{}
	<-h.release
	return err
}

// The close of a provider waits for its streams. While it waits, the hub's goroutines are answered that the plugin has no
// provider, and a second stop closes nothing.
func TestAProviderIsGoneBeforeItsCloseReturns(t *testing.T) {
	controller := signalsprovider.NewController(logging.NewNop())
	provider := &heldClose{closable: newClosable(), closing: make(chan struct{}, 2), release: make(chan struct{})}
	require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, serving(provider)))
	stopped := make(chan error)
	go func() { stopped <- controller.OnPluginStop("fixture-plugin", config.PluginMeta{}) }()
	<-provider.closing

	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			_, ok := controller.Provider("fixture-plugin")
			assert.False(t, ok, "a provider that is closing is not handed out")
		})
	}
	readers.Wait()
	require.NoError(t, controller.OnPluginStop("fixture-plugin", config.PluginMeta{}))

	close(provider.release)
	require.NoError(t, <-stopped)
	assert.Equal(t, 1, provider.closed())
}

func TestAPluginStartedAgainIsServedByItsNewProvider(t *testing.T) {
	controller := signalsprovider.NewController(logging.NewNop())
	first, second := newClosable(), newClosable()

	require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, serving(first)))
	require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, serving(second)))

	assert.Same(t, second, found(t, controller, "fixture-plugin"))
	assert.Equal(t, 1, first.closed())
	assert.Equal(t, 0, second.closed())
}

func TestABackendThatServesNoSignalsProviderFailsTheStart(t *testing.T) {
	for name, dispense := range map[string]func() (any, error){
		"the dispense fails":      func() (any, error) { return nil, errors.New("no such capability") },
		"it is another kind":      func() (any, error) { return "a value of another kind", nil },
		"there is nothing at all": func() (any, error) { return nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			controller := signalsprovider.NewController(logging.NewNop())
			previous := newClosable()
			require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, serving(previous)))

			require.Error(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, backend{dispense: dispense}))

			_, ok := controller.Provider("fixture-plugin")
			assert.False(t, ok, "neither the failed start nor the process before it is served")
			assert.Equal(t, 1, previous.closed())
		})
	}
}

// served is a provider as a plugin process serves it, with a live half: it says when the plugin ended the session.
type served struct {
	*hubtest.Fake
	ended chan struct{}
}

func (s *served) Open(context.Context, sdksignals.OpenRequest, sdksignals.Sink) (sdksignals.Session, error) {
	return &session{ended: s.ended}, nil
}

type session struct {
	sdksignals.Session
	ended chan struct{}
	once  sync.Once
}

func (s *session) Close(context.Context) error {
	s.once.Do(func() { close(s.ended) })
	return nil
}

// sink keeps the reports that the host's side of a session is given.
type sink struct {
	mu      sync.Mutex
	reports []sdksignals.SessionEvent
}

func (*sink) Next() sdksignals.Stream                      { return sdksignals.Stream{} }
func (*sink) Send(context.Context, sdksignals.Frame) error { return nil }
func (s *sink) Report(_ context.Context, event sdksignals.SessionEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports = append(s.reports, event)
	return nil
}

func (s *sink) got() []sdksignals.SessionEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reports
}

// process is the backend of a plugin's process over gRPC: the SDK's server of the provider, and the SDK's client of it
// as go-plugin dispenses it to the host.
func process(t *testing.T, provider sdksignals.Provider) backend {
	t.Helper()
	client, server := goplugin.TestPluginGRPCConn(t, false, map[string]goplugin.Plugin{
		signalsplugin.PluginID: &signalsplugin.Plugin{Impl: provider},
	})
	t.Cleanup(func() {
		// The server first: closing the client asks the server to stop from a call, which go-plugin does not guard
		// against a second stop.
		server.Stop()
		_ = client.Close()
	})
	return backend{dispense: func() (any, error) { return client.Dispense(signalsplugin.PluginID) }}
}

func TestStoppingAPluginEndsItsStreams(t *testing.T) {
	provider := &served{Fake: hubtest.NewFake(), ended: make(chan struct{})}
	controller := signalsprovider.NewController(logging.NewNop())
	require.NoError(t, controller.OnPluginStart("fixture-plugin", config.PluginMeta{}, process(t, provider)))

	streamer, ok := found(t, controller, "fixture-plugin").(sdksignals.Streamer)
	require.True(t, ok)
	reports := &sink{}
	_, err := streamer.Open(t.Context(), sdksignals.OpenRequest{
		Connection: "c1",
		Origin:     hubtest.Subject(hubtest.Alpha, "c1", "widget", "a"),
		Signals:    []string{"logs"},
		Selection:  sdksignals.DefaultSelection(),
		Follow:     true,
	}, reports)
	require.NoError(t, err)

	require.NoError(t, controller.OnPluginStop("fixture-plugin", config.PluginMeta{}))

	// The stop has joined the client's goroutines, so the host's side has its end already.
	got := reports.got()
	require.Len(t, got, 1)
	assert.Equal(t, sdksignals.SessionEnded, got[0].Kind)
	assert.Equal(t, sdksignals.EndConnectionLost, got[0].Cause)
	<-provider.ended // The plugin's session is closed too: the test hangs here when it is not.
}

// The hub reaches a plugin's process through the controller, and reads it for a caller that the access rules let read it
// and for no other.
func TestTheHubReadsAPluginThroughTheController(t *testing.T) {
	source := hubtest.Source(hubtest.Alpha)
	fake := hubtest.NewFake()
	fake.SetCatalog(sdksignals.Catalog{Descriptors: []sdksignals.Descriptor{{
		ID: "cpu", Kind: sdksignals.KindSeries, Unit: unit.None, Source: source,
		Applies: sdksignals.Applies{Targets: []sdksignals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
	}}})
	fake.OnQuery(func(_ context.Context, request sdksignals.QueryRequest) (sdksignals.QueryResponse, error) {
		frame := hubtest.NumericFrame(source, "cpu", request.Subjects, []float64{42}, request.Window.Current.At)
		return sdksignals.QueryResponse{Frames: []sdksignals.Frame{frame}}, nil
	})
	controller := signalsprovider.NewController(logging.NewNop())
	require.NoError(t, controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, process(t, fake)))

	open := []access.Key{{Plugin: hubtest.Alpha, Connection: "c1"}}
	hub, err := signals.New(signals.Config{Providers: controller, Policy: hubtest.Policy(open)})
	require.NoError(t, err)
	t.Cleanup(hub.Close)

	query := signals.QueryRequest{
		Subjects: []sdksignals.QuerySubject{hubtest.Subject(hubtest.Alpha, "c1", "widget", "a")},
		Signals:  []string{"cpu"},
		Window:   sdksignals.ReadWindow{Current: &sdksignals.CurrentRead{At: 1_000_000}},
	}
	answer, err := hub.Query(t.Context(), invocation.NewScope(invocation.KindHost).Principal(), query)
	require.NoError(t, err)
	require.Len(t, answer.Frames, 1)
	require.Empty(t, answer.NoData)
	require.Len(t, fake.Queries(), 1)

	_, err = hub.Query(t.Context(), invocation.ForPlugin(hubtest.Beta).Principal(), query)
	require.ErrorIs(t, err, signals.NewError(signals.ClassDenied))
	assert.Len(t, fake.Queries(), 1, "a caller that may not read the connection reaches no provider")

	require.NoError(t, controller.OnPluginStop(hubtest.Alpha, config.PluginMeta{}))
	hub.Retire(hubtest.Alpha, "")
	_, err = hub.Query(t.Context(), invocation.NewScope(invocation.KindHost).Principal(), query)
	require.ErrorIs(t, err, signals.NewError(signals.ClassUnavailable), "a stopped plugin has no provider to read")
	assert.Len(t, fake.Queries(), 1)
}
