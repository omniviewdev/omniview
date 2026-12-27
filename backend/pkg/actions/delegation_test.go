package actions

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	borrowConsumer = "p1"
	borrowOwner    = "owner-plugin"
	borrowedRoute1 = "owner-connection"
	// borrowTokenText is what a token holds in these tests. No log line, span or error text may hold it.
	borrowTokenText = "TOKEN-BYTES-0123456789-abcdefghijklmn"
)

// borrowProvider is a plugin that declares connection and plugin actions. It records what each dispatch received.
type borrowProvider struct {
	*pipelineGuardProvider
	mu       sync.Mutex
	requests []resourcev2.ActionRequest
	block    chan struct{} // when set, an action waits for the call's context to end
	hold     chan struct{} // when set with block, an action waits for it to close instead, whatever its context says
	panics   bool          // when set, an action panics after it ran
	returned atomic.Bool   // set as the provider's call returns
}

// Features states prepared dispatch, as the SDK's client does of a plugin that negotiated it. A delegated action runs only so.
func (p *borrowProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions}}, nil
}

func (p *borrowProvider) ActionPrepared(ctx context.Context, in resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, in)
}

// unpreparedBorrow is the same plugin as one that never negotiated prepared dispatch: only the ordinary Action is there.
type unpreparedBorrow struct{ p *borrowProvider }

func (u unpreparedBorrow) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	return u.p.GetActions(ctx, route, typ)
}

func (u unpreparedBorrow) Action(ctx context.Context, in resourcev2.ActionRequest) (resourcev2.Value, error) {
	return u.p.Action(ctx, in)
}

func (p *borrowProvider) Action(ctx context.Context, in resourcev2.ActionRequest) (resourcev2.Value, error) {
	defer p.returned.Store(true)
	if p.panics {
		defer func() { panic("the plugin panicked") }()
	}
	p.mu.Lock()
	in.DelegationToken = append(resourcev2.DelegationToken(nil), in.DelegationToken...)
	p.requests = append(p.requests, in)
	p.mu.Unlock()
	if p.block != nil {
		p.block <- struct{}{}
		if p.hold != nil {
			<-p.hold
		} else {
			<-ctx.Done()
		}
		p.dispatches.Add(1)
		return resourcev2.Value{}, ctx.Err()
	}
	return p.pipelineGuardProvider.Action(ctx, in)
}

func (p *borrowProvider) received() []resourcev2.ActionRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]resourcev2.ActionRequest(nil), p.requests...)
}

// borrowHost has no catalog for a borrowed route, as the plugin has none: a read of one would be a catalog load.
type borrowHost struct {
	diagnosticHost
	mu       sync.Mutex
	logs     []string
	admitted []invocation.Target // the targets of the runs admitted, by operation resource.Action
}

func (h *borrowHost) Admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	if operation == "resource.Action" {
		h.mu.Lock()
		h.admitted = append(h.admitted, target)
		h.mu.Unlock()
	}
	return h.diagnosticHost.Admit(ctx, operation, target)
}

func (h *borrowHost) Acquire(ctx context.Context, plugin string, _ resourcev2.AccessRoute) (Source, func(), error) {
	if plugin != borrowConsumer {
		return Source{}, nil, resourcev2.NewError("NOT_FOUND", "Diagnostic source is not available.")
	}
	source := h.source
	source.Context = ctx
	return source, func() {}, nil
}

func (h *borrowHost) Log(_ context.Context, level logging.Level, message string, fields ...logging.Field) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, fmt.Sprint(level, message, fields))
}

// countingDelegator mints a token for each begin, and counts begin and release.
type countingDelegator struct {
	begins, releases atomic.Int32
	err              error
	onBegin          func(consumer string, d sdkaction.Descriptor, connection string)
	onRelease        func()
}

func (c *countingDelegator) begin(_ context.Context, consumer string, d sdkaction.Descriptor, connection string) ([]byte, func(), error) {
	c.begins.Add(1)
	if c.onBegin != nil {
		c.onBegin(consumer, d, connection)
	}
	if c.err != nil {
		return nil, nil, c.err
	}
	return []byte(borrowTokenText), func() {
		c.releases.Add(1)
		if c.onRelease != nil {
			c.onRelease()
		}
	}, nil
}

