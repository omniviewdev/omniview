package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credentials that plugins issue, as the frontend reaches them through the credential service, over a manager whose credential records
// are over a real store and whose plugins' processes are fakes (credential_issued_host_test.go): the issuer is a client that a test scripts.
// What the real SDK and real processes say is tested in credential_service_issued_child_test.go.

// leaseEmitter is the emitter of the windows: it keeps what it is told, in order, and lets a test wait for an event that a goroutine of the
// host tells (the lease cache tells the service from its own). The time that a wait gives is only the backstop that fails the test.
type leaseEmitter struct {
	mu      sync.Mutex
	events  []testEmittedEvent
	arrived chan struct{}
}

func newLeaseEmitter() *leaseEmitter { return &leaseEmitter{arrived: make(chan struct{}, 1)} }

func (e *leaseEmitter) Emit(event string, data ...any) {
	e.mu.Lock()
	e.events = append(e.events, testEmittedEvent{event: event, data: data})
	e.mu.Unlock()
	select {
	case e.arrived <- struct{}{}:
	default:
	}
}

// told is the payloads of the events of the name, in the order in which they were emitted.
func (e *leaseEmitter) told(name string) []any {
	e.mu.Lock()
	defer e.mu.Unlock()
	var payloads []any
	for _, seen := range e.events {
		if seen.event == name && len(seen.data) == 1 {
			payloads = append(payloads, seen.data[0])
		}
	}
	return payloads
}

// names is every event that was emitted, by name, in order.
func (e *leaseEmitter) names() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	names := make([]string, 0, len(e.events))
	for _, seen := range e.events {
		names = append(names, seen.event)
	}
	return names
}

// awaitTold waits until the event of the name was told at least count times, and returns its payloads.
func (e *leaseEmitter) awaitTold(t *testing.T, name string, count int) []any {
	t.Helper()
	backstop := time.After(issuedBackstop)
	for {
		if told := e.told(name); len(told) >= count {
			return told
		}
		select {
		case <-e.arrived:
		case <-backstop:
			t.Fatalf("nothing came of: %s was told %d times", name, count)
		}
	}
}

// issuedGate parks the caller that passes it until the test opens it, and says that it is parked.
type issuedGate struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newIssuedGate() *issuedGate {
	return &issuedGate{entered: make(chan struct{}, 8), release: make(chan struct{}), once: sync.Once{}}
}

func (g *issuedGate) pass() {
	g.entered <- struct{}{}
	<-g.release
}

func (g *issuedGate) open() { g.once.Do(func() { close(g.release) }) }

// issuedService is the service over the host of the scripted issuer, with a recording emitter of its own.
type issuedService struct {
	*issuedHost
	service *CredentialService
	events  *leaseEmitter
}

func newIssuedService(t *testing.T) *issuedService {
	t.Helper()
	host := newIssuedHost(t)
	events := newLeaseEmitter()
	return &issuedService{issuedHost: host, service: NewCredentialService(host.pm, events, &answeringApprover{answer: nil}), events: events}
}

// withIssuer gives the bind of a plugin the issuer calls of the client, as the SDK's client of a plugin that declares an issuer has them.
func (f *issuedHost) withIssuer(plugin string, client issuerClient) {
	f.t.Helper()
	b := &f.pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	process, bound := b.processes[plugin]
	require.True(f.t, bound)
	process.issuer = client
	b.processes[plugin] = process
}

// issuedRequest is a request for a credential that the issuer of the host makes, of the candidate.
func issuedRequest(candidate string) CreateIssuedCredentialRequest {
	return CreateIssuedCredentialRequest{
		IssuerPlugin: issuerOne, Issuer: "k8s", Parameters: IssuedParameters{Candidate: candidate, MaxLeaseSeconds: 0}, Label: "the issued " + candidate,
	}
}

// issue makes a credential through the service for the consumer, and requires that it is made.
func (f *issuedService) issue(candidate string) CredentialInfo {
	f.t.Helper()
	info, err := f.service.CreateIssuedCredential(f.t.Context(), bindingPluginA, issuedRequest(candidate))
	require.NoError(f.t, err)
	return info
}

// leaseState is where the lease of the credential stands, as the list tells it.
func (f *issuedService) leaseState(id credentialhost.CredentialID) IssuedLease {
	f.t.Helper()
	listed, err := f.service.ListCredentials(f.t.Context(), bindingPluginA)
	require.NoError(f.t, err)
	for _, info := range listed {
		if info.ID == id {
			require.NotNil(f.t, info.Issued, "a credential that was issued says so")
			return info.Issued.Lease
		}
	}
	require.FailNow(f.t, "the credential is not listed", string(id))
	return IssuedLease{}
}

// takeLease asks the lease cache for the credential's lease as a connection's start does, and gives it back.
func (f *issuedService) takeLease(id credentialhost.CredentialID) error {
	f.t.Helper()
	lease, err := f.cache().Lease(f.t.Context(), who(bindingPluginA), id)
	if err == nil {
		f.cache().Release(lease)
	}
	return err
}

// issuing scripts the issuer to make a lease of an hour for every issue.
func (f *issuedService) issuing() {
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
}

// failing scripts the issuer to fail every issue with the error.
func (f *issuedService) failing(failure error) {
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) { return nil, failure }
}

