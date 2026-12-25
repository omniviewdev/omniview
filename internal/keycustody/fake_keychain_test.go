package keycustody

import (
	"bytes"
	"context"
	"runtime"
	"sync"
)

// fakeKeychain is a keychain in memory that answers as the operating system's does where the custody can tell: an add of an
// item that is there is errSecDuplicateItem, a read or a delete of one that is not is errSecItemNotFound, a keychain that is
// locked is errSecAuthFailed to a call that may not prompt, and a prompt that a person answers is the answer. It records every
// call, with the buffer or secret that the custody gave it, so that a test can see that the custody wiped it.
//
// Its methods with capital letters are for the tests of other packages that use it through the exports of export_test.go.
type fakeKeychain struct {
	mu sync.Mutex
	// items are the secrets by service and account.
	items map[string][]byte
	// labels are the labels that the items were made with.
	labels map[string]string
	// locked says that the keychain is locked: a call that may prompt gets the answer of prompt, and any other errSecAuthFailed.
	locked bool
	// unlocks says that a person who is asked unlocks the keychain, where otherwise the person cancels.
	unlocks bool
	// answers replace what an operation does by a status, for as long as they are set.
	answers map[string]int32
	calls   []fakeCall
	active  int
	peak    int
	// hold, when it is set, is what every call waits to be closed by; entered is told, before a call waits, that it has begun.
	hold    chan struct{}
	entered chan struct{}
}

// fakeCall is one call that the custody made into the keychain.
type fakeCall struct {
	operation   string
	item        keychainItem
	interactive bool
	// held is the buffer or secret that the custody gave the call.
	held []byte
}

const (
	callAdd    = "add"
	callRead   = "read"
	callRemove = "remove"
)

func newFakeKeychain() *fakeKeychain {
	return &fakeKeychain{
		mu: sync.Mutex{}, items: map[string][]byte{}, labels: map[string]string{}, locked: false, unlocks: false,
		answers: map[string]int32{}, calls: nil, active: 0, peak: 0, hold: nil, entered: nil,
	}
}

var _ keychainAPI = (*fakeKeychain)(nil)

func nameOf(item keychainItem) string { return item.service + "\x00" + item.account }

// begin records the call and waits where the test holds calls.
func (f *fakeKeychain) begin(operation string, item keychainItem, interactive bool, held []byte) {
	f.mu.Lock()
	f.calls = append(f.calls, fakeCall{operation: operation, item: item, interactive: interactive, held: held})
	f.active++
	f.peak = max(f.peak, f.active)
	hold, entered := f.hold, f.entered
	f.mu.Unlock()
	runtime.Gosched() // Lets a call that the custody wrongly let in at the same time show itself.
	if entered != nil {
		entered <- struct{}{}
	}
	if hold != nil {
		<-hold
	}
}

func (f *fakeKeychain) finish() {
	f.mu.Lock()
	f.active--
	f.mu.Unlock()
}

// lockRefusal is the status that a locked keychain gives to a call, with f.mu held, and whether it does: a call that may not
// prompt gets errSecAuthFailed, and one that may gets the answer of the person.
func (f *fakeKeychain) lockRefusal(interactive bool) (int32, bool) {
	if !f.locked {
		return 0, false
	}
	if !interactive {
		return errSecAuthFailed, true
	}
	if f.unlocks {
		f.locked = false
		return 0, false
	}
	return errSecUserCanceled, true
}

func (f *fakeKeychain) add(_ context.Context, item keychainItem, secret []byte, interactive bool) int32 {
	f.begin(callAdd, item, interactive, secret)
	defer f.finish()
	f.mu.Lock()
	defer f.mu.Unlock()
	if status, set := f.answers[callAdd]; set {
		return status
	}
	if status, refused := f.lockRefusal(interactive); refused {
		return status
	}
	if _, there := f.items[nameOf(item)]; there {
		return errSecDuplicateItem
	}
	f.items[nameOf(item)] = bytes.Clone(secret)
	f.labels[nameOf(item)] = item.label
	return errSecSuccess
}

func (f *fakeKeychain) read(_ context.Context, item keychainItem, buffer []byte, interactive bool) (int, int32) {
	f.begin(callRead, item, interactive, buffer)
	defer f.finish()
	f.mu.Lock()
	defer f.mu.Unlock()
	if status, set := f.answers[callRead]; set {
		return 0, status
	}
	secret, there := f.items[nameOf(item)]
	if !there {
		return 0, errSecItemNotFound
	}
	if status, refused := f.lockRefusal(interactive); refused {
		return 0, status
	}
	copy(buffer, secret)
	return len(secret), errSecSuccess
}

func (f *fakeKeychain) remove(_ context.Context, item keychainItem, interactive bool) int32 {
	f.begin(callRemove, item, interactive, nil)
	defer f.finish()
	f.mu.Lock()
	defer f.mu.Unlock()
	if status, set := f.answers[callRemove]; set {
		return status
	}
	if _, there := f.items[nameOf(item)]; !there {
		return errSecItemNotFound
	}
	if status, refused := f.lockRefusal(interactive); refused {
		return status
	}
	delete(f.items, nameOf(item))
	delete(f.labels, nameOf(item))
	return errSecSuccess
}

// plant puts an item into the keychain as it is, whatever the data: what another program, or damage, can leave.
func (f *fakeKeychain) plant(item keychainItem, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[nameOf(item)] = bytes.Clone(data)
}

// stored returns the secret of the item and whether it is there.
func (f *fakeKeychain) stored(item keychainItem) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	secret, there := f.items[nameOf(item)]
	return bytes.Clone(secret), there
}

func (f *fakeKeychain) recorded() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCall(nil), f.calls...)
}

// operations lists the operations that were called, in order.
func (f *fakeKeychain) operations() []string {
	var names []string
	for _, call := range f.recorded() {
		names = append(names, call.operation)
	}
	return names
}

// HoldCalls makes every call that follows wait until release is called, and tells entered, once for each call, that it has begun.
func (f *fakeKeychain) HoldCalls() (func(), <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hold, f.entered = make(chan struct{}), make(chan struct{}, 16)
	hold, signal := f.hold, f.entered
	var once sync.Once
	return func() { once.Do(func() { close(hold) }) }, signal
}

// Lock locks the keychain.
func (f *fakeKeychain) Lock() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked = true
}

// Unlock unlocks the keychain.
func (f *fakeKeychain) Unlock() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked = false
}

// UnlockWhenAsked makes a person who is asked unlock the keychain.
func (f *fakeKeychain) UnlockWhenAsked() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unlocks = true
}

// Answer makes every call of the operation ("add", "read" or "remove") answer the status.
func (f *fakeKeychain) Answer(operation string, status int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[operation] = status
}

// Stop ends what Answer set.
func (f *fakeKeychain) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.answers)
}

// Forget takes every item out of the keychain, as a person who deletes them does.
func (f *fakeKeychain) Forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.items)
	clear(f.labels)
}

// Items is how many items the keychain holds.
func (f *fakeKeychain) Items() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.items)
}

// Calls is how many calls of the operation were made.
func (f *fakeKeychain) Calls(operation string) int {
	count := 0
	for _, name := range f.operations() {
		if name == operation {
			count++
		}
	}
	return count
}

// Interactive lists, for each call of the operation, whether it was allowed to prompt.
func (f *fakeKeychain) Interactive(operation string) []bool {
	var allowed []bool
	for _, call := range f.recorded() {
		if call.operation == operation {
			allowed = append(allowed, call.interactive)
		}
	}
	return allowed
}
