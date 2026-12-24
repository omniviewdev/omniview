package plugin

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The pin of a binding (credential_pin.go), over a real credential store with the development custody and the fakes of the plugins'
// processes: what the first use of a bound connection pins, what is served and refused afterwards, what keeps the pin and what clears it.

const pinnedSlot = "api"

func pinOrigins(t *testing.T, raw ...string) []credential.Claim {
	t.Helper()
	claims := make([]credential.Claim, len(raw))
	for i, address := range raw {
		claim, err := credential.Origin(address)
		require.NoError(t, err)
		claims[i] = claim
	}
	return claims
}

// use is a use of the connection's credential by the source of the set that the plugin was attached last, which reports the target.
func (f *bindingFixture) use(connection string, target []credential.Claim) credentialhost.Requester {
	f.t.Helper()
	var revision uint64
	for _, attached := range f.attached(bindingPluginA) {
		if attached.connection == connection {
			revision = attached.revision
		}
	}
	require.NotZero(f.t, revision, "the connection was attached")
	process, bound := f.pm.credentialBinds.processOf(bindingPluginA)
	require.True(f.t, bound, "the plugin's process is bound")
	return credentialhost.Requester{
		Plugin: bindingPluginA, Connection: connection, Slot: pinnedSlot, Revision: revision, Bind: process.credentials.ID(), Target: target,
	}
}

// pinnedFixture is a plugin whose connection is bound to a stored credential and attached, as a start of it leaves things.
func pinnedFixture(t *testing.T) (*bindingFixture, string, credentialhost.CredentialID) {
	t.Helper()
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	id := f.createToken(bindingPluginA, "token-one")
	connection := bindingConnection("one")
	f.set(bindingPluginA, connection, pinnedSlot, id)
	require.NoError(t, f.attach(bindingPluginA, connection, 0))
	return f, connection, id
}

func (f *bindingFixture) pinFormat() string {
	f.t.Helper()
	summaries := f.summaries(bindingPluginA)
	require.Len(f.t, summaries, 1)
	return summaries[0].Meta["format"]
}

func TestTheFirstUseOfABindingPinsItsTargetAndOnlyThatTargetIsServedAfterwards(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first, other := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	ctx := t.Context()

	require.NoError(t, b.admitTarget(ctx, f.use(connection, nil), id, nil, true), "a consumer that reports no target is served until a pin exists")
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned)
	require.Equal(t, "1", f.pinFormat(), "and nothing was written for it")

	require.NoError(t, b.admitTarget(ctx, f.use(connection, first), id, nil, true), "the first use that carries a target is served and pins it")
	pin, pinned, current := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.True(t, pinned)
	require.True(t, current)
	require.Equal(t, bindingPin{"https://one.example.test:6443"}, pin)
	require.Equal(t, "2", f.pinFormat(), "the pin is in the binding's record")

	require.NoError(t, b.admitTarget(ctx, f.use(connection, first), id, nil, true), "the same target is served again")
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, other), id, nil, true), credentialhost.ErrTargetMismatch, "another is refused")
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, nil), id, nil, true), credentialhost.ErrTargetMismatch, "so is a use with none")
	require.Equal(t, resource.TargetRefusedByPin, f.pm.TakeTargetRefusal(bindingPluginA, connection), "the refusal is noted for the start that it fails")
	require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection), "and said once")

	f.restart()
	require.NoError(t, f.attach(bindingPluginA, connection, 0))
	b = &f.pm.credentialBinds
	require.NoError(t, b.admitTarget(ctx, f.use(connection, first), id, nil, true), "the pin is kept when the host starts again")
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, other), id, nil, true), credentialhost.ErrTargetMismatch)
}

func TestABindingThatAPersonMakesOrChangesClearsItsPinEvenForTheSameCredential(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first, other := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	ctx := t.Context()
	require.NoError(t, b.admitTarget(ctx, f.use(connection, first), id, nil, true))

	outcome := f.set(bindingPluginA, connection, pinnedSlot, id)

	require.NotEqual(t, BindingUnchanged, outcome.Applied, "binding the same credential again is an approval, so it is a change")
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned)
	require.Equal(t, "1", f.pinFormat(), "and the record that older hosts read is what is kept")
	require.Equal(t, resource.CredentialAttachmentReplaced, f.pm.CredentialSourcesAttachment(bindingPluginA, connection, 0),
		"the credential is the same, and the next start still attaches a set of its own: the set before it is the one of the old approval")
	require.NoError(t, f.attach(bindingPluginA, connection, 0))
	require.NoError(t, b.admitTarget(ctx, f.use(connection, other), id, nil, true), "the server that the person approved is the one that is pinned next")
	pin, _, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.Equal(t, bindingPin{"https://two.example.test:6443"}, pin)

	f.clear(bindingPluginA, connection, pinnedSlot)
	require.Empty(t, f.summaries(bindingPluginA), "the pin goes with the binding's record")
	f.set(bindingPluginA, connection, pinnedSlot, id)
	_, pinned, _ = b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "and a binding that is made again starts without one")
}

