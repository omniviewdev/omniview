package plugin

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// SignInConnection begins the sign-in of the connection of the plugin, as `aws sso login` does for an AWS SSO profile: through the
// plugin's issuer that signs in its connections (credential_signin.go). It answers with the sign-in's id once the sign-in began: a person
// takes minutes to approve it, and a call is not held open for them (in the browser, the host's server cuts the answer of a call after
// 30 seconds). The host opens the issuer's sign-in page in the system's browser with its opener, tells the windows the code that the
// page shows (EventCredentialSignInPrompted), for the window's sign-in dialog, and then how the sign-in ended (EventCredentialSignInEnded):
// signed in, after which the window that asked for it starts the connection again, cancelled (CancelSignIn), or failed with the host's code
// and words, CREDENTIAL_SIGN_IN_NOT_APPROVED for a sign-in that the person denied or did not approve in time and the issuer's codes for a
// failure of the issuer. A connection that has no sign-in that the host can run is refused as CREDENTIAL_SIGN_IN_UNAVAILABLE, and one
// whose sign-in is under way as CREDENTIAL_SIGN_IN_BUSY, before anything is presented.
func (s *CredentialService) SignInConnection(ctx context.Context, pluginID, connectionID string) (string, error) {
	issued, err := s.issued()
	if err != nil {
		return "", err
	}
	id, err := issued.StartSignIn(ctx, pluginID, connectionID, signInWindows{service: s})
	return id, frontendError(err)
}

// CancelSignIn ends the sign-in that the windows were told under the id (SignInPrompt.ID), and says whether one was under way. The
// windows are told that it ended as cancelled.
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

func (w signInWindows) ended(end SignInEnded, err error) {
	// Before the windows are told, so that what they read next is not what was read before.
	if err == nil {
		w.service.connectionSignedIn(context.Background(), end.PluginID, end.ConnectionID)
	}
	var app *apperror.AppError
	if errors.As(frontendError(err), &app) {
		end.Code, end.Detail = app.Code, app.Detail
	}
	w.service.emitter.Emit(EventCredentialSignInEnded, end)
}
