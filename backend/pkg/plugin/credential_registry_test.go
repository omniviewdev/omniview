package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// The credential registry (package credentialhost) as the callback service of a real bind: a plugin process of
// credentialModeSources, made through the production createBackend and bound by hand to a Generation over a lease source of
// these tests, so that what the registry is checked against is what the SDK's own adapter enforces; and, with the SDK's
// client faked, the wiring of the registry into the bind and into its retirement. In production nothing creates a binding
// yet and no lease source is wired, so every call of a bound plugin is refused.

const (
	// The canaries of these tests: what a lease source or a plugin puts where it must not come out. None is a secret
	// shape, so that the host's redactors leave them alone and their absence says something.
	registryCanaryMaterial = "registry-canary-material-3d9a"
	registryCanaryHandle   = "registry-canary-handle-71f0"
	registryCanarySource   = "registry-canary-source-error-c5e2"
)

// registryGate parks the first caller that passes it until the test lets it go, and says that it is parked. A later
// caller passes at once, so that a fence that is missing shows as a failed assertion, not as a second caller parked behind
// the first.
type registryGate struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	parked  atomic.Bool
}

func newRegistryGate() *registryGate {
	return &registryGate{entered: make(chan struct{}, 1), release: make(chan struct{}), once: sync.Once{}}
}

func (g *registryGate) pass() {
	if !g.parked.CompareAndSwap(false, true) {
		return
	}
	g.entered <- struct{}{}
	<-g.release
}

func (g *registryGate) open() { g.once.Do(func() { close(g.release) }) }

// receive waits for what a test arranged for. The time it gives is only the backstop that fails the test.
func receive[T any](t *testing.T, answer <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-answer:
		return v
	case <-time.After(30 * time.Second):
		require.FailNow(t, "nothing came of: "+what)
	}
	var none T
	return none
}

// bookedLease is a credential of the lease book: its current lease, and who watches it.
type bookedLease struct {
	revision uint64
	handle   []byte
	secret   []byte
	status   credential.ReplacementStatus
	subs     []*bookedSubscription
	rejected []uint64
}

type bookedSubscription struct {
	notify func(credential.Replacement)
	open   bool
}

// leaseBook is the lease source of these tests: credentials that hold a lease each, in memory, with a count of what is asked
// of it and the bytes of the material of every lease it makes, for a test to look at. It owns each lease it makes: it wipes
// it when the lease is given back (Release), or itself when the call that made it fails.
type leaseBook struct {
	mu          sync.Mutex
	credentials map[credentialhost.CredentialID]*bookedLease
	faults      map[credentialhost.CredentialID]error
	handed      [][]byte
	leases      int
	rejects     int
	open        int
	// released is how many times the lease whose material starts at that byte was given back, releases how many leases were
	// given back in all, and intact how many of those still had their material when they were given back.
	released map[*byte]int
	releases int
	intact   int
	// requesters is who the source was asked for, by whom, and how often.
	requesters map[leaseAsker]int
	// leaseGate, when set, parks the first Lease after it has made its lease.
	leaseGate *registryGate
}

func newLeaseBook() *leaseBook {
	return &leaseBook{
		credentials: make(map[credentialhost.CredentialID]*bookedLease),
		faults:      make(map[credentialhost.CredentialID]error),
		released:    make(map[*byte]int),
		requesters:  make(map[leaseAsker]int),
	}
}

func (b *leaseBook) set(id credentialhost.CredentialID, revision uint64, handle, secret string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.credentials[id] = &bookedLease{
		revision: revision, handle: []byte(handle), secret: []byte(secret), status: credential.StatusActive,
	}
}

// replace makes the next lease of a credential and tells its watchers.
func (b *leaseBook) replace(id credentialhost.CredentialID, handle, secret string) uint64 {
	return b.advance(id, func(c *bookedLease) { c.handle, c.secret = []byte(handle), []byte(secret) })
}

// withdraw changes the status of a credential, which is a new revision, and tells its watchers.
func (b *leaseBook) withdraw(id credentialhost.CredentialID, status credential.ReplacementStatus) uint64 {
	return b.advance(id, func(c *bookedLease) { c.status = status })
}

func (b *leaseBook) advance(id credentialhost.CredentialID, change func(*bookedLease)) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.credentials[id]
	c.revision++
	change(c)
	// Making the revision and telling the watchers are one step, so that advances that overlap are told in the order of
	// their revisions: notify never blocks and never calls into the source, so it may be called with the lock held.
	for _, sub := range c.subs {
		if sub.open {
			sub.notify(credential.Replacement{Revision: c.revision, Status: c.status})
		}
	}
	return c.revision
}

