package credentialhost

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The references of an operation of an issuer plugin (Generation.BeginOperation): one Get for each input of the call that the host is
// making, which end with it.

// operationRig is a Generation over a fake source that holds one credential, and an operation of it that names the credential as its input
// "vault".
type operationRig struct {
	gen    *Generation
	source *fakeSource
	op     *Operation
}

func newOperationRig(t *testing.T) *operationRig {
	t.Helper()
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	op, err := gen.BeginOperation(map[string]CredentialID{"vault": "cred"})
	require.NoError(t, err)
	t.Cleanup(op.End)
	return &operationRig{gen: gen, source: source, op: op}
}

func (r *operationRig) ref() []byte { return r.op.Sources()[0].Ref }

// get is a Get of the input's reference, as the issuer's SDK makes it, and gives the lease back as the SDK does once it has copied it.
func (r *operationRig) get(t *testing.T, target ...credential.Claim) error {
	t.Helper()
	lease, err := r.gen.Get(t.Context(), r.ref(), target)
	if err == nil {
		r.gen.ReleaseLease(lease)
	}
	return err
}

func requireClass(t *testing.T, code codes.Code, err error, what string) {
	t.Helper()
	require.Error(t, err, what)
	require.Equal(t, code, status.Code(err), what)
}

func TestAnOperationsInputIsServedForThePluginAndTheInputWithNoConnectionAndNoTarget(t *testing.T) {
	rig := newOperationRig(t)
	require.Len(t, rig.op.Sources(), 1)
	require.Equal(t, "vault", rig.op.Sources()[0].Slot, "the reference is named by the input")
	claim := credential.Claim{Kind: credential.ClaimOrigin, Value: "https://vault.example"}

	lease, err := rig.gen.Get(t.Context(), rig.ref(), []credential.Claim{claim})

	require.NoError(t, err)
	require.Equal(t, canaryMaterial, string(lease.Material["token"]), "it is served what the source holds")
	rig.gen.ReleaseLease(lease)
	asks := rig.source.asks()
	require.Len(t, asks, 1)
	require.Equal(t, "lease", asks[0].method)
	require.Equal(t, Requester{
		Plugin: testPlugin, Connection: "", Slot: "vault", Revision: 0, Bind: rig.gen.ID(), Target: nil, Input: true,
	}, asks[0].who, "for the plugin and the input: no connection, no set, and the target that the plugin reports is not passed on")
	given, most := rig.source.givenBack()
	require.Equal(t, 1, given)
	require.Equal(t, 1, most)
}

func TestTheReferencesOfAnOperationEndWithItAndNeverComeBack(t *testing.T) {
	rig := newOperationRig(t)
	require.NoError(t, rig.get(t))

	rig.op.End()

	requireClass(t, codes.PermissionDenied, rig.get(t), "a Get after the operation ended is refused")
	require.Len(t, rig.source.asks(), 1, "without asking the source")
	rig.op.End() // Ending twice does nothing.

	next, err := rig.gen.BeginOperation(map[string]CredentialID{"vault": "cred"})
	require.NoError(t, err)
	t.Cleanup(next.End)
	require.NotEqual(t, rig.ref(), next.Sources()[0].Ref, "another operation of the same input has another reference")
	requireClass(t, codes.PermissionDenied, rig.get(t), "and the one that ended stays refused")
}

func TestAGetThatIsWaitingForTheSourceWhenTheOperationEndsIsRefusedAndItsLeaseIsGivenBack(t *testing.T) {
	rig := newOperationRig(t)
	parked := newGate()
	rig.source.leaseHook = parked.pass
	result := make(chan error, 1)
	go func() { result <- rig.get(t) }()
	awaitSignal(t, parked.entered, "the Get reached the source")

	rig.op.End()
	parked.open()

	requireClass(t, codes.PermissionDenied, awaitErr(t, result), "it is refused when it goes on")
	given, most := rig.source.givenBack()
	require.Equal(t, 1, given, "and the lease that the source made for it is given back to the source")
	require.Equal(t, 1, most)
	require.True(t, wiped(rig.source.material(0)), "which wiped it")
}

func awaitErr(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("the call did not return")
		return nil
	}
}

func TestAnOperationsReferenceCanBeUsedForGetAndForNothingElse(t *testing.T) {
	rig := newOperationRig(t)
	lease, err := rig.gen.Get(t.Context(), rig.ref(), nil)
	require.NoError(t, err)
	handle, revision := bytes.Clone(lease.Handle), lease.Revision
	rig.gen.ReleaseLease(lease)

	err = rig.gen.Invalidate(t.Context(), rig.ref(), handle, revision, credential.TargetRejected)
	_, stream, watchErr := rig.gen.Watch(t.Context(), rig.ref(), nil)

	requireClass(t, codes.PermissionDenied, err, "an issuer cannot report a rejection through an input")
	requireClass(t, codes.PermissionDenied, watchErr, "or watch it")
	require.Nil(t, stream)
	for _, call := range rig.source.asks() {
		require.Equal(t, "lease", call.method, "nothing but the Get reached the source")
	}
	require.Zero(t, rig.source.registrations(), "and nothing is subscribed")
}

