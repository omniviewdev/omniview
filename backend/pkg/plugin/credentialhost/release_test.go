package credentialhost

import (
	"bytes"
	"context"
	"errors"
	"reflect"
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

// The lease that a Get returns stays the lease source's. The SDK reads it, copies what it sends and gives it back
// (credential.LeaseReleaser), however the reply ends, and a lease that the registry itself refuses never reaches the SDK, so
// the registry gives that one back. These tests are the SDK's side of that: sdkGet does what the SDK does with a Get.

// sdkGet is what the SDK does with a Get that returned a lease: it copies the material it sends, and then gives the lease
// back, once. It returns the copy, which the plugin is given, and the error of the Get.
func sdkGet(gen *Generation, ref []byte) ([]byte, error) {
	lease, err := gen.Get(context.Background(), ref, nil)
	if err != nil {
		return nil, err
	}
	sent := bytes.Clone(lease.Material["token"])
	gen.ReleaseLease(lease)
	return sent, nil
}

func TestTheLeaseASuccessfulGetReturnsIsWipedWhenTheSDKGivesItBackAndWhatItSentIsIntact(t *testing.T) {
	b := bindOne(t)

	sent, err := sdkGet(b.gen, b.ref)

	require.NoError(t, err)
	require.Equal(t, []byte(canaryMaterial), sent, "what the plugin was given is the SDK's own copy")
	given, most := b.source.givenBack()
	require.Equal(t, 1, given)
	require.Equal(t, 1, most)
	require.Equal(t, 1, b.source.givenBackIntact(), "and it was given back as the source made it")
	require.True(t, wiped(b.source.material(0)), "the source wiped its copy when it was given back")
}

// Each lease the source returned is given back once, on every path of the call that ends without the SDK: when the lease is
// refused by the registry's own re-check, whatever revoked the reference or made the lease unusable while the source worked.
func TestALeaseTheRegistryRefusesIsGivenBackToTheSourceByTheRegistryOnce(t *testing.T) {
	for name, refuse := range map[string]func(*testing.T, *bound){
		"its reference is replaced": func(t *testing.T, b *bound) {
			_, err := b.gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
			require.NoError(t, err)
		},
		"its connection is removed": func(_ *testing.T, b *bound) { b.gen.Remove("conn") },
		"its generation is closed":  func(_ *testing.T, b *bound) { b.gen.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			parked := newGate()
			b.source.leaseHook = parked.pass
			defer parked.open()
			answer := getInTheBackground(b.gen, b.ref)
			awaitSignal(t, parked.entered, "the handler is in the lease source")
			refuse(t, b)
			parked.open()

			result := await(t, answer, "the handler's answer")

			requireDenied(t, result.err, "the handler whose reference is gone")
			given, most := b.source.givenBack()
			require.Equal(t, 1, given, "the lease the source made was given back")
			require.Equal(t, 1, most)
			require.Equal(t, 1, b.source.givenBackIntact(), "as the source made it: the registry wipes nothing")
			require.True(t, wiped(b.source.material(0)), "and the source wiped it: the registry wipes nothing")
		})
	}
	t.Run("the lease carries a handle that is a reference", func(t *testing.T) {
		b := bindOne(t)
		lend(b, b.ref, false)

		lease, err := b.gen.Get(t.Context(), b.ref, nil)

		require.Equal(t, codes.Internal, status.Code(err))
		require.Nil(t, lease.Material)
		given, most := b.source.givenBack()
		require.Equal(t, 1, given)
		require.Equal(t, 1, most)
		require.Equal(t, 1, b.source.givenBackIntact(), "as the source made it: the registry wipes nothing")
		require.True(t, wiped(b.source.material(0)))
	})
}

