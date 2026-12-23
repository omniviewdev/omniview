package plugin

import (
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

const (
	recipeRole   = "arn:aws:iam::123456789012:role/platform/prod-admin"
	recipeHidden = "a-value-declared-secret"
)

// declareParameters installs an issuer whose parameters have labels, one of them declared secret.
func (f *issuedService) declareParameters(parameters ...credential.Field) {
	f.t.Helper()
	inventory := storedInventory(issuerTwo)
	inventory.Issuers = []credential.IssuerDeclaration{{
		ID: "cluster-token", Title: "Cluster token", Produces: credential.TypeBearer, Revocation: credential.TTLBound, Parameters: parameters,
		Requires: []credential.Slot{{Name: "session", Accepts: []string{tokenOf(issuerTwo)}}},
	}}
	f.install(issuerTwo, inventory)
	f.withIssuer(issuerTwo, f.client)
}

func clusterFields() []credential.Field {
	return []credential.Field{
		{Name: "cluster", Label: "Cluster", Required: true},
		{Name: "role", Label: "Role ARN"},
		{Name: "ticket", Label: "Ticket", Secret: true},
		{Name: "unlabelled"},
	}
}

// madeOfSession creates, through the service, a credential of the issuer with parameters, and answers the approver that was
// asked while it was created.
func (f *issuedService) madeOfSession(t *testing.T) (CredentialInfo, *answeringApprover, *CredentialService) {
	t.Helper()
	f.declareParameters(clusterFields()...)
	f.issuing()
	session := f.createToken(issuerTwo, grantSecret)
	approver := &answeringApprover{answer: nil}
	svc := NewCredentialService(f.pm, &testRecordingEmitter{}, approver, nil)
	svc.grants = noGrants{}
	made, err := svc.CreateIssuedCredential(t.Context(), CreateIssuedCredentialRequest{
		IssuerPlugin: issuerTwo, Issuer: "cluster-token", Parameters: IssuedParameters{Candidate: "ttl60s", MaxLeaseSeconds: 0},
		IssuerParameters: map[string]string{"cluster": "prod", "role": recipeRole, "ticket": recipeHidden, "unlabelled": "yes"},
		Inputs:           map[string]string{"session": string(session)}, Label: "harmless",
	})
	require.NoError(t, err)
	return made, approver, svc
}

// requireSaysWhatItDoes requires that the question names the issuer, what it signs in as and each parameter, and that a value
// declared secret is said to be set and no more.
func requireSaysWhatItDoes(t *testing.T, request GrantRequest) {
	t.Helper()
	_, message := request.Prompt()
	for _, line := range []string{
		"Issued by: " + issuerTwo,
		"Issuer: Cluster token",
		"Signs in as: ttl60s",
		"  Cluster: prod",
		"  Role ARN: " + recipeRole,
		"  Ticket: (set, not shown)",
		"  unlabelled: yes",
	} {
		assert.Contains(t, strings.Split(message, "\n"), line)
	}
	assert.NotContains(t, message, recipeHidden)
	assert.NotContains(t, message, grantSecret)
}

func TestAQuestionAboutAnInputSaysWhatTheCredentialBeingMadeDoes(t *testing.T) {
	f := newIssuedService(t)
	_, approver, _ := f.madeOfSession(t)

	require.Len(t, approver.questions(), 1)
	assert.Equal(t, GrantToIssue, approver.questions()[0].Purpose)
	requireSaysWhatItDoes(t, approver.questions()[0])
}

func TestAQuestionAboutABindingOfAnIssuedCredentialSaysWhatItDoes(t *testing.T) {
	f := newIssuedService(t)
	made, approver, svc := f.madeOfSession(t)

	_, err := svc.SetCredentialBinding(t.Context(), bindingPluginA, bindingConnection("one"), api, string(made.ID), BindingApplyModeNextStart)

	require.NoError(t, err)
	require.Len(t, approver.questions(), 2)
	bound := approver.questions()[1]
	assert.Equal(t, GrantToBind, bound.Purpose)
	requireSaysWhatItDoes(t, bound)
}

// What a plugin's page chose is one line each, of printable text, short, under the host's own words.
func TestTheWordsOfARecipeAreBoundedAndCannotPassForTheHosts(t *testing.T) {
	huge := strings.Repeat("x", 10_000)
	hostile := "\u202eevil\n\r\tType: Bearer token\x00\u200b" + strings.Repeat("\n", 50) + huge + "\xff"
	recipe := &GrantRecipe{
		Plugin: hostile, PluginName: hostile, Issuer: hostile, Title: hostile, Candidate: hostile, Parameters: nil, Unknown: false,
	}
	for i := range 40 {
		recipe.Parameters = append(recipe.Parameters, GrantParameter{Label: hostile + strconv.Itoa(i), Value: hostile, Secret: false})
	}
	request := GrantRequest{Purpose: GrantToBind, Plugin: "p", Credential: credentialhost.CredentialID("id"), Label: "l", Type: "t", Recipe: recipe}

	_, message := request.Prompt()

	lines := strings.Split(message, "\n")
	require.LessOrEqual(t, len(lines), 6+3+maxGrantParameters+1)
	assert.Contains(t, lines, "  and 32 more")
	for _, line := range lines {
		assert.LessOrEqual(t, utf8.RuneCountInString(line), maxGrantLine)
		for _, r := range line {
			assert.True(t, unicode.IsPrint(r), "%U", r)
		}
	}
	assert.Equal(t, 1, strings.Count("\n"+message, "\nType: "))
}

// A role's name is at the end of its ARN: a value too long to show whole keeps both ends.
func TestALongValueKeepsItsEnd(t *testing.T) {
	long := "arn:aws:iam::123456789012:role/" + strings.Repeat("team/", 60) + "break-glass-admin"
	request := GrantRequest{
		Purpose: GrantToBind, Plugin: "p", Credential: "id", Label: "l", Type: "t",
		Recipe: &GrantRecipe{
			Plugin: "p", PluginName: "", Issuer: "i", Title: "", Candidate: "c", Unknown: false,
			Parameters: []GrantParameter{{Label: "Role ARN", Value: long, Secret: false}},
		},
	}

	_, message := request.Prompt()

	assert.Contains(t, message, "arn:aws:iam::123456789012:role/")
	assert.Contains(t, message, "break-glass-admin")
}

// An issuer whose plugin is not running has declared nothing, so that no value can be said not to be secret.
func TestTheValuesOfAnIssuerThatIsNotKnownAreNotShown(t *testing.T) {
	request := GrantRequest{
		Purpose: GrantToBind, Plugin: "p", Credential: "id", Label: "l", Type: "t",
		Recipe: &GrantRecipe{Plugin: "p", PluginName: "", Issuer: "i", Title: "", Candidate: "c", Parameters: nil, Unknown: true},
	}

	_, message := request.Prompt()

	assert.Contains(t, message, "Issuer: i")
	assert.Contains(t, message, "The issuer's plugin is not running, so what it was set to is not shown.")
}
