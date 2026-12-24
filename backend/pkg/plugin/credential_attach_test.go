package plugin

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The attach of the credential sources of a connection (credential_attach.go), with the SDK's client faked: what the
// manager asks of the registry and of the client, in what order, and what it answers the resource controller. The real
// plugin process is in credential_attach_child_test.go.

// credentialAttached is what one AttachSources call was given: the connection, the revision and, for each source, its
// slot and a copy of its reference (a test reads them to say what the host revoked and what a plugin was told).
type credentialAttached struct {
	connection string
	revision   uint64
	slots      []string
	refs       [][]byte
}

func newCredentialAttached(connection string, revision uint64, sources []credential.SourceRef) credentialAttached {
	attached := credentialAttached{connection: connection, revision: revision}
	for _, source := range sources {
		attached.slots = append(attached.slots, source.Slot)
		attached.refs = append(attached.refs, bytes.Clone(source.Ref))
	}
	return attached
}

const (
	// attachCanary is what a plugin says in an error that must come out nowhere.
	attachCanary = "the-plugin-said-this-sentence-of-the-attach"
	api          = "api"
)

// attachFixture is a manager whose plugin credbind is bound through a fake of the SDK's client, which declares the slots
// the fixture was made with, over a lease source that holds two credentials.
type attachFixture struct {
	t    *testing.T
	pm   *pluginManager
	fake *credentialClientFake
	book *leaseBook
}

func newAttachFixture(t *testing.T, slots ...string) *attachFixture {
	t.Helper()
	return newAttachFixtureOver(t, true, slots...)
}

// newAttachFixtureOver is newAttachFixture with the lease source production has (none) when withSource is false.
func newAttachFixtureOver(t *testing.T, withSource bool, slots ...string) *attachFixture {
	t.Helper()
	pm, _, _ := newCredentialBindManager(t)
	f := &attachFixture{t: t, pm: pm, book: newLeaseBook(), fake: &credentialClientFake{}}
	f.book.set("cred-1", 1, "handle-1", "material-1")
	f.book.set("cred-2", 1, "handle-2", "material-2")
	if withSource {
		pm.credentialBinds.source = f.book
	}
	for _, slot := range slots {
		f.fake.inventory.Slots = append(f.fake.inventory.Slots, credential.Slot{Name: slot, Accepts: []string{credentialPluginID + ".token/v1"}})
	}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(f.fake) })
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	return f
}

// bind says what a connection is to be bound to, as what writes the table will.
func (f *attachFixture) bind(connection string, slots map[string]credentialhost.CredentialID) {
	f.t.Helper()
	f.pm.credentialBinds.mu.Lock()
	defer f.pm.credentialBinds.mu.Unlock()
	if f.pm.credentialBinds.desired == nil {
		f.pm.credentialBinds.desired = make(map[string]map[string]map[string]credentialhost.CredentialID)
	}
	if f.pm.credentialBinds.desired[credentialPluginID] == nil {
		f.pm.credentialBinds.desired[credentialPluginID] = make(map[string]map[string]credentialhost.CredentialID)
	}
	f.pm.credentialBinds.desired[credentialPluginID][connection] = slots
}

func (f *attachFixture) attach(connection string, epoch uint64) error {
	return f.pm.AttachCredentialSources(f.t.Context(), credentialPluginID, connection, epoch)
}

func (f *attachFixture) generation() *credentialhost.Generation {
	return requireBoundCredential(f.t, f.pm, credentialPluginID).credentials
}

// attached is what the client was given, in order.
func (f *attachFixture) attached() []credentialAttached {
	f.fake.mu.Lock()
	defer f.fake.mu.Unlock()
	return slices.Clone(f.fake.attached)
}

// served says whether the registry hands the reference's credential out.
func (f *attachFixture) served(ref []byte) bool {
	f.t.Helper()
	lease, err := f.generation().Get(f.t.Context(), ref, nil)
	lease.Wipe()
	return err == nil
}