// A call that returned no lease has nothing to give back: the source is not asked to release what it never returned, and
// what the source made for a call that failed is wiped by the source.
func TestACallThatReturnedNoLeaseGivesNothingBack(t *testing.T) {
	t.Run("the source failed", func(t *testing.T) {
		b := bindOne(t)
		b.source.leaseErr = errors.New(canarySource)

		_, err := sdkGet(b.gen, b.ref)

		require.Error(t, err)
		given, _ := b.source.givenBack()
		require.Zero(t, given, "no lease was returned")
		require.True(t, wiped(b.source.material(0)), "and the source wiped the one it had made")
	})
	t.Run("the source failed and the reference was revoked while it worked", func(t *testing.T) {
		b := bindOne(t)
		b.source.leaseErr = errors.New(canarySource)
		parked := newGate()
		b.source.leaseHook = parked.pass
		defer parked.open()
		answer := getInTheBackground(b.gen, b.ref)
		awaitSignal(t, parked.entered, "the handler is in the lease source")
		b.gen.Remove("conn")
		parked.open()

		result := await(t, answer, "the handler's answer")

		requireDenied(t, result.err, "a revoked reference is refused whatever the source did")
		given, _ := b.source.givenBack()
		require.Zero(t, given)
	})
	t.Run("the reference is not the generation's", func(t *testing.T) {
		b := bindOne(t)
		b.gen.Close()

		_, err := sdkGet(b.gen, b.ref)

		requireDenied(t, err, "a closed generation")
		_, err = sdkGet(b.gen, []byte("a reference nobody minted"))
		requireDenied(t, err, "an unknown reference")
		leases, _, _, _ := b.source.counts()
		require.Zero(t, leases, "the source was not asked")
		given, _ := b.source.givenBack()
		require.Zero(t, given)
	})
}

// A source is not to return a lease together with an error, but one that does is not leaked: nobody but the source can wipe
// what it made, and the Generation does not. The lease is given back to the source once, as a lease that came with no error
// is, and the call fails as any failed call does: with the class of the error and nothing of the lease.
func TestALeaseThatASourceReturnsTogetherWithAnErrorIsGivenBackOnce(t *testing.T) {
	for name, failure := range map[string]error{
		"an error that has no class": errors.New(canarySource),
		"an error that has a class":  ErrSignInRequired,
	} {
		t.Run(name, func(t *testing.T) {
			kept, plain := bindOne(t), bindOne(t)
			kept.source.leaseErr, kept.source.leaseKeeps = failure, true
			plain.source.leaseErr = failure

			_, err := sdkGet(kept.gen, kept.ref)
			_, plainErr := sdkGet(plain.gen, plain.ref)

			require.Error(t, err)
			require.Equal(t, status.Code(plainErr), status.Code(err), "the plugin is told what it is told of a failure with no lease")
			requireNoText(t, err, "the failure")
			given, most := kept.source.givenBack()
			require.Equal(t, 1, given, "the lease the source made was given back")
			require.Equal(t, 1, most)
			require.Equal(t, 1, kept.source.givenBackIntact(), "as the source made it: the registry wipes nothing")
			require.True(t, wiped(kept.source.material(0)), "and the source wiped it")
		})
	}
	t.Run("the reference was revoked while the source worked", func(t *testing.T) {
		b := bindOne(t)
		b.source.leaseErr, b.source.leaseKeeps = errors.New(canarySource), true
		parked := newGate()
		b.source.leaseHook = parked.pass
		defer parked.open()
		answer := getInTheBackground(b.gen, b.ref)
		awaitSignal(t, parked.entered, "the handler is in the lease source")
		b.gen.Remove("conn")
		parked.open()

		result := await(t, answer, "the handler's answer")

		requireDenied(t, result.err, "a revoked reference is refused whatever the source did")
		given, most := b.source.givenBack()
		require.Equal(t, 1, given, "the lease the source made was given back")
		require.Equal(t, 1, most)
		require.Equal(t, 1, b.source.givenBackIntact(), "as the source made it")
		require.True(t, wiped(b.source.material(0)), "and the source wiped it")
	})
}