// grantProbe is a span processor that looks, as each dispatch span ends, whether a grant is still live.
type grantProbe struct {
	live           func() bool
	ended, sawLive atomic.Bool
}

func (*grantProbe) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (p *grantProbe) OnEnd(span sdktrace.ReadOnlySpan) {
	if span.Name() == actionDispatchSpan {
		p.ended.Store(true)
		if p.live() {
			p.sawLive.Store(true)
		}
	}
}
func (*grantProbe) Shutdown(context.Context) error   { return nil }
func (*grantProbe) ForceFlush(context.Context) error { return nil }

// The grant is retired directly around the plugin's call: the dispatch span ends after it, so nothing that a span processor runs
// synchronously can see a live grant once the plugin returned.
func TestTheDispatchSpanEndsAfterTheGrantIsRetired(t *testing.T) {
	r := newBorrowRig(t)
	probe := &grantProbe{live: func() bool { return r.delegator.begins.Load() > r.delegator.releases.Load() }}
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(probe))
	r.hub.tracer = provider.Tracer("test")
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	require.NoError(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
	require.True(t, probe.ended.Load())
	require.False(t, probe.sawLive.Load(), "a span processor ran with the grant live after the plugin returned")
}

// Shutdown fences the last step of a grant. A grant that the delegator answers after shutdown began is retired and never sent; one
// that was sent is retired by shutdown itself, while the plugin still holds the call.
func TestShutdownFencesThePublicationOfAGrant(t *testing.T) {
	t.Run("answered after shutdown began", func(t *testing.T) {
		r := newBorrowRig(t)
		r.delegator.onBegin = func(string, sdkaction.Descriptor, string) { r.hub.revokeConsent() }
		require.Error(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
		require.Empty(t, r.provider.received(), "a grant answered after shutdown began was sent")
		require.EqualValues(t, 1, r.delegator.releases.Load())
	})
	t.Run("sent before shutdown", func(t *testing.T) {
		r := newBorrowRig(t)
		r.provider.block, r.provider.hold = make(chan struct{}), make(chan struct{})
		released := make(chan struct{})
		var once sync.Once
		r.delegator.onRelease = func() { once.Do(func() { close(released) }) }
		descriptor := r.descriptor(t, "borrow")
		done := make(chan error, 1)
		go func() {
			request := r.request("borrow", borrowedRoute1)
			request.ExpectedDescriptor = descriptor
			_, err := DispatchMCPConnectionAction(agentCaller(t), r.hub, borrowConsumer, request)
			done <- err
		}()
		<-r.provider.block
		go func() { _ = r.hub.ShutdownActions(t.Context()) }()
		<-released // shutdown retired the grant; the plugin has not returned
		require.False(t, r.provider.returned.Load())
		close(r.provider.hold)
		require.Error(t, <-done)
		require.EqualValues(t, 1, r.delegator.releases.Load(), "the grant is retired once")
	})
}

type borrowRig struct {
	hub       *Hub
	provider  *borrowProvider
	host      *borrowHost
	fixture   *registryFixture
	delegator *countingDelegator
	spans     *tracetest.SpanRecorder
}

func borrowDescriptor(id string, scope sdkaction.Scope, agent *bool, owner string) sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: id, Label: "Label " + id, Scope: scope, Effect: sdkaction.EffectRead, ConnectionOwner: owner,
		ParamsSchema: &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"name": {Type: "string"}}, Required: []string{"name"}},
		Presentation: &sdkaction.Presentation{Agent: agent},
	}
}

func newBorrowRig(t *testing.T) *borrowRig { return newBorrowRigWith(t, true) }

