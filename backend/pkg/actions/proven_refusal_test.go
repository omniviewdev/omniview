package actions

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/replylimit"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// sentDelete is the error of a delete that was sent, as the controller gives it: the provider's answer, normalized and marked as of a sent write.
func sentDelete(t *testing.T, answer error) error {
	t.Helper()
	problem := apperror.ForResource(MarkRefused(answer), "request")
	problem.Err = MarkOutcomeUnknown(problem.Err)
	return problem
}

// The mark of an unknown outcome wins, then the proof that nothing was written, then the class. RESOURCE_LIMIT with no proof is unknown.
func TestAWriteIsJudgedByTheMarkThenTheProofThenTheClass(t *testing.T) {
	limited := func() error { return resourcev2.NewError("RESOURCE_LIMIT", "too many requests") }
	for name, c := range map[string]struct {
		err    error
		delete string
		event  sdkaction.EventType
	}{
		"a rate limit with no proof":     {limited(), deleteUncertain, sdkaction.EventUnknown},
		"a proven rate limit":            {resourcev2.WriteRefused(limited()), deleteFailed, sdkaction.EventError},
		"a proven failure of the plugin": {resourcev2.WriteRefused(resourcev2.NewError("INTERNAL", "no")), deleteFailed, sdkaction.EventError},
		"a proof beside an unknown mark": {MarkOutcomeUnknown(resourcev2.WriteRefused(resourcev2.NewError("FORBIDDEN", "no"))), deleteUncertain, sdkaction.EventUnknown},
		"a denial with no proof":         {resourcev2.NewError("FORBIDDEN", "no"), deleteFailed, sdkaction.EventError},
		// A plugin built on an SDK that marks nothing: only a class that names an answer to the request settles the write.
		"a timeout with no mark":        {resourcev2.NewError("TIMEOUT", "no"), deleteUncertain, sdkaction.EventUnknown},
		"a lost cluster with no mark":   {resourcev2.NewError("CONNECTION_ERROR", "no"), deleteUncertain, sdkaction.EventUnknown},
		"an outage with no mark":        {resourcev2.NewError("UNAVAILABLE", "no"), deleteUncertain, sdkaction.EventUnknown},
		"an unclassified failure":       {resourcev2.NewError("PROVIDER_ERROR", "no"), deleteUncertain, sdkaction.EventUnknown},
		"a part done, outside an event": {resourcev2.NewError("PARTIAL_RESULT", "no"), deleteUncertain, sdkaction.EventUnknown},
		"a cancel with no mark":         {resourcev2.NewError("CANCELLED", "no"), deleteUncertain, sdkaction.EventUnknown},
		"a proven outage":               {resourcev2.WriteRefused(resourcev2.NewError("UNAVAILABLE", "no")), deleteFailed, sdkaction.EventError},
	} {
		t.Run(name, func(t *testing.T) {
			outcome, _ := deleteChildOutcome(resourcev2.MutationRequest{}, resourcev2.ResourceReference{}, "request", true, sentDelete(t, c.err))

			require.Equal(t, c.delete, outcome.Status, "a delete")
			require.Equal(t, c.event, nativeActionFailureEvent(c.err, "request", true).Type, "an action")
		})
	}
}

// What is not known of a rate limit still says why.
func TestAnUnsettledRateLimitSaysWhy(t *testing.T) {
	limited := resourcev2.NewError("RESOURCE_LIMIT", "too many requests")

	require.Equal(t, "It is not known whether this was done. The operation exceeds a host resource limit.", nativeActionFailureEvent(limited, "request", true).Error.Detail)

	outcome, _ := deleteChildOutcome(resourcev2.MutationRequest{}, resourcev2.ResourceReference{}, "request", true, sentDelete(t, limited))
	require.Equal(t, "It is not known whether this was deleted. too many requests", outcome.Error.Detail)
}

// A read changes nothing: what the plugin answered is its failure, and only a run that it did not answer is not observed.
func TestAFailedReadIsNotToldAsAWriteOfAnUnknownOutcome(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want sdkaction.EventType
	}{
		"a rate limit":             {resourcev2.NewError("RESOURCE_LIMIT", "too many requests"), sdkaction.EventError},
		"an internal failure":      {resourcev2.NewError("INTERNAL", "no"), sdkaction.EventError},
		"a failure marked unknown": {MarkOutcomeUnknown(resourcev2.NewError("UNAVAILABLE", "no")), sdkaction.EventError},
		"a connection that died":   {context.DeadlineExceeded, sdkaction.EventUnknown},
	} {
		require.Equal(t, c.want, nativeActionFailureEvent(c.err, "request", false).Type, name)
	}
}

