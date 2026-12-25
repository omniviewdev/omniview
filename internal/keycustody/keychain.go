package keycustody

import (
	"context"
	"crypto/rand"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/releasechannel"
)

// productionInstanceKind is the Kind that instance.Resolve gives a production instance's descriptor.
const productionInstanceKind = "production"

const (
	// keychainServicePrefix starts the service name of every item the keychain custody makes: the scheme's name and its
	// version. A change of how an item is named, or of what it holds, is a new version: the items of the old one are not
	// found by the new, so a name is a promise to every key that was made under it.
	keychainServicePrefix = "dev.omniview.credential-key.v1"
	// keychainLabelPrefix starts the label of an item, which is what a person sees as its name in Keychain Access.
	keychainLabelPrefix = "Omniview credential key"
)

// ProductionMarker names a production instance by its release channel, which is what the names of its keys in a platform
// keystore are made of: the channels of one product (stable, nightly, the feature channels) never see each other's keys. The
// only way to get one is ProductionFrom, which refuses the descriptor of anything else, and the zero value is refused by
// ForProduction. It is made from the instance's own descriptor, as a DevelopmentMarker is, and is no more a capability against
// hostile code in the host process than that is: a caller can write a descriptor by hand. It stops the custody of a production
// instance from being wired into a development one by accident, as the marker of the development custody stops the reverse.
type ProductionMarker struct {
	channel string
}

// ProductionFrom returns the marker of a production instance, taken from the descriptor instance.Resolve built for it
// (Profile.Descriptor): Kind "production" on a release channel, with no workspace and an absolute state root. Of every
// other descriptor, a development one included, it answers ErrNotProduction. The state root is checked and is not used: the
// name of a key does not depend on where the files of the instance are (see service).
func ProductionFrom(descriptor devcontract.InstanceDescriptor) (ProductionMarker, error) {
	refused := ProductionMarker{channel: ""}
	if descriptor.Kind != productionInstanceKind || !releasechannel.Valid(descriptor.Channel) ||
		descriptor.WorkspaceID != "" || !filepath.IsAbs(descriptor.StateRoot) {
		return refused, ErrNotProduction
	}
	return ProductionMarker{channel: descriptor.Channel}, nil
}

// service is the service name of the items of the instance: the scheme and its version, and the channel. The account of an
// item is the KeyID, which the store makes at random and records in the header of its own file.
//
// No path is in the name. A state root that is moved, restored to another path, reached through a link or spelled in other
// letters on a volume that does not tell upper case from lower is still the store that its key was made for, and a name that
// depended on where the files are would read such a store as one whose key is gone: a state that no retry mends, and that a
// person can leave only by erasing what the store holds.
//
// Two state roots of one channel may therefore share the service, and safely:
//   - a KeyID is random and made for one store, so that two stores do not come to one account by accident;
//   - Create is one add that never replaces an item: a name that is taken is ErrKeyExists, and the store never takes such an
//     item for a key of its own;
//   - a store opens only the id that its own header records (or its own record of a key that it is about to make), and deletes
//     only a key that its own call made, so that a store never touches the key of another.
//
// What does share a key is a COPY of a state root (a copy of the directory, or a restore that leaves the original in place):
// two stores that record one KeyID name one item. Each opens it, which is what makes the copy readable, and they are two names
// for one key: a key that is deleted through one of them, or by a person in Keychain Access, leaves the other a store whose key
// is missing. That is a limit of the store, which records the key that it needs and nothing of who else needs it, and it is the
// same for every custody whose keys are not kept in the state root. The name does not make it worse: a name made of the path
// would have left the copy with no key at all.
func (m ProductionMarker) service() string { return keychainServicePrefix + "." + m.channel }

func (m ProductionMarker) label() string { return keychainLabelPrefix + " (" + m.channel + ")" }

