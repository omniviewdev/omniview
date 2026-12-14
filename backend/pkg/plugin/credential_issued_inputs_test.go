package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The inputs of a recipe, over a real credential store with the development custody, a scripted issuer that reads its input through the
// Generation of its bind as the SDK's callback does, and the lease cache of the recipes. What the issuer says is tested with a real process
// in credential_issued_chain_test.go.

// chainedType is the type of the credential that the issuer of the fixture reads as its input: one that its own plugin declares, which a
// person enters for it.
func chainedType() string { return tokenOf(issuerOne) }

// spySource is the lease source that the inputs are read from, which notes who asked, and can serve every lease as one that ends.
type spySource struct {
	inner func() credentialhost.LeaseSource

	mu       sync.Mutex
	asked    []credentialhost.Requester
	ends     *time.Time
	rejected []uint64
}

func (s *spySource) Lease(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credential.Lease, error) {
	s.mu.Lock()
	s.asked = append(s.asked, who)
	ends := s.ends
	s.mu.Unlock()
	lease, err := s.inner().Lease(ctx, who, id)
	if err == nil && ends != nil {
		lease.Expiry = credential.Until(*ends)
	}
	return lease, err
}

func (s *spySource) Release(lease credential.Lease) { s.inner().Release(lease) }

func (s *spySource) Current(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credentialhost.LeaseIdentity, bool) {
	return s.inner().Current(ctx, who, id)
}

func (s *spySource) Reject(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, handle []byte, revision uint64) error {
	s.mu.Lock()
	s.rejected = append(s.rejected, revision)
	s.mu.Unlock()
	return s.inner().Reject(ctx, who, id, handle, revision)
}

func (s *spySource) Subscribe(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	return s.inner().Subscribe(ctx, who, id, notify)
}

func (s *spySource) reads() []credentialhost.Requester {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]credentialhost.Requester(nil), s.asked...)
}

func (s *spySource) endsAt(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ends = &at
}

// chainedFixture is the issued fixture whose issuer takes one input, "session", which is a token of the issuer's own plugin.
type chainedFixture struct {
	*issuedFixture
	spy        *spySource
	generation *credentialhost.Generation
}

func newChainedFixture(t *testing.T) *chainedFixture {
	t.Helper()
	f := newIssuedFixture(t)
	f.bind(issuerOne)
	spy := &spySource{inner: func() credentialhost.LeaseSource {
		return &credentialRouter{stored: f.stored, issued: f.issued.Cache(), pins: nil}
	}}
	f.source = func() credentialhost.LeaseSource { return spy }
	cf := &chainedFixture{issuedFixture: f, spy: spy}
	cf.chain()
	return cf
}

// chain makes the issuer declare the input (and these parameters), over a Generation of its bind, as the bind of the manager makes one.
func (cf *chainedFixture) chain(parameters ...credential.Field) {
	cf.t.Helper()
	if cf.generation != nil {
		cf.generation.Close()
	}
	cf.generation = credentialhost.NewGeneration(issuerOne, cf.spy, nil)
	cf.t.Cleanup(cf.generation.Close)
	process := cf.issuerProcess("k8s", credential.TypeBearer)
	process.declarations.Issuers[0].Requires = []credential.Slot{{Name: "session", Accepts: []string{chainedType()}}}
	process.declarations.Issuers[0].Parameters = parameters
	process.credentials = cf.generation
	cf.bindProcess(issuerOne, process)
}

// parent is a credential of the issuer's plugin that the issuer reads.
func (cf *chainedFixture) parent(secret string) credentialhost.CredentialID {
	cf.t.Helper()
	return cf.createToken(issuerOne, secret)
}

// recipeOver is the good recipe, which reads the credential as its input.
func recipeOver(parent credentialhost.CredentialID) NewIssuedCredential {
	in := goodRecipe()
	in.Inputs = map[string]credentialhost.CredentialID{"session": parent}
	return in
}

// readsInput makes the issuer do what an issuer of an input does: it reads the input through the reference that the call carries, makes a
// token of what it read, and lives half of the cap that it was given.
func (cf *chainedFixture) readsInput() {
	cf.client.issue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		return cf.issueFrom(request)
	}
	cf.client.renew = func(operation credential.LeaseOperation) (credential.IssueResult, error) {
		return nil, errors.New("not scripted: " + operation.OperationID)
	}
}

func (cf *chainedFixture) issueFrom(request credential.IssueRequest) (credential.IssueResult, error) {
	if len(request.Inputs) != 1 || request.Inputs[0].Slot != "session" {
		return nil, errors.New("not the input that the issuer declares")
	}
	lease, err := cf.generation.Get(context.Background(), request.Inputs[0].Ref, nil)
	if err != nil {
		return nil, err
	}
	session := string(lease.Material["token"])
	cf.generation.ReleaseLease(lease)
	return credential.Issued(
		credential.Material{"token": []byte("chain." + session + "." + request.OperationID)}, credential.Until(time.Now().Add(request.MaxTTL/2)),
	), nil
}

// issueAs is a call of the backend of the recipes, as the cache makes it, for the recipe that the ID names.
func (cf *chainedFixture) backend() issuedBackend {
	return issuedBackend{processOf: cf.processOf, source: cf.source, logger: cf.records.logger}
}

// recipeOf is what the lease cache is told of the recipe: what the recipe book reads.
func (cf *chainedFixture) recipeOf(id credentialhost.CredentialID) credentialhost.Recipe {
	cf.t.Helper()
	recipe, err := issuedBook{issued: cf.issued}.Recipe(cf.t.Context(), who(issuedConsumer), id)
	require.NoError(cf.t, err)
	return recipe
}

func (cf *chainedFixture) issueOnce(id credentialhost.CredentialID, maxTTL time.Duration) (credentialhost.Issued, error) {
	cf.t.Helper()
	return cf.backend().Issue(cf.t.Context(), credentialhost.IssueCall{Recipe: cf.recipeOf(id), Operation: "an-operation", MaxTTL: maxTTL})
}

