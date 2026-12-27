package actions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A declaration is not consent, and the absence of preview support is not a reason
// to refuse an ordinary run. These are the run outcomes before the preview lane.
func TestPreviewDeclarationLeavesOrdinaryRunsAlone(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		caller                  func(*testing.T) context.Context
		confirm, destructive    bool
		person, grant, dispatch int32
		code                    string
	}{
		{"host", func(t *testing.T) context.Context { return invocation.HostContext(t.Context()) }, true, false, 0, 0, 1, ""},
		{"window", previewWindow, false, false, 0, 0, 1, ""},
		{"window declines", previewWindow, true, false, 1, 0, 0, "DECLINED"},
		{"window declines destructive", previewWindow, true, true, 1, 0, 0, "DECLINED"},
		{"grant declines", automationCaller, false, false, 0, 1, 0, "DECLINED"},
		{"grant cannot approve destructive", automationCaller, true, true, 0, 0, 0, "FORBIDDEN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := &countedApprover{}
			rig := newAutomationRig(t, func(d *sdkaction.Descriptor) {
				d.Preview = sdkaction.PreviewDryRun
				if tc.confirm {
					d.Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
				}
				if tc.destructive {
					d.Effect = sdkaction.EffectDestructive
				}
			}, automationAuthorizer(), WithAutomation(grant))
			rig.person.approved = false
			_, err := rig.hub.Action(tc.caller(t), pipelineGuardPlugin, rig.request)
			if tc.code == "" {
				require.NoError(t, err)
			} else {
				requirePipelineCode(t, err, tc.code)
			}
			require.Equal(t, tc.person, rig.person.asked.Load())
			require.Equal(t, tc.grant, grant.asked.Load())
			require.Equal(t, tc.dispatch, rig.provider.dispatches.Load())
		})
	}
}

func previewWindow(t *testing.T) context.Context { return newTestWindows(t).caller(1) }

// The registry fake panics on Action, ActionPrepared and StreamAction. This
// provider accepts only a preview, and never a raw mutation either.
type previewProvider struct {
	*registryFeatureProvider
	calls   int
	preview func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error)
}

func (*previewProvider) Mutate(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
	panic("a preview called Mutate")
}

func (p *previewProvider) PreviewActionPrepared(ctx context.Context, in resourcev2.ActionRequest, _ resourcev2.ResourceType) (sdkaction.Preview, error) {
	return p.PreviewAction(ctx, in)
}

func (p *previewProvider) PreviewAction(ctx context.Context, in resourcev2.ActionRequest) (sdkaction.Preview, error) {
	p.calls++
	return p.preview(ctx, in)
}

type previewRig struct {
	*registryFixture
	hub      *Hub
	provider *previewProvider
	request  resourcev2.ActionRequest
}

func newPreviewRig(t *testing.T, authorizer invocation.Authorizer) *previewRig {
	t.Helper()
	f := newRegistryFixture(t, 1, 1)
	d := &f.list[0]
	d.Scope, d.Effect, d.Preview = sdkaction.ScopeInstance, sdkaction.EffectWrite, sdkaction.PreviewDryRun
	d.Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
	p := &previewProvider{registryFeatureProvider: &registryFeatureProvider{
		registryTestProvider: &f.p,
		features:             resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureActionPreview}},
	}}
	source := f.source(t.Context())
	source.Provider = p
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(authorizer), source: source}, nil)
	t.Cleanup(hub.Runs().StopAll)
	return &previewRig{f, hub, p, recorderInstanceRequest(f, "fixture-target", new("version-1"))}
}

func (r *previewRig) discover(ctx context.Context, t *testing.T) {
	t.Helper()
	list, err := r.hub.GetActions(ctx, pipelineGuardPlugin, r.request.Route, r.request.Reference.Address.Type)
	require.NoError(t, err)
	r.request.ExpectedDescriptor = &list[0]
}

