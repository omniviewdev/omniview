package credentialhost

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// await receives the answer a test arranged for. The time it gives is only the backstop that fails the test.
func await[T any](t *testing.T, answer <-chan T, what string) T {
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

// recv reads the next replacement of a stream that is expected to answer, and fails the test, where a broken stream
// would hang it. The time it gives is only the backstop.
func recv(t *testing.T, stream credential.ReplacementStream) (credential.Replacement, error) {
	t.Helper()
	type answer struct {
		next credential.Replacement
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		next, err := stream.Recv()
		got <- answer{next, err}
	}()
	result := await(t, got, "the stream's Recv")
	return result.next, result.err
}

type getResult struct {
	lease credential.Lease
	err   error
}

// getInTheBackground starts a Get and returns what it answers.
func getInTheBackground(gen *Generation, ref []byte) <-chan getResult {
	answer := make(chan getResult, 1)
	go func() {
		lease, err := gen.Get(context.Background(), ref, nil)
		answer <- getResult{lease, err}
	}()
	return answer
}

// requireNoText requires that nothing a source or a plugin put in is in what the host rendered or returned.
func requireNoText(t *testing.T, v any, what string) {
	t.Helper()
	text := fmt.Sprintf("%v|%+v|%#v", v, v, v)
	if err, ok := v.(error); ok {
		text += "|" + err.Error()
	}
	for _, canary := range []string{canaryMaterial, canaryHandle, canarySource} {
		require.NotContains(t, text, canary, what)
	}
}

func TestGetReturnsTheCurrentLeaseOfTheBoundCredential(t *testing.T) {
	b := bindOne(t)

	lease, err := b.gen.Get(t.Context(), b.ref, nil)

	require.NoError(t, err)
	require.EqualValues(t, 1, lease.Revision)
	require.Equal(t, []byte(canaryHandle), lease.Handle)
	require.Equal(t, []byte(canaryMaterial), lease.Material["token"])
	// The lease is handed on as it is, and what is handed on is not wiped: it is the control of the tests that say a
	// refused lease is.
	require.Equal(t, []byte(canaryMaterial), b.source.material(0))
}

// The target that the consumer reported with a Get and with a Watch is what the source is asked with, for the binding that the
// reference is of; a rejection is about the lease that was served, and carries none.
func TestTheTargetOfAGetAndOfAWatchReachesTheSourceAndThatOfARejectionDoesNot(t *testing.T) {
	b := bindOne(t)
	target := []credential.Claim{{Kind: "origin", Value: "https://api.example.test:6443"}}

	lease, err := b.gen.Get(t.Context(), b.ref, target)
	require.NoError(t, err)
	_, stream, err := b.gen.Watch(t.Context(), b.ref, target)
	require.NoError(t, err)
	require.NotNil(t, stream)

	asked := b.source.asks()
	require.NotEmpty(t, asked)
	for _, call := range asked {
		require.Equal(t, target, call.who.Target, "the source is told the target of the use that it serves")
		require.EqualValues(t, 1, call.who.Revision, "and the set whose reference the use presented")
		require.Equal(t, b.gen.ID(), call.who.Bind, "and the bind that it came through")
	}
	before := len(asked)
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, lease.Handle, lease.Revision, credential.TargetRejected))
	asked = b.source.asks()
	require.Greater(t, len(asked), before)
	require.Empty(t, asked[len(asked)-1].who.Target)
}

// A use that the host refuses for its target is refused to the plugin as access that is required, for the slot, and with nothing more
// of why: what the plugin can do about it is what it can do about any other access that is required.
func TestAUseThatIsRefusedForItsTargetIsRefusedToThePluginAsAccessThatIsRequired(t *testing.T) {
	b := bindOne(t)
	b.source.leaseErr = fmt.Errorf("%w: %s", ErrTargetMismatch, canarySource)

	lease, err := b.gen.Get(t.Context(), b.ref, nil)

	var failure *credential.FailureError
	require.ErrorAs(t, err, &failure)
	require.ErrorIs(t, err, credential.ErrAccessRequired)
	require.Equal(t, "api", failure.Slot)
	requireNoText(t, err, "the error of a refused target")
	require.Nil(t, lease.Material)
}