func (b *leaseBook) Lease(_ context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credential.Lease, error) {
	b.mu.Lock()
	b.leases++
	b.requesters[leaseAsker{plugin: who.Plugin, connection: who.Connection, slot: who.Slot}]++
	c, fault, gate := b.credentials[id], b.faults[id], b.leaseGate
	var lease credential.Lease
	if c != nil {
		secret := bytes.Clone(c.secret)
		b.handed = append(b.handed, secret)
		lease = credential.Lease{
			Type: credentialPluginID + ".token/v1", Issuer: credential.IssuerRef{Plugin: "issuer-plugin", Issuer: "issuer"},
			Handle: bytes.Clone(c.handle), Revision: c.revision, Expiry: credential.Static(), Revocation: credential.TTLBound,
			Material: credential.Material{"token": secret},
		}
	}
	b.mu.Unlock()
	if gate != nil {
		gate.pass()
	}
	switch {
	case fault != nil:
		lease.Wipe()
		return credential.Lease{}, fault
	case c == nil:
		return credential.Lease{}, credentialhost.ErrNotConfigured
	default:
		return lease, nil
	}
}

// Release is given a lease back: it counts it, by the bytes of its material, notes whether anybody wiped it before, and wipes
// it.
func (b *leaseBook) Release(lease credential.Lease) {
	b.mu.Lock()
	b.releases++
	if token := lease.Material["token"]; len(token) > 0 {
		b.released[&token[0]]++
		if !allZero(token) {
			b.intact++
		}
	}
	b.mu.Unlock()
	lease.Wipe()
}

// givenBackIntact is how many of the leases that were given back had their material still: the source is the one that wipes.
func (b *leaseBook) givenBackIntact() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.intact
}

// givenBack is how many leases were given back, and the most that any one lease was given back: one lease is given back once.
func (b *leaseBook) givenBack() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	most := 0
	for _, count := range b.released {
		most = max(most, count)
	}
	return b.releases, most
}

func (b *leaseBook) Current(_ context.Context, _ credentialhost.Requester, id credentialhost.CredentialID) (credentialhost.LeaseIdentity, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.credentials[id]
	if c == nil {
		return credentialhost.LeaseIdentity{}, false
	}
	return credentialhost.LeaseIdentity{Revision: c.revision, HandleDigest: sha256.Sum256(c.handle)}, true
}

func (b *leaseBook) Reject(_ context.Context, _ credentialhost.Requester, id credentialhost.CredentialID, handle []byte, revision uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rejects++
	if c := b.credentials[id]; c != nil && c.revision == revision && bytes.Equal(c.handle, handle) {
		c.rejected = append(c.rejected, revision)
	}
	return nil
}

func (b *leaseBook) Subscribe(
	_ context.Context, _ credentialhost.Requester, id credentialhost.CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.credentials[id]
	if c == nil {
		return credential.Replacement{}, nil, credentialhost.ErrNotConfigured
	}
	sub := &bookedSubscription{notify: notify, open: true}
	c.subs = append(c.subs, sub)
	b.open++
	return credential.Replacement{Revision: c.revision, Status: c.status}, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if sub.open {
			sub.open = false
			b.open--
		}
	}, nil
}

func (b *leaseBook) subscriptions() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.open
}

// rejections is how many rejections the source was told of, and which revisions of a credential they evicted.
func (b *leaseBook) rejections(id credentialhost.CredentialID) (int, []uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rejects, append([]uint64(nil), b.credentials[id].rejected...)
}

// made is how many leases the source was asked for.
func (b *leaseBook) made() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.leases
}

// askers is who the source was asked for.
func (b *leaseBook) askers() []credentialhost.Requester {
	b.mu.Lock()
	defer b.mu.Unlock()
	var asked []credentialhost.Requester
	for who := range b.requesters {
		asked = append(asked, credentialhost.Requester{Plugin: who.plugin, Connection: who.connection, Slot: who.slot})
	}
	return asked
}

// leaseAsker is who a call of the lease book is made for: a Requester without the target that a call reports, which is a slice and so no
// key of a map.
type leaseAsker struct{ plugin, connection, slot string }

// material is the bytes of the material of the lease made nth.
func (b *leaseBook) material(n int) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.handed[n]
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

var _ credentialhost.LeaseSource = (*leaseBook)(nil)

// countingService is the callback service of a bind with a count of the calls that reached it, to say which ones did. It
// forwards the release of a lease, as a service that wraps the registry must or the SDK never calls it.
type countingService struct {
	credential.HostService
	gets, invalidations, watches, prompts, releases atomic.Int32
	// readerGate, when set, holds the reader of every watch it is given until the test lets it read, which is what a
	// plugin that does not read does to the adapter's own queue.
	readerGate chan struct{}
	// afterRelease, when set, runs in ReleaseLease once the lease was given back: the SDK has read the host's value and
	// copied what it sends, and has not published the reply yet, which is where a test holds a reply that the registry
	// returned. It is guarded by mu.
	mu           sync.Mutex
	afterRelease func()
}

func (s *countingService) calls() int32 {
	return s.gets.Load() + s.invalidations.Load() + s.watches.Load() + s.prompts.Load()
}

func (s *countingService) Get(ctx context.Context, ref []byte, target []credential.Claim) (credential.Lease, error) {
	s.gets.Add(1)
	return s.HostService.Get(ctx, ref, target)
}

func (s *countingService) Invalidate(ctx context.Context, ref, handle []byte, revision uint64, reason credential.RejectionReason) error {
	s.invalidations.Add(1)
	return s.HostService.Invalidate(ctx, ref, handle, revision, reason)
}

