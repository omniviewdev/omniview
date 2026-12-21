package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
)

// The fake issuer of the issued credential tests: a real process (the test binary) that serves the credential capability through the
// SDK, as a plugin built on it does, and declares two issuers of a bearer token whose leases end of themselves (ttl-bound): k8s, which
// takes no parameter, and typed, which takes a role (required) and a namespace, as the SDK holds both peers to. What either makes is
// decided by the candidate that the host asks for, as a stateless issuer decides it by its key:
//
//	ttl<N>s       a lease of N seconds, which cannot be renewed
//	renew<N>s     a lease of N seconds, which can be renewed: a renewal makes a new token, and counts the generation of its state
//	slow          a lease of a minute, once the file that the test names (credentialIssuerGateEnv) exists
//	fail-internal fails with an error whose text is credentialCanary
//	fail-signin   needs a person
//	fail-access   needs access to be granted
//	short         a lease of half a second, which the host refuses
//	overlong      a lease of two days, which the SDK refuses
//
// and, for the typed issuer, by its role: the role credentialIssuerRefusedRole is refused, as an issuer refuses a combination of values
// that it cannot accept (credential.ErrInvalidParameters).
//
// The third issuer, chained, takes an input, session, which is a credential of the plugin's own type (credentialIssuerSessionType) that a
// person enters for it, and reads it as an issuer of a service that it signs in to does: what it makes is decided by the session that it was
// served, as a service decides by the token that it is given. A session that begins with credentialIssuerRejectedSession is one that the
// service rejects (credential.ErrInteractionRequired, which names the input), and one that begins with credentialIssuerMalformedSession is
// one that the issuer cannot use at all (credential.ErrInvalidMaterial); any other makes a lease of a minute, whose token is "chain.", the
// session, ".", and the operation ID, and which cannot be renewed. Its line in the file of calls names the session by its digest and never
// by its text.
//
// The fourth and fifth, explicit and explicit-login, declare that they revoke their leases (credential.Explicit), the second over the same
// input as the third. What they make is a lease of a minute whose token is "fake.", the key, ".", and the operation ID, and which they state
// how to revoke, as the SDK holds an issuer that revokes to (credential.revocation-handle.v1): a revocation handle, "key=", the key, ";op="
// and the operation ID of the issue, and ";gen=" and a generation, which their revocation finds the lease by, and which a renewal replaces.
// Each lease also comes with a private state, which is what a renewal finds the lease by and which holds credentialRenewalStateCanary: the
// host keeps it in memory, and it is in no record of the host, no call to revoke, and nowhere else. What a revocation does is decided by
// the key, as an issuer decides it by what it finds in its handle:
//
//	revoke-ok           the lease is revoked
//	revoke-unknown      the issuer cannot say
//	revoke-unavailable  the issuer says that it cannot reach the service
//	revoke-hang         the call is not answered until it is ended
//	revoke-notfound     the issuer answers with a status of not found
//	revoke-later        the issuer says that it cannot reach the service until the file that the test names (credentialIssuerGateEnv) exists
//	unrevocable         the issuer states that nothing ends the lease before it expires, in place of a handle
//	renew-revoke        the lease can be renewed: a renewal makes a lease of the next generation, with the handle of it, and revokes as revoke-ok
//
// and, for explicit-login, a session that begins with credentialIssuerRejectedSession is rejected (credential.ErrInteractionRequired
// naming the input), which a login that was replaced is not. Each revocation is written to the file of calls with the key, the operation,
// the operation of the issue, the generation, the revision and the digests of the handle and of the session, never a token, a handle or a
// state.
//
// Its token is "fake.", the key, ".", and the operation ID of the attempt that made it, so that the test knows what a plugin that was
// served it reads without the issuer ever writing a token down. The issuer writes one line for each call it receives to the file that
// the test names (credentialIssuerLogEnv): the call, the key, whether it was silent, the cap it was given, and the operation ID, and
// for an issue that was given parameters, them (params, as a URL query: a value may have spaces). Never a token, a handle or the state.