func TestTheAudienceAnIssuerAttestedDecidesAloneAndPinsNothing(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	audience, elsewhere := pinOrigins(t, "https://one.example.test:6443", "https://three.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	ctx := t.Context()

	require.NoError(t, b.admitTarget(ctx, f.use(connection, audience[:1]), id, audience, true), "a target that is within the audience")
	require.NoError(t, b.admitTarget(ctx, f.use(connection, audience), id, audience, true))
	require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection))
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, elsewhere), id, audience, true), credentialhost.ErrTargetMismatch, "a target that is not")
	require.Equal(t, resource.TargetRefusedByAudience, f.pm.TakeTargetRefusal(bindingPluginA, connection),
		"the start that it fails is told it was the audience, which binding again does not change")
	mixed := []credential.Claim{audience[0], elsewhere[0]}
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, mixed), id, audience, true), credentialhost.ErrTargetMismatch,
		"a target of which one origin is outside the audience is outside it")
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, nil), id, audience, true), credentialhost.ErrTargetMismatch, "and no target")
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "the audience is not pinned: the issuer says it afresh with each lease")
	require.Equal(t, "1", f.pinFormat())
}

// A person binds the credential of a running connection again, for its next start, to approve the server that the connection points at
// now. The client that still runs holds a source of the set from before: it is served for the server that it reported and for no other,
// and it must not record any server as the one that the person approved. The start that follows pins the new one.
func TestASourceOfASetThatAPersonsChangeEndedIsServedForItsOwnTargetAndRecordsNoPin(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first, second := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	ctx := t.Context()
	old := f.use(connection, first)
	require.NoError(t, b.admitTarget(ctx, old, id, nil, true), "the first start pins its server")

	f.set(bindingPluginA, connection, pinnedSlot, id)

	require.NoError(t, b.admitTarget(ctx, old, id, nil, true), "the client that runs goes on being served the server that it was started for")
	require.ErrorIs(t, b.admitTarget(ctx, f.use(connection, second), id, nil, true), credentialhost.ErrTargetMismatch,
		"it is not served another server, which a second source of the set would ask for")
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "none of it wrote a pin")
	require.Equal(t, "1", f.pinFormat())
	require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection), "and it is no refusal of a start")

	require.NoError(t, f.attach(bindingPluginA, connection, 0))
	require.NoError(t, b.admitTarget(ctx, f.use(connection, second), id, nil, true), "the next start's set pins the server that the person approved")
	pin, _, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.Equal(t, bindingPin{"https://two.example.test:6443"}, pin)
}

// A person binds the slot of a running connection to another credential, for its next start. The client that runs holds a source of the
// set from before, for the credential that is not the table's now: it is served for the server that it reported and for no other.
func TestASourceOfASetWhoseSlotWasBoundToAnotherCredentialIsHeldToTheTargetItReported(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first, second := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	ctx := t.Context()
	old := f.use(connection, first)
	require.NoError(t, b.admitTarget(ctx, old, id, nil, true), "the first start pins its server")
	another := f.createToken(bindingPluginA, "token-two")

	f.set(bindingPluginA, connection, pinnedSlot, another)

	_, _, current := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, current, "the table binds the slot to another credential")
	require.NoError(t, b.admitTarget(ctx, old, id, nil, true), "the client that runs goes on being served the server that it was started for")
	elsewhere := old
	elsewhere.Target = second
	require.ErrorIs(t, b.admitTarget(ctx, elsewhere, id, nil, true), credentialhost.ErrTargetMismatch, "and it is not served for any other server")
	none := old
	none.Target = nil
	require.NoError(t, b.admitTarget(ctx, none, id, nil, true), "a source that reports no server is served as it always was")
	require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection), "none of it is the refusal of a start")
}

// A set that reported no target before a person bound its slot to another credential has nothing that shows what it was approved for,
// and a source of it that reports one now is not served: it is refused as unavailable, and the next start's set decides afresh.
func TestASourceOfASetThatReportedNoTargetBeforeAPersonsChangeIsNotServedOneAfterIt(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	old := f.use(connection, nil)
	require.NoError(t, b.admitTarget(t.Context(), old, id, nil, true))
	f.set(bindingPluginA, connection, pinnedSlot, f.createToken(bindingPluginA, "token-two"))
	old.Target = pinOrigins(t, "https://one.example.test:6443")

	require.ErrorIs(t, b.admitTarget(t.Context(), old, id, nil, true), credentialhost.ErrUnavailable)

	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned)
	require.Equal(t, "1", f.pinFormat())
}

