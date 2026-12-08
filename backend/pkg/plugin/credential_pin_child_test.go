package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// The pin of a binding (credential_pin.go) with a real consumer process and the real controller: the plugin tells the host the server that
// its connection points at, and takes its credential when it starts, as the Kubernetes plugin does.

func TestAConnectionThatWasPointedAtAnotherServerDoesNotStartAndBindingTheCredentialAgainApprovesTheNewServer(t *testing.T) {
	const first, second = "https://one.example.test:6443", "https://two.example.test:6443"
	target := filepath.Join(t.TempDir(), "target")
	pointAt := func(server string) { require.NoError(t, os.WriteFile(target, []byte(server), 0o600)) }
	pointAt(first)
	t.Setenv(credentialChildTargetEnv, target)
	c := newBindingChain(t)
	id := c.enter("secret-1")
	c.set("conn-1", id)

	require.NoError(t, c.start("conn-1"), "the first start of the connection is served, and pins the server that the plugin reported")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))
	require.NoError(t, c.stop("conn-1"))
	require.NoError(t, c.start("conn-1"), "and so is a start of the connection that points at it still")
	require.NoError(t, c.stop("conn-1"))

	pointAt(second)
	err := c.start("conn-1")
	requireCode(t, "CREDENTIAL_TARGET_MISMATCH", err)
	require.NotContains(t, err.Error(), "example.test", "the refusal says nothing of either server")

	c.set("conn-1", id)
	require.NoError(t, c.start("conn-1"), "binding the credential again approves the server that the connection points at now")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))
	require.NoError(t, c.stop("conn-1"))

	pointAt(first)
	next := c.restart()
	requireCode(t, "CREDENTIAL_TARGET_MISMATCH", next.start("conn-1"))
	pointAt(second)
	require.NoError(t, next.start("conn-1"), "the pin is kept when the host starts again, and it is the one that the person approved")
}

// An issuer that attests an audience decides alone which servers its credential may be sent to, with two real processes and the real
// controller: a connection that reports a server within it is served, one that was pointed at another is refused at its start, and
// nothing is pinned, because the issuer says the audience again with each lease.
func TestAnIssuedCredentialIsServedToAConnectionWithinItsAudienceAndRefusedToOneThatWasPointedElsewhere(t *testing.T) {
	const within, elsewhere = "https://one.example.test:6443", "https://two.example.test:6443"
	dir := t.TempDir()
	audience, target := filepath.Join(dir, "audience"), filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(audience, []byte(within+"\n"), 0o600))
	require.NoError(t, os.WriteFile(target, []byte(within), 0o600))
	t.Setenv(credentialIssuerAudienceEnv, audience)
	t.Setenv(credentialChildTargetEnv, target)
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")

	ic.bindAndStart(id, "conn-1")
	revision, _ := leaseOf(t, ic.check("conn-1"))
	require.NotZero(t, revision, "a connection that reports a server within the audience is served")
	require.NoError(t, ic.stop("conn-1"))

	require.NoError(t, os.WriteFile(target, []byte(elsewhere), 0o600))
	err := ic.start("conn-1")
	requireCode(t, "CREDENTIAL_AUDIENCE_MISMATCH", err)
	require.NotContains(t, err.Error(), "example.test", "the refusal says nothing of either server")
	require.Contains(t, err.Error(), "not valid for the server", "and says that it is the issuer's credential that is not valid for it")
	require.Len(t, ic.issues(), 1, "the lease that was refused is the one that the issuer made, and no other was asked for")

	view, err := ic.records.OwnerView(t.Context(), credentialPluginID)
	require.NoError(t, err)
	summaries, err := view.List(t.Context(), credentialstore.KindBinding)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	require.Equal(t, "1", summaries[0].Meta["format"], "nothing was pinned")
}

// A person binds the credential of a connection that runs once more, to apply it now, after the connection was pointed at another
// server: the connection is stopped and started again on the binding, and the start that follows is served and pins the server that the
// person approved. The restart is a start like any other: its first use of the binding records the pin while the change that asked for
// the restart is still the caller, and it is not refused for it.
func TestBindingTheCredentialOfARunningConnectionAgainToApplyItNowRestartsItAndPinsTheServerItPointsAtNow(t *testing.T) {
	const first, second = "https://one.example.test:6443", "https://two.example.test:6443"
	target := filepath.Join(t.TempDir(), "target")
	pointAt := func(server string) { require.NoError(t, os.WriteFile(target, []byte(server), 0o600)) }
	pointAt(first)
	t.Setenv(credentialChildTargetEnv, target)
	c := newBindingChain(t)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	require.NoError(t, c.start("conn-1"), "the first start pins the first server")

	pointAt(second)
	outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, id, BindingApplyNow)

	require.NoError(t, err)
	require.Equal(t, BindingRestarted, outcome.Applied, "the credential is the same, and the change still restarts the connection that runs")
	require.NoError(t, outcome.Restart, "the start is served: it pins the server that the person approved, and is not refused while the change is its caller")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))

	require.NoError(t, c.stop("conn-1"))
	pointAt(first)
	requireCode(t, "CREDENTIAL_TARGET_MISMATCH", c.start("conn-1"))
}

// A person who bound the credential again for the next start, and then asks again to apply it now, finds the connection still on the set
// of the first change, which the change ended though it binds the same credential: the second ask restarts it, as it would a connection
// that runs on another credential.
func TestAskingAgainToApplyABindingNowRestartsAConnectionThatRunsOnASetThatAChangeEnded(t *testing.T) {
	const first, second = "https://one.example.test:6443", "https://two.example.test:6443"
	target := filepath.Join(t.TempDir(), "target")
	pointAt := func(server string) { require.NoError(t, os.WriteFile(target, []byte(server), 0o600)) }
	pointAt(first)
	t.Setenv(credentialChildTargetEnv, target)
	c := newBindingChain(t)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	require.NoError(t, c.start("conn-1"), "the first start pins the first server")
	pointAt(second)
	c.set("conn-1", id) // For the next start: the connection runs on, on the set that this change ended.

	outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, id, BindingApplyNow)

	require.NoError(t, err)
	require.Equal(t, BindingRestarted, outcome.Applied, "the table is as it was asked, and asking again to apply it now restarts the connection all the same")
	require.NoError(t, outcome.Restart)
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "and the restart pins the server that the person approved")
}
