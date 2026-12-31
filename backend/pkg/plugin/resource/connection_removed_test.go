package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// removals is who is told of removed connections: what it heard, and whether the profile lock was held when it did.
type removals struct {
	mu             sync.Mutex
	gone, saved    []string
	goneUnderLock  []bool
	savedUnderLock []bool
	fail           error
}

func hearRemovals(ctrl *controller) *removals {
	r := &removals{}
	locked := func(pluginID string) bool {
		if !ctrl.profileLocks.plugin(pluginID).TryLock() {
			return true
		}
		ctrl.profileLocks.plugin(pluginID).Unlock()
		return false
	}
	ctrl.OnConnectionRemoved(func(pluginID, connectionID string) func() error {
		held := locked(pluginID)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.gone, r.goneUnderLock = append(r.gone, connectionID), append(r.goneUnderLock, held)
		return func() error {
			writing := locked(pluginID)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.saved, r.savedUnderLock = append(r.saved, connectionID), append(r.savedUnderLock, writing)
			return r.fail
		}
	})
	return r
}

func (r *removals) heard() ([]string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.gone...), append([]string(nil), r.saved...)
}

// waitingBinder is a credential binder that waits, as one does while a keychain dialog is open.
type waitingBinder struct {
	*binderHook
	entered, release chan struct{}
}

func (b *waitingBinder) ForgetCredentialBindings(context.Context, string, string) {
	b.entered <- struct{}{}
	<-b.release
}

func manualConnection(t *testing.T, h *bindingHarness, id, endpoint string) {
	t.Helper()
	_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, profileTestConnection(id, endpoint), nil)
	require.NoError(t, err)
}

// What is shared of a connection ends before its id can be used again, whatever the credential cleanup waits for.
func TestARemovalIsToldBeforeAnythingThatCanWait(t *testing.T) {
	h := newBindingHarness(t)
	binder := &waitingBinder{binderHook: newBinderHook(h), entered: make(chan struct{}), release: make(chan struct{})}
	h.ctrl.SetCredentialSources(binder)
	manualConnection(t, h, "route", "one")
	heard := hearRemovals(h.ctrl)

	removed := make(chan error, 1)
	go func() { removed <- h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "route") }()
	<-binder.entered
	gone, saved := heard.heard()
	assert.Equal(t, []string{"route"}, gone, "told while the keychain is waited for")
	assert.Equal(t, []string{"route"}, saved)
	manualConnection(t, h, "route", "another")
	close(binder.release)
	require.NoError(t, <-removed)
	gone, _ = heard.heard()
	assert.Equal(t, []string{"route"}, gone, "the replacement is not removed with it")
	assert.Equal(t, []bool{true}, heard.goneUnderLock, "told before the lock that a replacement waits for is let go")
	assert.Equal(t, []bool{false}, heard.savedUnderLock, "written with no lock of the controller held")
}

// The connections that the host stops holding are told, and no other change.
func TestOnlyAConnectionThatIsGoneIsToldAsRemoved(t *testing.T) {
	native := profileTestConnection("native", "file")
	h := newBindingHarness(t, native)
	manualConnection(t, h, "removed", "one")
	manualConnection(t, h, "reset", "two")
	heard := hearRemovals(h.ctrl)

	renamed := profileTestConnection("removed", "one")
	renamed.Name = "another name"
	_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, renamed, nil)
	require.NoError(t, err)
	_, err = h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, profileTestConnection("native", "override"), nil)
	require.NoError(t, err)
	_, err = h.ctrl.ResetConnectionProfile(testInvocationContext(), failurePlugin, "native")
	require.NoError(t, err)
	gone, _ := heard.heard()
	assert.Empty(t, gone, "a rename, and a reset that leaves the source's connection")

	require.NoError(t, h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "removed"))
	result, err := h.ctrl.ResetConnectionProfile(testInvocationContext(), failurePlugin, "reset")
	require.NoError(t, err)
	require.Equal(t, "absent", result.Profile.Source)
	gone, saved := heard.heard()
	assert.Equal(t, []string{"removed", "reset"}, gone)
	assert.Equal(t, gone, saved)
}

func TestARemovalThatCouldNotBeWrittenSaysSo(t *testing.T) {
	h := newBindingHarness(t)
	manualConnection(t, h, "route", "one")
	heard := hearRemovals(h.ctrl)
	heard.fail = errors.New("disk")

	err := h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "route")

	var failure *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, "RESET_REQUIRED", failure.Code)
	assert.Equal(t, "Connection profile changed but what was shared about it could not be removed from the disk. The host tries again.", failure.Message)
	listed, err := h.ctrl.ListConnections(testInvocationContext(), failurePlugin)
	require.NoError(t, err)
	assert.False(t, slices.ContainsFunc(listed, func(c types.Connection) bool { return c.ID == "route" }), "the connection is removed all the same")
}
