package actions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Like the prepared transport, count both RPCs separately from discovery.
// The embedded provider panics if either lane falls back to an ordinary write.
type fixProvider struct {
	*previewProvider
	writes int
	run    func(context.Context, resourcev2.ActionRequest)
	// fail is what a write answers.
	fail error
	// denies names the objects that the provider says may not be written.
	denies map[string]bool
}

func (p *fixProvider) ActionAccess(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	state, reason := resourcev2.AccessAllowed, ""
	if p.denies[request.Reference.Address.ID] {
		state, reason = resourcev2.AccessDenied, "Not for you."
	}
	return []resourcev2.ActionAccess{{Action: request.Actions[0], State: state, Reason: reason}}, nil
}

func (p *fixProvider) PreviewActionPrepared(ctx context.Context, input resourcev2.ActionRequest, _ resourcev2.ResourceType) (sdkaction.Preview, error) {
	return p.PreviewAction(ctx, input)
}

func (p *fixProvider) ActionPrepared(ctx context.Context, input resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	p.writes++
	if p.run != nil {
		p.run(ctx, input)
	}
	return resourcev2.Value{Kind: "null"}, p.fail
}

type fixRig struct {
	*previewRig
	plugin        *fixProvider
	service       *hostactivity.Service
	history       *testRunHistory
	person, grant *countedApprover
}

func newFixRig(t *testing.T) *fixRig {
	t.Helper()
	r := newPreviewRig(t, automationAuthorizer())
	r.list[0].Confirmation = nil
	r.catalog.Resource.Types[0].DisplayName = "Fixture object"
	r.provider.features.Traits = append(r.provider.features.Traits, resourcev2.FeatureActionCancellation)
	p := &fixProvider{previewProvider: r.provider}
	host, ok := r.hub.host.(diagnosticHost)
	require.True(t, ok)
	host.source.Provider = p
	r.hub.host = host
	service, history := newRecorderTestService(t), newTestRunHistory()
	r.hub.SetRecorder(NewRecorder(service, nil, history))
	person, grant := &countedApprover{approved: true}, &countedApprover{approved: true}
	r.hub.SetBroker(NewBroker(person, WithAutomation(grant)))
	p.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}}}, nil
	}
	return &fixRig{r, p, service, history, person, grant}
}

func (r *fixRig) agent(t *testing.T) context.Context {
	t.Helper()
	ctx := WithOrigin(invocation.ForAgent(agentTestSession).Context(t.Context()), fixtureOrigin())
	q := agentFixQuestion(r.request)
	ctx, run, err := NewAgentRecorder(r.service, r.history).Begin(ctx, q)
	require.NoError(t, err)
	approved, _ := NewBroker(&countedApprover{approved: true}).Ask(ctx, q)
	require.True(t, approved)
	t.Cleanup(func() { require.NoError(t, run.Finish(sdkaction.OutcomeFailed)) })
	return ctx
}

func agentFixQuestion(request resourcev2.ActionRequest) access.Confirmation {
	return access.Confirmation{
		Kind: "agent", Stage: "exact", SessionID: agentTestSession, InvocationID: "relay-call",
		PluginID: pipelineGuardPlugin, Effect: string(sdkaction.EffectWrite),
		Target: TargetOfRequest(pipelineGuardPlugin, request).Invocation(request.Action), Incarnation: *request.Reference.Incarnation,
	}
}

