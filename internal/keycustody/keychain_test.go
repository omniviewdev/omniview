package keycustody

import (
	"bytes"
	"context"
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func productionDescriptor(stateRoot, channel string) devcontract.InstanceDescriptor {
	return devcontract.InstanceDescriptor{InstanceID: channel, Kind: "production", Channel: channel, StateRoot: stateRoot}
}

func newProductionMarker(t *testing.T, channel string) ProductionMarker {
	t.Helper()
	marker, err := ProductionFrom(productionDescriptor(t.TempDir(), channel))
	require.NoError(t, err)
	return marker
}

// newTestKeychain is the keychain custody of a production instance over a keychain in memory.
func newTestKeychain(t *testing.T) (*keychain, *fakeKeychain) {
	t.Helper()
	fake := newFakeKeychain()
	custody, err := newKeychain(fake, newProductionMarker(t, "stable"), newGate())
	require.NoError(t, err)
	return custody, fake
}

func TestTheKeychainCustodyIsOfTheKindMacOSKeychain(t *testing.T) {
	custody, _ := newTestKeychain(t)

	assert.Equal(t, KindMacOSKeychain, custody.Kind())
	assert.Equal(t, KindMacOSKeychain, Kind("macos-keychain"), "every store file that it keys says so: the word never changes")
}

func TestProductionFromAcceptsOnlyAProductionInstance(t *testing.T) {
	root := t.TempDir()
	for _, channel := range []string{"stable", "nightly", "feature-abc"} {
		marker, err := ProductionFrom(productionDescriptor(root, channel))
		require.NoError(t, err, channel)
		assert.NotEqual(t, ProductionMarker{}, marker)
	}

	valid := productionDescriptor(root, "stable")
	with := func(change func(*devcontract.InstanceDescriptor)) devcontract.InstanceDescriptor {
		descriptor := valid
		change(&descriptor)
		return descriptor
	}
	for name, descriptor := range map[string]devcontract.InstanceDescriptor{
		"a development instance": with(func(d *devcontract.InstanceDescriptor) {
			d.Kind, d.Channel, d.WorkspaceID = "development", "local", "9d799eef-e491-493f-942a-54ac906ca34e"
		}),
		"a production kind on the local channel": with(func(d *devcontract.InstanceDescriptor) { d.Channel = "local" }),
		"a kind in other letters":                with(func(d *devcontract.InstanceDescriptor) { d.Kind = "Production" }),
		"a kind with a space":                    with(func(d *devcontract.InstanceDescriptor) { d.Kind = "production " }),
		"no kind":                                with(func(d *devcontract.InstanceDescriptor) { d.Kind = "" }),
		"a channel that is not a release one":    with(func(d *devcontract.InstanceDescriptor) { d.Channel = "beta" }),
		"a channel in other letters":             with(func(d *devcontract.InstanceDescriptor) { d.Channel = "Stable" }),
		"a feature channel without a name":       with(func(d *devcontract.InstanceDescriptor) { d.Channel = "feature-" }),
		"no channel":                             with(func(d *devcontract.InstanceDescriptor) { d.Channel = "" }),
		"a workspace":                            with(func(d *devcontract.InstanceDescriptor) { d.WorkspaceID = "9d799eef-e491-493f-942a-54ac906ca34e" }),
		"a relative state root":                  with(func(d *devcontract.InstanceDescriptor) { d.StateRoot = "state" }),
		"no state root":                          with(func(d *devcontract.InstanceDescriptor) { d.StateRoot = "" }),
		"the zero descriptor":                    {},
	} {
		t.Run(name, func(t *testing.T) {
			marker, err := ProductionFrom(descriptor)

			require.ErrorIs(t, err, ErrNotProduction)
			assert.Equal(t, ProductionMarker{}, marker)
		})
	}
}

func TestTheKeychainCustodyAndTheDevelopmentCustodyRefuseEachOthersInstances(t *testing.T) {
	root := t.TempDir()

	_, err := DevelopmentFrom(productionDescriptor(root, "stable"))
	require.ErrorIs(t, err, ErrNotDevelopment, "a production instance has no marker of the development custody")
	_, err = ProductionFrom(developmentDescriptor(root))
	require.ErrorIs(t, err, ErrNotProduction, "a development instance has no marker of a keystore")

	custody, err := newKeychain(newFakeKeychain(), ProductionMarker{}, newGate())
	require.ErrorIs(t, err, ErrNotProduction, "and the zero marker makes no custody")
	assert.Nil(t, custody)
}

// A name is a promise to every key that was made under it: a key is found again by the same name, and nothing else is a
// reason to change it. The service is the scheme and its version, and the channel: no path is in it.
func TestTheNameOfAnItemIsFixedVersionedAndMadeOfTheChannelAlone(t *testing.T) {
	marker := ProductionMarker{channel: "stable"}

	assert.Equal(t, "dev.omniview.credential-key.v1.stable", marker.service(),
		"the name that every key of this channel is under: changing it loses them, so it changes with a new version")
	assert.Equal(t, "Omniview credential key (stable)", marker.label())
	assert.Equal(t, marker.service(), ProductionMarker{channel: "stable"}.service(), "the same channel has the same name each time")

	for name, other := range map[string]ProductionMarker{
		"another channel":   {channel: "nightly"},
		"a feature channel": {channel: "feature-abc"},
	} {
		assert.NotEqual(t, marker.service(), other.service(), name)
	}
	assert.NotContains(t, marker.service(), "/", "a path names the user: none is in the name")
}

func TestTheItemOfAScopeIsTheInstancesServiceAndTheKeyIDAsTheAccount(t *testing.T) {
	custody, fake := newTestKeychain(t)
	scope := NewKeyID()

	key, err := custody.Create(context.Background(), scope)
	require.NoError(t, err)
	defer key.Destroy()

	item := keychainItem{service: custody.service, account: string(scope), label: custody.label}
	stored, there := fake.stored(item)
	require.True(t, there, "the item is where the instance's name says")
	assert.True(t, bytes.Equal(stored, copyOf(t, key)), "and holds the key and nothing else")
	assert.Len(t, stored, KeySize)
	assert.Equal(t, "Omniview credential key (stable)", fake.labels[nameOf(item)])
	assert.Equal(t, 1, fake.Items())
}

// classified is what the custody makes of a status, for each operation.
type classified struct {
	open, create, remove error
}

func custodyAnswers(status int32) classified {
	return classified{open: classify(operationOpen, status), create: classify(operationCreate, status), remove: classify(operationDelete, status)}
}

func TestEveryStatusOfTheKeychainBecomesOneOfTheCustodysErrors(t *testing.T) {
	// The statuses that a person's say can change: the keychain is locked, the item's access list does not admit the program, no
	// prompt may be shown or there is no one to show it to, or the person declined. The keychain is there and so is the key.
	person := classified{open: ErrLocked, create: ErrLocked, remove: ErrLocked}
	// The statuses that say nothing about the key: the keychain could not be asked, or answered what this does not tell apart.
	unknown := classified{open: ErrUnavailable, create: ErrUnavailable, remove: ErrUnavailable}
	cases := map[string]struct {
		status int32
		want   classified
	}{
		"errSecSuccess":               {0, classified{open: nil, create: nil, remove: nil}},
		"errSecItemNotFound":          {-25300, classified{open: ErrNoKey, create: ErrUnavailable, remove: nil}},
		"errSecDuplicateItem":         {-25299, classified{open: ErrUnavailable, create: ErrKeyExists, remove: ErrUnavailable}},
		"errSecAuthFailed":            {-25293, person},
		"errSecInteractionNotAllowed": {-25308, person},
		"errSecInteractionRequired":   {-25315, person},
		"errSecUserCanceled":          {-128, person},
		"errSecInDarkWake":            {-25320, person},
		"errSecInvalidOwnerEdit":      {-25244, person},
		"errSecNotAvailable":          {-25291, unknown},
		"errSecNoSuchKeychain":        {-25294, unknown},
		"errSecInvalidKeychain":       {-25295, unknown},
		"errSecNoDefaultKeychain":     {-25307, unknown},
		"errSecMissingEntitlement":    {-34018, unknown},
		"errSecRestrictedAPI":         {-34020, unknown},
		"errSecDecode":                {-26275, unknown},
		"errSecParam":                 {-50, unknown},
		"errSecAllocate":              {-108, unknown},
		"errSecIO":                    {-36, unknown},
		"errSecDiskFull":              {-34, unknown},
		"errSecReadOnly":              {-25292, unknown},
		"errSecWrPerm":                {-61, unknown},
		"errSecNoAccessForItem":       {-25243, unknown},
		"errSecDataNotAvailable":      {-25316, unknown},
		"errSecUnimplemented":         {-4, unknown},
		"errSecInternalComponent":     {-2070, unknown},
		"errSecServiceNotAvailable":   {-67585, unknown},
		"errSecInternalError":         {-67671, unknown},
		"a status the SDK has no name for": {
			424242, unknown,
		},
		"the lowest status":  {math.MinInt32, unknown},
		"the highest status": {math.MaxInt32, unknown},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := custodyAnswers(c.status)

			assert.Equal(t, c.want.open, got.open, "Open")
			assert.Equal(t, c.want.create, got.create, "Create")
			assert.Equal(t, c.want.remove, got.remove, "Delete")
		})
	}
}