// removeTheRecord takes the record of the plugin out of the manager, as it is while a load is finishing: the manager stores it
// after the controllers have started the plugin. The test puts it back when it is done.
func (f *attachFixture) removeTheRecord() {
	f.t.Helper()
	f.pm.recordsMu.Lock()
	record := f.pm.records[credentialPluginID]
	delete(f.pm.records, credentialPluginID)
	f.pm.recordsMu.Unlock()
	require.NotNil(f.t, record, "the plugin has a record")
	f.t.Cleanup(func() {
		f.pm.recordsMu.Lock()
		f.pm.records[credentialPluginID] = record
		f.pm.recordsMu.Unlock()
	})
}

func onAPI(credential credentialhost.CredentialID) map[string]credentialhost.CredentialID {
	return map[string]credentialhost.CredentialID{api: credential}
}

func TestAPluginThatHasNoBindOrDeclaresNoSlotIsAttachedNothing(t *testing.T) {
	t.Run("no bind", func(t *testing.T) {
		pm, _, _ := newCredentialBindManager(t)
		require.False(t, pm.HoldsCredentialSources("nobody"))
		require.NoError(t, pm.AttachCredentialSources(t.Context(), "nobody", "c1", 0))
		pm.RevokeCredentialSources("nobody", []string{"c1"})
	})
	t.Run("a bind and no slot", func(t *testing.T) {
		f := newAttachFixture(t)
		f.bind("c1", onAPI("cred-1"))

		require.NoError(t, f.attach("c1", 0))

		require.False(t, f.pm.HoldsCredentialSources(credentialPluginID))
		require.Empty(t, f.attached(), "nothing was said to the plugin: the SDK would answer a plugin with no slot that it has no store")
		set, err := f.generation().Prepare("c1", nil)
		require.NoError(t, err)
		require.EqualValues(t, 1, set.Revision(), "and no revision of the registry was spent")
	})
	t.Run("a bind and a slot", func(t *testing.T) {
		f := newAttachFixture(t, api)

		require.True(t, f.pm.HoldsCredentialSources(credentialPluginID), "the only plugin the controller goes on to attach")
		require.False(t, f.pm.HoldsCredentialSources("another"))
	})
}

// A plugin whose manifest declares the capability is held to its sources whether or not it has a bind at the moment. That is
// decided by what the manifest declares, which is also what decides whether a process of it is bound, and not by the holder:
// a bind that was retired, or lost, and has not been made again changes nothing of it. The attach refuses the start with the
// class of a connection that has no credential, says nothing to the plugin and touches no registry; when the bind is made
// again, the plugin is attached as it was.
func TestAPluginThatDeclaresTheCapabilityIsHeldToItsSourcesWhileItHasNoBind(t *testing.T) {
	f := newAttachFixture(t, api)
	f.bind("c1", onAPI("cred-1"))
	require.NoError(t, f.attach("c1", 0))
	require.Len(t, f.attached(), 1)

	f.pm.retireCredential(credentialPluginID)
	requireStopsReturn(t, f.pm)

	require.True(t, f.pm.HoldsCredentialSources(credentialPluginID), "the plugin has no bind, and is held to its sources")
	require.Equal(t, resource.ErrCredentialRequired, f.attach("c1", 0), "a connection that was attached under this epoch is refused as well")
	require.Equal(t, resource.ErrCredentialRequired, f.attach("c2", 0))
	require.Len(t, f.attached(), 1, "and the plugin was told nothing")

	_, err := f.pm.ReloadPlugin(credentialPluginID)
	require.NoError(t, err)
	require.True(t, f.pm.HoldsCredentialSources(credentialPluginID))
	require.NoError(t, f.attach("c1", 0))
	require.Len(t, f.attached(), 2, "the plugin that is bound again is attached as it was")
}