func TestGetIsRefusedWithTheClassOfWhatTheSourceCouldNotServe(t *testing.T) {
	for name, test := range map[string]struct {
		fault error
		check func(*testing.T, error)
	}{
		"no credential is configured": {
			fmt.Errorf("%w: %s", ErrNotConfigured, canarySource),
			func(t *testing.T, err error) {
				require.ErrorIs(t, err, credential.ErrCredentialRequired)
				var failure *credential.FailureError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, "api", failure.Slot, "the plugin is told which of its slots")
				require.Nil(t, failure.SuggestedIssuer)
			},
		},
		"the credential needs a sign-in": {
			fmt.Errorf("%w: %s", ErrSignInRequired, canarySource),
			func(t *testing.T, err error) {
				require.ErrorIs(t, err, credential.ErrInteractionRequired)
				var failure *credential.FailureError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, "api", failure.Slot)
			},
		},
		"the call was cancelled": {
			fmt.Errorf("%w: %s", context.Canceled, canarySource),
			func(t *testing.T, err error) { require.Equal(t, context.Canceled, err) },
		},
		"the call ran out of time": {
			fmt.Errorf("%w: %s", context.DeadlineExceeded, canarySource),
			func(t *testing.T, err error) { require.Equal(t, context.DeadlineExceeded, err) },
		},
		"anything else": {
			errors.New(canarySource),
			func(t *testing.T, err error) { require.Equal(t, codes.Internal, status.Code(err)) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			b.source.leaseErr = test.fault

			lease, err := b.gen.Get(t.Context(), b.ref, nil)

			require.Error(t, err)
			test.check(t, err)
			requireNoText(t, err, "the error of a refused Get")
			require.Nil(t, lease.Material)
			require.True(t, wiped(b.source.material(0)), "what the source had made for the call is wiped")
		})
	}
}

func TestGetFindsOutThatItsReferenceWasRevokedWhileTheSourceWorked(t *testing.T) {
	for name, revoke := range map[string]func(*bound) error{
		"it is replaced": func(b *bound) error {
			_, err := b.gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
			return err
		},
		"its connection is removed": func(b *bound) error {
			b.gen.Remove("conn")
			return nil
		},
		"its generation is closed": func(b *bound) error {
			b.gen.Close()
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			parked := newGate()
			b.source.leaseHook = parked.pass
			defer parked.open()
			answer := getInTheBackground(b.gen, b.ref)
			awaitSignal(t, parked.entered, "the handler is in the lease source")
			require.False(t, wiped(b.source.material(0)), "the source has made the lease, which is held until the handler answers")

			// The revocation does not wait for the handler. A Generation that held a lock across its call to the source would
			// make it wait, so it runs on its own goroutine and what it waits for is bounded.
			revoked := make(chan error, 1)
			go func() { revoked <- revoke(b) }()
			require.NoError(t, await(t, revoked, "the revocation of a reference whose Get is waiting at the lease source, "+
				"which a lock held across the call to the source blocks"))
			parked.open()

			result := await(t, answer, "the handler's answer")
			requireDenied(t, result.err, "the handler whose reference was revoked while it waited")
			require.Nil(t, result.lease.Material, "no material is returned")
			require.True(t, wiped(b.source.material(0)), "and what was obtained is wiped")
		})
	}
}

// lend makes the current lease of the credential carry bytes that are a reference, as its handle or as the handle of its
// parent.
func lend(b *bound, ref []byte, asParent bool) {
	b.source.mu.Lock()
	defer b.source.mu.Unlock()
	if asParent {
		b.source.credentials["cred"].parents = [][]byte{ref}
		return
	}
	b.source.credentials["cred"].handle = ref
}

func TestAReferenceThatIsAHandleIsRefusedAsALease(t *testing.T) {
	for name, carry := range map[string]func(*testing.T, *bound){
		"the handle of the lease": func(_ *testing.T, b *bound) { lend(b, b.ref, false) },
		"a parent of the lease":   func(_ *testing.T, b *bound) { lend(b, b.ref, true) },
		"the reference of a set that is being prepared": func(t *testing.T, b *bound) {
			lend(b, prepare(t, b.gen, "other", map[string]CredentialID{"api": "cred"}).Sources()[0].Ref, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			carry(t, b)

			lease, err := b.gen.Get(t.Context(), b.ref, nil)

			require.Equal(t, codes.Internal, status.Code(err), "references and handles are separate namespaces")
			require.Nil(t, lease.Material)
			require.True(t, wiped(b.source.material(0)))
		})
	}
}

