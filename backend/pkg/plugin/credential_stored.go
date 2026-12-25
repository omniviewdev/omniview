package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credentials that a user enters by hand, and (credential_stored_source.go) the lease source that serves them.
//
// A user enters a credential of a type that a plugin that runs takes (a bearer token, a kubeconfig): the credential is the host's, and
// no plugin's. The host keeps it, encrypted, in the credential store, as a record under the owner that the store names for the host
// (credentialstore.HostOwner), and a plugin reads it later as a lease through the reference of a binding (package credentialhost), which
// the host mints only for a credential that a person bound to a slot of one of the plugin's connections, and let the plugin read (the
// grant, credential_grant.go). Everything here reaches the store through the one door to the host's records, CredentialRecords.HostView,
// which settles an erasure that an uninstall of a plugin left owed before it hands out a view. No call of a plugin reaches it: a plugin can
// neither list, read, replace nor delete a credential, whatever id it presents, and a credential outlives every plugin that reads it, because
// the uninstall of a plugin erases the bindings that are its grants (and the recipes that name it as their issuer), and never a credential.
// Nothing here writes a binding, and nothing is a Wails method: this is the host-internal part, which the service of a later change calls.
//
// The record. A stored credential is one record of kind credentialstore.KindCredential:
//
//	id        26 letters and digits from crypto/rand (128 bits), made by Create: never derived from the material, never
//	          chosen by a caller, never made twice (Create reads the id first and the store refuses one that is another's)
//	owner     credentialstore.HostOwner
//	Meta      five entries, all text, sealed at rest with the secret (and not secret in memory, which is why no material is in it):
//	  format    "1": the layout of the record. A record of another layout is not read (CredentialUnreadable), never guessed at
//	  type      the ID of the credential's type, which a plugin that runs declares or takes (credentialRegistry)
//	  label     the user's name for it: 1 to 256 bytes of printable UTF-8
//	  created   when Create made it: RFC 3339 with nanoseconds, in UTC
//	  revision  decimal, from 1: see below
//	updated   set by the store at each write
//	secret    sealed with the record, and the only place that holds the material and the lease handle:
//	            u8 layout, 1 | u8 handle length, 16 | handle | u8 field count, 0 to 32 |
//	            for each field, in the order of the names: u8 name length | name | u32 value length | value
//
// The revision is the one that the lease and the notifications of the credential carry, and the SDK requires a new one for
// whatever changes what they say: so it counts the changes of the credential that every plugin is told of, which is the replacements of
// its material. It is 1 when the credential is made and grows by one at each replacement, and a delete is told to a watcher as the revision
// after the last (never stored). A rename changes neither the lease nor the notifications, and leaves it. It is stored in the record
// that holds the material, and written with it in one write of the store, which is whole or not done: a lease therefore never has the
// material of one revision under the number of another, and the revision survives a restart. It never goes back and never repeats,
// because nothing can start a revision sequence again under an id a plugin has seen: a credential's id is made once, a delete removes the
// id with the record, and no caller can name an id for a credential to be made under.
//
// A rejection is the grant's. The plugin that reads a credential through a binding reports that the target rejected the lease, and the
// host stops serving that grant: not the credential, which every other grant of it, of this plugin's other connections and of other plugins,
// goes on reading, because one plugin's server turning a token down says nothing of what another's accepts, and a credential that one
// plugin could park for all the others would be a way for it to take their access away. What is rejected is remembered in memory, by the
// grant (the plugin, the connection and the slot) and the revision of the credential that was rejected, and ends when the material is
// replaced, when the credential is deleted, when the binding changes, when the plugin's bind ends and when the host restarts. A rejected
// grant is told, as the SDK requires, with a revision of its own that is greater than the one it was served: the revision that a grant is
// served and told is the credential's plus the number of times that this run has rejected the grant (revisionOf), so that it only ever grows,
// and another grant of the same credential is told nothing.
//
// Locks. Writers (create, replace, rename, delete and the report of a rejection) take the gate of the writes of the records
// (CredentialRecords.enterWrites), one at a time, for the whole of a read-modify-write. It is held across the calls of the store
// that the write makes, which can block (its file locks now, a keystore's prompt later), and across the checks and the encoding
// between them, which wait for nothing; it is held across no call to a plugin. It is needed because the store has no write that
// is conditional on what it replaced, and two writers that read the same revision would both write the next. The erase that an
// uninstall makes takes the same gate (see CredentialRecords), so that a write that is under way is finished first. The gate is one for
// all plugins, because the store lets one call through at a time, and a wait for it ends with the caller's context. Nothing else waits for
// a writer: a lease, a read of the current lease and the snapshot of a subscription read the store without a lock of this code, and the
// record is whole at every read. The one mutex, mu, guards the table of subscriptions and what is remembered of rejections, and is held
// for memory only, never across a call of the store and never while the gate is waited for: a writer takes the gate, then the store's
// locks, and mu only to tell its watchers once the store has the write. mu is held while a watcher's notify is called, which never blocks
// and calls nothing but the watcher's own lock, and is taken by the function that ends a subscription, which must not block.

const (
	// storedFormat is the layout of a record, in its meta and in its secret.
	storedFormat = "1"
	// storedSecretLayout is the first byte of the secret.
	storedSecretLayout byte = 1
	// The keys of the meta of a record: no others.
	storedMetaFormat   = "format"
	storedMetaType     = "type"
	storedMetaLabel    = "label"
	storedMetaCreated  = "created"
	storedMetaRevision = "revision"
	storedMetaEntries  = 5
	// maxStoredLabelBytes is the longest label: the SDK's limit of a label (credentialwire.MaxLabelBytes).
	maxStoredLabelBytes = 256
	// maxStoredTypeBytes is the longest type ID: the SDK's limit of one (credentialwire.MaxTypeIDBytes).
	maxStoredTypeBytes = 512
	// maxStoredNameBytes is the longest name of a field: the SDK's limit of one (credentialwire.MaxIDBytes).
	maxStoredNameBytes = 128
	// storedHandleBytes is the length of the handle of a lease: random, made with each replacement of the material.
	storedHandleBytes = 16
	// storedIDAttempts is how many ids Create tries before it gives up: one is enough unless the random source is broken.
	storedIDAttempts = 4
	// storedLenSize8 and storedLenSize32 are the sizes of the lengths in the secret.
	storedLenSize8  = 1
	storedLenSize32 = 4
)

