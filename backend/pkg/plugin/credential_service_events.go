package plugin

import (
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// The events of the credential service (credential_service.go): what a window that lists credentials, bindings or the state of the
// store needs to be told to read them again. Each carries ids and fixed codes, and never material, a label, a lease handle or a
// reference: a window that is told one reads what it needs through the service, as it reads anything else.
const (
	// EventCredentialChanged is told when a stored credential is made, replaced, renamed, deleted or marked as needing attention,
	// by whoever did it: a window, or the plugin whose lease the target rejected. It is told when a credential that a plugin issues is
	// made or deleted as well: where its lease stands is EventCredentialLeaseChanged's.
	EventCredentialChanged = "credential/changed" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialBindingChanged is told when a binding of a plugin's connection is set or cleared through the service, and when a
	// call that asked for a binding that was saved already to apply now has the connection started again on it.
	EventCredentialBindingChanged = "credential/binding_changed" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialStoreStatusChanged is told when the state of the credential store, as GetCredentialStoreStatus says it, is not
	// what the service last said of it. The host learns of a change when it uses the store (and when a window asks), so a store that
	// becomes usable or unusable between two uses is told at the next one.
	EventCredentialStoreStatusChanged = "credential/store_status_changed" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialStoreReset is told when a reset of the credential store began, whether it finished or not: every stored credential
	// and binding of every plugin may be gone, and every list that a window holds of them is stale. It carries nothing; a window reads
	// the lists and the status again through the service.
	EventCredentialStoreReset = "credential/store_reset" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialLeaseChanged is told when where the lease of a credential that a plugin issues stands may have changed: the host
	// asked the issuer for the first lease of it, a lease was made, renewed, withdrawn or reached its expiry, an attempt failed, the
	// credential needs attention or was reset, or the host dropped it after ten minutes with no use. It carries the plugin id and the
	// credential id, and a window reads the list again (ListCredentials). It is not told when a renewal begins or ends, which is not a
	// change of the lease, and a credential whose state changed more than once before it was told is told once.
	EventCredentialLeaseChanged = "credential/lease_changed" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialRevocationChanged is told when the entry of a lease of an issuer that revokes may have changed: the host wrote the lease
	// down, stopped using it, asked the issuer to revoke it, or settled it. It carries the entry's ID only, which is no secret, and a window
	// reads the list again (ListCredentialRevocations).
	EventCredentialRevocationChanged = "credential/revocation_changed" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialSignInPrompted is told when a sign-in of a connection presents a challenge (credential_signin.go): the address that
	// the host opened in the system's browser and the code to compare or to type there, for the window's sign-in dialog. It carries a
	// SignInPrompt, and is told to no remote browser.
	EventCredentialSignInPrompted = "credential/sign_in_prompted" //nolint:gosec // G101: the name of an event, not a credential.
	// EventCredentialSignInEnded is told when a sign-in of a connection is over, however it ended, so that every window takes its dialog
	// down. It carries a SignInEnded.
	EventCredentialSignInEnded = "credential/sign_in_ended" //nolint:gosec // G101: the name of an event, not a credential.
)

// CredentialChangeKind says what was done to a stored credential.
type CredentialChangeKind string

const (
	// CredentialChangeCreated: a credential was made.
	CredentialChangeCreated CredentialChangeKind = "created"
	// CredentialChangeReplaced: the material of a credential was replaced, and its revision grew. A credential that needed attention
	// is ready again.
	CredentialChangeReplaced CredentialChangeKind = "replaced"
	// CredentialChangeRenamed: a credential was given another label.
	CredentialChangeRenamed CredentialChangeKind = "renamed"
	// CredentialChangeDeleted: a credential was removed. A binding that names it is dangling.
	CredentialChangeDeleted CredentialChangeKind = "deleted"
	// CredentialChangeNeedsAttention: the plugin reported that the target rejected the credential, and the host marked it as needing
	// attention: it is not served until the user replaces its material.
	CredentialChangeNeedsAttention CredentialChangeKind = "needs-attention"
)

// CredentialChangedPayload is sent with EventCredentialChanged.
type CredentialChangedPayload struct {
	CredentialID credentialhost.CredentialID `json:"credentialID"`
	Change       CredentialChangeKind        `json:"change"`
}

// BindingChangeKind says what was done to a binding.
type BindingChangeKind string

const (
	// BindingChangeSet: a slot of a connection was bound to a credential, in place of the one it was bound to.
	BindingChangeSet BindingChangeKind = "set"
	// BindingChangeCleared: a slot of a connection was bound to nothing.
	BindingChangeCleared BindingChangeKind = "cleared"
)

// CredentialBindingChangedPayload is sent with EventCredentialBindingChanged.
type CredentialBindingChangedPayload struct {
	PluginID     string            `json:"pluginID"`
	ConnectionID string            `json:"connectionID"`
	Slot         string            `json:"slot"`
	Change       BindingChangeKind `json:"change"`
}

// CredentialLeaseChangedPayload is sent with EventCredentialLeaseChanged.
type CredentialLeaseChangedPayload struct {
	PluginID     string                      `json:"pluginID"`
	CredentialID credentialhost.CredentialID `json:"credentialID"`
}
