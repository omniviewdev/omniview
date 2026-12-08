package devcontrol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"
)

// CredentialEraseEverything is what a reset of the credential store must name to erase anything: the word that the host's credential
// service requires (plugin.CredentialStoreEraseEverything), which this package cannot import. A test of the host adapter holds the two equal.
const CredentialEraseEverything = "every-stored-credential-and-binding-of-every-plugin" //nolint:gosec // G101: what a person names to ask for the reset, not a credential.

// The two words that say when a change of a binding takes effect, as the host's credential service takes them.
const (
	CredentialApplyNow       = "now"
	CredentialApplyNextStart = "next-start"
)

// ErrCredentialsUnavailable is what every credential operation answers when the host gave control no credential service.
var ErrCredentialsUnavailable = errors.New("devcontrol: no credential service")

// CredentialError is a refusal of the host's credential service as control tells it: the service's own stable code and its sentence, which
// the service keeps free of anything that a user entered, of paths and of the text of a failure. It wraps nothing, so no text of a cause
// reaches the diagnostics that a failed operation keeps.
type CredentialError struct {
	Code    string
	Message string
}

func (e *CredentialError) Error() string { return e.Message }

// CredentialMaterial is the text of each field of a credential, by the name of the field, on its way from the command that read it to the
// credential service. Every rendering of it other than its JSON form, which is the wire form, is a fixed word, so that a print or a log of
// a value that holds it cannot show it.
type CredentialMaterial map[string]string

const redactedMaterial = "[REDACTED]"

func (CredentialMaterial) String() string   { return redactedMaterial }
func (CredentialMaterial) GoString() string { return redactedMaterial }

func (CredentialMaterial) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redactedMaterial) }

func (CredentialMaterial) LogValue() slog.Value { return slog.StringValue(redactedMaterial) }

// Credentials is the host's credential service as control reaches it. Each method is the one method of the service that its name says, with
// that method's validation, and answers what the method answers, which control encodes as it is: metadata, ids and fixed codes, never
// material. A refusal is a *CredentialError. The audit allowlist classifies the service for the Wails page and is not involved: control is
// reached only through the private bearer token of a development instance.
type Credentials interface {
	StoreStatus(context.Context) (any, error)
	Declarations(context.Context, CredentialPluginParams) (any, error)
	List(context.Context, CredentialPluginParams) (any, error)
	Create(context.Context, CredentialCreateParams) (any, error)
	Replace(context.Context, CredentialReplaceParams) (any, error)
	Rename(context.Context, CredentialRenameParams) (any, error)
	Delete(context.Context, CredentialDeleteParams) (any, error)
	Bindings(context.Context, CredentialBindingsParams) (any, error)
	Bind(context.Context, CredentialBindParams) (any, error)
	Unbind(context.Context, CredentialUnbindParams) (any, error)
	Reset(context.Context, CredentialResetParams) (any, error)
}

// CredentialPluginParams addresses what one plugin declares or has stored.
type CredentialPluginParams struct {
	PluginID string `json:"pluginID"`
}

// CredentialCreateParams is a credential to keep: one of the types that the plugin declares, a label and the text of the type's fields.
type CredentialCreateParams struct {
	PluginID string             `json:"pluginID"`
	Type     string             `json:"type"`
	Label    string             `json:"label"`
	Material CredentialMaterial `json:"material"`
}

// CredentialReplaceParams is the new text of the fields of a stored credential.
type CredentialReplaceParams struct {
	PluginID     string             `json:"pluginID"`
	CredentialID string             `json:"credentialID"`
	Material     CredentialMaterial `json:"material"`
}

// CredentialRenameParams is the new label of a stored credential.
type CredentialRenameParams struct {
	PluginID     string `json:"pluginID"`
	CredentialID string `json:"credentialID"`
	Label        string `json:"label"`
}

// CredentialDeleteParams names a stored credential to remove.
type CredentialDeleteParams struct {
	PluginID     string `json:"pluginID"`
	CredentialID string `json:"credentialID"`
}

// CredentialBindingsParams asks for the bindings of a plugin, or of one of its connections when ConnectionID is not empty.
type CredentialBindingsParams struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
}

// CredentialBindParams binds a stored credential to a slot of a plugin's connection. Apply is CredentialApplyNow or
// CredentialApplyNextStart, and the service refuses any other.
type CredentialBindParams struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Slot         string `json:"slot"`
	CredentialID string `json:"credentialID"`
	Apply        string `json:"apply"`
}

// CredentialUnbindParams binds a slot of a plugin's connection to nothing.
type CredentialUnbindParams struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Slot         string `json:"slot"`
	Apply        string `json:"apply"`
}

// CredentialResetParams asks for the reset of the credential store; Erase must be CredentialEraseEverything.
type CredentialResetParams struct {
	Erase string `json:"erase"`
}