// A first use is inside the write of its pin when a person changes the binding: the change waits for the connection, the pin is recorded
// before it, and the change clears it. Neither order leaves a pin behind that the person did not approve, and the source of the set that
// the change ended records none after it.
func TestAPinThatIsBeingRecordedWhenAPersonChangesTheBindingIsClearedByTheChange(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	use := f.use(connection, pinOrigins(t, "https://one.example.test:6443"))
	ctx := t.Context()
	front := f.hooked()
	inTheWrite, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	front.hooks(nil, func(record credentialstore.Record, next func() error) error {
		if record.Kind == credentialstore.KindBinding {
			once.Do(func() { close(inTheWrite) })
			<-release
		}
		return next()
	})
	used := make(chan error, 1)
	go func() { used <- b.admitTarget(ctx, use, id, nil, true) }()
	<-inTheWrite
	changed := make(chan error, 1)
	go func() {
		_, err := f.pm.SetCredentialBinding(ctx, bindingPluginA, connection, pinnedSlot, id, BindingApplyAtNextStart)
		changed <- err
	}()

	close(release)

	require.NoError(t, <-used, "the use that was recording its pin when the change came is served")
	require.NoError(t, <-changed)
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "and the change cleared what it recorded")
	require.Equal(t, "1", f.pinFormat())
	require.NoError(t, b.admitTarget(ctx, use, id, nil, true), "the source of the set that the change ended is served the server that it reported")
	_, pinned, _ = b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "and it records no pin after the change")
}

// A use that came through the bind of a process that was replaced is of no set that the host holds now, though its revision is the one
// that the replacement's first set has: the sets of a process are counted from the start again. It records no pin, and is not served.
func TestAUseThroughTheBindOfAProcessThatWasReplacedCannotRecordAPin(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first := pinOrigins(t, "https://one.example.test:6443")
	stale := f.use(connection, first)
	stale.Bind++ // The bind of the process before this one.

	err := b.admitTarget(t.Context(), stale, id, nil, true)

	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned, "it wrote nothing")
	require.Equal(t, "1", f.pinFormat())
	require.NoError(t, b.admitTarget(t.Context(), f.use(connection, first), id, nil, true), "and the use of the process that is bound now records it")
}

// A use of an older set of the same bind, which no change of a person ended, is of no set that is attached now: it records no pin.
func TestAUseOfAnOlderSetOfTheSameBindRecordsNoPin(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first := pinOrigins(t, "https://one.example.test:6443")
	older := f.use(connection, first)
	older.Revision++ // Not the revision of the set that is attached.

	err := b.admitTarget(t.Context(), older, id, nil, true)

	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	_, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
	require.False(t, pinned)
	require.Equal(t, "1", f.pinFormat())
}

// usersOfTheTurn is the number of first uses of the connection that have the turn at recording a pin or wait for it.
func (b *credentialBinds) usersOfTheTurn(connection string) int {
	b.pinning.mu.Lock()
	defer b.pinning.mu.Unlock()
	entry := b.pinning.held[connectionKey(bindingPluginA, connection)]
	if entry == nil {
		return 0
	}
	return entry.users
}

// Two first uses of one binding at once: the one that has the turn is inside the write of its pin, and the other waits for it. It then
// finds the pin that the first recorded, and is served if its target is that one, and refused for the pin if it is not: neither is
// refused as unavailable, which would have failed a start for no cause that a person could remove.
func TestTwoFirstUsesAtOnceAreNeverRefusedAsUnavailableForEachOther(t *testing.T) {
	first, second := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	for name, tc := range map[string]struct {
		target []credential.Claim
		want   error
		pinned bindingPin
	}{
		"the same target": {target: first, want: nil, pinned: bindingPin{"https://one.example.test:6443"}},
		"another target":  {target: second, want: credentialhost.ErrTargetMismatch, pinned: bindingPin{"https://one.example.test:6443"}},
	} {
		t.Run(name, func(t *testing.T) {
			f, connection, id := pinnedFixture(t)
			b := &f.pm.credentialBinds
			ctx := t.Context()
			front := f.hooked()
			inTheWrite, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			front.hooks(nil, func(record credentialstore.Record, next func() error) error {
				if record.Kind == credentialstore.KindBinding {
					once.Do(func() { close(inTheWrite) })
					<-release
				}
				return next()
			})
			firstUse, secondUse := make(chan error, 1), make(chan error, 1)
			go func() { firstUse <- b.admitTarget(ctx, f.use(connection, first), id, nil, true) }()
			<-inTheWrite
			go func() { secondUse <- b.admitTarget(ctx, f.use(connection, tc.target), id, nil, true) }()
			// The backstop is the only time in the test: nothing is decided by it.
			require.Eventually(t, func() bool { return b.usersOfTheTurn(connection) == 2 }, 30*time.Second, time.Millisecond,
				"the second use waits for the turn of the first")

			close(release)

			require.NoError(t, <-firstUse)
			got := <-secondUse
			if tc.want == nil {
				require.NoError(t, got)
			} else {
				require.ErrorIs(t, got, tc.want)
			}
			require.NotErrorIs(t, got, credentialhost.ErrUnavailable)
			pin, pinned, _ := b.pinOf(bindingPluginA, connection, pinnedSlot, id)
			require.True(t, pinned)
			require.Equal(t, tc.pinned, pin, "the first use's target is what is pinned")
		})
	}
}