// The statuses of the keychain (OSStatus, as Security/SecBase.h has them) that the custody tells apart. Every other status
// means that the keychain could not be asked, and is ErrUnavailable. On macOS the build checks each against the SDK.
const (
	errSecSuccess               int32 = 0
	errSecUserCanceled          int32 = -128
	errSecAuthFailed            int32 = -25293
	errSecDuplicateItem         int32 = -25299
	errSecItemNotFound          int32 = -25300
	errSecInteractionNotAllowed int32 = -25308
	errSecInteractionRequired   int32 = -25315
	errSecInDarkWake            int32 = -25320
	errSecInvalidOwnerEdit      int32 = -25244
)

// keychainOperation is what a status is the answer to.
type keychainOperation int

const (
	operationOpen keychainOperation = iota
	operationCreate
	operationDelete
)

// classify says what a status of the keychain means for the operation, as the custody's own error, or nil when the operation
// did what it was asked. It is the one place where the operating system's words become the custody's:
//
//	errSecSuccess                         Open and Create: the key; Delete: nil
//	errSecItemNotFound                    Open: ErrNoKey; Delete: nil; Create: ErrUnavailable
//	errSecDuplicateItem                   Create: ErrKeyExists; Open and Delete: ErrUnavailable
//	errSecAuthFailed                      ErrLocked: the keychain is locked, or the item's access list has not this code in it,
//	errSecInteractionNotAllowed           and there is no one to ask (no prompt may be shown, or there is no session to show it
//	errSecInteractionRequired             in), or the person declined or cancelled
//	errSecUserCanceled
//	errSecInDarkWake
//	errSecInvalidOwnerEdit
//	any other status                      ErrUnavailable
//
// Only errSecItemNotFound of an Open says that a key is gone, and the keychain says it only for an item that is not in the
// keychain that was searched: a locked keychain, an access list that does not admit the caller and a prompt that was declined
// are all other statuses. Anything that is not known fails closed as ErrUnavailable, which says nothing about the key.
func classify(operation keychainOperation, status int32) error {
	switch {
	case status == errSecSuccess:
		return nil
	case status == errSecItemNotFound && operation == operationOpen:
		return ErrNoKey
	case status == errSecItemNotFound && operation == operationDelete:
		return nil
	case status == errSecDuplicateItem && operation == operationCreate:
		return ErrKeyExists
	case needsAPerson(status):
		return ErrLocked
	default:
		return ErrUnavailable
	}
}

// needsAPerson says that the keychain would have to ask a person, or could answer once a person has unlocked it or allowed the
// access.
func needsAPerson(status int32) bool {
	switch status {
	case errSecUserCanceled, errSecAuthFailed, errSecInteractionNotAllowed, errSecInteractionRequired, errSecInDarkWake,
		errSecInvalidOwnerEdit:
		return true
	default:
		return false
	}
}

// keychainItem names one generic password item: the service is the instance's and the account is the scope. The label is what a
// person sees, and is used only when the item is made.
type keychainItem struct {
	service string
	account string
	label   string
}

// keychainAPI is what the custody asks of a keystore of the operating system: one secret, named by its service and account. It is
// the seam between the custody's rules and the calls of a platform (the login keychain of macOS, Windows Credential Manager, a
// Secret Service), so that the rules are tested without one. Each method answers the status of the call in the platform's own
// numbers, 0 for success, which the classify of the keystore reads; a method that is given a buffer or a secret is the last to
// touch it before the caller wipes it. The context ends the calls that can be ended: those of macOS cannot.
//
// interactive says whether the keychain may wait for a person. A call that is not interactive answers at once, and a keychain that
// is locked, or would have asked, answers it with a status in the family that classify takes for ErrLocked; one that is interactive
// unlocks a keychain that is locked first, which asks the user for its password, and goes on once the user has.
type keychainAPI interface {
	// add makes the item with the secret. It never replaces an item: an item of the name that is there is errSecDuplicateItem.
	add(ctx context.Context, item keychainItem, secret []byte, interactive bool) int32
	// read copies the secret of the item into the buffer, as much of it as the buffer holds, and answers the length that the
	// item has.
	read(ctx context.Context, item keychainItem, buffer []byte, interactive bool) (length int, status int32)
	// remove deletes the item.
	remove(ctx context.Context, item keychainItem, interactive bool) int32
}