// The answers of the service as a client reads them, with the fields that a client prints. A test of the host adapter holds each of them to
// the type of the service that it stands for.

// CredentialStoreStatus is whether a credential can be entered now.
type CredentialStoreStatus struct {
	Usable   bool   `json:"usable"`
	Reason   string `json:"reason"`
	Recovery string `json:"recovery"`
}

// CredentialInfo is a stored credential without its material.
type CredentialInfo struct {
	ID       string    `json:"id"`
	Plugin   string    `json:"plugin"`
	Type     string    `json:"type"`
	Label    string    `json:"label"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	Revision uint64    `json:"revision"`
	Status   string    `json:"status"`
}

// CredentialFieldDeclaration is one field of a credential type that a user enters.
type CredentialFieldDeclaration struct {
	Name      string `json:"name"`
	Secret    bool   `json:"secret"`
	Required  bool   `json:"required"`
	Format    string `json:"format"`
	Multiline bool   `json:"multiline"`
	MaxBytes  int    `json:"maxBytes"`
}

// CredentialTypeDeclaration is a credential type that a user may enter for a plugin.
type CredentialTypeDeclaration struct {
	ID     string                       `json:"id"`
	Fields []CredentialFieldDeclaration `json:"fields"`
}

// CredentialSlotDeclaration is a slot of a plugin's connections and the types that it takes.
type CredentialSlotDeclaration struct {
	Name    string   `json:"name"`
	Accepts []string `json:"accepts"`
}

// CredentialDeclarations is what a plugin declares of credentials and slots; Reason says why there are none when there are none.
type CredentialDeclarations struct {
	Plugin        string                      `json:"plugin"`
	Reason        string                      `json:"reason"`
	MaxLabelBytes int                         `json:"maxLabelBytes"`
	Types         []CredentialTypeDeclaration `json:"types"`
	Slots         []CredentialSlotDeclaration `json:"slots"`
}

// CredentialBinding is a binding as it is listed.
type CredentialBinding struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Slot       string `json:"slot"`
	Credential string `json:"credential"`
	Exists     bool   `json:"exists"`
	Status     string `json:"status"`
	Damaged    bool   `json:"damaged"`
}

// CredentialRestartFailure is how the start that a change of a binding asked for failed.
type CredentialRestartFailure struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Code   string `json:"code"`
}

// CredentialBindingResult is what a change of a binding came to.
type CredentialBindingResult struct {
	Result           string                    `json:"result"`
	StoppedMeanwhile bool                      `json:"stoppedMeanwhile"`
	Restart          *CredentialRestartFailure `json:"restart,omitempty"`
}

// The exit statuses that the refusals of the credential service map to (docs/development-control.md).
const (
	credentialInvalidExit = 2
	credentialMissingExit = 3
	credentialFailureExit = 5
	credentialTimeoutExit = 7
)

// credentialExit is the exit status of a refusal of the credential service, from the code that the service gives it: the class of the
// refusal as the service's own table of words says it (credential_service_errors.go). A refusal that is not a mistake of the caller or a
// missing thing is a failure of what the service depends on. A host that has no credential service has none to find, which is a missing thing.
func credentialExit(code string) int {
	switch code {
	case "CREDENTIAL_TYPE_INVALID", "CREDENTIAL_LABEL_INVALID", "CREDENTIAL_TOO_MANY_FIELDS", "CREDENTIAL_FIELD_UNKNOWN",
		"CREDENTIAL_FIELD_MISSING", "CREDENTIAL_FIELD_TOO_LARGE", "CREDENTIAL_TOO_LARGE", "CREDENTIAL_ARGUMENT_INVALID",
		"CREDENTIAL_BINDING_CONNECTION_INVALID", "CREDENTIAL_BINDING_SLOT_UNKNOWN", "CREDENTIAL_BINDING_TYPE_MISMATCH",
		"CREDENTIAL_BINDING_TOO_MANY_SLOTS", "CREDENTIAL_BINDING_APPLY_INVALID", "CREDENTIAL_RESET_NOT_CONFIRMED",
		"CREDENTIAL_ISSUER_INVALID", "CREDENTIAL_CANDIDATE_INVALID", "CREDENTIAL_ISSUED_ARGUMENT_INVALID", "CREDENTIAL_LEASE_CAP_INVALID":
		return credentialInvalidExit
	case "CREDENTIAL_NOT_FOUND", "CREDENTIAL_PLUGIN_NOT_BOUND", "CREDENTIAL_ISSUER_NOT_RUNNING", "credentials_unavailable":
		return credentialMissingExit
	case "CREDENTIAL_TIMEOUT":
		return credentialTimeoutExit
	default:
		return credentialFailureExit
	}
}
