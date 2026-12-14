package plugin

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

const (
	signInPlugin     = "cloud"
	signInConnection = "prod"
	deviceAddress    = "https://device.example.test/"
	deviceComplete   = "https://device.example.test/?user_code=ABCD-EFGH"
)

// signingIssuerFake is the issuer client of a plugin whose issuer signs in its connections, as the SDK's client is reached: Issue runs
// script, which stands for the plugin, and may call back into the host's Prompter as the plugin's prompt reaches it over the bind.
type signingIssuerFake struct {
	offers []string
	script func(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error)
	mu     sync.Mutex
	issues []credential.IssueRequest
}

func (f *signingIssuerFake) Discover(context.Context, string) ([]credential.Candidate, error) {
	candidates := make([]credential.Candidate, len(f.offers))
	for i, key := range f.offers {
		candidates[i] = credential.Candidate{Key: key, Metadata: credential.Metadata{Type: credential.TypeAWSCredentials, IdentityLabel: key}}
	}
	return candidates, nil
}

func (f *signingIssuerFake) Issue(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
	f.mu.Lock()
	f.issues = append(f.issues, request)
	f.mu.Unlock()
	return f.script(ctx, request)
}

func (*signingIssuerFake) Renew(context.Context, credential.LeaseOperation) (credential.IssueResult, error) {
	return nil, errors.New("not renewed")
}

func (*signingIssuerFake) Revoke(context.Context, credential.LeaseOperation) (credential.Observation, error) {
	return credential.Observation{}, errors.New("not revoked")
}

// signInSurfaceFake records what a sign-in presented, and tells a test each prompt as it is presented.
type signInSurfaceFake struct {
	mu      sync.Mutex
	prompts []SignInPrompt
	ends    []SignInEnded
	shown   chan SignInPrompt
}

func newSurface() *signInSurfaceFake { return &signInSurfaceFake{shown: make(chan SignInPrompt, 4)} }

func (s *signInSurfaceFake) prompted(prompt SignInPrompt) {
	s.mu.Lock()
	s.prompts = append(s.prompts, prompt)
	s.mu.Unlock()
	s.shown <- prompt
}

func (s *signInSurfaceFake) ended(end SignInEnded) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ends = append(s.ends, end)
}

func signingInventory(declared credential.IssuerDeclaration) credential.Inventory {
	return credential.Inventory{Types: nil, Issuers: []credential.IssuerDeclaration{declared}, Slots: nil}
}

func signsIn() credential.IssuerDeclaration {
	return credential.IssuerDeclaration{
		ID: "sso", Produces: credential.TypeAWSCredentials, Revocation: credential.TTLBound,
		Interaction: []credential.PromptKind{credential.KindDeviceCode}, SignsIn: true,
	}
}

// signIns is the issued credentials of a host where the plugin runs with the issuer and the declarations given, as far as a sign-in
// reads them.
func signIns(issuer *signingIssuerFake, inventory credential.Inventory) *IssuedCredentials {
	return &IssuedCredentials{
		processOf: func(pluginID string) (credentialProcess, bool) {
			if pluginID != signInPlugin {
				return credentialProcess{}, false
			}
			return credentialProcess{issuer: issuer, declarations: inventory}, true
		},
		bound: boundDiscovery, signIns: make(map[string]*signIn), signInsOf: make(map[signInKey]*signIn),
	}
}

