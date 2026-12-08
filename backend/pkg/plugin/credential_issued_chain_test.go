package plugin

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The chained issuer of credential_issued_child_test.go, a real process that takes an input through the SDK, with the consumer that the
// issued tests have, and the host between them: the recipe names a credential that a person entered for the issuer's plugin, the host reads
// it, hands the issuer a reference to it for the one call, and serves the consumer what the issuer made of it.

// session enters a credential of the issuer's own type for its plugin, as a person does, and returns its ID.
func (ic *issuedChain) session(text string) credentialhost.CredentialID {
	ic.t.Helper()
	id, err := ic.pm.StoredCredentials().Create(ic.t.Context(), credentialIssuerPluginID, NewCredential{
		Type: credentialIssuerSessionType, Label: "a session", Material: material(map[string]string{"token": text}),
	})
	require.NoError(ic.t, err)
	return id
}

// replaceSession replaces what the credential holds, as a person does.
func (ic *issuedChain) replaceSession(id credentialhost.CredentialID, text string) {
	ic.t.Helper()
	_, err := ic.pm.StoredCredentials().Replace(ic.t.Context(), credentialIssuerPluginID, id, material(map[string]string{"token": text}))
	require.NoError(ic.t, err)
}

// chainedRecipe makes a recipe of the consumer's that the chained issuer makes over the session, and returns its ID.
func (ic *issuedChain) chainedRecipe(session credentialhost.CredentialID) credentialhost.CredentialID {
	ic.t.Helper()
	id, err := ic.pm.IssuedCredentials().Create(ic.t.Context(), credentialPluginID, NewIssuedCredential{
		IssuerPlugin: credentialIssuerPluginID, Issuer: credentialIssuerChained, Candidate: "ttl60s", Label: "the chained",
		Inputs: map[string]credentialhost.CredentialID{credentialIssuerInput: session},
	})
	require.NoError(ic.t, err)
	return id
}