// A plugin that is bound is held to its sources whether or not the manager has stored its record. It stores it when a load is
// done, after the controllers have started the plugin, and a start can be issued from inside that start, as the controller
// issues the automatic starts of the connections of a plugin. What decides such a start is the bind the load made, which is
// in the holder, and not what the manifest in a record declares, which is not there to be read yet.
func TestAPluginThatIsBoundIsHeldToItsSourcesBeforeTheManagerHasStoredItsRecord(t *testing.T) {
	t.Run("a bind and a slot", func(t *testing.T) {
		f := newAttachFixture(t, api)
		f.bind("c1", onAPI("cred-1"))
		f.removeTheRecord()

		require.True(t, f.pm.HoldsCredentialSources(credentialPluginID))
		require.NoError(t, f.attach("c1", 0))
		require.Len(t, f.attached(), 1, "the plugin was attached its set")
	})
	t.Run("a bind and no slot", func(t *testing.T) {
		f := newAttachFixture(t)
		f.bind("c1", onAPI("cred-1"))
		f.removeTheRecord()

		require.False(t, f.pm.HoldsCredentialSources(credentialPluginID))
		require.NoError(t, f.attach("c1", 0))
		require.Empty(t, f.attached(), "there is nothing to attach to a plugin that declares no slot")
	})
}

// A plugin whose manifest does not declare the capability is held to nothing, and the one question a start of it asks is a
// read of its record, which allocates nothing: it is the same for a plugin that is bound. It does not take the mutex of the
// holder either, so a start of such a plugin waits for nobody who holds it.
func TestAPluginThatDoesNotDeclareTheCapabilityIsHeldToNothingAndTheQuestionAllocatesNothing(t *testing.T) {
	pm := newTestManager(t)
	plain := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": "mock"}})
	installPluginFixture(t, pm, "plain", []string{"resource"}, true)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) { return plain, nil }
	_, err := pm.LoadPlugin("plain", nil)
	require.NoError(t, err)

	require.False(t, pm.HoldsCredentialSources("plain"))
	require.NoError(t, pm.AttachCredentialSources(t.Context(), "plain", "c1", 0))
	require.Zero(t, testing.AllocsPerRun(100, func() { _ = pm.HoldsCredentialSources("plain") }), "the question allocates nothing")

	holder := &pm.credentialBinds.mu
	holder.Lock()
	release := sync.OnceFunc(holder.Unlock)
	defer release()
	answer := make(chan bool, 1)
	go func() { answer <- pm.HoldsCredentialSources("plain") }()
	require.False(t, receive(t, answer, "the question of a plugin that does not declare the capability, with the mutex of the holder held by somebody else"))
	release()

	bound := newAttachFixture(t, api)
	require.Zero(t, testing.AllocsPerRun(100, func() { _ = bound.pm.HoldsCredentialSources(credentialPluginID) }),
		"and neither does it for a plugin that is bound")
}

// With the lease source production has (none) a connection is attached the empty set, which is the only set it can be
// attached; and a start of a running connection, which is a start under the epoch its sources were attached under, attaches
// nothing, where the first start after a stop does.
func TestAConnectionWithNothingBoundIsAttachedTheEmptySetOnceUnderEachEpoch(t *testing.T) {
	f := newAttachFixtureOver(t, false, api)

	require.NoError(t, f.attach("c1", 0))
	require.NoError(t, f.attach("c1", 0))
	require.NoError(t, f.attach("c1", 0))
	require.NoError(t, f.attach("c2", 0))
	require.NoError(t, f.attach("c1", 1))

	require.Equal(t, []credentialAttached{
		{connection: "c1", revision: 1},
		{connection: "c2", revision: 1},
		{connection: "c1", revision: 2},
	}, f.attached(), "one attach for each connection and epoch, under a revision that goes up")
}