func TestFixRunRequiresExactAgentConfirmation(t *testing.T) {
	for _, invalid := range []string{"waived", "group", "another call", "another origin", "denied", "another target", "another incarnation"} {
		t.Run(invalid, func(t *testing.T) {
			r := newFixRig(t)
			ctx := WithOrigin(invocation.ForAgent(agentTestSession).Context(t.Context()), fixtureOrigin())
			q := agentFixQuestion(r.request)
			ctx, run, err := NewAgentRecorder(r.service, r.history).Begin(ctx, q)
			require.NoError(t, err)
			question := ctx
			switch invalid {
			case "another origin":
				origin := fixtureOrigin()
				origin.FindingID = "different"
				question = WithOrigin(ctx, origin)
			case "group":
				q.Stage = "group"
			case "another call":
				q.InvocationID = "different-call"
			case "another target":
				q.Target.Object = "different-object"
			case "another incarnation":
				q.Incarnation = "other-uid"
			}
			if invalid != "waived" {
				approved, _ := NewBroker(&countedApprover{approved: invalid != "denied"}).Ask(question, q)
				require.Equal(t, invalid != "denied", approved)
			}
			_, err = r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, "INVALID_REQUEST")
			require.Zero(t, r.plugin.writes+r.plugin.calls)
			require.NoError(t, run.Finish(sdkaction.OutcomeDenied))
		})
	}
}

func fixReason() access.RunContext {
	return access.RunContext{
		CheckID: "fixture-check", CheckTitle: "Capacity", Message: "Limit below minimum.",
		Evidence: []access.EvidenceRow{{Label: "Minimum", Value: "2"}}, Verification: "Check the limit again.",
	}
}

func TestFixRunReasonAndPreviewBelongToOneAdmission(t *testing.T) {
	for _, caller := range []string{"window", "automation"} {
		t.Run(caller, func(t *testing.T) {
			r := newFixRig(t)
			ctx := WithOrigin(previewWindow(t), fixtureOrigin())
			if caller == "automation" {
				ctx = WithOrigin(automationCaller(t), fixtureOrigin())
			}
			r.discover(ctx, t)
			reason := fixReason()
			reason.Changes = []access.Change{{Path: "/forged"}}
			reason.PreviewedAt, reason.OmittedChanges = new(time.Unix(1, 0)), 29
			ctx = WithRunContext(ctx, reason)
			reason.Evidence[0].Value = "overwritten"
			var admissionID string
			r.plugin.preview = func(call context.Context, input resourcev2.ActionRequest) (sdkaction.Preview, error) {
				admitted, ok := invocation.FromContext(call)
				require.True(t, ok)
				require.Equal(t, "resource.Action", admitted.Operation())
				if input.ExpectedRevision != nil {
					require.Equal(t, "r1", *input.ExpectedRevision)
					input.ExpectedRevision = nil
				}
				require.Equal(t, r.request, input, "neither preview may carry the dispatch operation ID")
				if admissionID == "" {
					admissionID = admitted.ID()
					require.Empty(t, r.history.starts)
					require.Zero(t, r.person.asked.Load()+r.grant.asked.Load())
					require.Empty(t, r.service.Snapshot().Records)
				} else {
					require.Equal(t, admissionID, admitted.ID())
					require.Len(t, r.service.Snapshot().Records, 1)
				}
				return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
					{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"},
					{Path: "/old", Op: sdkaction.ChangeRemove, Before: `"old"`},
					{Path: "/new", Op: sdkaction.ChangeAdd, After: "true"},
				}}, nil
			}
			r.plugin.run = func(call context.Context, input resourcev2.ActionRequest) {
				admitted, _ := invocation.FromContext(call)
				require.Equal(t, admissionID, admitted.ID())
				require.NotEmpty(t, input.OperationID)
				image, found := r.service.PreImageOf(input.OperationID)
				require.True(t, found, "already durable at dispatch")
				require.False(t, image.Truncated)
				require.Equal(t, []hostactivity.PreImageEntry{
					{Path: "/limit", Before: "1"}, {Path: "/old", Before: `"old"`},
				}, image.Entries)
				require.NotNil(t, input.ExpectedRevision, "the write is held to the previewed revision")
				input.OperationID, input.ExpectedRevision = "", nil
				require.Equal(t, r.request, input)
			}
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			require.NoError(t, err)
			require.Equal(t, 2, r.plugin.calls)
			require.Equal(t, 1, r.plugin.writes)
			require.Len(t, r.service.Snapshot().Records, 1)
			asked, other := r.person, r.grant
			if caller == "automation" {
				asked, other = other, asked
			}
			require.Zero(t, other.asked.Load())
			require.EqualValues(t, 1, asked.asked.Load())
			q := asked.last.Load()
			require.Equal(t, caller, q.Kind)
			require.Equal(t, admissionID, q.InvocationID)
			require.Equal(t, new(fixtureOrigin()), q.Origin)
			require.Equal(t, &access.Subject{Name: "fixture-target", Kind: "Fixture object", Meta: "conn-1"}, q.Subject)
			require.NotNil(t, q.Context.PreviewedAt)
			require.NotEqual(t, reason.PreviewedAt, q.Context.PreviewedAt)
			want := fixReason()
			want.PreviewedAt = q.Context.PreviewedAt
			want.Changes = []access.Change{
				{Path: "/limit", Op: "replace", Before: "1", After: "2"},
				{Path: "/old", Op: "remove", Before: `"old"`},
				{Path: "/new", Op: "add", After: "true"},
			}
			require.Equal(t, &want, q.Context)
		})
	}
}