// answerFault says what is wrong with the custody's answer to a status of an operation, or "" when nothing is: the custody says that
// a key is gone, or that it is there, only for the one status that says so, and an answer is one of its own.
func answerFault(operation keychainOperation, status int32, answer error) string {
	switch {
	case answer == nil:
		if status != errSecSuccess && (operation != operationDelete || status != errSecItemNotFound) {
			return "is no error"
		}
	case errors.Is(answer, ErrNoKey):
		if operation != operationOpen || status != errSecItemNotFound {
			return "says that the key is gone"
		}
	case errors.Is(answer, ErrKeyExists):
		if operation != operationCreate || status != errSecDuplicateItem {
			return "says that the key is there"
		}
	case errors.Is(answer, ErrLocked), errors.Is(answer, ErrUnavailable):
	default:
		return "is none of the custody's answers to a keychain"
	}
	return ""
}

// A wrong "the key is gone" is the one verdict that costs a user their credentials: the store takes it for a key that is lost and
// a person for a reset. Nothing but the keychain's own "not found" for the item of an Open may say it.
func TestOnlyAnItemThatIsNotThereMakesTheCustodySayThatAKeyIsGone(t *testing.T) {
	for status := int32(-70000); status <= 5000; status++ {
		for operation, answer := range map[keychainOperation]error{
			operationOpen:   classify(operationOpen, status),
			operationCreate: classify(operationCreate, status),
			operationDelete: classify(operationDelete, status),
		} {
			if fault := answerFault(operation, status, answer); fault != "" {
				t.Fatalf("status %d of operation %d %s: %v", status, operation, fault, answer)
			}
		}
	}
}