func (s *countingService) Watch(ctx context.Context, ref []byte, target []credential.Claim) (credential.Replacement, credential.ReplacementStream, error) {
	s.watches.Add(1)
	first, stream, err := s.HostService.Watch(ctx, ref, target)
	if err != nil || s.readerGate == nil {
		return first, stream, err
	}
	return first, heldStream{ReplacementStream: stream, gate: s.readerGate}, nil
}

func (s *countingService) Prompt(ctx context.Context, operation string, prompt credential.Prompt) (credential.PromptDisposition, error) {
	s.prompts.Add(1)
	return s.HostService.Prompt(ctx, operation, prompt)
}

func (s *countingService) ReleaseLease(lease credential.Lease) {
	s.releases.Add(1)
	if releaser, releases := s.HostService.(credential.LeaseReleaser); releases {
		releaser.ReleaseLease(lease)
	}
	s.mu.Lock()
	after := s.afterRelease
	s.mu.Unlock()
	if after != nil {
		after()
	}
}

// holdReleases makes the releases of the leases that follow run hold once the lease was given back, which a test does to
// hold the reply of a Get that the registry returned.
func (s *countingService) holdReleases(hold func()) {
	s.mu.Lock()
	s.afterRelease = hold
	s.mu.Unlock()
}

// heldStream is a stream whose reader waits for the gate before it reads.
type heldStream struct {
	credential.ReplacementStream
	gate <-chan struct{}
}

func (s heldStream) Recv() (credential.Replacement, error) {
	<-s.gate
	return s.ReplacementStream.Recv()
}

// registryHarness is a plugin process of credentialModeSources that is bound to a registry generation over a lease source,
// with the SDK's own client on the host's side.
type registryHarness struct {
	t       *testing.T
	pm      *pluginManager
	client  *credential.PluginClient
	gen     *credentialhost.Generation
	service *countingService
	// stop is the stop of the bind, which the harness runs with the test.
	stop    func()
	results string
	token   string
	read    int
}

func startRegistryHarness(t *testing.T, source credentialhost.LeaseSource) *registryHarness {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = t.Context()
	installCredentialPlugin(t, pm, credentialModeSources)
	results := filepath.Join(t.TempDir(), "results")
	t.Setenv(credentialChildResultEnv, results)
	backend, err := pm.createBackend(
		credentialPluginID, config.PluginMeta{ID: credentialPluginID, Capabilities: []string{credential.PluginID}},
		pm.pluginsRoot.ResolvePath(credentialPluginID),
	)
	require.NoError(t, err)
	t.Cleanup(backend.Kill)
	raw, err := backend.Dispense(credential.PluginID)
	require.NoError(t, err)
	client, ok := raw.(*credential.PluginClient)
	require.True(t, ok)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	_, err = client.Negotiate(ctx, []protocol.Feature{
		protocol.FeatureMaterial, protocol.FeatureHostCallback, protocol.FeatureTypes, protocol.FeatureSlots, protocol.FeatureAWSCredentials,
	})
	require.NoError(t, err)
	_, err = client.Declarations(ctx, credentialPluginID)
	require.NoError(t, err)
	gen := credentialhost.NewGeneration(credentialPluginID, source, nil)
	service := &countingService{HostService: gen}
	stop, err := client.ServeCredentials(ctx, service)
	require.NoError(t, err)
	t.Cleanup(stop)
	return &registryHarness{
		t: t, pm: pm, client: client, gen: gen, service: service, stop: stop, results: results,
		token: credentialPluginID + ".token/v1",
	}
}

// attach does what the start of a connection will do: prepares the set of the connection, attaches it, and commits it once
// the plugin has acknowledged it.
func (h *registryHarness) attach(connection string, slots map[string]credentialhost.CredentialID) *credentialhost.Attachment {
	h.t.Helper()
	set, err := h.gen.Prepare(connection, slots)
	require.NoError(h.t, err)
	ctx, cancel := context.WithTimeout(h.t.Context(), 30*time.Second)
	defer cancel()
	if err = h.client.AttachSources(ctx, connection, set.Revision(), set.Sources()); err != nil {
		h.gen.Abandon(set)
		require.NoError(h.t, err)
	}
	require.NoError(h.t, h.gen.Commit(set))
	return set
}

// send gives the plugin commands, and returns the error of the Describe call that carried them.
func (h *registryHarness) send(commands ...string) error {
	ctx, cancel := context.WithTimeout(h.t.Context(), 30*time.Second)
	defer cancel()
	_, err := h.client.Describe(ctx, h.token, credential.Material{"token": []byte(strings.Join(commands, ";"))})
	return err
}

// must gives the plugin commands whose call is answered, and returns what it wrote down of them.
func (h *registryHarness) must(commands ...string) []string {
	h.t.Helper()
	require.NoError(h.t, h.send(commands...))
	lines, err := h.written()
	require.NoError(h.t, err, "the plugin's result file is read")
	return lines
}

