package plugin

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The typed parameters of an issuer, which a recipe holds and every issue is given: over a real credential store with the development
// custody and a scripted issuer, then with the fake issuer of credential_issued_child_test.go, a real process that takes them through
// the SDK, whose own check of the values both peers make is the one that the host's is held to.

// typedParameters are the parameters that the issuer of the fixture declares when it takes any: a role, which is required, and a
// namespace, which is not.
func typedParameters() []credential.Field {
	return []credential.Field{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Format: "text"}}
}

// takes makes the issuer of the fixture declare these parameters.
func (f *issuedFixture) takes(parameters ...credential.Field) {
	f.t.Helper()
	process := f.issuerProcess("k8s", credential.TypeBearer)
	process.declarations.Issuers[0].Parameters = parameters
	f.bindProcess(issuerOne, process)
}

// recipeWith is the good recipe, with these values for the parameters of its issuer.
func recipeWith(parameters map[string]string) NewIssuedCredential {
	in := goodRecipe()
	in.Parameters = parameters
	return in
}

// hourOfToken is the answer of a scripted issuer that makes a token that is good for an hour.
func hourOfToken(credential.IssueRequest) (credential.IssueResult, error) {
	return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
}

// A recipe is made only of the values that the issuer declares it takes: every one is of a parameter that it declares, each one that it
// requires is given, and each is one line of printable text of 1 to 2048 bytes. The refusal says which parameter, when it is one that
// the issuer declares, and nothing of what was entered, a value or a name: nothing is written, and nothing is asked of the issuer.
func TestARecipeWhoseValuesTheIssuersParametersDoNotAdmitIsRefusedByTheParameterAndNothingIsWrittenOrSaid(t *testing.T) {
	const leak = "leak-7f3a9c"
	type refusal struct {
		values    map[string]string
		reason    IssuedReason
		parameter string
	}
	for name, tc := range map[string]refusal{
		"a value for a name that the issuer does not declare":  {map[string]string{"role": "view", leak: "x"}, IssuedReasonParameterUnknown, ""},
		"more values than the issuer declares names":           {map[string]string{"role": "a", "namespace": "b", "c": leak}, IssuedReasonParameterUnknown, ""},
		"no value for a required parameter":                    {map[string]string{"namespace": "default"}, IssuedReasonParameterMissing, "role"},
		"no values at all":                                     {nil, IssuedReasonParameterMissing, "role"},
		"an empty value":                                       {map[string]string{"role": ""}, IssuedReasonParameterInvalid, "role"},
		"an empty value of a parameter that is not required":   {map[string]string{"role": "view", "namespace": ""}, IssuedReasonParameterInvalid, "namespace"},
		"a value of a byte over the limit":                     {map[string]string{"role": leak + strings.Repeat("r", maxIssuerParameterBytes+1-len(leak))}, IssuedReasonParameterInvalid, "role"},
		"a value with a line break":                            {map[string]string{"role": leak + "\nview"}, IssuedReasonParameterInvalid, "role"},
		"a value with a carriage return":                       {map[string]string{"role": leak + "\rview"}, IssuedReasonParameterInvalid, "role"},
		"a value with a tab":                                   {map[string]string{"role": leak + "\tview"}, IssuedReasonParameterInvalid, "role"},
		"a value with a character that cannot be printed":      {map[string]string{"role": leak + "\x00"}, IssuedReasonParameterInvalid, "role"},
		"a value with a zero width character":                  {map[string]string{"role": leak + "\u200b"}, IssuedReasonParameterInvalid, "role"},
		"a value of text that is not UTF-8":                    {map[string]string{"role": leak + "\xff"}, IssuedReasonParameterInvalid, "role"},
		"a value that is bad, and a required one that is not":  {map[string]string{"namespace": leak + "\n"}, IssuedReasonParameterMissing, "role"},
		"a name that is not declared, and a value that is bad": {map[string]string{"role": leak + "\n", "other": "x"}, IssuedReasonParameterUnknown, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedFixture(t)
			f.takes(typedParameters()...)

			_, err := f.issued.Create(t.Context(), issuedConsumer, recipeWith(tc.values))

			var invalid *IssuedCredentialError
			require.ErrorAs(t, err, &invalid)
			require.Equal(t, tc.reason, invalid.Reason)
			require.Equal(t, tc.parameter, invalid.Parameter, "the parameter that the issuer declares, when the refusal is about one")
			require.NotContains(t, err.Error(), leak, "nothing that was entered is in the refusal")
			told := asAppError(t, frontendError(err))
			require.NotContains(t, told.Error(), leak, "or in what the frontend is told")
			require.NotContains(t, told.Detail, leak)
			require.Equal(t, tc.parameter, told.Instance, "and the parameter is the instance of the error, so that a form can mark it")
			require.Empty(t, f.recipesOf(issuedConsumer), "nothing was written")
			require.Empty(t, f.client.asked(), "and nothing was asked of the issuer")
		})
	}
}