func TestOpenReturnsTheKeyThatCreateMadeAndWipesWhatItReadIt(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := context.Background()
	scope := NewKeyID()
	created, err := custody.Create(ctx, scope)
	require.NoError(t, err)
	defer created.Destroy()

	opened, err := custody.Open(ctx, scope)

	require.NoError(t, err)
	defer opened.Destroy()
	assert.True(t, bytes.Equal(copyOf(t, created), copyOf(t, opened)), "Open returns the key that was made")
	assert.False(t, allZero(copyOf(t, opened)))
	calls := fake.recorded()
	require.Len(t, calls, 2)
	assert.True(t, allZero(calls[0].held), "the secret that was added is wiped once the key has its own copy")
	assert.True(t, allZero(calls[1].held), "so is the buffer that the keychain filled")
}

func TestKeysOfDifferentScopesAreDifferentItems(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := context.Background()

	a, err := custody.Create(ctx, NewKeyID())
	require.NoError(t, err)
	b, err := custody.Create(ctx, NewKeyID())
	require.NoError(t, err)

	assert.False(t, bytes.Equal(copyOf(t, a), copyOf(t, b)))
	assert.Equal(t, 2, fake.Items())
}

func TestOpenOfAScopeWithNoItemIsErrNoKeyAndNothingIsMade(t *testing.T) {
	custody, fake := newTestKeychain(t)

	key, err := custody.Open(context.Background(), NewKeyID())

	require.ErrorIs(t, err, ErrNoKey)
	require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed)
	assert.Equal(t, []string{callRead}, fake.operations(), "it only looked")
	assert.Zero(t, fake.Items())
}

