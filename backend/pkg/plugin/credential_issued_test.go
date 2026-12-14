package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The recipes of the credentials that plugins issue, over a real credential store and with no process: the plugins' binds are
// declarations and a client that a test scripts (what the issuer says is tested with a real process in credential_issued_pair_test.go).

const (
	issuedConsumer = "issued-consumer"
	issuedOther    = "issued-other"
	issuerOne      = "issuer-one"
	issuerTwo      = "issuer-two"
)

// scriptedIssuerClient is the issuer calls of a plugin's client, with the answers that a test gives.
type scriptedIssuerClient struct {
	mu          sync.Mutex
	candidates  []credential.Candidate
	discoverErr error
	// answered runs in Discover once the answer is taken and before it is given, with no lock held: a test replaces the plugin there.
	answered func()
	issue    func(credential.IssueRequest) (credential.IssueResult, error)
	renew    func(credential.LeaseOperation) (credential.IssueResult, error)
	revoke   func(credential.LeaseOperation) (credential.Observation, error)
	// revokeWith, when a test sets it, answers a revocation in place of revoke and is given the context that the call came with, which a test of what
	// ends the call needs.
	revokeWith func(ctx context.Context, operation credential.LeaseOperation) (credential.Observation, error)
	requests   []credential.IssueRequest
}

func (c *scriptedIssuerClient) Discover(context.Context, string) ([]credential.Candidate, error) {
	c.mu.Lock()
	candidates, err, answered := c.candidates, c.discoverErr, c.answered
	c.mu.Unlock()
	if answered != nil {
		answered()
	}
	return candidates, err
}

func (c *scriptedIssuerClient) Issue(_ context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
	c.mu.Lock()
	c.requests = append(c.requests, request)
	issue := c.issue
	c.mu.Unlock()
	if issue == nil {
		return nil, errors.New("not scripted")
	}
	return issue(request)
}

func (c *scriptedIssuerClient) Renew(_ context.Context, operation credential.LeaseOperation) (credential.IssueResult, error) {
	c.mu.Lock()
	renew := c.renew
	c.mu.Unlock()
	if renew == nil {
		return nil, errors.New("not scripted")
	}
	return renew(operation)
}

func (c *scriptedIssuerClient) Revoke(ctx context.Context, operation credential.LeaseOperation) (credential.Observation, error) {
	c.mu.Lock()
	revoke, revokeWith := c.revoke, c.revokeWith
	c.mu.Unlock()
	if revokeWith != nil {
		return revokeWith(ctx, operation)
	}
	if revoke == nil {
		return credential.Observation{}, errors.New("not scripted")
	}
	return revoke(operation)
}

func (c *scriptedIssuerClient) asked() []credential.IssueRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]credential.IssueRequest(nil), c.requests...)
}

func candidatesOf(typeID string, keys ...string) []credential.Candidate {
	var candidates []credential.Candidate
	for _, key := range keys {
		candidates = append(candidates, credential.Candidate{Key: key, Metadata: credential.Metadata{Type: typeID, IdentityLabel: key}})
	}
	return candidates
}

// issuedFixture is the recipes over the store of a stored fixture, with the binds of the plugins that a test declares.
type issuedFixture struct {
	*storedFixture
	issued *IssuedCredentials
	client *scriptedIssuerClient
	// front, when a test sets it, puts the store that lock's function opens behind a hook of the test.
	front func(*credentialstore.Store) recordStore

	// source, when a test sets it, is the lease source that the backend of the recipes reads the inputs of a recipe from, in place of the
	// router of the stored credentials and the recipes' cache.
	source func() credentialhost.LeaseSource

	mu        sync.Mutex
	processes map[string]credentialProcess
}

func newIssuedFixture(t *testing.T) *issuedFixture {
	t.Helper()
	f := &issuedFixture{
		storedFixture: newStoredFixture(t, issuedConsumer, issuedOther),
		client:        &scriptedIssuerClient{candidates: candidatesOf(credential.TypeBearer, "ttl60s", "other")},
		processes:     make(map[string]credentialProcess),
	}
	f.processes[issuedConsumer] = credentialProcess{declarations: storedInventory(issuedConsumer)}
	f.processes[issuedOther] = credentialProcess{declarations: storedInventory(issuedOther)}
	f.processes[issuerOne] = f.issuerProcess("k8s", credential.TypeBearer)
	f.rebuild()
	return f
}

// processTypes is what the plugins whose binds the fixture holds declare and take, as the host's registry is read at each call.
func (f *issuedFixture) processTypes() credentialRegistry {
	f.mu.Lock()
	defer f.mu.Unlock()
	inventories := make(map[string]credential.Inventory, len(f.processes))
	for id, process := range f.processes {
		inventories[id] = process.declarations
	}
	return credentialRegistry{inventories: inventories}
}

// issuerProcess is the bind of a plugin that declares one issuer of the type, as the SDK's client of it has it.
func (f *issuedFixture) issuerProcess(issuer, produces string) credentialProcess {
	return credentialProcess{
		issuer: f.client,
		declarations: credential.Inventory{Issuers: []credential.IssuerDeclaration{{
			ID: issuer, Produces: produces, Revocation: credential.TTLBound,
		}}},
	}
}

// rebuild makes the recipes again over the records that the fixture has now, as a start of the host does, with the hook that the
// manager gives the records.
func (f *issuedFixture) rebuild() {
	f.t.Helper()
	if f.issued != nil {
		f.issued.Close()
	}
	f.issued = newIssuedCredentials(f.records, f.processOf, f.processTypes, func() credentialhost.LeaseSource {
		if f.source != nil {
			return f.source()
		}
		return &credentialRouter{stored: f.stored, issued: f.issued.Cache(), pins: nil}
	})
	f.records.erased = func(plugin string) { f.issued.forgetPlugin(plugin) }
	f.stored.replaced = f.issued.parentReplaced
	f.stored.settling = f.issued.settleLogin
	issued := f.issued
	f.t.Cleanup(issued.Close)
}