func TestAConnectionWithNothingBoundButACredentialIsRefusedWhereNoLeaseSourceIsWired(t *testing.T) {
	f := newAttachFixtureOver(t, false, api)
	f.bind("c1", onAPI("cred-1"))

	err := f.attach("c1", 0)

	require.Equal(t, resource.ErrCredentialRequired, err)
	require.Empty(t, f.attached(), "the plugin was told nothing: a set that binds a credential cannot be made")
}

func TestABoundConnectionIsAttachedItsSlotsUnderFreshReferencesAndTheEarlierSetIsRevoked(t *testing.T) {
	f := newAttachFixture(t, api)
	f.bind("c1", onAPI("cred-1"))

	require.NoError(t, f.attach("c1", 0))
	first := f.attached()
	require.Len(t, first, 1)
	require.Equal(t, []string{api}, first[0].slots)
	require.EqualValues(t, 1, first[0].revision)
	require.True(t, f.served(first[0].refs[0]), "the reference is served once the plugin has acknowledged the set")

	// A stop moved the epoch: the connection is attached a set of fresh references, and the first one is revoked.
	require.NoError(t, f.attach("c1", 1))
	second := f.attached()
	require.Len(t, second, 2)
	require.EqualValues(t, 2, second[1].revision)
	require.NotEqual(t, first[0].refs[0], second[1].refs[0], "never the same reference twice")
	require.False(t, f.served(first[0].refs[0]), "the earlier set was revoked")
	require.True(t, f.served(second[1].refs[0]))

	// What the connection is bound to changed: a new set under the same epoch, bound to the credential it is now.
	f.bind("c1", onAPI("cred-2"))
	require.NoError(t, f.attach("c1", 1))
	require.Len(t, f.attached(), 3)
	require.False(t, f.served(second[1].refs[0]))
	f.bind("c1", onAPI("cred-2"))
	require.NoError(t, f.attach("c1", 1))
	require.Len(t, f.attached(), 3, "the same binding under the same epoch is current")
}

// A set the SDK would refuse never reaches the registry: the previous set is not revoked and no revision is spent.
func TestASetTheSDKWouldRefuseIsRefusedBeforeTheRegistryIsTouched(t *testing.T) {
	slots := make([]string, 0, 33)
	for i := range 33 {
		slots = append(slots, fmt.Sprintf("slot-%02d", i))
	}
	f := newAttachFixture(t, slots...)
	bound := func(count int) map[string]credentialhost.CredentialID {
		set := make(map[string]credentialhost.CredentialID, count)
		for _, slot := range slots[:count] {
			set[slot] = "cred-1"
		}
		return set
	}
	f.bind("c1", bound(2))
	require.NoError(t, f.attach("c1", 0))
	previous := f.attached()[0].refs[0]
	require.True(t, f.served(previous))

	for name, refused := range map[string]map[string]credentialhost.CredentialID{
		"a slot the plugin did not declare":    {"undeclared": "cred-1"},
		"more sources than one attach carries": bound(33),
		"a slot bound to no credential":        {slots[0]: ""},
	} {
		f.bind("c1", refused)
		require.Equal(t, resource.ErrCredentialRequired, f.attach("c1", 1), name)
		require.Len(t, f.attached(), 1, "%s: nothing was attached", name)
		require.True(t, f.served(previous), "%s: the previous set was not revoked", name)
	}

	f.bind("c1", bound(32))
	require.NoError(t, f.attach("c1", 1), "the most one attach carries is attached")
	attached := f.attached()
	require.Len(t, attached, 2)
	require.Len(t, attached[1].refs, 32)
	require.EqualValues(t, 2, attached[1].revision, "no revision was spent by the refusals")
}