// CredentialStatus says whether a stored credential can be served.
type CredentialStatus string

const (
	// CredentialReady: the credential is served to its plugin.
	CredentialReady CredentialStatus = "ready"
	// CredentialNeedsAttention: the target rejected the credential. It is not served until the user replaces its material,
	// and the plugin is told that a sign-in is needed.
	CredentialNeedsAttention CredentialStatus = "needs-attention"
	// CredentialUnreadable: the record is not one that this host reads. It is listed so that it can be deleted, and nothing but
	// its id and time is known of it.
	CredentialUnreadable CredentialStatus = "unreadable"
	// CredentialDamaged: the record fails authentication, so that nothing is known of it but its id. It is listed so that it can be
	// deleted, which is the one way out of it, and nothing that is bound to it can be served or started.
	CredentialDamaged CredentialStatus = "damaged"
)

// StoredReason is why a credential or the store was refused, as a fixed code and nothing more.
type StoredReason string

// The reasons of a CredentialInvalidError, then those of a CredentialsUnavailableError.
const (
	// StoredReasonType: the type is not one that a running plugin takes, or the host has no schema of it.
	StoredReasonType StoredReason = "type"
	// StoredReasonLabel: the label is empty, too long or not printable text.
	StoredReasonLabel StoredReason = "label"
	// StoredReasonTooManyFields: the material has more fields than the SDK admits.
	StoredReasonTooManyFields StoredReason = "too-many-fields"
	// StoredReasonFieldUnknown: the material has a field that the type does not declare.
	StoredReasonFieldUnknown StoredReason = "field-unknown"
	// StoredReasonFieldMissing: a required field has no value. The error names the field.
	StoredReasonFieldMissing StoredReason = "field-missing"
	// StoredReasonFieldTooLarge: a field is beyond what the SDK admits. The error names the field.
	StoredReasonFieldTooLarge StoredReason = "field-too-large"
	// StoredReasonTooLarge: the material is beyond what the store keeps in one record.
	StoredReasonTooLarge StoredReason = "too-large"
	// StoredReasonArgument: the store refused an argument that is not a credential's id or plugin's id.
	StoredReasonArgument StoredReason = "argument"

	// StoredReasonCustodyLocked: the key custody is locked, or denies access: the user can unlock it.
	StoredReasonCustodyLocked StoredReason = "custody-locked"
	// StoredReasonNoCustody: this build has no key custody, or one that exists did not answer.
	StoredReasonNoCustody StoredReason = "no-custody"
	// StoredReasonKeyMissing: the store file has no key in the custody.
	StoredReasonKeyMissing StoredReason = "key-missing"
	// StoredReasonKindMismatch: the store file was keyed by another kind of custody.
	StoredReasonKindMismatch StoredReason = "kind-mismatch"
	// StoredReasonDamaged: the store file is damaged or failed authentication.
	StoredReasonDamaged StoredReason = "damaged"
	// StoredReasonUnsupportedVersion: the store file has a format that this build does not know.
	StoredReasonUnsupportedVersion StoredReason = "unsupported-version"
	// StoredReasonErasureOwed: an uninstall of the plugin left an erasure of its records owed that could not be settled.
	StoredReasonErasureOwed StoredReason = "erasure-owed"
	// StoredReasonOwedListUnreadable: the list of erasures owed cannot be relied on, so that no plugin's records can be.
	StoredReasonOwedListUnreadable StoredReason = "owed-list-unreadable"
	// StoredReasonLegacyRecords: the store holds a credential of the earlier form, which a plugin owned. This version reads none, and only
	// the reset of the store, which erases it with the rest, ends it.
	StoredReasonLegacyRecords StoredReason = "legacy-records"
	// StoredReasonRecordUnreadable: the record is damaged or in a layout that this host does not read.
	StoredReasonRecordUnreadable StoredReason = "record-unreadable"
	// StoredReasonIO: the file system failed, and it is not known whether the change was made.
	StoredReasonIO StoredReason = "io"
	// StoredReasonUnavailable: anything else.
	StoredReasonUnavailable StoredReason = "unavailable"
)

var (
	// ErrCredentialNotFound: there is no credential with that id. An id that names a record that is not a credential, a binding for one, is
	// not found either, and nothing says which of the two it is.
	ErrCredentialNotFound = errors.New("plugin: there is no such stored credential")
	// ErrCredentialPluginNotBound: the plugin has no credential bind now, because it is not loaded or declares nothing, so that the
	// declarations to check a binding or a recipe against are not known. Nothing is written.
	ErrCredentialPluginNotBound = errors.New("plugin: the plugin has no credential declarations to check against")
	// ErrCredentialLimit: the store holds as many records as it can: as many as it counts, or as many bytes as its file may be.
	ErrCredentialLimit = errors.New("plugin: the credential store holds as many credentials as it can")
	// ErrCredentialCommitIncomplete: the change was made and is visible, and the store owes its last steps (the flush of its
	// directory, the replacement or the removal of the file it replaced). The store answers credentialstore.ErrCommitIncomplete for
	// such a change, says that its next operation or the next Open finishes the steps, and says not to write the same record again:
	// a second Put seals it anew under another generation. So the rule is this: a change that the store answers so is a made change
	// in everything this package does with it. Its watchers are told of it once, with the revision that was written, and a lease
	// that follows has it. The caller is given what the change made (the id, the revision) together with this error, so that it knows
	// that the store owes its steps, and it does not repeat the change: a repeat finds a record that is gone (Delete), already marked
	// (Reject) or already as asked (Rename), or makes another change (Replace, Create).
	ErrCredentialCommitIncomplete = errors.New("plugin: the change was made, and the store owes its last steps")
	// ErrCredentialInvalid is what every CredentialInvalidError matches.
	ErrCredentialInvalid = errors.New("plugin: the credential is not valid")
	// ErrCredentialsUnavailable is what every CredentialsUnavailableError matches.
	ErrCredentialsUnavailable = errors.New("plugin: the credential store cannot be used")

	// errStoredUnreadable is the failure of a record that is not in the layout above. It is a fixed sentence.
	errStoredUnreadable = errors.New("plugin: a stored credential is not in a form this host reads")
)

