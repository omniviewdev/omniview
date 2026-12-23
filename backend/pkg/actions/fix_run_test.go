package actions

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// These are the ordinary (no origin) consent and recording decisions. The
// approver says no, so any skipped question would allow an actual dispatch.
func TestFixRunOrdinaryConsentByCaller(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		kind                             invocation.Kind
		effect                           sdkaction.Effect
		declared                         bool
		person, grant, dispatch, records int
		code                             string
	}{
		{"host write", invocation.KindHost, sdkaction.EffectWrite, true, 0, 0, 1, 1, ""},
		{"agent destructive", invocation.KindAgent, sdkaction.EffectDestructive, true, 0, 0, 1, 1, ""},
		{"quiet read", invocation.KindWindow, sdkaction.EffectRead, false, 0, 0, 1, 0, ""},
		{"confirmed read", invocation.KindWindow, sdkaction.EffectRead, true, 1, 0, 0, 0, "DECLINED"},
		{"quiet write", invocation.KindWindow, sdkaction.EffectWrite, false, 0, 0, 1, 1, ""},
		{"confirmed write", invocation.KindWindow, sdkaction.EffectWrite, true, 1, 0, 0, 1, "DECLINED"},
		{"destructive", invocation.KindWindow, sdkaction.EffectDestructive, true, 1, 0, 0, 1, "DECLINED"},
		{"grant write", invocation.KindAutomation, sdkaction.EffectWrite, false, 0, 1, 0, 1, "DECLINED"},
		{"grant destructive", invocation.KindAutomation, sdkaction.EffectDestructive, true, 0, 0, 0, 0, "FORBIDDEN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := &countedApprover{}
			r := newAutomationRig(t, func(d *sdkaction.Descriptor) {
				d.Effect = tc.effect
				if tc.declared {
					d.Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
				}
			}, automationAuthorizer(), WithAutomation(grant))
			r.person.approved = false
			ctx := previewWindow(t)
			switch tc.kind {
			case invocation.KindHost:
				ctx = invocation.HostContext(t.Context())
			case invocation.KindAgent:
				var err error
				ctx, _, err = NewAgentRecorder(r.service, nil).Begin(invocation.ForAgent(agentTestSession).Context(t.Context()), access.Confirmation{
					PluginID: pipelineGuardPlugin, SessionID: agentTestSession, Effect: string(tc.effect),
				})
				require.NoError(t, err)
			case invocation.KindAutomation:
				ctx = automationCaller(t)
			case invocation.KindWindow:
			case invocation.KindPlugin, invocation.KindPluginUI:
				t.Fatal("not a ruled caller")
			}
			_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
			if tc.code == "" {
				require.NoError(t, err)
			} else {
				requirePipelineCode(t, err, tc.code)
			}
			require.EqualValues(t, tc.person, r.person.asked.Load())
			require.EqualValues(t, tc.grant, grant.asked.Load())
			require.EqualValues(t, tc.dispatch, r.provider.dispatches.Load())
			require.Len(t, r.service.Snapshot().Records, tc.records)
		})
	}
}

func TestFixRunAlwaysAsksForEachAttempt(t *testing.T) {
	r := newAutomationRig(t, declaresDryRun, nil)
	ctx := WithOrigin(previewWindow(t), fixtureOrigin())
	_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	require.NoError(t, err)
	r.person.approved = false
	_, err = r.hub.Action(ctx, pipelineGuardPlugin, r.request)
	requirePipelineCode(t, err, "DECLINED")
	require.EqualValues(t, 2, r.person.asked.Load())
	require.EqualValues(t, 1, r.provider.dispatches.Load())
}

// A staged operation is not an attempt until started. A retry is always a
// fresh question, even when the original attempt needed none.
func TestFixRunOrdinaryConsentByLane(t *testing.T) {
	for _, lane := range []string{"tracked", "stream", "tracked stream", "staged", "retry"} {
		t.Run(lane, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stream := lane == "stream" || lane == "tracked stream"
				r := newAutomationRig(t, func(d *sdkaction.Descriptor) {
					d.Streaming = stream
					if lane != "retry" {
						d.Confirmation = &sdkaction.Confirmation{Title: "Confirm", Message: "Check it.", Label: "Go"}
					}
				}, nil)
				r.person.approved = false
				ctx := previewWindow(t)
				switch lane {
				case "staged":
					done := make(chan ActionSnapshot, 1)
					_, start, err := r.hub.PrepareActivityAction(ctx, pipelineGuardPlugin, r.request, func(s ActionSnapshot) { done <- s })
					require.NoError(t, err)
					require.Empty(t, r.service.Snapshot().Records)
					require.Zero(t, r.person.asked.Load())
					start()
					require.Equal(t, "DECLINED", (<-done).Event.Error.Code)
				case "retry":
					r.provider.replyErr = resourcev2.NewError("CONFLICT", "Not ready.")
					_, err := r.hub.Action(ctx, pipelineGuardPlugin, r.request)
					requirePipelineCode(t, err, "CONFLICT")
					require.Zero(t, r.person.asked.Load())
					id := r.service.Snapshot().Records[0].ID
					_, err = r.hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: r.request, RetryOf: id})
					requirePipelineCode(t, err, "DECLINED")
				default:
					_, err := runConsentLane(ctx, r.hub, r.request, stream, lane != "stream")
					requirePipelineCode(t, err, "DECLINED")
				}
				synctest.Wait()
				require.EqualValues(t, 1, r.person.asked.Load())
				wantSent := 0
				if lane == "retry" {
					wantSent = 1
				}
				require.EqualValues(t, wantSent, r.provider.dispatches.Load())
				require.Len(t, r.service.Snapshot().Records, wantSent+1)
			})
		})
	}
}