func TestFixRunBlockersPrecedeHubQuestionAndRecord(t *testing.T) {
	for _, caller := range []string{"window", "automation"} {
		t.Run(caller, func(t *testing.T) {
			r := newFixRig(t)
			ctx := WithOrigin(previewWindow(t), fixtureOrigin())
			if caller == "automation" {
				ctx = WithOrigin(automationCaller(t), fixtureOrigin())
			}
			before := r.service.Snapshot()
			r.plugin.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
				return sdkaction.Preview{Blockers: []string{"Target is locked.", "Missing capacity."}}, nil
			}
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, "CONFLICT", problem.Code)
			require.Equal(t, []string{"Target is locked.", "Missing capacity."}, problem.Suggestions)
			require.True(t, problem.NotDispatched)
			require.Equal(t, 1, r.plugin.calls)
			require.Zero(t, r.plugin.writes)
			require.Zero(t, r.person.asked.Load()+r.grant.asked.Load())
			require.Equal(t, before, r.service.Snapshot())
			require.Empty(t, r.history.starts)
			require.Zero(t, r.hub.Runs().Count())
		})
	}
}

func TestFixRunWarmRPCCountAndNoPreviewMark(t *testing.T) {
	for _, tc := range []struct {
		name            string
		fix, advertises bool
		wantRPCs        int
	}{
		{"ordinary", false, false, 1}, {"ordinary with preview", false, true, 1},
		{"fix with preview", true, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFixRig(t)
			ctx := previewWindow(t)
			if !tc.advertises {
				r.list[0].Preview = ""
			}
			r.discover(ctx, t)
			if tc.fix {
				ctx = WithOrigin(ctx, fixtureOrigin())
			}
			reason := fixReason()
			reason.Changes, reason.PreviewedAt = []access.Change{{Path: "/injected"}}, new(time.Time{})
			_, err := r.hub.Action(WithRunContext(ctx, reason), pipelineGuardPlugin, r.request)
			require.NoError(t, err)
			require.EqualValues(t, 1, r.loads.Load())
			require.EqualValues(t, 1, r.p.calls.Load())
			require.EqualValues(t, 1, r.plugin.negotiations.Load())
			require.Equal(t, tc.wantRPCs, r.plugin.calls+r.plugin.writes)
			require.Equal(t, 1, r.plugin.writes)
			if !tc.fix {
				require.Zero(t, r.person.asked.Load())
			}
			_, found := r.service.PreImageOf(r.service.Snapshot().Records[0].ID)
			require.Equal(t, tc.fix && tc.advertises, found)
		})
	}
}

