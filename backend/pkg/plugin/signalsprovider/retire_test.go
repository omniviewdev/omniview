package signalsprovider_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/signalsprovider"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksignals "github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// answering is a provider of one signal whose current value is value, so that an answer says which process gave it.
func answering(value float64) *closable {
	provider := newClosable()
	provider.SetCatalog(sdksignals.Catalog{Descriptors: []sdksignals.Descriptor{{
		ID: "load", Kind: sdksignals.KindSeries, Unit: unit.None, Source: hubtest.Source(hubtest.Alpha),
		Applies: sdksignals.Applies{Targets: []sdksignals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
	}}})
	provider.OnQuery(func(_ context.Context, request sdksignals.QueryRequest) (sdksignals.QueryResponse, error) {
		values := make([]float64, len(request.Subjects))
		for i := range values {
			values[i] = value
		}
		return sdksignals.QueryResponse{Frames: []sdksignals.Frame{
			hubtest.NumericFrame(hubtest.Source(hubtest.Alpha), "load", request.Subjects, values, request.Window.Current.At),
		}}, nil
	})
	return provider
}

// reads is a hub over a signals controller, and one current read of one connection made as a window.
type reads struct {
	t       *testing.T
	hub     *signals.Hub
	windows *accesstest.Windows
}

func newReads(t *testing.T, providers signals.Providers) reads {
	t.Helper()
	hub, err := signals.New(signals.Config{Providers: providers, Policy: hubtest.Policy(nil)})
	require.NoError(t, err)
	t.Cleanup(hub.Close)
	return reads{t: t, hub: hub, windows: accesstest.NewWindows()}
}

// value reads the current value of the connection. It is zero when the read has no value.
func (r reads) value(connection string) float64 {
	r.t.Helper()
	answer, err := r.hub.Query(r.t.Context(), r.windows.Principal(), signals.QueryRequest{
		Subjects: []sdksignals.QuerySubject{hubtest.Subject(hubtest.Alpha, connection, "box", "one")},
		Signals:  []string{"load"},
		Window:   sdksignals.ReadWindow{Current: &sdksignals.CurrentRead{At: 1_000_000}},
	})
	if signals.ClassOf(err) == signals.ClassUnavailable {
		return 0
	}
	require.NoError(r.t, err)
	require.Len(r.t, answer.Frames, 1)
	require.Equal(r.t, sdksignals.StatusOK, answer.Frames[0].Meta.Status)
	for _, field := range answer.Frames[0].Fields {
		if field.Name == "load" {
			return field.Numbers[0]
		}
	}
	require.FailNow(r.t, "no value field")
	return 0
}

// Every path by which the manager stops or starts a plugin goes through the wrapper, and after each the hub serves
// nothing it kept from the process before. The process behind the next read is put in the controller itself, without the
// wrapper, so that only the retirement of the path under test can have dropped what the hub kept.
func TestStopCrashRestartAndRollbackRetireTheHub(t *testing.T) {
	paths := map[string]func(plugintypes.Controller) error{
		// A stop, the manager's crash path and the loader's rollback of a failed start all call OnPluginStop.
		"stop, crash and rollback": func(c plugintypes.Controller) error {
			return c.OnPluginStop(hubtest.Alpha, config.PluginMeta{})
		},
		"shutdown": func(c plugintypes.Controller) error {
			return c.OnPluginShutdown(hubtest.Alpha, config.PluginMeta{})
		},
		"restart": func(c plugintypes.Controller) error {
			return c.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, serving(answering(2)))
		},
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				controller := signalsprovider.NewController(logging.NewNop())
				window := newReads(t, controller)
				wrapped := signalsprovider.Retiring(controller, window.hub.Retire)
				first := answering(1)
				require.NoError(t, wrapped.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, serving(first)))
				require.InDelta(t, 1, window.value("a"), 0)
				require.InDelta(t, 1, window.value("a"), 0)
				require.Len(t, first.Queries(), 1, "the second read is served by what the hub kept")

				require.NoError(t, path(wrapped))
				if name != "restart" {
					assert.Zero(t, window.value("a"), "a stopped plugin answers nothing")
					require.NoError(t, controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, serving(answering(2))))
				}

				require.InDelta(t, 2, window.value("a"), 0, "the answer of the process before is not served")
			})
		})
	}
}

// failing is a controller whose lifecycle calls all fail.
type failing struct{ plugintypes.Controller }

var errController = errors.New("the controller failed")

func (failing) OnPluginStart(string, config.PluginMeta, plugintypes.PluginBackend) error {
	return errController
}
func (failing) OnPluginStop(string, config.PluginMeta) error     { return errController }
func (failing) OnPluginShutdown(string, config.PluginMeta) error { return errController }

func TestRetireRunsWhenTheControllersStopFails(t *testing.T) {
	var retired [][2]string
	wrapped := signalsprovider.Retiring(failing{}, func(plugin, connection string) {
		retired = append(retired, [2]string{plugin, connection})
	})

	require.ErrorIs(t, wrapped.OnPluginStart("fixture-plugin", config.PluginMeta{}, backend{}), errController)
	require.ErrorIs(t, wrapped.OnPluginStop("fixture-plugin", config.PluginMeta{}), errController)
	require.ErrorIs(t, wrapped.OnPluginShutdown("other-plugin", config.PluginMeta{}), errController)

	assert.Equal(t, [][2]string{{"fixture-plugin", ""}, {"fixture-plugin", ""}, {"other-plugin", ""}}, retired)
}

// The composed hook retires the changing connection when the change begins and when it is released, leaves every other
// connection alone, and still makes and releases the fence it wraps.
func TestAConnectionChangeRetiresThatConnectionOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		controller := signalsprovider.NewController(logging.NewNop())
		window := newReads(t, controller)
		provider := answering(1)
		require.NoError(t, controller.OnPluginStart(hubtest.Alpha, config.PluginMeta{}, serving(provider)))
		var fenced []string
		hook := signalsprovider.RetiringConnection(func(plugin, connection string) func() {
			fenced = append(fenced, "begin "+plugin+"/"+connection)
			return func() { fenced = append(fenced, "release "+plugin+"/"+connection) }
		}, window.hub.Retire)
		queried := func(connection string) int {
			before := len(provider.Queries())
			window.value(connection)
			return len(provider.Queries()) - before
		}
		require.Equal(t, 1, queried("a"))
		require.Equal(t, 1, queried("b"))

		release := hook(hubtest.Alpha, "a")
		assert.Equal(t, 1, queried("a"), "the change began")
		assert.Zero(t, queried("b"), "the other connection keeps what it has")

		release()
		assert.Equal(t, 1, queried("a"), "what was read during the change is not served after it")
		assert.Zero(t, queried("b"))
		assert.Equal(t, []string{"begin alpha/a", "release alpha/a"}, fenced)

		// A hook that has nothing to release is still retired on release.
		without := signalsprovider.RetiringConnection(func(string, string) func() { return nil }, window.hub.Retire)
		release = without(hubtest.Alpha, "a")
		window.value("a")
		release()
		assert.Equal(t, 1, queried("a"))
	})
}
