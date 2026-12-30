package apperror

import (
	"context"
	"errors"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Location uses zero-based, half-open UTF-8 byte offsets. Only host authoring
// services may attach validated source locations; providers cannot supply them.
type Location struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Unit  string `json:"unit"`
}

// CodeCredentialStoreUnreadable is the class of a connection start that the host refuses because it cannot read the
// credential store, and so cannot tell what the connection is bound to, or serve the credentials that it is bound to. The words
// of the class are the host's own: no provider can put its text under it.
const CodeCredentialStoreUnreadable = "CREDENTIAL_STORE_UNREADABLE" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeCredentialRecordDamaged is the class of a connection start that the host refuses because a record that its credentials need
// fails authentication: the record of what the connection is bound to, or a credential that it is bound to. The store can be read, and
// what is damaged is one record, which a person removes (the credential is deleted, or the connection's choice of credential is cleared)
// and chooses again; the plugin's other connections are not refused for it. The words of the class are the host's own.
const CodeCredentialRecordDamaged = "CREDENTIAL_RECORD_DAMAGED" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeCredentialRemovalListUnusable is the class of a connection start that the host refuses because the list of the removals of
// bindings that are owed cannot be used, so that it cannot tell what the connection is bound to without the risk of telling what a
// removed connection of the same ID was bound to. The store can be read, and what cannot be used is that list. The words of the class
// are the host's own, and the credential service tells the same condition by the same code.
const CodeCredentialRemovalListUnusable = "CREDENTIAL_REMOVAL_LIST_UNUSABLE" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeCredentialIssuerUnavailable is the class of a connection start that the host refuses because a credential of the connection is
// issued by a plugin that is not running, so that the host cannot ask it for a lease. The start can be made again once the plugin
// runs. The words of the class are the host's own.
const CodeCredentialIssuerUnavailable = "CREDENTIAL_ISSUER_UNAVAILABLE" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeCredentialTargetMismatch is the class of a connection start that fails because the host refused to send its credential to the
// server that the connection points at: the credential was approved for another server (the one the connection pointed at when its
// credential was first used), so the connection now points somewhere else than that, and binding the credential to the connection
// again approves the new server. The words of the class are the host's own, and say nothing of either server.
const CodeCredentialTargetMismatch = "CREDENTIAL_TARGET_MISMATCH" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeCredentialAudienceMismatch is the class of a connection start that fails because the host refused to send a credential that a
// plugin issues to the server that the connection points at: the issuer attested the servers that the credential is valid for, and this
// is not one of them (or the connection's plugin said none). Binding the credential again does not change what the issuer attested, so
// the words of the class do not suggest it. They are the host's own, and say nothing of the servers.
const CodeCredentialAudienceMismatch = "CREDENTIAL_AUDIENCE_MISMATCH" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeCredentialUnusable is the class of a connection start that fails because a credential of the connection cannot be served as it
// is, and no start of the plugin ends that: the credential's issuer refused for good, an input that the credential is made from is gone
// or was rejected, the issuer needs a person's sign-in or access of its own, no credential is configured under the id that the connection
// is bound to, or the keychain that holds it is locked. It is told apart from a plugin's own UNAUTHORIZED, which asks the person to sign
// in to the connection and is not the answer to any of these. The words of the class are the host's own, and name no cause: the
// Credentials page says which it is, for the credential.
const CodeCredentialUnusable = "CREDENTIAL_UNUSABLE" //nolint:gosec // G101: the name of an error class, not a credential.

// CodeDeclined is the class of an action, batch or deletion that the person did not approve in the host's confirmation window. It is
// the person's answer, not a failure, and it is not a permission failure: FORBIDDEN stays the class of a refusal that the person did
// not make. Only the host raises it; the words of the class are the host's own.
const CodeDeclined = "DECLINED"

// CodeConfirmationUnavailable is the class of a run that needed the person's approval and could not ask for it: the host has no
// confirmation window, the window did not answer, or its line had no place. Nobody was asked, so it is not the person's answer. Only
// the host raises it, with ConfirmationUnavailable; a provider's error with this code is not passed on as it.
const CodeConfirmationUnavailable = "CONFIRMATION_UNAVAILABLE"