func TestARecipeThatNamesInputsIsWrittenInFormat4AndReadBackWholeAndListed(t *testing.T) {
	cf := newChainedFixture(t)
	cf.issued.now = func() time.Time { return time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC) }
	parent := cf.parent("parent-secret")
	in := recipeOver(parent)
	in.MaxTTL = 90 * time.Minute

	id := cf.create(in)

	view, err := cf.records.HostView(t.Context())
	require.NoError(t, err)
	record, err := view.Get(t.Context(), string(id))
	require.NoError(t, err)
	defer record.Wipe()
	require.Equal(t, map[string]string{
		"format": "4", "source": "issued", "type": "core.bearer/v1", "label": "the fake", "created": "2030-01-02T03:04:05.000000006Z",
		"issuer_plugin": "issuer-one", "issuer": "k8s", "key": "ttl60s", "max_ttl": "5400000000000", "params": "0", "inputs": "1",
	}, record.Meta, "format 4: the meta of format 3 and the count of inputs, which may be the only thing that the recipe has")
	secret := append([]byte{2, 0, 1, 7}, "session"...)
	secret = append(secret, byte(len(parent)))
	secret = append(secret, parent...)
	require.Equal(t, secret, record.Secret(), "layout 2: no parameters, one input, which is the name of the input and the ID of the credential")
	require.NotContains(t, string(record.Secret()), "parent-secret", "and nothing of the credential's material")

	info, err := cf.issued.Info(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, map[string]credentialhost.CredentialID{"session": parent}, info.Inputs)
	require.Equal(t, credential.TypeBearer, info.Type)
	listed, err := cf.issued.List(t.Context())
	require.NoError(t, err)
	require.Equal(t, []IssuedCredentialInfo{info}, listed, "the list says what the recipe reads: the IDs, which are no secret")
	require.Equal(t, credentialhost.Recipe{
		Issuer: credential.IssuerRef{Plugin: issuerOne, Issuer: "k8s"}, Type: credential.TypeBearer, Candidate: "ttl60s",
		Inputs: map[string]credentialhost.CredentialID{"session": parent}, MaxTTL: 90 * time.Minute,
		Revocation: credential.TTLBound, Label: info.Label,
	}, cf.recipeOf(id), "and what the lease cache is told, with the class of the issuer and the label that the person gave it")

	// With typed parameters as well, which the meta counts and the secret holds before the inputs.
	cf.chain(typedParameters()...)
	typed := recipeOver(parent)
	typed.Parameters = map[string]string{"role": "view"}
	typedID := cf.create(typed)
	typedRecord, err := view.Get(t.Context(), string(typedID))
	require.NoError(t, err)
	defer typedRecord.Wipe()
	require.Equal(t, "4", typedRecord.Meta["format"])
	require.Equal(t, "1", typedRecord.Meta["params"])
	require.Equal(t, "1", typedRecord.Meta["inputs"])
	_, got, err := cf.issued.fetch(t.Context(), view, typedID)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"role": "view"}, got.parameters)
	require.Equal(t, map[string]credentialhost.CredentialID{"session": parent}, got.inputs)
}

// A recipe that has no inputs is written as it was before they could be named: with parameters in format 3, and with none in format 2.
func TestARecipeThatNamesNoInputIsWrittenAsItWasBeforeInputsExisted(t *testing.T) {
	meta := issuedMeta{
		typeID: credential.TypeBearer, label: "a label", created: time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC),
		issuerPlugin: "issuer-one", issuer: "k8s", key: "a key", maxTTL: 0, parameters: map[string]string{"role": "view"},
	}

	got := encodeIssuedMeta(meta)

	require.Equal(t, "3", got["format"])
	require.Len(t, got, issuedMetaEntriesParameters)
	require.NotContains(t, got, issuedMetaInputs)
	require.Equal(t, []byte{2, 1, 4, 'r', 'o', 'l', 'e', 0, 4, 'v', 'i', 'e', 'w', 0}, encodeIssuedSecret(meta.parameters, nil))
	meta.parameters = nil
	require.Equal(t, "2", encodeIssuedMeta(meta)["format"])
	require.Equal(t, []byte{1}, encodeIssuedSecret(nil, nil))
}

// beforeInputsDecodeMeta is the decoder of the meta of a recipe that the host had before a recipe could name inputs, as it was: formats
// 2 and 3 and no other.
func beforeInputsDecodeMeta(kind credentialstore.Kind, meta map[string]string) bool {
	if kind != credentialstore.KindCredential || meta["source"] != "issued" {
		return false
	}
	switch {
	case meta["format"] == "2" && len(meta) == 9:
		return true
	case meta["format"] == "3" && len(meta) == 10:
		count, err := strconv.Atoi(meta["params"])
		return err == nil && count >= 1 && count <= 16 && strconv.Itoa(count) == meta["params"]
	}
	return false
}

// A host that predates the inputs reads the record of a recipe that names some as a record in a layout that it does not know: it lists it as
// unreadable, where its user can delete it, and refuses a start that is bound to it, because the recipe is a credential that it does not
// have. Every other recipe and credential is read as before.
func TestAHostThatPredatesInputsRefusesTheRecipeThatNamesThemAndNoOther(t *testing.T) {
	cf := newChainedFixture(t)
	parent := cf.parent("parent-secret")
	chained := cf.create(recipeOver(parent))
	cf.chain(typedParameters()...)
	typedChained := recipeOver(parent)
	typedChained.Parameters = map[string]string{"role": "view"}
	chainedWithParameters := cf.create(typedChained)
	cf.bindProcess(issuerOne, cf.issuerProcess("k8s", credential.TypeBearer))
	plain := cf.create(goodRecipe())
	cf.takes(typedParameters()...)
	typed := cf.create(recipeWith(map[string]string{"role": "view"}))
	entered := cf.createToken(issuedConsumer, "entered-secret")

	view, err := cf.records.HostView(t.Context())
	require.NoError(t, err)
	summaries, err := view.ListWithDamaged(t.Context())
	require.NoError(t, err, "the store reads, with the records in it")
	require.Equal(t, credentialstore.Ready, cf.store.State())
	read := map[credentialhost.CredentialID]string{}
	for _, summary := range summaries {
		require.False(t, summary.Damaged)
		id := credentialhost.CredentialID(summary.ID)
		_, enteredOne := decodeStoredMeta(summary.Kind, summary.Meta)
		switch {
		case enteredOne:
			read[id] = "entered"
		case beforeInputsDecodeMeta(summary.Kind, summary.Meta):
			read[id] = "recipe"
		default:
			read[id] = "unreadable"
			require.Equal(t, CredentialUnreadable, infoOfSummary(summary).Status, "and listed so, it can be deleted")
		}
	}
	require.Equal(t, map[credentialhost.CredentialID]string{
		plain: "recipe", typed: "recipe", chained: "unreadable", chainedWithParameters: "unreadable", entered: "entered", parent: "entered",
	}, read, "the recipes that name no input, and the credential that was entered, are read as they were")
}

