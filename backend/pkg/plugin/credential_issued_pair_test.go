package plugin

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// The credentials that a plugin issues, end to end: the consumer and the issuer are real processes that serve the credential
// capability through the SDK, and the host between them is the manager, the controller and a real store (credential_issued_child_test.go).
// What a test waits for is an event or a state, with a long backstop that no verdict depends on.

const issuedBackstop = 60 * time.Second

// bindAndStart binds the recipe to the connections, and starts them.
func (ic *issuedChain) bindAndStart(id credentialhost.CredentialID, connections ...string) {
	ic.t.Helper()
	for _, connection := range connections {
		ic.set(connection, id)
		require.NoError(ic.t, ic.start(connection))
	}
}

// checkAll checks the connections at once, and returns what each came to, in the order of the connections.
func (ic *issuedChain) checkAll(connections ...string) []string {
	ic.t.Helper()
	results := make([]string, len(connections))
	failures := make([]error, len(connections))
	var wg sync.WaitGroup
	for i, connection := range connections {
		wg.Add(1)
		go func() {
			defer wg.Done()
			checked, err := ic.ctrl.CheckConnection(ic.hostContext(), credentialPluginID, connection)
			results[i], failures[i] = checked.Details, err
		}()
	}
	wg.Wait()
	for _, err := range failures {
		require.NoError(ic.t, err)
	}
	return results
}

// killIssuer ends the process of the issuer, and returns when the host has found out: the issuer has no bind.
func (ic *issuedChain) killIssuer() {
	ic.t.Helper()
	pids := pidsIn(ic.t, ic.issuerPids)
	require.NotEmpty(ic.t, pids)
	killProcess(pids[len(pids)-1])
	require.Eventually(ic.t, func() bool {
		_, bound := ic.issuerProcess()
		return !bound
	}, issuedBackstop, 5*time.Millisecond, "the host finds out that the issuer is gone")
}

// issuesFor is the issues that asked for the candidate.
func (ic *issuedChain) issuesFor(candidate string) []auditLine {
	ic.t.Helper()
	var asked []auditLine
	for _, line := range ic.issues() {
		if line.fields["key"] == candidate {
			asked = append(asked, line)
		}
	}
	return asked
}

// requireNothingLeaked requires that nothing of what the issuer made, and no sentence of it, is in what the host logged, or in what
// the host's calls returned (the errors that the callers give).
func (ic *issuedChain) requireNothingLeaked(returned ...error) {
	ic.t.Helper()
	var seen []string
	for _, record := range ic.cf.sink.Records() {
		seen = append(seen, fmt.Sprint(record.Message, record.Fields))
	}
	for _, err := range returned {
		if err != nil {
			seen = append(seen, err.Error())
		}
	}
	all := strings.Join(seen, "\n")
	require.NotContains(ic.t, all, credentialCanary, "no sentence of the issuer is told")
	require.NotContains(ic.t, all, "fake.", "and no token of it is")
	require.NotContains(ic.t, all, credentialRenewalStateCanary, "and nothing of the private state that renews a lease")
}

// answeringIssuer lets the issuer make its lease, and then answers with an error of the class that it is given for the candidates it
// names, as the SDK's client does for a lease that it refuses to hand over, or for a plugin that it cannot reach.
type answeringIssuer struct {
	issuerClient
	answers map[string]codes.Code
}

func (a answeringIssuer) Issue(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
	result, err := a.issuerClient.Issue(ctx, request)
	code, answers := a.answers[request.CandidateKey]
	if err != nil || !answers {
		return result, err
	}
	if lease, ok := result.(credential.IssuedLease); ok {
		lease.Material.Wipe()
	}
	return nil, status.Error(code, "")
}

