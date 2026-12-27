package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A write that the plugin refused is not marked as of an unknown outcome, which an agent's record would take for one. The mark is for what does not say how the write ended.
func TestASentWriteIsMarkedUnknownOnlyWhereNothingSettlesIt(t *testing.T) {
	for name, c := range map[string]struct {
		answer  error
		unknown bool
	}{
		"a denial":            {resourcev2.NewError("FORBIDDEN", "no"), false},
		"a proven rate limit": {resourcev2.WriteRefused(resourcev2.NewError("RESOURCE_LIMIT", "too many requests")), false},
		"a rate limit":        {resourcev2.NewError("RESOURCE_LIMIT", "too many requests"), true},
		"an outage":           {resourcev2.NewError("UNAVAILABLE", "gone"), true},
		// An edit is judged by the classes that name an answer, as an action is, and a catalog that moved says nothing.
		"a name in use":                {resourcev2.NewError("ALREADY_EXISTS", "taken"), false},
		"a body it cannot use":         {resourcev2.NewError("INVALID_REQUEST", "no"), true},
		"a body it cannot use, proven": {resourcev2.WriteRefused(resourcev2.NewError("INVALID_REQUEST", "no")), false},
		"a change it cannot make":      {resourcev2.NewError("UNSUPPORTED", "no"), true},
		"a catalog that moved":         {resourcev2.NewError("RESET_REQUIRED", "moved"), true},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			provider := finiteTestProvider("native")
			provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, c.answer
			}
			registerMockPlugin(ctrl, "p1", preparedMock{provider})
			get := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1")

			_, err := ctrl.Mutate(testInvocationContext(), "p1", resourcev2.MutationRequest{
				Route: get.Request.Route, Reference: get.Request.Reference, Operation: "update", Input: resourcev2.Value{Kind: "null"},
			})

			require.Equal(t, resourcev2.ErrorCode(c.answer), requireAppError(t, err).Code)
			require.Equal(t, c.unknown, actions.OutcomeUnknown(err), "%v", err)
		})
	}
}

// A save that the plugin refused is a failure in Activity as in the answer of the call.
func TestARefusedSaveIsRecordedAsFailed(t *testing.T) {
	for name, c := range map[string]struct {
		answer error
		state  sdkaction.Outcome
	}{
		"a denial":        {resourcev2.NewError("FORBIDDEN", "no"), sdkaction.OutcomeFailed},
		"a proven outage": {resourcev2.WriteRefused(resourcev2.NewError("UNAVAILABLE", "no login")), sdkaction.OutcomeFailed},
		"an outage":       {resourcev2.NewError("UNAVAILABLE", "gone"), sdkaction.OutcomeUnknown},
		"a rate limit":    {resourcev2.NewError("RESOURCE_LIMIT", "too many requests"), sdkaction.OutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
				var none resourcev2.Record
				return none, c.answer
			}

			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))

			require.Equal(t, c.state == sdkaction.OutcomeUnknown, actions.OutcomeUnknown(err), "%v", err)
			records := f.activity.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(c.state), records[0].Task.State)
		})
	}
}

// A delete takes fewer classes for a refusal than an edit does. One that it takes is a failure in Activity too, which can be asked again.
func TestADeleteByMutateIsRecordedByTheRuleOfDeletes(t *testing.T) {
	for name, c := range map[string]struct {
		code    string
		unknown bool
		state   sdkaction.Outcome
	}{
		"a denial":             {"FORBIDDEN", false, sdkaction.OutcomeFailed},
		"a body it cannot use": {"INVALID_REQUEST", true, sdkaction.OutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			provider := finiteTestProvider("native")
			provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
				return resourcev2.Record{}, resourcev2.NewError(c.code, "no")
			}
			registerMockPlugin(ctrl, "p1", provider)
			activity := allowTestDelete(t, ctrl)

			_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", deleteConsentRequest(t, ctrl))

			require.Equal(t, c.code, requireAppError(t, err).Code)
			require.Equal(t, c.unknown, actions.OutcomeUnknown(err))
			records := activity.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(c.state), records[0].Task.State)
			require.Equal(t, !c.unknown, records[0].Refused)
		})
	}
}

// A person reads of such a write that nobody knows, and not the sentence of the class that the host's own reading of the reply has.
func TestAPersonReadsThatAWriteWithAReplyTheHostCannotAcceptMayHaveBeenDone(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := finiteTestProvider("native")
	writes := 0
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		writes++
		record, err := native(ctx, request)
		record.Reference.Address.ID = "another"
		return record, err
	}
	registerMockPlugin(ctrl, "p1", preparedMock{provider})
	get := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1")

	_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", resourcev2.MutationRequest{
		Route: get.Request.Route, Reference: get.Request.Reference, Operation: "update", Input: resourcev2.Value{Kind: "null"},
	})

	require.Equal(t, 1, writes, "%v", err)
	require.True(t, actions.OutcomeUnknown(err), "%v", err)
	require.Equal(t, "It is not known whether the change was made. The operation could not be completed.", requireAppError(t, err).Detail)
}

// One sentence for every unknown delete of one object: the call and its record say that nobody knows, and why where the provider said it.
func TestAnUnknownDeleteByMutateSaysSoInTheCallAndTheRecord(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := finiteTestProvider("native")
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		return resourcev2.Record{}, resourcev2.NewError("UNAVAILABLE", "The delete reply was lost.")
	}
	registerMockPlugin(ctrl, "p1", provider)
	activity := allowTestDelete(t, ctrl)

	_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", deleteConsentRequest(t, ctrl))

	const says = "It is not known whether this was deleted. The delete reply was lost."
	require.Equal(t, says, requireAppError(t, err).Detail)
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Contains(t, records[0].Presentation.Message+" "+records[0].Presentation.Details, says)
}

// A person who saves reads that nobody knows, beside the plugin's reason, where it stored the edit and answered that it is not valid with no proof; with the
// proof, the reason alone.
func TestAPersonReadsOfAStoredSaveThatItMayHaveBeenDone(t *testing.T) {
	invalid := func() error { return resourcev2.NewError("INVALID_REQUEST", "a word of the plugin") }
	for name, c := range map[string]struct {
		answer error
		detail string
		state  sdkaction.Outcome
	}{
		"no proof":  {invalid(), "It is not known whether the change was made. The plugin answered that the edit is not valid.", sdkaction.OutcomeUnknown},
		"a limit":   {resourcev2.NewError("RESOURCE_LIMIT", "a word of the plugin"), "It is not known whether the change was made. A limit was reached.", sdkaction.OutcomeUnknown},
		"the proof": {resourcev2.WriteRefused(invalid()), unnamedRefusal, sdkaction.OutcomeFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			writes := 0
			f.provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
				writes++
				var none resourcev2.Record
				return none, c.answer
			}

			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))

			require.Equal(t, 1, writes)
			problem := requireAppError(t, err)
			require.Equal(t, c.detail, problem.Detail)
			require.Equal(t, c.state == sdkaction.OutcomeUnknown, actions.OutcomeUnknown(err))
			records := f.activity.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(c.state), records[0].Task.State)
		})
	}
}
