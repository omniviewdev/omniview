package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The vault: the tokens that it has issued, which it renews and which it can verify, and the candidates that decide what each is like.
// A token is 32 random bytes and an ID is 8 others, so that nothing of the ID is derived from the token. The vault keeps the token itself in
// memory only: a renewal hands the same token back with a later expiry, as a secrets vault extends a token in place, and the verification
// finds it by its digest. Neither the token nor its digest is ever logged, answered or put in an error.

const (
	// issuerID is the one issuer of the plugin, as the token backend of a secrets vault is.
	issuerID = "token"
	// tokenLife is how long a token lives when the host gives no shorter cap: short, so that a renewal can be watched in minutes. A
	// recipe's cap, which the host keeps within 2 seconds and 24 hours, makes it shorter.
	tokenLife = 2 * time.Minute
	// capSlack is how far short of the host's cap a token's life is kept. The SDK counts the cap from the moment it received the request,
	// and the vault makes the token a little after.
	capSlack = 250 * time.Millisecond
	// retention is how long a token that has expired is still known, so that the endpoint says that it expired and not that it was never issued.
	retention = time.Hour
	// presentedKept is how many presentations of a token the endpoint remembers.
	presentedKept = 128
	// pathKept is how many bytes of the path of a presentation are kept.
	pathKept = 128

	tokenPrefix = "fv."
	tokenBytes  = 32
	idPrefix    = "tok-"
	idBytes     = 8
)

// failure is how a candidate fails when it is made to, in the five ways that the host tells apart (credential_issued.go, issuerFailure):
// the first three are tried again after a wait, and the last two park the credential until a person resets it.
type failure uint8

const (
	failsNever          failure = iota
	failsUnavailable            // the vault failed or did not answer
	failsAccessRequired         // a grant or an approval is needed, which a person gives elsewhere
	failsNotConfigured          // the vault no longer has what it was asked for
	failsSignIn                 // a person has to sign in
	failsRefused                // what was asked is refused for good
)

// errUnavailable is the failure that has no class: the SDK reduces it to the one that says that the vault failed.
var errUnavailable = errors.New("fakevault: unavailable on demand")

// err is the error that makes the host see the failure of its class. The text of each is the SDK's fixed one or none, and holds nothing.
func (f failure) err() error {
	switch f {
	case failsNever:
		return nil
	case failsAccessRequired:
		return &credential.FailureError{Kind: credential.ErrAccessRequired, Slot: "", SuggestedIssuer: nil}
	case failsNotConfigured:
		return status.Error(codes.NotFound, "")
	case failsSignIn:
		return &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}
	case failsRefused:
		return credential.ErrInvalidParameters
	case failsUnavailable:
		return errUnavailable
	}
	return errUnavailable
}

// profile is a candidate: what the tokens that are asked for under its key are like, or how asking fails. The candidate is the one static
// parameter that the host passes with a request, so that it is how a person picks the renewable flag and the failure of a recipe; its
// lifetime is the host's cap (the longest lease of the recipe) when that is shorter than tokenLife.
type profile struct {
	key       string
	label     string
	renewable bool
	fails     failure
	// once makes it fail the first time that it is asked, and make tokens every time after: a person who dealt with what parked the
	// credential, and a host that asks again after a reset, are given a token.
	once bool
}

func profiles() []profile {
	return []profile{
		{key: "renewable", label: "Token of 2 minutes, renewable: a renewal extends the same token", renewable: true, fails: failsNever, once: false},
		{key: "fixed", label: "Token of 2 minutes, not renewable: a new token replaces it", renewable: false, fails: failsNever, once: false},
		{key: "fail-unavailable", label: "No token: the vault is unavailable", renewable: false, fails: failsUnavailable, once: false},
		{key: "fail-access-required", label: "No token: access has to be granted elsewhere", renewable: false, fails: failsAccessRequired, once: false},
		{key: "fail-not-configured", label: "No token: the vault no longer has this candidate", renewable: false, fails: failsNotConfigured, once: false},
		{key: "fail-sign-in-required", label: "No token: a person has to sign in", renewable: false, fails: failsSignIn, once: false},
		{key: "fail-refused", label: "No token: what was asked is refused for good", renewable: false, fails: failsRefused, once: false},
		{key: "sign-in-once", label: "A person has to sign in the first time; after that, renewable tokens", renewable: true, fails: failsSignIn, once: true},
	}
}