func TestAConnectionBoundToARecipeIsServedWhatTheIssuerMadeAndTheIssuerIsAskedOnceAndSilently(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")

	first := ic.check("conn-1")
	again := ic.check("conn-1")

	revision, digest := leaseOf(t, first)
	issues := ic.issues()
	require.Len(t, issues, 1, "the issuer was asked once, for the two checks")
	require.Len(t, ic.calls(), 1, "and was asked for nothing else")
	require.Equal(t, "true", issues[0].fields["silent"], "silently: the start of a connection is not a person's request")
	require.Equal(t, "3600", issues[0].fields["max_ttl"], "with the cap of the recipe, which is an hour when the recipe has none")
	require.Len(t, issues[0].fields["op"], 32, "under an operation ID of its own")
	require.Equal(t, served(issues[0].token()), digest, "what the consumer reads is what the issuer made")
	againRevision, againDigest := leaseOf(t, again)
	require.Equal(t, revision, againRevision)
	require.Equal(t, digest, againDigest, "and it is the same lease the second time")
	ic.requireNothingLeaked()
}

func TestConnectionsBoundToOneRecipeAreServedOneLeaseWhenTheyAskAtOnce(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1", "conn-2")

	results := ic.checkAll("conn-1", "conn-2", "conn-1", "conn-2", "conn-1", "conn-2", "conn-1", "conn-2", "conn-1", "conn-2")

	_, digest := leaseOf(t, results[0])
	for _, result := range results {
		_, got := leaseOf(t, result)
		require.Equal(t, digest, got, "all of them were served what the issuer made")
	}
	require.Len(t, ic.issues(), 1, "and the issuer was asked once, for ten")
	require.Equal(t, served(ic.issues()[0].token()), digest)
}

func TestALeaseIsReplacedBeforeItEndsAndExpiresOnceTheIssuerIsGone(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a lease of six seconds is replaced, and ends, in its own time")
	}
	ic := newIssuedChain(t)
	id := ic.recipe("ttl6s")
	ic.bindAndStart(id, "conn-1")
	first := ic.take("conn-1")
	require.NoError(t, first.err)
	snapshot, watching := ic.watch("conn-1")
	require.Equal(t, credential.StatusActive, snapshot.Status, "the watch begins with the lease that was served")

	renewed := watching.next()

	require.Equal(t, credential.StatusActive, renewed.Status)
	require.Greater(t, renewed.Revision, first.revision, "the plugin is told of a replacement")
	got := ic.take("conn-1")
	require.NoError(t, got.err)
	require.GreaterOrEqual(t, got.revision, renewed.Revision)
	require.NotEqual(t, first.digest, got.digest, "which is another token")

	require.NoError(t, ic.pm.UnloadPlugin(credentialIssuerPluginID), "the issuer is stopped, which the manager does not recover from, as it does a crash")
	expired := false
	for range 6 {
		next := watching.next()
		if next.Status == credential.StatusExpired {
			expired = true
			break
		}
		require.Equal(t, credential.StatusActive, next.Status, "a replacement that landed before the issuer was gone")
	}
	require.True(t, expired, "the lease ends, as the plugin is told, when nothing replaces it")
	require.Error(t, ic.take("conn-1").err, "and nothing is served for it")
	ic.requireNothingLeaked()
}

// The renewal that the host asks of an issuer is the SDK's call, with what the issuer gave with the lease: its private state, which is
// how a renewal knows what it extends and which nothing else of the lease carries. The issuer here reads its candidate from the state
// and counts its generation in it, and makes nothing of a renewal that is asked without it.
func TestTheRenewalOfALeaseGivesTheIssuerThePrivateStateItGaveWithTheLeaseAndTheCallIsTheOneThatItIsToldOf(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	backend := issuedBackend{processOf: ic.pm.credentialBinds.processOf, logger: ic.pm.logger}
	recipe := credentialhost.Recipe{
		Issuer: credential.IssuerRef{Plugin: credentialIssuerPluginID, Issuer: credentialIssuerName}, Type: credential.TypeBearer,
		Candidate: "renew6s", MaxTTL: 0,
	}
	issued, err := backend.Issue(t.Context(), credentialhost.IssueCall{Recipe: recipe, Operation: "an-issue", MaxTTL: time.Hour})
	require.NoError(t, err)
	require.True(t, issued.Renewable)
	require.Equal(t, "key=renew6s;gen=1", string(issued.State), "the issuer keeps what it needs to renew in the state that it gives with the lease")

	renewed, err := backend.Renew(t.Context(), credentialhost.RenewCall{
		Recipe: recipe, Operation: "a-renewal", MaxTTL: time.Hour, Handle: bytes.Repeat([]byte{7}, 16), Revision: 7, State: bytes.Clone(issued.State),
	})

	require.NoError(t, err, "the issuer renews what its state names")
	calls := ic.calls()
	require.Len(t, calls, 2)
	require.Equal(t, "renew", calls[1].call)
	require.Equal(t, map[string]string{
		"key": "renew6s", "generation": "1", "revision": "7", "silent": "true", "max_ttl": "3600", "op": "a-renewal",
	}, calls[1].fields, "it was asked silently, for the revision that was served and the cap of the recipe, under an operation of its own")
	require.Equal(t, "fake.renew6s.a-renewal", string(renewed.Material["token"]), "and what it made is the renewed lease")
	require.Equal(t, "key=renew6s;gen=2", string(renewed.State), "with the state that it counts the next renewal from")
}