func newBorrowRigWith(t *testing.T, prepared bool) *borrowRig {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	declared := []sdkaction.Descriptor{
		borrowDescriptor("inspect", sdkaction.ScopeConnection, new(true), ""),
		borrowDescriptor("quiet", sdkaction.ScopeConnection, nil, ""),
		borrowDescriptor("hidden", sdkaction.ScopeConnection, new(false), ""),
		borrowDescriptor("borrow", sdkaction.ScopeConnection, new(true), borrowOwner),
		borrowDescriptor("borrow-quiet", sdkaction.ScopeConnection, nil, borrowOwner),
		borrowDescriptor("borrow-write", sdkaction.ScopeConnection, nil, borrowOwner),
		borrowDescriptor("tidy", sdkaction.ScopePlugin, new(true), ""),
		borrowDescriptor("tidy-quiet", sdkaction.ScopePlugin, nil, ""),
	}
	declared[5].Effect = sdkaction.EffectWrite
	fixture.p.list = func(_ context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		out := []sdkaction.Descriptor{}
		for _, d := range declared {
			if route.Connection == "" && typ == "" && d.Scope == sdkaction.ScopePlugin ||
				route.Connection != "" && typ == "" && d.Scope == sdkaction.ScopeConnection {
				out = append(out, d.Clone())
			}
		}
		return out, nil
	}
	provider := &borrowProvider{pipelineGuardProvider: &pipelineGuardProvider{registryTestProvider: &fixture.p}}
	source := fixture.source(t.Context())
	source.Provider = provider
	if !prepared {
		source.Provider = unpreparedBorrow{p: provider}
	}
	host := &borrowHost{diagnosticHost: diagnosticHost{boundary: invocation.NewBoundary(allowEverything()), source: source}}
	hub := New(host, nil)
	t.Cleanup(hub.Runs().StopAll)
	delegator := &countingDelegator{}
	hub.SetDelegator(delegator.begin)
	return &borrowRig{hub: hub, provider: provider, host: host, fixture: fixture, delegator: delegator, spans: captureActionSpans(t, hub)}
}

func agentCaller(t *testing.T) context.Context {
	return invocation.ForAgent("session-1").Context(t.Context())
}

func (r *borrowRig) request(id, connection string) resourcev2.ActionRequest {
	return resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: connection}, Action: id,
		Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: "example"}}},
	}
}

// descriptor is the declared descriptor of id, as a caller that names it would hold it.
func (r *borrowRig) descriptor(t *testing.T, id string) *sdkaction.Descriptor {
	t.Helper()
	for _, route := range []resourcev2.AccessRoute{{Connection: borrowedRoute1}, {}} {
		list, _, err := r.hub.listBorrowing(invocation.HostContext(t.Context()), borrowConsumer, route)
		require.NoError(t, err)
		for i := range list {
			if list[i].ID == id {
				return &list[i]
			}
		}
	}
	t.Fatalf("no action %s", id)
	return nil
}

// dispatch is the agent's call, as the relay makes it.
func (r *borrowRig) dispatch(ctx context.Context, t *testing.T, id, connection string) error {
	t.Helper()
	request := r.request(id, connection)
	request.ExpectedDescriptor = r.descriptor(t, id)
	_, err := DispatchMCPConnectionAction(ctx, r.hub, borrowConsumer, request)
	return err
}

func TestAnAgentRunsOnlyTheConnectionAndPluginActionsThatOptedIn(t *testing.T) {
	for _, tc := range []struct {
		id, connection string
		runs           bool
	}{
		{"inspect", "conn-1", true},
		{"tidy", "", true},
		{"quiet", "conn-1", false},
		{"hidden", "conn-1", false},
		{"tidy-quiet", "", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r := newBorrowRig(t)
			request := r.request(tc.id, tc.connection)
			request.ExpectedDescriptor = r.descriptor(t, tc.id)
			_, err := r.hub.Action(agentCaller(t), borrowConsumer, request)
			if tc.runs {
				require.NoError(t, err)
				require.EqualValues(t, 1, r.provider.dispatches.Load())
				require.Zero(t, r.delegator.begins.Load(), "an action that borrows nothing has no grant")
				return
			}
			require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
			require.Zero(t, r.provider.dispatches.Load())
		})
	}
}

func TestTheOptInIsReadFromTheCachedDescriptorNotFromTheRequest(t *testing.T) {
	r := newBorrowRig(t)
	claim := r.descriptor(t, "quiet").Clone()
	claim.Presentation = &sdkaction.Presentation{Agent: new(true)}
	request := r.request("quiet", "conn-1")
	request.ExpectedDescriptor = &claim
	for _, run := range []func() error{
		func() error { _, err := r.hub.Action(agentCaller(t), borrowConsumer, request); return err },
		func() error {
			_, err := DispatchMCPConnectionAction(agentCaller(t), r.hub, borrowConsumer, request)
			return err
		},
	} {
		require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(run()))
	}
	require.Zero(t, r.provider.dispatches.Load())
}