// written is what the plugin has written down since the last time it was asked. A file that is not there says that nothing
// was written; one that cannot be read is an error, whatever it holds.
func (h *registryHarness) written() ([]string, error) {
	text, err := os.ReadFile(h.results)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(text) == 0 {
		return nil, nil
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	fresh := lines[h.read:]
	h.read = len(lines)
	return fresh, nil
}

// writtenBy waits until the plugin has written down n lines more, which it does for the commands of a call that the host
// stopped waiting for. The time it gives is only the backstop that fails the test.
func (h *registryHarness) writtenBy(n int) []string {
	h.t.Helper()
	var lines []string
	var readErr error
	require.Eventually(h.t, func() bool {
		var fresh []string
		fresh, readErr = h.written()
		lines = append(lines, fresh...)
		return readErr != nil || len(lines) >= n
	}, 30*time.Second, time.Millisecond, "the plugin wrote down what it came to")
	require.NoError(h.t, readErr, "the plugin's result file is read")
	return lines
}

func digestOf(secret string) string { return credentialDigest([]byte(secret)) }

func TestAPluginReadsItsBoundCredentialsThroughTheRegistryOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	book.set("cred-2", 1, "handle-2", "material-2")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	h.attach("conn-2", map[string]credentialhost.CredentialID{"api": "cred-2"})

	require.Equal(t, []string{
		"start conn-1=ok", "get conn-1=ok:1:" + digestOf("material-1"),
		"start conn-2=ok", "get conn-2=ok:1:" + digestOf("material-2"),
	}, h.must("start conn-1", "get conn-1", "start conn-2", "get conn-2"))

	book.replace("cred-1", "handle-1b", "material-1b")
	require.Equal(t, []string{"get conn-1=ok:2:" + digestOf("material-1b")}, h.must("get conn-1"),
		"the plugin is given the current lease of the credential, on every Get")
	require.EqualValues(t, 3, h.service.gets.Load(), "each of them reached the registry")
	require.Equal(t, "start conn-3=err:UNAUTHORIZED", h.must("start conn-3")[0],
		"a connection with no set attached cannot start: its slot has no source")
	require.EqualValues(t, 3, h.service.calls(), "and nothing else did")
}

func TestAPluginIsToldWhyACredentialCannotBeServedAndNothingElseOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-2", 1, "handle-2", "material-2")
	book.set("cred-3", 1, "handle-3", "material-3")
	book.faults["cred-2"] = fmt.Errorf("%w: %s", credentialhost.ErrSignInRequired, registryCanarySource)
	book.faults["cred-3"] = fmt.Errorf("%s %s", registryCanarySource, registryCanaryMaterial)
	h := startRegistryHarness(t, book)
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "missing"})
	h.attach("conn-2", map[string]credentialhost.CredentialID{"api": "cred-2"})
	h.attach("conn-3", map[string]credentialhost.CredentialID{"api": "cred-3"})

	lines := h.must("start conn-1", "get conn-1", "start conn-2", "get conn-2", "start conn-3", "get conn-3")

	require.Contains(t, lines, "get conn-1=err:credential-required", "no credential is configured")
	require.Contains(t, lines, "get conn-2=err:reauthentication-required", "the credential needs a sign-in")
	require.Contains(t, lines, "get conn-3=err:Internal", "and anything else is only that")
	for _, line := range lines {
		require.NotContains(t, line, registryCanarySource)
		require.NotContains(t, line, registryCanaryMaterial)
	}
	require.Len(t, book.handed, 2, "the source made a lease for the two credentials it holds")
	for n := range 2 {
		require.True(t, allZero(book.material(n)), "what the source made for a refused Get is wiped (%d)", n)
	}
}

func TestARejectionOfALateLeaseDoesNotEvictTheCurrentOneOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.Equal(t, []string{"start conn-1=ok", "get conn-1=ok:1:" + digestOf("material-1")}, h.must("start conn-1", "get conn-1"))

	// The plugin holds revision 1, and the credential has moved on: its rejection of revision 1 is late.
	book.replace("cred-1", "handle-2", "material-2")
	require.Equal(t, []string{"invalidate conn-1=ok"}, h.must("invalidate conn-1"))
	told, evicted := book.rejections("cred-1")
	require.Zero(t, told, "the registry did not pass it on")
	require.Empty(t, evicted)

	// The plugin takes the current lease, and the rejection of that one is passed on, once, however often it is repeated.
	require.Equal(t, []string{"get conn-1=ok:2:" + digestOf("material-2")}, h.must("get conn-1"))
	require.Equal(t, []string{"invalidate conn-1=ok", "invalidate conn-1=ok"}, h.must("invalidate conn-1", "invalidate conn-1"))
	told, evicted = book.rejections("cred-1")
	require.Equal(t, 1, told)
	require.Equal(t, []uint64{2}, evicted)
}