// A recipe that this host did not make is not read as one: every meta and every secret that encodeIssuedMeta and encodeIssuedSecret could
// not have made is refused.
func TestTheMetaAndTheSecretOfARecipeThatNamesInputsAreReadBackAsTheyWereWrittenAndNothingElseIsRead(t *testing.T) {
	meta := issuedMeta{
		typeID: credential.TypeBearer, label: "a label", created: time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC),
		issuerPlugin: "issuer-one", issuer: "k8s", key: "a key", maxTTL: 0,
		parameters: map[string]string{"role": "view"}, inputs: map[string]credentialhost.CredentialID{"session": "PARENT", "login": "OTHER.ID-1"},
	}
	encoded := encodeIssuedMeta(meta)
	got, ok := decodeIssuedMeta(credentialstore.KindCredential, encoded)
	require.True(t, ok)
	require.Equal(t, 1, got.parameterCount)
	require.Equal(t, 2, got.inputCount)
	require.Nil(t, got.inputs, "the meta says how many, and the IDs are in the secret")
	secret := encodeIssuedSecret(meta.parameters, meta.inputs)
	parameters, inputs, ok := decodeIssuedSecret(secret, got.parameterCount, got.inputCount)
	require.True(t, ok)
	require.Equal(t, meta.parameters, parameters)
	require.Equal(t, meta.inputs, inputs)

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
		"no count of inputs":                 change(issuedMetaInputs, ""),
		"a count of no inputs":               change(issuedMetaInputs, "0"),
		"a count above the most":             change(issuedMetaInputs, "17"),
		"a count with a leading zero":        change(issuedMetaInputs, "02"),
		"a count of inputs that is not one":  change(issuedMetaInputs, "two"),
		"no count of parameters":             change(issuedMetaParameters, ""),
		"a count of parameters above":        change(issuedMetaParameters, "17"),
		"a count of parameters with a sign":  change(issuedMetaParameters, "+1"),
		"inputs in the layout of parameters": change(storedMetaFormat, issuedFormatParameters),
		"inputs in the layout of none":       change(storedMetaFormat, issuedFormat),
		"another entry":                      change("extra", "entry"),
	} {
		t.Run(name, func(t *testing.T) {
			_, readable := decodeIssuedMeta(credentialstore.KindCredential, bad)
			require.False(t, readable)
		})
	}
	noParameters := meta
	noParameters.parameters = nil
	_, ok = decodeIssuedMeta(credentialstore.KindCredential, encodeIssuedMeta(noParameters))
	require.True(t, ok, "a count of no parameters is read in format 4, where the inputs are all that the recipe has")

	one := func(name, id string) []byte {
		return append(append([]byte{byte(len(name))}, name...), append([]byte{byte(len(id))}, id...)...)
	}
	good := encodeIssuedSecret(nil, map[string]credentialhost.CredentialID{"session": "PARENT"})
	require.Equal(t, append([]byte{2, 0, 1}, one("session", "PARENT")...), good)
	for name, tc := range map[string]struct {
		secret []byte
		params int
		inputs int
	}{
		"the layout of nothing":                    {[]byte{issuedSecretLayout}, 0, 1},
		"another layout":                           {append([]byte{3}, good[1:]...), 0, 1},
		"a count of inputs that is not the meta's": {good, 0, 2},
		"a count of parameters that is not":        {good, 1, 1},
		"nothing":                                  {nil, 0, 1},
		"an input that is cut":                     {good[:len(good)-1], 0, 1},
		"bytes after the end":                      {append(bytes.Clone(good), 0), 0, 1},
		"names that are not in order":              {append(append([]byte{2, 0, 2}, one("session", "A")...), one("login", "B")...), 0, 2},
		"a name twice":                             {append(append([]byte{2, 0, 2}, one("session", "A")...), one("session", "B")...), 0, 2},
		"a name that is empty":                     {append([]byte{2, 0, 1}, one("", "A")...), 0, 1},
		"a name that is not printable":             {append([]byte{2, 0, 1}, one("se\x00ssion", "A")...), 0, 1},
		"an ID that is empty":                      {append([]byte{2, 0, 1}, one("session", "")...), 0, 1},
		"an ID that is not one":                    {append([]byte{2, 0, 1}, one("session", "not an id")...), 0, 1},
		"an ID that is too long":                   {append([]byte{2, 0, 1}, one("session", strings.Repeat("A", credentialstore.MaxIDBytes+1))...), 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, readable := decodeIssuedSecret(tc.secret, tc.params, tc.inputs)
			require.False(t, readable)
		})
	}
}