func TestOtherCallersOfConnectionActionsKeepTheirRules(t *testing.T) {
	windows := newTestWindows(t)
	window := windows.caller(1)
	for _, tc := range []struct {
		name   string
		caller context.Context
		code   string
	}{
		{"host", invocation.HostContext(t.Context()), ""},
		{"window", window, ""},
		{"plugin", invocation.ForPlugin(borrowConsumer).Context(t.Context()), "UNSUPPORTED"},
		{"plugin page", windows.pluginUI(1), "UNSUPPORTED"},
		{"automation", automationScope(borrowConsumer, "conn-1").Context(t.Context()), "UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBorrowRig(t)
			for _, id := range []string{"quiet", "inspect"} {
				request := r.request(id, "conn-1")
				request.ExpectedDescriptor = r.descriptor(t, id)
				_, err := r.hub.Action(tc.caller, borrowConsumer, request)
				if tc.code == "" {
					require.NoError(t, err, id)
				} else {
					require.Equal(t, tc.code, resourcev2.ErrorCode(err), id)
				}
			}
			require.Zero(t, r.delegator.begins.Load())
		})
	}
}

func TestAnActionThatBorrowsAConnectionRunsWithAGrantForOneCall(t *testing.T) {
	r := newBorrowRig(t)
	var begun []string
	r.delegator.onBegin = func(consumer string, d sdkaction.Descriptor, connection string) {
		begun = append(begun, consumer+"/"+d.ID+"/"+d.ConnectionOwner+"/"+connection)
		require.EqualValues(t, len(begun)-1, r.delegator.releases.Load(), "the grant of an earlier call ended before the next began")
	}
	require.NoError(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
	require.Equal(t, []string{borrowConsumer + "/borrow/" + borrowOwner + "/" + borrowedRoute1}, begun)
	// The relay binds the agent's call to exactly this target and operation, and its authority admits nothing else.
	require.Equal(t, []invocation.Target{{Provider: borrowConsumer, Connection: borrowedRoute1, Action: "borrow"}}, r.host.admitted)
	require.EqualValues(t, 1, r.delegator.begins.Load())
	require.EqualValues(t, 1, r.delegator.releases.Load(), "the grant ends with the call")
	require.EqualValues(t, 1, r.provider.dispatches.Load())
	got := r.provider.received()
	require.Len(t, got, 1)
	require.Equal(t, resourcev2.DelegationToken(borrowTokenText), got[0].DelegationToken, "the SDK server binds the token and clears it before the handler")
	require.Equal(t, borrowedRoute1, got[0].Route.Connection)
	require.Equal(t, "borrow", got[0].ExpectedDescriptor.ID)
	require.EqualValues(t, 0, r.fixture.loads.Load(), "a borrowed route has no catalog of the plugin to read")
	// A second call mints a new grant: nothing of the first is kept.
	require.NoError(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
	require.EqualValues(t, 2, r.delegator.begins.Load())
	require.EqualValues(t, 2, r.delegator.releases.Load())
}

func TestTheGrantEndsOnErrorAndOnCancellation(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		r := newBorrowRig(t)
		r.provider.replyErr = resourcev2.NewError("FORBIDDEN", "refused by the plugin")
		require.Error(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
		require.EqualValues(t, 1, r.delegator.begins.Load())
		require.EqualValues(t, 1, r.delegator.releases.Load())
	})
	t.Run("cancel", func(t *testing.T) {
		r := newBorrowRig(t)
		r.provider.block = make(chan struct{})
		ctx, cancel := context.WithCancel(agentCaller(t))
		done := make(chan error, 1)
		descriptor := r.descriptor(t, "borrow")
		go func() {
			request := r.request("borrow", borrowedRoute1)
			request.ExpectedDescriptor = descriptor
			_, err := DispatchMCPConnectionAction(ctx, r.hub, borrowConsumer, request)
			done <- err
		}()
		<-r.provider.block // the plugin holds the call, so the grant is live
		require.Zero(t, r.delegator.releases.Load())
		cancel()
		require.Error(t, <-done)
		require.EqualValues(t, 1, r.delegator.begins.Load())
		require.EqualValues(t, 1, r.delegator.releases.Load())
	})
}

// The grant is minted at the provider call and retired as it returns, never held through the reply's validation, the registry's
// verification of the source or the terminal record. A panic of the plugin retires it too.
func TestTheGrantEndsWhenTheProviderReturns(t *testing.T) {
	t.Run("not held through verification", func(t *testing.T) {
		r := newBorrowRig(t)
		var heldAfterReturn atomic.Bool
		r.host.source.Current = func(context.Context) error {
			if r.provider.returned.Load() && r.delegator.begins.Load() > r.delegator.releases.Load() {
				heldAfterReturn.Store(true)
			}
			return nil
		}
		require.NoError(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
		require.True(t, r.provider.returned.Load())
		require.False(t, heldAfterReturn.Load(), "the grant lived on after the provider returned")
	})
	t.Run("panic", func(t *testing.T) {
		r := newBorrowRig(t)
		r.provider.panics = true
		descriptor := r.descriptor(t, "borrow")
		request := r.request("borrow", borrowedRoute1)
		request.ExpectedDescriptor = descriptor
		require.Panics(t, func() { _, _ = DispatchMCPConnectionAction(agentCaller(t), r.hub, borrowConsumer, request) })
		require.EqualValues(t, 1, r.delegator.begins.Load())
		require.EqualValues(t, 1, r.delegator.releases.Load(), "a panic of the plugin must retire the grant")
	})
}

// A delegated action runs only by negotiated prepared dispatch: nothing is minted for a plugin that would be sent the ordinary
// Action, which the SDK refuses.
func TestNoGrantIsMintedWithoutPreparedDispatch(t *testing.T) {
	r := newBorrowRigWith(t, false)
	// No list offers the action (see TestAnOwnerActionOfAPluginWithoutPreparedDispatchIsNotOffered); a caller that names it as
	// declared is still refused before anything is minted.
	request := r.request("borrow", borrowedRoute1)
	declared := borrowDescriptor("borrow", sdkaction.ScopeConnection, new(true), borrowOwner)
	request.ExpectedDescriptor = &declared
	_, err := DispatchMCPConnectionAction(agentCaller(t), r.hub, borrowConsumer, request)
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
	require.Zero(t, r.delegator.begins.Load(), "a grant was minted for a call that could not carry it")
	require.Zero(t, r.provider.dispatches.Load())
}

// A grant stays in the set that shutdown retires until its release has run: a shutdown that begins while a release runs cannot
// miss a grant that is still live.
func TestAGrantIsLiveForShutdownUntilItsReleaseRan(t *testing.T) {
	var grants liveGrants
	lifetime, stop := context.WithCancel(t.Context())
	defer stop()
	var liveDuringRelease int
	retire, published := grants.publish(lifetime, func() {
		grants.mu.Lock()
		liveDuringRelease = len(grants.live)
		grants.mu.Unlock()
	})
	require.True(t, published)
	retire()
	require.Equal(t, 1, liveDuringRelease, "the grant left the set before its release ran")
	grants.mu.Lock()
	defer grants.mu.Unlock()
	require.Empty(t, grants.live)
}

// A plugin that did not negotiate prepared dispatch cannot run an action, so an agent is offered none of its actions, borrowed or
// not, and nothing is asked for one.
func TestAnOwnerActionOfAPluginWithoutPreparedDispatchIsNotOffered(t *testing.T) {
	r := newBorrowRigWith(t, false)
	list, _, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer, resourcev2.AccessRoute{Connection: borrowedRoute1})
	require.NoError(t, err)
	require.Empty(t, list)
}

// ShutdownActions ends a delegated call that is in flight and no grant is minted once it has begun.
func TestShutdownEndsDelegatedCallsAndFencesMinting(t *testing.T) {
	r := newBorrowRig(t)
	r.provider.block = make(chan struct{})
	done := make(chan error, 1)
	descriptor := r.descriptor(t, "borrow")
	go func() {
		request := r.request("borrow", borrowedRoute1)
		request.ExpectedDescriptor = descriptor
		_, err := DispatchMCPConnectionAction(agentCaller(t), r.hub, borrowConsumer, request)
		done <- err
	}()
	<-r.provider.block // the plugin holds the call
	require.Zero(t, r.delegator.releases.Load())
	shutdown, stop := context.WithCancel(t.Context())
	defer stop()
	go func() { _ = r.hub.ShutdownActions(shutdown) }()
	require.Error(t, <-done, "the call outlived the hub")
	require.EqualValues(t, 1, r.delegator.releases.Load())
	// A call that arrives after shutdown began never gets a grant.
	require.Error(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
	require.EqualValues(t, 1, r.delegator.begins.Load())
}

// The pin of the call carries the plugin's generation: a plugin replaced under the same ids between the pin and the dispatch is
// refused before any grant exists.
func TestAReplacedPluginRefusesTheCallItWasPinnedFor(t *testing.T) {
	r := newBorrowRig(t)
	list, observation, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer, resourcev2.AccessRoute{Connection: borrowedRoute1})
	require.NoError(t, err)
	var pinned *sdkaction.Descriptor
	for i := range list {
		if list[i].ID == "borrow" {
			pinned = &list[i]
		}
	}
	require.NotNil(t, pinned)
	generation, retire := context.WithCancel(context.Background())
	t.Cleanup(retire)
	r.host.mu.Lock()
	r.host.source.Lifetime = generation // the same plugin, a new instance, the same ids and descriptors
	r.host.mu.Unlock()
	request := r.request("borrow", borrowedRoute1)
	request.ExpectedDescriptor = pinned
	ctx := WithActionObservation(agentCaller(t), observation)
	_, err = DispatchMCPConnectionAction(ctx, r.hub, borrowConsumer, request)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.Zero(t, r.delegator.begins.Load())
	require.Zero(t, r.provider.dispatches.Load())
}

func TestAGrantTheHostCannotMintEndsTheCallBeforeThePlugin(t *testing.T) {
	for _, refusal := range []error{
		resourcev2.NewError("OWNER_UNAVAILABLE", "The connection owner is unavailable."),
		resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted."),
		resourcev2.NewError("CONNECTION_NOT_STARTED", "The owner connection is not started."),
	} {
		t.Run(resourcev2.ErrorCode(refusal), func(t *testing.T) {
			r := newBorrowRig(t)
			r.delegator.err = refusal
			err := r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1)
			// The code is the delegator's own: the relay turns it into its closed sentence.
			require.Equal(t, resourcev2.ErrorCode(refusal), resourcev2.ErrorCode(err))
			require.Zero(t, r.provider.dispatches.Load())
			require.Empty(t, r.provider.received())
		})
	}
	t.Run("no delegator", func(t *testing.T) {
		r := newBorrowRig(t)
		r.hub.SetDelegator(nil)
		require.Equal(t, "DELEGATION_NOT_ACTIVE", resourcev2.ErrorCode(r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1)))
		require.Zero(t, r.provider.dispatches.Load())
	})
}