func TestInvalidateForwardsARejectionOfTheCurrentLease(t *testing.T) {
	b := bindOne(t)

	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))

	require.Equal(t, []uint64{1}, b.source.rejected("cred"))
	require.Equal(t, codes.InvalidArgument,
		status.Code(b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, "the target said so")),
		"a reason is one of a closed set, never the target's text")
}

func TestALateRejectionDoesNotEvictTheNewerLease(t *testing.T) {
	b := bindOne(t)
	b.source.replace("cred", "handle-2", "material-2") // revision 2 is delivered

	// Revision 1 is rejected late, by a consumer that was handed it before the replacement.
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
	// So is the current revision under a handle it never had.
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte("a handle that is not its"), 2, credential.TargetRejected))

	_, rejects, _, _ := b.source.counts()
	require.Zero(t, rejects, "neither reached the source")
	require.Empty(t, b.source.rejected("cred"))

	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte("handle-2"), 2, credential.TargetRejected))
	require.Equal(t, []uint64{2}, b.source.rejected("cred"), "the current lease is rejected by its own rejection")
}

func TestRepeatedIdenticalRejectionsAreForwardedOnce(t *testing.T) {
	t.Run("one after another", func(t *testing.T) {
		b := bindOne(t)
		for range 5 {
			require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
		}
		_, rejects, _, _ := b.source.counts()
		require.Equal(t, 1, rejects)
	})
	t.Run("at the same time", func(t *testing.T) {
		b := bindOne(t)
		parked := newGate()
		b.source.rejectHook = parked.pass
		defer parked.open()
		var wg sync.WaitGroup
		failures := make(chan error, 20)
		for range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				failures <- b.gen.Invalidate(context.Background(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected)
			}()
		}
		awaitSignal(t, parked.entered, "the first report is at the source")
		parked.open()
		wg.Wait()
		close(failures)

		for err := range failures {
			require.NoError(t, err)
		}
		_, rejects, _, _ := b.source.counts()
		require.Equal(t, 1, rejects, "twenty identical reports, one call of the source")
	})
}

func TestARejectionThatFailedIsForwardedAgain(t *testing.T) {
	b := bindOne(t)
	b.source.rejectErr = fmt.Errorf("%w: %s", ErrNotConfigured, canarySource)

	err := b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected)

	require.ErrorIs(t, err, credential.ErrCredentialRequired)
	requireNoText(t, err, "the error of a refused Invalidate")
	b.source.rejectErr = errors.New(canarySource)
	err = b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected)
	require.Equal(t, codes.Internal, status.Code(err))
	requireNoText(t, err, "the error of a refused Invalidate")

	b.source.rejectErr = nil
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
	_, rejects, _, _ := b.source.counts()
	require.Equal(t, 3, rejects, "a report that failed is not remembered as reported")
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
	_, rejects, _, _ = b.source.counts()
	require.Equal(t, 3, rejects, "and one that succeeded is")
}

func TestInvalidateFindsOutThatItsReferenceWasRevokedWhileItWasForwarded(t *testing.T) {
	b := bindOne(t)
	parked := newGate()
	b.source.rejectHook = parked.pass
	defer parked.open()
	answer := make(chan error, 1)
	go func() {
		answer <- b.gen.Invalidate(context.Background(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected)
	}()
	awaitSignal(t, parked.entered, "the report is at the source")

	closed := make(chan struct{})
	go func() {
		b.gen.Close()
		close(closed)
	}()
	awaitSignal(t, closed, "Close of a Generation while a report is waiting at the lease source, "+
		"which a lock held across the call to the source blocks")
	parked.open()

	requireDenied(t, await(t, answer, "the answer"), "a report on a reference that was revoked while it was forwarded")
}

func TestAWatchStartsWithTheCurrentRevisionAndStatusAndThenFollowsReplacements(t *testing.T) {
	b := bindOne(t)
	b.source.replace("cred", "handle-2", "material-2") // the watch starts after the second revision
	first, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()
	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, first, "the current revision and status")

	b.source.replace("cred", "handle-3", "material-3")
	b.source.withdraw("cred", credential.StatusRevoking)

	next, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.Replacement{Revision: 3, Status: credential.StatusActive}, next)
	next, err = recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.Replacement{Revision: 4, Status: credential.StatusRevoking}, next)
}

