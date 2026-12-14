package credentialhost

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// requireDenied requires the refusal of a reference the Generation does not know: the permission-denied class, with no
// text.
func requireDenied(t *testing.T, err error, what string) {
	t.Helper()
	require.Equal(t, codes.PermissionDenied, status.Code(err), what)
	require.Equal(t, "rpc error: code = PermissionDenied desc = ", err.Error(), what)
}

// requireRefusesEverywhere requires that a reference is refused for Get, Invalidate and Watch.
func requireRefusesEverywhere(t *testing.T, gen *Generation, ref []byte, what string) {
	t.Helper()
	_, err := gen.Get(t.Context(), ref, nil)
	requireDenied(t, err, what+": Get")
	requireDenied(t, gen.Invalidate(t.Context(), ref, []byte(canaryHandle), 1, credential.TargetRejected), what+": Invalidate")
	_, stream, err := gen.Watch(t.Context(), ref, nil)
	require.Nil(t, stream, what+": Watch")
	requireDenied(t, err, what+": Watch")
}

func requireUsable(t *testing.T, gen *Generation, ref []byte, what string) {
	t.Helper()
	lease, err := gen.Get(t.Context(), ref, nil)
	require.NoError(t, err, what)
	lease.Wipe()
}

func prepare(t *testing.T, gen *Generation, connection string, slots map[string]CredentialID) *Attachment {
	t.Helper()
	set, err := gen.Prepare(connection, slots)
	require.NoError(t, err)
	return set
}

func prepareAndCommit(t *testing.T, gen *Generation, connection string, slots map[string]CredentialID) *Attachment {
	t.Helper()
	set := prepare(t, gen, connection, slots)
	require.NoError(t, gen.Commit(set))
	return set
}

func refsOf(set *Attachment) [][]byte {
	var refs [][]byte
	for _, source := range set.Sources() {
		refs = append(refs, source.Ref)
	}
	return refs
}

func TestReferencesAreUniqueOverTenThousandMints(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	seen := make(map[string]struct{})
	slots := map[string]CredentialID{"api": "cred", "registry": "cred", "extra": "cred"}
	for len(seen) < 10000 {
		connection := fmt.Sprintf("conn-%d", len(seen)%100)
		set := prepareAndCommit(t, gen, connection, slots)
		require.Len(t, set.Sources(), len(slots))
		for _, ref := range refsOf(set) {
			require.Len(t, ref, refBytes)
			_, repeated := seen[string(ref)]
			require.False(t, repeated, "a reference was minted twice")
			seen[string(ref)] = struct{}{}
		}
	}
}

func TestAReferenceIsNeverReusedAcrossReplaceRemoveAndRecreate(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	slots := map[string]CredentialID{"api": "cred"}
	var all [][]byte

	first := prepareAndCommit(t, gen, "conn", slots)
	all = append(all, refsOf(first)...)
	replaced := prepareAndCommit(t, gen, "conn", slots) // the same slot, on the same bind
	all = append(all, refsOf(replaced)...)
	gen.Remove("conn")
	recreated := prepareAndCommit(t, gen, "conn", slots)
	all = append(all, refsOf(recreated)...)
	abandoned := prepare(t, gen, "conn", slots)
	all = append(all, refsOf(abandoned)...)
	gen.Abandon(abandoned)
	again := prepareAndCommit(t, gen, "conn", slots)
	all = append(all, refsOf(again)...)

	seen := make(map[string]struct{})
	for _, ref := range all {
		_, repeated := seen[string(ref)]
		require.False(t, repeated, "a reference came back")
		seen[string(ref)] = struct{}{}
	}
	for i, ref := range all[:len(all)-1] {
		requireRefusesEverywhere(t, gen, ref, fmt.Sprintf("the reference minted %d", i))
	}
	requireUsable(t, gen, all[len(all)-1], "the last reference")
}

