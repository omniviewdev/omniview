package devtools

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// The host puts a prefix before the JSON of an error it passes on (where it failed, `plugin lifecycle reload: {...}`); the summary says why, not where.
func TestSummaryReadsAnErrorTheHostPrefixed(t *testing.T) {
	failure := apperror.New(apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to initialize plugin RPC",
		"The plugin started, but its process did not complete the handshake with Omniview.")
	const words = "Failed to initialize plugin RPC: The plugin started, but its process did not complete the handshake with Omniview."

	assert.Equal(t, words, summary("plugin lifecycle reload: "+failure.Error()))
	assert.Equal(t, words, summary("managed plugin startup: "+failure.Error()))
	assert.Equal(t, `{"ok":true}`, summary(`{"ok":true}`), "a line of JSON that is no error of the host is kept")
	assert.Equal(t, `the literal {"a": 1} is wrong`, summary(`the literal {"a": 1} is wrong`))
}

// A failure is said of a plugin that no dev server runs. An action that left the dev server running (its build failed, its backend did not come up) leaves the
// dev server's own state to say why; if something other than the service stops it later, the plugin is stopped, not failed with a reason the developer fixed.
func TestAFailureOfAnActionThatLeftTheDevServerRunningIsNotKept(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "ui", "resource"))
	host.states["p"] = ready("p", "g1")
	host.fail["rebuild"] = errors.New("exit status 1")
	service, _ := newService(t, host)

	_, err := service.Rebuild(context.Background(), "p")
	require.Error(t, err)

	host.set(func(h *fakeHost) {
		delete(h.states, "p")
		stopped := h.plugins["p"]
		stopped.Phase = "Stopped"
		h.plugins["p"] = stopped
	})
	plugin, err := service.Get("p")
	require.NoError(t, err)
	assert.Equal(t, PhaseStopped, plugin.Phase)
	assert.Empty(t, plugin.Error)
}
