package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What may have been done is not told with the sentence of its class, which would say that it was refused.
func TestADeleteOfAnUncertainOutcomeHasOneSentence(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		says string
	}{
		"a denial that does not say the object stayed": {
			err:  MarkOutcomeUnknown(resourcev2.NewError("FORBIDDEN", "pods is forbidden")),
			says: "It is not known whether this was deleted.",
		},
		"a connection that was lost": {err: resourcev2.NewError("UNAVAILABLE", "gone"), says: "It is not known whether this was deleted."},
		"a stop":                     {err: context.Canceled, says: "Stopped. It may have been done."},
	} {
		t.Run(name, func(t *testing.T) {
			outcome, snapshot := deleteChildOutcome(resourcev2.MutationRequest{}, resourcev2.ResourceReference{}, "request", true, c.err)

			require.Equal(t, deleteUncertain, outcome.Status)
			require.Equal(t, sdkaction.EventUnknown, snapshot.Event.Type)
			require.Equal(t, c.says, outcome.Error.Detail)
			require.Empty(t, outcome.Error.Suggestions)
		})
	}
}

// Why it is not known is not lost: what the provider answered, with no mark of its own, stands after the sentence.
func TestAnUncertainDeleteKeepsWhyAfterTheSentence(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		says string
	}{
		"a rate limit":       {MarkRefused(resourcev2.NewError("RESOURCE_LIMIT", "too many requests")), "It is not known whether this was deleted. too many requests"},
		"a lost reply":       {MarkRefused(resourcev2.NewError("UNAVAILABLE", "The delete reply was lost.")), "It is not known whether this was deleted. The delete reply was lost."},
		"a marked answer":    {MarkRefused(MarkOutcomeUnknown(resourcev2.NewError("FORBIDDEN", "pods is forbidden"))), "It is not known whether this was deleted."},
		"an end by the Stop": {MarkRefused(resourcev2.NewError("CANCELLED", "The action was cancelled.")), "Stopped. It may have been done."},
	} {
		t.Run(name, func(t *testing.T) {
			outcome, _ := deleteChildOutcome(resourcev2.MutationRequest{}, resourcev2.ResourceReference{}, "request", true, c.err)

			require.Equal(t, deleteUncertain, outcome.Status)
			require.Equal(t, c.says, outcome.Error.Detail)
		})
	}
}

// A person who pressed Stop is told that it stopped, and that the write may have been made.
func TestAStoppedActionOfAnUnknownOutcomeSaysThatItWasStopped(t *testing.T) {
	event := nativeActionFailureEvent(MarkOutcomeUnknown(resourcev2.NewError("CANCELLED", "The action was cancelled.")), "request", true)

	require.Equal(t, sdkaction.EventUnknown, event.Type)
	require.Equal(t, "Stopped. It may have been done.", event.Error.Detail)
}