// lock takes the key of the store away, which is a store that only a person can put right: it opens locked, and the records and the
// recipes are made over it. The function that it returns puts the key back, and makes them over the store that opens then.
func (f *issuedFixture) lock() func() {
	f.t.Helper()
	keys, err := filepath.Glob(filepath.Join(f.svc.Root(), developmentKeyPrefix+"*"))
	require.NoError(f.t, err)
	require.Len(f.t, keys, 1)
	key, err := os.ReadFile(keys[0])
	require.NoError(f.t, err)
	require.NoError(f.t, os.Remove(keys[0]))
	f.reopen(credentialstore.LockedKeyMissing)
	return func() {
		require.NoError(f.t, os.WriteFile(keys[0], key, 0o600))
		f.reopen(credentialstore.Ready)
	}
}

// reopen opens the store again, requires the state that it is in, and makes the records and the recipes over it.
func (f *issuedFixture) reopen(state credentialstore.State) {
	f.t.Helper()
	opened, err := credentialstore.Open(f.t.Context(), f.svc.RootDir(), f.custody, time.Now)
	require.NoError(f.t, err)
	require.Equal(f.t, state, opened.State())
	f.through(func(*credentialstore.Store) recordStore {
		if f.front != nil {
			return f.front(opened)
		}
		return opened
	})
	f.rebuild()
}

func (f *issuedFixture) processOf(plugin string) (credentialProcess, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	process, bound := f.processes[plugin]
	return process, bound
}

func (f *issuedFixture) bindProcess(plugin string, process credentialProcess) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.processes[plugin] = process
}

func (f *issuedFixture) unbind(plugin string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.processes, plugin)
}

func goodRecipe() NewIssuedCredential {
	return NewIssuedCredential{IssuerPlugin: issuerOne, Issuer: "k8s", Candidate: "ttl60s", Label: "the fake", MaxTTL: 0}
}

// create makes a recipe of the consumer's, and requires that it is made.
func (f *issuedFixture) create(in NewIssuedCredential) credentialhost.CredentialID {
	f.t.Helper()
	id, err := f.issued.Create(f.t.Context(), in)
	require.NoError(f.t, err)
	return id
}

func (f *issuedFixture) recipesOf(plugin string) []credentialhost.CredentialID {
	f.t.Helper()
	infos, err := f.issued.List(f.t.Context())
	require.NoError(f.t, err)
	var ids []credentialhost.CredentialID
	for _, info := range infos {
		ids = append(ids, info.ID)
	}
	return ids
}

func TestARecipeIsMadeListedAndDeletedThroughTheOneDoorAndItsRecordIsInALayoutOfItsOwn(t *testing.T) {
	f := newIssuedFixture(t)
	f.issued.now = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC) }
	in := goodRecipe()
	in.MaxTTL = 90 * time.Minute

	id := f.create(in)

	require.True(t, strings.HasPrefix(string(id), issuedIDPrefix))
	require.True(t, isIssuedID(id))
	info, err := f.issued.Info(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, IssuedCredentialInfo{
		ID: id, IssuerPlugin: issuerOne, Issuer: "k8s", Candidate: "ttl60s", Type: credential.TypeBearer,
		Label: "the fake", MaxTTL: 90 * time.Minute, Created: time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC), Updated: info.Updated,
	}, info, "the type is the issuer's, which the caller did not choose")
	listed, err := f.issued.List(t.Context())
	require.NoError(t, err)
	require.Equal(t, []IssuedCredentialInfo{info}, listed)

	// What an older host does with the record: its decoder reads one layout, and says no to this one, so that it lists the record as
	// unreadable, where a record of a kind that it does not know would fail the store as a whole. The decoders here are the ones that
	// the host has today, unchanged.
	view, err := f.records.HostView(t.Context())
	require.NoError(t, err)
	summaries, err := view.ListWithDamaged(t.Context())
	require.NoError(t, err, "the store reads, with the record in it")
	require.Len(t, summaries, 1)
	require.False(t, summaries[0].Damaged, "the record is not a damaged one")
	require.Equal(t, credentialstore.KindCredential, summaries[0].Kind, "it is of the kind that the credentials that were entered are")
	require.Equal(t, issuedFormat, summaries[0].Meta[storedMetaFormat])
	_, readable := decodeStoredMeta(summaries[0].Kind, summaries[0].Meta)
	require.False(t, readable, "today's decoder does not read format 2")
	require.Equal(t, CredentialUnreadable, infoOfSummary(summaries[0]).Status, "an older host lists it as unreadable, and so can delete it")
	record, err := view.Get(t.Context(), string(id))
	require.NoError(t, err)
	_, err = decodeStored(record)
	require.ErrorIs(t, err, errStoredUnreadable, "and refuses to serve it")
	require.Equal(t, credentialstore.Ready, f.store.State())

	// This host does not list it as unreadable: a recipe is not a credential that was entered.
	entered, err := f.stored.List(t.Context())
	require.NoError(t, err)
	require.Empty(t, entered)
	f.createToken(issuedConsumer, "entered-secret")
	entered, err = f.stored.List(t.Context())
	require.NoError(t, err)
	require.Len(t, entered, 1)
	require.Equal(t, CredentialReady, entered[0].Status, "and the credentials that were entered are listed as they were")
	require.Equal(t, []credentialhost.CredentialID{id}, f.recipesOf(issuedConsumer), "which does not list them")

	// A recipe is the host's and no plugin's: whichever plugin asks, it is the same recipe.
	made, err := f.issued.Info(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, id, made.ID)
	require.Equal(t, []credentialhost.CredentialID{id}, f.recipesOf(issuedOther))
	_, err = f.issued.Info(t.Context(), f.createToken(issuedConsumer, "another"))
	require.ErrorIs(t, err, ErrCredentialNotFound, "a credential that was entered is not a recipe")

	require.NoError(t, f.issued.Delete(t.Context(), id))
	require.Empty(t, f.recipesOf(issuedConsumer))
	require.ErrorIs(t, f.issued.Delete(t.Context(), id), ErrCredentialNotFound)
}

