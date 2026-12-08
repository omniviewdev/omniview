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
// (the material, the callbacks, the slots, the issuers, the parameters of an issuer and the AWS type), so that nothing here needs an extension
// that the host does not negotiate.

func mountVault(t *testing.T) (*credentialtest.Harness, *timeutil.FakeClock) {
	t.Helper()
	moving := timeutil.NewFakeClock()
	v := newVault(moving.Now, rand.Reader, func(string, ...any) {})
	v.origin = "https://127.0.0.1:18200"
	h := credentialtest.Mount(t, pluginID, credential.PluginOpts{Types: nil, Issuers: []credential.Issuer{v.issuer(), v.typedIssuer()}, Slots: slots()},
		credentialtest.WithClock(moving),
		credentialtest.WithoutFeatures(protocol.FeatureTarget, protocol.FeatureAudience, protocol.FeatureLeaseInputs))
	return h, moving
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
