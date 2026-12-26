package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