// A recipe is refused, with a fixed reason and nothing written, when what the plugins declare does not admit it.
func TestARecipeThatTheDeclarationsDoNotAdmitIsRefusedWithAFixedReasonAndNothingIsWritten(t *testing.T) {
	type refusal struct {
		change func(f *issuedFixture, in *NewIssuedCredential)
		reason IssuedReason
		other  error
	}
	declares := func(f *issuedFixture, issuer credential.IssuerDeclaration) {
		f.bindProcess(issuerOne, credentialProcess{issuer: f.client, declarations: credential.Inventory{Issuers: []credential.IssuerDeclaration{issuer}}})
	}
	for name, tc := range map[string]refusal{
		"an issuer that the plugin does not declare": {change: func(_ *issuedFixture, in *NewIssuedCredential) { in.Issuer = "nobody" }, reason: IssuedReasonIssuer},
		"an issuer that takes an input credential, and a recipe that names none": {change: func(f *issuedFixture, _ *NewIssuedCredential) {
			declares(f, credential.IssuerDeclaration{
				ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
				Requires: []credential.Slot{{Name: "login", Accepts: []string{credential.TypeBasic}}},
			})
		}, reason: IssuedReasonInputMissing},
		"an issuer that asks a person": {change: func(f *issuedFixture, _ *NewIssuedCredential) {
			declares(f, credential.IssuerDeclaration{
				ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
				Interaction: []credential.PromptKind{credential.KindDeviceCode},
			})
		}, reason: IssuedReasonIssuer},
		"an issuer whose leases are revoked and verified, which the host does not ask for": {change: func(f *issuedFixture, _ *NewIssuedCredential) {
			declares(f, credential.IssuerDeclaration{ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.Verified, Revokes: true, Observes: true})
		}, reason: IssuedReasonIssuer},
		"an issuer that declares explicit revocation and does not implement it": {change: func(f *issuedFixture, _ *NewIssuedCredential) {
			declares(f, credential.IssuerDeclaration{ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.Explicit})
		}, reason: IssuedReasonIssuer},
		"a candidate that the issuer does not offer": {change: func(_ *issuedFixture, in *NewIssuedCredential) { in.Candidate = "absent" }, reason: IssuedReasonCandidate},
		"a candidate offered for another type": {change: func(f *issuedFixture, _ *NewIssuedCredential) {
			f.client.candidates = candidatesOf(credential.TypeBasic, "ttl60s")
		}, reason: IssuedReasonCandidate},
		"a cap below the least that the cache can serve": {change: func(_ *issuedFixture, in *NewIssuedCredential) {
			in.MaxTTL = credentialhost.MinLeaseTTL - time.Nanosecond
		}, reason: IssuedReasonMaxTTL},
		"a cap of a second, which leaves no lease that the cache can serve": {change: func(_ *issuedFixture, in *NewIssuedCredential) {
			in.MaxTTL = time.Second
		}, reason: IssuedReasonMaxTTL},
		"a negative cap": {change: func(_ *issuedFixture, in *NewIssuedCredential) { in.MaxTTL = -time.Second }, reason: IssuedReasonMaxTTL},
		"a cap above the longest lease": {change: func(_ *issuedFixture, in *NewIssuedCredential) {
			in.MaxTTL = credentialhost.MaxLeaseTTL + time.Nanosecond
		}, reason: IssuedReasonMaxTTL},
		"a candidate that is not printable": {change: func(_ *issuedFixture, in *NewIssuedCredential) { in.Candidate = "bad\x00key" }, reason: IssuedReasonKey},
		"a candidate that is too long": {change: func(_ *issuedFixture, in *NewIssuedCredential) {
			in.Candidate = strings.Repeat("k", maxIssuedTextBytes+1)
		}, reason: IssuedReasonKey},
		"an issuer plugin that is not a name": {change: func(_ *issuedFixture, in *NewIssuedCredential) { in.IssuerPlugin = "not a name" }, reason: IssuedReasonKey},
		"an issuer that is not running":       {change: func(f *issuedFixture, _ *NewIssuedCredential) { f.unbind(issuerOne) }, other: ErrCredentialIssuerNotBound},
		"an issuer that fails when it is asked for its candidates": {change: func(f *issuedFixture, _ *NewIssuedCredential) {
			f.client.discoverErr = errors.New(storedSentinel)
		}, other: ErrCredentialIssuerFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedFixture(t)
			in := goodRecipe()
			tc.change(f, &in)

			_, err := f.issued.Create(t.Context(), in)

			require.Error(t, err)
			if tc.other != nil {
				require.ErrorIs(t, err, tc.other)
			} else {
				var invalid *IssuedCredentialError
				require.ErrorAs(t, err, &invalid)
				require.ErrorIs(t, err, ErrIssuedCredentialInvalid)
				require.Equal(t, tc.reason, invalid.Reason)
			}
			require.NotContains(t, err.Error(), storedSentinel, "nothing the issuer said is in the refusal")
			require.Empty(t, f.recipesOf(issuedConsumer), "and nothing was written")
		})
	}

	t.Run("a label that is not one, and no running plugin that has a slot for the type", func(t *testing.T) {
		f := newIssuedFixture(t)
		in := goodRecipe()
		in.Label = ""
		_, err := f.issued.Create(t.Context(), in)
		require.ErrorIs(t, err, ErrCredentialInvalid)

		_, err = f.issued.Create(t.Context(), goodRecipe())
		require.NoError(t, err, "a recipe is made for no plugin: one that has a slot for the type is enough")
		f.unbind(issuedConsumer)
		f.bindProcess(issuedOther, credentialProcess{declarations: credential.Inventory{
			Slots: []credential.Slot{{Name: "api", Accepts: []string{"issued-other.token/v1"}}},
		}})
		_, err = f.issued.Create(t.Context(), goodRecipe())
		var invalid *CredentialInvalidError
		require.ErrorAs(t, err, &invalid)
		require.Equal(t, StoredReasonType, invalid.Reason, "no slot of a running plugin takes what the issuer produces")
		require.Len(t, f.recipesOf(issuedConsumer), 1, "and only the recipe that was made before is there")
	})

	t.Run("the bounds themselves are admitted", func(t *testing.T) {
		f := newIssuedFixture(t)
		for _, ttl := range []time.Duration{0, credentialhost.MinLeaseTTL, credentialhost.MaxLeaseTTL} {
			in := goodRecipe()
			in.MaxTTL = ttl
			f.create(in)
		}
		require.Len(t, f.recipesOf(issuedConsumer), 3)
	})
}