const (
	// credentialIssuerEnv is set for the process of the fake issuer, which does nothing when it is not.
	credentialIssuerEnv = "OMNIVIEW_CREDENTIAL_TEST_ISSUER_CHILD"
	// credentialIssuerLogEnv names the file the fake issuer writes a line to for each call, and credentialIssuerGateEnv the file whose
	// existence lets a slow issue finish.
	credentialIssuerLogEnv  = "OMNIVIEW_CREDENTIAL_TEST_ISSUER_LOG"
	credentialIssuerGateEnv = "OMNIVIEW_CREDENTIAL_TEST_ISSUER_GATE"
	// credentialIssuerAudienceEnv names a file of origins, one to a line, that each lease of the fake issuer attests as its audience. It is
	// read for each lease, so that a test can change it between two, and an issuer that has none named attests none.
	credentialIssuerAudienceEnv = "OMNIVIEW_CREDENTIAL_TEST_ISSUER_AUDIENCE_FILE"
	// credentialIssuerPluginID is the plugin of the fake issuer, and credentialIssuerName its issuer.
	credentialIssuerPluginID = "credissuer"
	credentialIssuerName     = "k8s"
	// credentialIssuerTyped is the issuer of the plugin that takes parameters, and credentialIssuerRefusedRole the role that it refuses.
	credentialIssuerTyped       = "typed"
	credentialIssuerRefusedRole = "refused-role"
	// credentialIssuerChained is the issuer that takes an input, credentialIssuerInput the name of the input, and credentialIssuerSessionType
	// the type of the credential that it takes: the plugin's own.
	credentialIssuerChained     = "chained"
	credentialIssuerExplicit    = "explicit"
	credentialIssuerExplicitLog = "explicit-login"
	credentialIssuerInput       = "session"
	credentialIssuerSessionType = "credissuer.session/v1"
	// credentialIssuerRejectedSession and credentialIssuerMalformedSession begin the text of a session that the service rejects, and of one
	// that the issuer cannot use.
	credentialIssuerRejectedSession  = "rejected."
	credentialIssuerMalformedSession = "malformed."
	// credentialRenewalStateCanary begins the private state of every lease of the issuers that revoke, which renews it and may hold the
	// credential itself: no record of the host, no file of its state root and no call to revoke may hold it.
	credentialRenewalStateCanary = "CHILD-RENEWAL-STATE-CANARY-2b8f61"
)

// fakeIssuerCandidates are the candidates that the fake issuer offers.
func fakeIssuerCandidates() []string {
	return []string{
		"ttl3s", "ttl6s", "ttl60s", "renew3s", "renew6s", "slow", "fail-internal", "fail-signin", "fail-access", "short", "overlong",
	}
}

// TestCredentialIssuerChildProcess is the plugin of this file. It does nothing unless the parent test started it.
func TestCredentialIssuerChildProcess(t *testing.T) {
	if os.Getenv(credentialIssuerEnv) == "" {
		return
	}
	if file := os.Getenv(credentialChildPIDEnv); file != "" {
		handle, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = fmt.Fprintf(handle, "%d\n", os.Getpid())
		require.NoError(t, err)
		require.NoError(t, handle.Close())
	}
	serveFakeIssuer(t, os.Getenv("OMNIVIEW_PLUGIN_ID"))
	os.Exit(0)
}

type fakeIssuer struct {
	mu   sync.Mutex
	log  string
	gate string
}