func TestPreviewAdmitsTheExactTargetWithoutStartingARun(t *testing.T) {
	for _, tc := range []struct {
		kind   invocation.Kind
		caller func(*testing.T) context.Context
	}{
		{invocation.KindHost, func(t *testing.T) context.Context { return invocation.HostContext(t.Context()) }},
		{invocation.KindWindow, previewWindow},
		{invocation.KindAutomation, automationCaller},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			ctx := tc.caller(t)
			r := newPreviewRig(t, automationAuthorizer())
			history, service := newTestRunHistory(), newRecorderTestService(t)
			r.hub.SetRecorder(NewRecorder(service, nil, history))
			person, grant := &countedApprover{}, &countedApprover{}
			r.hub.SetBroker(NewBroker(person, WithAutomation(grant)))
			r.discover(ctx, t)
			want := sdkaction.Preview{
				Changes:  []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}},
				Warnings: []string{"Review the limit."}, Blockers: []string{"The target is locked."},
			}
			r.provider.preview = func(call context.Context, in resourcev2.ActionRequest) (sdkaction.Preview, error) {
				admission, ok := invocation.FromContext(call)
				require.True(t, ok)
				require.Equal(t, "resource.ActionPreview", admission.Operation())
				require.Equal(t, tc.kind, admission.Principal().Kind())
				require.Equal(t, TargetOfRequest(pipelineGuardPlugin, r.request).Invocation(r.request.Action), admission.Target())
				require.Equal(t, r.request, in, "the exact pin and incarnation travel without an operation ID")
				require.Zero(t, r.hub.Runs().Count())
				return want, nil
			}
			spans := captureActionSpans(t, r.hub)
			got, _, err := r.hub.Preview(ctx, pipelineGuardPlugin, r.request)
			require.NoError(t, err)
			require.Equal(t, want, got, "a direct preview returns blockers as data")
			require.Equal(t, 1, r.provider.calls)
			require.Zero(t, person.asked.Load())
			require.Zero(t, grant.asked.Load())
			require.Empty(t, service.Snapshot().Records)
			require.Empty(t, history.starts)
			require.Zero(t, r.hub.Runs().Count())
			require.Len(t, spans.Ended(), 1)
			span := requireActionSpan(t, spans, "resource.action.preview", "")
			require.Equal(t, "success", diagnosticAttribute(span, "omniview.outcome"))
			require.Len(t, span.Attributes(), 1, "the outcome alone, not the target, inputs, or preview")
			require.Empty(t, span.Events())
		})
	}
}

// A plugin may name the revision it computed a preview against. The host reads it; the window holds no run to one, and refuses a preview with a
// member it does not know.
func TestPreviewTellsNoWindowThePluginsRevision(t *testing.T) {
	r := newPreviewRig(t, nil)
	windows := newTestWindows(t)
	ctx := windows.caller(1)
	service := NewService(&wailsLaneController{Hub: r.hub}, windows.windows, nil, NewHostCatalog())
	r.discover(ctx, t)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Changes: []sdkaction.Change{}, Warnings: []string{}, Blockers: []string{}, Revision: "fixture-revision"}, nil
	}
	request, err := json.Marshal(r.request)
	require.NoError(t, err)

	encoded, err := service.Preview(ctx, pipelineGuardPlugin, string(request))

	require.NoError(t, err)
	require.JSONEq(t, `{"changes":[],"warnings":[],"blockers":[]}`, encoded)
}