func TestFixRunOnlyRedactedEvidenceSurvivesApproval(t *testing.T) {
	for _, sensitive := range []bool{false, true} {
		t.Run(map[bool]string{false: "redacted", true: "sensitive"}[sensitive], func(t *testing.T) {
			r := newFixRig(t)
			r.catalog.Resource.Types[0].History.Sensitive = sensitive
			r.plugin.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
				changes := make([]sdkaction.Change, 17)
				for i := range changes {
					changes[i] = sdkaction.Change{Path: "/policy", Op: sdkaction.ChangeReplace, Before: `{"api_key":"private-value"}`, After: "2"}
				}
				return sdkaction.Preview{Revision: "r1", Changes: changes}, nil
			}
			question, approve := holdActionConsent(r.hub)
			done := make(chan error, 1)
			go func() {
				_, err := r.hub.Action(WithOrigin(invocation.NewScope(invocation.KindWindow).Context(t.Context()), fixtureOrigin()), pipelineGuardPlugin, r.request)
				done <- err
			}()
			q := <-question
			id := r.service.Snapshot().Records[0].ID
			_, before := r.service.PreImageOf(id)
			require.False(t, before)
			require.Len(t, q.Context.Changes, 16)
			require.Equal(t, 1, q.Context.OmittedChanges)
			want := `{"api_key":"[REDACTED]"}`
			if sensitive {
				want = ""
				require.Empty(t, q.Context.Changes[0].After)
			}
			require.Equal(t, want, q.Context.Changes[0].Before)
			q.Context.Changes[0].Before = "forged"
			q.Origin.FixID = "forged"
			close(approve)
			require.NoError(t, <-done)
			image, found := r.service.PreImageOf(id)
			require.True(t, found)
			require.True(t, image.Truncated)
			require.Len(t, image.Entries, 16)
			require.Equal(t, hostactivity.PreImageEntry{Path: "/policy", Before: want}, image.Entries[0])
			require.Equal(t, "repair", (<-r.history.starts).Origin.FixID)
			view, err := json.Marshal(r.service.Snapshot())
			require.NoError(t, err)
			require.NotContains(t, string(view), "/policy")
		})
	}
}

func TestFixRunDeniedPreviewLeavesNoPreImage(t *testing.T) {
	for _, caller := range []string{"window", "automation"} {
		t.Run(caller, func(t *testing.T) {
			r := newFixRig(t)
			ctx, approver := previewWindow(t), r.person
			if caller == "automation" {
				ctx, approver = automationCaller(t), r.grant
			}
			approver.approved = false
			_, err := r.hub.Action(WithOrigin(ctx, fixtureOrigin()), pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, "DECLINED")
			require.Equal(t, 1, r.plugin.calls)
			require.Zero(t, r.plugin.writes)
			require.EqualValues(t, 1, approver.asked.Load())
			rows := r.service.Snapshot().Records
			require.Len(t, rows, 1)
			require.Equal(t, string(sdkaction.OutcomeDenied), rows[0].Task.State)
			_, found := r.service.PreImageOf(rows[0].ID)
			require.False(t, found)
		})
	}
}

func TestFixRunPreImageCommitFailureStopsDispatch(t *testing.T) {
	r := newFixRig(t)
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	r.hub.SetRecorder(NewRecorder(service, nil, r.history))
	ctx := WithOrigin(previewWindow(t), fixtureOrigin())
	shown, approve := holdActionConsent(r.hub)
	done := make(chan error, 1)
	go func() {
		_, runErr := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
		done <- runErr
	}()
	<-shown
	start := <-r.history.starts
	// The attempt is durable. Prevent the next rename, not the first one.
	require.NoError(t, root.Remove("activity-history.json"))
	require.NoError(t, root.MkdirAll("activity-history.json", 0700))
	t.Cleanup(func() { require.NoError(t, root.Remove("activity-history.json")) })
	close(approve)
	requirePipelineCode(t, <-done, "UNAVAILABLE")
	require.Zero(t, r.plugin.writes)
	_, found := service.PreImageOf(start.RunID)
	require.False(t, found)
	r.history.requireEnd(t, start.RunID, sdkaction.OutcomeFailed)
}