// CredentialInvalidError is the refusal of a credential, or of material, that the declarations of the plugin or the limits of
// the store do not admit. It says which rule, as a fixed code, and for a rule about a field the field, which is always one that
// the type declares and never a name that the user entered: nothing that was entered is in it.
type CredentialInvalidError struct {
	Reason StoredReason
	Field  string
}

func (e *CredentialInvalidError) Error() string {
	if e.Field == "" {
		return "plugin: the credential is not valid: " + string(e.Reason)
	}
	return "plugin: the credential is not valid: " + string(e.Reason) + " (" + e.Field + ")"
}

// Is makes every CredentialInvalidError match ErrCredentialInvalid.
func (*CredentialInvalidError) Is(target error) bool { return target == ErrCredentialInvalid }

func invalidCredential(reason StoredReason, field string) error {
	return &CredentialInvalidError{Reason: reason, Field: field}
}

// CredentialsUnavailableError is the refusal of an operation because the store could not be used, or the record could not be
// read. It says why, as a fixed code: nothing of the store's own error, a path or a record is in it.
type CredentialsUnavailableError struct {
	Reason StoredReason
	// Advice is what the keystore of the platform says is missing (keycustody.Advice), a fixed sentence, or "". The frontend
	// is told it in place of the sentence of the reason.
	Advice string
}

func (e *CredentialsUnavailableError) Error() string {
	return "plugin: the credential store cannot be used: " + string(e.Reason)
}

// Is makes every CredentialsUnavailableError match ErrCredentialsUnavailable.
func (*CredentialsUnavailableError) Is(target error) bool { return target == ErrCredentialsUnavailable }

// CredentialInfo is what is known of a credential without its material: it has no field that could hold a secret or a handle, so that
// nothing that lists credentials can carry one. Its status is the one that the metadata of the record says (see
// StoredCredentials.List). The credential that a plugin issues is told with the same fields, and what is its own is in Issued
// (credential_service_issued.go).
type CredentialInfo struct {
	ID      credentialhost.CredentialID `json:"id"`
	Type    string                      `json:"type"`
	Label   string                      `json:"label"`
	Created time.Time                   `json:"created"`
	Updated time.Time                   `json:"updated"`
	// Revision counts the changes of the credential (see the record above), and is 0 for an unreadable one, and for one that a plugin
	// issues, which nothing changes.
	Revision uint64           `json:"revision"`
	Status   CredentialStatus `json:"status"`
	// Kind says how the credential comes to be, and is empty for a record that is unreadable or damaged, whose kind is not known.
	Kind CredentialKind `json:"kind"`
	// Issued is what is known of a credential that a plugin issues beyond what every credential has, and is absent for any other.
	Issued *CredentialIssuance `json:"issued,omitempty"`
}

// NewCredential is what Create is given: the type, the user's label and the material. The material is the caller's, and Create
// neither keeps nor wipes it: the caller wipes it when Create returns.
type NewCredential struct {
	// ID is the id to save it under, which the host writes down before it saves it, and empty for one that Create makes. One that is taken is
	// refused: nothing is written over.
	ID       credentialhost.CredentialID
	Type     string
	Label    string
	Material credential.Material
}

// protectedValue is embedded by the types that hold material or a handle: it makes every rendering of them a fixed word,
// whatever the verb and whatever the encoder, so that a print or a log of one cannot show what it holds.
type protectedValue struct{}

const redactedValue = "[REDACTED]"

func (protectedValue) String() string   { return redactedValue }
func (protectedValue) GoString() string { return redactedValue }

func (protectedValue) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redactedValue) }

func (protectedValue) MarshalJSON() ([]byte, error) { return []byte(`"` + redactedValue + `"`), nil }

func (protectedValue) LogValue() slog.Value { return slog.StringValue(redactedValue) }

// storedMeta is what a record says of its credential besides the material.
type storedMeta struct {
	typeID   string
	label    string
	created  time.Time
	revision uint64
}

// storedCredential is a record that was read: its meta, and the lease handle and the material, which are not copies but
// views of the secret that the record holds. wipe overwrites them.
type storedCredential struct {
	protectedValue
	id       credentialhost.CredentialID
	meta     storedMeta
	updated  time.Time
	handle   []byte
	material credential.Material
	record   credentialstore.Record
}

// wipe overwrites the secret of the record, the handle and the material with it.
func (c *storedCredential) wipe() {
	c.record.Wipe()
	c.handle, c.material = nil, nil
}