// bind binds the credential to a connection of the consumer, and returns the bindings that the service lists.
func (f *issuedService) bind(id credentialhost.CredentialID) []CredentialBindingView {
	f.t.Helper()
	_, err := f.service.SetCredentialBinding(f.t.Context(), bindingPluginA, bindingConnection("one"), api, string(id), BindingApplyModeNextStart)
	require.NoError(f.t, err)
	views, err := f.service.ListCredentialBindings(f.t.Context(), bindingPluginA, "")
	require.NoError(f.t, err)
	return views
}

// requireRefusal requires that the error is the service's, with the code and the class, in a sentence.
func requireRefusal(t *testing.T, err error, code, kind string) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, code, app.Code)
	require.Equal(t, kind, app.Type)
	require.True(t, strings.HasSuffix(app.Detail, "."), "the detail of %s is a sentence: %q", code, app.Detail)
}

func idsOf(infos []CredentialInfo) []credentialhost.CredentialID {
	ids := make([]credentialhost.CredentialID, 0, len(infos))
	for _, info := range infos {
		ids = append(ids, info.ID)
	}
	return ids
}

func kindsOf(infos []CredentialInfo) []CredentialKind {
	kinds := make([]CredentialKind, 0, len(infos))
	for _, info := range infos {
		kinds = append(kinds, info.Kind)
	}
	return kinds
}

func TestTheIssuersThatPluginsThatRunDeclareAreListedWithWhetherTheHostServesThemAndWhy(t *testing.T) {
	f := newIssuedService(t)
	slot := credential.Slot{Name: "input", Accepts: []string{credential.TypeBasic}}
	f.install(issuerTwo, credential.Inventory{Issuers: []credential.IssuerDeclaration{
		{ID: "chained", Produces: credential.TypeBearer, Requires: []credential.Slot{slot}, Revocation: credential.TTLBound},
		{ID: "asking", Produces: credential.TypeBearer, Interaction: []credential.PromptKind{credential.KindDeviceCode}, Revocation: credential.TTLBound},
		{ID: "revoking", Produces: credential.TypeBearer, Revocation: credential.Explicit},
		{ID: "plain", Produces: credential.TypeBasic, Revocation: credential.TTLBound},
	}})

	listed := f.service.ListCredentialIssuers()

	none, noInputs := []CredentialIssuerParameter{}, []CredentialIssuerInput{}
	require.Equal(t, []CredentialIssuer{
		{Plugin: issuerOne, Issuer: "k8s", Produces: credential.TypeBearer, Serving: true, Reason: IssuerReasonNone, Parameters: none, Inputs: noInputs},
		{Plugin: issuerTwo, Issuer: "asking", Produces: credential.TypeBearer, Serving: false, Reason: IssuerReasonAsksAPerson, Parameters: none, Inputs: noInputs},
		{
			Plugin: issuerTwo, Issuer: "chained", Produces: credential.TypeBearer, Serving: true, Reason: IssuerReasonNone, Parameters: none,
			Inputs: []CredentialIssuerInput{{Name: "input", Accepts: []string{credential.TypeBasic}}},
		},
		{Plugin: issuerTwo, Issuer: "plain", Produces: credential.TypeBasic, Serving: true, Reason: IssuerReasonNone, Parameters: none, Inputs: noInputs},
		{Plugin: issuerTwo, Issuer: "revoking", Produces: credential.TypeBearer, Serving: false, Reason: IssuerReasonRevokes, Parameters: none, Inputs: noInputs},
	}, listed, "by plugin and issuer, with the plugin that declares no issuer (the consumer) left out")

	require.NoError(t, f.pm.UnloadPlugin(issuerTwo))
	require.Equal(t, []CredentialIssuer{{Plugin: issuerOne, Issuer: "k8s", Produces: credential.TypeBearer, Serving: true, Reason: IssuerReasonNone, Parameters: none, Inputs: noInputs}},
		f.service.ListCredentialIssuers(), "a plugin that does not run has no declarations that are known, and none of its issuers is listed")
}

func TestAHostWhoseIssuersAreNoneListsNoneAndTheAnswerIsAnEmptyListAndNotNothing(t *testing.T) {
	f := newIssuedService(t)
	require.NoError(t, f.pm.UnloadPlugin(issuerOne))

	listed := f.service.ListCredentialIssuers()

	require.NotNil(t, listed)
	require.Empty(t, listed)
	encoded, err := json.Marshal(listed)
	require.NoError(t, err)
	require.JSONEq(t, `[]`, string(encoded), "and the frontend gets a list")
}

