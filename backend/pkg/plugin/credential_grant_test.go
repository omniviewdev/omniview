package plugin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The grants, as the credential service asks for them (credential_grant.go). Every credential that a plugin can name is the plugin's own
// today, so the service stands its grants on the owner wall, which grants every pair and asks nobody. A test of the question stands the
// lookup that grants will stand on when a credential is the host's in its place: a pair has a grant on record when a binding of the plugin
// names the credential (bindingGrants), or none has one (noGrants). The approver is a double that records each question it is put and
// answers it as the test says, which a person answers in the host.

// answeringApprover records every question and answers each of them with its answer: nil is a yes.
type answeringApprover struct {
	mu     sync.Mutex
	asked  []GrantRequest
	answer error
}

func (a *answeringApprover) ApproveGrant(_ context.Context, request GrantRequest) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, request)
	return a.answer
}

func (a *answeringApprover) says(answer error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.answer = answer
}

func (a *answeringApprover) questions() []GrantRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.asked)
}

// waitingApprover is a person who has not answered yet: it says that a question is up and waits for the test to answer it, or for the
// caller to give up.
type waitingApprover struct {
	up     chan GrantRequest
	answer chan error
}

func newWaitingApprover() *waitingApprover {
	return &waitingApprover{up: make(chan GrantRequest, 1), answer: make(chan error)}
}