// What is admitted: the least that the issuer requires, all it declares, the longest value, and text that is not ASCII, a space included.
func TestARecipeIsMadeOfTheValuesThatTheIssuersParametersAdmitAndAnIssuerThatTakesNoneTakesNone(t *testing.T) {
	f := newIssuedFixture(t)
	f.takes(typedParameters()...)
	for _, values := range []map[string]string{
		{"role": "view"},
		{"role": "view", "namespace": "default"},
		{"role": strings.Repeat("r", maxIssuerParameterBytes)},
		{"role": "a role with spaces, and an é, a 角色 and a 🙂"},
	} {
		f.create(recipeWith(values))
	}
	require.Len(t, f.recipesOf(issuedConsumer), 4)

	none := newIssuedFixture(t)
	none.create(goodRecipe())
	none.create(recipeWith(map[string]string{}))
	_, err := none.issued.Create(t.Context(), issuedConsumer, recipeWith(map[string]string{"role": "view"}))
	var invalid *IssuedCredentialError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, IssuedReasonParameterUnknown, invalid.Reason, "an issuer that declares none takes none")
	require.Len(t, none.recipesOf(issuedConsumer), 2)
}

// An issuer that declares the most parameters that the SDK admits, and a recipe that gives each the longest value, is within what the
// store keeps in a record, and is read back whole.
func TestARecipeOfSixteenValuesOfTheLongestSizeFitsTheStoreAndIsReadBackWhole(t *testing.T) {
	f := newIssuedFixture(t)
	var declared []credential.Field
	values := make(map[string]string)
	for i := range maxIssuerParameters {
		name := fmt.Sprintf("parameter%02d", i)
		declared = append(declared, credential.Field{Name: name, Required: true, Format: "text"})
		values[name] = fmt.Sprintf("%02d", i) + strings.Repeat("v", maxIssuerParameterBytes-2)
	}
	f.takes(declared...)

	id := f.create(recipeWith(values))

	view, err := f.records.OwnerView(t.Context(), issuedConsumer)
	require.NoError(t, err)
	_, meta, err := f.issued.fetch(t.Context(), view, id)
	require.NoError(t, err)
	require.Equal(t, values, meta.parameters)
	require.Equal(t, maxIssuerParameters, meta.parameterCount)
}

// A recipe that has no parameters is written as it was before parameters existed, byte for byte, so that a host that does not know the
// layout that has them reads it as it always did; one that has them is written in the layout that says so, whose bytes are these.
func TestARecipeThatHasNoParametersIsWrittenInTheLayoutItHadBeforeParametersExistedAndOneThatHasThemInFormat3(t *testing.T) {
	meta := issuedMeta{
		typeID: credential.TypeBearer, label: "a label", created: time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC),
		issuerPlugin: "issuer-one", issuer: "k8s", key: "a key", maxTTL: 90 * time.Minute,
	}
	before := map[string]string{
		"format": "2", "source": "issued", "type": "core.bearer/v1", "label": "a label", "created": "2030-01-02T03:04:05.000000006Z",
		"issuer_plugin": "issuer-one", "issuer": "k8s", "key": "a key", "max_ttl": "5400000000000",
	}
	require.Equal(t, before, encodeIssuedMeta(meta))
	require.Equal(t, []byte{1}, encodeIssuedSecret(nil, nil))
	require.Equal(t, []byte{1}, encodeIssuedSecret(map[string]string{}, nil), "an empty set of values is none")
	empty := meta
	empty.parameters = map[string]string{}
	require.Equal(t, before, encodeIssuedMeta(empty))

	typed := meta
	typed.parameters = map[string]string{"role": "view", "namespace": "default"}
	typedMeta := map[string]string{"format": "3", "params": "2"}
	for name, value := range before {
		if name != "format" {
			typedMeta[name] = value
		}
	}
	require.Equal(t, typedMeta, encodeIssuedMeta(typed))
	require.Equal(t, []byte{
		2, 2, // layout 2, two parameters
		9, 'n', 'a', 'm', 'e', 's', 'p', 'a', 'c', 'e', 0, 7, 'd', 'e', 'f', 'a', 'u', 'l', 't', // in the order of the names
		4, 'r', 'o', 'l', 'e', 0, 4, 'v', 'i', 'e', 'w',
		0, // and no input credentials
	}, encodeIssuedSecret(typed.parameters, nil))
}