func TestTheCandidatesOfAnIssuerAreListedAsTheIssuerDescribesThemAndNothingIsAskedOfItButTheCandidates(t *testing.T) {
	f := newIssuedService(t)
	f.client.mu.Lock()
	f.client.candidates = []credential.Candidate{
		{Key: "ttl60s", Metadata: credential.Metadata{Type: credential.TypeBearer, IdentityLabel: "a short lived token", Provenance: "the fake"}},
		{Key: "admin", Metadata: credential.Metadata{
			Type: credential.TypeBearer, IdentityLabel: "the admin", Provenance: "role/admin",
			PrivilegeTier: &credential.PrivilegeTier{Scale: "role", Ordinal: 9},
			TargetClaims:  []credential.Claim{{Kind: "origin", Value: "https://cluster.example"}, {Kind: "name", Value: "prod"}},
		}},
	}
	f.client.mu.Unlock()

	listed, err := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")

	require.NoError(t, err)
	require.Equal(t, []CredentialCandidate{
		{Key: "ttl60s", Type: credential.TypeBearer, IdentityLabel: "a short lived token", Provenance: "the fake", PrivilegeTier: nil, TargetClaims: []CredentialTargetClaim{}},
		{
			Key: "admin", Type: credential.TypeBearer, IdentityLabel: "the admin", Provenance: "role/admin",
			PrivilegeTier: &CredentialPrivilegeTier{Scale: "role", Ordinal: 9},
			TargetClaims:  []CredentialTargetClaim{{Kind: "origin", Value: "https://cluster.example"}, {Kind: "name", Value: "prod"}},
		},
	}, listed)
	require.Empty(t, f.client.asked(), "the issuer was asked for its candidates and for nothing else: no lease was issued")
	require.Empty(t, f.events.names(), "and nothing was changed or told")
}

func TestTheCandidatesOfAnIssuerAreRefusedWithTypedErrorsWhenTheIssuerCannotBeAsked(t *testing.T) {
	f := newIssuedService(t)
	f.install(issuerTwo, credential.Inventory{Issuers: []credential.IssuerDeclaration{{
		ID: "asking", Produces: credential.TypeBearer, Interaction: []credential.PromptKind{credential.KindDeviceCode}, Revocation: credential.TTLBound,
	}}})
	f.withIssuer(issuerTwo, f.client)
	for name, tc := range map[string]struct {
		plugin, issuer string
		code           string
		kind           string
	}{
		"a plugin that does not run":         {"not-installed", "k8s", "CREDENTIAL_ISSUER_NOT_RUNNING", apperror.TypePluginNotLoaded},
		"an issuer the plugin does not have": {issuerOne, "nothing", "CREDENTIAL_ISSUER_INVALID", apperror.TypeValidation},
		"an issuer that is not served":       {issuerTwo, "asking", "CREDENTIAL_ISSUER_INVALID", apperror.TypeValidation},
		"an issuer that is not text":         {issuerOne, "", "CREDENTIAL_ISSUED_ARGUMENT_INVALID", apperror.TypeValidation},
		"a plugin that is not an id":         {"", "k8s", "CREDENTIAL_ISSUED_ARGUMENT_INVALID", apperror.TypeValidation},
	} {
		t.Run(name, func(t *testing.T) {
			listed, err := f.service.ListCredentialCandidates(t.Context(), tc.plugin, tc.issuer)

			requireRefusal(t, err, tc.code, tc.kind)
			require.Nil(t, listed)
		})
	}
	f.client.mu.Lock()
	f.client.discoverErr = errors.New("the issuer failed: " + storedSentinel)
	f.client.mu.Unlock()

	_, err := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")

	requireRefusal(t, err, "CREDENTIAL_ISSUER_FAILED", apperror.TypeResourceProvider)
	require.NotContains(t, err.Error(), storedSentinel, "what the plugin said is not told")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = f.service.ListCredentialCandidates(cancelled, issuerOne, "k8s")
	require.Equal(t, apperror.Cancelled().Type, asAppError(t, err).Type, "a caller that gave up is told so")
}

func TestAnIssuedCredentialIsMadeListedBesideTheOnesThatWereEnteredBoundAndDeletedThroughTheService(t *testing.T) {
	f := newIssuedService(t)
	ctx := t.Context()
	base := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	next := func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Second)
	}
	f.pm.StoredCredentials().now, f.pm.IssuedCredentials().now = next, next
	enteredFirst := f.createToken(bindingPluginA, "entered-one")

	made, err := f.service.CreateIssuedCredential(ctx, bindingPluginA, CreateIssuedCredentialRequest{
		IssuerPlugin: issuerOne, Issuer: "k8s", Label: "the issued one", Parameters: IssuedParameters{Candidate: "ttl60s", MaxLeaseSeconds: 5400},
	})
	require.NoError(t, err)
	enteredLast := f.createToken(bindingPluginA, "entered-two")

	require.Equal(t, CredentialInfo{
		ID: made.ID, Plugin: bindingPluginA, Type: credential.TypeBearer, Label: "the issued one", Created: base.Add(2 * time.Second), Updated: made.Updated,
		Revision: 0, Status: CredentialReady, Kind: CredentialKindIssued,
		Issued: &CredentialIssuance{
			IssuerPlugin: issuerOne, Issuer: "k8s", Parameters: IssuedParameters{Candidate: "ttl60s", MaxLeaseSeconds: 5400}, IssuerParameters: map[string]string{},
			Inputs: map[string]string{}, Lease: IssuedLease{State: IssuedLeaseIdle, Expires: nil, Failure: IssuedFailureNone, Input: ""},
			Leases: []IssuedConsumerLease{},
		},
	}, made, "the type is the issuer's, and nothing has asked for a lease")
	require.True(t, strings.HasPrefix(string(made.ID), issuedIDPrefix))
	require.Contains(t, f.events.told(EventCredentialChanged),
		any(CredentialChangedPayload{PluginID: bindingPluginA, CredentialID: made.ID, Change: CredentialChangeCreated}),
		"the windows are told that a credential was made")

	listed, err := f.service.ListCredentials(ctx, bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, []credentialhost.CredentialID{enteredFirst, made.ID, enteredLast}, idsOf(listed), "oldest first, the kinds together")
	require.Equal(t, []CredentialKind{CredentialKindStored, CredentialKindIssued, CredentialKindStored}, kindsOf(listed))
	require.Nil(t, listed[0].Issued)
	require.Equal(t, made, listed[1])

	views := f.bind(made.ID)
	require.Equal(t, []CredentialBindingView{{
		Plugin: bindingPluginA, Connection: bindingConnection("one"), Slot: api, Credential: made.ID, Exists: true, Status: CredentialReady, Damaged: false,
	}}, views, "an issued credential is bound as one that was entered is, and its binding is not dangling")

	require.NoError(t, f.service.DeleteCredential(ctx, bindingPluginA, string(made.ID)))

	listed, err = f.service.ListCredentials(ctx, bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, []credentialhost.CredentialID{enteredFirst, enteredLast}, idsOf(listed), "an issued credential is deleted as the others are")
	views, err = f.service.ListCredentialBindings(ctx, bindingPluginA, "")
	require.NoError(t, err)
	require.False(t, views[0].Exists, "and a binding of it is dangling then")
	require.Contains(t, f.events.told(EventCredentialChanged),
		any(CredentialChangedPayload{PluginID: bindingPluginA, CredentialID: made.ID, Change: CredentialChangeDeleted}),
		"the windows are told that a credential was deleted, as they are told of one that was made: for each plugin that runs")
}