// A lease that the issuer says can be renewed is extended in place, not replaced: the plugin is told of a newer revision of the lease that
// it holds, which keeps its handle, and the issuer is asked once, for the revision that was served, with the state that it gave.
func TestARenewableLeaseIsExtendedInPlaceBeforeItEndsAndThePluginIsToldOfTheNewRevision(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: a lease of six seconds is renewed in its own time")
	}
	ic := newIssuedChain(t)
	id := ic.recipe("renew6s")
	ic.bindAndStart(id, "conn-1")
	first := ic.take("conn-1")
	require.NoError(t, first.err)
	_, watching := ic.watch("conn-1")

	renewed := watching.next()

	require.Equal(t, credential.StatusActive, renewed.Status)
	require.Greater(t, renewed.Revision, first.revision, "the plugin is told of a newer revision")
	got := ic.take("conn-1")
	require.NoError(t, got.err)
	require.GreaterOrEqual(t, got.revision, renewed.Revision)
	require.Equal(t, first.handle, got.handle, "of the lease that it holds: a renewal keeps its handle")
	require.NotEqual(t, first.digest, got.digest, "which has the token that the renewal made")
	require.Len(t, ic.issues(), 1, "and nothing was issued again")
	calls := ic.calls()
	require.Len(t, calls, 2)
	renewal := calls[1]
	require.Equal(t, "renew", renewal.call)
	require.Equal(t, "renew6s", renewal.fields["key"], "the issuer read the candidate from its own state, which the host gave back")
	require.Equal(t, "1", renewal.fields["generation"])
	require.Equal(t, strconv.FormatUint(first.revision, 10), renewal.fields["revision"], "for the revision that was served")
	require.Equal(t, "true", renewal.fields["silent"])
	require.Equal(t, served(renewal.token()), got.digest, "and what is served is what the renewal made")
	ic.requireNothingLeaked()
}

func TestARejectedLeaseIsIssuedOnceMoreAndAReplacementRejectedTooMeansTheRecipeNeedsAttention(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	first := ic.take("conn-1")
	require.NoError(t, first.err)
	_, watching := ic.watch("conn-1")

	require.NoError(t, ic.reject("conn-1", first))

	require.Equal(t, credential.StatusIssuing, watching.next().Status, "the plugin is told that another lease is coming")
	require.Equal(t, credential.StatusActive, watching.next().Status)
	require.Len(t, ic.issues(), 2, "a rejected lease is issued once more")
	second := ic.take("conn-1")
	require.NoError(t, second.err)
	require.NotEqual(t, first.digest, second.digest)
	require.Equal(t, served(ic.issues()[1].token()), second.digest, "and what is served is what the second issue made")

	require.NoError(t, ic.reject("conn-1", second))

	require.Equal(t, credential.StatusNeedsInteraction, watching.next().Status,
		"a replacement that is rejected at once is not another issue: attention is needed")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"))
	require.Len(t, ic.issues(), 2, "and the issuer is not asked for a lease that a person has to look at")
	ic.requireNothingLeaked()
}