// What encodeIssuedMeta and encodeIssuedSecret make is read back, and nothing that this host did not make is read as the meta or the
// secret of a recipe that has parameters.
func TestTheMetaAndTheSecretOfARecipeThatHasParametersAreReadBackAsTheyWereWrittenAndNothingElseIsRead(t *testing.T) {
	values := map[string]string{"role": "view", "namespace": "a namespace, with spaces"}
	meta := issuedMeta{
		typeID: credential.TypeBearer, label: "a label", created: time.Date(2030, 1, 2, 3, 4, 5, 6, time.UTC),
		issuerPlugin: "issuer-one", issuer: "k8s", key: "a key", maxTTL: 0, parameters: values,
	}
	encoded := encodeIssuedMeta(meta)
	got, ok := decodeIssuedMeta(credentialstore.KindCredential, encoded)
	require.True(t, ok)
	require.Equal(t, 2, got.parameterCount, "the meta says how many, and the values are in the secret")
	require.Nil(t, got.parameters)
	read, _, ok := decodeIssuedSecret(encodeIssuedSecret(values, nil), got.parameterCount, got.inputCount)
	require.True(t, ok)
	require.Equal(t, values, read)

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
		"no count":                          change(issuedMetaParameters, ""),
		"a count of none":                   change(issuedMetaParameters, "0"),
		"a count above the most":            change(issuedMetaParameters, "17"),
		"a count with a leading zero":       change(issuedMetaParameters, "02"),
		"a count with a sign":               change(issuedMetaParameters, "+2"),
		"a count that is not a number":      change(issuedMetaParameters, "two"),
		"a count in the layout of no count": change(storedMetaFormat, issuedFormat),
		"a count of nothing, and an entry":  change("extra", "entry"),
	} {
		t.Run(name, func(t *testing.T) {
			_, readable := decodeIssuedMeta(credentialstore.KindCredential, bad)
			require.False(t, readable)
		})
	}

	good := encodeIssuedSecret(values, nil)
	bytesOf := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	parameter := func(name, value string) []byte {
		return bytesOf([]byte{byte(len(name))}, []byte(name), []byte{byte(len(value) >> 8), byte(len(value))}, []byte(value))
	}
	for name, tc := range map[string]struct {
		secret []byte
		count  int
	}{
		"the layout of no parameters":           {[]byte{issuedSecretLayout}, 2},
		"another layout":                        {append([]byte{3}, good[1:]...), 2},
		"a count that is not the meta's":        {good, 1},
		"a count in the secret that is not":     {append([]byte{2, 3}, good[2:]...), 2},
		"nothing":                               {nil, 2},
		"no end":                                {good[:len(good)-1], 2},
		"a value that is cut":                   {good[:len(good)-3], 2},
		"bytes after the end":                   {append(bytes.Clone(good), 0), 2},
		"an input credential":                   {append(bytes.Clone(good[:len(good)-1]), 1), 2},
		"names that are not in order":           {bytesOf([]byte{2, 2}, parameter("role", "view"), parameter("namespace", "default"), []byte{0}), 2},
		"a name twice":                          {bytesOf([]byte{2, 2}, parameter("role", "view"), parameter("role", "edit"), []byte{0}), 2},
		"a name that is empty":                  {bytesOf([]byte{2, 2}, parameter("", "view"), parameter("role", "edit"), []byte{0}), 2},
		"a value that is empty":                 {bytesOf([]byte{2, 2}, parameter("namespace", ""), parameter("role", "edit"), []byte{0}), 2},
		"a value of a byte over the limit":      {bytesOf([]byte{2, 1}, parameter("role", strings.Repeat("r", maxIssuerParameterBytes+1)), []byte{0}), 1},
		"a value that has a line break":         {bytesOf([]byte{2, 1}, parameter("role", "a\nb"), []byte{0}), 1},
		"a name that is not printable":          {bytesOf([]byte{2, 1}, parameter("ro\x00le", "view"), []byte{0}), 1},
		"a name above the most that is allowed": {bytesOf([]byte{2, 1}, parameter(strings.Repeat("n", maxIssuedTextBytes+1), "view"), []byte{0}), 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, readable := decodeIssuedSecret(tc.secret, tc.count, 0)
			require.False(t, readable)
		})
	}
}

