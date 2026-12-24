package main

import (
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/credentialtest"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
	"github.com/omniviewdev/plugin-sdk/pkg/utils/timeutil"
)

// The vault is tested behind the SDK's own transports, as the plugin that it is: the declarations that the host admits, the checks that the SDK
// makes of each lease, and the classes that a failure reaches the host as. The host that is scripted offers only what the Omniview host offers
// (the material, the callbacks, the slots, the issuers, the parameters of an issuer, the AWS type, the inputs of a revocation, the revocation handle and the presentation of declarations), so
// that nothing here needs an extension that the host does not negotiate.

func mountVault(t *testing.T) (*credentialtest.Harness, *timeutil.FakeClock) {
	t.Helper()
	h, moving, _ := mountVaultOn(t, true)
	return h, moving
}

// mountVaultOn mounts the vault behind a host that negotiates the revocation handle (credential.revocation-handle.v1) when handle is set, as the Omniview
// host does, and behind one that does not when it is not, as every host did before it, and returns the vault as well.
func mountVaultOn(t *testing.T, handle bool) (*credentialtest.Harness, *timeutil.FakeClock, *vault) {
	t.Helper()
	moving := timeutil.NewFakeClock()
	v := newVault(moving.Now, rand.Reader, func(string, ...any) {})
	v.origin = "https://127.0.0.1:18200"
	options := []credentialtest.Option{credentialtest.WithClock(moving), credentialtest.WithoutFeatures(protocol.FeatureTarget, protocol.FeatureAudience)}
	if handle {
		options = append(options, credentialtest.WithFeatures(protocol.FeatureRevocationHandle))
	}
	h := credentialtest.Mount(t, pluginID, credential.PluginOpts{Types: types(), Issuers: []credential.Issuer{v.issuer(), v.typedIssuer(), v.explicitIssuer()}, Slots: slots()}, options...)
	return h, moving, v
}

