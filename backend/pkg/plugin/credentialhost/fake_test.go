package credentialhost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The canaries of these tests: what a plugin or a source puts where it must not come out. None of them is a secret
// shape, so that the redactors of the host's logs leave them alone and their absence says something.
const (
	canaryMaterial = "canary-material-6f1c"
	canaryHandle   = "canary-handle-0b7e"
	canarySource   = "canary-source-error-d42a"
)

const testType = "test.token/v1"

// testPlugin is the plugin whose bind the Generations of these tests are.
const testPlugin = "plugin-under-test"

// awaitSignal waits for a signal that a test arranged. The time it gives is only the backstop that fails the test.
func awaitSignal(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(30 * time.Second):
		t.Fatalf("nothing came of: %s", what)
	}
}

// gate parks the caller that passes it until the test lets it go, and says that it is parked.
type gate struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGate() *gate {
	return &gate{entered: make(chan struct{}, 64), release: make(chan struct{}), once: sync.Once{}}
}

func (g *gate) pass() {
	g.entered <- struct{}{}
	<-g.release
}

func (g *gate) open() { g.once.Do(func() { close(g.release) }) }

// fakeCredential is what the fake source holds of one credential: its current lease, and who watches it.
type fakeCredential struct {
	revision uint64
	handle   []byte
	secret   []byte
	parents  [][]byte
	status   credential.ReplacementStatus
	subs     []*fakeSubscription
	evicted  []uint64
}

type fakeSubscription struct {
	notify func(credential.Replacement)
	open   bool
}

// fakeSource is an in-memory lease source that counts what is asked of it and keeps, for a test to look at, the bytes of
// every lease it hands out. It owns each lease it hands out and wipes it when it is given back (Release), or itself when
// the call that made it fails, unless the test makes it break its contract and return the lease with the error
// (leaseKeeps).
type fakeSource struct {
	mu          sync.Mutex
	credentials map[CredentialID]*fakeCredential
	// handed is the material of every lease handed out, the very slices.
	handed [][]byte
	// released is how many times the lease whose material starts at that byte was given back, releases how many leases
	// were given back in all, and intact how many of those still had their material when they were given back.
	released map[*byte]int
	releases int
	intact   int

	leases, currents, rejects, subscribes int
	// open is how many subscriptions are open.
	open int

	// The hooks run with no lock held. leaseHook runs in Lease after the lease was made, currentHook in Current after
	// the identity was read, and releaseHook in Release after the lease was counted and wiped, each before it returns.
	leaseHook, currentHook, rejectHook, subscribeHook, releaseHook func()
	leaseErr, rejectErr, subscribeErr                              error
	// leaseKeeps makes a Lease that fails return the lease it made together with its error, which a source is not to do.
	leaseKeeps bool

	// asked is every call that reached the source, in order.
	asked []sourceCall
}

func newFakeSource() *fakeSource {
	return &fakeSource{credentials: make(map[CredentialID]*fakeCredential), released: make(map[*byte]int)}
}

// markerKey keys the value that a test puts in the context of a call, to see that the source was given that very context.
type markerKey struct{}

// sourceCall is one call that reached the fake source: which one, for whom, and the marker in the context it carried.
type sourceCall struct {
	method string
	who    Requester
	marker any
}

// record notes a call. The caller holds s.mu.
func (s *fakeSource) record(ctx context.Context, method string, who Requester) {
	s.asked = append(s.asked, sourceCall{method: method, who: who, marker: ctx.Value(markerKey{})})
}

// asks is every call that reached the source, in order.
func (s *fakeSource) asks() []sourceCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sourceCall(nil), s.asked...)
}

// set makes the current lease of a credential, at a revision, without telling anyone.
func (s *fakeSource) set(id CredentialID, revision uint64, handle, secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.credentials[id]
	if c == nil {
		c = &fakeCredential{status: credential.StatusActive}
		s.credentials[id] = c
	}
	c.revision, c.handle, c.secret = revision, []byte(handle), []byte(secret)
}

// replace makes the next lease of a credential, and tells the watchers. Making the revision and telling the watchers are
// one step, so that replacements that overlap are told in the order of their revisions: notify never blocks and never
// calls the source, so it may be called with the lock held.
func (s *fakeSource) replace(id CredentialID, handle, secret string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.credentials[id]
	c.revision++
	c.handle, c.secret = []byte(handle), []byte(secret)
	for _, sub := range s.liveSubscriptions(c) {
		sub.notify(credential.Replacement{Revision: c.revision, Status: c.status})
	}
	return c.revision
}

// withdraw changes the status of a credential, which is a new revision, and tells the watchers.
func (s *fakeSource) withdraw(id CredentialID, status credential.ReplacementStatus) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.credentials[id]
	c.revision++
	c.status = status
	for _, sub := range s.liveSubscriptions(c) {
		sub.notify(credential.Replacement{Revision: c.revision, Status: c.status})
	}
	return c.revision
}

func (s *fakeSource) liveSubscriptions(c *fakeCredential) []*fakeSubscription {
	var live []*fakeSubscription
	for _, sub := range c.subs {
		if sub.open {
			live = append(live, sub)
		}
	}
	return live
}