func TestASignInPresentsTheDeviceCodeOfItsOperationAndWipesTheLease(t *testing.T) {
	material := credential.AWSCredentials([]byte("ASIAEXAMPLE"), []byte("role-secret"), []byte("role-session"))
	var issued *IssuedCredentials
	var operation string
	issuer := &signingIssuerFake{offers: []string{"staging", signInConnection}}
	issuer.script = func(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
		operation = request.OperationID
		disposition, err := issued.Present(ctx, signInPlugin, request.OperationID, credential.DeviceCodePrompt{
			VerificationURI: deviceAddress, UserCode: "ABCD-EFGH", VerificationURIComplete: deviceComplete,
		})
		if err != nil || disposition != credential.PromptPresented {
			return nil, errors.New("the challenge was not presented")
		}
		return credential.Issued(material, credential.Static()), nil
	}
	issued = signIns(issuer, signingInventory(signsIn()))
	surface := newSurface()

	require.NoError(t, issued.SignIn(t.Context(), signInPlugin, signInConnection, surface))

	require.Len(t, issuer.issues, 1)
	request := issuer.issues[0]
	require.Equal(t, "sso", request.IssuerID)
	require.Equal(t, signInConnection, request.CandidateKey, "the candidate of a connection is its ID")
	require.False(t, request.Silent, "a sign-in is the one interactive issue the host makes")
	require.Equal(t, []SignInPrompt{{
		ID: surface.prompts[0].ID, PluginID: signInPlugin, ConnectionID: signInConnection, Address: deviceComplete,
		UserCode: "ABCD-EFGH", CodeInAddress: true, Opened: false,
	}}, surface.prompts, "the address that carries the code is the one presented, and the code is only to compare")
	require.Equal(t, []SignInEnded{{ID: surface.prompts[0].ID, PluginID: signInPlugin, ConnectionID: signInConnection, Outcome: SignInSignedIn}},
		surface.ends)
	require.Empty(t, material["access_key_id"], "the lease proves the sign-in and is wiped")

	_, err := issued.Present(t.Context(), signInPlugin, operation, credential.DeviceCodePrompt{VerificationURI: deviceAddress, UserCode: "X"})
	require.Equal(t, codes.PermissionDenied, status.Code(err), "a prompt of a sign-in that is over is refused")
}

func TestADeviceCodeWithoutItsCompleteAddressIsTypedAtTheVerificationAddress(t *testing.T) {
	var issued *IssuedCredentials
	issuer := &signingIssuerFake{offers: []string{signInConnection}}
	issuer.script = func(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
		_, err := issued.Present(ctx, signInPlugin, request.OperationID, credential.DeviceCodePrompt{VerificationURI: deviceAddress, UserCode: "WXYZ"})
		return nil, errors.Join(err, credential.ErrInteractionRequired)
	}
	issued = signIns(issuer, signingInventory(signsIn()))
	surface := newSurface()

	err := issued.SignIn(t.Context(), signInPlugin, signInConnection, surface)

	require.ErrorIs(t, err, ErrSignInNotApproved, "a sign-in that is still needed when the issuer answers was not approved")
	require.Equal(t, deviceAddress, surface.prompts[0].Address)
	require.False(t, surface.prompts[0].CodeInAddress, "the person types the code")
	require.Equal(t, SignInNotApproved, surface.ends[0].Outcome)
}

func TestAConnectionWithNoSignInThatTheHostCanRunAsksNothing(t *testing.T) {
	openURL := signsIn()
	openURL.Interaction = []credential.PromptKind{credential.KindOpenURL}
	notSigning := signsIn()
	notSigning.SignsIn = false
	for name, tc := range map[string]struct {
		plugin    string
		inventory credential.Inventory
		offers    []string
	}{
		"a plugin that does not run":                    {plugin: "elsewhere", inventory: signingInventory(signsIn()), offers: []string{signInConnection}},
		"an issuer that does not sign in connections":   {plugin: signInPlugin, inventory: signingInventory(notSigning), offers: []string{signInConnection}},
		"an issuer whose challenge the host can't show": {plugin: signInPlugin, inventory: signingInventory(openURL), offers: []string{signInConnection}},
		"a connection the issuer does not offer":        {plugin: signInPlugin, inventory: signingInventory(signsIn()), offers: []string{"staging"}},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := &signingIssuerFake{offers: tc.offers, script: func(context.Context, credential.IssueRequest) (credential.IssueResult, error) {
				return nil, errors.New("asked")
			}}
			surface := newSurface()
			err := signIns(issuer, tc.inventory).SignIn(t.Context(), tc.plugin, signInConnection, surface)
			require.ErrorIs(t, err, ErrSignInUnavailable)
			require.Empty(t, issuer.issues)
			require.Empty(t, surface.ends, "no sign-in began")
		})
	}
}