// The revisions the registry mints are the strictly increasing ones the SDK requires of a bind, across a rebinding to
// another credential and back, an attachment whose outcome is unknown, and the removal and the recreation of the
// connection; and a revision the registry has spent is one the SDK refuses.
func TestTheRevisionsTheRegistryMintsAreTheOnesTheSDKRequiresOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("a", 1, "handle-a", "material-a")
	book.set("b", 1, "handle-b", "material-b")
	h := startRegistryHarness(t, book)
	toA := map[string]credentialhost.CredentialID{"api": "a"}
	toB := map[string]credentialhost.CredentialID{"api": "b"}

	revisions := []uint64{
		h.attach("conn-1", toA).Revision(),
		h.attach("conn-1", toB).Revision(), // A to B
		h.attach("conn-1", toA).Revision(), // and back to A
	}
	// The caller gives up before the plugin answers: the outcome is not known, and the references are revoked.
	unknown, err := h.gen.Prepare("conn-1", toA)
	require.NoError(t, err)
	given, giveUp := context.WithCancel(t.Context())
	giveUp()
	attached := h.client.AttachSources(given, "conn-1", unknown.Revision(), unknown.Sources())
	require.Equal(t, codes.Canceled, status.FromContextError(attached).Code(),
		"the attach was ended by the caller's context, which is all the caller knows of what became of it")
	h.gen.Abandon(unknown)
	revisions = append(revisions, unknown.Revision())
	h.gen.Remove("conn-1")
	revisions = append(revisions, h.attach("conn-1", toB).Revision()) // removed, and created again

	require.Equal(t, []uint64{1, 2, 3, 4, 5}, revisions)
	require.Equal(t, []string{"start conn-1=ok", "get conn-1=ok:1:" + digestOf("material-b")}, h.must("start conn-1", "get conn-1"),
		"the plugin serves the connection with the last set")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	require.Equal(t, codes.FailedPrecondition, status.Code(h.client.AttachSources(ctx, "conn-1", 5, nil)),
		"and refuses a revision the registry has spent")
}

func TestAWatchFollowsItsCredentialAndEndsWithItsReferenceOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.Equal(t, []string{"start conn-1=ok", "watch conn-1=ok:1:ACTIVE"}, h.must("start conn-1", "watch conn-1"),
		"the first notification is the revision and status the credential had when the plugin subscribed")

	book.replace("cred-1", "handle-2", "material-2")
	book.withdraw("cred-1", credential.StatusRevoking)
	require.Equal(t, []string{"recv conn-1=ok:2:ACTIVE", "recv conn-1=ok:3:REVOKING"}, h.must("recv conn-1", "recv conn-1"))

	// The plugin reads again, and the connection's binding is removed: the watch ends at once, with a class the plugin treats
	// as "this source is gone", and nothing is left subscribed at the source.
	read := make(chan error, 1)
	go func() { read <- h.send("recv conn-1") }()
	h.gen.Remove("conn-1")
	require.NoError(t, receive(t, read, "the plugin's read"))
	lines, err := h.written()
	require.NoError(t, err, "the plugin's result file is read")
	require.Len(t, lines, 2, "the read, and the text of its error")
	require.Contains(t, []string{"recv conn-1=err:PermissionDenied", "recv conn-1=err:source-retired"}, lines[0])
	require.Zero(t, book.subscriptions())
}

func TestAWatchThatTheAdapterCannotDrainEndsWithResourceExhaustedOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	h := startRegistryHarness(t, book)
	held := make(chan struct{})
	h.service.readerGate = held
	var release sync.Once
	defer release.Do(func() { close(held) })
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.Equal(t, []string{"start conn-1=ok", "watch conn-1=ok:1:ACTIVE"}, h.must("start conn-1", "watch conn-1"))

	// The adapter's reader is held, so that nothing is taken from the registry's queue while the credential changes more
	// often than the queue holds.
	for range 20 {
		book.replace("cred-1", "handle", "material")
	}
	release.Do(func() { close(held) })

	lines := h.must("recv conn-1")
	require.Equal(t, "recv conn-1=err:ResourceExhausted", lines[0], "the plugin resubscribes for a new snapshot")
	require.Eventually(t, func() bool { return book.subscriptions() == 0 }, 30*time.Second, time.Millisecond,
		"the subscription at the source is ended")
}

func TestARegistryClosedUnderAnOpenWatchEndsItOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	h.must("start conn-1", "watch conn-1")

	h.gen.Close()

	require.Zero(t, book.subscriptions(), "every subscription was ended before Close returned")
	lines := h.must("recv conn-1", "get conn-1")
	require.Contains(t, []string{"recv conn-1=err:PermissionDenied", "recv conn-1=err:source-retired"}, lines[0])
	require.Equal(t, "get conn-1=err:PermissionDenied", lines[2], "and the plugin gets nothing more from the registry")
}

