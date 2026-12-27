package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// clientNaming is a plugin that names its clients: a start answers as told, and a read of the state says what runs.
type clientNaming struct {
	*mockProvider

	answer  types.ConnectionStatus
	failure error
	running types.ConnectionStatus
	// unread fails the read of the state.
	unread error
	// limited says whether the last read of the state had a time limit of its own.
	limited bool
}

func (p *clientNaming) GetConnectionStatus(ctx context.Context, _ string) (types.ConnectionStatus, error) {
	until, bounded := ctx.Deadline()
	p.limited = bounded && time.Until(until) <= healthProbeTimeout
	return p.running, p.unread
}

// newClientNaming is a registered plugin whose first start answers client "1".
func newClientNaming(t *testing.T) (*controller, *recordingEmitter, *clientNaming) {
	t.Helper()
	ctrl, emitter := newTestControllerWithEmitter(t)
	plugin := &clientNaming{mockProvider: &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return resource.Catalog{Provider: "connections", Revision: "inventory", Types: []resource.ResourceType{}, Coverage: resource.Coverage{Kind: "complete", Paths: []string{}}}, nil
		},
	}, answer: answeredBy("1"), running: answeredBy("1")}
	plugin.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return plugin.answer, plugin.failure
	}
	registerMockPlugin(ctrl, "p1", plugin)
	return ctrl, emitter, plugin
}

func answeredBy(id string) types.ConnectionStatus {
	status := lockScopeConnected("a")
	status.ClientID = id
	return status
}

// refusedTo is a status that is a failure, of the client id.
func refusedTo(id string) types.ConnectionStatus {
	return types.ConnectionStatus{Connection: &types.Connection{ID: "a"}, Status: types.ConnectionStatusUnauthorized, ClientID: id}
}

// toldOff counts the statuses other than CONNECTED that the windows were told.
func toldOff(emitter *recordingEmitter) int {
	off := 0
	for _, event := range emitter.EventsWithKey(EventConnectionStatus) {
		if payload, ok := event.Data[0].(ConnectionStatusPayload); ok && payload.Status != "CONNECTED" {
			off++
		}
	}
	return off
}

// A start answer can be lost, or come from a client that another has replaced since. Nothing of a live connection is ended
// for either: the plugin is asked which client runs.
func TestAStartAnswerThatIsNotOfTheHeldClientEndsNothingThatRuns(t *testing.T) {
	lost := errors.New("the transport lost the answer")
	overtaken := resource.NewError("CANCELLED", "Connection is stopping.")
	stopped := types.ConnectionStatus{Connection: &types.Connection{ID: "a"}, Status: types.ConnectionStatusDisconnected}
	for name, c := range map[string]struct {
		answer  types.ConnectionStatus
		failure error
		running types.ConnectionStatus
		unread  error
		// off says that the start answers that no client is connected.
		off bool
		// ended counts the changes of client that the start makes, and failed says that it fails.
		ended  int
		failed bool
		// next is the client that the host holds after it: a start that answers it changes nothing.
		next string
	}{
		"the answer of a start is lost": {failure: lost, running: answeredBy("1"), next: "1"},
		"a start that was overtaken":    {failure: overtaken, running: answeredBy("1"), next: "1"},
		"a refused login of the running client": {
			failure: resource.NewError("UNAUTHORIZED", ""), running: answeredBy("1"), ended: 1, failed: true,
		},
		"a late answer of the client before":          {answer: answeredBy("0"), running: answeredBy("1"), next: "1"},
		"a late failure, after another client":        {failure: lost, running: answeredBy("2"), ended: 1, next: "2"},
		"a late failure status of the client before":  {answer: refusedTo("0"), running: answeredBy("1"), next: "1"},
		"another client":                              {answer: answeredBy("2"), running: answeredBy("2"), ended: 1, next: "2"},
		"another client, and the read says none runs": {answer: answeredBy("2"), running: stopped, off: true, ended: 1},
		"another client, and the state is not read":   {answer: answeredBy("2"), unread: lost, ended: 1, next: "2"},
		"a lost answer, and the state is not read":    {failure: lost, running: answeredBy("1"), unread: lost, ended: 1, failed: true},
		"a lost answer, and the read of the state hangs": {
			failure: lost, unread: context.DeadlineExceeded, ended: 1, failed: true,
		},
		"a failure, and no client runs": {failure: lost, running: stopped, ended: 1, failed: true},
		"a plugin that names none":      {answer: answeredBy(""), running: answeredBy(""), next: "1"},
		"a failure of a plugin that names none": {
			failure: lost, running: answeredBy(""), ended: 1, failed: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, emitter, plugin := newClientNaming(t)
			var changes int
			ctrl.SetConnectionChangeHook(func(string, string) func() { changes++; return nil })
			_, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
			require.NoError(t, err)
			require.Equal(t, 1, changes)

			plugin.answer, plugin.failure, plugin.running, plugin.unread = c.answer, c.failure, c.running, c.unread
			status, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
			require.Equal(t, 1+c.ended, changes, "changes of client")
			if c.unread != nil || c.off {
				require.True(t, plugin.limited, "the read of the state has no limit of its own")
			}
			if c.off {
				require.NoError(t, err)
				require.Equal(t, types.ConnectionStatusDisconnected, status.Status)
				return
			}
			if c.failed {
				require.Error(t, err)
				require.Equal(t, 1, toldOff(emitter))
				return
			}
			require.NoError(t, err)
			require.Equal(t, types.ConnectionStatusConnected, status.Status)
			require.Zero(t, toldOff(emitter), "the live connection is told as off")

			plugin.answer, plugin.failure, plugin.running, plugin.unread = answeredBy(c.next), nil, answeredBy(c.next), nil
			_, err = ctrl.StartConnection(testInvocationContext(), "p1", "a")
			require.NoError(t, err)
			require.Equal(t, 1+c.ended, changes, "the host holds another client")
		})
	}
}

// The start that makes a client can lose its answer too: the host holds no client yet, and asks all the same.
func TestALostAnswerOfTheStartThatMadeTheClientIsAskedFor(t *testing.T) {
	ctrl, emitter, plugin := newClientNaming(t)
	var changes int
	ctrl.SetConnectionChangeHook(func(string, string) func() { changes++; return nil })
	plugin.failure = errors.New("the transport lost the answer")

	status, err := ctrl.StartConnection(testInvocationContext(), "p1", "a")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
	require.True(t, ctrl.connectionStarted("p1", "a"))
	require.Len(t, emitter.EventsWithKey(EventConnectionStatus), 1)

	plugin.failure = nil
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "a")
	require.NoError(t, err)
	require.Equal(t, 1, changes, "the client that the lost answer was of is held")
}