// Every end of an attach but its acknowledgement fails the start, leaves the references of the attempt and of the set it
// replaced revoked and the revision spent, and the next attach is a new one under a greater revision.
func TestWhenTheAttachFailsTheStartFailsTheReferencesAreRevokedAndTheNextAttachUsesAGreaterRevision(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer error
		want   error
	}{
		{"a refusal of the plugin, which is definite", status.Error(codes.FailedPrecondition, attachCanary), resource.ErrCredentialRequired},
		{"a plugin that refuses the caller", status.Error(codes.PermissionDenied, attachCanary), resource.ErrCredentialDenied},
		{"a call that was cancelled", fmt.Errorf("%w %s", context.Canceled, attachCanary), resource.ErrCredentialRequired},
		{"a deadline that passed", fmt.Errorf("%w %s", context.DeadlineExceeded, attachCanary), resource.ErrCredentialRequired},
		{"a transport that failed", errors.New(attachCanary), resource.ErrCredentialRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAttachFixture(t, api)
			f.bind("c1", onAPI("cred-1"))
			require.NoError(t, f.attach("c1", 0))
			previous := f.attached()[0].refs[0]
			f.fake.mu.Lock()
			f.fake.attach = func(context.Context, string, uint64, []credential.SourceRef) error { return tc.answer }
			f.fake.mu.Unlock()

			err := f.attach("c1", 1)

			require.Equal(t, tc.want, err)
			require.NotContains(t, err.Error(), attachCanary, "the error is the class's own sentence")
			failed := f.attached()
			require.Len(t, failed, 2)
			require.EqualValues(t, 2, failed[1].revision)
			require.False(t, f.served(failed[1].refs[0]), "what was attached may have been applied: its references are revoked")
			require.False(t, f.served(previous), "and so is the set it replaced")

			f.fake.mu.Lock()
			f.fake.attach = nil
			f.fake.mu.Unlock()
			require.NoError(t, f.attach("c1", 1), "the connection is attached again, which a prepare in flight would refuse")
			next := f.attached()
			require.Len(t, next, 3)
			require.EqualValues(t, 3, next[2].revision, "under a greater revision than any the plugin may have been told")
			require.True(t, f.served(next[2].refs[0]))
			require.NotContains(t, next[2].refs, failed[1].refs[0])
		})
	}
}

// A replacement that fails leaves the host with no set of the connection that it could call current: the set it replaced is
// revoked and the plugin may hold the one that failed. A start under the same epoch, bound as the connection was before,
// attaches again, which it would not if the host still took the old set for the connection's.
func TestAFailedReplacementLeavesNoSetThatAStartUnderTheSameEpochCouldCallCurrent(t *testing.T) {
	f := newAttachFixture(t, api)
	f.bind("c1", onAPI("cred-1"))
	require.NoError(t, f.attach("c1", 5))
	f.bind("c1", onAPI("cred-2"))
	f.fake.mu.Lock()
	f.fake.attach = func(context.Context, string, uint64, []credential.SourceRef) error {
		return errors.New("the plugin did not answer")
	}
	f.fake.mu.Unlock()
	require.Error(t, f.attach("c1", 5), "a connection that is bound to something else fails to be replaced")
	f.fake.mu.Lock()
	f.fake.attach = nil
	f.fake.mu.Unlock()

	f.bind("c1", onAPI("cred-1"))
	require.NoError(t, f.attach("c1", 5))

	attached := f.attached()
	require.Len(t, attached, 3, "the set that was replaced is not taken for the connection's again")
	require.EqualValues(t, 3, attached[2].revision)
	require.True(t, f.served(attached[2].refs[0]))
}

// A registry remembers the revisions of as many connections as it may: one that it has not met, beyond that, is refused as a
// connection the host will not bind, which is the forbidden class; one it remembers is attached all the same.
func TestAConnectionBeyondWhatTheRegistryMayRememberIsRefusedAsForbidden(t *testing.T) {
	f := newAttachFixture(t, api)
	var admitted int
	var refused error
	for ; admitted < 4096; admitted++ {
		if refused = f.attach(fmt.Sprintf("c%d", admitted), 0); refused != nil {
			break
		}
	}

	require.Equal(t, resource.ErrCredentialDenied, refused)
	require.Positive(t, admitted)
	require.Len(t, f.attached(), admitted, "a refusal of the registry never reached the plugin")
	require.NoError(t, f.attach("c0", 1), "a connection the registry remembers is attached again, under the next epoch")
	require.Len(t, f.attached(), admitted+1)
}

