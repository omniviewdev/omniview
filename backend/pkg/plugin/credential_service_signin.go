package plugin

import "context"

// SignInConnection signs the connection of the plugin in, as `aws sso login` does for an AWS SSO profile: through the plugin's issuer
// that signs in its connections (credential_signin.go). The host opens the issuer's sign-in page in the system's browser with its
// opener, and tells the windows the code that the page shows (EventCredentialSignInPrompted), for the window's sign-in dialog. It answers
// when the sign-in is over: nil once the person approved it, and the window then starts the connection again. A connection that has no
// sign-in that the host can run is refused as CREDENTIAL_SIGN_IN_UNAVAILABLE, before anything is presented; one whose sign-in is under
// way as CREDENTIAL_SIGN_IN_BUSY; a sign-in that the person denied or did not approve in time as CREDENTIAL_SIGN_IN_NOT_APPROVED; one
// that was cancelled (CancelSignIn, or the caller gave up) as a cancellation; and a failure of the issuer as the issuer's codes say.
// Every sign-in that began is told to have ended (EventCredentialSignInEnded).
func (s *CredentialService) SignInConnection(ctx context.Context, pluginID, connectionID string) error {
	issued, err := s.issued()
	if err != nil {
		return err
	}
	return frontendError(issued.SignIn(ctx, pluginID, connectionID, signInWindows{service: s}))
}

// CancelSignIn ends the sign-in that the windows were told under the id (SignInPrompt.ID), and says whether one was under way. The call
// that started it answers as cancelled.
func (s *CredentialService) CancelSignIn(id string) bool {
	issued := s.manager.IssuedCredentials()
	return issued != nil && issued.CancelSignIn(id)
}

// signInWindows presents a sign-in: it opens the address with the service's opener and tells the windows the challenge, and then its end.
type signInWindows struct{ service *CredentialService }

func (w signInWindows) prompted(prompt SignInPrompt) {
	if open := w.service.open; open != nil {
		prompt.Opened = open(prompt.Address)
	}
	w.service.emitter.Emit(EventCredentialSignInPrompted, prompt)
}

func (w signInWindows) ended(end SignInEnded) {
	w.service.emitter.Emit(EventCredentialSignInEnded, end)
}
