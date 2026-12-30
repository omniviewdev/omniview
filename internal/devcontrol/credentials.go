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
	List(context.Context) (any, error)
	Types(context.Context) (any, error)
	Uses(context.Context, CredentialUsesParams) (any, error)
	Revocations(context.Context) (any, error)
	Create(context.Context, CredentialCreateParams) (any, error)
	Replace(context.Context, CredentialReplaceParams) (any, error)
	Rename(context.Context, CredentialRenameParams) (any, error)
	Delete(context.Context, CredentialDeleteParams) (any, error)
	Bindings(context.Context, CredentialBindingsParams) (any, error)
	Bind(context.Context, CredentialBindParams) (any, error)
	Unbind(context.Context, CredentialUnbindParams) (any, error)
	Reset(context.Context, CredentialResetParams) (any, error)
	Issuers(context.Context) (any, error)
	Candidates(context.Context, CredentialCandidatesParams) (any, error)
	CreateIssued(context.Context, CredentialCreateIssuedParams) (any, error)
	ResetRecipe(context.Context, CredentialResetRecipeParams) (any, error)
}

// CredentialPluginParams addresses what one plugin declares.
type CredentialPluginParams struct {
	PluginID string `json:"pluginID"`
}

// CredentialUsesParams names a credential whose uses are asked for.
type CredentialUsesParams struct {
	CredentialID string `json:"credentialID"`
}

// CredentialCreateParams is a credential to keep: one of the types that credentials.types lists, a label and the text of the type's fields.
type CredentialCreateParams struct {
	Type     string             `json:"type"`
	Label    string             `json:"label"`
	Material CredentialMaterial `json:"material"`
}

// CredentialReplaceParams is the new text of the fields of a stored credential.
type CredentialReplaceParams struct {
	CredentialID string             `json:"credentialID"`
	Material     CredentialMaterial `json:"material"`
}

// CredentialRenameParams is the new label of a stored credential.
type CredentialRenameParams struct {
	CredentialID string `json:"credentialID"`
	Label        string `json:"label"`
}