func TestACreateOfAnIssuedCredentialIsRefusedWithATypedErrorBeforeAnythingIsWrittenOrTold(t *testing.T) {
	f := newIssuedService(t)
	other := &scriptedIssuerClient{candidates: candidatesOf(credential.TypeSSHKey, "key")}
	f.install(issuerTwo, credential.Inventory{Issuers: []credential.IssuerDeclaration{
		{ID: "asking", Produces: credential.TypeBearer, Interaction: []credential.PromptKind{credential.KindDeviceCode}, Revocation: credential.TTLBound},
		{ID: "ssh", Produces: credential.TypeSSHKey, Revocation: credential.TTLBound},
	}})
	f.withIssuer(issuerTwo, other)
	good := issuedRequest("ttl60s")
	change := func(edit func(*CreateIssuedCredentialRequest)) CreateIssuedCredentialRequest {
		changed := good
		edit(&changed)
		return changed
	}
	for name, tc := range map[string]struct {
		plugin  string
		request CreateIssuedCredentialRequest
		code    string
		kind    string
	}{
		"a candidate that the issuer does not offer": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Parameters.Candidate = "nothing" }),
			"CREDENTIAL_CANDIDATE_INVALID", apperror.TypeValidation,
		},
		"a candidate that is not text": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Parameters.Candidate = "" }),
			"CREDENTIAL_ISSUED_ARGUMENT_INVALID", apperror.TypeValidation,
		},
		"an issuer that the plugin does not have": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Issuer = "nothing" }),
			"CREDENTIAL_ISSUER_INVALID", apperror.TypeValidation,
		},
		"an issuer that is not served": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.IssuerPlugin, r.Issuer = issuerTwo, "asking" }),
			"CREDENTIAL_ISSUER_INVALID", apperror.TypeValidation,
		},
		"an issuer plugin that does not run": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.IssuerPlugin = "not-installed" }),
			"CREDENTIAL_ISSUER_NOT_RUNNING", apperror.TypePluginNotLoaded,
		},
		"a label that is empty": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Label = "" }),
			"CREDENTIAL_LABEL_INVALID", apperror.TypeValidation,
		},
		"a label that is not printable": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Label = "a\x00b" }),
			"CREDENTIAL_LABEL_INVALID", apperror.TypeValidation,
		},
		"a cap that is below the least that is served": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Parameters.MaxLeaseSeconds = 1 }),
			"CREDENTIAL_LEASE_CAP_INVALID", apperror.TypeValidation,
		},
		"a cap that is beyond the most that is served": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Parameters.MaxLeaseSeconds = 86401 }),
			"CREDENTIAL_LEASE_CAP_INVALID", apperror.TypeValidation,
		},
		"a cap that is negative": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Parameters.MaxLeaseSeconds = -1 }),
			"CREDENTIAL_LEASE_CAP_INVALID", apperror.TypeValidation,
		},
		"a cap that would overflow a duration": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) { r.Parameters.MaxLeaseSeconds = 1 << 62 }),
			"CREDENTIAL_LEASE_CAP_INVALID", apperror.TypeValidation,
		},
		"a type that no slot of the plugin takes": {
			bindingPluginA, change(func(r *CreateIssuedCredentialRequest) {
				r.IssuerPlugin, r.Issuer, r.Parameters.Candidate = issuerTwo, "ssh", "key"
			}),
			"CREDENTIAL_TYPE_INVALID", apperror.TypeValidation,
		},
		"a consumer that does not run": {
			"not-installed", good, "CREDENTIAL_PLUGIN_NOT_BOUND", apperror.TypePluginNotLoaded,
		},
	} {
		t.Run(name, func(t *testing.T) {
			info, err := f.service.CreateIssuedCredential(t.Context(), tc.plugin, tc.request)

			requireRefusal(t, err, tc.code, tc.kind)
			require.Empty(t, asAppError(t, err).Instance, "no field of the user is named by a refusal that does not name one")
			require.Equal(t, CredentialInfo{}, info)
			listed, listErr := f.service.ListCredentials(t.Context(), bindingPluginA)
			require.NoError(t, listErr)
			require.Empty(t, listed, "nothing was written")
			require.Empty(t, f.events.names(), "and nobody was told")
			require.Empty(t, f.client.asked(), "and the issuer was not asked for a lease")
		})
	}
}