func TestOpenRefusesAnItemThatIsNotAKeyAndNeverReplacesIt(t *testing.T) {
	ctx := context.Background()
	for name, data := range map[string][]byte{
		"an empty item":       {},
		"one byte":            {0xA5},
		"a byte short":        bytes.Repeat([]byte{0xA5}, KeySize-1),
		"a byte long":         bytes.Repeat([]byte{0xA5}, KeySize+1),
		"a great deal longer": bytes.Repeat([]byte{0xA5}, 4096),
		"all zeros":           make([]byte, KeySize),
	} {
		t.Run(name, func(t *testing.T) {
			custody, fake := newTestKeychain(t)
			scope := NewKeyID()
			item := custody.item(scope)
			fake.plant(item, data)

			key, err := custody.Open(ctx, scope)

			require.ErrorIs(t, err, ErrDamaged)
			require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed)
			_, err = custody.Create(ctx, scope)
			require.ErrorIs(t, err, ErrKeyExists, "what is there is not replaced")
			stored, _ := fake.stored(item)
			assert.True(t, bytes.Equal(data, stored), "and is as it was")
			assert.NotContains(t, fake.operations(), callRemove)
		})
	}
}

func TestTheKeychainCustodyNeverOverwritesAKey(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := context.Background()
	scope := NewKeyID()
	first, err := custody.Create(ctx, scope)
	require.NoError(t, err)
	before, _ := fake.stored(custody.item(scope))

	second, err := custody.Create(ctx, scope)

	require.ErrorIs(t, err, ErrKeyExists)
	require.ErrorIs(t, second.With(func([]byte) error { return nil }), ErrDestroyed, "no key comes back")
	after, _ := fake.stored(custody.item(scope))
	assert.True(t, bytes.Equal(before, after), "the item is as it was")
	assert.True(t, bytes.Equal(before, copyOf(t, first)))
	assert.Equal(t, []string{callAdd, callAdd}, fake.operations(), "an add, twice: never a delete, an update or a read first")
	calls := fake.recorded()
	assert.True(t, allZero(calls[1].held), "the key that the second call made is wiped, and is in no one's hands")
}

func TestConcurrentCreatesOfOneScopeInTheKeychainMakeOneKey(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := context.Background()
	scope := NewKeyID()
	const callers = 12
	results := make([]error, callers)
	keys := make([]Key, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keys[i], results[i] = custody.Create(ctx, scope)
		}()
	}
	wg.Wait()

	winners := 0
	var winner Key
	for i, err := range results {
		if err == nil {
			winners++
			winner = keys[i]
			continue
		}
		require.ErrorIs(t, err, ErrKeyExists)
	}
	require.Equal(t, 1, winners, "exactly one Create wins")
	opened, err := custody.Open(ctx, scope)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(copyOf(t, winner), copyOf(t, opened)), "the key in the keychain is the winner's")
	assert.Equal(t, 1, fake.peak, "and the calls went into the keychain one at a time")
}

func TestDeleteInTheKeychainForgetsTheKeyAndIsIdempotent(t *testing.T) {
	custody, _ := newTestKeychain(t)
	ctx := context.Background()
	scope := NewKeyID()

	require.NoError(t, custody.Delete(ctx, scope), "a scope with no key")
	first, err := custody.Create(ctx, scope)
	require.NoError(t, err)
	require.NoError(t, custody.Delete(ctx, scope))
	require.NoError(t, custody.Delete(ctx, scope), "again")
	_, err = custody.Open(ctx, scope)
	require.ErrorIs(t, err, ErrNoKey)

	second, err := custody.Create(ctx, scope)
	require.NoError(t, err, "the scope is free again")
	assert.False(t, bytes.Equal(copyOf(t, first), copyOf(t, second)), "and gets a new key")
}

func TestAKeychainThatIsLockedOrDeniesIsLockedAndChangesNothing(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := WithoutPrompts(context.Background())
	scope := NewKeyID()
	made, err := custody.Create(ctx, scope)
	require.NoError(t, err)
	want := copyOf(t, made)
	fake.Lock()

	_, err = custody.Open(ctx, scope)
	require.ErrorIs(t, err, ErrLocked, "it is not a key that is gone")
	_, err = custody.Create(ctx, NewKeyID())
	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, custody.Delete(ctx, scope), ErrLocked)
	assert.Equal(t, 1, fake.Items(), "nothing was made and nothing was deleted")

	fake.Unlock()
	opened, err := custody.Open(ctx, scope)
	require.NoError(t, err, "when the keychain is unlocked the key is there, as it was")
	assert.True(t, bytes.Equal(want, copyOf(t, opened)))
}

