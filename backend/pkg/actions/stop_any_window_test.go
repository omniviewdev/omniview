package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// A run goes on when the window that started it closes, before its plugin was ready or after, and another window of the host stops it once.
func TestAnotherWindowStopsARunWhoseWindowClosed(t *testing.T) {
	for name, early := range map[string]bool{"while it runs": false, "before it was ready": true} {
		t.Run(name, func(t *testing.T) {
			sent, ready := make(chan struct{}), make(chan struct{})
			stopped := make(chan struct{})
			service, _, provider, _ := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(ctx context.Context, out chan<- actionStreamEvent) error {
				close(sent)
				<-ready
				out <- actionStreamEvent{Type: sdkaction.EventReady}
				select {
				case <-stopped:
					out <- actionStreamEvent{Type: sdkaction.EventCancelled}
				case <-ctx.Done():
				}
				return ctx.Err()
			})
			controller, ok := service.controller.(pageStreamController)
			require.True(t, ok)
			first, second := &commandTestWindow{id: 1}, &commandTestWindow{id: 2}
			realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
				add(first)
				add(second)
			}))
			records, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil, hostactivity.WithHostWindows(realm))
			require.NoError(t, err)
			controller.hub.SetRecorder(NewRecorder(records, nil, nil))
			t.Cleanup(func() {
				controller.hub.Runs().StopAll()
				require.NoError(t, records.Shutdown())
			})
			windows := invocation.NewAuthenticatedWindows(realm)
			service = NewService(controller, windows, nil, NewHostCatalog())
			call := func(window application.Window) context.Context {
				return invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
			}

			request := pageLaneRequestJSON(t, nil)
			answered := make(chan error, 1)
			go func() {
				_, runErr := service.Run(call(first), "p1", laneRun, request)
				answered <- runErr
			}()
			receiveConsentTest(t, sent)
			if early {
				first.closing(nil)
				close(ready)
			} else {
				close(ready)
				require.NoError(t, receiveConsentTest(t, answered))
				first.closing(nil)
			}
			requireOneState(t, records, "running")

			front := hostactivity.FrontendService{Service: records, Realm: windows}
			id := records.Snapshot().Records[0].ID
			_, err = front.RequestCancellation(call(second), id)
			require.Error(t, err)
			for range 2 {
				_, err = front.StopRun(call(second), id)
				require.NoError(t, err)
			}
			require.Equal(t, id, receiveConsentTest(t, provider.stops))
			require.Empty(t, provider.stops)
			close(stopped)
			requireOneState(t, records, "cancelled")
			require.Equal(t, hostactivity.StoppedByPerson, records.Snapshot().Records[0].Presentation.Details)
		})
	}
}