func (w *waitingApprover) ApproveGrant(ctx context.Context, request GrantRequest) error {
	w.up <- request
	select {
	case err := <-w.answer:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// noGrants is a host in which no pair has a grant on record: every pair that a call names is put to a person.
type noGrants struct{}

func (noGrants) recorded(context.Context, string, credentialhost.CredentialID) (bool, error) {
	return false, nil
}

// bindingGrants is the lookup that grants stand on when credentials are the host's: a pair has a grant on record when a binding of the
// plugin names the credential, which is the record that the grant makes (a second connection of the plugin bound to the credential asks
// nothing, and the grant ends with its last binding).
type bindingGrants struct{ manager Manager }

func (g bindingGrants) recorded(ctx context.Context, pluginID string, id credentialhost.CredentialID) (bool, error) {
	listed, err := g.manager.CredentialBindings(ctx, pluginID, "")
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(listed, func(binding CredentialBinding) bool { return binding.Credential == id }), nil
}

const grantSecret = "grant-secret-9b41c0e7"

// grantHost is the credential service over a host whose plugin has one credential, and in which no person has allowed anything yet.
type grantHost struct {
	*bindingFixture
	svc      *CredentialService
	events   *testRecordingEmitter
	approver *answeringApprover
	token    credentialhost.CredentialID
}

func newGrantHost(t *testing.T) *grantHost {
	t.Helper()
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	events, approver := &testRecordingEmitter{}, &answeringApprover{}
	svc := NewCredentialService(f.pm, events, approver)
	svc.grants = bindingGrants{manager: f.pm}
	return &grantHost{bindingFixture: f, svc: svc, events: events, approver: approver, token: f.createToken(bindingPluginA, grantSecret)}
}

// bind asks the service for the binding as a page does: the plugin, the connection, the slot and the credential, as text.
func (h *grantHost) bind(connection string, id credentialhost.CredentialID) (CredentialBindingResult, error) {
	h.t.Helper()
	return h.svc.SetCredentialBinding(h.t.Context(), bindingPluginA, connection, api, string(id), BindingApplyModeNextStart)
}

// requireNothingWritten requires that no binding is in the records or in the table, and that no window is told of one: the credential that
// the host was made with is the one thing that it has told of.
func (h *grantHost) requireNothingWritten(why string) {
	h.t.Helper()
	require.Empty(h.t, h.listed(bindingPluginA, ""), why)
	require.Empty(h.t, h.summaries(bindingPluginA), why)
	for _, seen := range h.events.getEvents() {
		require.Equal(h.t, EventCredentialChanged, seen.event, "%s: no window is told of a binding", why)
		require.Equal(h.t, []any{CredentialChangedPayload{PluginID: bindingPluginA, CredentialID: h.token, Change: CredentialChangeCreated}}, seen.data)
	}
}

// Today every credential that a plugin can name was entered for it, and every pair is granted: whoever the approver is, nobody is asked, and
// the binds and the recipes are made as they were.
func TestTodayEveryPairIsGrantedSoNobodyIsAskedAndABindIsMadeAsItWas(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, grantSecret)
	for name, approver := range map[string]GrantApprover{
		"one that refuses everything": &answeringApprover{answer: ErrCredentialGrantDenied},
		"none":                        nil,
	} {
		t.Run(name, func(t *testing.T) {
			svc := NewCredentialService(f.pm, &testRecordingEmitter{}, approver)

			result, err := svc.SetCredentialBinding(t.Context(), bindingPluginA, "conn-"+name, api, string(token), BindingApplyModeNextStart)

			require.NoError(t, err)
			require.Equal(t, CredentialBindingResult{Result: BindingResultNextStart}, result)
			if asked, ok := approver.(*answeringApprover); ok {
				require.Empty(t, asked.questions(), "a credential of the plugin's own is granted already")
			}
		})
	}
}

// A page can make the host ask, and cannot answer: the call that a page makes carries the plugin, the connection, the slot, the credential
// and when to apply it, and nothing that says that a person agreed, so a pair with no grant is put to a person whatever the call says. Each
// way that the question ends without a yes is a refusal of its own, with the nothing written and nothing told to a window.
func TestABindOfAPairWithNoGrantIsRefusedUnlessAPersonAllowsItAndNothingIsWrittenOrTold(t *testing.T) {
	cause := errors.New("native dialog failed: " + grantSecret)
	for name, row := range map[string]struct {
		approver GrantApprover
		code     string
		kind     string
	}{
		"the person says no":               {&answeringApprover{answer: ErrCredentialGrantDenied}, "CREDENTIAL_GRANT_DENIED", apperror.TypeResourceForbidden},
		"the host has no window to ask in": {&answeringApprover{answer: ErrCredentialGrantNoWindow}, "CREDENTIAL_GRANT_NO_WINDOW", apperror.TypeResourceForbidden},
		"the host has no approver":         {nil, "CREDENTIAL_GRANT_NO_WINDOW", apperror.TypeResourceForbidden},
		"nobody answers in time":           {&answeringApprover{answer: ErrCredentialGrantUnanswered}, "CREDENTIAL_GRANT_UNANSWERED", apperror.TypeResourceTimeout},
		"another question stands":          {&answeringApprover{answer: ErrCredentialGrantBusy}, "CREDENTIAL_GRANT_BUSY", apperror.TypeResourceConflict},
		"the person said no a moment ago": {
			&answeringApprover{answer: ErrCredentialGrantRefusedRecently}, "CREDENTIAL_GRANT_REFUSED_RECENTLY", apperror.TypeResourceForbidden,
		},
		"the approver fails": {&answeringApprover{answer: cause}, "CREDENTIAL_OPERATION_FAILED", apperror.TypeInternal},
	} {
		t.Run(name, func(t *testing.T) {
			h := newGrantHost(t)
			h.svc.approver = row.approver

			result, err := h.bind("conn-1", h.token)

			requireRefusal(t, err, row.code, row.kind)
			require.Equal(t, CredentialBindingResult{}, result)
			require.NotContains(t, err.Error(), grantSecret, "and nothing of what failed is told")
			h.requireNothingWritten("a bind that no person allowed")
			require.Nil(t, h.table(bindingPluginA, "conn-1"))
		})
	}
}

// The question is put before anything is written, and the call waits for the answer: the binding is in no record while the question
// stands, and is written once the person says yes. A caller that gives up while it stands writes nothing.
func TestTheBindIsWrittenOnlyAfterThePersonHasAnsweredAndNotIfTheCallerGivesUp(t *testing.T) {
	h := newGrantHost(t)
	person := newWaitingApprover()
	h.svc.approver = person
	done := make(chan error, 1)
	// asked is the question that the person is put, which the call must put before it returns.
	asked := func() GrantRequest {
		t.Helper()
		select {
		case question := <-person.up:
			return question
		case err := <-done:
			t.Fatalf("the call returned without asking the person: %v", err)
			return GrantRequest{}
		}
	}

	go func() {
		_, err := h.bind("conn-1", h.token)
		done <- err
	}()
	question := asked()
	require.Equal(t, h.token, question.Credential, "the question is about the credential that the call named")
	h.requireNothingWritten("a question that stands")
	select {
	case err := <-done:
		t.Fatalf("the call returned before the person answered: %v", err)
	default:
	}
	person.answer <- nil
	require.NoError(t, <-done)
	require.Equal(t, []CredentialBinding{{Plugin: bindingPluginA, Connection: "conn-1", Slot: api, Credential: h.token}}, h.listed(bindingPluginA, ""))

	// The caller gives up while a question stands for another credential, which has no grant yet.
	other := h.createToken(bindingPluginA, "other")
	ctx, giveUp := context.WithCancel(t.Context())
	go func() {
		_, err := h.svc.SetCredentialBinding(ctx, bindingPluginA, "conn-2", api, string(other), BindingApplyModeNextStart)
		done <- err
	}()
	asked()
	giveUp()
	require.Equal(t, apperror.TypeCancelled, asAppError(t, <-done).Type)
	require.Len(t, h.listed(bindingPluginA, ""), 1, "no binding of the credential that the caller gave up on")
}

// What a person is told is the facts of the pair, and no material: the plugin, the credential's label and type, and what the plugin would
// do with it.
func TestAQuestionNamesThePairAndHoldsNoMaterial(t *testing.T) {
	h := newGrantHost(t)
	h.approver.says(nil)

	_, err := h.bind("conn-1", h.token)

	require.NoError(t, err)
	asked := h.approver.questions()
	require.Equal(t, []GrantRequest{{
		Purpose: GrantToBind, Plugin: bindingPluginA, PluginName: bindingPluginA, Credential: h.token, Label: "a credential", Type: tokenOf(bindingPluginA),
	}}, asked)
	title, message := asked[0].Prompt()
	require.NotContains(t, fmt.Sprintf("%+v|%s|%s", asked[0], title, message), grantSecret)
}

// An approved pair is recorded by the binding that is written for it, so that a second connection of the plugin costs no question, and it
// ends with the plugin's last binding of the credential: the next one is a question again. Another credential is another pair.
func TestAnApprovedPairIsRecordedByItsBindingAndAskedAgainOnlyOnceNoBindingNamesIt(t *testing.T) {
	h := newGrantHost(t)
	h.approver.says(nil)
	other := h.createToken(bindingPluginA, "other")
	asked := func() int { return len(h.approver.questions()) }

	_, err := h.bind("conn-1", h.token)
	require.NoError(t, err)
	require.Equal(t, 1, asked())
	_, err = h.bind("conn-2", h.token)
	require.NoError(t, err)
	_, err = h.bind("conn-1", h.token)
	require.NoError(t, err, "binding again, which approves the server the connection reports now, asks nothing either")
	require.Equal(t, 1, asked(), "a plugin that has its grant of the credential is not asked again for another connection")

	_, err = h.bind("conn-3", other)
	require.NoError(t, err)
	require.Equal(t, 2, asked(), "another credential is another pair")
	require.Equal(t, other, h.approver.questions()[1].Credential)

	_, err = h.svc.ClearCredentialBinding(t.Context(), bindingPluginA, "conn-1", api, BindingApplyModeNextStart)
	require.NoError(t, err)
	_, err = h.bind("conn-4", h.token)
	require.NoError(t, err)
	require.Equal(t, 2, asked(), "a binding of the credential is left (conn-2), so its grant is")
	for _, connection := range []string{"conn-2", "conn-4"} {
		_, err = h.svc.ClearCredentialBinding(t.Context(), bindingPluginA, connection, api, BindingApplyModeNextStart)
		require.NoError(t, err)
	}
	_, err = h.bind("conn-5", h.token)
	require.NoError(t, err)
	require.Equal(t, 3, asked(), "the grant ended with the last binding that named the credential")
}

// A credential that the plugin cannot name is not put to a person: it is refused as a credential that is not there, which is what it is to
// the plugin, and one whose record cannot be read as an unreadable one, and nobody is asked about either.
func TestACredentialThatThePluginCannotNameIsRefusedAsOneThatIsNotThereAndNotPutToAPerson(t *testing.T) {
	h := newGrantHost(t)
	h.install(bindingPluginB, bindingInventory(bindingPluginB))
	foreign := h.createToken(bindingPluginB, "of-another-plugin")

	for name, row := range map[string]struct {
		plugin string
		id     credentialhost.CredentialID
	}{
		"one that is not there":              {bindingPluginA, "absent-" + grantSecret},
		"one of another plugin":              {bindingPluginA, foreign},
		"none":                               {bindingPluginA, ""},
		"a plugin that is not installed":     {"nobody", h.token},
		"another plugin's view of the token": {bindingPluginB, h.token},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := h.svc.SetCredentialBinding(t.Context(), row.plugin, "conn-1", api, string(row.id), BindingApplyModeNextStart)

			requireRefusal(t, err, "CREDENTIAL_NOT_FOUND", apperror.TypeResourceNotFound)
			require.Empty(t, h.approver.questions())
		})
	}

	t.Run("one whose record fails authentication", func(t *testing.T) {
		damagingOver(h.bindingFixture).mark(string(h.token))

		_, err := h.bind("conn-1", h.token)

		requireRefusal(t, err, "CREDENTIAL_RECORD_UNREADABLE", apperror.TypeCredentialStoreUnavailable)
		require.Empty(t, h.approver.questions())
		require.Empty(t, h.listed(bindingPluginA, ""))
	})
}

