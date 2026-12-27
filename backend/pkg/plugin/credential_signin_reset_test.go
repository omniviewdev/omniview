package plugin

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The plugin issuerOne issues the recipe's lease for a candidate and signs its connections in, and the candidate is a connection of it.
const (
	recipeConnection = "ttl60s"
	otherConnection  = "other"
)

// waitingRecipe is a host whose recipe of the consumer waits for a sign-in that the plugin that issues it can run. The issuer answers
// the recipe with a lease from the moment that signed says, and answers a sign-in with what answer does.
func waitingRecipe(t *testing.T, answer func(ctx context.Context) (credential.IssueResult, error)) (*issuedFixture, credentialhost.CredentialID, *atomic.Bool) {
	t.Helper()
	f := newIssuedFixture(t)
	issuer := f.issuerProcess("k8s", credential.TypeBearer)
	issuer.declarations.Issuers = append(issuer.declarations.Issuers, signsIn())
	f.bindProcess(issuerOne, issuer)
	signed := new(atomic.Bool)
	f.client.issue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		if request.IssuerID == signsIn().ID {
			return answer(t.Context())
		}
		if !signed.Load() {
			return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}
		}
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	id := f.create(goodRecipe())
	_, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired)
	return f, id, signed
}

// recipeAsks is how often the issuer was asked for the recipe's lease, sign-ins left out.
func recipeAsks(f *issuedFixture) int {
	asks := 0
	for _, request := range f.client.asked() {
		if request.IssuerID != signsIn().ID {
			asks++
		}
	}
	return asks
}

func signedInLease() (credential.IssueResult, error) {
	return credential.Issued(credential.AWSCredentials([]byte("ASIAEXAMPLE"), []byte("role-secret"), []byte("role-session")), credential.Static()), nil
}

func TestASignInThatSignsInStartsTheRecipesThatWaitedForIt(t *testing.T) {
	var signed *atomic.Bool
	f, id, signed := waitingRecipe(t, func(context.Context) (credential.IssueResult, error) {
		signed.Store(true)
		return signedInLease()
	})
	surface := newSurface()

	_, err := f.issued.StartSignIn(t.Context(), issuerOne, recipeConnection, surface)
	require.NoError(t, err)
	require.Equal(t, SignInSignedIn, (<-surface.over).end.Outcome)

	lease, err := f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.NoError(t, err, "what the windows are told to start again finds the recipe no longer waiting")
	f.issued.Cache().Release(lease)
	require.Equal(t, 2, recipeAsks(f))
}

// endingSurface runs atEnd as the windows are told how a sign-in ended, before they are.
type endingSurface struct {
	*signInSurfaceFake
	atEnd func()
}

func (s endingSurface) ended(end SignInEnded, err error) {
	s.atEnd()
	s.signInSurfaceFake.ended(end, err)
}

// A window that is told a sign-in ended starts the connection again at once, so what waited is reset before it is told.
func TestWhatWaitedForASignInIsResetBeforeTheWindowsAreTold(t *testing.T) {
	var signed *atomic.Bool
	f, id, signed := waitingRecipe(t, func(context.Context) (credential.IssueResult, error) {
		signed.Store(true)
		return signedInLease()
	})
	var parked credentialhost.ParkReason
	surface := endingSurface{signInSurfaceFake: newSurface(), atEnd: func() { parked = f.issued.Cache().State(issuedConsumer, id).Parked }}

	_, err := f.issued.StartSignIn(t.Context(), issuerOne, recipeConnection, surface)
	require.NoError(t, err)
	<-surface.over

	require.Equal(t, credentialhost.ParkNone, parked)
}

func TestASignInThatDoesNotSignTheConnectionInResetsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		connection string
		answer     func(ctx context.Context) (credential.IssueResult, error)
		cancel     bool
		outcome    SignInOutcome
	}{
		"it is not approved": {recipeConnection, func(context.Context) (credential.IssueResult, error) {
			return nil, credential.ErrInteractionRequired
		}, false, SignInNotApproved},
		"its issuer fails": {recipeConnection, func(context.Context) (credential.IssueResult, error) {
			return nil, status.Error(codes.Internal, "")
		}, false, SignInFailed},
		"it is cancelled": {recipeConnection, func(context.Context) (credential.IssueResult, error) {
			return nil, context.Canceled
		}, true, SignInCancelled},
		"it is of another connection": {otherConnection, func(context.Context) (credential.IssueResult, error) {
			return signedInLease()
		}, false, SignInSignedIn},
	} {
		t.Run(name, func(t *testing.T) {
			cancelled := make(chan struct{})
			f, id, signed := waitingRecipe(t, func(ctx context.Context) (credential.IssueResult, error) {
				if tc.cancel {
					<-cancelled
				}
				return tc.answer(ctx)
			})
			signed.Store(true) // A recipe that was reset would be served, so that only a reset serves it.
			surface := newSurface()

			started, err := f.issued.StartSignIn(t.Context(), issuerOne, tc.connection, surface)
			require.NoError(t, err)
			if tc.cancel {
				require.True(t, f.issued.CancelSignIn(started))
				close(cancelled)
			}
			require.Equal(t, tc.outcome, (<-surface.over).end.Outcome)

			_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
			require.ErrorIs(t, err, credentialhost.ErrSignInRequired)
			require.Equal(t, 1, recipeAsks(f))
		})
	}
}

// A recipe that is deleted while its plugin's sign-in waits for the person is not made again when the person approves it.
func TestASignInDoesNotStartARecipeThatWasDeletedWhileItWaited(t *testing.T) {
	approve := make(chan struct{})
	f, id, signed := waitingRecipe(t, func(context.Context) (credential.IssueResult, error) {
		<-approve
		return signedInLease()
	})
	surface := newSurface()
	_, err := f.issued.StartSignIn(t.Context(), issuerOne, recipeConnection, surface)
	require.NoError(t, err)

	require.NoError(t, f.issued.Delete(t.Context(), id))
	signed.Store(true)
	close(approve)
	require.Equal(t, SignInSignedIn, (<-surface.over).end.Outcome)

	_, err = f.issued.Cache().Lease(t.Context(), who(issuedConsumer), id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	require.Equal(t, 1, recipeAsks(f))
	require.NotErrorIs(t, err, credentialhost.ErrSignInRequired)
}