// A call that began under a set that a new attach replaced, or through the bind of a process that was replaced, and is refused when it
// resumes, is refused to its caller and noted for no start: the start that is running would otherwise be told as refused for the target
// when it fails for another reason.
func TestARefusalOfAUseOfNoSetThatIsAttachedNowIsNotNotedForTheStartThatIsRunning(t *testing.T) {
	f, connection, id := pinnedFixture(t)
	b := &f.pm.credentialBinds
	first, other := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	require.NoError(t, b.admitTarget(t.Context(), f.use(connection, first), id, nil, true))
	audience := pinOrigins(t, "https://three.example.test:6443")

	for name, stale := range map[string]func(credentialhost.Requester) credentialhost.Requester{
		"a set that was replaced":     func(who credentialhost.Requester) credentialhost.Requester { who.Revision++; return who },
		"a process that was replaced": func(who credentialhost.Requester) credentialhost.Requester { who.Bind++; return who },
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, b.admitTarget(t.Context(), stale(f.use(connection, other)), id, nil, true), credentialhost.ErrTargetMismatch,
				"it is refused for the pin")
			require.ErrorIs(t, b.admitTarget(t.Context(), stale(f.use(connection, other)), id, audience, true), credentialhost.ErrTargetMismatch,
				"and for the audience")
			require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection), "and noted for no start")
		})
	}
}

// The audience that an issuer attested decides for each plugin that reads the credential, for the lease that it was made: a connection of one
// plugin that points at a server within it is served, a connection of another that points elsewhere is refused and told that it was the
// audience, and neither makes a pin.
func TestTheAudienceRefusesTheServerOfOnePluginAndNotTheOthersWhenTwoPluginsReadOneCredential(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
	shared := f.create(bindingPluginA, credential.TypeBearer, tokenMaterial("shared"))
	connection := bindingConnection("one")
	for _, plugin := range []string{bindingPluginA, bindingPluginB} {
		f.set(plugin, connection, pinnedSlot, shared)
		require.NoError(t, f.attach(plugin, connection, 0))
	}
	b := &f.pm.credentialBinds
	audience, elsewhere := pinOrigins(t, "https://one.example.test:6443"), pinOrigins(t, "https://two.example.test:6443")
	use := func(plugin string, target []credential.Claim) credentialhost.Requester {
		var revision uint64
		for _, attached := range f.attached(plugin) {
			if attached.connection == connection {
				revision = attached.revision
			}
		}
		process, bound := b.processOf(plugin)
		require.True(t, bound)
		return credentialhost.Requester{
			Plugin: plugin, Connection: connection, Slot: pinnedSlot, Revision: revision, Bind: process.credentials.ID(), Target: target,
		}
	}
	ctx := t.Context()

	require.NoError(t, b.admitTarget(ctx, use(bindingPluginA, audience), shared, audience, true), "the first plugin points within the audience")
	require.ErrorIs(t, b.admitTarget(ctx, use(bindingPluginB, elsewhere), shared, audience, true), credentialhost.ErrTargetMismatch,
		"the second plugin points elsewhere")

	require.Equal(t, resource.TargetNotRefused, f.pm.TakeTargetRefusal(bindingPluginA, connection))
	require.Equal(t, resource.TargetRefusedByAudience, f.pm.TakeTargetRefusal(bindingPluginB, connection))
	for _, plugin := range []string{bindingPluginA, bindingPluginB} {
		_, pinned, _ := b.pinOf(plugin, connection, pinnedSlot, shared)
		require.False(t, pinned, "the audience pins nothing, for either: %s", plugin)
	}
}