// CodeEnding is the class of a run that the host refuses because what it would run on is ending: Omniview itself, its plugin or its
// connection. The action was not sent. The words of the class are the host's own.
const CodeEnding = "ENDING"

// confirmationUnavailableError is the host's own refusal, which a provider's error cannot be.
type confirmationUnavailableError struct {
	*resource.ResourceOperationError
}

func (e confirmationUnavailableError) Unwrap() error { return e.ResourceOperationError }

// ConfirmationUnavailable is the refusal of a run whose confirmation could not be asked for.
func ConfirmationUnavailable() error {
	return confirmationUnavailableError{&resource.ResourceOperationError{Code: CodeConfirmationUnavailable, Message: "The question could not be shown.", Err: nil, Title: "", Suggestions: nil, Fields: nil}}
}

// ConfirmationUnavailableOver is ConfirmationUnavailable for an end that did not happen, and says what it would have ended.
func ConfirmationUnavailableOver(ends string) error {
	return confirmationUnavailableError{&resource.ResourceOperationError{
		Code: CodeConfirmationUnavailable, Message: "The question could not be shown, so nothing was done: it would have ended " + ends + ".",
		Err: nil, Title: "", Suggestions: nil, Fields: nil,
	}}
}

type resourceClass struct {
	uri      string
	status   int
	recovery string
	title    string
	detail   string
}

// ClassTitle is what the host calls a class of errors: "Access denied". No provider has a word in it.
func ClassTitle(code string) string {
	_, class := classifyResource(code)
	return class.title
}

func classifyResource(code string) (string, resourceClass) {
	switch code {
	case "PERMISSION_DENIED":
		code = "FORBIDDEN"
	case "INVALID_INPUT", "FILTER_UNKNOWN_FIELD", "FILTER_INVALID_OPERATOR":
		code = "INVALID_REQUEST"
	}
	var c resourceClass
	switch code {
	case "INVALID_REQUEST":
		c = resourceClass{TypeValidation, 400, "correctRequest", "Invalid request", "The request is invalid."}
	case "UNSUPPORTED":
		c = resourceClass{TypeNotImplemented, 501, "refreshContract", "Unsupported operation", "This operation is not supported."}
	case "FORBIDDEN":
		c = resourceClass{TypeResourceForbidden, 403, "none", "Access denied", "The operation is not permitted."}
	case CodeDeclined:
		c = resourceClass{TypeActionDeclined, statusClientClosedRequest, "none", "Declined", "The request was not approved."}
	case "UNAUTHORIZED":
		c = resourceClass{TypeResourceUnauthorized, 401, "none", "Authentication required", "The connection needs you to sign in."}
	case "NOT_FOUND":
		c = resourceClass{TypeResourceNotFound, 404, "none", "Not found", "The requested resource was not found."}
	case "ALREADY_EXISTS", "CONFLICT":
		c = resourceClass{TypeResourceConflict, 409, "refreshContract", "Conflict", "The operation conflicts with current state."}
	case "CANCELLED":
		c = resourceClass{TypeCancelled, 499, "none", "Cancelled", "The operation was cancelled."}
	case "TIMEOUT":
		c = resourceClass{TypeResourceTimeout, 408, "none", "Timed out", "The operation exceeded its deadline."}
	case "UNAVAILABLE", "CONNECTION_ERROR":
		c = resourceClass{TypeConnectionFailed, 503, "reconnect", "Source unavailable", "The source is unavailable."}
	case CodeConfirmationUnavailable:
		c = resourceClass{TypeConnectionFailed, 503, "none", "Confirmation unavailable", "The question could not be shown."}
	case CodeEnding:
		c = resourceClass{TypeConnectionFailed, 503, "none", "Not started", "Nothing was started: what it runs on is being stopped or updated. Try again."}
	case "CERTIFICATE_ERROR":
		c = resourceClass{TypeConnectionFailed, 502, "reconnect", "Connection failed", "The certificate of the server could not be verified."}
	case "RESOURCE_LIMIT":
		c = resourceClass{TypeResourceLimit, 429, "correctRequest", "Resource limit", "The operation exceeds a host resource limit."}
	case "CONTINUATION_EXPIRED":
		c = resourceClass{TypeResourceContinuationExpired, 410, "restartQuery", "Continuation expired", "Restart the traversal."}
	case "RESET_REQUIRED":
		c = resourceClass{TypeResourceResetRequired, 409, "restartQuery", "Reset required", "Restart the result."}
	case "PARTIAL_RESULT":
		c = resourceClass{TypeResourcePartial, 422, "none", "Incomplete result", "The operation could not establish complete coverage."}
	case "PROVIDER_ERROR":
		c = resourceClass{TypeResourceProvider, 502, "none", "Provider operation failed", "The provider could not complete the operation."}
	case CodeCredentialStoreUnreadable:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "none", "Credentials unavailable",
			"The credential store cannot be read, so the credentials for this plugin are unavailable until it can.",
		}
	case CodeCredentialRecordDamaged:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "none", "Credential damaged",
			"A stored credential for this connection, or the record of which credential it uses, is damaged and cannot be read. " +
				"Delete the damaged credential, or clear the connection's credential, and choose a credential again.",
		}
	case CodeCredentialRemovalListUnusable:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "none", "Credential bindings unavailable",
			"Omniview cannot use the list of removed connections whose credential bindings are still to be deleted, so the " +
				"credentials for this connection are unavailable until it can.",
		}
	case CodeCredentialIssuerUnavailable:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "reconnect", "Credential issuer unavailable",
			"The plugin that issues a credential for this connection is not running, so the credential is unavailable until it is. " +
				"Check that the plugin is installed and enabled, then connect again.",
		}
	case CodeCredentialTargetMismatch:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "none", "Credential not approved for this server",
			"This connection now points at a different server than the one its credential was approved for, so the credential was not " +
				"sent. If the new server is the one you want, bind the credential to the connection again to approve it.",
		}
	case CodeCredentialUnusable:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "none", "Credential can't be used",
			"A credential for this connection can't be used now, so the connection was not started. The Credentials page says why " +
				"and what to do about it.",
		}
	case CodeCredentialAudienceMismatch:
		c = resourceClass{
			TypeCredentialStoreUnavailable, 424, "none", "Credential not valid for this server",
			"The credential that was issued for this connection is not valid for the server that the connection points at, so it was " +
				"not sent. Binding it again does not change that: use a credential that is valid for this server, or point the " +
				"connection at the server that this one was issued for.",
		}
	default:
		code = "INTERNAL"
		c = resourceClass{TypeInternal, 500, "none", "Internal error", "The operation could not be completed."}
	}
	return code, c
}