func (s *fakeSource) Lease(ctx context.Context, who Requester, id CredentialID) (credential.Lease, error) {
	s.mu.Lock()
	s.leases++
	s.record(ctx, "lease", who)
	hook, err, keeps := s.leaseHook, s.leaseErr, s.leaseKeeps
	c := s.credentials[id]
	var lease credential.Lease
	if c != nil {
		secret := bytes.Clone(c.secret)
		s.handed = append(s.handed, secret)
		lease = credential.Lease{
			Type: testType, Issuer: credential.IssuerRef{Plugin: "issuer-plugin", Issuer: "issuer"},
			Handle: bytes.Clone(c.handle), Revision: c.revision, Expiry: credential.Static(), Revocation: credential.TTLBound,
			Material: credential.Material{"token": secret},
		}
		for _, parent := range c.parents {
			lease.ParentLeases = append(lease.ParentLeases, bytes.Clone(parent))
		}
	}
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		if keeps {
			return lease, err
		}
		lease.Wipe()
		return credential.Lease{}, err
	}
	if c == nil {
		return credential.Lease{}, ErrNotConfigured
	}
	return lease, nil
}

// Release is given a lease back, as the registry gives back each one the source returned: it counts it, by the bytes of its
// material, notes whether anybody wiped it before, and wipes it.
func (s *fakeSource) Release(lease credential.Lease) {
	s.mu.Lock()
	s.releases++
	if token := lease.Material["token"]; len(token) > 0 {
		s.released[&token[0]]++
		if !wiped(token) {
			s.intact++
		}
	}
	hook := s.releaseHook
	s.mu.Unlock()
	lease.Wipe()
	if hook != nil {
		hook()
	}
}

// givenBackIntact is how many of the leases that were given back had their material still: the source is the one that wipes.
func (s *fakeSource) givenBackIntact() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.intact
}

// givenBack is how many leases were given back, and the most that any one lease was given back: one lease is given back once.
func (s *fakeSource) givenBack() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	most := 0
	for _, count := range s.released {
		most = max(most, count)
	}
	return s.releases, most
}

func (s *fakeSource) Current(ctx context.Context, who Requester, id CredentialID) (LeaseIdentity, bool) {
	s.mu.Lock()
	s.currents++
	s.record(ctx, "current", who)
	hook := s.currentHook
	var identity LeaseIdentity
	c := s.credentials[id]
	if c != nil {
		identity = LeaseIdentity{Revision: c.revision, HandleDigest: sha256.Sum256(c.handle)}
	}
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	return identity, c != nil
}

func (s *fakeSource) Reject(ctx context.Context, who Requester, id CredentialID, handle []byte, revision uint64) error {
	s.mu.Lock()
	s.rejects++
	s.record(ctx, "reject", who)
	hook, err := s.rejectHook, s.rejectErr
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.credentials[id]; c != nil && c.revision == revision && bytes.Equal(c.handle, handle) {
		c.evicted = append(c.evicted, revision)
	}
	return nil
}

func (s *fakeSource) Subscribe(
	ctx context.Context, who Requester, id CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	s.mu.Lock()
	s.subscribes++
	s.record(ctx, "subscribe", who)
	hook, err := s.subscribeHook, s.subscribeErr
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return credential.Replacement{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.credentials[id]
	if c == nil {
		return credential.Replacement{}, nil, ErrNotConfigured
	}
	sub := &fakeSubscription{notify: notify, open: true}
	c.subs = append(c.subs, sub)
	s.open++
	return credential.Replacement{Revision: c.revision, Status: c.status}, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if sub.open {
			sub.open = false
			s.open--
			c.subs = slices.DeleteFunc(c.subs, func(other *fakeSubscription) bool { return other == sub })
		}
	}, nil
}

func (s *fakeSource) rejected(id CredentialID) []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint64(nil), s.credentials[id].evicted...)
}

// counts is how many leases were asked for, how many rejections were reported, how many subscriptions were made, and how
// many are open.
func (s *fakeSource) counts() (int, int, int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leases, s.rejects, s.subscribes, s.open
}

// registrations is how many subscriptions the source still holds, open or not: one that was ended is not held.
func (s *fakeSource) registrations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := 0
	for _, c := range s.credentials {
		held += len(c.subs)
	}
	return held
}

// material is the bytes of the material of the lease handed out nth.
func (s *fakeSource) material(n int) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handed[n]
}

// wiped reports whether every byte of the slice is zero.
func wiped(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

var _ LeaseSource = (*fakeSource)(nil)

// bound is a generation with one connection bound and committed, for the tests that need a reference to use.
type bound struct {
	gen    *Generation
	source *fakeSource
	set    *Attachment
	ref    []byte
}

// bindOne makes a generation over a fake source, with the connection "conn" bound to the credential "cred" under the
// slot "api", and the credential holding a lease at revision 1.
func bindOne(t *testing.T) *bound {
	t.Helper()
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	set, err := gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err = gen.Commit(set); err != nil {
		t.Fatalf("commit: %v", err)
	}
	return &bound{gen: gen, source: source, set: set, ref: set.Sources()[0].Ref}
}
