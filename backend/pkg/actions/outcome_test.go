package actions

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type actionOutcomeCase struct {
	name         string
	result       error
	events       []actionStreamEvent
	want         []sdkaction.EventType
	code         string
	detail       string
	wantResult   *sdkresource.Value
	wantAffected []uint32
	fenceErrorAt int
}

func TestActionStreamRequiresAuthoritativeTerminalEvent(t *testing.T) {
	descriptor := &sdkaction.Descriptor{
		ID: "apply", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
		ProgressSchema: &sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"percent": {Type: sdkaction.SchemaInteger}},
			Required:   []string{"percent"},
		},
		OutputSchema: &sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"revision": {Type: sdkaction.SchemaString}},
			Required:   []string{"revision"},
		},
	}
	progress := &sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"percent": {Kind: "int64", Int: "50"}}}
	output := &sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"revision": {Kind: "string", String: "applied"}}}
	providerFailure := &sdkresource.ResourceOperationError{Code: "NOT_FOUND", Message: "The record is no longer available."}
	privateFailure := &sdkresource.ResourceOperationError{Code: "PROVIDER_ERROR", Message: "private provider diagnostic"}
	largeText := strings.Repeat("a", actionSnapshotBudget)
	largePresentation := &sdkresource.ActivityPresentation{Title: "Final phase", Details: largeText}
	require.NoError(t, sdkresource.ValidateActivityPresentation(*largePresentation))
	largeResult := &sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"revision": {Kind: "string", String: largeText}}}
	validators, err := compileActionEventValidators(descriptor)
	require.NoError(t, err)
	require.NoError(t, sdkresource.ValidateCompiledSchemaValue(validators.output, *largeResult))
	affected := actionStreamEvent{Type: sdkaction.EventAffected, Affected: actionTestAffectedFrame(1, "private-pod")}
	final := actionStreamEvent{Type: sdkaction.EventAffected, Affected: &sdkaction.AffectedFrame{Sequence: 2, Final: true, Resources: []sdkaction.AffectedResource{}}}
	withoutIncarnation := actionTestAffectedFrame(2, "missing-incarnation")
	withoutIncarnation.Resources[0].Incarnation = ""
	complete := actionStreamEvent{Type: sdkaction.EventComplete}
	cases := []actionOutcomeCase{
		{
			name: "affected-does-not-advance-snapshot",
			events: []actionStreamEvent{
				affected, {Type: sdkaction.EventProgress, Data: progress}, final, complete,
			},
			want:         []sdkaction.EventType{sdkaction.EventProgress, sdkaction.EventComplete},
			wantAffected: []uint32{1, 2},
		},
		{
			name:   "affected-without-private-observer",
			events: []actionStreamEvent{affected, final, complete},
			want:   []sdkaction.EventType{sdkaction.EventComplete},
		},
		{
			name:         "affected-prefix-survives-transport-loss",
			result:       io.EOF,
			events:       []actionStreamEvent{affected},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-final-is-not-a-terminal-event",
			events:       []actionStreamEvent{affected, final},
			wantAffected: []uint32{1, 2},
		},
		{
			name:         "affected-sequence-gap",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventAffected, Affected: actionTestAffectedFrame(3, "gap")}, complete},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-after-final",
			events:       []actionStreamEvent{affected, final, {Type: sdkaction.EventAffected, Affected: actionTestAffectedFrame(3, "late")}, complete},
			wantAffected: []uint32{1, 2},
		},
		{
			name:         "affected-without-frame",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventAffected}, complete},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-resource-without-incarnation",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventAffected, Affected: withoutIncarnation}, complete},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-with-business-data",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventAffected, Affected: final.Affected, Data: progress}, complete},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-with-error",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventAffected, Affected: final.Affected, Error: privateFailure}, complete},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-with-activity",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventAffected, Affected: final.Affected, Activity: largePresentation}, complete},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-attached-to-complete",
			events:       []actionStreamEvent{affected, {Type: sdkaction.EventComplete, Affected: final.Affected}},
			wantAffected: []uint32{1},
		},
		{
			name:         "affected-fails-generation-fence",
			events:       []actionStreamEvent{affected, final, complete},
			code:         actionResetRequired,
			wantAffected: []uint32{1},
			fenceErrorAt: 2,
		},
		{name: "clean-eof"},
		{name: "transport-eof", result: io.EOF},
		{name: "transport-failure", result: errors.New("connection lost")},
		{name: "observation-cancelled", result: context.Canceled},
		{
			name: "provider-completed",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{
				{Type: sdkaction.EventProgress, Data: progress},
				{Type: sdkaction.EventComplete, Data: output},
			},
			want:       []sdkaction.EventType{sdkaction.EventProgress, sdkaction.EventComplete},
			wantResult: output,
		},
		{
			name:   "completed-with-oversized-result",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventComplete, Data: largeResult}},
			want:   []sdkaction.EventType{sdkaction.EventComplete},
		},
		{
			name:   "provider-failed",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventError, Error: providerFailure}},
			want:   []sdkaction.EventType{sdkaction.EventError},
			code:   "NOT_FOUND",
		},
		{
			// An event carries no proof: a rate limit and a reply that is too large are one class.
			name:   "provider-failed-on-a-limit",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventError, Error: &sdkresource.ResourceOperationError{Code: "RESOURCE_LIMIT", Message: "too many requests"}}},
			want:   []sdkaction.EventType{sdkaction.EventUnknown},
			code:   "ACTIVITY_OBSERVATION_LOST",
			// What the plugin said of why stays.
			detail: "It is not known whether this was done. too many requests",
		},
		{
			name:   "provider-failed-internally",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventError, Error: &sdkresource.ResourceOperationError{Code: "INTERNAL", Message: "no"}}},
			want:   []sdkaction.EventType{sdkaction.EventUnknown},
			code:   "ACTIVITY_OBSERVATION_LOST",
		},
		{
			name:   "provider-timed-out-with-no-mark",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventError, Error: &sdkresource.ResourceOperationError{Code: "TIMEOUT", Message: "no"}}},
			want:   []sdkaction.EventType{sdkaction.EventUnknown},
			code:   "ACTIVITY_OBSERVATION_LOST",
		},
		{
			// A run that ends itself as partly done says so in its own words: the event is its answer.
			name:   "provider-partly-done",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventError, Error: &sdkresource.ResourceOperationError{Code: "PARTIAL_RESULT", Message: "The node is cordoned."}}},
			want:   []sdkaction.EventType{sdkaction.EventError},
			code:   "PARTIAL_RESULT",
		},
		{
			name:   "failed-with-oversized-presentation",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventError, Error: privateFailure, Activity: largePresentation}},
			want:   []sdkaction.EventType{sdkaction.EventUnknown},
			code:   "ACTIVITY_OBSERVATION_LOST",
		},
		{
			name:   "provider-cancelled",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventCancelled}},
			want:   []sdkaction.EventType{sdkaction.EventCancelled},
		},
		{
			name:   "cancelled-with-oversized-presentation",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventCancelled, Activity: largePresentation}},
			want:   []sdkaction.EventType{sdkaction.EventCancelled},
		},
		{
			name:   "provider-unknown",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventUnknown, Error: providerFailure}},
			want:   []sdkaction.EventType{sdkaction.EventUnknown},
			code:   "NOT_FOUND",
		},
		{
			name:   "unknown-with-oversized-presentation",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventUnknown, Error: providerFailure, Activity: largePresentation}},
			want:   []sdkaction.EventType{sdkaction.EventUnknown},
			code:   "NOT_FOUND",
		},
		{
			name:   "invalid-progress-data",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventProgress, Data: output}},
		},
		{
			name:   "invalid-complete-data",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventComplete, Data: progress, Activity: largePresentation}},
		},
		{
			name:   "complete-with-error",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventComplete, Error: providerFailure}},
		},
		{
			name:   "duplicate-ready",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: sdkaction.EventReady}},
		},
		{
			name:   "obsolete-output",
			events: []sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{{Type: "output", Data: output}},
		},
	}
	for _, mode := range []string{"adopted", "attached"} {
		for i := range cases {
			test := &cases[i]
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				runActionOutcomeCase(t, test, mode == "adopted", validators, progress, privateFailure.Message)
			})
		}
	}
}