// StoredCredentials is the credentials that the users of the host entered by hand: the API that makes, replaces, renames,
// deletes and lists them, and the lease source of the credential registry (credentialhost.LeaseSource) that serves them to
// the plugins that read them. They are the host's, reached through the one door to the host's records, and nowhere else.
type StoredCredentials struct {
	records *CredentialRecords
	// types is the registry of the credential types that the plugins that run declare, as it stands at the call: what a credential can be
	// entered of, and the schema that its material is checked against.
	types func() credentialRegistry
	// now is the clock of the time a credential is made. The store stamps the time of each write itself.
	now func() time.Time
	// observer is told of each change that is made to a credential, by tell, once the writer has let go of the gate of the writes.
	// It is guarded by mu, and is called with no lock held.
	observer func(CredentialChangedPayload)
	// replaced is told of each stored credential whose material was replaced, with its ID, in the same way as the observer is told: the
	// recipes of any issuer that read it as an input may be served now (IssuedCredentials.parentReplaced). It is set before plugin
	// operations begin (SetCredentialRecords), and is nil for credentials that no recipe is made over.
	replaced func(id credentialhost.CredentialID)
	// settling is called before a credential is deleted, with no lock held, to have the leases that were made with it as the login that an
	// issuer signs in with revoked while it still exists: it ends them, and gives the revocations a moment to be made. It returns the
	// function that the delete calls once it is over, which says whether the credential is gone. It is set with replaced, and is nil for
	// stored credentials that no recipes read.
	settling func(ctx context.Context, id credentialhost.CredentialID) (done func(deleted bool))
	// rejected is told of each grant that a rejection of a lease stopped, with the plugin that reads the credential and its ID, so that a
	// window reads where the lease stands again (the service sets it, and it is nil for a host that has none). It is told with no lock held.
	rejected func(pluginID string, id credentialhost.CredentialID)

	mu sync.Mutex
	// seq counts what was published. A subscription reads the store with no lock and registers only if nothing was published
	// since it began, so that the snapshot it was given and the notifications it is sent leave no change out.
	seq uint64
	// watching holds the open subscriptions of each credential.
	watching map[credentialhost.CredentialID]map[*storedWatch]struct{}
	// grants holds what this run remembers of the grants of each credential that a target rejected (credential_stored_source.go).
	grants map[credentialhost.CredentialID]map[grantWho]*grantState
}

// storedWatch is one open subscription to a credential, of the grant that watches it.
type storedWatch struct {
	who    grantWho
	notify func(credential.Replacement)
	// last is the greatest revision that the subscription was told of, which the snapshot is the first of. It is guarded by mu.
	last uint64
}

var _ credentialhost.LeaseSource = (*StoredCredentials)(nil)

func newStoredCredentials(records *CredentialRecords, types func() credentialRegistry) *StoredCredentials {
	return &StoredCredentials{
		records: records, types: types, now: time.Now, observer: nil, replaced: nil, settling: nil, rejected: nil, mu: sync.Mutex{}, seq: 0,
		watching: make(map[credentialhost.CredentialID]map[*storedWatch]struct{}),
		grants:   make(map[credentialhost.CredentialID]map[grantWho]*grantState),
	}
}

// enter takes the gate of the writes of the records, or fails when the context ends first. A writer that has it calls leave.
func (s *StoredCredentials) enter(ctx context.Context) error { return s.records.enterWrites(ctx) }

func (s *StoredCredentials) leave() { s.records.leaveWrites() }

// observe makes observer the one that is told of each change that is made to a credential, from now on: it replaces the one before.
// It is told only of what the store has (a change that failed is not told), and of the ones that are made with the store owing its
// last steps, which are made all the same. It is told with no lock of the host held but the caller's own, after the gate of the
// writes was let go of, and nothing it does can hold up a writer for long: it must not block, and must not call a writer.
func (s *StoredCredentials) observe(observer func(CredentialChangedPayload)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observer = observer
}

// observeRejections makes rejected the function that is told of each grant that a rejection of a lease stopped, from now on.
func (s *StoredCredentials) observeRejections(rejected func(pluginID string, id credentialhost.CredentialID)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejected = rejected
}

// tell tells the observer of a change, if the writer that made it left one, and does nothing for a writer that changed nothing.
// A writer defers it before it takes the gate, so that it runs after the writer has let the gate go.
func (s *StoredCredentials) tell(change *CredentialChangedPayload) {
	if change.Change == "" {
		return
	}
	s.mu.Lock()
	observer := s.observer
	s.mu.Unlock()
	if observer != nil {
		observer(*change)
	}
	if s.replaced != nil && change.Change == CredentialChangeReplaced {
		s.replaced(change.CredentialID)
	}
}

// Info returns what is known of the credential without its material, as List says it: the one credential, read from its record. A
// credential that is not there, or is a recipe, is ErrCredentialNotFound.
func (s *StoredCredentials) Info(ctx context.Context, id credentialhost.CredentialID) (CredentialInfo, error) {
	view, err := s.records.HostView(ctx)
	if err != nil {
		return CredentialInfo{}, storedFailure(err)
	}
	record, err := s.fetch(ctx, view, id)
	if err != nil {
		return CredentialInfo{}, storedFailure(err)
	}
	defer record.Wipe()
	if _, issued := decodeIssuedMeta(record.Kind, record.Meta); issued {
		return CredentialInfo{}, storedFailure(credentialstore.ErrNotFound)
	}
	return infoOfSummary(credentialstore.Summary{
		ID: record.ID, Owner: record.Owner, Kind: record.Kind, Meta: record.Meta, Updated: record.Updated, Damaged: false,
	}), nil
}

// PlainFields returns the values of the fields of the credential that its type declares to be no secret (a server, a user name, a
// region), so that a form that replaces the material can start from them. They are read from the record as a replacement reads it,
// which is why List does not say them: a list reads no secret. What is returned is what the declarations that the plugins that run have
// pinned now say is no secret, and not what they said when the credential was made: a field that its type declares a secret now is not
// returned, and nor is a field that the type does not declare or one that holds no value. The values are copies, and the value of a
// secret field is never put into one. A credential whose type the host does not know now (its owner does not run, or no plugin that runs
// takes it) cannot say which fields are no secret, and is refused as a type that is not accepted; a credential that is not there is
// ErrCredentialNotFound.
func (s *StoredCredentials) PlainFields(ctx context.Context, id credentialhost.CredentialID) (map[string]string, error) {
	view, err := s.records.HostView(ctx)
	if err != nil {
		return nil, storedFailure(err)
	}
	stored, err := s.load(ctx, view, id)
	if err != nil {
		return nil, storedFailure(err)
	}
	defer stored.wipe()
	schema, known := s.types().enterable(stored.meta.typeID)
	if !known {
		return nil, invalidCredential(StoredReasonType, "")
	}
	plain := make(map[string]string, len(schema))
	for _, field := range schema {
		if value := stored.material[field.Name]; !field.Secret && len(value) > 0 {
			plain[field.Name] = string(value)
		}
	}
	return plain, nil
}