// A replacement that reaches the stream before the snapshot was returned, and is not newer than it, is the snapshot's own.
type earlySource struct{ *fakeSource }

func (s earlySource) Subscribe(
	ctx context.Context, who Requester, id CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	notify(credential.Replacement{Revision: 3, Status: credential.StatusActive})
	notify(credential.Replacement{Revision: 5, Status: credential.StatusExpired})
	return s.fakeSource.Subscribe(ctx, who, id, notify)
}

func TestAWatchKeepsOnlyWhatIsNewerThanItsSnapshot(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 4, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, earlySource{source}, nil)
	set := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": "cred"})

	first, stream, err := gen.Watch(t.Context(), set.Sources()[0].Ref, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()

	require.EqualValues(t, 4, first.Revision)
	next, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.Replacement{Revision: 5, Status: credential.StatusExpired}, next)
}

func TestAWatchThatOverflowsEndsWithResourceExhaustedAndReleasesItsSubscription(t *testing.T) {
	b := bindOne(t)
	_, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
	require.NoError(t, err)
	for range watchQueue {
		b.source.replace("cred", "h", "m")
	}
	_, err = recv(t, stream) // reads one, which makes room for the one that comes next
	require.NoError(t, err)
	for range watchQueue {
		b.source.replace("cred", "h", "m")
	}

	_, err = recv(t, stream)

	require.Equal(t, codes.ResourceExhausted, status.Code(err), "what is queued is dropped: the reader resubscribes for a new snapshot")
	_, _, _, open := b.source.counts()
	require.Zero(t, open, "the subscription at the source is ended")
	first, again, err := b.gen.Watch(t.Context(), b.ref, nil)
	require.NoError(t, err, "and the reference is not the worse for it")
	require.EqualValues(t, 1+2*watchQueue, first.Revision)
	require.NoError(t, again.Close())
	require.NoError(t, stream.Close())
}

// A source that notifies more replacements than a watch holds before it has returned the snapshot, each of them newer than
// the snapshot, so that the stream overflows while it is being opened.
type floodingSource struct{ *fakeSource }

func (s floodingSource) Subscribe(
	ctx context.Context, who Requester, id CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	for revision := uint64(2); revision <= watchQueue+2; revision++ {
		notify(credential.Replacement{Revision: revision, Status: credential.StatusActive})
	}
	return s.fakeSource.Subscribe(ctx, who, id, notify)
}

func TestAWatchThatOverflowsBeforeItIsReturnedIsRefusedWithTheClassOfAnOverflow(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, floodingSource{source}, nil)
	set := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": "cred"})
	ref := set.Sources()[0].Ref

	first, stream, err := gen.Watch(t.Context(), ref, nil)

	require.Nil(t, stream)
	require.Zero(t, first, "nothing is handed out")
	require.Equal(t, codes.ResourceExhausted, status.Code(err), "the class of an overflow of an open stream: the reader subscribes again")
	require.Equal(t, "rpc error: code = ResourceExhausted desc = ", err.Error())
	_, _, _, open := source.counts()
	require.Zero(t, open, "the subscription it made is ended")
	gen.mu.Lock()
	require.Empty(t, gen.refs[set.bindings[0].digest].watches, "nothing is left registered with the reference")
	gen.mu.Unlock()
	requireUsable(t, gen, ref, "the reference is not the worse for it")
}

func TestAWatchEndsWhenItsReaderGivesUp(t *testing.T) {
	t.Run("the context is cancelled", func(t *testing.T) {
		b := bindOne(t)
		ctx, cancel := context.WithCancel(t.Context())
		_, stream, err := b.gen.Watch(ctx, b.ref, nil)
		require.NoError(t, err)
		answer := make(chan error, 1)
		go func() {
			_, recvErr := stream.Recv()
			answer <- recvErr
		}()

		cancel()

		require.Equal(t, codes.Canceled, status.Code(await(t, answer, "the parked Recv")))
		require.NoError(t, stream.Close())
		_, _, _, open := b.source.counts()
		require.Zero(t, open)
	})
	t.Run("the context has run out of time before the watch is opened", func(t *testing.T) {
		b := bindOne(t)
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()

		_, stream, err := b.gen.Watch(ctx, b.ref, nil)

		require.Nil(t, stream, "no stream is handed to a reader that has gone")
		require.Equal(t, codes.DeadlineExceeded, status.Code(err))
		_, _, _, open := b.source.counts()
		require.Zero(t, open, "the subscription the source registered is ended")
		require.Zero(t, b.source.registrations())
	})
	t.Run("the stream is closed", func(t *testing.T) {
		b := bindOne(t)
		_, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
		require.NoError(t, err)
		answer := make(chan error, 1)
		go func() {
			_, recvErr := stream.Recv()
			answer <- recvErr
		}()

		require.NoError(t, stream.Close())
		require.NoError(t, stream.Close(), "closing twice is safe")

		require.Equal(t, codes.Canceled, status.Code(await(t, answer, "the parked Recv")))
		_, _, _, open := b.source.counts()
		require.Zero(t, open)
	})
}

