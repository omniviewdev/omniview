package actions

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type partialProbe struct{ partial, finished bool }

func (p *partialProbe) Affected(*sdkaction.AffectedFrame) {}

func (p *partialProbe) Finish(sdkaction.Outcome) { p.finished = true }

// Partial counts only when it comes before the outcome.
func (p *partialProbe) Partial() { p.partial = !p.finished }

// The history of a run learns that a failed run did a part, before it learns that it failed.
func TestARecordingTellsOfAPartialResultBeforeTheOutcome(t *testing.T) {
	for _, test := range []struct {
		code         string
		proven, want bool
	}{{"PARTIAL_RESULT", false, true}, {"PARTIAL_RESULT", true, false}, {"FORBIDDEN", false, false}} {
		code, want := test.code, test.want
		service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
		require.NoError(t, err)
		recording, err := NewRecorder(service, nil, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{Action: "drain"}, nil, "")
		require.NoError(t, err)
		native, ok := recording.(*nativeRecording)
		require.True(t, ok)
		probe := new(partialProbe)
		native.observer = probe
		native.Observe(ActionSnapshot{Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventError, Error: &apperror.AppError{Code: code}, wroteNothing: test.proven}})
		require.True(t, probe.finished, code)
		require.Equal(t, want, probe.partial, code)
	}
}

// A drain that changed nothing ends as a partial result with the proof that nothing was written, which comes over the wire.
func TestAStreamsProofThatNothingWasWrittenComesWithItsEnd(t *testing.T) {
	for proven, proof := range map[bool]error{true: resourcev2.WriteRefused(errors.New("no pod was evicted")), false: nil} {
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Streaming, fixture.list[0].Effect = true, sdkaction.EffectWrite
		ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
		provider := &pipelineGuardProvider{registryTestProvider: &fixture.p}
		provider.stream = func(out chan<- actionStreamEvent) error {
			out <- actionStreamEvent{Type: sdkaction.EventReady}
			out <- actionStreamEvent{Type: sdkaction.EventError, Error: &resourcev2.ResourceOperationError{Code: "PARTIAL_RESULT", Message: "not drained", Err: proof}}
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
		require.Equal(t, proven, receiveConsentTest(t, ended).Event.wroteNothing)
	}
}