// Create stores a credential and returns its id. The type must be one that a plugin that runs takes and the host knows the schema of, and
// the material must be what the type declares and fit the store: a type that no running plugin takes is refused with the reason type,
// before anything is written. The id comes with ErrCredentialCommitIncomplete when the credential was made and the store owes its last
// steps: the credential exists.
func (s *StoredCredentials) Create(ctx context.Context, in NewCredential) (credentialhost.CredentialID, error) {
	var told CredentialChangedPayload
	defer s.tell(&told)
	if !validCredentialLabel(in.Label) {
		return "", invalidCredential(StoredReasonLabel, "")
	}
	view, err := s.records.HostView(ctx)
	if err != nil {
		return "", storedFailure(err)
	}
	if err = s.enter(ctx); err != nil {
		return "", storedFailure(err)
	}
	defer s.leave()
	// The registry is read under the gate: the uninstall of the plugin that declares or takes the type retires its bind, and a Create that
	// waited for the gate finds the type not accepted and writes nothing.
	fields, err := s.checked(in.Type, in.Material)
	if err != nil {
		return "", err
	}

	handle := newStoredHandle()
	defer clear(handle)
	meta := storedMeta{typeID: in.Type, label: in.Label, created: s.now().UTC(), revision: 1}
	for range storedIDAttempts {
		id := in.ID
		if id == "" {
			id = credentialhost.CredentialID(rand.Text())
		}
		taken, readErr := s.taken(ctx, view, id)
		if readErr != nil {
			return "", storedFailure(readErr)
		}
		if taken {
			continue
		}
		err = s.write(ctx, view, id, meta, handle, fields)
		if errors.Is(err, credentialstore.ErrConflict) {
			continue
		}
		if !made(err) {
			return "", storedFailure(err)
		}
		told = CredentialChangedPayload{CredentialID: id, Change: CredentialChangeCreated}
		return id, err
	}
	return "", &CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""}
}

// Replace replaces the material of the credential, and returns its new revision. The credential keeps its type, and the material is
// checked against the registry as Create's is. Every grant of the credential that a target rejected is served again: it is the user who
// replaces what the target rejected. The watchers of the credential are told of the new revision once the store has the write, and when
// the store made it and owes its last steps (ErrCredentialCommitIncomplete, which comes with the revision) as well.
func (s *StoredCredentials) Replace(ctx context.Context, id credentialhost.CredentialID, material credential.Material) (uint64, error) {
	var told CredentialChangedPayload
	defer s.tell(&told)
	view, err := s.records.HostView(ctx)
	if err != nil {
		return 0, storedFailure(err)
	}
	if err = s.enter(ctx); err != nil {
		return 0, storedFailure(err)
	}
	defer s.leave()
	cur, err := s.load(ctx, view, id)
	if err != nil {
		return 0, storedFailure(err)
	}
	defer cur.wipe()
	fields, err := s.checked(cur.meta.typeID, material)
	if err != nil {
		return 0, err
	}
	next := cur.meta
	next.revision++
	handle := newStoredHandle()
	defer clear(handle)
	err = s.write(ctx, view, id, next, handle, fields)
	if !made(err) {
		return 0, storedFailure(err)
	}
	s.publishReplaced(id, next.revision)
	told = CredentialChangedPayload{CredentialID: id, Change: CredentialChangeReplaced}
	return next.revision, err
}

// Rename gives the credential another label. It changes nothing a lease or a notification says, so that the revision stays.
// ErrCredentialCommitIncomplete says that it was renamed, and that the store owes its last steps.
func (s *StoredCredentials) Rename(ctx context.Context, id credentialhost.CredentialID, label string) error {
	var told CredentialChangedPayload
	defer s.tell(&told)
	if !validCredentialLabel(label) {
		return invalidCredential(StoredReasonLabel, "")
	}
	view, err := s.records.HostView(ctx)
	if err != nil {
		return storedFailure(err)
	}
	if err = s.enter(ctx); err != nil {
		return storedFailure(err)
	}
	defer s.leave()
	cur, err := s.load(ctx, view, id)
	if err != nil {
		return storedFailure(err)
	}
	defer cur.wipe()
	if cur.meta.label == label {
		return nil
	}
	next := cur.meta
	next.label = label
	if err = s.write(ctx, view, id, next, cur.handle, fieldsOf(cur.material)); !made(err) {
		return storedFailure(err)
	}
	told = CredentialChangedPayload{CredentialID: id, Change: CredentialChangeRenamed}
	return err
}

