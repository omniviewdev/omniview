package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The types of the credential service (credential_service.go): what the frontend is given, and the one thing it gives that is
// secret. Nothing here that the frontend is given has a field that could hold material, a lease handle, a reference or a key,
// and the one type that carries material renders as a fixed word in every way that the host could print or encode it.

// CredentialMaterial is the text that a user entered for each field of a credential type, by the name of the field: what
// CreateCredential and ReplaceCredentialMaterial are given, and the only secret that the service takes. It is kept, encrypted, and
// never returned, logged, sent in an event or put in an error.
//
// It has no field that anything outside this file can reach, and renders as a fixed word whatever prints or encodes it (every verb of
// fmt, JSON, text and the structured loggers), so that a request that holds it cannot be logged by accident: a log line that is
// given a request, a panic that prints one and a trace attribute show the word. A library that dumps a value by reflection, and does not
// call its methods (testify's diff of two values that a test compared and found different), shows what it holds, so a test does not
// compare values that hold material. Its JSON form on the wire, which the frontend writes, is one object of text values,
// {"token": "..."}, and the type decodes it and nothing else (UnmarshalJSON says no more of a failure than that it is not such an
// object).
//
// What it cannot do, and nothing in Go can: Wails writes the arguments of every call that it binds to its own log at the debug
// level, as the page sent them, before this type sees them (docs/development-audit-gateway.md, "What is not covered"). The host
// never sets the level of that log (backend/host leaves application.Options.LogLevel and Logger alone), and a test fails when it does.
// That log writes the result of a call as well as its arguments, so the guard has a second reason (B-34): a value that must not outlive the
// press that asked for it, such as the key of a Secret that the page reveals through callAction (packages/omniviewdev-runtime/src/ui/callAction.ts),
// is in the result of the binding call that carries it, though no type of this file holds it.
type CredentialMaterial struct {
	protectedValue
	values map[string]string
}

// UnmarshalJSON reads an object of text values, as the page writes one.
func (m *CredentialMaterial) UnmarshalJSON(data []byte) error {
	var values map[string]string
	if err := json.Unmarshal(data, &values); err != nil {
		// The error of the decoder names what it found where it expected something else, which is the material.
		return errCredentialMaterialShape
	}
	m.values = values
	return nil
}

// errCredentialMaterialShape is all that is said of material that is not an object of text values.
var errCredentialMaterialShape = errors.New("plugin: the credential material is not an object of text values")

// copies returns the values as a material of byte slices that are the caller's own, and what wipes them. The strings that the
// page's JSON was decoded into cannot be wiped, and this does not pretend to: it keeps the host's own copies from outliving the
// call.
func (m CredentialMaterial) copies() (credential.Material, func()) {
	material := make(credential.Material, len(m.values))
	for name, value := range m.values {
		material[name] = []byte(value)
	}
	return material, func() {
		for _, value := range material {
			clear(value)
		}
	}
}

// CreateCredentialRequest is what a user enters to keep a credential for a plugin: one of the types that the plugin's
// declarations list for entry by hand (GetCredentialDeclarations), the user's name for it, and the text of the type's fields.
type CreateCredentialRequest struct {
	// Type is the ID of one of the types that GetCredentialDeclarations lists.
	Type string `json:"type"`
	// Label is the user's name for the credential: 1 to 256 bytes of printable text.
	Label string `json:"label"`
	// Material is the text of each field of the type, by the name of the field. It is never returned.
	Material CredentialMaterial `json:"material"`
}

// StoreRecovery says what ends a credential store that cannot be used.
type StoreRecovery string

const (
	// StoreRecoveryNone: nothing is wrong. The store is usable.
	StoreRecoveryNone StoreRecovery = "none"
	// StoreRecoveryRetry: the cause can end without anything that Omniview does or asks of the user (a keychain that is locked and
	// is unlocked, one that did not answer), so that trying again later is right.
	StoreRecoveryRetry StoreRecovery = "retry"
	// StoreRecoveryUser: nothing ends it but a person (a build with no keychain, a key that is gone, a file that is damaged or
	// too new): trying again does not help. The reset of the store (ResetCredentialStore) ends the ones that the store's own files
	// cause, at the price of every stored credential and binding; it does not give a build a keychain that it has not.
	StoreRecoveryUser StoreRecovery = "user"
)

