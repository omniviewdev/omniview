package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// applySecret stands for a value a stored object can hold. It is never logged, recorded or put in a question's arguments.
const applySecret = "private-apply-credential"

type applyFixture struct {
	ctrl      *controller
	provider  *mockProvider
	activity  *hostactivity.Service
	history   *deleteHistoryProbe
	stored    resourcev2.Record
	mutations []resourcev2.MutationRequest
	asked     []access.Confirmation
	approve   bool
}

func newApplyFixture(t *testing.T) *applyFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	f := &applyFixture{ctrl: ctrl, provider: finiteTestProvider("native"), approve: true}
	f.activity = newTestActionRecorder(t, ctrl)
	f.history = observeDeleteHistory(ctrl, f.activity)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		f.asked = append(f.asked, confirmation)
		return f.approve, nil
	})))
	f.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := f.stored
		record.Reference = request.Reference
		return record, nil
	}
	f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
		f.mutations = append(f.mutations, request)
		record := f.stored
		record.Reference = request.Reference
		record.Body = request.Input
		return record, nil
	}
	registerMockPlugin(ctrl, "p1", f.provider)
	address := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1").Request.Reference.Address
	f.stored = canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID)
	f.stored.SourceRevision = new("r1")
	f.stored.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name":     {Kind: "string", String: "pod-1"},
		"replicas": {Kind: "int64", Int: "1"},
		"token":    {Kind: "string", String: applySecret},
	}}
	return f
}

func (f *applyFixture) request(t *testing.T, revision string) actions.ApplyRequest {
	t.Helper()
	get := admittedGetRequest(t, f.ctrl, "p1", "conn-1", "pods", "pod-1")
	object := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name":     {Kind: "string", String: "pod-1"},
		"replicas": {Kind: "int64", Int: "3"},
		"token":    {Kind: "string", String: applySecret},
	}}
	return actions.ApplyRequest{Route: get.Request.Route, Reference: get.Request.Reference, Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"object": object, "expectedRevision": {Kind: "string", String: revision},
	}}}
}

func applyWindow(t *testing.T) context.Context {
	t.Helper()
	return invocation.NewScope(invocation.KindWindow).Context(t.Context())
}

// The run asks with the change list, writes once with the fence, and leaves one activity operation and one ActionRun under the apply digest.
func TestApplyAsksWithTheChangeListAndWritesOnce(t *testing.T) {
	f := newApplyFixture(t)
	input := f.request(t, "r1")
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", input)
	require.NoError(t, err)

	require.Len(t, f.asked, 1)
	question := f.asked[0]
	require.Equal(t, "exact", question.Stage)
	require.Equal(t, string(sdkaction.EffectWrite), question.Effect)
	require.NotNil(t, question.Context)
	require.True(t, question.Context.Unchecked)
	require.NotNil(t, question.Context.PreviewedAt)
	require.Equal(t, []access.Change{{Path: "/replicas", Op: "replace", Before: "1", After: "3"}}, question.Context.Changes)
	require.Zero(t, question.Context.OmittedChanges)
	require.NotContains(t, question.ArgumentsJSON, applySecret, "the question carries a digest and size of the object, not its body")
	require.Contains(t, question.ArgumentsJSON, `"sha256":"`)

	require.Len(t, f.mutations, 1)
	write := f.mutations[0]
	require.Equal(t, "update", write.Operation)
	require.Equal(t, new("r1"), write.ExpectedRevision)
	require.Equal(t, input.Input.Map["object"], write.Input)

	require.Equal(t, "Apply resource", record.Presentation.Title)
	records := f.activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
	// The run is synchronous: its start and its end are already recorded.
	require.Len(t, f.history.starts, 1)
	start := <-f.history.starts
	require.Equal(t, actions.ApplyActionID, start.Request.Action)
	require.Equal(t, resourcev2.Value{}, start.Request.Input, "the run record holds no object")
	require.Len(t, f.history.outcomes, 1)
	require.Equal(t, sdkaction.OutcomeSucceeded, (<-f.history.outcomes).outcome)
}

// A stale revision is refused before the person is asked, and nothing is written.
func TestApplyRefusesAStaleRevisionAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	f.stored.SourceRevision = new("r2")
	_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1"))
	problem := requireAppError(t, err)
	require.Equal(t, "CONFLICT", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Empty(t, f.mutations)
	require.Empty(t, f.asked)
	require.NotContains(t, problem.Error(), applySecret)
}

// The base of an apply is the whole stored record. A projection of it, or one with no revision to fence the write, is refused.
func TestApplyRefusesABaseItCannotFence(t *testing.T) {
	for name, change := range map[string]func(*resourcev2.Record){
		"projected": func(record *resourcev2.Record) {
			record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{}, Reason: "projection"}
		},
		"no revision": func(record *resourcev2.Record) { record.SourceRevision = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			change(&f.stored)
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1"))
			problem := requireAppError(t, err)
			require.Equal(t, "UNSUPPORTED", problem.Code)
			require.True(t, problem.NotDispatched)
			require.Empty(t, f.mutations)
			require.Empty(t, f.asked)
		})
	}
}

func TestDeclinedApplyWritesNothingAndRecordsTheDecline(t *testing.T) {
	f := newApplyFixture(t)
	f.approve = false
	record, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1"))
	problem := requireAppError(t, err)
	require.Equal(t, "DECLINED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Len(t, f.asked, 1)
	require.Empty(t, f.mutations)
	require.NotEmpty(t, record.ID)
	records := f.activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
}

// The preview of an apply is the host's own diff, marked unchecked. It asks no one, records nothing and writes nothing.
func TestApplyPreviewIsTheLocalDiffAndWritesNothing(t *testing.T) {
	f := newApplyFixture(t)
	input := f.request(t, "r1")
	preview, _, err := f.ctrl.Preview(applyWindow(t), "p1", resourcev2.ActionRequest{
		Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: input.Input,
	})
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Change{{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "3"}}, preview.Changes)
	require.Equal(t, []string{actions.ApplyUncheckedWarning}, preview.Warnings)
	require.Empty(t, preview.Blockers)
	require.Empty(t, f.mutations)
	require.Empty(t, f.asked)
	require.Empty(t, f.activity.Snapshot().Records)

	f.stored.SourceRevision = new("r2")
	_, _, err = f.ctrl.Preview(applyWindow(t), "p1", resourcev2.ActionRequest{
		Route: input.Route, Reference: input.Reference, Action: actions.ApplyActionID, Input: input.Input,
	})
	require.Equal(t, "CONFLICT", requireAppError(t, err).Code)
}