func TestFixRunApprovalRefreshKeepsPreviewPin(t *testing.T) {
	for _, drift := range []bool{false, true} {
		t.Run(map[bool]string{false: "unchanged", true: "replaced"}[drift], func(t *testing.T) {
			r := newFixRig(t)
			ctx := WithOrigin(previewWindow(t), fixtureOrigin())
			now := time.Now()
			r.hub.registry.now = func() time.Time { return now }
			r.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				if drift {
					r.list[0].Label = "Other descriptor"
				}
				now = now.Add(2 * registryFreshness)
				return true, nil
			})))
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			if drift {
				require.Equal(t, 1, r.plugin.calls, "recheck the descriptor before previewing again")
				requirePipelineCode(t, err, "RESET_REQUIRED")
				require.Zero(t, r.plugin.writes)
			} else {
				require.NoError(t, err)
				require.Equal(t, 1, r.plugin.writes)
			}
		})
	}
}

func TestFixRunRejectsInvalidExplanationBeforePreview(t *testing.T) {
	for name, reason := range map[string]access.RunContext{
		"different check": {CheckID: "another"}, "title": {CheckTitle: strings.Repeat("a", 257)},
		"message": {Message: strings.Repeat("a", 1025)}, "verification": {Verification: strings.Repeat("a", 513)},
		"evidence": {Evidence: make([]access.EvidenceRow, 17)}, "invalid UTF-8": {Evidence: []access.EvidenceRow{{Value: "\xff"}}},
		"label": {Evidence: []access.EvidenceRow{{Label: strings.Repeat("x", 129)}}},
		"value": {Evidence: []access.EvidenceRow{{Value: strings.Repeat("x", 513)}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFixRig(t)
			ctx := WithRunContext(WithOrigin(previewWindow(t), fixtureOrigin()), reason)
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, "INVALID_REQUEST")
			require.Zero(t, r.plugin.calls+r.plugin.writes)
			require.Zero(t, r.person.asked.Load())
			require.Empty(t, r.service.Snapshot().Records)
		})
	}
}

func TestFixRunRefusesChangedPreviewEvidence(t *testing.T) {
	for name, change := range map[string]func(*fixRig, resourcev2.ActionRequest){
		"descriptor":  func(_ *fixRig, in resourcev2.ActionRequest) { in.ExpectedDescriptor.Label = "Different" },
		"catalog":     func(r *fixRig, _ resourcev2.ActionRequest) { r.catalog.Stamp.Changes++ },
		"target":      func(_ *fixRig, in resourcev2.ActionRequest) { in.Reference.Address.Scope[0].Value = "another" },
		"incarnation": func(_ *fixRig, in resourcev2.ActionRequest) { *in.Reference.Incarnation = "recreated" },
		"parameters": func(_ *fixRig, in resourcev2.ActionRequest) {
			in.Input.Map["name"] = resourcev2.Value{Kind: "string", String: "another"}
		},
	} {
		for _, phase := range []string{"preview", "approval"} {
			t.Run(name+"/"+phase, func(t *testing.T) {
				r := newFixRig(t)
				var borrowed resourcev2.ActionRequest
				r.plugin.preview = func(_ context.Context, in resourcev2.ActionRequest) (sdkaction.Preview, error) {
					borrowed = in
					if phase == "preview" {
						change(r, in)
					}
					return sdkaction.Preview{Revision: "r1"}, nil
				}
				if phase == "approval" {
					r.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
						change(r, borrowed)
						return true, nil
					})))
				}
				_, err := r.hub.Action(WithOrigin(previewWindow(t), fixtureOrigin()), pipelineGuardPlugin, r.request)
				requirePipelineCode(t, err, "RESET_REQUIRED")
				require.Zero(t, r.plugin.writes)
				if phase == "preview" {
					require.Zero(t, r.person.asked.Load())
					require.Empty(t, r.service.Snapshot().Records)
				}
			})
		}
	}
}