// The candidates that an issuer offers are those of the plugin that answered. A plugin that is replaced while it is asked, and declares
// the same issuer of the same type, has not said that it offers the candidate that the one it replaced did, and a recipe is not made of
// it: the caller asks again, and the plugin that is bound now answers.
func TestARecipeIsNotMadeOfACandidateThatOnlyAnIssuerThatWasReplacedWhileItWasAskedOffered(t *testing.T) {
	f := newIssuedFixture(t)
	older := f.issuerProcess("k8s", credential.TypeBearer)
	older.generation = "older"
	f.bindProcess(issuerOne, older)
	newer := f.issuerProcess("k8s", credential.TypeBearer)
	newer.generation, newer.issuer = "newer", &scriptedIssuerClient{candidates: candidatesOf(credential.TypeBearer, "other")}
	f.client.answered = func() { f.bindProcess(issuerOne, newer) }

	_, err := f.issued.Create(t.Context(), goodRecipe())

	var invalid *IssuedCredentialError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, IssuedReasonCandidate, invalid.Reason)
	require.Empty(t, f.recipesOf(issuedConsumer), "and nothing was written")

	in := goodRecipe()
	in.Candidate = "other"
	f.create(in)
	require.Len(t, f.recipesOf(issuedConsumer), 1, "the candidate that the plugin that is bound offers is made once it is asked for")
}

// What a recipe needs of the running plugins is looked at again under the gate of the writes: the uninstall of a plugin retires its bind and
// then erases its records under that gate, so that a creation that waited for it finds that no running plugin has a slot for the type
// and writes nothing.
func TestARecipeIsNotWrittenWhenTheLastPluginThatTakesItsTypeWasRetiredWhileItsCreationWaitedForTheGate(t *testing.T) {
	f := newIssuedFixture(t)
	require.NoError(t, f.records.enterWrites(t.Context()), "the erase of the uninstall holds the gate")
	asked := make(chan struct{})
	f.client.answered = func() { close(asked) }
	created := make(chan error, 1)
	go func() {
		_, err := f.issued.Create(t.Context(), goodRecipe())
		created <- err
	}()
	receive(t, asked, "the issuer is asked for its candidates, which the creation does before it waits for the gate")

	f.unbind(issuedConsumer) // the uninstall retired the binds of the plugins that take the type, and now has erased their records
	f.unbind(issuedOther)
	f.records.leaveWrites()

	var invalid *CredentialInvalidError
	require.ErrorAs(t, receive(t, created, "the creation"), &invalid)
	require.Equal(t, StoredReasonType, invalid.Reason)
	require.Empty(t, f.recipesOf(issuedConsumer), "and nothing was written")
}

// The router is the lease source of every registry: a recipe is the lease cache's, and a credential that a user entered is the stored
// source's, and a lease goes back to the source that made it.
func TestTheRouterServesARecipeThroughTheLeaseCacheAndAnEnteredCredentialThroughTheStoredSourceAndGivesALeaseBackToTheOneThatMadeIt(t *testing.T) {
	f := newIssuedFixture(t)
	f.client.issue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("tok-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	router := &credentialRouter{stored: f.stored, issued: f.issued.Cache()}
	id := f.create(goodRecipe())
	enteredID := f.createToken(issuedConsumer, "entered-secret")
	asker := who(issuedConsumer)

	lease, err := router.Lease(t.Context(), asker, id)
	require.NoError(t, err)
	require.Equal(t, credential.IssuerRef{Plugin: issuerOne, Issuer: "k8s"}, lease.Issuer, "the lease names the issuer, under the plugin that has it")
	require.Equal(t, credential.TypeBearer, lease.Type)
	require.Equal(t, credential.TTLBound, lease.Revocation)
	require.True(t, strings.HasPrefix(string(lease.Material["token"]), "tok-"))
	requests := f.client.asked()
	require.Len(t, requests, 1)
	require.Equal(t, "k8s", requests[0].IssuerID)
	require.Equal(t, "ttl60s", requests[0].CandidateKey)
	require.True(t, requests[0].Silent, "a lease is asked for silently")
	require.Equal(t, credentialhost.DefaultLeaseTTL, requests[0].MaxTTL, "with the cap of the recipe, which is positive")
	require.Len(t, requests[0].OperationID, 32, "and an operation ID of its own")
	second, err := router.Lease(t.Context(), asker, id)
	require.NoError(t, err)
	require.Equal(t, lease.Handle, second.Handle, "the lease is shared")
	require.Len(t, f.client.asked(), 1)
	identity, ok := router.Current(t.Context(), asker, id)
	require.True(t, ok)
	require.Equal(t, lease.Revision, identity.Revision)

	router.Release(lease)
	router.Release(second)
	require.True(t, allZero(lease.Material["token"]), "a lease is wiped when it is given back")

	stored, err := router.Lease(t.Context(), asker, enteredID)
	require.NoError(t, err)
	require.Equal(t, credential.IssuerRef{Plugin: issuedConsumer, Issuer: storedLeaseIssuer}, stored.Issuer)
	require.Equal(t, "entered-secret", string(stored.Material["token"]))
	router.Release(stored)
	require.True(t, allZero(stored.Material["token"]))
	router.Release(credential.Lease{}) // what a call that failed returns

	for range 20 {
		require.False(t, isIssuedID(f.createToken(issuedConsumer, "another")), "the ID of a credential that was entered is never a recipe's")
	}
	_, err = router.Lease(t.Context(), asker, "issue-NOSUCHRECIPE")
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "a recipe that is not there is a credential that is required")
}

// retiringBackend is the backend of a lease cache that makes a lease of an hour of any recipe, and counts the leases that it is told are
// retired.
type retiringBackend struct {
	mu      sync.Mutex
	retired int
}

func (*retiringBackend) Issue(_ context.Context, call credentialhost.IssueCall) (credentialhost.Issued, error) {
	return credentialhost.Issued{
		Type: call.Recipe.Type, Material: credential.Material{"token": []byte("tok")}, Expiry: credential.Until(time.Now().Add(time.Hour)),
	}, nil
}

func (*retiringBackend) Renew(context.Context, credentialhost.RenewCall) (credentialhost.Issued, error) {
	return credentialhost.Issued{}, errors.New("not scripted")
}

func (b *retiringBackend) Retire(credentialhost.RetireCall) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.retired++
}