// CredentialStoreStatus is whether credentials can be kept now, as a user needs to be told. Reason is one of the StoredReason codes of
// the store's refusals, and is the same code that the refusals of the service name; it is empty while the store is usable.
type CredentialStoreStatus struct {
	// Usable says whether a credential can be entered: the store can be read and written, and has a key custody to make a key in.
	// A store that is Usable has nothing in it until a user enters the first credential, and until then no file of it exists.
	Usable bool `json:"usable"`
	// Reason is why the store cannot be used, and is empty when it can.
	Reason StoredReason `json:"reason"`
	// Recovery says whether the cause clears by itself (retry) or needs a person (user), and is none when the store is usable.
	Recovery StoreRecovery `json:"recovery"`
	// Advice is what the keystore of the platform says is missing while the store cannot be used, a fixed sentence for a person,
	// or empty. It is told in place of the words of the reason.
	Advice string `json:"advice,omitempty"`
	// Unrevoked and UnrevokedUntil are told only by the answer of ResetCredentialStore, and are empty in every other status: how many leases of
	// issuers that revoke the host could not confirm revoked before it erased the store, which are no longer recorded and which nothing asks
	// the issuer to revoke, and the latest instant that one of them can be valid at its service (nothing, when none is known). Unrevocable and
	// UnrevocableUntil are the same of the leases that could never be revoked (the issuer states that it cannot revoke them, or the host gave
	// up on them), which Unrevoked does not count: they can be valid until they expire all the same.
	Unrevoked        int        `json:"unrevoked,omitempty"`
	UnrevokedUntil   *time.Time `json:"unrevokedUntil,omitempty"`
	Unrevocable      int        `json:"unrevocable,omitempty"`
	UnrevocableUntil *time.Time `json:"unrevocableUntil,omitempty"`
}

// CredentialStoreErasure is what a person asks ResetCredentialStore to erase. It has one value, which names all of it, so that a call
// that does not name it, in whatever way, erases nothing: the reset is not something that a default or a wrong argument can ask for.
type CredentialStoreErasure string

const (
	// CredentialStoreEraseEverything is the only value that ResetCredentialStore accepts: every stored credential and every binding
	// of every plugin on this installation, and the files that the host keeps beside the store for them. Anything else is refused with
	// CREDENTIAL_RESET_NOT_CONFIRMED, and erases nothing.
	CredentialStoreEraseEverything CredentialStoreErasure = "every-stored-credential-and-binding-of-every-plugin" //nolint:gosec // G101: what a person names to ask for the reset, not a credential.
)

// DeclarationsReason says why a plugin has no declarations to show.
type DeclarationsReason string

const (
	// DeclarationsKnown: the plugin's declarations are the ones listed. The reason is empty.
	DeclarationsKnown DeclarationsReason = ""
	// DeclarationsNotLoaded: the plugin is not running with a credential bind, so that what it declares is not known now: it is not
	// installed or not loaded, or it declares the credential capability and its bind was lost or is not made yet.
	DeclarationsNotLoaded DeclarationsReason = "not-loaded"
	// DeclarationsNone: the plugin is bound, or does not declare the credential capability, and declares no type that a user may
	// enter and no slot.
	DeclarationsNone DeclarationsReason = "declares-nothing"
)

// CredentialChoice is one value that a person may pick for a field, and the name that a form shows for it: a hint for a control, never
// a check (the host checks no value against it).
type CredentialChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// CredentialFieldGroup is a section of the form of a type: the name that its fields give in CredentialFieldDeclaration.Group, the
// heading that a form shows, and whether it shows the section folded.
type CredentialFieldGroup struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Collapsed bool   `json:"collapsed"`
}