func TestTheLeaseOfAnIssuedCredentialIsToldThroughItsLifeAndTheWindowsAreToldWhenItChanges(t *testing.T) {
	f := newIssuedService(t)
	id := f.issue("ttl60s").ID
	require.Equal(t, IssuedLeaseIdle, f.leaseState(id).State, "nothing asked for a lease yet")
	require.Empty(t, f.events.told(EventCredentialLeaseChanged))

	gate := newIssuedGate()
	defer gate.open()
	// The end of the lease is one that the issuer gives, fixed before it is asked, so that what the state says of it does not depend on how
	// long the test takes.
	expiry := time.Now().Add(time.Hour)
	f.client.mu.Lock()
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		gate.pass()
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(expiry)), nil
	}
	f.client.mu.Unlock()
	taken := make(chan error, 1)
	go func() { taken <- f.takeLease(id) }()
	receive(t, gate.entered, "the issuer is asked for the first lease")

	issuing := f.leaseState(id)
	require.Equal(t, IssuedLeaseIssuing, issuing.State, "the issuer has been asked and has not answered")
	require.Nil(t, issuing.Expires)
	require.Equal(t, IssuedFailureNone, issuing.Failure)

	gate.open()
	require.NoError(t, receive(t, taken, "the lease is served"))

	active := f.leaseState(id)
	require.Equal(t, IssuedLeaseActive, active.State)
	require.NotNil(t, active.Expires, "and says when the lease that is served ends")
	require.True(t, expiry.Equal(*active.Expires), "the end that the issuer gave it: %s", active.Expires)
	require.Equal(t, time.UTC, active.Expires.Location())
	require.Equal(t, IssuedFailureNone, active.Failure)
	for _, told := range f.events.awaitTold(t, EventCredentialLeaseChanged, 1) {
		require.Equal(t, CredentialLeaseChangedPayload{PluginID: bindingPluginA, CredentialID: id}, told, "the windows are told which credential, and nothing else")
	}

	// The plugin that issues it goes: the lease that the host holds is served until it ends, and the state says that the issuer is gone.
	b := &f.pm.credentialBinds
	b.mu.Lock()
	gone := b.processes[issuerOne]
	delete(b.processes, issuerOne)
	b.mu.Unlock()
	unavailable := f.leaseState(id)
	require.Equal(t, IssuedLeaseIssuerUnavailable, unavailable.State)
	require.Equal(t, active.Expires, unavailable.Expires, "and the lease is still the one that is served")
	b.mu.Lock()
	b.processes[issuerOne] = gone
	b.mu.Unlock()
	require.Equal(t, IssuedLeaseActive, f.leaseState(id).State)
}

func TestAnIssuedCredentialWhoseIssuerFailsIsToldWithHowTheLastAttemptFailedAndNothingTheIssuerSaid(t *testing.T) {
	for name, tc := range map[string]struct {
		failure error
		want    IssuedFailure
	}{
		"the issuer fails with a sentence of its own": {errors.New("vault is sealed: " + storedSentinel), IssuedFailureUnavailable},
		"access has to be granted":                    {&credential.FailureError{Kind: credential.ErrAccessRequired}, IssuedFailureAccessRequired},
		"the issuer no longer has the candidate":      {&credential.FailureError{Kind: credential.ErrCredentialRequired}, IssuedFailureNotConfigured},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedService(t)
			id := f.issue("ttl60s").ID
			f.failing(tc.failure)

			require.Error(t, f.takeLease(id))

			lease := f.leaseState(id)
			require.Equal(t, IssuedLeaseIssuing, lease.State, "there is no lease, and the host tries again after a wait")
			require.Equal(t, tc.want, lease.Failure)
			listed, err := f.service.ListCredentials(t.Context(), bindingPluginA)
			require.NoError(t, err)
			encoded, err := json.Marshal(listed)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), storedSentinel, "nothing that the issuer said is in what the list tells")
			require.Equal(t, CredentialReady, listed[0].Status, "an issuer that is tried again is not one that needs a person")
		})
	}
}