func runActionOutcomeCase(t *testing.T, test *actionOutcomeCase, adopted bool, validators actionEventValidators, progress *sdkresource.Value, privateDiagnostic string) {
	t.Helper()
	registry := newRuns(nil)
	registry.afterFunc = func(_ time.Duration, fn func()) actionTimer {
		return &controlledActionTimer{fn: fn}
	}
	ctx, err := invocation.NewBoundary(nil).Admit(invocation.HostContext(context.Background()), "resource.StreamAction", invocation.Target{Provider: "flat"})
	require.NoError(t, err)
	request, _ := invocation.FromContext(ctx)
	reservation, err := registry.reserve(request, func() {})
	require.NoError(t, err)
	var affected actionTestAffectedObserver
	if test.wantAffected != nil {
		reservation.affected = &affected
	}
	var observed []ActionSnapshot
	observe := func(snapshot ActionSnapshot) { observed = append(observed, snapshot) }
	if adopted {
		reservation.observer = observe
	} else {
		registry.emit = func(_ string, snapshot ActionSnapshot) { observe(snapshot) }
	}
	handle, err := registry.commit(ctx, reservation)
	require.NoError(t, err)
	defer registry.StopAll()
	if !adopted {
		_, err = registry.attach(ctx, handle.id)
		require.NoError(t, err)
	}
	events := make(chan actionStreamEvent, len(test.events))
	for _, event := range test.events {
		events <- event
	}
	hub := &Hub{runs: registry}
	var verifications int
	hub.runActionStream(ctx, handle, events, nil, true, test.result, validators, actionStreamFence{
		verify: func(ctx context.Context) error {
			verifications++
			if verifications == test.fenceErrorAt {
				return errRegistryChanged
			}
			return ctx.Err()
		},
		invalidate: func() { t.Error("unexpected catalog reset") },
	})

	require.Equal(t, test.wantAffected, []uint32(affected))
	want, code := test.want, test.code
	if want == nil {
		want = []sdkaction.EventType{sdkaction.EventUnknown}
		if code == "" {
			code = "ACTIVITY_OBSERVATION_LOST"
		}
	}
	require.Len(t, observed, len(want))
	for i, snapshot := range observed {
		require.Equal(t, want[i], snapshot.Event.Type)
		require.Equal(t, uint64(i+2), snapshot.Sequence)
		require.Equal(t, i == len(want)-1, snapshot.Terminal)
		if !snapshot.Terminal {
			require.Equal(t, progress, snapshot.Event.Data)
		}
	}
	terminal := observed[len(observed)-1]
	if code != "" {
		require.NotNil(t, terminal.Event.Error)
		require.Equal(t, code, terminal.Event.Error.Code)
		if test.detail != "" {
			require.Equal(t, test.detail, terminal.Event.Error.Detail)
		}
		require.NotContains(t, terminal.Event.Error.Error(), privateDiagnostic)
		require.NoError(t, terminal.Event.Error.Unwrap())
	} else {
		require.Nil(t, terminal.Event.Error)
	}
	require.Equal(t, test.wantResult, terminal.Event.Data)
	require.Nil(t, terminal.Event.Activity)
}