// An action that borrows a connection runs for an agent's opted-in call and for a window's press where the host lends, and only
// on a borrowed route: the other pairings of descriptor, route and caller are refused before any grant exists.
func TestNoOtherCallerAndNoOtherPairingBorrowsAConnection(t *testing.T) {
	windows := newTestWindows(t)
	window := windows.caller(1)
	for _, tc := range []struct {
		name   string
		caller context.Context
		id     string
		marked bool
	}{
		{"window of a hub that lends nothing", window, "borrow", true},
		{"host, marked", invocation.HostContext(t.Context()), "borrow", true},
		{"automation, marked", automationScope(borrowConsumer, borrowedRoute1).Context(t.Context()), "borrow", true},
		{"plugin, marked", invocation.ForPlugin(borrowConsumer).Context(t.Context()), "borrow", true},
		{"plugin page, marked", windows.pluginUI(1), "borrow", true},
		{"agent, not marked", agentCaller(t), "borrow", false},
		{"agent, marked, no owner", agentCaller(t), "inspect", true},
		{"agent, marked, not opted in", agentCaller(t), "borrow-quiet", true},
		{"window, not marked", window, "borrow", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBorrowRig(t)
			request := r.request(tc.id, borrowedRoute1)
			request.ExpectedDescriptor = r.descriptor(t, tc.id)
			ctx := tc.caller
			if tc.marked {
				ctx = WithBorrowedRoute(ctx)
			}
			_, err := r.hub.Action(ctx, borrowConsumer, request)
			require.Error(t, err)
			require.Zero(t, r.delegator.begins.Load(), "no grant for a call that was refused")
			require.Zero(t, r.provider.dispatches.Load())
		})
	}
}