func TestAnIssuedCredentialThatNeedsAPersonIsToldAsNeedingAttentionAndAResetMakesTheHostAskTheIssuerAgain(t *testing.T) {
	f := newIssuedService(t)
	id := f.issue("ttl60s").ID
	f.failing(&credential.FailureError{Kind: credential.ErrInteractionRequired})
	require.ErrorIs(t, f.takeLease(id), credentialhost.ErrSignInRequired)
	require.Len(t, f.client.asked(), 1)

	listed, err := f.service.ListCredentials(t.Context(), bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, CredentialNeedsAttention, listed[0].Status, "the credential needs attention, as a stored one that the target rejected does")
	require.Equal(t, IssuedLeaseNeedsAttention, listed[0].Issued.Lease.State)
	views := f.bind(id)
	require.Equal(t, CredentialNeedsAttention, views[0].Status, "and so does the binding that names it")
	told := f.events.awaitTold(t, EventCredentialLeaseChanged, 1)
	require.Equal(t, CredentialLeaseChangedPayload{PluginID: bindingPluginA, CredentialID: id}, told[len(told)-1])

	f.issuing()
	before := len(f.events.told(EventCredentialLeaseChanged))

	reset, err := f.service.ResetIssuedCredential(t.Context(), bindingPluginA, string(id))

	require.NoError(t, err)
	require.Equal(t, IssuedCredentialReset{Reset: true}, reset)
	f.events.awaitTold(t, EventCredentialLeaseChanged, before+1)
	require.Eventually(t, func() bool { return f.leaseState(id).State == IssuedLeaseActive }, issuedBackstop, time.Millisecond,
		"the host asked the issuer again, and the lease landed")
	require.Len(t, f.client.asked(), 2, "one more issue, which the reset caused")
	listed, err = f.service.ListCredentials(t.Context(), bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, CredentialReady, listed[0].Status)

	reset, err = f.service.ResetIssuedCredential(t.Context(), bindingPluginA, string(id))
	require.NoError(t, err)
	require.Equal(t, IssuedCredentialReset{Reset: false}, reset, "a credential that the host had not stopped asking for is left as it is")
	require.Len(t, f.client.asked(), 2)
}

func TestAResetIsRefusedForWhatIsNotAnIssuedCredentialOfThePluginAndChangesNothing(t *testing.T) {
	f := newIssuedService(t)
	issued := f.issue("ttl60s").ID
	entered := f.createToken(bindingPluginA, "entered-secret")
	deleted := f.issue("ttl60s").ID
	require.NoError(t, f.service.DeleteCredential(t.Context(), bindingPluginA, string(deleted)))
	before := len(f.events.names())

	for name, tc := range map[string]struct {
		plugin, id string
		code       string
	}{
		"a credential that was entered":  {bindingPluginA, string(entered), "CREDENTIAL_NOT_FOUND"},
		"a credential that is not there": {bindingPluginA, issuedIDPrefix + "NOTHINGTHERE", "CREDENTIAL_NOT_FOUND"},
		"a credential that was deleted":  {bindingPluginA, string(deleted), "CREDENTIAL_NOT_FOUND"},
		"an id that is empty":            {bindingPluginA, "", "CREDENTIAL_ARGUMENT_INVALID"},
		"an id that is not an id":        {bindingPluginA, "../../x", "CREDENTIAL_ARGUMENT_INVALID"},
	} {
		t.Run(name, func(t *testing.T) {
			reset, err := f.service.ResetIssuedCredential(t.Context(), tc.plugin, tc.id)

			var app *apperror.AppError
			require.ErrorAs(t, err, &app)
			require.Equal(t, tc.code, app.Code)
			require.Equal(t, IssuedCredentialReset{Reset: false}, reset)
		})
	}
	require.Empty(t, f.client.asked(), "nothing was asked of the issuer")
	require.Len(t, f.events.names(), before, "and nobody was told of anything")

	// A recipe is the host's, and a plugin that holds no lease of it has nothing to reset: that is no refusal, and it changes nothing.
	reset, err := f.service.ResetIssuedCredential(t.Context(), issuerOne, string(issued))
	require.NoError(t, err)
	require.Equal(t, IssuedCredentialReset{Reset: false}, reset)
	require.Len(t, f.events.names(), before, "and nobody was told")
}

func TestAnIssuedCredentialIsNotAStoredOneAndTheCallsThatChangeTheMaterialOrTheLabelOfOneFindNoneAndChangeNothing(t *testing.T) {
	f := newIssuedService(t)
	made := f.issue("ttl60s")
	told := f.events.names()
	before, err := f.service.ListCredentials(t.Context(), bindingPluginA)
	require.NoError(t, err)

	_, err = f.service.ReplaceCredentialMaterial(t.Context(), bindingPluginA, string(made.ID), materialOf(t, map[string]string{"token": "x"}))
	requireRefusal(t, err, "CREDENTIAL_NOT_FOUND", apperror.TypeResourceNotFound)
	_, err = f.service.RenameCredential(t.Context(), bindingPluginA, string(made.ID), "another name")
	requireRefusal(t, err, "CREDENTIAL_NOT_FOUND", apperror.TypeResourceNotFound)

	after, err := f.service.ListCredentials(t.Context(), bindingPluginA)
	require.NoError(t, err)
	require.Equal(t, before, after, "the credential is as it was")
	require.Equal(t, told, f.events.names(), "and nothing was told beyond its creation")
}