func (b *retiringBackend) retiredCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.retired
}

// A lease that the router is given back goes back to the cache that made it, which counts the copy that was out of it: the lease that is
// then rejected is retired at once. A lease that went to the stored source instead, which only wipes a copy, would stay counted as out for
// ever, the backend would never be told that it is retired, and the cache would keep it.
func TestALeaseThatIsGivenBackToTheRouterIsCountedBackByTheCacheThatMadeItSoThatARejectedOneIsRetiredAtOnce(t *testing.T) {
	f := newIssuedFixture(t)
	backend := &retiringBackend{}
	cache := credentialhost.NewLeaseCache(backend, issuedBook{issued: f.issued})
	t.Cleanup(cache.Close)
	router := &credentialRouter{stored: f.stored, issued: cache}
	id := f.create(goodRecipe())
	asker := who(issuedConsumer)
	lease, err := router.Lease(t.Context(), asker, id)
	require.NoError(t, err)
	handle, revision := bytes.Clone(lease.Handle), lease.Revision

	router.Release(lease)
	require.NoError(t, router.Reject(t.Context(), asker, id, handle, revision))

	require.Equal(t, 1, backend.retiredCount(), "the lease that was rejected is retired, with no copy of it left out")
}

// What an issuer's client answers is told to the cache as the answer of its vocabulary that it comes to, from the reason or the class
// alone.
func TestWhatAnIssuersClientAnswersIsToldToTheCacheAsItsClassAndNeverByItsText(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want error
	}{
		"a person is needed":    {&credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}, credentialhost.ErrSignInRequired},
		"access is to be given": {&credential.FailureError{Kind: credential.ErrAccessRequired, Slot: "", SuggestedIssuer: nil}, credentialhost.ErrAccessRequired},
		"a credential is required": {&credential.FailureError{Kind: credential.ErrCredentialRequired, Slot: "login", SuggestedIssuer: nil},
			credentialhost.ErrNotConfigured},
		"data loss":                      {status.Error(codes.DataLoss, storedSentinel), credentialhost.ErrPermanent},
		"the request was refused":        {status.Error(codes.InvalidArgument, ""), credentialhost.ErrPermanent},
		"the issuer is not declared":     {status.Error(codes.NotFound, ""), credentialhost.ErrNotConfigured},
		"the call is not implemented":    {status.Error(codes.Unimplemented, ""), credentialhost.ErrNotConfigured},
		"the issuer is unavailable":      {status.Error(codes.Unavailable, ""), credentialhost.ErrUnavailable},
		"the bind is lost":               {status.Error(codes.Unauthenticated, ""), credentialhost.ErrUnavailable},
		"the bind is not made":           {status.Error(codes.FailedPrecondition, ""), credentialhost.ErrUnavailable},
		"the issuer failed":              {status.Error(codes.Internal, ""), credentialhost.ErrUnavailable},
		"the call ran out of time":       {fmt.Errorf("%w: %s", context.DeadlineExceeded, storedSentinel), credentialhost.ErrUnavailable},
		"an error that is only its text": {errors.New(storedSentinel), credentialhost.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			got := issuerFailure(tc.err)

			require.Equal(t, tc.want, got)
			require.NotContains(t, got.Error(), storedSentinel)
		})
	}
	_, err := issuedOf(credential.IssuerDeclaration{}, credential.Pending{Handle: []byte("handle"), RetryAfter: time.Second}, nil)
	require.Error(t, err, "a continuation is not a lease: this host serves issuers that do not ask a person")
	_, err = issuedOf(credential.IssuerDeclaration{}, nil, nil)
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
}

// The answer of an issuer that the cache cannot make anything of for good parks the recipe at the first failure, and an answer that may
// end by itself does not: a person is told that attention is needed, and the issuer is not asked again for a lease that nothing serves.
func TestAnAnswerThatNoRetryMendsParksTheRecipeAtTheFirstFailureAndAnotherDoesNot(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		answer error
		parked bool
	}{
		"data loss: the SDK refused what the issuer made": {status.Error(codes.DataLoss, ""), credentialhost.ErrSignInRequired, true},
		"a person is needed":                              {&credential.FailureError{Kind: credential.ErrInteractionRequired}, credentialhost.ErrSignInRequired, true},
		"the issuer is unavailable":                       {status.Error(codes.Unavailable, ""), credentialhost.ErrUnavailable, false},
		"the issuer failed with a sentence":               {errors.New(storedSentinel), credentialhost.ErrUnavailable, false},
		"access is to be given":                           {&credential.FailureError{Kind: credential.ErrAccessRequired}, credentialhost.ErrAccessRequired, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedFixture(t)
			f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) { return nil, tc.err }
			id := f.create(goodRecipe())
			asker := who(issuedConsumer)
			changes := make(chan credential.Replacement, 8)
			snapshot, end, err := f.issued.Cache().Subscribe(t.Context(), asker, id, func(next credential.Replacement) { changes <- next })
			require.NoError(t, err)
			defer end()
			require.Equal(t, credential.StatusIssuing, snapshot.Status)

			_, err = f.issued.Cache().Lease(t.Context(), asker, id)

			require.Equal(t, tc.answer, err)
			require.NotContains(t, err.Error(), storedSentinel)
			require.Len(t, f.client.asked(), 1)
			if tc.parked {
				require.Equal(t, credential.StatusNeedsInteraction, (<-changes).Status, "attention is needed, and the plugin is told")
				_, err = f.issued.Cache().Lease(t.Context(), asker, id)
				require.Equal(t, credentialhost.ErrSignInRequired, err, "and asked again, the recipe still needs it")
				require.Len(t, f.client.asked(), 1, "with no other attempt at the issuer")
				require.True(t, f.issued.Reset(issuedConsumer, id), "until a person has acted")
				return
			}
			require.Empty(t, changes, "a failure that ends by itself is not a status")
			require.False(t, f.issued.Reset(issuedConsumer, id), "and the recipe is not one that needs a person")
		})
	}

	t.Run("a backend that panics fails the attempt and does not end the host", func(t *testing.T) {
		f := newIssuedFixture(t)
		f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) { panic(storedSentinel) }
		id := f.create(goodRecipe())

		_, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)

		require.ErrorIs(t, err, credentialhost.ErrUnavailable)
		require.NotContains(t, err.Error(), storedSentinel)
	})
}