// ResourceSentence returns only the host's fixed sentence for a resource error
// class, without diagnostics that a provider may supply for a human reader.
func ResourceSentence(code string) string {
	_, class := classifyResource(code)
	return class.detail
}

// Why a change was not made, where the class says more of a change than of any operation. A person, an agent, a notice and a record read the same sentence.
const (
	ChangeLimited  = "A limit was reached."
	ChangeNotValid = "The change is not valid."
	// ChangeRefused is said of a change refused as not valid where no field of it is named: a provider answers a rule of its own so too.
	ChangeRefused     = "The server refused this change."
	ChangeConflicts   = "The resource changed since it was read."
	ChangeExists      = "The resource already exists."
	ChangeGone        = "The resource was not found."
	ChangeReplaced    = "The resource or its connection changed since it was read."
	ChangeUnsupported = "This change is not supported."
)

// What [WriteSentence] says where the class says less of the write than of an edit: a plugin refuses an action or a create for reasons of its own, and
// neither read what it would have replaced.
const (
	writeConflicts = "The change conflicts with what is there."
	actionMoved    = "The action or its target changed since it was read."
)

// WriteSentence is why a write of the verb was not made: "create", "update", "delete", and anything else for an action. It is what its caller, its record and
// the person's row read.
func WriteSentence(verb, code string) string {
	switch {
	case code == "CONFLICT" && verb != "update" && verb != "delete":
		return writeConflicts
	case code == "RESET_REQUIRED" && verb != "create" && verb != "update" && verb != "delete":
		return actionMoved
	}
	return ChangeSentence(code)
}