// A recipe is made of a credential for each input that the issuer declares, and of no other: each is a credential that the issuer's plugin
// entered, of a type that its input takes. The refusal says which input, when it is one that the issuer declares, and never a name or an ID
// that was entered; nothing is written, and nothing is asked of the issuer's client for a lease.
func TestARecipeWhoseInputsTheIssuerDoesNotTakeIsRefusedByTheInputAndNothingIsWrittenOrSaid(t *testing.T) {
	const leak = "LEAK-7F3A9C"
	type refusal struct {
		make      func(cf *chainedFixture) map[string]credentialhost.CredentialID
		reason    IssuedReason
		parameter string
	}
	good := func(cf *chainedFixture) credentialhost.CredentialID { return cf.parent("parent-secret") }
	for name, tc := range map[string]refusal{
		"no credential for the input": {func(*chainedFixture) map[string]credentialhost.CredentialID { return nil }, IssuedReasonInputMissing, "session"},
		"a credential for a name that the issuer does not declare": {func(cf *chainedFixture) map[string]credentialhost.CredentialID {
			return map[string]credentialhost.CredentialID{"session": good(cf), leak: good(cf)}
		}, IssuedReasonInputUnknown, ""},
		"a credential for the wrong name only": {func(cf *chainedFixture) map[string]credentialhost.CredentialID {
			return map[string]credentialhost.CredentialID{leak: good(cf)}
		}, IssuedReasonInputUnknown, ""},
		"a credential that is not there": {func(*chainedFixture) map[string]credentialhost.CredentialID {
			return map[string]credentialhost.CredentialID{"session": leak}
		}, IssuedReasonInputCredential, "session"},
		"an empty ID": {func(*chainedFixture) map[string]credentialhost.CredentialID {
			return map[string]credentialhost.CredentialID{"session": ""}
		}, IssuedReasonInputCredential, "session"},
		"a credential of a type that another plugin declares": {func(cf *chainedFixture) map[string]credentialhost.CredentialID {
			return map[string]credentialhost.CredentialID{"session": cf.createToken(issuedConsumer, leak)}
		}, IssuedReasonInputType, "session"},
		"a credential of a type that the input does not take": {func(cf *chainedFixture) map[string]credentialhost.CredentialID {
			return map[string]credentialhost.CredentialID{"session": cf.storedFixture.create(issuerOne, loginOf(issuerOne), "a login", material(map[string]string{
				"user": "u", "secret": leak,
			}))}
		}, IssuedReasonInputType, "session"},
		"a recipe, which is not read as an input yet": {func(cf *chainedFixture) map[string]credentialhost.CredentialID {
			view, err := cf.records.HostView(t.Context())
			require.NoError(t, err)
			id := credentialhost.CredentialID(issuedIDPrefix + "ARECIPEOFTHEISSUERSOWN")
			require.NoError(t, cf.issued.write(t.Context(), view, id, issuedMeta{
				typeID: chainedType(), label: "a recipe", created: time.Now(), issuerPlugin: issuerTwo, issuer: "k8s", key: "ttl60s",
			}))
			return map[string]credentialhost.CredentialID{"session": id}
		}, IssuedReasonInputCredential, "session"},
	} {
		t.Run(name, func(t *testing.T) {
			cf := newChainedFixture(t)
			in := goodRecipe()
			in.Inputs = tc.make(cf)
			recipes := cf.recipesOf(issuedConsumer)

			_, err := cf.issued.Create(t.Context(), in)

			var invalid *IssuedCredentialError
			require.ErrorAs(t, err, &invalid)
			require.Equal(t, tc.reason, invalid.Reason)
			require.Equal(t, tc.parameter, invalid.Parameter, "the input that the issuer declares, when the refusal is about one")
			require.NotContains(t, err.Error(), leak, "nothing that was entered is in the refusal")
			told := asAppError(t, frontendError(err))
			require.NotContains(t, told.Error(), leak)
			require.NotContains(t, told.Detail, leak)
			require.Equal(t, tc.parameter, told.Instance, "and the input is the instance of the error, so that a form can mark it")
			require.Equal(t, recipes, cf.recipesOf(issuedConsumer), "nothing was written")
			require.Empty(t, cf.client.asked(), "and nothing was asked of the issuer")
		})
	}

	t.Run("an issuer that declares no input takes none", func(t *testing.T) {
		f := newIssuedFixture(t)
		in := goodRecipe()
		in.Inputs = map[string]credentialhost.CredentialID{"session": "ANYTHING"}

		_, err := f.issued.Create(t.Context(), in)

		var invalid *IssuedCredentialError
		require.ErrorAs(t, err, &invalid)
		require.Equal(t, IssuedReasonInputUnknown, invalid.Reason)
	})
}

// A credential that is deleted while the recipe is being made is not named by it: the credential is read under the gate that a delete takes.
func TestARecipeIsNotMadeOverACredentialThatIsDeletedFirstAndTheIssuerIsStillServedWhatItReads(t *testing.T) {
	cf := newChainedFixture(t)
	parent := cf.parent("parent-secret")
	require.NoError(t, cf.stored.Delete(t.Context(), parent))

	_, err := cf.issued.Create(t.Context(), recipeOver(parent))

	var invalid *IssuedCredentialError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, IssuedReasonInputCredential, invalid.Reason)
	require.Empty(t, cf.recipesOf(issuedConsumer))
}

// The chain that a recipe makes is at most four hops long: a recipe that reads credentials that were entered is one, and a recipe that
// reads a recipe is one more than it.
func TestTheDepthOfAChainOfRecipesIsOneMoreThanTheDeepestOfItsInputsAndAtMostFour(t *testing.T) {
	require.Equal(t, 0, chainDepth(nil), "a recipe that reads nothing has no chain")
	require.Equal(t, 1, chainDepth([]int{0}), "one that reads a credential that was entered is one hop")
	require.Equal(t, 1, chainDepth([]int{0, 0, 0}))
	require.Equal(t, 2, chainDepth([]int{0, 1}), "and the deepest of its inputs says how many more")
	require.Equal(t, maxChainDepth, chainDepth([]int{0, 3, 2}))
	require.Greater(t, chainDepth([]int{maxChainDepth}), maxChainDepth, "a recipe over a recipe that is at the most is over it")
}

// The issuer of a recipe that has inputs is served when it declares them, and a recipe that the issuer no longer declares the inputs of is
// not served: the lease cache is told that the credential is not configured, and the host does not start a connection that is bound to it.
func TestARecipeIsServedByAnIssuerThatDeclaresItsInputsAndByNoOtherByNameOrByCount(t *testing.T) {
	cf := newChainedFixture(t)
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))
	info, err := cf.issued.Info(t.Context(), id)
	require.NoError(t, err)
	require.True(t, cf.issued.canAsk(info))
	recipe := cf.recipeOf(id)

	for name, requires := range map[string][]credential.Slot{
		"an input of another name":          {{Name: "login", Accepts: []string{chainedType()}}},
		"two inputs, one of the name":       {{Name: "session", Accepts: []string{chainedType()}}, {Name: "login", Accepts: []string{chainedType()}}},
		"no input at all":                   nil,
		"the input, in the order of others": {{Name: "other", Accepts: []string{chainedType()}}, {Name: "session", Accepts: []string{chainedType()}}},
	} {
		t.Run(name, func(t *testing.T) {
			process := cf.issuerProcess("k8s", credential.TypeBearer)
			process.declarations.Issuers[0].Requires = requires
			process.credentials = cf.generation
			cf.bindProcess(issuerOne, process)

			_, readErr := issuedBook{issued: cf.issued}.Recipe(t.Context(), who(issuedConsumer), id)
			require.ErrorIs(t, readErr, credentialhost.ErrNotConfigured)
			require.False(t, cf.issued.canAsk(info), "the issuer cannot be asked for it")
			_, issueErr := cf.backend().Issue(t.Context(), credentialhost.IssueCall{Recipe: recipe, Operation: "an-operation", MaxTTL: time.Hour})
			require.ErrorIs(t, issueErr, credentialhost.ErrNotConfigured)
			require.Empty(t, cf.client.asked(), "and is not asked")
		})
	}
}