// A call to an issuer plugin that panics is told as a failure that may end, whichever call it is, and the host says that it panicked,
// with the call, the issuer plugin and a fixed reason: what was raised may hold what the issuer made, and is in no line of the log.
func TestACallToAnIssuerPluginThatPanicsIsToldAsAFailureThatMayEndAndLoggedWithAFixedReasonAndNothingOfWhatWasRaised(t *testing.T) {
	recipe := credentialhost.Recipe{Issuer: credential.IssuerRef{Plugin: issuerOne, Issuer: "k8s"}, Type: credential.TypeBearer, Candidate: "ttl60s"}
	for call, run := range map[string]func(context.Context, issuedBackend) error{
		"issue": func(ctx context.Context, b issuedBackend) error {
			_, err := b.Issue(ctx, credentialhost.IssueCall{Recipe: recipe, Operation: "an-operation", MaxTTL: time.Hour})
			return err
		},
		"renew": func(ctx context.Context, b issuedBackend) error {
			_, err := b.Renew(ctx, credentialhost.RenewCall{Recipe: recipe, Operation: "an-operation", MaxTTL: time.Hour})
			return err
		},
	} {
		t.Run(call, func(t *testing.T) {
			f := newIssuedFixture(t)
			f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) { panic(storedSentinel) }
			f.client.renew = func(credential.LeaseOperation) (credential.IssueResult, error) { panic(storedSentinel) }

			err := run(t.Context(), issuedBackend{processOf: f.processOf, logger: f.records.logger})

			require.ErrorIs(t, err, credentialhost.ErrUnavailable)
			said := slices.DeleteFunc(f.logs.rendered(), func(line string) bool { return !strings.Contains(line, issuerPanicked) })
			require.Len(t, said, 1, "the host says once that the call panicked")
			require.Contains(t, said[0], " call="+call+"|")
			require.Contains(t, said[0], " pluginID="+issuerOne+"|")
			require.Contains(t, said[0], " reason=panic|")
			require.NotContains(t, strings.Join(f.logs.rendered(), "\n"), storedSentinel, "and nothing of what was raised is in the log")
		})
	}
}

// The uninstall of the issuer erases the recipes that name it, whichever plugin they were made for, with the records that it owned itself, and
// no other.
func TestTheUninstallOfAnIssuerErasesTheRecipesThatNameItAndNoOthers(t *testing.T) {
	f := newIssuedFixture(t)
	f.bindProcess(issuerTwo, f.issuerProcess("k8s", credential.TypeBearer))
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	named := f.create(goodRecipe())
	other := goodRecipe()
	other.IssuerPlugin = issuerTwo
	kept := f.create(other)
	foreign, err := f.issued.Create(t.Context(), goodRecipe())
	require.NoError(t, err)
	entered := f.createToken(issuedConsumer, "entered-secret")
	lease, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), named)
	require.NoError(t, err)
	defer f.issued.Cache().Release(lease)

	require.NoError(t, f.records.OnPluginUninstalled(t.Context(), issuerOne))

	require.Equal(t, []credentialhost.CredentialID{kept}, f.recipesOf(issuedConsumer), "what names the plugin is erased, and what names another is not")
	require.Equal(t, []credentialhost.CredentialID{kept}, f.recipesOf(issuedOther), "whichever plugin it was made for")
	_, ok := f.issued.Cache().Current(t.Context(), who(issuedConsumer), named)
	require.False(t, ok, "and what the cache served of it is forgotten")
	_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), named)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "so that nothing is served for a recipe that is gone")
	_, err = f.issued.Cache().Lease(t.Context(), who(issuedOther), foreign)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	infos, err := f.stored.List(t.Context())
	require.NoError(t, err)
	require.Len(t, infos, 1)
	require.Equal(t, entered, infos[0].ID, "the credentials that were entered are the host's, and stay")
}

// When the store cannot be read, the erasure of the recipes that name the issuer is owed with the erasure of its own records, and is
// made when the plugin's ID is installed again, so that a plugin installed later under it inherits none.
func TestTheErasureOfTheRecipesThatNameAnIssuerIsOwedWhenTheStoreCannotBeReadAndIsSettledByTheInstallThatFollows(t *testing.T) {
	f := newIssuedFixture(t)
	f.create(goodRecipe())
	unlock := f.lock()

	require.NoError(t, f.records.OnPluginUninstalled(t.Context(), issuerOne), "the uninstall completes, with its erasure owed")

	require.ErrorIs(t, f.records.settleOwner(t.Context(), issuerOne), errStoreNotReady, "an install cannot settle it while the store cannot be read")
	unlock()
	require.Equal(t, []string{issuerOne}, owedOnDisk(t, f.svc.Root()), "so that it is owed when the store can be read")
	require.NoError(t, f.records.settleOwner(t.Context(), issuerOne), "the install of the ID settles what the uninstall owed")
	require.Empty(t, owedOnDisk(t, f.svc.Root()))
	require.Empty(t, f.recipesOf(issuedConsumer), "and the recipes that named the plugin are gone with it: nothing is inherited")
}