// The attach is bound by the caller's context and by a deadline of the host's: the call carries a deadline no later than
// the bind's, a caller that gives up ends it, and a deadline that passes does. The plugin never answers: the attach ends
// when its context does, whichever ends it.
func TestTheAttachIsBoundByTheCallersContextAndByADeadline(t *testing.T) {
	type parked struct {
		attach  func(context.Context, string, uint64, []credential.SourceRef) error
		entered chan struct{}
		carried func() (time.Time, bool)
		// stuck says that the attach was ended by the backstop of the test and not by its context: the host set no deadline.
		stuck func() bool
	}
	park := func() *parked {
		p := &parked{entered: make(chan struct{})}
		var deadline time.Time
		var dated, backstopped bool
		p.attach = func(ctx context.Context, _ string, _ uint64, _ []credential.SourceRef) error {
			deadline, dated = ctx.Deadline()
			close(p.entered)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
				backstopped = true
				return errors.New("the attach was never ended")
			}
		}
		p.carried = func() (time.Time, bool) { return deadline, dated }
		p.stuck = func() bool { return backstopped }
		return p
	}
	t.Run("the caller gives up", func(t *testing.T) {
		f := newAttachFixture(t, api)
		f.bind("c1", onAPI("cred-1"))
		plugin := park()
		f.fake.attach = plugin.attach
		ctx, giveUp := context.WithCancel(t.Context())
		defer giveUp()
		answered := make(chan error, 1)
		go func() { answered <- f.pm.AttachCredentialSources(ctx, credentialPluginID, "c1", 0) }()
		receive(t, plugin.entered, "the attach to reach the client")

		giveUp()

		require.Equal(t, resource.ErrCredentialRequired, receive(t, answered, "the attach to end"))
		require.False(t, plugin.stuck(), "the attach ended with its context")
		after := time.Now()
		deadline, dated := plugin.carried()
		require.True(t, dated, "the call to the plugin carries a deadline")
		require.False(t, deadline.After(after.Add(credentialBindTimeout)), "and it is no later than the bind's")
		attached := f.attached()
		require.Len(t, attached, 1)
		require.False(t, f.served(attached[0].refs[0]))
		_, err := f.generation().Prepare("c1", nil)
		require.NoError(t, err, "nothing is left pending")
	})
	t.Run("the deadline passes", func(t *testing.T) {
		f := newAttachFixture(t, api)
		f.pm.credentialBinds.timeout = time.Millisecond
		plugin := park()
		f.fake.attach = plugin.attach

		err := f.attach("c1", 0)

		require.Equal(t, resource.ErrCredentialRequired, err, "the plugin never answered, and the start ends at the host's deadline")
		require.False(t, plugin.stuck(), "the attach ended with its deadline")
		_, prepared := f.generation().Prepare("c1", nil)
		require.NoError(t, prepared, "nothing is left pending")
	})
}