// The explicit issuer states the ID of its token as the revocation handle of the lease, and is revoked by it on a host that negotiated the handle,
// which gives it nothing else to revoke by. On a host that did not, which is how every host named a lease before credential.revocation-handle.v1, the SDK
// drops the handle and the host gives it the state, which is the ID too. Either way the vault ends the token, once, by its ID.
func TestTheExplicitIssuerIsRevokedByItsHandleOnAHostThatNegotiatedItAndByItsStateOnOneThatDidNot(t *testing.T) {
	for name, negotiated := range map[string]bool{"a host that negotiated the handle": true, "a host that did not": false} {
		t.Run(name, func(t *testing.T) {
			h, _, v := mountVaultOn(t, negotiated)
			if _, err := h.Discover(t.Context(), explicitIssuerID); err != nil {
				t.Fatal(err)
			}
			result, err := h.Issue(t.Context(), explicitIssuerID, "fixed", credentialtest.Attempt{MaxTTL: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			handle := h.RevocationHandle(result)
			if negotiated != (len(handle) != 0) || h.Unrevocable(result) {
				t.Fatalf("the lease has its handle on a host that negotiated it, and on none that did not: %q, unrevocable %t", handle, h.Unrevocable(result))
			}

			observed, err := h.Revoke(t.Context(), result)

			if err != nil || observed.Outcome != credential.ObservationRevoked {
				t.Fatalf("a revocation of the lease: %+v %v", observed, err)
			}
			revoked := v.listRevoked()
			if len(revoked) != 1 || revoked[0].Candidate != "fixed" || (negotiated && revoked[0].ID != string(handle)) {
				t.Fatalf("the vault ended the token that the lease is of, once: %+v (handle %q)", revoked, handle)
			}
		})
	}
}

// The plugin describes itself with its words to a host that negotiated the presentation of declarations, as the Omniview host does since SDK
// v0.35.0, so that the Credentials page can be tried with them, and without them to a host that did not: the SDK omits them, and the plugin
// loads on a host that predates them exactly as it did.
func TestThePluginDescribesItselfWithItsWordsToAHostThatReadsThemAndWithoutThemToOneThatDoesNot(t *testing.T) {
	h, _ := mountVault(t)

	inventory := h.Declarations()

	if len(inventory.Types) != 1 || inventory.Types[0].ID != loginTypeID || inventory.Types[0].Extends != credential.TypeBearer {
		t.Fatalf("the plugin declares one type, of a bearer token: %+v", inventory.Types)
	}
	login := inventory.Types[0]
	if login.Title != "Fake Vault login" || len(login.Groups) != 2 || len(login.Fields) != 4 {
		t.Fatalf("the type has its title, its groups and its fields: %+v", login)
	}
	byName := map[string]credential.Field{}
	for _, field := range login.Fields {
		byName[field.Name] = field
	}
	if byName["address"].Label != "Server address" || byName["engine"].Default != "kv" || len(byName["engine"].Choices) != 3 {
		t.Fatalf("a field has its label, default and choices: %+v", login.Fields)
	}
	if token := byName["token"]; !token.Secret || token.Default != "" || len(token.Choices) != 0 || token.Placeholder == "" {
		t.Fatalf("the token is secret, has an example and no default or choices: %+v", token)
	}
	if inventory.Slots[0].Title != "Cloud access" || inventory.Issuers[1].Parameters[0].Default != "view" || inventory.Issuers[0].Title == "" {
		t.Fatalf("the slot, the issuers and the parameters have their words too: %+v", inventory)
	}
	// The host offers a person only the types that a plugin that runs takes, so the plugin's own type has a slot that takes it.
	if len(inventory.Slots) != 2 || inventory.Slots[1].Name != loginSlot || len(inventory.Slots[1].Accepts) != 1 || inventory.Slots[1].Accepts[0] != loginTypeID {
		t.Fatalf("a slot takes the login type, which a person could not enter otherwise: %+v", inventory.Slots)
	}

	moving := timeutil.NewFakeClock()
	v := newVault(moving.Now, rand.Reader, func(string, ...any) {})
	old := credentialtest.Mount(t, pluginID, credential.PluginOpts{Types: types(), Issuers: []credential.Issuer{v.issuer(), v.typedIssuer(), v.explicitIssuer()}, Slots: slots()},
		credentialtest.WithClock(moving),
		credentialtest.WithoutFeatures(protocol.FeatureTarget, protocol.FeatureAudience, protocol.FeaturePresentation))
	bare := old.Declarations()
	if bare.Types[0].Title != "" || len(bare.Types[0].Groups) != 0 || bare.Types[0].Fields[0].Label != "" || bare.Slots[0].Title != "" ||
		bare.Issuers[0].Title != "" || bare.Issuers[1].Parameters[0].Label != "" {
		t.Fatalf("a host that did not negotiate the presentation is shown none of it: %+v", bare)
	}
	if len(bare.Types[0].Fields) != 4 || bare.Types[0].Fields[0].Name != "address" || !bare.Types[0].Fields[3].Secret {
		t.Fatalf("and is still shown the plugin: %+v", bare.Types[0])
	}
}

// hostClass is the class that the host makes of a failure of an issuer: the cache's words for it, from the reason or the class that the SDK reduced
// it to and never from text (backend/pkg/plugin/credential_issued.go, issuerFailure).
func hostClass(err error) string {
	code := status.Code(err)
	switch {
	case errors.Is(err, credential.ErrInteractionRequired):
		return "needs a person"
	case errors.Is(err, credential.ErrAccessRequired):
		return "access required"
	case errors.Is(err, credential.ErrCredentialRequired), code == codes.NotFound, code == codes.Unimplemented:
		return "not configured"
	case code == codes.DataLoss, code == codes.InvalidArgument:
		return "refused for good"
	}
	return "unavailable"
}

func TestEveryFailureReachesTheHostAsTheClassOfItsCandidate(t *testing.T) {
	h, _ := mountVault(t)
	if _, err := h.Discover(t.Context(), issuerID); err != nil {
		t.Fatal(err)
	}
	for candidate, want := range map[string]string{
		"fail-unavailable": "unavailable", "fail-access-required": "access required", "fail-not-configured": "not configured",
		"fail-sign-in-required": "needs a person", "fail-refused": "refused for good", "sign-in-once": "needs a person",
	} {
		_, err := h.Issue(t.Context(), issuerID, candidate, credentialtest.Attempt{MaxTTL: time.Hour})
		if err == nil || hostClass(err) != want {
			t.Errorf("%s reached the host as %q (%v), want %q", candidate, hostClass(err), err, want)
		}
	}
}

// A token is within the cap that the host gives, which the SDK checks of each lease and refuses a lease that exceeds, and a cap that leaves no life
// is refused and not shortened.
func TestTheSDKAdmitsALeaseWithinTheCapOfTheRequest(t *testing.T) {
	h, _ := mountVault(t)
	if _, err := h.Discover(t.Context(), issuerID); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []time.Duration{2 * time.Second, 30 * time.Second, tokenLife, time.Hour} {
		for _, candidate := range []string{"renewable", "fixed"} {
			result, err := h.Issue(t.Context(), issuerID, candidate, credentialtest.Attempt{MaxTTL: limit})
			if err != nil || result.Status != credential.StatusActive {
				t.Fatalf("%s under a cap of %v: %v %v", candidate, limit, result.Status, err)
			}
		}
	}
	if _, err := h.Issue(t.Context(), issuerID, "renewable", credentialtest.Attempt{MaxTTL: capSlack}); hostClass(err) != "refused for good" {
		t.Fatalf("a cap that leaves no life: %v", err)
	}
}

func TestTheSDKRenewsARenewableLeaseAndRefusesToRenewAFixedOne(t *testing.T) {
	h, _ := mountVault(t)
	if _, err := h.Discover(t.Context(), issuerID); err != nil {
		t.Fatal(err)
	}
	renewable, err := h.Issue(t.Context(), issuerID, "renewable", credentialtest.Attempt{MaxTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	h.Advance(80 * time.Second)
	renewed, err := h.Renew(t.Context(), renewable, credentialtest.Attempt{MaxTTL: time.Hour})
	if err != nil || renewed.Status != credential.StatusActive || renewed.Revision <= renewable.Revision {
		t.Fatalf("a renewal: %+v %v", renewed, err)
	}
	fixed, err := h.Issue(t.Context(), issuerID, "fixed", credentialtest.Attempt{MaxTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.Renew(t.Context(), fixed, credentialtest.Attempt{MaxTTL: time.Hour}); err == nil {
		t.Fatal("a lease that cannot be renewed was renewed")
	}
}

// The typed issuer takes its values through the SDK, which checks them against its declaration as the host does: the role is required and no
// other name is taken. The role that the vault refuses reaches the host as one that is refused for good, and the issuer that takes no
// parameter takes none.
func TestTheTypedIssuerTakesItsValuesThroughTheSDKAndTheRoleThatTheVaultRefusesReachesTheHostAsRefusedForGood(t *testing.T) {
	h, _ := mountVault(t)
	if _, err := h.Discover(t.Context(), typedIssuerID); err != nil {
		t.Fatal(err)
	}
	good := credentialtest.Attempt{MaxTTL: time.Hour, Parameters: map[string]string{"role": "view", "namespace": "team-a"}}
	if result, err := h.Issue(t.Context(), typedIssuerID, "renewable", good); err != nil || result.Status != credential.StatusActive {
		t.Fatalf("a token for a role and a namespace: %v %v", result.Status, err)
	}
	if _, err := h.Issue(t.Context(), typedIssuerID, "renewable", credentialtest.Attempt{MaxTTL: time.Hour, Parameters: map[string]string{"role": "view"}}); err != nil {
		t.Fatalf("the namespace is not required: %v", err)
	}
	for name, parameters := range map[string]map[string]string{
		"no role":              nil,
		"a namespace only":     {"namespace": "team-a"},
		"a name not declared":  {"role": "view", "mount": "kv"},
		"a value with a break": {"role": "vi\new"},
	} {
		if _, err := h.Issue(t.Context(), typedIssuerID, "renewable", credentialtest.Attempt{MaxTTL: time.Hour, Parameters: parameters}); hostClass(err) != "refused for good" {
			t.Errorf("%s reached the host as %q (%v)", name, hostClass(err), err)
		}
	}
	if _, err := h.Issue(t.Context(), typedIssuerID, "renewable", credentialtest.Attempt{MaxTTL: time.Hour, Parameters: map[string]string{"role": refusedRole}}); hostClass(err) != "refused for good" {
		t.Errorf("the role that the vault refuses reached the host as %q (%v)", hostClass(err), err)
	}
	if _, err := h.Discover(t.Context(), issuerID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Issue(t.Context(), issuerID, "renewable", credentialtest.Attempt{MaxTTL: time.Hour, Parameters: map[string]string{"role": "view"}}); hostClass(err) != "refused for good" {
		t.Errorf("the issuer that takes no parameter took one: %v", err)
	}
}
