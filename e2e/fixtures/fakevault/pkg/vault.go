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
	// issuerID is the issuer of the plugin that takes no parameter, as the token backend of a secrets vault is.
	issuerID = "token"
	// typedIssuerID is the other issuer of the plugin: it makes the same tokens, and takes two typed parameters, as a secrets vault takes a
	// role and a namespace.
	typedIssuerID = "typed"
	// explicitIssuerID is the third issuer of the plugin: it makes the same tokens, none of which is renewed, and ends one when the host asks it
	// to (Revoke), as a secrets vault revokes a lease. The endpoint says of a token that was revoked that it was, and it no longer authenticates.
	explicitIssuerID = "explicit"
	// roleParameter is the parameter of the typed issuer that is required, and namespaceParameter the one that is not.
	roleParameter      = "role"
	namespaceParameter = "namespace"
	// refusedRole is the one role that the typed issuer refuses, for good, as an issuer refuses a role that it does not have.
	refusedRole = "forbidden"
	// awsSlot is the slot of the plugin that takes the AWS type, and loginSlot the one that takes its own login type (slots).
	awsSlot   = "aws"
	loginSlot = "login"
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
	// role and namespace are the values that the typed issuer was asked with, and are empty for a token of the other issuer.
	role      string
	namespace string
	token     []byte
	issued    time.Time
	expires   time.Time
	renewable bool
	renewals  int
	// revocable says that the issuer that made the token revokes it, and revoked when it did, or the zero time.
	revocable bool
	revoked   time.Time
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
	revoked   []revocation
}

func newVault(now func() time.Time, random io.Reader, logf func(message string, keyValues ...any)) *vault {
	return &vault{
		now: now, random: random, logf: logf, origin: "",
		mu: sync.Mutex{}, byDigest: map[[sha256.Size]byte]*record{}, byID: map[string]*record{}, asked: map[string]int{}, presented: nil, revoked: nil,
	}
}

// issuer is the vault as the SDK declares it: an issuer of bearer tokens whose leases end of themselves.
func (v *vault) issuer() credential.Issuer {
	return credential.Issuer{
		ID: issuerID, Produces: credential.TypeBearer, Requires: nil, Parameters: nil, Revocation: credential.TTLBound, Interaction: nil,
		Discover: v.discover, Issue: v.issue, Renew: v.renew, Revoke: nil, Observe: nil,
		Title: "Fake Vault token", Description: "A fake token that expires, and that can be renewed or not, by the candidate.",
		Category: credential.CategoryToken, Icon: "key-round",
	}
}

// explicitIssuer is the vault as an issuer that revokes: it makes the same tokens, none of which can be renewed, and ends the one that the host
// names when it is asked to, as a secrets vault revokes a lease by its ID, which is the revocation handle that came back with the lease. A token
// that was revoked no longer authenticates, and the endpoint lists it by ID (revokedPath).
func (v *vault) explicitIssuer() credential.Issuer {
	return credential.Issuer{
		ID: explicitIssuerID, Produces: credential.TypeBearer, Requires: nil, Parameters: nil, Revocation: credential.Explicit, Interaction: nil,
		Discover: v.discover, Issue: v.issueExplicit, Renew: nil, Revoke: v.revoke, Observe: nil,
		Title: "Fake Vault token, revoked", Description: "The same token, which the vault ends when it is asked to.",
		Category: credential.CategoryToken, Icon: "key-round",
	}
}

// typedIssuer is the other issuer of the vault: it makes the same tokens, for the same candidates, and takes a role, which it requires, and
// a namespace as typed parameters, which the host collects from the user and gives with every issue.
func (v *vault) typedIssuer() credential.Issuer {
	return credential.Issuer{
		ID: typedIssuerID, Produces: credential.TypeBearer, Requires: nil,
		Parameters: []credential.Field{
			{
				Name: roleParameter, Secret: false, Required: true, Format: "text", Multiline: false,
				Label: "Role", Help: "What the token may do. The vault refuses forbidden.", Placeholder: "view", Group: "", Default: "view", Order: 1,
				Choices: []credential.Choice{{Value: "view", Label: "View"}, {Value: "edit", Label: "Edit"}, {Value: refusedRole, Label: "Forbidden (refused)"}},
			},
			{
				Name: namespaceParameter, Secret: false, Required: false, Format: "text", Multiline: false,
				Label: "Namespace", Help: "Vault Enterprise only.", Placeholder: "team-a", Group: "", Default: "", Order: 0, Choices: nil,
			},
		},
		Revocation: credential.TTLBound, Interaction: nil, Discover: v.discover, Issue: v.issueTyped, Renew: v.renew, Revoke: nil, Observe: nil,
		Title: "Fake Vault token for a role", Description: "The same token, made for a role and a namespace.",
		Category: credential.CategoryToken, Icon: "key-round",
	}
}

