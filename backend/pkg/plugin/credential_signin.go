package plugin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The sign-in of a plugin's connections. A plugin whose connections sign in as a command-line tool's login does (an AWS SSO
// profile, for one) declares an issuer that signs them in (credential.Issuer.SignsIn): its candidates are the plugin's own
// connections, keyed by connection ID. When a person starts such a connection and the start fails because nobody is signed in, the
// window asks the host to sign it in (CredentialService.SignInConnection), and the host answers that the sign-in began and:
//
//  1. finds the plugin's issuer that signs its connections in with a challenge that this host presents, a device code;
//  2. asks the issuer whether it offers the connection (Discover), and asks nothing more of it for one that it does not;
//  3. asks the issuer for the connection, interactively, under an operation ID that is fresh for the attempt (Issue);
//  4. presents each prompt of that operation (Present, to which the registry of the issuer plugin's bind forwards them: it is the
//     credentialhost.Prompter of every bind): it opens the address that the issuer gave in the system's browser, through the host's
//     opener and its checks, and tells the windows the code to compare or to type (signInSurface);
//  5. when the issuer answers, hands the lease that it made to the engine that revokes if its issuer revokes what it makes (the issuer
//     ends what a sign-in made as it ends any lease), and wipes it: the issuer keeps what the sign-in established where the connection
//     reads it (for AWS, the AWS CLI's token cache), and the lease proves the sign-in and nothing more;
//  6. once it signed the connection in, asks again for the recipes of issued credentials that were parked because this plugin needed a person for that
//     candidate, and for what is made from them (credentialhost.LeaseCache.SignedIn);
//  7. tells the windows how the sign-in ended, with the host's words of a failure, and the window that asked for it starts the
//     connection again once it is signed in.
//
// Only a person's request starts a sign-in, one at a time for each connection, and it ends when the issuer answers, when a person
// cancels it (CancelSignIn), or after signInTimeout. It outlives the call that started it: a person takes minutes to approve, and a call
// is not held open for them (in the browser, the host's server cuts the answer of a call after 30 seconds, and the window would hear a
// failed call, not how the sign-in ended). A prompt that names an operation that is not a sign-in
// under way of that plugin is refused, and one of a kind that this host does not present is denied. Nothing of a sign-in is kept: not the
// code, not the address, not the lease. The recipes of issued credentials never ask a person: an issuer that may is not served for them
// (unservedReason), and every issue of the lease cache is silent.

// signInTimeout bounds a sign-in. A device code lives for as long as its service says (AWS IAM Identity Center gives ten minutes), and
// the issuer answers when it expires; this is the bound of an issuer that does not.
const signInTimeout = 15 * time.Minute

// signInIDBytes is the length of the random number that the id of a sign-in, and its operation ID, are made of.
const signInIDBytes = 16

var (
	// ErrSignInUnavailable: the plugin does not run with an issuer that signs in its connections with a challenge that this host
	// presents, or the issuer does not offer the connection. Nothing was presented to anyone.
	ErrSignInUnavailable = errors.New("plugin: the connection has no sign-in that the host can run")
	// ErrSignInBusy: a sign-in of the connection is under way already, and a second one is not started beside it.
	ErrSignInBusy = errors.New("plugin: a sign-in of the connection is under way")
	// ErrSignInNotApproved: the person denied the sign-in, or did not approve it before its code expired.
	ErrSignInNotApproved = errors.New("plugin: the sign-in was not approved")
)

// SignInOutcome says how a sign-in ended, as a fixed word.
type SignInOutcome string

const (
	// SignInSignedIn: the person approved the sign-in, and the issuer has what the connection needs.
	SignInSignedIn SignInOutcome = "signed-in"
	// SignInCancelled: a person cancelled the sign-in, or the window that asked for it gave up.
	SignInCancelled SignInOutcome = "cancelled"
	// SignInNotApproved: the person denied it, or did not approve it in time.
	SignInNotApproved SignInOutcome = "not-approved"
	// SignInFailed: the issuer failed, or did not answer in time.
	SignInFailed SignInOutcome = "failed"
)

// SignInPrompt is a challenge of a sign-in as the windows are told it (EventCredentialSignInPrompted), for the host's sign-in dialog:
// the sign-in, by an id that cancels it (CancelSignIn) and by the plugin and the connection, the address that the person approves it
// at, which the host opened in the system's browser when Opened, and the code that the address asks for. CodeInAddress says that the
// address already carries the code, so that the person only compares it with what the page shows; otherwise they type it there. The
// address and the code are the issuer's, checked by the SDK (an HTTPS address, a short code) and by the host's opener, and are
// presentation only: they grant nothing, and the polling secret of the device is never among them.
type SignInPrompt struct {
	ID            string `json:"id"`
	PluginID      string `json:"pluginID"`
	ConnectionID  string `json:"connectionID"`
	Address       string `json:"address"`
	UserCode      string `json:"userCode"`
	CodeInAddress bool   `json:"codeInAddress"`
	Opened        bool   `json:"opened"`
}

// SignInEnded is the end of a sign-in as the windows are told it (EventCredentialSignInEnded): each takes its dialog down, and the window
// that asked for the sign-in starts the connection again once it is signed in. A sign-in that did not sign the connection in carries the
// host's code and words of how it failed (Code, Detail, as the error of a call carries them), for the window to tell.
type SignInEnded struct {
	ID           string        `json:"id"`
	PluginID     string        `json:"pluginID"`
	ConnectionID string        `json:"connectionID"`
	Outcome      SignInOutcome `json:"outcome"`
	Code         string        `json:"code,omitempty"`
	Detail       string        `json:"detail,omitempty"`
}

// signInSurface is where a sign-in is presented to a person: prompted opens the address and tells the windows the challenge, and
// ended tells them how the sign-in ended, err being how it failed (nil once it signed the connection in). Neither waits for anything.
type signInSurface interface {
	prompted(prompt SignInPrompt)
	ended(end SignInEnded, err error)
}

// signInKey is the connection of a plugin that a sign-in is for.
type signInKey struct{ plugin, connection string }

// signIn is a sign-in under way: its id, the connection, where it is presented, and the cancellation of its operation.
type signIn struct {
	id      string
	key     signInKey
	surface signInSurface
	cancel  context.CancelFunc
}

// signingIssuer is the issuer of the declarations that signs in the plugin's connections with a challenge that this host presents: the
// first that declares SignsIn and the device code. The SDK shows SignsIn only to a host that negotiated credential.prompt.v1.
func signingIssuer(inventory credential.Inventory) (credential.IssuerDeclaration, bool) {
	i := slices.IndexFunc(inventory.Issuers, func(declared credential.IssuerDeclaration) bool {
		return declared.SignsIn && slices.Contains(declared.Interaction, credential.KindDeviceCode)
	})
	if i < 0 {
		var none credential.IssuerDeclaration
		return none, false
	}
	return inventory.Issuers[i], true
}

// StartSignIn begins the sign-in of the connection of the plugin through the plugin's issuer that signs its connections in, presenting
// its prompts on the surface, and answers with its id once it began, without waiting for the person. A connection that has no sign-in
// that this host can run (one of an issuer whose leases it could not end is not: the sign-in would drop a lease that nothing revokes) is
// refused as ErrSignInUnavailable, and one whose sign-in is under way as ErrSignInBusy, before anything is
// presented. ctx bounds only the question of whether the issuer offers the connection: the sign-in runs until the issuer answers, a person
// cancels it (CancelSignIn), or signInTimeout, and the surface is then told how it ended: signed in once the person approved it,
// ErrSignInNotApproved for a sign-in that the person denied or did not approve in time, the error of the context for one that was
// cancelled or timed out, and the failure of the issuer as the credential API tells it (discoveryFailure) otherwise.
func (s *IssuedCredentials) StartSignIn(ctx context.Context, pluginID, connectionID string, surface signInSurface) (string, error) {
	process, bound := s.processOf(pluginID)
	if !bound || process.issuer == nil {
		return "", ErrSignInUnavailable
	}
	declared, ok := signingIssuer(process.declarations)
	if !ok || !process.endsItsLeases(declared) {
		return "", ErrSignInUnavailable
	}
	if err := s.offersSignIn(ctx, process, declared.ID, connectionID); err != nil {
		return "", err
	}
	signCtx, operation, in, err := s.beginSignIn(ctx, signInKey{plugin: pluginID, connection: connectionID}, surface)
	if err != nil {
		return "", err
	}
	go s.runSignIn(signCtx, process, declared, operation, in)
	return in.id, nil
}

// runSignIn asks the issuer for the connection of a sign-in that began, interactively under its operation, hands the lease that it made
// to the engine that revokes when its issuer revokes what it makes (retireSignedIn), and tells the surface how it ended once it is
// forgotten, so that the window that asked for it may start the connection, or sign it in, again.
func (s *IssuedCredentials) runSignIn(ctx context.Context, process credentialProcess, declared credential.IssuerDeclaration, operation string, in *signIn) {
	result, err := process.issuer.Issue(ctx, credential.IssueRequest{
		IssuerID: declared.ID, CandidateKey: in.key.connection, OperationID: operation, Silent: false, PendingHandle: nil,
		Target: nil, Parameters: nil, MaxTTL: 0, Inputs: nil, ProtectedPromptAnswer: nil,
	})
	s.retireSignedIn(ctx, declared, operation, in, result)
	err = signedIn(result, err)
	s.endSignIn(operation, in)
	if err == nil {
		// What waited for this sign-in is asked for again before the windows are told, so that what they start next does not find it still waiting.
		s.cache.SignedIn(in.key.plugin, in.key.connection)
	}
	in.surface.ended(SignInEnded{
		ID: in.id, PluginID: in.key.plugin, ConnectionID: in.key.connection, Outcome: signInOutcome(err), Code: "", Detail: "",
	}, err)
}

// signInCredential and signInLabel name the lease that a sign-in made in the journal, which has no recipe to name it by.
const (
	signInCredential credentialhost.CredentialID = "sign-in"
	signInLabel      string                      = "Sign-in"
)

// retireSignedIn hands the lease that a sign-in made to the engine that revokes, when its issuer revokes what it makes: the sign-in serves the
// lease to no one and wipes it, so that a lease that nothing revoked would stay at the issuer until it expires, if ever. The lease is written
// down as one that was served and then retired, as any other is, so that a host that stops before the issuer has revoked it, or an issuer that
// cannot be reached, leaves the duty in the journal for the next start; it is listed under signInCredential. A lease that its issuer states
// unrevocable, or that came with no handle, is owed nothing and is not written down. The issuer's private state is not given to the engine:
// it never keeps one.
func (s *IssuedCredentials) retireSignedIn(
	ctx context.Context, declared credential.IssuerDeclaration, operation string, in *signIn, result credential.IssueResult,
) {
	lease, ok := result.(credential.IssuedLease)
	if !ok || declared.Revocation != credential.Explicit || len(lease.RevocationHandle) == 0 {
		return
	}
	handle := make([]byte, storedHandleBytes)
	_, _ = rand.Read(handle) // Read never returns an error and always fills the slice.
	recipe := credentialhost.Recipe{
		Issuer: credential.IssuerRef{Plugin: in.key.plugin, Issuer: declared.ID}, Type: declared.Produces, Candidate: in.key.connection,
		Parameters: nil, Inputs: nil, MaxTTL: 0, Revocation: declared.Revocation, Label: signInLabel,
	}
	issued := credentialhost.Issued{
		Type: declared.Produces, Material: nil, Expiry: lease.Expiry, RenewAfter: time.Time{}, Renewable: false, State: nil,
		RevocationHandle: lease.RevocationHandle, Unrevocable: lease.Unrevocable, Audience: nil,
	}
	call := credentialhost.IssueCall{Recipe: recipe, Consumer: in.key.plugin, Credential: signInCredential, Operation: operation, MaxTTL: 0, Handle: handle}
	if _, err := s.backendOver(nil).noted(context.WithoutCancel(ctx), call, issued); err != nil {
		return // The lease could not be written down, and noted revoked it at once, from memory.
	}
	expiry, _ := lease.Expiry.ExpiresAt()
	s.revoker.retired(credentialhost.RetireCall{
		Recipe: recipe, Consumer: in.key.plugin, Credential: signInCredential, Operation: operation, Cause: credentialhost.CauseDiscarded,
		Handle: handle, Revision: 1, Expiry: expiry, RevocationHandle: lease.RevocationHandle, Unrevocable: false,
	})
}

// offersSignIn asks the issuer for its candidates, under the host's deadline of an ask, and says whether the connection is one of them.
func (s *IssuedCredentials) offersSignIn(ctx context.Context, process credentialProcess, issuer, connectionID string) error {
	discoverCtx, cancel := s.bound(ctx)
	defer cancel()
	candidates, err := process.issuer.Discover(discoverCtx, issuer)
	if err != nil {
		return signInFailure(err)
	}
	if !slices.ContainsFunc(candidates, func(candidate credential.Candidate) bool { return candidate.Key == connectionID }) {
		return ErrSignInUnavailable
	}
	return nil
}

// beginSignIn registers a sign-in of the connection under a fresh operation ID, and returns the context of its operation, which keeps
// the values of ctx and not its end (the call that started the sign-in answers before it ends), and which endSignIn ends. A connection
// whose sign-in is under way is refused.
func (s *IssuedCredentials) beginSignIn(
	ctx context.Context, key signInKey, surface signInSurface,
) (context.Context, string, *signIn, error) {
	operation, id := "sign-in-"+randomHex(), randomHex()
	signCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signInTimeout)
	in := &signIn{id: id, key: key, surface: surface, cancel: cancel}
	s.signing.Lock()
	defer s.signing.Unlock()
	if _, busy := s.signInsOf[key]; busy {
		cancel()
		return nil, "", nil, ErrSignInBusy
	}
	s.signIns[operation], s.signInsOf[key] = in, in
	return signCtx, operation, in, nil
}

