package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// drainingChildMode makes the child of the broker tests also a resource plugin with one streaming action.
const drainingChildMode = "draining"

const (
	drainConnection = "cluster"
	// runLogSecret is a line of the log as the plugin wrote it, and runLogShown as the host shows it.
	runLogSecret = "password=hunter2"
	runLogShown  = "password=[REDACTED]"
)

type drainEvent = sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]

func drainDescriptor() sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: "drain", Label: "Drain", Description: "Empties a node.", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectWrite,
		Streaming: true, Presentation: &sdkaction.Presentation{Agent: new(false)},
	}
}

func drainRun(state resourcev2.ActivityState, message string) *resourcev2.ActivityRun {
	run := &resourcev2.ActivityRun{
		Phases: []resourcev2.ActivityPhase{{ID: "evict", Title: "Evict", State: state}},
		Log:    []string{runLogSecret},
	}
	// More than the contract holds: the SDK of the plugin cuts it.
	for group := range 30 {
		id := fmt.Sprintf("group-%d", group)
		run.Groups = append(run.Groups, resourcev2.ActivityGroup{ID: id, Title: id, State: state, Total: 40})
		for item := range 40 {
			run.Items = append(run.Items, resourcev2.ActivityItem{ID: fmt.Sprintf("%s/%d", id, item), Group: id, Title: "Pod", State: resourcev2.ActivityWaiting})
		}
	}
	last := &run.Items[len(run.Items)-1]
	last.State, last.Reason, last.Message = state, "DisruptionBudget", message
	return run
}

// drainingPlugin runs in the child process.
func drainingPlugin() *resourceplugin.GRPCPlugin {
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	if err != nil {
		panic(err)
	}
	provider, err := resourcev2.NewController(resourcev2.Config[string]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			revision, bindErr := resourcev2.BindCatalogRevision(epoch, "one")
			return resourcev2.Catalog{
				Provider: "nodes-provider", Revision: revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Types: []resourcev2.ResourceType{},
			}, bindErr
		},
		Lifecycle: &resourcev2.Lifecycle[string]{
			LoadConnections: func(context.Context) ([]sdktypes.Connection, error) {
				return []sdktypes.Connection{{ID: drainConnection, Name: "Production"}}, nil
			},
			CreateClient:  func(context.Context, sdktypes.Connection) (*string, error) { return new("client"), nil },
			DestroyClient: func(context.Context, *string) error { return nil },
			CheckConnection: func(_ context.Context, connection sdktypes.Connection, _ *string) (sdktypes.ConnectionStatus, error) {
				return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusConnected, Connection: &connection}, nil
			},
		},
		ConnectionActions: &resourcev2.ConnectionActionRegistration[string]{
			Actions: []sdkaction.Descriptor{drainDescriptor()},
			StreamAction: func(ctx context.Context, _ *string, _ resourcev2.ActionRequest, events chan<- drainEvent) error {
				for _, event := range []drainEvent{
					{Type: sdkaction.EventReady},
					{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Drain", Run: drainRun(resourcev2.ActivityBlocked, "Waits\nfor payments")}},
					{Type: sdkaction.EventComplete, Activity: &resourcev2.ActivityPresentation{Title: "Drained", Run: drainRun(resourcev2.ActivityDone, "Evicted")}},
				} {
					select {
					case events <- event:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			},
		},
	})
	if err != nil {
		panic(err)
	}
	return &resourceplugin.GRPCPlugin{Impl: provider}
}

// requireMaskedLog fails unless the page of the run is told the line without its credential, which is nowhere in the answer.
func requireMaskedLog(t *testing.T, told hostactivity.RunDetail) {
	t.Helper()
	require.Equal(t, []string{runLogShown}, told.Run.Log)
	data, err := json.Marshal(told)
	require.NoError(t, err)
	require.NotContains(t, string(data), runLogSecret)
}

// requireNowhereElse fails when the log line is in a file of the host's state or in what the records say.
func requireNowhereElse(t *testing.T, dir string, told ...any) {
	t.Helper()
	for _, value := range told {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NotContains(t, string(data), runLogSecret)
		require.NotContains(t, string(data), runLogShown)
	}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil && (strings.Contains(string(data), runLogSecret) || strings.Contains(string(data), runLogShown)) {
			t.Errorf("%s holds a line of the log", path)
		}
		return err
	}))
}

