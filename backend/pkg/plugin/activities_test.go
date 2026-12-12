package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func activityObserverService(t *testing.T) *hostactivity.Service {
	t.Helper()
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	// The state directory holds a lock file that Windows cannot remove while the
	// service is open: the test's directory is removed after this cleanup runs.
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	service, err := hostactivity.NewService(state.RootDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func navigationPresentation(pluginID string) sdkactivity.Presentation {
	return sdkactivity.Presentation{
		Title: "Work",
		Actions: []resourcev2.ActivityAction{{
			ID: "view", Kind: "navigate-resource", Label: "View resource",
			Target: &resourcev2.ResourceNavigationIntent{
				PluginID: pluginID, TargetID: "target", Representation: "default",
				Route: resourcev2.AccessRoute{Connection: "connection"},
				Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
					Provider: pluginID, Authority: "authority", Type: "resource", ID: "object",
				}},
			},
		}},
	}
}

func TestProviderUpdatesPreserveContextualNavigationThroughCompletion(t *testing.T) {
	service := activityObserverService(t)
	initial := navigationPresentation("alpha")
	record, err := service.BeginOwnedTask("native:alpha", sdkactivity.Spec{Presentation: initial}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, eventType := range []sdkaction.EventType{sdkaction.EventProgress, sdkaction.EventComplete} {
		update := &sdkactivity.Presentation{Title: "Provider phase"}
		presentation := mergeActivityPresentation(record.Presentation, update, initial.Actions)
		snapshot := resource.ActionSnapshot{
			Terminal: eventType == sdkaction.EventComplete,
			Event: resource.ActionEventDTO{
				Type: eventType,
				Data: &resourcev2.Value{Kind: "string", String: "private business result"},
			},
		}
		record, err = recordActivitySnapshot(service, "native:alpha", record.ID, snapshot, presentation, record.Presentation)
		if err != nil {
			t.Fatal(err)
		}
		if len(record.Presentation.Actions) != 1 || record.Presentation.Actions[0].ID != "view" {
			t.Fatal("provider metadata discarded contextual navigation")
		}
		require.Nil(t, record.Data, "the activity must not retain business output")
	}
	if record.Task.State != "succeeded" || record.Task.Cancellation != "unsupported" {
		t.Fatal("completion invented cancellation or lost actual outcome", record.Task)
	}
}

func TestForeignProviderPresentationCannotPoisonTerminalOutcome(t *testing.T) {
	service := activityObserverService(t)
	initial := navigationPresentation("alpha")
	record, err := service.BeginOwnedTask("native:alpha", sdkactivity.Spec{Presentation: initial}, nil)
	if err != nil {
		t.Fatal(err)
	}
	foreign := navigationPresentation("beta")
	progress := resource.ActionSnapshot{Event: resource.ActionEventDTO{Type: sdkaction.EventProgress}}
	updated, err := recordActivitySnapshot(service, "native:alpha", record.ID, progress, foreign, record.Presentation)
	if err == nil {
		t.Fatal("foreign progress presentation rejection was hidden")
	}
	if updated.Presentation.Actions[0].Target.PluginID != "alpha" || updated.Task.State != "running" {
		t.Fatal("foreign progress poisoned accepted presentation")
	}
	complete := resource.ActionSnapshot{Terminal: true, Event: resource.ActionEventDTO{Type: sdkaction.EventComplete}}
	completed, err := recordActivitySnapshot(service, "native:alpha", record.ID, complete, foreign, updated.Presentation)
	if err == nil {
		t.Fatal("foreign terminal presentation rejection was hidden")
	}
	if completed.Task.State != "succeeded" || completed.Presentation.Actions[0].Target.PluginID != "alpha" {
		t.Fatal("rejected presentation erased known terminal outcome")
	}
}

func TestActivityStoresCancelledAndUnknownOutcomes(t *testing.T) {
	service := activityObserverService(t)
	for _, tc := range []struct {
		event sdkaction.EventType
		state string
	}{
		{sdkaction.EventCancelled, "cancelled"},
		{sdkaction.EventUnknown, "unknown"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			record, err := service.BeginOwnedTask("native:alpha", sdkactivity.Spec{Presentation: navigationPresentation("alpha")}, nil)
			require.NoError(t, err)
			snapshot := resource.ActionSnapshot{Terminal: true, Event: resource.ActionEventDTO{Type: tc.event}}
			if tc.event == sdkaction.EventUnknown {
				snapshot.Event.Error = apperror.ForResource(resourcev2.NewError("NOT_FOUND", ""), "request")
			}
			finished, err := recordActivitySnapshot(service, "native:alpha", record.ID, snapshot, record.Presentation, record.Presentation)
			require.NoError(t, err)
			require.Equal(t, tc.state, finished.Task.State)
			if tc.event == sdkaction.EventUnknown {
				require.Equal(t, "observation-lost", finished.Task.UnknownReason)
				require.Equal(t, snapshot.Event.Error.Detail, finished.Presentation.Details)
			}
		})
	}
}

func TestActivitySeparatesUnavailableResultFromKnownSuccess(t *testing.T) {
	service := activityObserverService(t)
	record, err := service.BeginOwnedTask("native:alpha", sdkactivity.Spec{Presentation: navigationPresentation("alpha")}, nil)
	require.NoError(t, err)
	snapshot := resource.ActionSnapshot{
		Event:             resource.ActionEventDTO{Type: sdkaction.EventComplete},
		Terminal:          true,
		ResultUnavailable: true,
	}
	finished, err := recordActivitySnapshot(service, "native:alpha", record.ID, snapshot, record.Presentation, record.Presentation)
	require.NoError(t, err)
	require.Equal(t, "succeeded", finished.Task.State)
	require.Contains(t, finished.Presentation.Details, "result could not be included")
}