// The registry gives a lease back with none of its own locks held, as it makes every call to the source: a source may wait
// for anything, and one that waits for something that needs the registry, a call from another goroutine of the host, must
// not be waiting for a registry that is itself waiting for the source. The source here makes that need plain: its Release
// calls a method of the Generation that takes the Generation's lock, from a goroutine of its own, and waits for it. The wait
// is bounded, and the bound is only the backstop that turns a registry that holds its lock into a failure with a message,
// where it would be a test that never ends: a registry that holds none is answered at once.
func TestALeaseIsGivenBackWithNoLockOfTheRegistryHeld(t *testing.T) {
	const backstop = 10 * time.Second
	for name, giveBack := range map[string]func(*testing.T, *bound){
		"by the SDK, which has finished with the lease the registry returned": func(t *testing.T, b *bound) {
			_, err := sdkGet(b.gen, b.ref)
			require.NoError(t, err)
		},
		"by the registry, which refused the lease": func(t *testing.T, b *bound) {
			parked := newGate()
			b.source.leaseHook = parked.pass
			defer parked.open()
			answer := getInTheBackground(b.gen, b.ref)
			awaitSignal(t, parked.entered, "the handler is in the lease source")
			b.gen.Remove("conn")
			parked.open()
			requireDenied(t, await(t, answer, "the handler's answer").err, "a revoked reference")
		},
		"by the registry, which refused the lease that a source returned with its error": func(t *testing.T, b *bound) {
			b.source.leaseErr, b.source.leaseKeeps = errors.New(canarySource), true
			_, err := sdkGet(b.gen, b.ref)
			require.Error(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bindOne(t)
			var held atomic.Bool
			b.source.releaseHook = func() {
				answered := make(chan struct{})
				go func() {
					defer close(answered)
					b.gen.Remove("a connection nobody has")
				}()
				select {
				case <-answered:
				case <-time.After(backstop):
					held.Store(true)
				}
			}

			giveBack(t, b)

			given, _ := b.source.givenBack()
			require.Equal(t, 1, given, "the lease was given back")
			require.False(t, held.Load(), "the registry held a lock of its own while the source was given the lease back")
		})
	}
}

// A lease that the SDK was handed before the generation was closed is given back to the source when the SDK has finished
// with it, after the close as before it: the generation does not hold the lease, and does not refuse to forward its release.
func TestTheReleaseOfALeaseReachesTheSourceAfterTheGenerationIsClosed(t *testing.T) {
	b := bindOne(t)
	lease, err := b.gen.Get(t.Context(), b.ref, nil)
	require.NoError(t, err)

	b.gen.Close()
	b.gen.ReleaseLease(lease)

	given, most := b.source.givenBack()
	require.Equal(t, 1, given)
	require.Equal(t, 1, most)
	require.True(t, wiped(b.source.material(0)))
}

// A generation that was given no lease source returned no lease, and so has none to give back.
func TestAGenerationWithNoLeaseSourceGivesNothingBack(t *testing.T) {
	gen := NewGeneration(testPlugin, nil, nil)

	require.NotPanics(t, func() { gen.ReleaseLease(credential.Lease{}) })
}

// The registry holds no copy of a lease once Get has returned it: nothing it keeps carries the bytes of the material or of
// the handle, though the lease is still in the caller's hands, whatever the call came to (a Get, a Watch, a rejection).
func TestTheRegistryHoldsNoCopyOfALeaseWhileTheCallerHoldsIt(t *testing.T) {
	b := bindOne(t)
	lease, err := b.gen.Get(t.Context(), b.ref, nil)
	require.NoError(t, err)
	defer b.gen.ReleaseLease(lease)
	_, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
	require.Equal(t, []byte(canaryMaterial), lease.Material["token"], "the caller still has the lease")

	b.gen.mu.Lock()
	defer b.gen.mu.Unlock()
	held := reachableBytes(b.gen)
	for _, secret := range [][]byte{[]byte(canaryMaterial), []byte(canaryHandle)} {
		for _, bytesHeld := range held {
			require.NotEqual(t, secret, bytesHeld, "the registry holds a copy of what a lease carries")
		}
	}
	require.NotEmpty(t, held, "the walk sees the registry's own state (the control of this check)")
}

// Every lease that the source returns is given back once, however the calls race the revocation of their references and the
// close of the generation: a lease is given back by the registry when it refuses it and by the SDK when it does not, never by
// both and never by neither, and what the plugin was given is intact.
func TestEveryLeaseIsGivenBackOnceWhileReferencesAreRevokedAndTheGenerationIsClosed(t *testing.T) {
	const readers, cycles = 8, 100
	b := bindOne(t)
	var current atomic.Pointer[[]byte]
	current.Store(&b.ref)
	var corrupt, delivered atomic.Int64
	stop := make(chan struct{})
	wg := startReaders(b, readers, &current, stop, &delivered, &corrupt)
	// The readers are stopped and joined however the test ends, so that none of them polls on after a failed assertion.
	stopReaders := sync.OnceFunc(func() {
		close(stop)
		wg.Wait()
	})
	t.Cleanup(stopReaders)
	// The time given is only the backstop that fails the test: what it waits for is a reader that was served.
	servedBeyond := func(seen int64) {
		for deadline := time.Now().Add(30 * time.Second); delivered.Load() <= seen; runtime.Gosched() {
			if time.Now().After(deadline) {
				stopReaders()
				require.FailNow(t, "no reader was served")
			}
		}
	}
	servedBeyond(0)
	for range cycles {
		set, err := b.gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
		require.NoError(t, err)
		require.NoError(t, b.gen.Commit(set))
		ref := set.Sources()[0].Ref
		current.Store(&ref)
		servedBeyond(delivered.Load())
		b.gen.Remove("conn")
	}
	b.gen.Close()
	stopReaders()

	leases, _, _, _ := b.source.counts()
	given, most := b.source.givenBack()
	require.Equal(t, leases, given, "every lease the source made was given back")
	require.LessOrEqual(t, most, 1, "and none of them twice")
	require.Equal(t, given, b.source.givenBackIntact(), "each as the source made it: the registry wipes nothing")
	require.Zero(t, corrupt.Load(), "the plugin was given what the source made, whatever was wiped after")
	b.source.mu.Lock()
	defer b.source.mu.Unlock()
	for n, material := range b.source.handed {
		require.True(t, wiped(material), "the lease made %dth was wiped", n)
	}
}