// endSignIn ends the operation of a sign-in and forgets it: a prompt that names it afterwards is refused.
func (s *IssuedCredentials) endSignIn(operation string, in *signIn) {
	in.cancel()
	s.signing.Lock()
	defer s.signing.Unlock()
	delete(s.signIns, operation)
	delete(s.signInsOf, in.key)
}

// CancelSignIn ends the sign-in that the windows were told under the id, and says whether one was under way. The sign-in ends as
// cancelled.
func (s *IssuedCredentials) CancelSignIn(id string) bool {
	s.signing.Lock()
	defer s.signing.Unlock()
	for _, in := range s.signIns {
		if in.id == id {
			in.cancel()
			return true
		}
	}
	return false
}

// Present presents a prompt of a bind of the plugin (credentialhost.Prompter): only one of a sign-in under way of that plugin, which is
// what the operation names, and only a device code, which it tells the sign-in's surface and answers as presented. The surface opens the
// address that carries the code when the issuer gave one, and else the address at which the person types it. It does not wait for the
// person. A prompt of any other operation is refused, and one of another kind is denied.
func (s *IssuedCredentials) Present(
	_ context.Context, plugin, operation string, prompt credential.Prompt,
) (credential.PromptDisposition, error) {
	s.signing.Lock()
	in := s.signIns[operation]
	s.signing.Unlock()
	if in == nil || in.key.plugin != plugin {
		return "", status.Error(codes.PermissionDenied, "")
	}
	device, ok := prompt.(credential.DeviceCodePrompt)
	if !ok {
		return credential.PromptDenied, nil
	}
	shown := SignInPrompt{
		ID: in.id, PluginID: plugin, ConnectionID: in.key.connection, Address: device.VerificationURI, UserCode: device.UserCode,
		CodeInAddress: false, Opened: false,
	}
	if device.VerificationURIComplete != "" {
		shown.Address, shown.CodeInAddress = device.VerificationURIComplete, true
	}
	in.surface.prompted(shown)
	return credential.PromptPresented, nil
}