func TestTheReferencesOfOperationsAndOfConnectionsAreNeverTheSameBytes(t *testing.T) {
	rig := newOperationRig(t)
	set, err := rig.gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
	require.NoError(t, err)
	require.NoError(t, rig.gen.Commit(set))
	other, err := rig.gen.BeginOperation(map[string]CredentialID{"a": "cred", "b": "cred"})
	require.NoError(t, err)
	t.Cleanup(other.End)

	seen := map[string]bool{string(set.Sources()[0].Ref): true}
	for _, source := range append(rig.op.Sources(), other.Sources()...) {
		require.False(t, seen[string(source.Ref)], "a reference is minted once")
		require.Len(t, source.Ref, refBytes)
		seen[string(source.Ref)] = true
	}
	require.Equal(t, []string{"a", "b"}, []string{other.Sources()[0].Slot, other.Sources()[1].Slot}, "in the order of the names")

	// An operation's reference is for the input and its credential, and a connection's is not made another by it.
	lease, err := rig.gen.Get(t.Context(), set.Sources()[0].Ref, nil)
	require.NoError(t, err, "the set of the connection is served as it was")
	rig.gen.ReleaseLease(lease)
	require.Equal(t, "conn", rig.source.asks()[0].who.Connection)
	require.False(t, rig.source.asks()[0].who.Input)
}

func TestTheGenerationThatIsClosedBeginsNoOperationAndEndsTheOnesThatAreOpen(t *testing.T) {
	rig := newOperationRig(t)

	rig.gen.Close()

	requireClass(t, codes.PermissionDenied, rig.get(t), "a Get of an open operation is refused")
	_, err := rig.gen.BeginOperation(map[string]CredentialID{"vault": "cred"})
	require.ErrorIs(t, err, ErrClosed)
	rig.op.End() // The operation that was open can be ended all the same.
}

func TestAnOperationIsRefusedForTheInputsThatCannotBeBound(t *testing.T) {
	gen := NewGeneration(testPlugin, newFakeSource(), nil)
	tooMany := make(map[string]CredentialID)
	for i := range maxOperationInputs + 1 {
		tooMany[fmt.Sprintf("input-%d", i)] = "cred"
	}
	for name, inputs := range map[string]map[string]CredentialID{
		"an input with no name":       {"": "cred"},
		"an input with no credential": {"vault": ""},
		"more inputs than a call has": tooMany,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := gen.BeginOperation(inputs)
			require.ErrorIs(t, err, ErrInvalidBinding)
		})
	}
	_, err := NewGeneration(testPlugin, nil, nil).BeginOperation(map[string]CredentialID{"vault": "cred"})
	require.ErrorIs(t, err, ErrNoLeaseSource, "a generation with no lease source binds nothing")
}

func TestTheIssuerIsServedWhatItWasNotToldAndTheHostCanReportTheRejectionOfWhatItWasServed(t *testing.T) {
	rig := newOperationRig(t)

	require.NoError(t, rig.op.Reject(t.Context(), "vault"), "an input that the issuer was not served has no lease to name")
	require.NoError(t, rig.get(t))
	require.NoError(t, rig.op.Reject(t.Context(), "other"), "nor has an input that the operation does not have")
	require.Empty(t, rig.source.rejected("cred"), "so that nothing was reported")
	require.NoError(t, rig.op.Reject(t.Context(), "vault"))

	require.Equal(t, []uint64{1}, rig.source.rejected("cred"), "the lease that the issuer was served is the one that is reported, by its revision and its handle")
	asks := rig.source.asks()
	require.Equal(t, "reject", asks[len(asks)-1].method)
	require.Equal(t, Requester{
		Plugin: testPlugin, Connection: "", Slot: "vault", Revision: 0, Bind: rig.gen.ID(), Target: nil, Input: true,
	}, asks[len(asks)-1].who, "as the Get was made")
}

func TestWhatAnOperationRemembersOfALeaseIsAHandleThatItWipesWhenItEndsAndNothingElse(t *testing.T) {
	rig := newOperationRig(t)
	require.NoError(t, rig.get(t))
	rig.op.mu.Lock()
	kept := rig.op.leases["vault"].handle
	rig.op.mu.Unlock()
	require.Equal(t, canaryHandle, string(kept), "it keeps the handle, which a rejection names")
	require.Equal(t, "[REDACTED]", fmt.Sprint(rig.op), "and renders as a fixed word")

	rig.op.End()

	require.True(t, wiped(kept), "the copy is wiped")
	require.NoError(t, rig.op.Reject(t.Context(), "vault"), "and a rejection after the end reports nothing")
	require.Empty(t, rig.source.rejected("cred"))
	rig.op.served("vault", "cred", &credential.Lease{Handle: []byte("late"), Revision: 9})
	rig.op.mu.Lock()
	require.Empty(t, rig.op.leases, "a lease that is noted after the end is not kept")
	rig.op.mu.Unlock()
}

func TestAnInputThatTheSourceRefusesIsToldToTheIssuerAsTheRequirementThatNamesIt(t *testing.T) {
	rig := newOperationRig(t)
	for name, tc := range map[string]struct {
		err  error
		kind credential.RequirementError
	}{
		"a credential that is gone":            {err: ErrNotConfigured, kind: credential.ErrCredentialRequired},
		"a credential that needs a sign-in":    {err: ErrSignInRequired, kind: credential.ErrInteractionRequired},
		"a credential that needs a grant":      {err: ErrAccessRequired, kind: credential.ErrAccessRequired},
		"a credential that cannot be read now": {err: &InputError{Slot: "vault", Failure: InputSignIn}, kind: credential.ErrInteractionRequired},
	} {
		t.Run(name, func(t *testing.T) {
			rig.source.leaseErr = tc.err

			err := rig.get(t)

			var failure *credential.FailureError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, tc.kind, failure.Kind)
			require.Equal(t, "vault", failure.Slot, "the input is the slot that the issuer is told of")
		})
	}
	rig.source.leaseErr = context.Canceled
	require.ErrorIs(t, rig.get(t), context.Canceled)
}