func serveFakeIssuer(t *testing.T, id string) {
	t.Helper()
	issuer := &fakeIssuer{log: os.Getenv(credentialIssuerLogEnv), gate: os.Getenv(credentialIssuerGateEnv)}
	plugin := sdk.NewPlugin(sdk.PluginOpts{ID: id})
	require.NoError(t, credential.RegisterPlugin(plugin, credential.PluginOpts{
		Types: []credential.Type{{
			ID: credentialIssuerSessionType, Fields: []credential.Field{{Name: "token", Secret: true, Required: true}},
			Validate: func(context.Context, credential.Material) error { return nil },
		}},
		Issuers: []credential.Issuer{{
			ID: credentialIssuerName, Produces: credential.TypeBearer, Revocation: credential.TTLBound,
			Discover: issuer.discover, Issue: issuer.issue, Renew: issuer.renew,
		}, {
			ID: credentialIssuerTyped, Produces: credential.TypeBearer, Revocation: credential.TTLBound,
			Parameters: fakeIssuerParameters(), Discover: issuer.discover, Issue: issuer.issue, Renew: issuer.renew,
		}, {
			ID: credentialIssuerChained, Produces: credential.TypeBearer, Revocation: credential.TTLBound,
			Requires: []credential.Slot{{Name: credentialIssuerInput, Accepts: []string{credentialIssuerSessionType}}},
			Discover: credential.OneCandidate("ttl60s", credential.Metadata{Type: credential.TypeBearer, IdentityLabel: "ttl60s"}),
			Issue:    issuer.issueChained,
		}, {
			ID: credentialIssuerExplicit, Produces: credential.TypeBearer, Revocation: credential.Explicit,
			Discover: issuer.discoverExplicit, Issue: issuer.issueExplicit(false), Renew: issuer.renewExplicit, Revoke: issuer.revokeExplicit(false),
		}, {
			ID: credentialIssuerExplicitLog, Produces: credential.TypeBearer, Revocation: credential.Explicit,
			Requires: []credential.Slot{{Name: credentialIssuerInput, Accepts: []string{credentialIssuerSessionType}}},
			Discover: issuer.discoverExplicit, Issue: issuer.issueExplicit(true), Renew: issuer.renewExplicit, Revoke: issuer.revokeExplicit(true),
		}},
	}))
	plugin.Serve()
}

// explicitCandidates are the candidates of the issuers that revoke.
func explicitCandidates() []string {
	return []string{"revoke-ok", "revoke-unknown", "revoke-unavailable", "revoke-hang", "revoke-notfound", "revoke-later", "unrevocable", "renew-revoke"}
}

func (f *fakeIssuer) discoverExplicit(context.Context) ([]credential.Candidate, error) {
	var candidates []credential.Candidate
	for _, key := range explicitCandidates() {
		candidates = append(candidates, credential.Candidate{
			Key: key, Metadata: credential.Metadata{Type: credential.TypeBearer, IdentityLabel: key},
		})
	}
	return candidates, nil
}

// explicitLease is what the issuers that revoke make of a candidate: a lease of a minute, with the handle that it is revoked by at the
// generation, and the state that it is renewed by, or the statement that nothing revokes it where the candidate says so.
func explicitLease(key, issue string, generation int) credential.IssuedLease {
	lease := credential.Issued(
		credential.Material{"token": []byte("fake." + key + "." + issue)}, credential.Until(time.Now().Add(time.Minute)),
	)
	if key == "unrevocable" {
		lease.Unrevocable = true
		return lease
	}
	lease.RevocationHandle = []byte(fmt.Sprintf("key=%s;op=%s;gen=%d", key, issue, generation))
	lease.IssuerPrivateState = []byte(fmt.Sprintf("%s;key=%s;issue=%s;gen=%d", credentialRenewalStateCanary, key, issue, generation))
	lease.Renewable = key == "renew-revoke"
	return lease
}

// issueExplicit is the issue of the issuers that revoke: a lease that says how it is revoked, and, for the one that takes an input, a read
// of the input.
func (f *fakeIssuer) issueExplicit(chained bool) func(context.Context, credential.IssueRequest) (credential.IssueResult, error) {
	return func(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
		session := ""
		if chained {
			lease, err := in.Input(ctx, credentialIssuerInput)
			if err != nil {
				f.recordf("issue key=%s silent=%t max_ttl=%d op=%s input=failed", in.CandidateKey, in.Silent, int64(in.MaxTTL/time.Second), in.OperationID)
				return nil, err
			}
			session = credentialDigest(lease.Material["token"])
			lease.Wipe()
		}
		f.recordf("issue key=%s silent=%t max_ttl=%d op=%s session=%s", in.CandidateKey, in.Silent, int64(in.MaxTTL/time.Second), in.OperationID, session)
		return explicitLease(in.CandidateKey, in.OperationID, 1), nil
	}
}