// What a host that predates the parameters does with the record of a recipe that has them, which is what a host does with a record of a
// layout that it does not know: it lists that recipe as unreadable, where its user can delete it, and serves it to nothing, and every
// other recipe and credential is read as before. The decoders here are the ones that the host had before, as they were: today's
// decoder of a credential that was entered is the one that this host has still.
func TestAHostThatPredatesParametersRefusesTheRecipeThatHasThemAndNoOther(t *testing.T) {
	f := newIssuedFixture(t)
	plain := f.create(goodRecipe())
	f.takes(typedParameters()...)
	typed := f.create(recipeWith(map[string]string{"role": "view"}))
	entered := f.createToken(issuedConsumer, "entered-secret")

	view, err := f.records.OwnerView(t.Context(), issuedConsumer)
	require.NoError(t, err)
	summaries, err := view.ListWithDamaged(t.Context(), credentialstore.KindCredential)
	require.NoError(t, err, "the store reads, with the record in it")
	require.Equal(t, credentialstore.Ready, f.store.State())
	read := map[credentialhost.CredentialID]string{}
	for _, summary := range summaries {
		require.False(t, summary.Damaged, "no record is damaged: this is a layout that an older host does not know")
		id := credentialhost.CredentialID(summary.ID)
		_, enteredOne := decodeStoredMeta(summary.Kind, summary.Meta)
		_, recipe := todaysDecodeIssuedMeta(summary.Kind, summary.Meta)
		switch {
		case enteredOne:
			read[id] = "entered"
		case recipe:
			read[id] = "recipe"
		default:
			read[id] = "unreadable"
			require.Equal(t, CredentialUnreadable, infoOfSummary(summary).Status, "and listed so, it can be deleted")
		}
	}
	require.Equal(t, map[credentialhost.CredentialID]string{plain: "recipe", typed: "unreadable", entered: "entered"}, read,
		"the recipe that has no parameters, and the credential that was entered, are read as they were")
	typedRecord, err := view.Get(t.Context(), string(typed))
	require.NoError(t, err)
	plainRecord, err := view.Get(t.Context(), string(plain))
	require.NoError(t, err)
	defer plainRecord.Wipe()
	require.True(t, todaysDecodeIssuedSecret(plainRecord.Secret()), "the recipe that has no parameters has the secret that the host had")
	require.False(t, todaysDecodeIssuedSecret(typedRecord.Secret()), "and the one that has them has not")
	_, err = decodeStored(typedRecord)
	require.ErrorIs(t, err, errStoredUnreadable, "and it is served to nothing")

	// This host lists both as recipes, and the other as it lists any credential that was entered.
	require.ElementsMatch(t, []credentialhost.CredentialID{plain, typed}, f.recipesOf(issuedConsumer))
	listed, err := f.stored.List(t.Context(), issuedConsumer)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, entered, listed[0].ID)
}