func profileOf(key string) (profile, bool) {
	for _, p := range profiles() {
		if p.key == key {
			return p, true
		}
	}
	var none profile
	return none, false
}

// record is a token that the vault issued. Its token is the vault's own copy: what a lease is handed is a clone, because the SDK wipes what
// it is given once it has sent it.
type record struct {
	id        string
	candidate string
	token     []byte
	issued    time.Time
	expires   time.Time
	renewable bool
	renewals  int
}

type vault struct {
	now    func() time.Time
	random io.Reader
	// logf says what happened, with IDs, candidates and times and never a token.
	logf func(message string, keyValues ...any)
	// origin is where the verification endpoint listens, which each candidate names as the target that its tokens are for.
	origin string

	mu        sync.Mutex
	byDigest  map[[sha256.Size]byte]*record
	byID      map[string]*record
	asked     map[string]int
	presented []presentation
}

func newVault(now func() time.Time, random io.Reader, logf func(message string, keyValues ...any)) *vault {
	return &vault{
		now: now, random: random, logf: logf, origin: "",
		mu: sync.Mutex{}, byDigest: map[[sha256.Size]byte]*record{}, byID: map[string]*record{}, asked: map[string]int{}, presented: nil,
	}
}

// issuer is the vault as the SDK declares it: one issuer of bearer tokens whose leases end of themselves.
func (v *vault) issuer() credential.Issuer {
	return credential.Issuer{
		ID: issuerID, Produces: credential.TypeBearer, Requires: nil, Parameters: nil, Revocation: credential.TTLBound, Interaction: nil,
		Discover: v.discover, Issue: v.issue, Renew: v.renew, Revoke: nil, Observe: nil,
	}
}

func (v *vault) discover(ctx context.Context) ([]credential.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var claims []credential.Claim
	if target, err := credential.Origin(v.origin); err == nil {
		claims = []credential.Claim{target}
	}
	candidates := make([]credential.Candidate, 0, len(profiles()))
	for _, p := range profiles() {
		candidates = append(candidates, credential.Candidate{Key: p.key, Metadata: credential.Metadata{
			Type: credential.TypeBearer, IdentityLabel: p.label, Provenance: "fakevault, a test-only fixture", PrivilegeTier: nil,
			TargetClaims: claims,
		}})
	}
	return candidates, nil
}

func (v *vault) issue(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, offered := profileOf(in.CandidateKey)
	if !offered {
		return nil, status.Error(codes.NotFound, "")
	}
	if err := v.refuse(p); err != nil {
		v.logf("refused to issue", "candidate", p.key)
		return nil, err
	}
	life, ok := lifeWithin(in.MaxTTL)
	if !ok {
		return nil, credential.ErrInvalidParameters
	}
	token, id, err := v.mint()
	if err != nil {
		return nil, err
	}
	now := v.now()
	made := &record{id: id, candidate: p.key, token: token, issued: now, expires: now.Add(life), renewable: p.renewable, renewals: 0}
	v.keep(made)
	v.logf("issued", "id", made.id, "candidate", made.candidate, "expires", made.expires, "renewable", made.renewable)
	return made.lease(), nil
}

// renew extends the token that the lease is of, in place, as a secrets vault does: the same token, the same ID, a later expiry. The state that
// came back with the lease is the ID.
func (v *vault) renew(ctx context.Context, op credential.LeaseOperation) (credential.IssueResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := v.now()
	v.mu.Lock()
	defer v.mu.Unlock()
	held, ok := v.byID[string(op.IssuerPrivateState)]
	if !ok || !held.renewable || !held.expires.After(now) {
		return nil, errUnavailable // The host issues a new token when a renewal fails.
	}
	life, ok := lifeWithin(op.MaxTTL)
	if !ok {
		return nil, credential.ErrInvalidParameters
	}
	held.expires = now.Add(life)
	held.renewals++
	v.logf("renewed", "id", held.id, "candidate", held.candidate, "expires", held.expires, "renewals", held.renewals)
	return held.lease(), nil
}