func TestWhatTheKeychainAnswersThatIsNotKnownIsUnavailableAndNeverAKeyThatIsGone(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := context.Background()
	scope := NewKeyID()
	made, err := custody.Create(ctx, scope)
	require.NoError(t, err)
	defer made.Destroy()
	for _, status := range []int32{-25291, -34018, -26275, 12345} {
		fake.Answer(callRead, status)
		fake.Answer(callAdd, status)
		fake.Answer(callRemove, status)

		_, err = custody.Open(ctx, scope)
		require.ErrorIs(t, err, ErrUnavailable, "Open, status %d", status)
		require.NotErrorIs(t, err, ErrNoKey)
		_, err = custody.Create(ctx, NewKeyID())
		require.ErrorIs(t, err, ErrUnavailable, "Create, status %d", status)
		require.ErrorIs(t, custody.Delete(ctx, scope), ErrUnavailable, "Delete, status %d", status)
	}
	fake.Stop()
	_, err = custody.Open(ctx, scope)
	require.NoError(t, err, "nothing was lost: the key is there when the keychain answers")
}

func TestACustodysErrorsAreTheFixedOnesAndNameNeitherTheScopeNorTheService(t *testing.T) {
	custody, fake := newTestKeychain(t)
	ctx := context.Background()
	scope := NewKeyID()
	fake.Answer(callRead, errSecAuthFailed)
	fake.Answer(callAdd, -34018)

	_, openErr := custody.Open(ctx, scope)
	_, createErr := custody.Create(ctx, scope)

	for _, err := range []error{openErr, createErr} {
		require.Error(t, err)
		assert.NotContains(t, err.Error(), string(scope))
		assert.NotContains(t, err.Error(), custody.service)
		assert.Contains(t, []error{ErrLocked, ErrUnavailable}, err, "an error of the package, as it is, and not one that wraps another")
	}
}

func TestMethodsRefuseAnInvalidScopeAndADoneContextBeforeTheyTouchTheKeychain(t *testing.T) {
	custody, fake := newTestKeychain(t)
	valid := NewKeyID()
	done, cancel := context.WithCancel(context.Background())
	cancel()

	for _, scope := range []KeyID{"", "short", "../../etc/passwd", KeyID(bytes.Repeat([]byte("Z"), KeyIDLength))} {
		_, err := custody.Open(context.Background(), scope)
		require.ErrorIs(t, err, ErrInvalidKeyID)
		_, err = custody.Create(context.Background(), scope)
		require.ErrorIs(t, err, ErrInvalidKeyID)
		require.ErrorIs(t, custody.Delete(context.Background(), scope), ErrInvalidKeyID)
	}
	_, err := custody.Open(done, valid)
	require.ErrorIs(t, err, context.Canceled)
	_, err = custody.Create(done, valid)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, custody.Delete(done, valid), context.Canceled)
	assert.Empty(t, fake.operations(), "none of them reached the keychain")
}

func TestTheKeychainIsAskedNotToPromptOnlyUnderAContextThatSaysSo(t *testing.T) {
	assert.True(t, PromptsAllowed(context.Background()))
	quiet := WithoutPrompts(context.Background())
	assert.False(t, PromptsAllowed(quiet))
	derived, cancel := context.WithCancel(quiet)
	defer cancel()
	assert.False(t, PromptsAllowed(derived), "a context that derives from one that says so says so")
	type unrelatedKey struct{}
	assert.True(t, PromptsAllowed(context.WithValue(context.Background(), unrelatedKey{}, 1)))

	custody, fake := newTestKeychain(t)
	scope := NewKeyID()
	for _, ctx := range []context.Context{context.Background(), quiet, derived, context.Background()} {
		key, err := custody.Create(ctx, NewKeyID())
		require.NoError(t, err)
		key.Destroy()
		_, err = custody.Open(ctx, scope)
		require.ErrorIs(t, err, ErrNoKey)
		require.NoError(t, custody.Delete(ctx, scope))
	}

	want := []bool{true, false, false, true}
	assert.Equal(t, want, fake.Interactive(callAdd))
	assert.Equal(t, want, fake.Interactive(callRead))
	assert.Equal(t, want, fake.Interactive(callRemove))
}