// slots are the two slots of the plugin. The fixture has no connection to bind them to. The first takes the AWS credential type, so that a
// recipe of an issuer of AWS credentials, which no plugin takes yet, can be made for it in a development workspace. The second takes the
// plugin's own login type, because the host offers a person only the types that a plugin that runs takes: without a slot that takes it, the
// type could not be entered, and the words that it carries could not be seen on the Credentials page.
func slots() []credential.Slot {
	return []credential.Slot{
		{
			Name: awsSlot, Accepts: []string{credential.TypeAWSCredentials},
			Title: "Cloud access", Description: "Takes AWS credentials, which no other plugin takes yet.",
		},
		{
			Name: loginSlot, Accepts: []string{loginTypeID},
			Title: "Vault login", Description: "Takes the login of the fake vault, so that one can be entered.",
		},
	}
}

// loginTypeID is the one type that the plugin declares: the login of a secrets vault, which a person may enter by hand.
const loginTypeID = pluginID + ".login/v1"

// types is the one type of the plugin. It is here for its words more than for any use: it makes a bearer token of what a vault takes (the
// server and a token, with a namespace and a secrets engine) and carries every kind of presentation that a plugin may declare
// (credential.presentation.v1), so that the Credentials page can be tried with a type whose title, labels, help, groups, default and choices
// are a plugin's own, as the Vault plugin's will be. Nothing consumes a credential of the type: the plugin has no connection.
func types() []credential.Type {
	return []credential.Type{{
		ID: loginTypeID, Extends: credential.TypeBearer,
		Validate: func(context.Context, credential.Material) error { return nil }, Import: nil, Describe: nil,
		Title: "Fake Vault login", Description: "A token and the server that it is for, as a secrets vault takes them.",
		Category: credential.CategoryToken, Icon: "key-round",
		Groups: []credential.FieldGroup{{Name: "server", Title: "Server", Collapsed: false}, {Name: "signin", Title: "Sign in", Collapsed: false}},
		Fields: []credential.Field{
			{
				Name: "address", Secret: false, Required: true, Format: credential.FormatURL, Multiline: false,
				Label: "Server address", Help: "Where the vault listens.", Placeholder: "https://vault.example.com:8200", Group: "server", Default: "", Order: 1, Choices: nil,
			},
			{
				Name: "namespace", Secret: false, Required: false, Format: "vault-namespace", Multiline: false,
				Label: "Namespace", Help: "Vault Enterprise only.", Placeholder: "team-a", Group: "server", Default: "", Order: 0, Choices: nil,
			},
			{
				Name: "engine", Secret: false, Required: false, Format: credential.FormatText, Multiline: false,
				Label: "Secrets engine", Help: "Which engine the token reads from.", Placeholder: "", Group: "server", Default: "kv", Order: 0,
				Choices: []credential.Choice{{Value: "kv", Label: "Key-value"}, {Value: "aws", Label: "AWS"}, {Value: "pki", Label: "PKI"}},
			},
			{
				Name: "token", Secret: true, Required: true, Format: "", Multiline: false,
				Label: "Vault token", Help: "What vault login prints.", Placeholder: "hvs.CAESIExample", Group: "signin", Default: "", Order: 0, Choices: nil,
			},
		},
	}}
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
	return v.issueFor(ctx, in, "", "", false)
}

// issueTyped is issue for the typed issuer: the values of its parameters come with the request, which the SDK has checked against the
// declaration, so that the role is there. The one role that the vault refuses is refused as an issuer refuses what it was asked for good.
func (v *vault) issueTyped(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
	role, namespace := in.Parameters[roleParameter], in.Parameters[namespaceParameter]
	if role == refusedRole {
		v.logf("refused to issue", "candidate", in.CandidateKey, "role", role)
		return nil, credential.ErrInvalidParameters
	}
	return v.issueFor(ctx, in, role, namespace, false)
}

// issueFor makes the token of the candidate, for the role and the namespace when the issuer takes them.
func (v *vault) issueFor(ctx context.Context, in credential.IssueRequest, role, namespace string, revocable bool) (credential.IssueResult, error) {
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
	made := &record{
		id: id, candidate: p.key, role: role, namespace: namespace, token: token, issued: now, expires: now.Add(life),
		renewable: p.renewable && !revocable, renewals: 0, revocable: revocable, revoked: time.Time{},
	}
	v.keep(made)
	said := []any{"id", made.id, "candidate", made.candidate, "expires", made.expires, "renewable", made.renewable}
	if role != "" {
		said = append(said, "role", role, "namespace", namespace)
	}
	v.logf("issued", said...)
	return made.lease(), nil
}

// issueExplicit makes the token of the candidate for the issuer that revokes.
func (v *vault) issueExplicit(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
	return v.issueFor(ctx, in, "", "", true)
}

// revocation is a token that the vault revoked, by its ID, with no token in it.
type revocation struct {
	At        time.Time `json:"at"`
	ID        string    `json:"id"`
	Candidate string    `json:"candidate"`
}