// A plugin that loses its callback connection retires its side of the bind, and the SDK on the host's side retires its own.
// Nothing the plugin asks after that reaches the registry: the SDK refuses it before the registry is asked, and nothing is
// returned. (What the host does about the loss, which this harness has no manager to do, is watchCredential's: see
// credential_lifetime_child_test.go.)
func TestABindThePluginHasLostCannotYieldMaterialThroughTheHostOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.Equal(t, []string{"start conn-1=ok", "get conn-1=ok:1:" + digestOf("material-1")}, h.must("start conn-1", "get conn-1"))
	require.EqualValues(t, 1, h.service.calls(), "while the bind is alive, a call reaches the registry")
	made := book.made()

	// The reply of the call that closes the bind is not delivered, because the bind that would deliver it is gone, and the
	// host's call may end before the plugin has run the commands after it: what the plugin came to is in its file.
	_ = h.send("close-bind", "get conn-1", "invalidate conn-1", "watch conn-1")
	lines := h.writtenBy(7)

	require.Equal(t, "close-bind=ok", lines[0])
	var outcomes []string
	for _, line := range lines[1:] {
		if !strings.Contains(line, " text=") {
			outcomes = append(outcomes, line)
		}
	}
	require.Equal(t, []string{
		"get conn-1=err:Unauthenticated", "invalidate conn-1=err:Unauthenticated", "watch conn-1=err:Unauthenticated",
	}, outcomes)
	require.EqualValues(t, 1, h.service.calls(), "no handler of the host ran for any of them")
	require.Equal(t, made, book.made(), "and no material was made")
	require.Zero(t, book.subscriptions())

	// The host's side of the bind is retired as well, so that what the plugin was refused was a bind that was dead for the
	// host too: its own protected calls are refused the same way. The time given is only the backstop.
	var revision atomic.Uint64
	revision.Store(100)
	require.Eventually(t, func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		return status.Code(h.client.AttachSources(ctx, "probe", revision.Add(1), nil)) == codes.Unauthenticated
	}, 30*time.Second, 5*time.Millisecond, "the SDK on the host's side retired the bind")
}

// A bind retired at the host with a handler parked in the lease source: the retirement fences the registry before it does
// anything else, and the handler finds, when the source answers, that its reference is gone.
func TestRetiringABindFencesItsRegistryBeforeTheStopOfItsServiceBegins(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	pm.credentialBinds.source = book
	fake := &credentialClientFake{}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	gen := requireBoundCredential(t, pm, credentialPluginID).credentials
	slots := map[string]credentialhost.CredentialID{"api": "cred-1"}
	var refs [][]byte
	for _, connection := range []string{"conn-1", "conn-2"} {
		set, prepareErr := gen.Prepare(connection, slots)
		require.NoError(t, prepareErr)
		require.NoError(t, gen.Commit(set))
		refs = append(refs, set.Sources()[0].Ref)
	}
	_, stream, err := gen.Watch(t.Context(), refs[1], nil)
	require.NoError(t, err)
	require.Equal(t, 1, book.subscriptions())

	parked := newRegistryGate()
	book.leaseGate = parked
	defer parked.open()
	type answer struct {
		lease credential.Lease
		err   error
	}
	handler := make(chan answer, 1)
	go func() {
		lease, getErr := gen.Get(context.Background(), refs[0], nil)
		handler <- answer{lease, getErr}
	}()
	receive(t, parked.entered, "the handler is parked in the lease source")
	require.False(t, allZero(book.material(0)), "the source has made the lease, which the handler holds")
	var fencedWhenTheStopBegan atomic.Bool
	fake.mu.Lock()
	fake.stopHook = func() {
		_, getErr := gen.Get(context.Background(), refs[1], nil)
		fencedWhenTheStopBegan.Store(status.Code(getErr) == codes.PermissionDenied)
	}
	fake.mu.Unlock()

	pm.retireCredential(credentialPluginID)

	// Retirement has returned, whatever the stop of the SDK is doing: every reference is dead, the open watch has ended and
	// its subscription with it, and a call that arrives now obtains nothing from the registry. A Get that had passed its
	// re-check before the retirement is outside what this checks: the SDK refuses its reply, which
	// TestAReplyTheRegistryHasReturnedIsRefusedByTheSDKOnceTheHostHasRetiredTheBind checks.
	for _, ref := range refs {
		_, getErr := gen.Get(context.Background(), ref, nil)
		require.Equal(t, codes.PermissionDenied, status.Code(getErr))
		require.Equal(t, codes.PermissionDenied, status.Code(gen.Invalidate(t.Context(), ref, []byte("handle-1"), 1, credential.TargetRejected)))
		_, again, watchErr := gen.Watch(t.Context(), ref, nil)
		require.Nil(t, again)
		require.Equal(t, codes.PermissionDenied, status.Code(watchErr))
	}
	watchEnded := make(chan error, 1)
	go func() {
		_, recvErr := stream.Recv()
		watchEnded <- recvErr
	}()
	require.Equal(t, codes.PermissionDenied, status.Code(receive(t, watchEnded, "the open watch ends")))
	require.Zero(t, book.subscriptions())

	parked.open()
	result := receive(t, handler, "the handler's answer")
	require.Equal(t, codes.PermissionDenied, status.Code(result.err), "the handler that was waiting is refused")
	require.Nil(t, result.lease.Material, "and no material is returned")
	require.True(t, allZero(book.material(0)), "what it obtained is wiped")
	requireStopsReturn(t, pm)
	require.Equal(t, 1, fake.stopped())
	require.True(t, fencedWhenTheStopBegan.Load(), "the registry was fenced before the stop of the SDK began")
}

