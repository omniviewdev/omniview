package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// clock is the time of a test: it moves when the test says so.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// logs is what the vault said, in one string for each thing that it said.
type logs struct {
	mu    sync.Mutex
	lines []string
}

func (l *logs) say(message string, keyValues ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, message+" "+fmt.Sprint(keyValues...))
}

func (l *logs) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func newTestVault() (*vault, *clock, *logs) {
	moving := &clock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	said := &logs{}
	return newVault(moving.Now, rand.Reader, said.say), moving, said
}

// issued makes a token of the candidate under the cap, and returns its lease and the token that it holds.
func issued(t *testing.T, v *vault, candidate string, limit time.Duration) (credential.IssuedLease, string) {
	t.Helper()
	result, err := v.issue(context.Background(), credential.IssueRequest{IssuerID: issuerID, CandidateKey: candidate, MaxTTL: limit})
	if err != nil {
		t.Fatalf("issue %s: %v", candidate, err)
	}
	lease, ok := result.(credential.IssuedLease)
	if !ok {
		t.Fatalf("issue %s: a %T, not a lease", candidate, result)
	}
	return lease, string(lease.Material["token"])
}

func TestEveryCandidateIsABearerTokenWithItsOwnKey(t *testing.T) {
	v, _, _ := newTestVault()
	v.origin = "https://127.0.0.1:18200"
	candidates, err := v.discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, candidate := range candidates {
		if keys[candidate.Key] || candidate.Metadata.Type != credential.TypeBearer {
			t.Fatalf("candidate %+v", candidate)
		}
		keys[candidate.Key] = true
		for _, text := range []string{candidate.Key, candidate.Metadata.IdentityLabel, candidate.Metadata.Provenance} {
			if text == "" || len(text) > 128 || strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
				t.Fatalf("%q is not printable text of a bounded size", text)
			}
		}
		if claims := candidate.Metadata.TargetClaims; len(claims) != 1 || claims[0].Kind != credential.ClaimOrigin || claims[0].Value != v.origin {
			t.Fatalf("a candidate names the endpoint as its target: %+v", claims)
		}
	}
	for _, p := range profiles() {
		if !keys[p.key] {
			t.Fatalf("the candidate %s is not offered", p.key)
		}
	}
}

// A token is random, its ID has nothing of it, and nothing that the vault says holds either, whatever it says: not in a log, an answer or an error.
func TestTokensAreRandomAndNothingThatTheVaultSaysHoldsOne(t *testing.T) {
	v, _, said := newTestVault()
	seen := map[string]bool{}
	var tokens []string
	for range 50 {
		lease, token := issued(t, v, "renewable", 0)
		if !strings.HasPrefix(token, tokenPrefix) || len(token) != len(tokenPrefix)+base64.RawURLEncoding.EncodedLen(tokenBytes) {
			t.Fatalf("the shape of a token: %d bytes", len(token))
		}
		id := string(lease.IssuerPrivateState)
		if seen[token] || seen[id] || !strings.HasPrefix(id, idPrefix) || len(id) != len(idPrefix)+2*idBytes {
			t.Fatalf("a token or an ID repeats, or an ID has not its shape: %q", id)
		}
		seen[token], seen[id] = true, true
		tokens = append(tokens, token)
	}
	// What the vault says, and the answers that it gives, holds none of the tokens, in any of the forms that one could be written as.
	spoken := said.text()
	for _, token := range tokens {
		told, _ := jsonOf(v.verify([]byte(token), "/x"))
		echoesNone(t, spoken, token)
		echoesNone(t, told, token)
	}
	for _, key := range []string{"fail-unavailable", "fail-access-required", "fail-not-configured", "fail-sign-in-required", "fail-refused"} {
		_, err := v.issue(context.Background(), credential.IssueRequest{IssuerID: issuerID, CandidateKey: key})
		if err == nil || strings.Contains(err.Error(), tokenPrefix) {
			t.Fatalf("%s: %v", key, err)
		}
	}
}