func TestTheIssuerOfAChainIsReadTheCredentialThatTheRecipeNamesAndNothingElseOfTheHost(t *testing.T) {
	cf := newChainedFixture(t)
	cf.readsInput()
	parent := cf.parent("parent-secret")
	other := cf.parent("another-secret")
	id := cf.create(recipeOver(parent))

	issued, err := cf.issueOnce(id, time.Hour)

	require.NoError(t, err)
	require.Equal(t, "chain.parent-secret.an-operation", string(issued.Material["token"]), "the issuer was served the credential that the recipe names")
	requests := cf.client.asked()
	require.Len(t, requests, 1)
	require.Equal(t, "ttl60s", requests[0].CandidateKey)
	require.True(t, requests[0].Silent)
	require.Equal(t, time.Hour, requests[0].MaxTTL, "with the cap of the recipe: a credential that was entered has no end to cap it by")
	require.Len(t, requests[0].Inputs, 1)
	require.Equal(t, "session", requests[0].Inputs[0].Slot)
	require.Nil(t, requests[0].Target)
	reads := cf.spy.reads()
	require.Len(t, reads, 2, "the credential was read twice: by the host before it asked, and by the issuer")
	for _, read := range reads {
		require.Equal(t, credentialhost.Requester{
			Plugin: issuerOne, Connection: "", Slot: "session", Revision: 0, Bind: cf.generation.ID(), Target: nil, Input: true,
		}, read, "as the plugin's input, for no connection and no target")
	}
	issued.Material.Wipe()

	_, err = cf.generation.Get(t.Context(), requests[0].Inputs[0].Ref, nil)
	require.Equal(t, codes.PermissionDenied, status.Code(err), "the reference that the call carried ended with the call: a hostile issuer that kept it is refused")
	require.Equal(t, codes.PermissionDenied, status.Code(cf.generation.Invalidate(t.Context(), requests[0].Inputs[0].Ref, []byte{1}, 1, credential.TargetRejected)))
	_, _, err = cf.generation.Watch(t.Context(), requests[0].Inputs[0].Ref, nil)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_ = other
}

// What the host finds of an input before it asks the issuer ends the attempt with no call to the issuer: the credential is gone, it needs a
// sign-in (it was rejected, or the store is locked), or its type is not one that the issuer takes now.
func TestAnInputThatCannotBeReadEndsTheAttemptBeforeTheIssuerIsAskedWithWhatTheInputSays(t *testing.T) {
	for name, tc := range map[string]struct {
		damage  func(cf *chainedFixture, parent credentialhost.CredentialID) func()
		failure credentialhost.InputFailure
		other   error
	}{
		"a credential that was deleted": {func(cf *chainedFixture, parent credentialhost.CredentialID) func() {
			require.NoError(t, cf.stored.Delete(t.Context(), parent))
			return func() {}
		}, credentialhost.InputGone, nil},
		"a credential that the target rejected": {func(cf *chainedFixture, parent credentialhost.CredentialID) func() {
			// The read of an input is the issuer plugin's, through no connection and with the name of the input for its slot: that is the grant
			// that its target rejects.
			read := credentialhost.Requester{Plugin: issuerOne, Slot: "session", Input: true}
			lease, err := cf.stored.Lease(t.Context(), read, parent)
			require.NoError(t, err)
			require.NoError(t, cf.stored.Reject(t.Context(), read, parent, lease.Handle, lease.Revision))
			return func() {}
		}, credentialhost.InputSignIn, nil},
		"a store that is locked": {func(cf *chainedFixture, _ credentialhost.CredentialID) func() {
			cf.flaky.fail(keycustody.ErrLocked)
			return func() { cf.flaky.fail(nil) }
		}, credentialhost.InputSignIn, nil},
		"an issuer that no longer takes the type": {func(cf *chainedFixture, _ credentialhost.CredentialID) func() {
			process := cf.issuerProcess("k8s", credential.TypeBearer)
			process.declarations.Issuers[0].Requires = []credential.Slot{{Name: "session", Accepts: []string{loginOf(issuerOne)}}}
			process.credentials = cf.generation
			cf.bindProcess(issuerOne, process)
			return func() {}
		}, "", credentialhost.ErrNotConfigured},
	} {
		t.Run(name, func(t *testing.T) {
			cf := newChainedFixture(t)
			cf.readsInput()
			parent := cf.parent("parent-secret")
			recipe := cf.recipeOf(cf.create(recipeOver(parent)))
			restore := tc.damage(cf, parent)
			defer restore()

			_, err := cf.backend().Issue(t.Context(), credentialhost.IssueCall{Recipe: recipe, Operation: "an-operation", MaxTTL: time.Hour})

			require.Error(t, err)
			if tc.other != nil {
				require.ErrorIs(t, err, tc.other)
			} else {
				var input *credentialhost.InputError
				require.ErrorAs(t, err, &input)
				require.Equal(t, "session", input.Slot, "the input that failed is told, which is the issuer's declaration")
				require.Equal(t, tc.failure, input.Failure)
			}
			require.Empty(t, cf.client.asked(), "the issuer was not asked for what could not be served")
		})
	}
}