func TestARevokedReferenceIsRefusedForGetInvalidateAndAnOpenWatch(t *testing.T) {
	for name, revoke := range map[string]func(*testing.T, *bound){
		"it is replaced": func(t *testing.T, b *bound) {
			prepare(t, b.gen, "conn", map[string]CredentialID{"api": "cred"})
		},
		"its connection is removed": func(_ *testing.T, b *bound) { b.gen.Remove("conn") },
		"its generation is closed":  func(_ *testing.T, b *bound) { b.gen.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			first, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
			require.NoError(t, err)
			require.Equal(t, credential.Replacement{Revision: 1, Status: credential.StatusActive}, first)
			_, _, _, open := b.source.counts()
			require.Equal(t, 1, open)

			revoke(t, b)

			// The subscription at the source is ended by the revocation itself, before anyone reads the stream: nothing is
			// left to be woken by a replacement, and the source holds no registration of it.
			_, _, _, open = b.source.counts()
			require.Zero(t, open, "the source has no subscription left")
			require.Zero(t, b.source.registrations(), "the source holds no registration of it")
			// And the watch that was open has ended, at once and with the class the SDK forwards.
			_, err = recv(t, stream)
			requireDenied(t, err, "the open watch")
			requireRefusesEverywhere(t, b.gen, b.ref, "the revoked reference")
			require.NoError(t, stream.Close())
		})
	}
}

func TestAReferenceOfAnotherGenerationIsRefused(t *testing.T) {
	a, b := bindOne(t), bindOne(t)
	requireUsable(t, a.gen, a.ref, "A's own")
	requireUsable(t, b.gen, b.ref, "B's own")
	requireRefusesEverywhere(t, b.gen, a.ref, "A's reference at B")
	requireRefusesEverywhere(t, a.gen, b.ref, "B's reference at A")

	a.gen.Close()
	requireUsable(t, b.gen, b.ref, "B's own, after A was closed")
	requireRefusesEverywhere(t, a.gen, a.ref, "A's reference at A, once it is closed")
}

func TestAReferenceThatIsNotCommittedIsNotUsable(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	set := prepare(t, gen, "conn", map[string]CredentialID{"api": "cred"})

	requireRefusesEverywhere(t, gen, set.Sources()[0].Ref, "a reference that nothing has acknowledged")
	require.NoError(t, gen.Commit(set))
	requireUsable(t, gen, set.Sources()[0].Ref, "the same reference, once committed")
}

func TestPreparingRevokesThePreviousSetBeforeTheNextIsReturned(t *testing.T) {
	b := bindOne(t)
	old := b.ref

	set := prepare(t, b.gen, "conn", map[string]CredentialID{"api": "cred"})

	// Prepare has returned: the old set is dead and the new one is not yet alive, so the connection has no usable
	// reference at all until the plugin has acknowledged the set and the host committed it.
	requireRefusesEverywhere(t, b.gen, old, "the previous set")
	requireRefusesEverywhere(t, b.gen, set.Sources()[0].Ref, "the set that is being prepared")
	require.NoError(t, b.gen.Commit(set))
	requireUsable(t, b.gen, set.Sources()[0].Ref, "the new set")
}

func TestARevisionOnlyGoesUp(t *testing.T) {
	source := newFakeSource()
	source.set("a", 1, "ha", "ma")
	source.set("b", 1, "hb", "mb")
	gen := NewGeneration(testPlugin, source, nil)
	var revisions []uint64
	next := func(connection string, credentialID CredentialID, commit bool) {
		set := prepare(t, gen, connection, map[string]CredentialID{"api": credentialID})
		revisions = append(revisions, set.Revision())
		require.Equal(t, connection, set.Connection())
		if commit {
			require.NoError(t, gen.Commit(set))
		} else {
			gen.Abandon(set)
		}
	}

	next("conn", "a", true)  // 1
	next("conn", "b", true)  // 2: A to B
	next("conn", "a", true)  // 3: and back to A
	next("conn", "a", false) // 4: an attachment whose outcome is unknown spends its revision
	gen.Remove("conn")
	next("conn", "a", true) // 5: removed and created again
	gen.Remove("conn")
	set, err := gen.Prepare("conn", nil) // an empty set is a clear, and has a revision
	require.NoError(t, err)
	revisions = append(revisions, set.Revision())
	require.Empty(t, set.Sources())
	gen.Abandon(set)
	next("other", "a", true) // another connection has a revision of its own

	require.Equal(t, []uint64{1, 2, 3, 4, 5, 6, 1}, revisions)
}