// A plugin that was uninstalled while the store could not be read, and is installed again before it can be, is owed the erasure of the
// recipes that name it, whoever owns them, and the plugin that is installed under its ID inherits none. Whoever meets a recipe of the old
// plugin first, when the store can be read again, has the erasure made before it is served, listed, read, bound or written for.
func TestARecipeOfAPluginThatWasUninstalledWhileTheStoreCouldNotBeReadIsNotInheritedByThePluginInstalledUnderItsID(t *testing.T) {
	for name, first := range map[string]func(t *testing.T, f *issuedFixture, old credentialhost.CredentialID){
		"a plugin that asks for a lease": func(t *testing.T, f *issuedFixture, old credentialhost.CredentialID) {
			_, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), old)
			require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
		},
		"a list of the plugin's recipes": func(t *testing.T, f *issuedFixture, _ credentialhost.CredentialID) {
			require.Empty(t, f.recipesOf(issuedConsumer))
		},
		"a read of the recipe": func(t *testing.T, f *issuedFixture, old credentialhost.CredentialID) {
			_, err := f.issued.Info(t.Context(), old)
			require.ErrorIs(t, err, ErrCredentialNotFound)
		},
		"the check of what a connection may be bound to": func(t *testing.T, f *issuedFixture, old credentialhost.CredentialID) {
			host, err := f.records.HostView(t.Context())
			require.NoError(t, err)
			found, err := credentialAt(t.Context(), host, old)
			require.NoError(t, err)
			require.Equal(t, credentialGone, found.finding)
		},
		"a recipe that is made for the plugin that is installed": func(t *testing.T, f *issuedFixture, _ credentialhost.CredentialID) {
			fresh := f.create(goodRecipe())
			require.Equal(t, []credentialhost.CredentialID{fresh}, f.recipesOf(issuedConsumer), "the new recipe is kept, and the old one is not")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedFixture(t)
			old := f.create(goodRecipe())
			foreign, err := f.issued.Create(t.Context(), goodRecipe())
			require.NoError(t, err)
			unlock := f.lock()
			require.NoError(t, f.records.OnPluginUninstalled(t.Context(), issuerOne), "the uninstall completes, with its erasure owed")
			f.unbind(issuerOne)
			f.bindProcess(issuerOne, f.issuerProcess("k8s", credential.TypeBearer)) // the plugin is installed again, and its bind is made
			require.ErrorIs(t, f.records.settleOwner(t.Context(), issuerOne), errStoreNotReady, "the install cannot settle what is owed")
			unlock()
			require.Equal(t, []string{issuerOne}, owedOnDisk(t, f.svc.Root()), "and it is owed still when the store can be read")

			first(t, f, old)

			require.Empty(t, f.client.asked(), "nothing was asked of the plugin that is installed under the ID, for a recipe of the old one")
			require.Empty(t, owedOnDisk(t, f.svc.Root()), "the erasure was made")
			require.NotContains(t, f.recipesOf(issuedConsumer), old)
			require.NotContains(t, f.recipesOf(issuedOther), foreign, "the recipes that name the plugin are gone, whichever plugin they were made for")
			_, err = f.issued.Info(t.Context(), foreign)
			require.ErrorIs(t, err, ErrCredentialNotFound)
		})
	}
}

// A recipe that was read before another caller made the erasure that its issuer was owed is not what the store holds when the reader
// goes on: the reader that saw the erasure owed when it began reads the recipe again, and what it read is not told of.
func TestARecipeThatWasReadBeforeAnotherCallerMadeTheErasureOwedForItsIssuerIsReadAgainAndNotTold(t *testing.T) {
	f := newIssuedFixture(t)
	old := f.create(goodRecipe())
	unlock := f.lock()
	require.NoError(t, f.records.OnPluginUninstalled(t.Context(), issuerOne), "the uninstall completes, with its erasure owed")
	f.unbind(issuerOne)
	f.bindProcess(issuerOne, f.issuerProcess("k8s", credential.TypeBearer))
	hooked := &hookedStore{}
	f.front = func(store *credentialstore.Store) recordStore {
		hooked.Store = store
		return hooked
	}
	unlock()
	read, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	hooked.hooks(func(_ string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		record, err := next()
		once.Do(func() {
			close(read)
			<-proceed
		})
		return record, err
	}, nil)
	answer := make(chan error, 1)
	go func() {
		_, err := f.issued.Info(t.Context(), old)
		answer <- err
	}()
	receive(t, read, "the reader has read the recipe")

	require.NoError(t, f.records.settleOwner(t.Context(), issuerOne), "another caller makes the erasure")
	close(proceed)

	require.ErrorIs(t, receive(t, answer, "the reader"), ErrCredentialNotFound)
}

// A recipe is the host's: the uninstall of the plugin that it was made for leaves it, and has the cache forget what it served that plugin.
func TestTheUninstallOfAConsumerLeavesItsRecipesAndTheCacheForgetsWhatItServedIt(t *testing.T) {
	f := newIssuedFixture(t)
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	id := f.create(goodRecipe())
	watched := make(chan credential.Replacement, 4)
	_, end, err := f.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), id, func(next credential.Replacement) { watched <- next })
	require.NoError(t, err)
	defer end()
	lease, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.NoError(t, err)
	defer f.issued.Cache().Release(lease)
	require.Equal(t, credential.StatusActive, (<-watched).Status)

	require.NoError(t, f.records.OnPluginUninstalled(t.Context(), issuedConsumer))

	require.Equal(t, []credentialhost.CredentialID{id}, f.recipesOf(issuedConsumer), "the recipe stays")
	require.Equal(t, credential.StatusUnbound, (<-watched).Status, "what watched the lease of the plugin is told that it is gone")
	_, ok := f.issued.Cache().Current(t.Context(), who(issuedConsumer), id)
	require.False(t, ok, "and the cache holds nothing of what it served the plugin")
}

// Deleting a recipe makes the cache forget it.
func TestADeletedRecipeIsForgottenByTheCache(t *testing.T) {
	f := newIssuedFixture(t)
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	id := f.create(goodRecipe())
	lease, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.NoError(t, err)
	defer f.issued.Cache().Release(lease)

	require.NoError(t, f.issued.Delete(t.Context(), id))

	_, ok := f.issued.Cache().Current(t.Context(), who(issuedConsumer), id)
	require.False(t, ok)
	_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
}

// A recipe whose issuer is not running is not served and not made an entry of, and one whose issuer no longer declares what it was made
// for is not configured.
func TestARecipeWhoseIssuerIsNotRunningOrNoLongerDeclaresWhatItWasMadeForIsNotServed(t *testing.T) {
	f := newIssuedFixture(t)
	id := f.create(goodRecipe())
	f.unbind(issuerOne)
	_, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	require.Empty(t, f.client.asked())

	f.bindProcess(issuerOne, f.issuerProcess("k8s", "another.type/v1"))
	_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "the issuer produces another type now")
	f.bindProcess(issuerOne, f.issuerProcess("renamed", credential.TypeBearer))
	_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "or does not declare the issuer")
	require.Empty(t, f.client.asked(), "and nothing was asked of it")
}