// Delete removes the credential. Its watchers are told that it is unbound, at the revision after the last, and its
// leases are answered with ErrNotConfigured from here on. A credential whose record is not in a layout that the host reads, or that
// fails authentication, is deleted all the same, which is what its listing is for. Deleting does not revoke the credential at the
// service that issued it. ErrCredentialCommitIncomplete says that it was deleted, and that the store owes its last steps: its
// watchers are told all the same. A recipe of a credential that a plugin issues (credential_issued.go) is a record of the host's as
// well, and is deleted as any other is: the lease cache forgets it, as the door tells it of every record that is deleted.
//
// A credential that an issuer that revokes signs in with is not deleted before the leases that were made with it are revoked: the delete
// ends them, asks the issuer to revoke them while the credential still exists, and waits for that for a few seconds (settling), and only then
// takes the gate of the writes. What the issuer did not confirm by then is left owed, and ends as a lease that could not be revoked because
// the login was deleted.
func (s *StoredCredentials) Delete(ctx context.Context, id credentialhost.CredentialID) error {
	var told CredentialChangedPayload
	defer s.tell(&told)
	view, err := s.records.HostView(ctx)
	if err != nil {
		return storedFailure(err)
	}
	gone := false // The credential is not there, because it was deleted or because it never was.
	if s.settling != nil {
		done := s.settling(ctx, id)
		defer func() { done(gone) }()
	}
	if err = s.enter(ctx); err != nil {
		return storedFailure(err)
	}
	defer s.leave()
	record, err := s.fetch(ctx, view, id)
	if err != nil && !errors.Is(err, credentialstore.ErrRecordDamaged) {
		gone = errors.Is(err, credentialstore.ErrNotFound)
		return storedFailure(err)
	}
	// A record that fails authentication has nothing to decode, and the door removes it (OwnerRecords.Delete). Its watchers, which had
	// it while it could be read, are told that it is gone all the same.
	cur, decodeErr := decodeStored(record)
	err = owesSteps(view.Delete(ctx, string(id)))
	if !made(err) {
		if decodeErr == nil {
			cur.wipe()
		}
		return storedFailure(err)
	}
	gone = true
	if decodeErr == nil {
		defer cur.wipe()
		s.publishDeleted(id, cur.meta.revision)
	} else {
		s.publishGone(id)
	}
	told = CredentialChangedPayload{CredentialID: id, Change: CredentialChangeDeleted}
	return err
}

// List returns the credentials, oldest first, without their material and their handles. A record whose metadata is not
// in a layout that the host reads is listed as unreadable, and one that fails authentication as damaged, each with its id (and its
// time, for the first), so that the user can delete it. List does not read the secret, so it does not say whether the material can be
// read, and a record whose secret is not in a layout that this build reads is refused at Lease all the same. A recipe of a credential that
// a plugin issues (credential_issued.go) was not entered, and is in a layout of its own: it is not listed here, as unreadable or at all
// (IssuedCredentials.List lists it), and neither is a lease of the lease journal (credential_lease_journal.go). A recipe or a lease whose
// record fails authentication cannot be told from any other record that does, and is listed as damaged, with its id, as every such
// record is.
func (s *StoredCredentials) List(ctx context.Context) ([]CredentialInfo, error) {
	view, err := s.records.HostView(ctx)
	if err != nil {
		return nil, storedFailure(err)
	}
	summaries, err := view.ListWithDamaged(ctx)
	if err != nil {
		return nil, storedFailure(err)
	}
	infos := make([]CredentialInfo, 0, len(summaries))
	for _, summary := range summaries {
		if isIssuedSummary(summary) || isJournalSummary(summary) {
			continue
		}
		infos = append(infos, infoOfSummary(summary))
	}
	slices.SortFunc(infos, compareInfos)
	return infos, nil
}

// infoOfSummary is the information of a record that was listed, from its metadata alone: whether its secret can be read is not
// known here. A credential is the host's and says no plugin.
func infoOfSummary(summary credentialstore.Summary) CredentialInfo {
	if summary.Damaged {
		return CredentialInfo{
			ID: credentialhost.CredentialID(summary.ID), Type: "", Label: "", Created: time.Time{},
			Updated: time.Time{}, Revision: 0, Status: CredentialDamaged, Kind: "", Issued: nil,
		}
	}
	meta, ok := decodeStoredMeta(summary.Kind, summary.Meta)
	if !ok {
		return CredentialInfo{
			ID: credentialhost.CredentialID(summary.ID), Type: "", Label: "", Created: time.Time{},
			Updated: summary.Updated, Revision: 0, Status: CredentialUnreadable, Kind: "", Issued: nil,
		}
	}
	return CredentialInfo{
		ID: credentialhost.CredentialID(summary.ID), Type: meta.typeID, Label: meta.label,
		Created: meta.created, Updated: summary.Updated, Revision: meta.revision, Status: CredentialReady, Kind: CredentialKindStored,
		Issued: nil,
	}
}

// compareInfos orders credentials as the list does: oldest first, and by ID when they were made at the same time.
func compareInfos(a, b CredentialInfo) int {
	if c := a.Created.Compare(b.Created); c != 0 {
		return c
	}
	return strings.Compare(string(a.ID), string(b.ID))
}

// checked checks a material against the schema of its type, and returns the fields to keep. The type must be one that a user may enter
// now (credentialRegistry.enterable): the host knows its schema and a plugin that runs takes it. The encoded record must fit the store.
func (s *StoredCredentials) checked(typeID string, material credential.Material) ([]storedField, error) {
	schema, ok := s.types().enterable(typeID)
	if !ok {
		return nil, invalidCredential(StoredReasonType, "")
	}
	fields, err := checkCredentialMaterial(schema, material)
	if err != nil {
		return nil, err
	}
	if storedSecretSize(fields) > credentialstore.MaxSecretBytes {
		return nil, invalidCredential(StoredReasonTooLarge, "")
	}
	return fields, nil
}

// validCredentialLabel says whether the text is a label: 1 to 256 bytes of printable UTF-8, as the SDK admits a label.
func validCredentialLabel(label string) bool {
	if label == "" || len(label) > maxStoredLabelBytes || !utf8.ValidString(label) {
		return false
	}
	return !strings.ContainsFunc(label, func(r rune) bool { return !unicode.IsPrint(r) })
}