func TestARevisionIsSpentOnlyByASetThatWasMinted(t *testing.T) {
	source := newFakeSource()
	gen := NewGeneration(testPlugin, source, nil)
	_, err := gen.Prepare("", map[string]CredentialID{"api": "cred"})
	require.ErrorIs(t, err, ErrInvalidBinding)
	_, err = gen.Prepare("conn", map[string]CredentialID{"": "cred"})
	require.ErrorIs(t, err, ErrInvalidBinding)
	_, err = gen.Prepare("conn", map[string]CredentialID{"api": ""})
	require.ErrorIs(t, err, ErrInvalidBinding)
	_, err = gen.Prepare(strings.Repeat("c", maxConnectionIDBytes+1), nil)
	require.ErrorIs(t, err, ErrInvalidBinding)
	_, err = gen.Prepare("not text \xff", nil)
	require.ErrorIs(t, err, ErrInvalidBinding)

	set := prepare(t, gen, "conn", map[string]CredentialID{"api": "cred"})
	require.EqualValues(t, 1, set.Revision(), "none of the refusals spent one")
	_, err = gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
	require.ErrorIs(t, err, ErrPrepareInFlight)
	gen.Abandon(set)
	require.EqualValues(t, 2, prepare(t, gen, "conn", nil).Revision(), "a refused prepare spent none either")
}

func TestOnlyOnePrepareIsInFlightForAConnection(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	slots := map[string]CredentialID{"api": "cred"}

	first := prepare(t, gen, "conn", slots)
	_, err := gen.Prepare("conn", slots)
	require.ErrorIs(t, err, ErrPrepareInFlight)
	other := prepare(t, gen, "other", slots)
	require.NoError(t, gen.Commit(other), "another connection is not held up")

	gen.Abandon(first)
	second := prepare(t, gen, "conn", slots)
	require.Greater(t, second.Revision(), first.Revision())
	require.ErrorIs(t, gen.Commit(first), ErrStaleAttachment, "an abandoned set cannot be committed")
	require.NoError(t, gen.Commit(second))
	require.ErrorIs(t, gen.Commit(second), ErrStaleAttachment, "a set is committed once")
	gen.Abandon(second) // a committed set is not abandoned: it stays
	requireUsable(t, gen, second.Sources()[0].Ref, "the committed set after Abandon")

	third := prepare(t, gen, "conn", slots)
	gen.Remove("conn") // removing the connection ends the set that was being prepared too
	require.ErrorIs(t, gen.Commit(third), ErrStaleAttachment)
	requireRefusesEverywhere(t, gen, third.Sources()[0].Ref, "the set whose connection was removed")
	require.Greater(t, prepare(t, gen, "conn", slots).Revision(), third.Revision())
}

func TestTheRevisionsAGenerationRemembersAreBounded(t *testing.T) {
	source := newFakeSource()
	gen := NewGeneration(testPlugin, source, nil)
	for i := range maxConnections {
		set, err := gen.Prepare(fmt.Sprintf("conn-%d", i), nil)
		require.NoError(t, err)
		gen.Abandon(set)
	}

	_, err := gen.Prepare("one more", nil)
	require.ErrorIs(t, err, ErrConnectionLimit)

	// The connections that are known keep their revision, and never lose it: removing one frees nothing and resets
	// nothing, because forgetting a revision would let a stale set be accepted again.
	gen.Remove("conn-0")
	_, err = gen.Prepare("one more", nil)
	require.ErrorIs(t, err, ErrConnectionLimit)
	set, err := gen.Prepare("conn-0", nil)
	require.NoError(t, err)
	require.EqualValues(t, 2, set.Revision())
	gen.Abandon(set)
}

// A set that was abandoned, replaced or removed leaves nothing behind in the generation but the revision of its
// connection: the references it revoked are not kept as a record of what was refused.
func TestARevokedSetLeavesNothingInTheGenerationButItsRevision(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	slots := map[string]CredentialID{"api": "cred", "registry": "cred"}

	set := prepare(t, gen, "conn", slots)
	require.Len(t, gen.refs, 2, "a prepared set is known to the generation")
	gen.Abandon(set)
	require.Empty(t, gen.refs, "an abandoned set")

	prepareAndCommit(t, gen, "conn", slots)
	require.Len(t, gen.refs, 2)
	prepareAndCommit(t, gen, "conn", slots)
	require.Len(t, gen.refs, 2, "a replaced set is gone, and the one that replaced it is there")
	pending := prepare(t, gen, "conn", slots)
	require.Len(t, gen.refs, 2, "a set that is prepared revokes the one it replaces")
	gen.Remove("conn")
	require.Empty(t, gen.refs, "a removed connection, with the set that was pending on it")
	require.ErrorIs(t, gen.Commit(pending), ErrStaleAttachment)
	require.Empty(t, gen.refs)
	require.Len(t, gen.connections, 1, "and the revision of the connection is remembered")
}