func TestAWatchOnACredentialTheSourceCannotSubscribeIsRefusedWithAClass(t *testing.T) {
	for name, test := range map[string]struct {
		fault error
		check func(*testing.T, error)
	}{
		"no credential is configured": {
			fmt.Errorf("%w: %s", ErrNotConfigured, canarySource),
			func(t *testing.T, err error) { require.ErrorIs(t, err, credential.ErrCredentialRequired) },
		},
		"the credential needs a sign-in": {
			fmt.Errorf("%w: %s", ErrSignInRequired, canarySource),
			func(t *testing.T, err error) { require.ErrorIs(t, err, credential.ErrInteractionRequired) },
		},
		"anything else": {
			errors.New(canarySource),
			func(t *testing.T, err error) { require.Equal(t, codes.Internal, status.Code(err)) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			b.source.subscribeErr = test.fault

			_, stream, err := b.gen.Watch(t.Context(), b.ref, nil)

			require.Nil(t, stream)
			test.check(t, err)
			requireNoText(t, err, "the error of a refused Watch")
			_, _, _, open := b.source.counts()
			require.Zero(t, open)
			b.gen.mu.Lock()
			require.Empty(t, b.gen.refs[b.set.bindings[0].digest].watches, "nothing is left registered with the reference")
			b.gen.mu.Unlock()
		})
	}
}

func TestARevocationWhileASubscriptionIsBeingMadeEndsItAndReleasesTheSource(t *testing.T) {
	b := bindOne(t)
	parked := newGate()
	b.source.subscribeHook = parked.pass
	defer parked.open()
	type watched struct {
		stream credential.ReplacementStream
		err    error
	}
	answer := make(chan watched, 1)
	go func() {
		_, stream, err := b.gen.Watch(context.Background(), b.ref, nil)
		answer <- watched{stream, err}
	}()
	awaitSignal(t, parked.entered, "the Watch is subscribing at the source")

	removed := make(chan struct{})
	go func() {
		b.gen.Remove("conn")
		close(removed)
	}()
	awaitSignal(t, removed, "Remove of a connection while a Watch is subscribing at the lease source, "+
		"which a lock held across the call to the source blocks")
	parked.open()

	result := await(t, answer, "the Watch's answer")
	require.Nil(t, result.stream)
	requireDenied(t, result.err, "a Watch whose reference was revoked while it subscribed")
	_, _, _, open := b.source.counts()
	require.Zero(t, open, "the subscription it made is ended")
}