// renewExplicit is the renewal of the issuers that revoke: it finds the lease by the private state that it gave, which the host gives back
// and which holds the canary, and makes the lease of the next generation, with the handle of it, which replaces the one before. A renewal is
// never given a handle, which the SDK refuses on both sides.
func (f *fakeIssuer) renewExplicit(_ context.Context, op credential.LeaseOperation) (credential.IssueResult, error) {
	key, issue, generation := "", "", 0
	for _, part := range strings.Split(string(op.IssuerPrivateState), ";") {
		name, value, _ := strings.Cut(part, "=")
		switch name {
		case "key":
			key = value
		case "issue":
			issue = value
		case "gen":
			generation, _ = strconv.Atoi(value)
		}
	}
	f.recordf("renew key=%s generation=%d revision=%d silent=%t max_ttl=%d op=%s issue=%s handle=%s",
		key, generation, op.Revision, op.Silent, int64(op.MaxTTL/time.Second), op.OperationID, issue, credentialDigest(op.LeaseHandle))
	return explicitLease(key, issue, generation+1), nil
}

// revokeExplicit is the revocation of the issuers that revoke (see the top of this file).
func (f *fakeIssuer) revokeExplicit(chained bool) func(context.Context, credential.LeaseOperation) (credential.Observation, error) {
	return func(ctx context.Context, op credential.LeaseOperation) (credential.Observation, error) {
		key, issued, generation := "", "", ""
		for _, part := range strings.Split(string(op.RevocationHandle), ";") {
			name, value, _ := strings.Cut(part, "=")
			switch name {
			case "key":
				key = value
			case "op":
				issued = value
			case "gen":
				generation = value
			}
		}
		session, text := "", ""
		if chained {
			lease, err := op.Input(ctx, credentialIssuerInput)
			if err != nil {
				f.recordf("revoke key=%s op=%s issue=%s gen=%s input=failed", key, op.OperationID, issued, generation)
				return credential.Observation{}, err
			}
			text = string(lease.Material["token"])
			session = credentialDigest(lease.Material["token"])
			lease.Wipe()
		}
		f.recordf("revoke key=%s op=%s issue=%s gen=%s revision=%d silent=%t handle=%s session=%s", key, op.OperationID, issued, generation, op.Revision,
			op.Silent, credentialDigest(op.LeaseHandle), session)
		if strings.HasPrefix(text, credentialIssuerRejectedSession) {
			return credential.Observation{}, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: credentialIssuerInput, SuggestedIssuer: nil}
		}
		switch key {
		case "revoke-unknown":
			return credential.Observation{Outcome: credential.ObservationUnknown, ObservedAt: time.Now()}, nil
		case "revoke-unavailable":
			return credential.Observation{Outcome: credential.ObservationUnavailable, ObservedAt: time.Now()}, nil
		case "revoke-later":
			if _, gateErr := os.Stat(f.gate); gateErr != nil {
				return credential.Observation{Outcome: credential.ObservationUnavailable, ObservedAt: time.Now()}, gateErr
			}
		case "revoke-hang":
			<-ctx.Done()
			return credential.Observation{}, ctx.Err()
		case "revoke-notfound":
			return credential.Observation{}, status.Error(codes.NotFound, "")
		}
		return credential.Observation{Outcome: credential.ObservationRevoked, ObservedAt: time.Now()}, nil
	}
}

// fakeIssuerParameters are the parameters that the typed issuer declares.
func fakeIssuerParameters() []credential.Field {
	return []credential.Field{{Name: "role", Required: true, Format: "text"}, {Name: "namespace", Format: "text"}}
}

func (f *fakeIssuer) discover(context.Context) ([]credential.Candidate, error) {
	var candidates []credential.Candidate
	for _, key := range fakeIssuerCandidates() {
		candidates = append(candidates, credential.Candidate{
			Key: key, Metadata: credential.Metadata{Type: credential.TypeBearer, IdentityLabel: key},
		})
	}
	return candidates, nil
}