func TestAnIssuerThatIsStoppedLeavesTheCachedLeaseServedAndRefusesAStartUntilItIsLoadedAgain(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	_, digest := leaseOf(t, ic.check("conn-1"))
	ic.set("conn-2", id)

	require.NoError(t, ic.pm.UnloadPlugin(credentialIssuerPluginID))

	_, still := leaseOf(t, ic.check("conn-1"))
	require.Equal(t, digest, still, "the lease that the host holds is served while the issuer is not running")
	err := ic.start("conn-2")
	requireCode(t, apperror.CodeCredentialIssuerUnavailable, err)
	require.NotContains(t, err.Error(), "fake.")
	require.Len(t, ic.issues(), 1, "and the issuer was not asked")

	_, err = ic.pm.LoadPlugin(credentialIssuerPluginID, nil)
	require.NoError(t, err)
	require.NoError(t, ic.start("conn-2"), "the start is accepted once the issuer is serving")
	_, again := leaseOf(t, ic.check("conn-2"))
	require.Equal(t, digest, again, "and is served the lease that the host holds: nothing was issued again")
	require.Len(t, ic.issues(), 1)
}

func TestAnIssuerThatCrashesIsRecoveredAndTheLeaseThatTheHostHeldIsStillTheOneThatIsServed(t *testing.T) {
	t.Parallel()
	skipCrashRecovery(t)
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	_, digest := leaseOf(t, ic.check("conn-1"))

	ic.killIssuer()

	_, still := leaseOf(t, ic.check("conn-1"))
	require.Equal(t, digest, still, "the lease that the host holds is served while the issuer is gone")
	require.Eventually(t, func() bool {
		_, bound := ic.issuerProcess()
		return bound && ic.pm.pluginKnown(credentialIssuerPluginID)
	}, issuedBackstop, 10*time.Millisecond, "the manager recovers the issuer, and has its record again")
	ic.set("conn-2", id)
	require.NoError(t, ic.start("conn-2"), "and a connection that starts afterwards is accepted")
	_, again := leaseOf(t, ic.check("conn-2"))
	require.Equal(t, digest, again, "and served the same lease: nothing was issued again")
	require.Len(t, ic.issues(), 1)
	require.Len(t, pidsIn(t, ic.issuerPids), 2, "by an issuer that is another process")
}

func TestAStartIsRefusedAsUnavailableWhenTheIssuerIsNotLoaded(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.set("conn-1", id)

	next := ic.restart()
	t.Cleanup(next.pm.credentialBinds.closeIssued)

	err := next.start("conn-1")
	requireCode(t, apperror.CodeCredentialIssuerUnavailable, err)
	require.Empty(t, ic.calls(), "and no issuer was asked for anything")
}

func TestAStartIsRefusedAsACredentialThatCannotBeUsedWhenTheIssuerNoLongerDeclaresWhatTheRecipeNames(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	view, err := ic.records.HostView(t.Context())
	require.NoError(t, err)
	id := credentialhost.CredentialID(issuedIDPrefix + "DROPPEDDROPPEDDROPPEDDROPPED")
	require.NoError(t, ic.pm.IssuedCredentials().write(t.Context(), view, id, issuedMeta{
		typeID: credential.TypeBearer, label: "the dropped one", created: time.Now(), issuerPlugin: credentialIssuerPluginID,
		issuer: "dropped", key: "ttl60s", maxTTL: 0,
	}))
	ic.set("conn-1", id)

	requireCode(t, "CREDENTIAL_UNUSABLE", ic.start("conn-1"))

	require.Empty(t, ic.calls())
}

// A lease that the host refuses, and a call that fails, serve nothing, and nothing that the issuer said or made is anywhere that a
// person or a log could read it.
func TestALeaseThatTheHostRefusesServesNothingAndIsToldAsACredentialThatCannotBeIssuedNow(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	ic.bindAndStart(ic.recipe("short"), "conn-1")
	ic.bindAndStart(ic.recipe("overlong"), "conn-2")

	require.Equal(t, "err:Unavailable", ic.check("conn-1"), "a lease that is shorter than the host serves")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-2"),
		"and one that the issuer's own SDK refused for its life, which it tells as data loss since plugin-sdk v0.32.1 (it told Internal before), as the host's client always has: refused for good, so the recipe needs attention")
	require.Len(t, ic.issues(), 2)
	ic.requireNothingLeaked()
}