// goroutinesBackTo waits until the process has no more goroutines than it had. The time it gives is only the backstop.
func goroutinesBackTo(t *testing.T, before int, what string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			require.FailNow(t, what, "%d goroutines, there were %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSubscribingAndRevokingTwoHundredTimesLeavesNoGoroutineAndNoSubscription(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	slots := map[string]CredentialID{"api": "cred"}
	before := runtime.NumGoroutine()

	for i := range 200 {
		set := prepareAndCommit(t, gen, "conn", slots)
		_, stream, err := gen.Watch(t.Context(), set.Sources()[0].Ref, nil)
		require.NoError(t, err)
		reader := make(chan error, 1)
		go func() {
			_, recvErr := stream.Recv()
			reader <- recvErr
		}()
		switch i % 3 {
		case 0:
			prepare(t, gen, "conn", slots) // replaced
			gen.Remove("conn")
		case 1:
			gen.Remove("conn")
		default:
			require.NoError(t, stream.Close())
		}
		recvErr := await(t, reader, "the reader")
		require.Error(t, recvErr)
		_, _, _, open := source.counts()
		require.Zero(t, open, "cycle %d", i)
	}

	goroutinesBackTo(t, before, "no reader is left")
	gen.mu.Lock()
	for _, c := range gen.connections {
		require.Empty(t, c.live)
	}
	gen.mu.Unlock()
	require.Zero(t, source.registrations(), "the source holds no registration of a watch that ended")
}

func TestRetiringAGenerationEndsEveryOpenWatchAndTheirSubscriptions(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	gen := NewGeneration(testPlugin, source, nil)
	var streams []credential.ReplacementStream
	for i := range 5 {
		set := prepareAndCommit(t, gen, fmt.Sprintf("conn-%d", i), map[string]CredentialID{"api": "cred"})
		_, stream, err := gen.Watch(t.Context(), set.Sources()[0].Ref, nil)
		require.NoError(t, err)
		streams = append(streams, stream)
	}
	_, _, _, open := source.counts()
	require.Equal(t, 5, open)

	gen.Close()

	_, _, _, open = source.counts()
	require.Zero(t, open, "every subscription was ended before Close returned")
	for _, stream := range streams {
		_, err := recv(t, stream)
		requireDenied(t, err, "an open watch of the retired generation")
	}
}

func TestAHandlerParkedInASourceDoesNotHoldUpAnythingElse(t *testing.T) {
	source := newFakeSource()
	source.set("slow", 1, "h-slow", "m-slow")
	source.set("fast", 1, "h-fast", "m-fast")
	gen := NewGeneration(testPlugin, source, nil)
	slow := prepareAndCommit(t, gen, "slow-conn", map[string]CredentialID{"api": "slow"})
	fast := prepareAndCommit(t, gen, "fast-conn", map[string]CredentialID{"api": "fast"})
	elsewhere := NewGeneration(testPlugin, source, nil)
	other := prepareAndCommit(t, elsewhere, "slow-conn", map[string]CredentialID{"api": "fast"})

	parked := newGate()
	var first atomic.Bool
	source.leaseHook = func() {
		if first.CompareAndSwap(false, true) {
			parked.pass()
		}
	}
	defer parked.open()
	answer := getInTheBackground(gen, slow.Sources()[0].Ref)
	awaitSignal(t, parked.entered, "the first handler is in the source")

	// Everything below runs while that handler is parked in the lease source, and each of it completes. It runs on a goroutine
	// of its own, which says what it is doing, so that a Generation that held a lock across its call to the source ends the
	// test by naming the operation that is blocked, not with the timeout of the package. The handler is let go by the test's
	// own goroutine.
	usable := func(g *Generation, ref []byte) error {
		lease, err := g.Get(context.Background(), ref, nil)
		lease.Wipe()
		return err
	}
	committed := func(slot, credentialID, connection string) error {
		set, err := gen.Prepare(connection, map[string]CredentialID{slot: CredentialID(credentialID)})
		if err != nil {
			return err
		}
		return gen.Commit(set)
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"a Get of another connection", func() error { return usable(gen, fast.Sources()[0].Ref) }},
		{"a Get of another plugin's Generation", func() error { return usable(elsewhere, other.Sources()[0].Ref) }},
		{"a Watch of another connection, and its Close", func() error {
			_, stream, err := gen.Watch(t.Context(), fast.Sources()[0].Ref, nil)
			if err != nil {
				return err
			}
			return stream.Close()
		}},
		{"an Invalidate of another connection", func() error {
			return gen.Invalidate(t.Context(), fast.Sources()[0].Ref, []byte("h-fast"), 1, credential.TargetRejected)
		}},
		{"a Prepare and a Commit of the parked handler's own connection", func() error { return committed("api", "slow", "slow-conn") }},
		{"a Prepare and a Commit of a third connection", func() error { return committed("api", "fast", "third-conn") }},
		{"the Close of both Generations", func() error {
			elsewhere.Close()
			gen.Close()
			return nil
		}},
	}
	var current atomic.Value
	done := make(chan error, 1)
	go func() {
		for _, step := range steps {
			current.Store(step.name)
			if err := step.run(); err != nil {
				done <- fmt.Errorf("%s: %w", step.name, err)
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(30 * time.Second):
		require.FailNow(t, "an operation did not complete while a handler was parked in the lease source", "blocked: %v", current.Load())
	}

	parked.open()
	result := await(t, answer, "the first handler's answer")
	requireDenied(t, result.err, "the handler whose reference was revoked while it waited")
}

// getters are goroutines that call Get on whichever reference is the current one, until they are stopped, and count what
// they were answered.
type getters struct {
	gen        *Generation
	current    atomic.Pointer[[]byte]
	answered   atomic.Int64
	unexpected atomic.Int64
	stop       chan struct{}
	stopAll    func()
	ended      chan struct{}
}

// startGetters starts n getters that wait for start, and arms their stop before any of them runs.
func startGetters(gen *Generation, n int, first []byte, start <-chan struct{}) *getters {
	g := &getters{gen: gen, stop: make(chan struct{}), ended: make(chan struct{})}
	g.stopAll = sync.OnceFunc(func() { close(g.stop) })
	g.current.Store(&first)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			g.get()
		}()
	}
	go func() {
		wg.Wait()
		close(g.ended)
	}()
	return g
}

