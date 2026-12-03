package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A user who saved a binding for the next start, and then asks for the same binding to apply now, has the connection that still runs
// on the old one started again, and is told that it was: the result is restarted, as it is for a new binding, and not unchanged, and
// the windows are told. Once the connection runs on the binding, asking again changes nothing. A clear is the same: saved for the next
// start and asked again to apply now, it starts the connection again, and the failure of that start is in the result.
func TestAUserWhoSavedABindingForTheNextStartAndAsksForItToApplyNowHasTheConnectionRestartedAndIsToldSo(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	const conn = "conn-1"
	plugin := credentialPluginID
	one, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "one", "secret-1"))
	require.NoError(t, err)
	two, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "two", "secret-2"))
	require.NoError(t, err)
	bind := func(id CredentialInfo, apply BindingApplyMode) CredentialBindingResult {
		t.Helper()
		result, bindErr := c.svc.SetCredentialBinding(ctx, plugin, conn, api, string(id.ID), apply)
		require.NoError(t, bindErr)
		return result
	}
	unbind := func(apply BindingApplyMode) CredentialBindingResult {
		t.Helper()
		result, unbindErr := c.svc.ClearCredentialBinding(ctx, plugin, conn, api, apply)
		require.NoError(t, unbindErr)
		return result
	}
	saved := CredentialBindingResult{Result: BindingResultNextStart}

	require.Equal(t, saved, bind(one, BindingApplyModeNextStart))
	require.NoError(t, c.start(conn))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check(conn))
	require.Equal(t, saved, bind(two, BindingApplyModeNextStart), "the binding is saved for the next start")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check(conn), "and the connection runs on the one that it had")
	require.Equal(t, 1, clientsOf(c.plugin(), conn))
	require.Len(t, c.told(EventCredentialBindingChanged), 2)

	require.Equal(t, CredentialBindingResult{Result: BindingResultRestarted}, bind(two, BindingApplyModeNow),
		"asked for the saved binding to apply now, the connection is started again, and that is what the result says")
	require.Equal(t, 2, clientsOf(c.plugin(), conn))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check(conn), "on the binding that was saved")
	require.Len(t, c.told(EventCredentialBindingChanged), 3, "and the windows are told, as they are of any restart")

	require.Equal(t, CredentialBindingResult{Result: BindingResultUnchanged}, bind(two, BindingApplyModeNow),
		"the connection runs on the binding now, so that asking again changes nothing")
	require.Equal(t, 2, clientsOf(c.plugin(), conn))
	require.Len(t, c.told(EventCredentialBindingChanged), 3, "and nothing is told")

	require.Equal(t, saved, unbind(BindingApplyModeNextStart), "a clear that is saved for the next start")
	cleared := unbind(BindingApplyModeNow)
	require.Equal(t, BindingResultRestarted, cleared.Result, "starts the connection again when it is asked to apply now")
	require.NotNil(t, cleared.Restart, "and the start fails for want of a credential, which the result says")
	require.Equal(t, "UNAUTHORIZED", cleared.Restart.Code)
	require.Len(t, c.told(EventCredentialBindingChanged), 5, "and the windows are told of the clear that was saved and of the one that restarted")
}