// A plugin without any resource imports a file, in a process of its own: it reports the task, and the page reads how the run stands.
func TestAnImportOfAnotherProcessTellsHowItsRunStands(t *testing.T) {
	dir := t.TempDir()
	state, err := appstate.New(appstate.WithRoot(dir))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, state.Close()) })
	service, err := hostactivity.NewService(state.RootDir(), nil)
	require.NoError(t, err)
	manager := activityBrokerManager(service)
	child := startActivityBrokerChild(t, "supported")
	require.NoError(t, manager.bindActivities("importer", child.backend))

	importing := func(state resourcev2.ActivityState) resourcev2.ActivityPresentation {
		return resourcev2.ActivityPresentation{Title: "Import orders.csv", Run: &resourcev2.ActivityRun{
			Phases: []resourcev2.ActivityPhase{{ID: "write", Title: "Write", State: state}},
			Items:  []resourcev2.ActivityItem{{ID: "812", Title: "Row 812", State: resourcev2.ActivityFailed, Reason: "InvalidDate", Message: "no\x1b[31m such\tdate"}},
			Log:    []string{runLogSecret},
		}}
	}
	began := child.call(t, "begin", sdkactivity.BeginTaskRequest{Spec: sdkactivity.Spec{Presentation: importing(resourcev2.ActivityWaiting)}}, false)
	first, ok := service.Run(began.ID)
	require.True(t, ok)
	replied := child.call(t, "report", sdkactivity.ReportTaskRequest{ID: began.ID, Presentation: importing(resourcev2.ActivityRunning)}, false)
	got, _ := service.Run(began.ID)
	require.Greater(t, got.Revision, first.Revision)
	require.Equal(t, resourcev2.ActivityRunning, got.Run.Phases[0].State)
	require.Equal(t, "no such date", got.Run.Items[0].Message)
	requireMaskedLog(t, got)
	finished := child.call(t, "finish", sdkactivity.FinishTaskRequest{ID: began.ID, State: "failed"}, false)
	require.NoError(t, service.Shutdown())
	manager.retireActivities("importer")
	requireNowhereElse(t, dir, service.Snapshot(), began, replied, finished)

	reopened, err := hostactivity.NewService(state.RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Shutdown()) })
	kept, ok := reopened.Run(began.ID)
	require.True(t, ok)
	require.Equal(t, got.Run.Items, kept.Run.Items)
	require.Empty(t, kept.Run.Log)
}

// The same members come over the events of a streaming action: the activity of the action has the run, and what observes the action has not.
func TestAStreamedActionOfAnotherProcessTellsHowItsRunStands(t *testing.T) {
	dir := t.TempDir()
	state, err := appstate.New(appstate.WithRoot(dir))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, state.Close()) })
	service, err := hostactivity.NewService(state.RootDir(), nil)
	require.NoError(t, err)
	ctrl := hostresource.NewController(testLogger(t), nil, appstate.NewTestService(t).PluginStore, invocation.NewBoundary(activityBrokerRegistrar{}))
	ctrl.Run(t.Context())
	recorded, ok := ctrl.(interface{ SetRecorder(actions.Recorder) })
	require.True(t, ok)
	recorded.SetRecorder(actions.NewRecorder(service, nil, nil))

	brokered, ok := ctrl.(interface{ SetBroker(*actions.Broker) })
	require.True(t, ok)
	var meanwhile func()
	brokered.SetBroker(actions.NewBroker(borrowedRunApprover{asked: make(chan access.Confirmation, 1), meanwhile: &meanwhile}))

	child := startActivityBrokerChild(t, drainingChildMode)
	meta := config.PluginMeta{ID: "nodes", Name: "Nodes"}
	ctrl.OnPluginInit(meta.ID, meta)
	require.NoError(t, ctrl.OnPluginStart(meta.ID, meta, child.backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop(meta.ID, meta)) })
	ctx := invocation.HostContext(t.Context())
	_, err = ctrl.LoadConnections(ctx, meta.ID)
	require.NoError(t, err)
	_, err = ctrl.StartConnection(ctx, meta.ID, drainConnection)
	require.NoError(t, err)

	descriptor := drainDescriptor()
	begun, err := ctrl.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
		PluginID: meta.ID, Presentation: resourcev2.ActivityPresentation{Title: "Drain node-1"},
		Request: resourcev2.ActionRequest{
			Route: resourcev2.AccessRoute{Connection: drainConnection}, Action: descriptor.ID, ExpectedDescriptor: &descriptor, Input: noInput(),
		},
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return service.Snapshot().Records[0].FinishedAt != ""
	}, 10*time.Second, 10*time.Millisecond)
	record := service.Snapshot().Records[0]
	require.Equal(t, begun.ID, record.ID)
	require.Equal(t, "succeeded", record.Task.State)
	require.NotNil(t, record.Run)
	got, ok := service.Run(begun.ID)
	require.True(t, ok)
	require.Len(t, got.Run.Groups, 30)
	require.LessOrEqual(t, len(got.Run.Items), resourcev2.MaxActivityItems)
	require.Equal(t, 30*40, len(got.Run.Items)+int(got.Run.MoreItems))
	requireMaskedLog(t, got)
	require.NoError(t, service.Shutdown())
	requireNowhereElse(t, dir, service.Snapshot())
}