// A stream that fails before the plugin is ready answers the call with what its record says.
func TestAStreamThatFailsToOpenSaysWhatItsRecordSays(t *testing.T) {
	for name, c := range map[string]struct {
		effect  sdkaction.Effect
		answer  error
		unknown bool
	}{
		"a rate limit of a write": {sdkaction.EffectWrite, resourcev2.NewError("RESOURCE_LIMIT", "too many requests"), true},
		"a denial of a write":     {sdkaction.EffectWrite, resourcev2.NewError("FORBIDDEN", "no"), false},
		"a rate limit of a read":  {sdkaction.EffectRead, resourcev2.NewError("RESOURCE_LIMIT", "too many requests"), false},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Streaming, fixture.list[0].Effect = true, c.effect
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			usePipelineGuardRecorder(t, hub)
			provider.stream = func(chan<- actionStreamEvent) error { return c.answer }

			_, err := hub.StreamAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture))

			require.Error(t, err)
			require.Equal(t, int32(1), provider.dispatches.Load(), "the plugin was asked: %v", err)
			require.Equal(t, c.unknown, OutcomeUnknown(err), "%v", err)
		})
	}
}

// overTheWire is the client of the host, for a plugin that serves provider.
func overTheWire(t *testing.T, provider resourcev2.Provider) *resourceplugin.Client {
	t.Helper()
	listener := bufconn.Listen(64 << 10)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	resourceplugin.RegisterServer(server, provider)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	connection, err := grpc.NewClient("passthrough:///plugin", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return replylimit.NewClient(connection)
}

// pinnedProvider keeps the descriptor that a run was pinned to.
type pinnedProvider struct {
	*pipelineGuardProvider
	pinned chan *sdkaction.Descriptor
}

func (p *pinnedProvider) StreamAction(_ context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
	p.pinned <- request.ExpectedDescriptor
	out <- actionStreamEvent{Type: sdkaction.EventReady}
	return nil
}

// The client of the SDK says by itself that the host reads the opposite of an action, so the plugin names it, and refuses a run that is pinned to the action without it.
func TestARunIsPinnedToTheOppositeThatItsActionNames(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Streaming, fixture.list[0].Effect, fixture.list[0].ReversedBy = true, sdkaction.EffectWrite, "resume"
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	provider := &pinnedProvider{&pipelineGuardProvider{registryTestProvider: &fixture.p}, make(chan *sdkaction.Descriptor, 1)}
	source := fixture.source(ctx)
	source.Provider = overTheWire(t, provider)
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
	t.Cleanup(hub.Runs().StopAll)
	usePipelineGuardRecorder(t, hub)

	_, err := hub.AdoptStreamAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture), func(ActionSnapshot) {})

	require.NoError(t, err)
	require.Equal(t, "resume", receiveConsentTest(t, provider.pinned).ReversedBy)
}

// A run that streams is judged the same way, and the proof of its error event comes over the wire: this asks a plugin through the client that the host has.
func TestAStreamThatFailsOverTheWireIsJudgedByItsProof(t *testing.T) {
	for name, c := range map[string]struct {
		proof error
		want  sdkaction.EventType
	}{
		"a proven rate limit":        {resourcev2.WriteRefused(errors.New("429")), sdkaction.EventError},
		"a rate limit with no proof": {nil, sdkaction.EventUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Streaming, fixture.list[0].Effect = true, sdkaction.EffectWrite
			ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
			provider := &pipelineGuardProvider{registryTestProvider: &fixture.p}
			provider.stream = func(out chan<- actionStreamEvent) error {
				out <- actionStreamEvent{Type: sdkaction.EventReady}
				out <- actionStreamEvent{Type: sdkaction.EventError, Error: &resourcev2.ResourceOperationError{Code: "RESOURCE_LIMIT", Message: "too many requests", Err: c.proof}}
				return nil
			}
			source := fixture.source(ctx)
			source.Provider = overTheWire(t, provider)
			hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
			t.Cleanup(hub.Runs().StopAll)
			usePipelineGuardRecorder(t, hub)
			ended := make(chan ActionSnapshot, 1)

			_, err := hub.AdoptStreamAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture), func(snapshot ActionSnapshot) {
				if _, terminal := snapshot.Event.Type.Outcome(); terminal {
					ended <- snapshot
				}
			})

			require.NoError(t, err)
			require.Equal(t, c.want, receiveConsentTest(t, ended).Event.Type)
		})
	}
}