// The SDK answers that the caller is not authenticated when either side of the bind is gone: when the plugin closed its
// side, when the process died and when the host itself retired the bind. The host cannot tell them apart by the class, so
// the answer is an ordinary failure of the attach: the start fails as the class of any other end of the attach says, the
// attempt is revoked and its revision spent, and nothing of the plugin is touched: the bind stays in the holder, its
// registry stays open and the client is not stopped. The plugin is retired, or recovered, where its loss is found, and not
// here.
func TestAnAttachTheSDKAnswersUnauthenticatedFailsOnlyTheStart(t *testing.T) {
	f := newAttachFixture(t, api)
	raw := &rawLogs{}
	redacted := newManagerRecordingBackend()
	f.pm.logger = logging.New(logging.Config{
		Name: "omniview", Backend: &teeLogs{raw: raw, next: redacted}, Level: logging.NewLevelController(logging.LevelDebug),
	})
	f.bind("c1", onAPI("cred-1"))
	require.NoError(t, f.attach("c1", 0))
	ref := f.attached()[0].refs[0]
	process := requireBoundCredential(t, f.pm, credentialPluginID)
	f.fake.mu.Lock()
	f.fake.attach = func(context.Context, string, uint64, []credential.SourceRef) error {
		return status.Error(codes.Unauthenticated, attachCanary)
	}
	f.fake.mu.Unlock()

	err := f.attach("c1", 1)

	require.Equal(t, resource.ErrCredentialRequired, err)
	require.NotContains(t, err.Error(), attachCanary)
	require.False(t, f.served(ref), "the set it replaced is revoked, as it is by every attach that fails")
	failed := f.attached()
	require.Len(t, failed, 2)
	require.False(t, f.served(failed[1].refs[0]), "and so is the attempt")
	after := requireBoundCredential(t, f.pm, credentialPluginID)
	require.Equal(t, process.generation, after.generation, "the bind is still the plugin's")
	require.Same(t, process.credentials, after.credentials)
	probe, prepareErr := f.generation().Prepare("c2", nil)
	require.NoError(t, prepareErr, "the registry of the bind is open")
	f.generation().Abandon(probe)
	f.pm.credentialBinds.stopping.Wait()
	require.Zero(t, f.fake.stopped(), "the bind was not stopped")
	for _, line := range append(raw.rendered(), redacted.rendered()...) {
		require.NotContains(t, line, attachCanary)
	}

	f.fake.mu.Lock()
	f.fake.attach = nil
	f.fake.mu.Unlock()
	require.NoError(t, f.attach("c1", 1), "when the plugin answers again the connection is attached like any other")
	attached := f.attached()
	require.Len(t, attached, 3)
	require.EqualValues(t, 3, attached[2].revision, "under a revision greater than the one the failed attach spent")
	require.True(t, f.served(attached[2].refs[0]))
}

// An attach that is answered unauthenticated after its bind was retired and another bind took the plugin (a crash that was
// handled, and a load again, while the attach was in flight) closes nothing of the bind that took it.
func TestAnUnauthenticatedAnswerAfterTheBindWasReplacedLeavesTheBindThatReplacedIt(t *testing.T) {
	f := newAttachFixture(t, api)
	old := f.generation()
	successor := credentialhost.NewGeneration(credentialPluginID, f.book, nil)
	f.fake.attach = func(context.Context, string, uint64, []credential.SourceRef) error {
		f.pm.credentialBinds.mu.Lock()
		process := f.pm.credentialBinds.processes[credentialPluginID]
		process.credentials = successor
		process.attached = make(map[string]credentialAttachment)
		f.pm.credentialBinds.processes[credentialPluginID] = process
		f.pm.credentialBinds.mu.Unlock()
		return status.Error(codes.Unauthenticated, "")
	}

	require.Equal(t, resource.ErrCredentialRequired, f.attach("c1", 0))

	_, err := old.Prepare("c1", nil)
	require.NoError(t, err, "the registry the attach used is as open as it was: the attach closes nothing")
	_, err = successor.Prepare("c1", nil)
	require.NoError(t, err, "and so is the registry of the bind that replaced it")
}