func TestAGenerationWithoutALeaseSourceBindsNothing(t *testing.T) {
	gen := NewGeneration(testPlugin, nil, nil)

	_, err := gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
	require.ErrorIs(t, err, ErrNoLeaseSource)
	requireRefusesEverywhere(t, gen, []byte("a reference"), "any reference")
	_, err = gen.Prompt(t.Context(), "operation", credential.ApprovalPendingPrompt{})
	requireDenied(t, err, "Prompt")
}

// A set of no slots binds nothing, so it needs no lease source: it is what a connection that is bound to nothing is
// attached, which a host that has no lease source must still be able to do.
func TestAGenerationWithoutALeaseSourcePreparesTheEmptySetAndNothingElse(t *testing.T) {
	gen := NewGeneration(testPlugin, nil, nil)

	empty, err := gen.Prepare("conn", nil)
	require.NoError(t, err)
	require.Equal(t, uint64(1), empty.Revision())
	require.Empty(t, empty.Sources())
	require.NoError(t, gen.Commit(empty))
	require.Empty(t, gen.refs, "the empty set refers to nothing")
	again, err := gen.Prepare("conn", map[string]CredentialID{})
	require.NoError(t, err)
	require.Equal(t, uint64(2), again.Revision(), "the revision of the connection goes on")
	gen.Abandon(again)
	_, err = gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
	require.ErrorIs(t, err, ErrNoLeaseSource)
	_, err = gen.Prepare("", nil)
	require.ErrorIs(t, err, ErrInvalidBinding, "and the connection is still checked")
}

// There is nothing to commit or abandon of no set: a caller that holds none cannot panic the generation, and what was
// prepared is untouched by either.
func TestNoSetIsNeitherCommittedNorAbandoned(t *testing.T) {
	b := bindOne(t)
	live := prepare(t, b.gen, "other", map[string]CredentialID{"api": "cred"})

	require.ErrorIs(t, b.gen.Commit(nil), ErrStaleAttachment)
	b.gen.Abandon(nil)

	require.NoError(t, b.gen.Commit(live))
	b.gen.Close()
	require.ErrorIs(t, b.gen.Commit(nil), ErrClosed)
}

func TestClosingAGenerationFencesItCompletely(t *testing.T) {
	b := bindOne(t)
	other := prepareAndCommit(t, b.gen, "second", map[string]CredentialID{"api": "cred"})
	pending := prepare(t, b.gen, "third", map[string]CredentialID{"api": "cred"})
	_, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
	require.NoError(t, err)

	b.gen.Close()
	b.gen.Close() // twice is safe

	_, err = recv(t, stream)
	requireDenied(t, err, "the open watch")
	for _, ref := range append(refsOf(other), refsOf(pending)...) {
		requireRefusesEverywhere(t, b.gen, ref, "a reference of the closed generation")
	}
	requireRefusesEverywhere(t, b.gen, b.ref, "the reference of the closed generation")
	_, err = b.gen.Prepare("conn", nil)
	require.ErrorIs(t, err, ErrClosed)
	require.ErrorIs(t, b.gen.Commit(pending), ErrClosed)
	b.gen.Abandon(pending)
	b.gen.Remove("conn")
	_, _, _, open := b.source.counts()
	require.Zero(t, open)
	require.Empty(t, b.gen.refs, "nothing of the generation is left")
}

// RemoveLive revokes the committed set of the revision it is given and no other: a set that a start is preparing for the connection while the
// caller decides (which Prepare has already put in the place of the one the caller meant) is left to be committed, and a committed set of
// another revision is left as it is.
func TestRemoveLiveRevokesOnlyTheCommittedSetOfItsRevision(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	old := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": "cred"})
	next := prepare(t, gen, "conn", map[string]CredentialID{"api": "cred"})

	gen.RemoveLive("conn", old.Revision())

	require.NoError(t, gen.Commit(next), "the set that was being prepared is committed all the same")
	requireUsable(t, gen, refsOf(next)[0], "and is served")
	gen.RemoveLive("conn", old.Revision())
	requireUsable(t, gen, refsOf(next)[0], "a set of another revision is left")
	gen.RemoveLive("conn", next.Revision())
	requireRefusesEverywhere(t, gen, refsOf(next)[0], "the committed set of the revision is revoked")
}