// CredentialDeleteParams names a stored credential to remove.
type CredentialDeleteParams struct {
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

// CredentialCandidatesParams names an issuer of a plugin that runs, whose candidates are asked for.
type CredentialCandidatesParams struct {
	IssuerPlugin string `json:"issuerPlugin"`
	Issuer       string `json:"issuer"`
}

// CredentialIssuedParameters are what an issuer is asked for each time that it makes a lease of an issued credential: the key of one of
// the candidates that it offers, and the longest that a lease may live in seconds, where 0 is the host's default.
type CredentialIssuedParameters struct {
	Candidate       string `json:"candidate"`
	MaxLeaseSeconds int64  `json:"maxLeaseSeconds"`
}

// CredentialCreateIssuedParams is a credential that the issuer of a plugin makes: the issuer, what it is asked for, the values of the typed
// parameters that it declares, the credentials that fill the inputs that it declares (by the name of the input, each the ID of a credential
// of the host), and a label. Nothing is issued by it: the host asks the issuer for a lease when a connection that is bound to it starts.
// The values are settings and no secret, so they are plain text here, unlike material.
type CredentialCreateIssuedParams struct {
	IssuerPlugin     string                     `json:"issuerPlugin"`
	Issuer           string                     `json:"issuer"`
	Parameters       CredentialIssuedParameters `json:"parameters"`
	IssuerParameters map[string]string          `json:"issuerParameters,omitempty"`
	Inputs           map[string]string          `json:"inputs,omitempty"`
	Label            string                     `json:"label"`
}

// CredentialResetRecipeParams names an issued credential that the host stopped asking its issuer for.
type CredentialResetRecipeParams struct {
	CredentialID string `json:"credentialID"`
}

// The answers of the service as a client reads them, with the fields that a client prints. A test of the host adapter holds each of them to
// the type of the service that it stands for.

// CredentialStoreStatus is whether a credential can be entered now. The answer of a reset also says how many leases of issuers that revoke
// the host could not confirm revoked before it erased the store, which nothing records after it, and until when the last can be valid, and,
// apart from them, how many leases could never be revoked (the issuer cannot revoke them, or the host gave up on them) and until when the last
// of those can be valid.
type CredentialStoreStatus struct {
	Usable           bool       `json:"usable"`
	Reason           string     `json:"reason"`
	Recovery         string     `json:"recovery"`
	Advice           string     `json:"advice,omitempty"`
	Unrevoked        int        `json:"unrevoked,omitempty"`
	UnrevokedUntil   *time.Time `json:"unrevokedUntil,omitempty"`
	Unrevocable      int        `json:"unrevocable,omitempty"`
	UnrevocableUntil *time.Time `json:"unrevocableUntil,omitempty"`
}

// CredentialInfo is a credential of the host, entered or issued by a plugin, without its material. Kind says which, and Issued is there
// only for an issued one.
type CredentialInfo struct {
	ID       string              `json:"id"`
	Type     string              `json:"type"`
	Label    string              `json:"label"`
	Created  time.Time           `json:"created"`
	Updated  time.Time           `json:"updated"`
	Revision uint64              `json:"revision"`
	Status   string              `json:"status"`
	Kind     string              `json:"kind"`
	Issued   *CredentialIssuance `json:"issued,omitempty"`
}

// CredentialIssuance is what an issued credential has beyond what every credential has: its issuer, what the issuer is asked for, the values
// of the typed parameters that it was made with, the credentials that fill its inputs, and where its lease stands: as a whole, which is the
// one of the plugins that read it that needs a person most, and for each plugin that reads it.
type CredentialIssuance struct {
	IssuerPlugin     string                     `json:"issuerPlugin"`
	Issuer           string                     `json:"issuer"`
	Parameters       CredentialIssuedParameters `json:"parameters"`
	IssuerParameters map[string]string          `json:"issuerParameters"`
	Inputs           map[string]string          `json:"inputs"`
	Lease            CredentialLease            `json:"lease"`
	Leases           []CredentialConsumerLease  `json:"leases"`
}

// CredentialConsumerLease is where the lease of an issued credential stands for one plugin that reads it.
type CredentialConsumerLease struct {
	Plugin string          `json:"plugin"`
	Lease  CredentialLease `json:"lease"`
}

// CredentialUse is one place that a credential is used by a plugin: a binding of one of its connections (Kind "binding", with the
// connection and the slot) or an input of a recipe that it issues (Kind "input", with the recipe and the name of the input in Slot).
type CredentialUse struct {
	Kind       string `json:"kind"`
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Slot       string `json:"slot"`
	Recipe     string `json:"recipe"`
	Status     string `json:"status"`
}

// CredentialRevocation is a lease of an issuer that revokes, as the host's journal holds it: its entry's ID (the operation of the issue that made
// it), who made it and who it was served to, the recipe and its label, where it stands and why as fixed words, how many times the issuer was asked,
// and when. A time that is not set is the zero time. It holds nothing that the issuer gave.
type CredentialRevocation struct {
	ID           string    `json:"id"`
	IssuerPlugin string    `json:"issuerPlugin"`
	Issuer       string    `json:"issuer"`
	Consumer     string    `json:"consumer"`
	CredentialID string    `json:"credentialID"`
	Label        string    `json:"label"`
	Type         string    `json:"type"`
	State        string    `json:"state"`
	Cause        string    `json:"cause"`
	Reason       string    `json:"reason"`
	Attempts     int       `json:"attempts"`
	Created      time.Time `json:"created"`
	Ended        time.Time `json:"ended"`
	Last         time.Time `json:"last"`
	Next         time.Time `json:"next"`
	Settled      time.Time `json:"settled"`
	NotAfter     time.Time `json:"notAfter"`
}

// CredentialLease is where the lease of an issued credential stands: its state as a fixed word, when the lease that is served ends (absent
// while none is served), how the last attempt to make or renew one failed (empty when it did not), and the input that the wait is for
// (empty when it is for none).
type CredentialLease struct {
	State   string     `json:"state"`
	Expires *time.Time `json:"expires,omitempty"`
	Failure string     `json:"failure"`
	Input   string     `json:"input"`
}

// CredentialChoice is one value that a form offers for a field or a parameter, with the name that it shows for it.
type CredentialChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// CredentialIssuerParameter is a typed parameter that an issuer declares, which a credential of the issuer is made with a value for when
// Required, and may be made with one for when it is not. Format is the issuer's hint of what the value is like, and may be empty. The
// members from Label on are the presentation that the issuer declares for a form (empty when it declares none).
type CredentialIssuerParameter struct {
	Name        string             `json:"name"`
	Required    bool               `json:"required"`
	Format      string             `json:"format"`
	Label       string             `json:"label"`
	Help        string             `json:"help"`
	Placeholder string             `json:"placeholder"`
	Default     string             `json:"default"`
	Order       uint32             `json:"order"`
	Choices     []CredentialChoice `json:"choices"`
}

// CredentialIssuerInput is an input that an issuer declares, which a credential of the issuer is made with a credential for: one of the types
// that Accepts lists. Title and Description are its presentation, empty when the issuer declares none.
type CredentialIssuerInput struct {
	Name        string   `json:"name"`
	Accepts     []string `json:"accepts"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
}

// CredentialIssuer is an issuer that a plugin that runs declares. Serving says whether the host serves it, and Reason why not when it does
// not. Parameters are the typed parameters that it declares, and Inputs the inputs. Title, Description, Category and Icon are its
// presentation, empty when the plugin declares none.
type CredentialIssuer struct {
	Plugin      string                      `json:"plugin"`
	Issuer      string                      `json:"issuer"`
	Produces    string                      `json:"produces"`
	Serving     bool                        `json:"serving"`
	Reason      string                      `json:"reason"`
	Title       string                      `json:"title"`
	Description string                      `json:"description"`
	Category    string                      `json:"category"`
	Icon        string                      `json:"icon"`
	Parameters  []CredentialIssuerParameter `json:"parameters"`
	Inputs      []CredentialIssuerInput     `json:"inputs"`
}

// CredentialPrivilegeTier orders the candidates of one issuer within the scale that the issuer names.
type CredentialPrivilegeTier struct {
	Scale   string `json:"scale"`
	Ordinal uint32 `json:"ordinal"`
}

// CredentialTargetClaim is a statement of the issuer about the target that a candidate is for. It is not proof of anything.
type CredentialTargetClaim struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// CredentialCandidate is one thing that an issuer offers to make a credential of; Key is what an issued credential asks for.
type CredentialCandidate struct {
	Key           string                   `json:"key"`
	Type          string                   `json:"type"`
	IdentityLabel string                   `json:"identityLabel"`
	Provenance    string                   `json:"provenance"`
	PrivilegeTier *CredentialPrivilegeTier `json:"privilegeTier,omitempty"`
	TargetClaims  []CredentialTargetClaim  `json:"targetClaims"`
}

// CredentialRecipeReset says whether the host had stopped asking the issuer for the credential, and asks again now.
type CredentialRecipeReset struct {
	Reset bool `json:"reset"`
}

// CredentialFieldDeclaration is one field of a credential type that a user enters. The members from Label on are the presentation that
// the type's owner declares for a form (empty when it declares none).
type CredentialFieldDeclaration struct {
	Name        string             `json:"name"`
	Secret      bool               `json:"secret"`
	Required    bool               `json:"required"`
	Format      string             `json:"format"`
	Multiline   bool               `json:"multiline"`
	MaxBytes    int                `json:"maxBytes"`
	Label       string             `json:"label"`
	Help        string             `json:"help"`
	Placeholder string             `json:"placeholder"`
	Group       string             `json:"group"`
	Default     string             `json:"default"`
	Order       uint32             `json:"order"`
	Choices     []CredentialChoice `json:"choices"`
}

// CredentialFieldGroup is a section of the form of a type.
type CredentialFieldGroup struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Collapsed bool   `json:"collapsed"`
}

// CredentialTypeDeclaration is a credential type that a user may enter for a plugin. Origin says whose words the presentation is ("core" for
// the SDK's, "plugin" for the plugin's, which Owner names), and Title, Description, Category, Icon and Groups are the type's own
// presentation, empty when its owner declares none.
type CredentialTypeDeclaration struct {
	ID          string                       `json:"id"`
	Fields      []CredentialFieldDeclaration `json:"fields"`
	Origin      string                       `json:"origin"`
	Owner       string                       `json:"owner"`
	Title       string                       `json:"title"`
	Description string                       `json:"description"`
	Category    string                       `json:"category"`
	Icon        string                       `json:"icon"`
	Groups      []CredentialFieldGroup       `json:"groups"`
}

// CredentialSlotDeclaration is a slot of a plugin's connections and the types that it takes. Title and Description are its presentation,
// empty when the plugin declares none.
type CredentialSlotDeclaration struct {
	Name        string   `json:"name"`
	Accepts     []string `json:"accepts"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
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
		"CREDENTIAL_ISSUER_INVALID", "CREDENTIAL_CANDIDATE_INVALID", "CREDENTIAL_ISSUED_ARGUMENT_INVALID", "CREDENTIAL_LEASE_CAP_INVALID",
		"CREDENTIAL_ISSUER_PARAMETER_UNKNOWN", "CREDENTIAL_ISSUER_PARAMETER_MISSING", "CREDENTIAL_ISSUER_PARAMETER_INVALID",
		"CREDENTIAL_ISSUER_INPUT_UNKNOWN", "CREDENTIAL_ISSUER_INPUT_MISSING", "CREDENTIAL_ISSUER_INPUT_CREDENTIAL_INVALID",
		"CREDENTIAL_ISSUER_INPUT_TYPE_INVALID", "CREDENTIAL_ISSUER_INPUT_DEPTH":
		return credentialInvalidExit
	case "CREDENTIAL_NOT_FOUND", "CREDENTIAL_PLUGIN_NOT_BOUND", "CREDENTIAL_ISSUER_NOT_RUNNING", "CREDENTIAL_GRANT_ISSUER_NOT_RUNNING", "CREDENTIAL_SIGN_IN_UNAVAILABLE",
		"credentials_unavailable":
		return credentialMissingExit
	case "CREDENTIAL_TIMEOUT", "CREDENTIAL_GRANT_UNANSWERED":
		return credentialTimeoutExit
	default:
		return credentialFailureExit
	}
}