func TestAnIssuerThatFailsWithASentenceIsToldAsUnavailableAndTheSentenceIsToldNowhere(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	ic.wrapIssuer(func(inner issuerClient) issuerClient {
		return answeringIssuer{issuerClient: inner, answers: map[string]codes.Code{"ttl3s": codes.Unavailable}}
	})
	ic.bindAndStart(ic.recipe("fail-internal"), "conn-1")
	ic.bindAndStart(ic.recipe("ttl3s"), "conn-2")

	require.Equal(t, "err:Unavailable", ic.check("conn-1"), "a failure that may end is told as one that may")
	require.Equal(t, "err:Unavailable", ic.check("conn-2"), "and so is a plugin that cannot be reached")
	require.Len(t, ic.issues(), 2)
	ic.requireNothingLeaked()
}

func TestAResultThatTheSDKRefusedParksTheRecipeAtTheFirstFailureAndDoesNotTouchAnother(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	ic.wrapIssuer(func(inner issuerClient) issuerClient {
		return answeringIssuer{issuerClient: inner, answers: map[string]codes.Code{"ttl6s": codes.DataLoss}}
	})
	ic.bindAndStart(ic.recipe("ttl6s"), "conn-1")
	ic.bindAndStart(ic.recipe("ttl60s"), "conn-2")

	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"), "a lease that the SDK refused: the recipe needs attention")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"), "and still does")
	require.Len(t, ic.issuesFor("ttl6s"), 1, "after the first failure, with no other attempt")
	_, digest := leaseOf(t, ic.check("conn-2"))
	require.Equal(t, served(ic.issuesFor("ttl60s")[0].token()), digest, "and what a recipe needs does not touch another's")
	ic.requireNothingLeaked()
}

func TestAnIssuerThatNeedsAPersonOrAccessToBeGrantedIsToldAsSuch(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	for connection, candidate := range map[string]string{"conn-1": "fail-signin", "conn-2": "fail-access"} {
		ic.bindAndStart(ic.recipe(candidate), connection)
	}

	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"), "a person is needed")
	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"))
	require.Len(t, ic.issuesFor("fail-signin"), 1, "and the issuer is not asked again for a recipe that waits for one")
	require.Equal(t, "err:PermissionDenied", ic.check("conn-2"), "access is to be granted")
	ic.requireNothingLeaked()
}

// A caller that gives up while the issuer works does not end the issue: the lease that lands serves the next caller, and the issuer
// was asked once.
func TestACallerThatGivesUpWhileTheIssuerWorksDoesNotEndTheIssue(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("slow")
	ic.bindAndStart(id, "conn-1")
	ctx, cancel := context.WithCancel(ic.hostContext())
	defer cancel()
	left := make(chan struct{})
	go func() {
		defer close(left)
		_, _ = ic.ctrl.CheckConnection(ctx, credentialPluginID, "conn-1")
	}()
	require.Eventually(t, func() bool {
		lines, err := ic.readCalls()
		return err == nil && len(lines) == 1
	}, issuedBackstop, 5*time.Millisecond, "the issue reaches the issuer")

	cancel()
	select {
	case <-left:
	case <-time.After(issuedBackstop):
		require.Fail(t, "the caller that gave up was not released")
	}
	require.NoError(t, os.WriteFile(ic.gate, nil, 0o600), "the issuer makes its lease")

	_, digest := leaseOf(t, ic.check("conn-1"))

	require.Len(t, ic.issues(), 1, "the issue that was in flight is the one that served, and none was started for the caller")
	require.Equal(t, served(ic.issues()[0].token()), digest)
}

func TestTheUninstallOfTheIssuerErasesTheRecipesThatNameItAndTheConnectionIsToldThatTheCredentialIsRequired(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	require.NoError(t, ic.take("conn-1").err)
	_, watching := ic.watch("conn-1")

	require.NoError(t, ic.records.OnPluginUninstalled(t.Context(), credentialIssuerPluginID))

	listed, err := ic.pm.IssuedCredentials().List(t.Context())
	require.NoError(t, err)
	require.Empty(t, listed, "the recipes that named the issuer are gone")
	require.Equal(t, credential.StatusUnbound, watching.next().Status, "and the plugin that watched one is told")
	require.Equal(t, "err:credential-required", ic.check("conn-1"))
}

