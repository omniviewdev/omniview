package plugin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/credentialtest"
)

// The ask of an issuer for its candidates: what each way that it can end is told as, that the callers that ask one issuer at once share
// one ask, and the deadline that the ask has. The issuer is a client that a test scripts over the host of credential_issued_host_test.go,
// and, where what the SDK's own client says of an issuer is the point, a plugin that is written with the SDK and mounted in this
// process behind the SDK's client, over its real wire (credentialtest.Mount).

// askCanary is the text that an issuer says in a failure, which no refusal of the host may hold.
const askCanary = "ask-canary-8e51c0a7d2"

// discoveryScript is an issuer client whose discovery a test scripts: what each ask answers, with the context that the host gave the ask.
type discoveryScript struct {
	mu     sync.Mutex
	asks   int
	answer func(ctx context.Context) ([]credential.Candidate, error)
}

func (c *discoveryScript) Discover(ctx context.Context, _ string) ([]credential.Candidate, error) {
	c.mu.Lock()
	c.asks++
	answer := c.answer
	c.mu.Unlock()
	return answer(ctx)
}

func (*discoveryScript) Issue(context.Context, credential.IssueRequest) (credential.IssueResult, error) {
	return nil, errors.New("not scripted")
}

func (*discoveryScript) Renew(context.Context, credential.LeaseOperation) (credential.IssueResult, error) {
	return nil, errors.New("not scripted")
}

func (*discoveryScript) Revoke(context.Context, credential.LeaseOperation) (credential.Observation, error) {
	return credential.Observation{}, errors.New("not scripted")
}

// then is what the issuer answers from now on.
func (c *discoveryScript) then(answer func(context.Context) ([]credential.Candidate, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answer = answer
}

// count is how many asks reached the issuer.
func (c *discoveryScript) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asks
}

// heldAnswer is an answer that waits for the test to let it, or for the ask to end, and says that it waits, with the context of the ask.
// A stubborn one does not notice that its ask ended, as a plugin does not that goes on with a call that was cancelled.
type heldAnswer struct {
	candidates []credential.Candidate
	failure    error
	stubborn   bool
	entered    chan context.Context
	release    chan struct{}
	once       sync.Once
}

func newHeldAnswer(candidates []credential.Candidate, failure error) *heldAnswer {
	return &heldAnswer{candidates: candidates, failure: failure, entered: make(chan context.Context, 64), release: make(chan struct{})}
}