// todaysDecodeIssuedMeta is the decoder of the meta of a recipe that the host had before a recipe could have parameters, as it was, with
// the layout that it read written out.
func todaysDecodeIssuedMeta(kind credentialstore.Kind, meta map[string]string) (issuedMeta, bool) {
	var none issuedMeta
	if kind != credentialstore.KindCredential || len(meta) != 9 || meta["format"] != "2" || meta["source"] != "issued" {
		return none, false
	}
	created, err := time.Parse(time.RFC3339Nano, meta["created"])
	if err != nil || created.UTC().Format(time.RFC3339Nano) != meta["created"] {
		return none, false
	}
	nanos, err := strconv.ParseInt(meta["max_ttl"], 10, 64)
	if err != nil || strconv.FormatInt(nanos, 10) != meta["max_ttl"] {
		return none, false
	}
	decoded := issuedMeta{
		typeID: meta["type"], label: meta["label"], created: created.UTC(), issuerPlugin: meta["issuer_plugin"], issuer: meta["issuer"],
		key: meta["key"], maxTTL: time.Duration(nanos),
	}
	if decoded.typeID == "" || len(decoded.typeID) > maxStoredTypeBytes || !validCredentialLabel(decoded.label) ||
		!indexOwnerValid(decoded.issuerPlugin) || !validIssuedText(decoded.issuer) || !validIssuedText(decoded.key) ||
		!validIssuedCap(decoded.maxTTL) {
		return none, false
	}
	return decoded, true
}

// todaysDecodeIssuedSecret is the decoder of the secret of a recipe that the host had before: the one byte of the layout.
func todaysDecodeIssuedSecret(secret []byte) bool { return bytes.Equal(secret, []byte{1}) }

// The issuer is asked with exactly the values that the recipe was made with, whichever attempt it is: the first, the issue that follows
// the rejection of a lease, and the one that a host makes after it was restarted, which reads the recipe from the store. The caller's
// map is not the recipe's: a change of it after the recipe was made is none of the recipe's.
func TestTheIssuerIsAskedWithExactlyTheValuesThatTheRecipeWasMadeWithOnEveryIssue(t *testing.T) {
	f := newIssuedFixture(t)
	f.takes(typedParameters()...)
	f.client.issue = hourOfToken
	values := map[string]string{"role": "a-distinct-role", "namespace": "a distinct namespace"}
	id := f.create(recipeWith(values))
	values["role"], values["extra"] = "changed afterwards", "added afterwards"
	want := map[string]string{"role": "a-distinct-role", "namespace": "a distinct namespace"}
	asker := who(issuedConsumer)

	first, err := f.issued.Cache().Lease(t.Context(), asker, id)
	require.NoError(t, err)
	defer f.issued.Cache().Release(first)
	require.NoError(t, f.issued.Cache().Reject(t.Context(), asker, id, first.Handle, first.Revision))
	require.Eventually(t, func() bool { return len(f.client.asked()) == 2 }, issuedBackstop, 5*time.Millisecond,
		"the lease that was rejected is issued once more")
	f.rebuild()
	_, err = f.issued.Cache().Lease(t.Context(), asker, id)
	require.NoError(t, err)

	asked := f.client.asked()
	require.Len(t, asked, 3)
	for _, request := range asked {
		require.Equal(t, want, request.Parameters, "the issuer is asked with the values of the recipe")
		require.Equal(t, "ttl60s", request.CandidateKey)
		require.True(t, request.Silent)
	}
	info, err := f.issued.Info(t.Context(), issuedConsumer, id)
	require.NoError(t, err)
	require.Equal(t, IssuedLeaseActive, f.issued.LeaseOf(info).State)
}

// A recipe that the issuer answers for good, because it refused what it was asked, is parked as the failure that it is: a person is told
// that the issuer refused, which is what a value that the issuer does not take is, and is told that it needs a person when it does.
func TestAnAnswerOfAnIssuerThatParksTheRecipeIsToldByWhatParkedItAndAResetMakesTheHostAskAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		word IssuedFailure
	}{
		"the issuer refused the values":        {status.Error(codes.InvalidArgument, ""), IssuedFailureRefused},
		"the SDK refused what the issuer made": {status.Error(codes.DataLoss, ""), IssuedFailureRefused},
		"the issuer needs a person":            {&credential.FailureError{Kind: credential.ErrInteractionRequired}, IssuedFailureSignIn},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedFixture(t)
			f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) { return nil, tc.err }
			id := f.create(goodRecipe())
			info, err := f.issued.Info(t.Context(), issuedConsumer, id)
			require.NoError(t, err)
			require.Equal(t, IssuedLease{State: IssuedLeaseIdle, Failure: IssuedFailureNone}, f.issued.LeaseOf(info))

			_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)

			require.Equal(t, credentialhost.ErrSignInRequired, err, "a plugin is told the same whatever it was")
			require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Failure: tc.word}, f.issued.LeaseOf(info), "a person is told which")
			require.True(t, f.issued.Reset(issuedConsumer, id))
			require.Eventually(t, func() bool { return len(f.client.asked()) == 2 }, issuedBackstop, 5*time.Millisecond, "and the host asks again")
			require.Eventually(t, func() bool { return f.issued.LeaseOf(info).Failure == tc.word }, issuedBackstop, 5*time.Millisecond,
				"and is refused the same again")
		})
	}
}