// refuse is the failure that the candidate is made to have, or nil.
func (v *vault) refuse(p profile) error {
	if p.once {
		v.mu.Lock()
		v.asked[p.key]++
		first := v.asked[p.key] == 1
		v.mu.Unlock()
		if !first {
			return nil
		}
	}
	return p.fails.err()
}

// lifeWithin is how long a token lives when the host asks it to live no longer than limit, which is zero when it asks nothing. A cap that
// leaves no life after the slack is refused.
func lifeWithin(limit time.Duration) (time.Duration, bool) {
	life := tokenLife
	if limit > 0 {
		life = min(life, limit-capSlack)
	}
	return life, life > 0
}

// mint makes a token and the ID that names it, from random bytes that the one has nothing in common with the other.
func (v *vault) mint() ([]byte, string, error) {
	raw := make([]byte, tokenBytes+idBytes)
	defer clear(raw)
	if _, err := io.ReadFull(v.random, raw); err != nil {
		return nil, "", err
	}
	return []byte(tokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:tokenBytes])), idPrefix + hex.EncodeToString(raw[tokenBytes:]), nil
}

// keep makes the vault know the token, and forgets the ones that expired long ago.
func (v *vault) keep(r *record) {
	v.mu.Lock()
	defer v.mu.Unlock()
	cutoff := v.now().Add(-retention)
	for id, old := range v.byID {
		if old.expires.Before(cutoff) {
			delete(v.byDigest, sha256.Sum256(old.token))
			delete(v.byID, id)
			clear(old.token)
		}
	}
	v.byDigest[sha256.Sum256(r.token)] = r
	v.byID[r.id] = r
}

// lease is the token as the SDK takes it: a clone of the token, its expiry, and the ID as the state that a renewal comes back with.
func (r *record) lease() credential.IssueResult {
	lease := credential.Issued(credential.Bearer(bytes.Clone(r.token)), credential.Until(r.expires))
	lease.Renewable = r.renewable
	if r.renewable {
		lease.IssuerPrivateState = []byte(r.id)
	}
	return lease
}

// answer is what the endpoint says of a token that is presented to it, which is nothing of the token: whether the vault issued it, whether it
// has expired, and which token it was by its ID.
type answer struct {
	Issued    bool       `json:"issued"`
	Expired   bool       `json:"expired,omitempty"`
	ID        string     `json:"id,omitempty"`
	Candidate string     `json:"candidate,omitempty"`
	IssuedAt  *time.Time `json:"issuedAt,omitempty"`
	Expires   *time.Time `json:"expires,omitempty"`
	Renewable bool       `json:"renewable,omitempty"`
	Renewals  int        `json:"renewals,omitempty"`
}

// presentation is a token that was presented to the endpoint, by its ID, with no token in it.
type presentation struct {
	At      time.Time `json:"at"`
	Path    string    `json:"path"`
	Issued  bool      `json:"issued"`
	Expired bool      `json:"expired,omitempty"`
	ID      string    `json:"id,omitempty"`
}

// verify says whether the vault issued the token, and which one it was, and keeps that it was presented. The token is not kept.
func (v *vault) verify(token []byte, path string) answer {
	digest := sha256.Sum256(token)
	now := v.now()
	v.mu.Lock()
	defer v.mu.Unlock()
	var told answer
	if r, issued := v.byDigest[digest]; issued {
		issuedAt, expires := r.issued, r.expires
		told = answer{
			Issued: true, Expired: !expires.After(now), ID: r.id, Candidate: r.candidate, IssuedAt: &issuedAt, Expires: &expires,
			Renewable: r.renewable, Renewals: r.renewals,
		}
	}
	v.presented = append(v.presented, presentation{At: now, Path: path[:min(len(path), pathKept)], Issued: told.Issued, Expired: told.Expired, ID: told.ID})
	if len(v.presented) > presentedKept {
		v.presented = append([]presentation(nil), v.presented[len(v.presented)-presentedKept:]...)
	}
	v.logf("token presented", "id", told.ID, "issued", told.Issued, "expired", told.Expired)
	return told
}

// listPresented is the presentations that the endpoint remembers, oldest first.
func (v *vault) listPresented() []presentation {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]presentation{}, v.presented...)
}