func TestALeaseNeverLivesLongerThanTheCapOfTheRequest(t *testing.T) {
	for _, tt := range []struct {
		limit time.Duration
		want  time.Duration
	}{
		{0, tokenLife},
		{time.Hour, tokenLife},
		{24 * time.Hour, tokenLife},
		{tokenLife, tokenLife - capSlack},
		{30 * time.Second, 30*time.Second - capSlack},
		{2 * time.Second, 2*time.Second - capSlack},
	} {
		v, moving, _ := newTestVault()
		lease, _ := issued(t, v, "renewable", tt.limit)
		at, finite := lease.Expiry.ExpiresAt()
		if !finite || at.Sub(moving.Now()) != tt.want || (tt.limit > 0 && at.Sub(moving.Now()) >= tt.limit) {
			t.Fatalf("a cap of %v made a token that lives %v, want %v", tt.limit, at.Sub(moving.Now()), tt.want)
		}
	}
	v, _, _ := newTestVault()
	_, err := v.issue(context.Background(), credential.IssueRequest{IssuerID: issuerID, CandidateKey: "renewable", MaxTTL: capSlack})
	if !errors.Is(err, credential.ErrInvalidParameters) {
		t.Fatalf("a cap that leaves no life is refused: %v", err)
	}
}

// A renewable token is extended in place, as a secrets vault does it: the same token, the same ID, a later expiry. What the SDK is handed is a
// copy, so that the SDK wiping it does not take the token from the vault.
func TestARenewalExtendsTheSameTokenInPlace(t *testing.T) {
	v, moving, _ := newTestVault()
	lease, token := issued(t, v, "renewable", 0)
	if !lease.Renewable || len(lease.IssuerPrivateState) == 0 {
		t.Fatalf("a renewable candidate makes a renewable lease that keeps its ID: %+v", lease)
	}
	id := string(lease.IssuerPrivateState)
	first, _ := lease.Expiry.ExpiresAt()
	clear(lease.Material["token"]) // What the SDK does once it has sent the lease.
	moving.advance(90 * time.Second)
	renewed, err := v.renew(context.Background(), credential.LeaseOperation{IssuerID: issuerID, IssuerPrivateState: []byte(id), MaxTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	again, ok := renewed.(credential.IssuedLease)
	if !ok || string(again.Material["token"]) != token || !again.Renewable || string(again.IssuerPrivateState) != id {
		t.Fatalf("a renewal makes the same token and keeps the ID: %+v", renewed)
	}
	if second, _ := again.Expiry.ExpiresAt(); !second.After(first) || second.Sub(moving.Now()) != tokenLife {
		t.Fatalf("a renewal extends the life of the token: %v then %v", first, second)
	}
	told := v.verify([]byte(token), "/")
	if !told.Issued || told.Expired || told.ID != id || told.Renewals != 1 || !told.Expires.Equal(moving.Now().Add(tokenLife)) {
		t.Fatalf("the endpoint tells the renewal: %+v", told)
	}
}

func TestATokenThatCannotBeRenewedIsNotRenewed(t *testing.T) {
	v, moving, _ := newTestVault()
	fixed, token := issued(t, v, "fixed", 0)
	if fixed.Renewable || len(fixed.IssuerPrivateState) != 0 {
		t.Fatalf("a fixed candidate makes a lease that cannot be renewed: %+v", fixed)
	}
	id := v.verify([]byte(token), "/").ID
	renew := func(state string) error {
		_, err := v.renew(context.Background(), credential.LeaseOperation{IssuerID: issuerID, IssuerPrivateState: []byte(state), MaxTTL: time.Hour})
		return err
	}
	if renew(id) == nil || renew("") == nil || renew("tok-0000000000000000") == nil {
		t.Fatal("a token that cannot be renewed, or one that the vault does not know, was renewed")
	}
	live, _ := issued(t, v, "renewable", 0)
	moving.advance(tokenLife + time.Second)
	if renew(string(live.IssuerPrivateState)) == nil {
		t.Fatal("a token that has expired was renewed")
	}
}

// The host tells five kinds of failure apart. The vault fails each as the kind says, with the error that the SDK carries to the host as that
// kind, and makes no token when it does.
func TestEachFailureIsOfItsClass(t *testing.T) {
	for _, tt := range []struct {
		candidate string
		is        func(error) bool
	}{
		{"fail-unavailable", func(err error) bool {
			return status.Code(err) == codes.Unknown && !errors.Is(err, credential.ErrAccessRequired) && !errors.Is(err, credential.ErrInteractionRequired) &&
				!errors.Is(err, credential.ErrInvalidParameters)
		}},
		{"fail-access-required", func(err error) bool { return errors.Is(err, credential.ErrAccessRequired) }},
		{"fail-not-configured", func(err error) bool { return status.Code(err) == codes.NotFound }},
		{"fail-sign-in-required", func(err error) bool { return errors.Is(err, credential.ErrInteractionRequired) }},
		{"fail-refused", func(err error) bool { return errors.Is(err, credential.ErrInvalidParameters) }},
	} {
		t.Run(tt.candidate, func(t *testing.T) {
			v, _, _ := newTestVault()
			for range 2 { // It fails every time that it is asked.
				_, err := v.issue(context.Background(), credential.IssueRequest{IssuerID: issuerID, CandidateKey: tt.candidate, MaxTTL: time.Hour})
				if err == nil || !tt.is(err) {
					t.Fatalf("%s failed as %v", tt.candidate, err)
				}
			}
			if len(v.byID) != 0 {
				t.Fatal("a failure made a token")
			}
		})
	}
}

func TestSignInOnceFailsTheFirstTimeAndMakesRenewableTokensAfter(t *testing.T) {
	v, _, _ := newTestVault()
	_, err := v.issue(context.Background(), credential.IssueRequest{IssuerID: issuerID, CandidateKey: "sign-in-once", MaxTTL: time.Hour})
	if !errors.Is(err, credential.ErrInteractionRequired) {
		t.Fatalf("the first time: %v", err)
	}
	for range 2 {
		if lease, _ := issued(t, v, "sign-in-once", time.Hour); !lease.Renewable {
			t.Fatal("after it, a token that can be renewed")
		}
	}
}

func TestACandidateThatIsNotOfferedIsNotFound(t *testing.T) {
	v, _, _ := newTestVault()
	_, err := v.issue(context.Background(), credential.IssueRequest{IssuerID: issuerID, CandidateKey: "no-such-candidate"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("%v", err)
	}
}

// A token that expired long ago is forgotten, and one that expired lately is still known as expired.
func TestAnExpiredTokenIsKnownForAWhileAndThenForgotten(t *testing.T) {
	v, moving, _ := newTestVault()
	_, token := issued(t, v, "fixed", 0)
	moving.advance(tokenLife + time.Minute)
	if told := v.verify([]byte(token), "/"); !told.Issued || !told.Expired {
		t.Fatalf("a token that expired lately: %+v", told)
	}
	moving.advance(retention)
	issued(t, v, "fixed", 0) // The vault forgets as it makes another.
	if told := v.verify([]byte(token), "/"); told.Issued || told.ID != "" {
		t.Fatalf("a token that expired long ago: %+v", told)
	}
}

func TestOnlyTheLastPresentationsAreKept(t *testing.T) {
	v, _, _ := newTestVault()
	for i := range presentedKept + 10 {
		v.verify([]byte("nothing"), fmt.Sprintf("/%d", i))
	}
	listed := v.listPresented()
	if len(listed) != presentedKept || listed[len(listed)-1].Path != fmt.Sprintf("/%d", presentedKept+9) || listed[0].Issued {
		t.Fatalf("%d kept, last %+v", len(listed), listed[len(listed)-1])
	}
	if long := v.verify([]byte("x"), "/"+strings.Repeat("a", 500)); long.Issued || len(v.listPresented()[presentedKept-1].Path) != 128 {
		t.Fatal("a path is kept in part")
	}
}

func jsonOf(told answer) (string, error) {
	encoded, err := json.Marshal(told)
	return string(encoded), err
}

// The values that the typed issuer was given are told with the token, by its ID, in the log and by the endpoint: they are settings, and the
// token is still told nowhere. A token of the other issuer carries none.
func TestTheValuesThatTheTypedIssuerWasGivenAreToldWithTheTokenByIDAndNeverTheToken(t *testing.T) {
	v, _, said := newTestVault()
	result, err := v.issueTyped(context.Background(), credential.IssueRequest{
		IssuerID: typedIssuerID, CandidateKey: "renewable", MaxTTL: time.Hour, Parameters: map[string]string{"role": "view", "namespace": "team-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, ok := result.(credential.IssuedLease)
	if !ok {
		t.Fatalf("a %T, not a lease", result)
	}
	token := string(lease.Material["token"])
	told := v.verify([]byte(token), "/api")
	if !told.Issued || told.Role != "view" || told.Namespace != "team-a" {
		t.Fatalf("the endpoint tells %+v", told)
	}
	if presented := v.listPresented(); len(presented) != 1 || presented[0].Role != "view" || presented[0].Namespace != "team-a" {
		t.Fatalf("the presentation tells %+v", presented)
	}
	if spoken := said.text(); !strings.Contains(spoken, "view") || !strings.Contains(spoken, "team-a") {
		t.Fatalf("the log does not tell the values: %s", spoken)
	}
	echoesNone(t, said.text(), token)
	_, otherToken := issued(t, v, "renewable", time.Hour)
	if other := v.verify([]byte(otherToken), "/api"); other.Role != "" || other.Namespace != "" {
		t.Fatalf("a token of the issuer that takes no parameter carries some: %+v", other)
	}
}

// The explicit issuer makes the same tokens, none renewable, and its lease carries the token's ID as the state that a revocation names it by.
// A revocation ends the token, once, and is told by ID and never by token; one of a token that the vault does not know is answered as revoked.
func TestTheExplicitIssuerRevokesTheTokenItMadeOnceAndSaysSoByIDOnly(t *testing.T) {
	v, moving, said := newTestVault()
	result, err := v.issueExplicit(context.Background(), credential.IssueRequest{IssuerID: explicitIssuerID, CandidateKey: "renewable", MaxTTL: 0})
	if err != nil {
		t.Fatal(err)
	}
	lease, ok := result.(credential.IssuedLease)
	if !ok || lease.Renewable || len(lease.IssuerPrivateState) == 0 {
		t.Fatalf("a lease that cannot be renewed and that names its token by its state: %+v", result)
	}
	token := string(lease.Material["token"])
	if told := v.verify([]byte(token), "/"); string(lease.IssuerPrivateState) != told.ID || !told.Issued || told.Revoked {
		t.Fatalf("the state of the lease is the ID of the token, which was not revoked: %+v", told)
	}

	moving.advance(time.Second)
	first, err := v.revoke(context.Background(), credential.LeaseOperation{IssuerID: explicitIssuerID, IssuerPrivateState: lease.IssuerPrivateState})
	if err != nil || first.Outcome != credential.ObservationRevoked || !first.ObservedAt.Equal(moving.Now()) {
		t.Fatalf("a revocation of a token that the vault made: %+v %v", first, err)
	}
	moving.advance(time.Second)
	again, err := v.revoke(context.Background(), credential.LeaseOperation{IssuerID: explicitIssuerID, IssuerPrivateState: lease.IssuerPrivateState})
	if err != nil || again.Outcome != credential.ObservationRevoked {
		t.Fatalf("a second revocation: %+v %v", again, err)
	}
	unknown, err := v.revoke(context.Background(), credential.LeaseOperation{IssuerID: explicitIssuerID, IssuerPrivateState: []byte("tok-forgotten")})
	if err != nil || unknown.Outcome != credential.ObservationRevoked {
		t.Fatalf("a revocation of a token that is not known: %+v %v", unknown, err)
	}

	revoked := v.listRevoked()
	if len(revoked) != 1 || revoked[0].ID != string(lease.IssuerPrivateState) || revoked[0].Candidate != "renewable" || !revoked[0].At.Equal(first.ObservedAt) {
		t.Fatalf("the vault revoked one token, once, at the first revocation: %+v", revoked)
	}
	if told := v.verify([]byte(token), "/"); !told.Issued || !told.Revoked || told.ID != revoked[0].ID {
		t.Fatalf("a token that was revoked is told as revoked: %+v", told)
	}
	rendered, _ := json.Marshal(revoked)
	if strings.Contains(string(rendered), token) || strings.Contains(said.text(), token) {
		t.Fatalf("nothing that the vault says holds the token")
	}
}

// A token of an issuer that does not revoke is not made revocable: its state is its ID only when it can be renewed.
func TestTheIssuersThatDoNotRevokeLeaveNoStateOnATokenThatCannotBeRenewed(t *testing.T) {
	v, _, _ := newTestVault()
	lease, _ := issued(t, v, "fixed", 0)
	if len(lease.IssuerPrivateState) != 0 || lease.Renewable {
		t.Fatalf("a token that cannot be renewed and is not revoked has no state: %+v", lease)
	}
}