// Each plugin agrees the extensions of the role that it declares and no others: the issuer the audience and the consumer the target. A plugin
// names the presentation of declarations whatever it declares, so both agree that.
func TestOnlyAPluginThatDeclaresIssuersNegotiatesTheIssuerFeature(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	agree := func(client *credential.PluginClient) []protocol.Feature {
		agreed, err := client.Negotiate(t.Context(), credentialOffer())
		require.NoError(t, err, "the host has one offer, and a second is told what the first agreed")
		return agreed
	}
	issuer, ok := requireBoundCredential(t, ic.pm, credentialIssuerPluginID).client.(*credential.PluginClient)
	require.True(t, ok, "the issuer's client is the SDK's")

	require.Equal(t, []protocol.Feature{
		protocol.FeatureAudience, protocol.FeatureAWSCredentials, protocol.FeatureHostCallback, protocol.FeatureIssuers,
		protocol.FeatureLeaseInputs, protocol.FeatureMaterial, protocol.FeatureParameters, protocol.FeaturePresentation, protocol.FeatureRevocationHandle,
	}, agree(issuer), "a plugin that declares an issuer agrees the feature, the audience that it may name, the parameters that it takes, the inputs of a revocation and the handle that it revokes by")
	require.Equal(t, []protocol.Feature{
		protocol.FeatureAWSCredentials, protocol.FeatureHostCallback, protocol.FeatureMaterial, protocol.FeaturePresentation, protocol.FeatureSlots,
		protocol.FeatureTarget,
	}, agree(ic.sdk), "and one that declares none does not, and agrees the target that a consumer reports")

	_, err := ic.pm.IssuedCredentials().Create(t.Context(), NewIssuedCredential{
		IssuerPlugin: credentialPluginID, Issuer: credentialIssuerName, Candidate: "ttl60s", Label: "the consumer is no issuer",
	})
	var invalid *IssuedCredentialError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, IssuedReasonIssuer, invalid.Reason, "so that a plugin that declares none is never asked to issue")
	_, err = ic.pm.IssuedCredentials().Create(t.Context(), NewIssuedCredential{
		IssuerPlugin: credentialIssuerPluginID, Issuer: credentialIssuerName, Candidate: "absent", Label: "the issuer does not offer it",
	})
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, IssuedReasonCandidate, invalid.Reason, "and a candidate is checked against what the issuer offers")
}

func TestTheIssuedCredentialChainLeavesNoGoroutineBehindOnceItsPluginsAreUnloaded(t *testing.T) {
	before := goroutinesByCreator()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	require.NoError(t, ic.take("conn-1").err)
	ic.watch("conn-1")

	require.NoError(t, ic.stop("conn-1"))
	require.NoError(t, ic.pm.UnloadPlugin(credentialPluginID))
	require.NoError(t, ic.pm.UnloadPlugin(credentialIssuerPluginID))
	ic.pm.credentialBinds.closeIssued()

	requireGoroutinesBackTo(t, before, "the chain has ended", append(credentialBindCreators(), "credentialhost")...)
}

// A binding that was cleared for the next start of a running connection leaves its lease while the connection runs, and the stop of the
// connection ends it: the set that was attached holds nothing that a running connection serves. Nothing is asked of the issuer for it again.
func TestStoppingARunningConnectionWhoseBindingWasClearedForItsNextStartEndsTheLease(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	_, digest := leaseOf(t, ic.check("conn-1"))
	outcome, err := ic.pm.ClearCredentialBinding(ic.hostContext(), credentialPluginID, "conn-1", api, BindingApplyAtNextStart)
	require.NoError(t, err)
	require.Equal(t, BindingSavedForNextStart, outcome.Applied)
	require.Equal(t, IssuedLeaseActive, ic.leaseState(id).State, "the running connection still holds the lease")
	_, still := leaseOf(t, ic.check("conn-1"))
	require.Equal(t, digest, still, "and is served it")

	_, err = ic.ctrl.StopConnection(ic.hostContext(), credentialPluginID, "conn-1")
	require.NoError(t, err)

	require.Equal(t, IssuedLeaseIdle, ic.leaseState(id).State, "the stop ends the lease")
	require.False(t, ic.pm.IssuedCredentials().Cache().State(credentialPluginID, id).Entry)
	require.Len(t, ic.issues(), 1, "and the issuer was asked for nothing more")
}