// The credentials that an issuer reads for a recipe are a grant to the issuer's plugin, and are put to a person before the recipe is
// written: one question for each credential, whatever number of inputs name it, and nothing is made unless every one is allowed.
func TestTheCredentialsAnIssuerReadsAreAllowedByAPersonBeforeARecipeIsMadeOfThem(t *testing.T) {
	f := newIssuedService(t)
	f.declareChainedTwice()
	f.issuing()
	session, backup := f.createToken(issuerTwo, grantSecret), f.createToken(issuerTwo, "backup-secret")
	approver := &answeringApprover{answer: ErrCredentialGrantDenied}
	svc := NewCredentialService(f.pm, &testRecordingEmitter{}, approver)
	svc.grants = noGrants{}
	recipesBefore := func() []credentialhost.CredentialID {
		listed, err := svc.ListCredentials(t.Context(), bindingPluginA)
		require.NoError(t, err)
		return idsOf(listed)
	}
	before := recipesBefore()

	_, err := svc.CreateIssuedCredential(t.Context(), bindingPluginA, chainedRequest(map[string]string{"session": string(session), "backup": string(backup)}))

	requireRefusal(t, err, "CREDENTIAL_GRANT_DENIED", apperror.TypeResourceForbidden)
	require.Equal(t, []GrantRequest{{
		Purpose: GrantToIssue, Plugin: issuerTwo, PluginName: issuerTwo, Credential: backup, Label: "a credential", Type: tokenOf(issuerTwo),
	}}, approver.questions(), "the first of the inputs that is not allowed ends it, in the order of their names")
	require.Equal(t, before, recipesBefore(), "no recipe is written")
	require.Empty(t, f.client.asked(), "and the issuer is not asked for a lease")

	approver.says(nil)
	made, err := svc.CreateIssuedCredential(t.Context(), bindingPluginA,
		chainedRequest(map[string]string{"session": string(session), "backup": string(session)}))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"session": string(session), "backup": string(session)}, made.Issued.Inputs)
	asked := approver.questions()[1:]
	require.Len(t, asked, 1, "two inputs that name one credential are one question")
	require.Equal(t, session, asked[0].Credential)
	require.Equal(t, GrantToIssue, asked[0].Purpose)
	title, message := asked[0].Prompt()
	require.NotContains(t, fmt.Sprintf("%+v|%s|%s", asked[0], title, message), grantSecret)
	require.Contains(t, recipesBefore(), made.ID)

	// An input that the issuer's plugin cannot name is refused as the recipe refuses it, without a question and without its name: it is the
	// first by name, so that nothing was asked of the person before it.
	approver.says(ErrCredentialGrantDenied)
	_, err = svc.CreateIssuedCredential(t.Context(), bindingPluginA, chainedRequest(map[string]string{"backup": "absent", "session": string(session)}))
	requireRefusal(t, err, "CREDENTIAL_ISSUER_INPUT_CREDENTIAL_INVALID", apperror.TypeValidation)
	require.Len(t, approver.questions(), 2, "no question was put for it")
}