func TestACallerCannotBringAGrant(t *testing.T) {
	r := newBorrowRig(t)
	request := r.request("borrow", borrowedRoute1)
	request.ExpectedDescriptor = r.descriptor(t, "borrow")
	request.DelegationToken = []byte(borrowTokenText)
	for _, ctx := range []context.Context{WithBorrowedRoute(agentCaller(t)), invocation.HostContext(t.Context()), newTestWindows(t).caller(1)} {
		_, err := r.hub.Action(ctx, borrowConsumer, request)
		require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	}
	require.Zero(t, r.provider.dispatches.Load())
	require.Zero(t, r.delegator.begins.Load())
}

// A window, the host and an automation list what they can run: the actions that borrow a connection are in the list of
// the lane that delegates and in no other.
func TestOnlyTheAgentLaneListsAnActionThatBorrowsAConnection(t *testing.T) {
	r := newBorrowRig(t)
	ids := func(list []sdkaction.Descriptor) []string {
		out := []string{}
		for _, d := range list {
			out = append(out, d.ID)
		}
		return out
	}
	window := newTestWindows(t).caller(1)
	for _, ctx := range []context.Context{window, invocation.HostContext(t.Context())} {
		list, err := r.hub.GetActions(ctx, borrowConsumer, resourcev2.AccessRoute{Connection: "conn-1"}, "")
		require.NoError(t, err)
		require.Equal(t, []string{"inspect", "quiet", "hidden"}, ids(list))
	}
	eligible, _, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer, resourcev2.AccessRoute{Connection: borrowedRoute1})
	require.NoError(t, err)
	require.Equal(t, []string{"inspect", "borrow"}, ids(eligible))
	plugin, _, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer, resourcev2.AccessRoute{})
	require.NoError(t, err)
	require.Equal(t, []string{"tidy"}, ids(plugin))
}