func (g *getters) get() {
	for {
		select {
		case <-g.stop:
			return
		default:
		}
		lease, err := g.gen.Get(context.Background(), *g.current.Load(), nil)
		lease.Wipe()
		if err != nil && status.Code(err) != codes.PermissionDenied {
			g.unexpected.Add(1)
		}
		g.answered.Add(1)
	}
}

// cycle prepares and commits the connection n times and, after each, waits for the getters to be answered at least once
// more, so that every cycle replaces the reference while they run.
func (g *getters) cycle(connection string, slots map[string]CredentialID, n int) error {
	for range n {
		seen := g.answered.Load()
		set, err := g.gen.Prepare(connection, slots)
		if err == nil {
			err = g.gen.Commit(set)
		}
		if err != nil {
			return err
		}
		ref := set.Sources()[0].Ref
		g.current.Store(&ref)
		if err = g.answeredBeyond(seen); err != nil {
			return err
		}
	}
	return nil
}

// answeredBeyond waits until the getters have been answered more often than seen. The time it gives is only the backstop.
func (g *getters) answeredBeyond(seen int64) error {
	deadline := time.Now().Add(30 * time.Second)
	for g.answered.Load() == seen {
		if time.Now().After(deadline) {
			return errors.New("no getter was answered after the connection was prepared and committed")
		}
		runtime.Gosched()
	}
	return nil
}

func TestGetsArrivingWhileTheSameConnectionIsPreparedAndCommittedAreDecidedWithoutDeadlock(t *testing.T) {
	const readers, cycles = 8, 200
	b := bindOne(t)
	start := make(chan struct{})
	g := startGetters(b.gen, readers, b.ref, start)
	defer g.stopAll() // armed before the writer starts, so that no way out of the test leaves a getter running

	// The writer replaces the reference a fixed number of times, and each Get is served (its reference was the connection's)
	// or refused (a cycle replaced it first): which of them is the schedule's, and what is required is that every one is
	// decided and that none waits on what another holds.
	writer := make(chan error, 1)
	go func() {
		close(start)
		writer <- g.cycle("conn", map[string]CredentialID{"api": "cred"}, cycles)
	}()
	require.NoError(t, await(t, writer, "the writer's cycles, which no getter may be able to block"))
	g.stopAll()
	await(t, g.ended, "the getters, which no Get may be able to block")
	require.Zero(t, g.unexpected.Load(), "a Get was answered with something other than a lease or the permission-denied class")
	require.GreaterOrEqual(t, g.answered.Load(), int64(cycles), "the getters were answered at least once for every cycle")
}

// A report that reaches the registry for a binding that was revoked after the source found its lease current is not
// forwarded: the registry decides, under the lock that revocation takes, whether the binding is still live before it
// admits the report, so that the source is never told of a binding that is already gone.
func TestAReportIsNotForwardedForABindingThatWasRevokedAfterItsLeaseWasFoundCurrent(t *testing.T) {
	for name, revoke := range map[string]func(*testing.T, *bound){
		"its connection is removed": func(_ *testing.T, b *bound) { b.gen.Remove("conn") },
		"its generation is closed":  func(_ *testing.T, b *bound) { b.gen.Close() },
		"it is replaced": func(t *testing.T, b *bound) {
			_, err := b.gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			// The hook runs after the source has said that revision 1 is the current lease, and before the registry admits
			// the report.
			b.source.currentHook = func() { revoke(t, b) }

			err := b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected)

			requireDenied(t, err, "a report on a binding that was revoked")
			_, rejects, _, _ := b.source.counts()
			require.Zero(t, rejects, "the source was not told of it")
		})
	}
}