// declareChainedTwice makes the second plugin declare an issuer that reads two credentials of its own plugin, session and backup.
func (f *issuedService) declareChainedTwice() {
	f.t.Helper()
	inventory := storedInventory(issuerTwo)
	inventory.Issuers = []credential.IssuerDeclaration{{
		ID: "chained", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
		Requires: []credential.Slot{
			{Name: "session", Accepts: []string{tokenOf(issuerTwo)}},
			{Name: "backup", Accepts: []string{tokenOf(issuerTwo)}},
		},
	}}
	f.install(issuerTwo, inventory)
	f.withIssuer(issuerTwo, f.client)
}

// What a person reads is short whatever the plugin and the user named things: one line for each, of printable text, with the host's own
// words around them, and none of it can pass for a line of the host's.
func TestAQuestionIsShortAndOfPrintableLinesWhateverThePluginAndTheUserCalledThings(t *testing.T) {
	huge := strings.Repeat("x", 10_000)
	hostile := "\u202eevil\n\r\tType: Bearer token\x00\u200b" + strings.Repeat("\n", 50) + huge + "\xff"
	for name, request := range map[string]GrantRequest{
		"names of any length":             {Purpose: GrantToBind, Plugin: huge, PluginName: huge, Credential: "id", Label: huge, Type: huge},
		"names of turning text and lines": {Purpose: GrantToIssue, Plugin: hostile, PluginName: hostile, Credential: "id", Label: hostile, Type: hostile},
		"nothing at all":                  {},
	} {
		t.Run(name, func(t *testing.T) {
			title, message := request.Prompt()

			require.Equal(t, grantTitle, title)
			lines := strings.Split(message, "\n")
			require.Len(t, lines, 6, "the host's lines, and no other")
			for i, prefix := range []string{"Plugin: ", "Credential: ", "Type: "} {
				require.True(t, strings.HasPrefix(lines[i], prefix), lines[i])
			}
			require.Empty(t, lines[3])
			require.True(t, strings.HasPrefix(lines[4], "If you allow it, the plugin can read the secret values of this credential"), lines[4])
			require.Equal(t, grantAdvice, lines[5])
			require.LessOrEqual(t, utf8.RuneCountInString(message), 520)
			require.True(t, utf8.ValidString(message))
			for _, r := range strings.ReplaceAll(message, "\n", "") {
				require.True(t, unicode.IsPrint(r), "%q is printable", r)
			}
		})
	}
}