// record writes one line of what the issuer was asked, with no material in it.
func (f *fakeIssuer) recordf(format string, args ...any) {
	if f.log == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	handle, err := os.OpenFile(f.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(handle, format+"\n", args...)
	_ = handle.Close()
}

func (f *fakeIssuer) issue(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
	f.recordf("issue key=%s silent=%t max_ttl=%d op=%s%s", in.CandidateKey, in.Silent, int64(in.MaxTTL/time.Second), in.OperationID,
		recordedParameters(in.Parameters))
	if in.Parameters["role"] == credentialIssuerRefusedRole {
		return nil, credential.ErrInvalidParameters
	}
	return f.make(ctx, in.CandidateKey, in.OperationID, 1)
}

// issueChained is the issue of the chained issuer: it reads its input, and makes a lease of what it read (see the top of this file).
func (f *fakeIssuer) issueChained(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
	lease, err := in.Input(ctx, credentialIssuerInput)
	if err != nil {
		f.recordf("issue key=%s silent=%t max_ttl=%d op=%s input=failed", in.CandidateKey, in.Silent, int64(in.MaxTTL/time.Second), in.OperationID)
		return nil, err
	}
	defer lease.Wipe()
	session := string(lease.Material["token"])
	f.recordf("issue key=%s silent=%t max_ttl=%d op=%s session=%s", in.CandidateKey, in.Silent, int64(in.MaxTTL/time.Second), in.OperationID,
		credentialDigest([]byte(session)))
	switch {
	case strings.HasPrefix(session, credentialIssuerRejectedSession):
		return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: credentialIssuerInput, SuggestedIssuer: nil}
	case strings.HasPrefix(session, credentialIssuerMalformedSession):
		return nil, credential.ErrInvalidMaterial
	}
	return credential.Issued(
		credential.Material{"token": []byte("chain." + session + "." + in.OperationID)}, credential.Until(time.Now().Add(time.Minute)),
	), nil
}

// recordedParameters is the text that an issue is recorded with for the parameters it was given: none, for none.
func recordedParameters(parameters map[string]string) string {
	if len(parameters) == 0 {
		return ""
	}
	values := url.Values{}
	for name, value := range parameters {
		values.Set(name, value)
	}
	return " params=" + values.Encode()
}

func (f *fakeIssuer) renew(ctx context.Context, op credential.LeaseOperation) (credential.IssueResult, error) {
	key, generation := "", 0
	for _, part := range strings.Split(string(op.IssuerPrivateState), ";") {
		name, value, _ := strings.Cut(part, "=")
		switch name {
		case "key":
			key = value
		case "gen":
			generation, _ = strconv.Atoi(value)
		}
	}
	f.recordf("renew key=%s generation=%d revision=%d silent=%t max_ttl=%d op=%s",
		key, generation, op.Revision, op.Silent, int64(op.MaxTTL/time.Second), op.OperationID)
	return f.make(ctx, key, op.OperationID, generation+1)
}

// make is what the issuer makes of a candidate.
func (f *fakeIssuer) make(ctx context.Context, key, operation string, generation int) (credential.IssueResult, error) {
	var life time.Duration
	renewable := false
	switch {
	case key == "fail-internal":
		return nil, errors.New(credentialCanary)
	case key == "fail-signin":
		return nil, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "", SuggestedIssuer: nil}
	case key == "fail-access":
		return nil, &credential.FailureError{Kind: credential.ErrAccessRequired, Slot: "", SuggestedIssuer: nil}
	case key == "slow":
		if err := f.released(ctx); err != nil {
			return nil, err
		}
		life = time.Minute
	case key == "short":
		life = 500 * time.Millisecond
	case key == "overlong":
		life = 48 * time.Hour
	case strings.HasPrefix(key, "ttl"):
		life = fakeSeconds(strings.TrimPrefix(key, "ttl"))
	case strings.HasPrefix(key, "renew"):
		life, renewable = fakeSeconds(strings.TrimPrefix(key, "renew")), true
	default:
		return nil, errors.New("an unknown candidate")
	}
	lease := credential.Issued(credential.Material{"token": []byte("fake." + key + "." + operation)}, credential.Until(time.Now().Add(life)))
	if renewable {
		lease.Renewable = true
		lease.IssuerPrivateState = []byte(fmt.Sprintf("key=%s;gen=%d", key, generation))
	}
	if audience := fakeIssuerAudience(); len(audience) != 0 {
		lease.Target = audience
	}
	return lease, nil
}

