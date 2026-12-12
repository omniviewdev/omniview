package resource

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type actionOutcomeCase struct {
	name       string
	result     error
	events     []sdkresource.ActionEvent
	want       []string
	code       string
	wantResult *sdkresource.Value
}

func TestActionStreamRequiresAuthoritativeTerminalEvent(t *testing.T) {
	descriptor := &sdkresource.ActionDescriptor{
		ProgressSchema: &sdkresource.Schema{
			Properties: map[string]sdkresource.SchemaProperty{"percent": {Type: sdkresource.SchemaInteger}},
			Required:   []string{"percent"},
		},
		OutputSchema: &sdkresource.Schema{
			Properties: map[string]sdkresource.SchemaProperty{"revision": {Type: sdkresource.SchemaString}},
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
	require.NoError(t, sdkresource.ValidateSchemaValue(*descriptor.OutputSchema, *largeResult))
	cases := []actionOutcomeCase{
		{name: "clean-eof"},
		{name: "transport-eof", result: io.EOF},
		{name: "transport-failure", result: errors.New("connection lost")},
		{name: "observation-cancelled", result: context.Canceled},
		{
			name: "provider-completed",
			events: []sdkresource.ActionEvent{
				{Type: sdkresource.ActionEventProgress, Data: progress},
				{Type: sdkresource.ActionEventComplete, Data: output},
			},
			want:       []string{"progress", "complete"},
			wantResult: output,
		},
		{
			name:   "completed-with-oversized-result",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventComplete, Data: largeResult}},
			want:   []string{"complete"},
		},
		{
			name:   "provider-failed",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventError, Error: providerFailure}},
			want:   []string{"error"},
			code:   "NOT_FOUND",
		},
		{
			name:   "failed-with-oversized-presentation",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventError, Error: privateFailure, Activity: largePresentation}},
			want:   []string{"error"},
			code:   "PROVIDER_ERROR",
		},
		{
			name:   "provider-cancelled",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventCancelled}},
			want:   []string{"cancelled"},
		},
		{
			name:   "cancelled-with-oversized-presentation",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventCancelled, Activity: largePresentation}},
			want:   []string{"cancelled"},
		},
		{
			name:   "provider-unknown",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventUnknown, Error: providerFailure}},
			want:   []string{"unknown"},
			code:   "NOT_FOUND",
		},
		{
			name:   "unknown-with-oversized-presentation",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventUnknown, Error: providerFailure, Activity: largePresentation}},
			want:   []string{"unknown"},
			code:   "NOT_FOUND",
		},
		{
			name:   "invalid-progress-data",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventProgress, Data: output}},
		},
		{
			name:   "invalid-complete-data",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventComplete, Data: progress, Activity: largePresentation}},
		},
		{
			name:   "complete-with-error",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventComplete, Error: providerFailure}},
		},
		{
			name:   "duplicate-ready",
			events: []sdkresource.ActionEvent{{Type: sdkresource.ActionEventReady}},
		},
		{
			name:   "obsolete-output",
			events: []sdkresource.ActionEvent{{Type: "output", Data: output}},
		},
	}
	for _, mode := range []string{"adopted", "attached"} {
		for i := range cases {
			test := &cases[i]
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				runActionOutcomeCase(t, test, mode == "adopted", descriptor, progress, privateFailure.Message)
			})
		}
	}
}

func runActionOutcomeCase(t *testing.T, test *actionOutcomeCase, adopted bool, descriptor *sdkresource.ActionDescriptor, progress *sdkresource.Value, privateDiagnostic string) {
	t.Helper()
	registry := newActionRegistry()
	registry.afterFunc = func(_ time.Duration, fn func()) actionTimer {
		return &controlledActionTimer{fn: fn}
	}
	ctx, err := invocation.NewBoundary(nil).Admit(testInvocationContext(), "resource.StreamAction", invocation.Target{Provider: "flat"})
	require.NoError(t, err)
	request, _ := invocation.FromContext(ctx)
	reservation, err := registry.reserve(request, func() {})
	require.NoError(t, err)
	var observed []ActionSnapshot
	observe := func(snapshot ActionSnapshot) { observed = append(observed, snapshot) }
	if adopted {
		reservation.observer = observe
	} else {
		registry.emit = func(_ string, snapshot ActionSnapshot) { observe(snapshot) }
	}
	handle, err := registry.commit(reservation, ctx)
	require.NoError(t, err)
	defer registry.stopAll()
	if !adopted {
		_, err = registry.attach(ctx, handle.id)
		require.NoError(t, err)
	}
	events := make(chan sdkresource.ActionEvent, len(test.events))
	for _, event := range test.events {
		events <- event
	}
	controller := &controller{actions: registry}
	controller.runActionStream(ctx, handle, events, nil, true, test.result, descriptor)

	want, code := test.want, test.code
	if want == nil {
		want, code = []string{"unknown"}, "ACTIVITY_OBSERVATION_LOST"
	}
	require.Len(t, observed, len(want))
	for i, snapshot := range observed {
		require.Equal(t, want[i], snapshot.Event.Type)
		require.Equal(t, i == len(want)-1, snapshot.Terminal)
		if !snapshot.Terminal {
			require.Equal(t, progress, snapshot.Event.Data)
		}
	}
	terminal := observed[len(observed)-1]
	if code != "" {
		require.NotNil(t, terminal.Event.Error)
		require.Equal(t, code, terminal.Event.Error.Code)
		require.NotContains(t, terminal.Event.Error.Error(), privateDiagnostic)
		require.NoError(t, terminal.Event.Error.Unwrap())
	} else {
		require.Nil(t, terminal.Event.Error)
	}
	require.Equal(t, test.wantResult, terminal.Event.Data)
	require.Nil(t, terminal.Event.Activity)
}