// What a person reads, for the usual request, in the host's words: the plugin by its name and its id, the credential by its label, its type by
// its name where the host has one and by its id where it has not.
func TestWhatAPersonReadsOfAGrant(t *testing.T) {
	request := GrantRequest{
		Purpose: GrantToBind, Plugin: "omniview.kubernetes", PluginName: "Kubernetes", Credential: "id-1", Label: "prod  reader\n", Type: credential.TypeBearer,
	}
	title, message := request.Prompt()
	require.Equal(t, "Let this plugin use a credential?", title)
	require.Equal(t, strings.Join([]string{
		"Plugin: Kubernetes (omniview.kubernetes)",
		"Credential: prod reader",
		"Type: Bearer token",
		"",
		"If you allow it, the plugin can read the secret values of this credential for as long as one of its connections is bound to it.",
		"Only allow it if you just chose this yourself.",
	}, "\n"), message)

	request.Purpose, request.PluginName, request.Label, request.Type = GrantToIssue, "", "", "vault.token/v1"
	_, message = request.Prompt()
	require.Equal(t, strings.Join([]string{
		"Plugin: omniview.kubernetes",
		"Credential: (no name)",
		"Type: vault.token/v1",
		"",
		"If you allow it, the plugin can read the secret values of this credential to issue other credentials from it.",
		"Only allow it if you just chose this yourself.",
	}, "\n"), message)

	request.PluginName = "omniview.kubernetes"
	_, message = request.Prompt()
	require.True(t, strings.HasPrefix(message, "Plugin: omniview.kubernetes\n"), "a name that is the id says it once")
}