// CredentialFieldDeclaration is one field of a credential type that a user enters, with everything a form needs of it.
//
// Label, Help, Placeholder, Group, Default, Order and Choices are the field's presentation: what a form shows for it, in the words of the
// type's owner (CredentialTypeDeclaration.Origin). Each is empty when the owner states none, so that a form falls back to its own words,
// and none is part of the material. A Placeholder is an example, never a value: a form does not submit or copy it. A secret or multiline
// field has no Default and no Choices: the SDK refuses to declare them for one, and the host never tells them.
type CredentialFieldDeclaration struct {
	// Name is the name of the field in the material.
	Name string `json:"name"`
	// Secret says that the value is secret: a form hides it.
	Secret bool `json:"secret"`
	// Required says that the type needs a value for the field.
	Required bool `json:"required"`
	// Format is the SDK's identifier of what the value is ("bearer-token", "pem-private-key", "text"), or empty when the type
	// states none. It is a hint for a form and for a check on the way in; the host does not check it.
	Format string `json:"format"`
	// Multiline says that a form should take several lines for the field.
	Multiline bool `json:"multiline"`
	// MaxBytes is the most bytes of value that the host keeps of one field.
	MaxBytes int `json:"maxBytes"`
	// Label is what a form calls the field, of at most 64 bytes.
	Label string `json:"label"`
	// Help is one line that says what to enter, of at most 256 bytes.
	Help string `json:"help"`
	// Placeholder is an example of a value, of at most 128 bytes.
	Placeholder string `json:"placeholder"`
	// Group is the name of the CredentialFieldGroup of the type that the field is shown in, or empty.
	Group string `json:"group"`
	// Default is the value that a form starts the field with, of at most 256 bytes.
	Default string `json:"default"`
	// Order, from 1 to 1000, puts the field before the fields of its group that have none, lowest first; the others follow in the order
	// in which they are listed. Zero is none.
	Order uint32 `json:"order"`
	// Choices are the values that a form lets a person pick from, at most 32, or none. The list is never nil.
	Choices []CredentialChoice `json:"choices"`
}

// CredentialTypeOrigin says whose words the presentation of a type is.
type CredentialTypeOrigin string

const (
	// CredentialTypeOriginCore: the type is one of the SDK's canonical types (the namespace "core"), and its presentation is the SDK's own
	// English, which no plugin can change.
	CredentialTypeOriginCore CredentialTypeOrigin = "core"
	// CredentialTypeOriginPlugin: the plugin declared the type, and what it says of it is the plugin's text, to be shown beside the plugin's
	// name.
	CredentialTypeOriginPlugin CredentialTypeOrigin = "plugin"
)

// CredentialTypeDeclaration is a credential type that a user may enter for a plugin, with the fields of its schema: those that it
// declares or inherits, merged as the SDK merges them, a field that it repeats keeping the presentation that it does not state.
//
// Title, Description, Category, Icon and Groups are the presentation of the type itself, which a type does not inherit: it names the
// type, and a subtype is another one. The text is plain (one line of printable UTF-8 with no angle bracket), which the SDK checked
// when the plugin declared it, and is shown, never read as markup. Each is empty when the owner states none.
type CredentialTypeDeclaration struct {
	// ID is the type's ID, which CreateCredentialRequest names.
	ID     string                       `json:"id"`
	Fields []CredentialFieldDeclaration `json:"fields"`
	// Origin says whose words the presentation is: the SDK's, for a canonical type, or the plugin's.
	Origin CredentialTypeOrigin `json:"origin"`
	// Owner is the plugin that declared the type, when Origin is CredentialTypeOriginPlugin, and is empty for a canonical type.
	Owner string `json:"owner"`
	// Title is what a person calls the type, of at most 64 bytes.
	Title string `json:"title"`
	// Description is one line that says what the type is for, of at most 256 bytes.
	Description string `json:"description"`
	// Category is one of the SDK's closed list ("token", "login", "certificate", "ssh", "cloud", "kubernetes", "database",
	// "source-control", "other"), or empty.
	Category string `json:"category"`
	// Icon is the ID of a glyph (lowercase letters, digits and single hyphens), which a form maps to a picture of its own: an ID it does
	// not know is no picture. It is never a URL or an image. It may be empty.
	Icon string `json:"icon"`
	// Groups are the sections of the form, in the order in which a form shows them: those of the type's base and its own, at most 8. The list
	// is never nil.
	Groups []CredentialFieldGroup `json:"groups"`
}

// CredentialSlotDeclaration is a slot that the plugin defines for each of its connections to be bound to a credential: the
// name that SetCredentialBinding names, and the IDs of the types that it takes, exactly. Title and Description, when the plugin states
// them, say in its words what the slot is for, and are empty otherwise.
type CredentialSlotDeclaration struct {
	// Name is the slot's ID.
	Name    string   `json:"name"`
	Accepts []string `json:"accepts"`
	// Title is what a person calls the slot, of at most 64 bytes.
	Title string `json:"title"`
	// Description is one line that says what the slot is for, of at most 256 bytes.
	Description string `json:"description"`
}