// A credential that ends caps the lease that is made with it: the recipe's cap, or what the credential has left less the room that the
// issuer is left to make its lease in. One that ends before a lease can be served is a wait, which is not a refusal of the recipe.
func TestAnInputThatEndsCapsTheLeaseAndOneThatEndsTooSoonIsAWaitAndNotARefusal(t *testing.T) {
	cf := newChainedFixture(t)
	cf.readsInput()
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))

	cf.spy.endsAt(time.Now().Add(10 * time.Minute))
	_, err := cf.issueOnce(id, time.Hour)
	require.NoError(t, err)
	requests := cf.client.asked()
	require.Len(t, requests, 1)
	require.Less(t, requests[0].MaxTTL, 10*time.Minute, "the lease may not outlive the credential")
	require.Greater(t, requests[0].MaxTTL, 9*time.Minute, "and is not shortened more than the room for the issuer")

	_, err = cf.issueOnce(id, 5*time.Minute)
	require.NoError(t, err)
	require.Equal(t, 5*time.Minute, cf.client.asked()[1].MaxTTL, "a cap of the recipe that is shorter than the credential's life is the cap")

	cf.spy.endsAt(time.Now().Add(credentialhost.MinLeaseTTL))
	_, err = cf.issueOnce(id, time.Hour)
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "a credential that has less left than a lease can be served for is waited for")
	require.NotErrorIs(t, err, credentialhost.ErrPermanent)
	var input *credentialhost.InputError
	require.NotErrorAs(t, err, &input)
	require.Len(t, cf.client.asked(), 2, "and the issuer is not asked")
}

// An issuer that fails with the input that it names says that the service that the credential is for refused it: the lease that it read is
// reported rejected, so that the credential needs attention, and the attempt is the input's, which is not parked. The next attempt finds the
// credential in need of attention before the issuer is asked, and is served once the person has replaced it.
func TestAnIssuerThatBlamesItsInputHasWhatItReadRejectedAndIsNotAskedAgainUntilTheCredentialIsReplaced(t *testing.T) {
	cf := newChainedFixture(t)
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))
	blame := true
	cf.client.issue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		result, err := cf.issueFrom(request)
		if blame {
			return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "session", SuggestedIssuer: nil}
		}
		return result, err
	}

	_, err := cf.issueOnce(id, time.Hour)

	var input *credentialhost.InputError
	require.ErrorAs(t, err, &input)
	require.Equal(t, credentialhost.InputSignIn, input.Failure, "the failure is the input's and not the issuer's: it needs no person of its own, so it is not parked")
	require.Equal(t, "session", input.Slot)
	require.NotErrorIs(t, err, credentialhost.ErrPermanent)
	require.Equal(t, []uint64{1}, cf.spy.rejected, "the lease that the issuer read is the one that was reported rejected")
	require.True(t, cf.stored.Rejected(issuerOne, parent), "which is the credential that needs attention now, for the issuer's plugin")

	_, err = cf.issueOnce(id, time.Hour)
	require.ErrorAs(t, err, &input)
	require.Equal(t, credentialhost.InputSignIn, input.Failure)
	require.Len(t, cf.client.asked(), 1, "the next attempt is not made of the issuer: it finds that the credential needs attention")

	blame = false
	revision, err := cf.stored.Replace(t.Context(), parent, tokenMaterial("a-new-secret"))
	require.NoError(t, err)
	require.Equal(t, uint64(2), revision, "a rejection is the grant's and writes no revision of the credential")
	issued, err := cf.issueOnce(id, time.Hour)
	require.NoError(t, err, "and the next one is served")
	require.Equal(t, "chain.a-new-secret.an-operation", string(issued.Material["token"]))
	issued.Material.Wipe()
}

// An issuer that blames an input that it was never served has nothing to report rejected, and an issuer that blames a thing of its own is
// told as it was before: a person is needed, and the recipe is parked.
func TestAnIssuerThatNeedsAPersonOfItsOwnIsParkedAndOneThatBlamesAnInputItNeverReadReportsNothing(t *testing.T) {
	cf := newChainedFixture(t)
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))

	cf.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}
	}
	_, err := cf.issueOnce(id, time.Hour)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired, "an issuer that needs a person is told as it was")
	var input *credentialhost.InputError
	require.NotErrorAs(t, err, &input)

	cf.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "session", SuggestedIssuer: nil}
	}
	_, err = cf.issueOnce(id, time.Hour)
	require.ErrorAs(t, err, &input)
	require.Empty(t, cf.spy.rejected, "an input that was not read has no lease to report")
	info, err := cf.stored.Info(t.Context(), parent)
	require.NoError(t, err)
	require.Equal(t, CredentialReady, info.Status)

	for name, tc := range map[string]struct {
		err  error
		want error
	}{
		"a credential that the issuer needs from a person": {
			&credential.FailureError{Kind: credential.ErrCredentialRequired, Slot: "session", SuggestedIssuer: nil}, credentialhost.ErrNotConfigured,
		},
		"access that the service has not granted": {
			&credential.FailureError{Kind: credential.ErrAccessRequired, Slot: "session", SuggestedIssuer: nil}, credentialhost.ErrAccessRequired,
		},
		"material that the issuer finds invalid":   {status.Error(codes.InvalidArgument, ""), credentialhost.ErrPermanent},
		"a lease that the SDK refused":             {status.Error(codes.DataLoss, ""), credentialhost.ErrPermanent},
		"an input that the issuer failed to reach": {status.Error(codes.Unavailable, ""), credentialhost.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			cf.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) { return nil, tc.err }
			_, issueErr := cf.issueOnce(id, time.Hour)
			require.ErrorIs(t, issueErr, tc.want)
			var named *credentialhost.InputError
			require.NotErrorAs(t, issueErr, &named, "only a sign-in of the input is the input's")
		})
	}
}

