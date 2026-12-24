package credentialhost

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The audience that an issuer attests for a lease (Issued.Audience), which the host's pin of a binding compares the target of a use with
// (LeaseCache.AudienceOf).

func originClaims(values ...string) []credential.Claim {
	claims := make([]credential.Claim, len(values))
	for i, value := range values {
		claims[i] = credential.Claim{Kind: "origin", Value: value}
	}
	return claims
}

// attesting is the step of a backend whose lease attests the audience.
func attesting(audience ...string) issuerStep {
	return issuerStep{shape: func(issued *Issued) { issued.Audience = originClaims(audience...) }}
}

func TestTheAudienceOfALeaseIsWhatTheIssuerAttestedForItAndACopyOfIt(t *testing.T) {
	r := newCacheRig(t)
	r.issuer.script(attesting("https://a.example.test:443"))
	lease := r.lease()

	got, known := r.cache.AudienceOf(r.who.Plugin, r.id, lease.Revision)

	require.True(t, known)
	require.Equal(t, originClaims("https://a.example.test:443"), got)
	got[0].Value = "https://changed.example.test:443"
	again, known := r.cache.AudienceOf(r.who.Plugin, r.id, 0)
	require.True(t, known)
	require.Equal(t, originClaims("https://a.example.test:443"), again, "what a caller was given is its own: changing it changes nothing that is held")
}

// An issuer that attested no audience is known to have attested none, which is not what the host knows of a recipe that nothing asked a
// lease of: for that it does not know, and it does not take the one for the other.
func TestALeaseThatAttestsNoAudienceHasAKnownNoneAndARecipeNothingAskedHasNoKnownAudience(t *testing.T) {
	r := newCacheRig(t)
	lease := r.lease()

	got, known := r.cache.AudienceOf(r.who.Plugin, r.id, lease.Revision)
	require.True(t, known)
	require.Empty(t, got)

	_, known = r.cache.AudienceOf(r.who.Plugin, "issue-nothing-asked", 0)
	require.False(t, known)
	_, known = r.cache.AudienceOf("another-plugin", r.id, 0)
	require.False(t, known, "and the recipe is the plugin's own")
}

func TestTheAudienceOfALeaseIsUnknownOnceTheLeaseEnds(t *testing.T) {
	r := newCacheRig(t)
	r.issuer.script(attesting("https://a.example.test:443"))
	lease := r.lease()

	r.clock.skip(r.issuer.ttl)

	_, known := r.cache.AudienceOf(r.who.Plugin, r.id, lease.Revision)
	require.False(t, known, "a lease that ended has no audience to tell")
}

// A lease that was handed out and is rejected, or replaced, before its audience is read has no audience that can be told: it is
// unknown, and it is never the audience of the lease that replaced it, for which a target that it was not issued for could be within.
func TestTheAudienceOfALeaseThatWasRejectedOrReplacedBeforeItWasReadIsUnknownAndNeverThatOfItsReplacement(t *testing.T) {
	r := newCacheRig(t)
	r.issuer.script(attesting("https://a.example.test:443"), attesting("https://b.example.test:443"))
	first := r.lease()

	r.reject(first)

	_, known := r.cache.AudienceOf(r.who.Plugin, r.id, first.Revision)
	require.False(t, known, "the lease that was rejected is not served, and its audience is not told")

	second := r.lease()
	require.NotEqual(t, first.Revision, second.Revision, "the replacement is a lease of its own")
	_, known = r.cache.AudienceOf(r.who.Plugin, r.id, first.Revision)
	require.False(t, known, "the replacement does not make the old lease's audience known")
	got, known := r.cache.AudienceOf(r.who.Plugin, r.id, second.Revision)
	require.True(t, known)
	require.Equal(t, originClaims("https://b.example.test:443"), got)
	got, known = r.cache.AudienceOf(r.who.Plugin, r.id, 0)
	require.True(t, known, "and the audience of the lease that is served now is what a caller that names no lease reads")
	require.Equal(t, originClaims("https://b.example.test:443"), got)
}