func TestRevokingTheSourcesOfAConnectionRevokesItsReferencesAndLeavesTheRestAlone(t *testing.T) {
	f := newAttachFixture(t, api)
	f.bind("c1", onAPI("cred-1"))
	f.bind("c2", onAPI("cred-2"))
	require.NoError(t, f.attach("c1", 0))
	require.NoError(t, f.attach("c2", 0))
	first, second := f.attached()[0].refs[0], f.attached()[1].refs[0]

	f.pm.RevokeCredentialSources(credentialPluginID, []string{"c1", "unknown"})

	require.False(t, f.served(first))
	require.True(t, f.served(second), "another connection of the plugin keeps its set")
	require.NoError(t, f.attach("c2", 0))
	require.Len(t, f.attached(), 2, "and finds it current")
	require.NoError(t, f.attach("c1", 0), "the connection whose sources were revoked is attached again, under the epoch it had")
	attached := f.attached()
	require.Len(t, attached, 3)
	require.EqualValues(t, 2, attached[2].revision, "under a greater revision")
	require.True(t, f.served(attached[2].refs[0]))
}

// Attaches of different connections overlap, which they could not if the manager held a lock across the call to the plugin
// (the plugin's callbacks need those locks), and a connection is never attached twice at once.
func TestTheAttachesOfDifferentConnectionsOverlapAndOneConnectionIsNeverAttachedTwiceAtOnce(t *testing.T) {
	f := newAttachFixture(t, api)
	entered := make(chan string, 4)
	release := make(chan struct{})
	f.fake.attach = func(_ context.Context, connection string, _ uint64, _ []credential.SourceRef) error {
		entered <- connection
		<-release
		return nil
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, connection := range []string{"c1", "c2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- f.attach(connection, 0)
		}()
	}
	got := []string{receive(t, entered, "the first attach"), receive(t, entered, "the second attach")}
	slices.Sort(got)
	require.Equal(t, []string{"c1", "c2"}, got, "both attaches are in the plugin's hands at once")

	require.Equal(t, resource.ErrCredentialRequired, f.attach("c1", 0), "a second attach of a connection whose attach is in flight is refused")
	require.Len(t, f.attached(), 2, "and the plugin was not asked")

	close(release)
	wg.Wait()
	require.NoError(t, <-results)
	require.NoError(t, <-results)
}

// What a plugin said, and the references of the sets the host attached, are in no error, log or event of the host.
func TestNothingAPluginSaidOrTheHostAttachedReachesAnErrorALogOrAnEvent(t *testing.T) {
	f := newAttachFixture(t, api)
	recorder := &testRecordingEmitter{}
	f.pm.emitter = recorder
	redacted := newManagerRecordingBackend()
	raw := &rawLogs{}
	f.pm.logger = logging.New(logging.Config{
		Name: "omniview", Backend: &teeLogs{raw: raw, next: redacted}, Level: logging.NewLevelController(logging.LevelDebug),
	})
	f.bind("c1", onAPI("cred-1"))
	var shown []string
	show := func(err error) { shown = append(shown, fmt.Sprintf("%v|%+v|%#v|%s", err, err, err, err.Error())) }

	require.NoError(t, f.attach("c1", 0))
	for epoch, answer := range []error{
		status.Error(codes.FailedPrecondition, attachCanary), errors.New(attachCanary),
		fmt.Errorf("%w %s", context.DeadlineExceeded, attachCanary), status.Error(codes.Unauthenticated, attachCanary),
	} {
		f.fake.mu.Lock()
		f.fake.attach = func(context.Context, string, uint64, []credential.SourceRef) error { return answer }
		f.fake.mu.Unlock()
		show(f.attach("c1", uint64(epoch)+1))
	}

	secrets := [][]byte{[]byte(attachCanary), []byte("handle-1"), []byte("material-1")}
	for _, attached := range f.attached() {
		secrets = append(secrets, attached.refs...)
	}
	everything := append(append(raw.rendered(), redacted.rendered()...), shown...)
	require.Empty(t, recorder.getEvents(), "the attach emits no event, so there is none to carry a canary")
	for _, text := range everything {
		for _, secret := range secrets {
			for _, shape := range []string{string(secret), hex.EncodeToString(secret), fmt.Sprintf("%v", secret)} {
				require.NotContains(t, text, shape)
			}
		}
	}
}