// replaceableKeychain is a keychainAPI that also replaces: what keeps a registry token, which a person enters again.
type replaceableKeychain interface {
	keychainAPI
	// replace makes the item with the secret, in place of an item of the name if one is there.
	replace(ctx context.Context, item keychainItem, secret []byte, interactive bool) int32
}

// keystore is what tells one platform's keystore from another: the kind that a store file records, what its statuses mean, the
// status of a call that it did not answer, and that of a prompt that a person dismissed. A status that a keystore has none of is
// 0, which is success.
type keystore struct {
	kind      Kind
	classify  func(operation keychainOperation, status int32) error
	noAnswer  int32
	dismissed int32
}

// macKeystore is the login keychain.
var macKeystore = keystore{kind: KindMacOSKeychain, classify: classify, noAnswer: 0, dismissed: 0} //nolint:gochecknoglobals // Immutable.

// gate lets one call at a time into the keychain. Whether a call may ask a person is a setting of the whole process in the
// operating system, so that two calls must not overlap, and a call that waits for a person must not be joined by a second
// prompt for the same person: the later calls wait outside, each for as long as its own context lets it.
type gate struct {
	turn chan struct{}
	// unanswered counts the calls that the keystore did not answer. A call that waited for its turn while one did is answered
	// the same at once: a keystore that is frozen costs one wait, and not one for each call behind it.
	unanswered *atomic.Uint64
	// dismissed counts the prompts that a person dismissed (see Person).
	dismissed *atomic.Uint64
	// prompt says whether a prompt is on the screen.
	prompt *promptMark
}

func newGate() gate {
	return gate{
		turn: make(chan struct{}, 1), unanswered: new(atomic.Uint64), dismissed: new(atomic.Uint64),
		prompt: &promptMark{mu: sync.Mutex{}, up: make(chan struct{})},
	}
}

// processGate is the gate that every custody of the process goes through: on macOS whether the keychain may wait for a person is
// a setting of the whole process in the operating system, and on a Secret Service a second call would raise a second prompt, so
// one gate serves them all.
var processGate = newGate() //nolint:gochecknoglobals // The setting that a call may not prompt is the process's, and so is the gate that keeps calls apart.

// promptMark is whether a prompt is on the screen: up is closed while one is. The gate lets one call in at a time, so there is at
// most one.
type promptMark struct {
	mu sync.Mutex
	up chan struct{}
}

func (p *promptMark) shown() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.up
}

func (p *promptMark) show() func() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.up)
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.up = make(chan struct{})
	}
}

// gateKey is where the context of a call into the keystore has the gate that let it in.
type gateKey struct{}

// asking says that the call that ctx is of has a prompt on the screen, until the function that it returns is called.
func asking(ctx context.Context) func() {
	if g, ok := ctx.Value(gateKey{}).(gate); ok {
		return g.prompt.show()
	}
	return func() {}
}