func TestTheStateOfALeaseIsToldInTheWordsOfTheStateWhateverCombinationTheCacheAndThePluginAreIn(t *testing.T) {
	later := time.Date(2030, 1, 1, 12, 0, 0, 0, time.FixedZone("east", 3600))
	issuing := credentialhost.LeaseState{Entry: true, Status: credential.StatusIssuing}
	served := credentialhost.LeaseState{Entry: true, Status: credential.StatusActive, Served: true, Expires: later}
	failed := func(held credentialhost.LeaseState, failure error) credentialhost.LeaseState {
		held.Failure = failure
		return held
	}
	renewing := served
	renewing.Renewing = true
	parked := credentialhost.LeaseState{Entry: true, Status: credential.StatusNeedsInteraction, Parked: credentialhost.ParkSignIn}
	parkedServing := served
	parkedServing.Parked = credentialhost.ParkSignIn
	parkedFor := func(why credentialhost.ParkReason) credentialhost.LeaseState {
		held := parked
		held.Parked = why
		return held
	}
	expired := credentialhost.LeaseState{Entry: true, Status: credential.StatusExpired}
	for name, tc := range map[string]struct {
		held    credentialhost.LeaseState
		canAsk  bool
		state   IssuedLeaseState
		failure IssuedFailure
		expires *time.Time
	}{
		"nothing asked for a lease":              {credentialhost.LeaseState{}, true, IssuedLeaseIdle, IssuedFailureNone, nil},
		"the first lease is being made":          {issuing, true, IssuedLeaseIssuing, IssuedFailureNone, nil},
		"the first attempt failed":               {failed(issuing, credentialhost.ErrUnavailable), true, IssuedLeaseIssuing, IssuedFailureUnavailable, nil},
		"access is to be granted":                {failed(issuing, credentialhost.ErrAccessRequired), true, IssuedLeaseIssuing, IssuedFailureAccessRequired, nil},
		"the issuer does not have the candidate": {failed(issuing, credentialhost.ErrNotConfigured), true, IssuedLeaseIssuing, IssuedFailureNotConfigured, nil},
		"any other failure is the issuer's":      {failed(issuing, errors.New("another")), true, IssuedLeaseIssuing, IssuedFailureUnavailable, nil},
		"a lease is served":                      {served, true, IssuedLeaseActive, IssuedFailureNone, &later},
		"a lease is served and is renewed":       {renewing, true, IssuedLeaseRenewing, IssuedFailureNone, &later},
		"a lease is served and renewals fail":    {failed(served, credentialhost.ErrUnavailable), true, IssuedLeaseActive, IssuedFailureUnavailable, &later},
		"the lease ended":                        {failed(expired, credentialhost.ErrUnavailable), true, IssuedLeaseExpired, IssuedFailureUnavailable, nil},
		"the host stopped asking":                {parked, true, IssuedLeaseNeedsAttention, IssuedFailureSignIn, nil},
		"the host stopped asking, lease served":  {parkedServing, true, IssuedLeaseNeedsAttention, IssuedFailureSignIn, &later},
		"the issuer refused what it was asked":   {parkedFor(credentialhost.ParkRefused), true, IssuedLeaseNeedsAttention, IssuedFailureRefused, nil},
		"the target rejected the replacement":    {parkedFor(credentialhost.ParkRejected), true, IssuedLeaseNeedsAttention, IssuedFailureRejected, nil},
		"the issuer cannot be asked":             {credentialhost.LeaseState{}, false, IssuedLeaseIssuerUnavailable, IssuedFailureNone, nil},
		"the issuer cannot be asked, served":     {renewing, false, IssuedLeaseIssuerUnavailable, IssuedFailureNone, &later},
		"the issuer cannot be asked, ended":      {expired, false, IssuedLeaseIssuerUnavailable, IssuedFailureNone, nil},
		"the issuer cannot be asked, parked":     {parked, false, IssuedLeaseNeedsAttention, IssuedFailureSignIn, nil},
	} {
		t.Run(name, func(t *testing.T) {
			lease := leaseWords(tc.held, tc.canAsk)

			require.Equal(t, tc.state, lease.State)
			require.Equal(t, tc.failure, lease.Failure)
			if tc.expires == nil {
				require.Nil(t, lease.Expires)
				return
			}
			require.NotNil(t, lease.Expires)
			require.True(t, lease.Expires.Equal(*tc.expires))
			require.Equal(t, time.UTC, lease.Expires.Location(), "in UTC, as every time of the service is")
		})
	}
}

