package plugin

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// A host that has no recipe of an issued credential stored does what it did with the credentials that a user enters: this is the
// transcript of a consumer that is given two of them, bound, started, replaced, rebound, unbound, deleted and started again on a host
// that was restarted, as it was recorded on the host before credentials could be issued. The same test, with the same transcript, is
// what that host passed; it makes no call of anything that a recipe is.
func TestAHostThatHasNoRecipeStoredDoesWhatItDidWithTheCredentialsThatAreEntered(t *testing.T) {
	c := newBindingChain(t)
	var transcript []string
	note := func(format string, args ...any) { transcript = append(transcript, fmt.Sprintf(format, args...)) }
	code := func(err error) string {
		var app *apperror.AppError
		switch {
		case err == nil:
			return "ok"
		case errors.As(err, &app):
			return app.Code
		}
		return "error"
	}

	note("start with nothing bound: %s", code(c.start("conn-1")))
	alpha, beta := c.enter("alpha-secret"), c.enter("beta-secret")
	listed, err := c.pm.StoredCredentials().List(t.Context(), credentialPluginID)
	require.NoError(t, err)
	for _, info := range listed {
		note("listed: %s %s", info.Type, info.Status)
	}
	c.set("conn-1", alpha)
	c.set("conn-2", beta)
	note("bound conn-1: %d, conn-2: %d", len(c.bindings("conn-1")), len(c.bindings("conn-2")))
	note("start conn-1: %s, conn-2: %s", code(c.start("conn-1")), code(c.start("conn-2")))
	note("check conn-1: %s", c.check("conn-1"))
	note("check conn-2: %s", c.check("conn-2"))

	revision, err := c.pm.StoredCredentials().Replace(t.Context(), credentialPluginID, alpha, tokenMaterial("alpha-two"))
	note("replace alpha: %s, revision %d", code(err), revision)
	note("check conn-1: %s", c.check("conn-1"))

	c.set("conn-1", beta)
	note("check conn-1 before the restart of the connection: %s", c.check("conn-1"))
	note("stop conn-1: %s, start conn-1: %s", code(c.stop("conn-1")), code(c.start("conn-1")))
	note("check conn-1: %s", c.check("conn-1"))

	_, err = c.pm.ClearCredentialBinding(c.hostContext(), credentialPluginID, "conn-2", api, BindingApplyNow)
	note("unbind conn-2: %s", code(err))
	note("bound conn-1: %d, conn-2: %d", len(c.bindings("conn-1")), len(c.bindings("conn-2")))
	note("delete alpha: %s", code(c.pm.StoredCredentials().Delete(t.Context(), credentialPluginID, alpha)))
	listed, err = c.pm.StoredCredentials().List(t.Context(), credentialPluginID)
	require.NoError(t, err)
	note("listed after the delete: %d", len(listed))

	next := c.restart()
	note("start conn-1 after a restart: %s", code(next.start("conn-1")))
	note("check conn-1: %s", next.check("conn-1"))
	note("start conn-2 after a restart: %s", code(next.start("conn-2")))

	require.Equal(t, []string{
		"start with nothing bound: UNAUTHORIZED",
		"listed: credbind.token/v1 ready",
		"listed: credbind.token/v1 ready",
		"bound conn-1: 1, conn-2: 1",
		"start conn-1: ok, conn-2: ok",
		"check conn-1: ok:1:3f8ad42d6dc5",
		"check conn-2: ok:1:d40ab4efae8a",
		"replace alpha: ok, revision 2",
		"check conn-1: ok:2:6dbf677c023a",
		"check conn-1 before the restart of the connection: ok:2:6dbf677c023a",
		"stop conn-1: ok, start conn-1: ok",
		"check conn-1: ok:1:d40ab4efae8a",
		"unbind conn-2: ok",
		"bound conn-1: 1, conn-2: 0",
		"delete alpha: ok",
		"listed after the delete: 1",
		"start conn-1 after a restart: ok",
		"check conn-1: ok:1:d40ab4efae8a",
		"start conn-2 after a restart: UNAUTHORIZED",
	}, transcript)
}