// enter waits for the gate, or for the end of the context, whichever is first. A context that has ended never gets in: with a
// free gate both cases of the select are ready and select takes either at random, so the context is looked at again once the gate
// is taken, and a call that is let in goes on to make its call into the keychain after its caller was given the context's error.
func (g gate) enter(ctx context.Context) error {
	// A call that may not ask a person waits for none of the time that one takes: with a prompt up it is told at once that the
	// keystore is locked, whether it came while the prompt was up or was waiting already.
	var prompt <-chan struct{}
	if !PromptsAllowed(ctx) {
		prompt = g.prompt.shown()
	}
	select {
	case g.turn <- struct{}{}:
		if err := ctx.Err(); err != nil {
			g.leave()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-prompt:
		return errPromptUp
	}
}

func (g gate) leave() { <-g.turn }

// keychain keeps the keys of a production instance in the keystore of the platform, which it asks through api and whose statuses
// classify reads. Its rules are the same on every platform: what follows is what they are on macOS, where the items are generic
// password items in the user's login keychain, the file-based keychain that every user has. On Windows an item is a generic
// credential whose target is the service and the account (credentialManager), and on Linux an item of the default keyring with
// both as its attributes (secretService).
//
// Why that keychain, and not the data protection keychain: the data protection keychain needs the keychain-access-groups
// (or application-identifier) entitlement, and for an app that is signed with a Developer ID that entitlement is restricted: it
// is valid only with a provisioning profile embedded in the bundle. The release is signed without either, and the
// SecItem calls of an app signed so answer errSecMissingEntitlement (-34018). The login keychain needs neither, and so works
// for a build that is notarized, one that is signed ad hoc and one that is not signed at all.
//
// The item of a scope has the service ProductionMarker.service, the account of the KeyID, and the 32 bytes of the key for its
// data. It is made with kSecAttrSynchronizable false. Nothing else of the data protection keychain is set: an accessibility
// class and an access group are its attributes, and the login keychain ignores them. It is the login keychain by its file, in the
// home directory that the account has in the user database, and not the default keychain that SecItem would take: the
// default is looked for under the HOME of the process, and a process whose HOME is another one's (a test, a sandboxed
// development run) would not find the keychain's items and would be told that a key that is there is gone.
//
// Who may read the key without being asked is the access list of the item, which the operating system makes when the item is
// made, and which trusts the program that made it by its designated requirement (its code signature). A program that the
// list does not admit is asked about by the keychain, and it fails with errSecAuthFailed when it may not ask, which is
// ErrLocked here: the key is there, and a person can allow the access.
//
// Create is one SecItemAdd and never an update, and Delete is one SecItemDelete: nothing else changes an item.
//
// A call into the keychain cannot be stopped. It may wait for a person, to unlock the keychain or to allow the access, for as
// long as the person takes, and the context is no way to end it. The custody therefore makes each call on a goroutine of its own
// and gives the context's error as soon as the context is done, leaving the call to run out; it lets one call at a time into the
// keychain, so that an unanswered prompt is not joined by another for the same person; and under a context that WithoutPrompts
// made it asks nothing of a keychain that is locked, which is ErrLocked, and asks the others with the keychain refusing to prompt.
// Only a call that may prompt unlocks a keychain that is locked, so that the unlock dialog is only ever a person's own.
type keychain struct {
	keystore

	api     keychainAPI
	gate    gate
	service string
	label   string
}

var _ Custody = (*keychain)(nil)

// newKeychain returns the custody of the production instance that the marker names, over the keychain that api reaches. shared
// is the gate that all the custodies of a process use. It refuses the zero marker with ErrNotProduction.
func newKeychain(api keychainAPI, marker ProductionMarker, shared gate) (*keychain, error) {
	return newKeystoreCustody(macKeystore, api, marker, shared)
}

// newKeystoreCustody is newKeychain over the keystore of any platform.
func newKeystoreCustody(store keystore, api keychainAPI, marker ProductionMarker, shared gate) (*keychain, error) {
	if marker.channel == "" {
		return nil, ErrNotProduction
	}
	return &keychain{keystore: store, api: api, gate: shared, service: marker.service(), label: marker.label()}, nil
}

// Kind returns the kind of the keystore.
func (k *keychain) Kind() Kind { return k.kind }

func (k *keychain) item(scope KeyID) keychainItem {
	return keychainItem{service: k.service, account: string(scope), label: k.label}
}

// outcome is what a call into the keychain came back with. The buffer or the secret that the call was given is in data, which the
// owner of the outcome wipes.
type outcome struct {
	status int32
	data   []byte
	length int
}

func (o outcome) wipe() { clear(o.data) }

// call runs fn on a goroutine of its own, and waits for the gate, for fn and for the context. When the context ends first it
// answers the context's error and fn runs on, and whatever it comes back with is wiped by the goroutine that ran it: no one is
// waiting for it any more. The gate stays held until the outcome is handed over or wiped, so that a call that gets in after a
// call that was given up on finds nothing of it left.
func (k *keychain) call(ctx context.Context, fn func(context.Context) outcome) (outcome, error) {
	unanswered := k.gate.unanswered.Load()
	if err := k.gate.enter(ctx); err != nil {
		return outcome{status: errSecSuccess, data: nil, length: 0}, err
	}
	if k.gate.unanswered.Load() != unanswered {
		k.gate.leave()
		return outcome{status: k.noAnswer, data: nil, length: 0}, nil
	}
	finished := make(chan outcome)
	abandoned := make(chan struct{})
	go func() {
		result := fn(context.WithValue(ctx, gateKey{}, k.gate))
		// A caller whose own context ended says nothing of the keystore.
		if k.noAnswer != 0 && result.status == k.noAnswer && ctx.Err() == nil {
			k.gate.unanswered.Add(1)
		}
		if k.dismissed != 0 && result.status == k.dismissed {
			k.gate.dismissed.Add(1)
		}
		select {
		case finished <- result:
		case <-abandoned:
			result.wipe()
		}
		k.gate.leave()
	}()
	select {
	case result := <-finished:
		return result, nil
	case <-ctx.Done():
		close(abandoned)
		return outcome{status: errSecSuccess, data: nil, length: 0}, ctx.Err()
	}
}

// Open reads the key of the scope. It answers ErrNoKey only when the keychain has no item of that name; ErrLocked when it is
// locked, or would have to ask a person that it may not ask, or the person declined; ErrDamaged for an item whose data is not
// KeySize bytes or is all zeros, which is never trusted and never replaced; and ErrUnavailable for every other answer.
func (k *keychain) Open(ctx context.Context, scope KeyID) (Key, error) {
	if err := checkScope(ctx, scope); err != nil {
		return Key{}, err
	}
	// One byte more than a key: a longer item is not a key.
	buffer := make([]byte, KeySize+1)
	item, interactive := k.item(scope), PromptsAllowed(ctx)
	result, err := k.call(ctx, func(ctx context.Context) outcome {
		length, status := k.api.read(ctx, item, buffer, interactive)
		return outcome{status: status, data: buffer, length: length}
	})
	if err != nil {
		return Key{}, err
	}
	defer clear(buffer)
	if answer := k.classify(operationOpen, result.status); answer != nil {
		return Key{}, answer
	}
	if result.length != KeySize || allZero(buffer[:KeySize]) {
		return Key{}, ErrDamaged
	}
	return NewKey(buffer[:KeySize])
}

// Create makes a new random key for the scope with one add, which the keychain refuses for a name that is there: a scope that
// has an item, whatever it holds, answers ErrKeyExists and keeps it. A key whose add the context did not wait for may still be
// made: the store names such a key before it makes it, and uses it at the next first write.
func (k *keychain) Create(ctx context.Context, scope KeyID) (Key, error) {
	if err := checkScope(ctx, scope); err != nil {
		return Key{}, err
	}
	item, interactive := k.item(scope), PromptsAllowed(ctx)
	// The key is made once the call is let in: a call that is refused makes no key bytes, and those of a call that the context
	// gave up on are wiped by the goroutine that made them.
	result, err := k.call(ctx, func(ctx context.Context) outcome {
		material := make([]byte, KeySize)
		_, _ = rand.Read(material) // Read never fails.
		return outcome{status: k.api.add(ctx, item, material, interactive), data: material, length: KeySize}
	})
	if err != nil {
		return Key{}, err
	}
	if answer := k.classify(operationCreate, result.status); answer != nil {
		result.wipe()
		return Key{}, answer
	}
	return NewKey(result.data)
}

// Delete deletes the item of the scope. A scope with no item is not an error.
func (k *keychain) Delete(ctx context.Context, scope KeyID) error {
	if err := checkScope(ctx, scope); err != nil {
		return err
	}
	item, interactive := k.item(scope), PromptsAllowed(ctx)
	result, err := k.call(ctx, func(ctx context.Context) outcome {
		return outcome{status: k.api.remove(ctx, item, interactive), data: nil, length: 0}
	})
	if err != nil {
		return err
	}
	return k.classify(operationDelete, result.status)
}