// The values of a recipe are what the issuer is asked with, as the SDK checks them on both of its peers, which the host's check of them
// is held to: for each way that a value can be wrong, and for what is right, the host's verdict is the verdict of the SDK's client of a
// real plugin that declares the parameters, which says no with the class of a request that is refused. The limits that the host copies
// are the SDK's (TestTheLimitsTheHostCopiesAreTheSDKs).
func TestTheHostsCheckOfTheValuesOfARecipeIsTheSDKsCheckOfThem(t *testing.T) {
	ic := newIssuedChain(t)
	process, bound := ic.issuerProcess()
	require.True(t, bound)
	declared, ok := issuerDeclared(process.declarations, credentialIssuerTyped)
	require.True(t, ok)
	require.Equal(t, fakeIssuerParameters(), declared.Parameters, "the host has what the plugin declared, which is what both are held to")

	for name, values := range map[string]map[string]string{
		"the required one":                          {"role": "view"},
		"both":                                      {"role": "view", "namespace": "default"},
		"the longest value":                         {"role": strings.Repeat("r", maxIssuerParameterBytes)},
		"a value of a byte over":                    {"role": strings.Repeat("r", maxIssuerParameterBytes+1)},
		"spaces and text that is not ASCII":         {"role": "a role, with an é and a 角色"},
		"no values":                                 nil,
		"only the one that is not required":         {"namespace": "default"},
		"a name that is not declared":               {"role": "view", "other": "x"},
		"more values than names":                    {"role": "a", "namespace": "b", "c": "d"},
		"an empty value":                            {"role": ""},
		"a line break":                              {"role": "a\nb"},
		"a carriage return":                         {"role": "a\rb"},
		"a tab":                                     {"role": "a\tb"},
		"a character that cannot be printed":        {"role": "a\x00b"},
		"a zero width character":                    {"role": "a\u200bb"},
		"a private use character":                   {"role": "a\ue000b"},
		"text that is not UTF-8":                    {"role": "a\xffb"},
		"an empty value of the one not required":    {"role": "view", "namespace": ""},
		"a bad value of the one that is not needed": {"role": "view", "namespace": "a\nb"},
	} {
		t.Run(name, func(t *testing.T) {
			hostAdmits := checkedParameters(declared.Parameters, values) == nil

			_, err := process.issuer.Issue(t.Context(), credential.IssueRequest{
				IssuerID: credentialIssuerTyped, CandidateKey: "ttl60s", OperationID: "twin-" + strings.ReplaceAll(name, " ", "-"), Silent: true,
				Parameters: values, MaxTTL: time.Hour,
			})

			if err != nil {
				require.Equal(t, codes.InvalidArgument, status.Code(err), "the SDK refuses a request that its check does not admit, as such")
			}
			require.Equal(t, err == nil, hostAdmits, "the host and the SDK agree on whether %v is admitted", values)
		})
	}
}