// signedIn is what the issuer's answer to a sign-in comes to: nil for a lease, which is wiped (retireSignedIn took what a revocation needs of
// it before), as is a continuation (an issuer that signs in answers in the call that it was asked in, and one that does not has failed), and
// the failure of the answer as signInFailure tells it.
func signedIn(result credential.IssueResult, err error) error {
	switch answer := result.(type) {
	case credential.IssuedLease:
		answer.Material.Wipe()
		clear(answer.IssuerPrivateState)
		clear(answer.RevocationHandle)
	case credential.Pending:
		clear(answer.Handle)
		return ErrCredentialIssuerFailed
	case *credential.Pending:
		clear(answer.Handle)
		return ErrCredentialIssuerFailed
	}
	if err != nil {
		return signInFailure(err)
	}
	if result == nil {
		return ErrCredentialIssuerFailed
	}
	return nil
}

// signInFailure is the failure of a call to the issuer of a sign-in, from its class: a cancellation or a deadline as such, a sign-in that
// is still needed (the person did not approve it) as ErrSignInNotApproved, a candidate or an issuer that is not there as
// ErrSignInUnavailable, and every other as discoveryFailure tells the failure of an issuer.
func signInFailure(err error) error {
	code := status.Code(err)
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, credential.ErrInteractionRequired):
		return ErrSignInNotApproved
	case code == codes.Canceled:
		return context.Canceled
	case code == codes.DeadlineExceeded:
		return context.DeadlineExceeded
	case code == codes.NotFound, code == codes.Unimplemented:
		return ErrSignInUnavailable
	}
	return discoveryFailure(err)
}

// signInOutcome is the word for how a sign-in that ended with err ended.
func signInOutcome(err error) SignInOutcome {
	switch {
	case err == nil:
		return SignInSignedIn
	case errors.Is(err, context.Canceled):
		return SignInCancelled
	case errors.Is(err, ErrSignInNotApproved):
		return SignInNotApproved
	}
	return SignInFailed
}

// randomHex is signInIDBytes from crypto/rand, in hexadecimal.
func randomHex() string {
	var raw [signInIDBytes]byte
	_, _ = rand.Read(raw[:]) // Read never returns an error and always fills the slice.
	return hex.EncodeToString(raw[:])
}