func TestGrantTextIsOneLineOfPrintableTextOfAtMostTheLimit(t *testing.T) {
	for _, row := range []struct {
		text  string
		limit int
		want  string
	}{
		{"", 8, ""},
		{"  plain \t text\n", 20, "plain text"},
		{"one\u2028two\u00a0three", 20, "one two three"},
		{"abc\u202edef\u200b\x00g", 20, "abcdefg"},
		{"bad\xffbytes", 20, "badbytes"},
		{"exactly8", 8, "exactly8"},
		{"more than eight", 8, "more th…"},
		{"héllo wörld", 8, "héllo w…"},
		{"a b c d e f", 5, "a b …"},
	} {
		got := grantText(row.text, row.limit)
		require.Equal(t, row.want, got, "%q", row.text)
		require.LessOrEqual(t, utf8.RuneCountInString(got), row.limit)
	}
}

// Every type that the SDK defines has words of its own, so that a person is told what it is and not an id.
func TestEveryTypeOfTheHostHasItsWordsInAQuestion(t *testing.T) {
	for _, id := range []string{
		credential.TypeBearer, credential.TypeBasic, credential.TypeX509, credential.TypeSSHKey, credential.TypeSSHCert,
		credential.TypeOAuthTokenSet, credential.TypeOpaque, credential.TypeAWSCredentials,
	} {
		_, canonical := canonicalCredentialFields(id)
		require.True(t, canonical, id)
		require.NotEqual(t, id, grantTypeTitle(id))
	}
	require.Equal(t, "vault.token/v1", grantTypeTitle("vault.token/v1"), "a type that a plugin declares is told by its id")
}

// failingGrants is a host whose record of the grants cannot be read: its lookup answers the failure.
type failingGrants struct{ err error }

func (g failingGrants) recorded(context.Context, string, credentialhost.CredentialID) (bool, error) {
	return false, g.err
}

// A lookup of the grants that fails is not a grant, and it does not put a question that a yes could answer: the call is refused with the
// store's failure told as it is told, nobody is asked, nothing is written, and nothing of what failed is said. Once credentials are the
// host's the lookup reads the store, which can be locked or fail, and a bind and the inputs of a recipe must not be let through for want
// of an answer.
func TestAFailedLookupOfTheGrantsRefusesTheCallAndNothingIsAskedOrWritten(t *testing.T) {
	f := newIssuedService(t)
	f.declareChainedTwice()
	f.issuing()
	token, session := f.createToken(bindingPluginA, grantSecret), f.createToken(issuerTwo, grantSecret)
	for name, row := range map[string]struct {
		failure error
		code    string
		kind    string
	}{
		"the keychain is locked": {
			&CredentialsUnavailableError{Reason: StoredReasonCustodyLocked}, "CREDENTIAL_KEYCHAIN_LOCKED", apperror.TypeCredentialStoreUnavailable,
		},
		"a failure that says what it read": {errors.New("read " + grantSecret), "CREDENTIAL_OPERATION_FAILED", apperror.TypeInternal},
	} {
		t.Run(name, func(t *testing.T) {
			yes := &answeringApprover{}
			svc := NewCredentialService(f.pm, &testRecordingEmitter{}, yes)
			svc.grants = failingGrants{err: row.failure}

			_, bindErr := svc.SetCredentialBinding(t.Context(), bindingPluginA, "conn-1", api, string(token), BindingApplyModeNextStart)
			_, issueErr := svc.CreateIssuedCredential(t.Context(), bindingPluginA,
				chainedRequest(map[string]string{"session": string(session), "backup": string(session)}))

			for _, err := range []error{bindErr, issueErr} {
				requireRefusal(t, err, row.code, row.kind)
				require.NotContains(t, err.Error(), grantSecret)
			}
			require.Empty(t, yes.questions(), "nobody was asked, whoever would have said yes")
			require.Empty(t, f.listed(bindingPluginA, ""), "no binding was written")
			listed, err := svc.ListCredentials(t.Context(), bindingPluginA)
			require.NoError(t, err)
			require.Equal(t, []credentialhost.CredentialID{token}, idsOf(listed), "and no recipe was made")
		})
	}
}
