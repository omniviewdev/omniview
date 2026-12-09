package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// A start that fails for want of a credential that the host cannot serve (credential_unusable.go), with two real processes, the real
// controller and a real store: the consumer takes its credential when it starts and fails the start as unauthorized, as the Kubernetes
// plugin does, and the host tells the start in a class of its own, which sends the person to the credential, where a sign-in to the
// connection would not help.
func TestAStartThatFailsForWantOfACredentialThatCannotBeServedIsToldAsSuchAndNotAsASignIn(t *testing.T) {
	target := filepath.Join(t.TempDir(), "target")
	require.NoError(t, os.WriteFile(target, []byte("https://one.example.test:6443"), 0o600))
	t.Setenv(credentialChildTargetEnv, target)
	cases := map[string]func(ic *issuedChain) credentialhost.CredentialID{
		"an issuer that refused for good":           func(ic *issuedChain) credentialhost.CredentialID { return ic.recipe("overlong") },
		"an issuer that needs a person":             func(ic *issuedChain) credentialhost.CredentialID { return ic.recipe("fail-signin") },
		"an issuer that needs access to be granted": func(ic *issuedChain) credentialhost.CredentialID { return ic.recipe("fail-access") },
		"an input that the service rejected": func(ic *issuedChain) credentialhost.CredentialID {
			return ic.chainedRecipe(ic.session(credentialIssuerRejectedSession + "token"))
		},
		"an input that was deleted": func(ic *issuedChain) credentialhost.CredentialID {
			session := ic.session("good-session")
			id := ic.chainedRecipe(session)
			require.NoError(t, ic.pm.StoredCredentials().Delete(t.Context(), credentialIssuerPluginID, session))
			return id
		},
	}
	for name, recipe := range cases {
		t.Run(name, func(t *testing.T) {
			ic := newIssuedChain(t)
			ic.set("conn-1", recipe(ic))

			requireCode(t, "CREDENTIAL_UNUSABLE", ic.start("conn-1"))

			require.False(t, ic.pm.TakeUnusableCredential(credentialPluginID, "conn-1"), "what was noted was told once")
		})
	}

	t.Run("a connection that is bound to nothing", func(t *testing.T) {
		// The plugin's own source says that a credential is required, which is the plugin's own sign-in: nothing of the host's was noted.
		ic := newIssuedChain(t)

		requireCode(t, "UNAUTHORIZED", ic.start("conn-1"))
	})
}

func TestOnlyAFailureOfALeaseSourceThatNoStartEndsIsACredentialThatCannotBeServed(t *testing.T) {
	for err, want := range map[error]bool{
		credentialhost.ErrSignInRequired: true,
		credentialhost.ErrAccessRequired: true,
		credentialhost.ErrNotConfigured:  true,
		credentialhost.ErrPermanent:      true,
		credentialhost.ErrUnavailable:    false,
		credentialhost.ErrTargetMismatch: false,
		credentialhost.ErrClosed:         false,
		context.Canceled:                 false,
	} {
		require.Equal(t, want, unusableLeaseFailure(err), err.Error())
	}
}

// A watch that the lease source refuses is noted as a use is: a plugin that watches its credential when it starts fails the start as
// unauthorized, and the host tells it as a credential that cannot be served. What was noted for a start is forgotten when the next begins.
func TestAWatchThatTheLeaseSourceRefusesIsNotedAndWhatWasNotedIsForgottenAtTheNextAttach(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	who := f.use(connection, nil)
	router, isRouter := b.source.(*credentialRouter)
	require.True(t, isRouter, "the bind's lease source is the router")

	require.NoError(t, f.pm.StoredCredentials().Delete(t.Context(), bindingPluginA, id))
	_, _, err := router.Subscribe(t.Context(), who, id, func(credential.Replacement) {})
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	require.True(t, f.pm.TakeUnusableCredential(bindingPluginA, connection), "the refused watch was noted")
	require.False(t, f.pm.TakeUnusableCredential(bindingPluginA, connection), "and said once")

	b.noteUnusable(who)
	require.NoError(t, f.pm.AttachCredentialSources(t.Context(), bindingPluginA, connection, 0), "the next attach begins a start")
	require.False(t, f.pm.TakeUnusableCredential(bindingPluginA, connection), "what was noted before it is not what it meets")
}