func TestActionAffectedCannotEstablishStream(t *testing.T) {
	frame := actionTestAffectedFrame(1, "private-pod")
	for _, event := range []actionStreamEvent{
		{Type: sdkaction.EventAffected, Affected: frame},
		{Type: sdkaction.EventReady, Affected: frame},
		{Type: sdkaction.EventError, Affected: frame, Error: &sdkresource.ResourceOperationError{Code: "NOT_FOUND", Message: "No target."}},
	} {
		t.Run(string(event.Type), func(t *testing.T) {
			presentation, nativeReply, err := checkStreamReady(t.Context(), t.Context(), event, actionEventValidators{}, actionStreamFence{
				verify: func(ctx context.Context) error { return ctx.Err() },
			}, "request")
			require.Error(t, err)
			require.Nil(t, presentation)
			require.False(t, nativeReply)
		})
	}
}

type actionTestAffectedObserver []uint32

func (o *actionTestAffectedObserver) observeAffected(frame *sdkaction.AffectedFrame) {
	*o = append(*o, frame.Sequence)
}

func actionTestAffectedFrame(sequence uint32, id string) *sdkaction.AffectedFrame {
	return &sdkaction.AffectedFrame{Sequence: sequence, Resources: []sdkaction.AffectedResource{{
		Type: "pods", Scope: []sdkaction.AffectedScope{{Dimension: "namespace", Value: "default"}},
		ID: id, Incarnation: id + "-uid", Disposition: sdkaction.DispositionAccepted,
	}}}
}

func TestActionEventPreservesCanonicalValueAndCopiesSnapshot(t *testing.T) {
	value := &sdkresource.Value{Kind: "uint64", Uint: "18446744073709551615"}
	event, err := actionEvent(sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{Type: sdkaction.EventComplete, Data: value}, actionEventValidators{}, "request")
	require.NoError(t, err)
	require.NotNil(t, event.Data)
	require.Equal(t, *value, *event.Data)
	value.Uint = "0"
	require.Equal(t, "18446744073709551615", event.Data.Uint)
}

func TestActionEventRejectsEmptyProgressButAllowsOmittedResult(t *testing.T) {
	_, err := actionEvent(sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{Type: sdkaction.EventProgress}, actionEventValidators{}, "request")
	require.Error(t, err)
	descriptor := &sdkaction.Descriptor{
		ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Streaming: true,
		OutputSchema: &sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"result": {Type: sdkaction.SchemaString}},
			Required:   []string{"result"},
		},
	}
	validators, err := compileActionEventValidators(descriptor)
	require.NoError(t, err)
	event, err := actionEvent(sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{Type: sdkaction.EventComplete}, validators, "request")
	require.NoError(t, err)
	require.Nil(t, event.Data)
}