func TestAnOwnerNextToTheProviderArmIsRefusedWithItsCatalog(t *testing.T) {
	r := newBorrowRig(t)
	declared := borrowDescriptor("both", sdkaction.ScopeConnection, new(true), borrowOwner)
	declared.Availability = &sdkaction.Availability{Reason: "Needs access.", Provider: &sdkaction.ProviderAccess{Operations: []string{"read"}}}
	r.fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		return []sdkaction.Descriptor{declared}, nil
	}
	_, _, err := r.hub.ObserveAgentActions(invocation.HostContext(t.Context()), borrowConsumer, resourcev2.AccessRoute{Connection: borrowedRoute1})
	require.Error(t, err)
}

// The generated protobuf String() and prototext print every byte of the request messages, so the host formats none of
// them. This holds the paths a delegated call takes: no log line, span attribute, event or error text of a delegated dispatch
// carries the token, whether the call ran, failed in the plugin or was refused by the delegator.
func TestADelegatedDispatchLeavesNoTokenInAnyLogSpanOrError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*borrowRig)
	}{
		{"ran", func(*borrowRig) {}},
		{"plugin refused", func(r *borrowRig) { r.provider.replyErr = resourcev2.NewError("FORBIDDEN", "refused by the plugin") }},
		{"delegator refused", func(r *borrowRig) {
			r.delegator.err = resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newBorrowRig(t)
			tc.setup(r)
			err := r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1)
			var text strings.Builder
			fmt.Fprint(&text, err)
			for _, line := range r.host.logs {
				text.WriteString("\n" + line)
			}
			for _, span := range r.spans.Ended() {
				text.WriteString("\n" + fmt.Sprint(span.Name(), span.Attributes(), span.Events(), span.Status()))
			}
			require.NotContains(t, text.String(), borrowTokenText)
			require.NotContains(t, text.String(), "TOKEN-BYTES")
			// The request holds the token while the call runs and prints a fixed text, whatever the verb.
			request := resourcev2.ActionRequest{DelegationToken: []byte(borrowTokenText)}
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%q"} {
				require.NotContains(t, fmt.Sprintf(verb, request), borrowTokenText)
			}
		})
	}
}