func (h *heldAnswer) answer(ctx context.Context) ([]credential.Candidate, error) {
	h.entered <- ctx
	if h.stubborn {
		<-h.release
		return h.candidates, h.failure
	}
	select {
	case <-h.release:
		return h.candidates, h.failure
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (h *heldAnswer) let() { h.once.Do(func() { close(h.release) }) }

// expiring is the context of an ask that the test ends as its deadline would: it says that the deadline passed, and not that it was
// cancelled. The deadline is the host's own (IssuedCredentials.bound), so that a test releases a hanging issuer at it without waiting.
type expiring struct {
	context.Context
	passed atomic.Bool
	end    context.CancelFunc
}

func newExpiring(parent context.Context) *expiring {
	inner, end := context.WithCancel(parent)
	return &expiring{Context: inner, end: end}
}

func (c *expiring) Err() error {
	if c.passed.Load() {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

// pass makes the deadline pass: whoever sees the context ended sees why.
func (c *expiring) pass() {
	c.passed.Store(true)
	c.end()
}

// realIssuer is an issuer plugin written with the SDK, mounted in this process behind the SDK's own client with real sockets,
// negotiation and admission (credentialtest.Mount): what it does when it is asked for its candidates is what the SDK's client says
// of it to the host.
type realIssuer struct {
	mu      sync.Mutex
	ask     func(ctx context.Context) ([]credential.Candidate, error)
	harness *credentialtest.Harness
}

func mountRealIssuer(t *testing.T) *realIssuer {
	t.Helper()
	r := &realIssuer{}
	r.harness = credentialtest.Mount(t, issuerOne, credential.PluginOpts{
		Issuers: []credential.Issuer{{
			ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
			Discover: func(ctx context.Context) ([]credential.Candidate, error) {
				r.mu.Lock()
				ask := r.ask
				r.mu.Unlock()
				return ask(ctx)
			},
			Issue: func(context.Context, credential.IssueRequest) (credential.IssueResult, error) {
				return nil, errors.New("not asked")
			},
		}},
	})
	return r
}

// behaves is what the plugin does when it is asked for its candidates from now on.
func (r *realIssuer) behaves(ask func(context.Context) ([]credential.Candidate, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ask = ask
}

func (r *realIssuer) Discover(ctx context.Context, issuer string) ([]credential.Candidate, error) {
	return r.harness.Discover(ctx, issuer)
}

func (*realIssuer) Issue(context.Context, credential.IssueRequest) (credential.IssueResult, error) {
	return nil, errors.New("not asked")
}

func (*realIssuer) Renew(context.Context, credential.LeaseOperation) (credential.IssueResult, error) {
	return nil, errors.New("not asked")
}

func (*realIssuer) Revoke(context.Context, credential.LeaseOperation) (credential.Observation, error) {
	return credential.Observation{}, errors.New("not scripted")
}

// candidatesAnswer is what the listing of an issuer's candidates answered.
type candidatesAnswer struct {
	candidates []CredentialCandidate
	err        error
}

// listAsync lists the candidates of the issuer of the host, and answers on the channel.
func (f *issuedService) listAsync(ctx context.Context) <-chan candidatesAnswer {
	answered := make(chan candidatesAnswer, 1)
	go func() {
		candidates, err := f.service.ListCredentialCandidates(ctx, issuerOne, "k8s")
		answered <- candidatesAnswer{candidates: candidates, err: err}
	}()
	return answered
}

// waiting is how many callers wait for the ask of the issuer that is under way, as the bind of its plugin has it now.
func (f *issuedService) waiting(plugin, issuer string) int {
	issued := f.pm.IssuedCredentials()
	process, _ := issued.processOf(plugin)
	issued.asking.Lock()
	defer issued.asking.Unlock()
	if asked, underway := issued.asked[discoveryKey{plugin: plugin, issuer: issuer, generation: process.generation}]; underway {
		return asked.waiting
	}
	return 0
}

// awaitWaiting waits until the callers are waiting for the ask of the issuer.
func (f *issuedService) awaitWaiting(t *testing.T, plugin, issuer string, callers int) {
	t.Helper()
	require.Eventually(t, func() bool { return f.waiting(plugin, issuer) == callers }, issuedBackstop, time.Millisecond,
		"every caller waits for the ask")
}

// rebind makes the plugin's bind another one, as the load of the plugin again does.
func (f *issuedService) rebind(plugin string) {
	f.t.Helper()
	b := &f.pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	process, bound := b.processes[plugin]
	require.True(f.t, bound)
	process.generation += "-again"
	b.processes[plugin] = process
}

// unbind makes the plugin have no bind, as its unload does.
func (f *issuedService) unbind(plugin string) {
	f.t.Helper()
	b := &f.pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.processes, plugin)
}

func keysOf(candidates []CredentialCandidate) []string {
	keys := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		keys = append(keys, candidate.Key)
	}
	return keys
}

// wordsOfCode is the words that the code has, which are those of a reason or of a refusal of its own: the code has a row of its own.
func wordsOfCode(t *testing.T, code string) credentialText {
	t.Helper()
	for _, words := range issuedReasonWords() {
		if words.code == code {
			return words
		}
	}
	words := otherWords(code)
	require.Equal(t, code, words.code, "the code has words of its own")
	return words
}

// rendered is every rendering of the error and of each error that it wraps.
func rendered(err error) string {
	var out strings.Builder
	for e := err; e != nil; e = errors.Unwrap(e) {
		fmt.Fprintf(&out, "%v|%+v|%#v|%s|", e, e, e, e.Error())
	}
	return out.String()
}

// requireTold requires that the error is told as the code is, in its class, status and words, and that nothing that the issuer said is in
// it, in any rendering of it or of what it wraps.
func requireTold(t *testing.T, err error, code string) {
	t.Helper()
	want := wordsOfCode(t, code)
	app := asAppError(t, err)
	require.Equal(t, want.code, app.Code)
	require.Equal(t, want.kind, app.Type)
	require.Equal(t, want.status, app.Status)
	require.Equal(t, want.title, app.Title)
	require.Equal(t, want.detail, app.Detail)
	require.NotContains(t, rendered(err), askCanary, "nothing that the issuer said is in what is told")
}

// requireAskRefused requires that the listing of the issuer's candidates and the creation of a recipe of one of them are both refused with
// the code, and that nothing came of either: nothing was written, and nobody was told.
func (f *issuedService) requireAskRefused(t *testing.T, code string) {
	t.Helper()
	_, listErr := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")
	requireTold(t, listErr, code)
	_, createErr := f.service.CreateIssuedCredential(t.Context(), issuedRequest("ttl60s"))
	requireTold(t, createErr, code)
	recipes, err := f.service.ListCredentials(t.Context())
	require.NoError(t, err)
	require.Empty(t, recipes, "nothing was written")
	require.Empty(t, f.events.names(), "and nobody was told")
}

func TestAPluginBuiltWithTheSDKIsAskedForItsCandidatesOverItsRealWireAndTheyAreListedAndMadeIntoARecipe(t *testing.T) {
	f := newIssuedService(t)
	plugin := mountRealIssuer(t)
	f.withIssuer(issuerOne, plugin)
	plugin.behaves(func(context.Context) ([]credential.Candidate, error) {
		return []credential.Candidate{
			{Key: "ttl60s", Metadata: credential.Metadata{Type: credential.TypeBearer, IdentityLabel: "a short lived token", Provenance: "the fake"}},
			{Key: "admin", Metadata: credential.Metadata{
				Type: credential.TypeBearer, IdentityLabel: "the admin", Provenance: "role/admin",
				PrivilegeTier: &credential.PrivilegeTier{Scale: "role", Ordinal: 9},
				TargetClaims:  []credential.Claim{{Kind: credential.ClaimOrigin, Value: "https://cluster.example"}},
			}},
		}, nil
	})

	candidates, err := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")

	require.NoError(t, err)
	require.Equal(t, []CredentialCandidate{
		{Key: "ttl60s", Type: credential.TypeBearer, IdentityLabel: "a short lived token", Provenance: "the fake", PrivilegeTier: nil, TargetClaims: []CredentialTargetClaim{}},
		{
			Key: "admin", Type: credential.TypeBearer, IdentityLabel: "the admin", Provenance: "role/admin",
			PrivilegeTier: &CredentialPrivilegeTier{Scale: "role", Ordinal: 9},
			TargetClaims:  []CredentialTargetClaim{{Kind: credential.ClaimOrigin, Value: "https://cluster.example"}},
		},
	}, candidates)
	made, err := f.service.CreateIssuedCredential(t.Context(), issuedRequest("admin"))
	require.NoError(t, err)
	require.Equal(t, "admin", made.Issued.Parameters.Candidate)
	_, err = f.service.CreateIssuedCredential(t.Context(), issuedRequest("not-offered"))
	requireTold(t, err, "CREDENTIAL_CANDIDATE_INVALID")
}

// What a plugin written with the SDK does when it is asked for its candidates, and what the host tells of it. The SDK checks the answer of
// the plugin before it sends it (a label over 256 bytes, text that is not printable, a key over 128 bytes, more than 128 candidates or 32
// claims, a candidate of another type), and the host is told the class data loss of an answer that was refused there: the class that its
// own client gives a reply that it cannot accept, and which no error that the issuer returns has. The plugin's own errors are told as its
// failure, or as the access that it needs, by the class or the reason that they carry.
func TestEveryWayThatAPluginBuiltWithTheSDKCanFailWhenAskedForItsCandidatesIsToldTruthfully(t *testing.T) {
	f := newIssuedService(t)
	plugin := mountRealIssuer(t)
	f.withIssuer(issuerOne, plugin)
	good := credential.Candidate{Key: "ttl60s", Metadata: credential.Metadata{Type: credential.TypeBearer, IdentityLabel: "a token"}}
	offers := func(edit func(*credential.Candidate)) func(context.Context) ([]credential.Candidate, error) {
		return func(context.Context) ([]credential.Candidate, error) {
			candidate := good
			edit(&candidate)
			return []credential.Candidate{candidate}, nil
		}
	}
	fails := func(err error) func(context.Context) ([]credential.Candidate, error) {
		return func(context.Context) ([]credential.Candidate, error) { return nil, err }
	}
	claims := func(count int, value string) []credential.Claim {
		claims := make([]credential.Claim, 0, count)
		for i := range count {
			claims = append(claims, credential.Claim{Kind: credential.ClaimOrigin, Value: fmt.Sprintf("https://c%d.%s", i, value)})
		}
		return claims
	}
	for _, tc := range []struct {
		name string
		ask  func(context.Context) ([]credential.Candidate, error)
		code string
	}{
		{"it returns an error of its own", fails(errors.New("the vault is sealed: " + askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"it says that access is to be granted", fails(&credential.FailureError{Kind: credential.ErrAccessRequired}), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"it says that a person is to sign in", fails(&credential.FailureError{Kind: credential.ErrInteractionRequired}), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"it says that a credential is required", fails(&credential.FailureError{Kind: credential.ErrCredentialRequired}), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{
			"it says that a credential is required, of a slot that it does not declare",
			fails(&credential.FailureError{Kind: credential.ErrCredentialRequired, Slot: "input"}), "CREDENTIAL_ISSUER_ACCESS_REQUIRED",
		},
		{"its upstream denies it", fails(status.Error(codes.PermissionDenied, askCanary)), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"its upstream does not know it", fails(status.Error(codes.Unauthenticated, askCanary)), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"its upstream is unavailable", fails(status.Error(codes.Unavailable, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"its upstream has no more to give", fails(status.Error(codes.ResourceExhausted, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"its own deadline passes", fails(fmt.Errorf("%w: %s", context.DeadlineExceeded, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"it gives up of itself", fails(fmt.Errorf("%w: %s", context.Canceled, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"it refuses the question", fails(credential.ErrInvalidParameters), "CREDENTIAL_ISSUER_FAILED"},
		{"it sends a label of more than 256 bytes", offers(func(c *credential.Candidate) { c.Metadata.IdentityLabel = strings.Repeat("a", 257) }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a label that is not printable", offers(func(c *credential.Candidate) { c.Metadata.IdentityLabel = "a\x00b" }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a provenance of more than 256 bytes", offers(func(c *credential.Candidate) { c.Metadata.Provenance = strings.Repeat("p", 257) }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a key that is not printable", offers(func(c *credential.Candidate) { c.Key = "a\x00b" }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a key of more than 128 bytes", offers(func(c *credential.Candidate) { c.Key = strings.Repeat("k", 129) }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a key that is empty", offers(func(c *credential.Candidate) { c.Key = "" }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a candidate of another type", offers(func(c *credential.Candidate) { c.Metadata.Type = credential.TypeBasic }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends more than 32 claims", offers(func(c *credential.Candidate) { c.Metadata.TargetClaims = claims(33, "example") }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"it sends a claim of more than 512 bytes", offers(func(c *credential.Candidate) { c.Metadata.TargetClaims = claims(1, strings.Repeat("a", 600)) }), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{
			"it sends more than 128 candidates",
			func(context.Context) ([]credential.Candidate, error) {
				many := make([]credential.Candidate, 0, 129)
				for i := range 129 {
					candidate := good
					candidate.Key = fmt.Sprintf("key-%d", i)
					many = append(many, candidate)
				}
				return many, nil
			},
			"CREDENTIAL_ISSUER_ANSWER_INVALID",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plugin.behaves(tc.ask)

			f.requireAskRefused(t, tc.code)
		})
	}
}

// What the client of a plugin can say of an ask that the SDK's own does not for a plugin that it builds, and what the host knows of the
// plugin's bind when it says it. The classes are the ones that the client reduces every failure to; nothing of what the plugin said is
// read, and nothing of it is told.
func TestEveryClassThatTheClientOfAnIssuerPluginCanEndAnAskInIsToldTruthfully(t *testing.T) {
	fail := func(err error) func(*issuedService, context.Context) ([]credential.Candidate, error) {
		return func(*issuedService, context.Context) ([]credential.Candidate, error) { return nil, err }
	}
	for _, tc := range []struct {
		name string
		ask  func(f *issuedService, ctx context.Context) ([]credential.Candidate, error)
		code string
	}{
		{"the client refused the answer as invalid", fail(status.Error(codes.DataLoss, askCanary)), "CREDENTIAL_ISSUER_ANSWER_INVALID"},
		{"the plugin does not declare the issuer", fail(status.Error(codes.NotFound, askCanary)), "CREDENTIAL_ISSUER_INVALID"},
		{"the plugin does not have the call", fail(status.Error(codes.Unimplemented, askCanary)), "CREDENTIAL_ISSUER_INVALID"},
		{"the client has no inventory pinned", fail(status.Error(codes.FailedPrecondition, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"the answer was more than a frame holds", fail(status.Error(codes.ResourceExhausted, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"access is required, as a failure that is not the SDK's", fail(credential.ErrAccessRequired), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"a sign-in is required, as a failure that is not the SDK's", fail(credential.ErrInteractionRequired), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"the call is denied", fail(status.Error(codes.PermissionDenied, askCanary)), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"the call is not authenticated", fail(status.Error(codes.Unauthenticated, askCanary)), "CREDENTIAL_ISSUER_ACCESS_REQUIRED"},
		{"the failure is one that no class says", fail(errors.New(askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{"the plugin is unavailable and its bind is there", fail(status.Error(codes.Unavailable, askCanary)), "CREDENTIAL_ISSUER_FAILED"},
		{
			"the plugin is unavailable and its bind is gone",
			func(f *issuedService, _ context.Context) ([]credential.Candidate, error) {
				f.unbind(issuerOne)
				return nil, status.Error(codes.Unavailable, askCanary)
			},
			"CREDENTIAL_ISSUER_NOT_RUNNING",
		},
		{
			"the plugin fails and its bind is another's now",
			func(f *issuedService, _ context.Context) ([]credential.Candidate, error) {
				f.rebind(issuerOne)
				return nil, errors.New(askCanary)
			},
			"CREDENTIAL_ISSUER_NOT_RUNNING",
		},
		{
			"the plugin's client panics",
			func(*issuedService, context.Context) ([]credential.Candidate, error) { panic(askCanary) },
			"CREDENTIAL_ISSUER_FAILED",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIssuedService(t)
			f.withIssuer(issuerOne, &discoveryScript{answer: func(ctx context.Context) ([]credential.Candidate, error) { return tc.ask(f, ctx) }})

			f.requireAskRefused(t, tc.code)
		})
	}
}

func TestAPluginThatDoesNotRunHasNoCandidatesAskedForAndIsToldAsNotRunning(t *testing.T) {
	for name, arrange := range map[string]func(f *issuedService){
		"it is unloaded":                     func(f *issuedService) { require.NoError(f.t, f.pm.UnloadPlugin(issuerOne)) },
		"its bind has no client for issuers": func(f *issuedService) { f.withIssuer(issuerOne, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedService(t)
			asked := &discoveryScript{answer: func(context.Context) ([]credential.Candidate, error) {
				return candidatesOf(credential.TypeBearer, "ttl60s"), nil
			}}
			f.withIssuer(issuerOne, asked)
			arrange(f)

			f.requireAskRefused(t, "CREDENTIAL_ISSUER_NOT_RUNNING")

			require.Zero(t, asked.count(), "nothing was asked of it")
		})
	}
}

// A call that panics is the plugin's failure, told as one, and the host says so in its log with the call, the plugin and a fixed reason:
// what was raised may hold what the issuer made, and is nowhere. The host goes on: the ask is over, and the next one is made.
func TestAnAskWhoseCallPanicsIsAFailureOfThePluginAndTheLogSaysNothingOfWhatWasRaised(t *testing.T) {
	f := newIssuedService(t)
	logs := &rawLogs{}
	f.records.logger = logging.New(logging.Config{Name: "omniview", Backend: logs, Level: logging.NewLevelController(logging.LevelDebug)})
	script := &discoveryScript{answer: func(context.Context) ([]credential.Candidate, error) { panic(askCanary) }}
	f.withIssuer(issuerOne, script)

	_, err := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")

	requireTold(t, err, "CREDENTIAL_ISSUER_FAILED")
	var panics []string
	for _, line := range logs.rendered() {
		require.NotContains(t, line, askCanary, "nothing that was raised is in the log")
		if strings.Contains(line, issuerPanicked) {
			panics = append(panics, line)
		}
	}
	require.Len(t, panics, 1, "the panic is said once")
	require.Contains(t, panics[0], "discover")
	require.Contains(t, panics[0], issuerOne)
	require.Zero(t, f.waiting(issuerOne, "k8s"), "the ask is over")

	script.then(func(context.Context) ([]credential.Candidate, error) {
		return candidatesOf(credential.TypeBearer, "ttl60s"), nil
	})
	candidates, err := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")
	require.NoError(t, err, "and the next ask is made")
	require.Equal(t, []string{"ttl60s"}, keysOf(candidates))
}

// An ask has a deadline of ten seconds from when it is made, whichever caller makes it and however the caller asks: the context that the
// issuer's call is given ends then, and not before and not after. The bounds are the clock before the ask was made and after it was
// answered, so that nothing here depends on how long anything took.
func TestAnAskOfAnIssuerForItsCandidatesHasADeadlineOfTenSecondsFromWhenItIsMade(t *testing.T) {
	for name, ask := range map[string]func(f *issuedService) error{
		"when the candidates are listed": func(f *issuedService) error {
			_, err := f.service.ListCredentialCandidates(f.t.Context(), issuerOne, "k8s")
			return err
		},
		"when a recipe is made": func(f *issuedService) error {
			_, err := f.service.CreateIssuedCredential(f.t.Context(), issuedRequest("ttl60s"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedService(t)
			type bounded struct {
				at  time.Time
				set bool
			}
			deadlines := make(chan bounded, 1)
			f.withIssuer(issuerOne, &discoveryScript{answer: func(ctx context.Context) ([]credential.Candidate, error) {
				at, set := ctx.Deadline()
				deadlines <- bounded{at: at, set: set}
				return candidatesOf(credential.TypeBearer, "ttl60s"), nil
			}})

			before := time.Now()
			require.NoError(t, ask(f))
			after := time.Now()

			deadline := receive(t, deadlines, "the context of the ask")
			require.True(t, deadline.set, "the ask has a deadline")
			require.False(t, deadline.at.Before(before.Add(10*time.Second)), "which is not before ten seconds from when it was made")
			require.False(t, deadline.at.After(after.Add(10*time.Second)), "and not after")
		})
	}
}

// An issuer that never answers is released at the deadline of the ask, and so is its call to the plugin, which is the plugin's own context
// there: the SDK's client ends the call, and the plugin sees it end. The deadline is made to pass by the test, and the caller is told that
// it did.
func TestAnIssuerThatNeverAnswersIsLeftAtTheDeadlineOfTheAskAndTheCallToItIsEnded(t *testing.T) {
	f := newIssuedService(t)
	plugin := mountRealIssuer(t)
	f.withIssuer(issuerOne, plugin)
	hung := make(chan struct{}, 1)
	released := make(chan error, 1)
	plugin.behaves(func(ctx context.Context) ([]credential.Candidate, error) {
		hung <- struct{}{}
		<-ctx.Done()
		released <- ctx.Err()
		return nil, ctx.Err()
	})
	bounds := make(chan *expiring, 1)
	f.pm.IssuedCredentials().bound = func(ctx context.Context) (context.Context, context.CancelFunc) {
		bound := newExpiring(ctx)
		bounds <- bound
		return bound, bound.end
	}
	for name, ask := range map[string]func(context.Context) error{
		"when the candidates are listed": func(ctx context.Context) error {
			_, err := f.service.ListCredentialCandidates(ctx, issuerOne, "k8s")
			return err
		},
		"when a recipe is made": func(ctx context.Context) error {
			_, err := f.service.CreateIssuedCredential(ctx, issuedRequest("ttl60s"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			answered := make(chan error, 1)
			go func() { answered <- ask(t.Context()) }()
			bound := receive(t, bounds, "the ask is given its deadline")
			receive(t, hung, "the issuer is asked, and does not answer")

			bound.pass()

			requireTold(t, receive(t, answered, "the caller is answered"), "CREDENTIAL_TIMEOUT")
			require.Error(t, receive(t, released, "the plugin sees its call end"))
			require.Zero(t, f.waiting(issuerOne, "k8s"), "and the ask is over")
		})
	}
	recipes, err := f.service.ListCredentials(t.Context())
	require.NoError(t, err)
	require.Empty(t, recipes, "nothing was written")
}

func TestTheLastCallerThatGivesUpEndsTheCallToThePluginAndIsToldThatItGaveUp(t *testing.T) {
	f := newIssuedService(t)
	plugin := mountRealIssuer(t)
	f.withIssuer(issuerOne, plugin)
	hung := make(chan struct{}, 1)
	released := make(chan error, 1)
	plugin.behaves(func(ctx context.Context) ([]credential.Candidate, error) {
		hung <- struct{}{}
		<-ctx.Done()
		released <- ctx.Err()
		return nil, ctx.Err()
	})
	giveUp, cancel := context.WithCancel(t.Context())
	answered := f.listAsync(giveUp)
	receive(t, hung, "the issuer is asked, and does not answer")

	cancel()

	gaveUp := receive(t, answered, "the caller is answered")
	require.Equal(t, apperror.Cancelled().Type, asAppError(t, gaveUp.err).Type, "it is told that it gave up")
	require.Error(t, receive(t, released, "the plugin sees its call end"), "and nobody waits for the ask, so that it is ended")
	require.Zero(t, f.waiting(issuerOne, "k8s"))
}

// Callers that ask one issuer at once, for its candidates or to make a recipe of one of them, wait for one ask: the issuer is asked once,
// whatever the number of them, each is answered, and each has a list of its own. Nothing is kept once the answer is given: a caller that
// comes after it asks again.
func TestCallersThatAskOneIssuerForItsCandidatesAtOnceAreAnsweredByOneAsk(t *testing.T) {
	f := newIssuedService(t)
	held := newHeldAnswer(candidatesOf(credential.TypeBearer, "ttl60s", "ttl120s"), nil)
	script := &discoveryScript{answer: held.answer}
	f.withIssuer(issuerOne, script)
	const listers, creators = 30, 10
	listings := make(chan candidatesAnswer, listers)
	creations := make(chan error, creators)
	for range listers {
		go func() {
			candidates, err := f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")
			listings <- candidatesAnswer{candidates: candidates, err: err}
		}()
	}
	for i := range creators {
		go func() {
			_, err := f.service.CreateIssuedCredential(t.Context(), CreateIssuedCredentialRequest{
				IssuerPlugin: issuerOne, Issuer: "k8s", Label: fmt.Sprintf("the issued one, %d", i), Parameters: IssuedParameters{Candidate: "ttl60s"},
			})
			creations <- err
		}()
	}
	receive(t, held.entered, "the issuer is asked")
	f.awaitWaiting(t, issuerOne, "k8s", listers+creators)
	require.Equal(t, 1, script.count(), "the issuer is asked once for all of them")

	held.let()

	for range listers {
		answer := receive(t, listings, "a listing is answered")
		require.NoError(t, answer.err)
		require.Equal(t, []string{"ttl60s", "ttl120s"}, keysOf(answer.candidates))
	}
	for range creators {
		require.NoError(t, receive(t, creations, "a creation is answered"))
	}
	require.Equal(t, 1, script.count(), "and it was asked once for all of them")
	recipes, err := f.service.ListCredentials(t.Context())
	require.NoError(t, err)
	require.Len(t, recipes, creators, "every recipe was made")
	require.Zero(t, f.waiting(issuerOne, "k8s"), "and the ask is over")

	_, err = f.service.ListCredentialCandidates(t.Context(), issuerOne, "k8s")
	require.NoError(t, err)
	require.Equal(t, 2, script.count(), "the answer is not kept: a caller that comes after it asks again")
}

func TestEachCallerOfASharedAskIsGivenAListOfItsOwn(t *testing.T) {
	f := newIssuedService(t)
	held := newHeldAnswer(candidatesOf(credential.TypeBearer, "ttl60s", "ttl120s"), nil)
	f.withIssuer(issuerOne, &discoveryScript{answer: held.answer})
	issued := f.pm.IssuedCredentials()
	answers := make(chan []credential.Candidate, 2)
	for range 2 {
		go func() {
			candidates, err := issued.Candidates(t.Context(), issuerOne, "k8s")
			if err != nil {
				candidates = nil
			}
			answers <- candidates
		}()
	}
	receive(t, held.entered, "the issuer is asked")
	f.awaitWaiting(t, issuerOne, "k8s", 2)

	held.let()

	first, second := receive(t, answers, "a caller is answered"), receive(t, answers, "a caller is answered")
	require.Len(t, first, 2)
	require.Len(t, second, 2)
	first[0].Key = "changed by the first caller"
	require.Equal(t, "ttl60s", second[0].Key, "what one caller does to its list is not seen by another")
}

// An ask that fails is told to every caller that waits for it, as it is told to one: the same code, and nothing that the issuer said.
func TestAnAskThatFailsIsToldToEveryCallerThatWaitsForIt(t *testing.T) {
	f := newIssuedService(t)
	held := newHeldAnswer(nil, errors.New(askCanary))
	script := &discoveryScript{answer: held.answer}
	f.withIssuer(issuerOne, script)
	const callers = 8
	answers := make([]<-chan candidatesAnswer, 0, callers)
	for range callers {
		answers = append(answers, f.listAsync(t.Context()))
	}
	receive(t, held.entered, "the issuer is asked")
	f.awaitWaiting(t, issuerOne, "k8s", callers)

	held.let()

	for _, answered := range answers {
		answer := receive(t, answered, "a caller is answered")
		requireTold(t, answer.err, "CREDENTIAL_ISSUER_FAILED")
		require.Nil(t, answer.candidates)
	}
	require.Equal(t, 1, script.count(), "the issuer was asked once for all of them")
}

// An ask is of the issuer of one plugin, as one bind of the plugin has it: another issuer, and another bind of the same plugin (it was
// loaded again, and Create requires that the issuer that answered is the one that is bound), are asked for themselves.
func TestAsksOfDifferentIssuersAndOfDifferentBindsOfOnePluginAreNotShared(t *testing.T) {
	f := newIssuedService(t)
	f.install(issuerTwo, credential.Inventory{Issuers: []credential.IssuerDeclaration{{
		ID: "other", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
	}}})
	first := newHeldAnswer(candidatesOf(credential.TypeBearer, "from-the-first-bind"), nil)
	next := newHeldAnswer(candidatesOf(credential.TypeBearer, "from-the-next-bind"), nil)
	other := newHeldAnswer(candidatesOf(credential.TypeBearer, "from-the-other-issuer"), nil)
	script := &discoveryScript{answer: first.answer}
	otherScript := &discoveryScript{answer: other.answer}
	f.withIssuer(issuerOne, script)
	f.withIssuer(issuerTwo, otherScript)

	one := f.listAsync(t.Context())
	receive(t, first.entered, "the issuer of the first bind is asked")
	elsewhere := make(chan candidatesAnswer, 1)
	go func() {
		candidates, err := f.service.ListCredentialCandidates(t.Context(), issuerTwo, "other")
		elsewhere <- candidatesAnswer{candidates: candidates, err: err}
	}()
	receive(t, other.entered, "another issuer is asked for itself")

	f.rebind(issuerOne)
	script.then(next.answer)
	again := f.listAsync(t.Context())
	receive(t, next.entered, "the issuer of the next bind is asked for itself")

	require.Equal(t, 2, script.count())
	require.Equal(t, 1, otherScript.count())
	first.let()
	next.let()
	other.let()
	require.Equal(t, []string{"from-the-first-bind"}, keysOf(receive(t, one, "the first bind is answered").candidates))
	require.Equal(t, []string{"from-the-next-bind"}, keysOf(receive(t, again, "the next bind is answered").candidates))
	require.Equal(t, []string{"from-the-other-issuer"}, keysOf(receive(t, elsewhere, "the other issuer is answered").candidates))
}

// A caller that gives up is told so and leaves the ask to the callers that still wait for it, which are answered by it; the last one to
// give up ends the ask, and a caller that comes after asks again.
func TestACallerThatGivesUpLeavesTheAskToTheCallersThatStillWaitAndTheLastOneEndsIt(t *testing.T) {
	f := newIssuedService(t)
	held := newHeldAnswer(candidatesOf(credential.TypeBearer, "ttl60s"), nil)
	script := &discoveryScript{answer: held.answer}
	f.withIssuer(issuerOne, script)
	giveUp, cancel := context.WithCancel(t.Context())
	// The caller that gives up begins the ask, and the other comes after the issuer is asked: were it the other that began it, an ask that
	// ended with the caller that began it would go unseen.
	leaving := f.listAsync(giveUp)
	ask := receive(t, held.entered, "the issuer is asked for the caller that will give up")
	staying := f.listAsync(t.Context())
	f.awaitWaiting(t, issuerOne, "k8s", 2)

	cancel()

	left := receive(t, leaving, "the caller that gave up is answered")
	require.Equal(t, apperror.Cancelled().Type, asAppError(t, left.err).Type, "it is told that it gave up")
	require.NoError(t, ask.Err(), "the ask goes on for the caller that still waits")
	require.Equal(t, 1, f.waiting(issuerOne, "k8s"))
	held.let()
	stayed := receive(t, staying, "the caller that stayed is answered")
	require.NoError(t, stayed.err)
	require.Equal(t, []string{"ttl60s"}, keysOf(stayed.candidates))
	require.Equal(t, 1, script.count())

	// The plugin does not notice that the ask was ended: its call goes on. The last caller to give up ends the ask all the same, and a
	// caller that comes after begins another, and does not wait for one that nobody wants.
	lone := newHeldAnswer(candidatesOf(credential.TypeBearer, "ttl60s"), nil)
	lone.stubborn = true
	script.then(lone.answer)
	loneGivesUp, cancelLone := context.WithCancel(t.Context())
	alone := f.listAsync(loneGivesUp)
	loneAsk := receive(t, lone.entered, "the issuer is asked again")
	f.awaitWaiting(t, issuerOne, "k8s", 1)

	cancelLone()

	require.Equal(t, apperror.Cancelled().Type, asAppError(t, receive(t, alone, "the last caller is answered").err).Type)
	require.ErrorIs(t, loneAsk.Err(), context.Canceled, "the ask is ended: nobody waits for it")
	require.Zero(t, f.waiting(issuerOne, "k8s"), "and nobody can join it")
	next := newHeldAnswer(candidatesOf(credential.TypeBearer, "ttl120s"), nil)
	script.then(next.answer)
	after := f.listAsync(t.Context())
	receive(t, next.entered, "a caller that comes after asks again")
	lone.let()
	next.let()
	require.Equal(t, []string{"ttl120s"}, keysOf(receive(t, after, "that caller is answered").candidates))
	require.Equal(t, 3, script.count())
}

// An issuer plugin that runs and no longer offers the issuer, or offers it as one that the host does not serve for the type, is one that
// the credential cannot be asked of, and the credential says so, as it does for a plugin that does not run; the lease that the host holds
// is served until it ends, and the credential is asked of again as soon as the plugin offers the issuer.
func TestAnIssuedCredentialWhoseIssuerPluginRunsButDoesNotOfferTheIssuerAnyMoreIsToldAsUnavailable(t *testing.T) {
	offered := credential.Inventory{Issuers: []credential.IssuerDeclaration{{ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound}}}
	for name, inventory := range map[string]credential.Inventory{
		"it declares no issuer": {},
		"it declares the issuer for another type": {Issuers: []credential.IssuerDeclaration{{
			ID: "k8s", Produces: credential.TypeBasic, Revocation: credential.TTLBound,
		}}},
		"it declares the issuer as one that needs an input": {Issuers: []credential.IssuerDeclaration{{
			ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.TTLBound,
			Requires: []credential.Slot{{Name: "input", Accepts: []string{credential.TypeBasic}}},
		}}},
		"it declares the issuer as one that revokes and verifies": {Issuers: []credential.IssuerDeclaration{{
			ID: "k8s", Produces: credential.TypeBearer, Revocation: credential.Verified, Revokes: true, Observes: true,
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIssuedService(t)
			id := f.issue("ttl60s").ID
			f.issuing()
			require.NoError(t, f.takeLease(id))
			served := f.leaseState(id)
			require.Equal(t, IssuedLeaseActive, served.State)
			reload := func(declared credential.Inventory) {
				require.NoError(t, f.pm.UnloadPlugin(issuerOne))
				f.fakes[issuerOne] = &credentialClientFake{inventory: declared}
				f.load(issuerOne)
				f.withIssuer(issuerOne, f.client)
			}

			reload(inventory)

			lease := f.leaseState(id)
			require.Equal(t, IssuedLeaseIssuerUnavailable, lease.State, "the plugin runs, and the credential cannot be asked of it")
			require.Equal(t, served.Expires, lease.Expires, "and the lease that the host holds is served until it ends")
			listed, err := f.service.ListCredentials(t.Context())
			require.NoError(t, err)
			require.Equal(t, CredentialReady, listed[0].Status, "which is not a credential that needs a person")

			reload(offered)

			require.Equal(t, IssuedLeaseActive, f.leaseState(id).State, "it is asked of again when the plugin offers the issuer")
		})
	}
}

// A caller that gave up before it asked begins no ask, whichever way it asks: it is told that it gave up, and the issuer is left alone.
func TestACallerThatHasGivenUpAlreadyBeginsNoAskOfTheIssuer(t *testing.T) {
	f := newIssuedService(t)
	script := &discoveryScript{answer: func(context.Context) ([]credential.Candidate, error) {
		return candidatesOf(credential.TypeBearer, "ttl60s"), nil
	}}
	f.withIssuer(issuerOne, script)
	var begun atomic.Int32
	f.pm.IssuedCredentials().bound = func(ctx context.Context) (context.Context, context.CancelFunc) {
		begun.Add(1)
		return boundDiscovery(ctx)
	}
	gaveUp, cancel := context.WithCancel(t.Context())
	cancel()

	_, listErr := f.service.ListCredentialCandidates(gaveUp, issuerOne, "k8s")
	_, createErr := f.service.CreateIssuedCredential(gaveUp, issuedRequest("ttl60s"))

	require.Equal(t, apperror.Cancelled().Type, asAppError(t, listErr).Type)
	require.Equal(t, apperror.Cancelled().Type, asAppError(t, createErr).Type)
	require.Zero(t, begun.Load(), "no ask was begun")
	require.Zero(t, script.count(), "and the issuer was not asked")
}