// A renewal is given the references of the inputs as an issue is, and the cap that they allow.
func TestARenewalOfALeaseOfAChainIsGivenTheInputsAsAnIssueIs(t *testing.T) {
	cf := newChainedFixture(t)
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))
	var seen credential.LeaseOperation
	cf.client.renew = func(operation credential.LeaseOperation) (credential.IssueResult, error) {
		seen = operation
		lease, err := cf.generation.Get(context.Background(), operation.Inputs[0].Ref, nil)
		if err != nil {
			return nil, err
		}
		session := string(lease.Material["token"])
		cf.generation.ReleaseLease(lease)
		return credential.Issued(credential.Material{"token": []byte("renewed." + session)}, credential.Until(time.Now().Add(time.Minute))), nil
	}
	cf.spy.endsAt(time.Now().Add(30 * time.Minute))

	renewed, err := cf.backend().Renew(t.Context(), credentialhost.RenewCall{
		Recipe: cf.recipeOf(id), Operation: "a-renewal", MaxTTL: time.Hour, Handle: bytes.Repeat([]byte{7}, 16), Revision: 3, State: []byte("state"),
	})

	require.NoError(t, err)
	require.Equal(t, "renewed.parent-secret", string(renewed.Material["token"]))
	require.Len(t, seen.Inputs, 1)
	require.Equal(t, "session", seen.Inputs[0].Slot)
	require.Less(t, seen.MaxTTL, 30*time.Minute, "capped by what the credential has left")
	_, err = cf.generation.Get(t.Context(), seen.Inputs[0].Ref, nil)
	require.Equal(t, codes.PermissionDenied, status.Code(err), "and the references end with the renewal")
}

// A recipe with no inputs is issued as it always was, with no operation and no read of any credential.
func TestARecipeThatHasNoInputsIsIssuedWithNoOperationAndNoRead(t *testing.T) {
	cf := newChainedFixture(t)
	process := cf.issuerProcess("k8s", credential.TypeBearer)
	process.credentials = cf.generation
	cf.bindProcess(issuerOne, process)
	cf.client.issue = hourOfToken
	id := cf.create(goodRecipe())

	issued, err := cf.issueOnce(id, time.Hour)

	require.NoError(t, err)
	issued.Material.Wipe()
	require.Empty(t, cf.spy.reads())
	require.Empty(t, cf.client.asked()[0].Inputs)
	require.Equal(t, time.Hour, cf.client.asked()[0].MaxTTL)
}

// Through the lease cache, as a plugin is served: a credential that is deleted withdraws the lease of the recipe at once and stops it, with
// the words of what it waits for; a credential that is replaced starts a recipe that the issuer refused for good, and no other.
func TestTheLeaseOfARecipeIsWithdrawnWhenItsInputIsDeletedAndTheRecipeIsStoppedForIt(t *testing.T) {
	cf := newChainedFixture(t)
	cf.readsInput()
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))
	router := &credentialRouter{stored: cf.stored, issued: cf.issued.Cache(), pins: nil}
	asker := who(issuedConsumer)
	watching := make(chan credential.Replacement, 8)
	lease, err := router.Lease(t.Context(), asker, id)
	require.NoError(t, err)
	require.Equal(t, "chain.parent-secret.", string(lease.Material["token"])[:len("chain.parent-secret.")])
	router.Release(lease)
	_, cancel, err := router.Subscribe(t.Context(), asker, id, func(next credential.Replacement) { watching <- next })
	require.NoError(t, err)
	defer cancel()
	info, err := cf.issued.Info(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, IssuedLeaseActive, cf.issued.LeaseOf(issuedConsumer, info).State)

	require.NoError(t, cf.stored.Delete(t.Context(), parent))

	select {
	case told := <-watching:
		require.Equal(t, credential.StatusUnbound, told.Status, "the plugin that reads the lease is told that it is gone, at once")
	case <-time.After(30 * time.Second):
		t.Fatal("the watch was told nothing")
	}
	_, err = router.Lease(t.Context(), asker, id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "and is told that the credential is not configured")
	stopped := cf.issued.LeaseOf(issuedConsumer, info)
	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Expires: nil, Failure: IssuedFailureInputGone, Input: "session"}, stopped,
		"the recipe is listed, with the words of what it waits for and the input")
	require.True(t, cf.issued.Reset(issuedConsumer, id), "a reset asks again")
	require.Eventually(t, func() bool {
		return cf.issued.LeaseOf(issuedConsumer, info).Failure == IssuedFailureInputGone && cf.issued.LeaseOf(issuedConsumer, info).State == IssuedLeaseNeedsAttention
	}, 30*time.Second, 5*time.Millisecond, "and it is stopped again: the credential does not come back")
	require.Len(t, cf.client.asked(), 1, "the issuer was asked once, and never for a credential that is gone")
}

func TestARecipeThatTheIssuerRefusedForGoodIsStartedAgainWhenTheCredentialItReadsIsReplacedAndAHealthyOneIsNot(t *testing.T) {
	cf := newChainedFixture(t)
	cf.readsInput()
	parent := cf.parent("parent-secret")
	healthy := cf.create(recipeOver(parent))
	refused := cf.create(recipeOver(parent))
	router := &credentialRouter{stored: cf.stored, issued: cf.issued.Cache(), pins: nil}
	asker := who(issuedConsumer)
	first, err := router.Lease(t.Context(), asker, healthy)
	require.NoError(t, err)
	router.Release(first)
	issues := len(cf.client.asked())
	cf.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, status.Error(codes.InvalidArgument, "") // What the host's SDK makes of ErrInvalidMaterial of the issuer.
	}
	_, err = router.Lease(t.Context(), asker, refused)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired, "the plugin is told as it is for any recipe that is parked")
	info, err := cf.issued.Info(t.Context(), refused)
	require.NoError(t, err)
	require.Equal(t, IssuedFailureRefused, cf.issued.LeaseOf(issuedConsumer, info).Failure, "the issuer refused what it read, for good")
	cf.readsInput()

	_, err = cf.stored.Replace(t.Context(), parent, tokenMaterial("a-new-secret"))
	require.NoError(t, err)

	require.Eventually(t, func() bool { return cf.issued.LeaseOf(issuedConsumer, info).State == IssuedLeaseActive }, 30*time.Second, 5*time.Millisecond,
		"the recipe that was refused is served, with what the issuer reads now")
	again, err := router.Lease(t.Context(), asker, refused)
	require.NoError(t, err)
	require.Contains(t, string(again.Material["token"]), "chain.a-new-secret.")
	router.Release(again)
	require.Len(t, cf.client.asked(), issues+2, "the refused recipe was asked twice, and the healthy one is not asked again")
}