func TestFixRunChangedWhileAsked(t *testing.T) {
	for _, change := range []string{"before", "after", "omitted row", "new blocker", "unexpected value"} {
		t.Run(change, func(t *testing.T) {
			r := newFixRig(t)
			r.plugin.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
				rows := make([]sdkaction.Change, 17)
				for i := range rows {
					rows[i] = sdkaction.Change{Path: "/replicas", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}
				}
				if r.plugin.calls == 2 {
					switch change {
					case "before":
						rows[0].Before = "3"
					case "after":
						rows[0].After = "4"
					case "omitted row":
						rows[16].Path = "/other"
					case "new blocker":
						return sdkaction.Preview{Blockers: []string{"No capacity."}}, nil
					case "unexpected value":
						return sdkaction.Preview{}, resourcev2.NewError("INVALID_REQUEST", "unexpected response result")
					}
				}
				return sdkaction.Preview{Revision: "r1", Changes: rows}, nil
			}
			_, err := r.hub.Action(WithOrigin(previewWindow(t), fixtureOrigin()), pipelineGuardPlugin, r.request)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.EqualValues(t, 1, r.person.asked.Load())
			require.Equal(t, 2, r.plugin.calls)
			require.Zero(t, r.plugin.writes)
			outcome := requireFixRefusal(t, change, problem)
			records := r.service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(outcome), records[0].Task.State)
			r.history.requireEnd(t, records[0].ID, outcome)
			_, found := r.service.PreImageOf(records[0].ID)
			require.False(t, found)
		})
	}
}

func requireFixRefusal(t *testing.T, change string, problem *apperror.AppError) sdkaction.Outcome {
	t.Helper()
	if change == "unexpected value" {
		require.Equal(t, "ACTIVITY_OBSERVATION_LOST", problem.Code)
		require.False(t, problem.NotDispatched)
		return sdkaction.OutcomeUnknown
	}
	require.Equal(t, "CONFLICT", problem.Code)
	require.True(t, problem.NotDispatched)
	if change != "new blocker" {
		require.Equal(t, "It changed while you were asked.", problem.Detail)
	}
	return sdkaction.OutcomeDenied
}

func TestFixRunStoresTimeOfSecondPreview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFixRig(t)
		first := time.Now().UTC()
		r.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			<-time.After(time.Second) // Advance the virtual clock while the question is open.
			return true, nil
		})))
		_, err := r.hub.Action(WithOrigin(previewWindow(t), fixtureOrigin()), pipelineGuardPlugin, r.request)
		require.NoError(t, err)
		image, found := r.service.PreImageOf(r.service.Snapshot().Records[0].ID)
		require.True(t, found)
		require.Equal(t, first.Add(time.Second), image.PreviewedAt)
	})
}

func TestFixRunSecondPreviewCancelledBeforeDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFixRig(t)
		entered := make(chan struct{})
		r.plugin.preview = func(ctx context.Context, _ resourcev2.ActionRequest) (sdkaction.Preview, error) {
			if r.plugin.calls == 2 {
				close(entered)
				<-ctx.Done()
				return sdkaction.Preview{}, ctx.Err()
			}
			return sdkaction.Preview{Revision: "r1"}, nil
		}
		ctx := WithOrigin(previewWindow(t), fixtureOrigin())
		done := make(chan error, 1)
		go func() {
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			done <- err
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("missing second preview: %v", err)
		}
		r.hub.StopConsent()
		requirePipelineCode(t, <-done, "CANCELLED")
		require.Zero(t, r.plugin.writes)
		require.EqualValues(t, 1, r.person.asked.Load())
		require.Equal(t, string(sdkaction.OutcomeCancelled), r.service.Snapshot().Records[0].Task.State)
	})
}