// revoke ends the token that the lease is of, which the revocation handle that came back with the lease names, or the state that came back with
// it for a host that did not negotiate the handle (the SDK drops the handle toward such a host, which then names a lease by its state). It does
// so once: a second revocation of the same token answers as the first did and changes nothing, and a revocation of one that the vault does not
// know, as one that it forgot long after it expired, answers that it is revoked: there is nothing left to end.
func (v *vault) revoke(ctx context.Context, op credential.LeaseOperation) (credential.Observation, error) {
	if err := ctx.Err(); err != nil {
		return credential.Observation{}, err
	}
	now := v.now()
	v.mu.Lock()
	defer v.mu.Unlock()
	if held, known := v.byID[string(leaseName(op))]; known && held.revoked.IsZero() {
		held.revoked = now
		v.revoked = append(v.revoked, revocation{At: now, ID: held.id, Candidate: held.candidate})
		if len(v.revoked) > presentedKept {
			v.revoked = append([]revocation(nil), v.revoked[len(v.revoked)-presentedKept:]...)
		}
		v.logf("revoked", "id", held.id, "candidate", held.candidate)
	}
	return credential.Observation{Outcome: credential.ObservationRevoked, ObservedAt: now}, nil
}

// listRevoked is the tokens that the vault revoked, oldest first.
func (v *vault) listRevoked() []revocation {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]revocation{}, v.revoked...)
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

// leaseName is what names the token that a revocation is of: the revocation handle, and for a host that did not negotiate the handle, the state.
func leaseName(op credential.LeaseOperation) []byte {
	if len(op.RevocationHandle) != 0 {
		return op.RevocationHandle
	}
	return op.IssuerPrivateState
}

// lease is the token as the SDK takes it: a clone of the token, its expiry, the ID as the state that a renewal comes back with, and for a token
// that its issuer revokes the ID as the revocation handle that a revocation names it by, a value of its own. The ID holds nothing of the token.
// The state is the ID of such a token as well, for a host that did not negotiate the handle: the SDK drops the handle toward it, and it names
// the lease by the state. The Omniview host negotiates the handle, writes down the handle alone and never keeps the state.
func (r *record) lease() credential.IssueResult {
	lease := credential.Issued(credential.Bearer(bytes.Clone(r.token)), credential.Until(r.expires))
	lease.Renewable = r.renewable
	if r.renewable || r.revocable {
		lease.IssuerPrivateState = []byte(r.id)
	}
	if r.revocable {
		lease.RevocationHandle = []byte(r.id)
	}
	return lease
}

// answer is what the endpoint says of a token that is presented to it, which is nothing of the token: whether the vault issued it, whether it
// has expired, and which token it was by its ID.
type answer struct {
	Issued    bool       `json:"issued"`
	Expired   bool       `json:"expired,omitempty"`
	Revoked   bool       `json:"revoked,omitempty"`
	ID        string     `json:"id,omitempty"`
	Candidate string     `json:"candidate,omitempty"`
	Role      string     `json:"role,omitempty"`
	Namespace string     `json:"namespace,omitempty"`
	IssuedAt  *time.Time `json:"issuedAt,omitempty"`
	Expires   *time.Time `json:"expires,omitempty"`
	Renewable bool       `json:"renewable,omitempty"`
	Renewals  int        `json:"renewals,omitempty"`
}

// presentation is a token that was presented to the endpoint, by its ID, with no token in it.
type presentation struct {
	At        time.Time `json:"at"`
	Path      string    `json:"path"`
	Issued    bool      `json:"issued"`
	Expired   bool      `json:"expired,omitempty"`
	Revoked   bool      `json:"revoked,omitempty"`
	ID        string    `json:"id,omitempty"`
	Role      string    `json:"role,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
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
			Issued: true, Expired: !expires.After(now), Revoked: !r.revoked.IsZero(), ID: r.id, Candidate: r.candidate, Role: r.role, Namespace: r.namespace, IssuedAt: &issuedAt,
			Expires: &expires, Renewable: r.renewable, Renewals: r.renewals,
		}
	}
	v.presented = append(v.presented, presentation{
		At: now, Path: path[:min(len(path), pathKept)], Issued: told.Issued, Expired: told.Expired, Revoked: told.Revoked, ID: told.ID, Role: told.Role,
		Namespace: told.Namespace,
	})
	if len(v.presented) > presentedKept {
		v.presented = append([]presentation(nil), v.presented[len(v.presented)-presentedKept:]...)
	}
	v.logf("token presented", "id", told.ID, "issued", told.Issued, "expired", told.Expired, "revoked", told.Revoked)
	return told
}

// listPresented is the presentations that the endpoint remembers, oldest first.
func (v *vault) listPresented() []presentation {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]presentation{}, v.presented...)
}