// storedFailure is the error of the API for a failure of the door, of the store or of the context: the context's own
// class, a typed error of this file, or a CredentialsUnavailableError with a fixed reason. None of them carries the text of
// what failed.
func storedFailure(err error) error {
	var invalid *CredentialInvalidError
	var unavailable *CredentialsUnavailableError
	switch {
	case errors.As(err, &invalid), errors.As(err, &unavailable), errors.Is(err, ErrCredentialPluginNotBound):
		return err
	case errors.Is(err, ErrRemovalListUnusable):
		return ErrRemovalListUnusable
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, credentialstore.ErrNotFound):
		return ErrCredentialNotFound
	case errors.Is(err, credentialstore.ErrInvalid):
		return invalidCredential(StoredReasonArgument, "")
	case errors.Is(err, credentialstore.ErrTooLarge):
		return invalidCredential(StoredReasonTooLarge, "")
	case errors.Is(err, credentialstore.ErrStoreFull):
		return ErrCredentialLimit
	default:
		return &CredentialsUnavailableError{Reason: unavailableReason(err), Advice: keycustody.Advice(err)}
	}
}

// unavailableReason is the fixed code of why the door or the store could not be used.
func unavailableReason(err error) StoredReason {
	switch {
	case errors.Is(err, ErrErasureOwed):
		return StoredReasonErasureOwed
	case errors.Is(err, ErrOwedListUnreadable):
		return StoredReasonOwedListUnreadable
	case errors.Is(err, ErrLegacyCredentialRecords):
		return StoredReasonLegacyRecords
	case errors.Is(err, credentialstore.ErrCustodyLocked):
		return StoredReasonCustodyLocked
	case errors.Is(err, credentialstore.ErrNoCustody):
		return StoredReasonNoCustody
	case errors.Is(err, credentialstore.ErrKeyMissing):
		return StoredReasonKeyMissing
	case errors.Is(err, credentialstore.ErrKindMismatch):
		return StoredReasonKindMismatch
	case errors.Is(err, credentialstore.ErrDamaged):
		return StoredReasonDamaged
	case errors.Is(err, credentialstore.ErrUnsupportedVersion):
		return StoredReasonUnsupportedVersion
	case errors.Is(err, credentialstore.ErrRecordDamaged), errors.Is(err, errStoredUnreadable):
		return StoredReasonRecordUnreadable
	case errors.Is(err, credentialstore.ErrIO), errors.Is(err, credentialstore.ErrCommitIncomplete):
		return StoredReasonIO
	default:
		return StoredReasonUnavailable
	}
}

// taken says whether the store has a record under the id, which Create does not make another credential under.
func (s *StoredCredentials) taken(ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID) (bool, error) {
	record, err := view.Get(ctx, string(id))
	if errors.Is(err, credentialstore.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	record.Wipe()
	return true, nil
}

// fetch reads the host's record of a credential. A record of another kind is not a credential's, and is not found, and neither is a lease
// of the lease journal.
func (s *StoredCredentials) fetch(ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID) (credentialstore.Record, error) {
	record, err := view.Get(ctx, string(id))
	if err != nil {
		return credentialstore.Record{}, err
	}
	if _, journaled := decodeJournalMeta(record.Kind, record.Meta); record.Kind != credentialstore.KindCredential || journaled {
		record.Wipe()
		return credentialstore.Record{}, credentialstore.ErrNotFound
	}
	return record, nil
}

// load reads the credential, which the caller wipes. A record that is not there, or is the recipe of a credential that a plugin issues
// (credential_issued.go), which holds no material to read or replace and no label that this changes, is credentialstore.ErrNotFound; one
// that is not in the layout above is errStoredUnreadable.
func (s *StoredCredentials) load(ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID) (*storedCredential, error) {
	record, err := s.fetch(ctx, view, id)
	if err != nil {
		return nil, err
	}
	if _, issued := decodeIssuedMeta(record.Kind, record.Meta); issued {
		record.Wipe()
		return nil, credentialstore.ErrNotFound
	}
	return decodeStored(record)
}

// write puts the record of a credential in the store, and returns nil only when the store has it and owes nothing. A change that
// the store answers with ErrCommitIncomplete is in the store: write returns ErrCredentialCommitIncomplete for it, and nothing needs
// to be read to know it. A write that failed with a failure that does not say whether it was made (the store's ErrIO) is read
// back, and is a write that was made when the record is the one that was written: a change is told to a watcher only when the
// store has it.
func (s *StoredCredentials) write(
	ctx context.Context, view *OwnerRecords, id credentialhost.CredentialID, meta storedMeta, handle []byte, fields []storedField,
) error {
	secret := encodeStoredSecret(handle, fields)
	record := credentialstore.Record{
		ID: string(id), Owner: "", Kind: credentialstore.KindCredential, Meta: encodeStoredMeta(meta), Updated: time.Time{},
	}.WithSecret(secret)
	defer record.Wipe()
	err := owesSteps(view.Put(ctx, record))
	if !errors.Is(err, credentialstore.ErrIO) {
		return err
	}
	back, readErr := s.load(ctx, view, id)
	if readErr != nil {
		return err
	}
	defer back.wipe()
	if back.meta.revision == meta.revision && back.meta.label == meta.label &&
		bytes.Equal(back.handle, handle) {
		return nil
	}
	return err
}

// owesSteps is what this package answers to the store's answer err to a change: ErrCredentialCommitIncomplete for a change that is
// made and whose last steps are owed, and err itself for any other.
func owesSteps(err error) error {
	if errors.Is(err, credentialstore.ErrCommitIncomplete) {
		return ErrCredentialCommitIncomplete
	}
	return err
}

// made says whether a change is in the store, whatever else is owed: its answer is nil or ErrCredentialCommitIncomplete.
func made(err error) bool { return err == nil || errors.Is(err, ErrCredentialCommitIncomplete) }

// newStoredHandle returns the handle of the lease of one revision of the material: random, and not a reference.
func newStoredHandle() []byte {
	handle := make([]byte, storedHandleBytes)
	_, _ = rand.Read(handle) // Read never returns an error and always fills the slice.
	return handle
}

// fieldsOf returns the fields of a material in the order of their names. The values are not copies.
func fieldsOf(material credential.Material) []storedField {
	fields := make([]storedField, 0, len(material))
	for name, value := range material {
		fields = append(fields, storedField{name: name, value: value})
	}
	slices.SortFunc(fields, func(a, b storedField) int { return strings.Compare(a.name, b.name) })
	return fields
}

// encodeStoredMeta is the meta of the record of a credential.
func encodeStoredMeta(meta storedMeta) map[string]string {
	return map[string]string{
		storedMetaFormat:   storedFormat,
		storedMetaType:     meta.typeID,
		storedMetaLabel:    meta.label,
		storedMetaCreated:  meta.created.UTC().Format(time.RFC3339Nano),
		storedMetaRevision: strconv.FormatUint(meta.revision, 10),
	}
}

// decodeStoredMeta reads the meta of a record, and is strict: it is the meta that encodeStoredMeta makes, and nothing else is.
func decodeStoredMeta(kind credentialstore.Kind, meta map[string]string) (storedMeta, bool) {
	var none storedMeta
	if kind != credentialstore.KindCredential || len(meta) != storedMetaEntries || meta[storedMetaFormat] != storedFormat {
		return none, false
	}
	created, err := time.Parse(time.RFC3339Nano, meta[storedMetaCreated])
	if err != nil || created.UTC().Format(time.RFC3339Nano) != meta[storedMetaCreated] {
		return none, false
	}
	revision, err := strconv.ParseUint(meta[storedMetaRevision], 10, 64)
	if err != nil || revision == 0 || revision == math.MaxUint64 || strconv.FormatUint(revision, 10) != meta[storedMetaRevision] {
		return none, false
	}
	decoded := storedMeta{
		typeID: meta[storedMetaType], label: meta[storedMetaLabel], created: created.UTC(), revision: revision,
	}
	if decoded.typeID == "" || len(decoded.typeID) > maxStoredTypeBytes || !validCredentialLabel(decoded.label) {
		return none, false
	}
	return decoded, true
}

// storedSecretSize is the size of the secret of a credential that has these fields.
func storedSecretSize(fields []storedField) int {
	size := storedLenSize8 + storedLenSize8 + storedHandleBytes + storedLenSize8
	for _, field := range fields {
		size += storedLenSize8 + len(field.name) + storedLenSize32 + len(field.value)
	}
	return size
}

// encodeStoredSecret is the secret of a credential: its handle and its fields, which must be in the order of their names.
func encodeStoredSecret(handle []byte, fields []storedField) []byte {
	out := make([]byte, 0, storedSecretSize(fields))
	out = append(out, storedSecretLayout, byte(len(handle))) //nolint:gosec // G115: the handle is storedHandleBytes long.
	out = append(out, handle...)
	out = append(out, byte(len(fields))) //nolint:gosec // G115: a material has at most maxMaterialFields fields.
	for _, field := range fields {
		out = append(out, byte(len(field.name))) //nolint:gosec // G115: a name has at most maxStoredNameBytes bytes.
		out = append(out, field.name...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(field.value))) //nolint:gosec // G115: a value has at most maxMaterialFieldBytes bytes.
		out = append(out, field.value...)
	}
	return out
}