// The stop of a retired bind runs on a goroutine that no caller can recover: a panic in it is the host's to contain.
func TestAPanicInTheStopOfARetiredBindDoesNotTakeTheHostDown(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	fake := &credentialClientFake{stopHook: func() { panic(credentialCanary) }}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	raw := &rawLogs{}
	pm.logger = logging.New(logging.Config{Name: "omniview", Backend: raw, Level: logging.NewLevelController(logging.LevelDebug)})

	pm.retireCredential(credentialPluginID)
	requireStopsReturn(t, pm)

	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound)
	lines := raw.rendered()
	require.Len(t, lines, 1)
	require.Contains(t, lines[0], "credential bind stop failed")
	require.Contains(t, lines[0], string(stopPanicked), "the reason is the fixed one")
	require.NotContains(t, lines[0], credentialCanary, "and nothing of what was raised is kept")
}

// The registry made for a bind that the SDK could not serve is closed with the bind, so that it never answers anyone.
func TestTheRegistryOfABindThatCouldNotBeServedIsClosed(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	pm.credentialBinds.source = newLeaseBook()
	fake := &credentialClientFake{serve: func(context.Context) error { return status.Error(codes.Internal, "") }}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })

	_, err := pm.LoadPlugin(credentialPluginID, nil)

	requireFailedCredentialLoad(t, pm, err, bindRefused)
	registry, ok := fake.serving().(*credentialhost.Generation)
	require.True(t, ok, "the SDK was given the registry")
	_, err = registry.Prepare("conn-1", nil)
	require.ErrorIs(t, err, credentialhost.ErrClosed)
}

// Every bind has a registry of its own. A reference that one registry minted is nothing to another, whether the other is
// the registry of another plugin or that of the same plugin after a reload (a new process and a new bind); the registry
// of a bind that has ended stays closed, and the retirement of one bind leaves the registry of every other alone.
func TestEveryBindHasARegistryOfItsOwn(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	pm.credentialBinds.source = book
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(&credentialClientFake{}) })
	const other = "credbind-other"
	installPluginFixture(t, pm, other, []string{credential.PluginID}, true)
	for _, id := range []string{credentialPluginID, other} {
		_, err := pm.LoadPlugin(id, nil)
		require.NoError(t, err)
	}
	slots := map[string]credentialhost.CredentialID{"api": "cred-1"}
	mint := func(gen *credentialhost.Generation) []byte {
		t.Helper()
		set, err := gen.Prepare("conn-1", slots)
		require.NoError(t, err)
		require.NoError(t, gen.Commit(set))
		return set.Sources()[0].Ref
	}
	serves := func(gen *credentialhost.Generation, ref []byte, what string) {
		t.Helper()
		lease, err := gen.Get(t.Context(), ref, nil)
		lease.Wipe()
		require.NoError(t, err, what)
	}
	refuses := func(gen *credentialhost.Generation, ref []byte, what string) {
		t.Helper()
		_, err := gen.Get(t.Context(), ref, nil)
		require.Equal(t, codes.PermissionDenied, status.Code(err), what)
		rejected := gen.Invalidate(t.Context(), ref, []byte("handle-1"), 1, credential.TargetRejected)
		require.Equal(t, codes.PermissionDenied, status.Code(rejected), what)
		_, stream, err := gen.Watch(t.Context(), ref, nil)
		require.Nil(t, stream, what)
		require.Equal(t, codes.PermissionDenied, status.Code(err), what)
	}

	first := requireBoundCredential(t, pm, credentialPluginID).credentials
	second := requireBoundCredential(t, pm, other).credentials
	require.NotSame(t, first, second, "two plugins are bound to two registries")
	refFirst, refSecond := mint(first), mint(second)
	serves(first, refFirst, "a registry serves its own reference")
	serves(second, refSecond, "a registry serves its own reference")
	refuses(second, refFirst, "the reference of the bind of one plugin is nothing to the bind of another")
	refuses(first, refSecond, "the reference of the bind of one plugin is nothing to the bind of another")

	_, err := pm.ReloadPlugin(credentialPluginID)
	require.NoError(t, err)
	reloaded := requireBoundCredential(t, pm, credentialPluginID).credentials
	require.NotSame(t, first, reloaded, "a plugin that is loaded again is bound again, to a registry of its own")
	require.NotSame(t, second, reloaded)
	refuses(reloaded, refFirst, "the reference of the bind that ended is nothing to the bind of the reloaded plugin")
	refuses(first, refFirst, "and the registry of the bind that ended stays closed")
	_, err = first.Prepare("conn-1", slots)
	require.ErrorIs(t, err, credentialhost.ErrClosed)
	refReloaded := mint(reloaded)
	serves(reloaded, refReloaded, "the registry of the new bind is open")
	refuses(first, refReloaded, "the reference of the new bind is nothing to the registry that ended")
	refuses(second, refReloaded, "or to the registry of another plugin")
	serves(second, refSecond, "the registry of the other plugin was not touched by the retirement of the first bind")
	require.ElementsMatch(t, []credentialhost.Requester{
		{Plugin: credentialPluginID, Connection: "conn-1", Slot: "api"},
		{Plugin: other, Connection: "conn-1", Slot: "api"},
	}, book.askers(), "the source is told which plugin, connection and slot is asking")
}

