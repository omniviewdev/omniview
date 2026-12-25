package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// stateOf is what a window reads of a listed connection.
func (r *reaching) stateOf(t *testing.T, id string) ConnectionState {
	t.Helper()
	var found ConnectionState
	until(func() bool {
		states, err := r.ctrl.GetAllConnectionStates(testInvocationContext())
		if err != nil {
			return false
		}
		for _, state := range states["plugin"] {
			if state.Connection.ID == id {
				found = state
			}
		}
		return true
	})
	require.Equal(t, id, found.Connection.ID)
	return found
}

// A window that has not dismissed an answered move still has it to tell once a later one is undone before anyone answered it. The next run
// says it too, for a window that was closed meanwhile.
func TestAnUndoneMoveLeavesTheAnsweredOne(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")
	r.untilKept()
	r.says(t, "two", "two")
	named := r.move(t)
	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", named))

	r.says(t, "three", "three")
	require.NotEqual(t, named, r.move(t))
	r.says(t, "two", "two")
	require.False(t, r.moved(t))
	require.Equal(t, named, r.move(t))

	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	again := newReaching(t, restarted, "two")
	again.says(t, "two", "two")
	require.False(t, again.moved(t))
	require.Equal(t, named, again.move(t))
}

// The host says which of its moves it saw for itself: another system behind the same address, or one it could not compare at all.
func TestAMoveSaysWhatTheHostKnowsOfIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	root, err := ctrl.pluginStoreFn("plugin")
	require.NoError(t, err)
	_, err = writeStoreFile(root, connectionTargetsStoreName, []byte("{not json"))
	require.NoError(t, err)
	r := newReaching(t, ctrl, "one")
	r.says(t, "one", "one")

	require.Equal(t, "unchecked", r.stateOf(t, "route").MoveCause)
	name := r.stateOf(t, "route").Connection.Name
	require.Equal(t, "Could not check whether "+name+" is the same cluster.", ctrl.MovedWords("plugin", "route"))

	require.NoError(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
	require.Empty(t, ctrl.MovedWords("plugin", "route"))
	r.says(t, "two", "two")
	require.Empty(t, r.stateOf(t, "route").MoveCause)
	require.Equal(t, name+" now points at another cluster.", ctrl.MovedWords("plugin", "route"))

	// A file written anew after a damaged one still says nothing of a connection that was not listed then: one that something was given to
	// waits, and one that nothing was, a new one as far as anything can say, does not.
	list := func(context.Context) ([]types.Connection, error) {
		other, fresh := targeted("one"), targeted("one")
		other.ID, fresh.ID = "other", "fresh"
		return []types.Connection{targeted("two"), other, fresh}, nil
	}
	restarted, _ := newTestControllerWithEmitter(t)
	restarted.pluginStoreFn = ctrl.pluginStoreFn
	restarted.SetGivenConnections(func(_, connection string) bool { return connection == "other" })
	again := newReaching(t, restarted, "two")
	again.provider.ListConnectionsFunc = list
	_, err = restarted.refreshWatchedConnections(testInvocationContext(), "plugin", again.provider, restarted.plugins["plugin"])
	require.NoError(t, err)
	require.True(t, again.stateOf(t, "other").Moved)
	require.Equal(t, "unchecked", again.stateOf(t, "other").MoveCause)
	require.False(t, again.stateOf(t, "fresh").Moved)
}