// A report that a replacement overtook while it waited (the source found its lease current, and then revision 2 came and
// the rejection of revision 2 was reported) is not forwarded, and does not displace the record of the newer lease's report:
// the rejection of revision 2, reported again, is not forwarded a second time.
func TestALateReportOfAnOlderLeaseDoesNotDisplaceTheRecordOfANewerLeasesReport(t *testing.T) {
	b := bindOne(t)
	parked := newGate()
	var first atomic.Bool
	b.source.currentHook = func() {
		if first.CompareAndSwap(false, true) {
			parked.pass()
		}
	}
	defer parked.open()
	late := make(chan error, 1)
	go func() {
		late <- b.gen.Invalidate(context.Background(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected)
	}()
	awaitSignal(t, parked.entered, "the report of revision 1 has found its lease current")

	b.source.replace("cred", "handle-2", "material-2")
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte("handle-2"), 2, credential.TargetRejected))
	_, rejects, _, _ := b.source.counts()
	require.Equal(t, 1, rejects, "the rejection of revision 2 was forwarded")

	parked.open()
	require.NoError(t, await(t, late, "the late report"))
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte("handle-2"), 2, credential.TargetRejected))

	_, rejects, _, _ = b.source.counts()
	require.Equal(t, 1, rejects, "the source was told of revision 2 once, in whatever order the reports came")
	require.Equal(t, []uint64{2}, b.source.rejected("cred"))
}

// Every call of the lease source says who is asking and carries the context of the plugin's call.
func TestEveryCallOfTheLeaseSourceSaysWhoIsAskingAndCarriesTheContextOfTheCall(t *testing.T) {
	b := bindOne(t)
	marker := "the context of the call"
	ctx := context.WithValue(t.Context(), markerKey{}, marker)

	lease, err := b.gen.Get(ctx, b.ref, nil)
	require.NoError(t, err)
	lease.Wipe()
	require.NoError(t, b.gen.Invalidate(ctx, b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
	_, stream, err := b.gen.Watch(ctx, b.ref, nil)
	require.NoError(t, err)
	require.NoError(t, stream.Close())

	who := Requester{Plugin: testPlugin, Connection: "conn", Slot: "api", Revision: 1, Bind: b.gen.ID()} // The first set that the connection was attached.
	require.Equal(t, []sourceCall{
		{method: "lease", who: who, marker: marker},
		{method: "current", who: who, marker: marker},
		{method: "reject", who: who, marker: marker},
		{method: "subscribe", who: who, marker: marker},
	}, b.source.asks())
}

// A source that has registered the subscription and finds, as it is about to answer, that the reader has given up.
type cancellingSource struct {
	*fakeSource
	cancel context.CancelFunc
}

func (s cancellingSource) Subscribe(
	ctx context.Context, who Requester, id CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	snapshot, release, err := s.fakeSource.Subscribe(ctx, who, id, notify)
	s.cancel()
	return snapshot, release, err
}

func TestAWatchWhoseContextEndsAfterTheSourceRegisteredItReleasesTheRegistration(t *testing.T) {
	source := newFakeSource()
	source.set("cred", 1, canaryHandle, canaryMaterial)
	ctx, cancel := context.WithCancel(t.Context())
	gen := NewGeneration(testPlugin, cancellingSource{fakeSource: source, cancel: cancel}, nil)
	set := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": "cred"})
	ref := set.Sources()[0].Ref

	first, stream, err := gen.Watch(ctx, ref, nil)

	require.Nil(t, stream)
	require.Zero(t, first, "nothing is handed out")
	require.Equal(t, codes.Canceled, status.Code(err))
	_, _, _, open := source.counts()
	require.Zero(t, open, "the subscription the source registered is ended before the call returns")
	require.Zero(t, source.registrations())
	gen.mu.Lock()
	require.Empty(t, gen.refs[set.bindings[0].digest].watches, "nothing is left registered with the reference")
	gen.mu.Unlock()
	requireUsable(t, gen, ref, "the reference is not the worse for it")
}