func TestFixRunCleansConsentTextAtSource(t *testing.T) {
	for _, caller := range []string{"window", "automation"} {
		t.Run(caller, func(t *testing.T) {
			r := newFixRig(t)
			ctx, person := previewWindow(t), r.person
			if caller == "automation" {
				ctx, person = automationCaller(t), r.grant
			}
			r.request.Reference.Address.ID = "target\u202e\u200bname"
			reason := access.RunContext{
				CheckTitle: "Limit\u202e\u200b\ncheck", Message: "Low\x01\ncapacity", Verification: "Check\tlimits",
				Evidence: []access.EvidenceRow{{Label: "Alpha\u202e", Value: "Two\nunits\u200b"}},
			}
			r.plugin.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
				return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{{
					Path: "/li\u202emit", Op: sdkaction.ChangeReplace, Before: "\"s\u200bmall\"", After: "\"la\u202erge\"",
				}}}, nil
			}
			person.approved = false
			_, err := r.hub.Action(WithRunContext(WithOrigin(ctx, fixtureOrigin()), reason), pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, "DECLINED")
			q := person.last.Load()
			require.Equal(t, `target\u202e\u200bname`, q.Subject.Name, "a name that differs by what is not seen reads as another")
			require.Equal(t, r.request.Reference.Address.ID, q.Target.Object, "authorization uses the original identity")
			require.Equal(t, "Limit check", q.Context.CheckTitle)
			require.Equal(t, "Low capacity", q.Context.Message)
			require.Equal(t, "Check limits", q.Context.Verification)
			require.Equal(t, []access.EvidenceRow{{Label: "Alpha", Value: "Two units"}}, q.Context.Evidence)
			require.Equal(t, access.Change{Path: `/li\u202emit`, Op: "replace", Before: `"s\u200bmall"`, After: `"la\u202erge"`}, q.Context.Changes[0])
		})
	}
}

func TestFixRunShutdownRevokesPendingPreview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFixRig(t)
		entered := make(chan struct{})
		r.plugin.preview = func(ctx context.Context, _ resourcev2.ActionRequest) (sdkaction.Preview, error) {
			close(entered)
			<-ctx.Done()
			return sdkaction.Preview{}, ctx.Err()
		}
		ctx := WithOrigin(previewWindow(t), fixtureOrigin())
		done := make(chan error, 1)
		go func() {
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			done <- err
		}()
		<-entered
		r.hub.StopConsent()
		requirePipelineCode(t, <-done, "CANCELLED")
		require.Zero(t, r.plugin.writes)
		require.Zero(t, r.person.asked.Load())
		require.Empty(t, r.service.Snapshot().Records)
	})
}

func TestFixRunNeedsRecorderBeforePotentiallyUnobservedPreview(t *testing.T) {
	r := newFixRig(t)
	r.hub.SetRecorder(nil)
	_, err := r.hub.Action(WithOrigin(previewWindow(t), fixtureOrigin()), pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "UNAVAILABLE")
	require.Zero(t, r.plugin.calls+r.plugin.writes)
	require.Zero(t, r.person.asked.Load())
}

func TestFixRunUnexpectedValueIsObservationLost(t *testing.T) {
	for _, lane := range []string{"unary", "tracked", "staged"} {
		t.Run(lane, func(t *testing.T) {
			r := newFixRig(t)
			r.plugin.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
				return sdkaction.Preview{}, resourcev2.NewError("INVALID_REQUEST", "unexpected response result")
			}
			ctx := WithOrigin(previewWindow(t), fixtureOrigin())
			var problem *apperror.AppError
			if lane == "staged" {
				done := make(chan ActionSnapshot, 1)
				_, start, err := r.hub.PrepareActivityAction(ctx, pipelineGuardPlugin, r.request, func(s ActionSnapshot) { done <- s })
				require.NoError(t, err)
				start()
				event := (<-done).Event
				require.Equal(t, sdkaction.EventUnknown, event.Type)
				problem = event.Error
			} else {
				_, err := runConsentLane(ctx, r.hub, r.request, false, lane == "tracked")
				require.ErrorAs(t, err, &problem)
			}
			require.Equal(t, "ACTIVITY_OBSERVATION_LOST", problem.Code)
			require.False(t, problem.NotDispatched)
			require.Zero(t, r.plugin.writes)
			require.Zero(t, r.person.asked.Load())
			records := r.service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
			r.history.requireEnd(t, records[0].ID, sdkaction.OutcomeUnknown)
		})
	}
}
