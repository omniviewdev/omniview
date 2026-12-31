package desktop_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// laneHost admits what the boundary admits, and asks no plugin for anything.
type laneHost struct{ boundary *invocation.Boundary }

func (h laneHost) Admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	return h.boundary.Admit(ctx, operation, target)
}

func (laneHost) Finish(context.Context, *error) {}

func (laneHost) Acquire(context.Context, string, resourcev2.AccessRoute) (actions.Source, func(), error) {
	return actions.Source{}, nil, actions.ErrNothingWritten
}

func (laneHost) Log(context.Context, logging.Level, string, ...logging.Field) {}

func (laneHost) PreviewWithholds(context.Context, string, resourcev2.ActionRequest, resourcev2.ResourceType) (func(sdkaction.Preview) []bool, error) {
	return nil, nil
}

type yes struct{ asked []access.Confirmation }

func (y *yes) Approve(_ context.Context, c access.Confirmation) (bool, error) {
	y.asked = append(y.asked, c)
	return true, nil
}

// otherLanes are the parts of the action service that the host lane does not use and a hub lacks.
type otherLanes interface {
	PreviewApply(context.Context, string, resourcev2.ActionRequest) (actions.ApplyPreview, error)
	RunDeleteBatch(context.Context, string, actions.DeleteBatchRequest) (actions.DeleteBatchResult, error)
	RunApply(context.Context, string, actions.ApplyRequest) (sdkactivity.Record, error)
	RunCreate(context.Context, string, actions.CreateRequest) (actions.CreateAnswer, error)
}

type lane struct {
	*actions.Hub
	otherLanes
}

// The host lane plans nothing: a hub's own plan takes what only the resource controller prepares.
func (lane) PlannedForm(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
	return resourcev2.Value{}, nil
}

func (lane) RunPlanned(context.Context, string, resourcev2.ActionRequest) (actions.PlannedOutcome, error) {
	return actions.PlannedOutcome{}, actions.ErrNothingWritten
}

func windowCall(t *testing.T) context.Context {
	t.Helper()
	window := &laneWindow{Window: nil, id: 7}
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.id)
	return ctx
}

type laneWindow struct {
	application.Window
	id uint
}

func (w *laneWindow) ID() uint { return w.id }

func (*laneWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

func TestTheProblemOfAStoppedPluginIsSnoozedThroughTheLane(t *testing.T) {
	r := newRig(t)
	r.registry.Publish(problems.Source{Name: "plugins-of-the-host"}, []problems.Record{{
		Key: "plugin:demo", Severity: severity.Error, Title: "demo stopped", Label: "Stopped", SourceName: "demo", TargetName: "demo",
		Subject: problems.Subject{Kind: problems.SubjectPlugin, Plugin: "demo"},
	}}, nil)
	answer, err := r.service.Search(t.Context(), `{}`)
	require.NoError(t, err)

	activity, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	hub := actions.New(laneHost{boundary: invocation.NewBoundary(nil)}, func(string, actions.ActionSnapshot) {})
	hub.SetRecorder(actions.NewRecorder(activity, nil, nil))
	person := &yes{}
	hub.SetBroker(actions.NewBroker(person))
	catalog := actions.NewHostCatalog()
	t.Cleanup(catalog.Close)
	require.NoError(t, catalog.RegisterHub(desktop.SnoozeEntry(r.service)))
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	service := actions.NewService(lane{Hub: hub}, windows, nil, catalog)
	// The plugin is stopped, which is what the plugins source reports.
	hub.Runs().StopPlugin("demo")

	_, err = service.Run(windowCall(t), "omniview", "host", `{"action":"`+desktop.SnoozeID+`","input":{"id":"`+answer.Rows[0].ID+`"}}`)

	require.NoError(t, err)
	require.Len(t, person.asked, 1)
	require.Contains(t, person.asked[0].Subject.Name, "demo")
	require.Contains(t, person.asked[0].Message, "of plugin demo")
	require.Equal(t, problems.StateSnoozed, r.registry.Snapshot().Records[0].State)
}