// fakeIssuerAudience is the audience that the fake issuer attests with a lease: the origins of the file that credentialIssuerAudienceEnv
// names, or none.
func fakeIssuerAudience() []credential.Claim {
	file := os.Getenv(credentialIssuerAudienceEnv)
	if file == "" {
		return nil
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var claims []credential.Claim
	for _, line := range strings.Fields(string(text)) {
		if claim, originErr := credential.Origin(line); originErr == nil {
			claims = append(claims, claim)
		}
	}
	return claims
}

// fakeSeconds is a lease of the seconds that the text says: "3s".
func fakeSeconds(text string) time.Duration {
	seconds, _ := strconv.Atoi(strings.TrimSuffix(text, "s"))
	return time.Duration(seconds) * time.Second
}

// released waits until the file that the test names exists, or the call is ended.
func (f *fakeIssuer) released(ctx context.Context) error {
	for {
		if _, err := os.Stat(f.gate); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// issuedChain is the whole chain with two real processes: the consumer that the binding tests have (credentialModeSources, which
// declares the slot api, takes its source when a connection starts, and says what it serves to the check of the connection), the fake
// issuer, the manager that loads both and binds them, the controller that starts the consumer's connections, and a real credential
// store under the manager's records. What the consumer's SDK does with the registry that the bind gave it beyond the check (a Watch,
// a rejection) is made on that registry with the reference of the attach, which is the call that the SDK's handler makes.
type issuedChain struct {
	*bindingChain
	issuerPids string
	audit      string
	gate       string
}

// newIssuedChain is the chain with both plugins loaded. The consumer's connections are conn-1, conn-2 and conn-3; the check of conn-3
// closes the consumer's bind.
func newIssuedChain(t *testing.T, before ...func(*pluginManager)) *issuedChain {
	t.Helper()
	c := newWiredBindingChain(t, false, nil)
	for _, change := range before {
		change(c.pm)
	}
	ic := &issuedChain{bindingChain: c}
	ic.installPair(t)
	t.Cleanup(c.pm.credentialBinds.closeIssued)
	c.load()
	c.adopt()
	ic.loadIssuer(t)
	return ic
}

// installPair scopes the socket root and child settings to the two executables, so
// independent hosts can run concurrently without changing the test process environment.
func (ic *issuedChain) installPair(t *testing.T) {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	sockets := newSocketDir(t, "cr-")
	ic.pids = filepath.Join(t.TempDir(), "pids")
	mode, heard := credentialModeSources, credentialHeardFile(ic.pids)
	installPluginFixture(t, ic.pm, credentialPluginID, []string{credential.PluginID, "resource"}, true)
	writePluginFixture(t, filepath.Join(ic.pm.pluginsRoot.ResolvePath(credentialPluginID), "bin"), &pluginFixtureBehaviour{
		Env: map[string]*string{
			"TMPDIR": &sockets, "TMP": &sockets, "TEMP": &sockets,
			credentialChildEnv: &mode, credentialChildPIDEnv: &ic.pids, credentialChildHeardEnv: &heard, credentialChildCreatedEnv: &ic.created,
		},
		Run: []string{binary, "-test.run=^TestCredentialBindChildProcess$"},
	})
	t.Cleanup(func() {
		for _, pid := range pidsIn(t, ic.pids) {
			killProcess(pid)
		}
	})
	ic.issuerPids = filepath.Join(t.TempDir(), "issuer-pids")
	ic.audit = filepath.Join(t.TempDir(), "issuer-audit")
	ic.gate = filepath.Join(t.TempDir(), "issuer-gate")
	on, pids, audit, gate := "1", ic.issuerPids, ic.audit, ic.gate
	installPluginFixture(t, ic.pm, credentialIssuerPluginID, []string{credential.PluginID}, true)
	writePluginFixture(t, filepath.Join(ic.pm.pluginsRoot.ResolvePath(credentialIssuerPluginID), "bin"), &pluginFixtureBehaviour{
		Env: map[string]*string{
			"TMPDIR": &sockets, "TMP": &sockets, "TEMP": &sockets,
			credentialIssuerEnv: &on, credentialChildPIDEnv: &pids, credentialIssuerLogEnv: &audit, credentialIssuerGateEnv: &gate,
		},
		Run: []string{binary, "-test.run=^TestCredentialIssuerChildProcess$"},
	})
	t.Cleanup(func() {
		for _, pid := range pidsIn(t, ic.issuerPids) {
			killProcess(pid)
		}
	})
}

// loadIssuer loads the fake issuer, which is unloaded with the test.
func (ic *issuedChain) loadIssuer(t *testing.T) {
	t.Helper()
	_, err := ic.pm.LoadPlugin(credentialIssuerPluginID, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ic.pm.UnloadPlugin(credentialIssuerPluginID) })
}

// recipe makes a recipe of the consumer's for the candidate, with the cap of the default, and returns its ID.
func (ic *issuedChain) recipe(candidate string) credentialhost.CredentialID {
	ic.t.Helper()
	id, err := ic.pm.IssuedCredentials().Create(ic.t.Context(), NewIssuedCredential{
		IssuerPlugin: credentialIssuerPluginID, Issuer: credentialIssuerName, Candidate: candidate, Label: "the fake " + candidate,
		MaxTTL: 0,
	})
	require.NoError(ic.t, err)
	return id
}

// typedRecipe makes a recipe of the typed issuer, with the values for its parameters, and returns its ID.
func (ic *issuedChain) typedRecipe(candidate string, parameters map[string]string) credentialhost.CredentialID {
	ic.t.Helper()
	id, err := ic.pm.IssuedCredentials().Create(ic.t.Context(), NewIssuedCredential{
		IssuerPlugin: credentialIssuerPluginID, Issuer: credentialIssuerTyped, Candidate: candidate, Label: "the typed " + candidate,
		Parameters: parameters, MaxTTL: 0,
	})
	require.NoError(ic.t, err)
	return id
}

// leaseState says where the lease of the recipe stands, as a person is told it.
func (ic *issuedChain) leaseState(id credentialhost.CredentialID) IssuedLease {
	ic.t.Helper()
	info, err := ic.pm.IssuedCredentials().Info(ic.t.Context(), id)
	require.NoError(ic.t, err)
	return ic.pm.IssuedCredentials().LeaseOf(credentialPluginID, info)
}

// ref is the reference of the api source that the host attached for the connection when it last started it: what the consumer's SDK
// calls the registry with.
func (ic *issuedChain) ref(connection string) []byte {
	ic.t.Helper()
	attached := ic.observer.attaches()
	for i := len(attached) - 1; i >= 0; i-- {
		if attached[i].connection == connection && len(attached[i].refs) > 0 {
			return attached[i].refs[0]
		}
	}
	require.FailNow(ic.t, "the connection was not attached", connection)
	return nil
}

// leased is what a Get of a connection's source came to for the plugin that made it: the revision of the lease and the digest of its
// token, which is all that a test reads of the token, the handle that a rejection names, or the error.
type leased struct {
	revision uint64
	digest   string
	handle   []byte
	err      error
}

// take is a Get of the connection's source over the registry, as the SDK of the consumer makes it with the reference that the attach
// gave it. The lease is given back, as the service does once it has marshalled it.
func (ic *issuedChain) take(connection string) leased {
	ic.t.Helper()
	generation := ic.generation()
	lease, err := generation.Get(ic.t.Context(), ic.ref(connection), nil)
	if err != nil {
		return leased{err: err}
	}
	got := leased{revision: lease.Revision, digest: credentialDigest(lease.Material["token"]), handle: bytes.Clone(lease.Handle)}
	generation.ReleaseLease(lease)
	return got
}

// reject is the rejection of a lease that the plugin took, as the SDK of the consumer reports it.
func (ic *issuedChain) reject(connection string, lease leased) error {
	ic.t.Helper()
	return ic.generation().Invalidate(ic.t.Context(), ic.ref(connection), lease.handle, lease.revision, credential.TargetRejected)
}

// replacements is the Watch of a connection's source, as the SDK of the consumer holds it.
type replacements struct {
	t      *testing.T
	stream credential.ReplacementStream
}

// watch opens a Watch of the connection's source, and returns what it is told first, and the stream, which is closed with the test.
func (ic *issuedChain) watch(connection string) (credential.Replacement, *replacements) {
	ic.t.Helper()
	first, stream, err := ic.generation().Watch(ic.t.Context(), ic.ref(connection), nil)
	require.NoError(ic.t, err)
	ic.t.Cleanup(func() { _ = stream.Close() })
	return first, &replacements{t: ic.t, stream: stream}
}

// next is what the Watch is told next. It waits for it, with a backstop that no verdict depends on.
func (r *replacements) next() credential.Replacement {
	r.t.Helper()
	type received struct {
		next credential.Replacement
		err  error
	}
	got := make(chan received, 1)
	go func() {
		next, err := r.stream.Recv()
		got <- received{next: next, err: err}
	}()
	select {
	case in := <-got:
		require.NoError(r.t, in.err)
		return in.next
	case <-time.After(60 * time.Second):
		require.FailNow(r.t, "the watch was told nothing")
		return credential.Replacement{}
	}
}

// auditLine is one call that the fake issuer received.
type auditLine struct {
	call   string
	fields map[string]string
}

// token is the token that the fake issuer made for the call.
func (l auditLine) token() string { return "fake." + l.fields["key"] + "." + l.fields["op"] }

// calls is every call that the fake issuer received, in order.
func (ic *issuedChain) calls() []auditLine {
	ic.t.Helper()
	lines, err := ic.readCalls()
	require.NoError(ic.t, err)
	return lines
}

// readCalls is calls for a condition that is polled, which cannot fail the test from the goroutine that polls.
func (ic *issuedChain) readCalls() ([]auditLine, error) {
	text, err := os.ReadFile(ic.audit)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var lines []auditLine
	for _, raw := range strings.Split(strings.TrimSpace(string(text)), "\n") {
		parts := strings.Fields(raw)
		if len(parts) == 0 {
			continue
		}
		line := auditLine{call: parts[0], fields: make(map[string]string)}
		for _, field := range parts[1:] {
			name, value, _ := strings.Cut(field, "=")
			line.fields[name] = value
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// issues is the issues among the calls.
func (ic *issuedChain) issues() []auditLine {
	ic.t.Helper()
	var issues []auditLine
	for _, line := range ic.calls() {
		if line.call == "issue" {
			issues = append(issues, line)
		}
	}
	return issues
}

// served is what the consumer says of a lease that carries the token: its digest.
func served(token string) string { return credentialDigest([]byte(token)) }

// leaseOf is the revision and the digest that a command that served a lease came to ("ok:revision:digest").
func leaseOf(t *testing.T, result string) (uint64, string) {
	t.Helper()
	parts := strings.Split(result, ":")
	require.Len(t, parts, 3, "a lease was served: %s", result)
	require.Equal(t, "ok", parts[0], result)
	revision, err := strconv.ParseUint(parts[1], 10, 64)
	require.NoError(t, err)
	return revision, parts[2]
}

// issuerProcess is the issuer's bind as the manager holds it now.
func (ic *issuedChain) issuerProcess() (credentialProcess, bool) {
	return ic.pm.credentialBinds.processOf(credentialIssuerPluginID)
}

// wrapIssuer puts a wrapper in front of the issuer calls of the issuer's bind, which a test makes the issuer's answer pass through.
func (ic *issuedChain) wrapIssuer(wrap func(issuerClient) issuerClient) {
	ic.t.Helper()
	b := &ic.pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	process, bound := b.processes[credentialIssuerPluginID]
	require.True(ic.t, bound)
	process.issuer = wrap(process.issuer)
	b.processes[credentialIssuerPluginID] = process
}