// storedCursor reads a byte slice from the front. A read past the end sets bad and gives nothing, so that a parser checks once
// after reading a run of fields.
type storedCursor struct {
	b   []byte
	bad bool
}

func (c *storedCursor) take(n int) []byte {
	if c.bad || n < 0 || n > len(c.b) {
		c.bad = true
		return nil
	}
	taken := c.b[:n:n]
	c.b = c.b[n:]
	return taken
}

func (c *storedCursor) u8() int {
	if b := c.take(storedLenSize8); len(b) == storedLenSize8 {
		return int(b[0])
	}
	return 0
}

func (c *storedCursor) u32() int {
	if b := c.take(storedLenSize32); len(b) == storedLenSize32 {
		return int(binary.BigEndian.Uint32(b))
	}
	return 0
}

// decodeStoredSecret reads the secret of a credential, and is strict: it is a secret that encodeStoredSecret could have made,
// and nothing else is. The handle and the values it returns are views of the secret, and the secret is not to be wiped until
// they are done with.
func decodeStoredSecret(secret []byte) ([]byte, credential.Material, bool) {
	cur := storedCursor{b: secret, bad: false}
	if cur.u8() != int(storedSecretLayout) {
		return nil, nil, false
	}
	handle := cur.take(cur.u8())
	count := cur.u8()
	if cur.bad || len(handle) != storedHandleBytes || count > maxMaterialFields {
		return nil, nil, false
	}
	material := make(credential.Material, count)
	previous := ""
	for range count {
		name := string(cur.take(cur.u8()))
		value := cur.take(cur.u32())
		if cur.bad || name == "" || len(name) > maxStoredNameBytes || (len(material) > 0 && name <= previous) ||
			len(value) == 0 || len(value) > maxMaterialFieldBytes {
			return nil, nil, false
		}
		previous = name
		material[name] = value
	}
	if cur.bad || len(cur.b) != 0 {
		return nil, nil, false
	}
	return handle, material, true
}

// decodeStored reads a record of a credential. It takes the record over: it wipes it when the record is not in the layout above,
// and otherwise the credential holds it, and wipe wipes it.
func decodeStored(record credentialstore.Record) (*storedCredential, error) {
	meta, ok := decodeStoredMeta(record.Kind, record.Meta)
	if !ok {
		record.Wipe()
		return nil, errStoredUnreadable
	}
	handle, material, ok := decodeStoredSecret(record.Secret())
	if !ok {
		record.Wipe()
		return nil, errStoredUnreadable
	}
	return &storedCredential{
		protectedValue: protectedValue{}, id: credentialhost.CredentialID(record.ID), meta: meta, updated: record.Updated,
		handle: handle, material: material, record: record,
	}, nil
}