// The meta of a recipe is read back as it was written, and nothing that this host did not write is read as one: a record that
// another layout, a damaged field or a bound that is not allowed would make is not a recipe, so that nothing is served for it and no
// uninstall acts on what it says.
func TestTheMetaOfARecipeIsReadBackAsItWasWrittenAndNothingElseIsRead(t *testing.T) {
	meta := issuedMeta{
		typeID: credential.TypeBearer, label: "a label", created: time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC),
		issuerPlugin: "issuer-one", issuer: "k8s", key: "a key", maxTTL: 90 * time.Minute,
	}
	encoded := encodeIssuedMeta(meta)
	require.Len(t, encoded, issuedMetaEntries)
	got, ok := decodeIssuedMeta(credentialstore.KindCredential, encoded)
	require.True(t, ok)
	require.Equal(t, meta, got)
	capless := meta
	capless.maxTTL = 0
	got, ok = decodeIssuedMeta(credentialstore.KindCredential, encodeIssuedMeta(capless))
	require.True(t, ok, "a recipe with no cap of its own")
	require.Equal(t, capless, got)

	change := func(entries ...string) map[string]string {
		changed := encodeIssuedMeta(meta)
		for i := 0; i < len(entries); i += 2 {
			if entries[i+1] == "" {
				delete(changed, entries[i])
			} else {
				changed[entries[i]] = entries[i+1]
			}
		}
		return changed
	}
	for name, bad := range map[string]map[string]string{
		"an entry that is missing":                       change(issuedMetaKey, ""),
		"another layout":                                 change(storedMetaFormat, "1"),
		"a layout that is not known":                     change(storedMetaFormat, "4"),
		"another source":                                 change(issuedMetaSource, "stored"),
		"an entry that is not one":                       change("extra", "entry"),
		"a time that is not in UTC":                      change(storedMetaCreated, "2030-01-02T04:04:05.000000006+01:00"),
		"a time that is not a time":                      change(storedMetaCreated, "yesterday"),
		"a cap with a sign":                              change(issuedMetaMaxTTL, "+5000000000"),
		"a cap with a leading zero":                      change(issuedMetaMaxTTL, "05000000000"),
		"a cap that is not a number":                     change(issuedMetaMaxTTL, "an hour"),
		"a cap below the least that the cache can serve": change(issuedMetaMaxTTL, strconv.FormatInt(int64(credentialhost.MinLeaseTTL)-1, 10)),
		"a cap of a second, which leaves no lease":       change(issuedMetaMaxTTL, "1000000000"),
		"a cap above the longest lease":                  change(issuedMetaMaxTTL, strconv.FormatInt(int64(credentialhost.MaxLeaseTTL)+1, 10)),
		"a negative cap":                                 change(issuedMetaMaxTTL, "-1000000000"),
		"an issuer plugin that is not one":               change(issuedMetaIssuerPlugin, "not a plugin"),
		"an issuer that is not printable":                change(issuedMetaIssuer, "k8s\x00"),
		"a key that is too long":                         change(issuedMetaKey, strings.Repeat("k", maxIssuedTextBytes+1)),
		"a type that is missing":                         change(storedMetaType, ""),
		"a label that is not one":                        change(storedMetaLabel, ""),
	} {
		t.Run(name, func(t *testing.T) {
			_, readable := decodeIssuedMeta(credentialstore.KindCredential, bad)
			require.False(t, readable)
			require.False(t, isIssuedSummary(credentialstore.Summary{Kind: credentialstore.KindCredential, Meta: bad}))
		})
	}
	_, ok = decodeIssuedMeta(credentialstore.Kind("another"), encoded)
	require.False(t, ok, "a record of another kind")
	require.False(t, isIssuedSummary(credentialstore.Summary{Kind: credentialstore.KindCredential, Meta: encoded, Damaged: true}),
		"a record that failed authentication is not read for what it says")

	parameters, inputs, ok := decodeIssuedSecret([]byte{issuedSecretLayout}, 0, 0)
	require.True(t, ok)
	require.Nil(t, parameters)
	require.Nil(t, inputs)
	for _, secret := range [][]byte{nil, {}, {issuedSecretLayout + 1}, {issuedSecretLayout, 0}} {
		_, _, ok = decodeIssuedSecret(secret, 0, 0)
		require.False(t, ok)
	}
}

// A connection that is bound to a recipe is not started on it once the plugin that issues it was uninstalled while the store could not
// be read and is installed again: the start is what meets the recipe first when the key is back, and the erasure that is owed takes it.
func TestAStartIsRefusedForARecipeOfAnIssuerThatWasUninstalledWhileTheStoreCouldNotBeReadAndIsInstalledAgain(t *testing.T) {
	declared := credential.Inventory{Issuers: []credential.IssuerDeclaration{{ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound}}}
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(issuerOne, declared)
	view, err := f.records.HostView(t.Context())
	require.NoError(t, err)
	id := credentialhost.CredentialID(issuedIDPrefix + "ARECIPEOFTHEISSUERTHATWENT")
	require.NoError(t, f.pm.IssuedCredentials().write(t.Context(), view, id, issuedMeta{
		typeID: credential.TypeBearer, label: "a recipe", created: time.Now(), issuerPlugin: issuerOne, issuer: "k8s", key: "ttl60s", maxTTL: 0,
	}))
	one := bindingConnection("one")
	f.set(bindingPluginA, one, api, id)
	require.NoError(t, f.attach(bindingPluginA, one, 0), "the issuer runs, and a start of a connection bound to its recipe is admitted")

	custody, restore := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
	f.custody = custody
	f.held = f.open(t.Context())
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State(), "precondition: the host's store is locked")
	_, err = f.pm.UninstallPlugin(issuerOne)
	require.NoError(t, err, "the uninstall completes, with the erasure owed")
	f.install(issuerOne, declared)
	require.NoError(t, f.pm.settleOwedBeforeInstall(t.Context(), issuerOne), "and the install is not stopped by a store that cannot be read")
	require.Equal(t, []string{issuerOne}, owedOnDisk(t, f.cf.svc.Root()), "the erasure is owed still")
	f.custody = restore()
	f.held = f.open(t.Context())

	require.Equal(t, resource.ErrCredentialUnusable, f.attach(bindingPluginA, one, 1), "the recipe that the old plugin's issuer made is gone")
	require.Empty(t, owedOnDisk(t, f.cf.svc.Root()), "and the erasure was made")
}