// A prompt is presented only for the operation of a sign-in of the plugin that the bind is of, and only a device code.
func TestOnlyTheDeviceCodeOfTheSignInOfThePluginIsPresented(t *testing.T) {
	var issued *IssuedCredentials
	var answers []error
	var dispositions []credential.PromptDisposition
	issuer := &signingIssuerFake{offers: []string{signInConnection}}
	issuer.script = func(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
		device := credential.DeviceCodePrompt{VerificationURI: deviceAddress, UserCode: "ABCD"}
		for _, attempt := range []struct {
			plugin, operation string
			prompt            credential.Prompt
		}{
			{"another-plugin", request.OperationID, device},
			{signInPlugin, "another-operation", device},
			{signInPlugin, request.OperationID, credential.OpenURLPrompt{AuthorizationURI: deviceAddress, LoopbackSession: "s"}},
		} {
			disposition, err := issued.Present(ctx, attempt.plugin, attempt.operation, attempt.prompt)
			dispositions, answers = append(dispositions, disposition), append(answers, err)
		}
		return nil, credential.ErrInteractionRequired
	}
	issued = signIns(issuer, signingInventory(signsIn()))
	surface := newSurface()

	require.ErrorIs(t, issued.SignIn(t.Context(), signInPlugin, signInConnection, surface), ErrSignInNotApproved)
	require.Equal(t, codes.PermissionDenied, status.Code(answers[0]), "another plugin's bind names no operation of this sign-in")
	require.Equal(t, codes.PermissionDenied, status.Code(answers[1]))
	require.NoError(t, answers[2])
	require.Equal(t, credential.PromptDenied, dispositions[2], "a kind that the host does not present is denied")
	require.Empty(t, surface.prompts)
}

// A person cancels a sign-in from any window by the id that the windows were told; a second sign-in of the connection is refused
// while the first waits for the person.
func TestASignInWaitsForThePersonAndIsCancelledByItsID(t *testing.T) {
	var issued *IssuedCredentials
	issuer := &signingIssuerFake{offers: []string{signInConnection}}
	issuer.script = func(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
		if _, err := issued.Present(ctx, signInPlugin, request.OperationID, credential.DeviceCodePrompt{
			VerificationURI: deviceAddress, UserCode: "ABCD",
		}); err != nil {
			return nil, err
		}
		<-ctx.Done() // The issuer polls upstream until the person approves; nobody does.
		return nil, ctx.Err()
	}
	issued = signIns(issuer, signingInventory(signsIn()))
	surface := newSurface()
	done := make(chan error, 1)
	go func() {
		done <- issued.SignIn(context.WithoutCancel(t.Context()), signInPlugin, signInConnection, surface)
	}()
	prompt := <-surface.shown

	require.ErrorIs(t, issued.SignIn(t.Context(), signInPlugin, signInConnection, newSurface()), ErrSignInBusy)
	require.False(t, issued.CancelSignIn("not-a-sign-in"))
	require.True(t, issued.CancelSignIn(prompt.ID))
	require.ErrorIs(t, <-done, context.Canceled)
	require.Equal(t, SignInCancelled, surface.ends[0].Outcome)
	require.Len(t, issuer.issues, 1)
}

// The service opens the address with the host's opener, tells the windows the challenge and the end, and tells a refusal by its code.
func TestTheServiceOpensTheAddressAndTellsTheWindows(t *testing.T) {
	var issued *IssuedCredentials
	issuer := &signingIssuerFake{offers: []string{signInConnection}}
	issuer.script = func(ctx context.Context, request credential.IssueRequest) (credential.IssueResult, error) {
		if _, err := issued.Present(ctx, signInPlugin, request.OperationID, credential.DeviceCodePrompt{
			VerificationURI: deviceAddress, UserCode: "ABCD", VerificationURIComplete: deviceComplete,
		}); err != nil {
			return nil, err
		}
		return credential.Issued(credential.Bearer([]byte("t")), credential.Static()), nil
	}
	issued = signIns(issuer, signingInventory(signsIn()))
	events := &testRecordingEmitter{}
	var opened []string
	service := NewCredentialService(&signInManager{issued: issued}, events, nil, func(address string) bool {
		opened = append(opened, address)
		return true
	})

	require.NoError(t, service.SignInConnection(t.Context(), signInPlugin, signInConnection))

	require.Equal(t, []string{deviceComplete}, opened, "the browser is opened at the address that carries the code, once")
	require.Len(t, events.events, 2)
	require.Equal(t, EventCredentialSignInPrompted, events.events[0].event)
	prompt, ok := events.events[0].data[0].(SignInPrompt)
	require.True(t, ok)
	require.True(t, prompt.Opened)
	require.Equal(t, EventCredentialSignInEnded, events.events[1].event)

	err := service.SignInConnection(t.Context(), signInPlugin, "not-offered")
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, "CREDENTIAL_SIGN_IN_UNAVAILABLE", app.Code)
}

// signInManager is a manager whose issued credentials are the test's.
type signInManager struct {
	scriptedManager
	issued *IssuedCredentials
}

func (m *signInManager) IssuedCredentials() *IssuedCredentials { return m.issued }