// Everything that a recipe holds goes with it: its inputs are in its record, which the issuer's uninstall erases, and the credential that it
// read is not touched by its deletion or by the uninstall of the issuer. A recipe is the host's: the uninstall of the plugin that it was made for
// leaves it, and the credential that it reads.
func TestTheInputsOfARecipeGoWithItWhenItsIssuerIsUninstalledAndTheUninstallOfItsConsumerLeavesBoth(t *testing.T) {
	t.Run("the consumer is uninstalled", func(t *testing.T) {
		cf := newChainedFixture(t)
		parent := cf.parent("parent-secret")
		id := cf.create(recipeOver(parent))
		require.Equal(t, []credentialhost.CredentialID{id}, cf.recipesOf(issuedConsumer))

		require.NoError(t, cf.records.OnPluginUninstalled(t.Context(), issuedConsumer))

		require.Equal(t, []credentialhost.CredentialID{id}, cf.recipesOf(issuedConsumer), "the recipe is the host's, and stays")
		_, err := cf.stored.Info(t.Context(), parent)
		require.NoError(t, err, "and so does the credential that it reads")
	})

	t.Run("the issuer is uninstalled", func(t *testing.T) {
		cf := newChainedFixture(t)
		parent := cf.parent("parent-secret")
		id := cf.create(recipeOver(parent))
		require.Equal(t, []credentialhost.CredentialID{id}, cf.recipesOf(issuedConsumer))

		require.NoError(t, cf.records.OnPluginUninstalled(t.Context(), issuerOne))

		require.Empty(t, cf.recipesOf(issuedConsumer), "the recipe, with the inputs that its record held, is erased")
		view, err := cf.records.HostView(t.Context())
		require.NoError(t, err)
		summaries, err := view.ListWithDamaged(t.Context())
		require.NoError(t, err)
		require.Len(t, summaries, 1, "and the credential that it read is all that is left of it")
		require.Equal(t, string(parent), summaries[0].ID)
	})

	t.Run("the recipe is deleted", func(t *testing.T) {
		cf := newChainedFixture(t)
		parent := cf.parent("parent-secret")
		id := cf.create(recipeOver(parent))

		require.NoError(t, cf.issued.Delete(t.Context(), id))

		info, err := cf.stored.Info(t.Context(), parent)
		require.NoError(t, err, "the credential that it read is not deleted with it")
		require.Equal(t, CredentialReady, info.Status)
	})
}

func TestTheIssuersOfAChainAreListedAsServed(t *testing.T) {
	cf := newChainedFixture(t)
	process, _ := cf.processOf(issuerOne)

	declared := process.declarations.Issuers[0]

	require.Equal(t, IssuerReasonNone, process.unservedReason(declared), "an issuer that takes inputs is served: the recipe names a credential for each")
	require.True(t, issuerServes(process, declared, credential.TypeBearer))
	require.Equal(t, "session", declared.Requires[0].Name, fmt.Sprint(declared.Requires))
}

// A start is admitted for a recipe only when the issuer still declares the inputs that the recipe names, by their names and not only by
// their number: an issuer that renamed an input and kept how many it has serves no recipe that names the old name, which every lease would
// be refused for (issuedBook.Recipe), so that the start is refused as well, with the credential that it was bound to required.
func TestAStartIsRefusedForARecipeWhoseInputsTheIssuerRenamedAndAdmittedForOneThatNamesWhatItDeclares(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	inventory := storedInventory(issuerOne)
	inventory.Issuers = []credential.IssuerDeclaration{{
		ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
		Requires: []credential.Slot{{Name: "login", Accepts: []string{tokenOf(issuerOne)}}},
	}}
	f.install(issuerOne, inventory)
	view, err := f.records.HostView(t.Context())
	require.NoError(t, err)
	recipe := func(suffix, input string) credentialhost.CredentialID {
		id := credentialhost.CredentialID(issuedIDPrefix + suffix)
		require.NoError(t, f.pm.IssuedCredentials().write(t.Context(), view, id, issuedMeta{
			typeID: credential.TypeBearer, label: "a recipe", created: time.Now(), issuerPlugin: issuerOne, issuer: "k8s", key: "ttl60s",
			inputs: map[string]credentialhost.CredentialID{input: "ASESSIONOFTHEISSUER"},
		}))
		return id
	}
	renamed, current := bindingConnection("renamed"), bindingConnection("current")
	f.set(bindingPluginA, renamed, api, recipe("ARECIPEOFTHENAMEBEFORE", "session"))
	f.set(bindingPluginA, current, api, recipe("ARECIPEOFTHENAMENOW", "login"))

	require.Equal(t, resource.ErrCredentialUnusable, f.attach(bindingPluginA, renamed, 0),
		"the issuer declares login, and the recipe names session: one input each, and not the same")
	require.NoError(t, f.attach(bindingPluginA, current, 0), "a recipe that names the input that the issuer declares is admitted")
}

// The deletion of the credential that a recipe reads is what the recipe waits for, even when the issuer had refused what it read for good
// (or had asked for a person): the list says which input is gone, and the plugin is told that the credential is not configured, and not
// that a sign-in is wanted, which no one can give for a credential that is gone.
func TestTheDeletionOfTheCredentialThatARecipeReadsTakesThePlaceOfTheRefusalThatParkedIt(t *testing.T) {
	cf := newChainedFixture(t)
	cf.readsInput()
	parent := cf.parent("parent-secret")
	id := cf.create(recipeOver(parent))
	router := &credentialRouter{stored: cf.stored, issued: cf.issued.Cache(), pins: nil}
	asker := who(issuedConsumer)
	cf.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, status.Error(codes.InvalidArgument, "") // What the host's SDK makes of ErrInvalidMaterial of the issuer.
	}
	_, err := router.Lease(t.Context(), asker, id)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired, "the issuer refused what it read: the recipe is parked")
	info, err := cf.issued.Info(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Expires: nil, Failure: IssuedFailureRefused, Input: ""}, cf.issued.LeaseOf(issuedConsumer, info))

	require.NoError(t, cf.stored.Delete(t.Context(), parent))

	_, err = router.Lease(t.Context(), asker, id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	require.NotErrorIs(t, err, credentialhost.ErrSignInRequired)
	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Expires: nil, Failure: IssuedFailureInputGone, Input: "session"}, cf.issued.LeaseOf(issuedConsumer, info),
		"the list says which input is gone, and no longer that the issuer refused")
}