// ChangeSentence is the host's one sentence for a change that failed with the class.
func ChangeSentence(code string) string {
	switch code {
	case "RESOURCE_LIMIT":
		return ChangeLimited
	case "INVALID_REQUEST", "INVALID_INPUT", "FILTER_UNKNOWN_FIELD", "FILTER_INVALID_OPERATOR":
		return ChangeRefused
	case "CONFLICT":
		return ChangeConflicts
	case "ALREADY_EXISTS":
		return ChangeExists
	case "NOT_FOUND":
		return ChangeGone
	case "RESET_REQUIRED":
		return ChangeReplaced
	case "UNSUPPORTED":
		return ChangeUnsupported
	}
	return ResourceSentence(code)
}

func codeFromType(e *AppError) string {
	if e.Code != "" {
		return e.Code
	}
	switch e.Type {
	case TypeResourceForbidden:
		return "FORBIDDEN"
	case TypeResourceUnauthorized:
		return "UNAUTHORIZED"
	case TypeCancelled:
		return "CANCELLED"
	case TypeActionDeclined:
		return CodeDeclined
	case TypeValidation:
		return "INVALID_REQUEST"
	case TypeNotImplemented:
		return "UNSUPPORTED"
	case TypeResourceNotFound, TypePluginNotFound, TypeConnectionNotFound, TypeSessionNotFound:
		return "NOT_FOUND"
	case TypeResourceConflict:
		return "CONFLICT"
	case TypeResourceTimeout:
		return "TIMEOUT"
	case TypeConnectionFailed:
		return "UNAVAILABLE"
	case TypeResourceLimit:
		return "RESOURCE_LIMIT"
	case TypeResourcePartial:
		return "PARTIAL_RESULT"
	case TypeResourceResetRequired:
		return "RESET_REQUIRED"
	case TypeResourceContinuationExpired:
		return "CONTINUATION_EXPIRED"
	case TypeResourceProvider:
		return "PROVIDER_ERROR"
	case TypeCredentialStoreUnavailable:
		return CodeCredentialStoreUnreadable
	default:
		return "INTERNAL"
	}
}

// MaxDetail is the longest detail that [ForResource] shows of what a provider says: a longer one is cut to it.
const MaxDetail = 512

