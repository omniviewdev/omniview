package exec

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

const (
	fixturePlugin     = "fixture-plugin"
	fixtureConnection = "connection"
)

// aConnectionTheHostHolds is the host's record of the connection a session is opened on.
type aConnectionTheHostHolds struct{ hostresource.ConnectionReader }

func (aConnectionTheHostHolds) GetConnection(_ context.Context, _, connectionID string) (sdktypes.Connection, error) {
	return sdktypes.Connection{ID: connectionID, Name: "North"}, nil
}

// pluginFixture is a controller that plugins' providers are put into, where OnPluginStart would.
type pluginFixture struct {
	t    *testing.T
	ctrl *controller
}

func newPluginFixture(t *testing.T) *pluginFixture {
	t.Helper()
	ctrl, ok := NewController(logging.NewNop(), nil, aConnectionTheHostHolds{}).(*controller)
	require.True(t, ok, "NewController returns the controller")
	ctrl.ctx = context.Background()
	return &pluginFixture{t: t, ctrl: ctrl}
}

func (f *pluginFixture) install(pluginID string, provider Provider) {
	f.t.Helper()
	f.ctrl.OnPluginInit(pluginID, config.PluginMeta{})
	f.ctrl.mu.Lock()
	defer f.ctrl.mu.Unlock()
	f.ctrl.clients[pluginID] = provider
	f.ctrl.inChans[pluginID] = make(chan sdkexec.StreamInput, 8) // what a window writes to a shell goes to the plugin by it
}

// frame is a frame of the plugin's stream as the controller gets it.
func (f *pluginFixture) frame(pluginID string, output sdkexec.StreamOutput) {
	f.t.Helper()
	f.ctrl.mu.Lock()
	stream, ok := f.ctrl.streams[pluginID]
	if !ok {
		stream = execProviderStream{ctx: context.Background(), cancel: func() {}, done: make(chan struct{})}
		if f.ctrl.streams == nil {
			f.ctrl.streams = make(map[string]execProviderStream)
		}
		f.ctrl.streams[pluginID] = stream
	}
	f.ctrl.mu.Unlock()
	f.ctrl.dispatchProviderOutput(execProviderOutput{StreamOutput: output, pluginID: pluginID, done: stream.done})
}

func aStdoutFrame(id, text string) sdkexec.StreamOutput {
	return sdkexec.StreamOutput{SessionID: id, Target: sdkexec.StreamTargetStdOut, Data: []byte(text), Signal: sdkexec.StreamSignalNone}
}

func aCloseSignal(id string) sdkexec.StreamOutput {
	return sdkexec.StreamOutput{
		SessionID: id, Target: sdkexec.StreamTargetStdOut, Data: []byte("\nSession closed\n"), Signal: sdkexec.StreamSignalClose,
	}
}

func requireSessionNotFound(t *testing.T, err error) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app, "the host says the session is not found in its own words")
	require.Equal(t, apperror.TypeSessionNotFound, app.Type)
}