func TestPreviewEvidencePinsTheRunBeforeConsent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*previewRig)
	}{
		{"same request", nil},
		{"parameters", func(r *previewRig) {
			r.request.Input.Map["name"] = resourcev2.Value{Kind: "string", String: "a different private value"}
		}},
		{"target", func(r *previewRig) { r.request.Reference.Address.ID = "another-instance" }},
		{"incarnation", func(r *previewRig) { *r.request.Reference.Incarnation = "recreated" }},
		{"catalog", func(r *previewRig) { r.catalog.Stamp.Changes++ }},
		{"descriptor", func(r *previewRig) {
			r.list[0].Label = "A different action"
			r.hub.Registry().Invalidate(pipelineGuardPlugin, r.request.Route.Connection)
			r.request.ExpectedDescriptor = new(r.list[0].Clone())
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := previewWindow(t)
			r := newPreviewRig(t, nil)
			person := &countedApprover{}
			r.hub.SetBroker(NewBroker(person))
			service := usePipelineGuardRecorder(t, r.hub)
			r.discover(ctx, t)
			r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
				return sdkaction.Preview{}, nil
			}
			_, observation, err := r.hub.Preview(ctx, pipelineGuardPlugin, r.request)
			require.NoError(t, err)
			if tc.change != nil {
				tc.change(r)
			}
			_, err = r.hub.Action(WithActionObservation(ctx, observation), pipelineGuardPlugin, r.request)
			if tc.change == nil {
				requirePipelineCode(t, err, "DECLINED")
				require.EqualValues(t, 1, person.asked.Load(), "a matching preview does not grant consent")
			} else {
				requirePipelineCode(t, err, "RESET_REQUIRED")
				require.Zero(t, person.asked.Load())
				require.Empty(t, service.Snapshot().Records)
			}
		})
	}
}

func TestPreviewRefusesBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		prepare    func(*previewRig)
	}{
		{"trait absent", "UNSUPPORTED", func(r *previewRig) {
			r.provider.features.Traits = []resourcev2.Feature{resourcev2.FeaturePreparedActions}
		}},
		{"not declared", "UNSUPPORTED", func(r *previewRig) { r.list[0].Preview = "" }},
		{"operation ID", "INVALID_REQUEST", func(r *previewRig) { r.request.OperationID = "forged" }},
		{"parameters", "INVALID_REQUEST", func(r *previewRig) { delete(r.request.Input.Map, "name") }},
		{"wrong authority", "RESET_REQUIRED", func(r *previewRig) { r.request.Reference.Address.Authority = "other" }},
		{"provider stopped", "FORBIDDEN", func(r *previewRig) { r.hub.Runs().StopPlugin(pipelineGuardPlugin) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := previewWindow(t)
			r := newPreviewRig(t, nil)
			tc.prepare(r)
			r.discover(ctx, t)
			got, evidence, err := r.hub.Preview(ctx, pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, tc.code)
			require.Zero(t, got)
			require.Zero(t, evidence)
			require.Zero(t, r.provider.calls)
			require.EqualValues(t, 1, r.p.calls.Load(), "no second descriptor lookup")
			require.EqualValues(t, 1, r.provider.negotiations.Load(), "no second feature lookup")
		})
	}
}

func TestPreviewRefusesForeignCallersAndGrants(t *testing.T) {
	windows := newTestWindows(t)
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"no caller", t.Context()},
		{"plugin", invocation.ForPlugin(pipelineGuardPlugin).Context(t.Context())},
		{"plugin UI", windows.pluginUI(1)},
		{"other connection", automationScope(pipelineGuardPlugin, "other").Context(t.Context())},
		{"other plugin", automationScope("other", automationConnection).Context(t.Context())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPreviewRig(t, automationAuthorizer())
			got, _, err := r.hub.Preview(tc.ctx, pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, "FORBIDDEN")
			require.Zero(t, got)
			require.Zero(t, r.p.calls.Load())
			require.Zero(t, r.provider.calls)
		})
	}
	r := newPreviewRig(t, automationAuthorizer())
	r.list[0].Effect = sdkaction.EffectDestructive
	_, _, err := r.hub.Preview(automationCaller(t), pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Zero(t, r.provider.calls)
}

func TestPreviewRejectsChangedDescriptor(t *testing.T) {
	ctx := previewWindow(t)
	r := newPreviewRig(t, nil)
	r.discover(ctx, t)
	r.list[0].Label = "A different action"
	r.hub.Registry().Invalidate(pipelineGuardPlugin, r.request.Route.Connection)
	got, _, err := r.hub.Preview(ctx, pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "RESET_REQUIRED")
	require.Zero(t, got)
	require.Zero(t, r.provider.calls)
}

func TestPreviewDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seconds uint32
		want    time.Duration
	}{
		{"default", 0, 30 * time.Second},
		{"longer", 60, 30 * time.Second},
		{"shorter", 5, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newPreviewRig(t, nil)
				r.list[0].DeadlineSeconds = tc.seconds
				r.provider.preview = func(ctx context.Context, _ resourcev2.ActionRequest) (sdkaction.Preview, error) {
					deadline, ok := ctx.Deadline()
					require.True(t, ok)
					require.Equal(t, tc.want, time.Until(deadline))
					<-ctx.Done()
					return sdkaction.Preview{Blockers: []string{"late answer"}}, nil
				}
				got, _, err := r.hub.Preview(invocation.HostContext(t.Context()), pipelineGuardPlugin, r.request)
				requirePipelineCode(t, err, "TIMEOUT")
				require.Zero(t, got)
			})
		})
	}
}

func TestPreviewBoundsEachWindowWithoutOpeningRuns(t *testing.T) {
	windows := newTestWindows(t)
	first, other := windows.caller(1), windows.caller(2)
	r := newPreviewRig(t, nil)
	r.discover(first, t)
	// Re-enter from the provider to keep every earlier call in flight without racing the fixture.
	var overflow error
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		if r.provider.calls < actionRealmQuota {
			_, _, err := r.hub.Preview(first, pipelineGuardPlugin, r.request)
			return sdkaction.Preview{}, err
		}
		if r.provider.calls == actionRealmQuota {
			_, _, overflow = r.hub.Preview(first, pipelineGuardPlugin, r.request)
			_, _, err := r.hub.Preview(other, pipelineGuardPlugin, r.request)
			return sdkaction.Preview{}, err
		}
		return sdkaction.Preview{}, nil
	}
	_, _, err := r.hub.Preview(first, pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	requirePipelineCode(t, overflow, "RESOURCE_LIMIT")
	require.Equal(t, actionRealmQuota+1, r.provider.calls)
	_, _, err = r.hub.Preview(first, pipelineGuardPlugin, r.request)
	require.NoError(t, err, "the slot was returned")
	require.Zero(t, r.hub.Runs().Count())
}

func TestPreviewRejectsAnAnswerAfterTheWindowCloses(t *testing.T) {
	windows := newTestWindows(t)
	r := newPreviewRig(t, nil)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		windows.closeWindow(1)
		return sdkaction.Preview{Warnings: []string{"not for a retired caller"}}, nil
	}
	got, _, err := r.hub.Preview(windows.caller(1), pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "CANCELLED")
	require.Zero(t, got)
}

// Credential shapes from agentout's redaction corpus, spread across all the
// free-form fields. A provider may keep its own copy or return shared slices.
func TestPreviewRedactsPluginTextAndWithholdsSensitiveValues(t *testing.T) {
	for _, sensitive := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "sensitive"}[sensitive], func(t *testing.T) {
			r := newPreviewRig(t, nil)
			r.catalog.Resource.Types[0].History.Sensitive = sensitive
			raw := sdkaction.Preview{
				Changes: []sdkaction.Change{{
					Path: "/ghp_0123456789abcdefghijklmnopqrstuv", Op: sdkaction.ChangeReplace,
					Before: `{"api_key":"abc123secret","name":"x"}`, After: `"Authorization: Bearer abc123def456ghi789"`,
				}},
				Warnings: []string{
					"fetch https://user:p@ss@word@proxy.example.com/list?access_token=abc123secret failed",
					"using glpat-0123456789abcdefghij for the registry",
					"posting with xoxb-0123456789-abcdef to the channel",
					"key AKIAIOSFODNN7EXAMPLE rejected",
				},
				Blockers: []string{
					"token github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz invalid",
					"GITHUB_TOKEN=abc123secret rejected",
					"dialing db: password=hunter2 host=db.internal",
					"rejected eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpM now",
				},
			}
			r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) { return raw, nil }
			got, _, err := r.hub.Preview(previewWindow(t), pipelineGuardPlugin, r.request)
			require.NoError(t, err)
			require.NoError(t, got.Validate())
			require.Len(t, got.Changes, 1)
			require.Equal(t, "/[REDACTED]", got.Changes[0].Path)
			require.Equal(t, sdkaction.ChangeReplace, got.Changes[0].Op)
			for i, warning := range raw.Warnings {
				require.NotEqual(t, warning, got.Warnings[i])
				require.Equal(t, agentout.Redact(warning), got.Warnings[i])
			}
			for i, blocker := range raw.Blockers {
				require.NotEqual(t, blocker, got.Blockers[i])
				require.Equal(t, agentout.Redact(blocker), got.Blockers[i])
			}
			require.Contains(t, raw.Changes[0].Before, "abc123secret")
			if sensitive {
				require.Empty(t, got.Changes[0].Before)
				require.Empty(t, got.Changes[0].After)
				require.Contains(t, got.Warnings[len(got.Warnings)-1], "withheld")
			} else {
				require.JSONEq(t, `{"api_key":"[REDACTED]","name":"x"}`, got.Changes[0].Before)
				require.Equal(t, `"Authorization: [REDACTED]"`, got.Changes[0].After)
				require.Len(t, got.Warnings, len(raw.Warnings))
			}
		})
	}
}