// What the user sees at the start and after it: the start looks without prompts and finds the keychain locked; a person's own
// attempt may prompt, and when the person unlocks the keychain it gets the key.
func TestALockedKeychainIsLockedAtTheStartAndIsUnlockedByAPersonsOwnAttempt(t *testing.T) {
	custody, fake := newTestKeychain(t)
	scope := NewKeyID()
	made, err := custody.Create(context.Background(), scope)
	require.NoError(t, err)
	want := copyOf(t, made)
	fake.Lock()

	_, err = custody.Open(WithoutPrompts(context.Background()), scope)
	require.ErrorIs(t, err, ErrLocked, "the start does not wait for a person")
	_, err = custody.Open(context.Background(), scope)
	require.ErrorIs(t, err, ErrLocked, "a person who declines the prompt leaves it locked")
	fake.UnlockWhenAsked()
	opened, err := custody.Open(context.Background(), scope)

	require.NoError(t, err, "a person who unlocks it gets the key")
	assert.True(t, bytes.Equal(want, copyOf(t, opened)))
	assert.Equal(t, []bool{false, true, true}, fake.Interactive(callRead))
}

// A call into the keychain cannot be stopped, and the context is the caller's way out of it: the caller gets the context's error as
// soon as the context ends, and what the call comes back with is wiped when it does.
func TestACallThatTheContextDidNotWaitForRunsOutAndIsWiped(t *testing.T) {
	custody, fake := newTestKeychain(t)
	scope := NewKeyID()
	made, err := custody.Create(context.Background(), scope)
	require.NoError(t, err)
	made.Destroy()
	release, entered := fake.HoldCalls()
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, openErr := custody.Open(ctx, scope)
		result <- openErr
	}()
	<-entered // The call is in the keychain, which does not answer.

	cancel()

	require.ErrorIs(t, <-result, context.Canceled, "the caller is not held by the keychain")
	release()
	// A call that gets into the keychain finds the earlier one run out, and its outcome wiped.
	_, err = custody.Open(context.Background(), scope)
	require.NoError(t, err)
	abandoned := fake.recorded()[1]
	assert.Equal(t, callRead, abandoned.operation)
	assert.True(t, allZero(abandoned.held), "the key that the abandoned call read is wiped, though no one received it")
}

// A key that is made while the caller is no longer waiting is not lost: it is in the keychain, and the store, which named it
// before it asked, finds it at its next first write.
func TestAKeyWhoseCreationTheContextDidNotWaitForIsMadeAllTheSame(t *testing.T) {
	custody, fake := newTestKeychain(t)
	scope := NewKeyID()
	release, entered := fake.HoldCalls()
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, createErr := custody.Create(ctx, scope)
		result <- createErr
	}()
	<-entered
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	release()

	opened, err := custody.Open(context.Background(), scope)

	require.NoError(t, err, "the key was made, and can be used")
	defer opened.Destroy()
	assert.False(t, allZero(copyOf(t, opened)))
	assert.True(t, allZero(fake.recorded()[0].held), "and the copy that the abandoned call held is wiped")
}

// A call that waits behind one that the keychain has not answered waits outside, for as long as its own context lets it, and
// never makes a second call into the keychain: an unanswered prompt is not joined by another for the same person.
func TestACallWaitsOutsideTheKeychainBehindOneThatIsNotAnswered(t *testing.T) {
	custody, fake := newTestKeychain(t)
	release, entered := fake.HoldCalls()
	defer release()
	first := make(chan error, 1)
	go func() {
		_, err := custody.Open(context.Background(), NewKeyID())
		first <- err
	}()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan error, 1)
	go func() {
		_, err := custody.Open(ctx, NewKeyID())
		second <- err
	}()
	cancel()

	require.ErrorIs(t, <-second, context.Canceled)
	assert.Equal(t, 1, fake.Calls(callRead), "it never reached the keychain")
	release()
	require.ErrorIs(t, <-first, ErrNoKey, "and the call that was in the keychain is answered as it would have been")
}

// With a free gate and a context that has ended, both cases of the gate's select are ready, and select takes either at random. A
// gate that does not look at the context again lets in about half of such calls, and each of them goes on to make its call into the
// keychain after its caller has already been given the context's error.
func TestAContextThatHasEndedIsNeverLetIntoTheGate(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	shared := newGate()

	for attempt := range 200 {
		if err := shared.enter(ended); !errors.Is(err, context.Canceled) {
			t.Fatalf("attempt %d: a context that had ended was let in: %v", attempt, err)
		}
		if len(shared.turn) != 0 {
			t.Fatalf("attempt %d: the gate that refused it is not free", attempt)
		}
	}
	require.NoError(t, shared.enter(context.Background()), "and the gate is free for a call that may be made")
	shared.leave()
}