// CredentialDeclarations is what a plugin declares of the credentials that a user enters for it and of the slots of its
// connections, as the plugin's bind pinned it. A plugin that is not loaded or that declares nothing has none: Reason says which,
// and Types and Slots are empty. It is an answer, and not an error.
type CredentialDeclarations struct {
	Plugin string             `json:"plugin"`
	Reason DeclarationsReason `json:"reason"`
	// MaxLabelBytes is the longest label that the host keeps of a credential.
	MaxLabelBytes int                         `json:"maxLabelBytes"`
	Types         []CredentialTypeDeclaration `json:"types"`
	Slots         []CredentialSlotDeclaration `json:"slots"`
}

// BindingApplyMode says when a connection that is running takes a change of its bindings.
type BindingApplyMode string

const (
	// BindingApplyModeNextStart saves the change and leaves a connection that runs as it is.
	BindingApplyModeNextStart BindingApplyMode = "next-start"
	// BindingApplyModeNow saves the change and starts a connection that runs again at once, which stops it first. A binding that is
	// saved as asked already (one that was saved for the next start) starts a connection that runs on another set all the same.
	BindingApplyModeNow BindingApplyMode = "now"
)

// BindingResultKind says what became of the connection when a binding of it was set or cleared.
type BindingResultKind string

const (
	// BindingResultUnchanged: the binding was as asked already, and the connection was left as it was: nothing was written and
	// nothing was restarted.
	BindingResultUnchanged BindingResultKind = "unchanged"
	// BindingResultNextStart: the binding was saved, and the connection takes it when it is next started. The caller asked for that,
	// or the connection was not running, or the restart that the caller asked for was not made (Restart says why when it failed).
	BindingResultNextStart BindingResultKind = "next-start"
	// BindingResultRestarted: the connection was running, and was stopped and started again on the binding, which was new or was as
	// asked already while the connection ran on another set (a binding that was saved for the next start, or a change that was saved
	// for a caller that gave up). How that start ended is Restart.
	BindingResultRestarted BindingResultKind = "restarted"
)

// CredentialBindingResult is what a change of a binding that was accepted came to.
type CredentialBindingResult struct {
	Result BindingResultKind `json:"result"`
	// StoppedMeanwhile says that the caller asked for the connection to be started again, and that the host took it to be running
	// when the change was applied but no longer when the restart was due: a stop that a user asked for since, a crash of the plugin
	// and the retirement of the connection's profile all end the connection in between, and the host does not tell them apart. The
	// connection was not started again, and takes the binding when it is next started. It is only ever true with
	// BindingResultNextStart.
	StoppedMeanwhile bool `json:"stoppedMeanwhile"`
	// Restart is how the start that the change asked for failed, when it did: the host's own error, with its class and its sentence.
	// The binding is saved whatever it says.
	Restart *apperror.AppError `json:"restart,omitempty"`
}

// CredentialBindingView is a binding as it is listed: the ids of a plugin's connection, slot and credential, and what the host
// knows of the credential, so that a binding that names one that is gone can be seen. There is nothing in it that could carry a
// secret, a handle or a reference.
type CredentialBindingView struct {
	Plugin     string                      `json:"plugin"`
	Connection string                      `json:"connection"`
	Slot       string                      `json:"slot"`
	Credential credentialhost.CredentialID `json:"credential"`
	// Exists says whether the plugin has a stored credential with that ID. A binding whose credential does not exist is dangling:
	// the start of its connection is refused until the slot is bound to another credential or cleared.
	Exists bool `json:"exists"`
	// Status is the status of the credential that the binding names, and is empty when it does not exist.
	Status CredentialStatus `json:"status"`
	// Damaged says that the host's record of the connection's bindings fails authentication, so that nothing is known of what it
	// binds: the entry has the connection that the list asked for, no slot and no credential. The start of the connection is refused
	// until the record is removed, which ClearCredentialBinding of the connection does, whatever slot it is given; the connection is
	// then bound to nothing. A list that asked for every connection has no connection to give such an entry (a record is named by a
	// digest of its connection), and so nothing that clears it: it says that a record is damaged, and a list for the connection says
	// which.
	Damaged bool `json:"damaged"`
}

// The words of a value that is a secret or holds one, in every rendering, are those of protectedValue, which the stored
// credentials use.
var (
	_ fmt.Formatter  = CredentialMaterial{protectedValue: protectedValue{}, values: nil}
	_ slog.LogValuer = CredentialMaterial{protectedValue: protectedValue{}, values: nil}
	_ json.Marshaler = CredentialMaterial{protectedValue: protectedValue{}, values: nil}
)