func TestEveryReasonOfAnIssuedCredentialHasWordsAndEveryRefusalOfOneIsToldWithItsOwnCode(t *testing.T) {
	var reasons []string
	for reason := range issuedReasonWords() {
		reasons = append(reasons, string(reason))
	}
	require.NotEmpty(t, reasonsDeclared(t, "IssuedReason"), "the scan finds the reasons")
	require.ElementsMatch(t, reasonsDeclared(t, "IssuedReason"), reasons, "every IssuedReason has a row, and every row an IssuedReason")

	codes := map[string]string{}
	remember := func(code, what string) {
		t.Helper()
		if other, dup := codes[code]; dup {
			t.Fatalf("code %s is the code of %s and of %s", code, other, what)
		}
		codes[code] = what
	}
	for reason, words := range issuedReasonWords() {
		remember(words.code, "the reason "+string(reason))
		refused := frontendError(fmt.Errorf("while serving the call: %w", invalidIssued(reason)))
		requireRefusal(t, refused, words.code, apperror.TypeValidation)
		app := asAppError(t, refused)
		require.Equal(t, words.title, app.Title)
		require.Equal(t, words.detail, app.Detail)
		if words.named != "" {
			named := asAppError(t, frontendError(invalidIssuedParameter(reason, "role")))
			require.Equal(t, words.sentence("role"), named.Detail)
			require.Contains(t, named.Detail, `"role"`, "the parameter that the refusal is about is named")
			require.Equal(t, "role", named.Instance, "and is the instance of the error, so that a form can mark it")
		}
		require.Equal(t, http.StatusUnprocessableEntity, app.Status)
		require.NotContains(t, app.Detail, "%", "no placeholder is left in %s", words.code)
		require.ErrorIs(t, app, ErrIssuedCredentialInvalid, "the failure is still there for a caller of the host")
	}
	for sentinel, want := range map[error]struct {
		code, kind string
		status     int
	}{
		ErrCredentialIssuerNotBound:       {"CREDENTIAL_ISSUER_NOT_RUNNING", apperror.TypePluginNotLoaded, http.StatusNotFound},
		ErrCredentialIssuerFailed:         {"CREDENTIAL_ISSUER_FAILED", apperror.TypeResourceProvider, http.StatusBadGateway},
		ErrCredentialIssuerAccessRequired: {"CREDENTIAL_ISSUER_ACCESS_REQUIRED", apperror.TypeResourceForbidden, http.StatusForbidden},
		ErrCredentialIssuerAnswerInvalid:  {"CREDENTIAL_ISSUER_ANSWER_INVALID", apperror.TypeResourceProvider, http.StatusBadGateway},
	} {
		refused := frontendError(fmt.Errorf("while serving the call: %w", sentinel))
		requireRefusal(t, refused, want.code, want.kind)
		app := asAppError(t, refused)
		remember(app.Code, sentinel.Error())
		require.Equal(t, want.status, app.Status)
		require.NotContains(t, app.Detail, "%", "no placeholder is left in %s", want.code)
		for _, word := range []string{"reset", "restore", "data folder", "fix the", "back up", "backup", "start the plugin"} {
			require.NotContains(t, strings.ToLower(app.Detail), word, "the sentence of %s tells a person to do what does not always help", want.code)
		}
		require.ErrorIs(t, app, sentinel, "the failure is still there for a caller of the host")
	}
	for _, existing := range []string{
		"CREDENTIAL_TYPE_INVALID", "CREDENTIAL_LABEL_INVALID", "CREDENTIAL_NOT_FOUND", "CREDENTIAL_PLUGIN_NOT_BOUND", "CREDENTIAL_STORE_FULL",
		"CREDENTIAL_BINDING_TYPE_MISMATCH", "CREDENTIAL_TIMEOUT", "CREDENTIAL_OPERATION_FAILED", "CREDENTIAL_ARGUMENT_INVALID",
	} {
		require.NotContains(t, codes, existing, "a code of the issued credentials is not one that another refusal has")
	}
}

// A recipe is the host's, and each plugin that reads it holds a lease of its own: the list says where each stands, and the recipe as a whole by
// the one that needs a person most. The issuer is asked for one lease for each plugin, and is told of neither.
func TestARecipeThatTwoPluginsReadIsToldWithALeaseForEachAndTheOneThatNeedsAPersonMostAsAWhole(t *testing.T) {
	f := newIssuedService(t)
	f.issuing()
	id := f.issue("ttl60s").ID
	require.Empty(t, f.leaseListed(id).Leases, "nothing has asked for a lease yet")
	require.NoError(t, f.takeLease(id))
	other, err := f.cache().Lease(t.Context(), who(issuerOne), id)
	require.NoError(t, err)
	f.cache().Release(other)

	issuance := f.leaseListed(id)

	require.Len(t, f.client.asked(), 2, "one lease for each plugin that reads the recipe")
	require.Equal(t, []string{bindingPluginA, issuerOne}, []string{issuance.Leases[0].Plugin, issuance.Leases[1].Plugin}, "in the order of the plugins' IDs")
	require.Equal(t, IssuedLeaseActive, issuance.Leases[0].Lease.State)
	require.Equal(t, IssuedLeaseActive, issuance.Leases[1].Lease.State)
	require.Equal(t, IssuedLeaseActive, issuance.Lease.State)

	f.failing(&credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil})
	f.cache().Forget(func(plugin string, _ credentialhost.CredentialID, _ credential.IssuerRef) bool {
		return plugin == issuerOne
	})
	_, err = f.cache().Lease(t.Context(), who(issuerOne), id)
	require.Error(t, err)

	require.Equal(t, IssuedLeaseNeedsAttention, f.leaseListed(id).Lease.State, "the recipe as a whole needs attention when the lease of one plugin does")
	require.Equal(t, IssuedLeaseActive, f.leaseListed(id).Leases[0].Lease.State, "and the other plugin's lease is as it was")
}

// leaseListed is the issuance of the credential, as the list tells it.
func (f *issuedService) leaseListed(id credentialhost.CredentialID) CredentialIssuance {
	f.t.Helper()
	listed, err := f.service.ListCredentials(f.t.Context(), bindingPluginA)
	require.NoError(f.t, err)
	for _, info := range listed {
		if info.ID == id {
			require.NotNil(f.t, info.Issued)
			return *info.Issued
		}
	}
	require.FailNow(f.t, "the credential is not listed", string(id))
	return CredentialIssuance{}
}