func TestPreviewReservesSpaceForSensitiveWarning(t *testing.T) {
	all := []string{"one", "two", "three", "four", "five", "six", "seven", "eight"}
	for _, tc := range []struct {
		name     string
		warnings []string
		keep     int
		fill     bool
	}{
		{"count", all, sdkaction.MaxPreviewWarnings - 1, false},
		{"bytes", []string{"one", strings.Repeat("w", 192)}, 1, true},
		{"paths alone", nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := sdkaction.Preview{Warnings: tc.warnings, Blockers: []string{"The resource is locked."}}
			if tc.fill {
				// HTML escapes let the paths alone use the whole compact JSON budget.
				for range 30 {
					raw.Changes = append(raw.Changes, sdkaction.Change{
						Path: "/" + strings.Repeat("<", 175), Op: sdkaction.ChangeReplace,
					})
				}
				encoded, err := raw.MarshalJSON()
				require.NoError(t, err)
				room := sdkaction.MaxPreviewBytes - len(encoded)
				raw.Changes[0].Path += strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
			}
			require.NoError(t, raw.Validate())
			got, err := redactPreview(raw, true, nil)
			require.NoError(t, err)
			require.NoError(t, got.Validate())
			require.Equal(t, raw.Blockers, got.Blockers)
			require.Len(t, got.Warnings, tc.keep+1)
			for i := range tc.keep {
				require.Equal(t, tc.warnings[i], got.Warnings[i])
			}
			notice := got.Warnings[tc.keep]
			require.Contains(t, notice, "Values are withheld")
			if len(tc.warnings) > tc.keep {
				require.Contains(t, notice, "warnings")
				require.Equal(t, raw.Changes, got.Changes)
			} else {
				require.Contains(t, notice, "changes")
				require.Equal(t, raw.Changes[:len(raw.Changes)-1], got.Changes)
			}
			require.Contains(t, notice, "omitted")
		})
	}
}

func TestPreviewRejectsInvalidRepliesBeforeAndAfterRedaction(t *testing.T) {
	for name, answer := range map[string]sdkaction.Preview{
		"too many changes": {Changes: make([]sdkaction.Change, sdkaction.MaxPreviewChanges+1)},
		"long secret":      {Warnings: []string{"password=" + strings.Repeat("a", sdkaction.MaxPreviewTextBytes)}},
		"expanded secret":  {Blockers: []string{strings.Repeat("a", sdkaction.MaxPreviewTextBytes-len(" password=x")) + " password=x"}},
		"malformed value":  {Changes: []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeAdd, After: `not JSON`}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPreviewRig(t, nil)
			r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) { return answer, nil }
			got, _, err := r.hub.Preview(previewWindow(t), pipelineGuardPlugin, r.request)
			requirePipelineCode(t, err, "INTERNAL")
			require.Zero(t, got)
		})
	}
}