// A real plugin that takes typed parameters is bound by the host, which offers them: the plugin's declarations are not refused, and a
// recipe of its issuer is served as any other, which the issuer asks for with the values that the recipe has, on every issue, and the
// values are in no log of the host.
func TestARecipeOfAnIssuerThatTakesTypedParametersIsServedAndTheIssuerIsAskedWithItsValuesOnEveryIssue(t *testing.T) {
	ic := newIssuedChain(t)
	values := map[string]string{"role": "view", "namespace": "a namespace with spaces, a plus+ and an = sign"}
	id := ic.typedRecipe("ttl60s", values)
	ic.bindAndStart(id, "conn-1")
	first := ic.take("conn-1")
	require.NoError(t, first.err)
	_, watching := ic.watch("conn-1")

	require.NoError(t, ic.reject("conn-1", first))

	require.Equal(t, credential.StatusIssuing, watching.next().Status)
	require.Equal(t, credential.StatusActive, watching.next().Status)
	issues := ic.issues()
	require.Len(t, issues, 2, "the lease that was rejected is issued once more")
	for _, issue := range issues {
		got, err := url.ParseQuery(issue.fields["params"])
		require.NoError(t, err)
		require.Len(t, got, len(values))
		for name, value := range values {
			require.Equal(t, []string{value}, got[name], "the issuer was given the value of %s", name)
		}
	}
	second := ic.take("conn-1")
	require.NoError(t, second.err)
	require.Equal(t, served(issues[1].token()), second.digest)
	var logged []string
	for _, record := range ic.cf.sink.Records() {
		logged = append(logged, fmt.Sprint(record.Message, record.Fields))
	}
	require.NotContains(t, strings.Join(logged, "\n"), "a namespace with spaces", "the host logs no value")
	ic.requireNothingLeaked()
}

// An issuer that takes no parameter is asked with none, and a recipe of it that has values is not made.
func TestAnIssuerThatTakesNoParametersIsAskedWithNoneAndIsGivenNoneByARecipe(t *testing.T) {
	ic := newIssuedChain(t)
	_, err := ic.pm.IssuedCredentials().Create(t.Context(), credentialPluginID, NewIssuedCredential{
		IssuerPlugin: credentialIssuerPluginID, Issuer: credentialIssuerName, Candidate: "ttl60s", Label: "no parameter here",
		Parameters: map[string]string{"role": "view"},
	})
	var invalid *IssuedCredentialError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, IssuedReasonParameterUnknown, invalid.Reason)

	id := ic.recipe("ttl60s")
	ic.bindAndStart(id, "conn-1")
	require.NoError(t, ic.take("conn-1").err)

	require.Len(t, ic.issues(), 1)
	require.NotContains(t, ic.issues()[0].fields, "params", "the issuer was given no value")
}

// An issuer that refuses a combination of values that the host cannot judge, as an issuer refuses what it was asked for good, parks the
// recipe as refused, which a reset does not mend: the host asks again, and the issuer refuses again. One that needs a person parks it as
// that. A plugin that uses either is told the same: attention is needed.
func TestAnIssuerThatRefusesTheValuesOfARecipeParksItRefusedAndOneThatNeedsAPersonParksItSignIn(t *testing.T) {
	ic := newIssuedChain(t)
	refused := ic.typedRecipe("ttl60s", map[string]string{"role": credentialIssuerRefusedRole})
	person := ic.typedRecipe("fail-signin", map[string]string{"role": "view"})
	ic.bindAndStart(refused, "conn-1")
	ic.bindAndStart(person, "conn-2")

	require.Equal(t, "err:reauthentication-required", ic.check("conn-1"))
	require.Equal(t, "err:reauthentication-required", ic.check("conn-2"))

	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Failure: IssuedFailureRefused}, ic.leaseState(refused),
		"the issuer refused what it was asked: a person is not what it waits for")
	require.Equal(t, IssuedLease{State: IssuedLeaseNeedsAttention, Failure: IssuedFailureSignIn}, ic.leaseState(person))
	require.Len(t, ic.issuesFor("ttl60s"), 1, "the issuer is not asked again for a recipe that it refused")
	require.True(t, ic.pm.IssuedCredentials().Reset(credentialPluginID, refused), "until the host is told to")
	require.Eventually(t, func() bool {
		lines, err := ic.readCalls()
		return err == nil && len(lines) == 3
	}, issuedBackstop, 5*time.Millisecond, "when it asks, and is refused again")
	require.Eventually(t, func() bool {
		info, err := ic.pm.IssuedCredentials().Info(context.Background(), credentialPluginID, refused)
		return err == nil && ic.pm.IssuedCredentials().LeaseOf(info).Failure == IssuedFailureRefused
	}, issuedBackstop, 5*time.Millisecond)
	ic.requireNothingLeaked()
}