// startReaders starts n goroutines that read, as the SDK does, the credential that the reference in current is bound to, until
// stop is closed. Each counts the replies it was given and those that are not what the source made.
func startReaders(
	b *bound, n int, current *atomic.Pointer[[]byte], stop <-chan struct{}, delivered, corrupt *atomic.Int64,
) *sync.WaitGroup {
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				sent, err := sdkGet(b.gen, *current.Load())
				if err != nil {
					continue
				}
				delivered.Add(1)
				if !bytes.Equal(sent, []byte(canaryMaterial)) {
					corrupt.Add(1)
				}
			}
		}()
	}
	return &wg
}

// visit is a pointer that reachableBytes has been through, by what it points to and what that is.
type visit struct {
	at  uintptr
	typ reflect.Type
}

// byteWalk is the walk of reachableBytes: the content it has found, the pointers and slices it has been through, and the types
// of what it does not go into.
type byteWalk struct {
	found       [][]byte
	seen        map[visit]bool
	contextType reflect.Type
	sourceType  reflect.Type
}

// first reports whether the pointer or slice is reached for the first time, and notes it.
func (w *byteWalk) first(v reflect.Value) bool {
	key := visit{v.Pointer(), v.Type()}
	if w.seen[key] {
		return false
	}
	w.seen[key] = true
	return true
}

func (w *byteWalk) walk(v reflect.Value) {
	kind := v.Kind()
	switch {
	case kind == reflect.Pointer && !v.IsNil() && w.first(v):
		w.walk(v.Elem())
	case kind == reflect.Interface && !v.IsNil() && v.Type() != w.contextType && !v.Elem().Type().Implements(w.sourceType):
		w.walk(v.Elem())
	case kind == reflect.Struct:
		for i := range v.NumField() {
			w.walk(v.Field(i))
		}
	case kind == reflect.Slice && !v.IsNil():
		w.walkSlice(v)
	case kind == reflect.Array:
		w.walkElements(v)
	case kind == reflect.Map && !v.IsNil():
		for iter := v.MapRange(); iter.Next(); {
			w.walk(iter.Key())
			w.walk(iter.Value())
		}
	}
}

func (w *byteWalk) walkSlice(v reflect.Value) {
	if v.Type().Elem().Kind() == reflect.Uint8 {
		w.found = append(w.found, bytes.Clone(v.Bytes()))
		return
	}
	if w.first(v) {
		w.walkElements(v)
	}
}

func (w *byteWalk) walkElements(v reflect.Value) {
	if v.Type().Elem().Kind() == reflect.Uint8 {
		content := make([]byte, v.Len())
		for i := range content {
			content[i] = byte(v.Index(i).Uint())
		}
		w.found = append(w.found, content)
		return
	}
	for i := range v.Len() {
		w.walk(v.Index(i))
	}
}

// reachableBytes is the content of every byte slice and byte array that can be reached from root through pointers,
// interfaces, structs, slices, arrays and maps, unexported fields included. It does not go into the lease source or a
// context, which are not the registry's own.
func reachableBytes(root any) [][]byte {
	w := &byteWalk{
		found: nil, seen: make(map[visit]bool),
		contextType: reflect.TypeFor[context.Context](), sourceType: reflect.TypeFor[LeaseSource](),
	}
	w.walk(reflect.ValueOf(root))
	return w.found
}