// awaitServed checks the connection until the consumer is served a lease, and returns it. The backstop is only what fails the test.
func (ic *issuedChain) awaitServed(connection string) (uint64, string) {
	ic.t.Helper()
	deadline := time.Now().Add(issuedBackstop)
	for {
		if result := ic.check(connection); strings.HasPrefix(result, "ok:") {
			return leaseOf(ic.t, result)
		}
		if time.Now().After(deadline) {
			require.FailNow(ic.t, "the consumer was not served a lease")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// requireNoSessionLeaked requires that none of the texts, nor a token that the issuer made of one, is in what the host logged.
func (ic *issuedChain) requireNoSessionLeaked(texts ...string) {
	ic.t.Helper()
	var seen []string
	for _, record := range ic.cf.sink.Records() {
		seen = append(seen, fmt.Sprint(record.Message, record.Fields))
	}
	all := strings.Join(seen, "\n")
	require.NotContains(ic.t, all, "chain.", "no token of the issuer is logged")
	for _, text := range texts {
		require.NotContains(ic.t, all, text, "and no credential that it read is")
	}
}

// A recipe whose issuer takes an input is served what the issuer made of the credential that the recipe names, which the issuer is served
// once for the issue: connections that ask at once make one issue.
func TestARecipeOfAnIssuerThatTakesAnInputIsServedWhatTheIssuerMadeOfItAndTenChecksMakeOneIssue(t *testing.T) {
	ic := newIssuedChain(t)
	session := ic.session("good-session")
	id := ic.chainedRecipe(session)
	ic.bindAndStart(id, "conn-1", "conn-2")

	results := ic.checkAll("conn-1", "conn-2", "conn-1", "conn-2", "conn-1", "conn-2", "conn-1", "conn-2", "conn-1", "conn-2")

	issues := ic.issues()
	require.Len(t, issues, 1, "the issuer was asked once, for ten")
	require.Equal(t, credentialDigest([]byte("good-session")), issues[0].fields["session"], "and was served the credential that the recipe names")
	require.Equal(t, "true", issues[0].fields["silent"])
	require.Equal(t, "3600", issues[0].fields["max_ttl"], "with the cap of the recipe: a credential that was entered has no end")
	for _, result := range results {
		_, digest := leaseOf(t, result)
		require.Equal(t, served("chain.good-session."+issues[0].fields["op"]), digest, "every connection is served what the issuer made")
	}
	require.Len(t, ic.calls(), 1)
	ic.requireNoSessionLeaked("good-session")
}

// The credential that a recipe reads is deleted: the lease is withdrawn at once, the plugin that reads it is told, the recipe is stopped
// with the words of what it waits for, and the issuer is not asked again. The way out is another credential and a recipe over it that the
// connection is bound to.
func TestTheCredentialThatARecipeReadsIsDeletedAndTheLeaseIsWithdrawnTheRecipeIsStoppedAndAnotherRecipeServesTheConnection(t *testing.T) {
	ic := newIssuedChain(t)
	session := ic.session("good-session")
	id := ic.chainedRecipe(session)
	ic.bindAndStart(id, "conn-1")
	first := ic.take("conn-1")
	require.NoError(t, first.err)
	_, watching := ic.watch("conn-1")

	require.NoError(t, ic.pm.StoredCredentials().Delete(t.Context(), credentialIssuerPluginID, session))

	require.Equal(t, credential.StatusUnbound, watching.next().Status, "the plugin that reads the lease is told that it is gone, at once")
	require.Equal(t, "err:credential-required", ic.check("conn-1"), "and is told that the credential is required, as for any that is not there")
	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Failure: IssuedFailureInputGone, Input: credentialIssuerInput}, ic.leaseState(id),
		"the recipe is kept, and says what it waits for")
	require.Len(t, ic.issues(), 1, "the issuer is not asked for a credential that is gone")
	listed, err := ic.pm.IssuedCredentials().List(t.Context(), credentialPluginID)
	require.NoError(t, err)
	require.Equal(t, map[string]credentialhost.CredentialID{credentialIssuerInput: session}, listed[0].Inputs, "and still names it")

	again := ic.session("another-session")
	next := ic.chainedRecipe(again)
	ic.bindAndStart(next, "conn-2")
	_, digest := ic.awaitServed("conn-2")
	require.Equal(t, served("chain.another-session."+ic.issues()[1].fields["op"]), digest, "a recipe over another credential is served")
	ic.requireNoSessionLeaked("good-session", "another-session")
}

// The service that the issuer signs in to rejects the credential: the issuer says so by naming the input, the host reports the lease that it
// read rejected, so that the credential needs attention, and the recipe is not parked: it waits for the credential, and the issuer is not
// asked again for a credential that needs attention.
func TestACredentialThatTheServiceRejectsNeedsAttentionAndTheIssuerIsNotAskedAgainForIt(t *testing.T) {
	ic := newIssuedChain(t)
	rejected := ic.session(credentialIssuerRejectedSession + "token")
	id := ic.chainedRecipe(rejected)
	ic.bindAndStart(id, "conn-1")

	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"), "a sign-in is needed, as the plugin is told for any recipe that needs a person")

	info, err := ic.pm.StoredCredentials().Info(t.Context(), credentialIssuerPluginID, rejected)
	require.NoError(t, err)
	require.Equal(t, CredentialNeedsAttention, info.Status, "the credential that the service rejected needs attention")
	require.Equal(t, IssuedLease{State: IssuedLeaseIssuing, Failure: IssuedFailureInputSignIn, Input: credentialIssuerInput}, ic.leaseState(id),
		"and the recipe is not parked: it waits for the credential")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"))
	require.Len(t, ic.issues(), 1, "the issuer is not asked again")
	ic.requireNoSessionLeaked(credentialIssuerRejectedSession)
}

// The credential that needs attention is replaced, and the recipe is attempted at once, and not at the end of its backoff, with the
// credential that replaced it: the recipe finds that it is no longer in need of attention before it asks the issuer. A consumer that
// holds a Watch is told of the lease that is made.
func TestARecipeWaitsForTheCredentialThatNeedsAttentionAndIsServedOnceItIsReplaced(t *testing.T) {
	ic := newIssuedChain(t)
	rejected := ic.session(credentialIssuerRejectedSession + "token")
	id := ic.chainedRecipe(rejected)
	ic.bindAndStart(id, "conn-1")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"))
	_, watching := ic.watch("conn-1")

	ic.replaceSession(rejected, "good-session")

	for told := watching.next(); told.Status != credential.StatusActive; told = watching.next() {
		require.Equal(t, credential.StatusIssuing, told.Status, "the watch is told that the recipe is issued, and then of the lease")
	}
	_, digest := ic.awaitServed("conn-1")
	require.Len(t, ic.issues(), 2, "the replacement made one more issue")
	require.Equal(t, served("chain.good-session."+ic.issues()[1].fields["op"]), digest, "with the credential that replaced it")
	require.Equal(t, IssuedLeaseActive, ic.leaseState(id).State)
	ic.requireNoSessionLeaked("good-session", credentialIssuerRejectedSession)
}

// A credential that the issuer cannot use at all parks the recipe as one that the issuer refused, and the credential's replacement starts
// the recipe at once.
func TestACredentialThatTheIssuerRefusesParksTheRecipeAndItsReplacementStartsItAtOnce(t *testing.T) {
	ic := newIssuedChain(t)
	malformed := ic.session(credentialIssuerMalformedSession + "token")
	id := ic.chainedRecipe(malformed)
	ic.bindAndStart(id, "conn-1")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"))
	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Failure: IssuedFailureRefused}, ic.leaseState(id), "the issuer refused what it read for good")
	issued := len(ic.issues())
	require.Equal(t, 1, issued)

	ic.replaceSession(malformed, "better-session")

	_, digest := ic.awaitServed("conn-1")
	require.Len(t, ic.issues(), issued+1, "the replacement made one issue")
	require.Equal(t, served("chain.better-session."+ic.issues()[issued].fields["op"]), digest)
	ic.requireNoSessionLeaked("better-session", credentialIssuerMalformedSession)
}