// ForResource normalizes a resource-boundary failure. It never trusts an error's
// Go concrete type as proof of safe provider fields. Correlation is host-owned.
//
// The class decides the title and the sentence the user reads. For a class that may
// show provider text the provider's own sentence replaces the class's, after
// PublicText has cleaned it, and the class's stays when there is none or it is
// refused. FORBIDDEN, UNAUTHORIZED, INTERNAL, PROVIDER_ERROR, CANCELLED, DECLINED, CONFIRMATION_UNAVAILABLE, ENDING, CREDENTIAL_STORE_UNREADABLE, CREDENTIAL_RECORD_DAMAGED,
// CREDENTIAL_REMOVAL_LIST_UNUSABLE, CREDENTIAL_ISSUER_UNAVAILABLE, CREDENTIAL_UNUSABLE, CREDENTIAL_TARGET_MISMATCH and
// CREDENTIAL_AUDIENCE_MISMATCH always use the class's text, but for the host's own refusal to send ([NotSent]).
func ForResource(err error, requestID string) *AppError {
	if err == nil {
		return nil
	}
	code := "PROVIDER_ERROR"
	var title, detail string
	var suggestions []string
	var app *AppError
	var roe *resource.ResourceOperationError
	switch {
	case errors.Is(err, context.Canceled):
		code = "CANCELLED"
	case errors.Is(err, context.DeadlineExceeded):
		code = "TIMEOUT"
	case errors.As(err, &roe):
		code, title, detail, suggestions = roe.Code, roe.Title, providerSentence(roe), roe.Suggestions
	case errors.As(err, &app):
		code, title, detail, suggestions = codeFromType(app), app.Title, app.Detail, app.Suggestions
	default:
		switch status.Code(err) {
		case codes.Canceled:
			code = "CANCELLED"
		case codes.DeadlineExceeded:
			code = "TIMEOUT"
		case codes.PermissionDenied:
			code = "FORBIDDEN"
		case codes.Unauthenticated:
			code = "UNAUTHORIZED"
		case codes.InvalidArgument:
			code = "INVALID_REQUEST"
		case codes.Unimplemented:
			code = "UNSUPPORTED"
		case codes.NotFound:
			code = "NOT_FOUND"
		case codes.AlreadyExists:
			code = "ALREADY_EXISTS"
		case codes.Aborted:
			code = "CONFLICT"
		case codes.ResourceExhausted:
			code = "RESOURCE_LIMIT"
		case codes.Unavailable:
			code = "UNAVAILABLE"
		case codes.Internal:
			code = "INTERNAL"
		}
	}
	var unavailable confirmationUnavailableError
	if code == CodeConfirmationUnavailable && !errors.As(err, &unavailable) {
		code = "INTERNAL" // a provider cannot say it for the host
	}
	class := classOfError(err, code)
	code, c := classifyResource(code)
	out := &AppError{Err: err, Type: c.uri, Status: c.status, Code: code, Title: c.title, Detail: c.detail, Recovery: c.recovery, RequestID: requestID}
	out.Class = class
	if class == ClassBusy {
		out.Recovery = "none"
	}
	out.ProviderAccess = carriedDenial(err)
	if code == CodeConfirmationUnavailable {
		out.Detail = unavailable.Message // The host's own words: no provider can make this error.
	}
	// These explicitly structured classifications may carry provider-declared
	// public-safe diagnostics, each admitted by PublicText: a sentence it refuses
	// leaves the class's own. Denial/internal/raw paths always use fixed text.
	if IsNotSent(err) {
		if text, ok := PublicText(detail, MaxDetail); ok {
			out.Detail = text
		}
	}
	if !classTextOnly(code) { //nolint:nestif // the nesting is the block's own, as it was before its condition grew.
		if text, ok := PublicText(title, 256); ok {
			out.Title = text
		}
		if text, ok := PublicText(detail, MaxDetail); ok {
			out.Detail = text
		}
		for _, s := range suggestions {
			if len(out.Suggestions) == 8 {
				break
			}
			if text, ok := PublicText(s, 512); ok {
				out.Suggestions = append(out.Suggestions, text)
			}
		}
		// Preserve an existing host domain URI only for known non-sensitive
		// application lookups. No provider actions/location/instance are copied.
		if app != nil && code == "NOT_FOUND" {
			switch app.Type {
			case TypePluginNotFound, TypeConnectionNotFound, TypeSessionNotFound:
				out.Type = app.Type
			}
		}
	}
	return out
}

// actionPlaceholder is the text the SDK puts in Message where an action event's error
// has no sentence (plugin-sdk, resource/v2/plugin: ancillary_stream.go). It stands
// for "no text": taken as a sentence it would replace the class's own, which says
// more. A call that fails has no placeholder: its Message is empty when the plugin
// sent no sentence (codec.go).
const actionPlaceholder = "action operation failed"

// providerSentence returns the sentence a provider attached to its error, or "".
// The SDK client restores it into Message (plugin-sdk, resource/v2/plugin:
// codec.go), only for a reviewed class and only when it is valid UTF-8 and at most
// MaxErrorMessageBytes (2048) bytes: Message is empty when the plugin sent none,
// built its error on an SDK that does not carry one, or sent one the SDK does not
// carry. What the SDK did not carry is not looked for in the status behind the error.
func providerSentence(roe *resource.ResourceOperationError) string {
	if roe.Message == actionPlaceholder {
		return ""
	}
	return roe.Message
}

// classTextOnly reports whether the title and the sentence of the class are the only ones that a failure of the code shows,
// whatever a provider says.
func classTextOnly(code string) bool {
	switch code {
	case "FORBIDDEN", "UNAUTHORIZED", "INTERNAL", "PROVIDER_ERROR", "CANCELLED", CodeDeclined, CodeConfirmationUnavailable, CodeEnding, CodeCredentialStoreUnreadable, CodeCredentialRecordDamaged,
		CodeCredentialRemovalListUnusable, CodeCredentialIssuerUnavailable, CodeCredentialUnusable, CodeCredentialTargetMismatch, CodeCredentialAudienceMismatch:
		return true
	}
	return false
}