// With no lease source wired, which is what production does, the callback service of a bound plugin refuses every call with
// the class and the text it always did, and nothing can be bound.
func TestWithNoLeaseSourceTheServiceOfABoundPluginRefusesEveryCallAsItAlwaysDid(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	fake := &credentialClientFake{}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	service := fake.serving()
	require.NotNil(t, service)
	refused := func(err error) {
		t.Helper()
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		require.Equal(t, "rpc error: code = PermissionDenied desc = ", err.Error())
	}

	_, err = service.Get(t.Context(), []byte("reference"), nil)
	refused(err)
	refused(service.Invalidate(t.Context(), []byte("reference"), []byte("handle"), 1, credential.TargetRejected))
	_, stream, err := service.Watch(t.Context(), []byte("reference"), nil)
	refused(err)
	require.Nil(t, stream)
	disposition, err := service.Prompt(t.Context(), "operation", credential.ApprovalPendingPrompt{})
	refused(err)
	require.Empty(t, disposition)

	gen := requireBoundCredential(t, pm, credentialPluginID).credentials
	_, err = gen.Prepare("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.ErrorIs(t, err, credentialhost.ErrNoLeaseSource, "nothing creates a binding")
}

// rawLogs is a log backend that keeps each record as the host handed it over, before any redaction.
type rawLogs struct {
	mu    sync.Mutex
	lines []string
}

func (b *rawLogs) Write(_ context.Context, record logging.Record) error {
	var line strings.Builder
	line.WriteString(record.Message)
	for _, field := range record.Fields {
		fmt.Fprintf(&line, " %s=%v|%+v|%#v", field.Key, field.Value, field.Value, field.Value)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, line.String())
	return nil
}

func (*rawLogs) Sync(context.Context) error { return nil }

func (b *rawLogs) rendered() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.lines...)
}

// teeLogs hands each record to the sink as the host builds it, behind the redacting core, and to a raw record of it.
type teeLogs struct {
	raw  *rawLogs
	next logging.Backend
}

func (b *teeLogs) Write(ctx context.Context, record logging.Record) error {
	_ = b.raw.Write(ctx, record)
	return b.next.Write(ctx, record)
}

func (b *teeLogs) Sync(ctx context.Context) error { return b.next.Sync(ctx) }

// Nothing a plugin or a lease source said, no reference, no handle and no material is in a log of the host, as the host's
// redacting core gets it or as the host wrote it, or in the rendering of any type the registry hands out, however the host
// chooses to print or log it; the registry emits no event; and what a plugin is told is a class.
func TestNothingOfALeaseOrAReferenceReachesALogOrAPrintOfTheHostAndTheRegistryEmitsNoEvent(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, registryCanaryHandle, registryCanaryMaterial)
	book.set("cred-3", 1, "handle-3", "material-3")
	book.faults["cred-3"] = fmt.Errorf("%s %s", registryCanarySource, registryCanaryMaterial)
	h := startRegistryHarness(t, book)
	recorder := &testRecordingEmitter{}
	h.pm.emitter = recorder
	redacted := newManagerRecordingBackend()
	raw := &rawLogs{}
	h.pm.logger = logging.New(logging.Config{
		Name: "omniview", Backend: &teeLogs{raw: raw, next: redacted}, Level: logging.NewLevelController(logging.LevelDebug),
	})
	set := h.attach("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	h.attach("conn-3", map[string]credentialhost.CredentialID{"api": "cred-3"})
	lines := h.must("start conn-1", "get conn-1", "invalidate conn-1", "watch conn-1", "start conn-3", "get conn-3")
	_, stream, err := h.gen.Watch(t.Context(), set.Sources()[0].Ref, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()
	pending, err := h.gen.Prepare("conn-2", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.NoError(t, err)

	// The host logs what it holds of the registry, in every way it may.
	ctx := t.Context()
	h.pm.logger.Infow(ctx, "the credential registry", "generation", h.gen, "attachment", set, "pending", pending,
		"stream", stream, "sources", set.Sources())
	h.pm.logger.Errorw(ctx, "a lease", "lease", credential.Lease{
		Handle: []byte(registryCanaryHandle), Material: credential.Material{"token": []byte(registryCanaryMaterial)},
	})

	secrets := [][]byte{[]byte(registryCanaryMaterial), []byte(registryCanaryHandle), []byte(registryCanarySource)}
	for _, source := range append(set.Sources(), pending.Sources()...) {
		secrets = append(secrets, source.Ref)
	}
	everything := append(redacted.rendered(), raw.rendered()...)
	everything = append(everything, lines...)
	require.Empty(t, recorder.getEvents(), "the registry emits no event, so there is none to carry a canary")
	for _, v := range []any{h.gen, set, pending, stream} {
		everything = append(everything, fmt.Sprintf("%v|%+v|%#v", v, v, v))
	}
	require.NotEmpty(t, raw.rendered())
	for _, text := range everything {
		for _, secret := range secrets {
			for _, shape := range []string{string(secret), hex.EncodeToString(secret), fmt.Sprintf("%v", secret)} {
				require.NotContains(t, text, shape)
			}
		}
	}
	// A control: the host's own logs have the registry's types in them, as the fixed word, so that the absence above is
	// not an absence of the log.
	require.Contains(t, strings.Join(raw.rendered(), "\n"), "[REDACTED]")
	require.Contains(t, strings.Join(redacted.rendered(), "\n"), "[REDACTED]")
}
