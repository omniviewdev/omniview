package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// The refusals of the credential API, as the frontend is given them: every one is an apperror.AppError, with a type, a stable code,
// a title and a sentence that says what happened and, where something can be done, what to do next: no sentence names an action that
// nothing does. Nothing of what a user entered, of a path or of the text of a
// failure is in any of them: the API's own errors are fixed codes (StoredReason, BindingReason), and each is told here in words that
// are fixed too. The one thing from outside a table that a sentence holds is the name of a field that the type declares
// (CredentialInvalidError.Field, which is never a name that the user entered), as the field of a form is named, and it is also the
// instance of the error, so that a form can mark the field.
//
// The codes, by the class that the type says:
//
//	omniview:validation (422)                      the credential, the label, a field, a binding, an issuer, a candidate, a parameter of an issuer, a cap of leases, an argument or a reset that was not asked for by name is not valid
//	omniview:resource/not-found (404)              the plugin has no such credential
//	omniview:plugin/not-loaded (404)               the plugin is not running with credential support (stopped, or its version declares none), or the plugin that issues a credential does not run
//	omniview:resource/forbidden (403)              the plugin that issues a credential needs access that the host cannot give it, or no person allowed a plugin to read a credential (the person said no, now or a moment ago, or there was no window to ask in)
//	omniview:resource/conflict (409)               a question whether a plugin may read a credential is waiting for an answer, and no other is put over it
//	omniview:resource/provider-error (502)         the plugin that issues a credential failed to answer, or its answer was refused as invalid
//	omniview:resource/limit (429)                  the store holds as many records as it can
//	omniview:credential/store-unavailable (424)    the store cannot be used (one code for each reason of CredentialsUnavailableError), and
//	                                               the list of removals owed cannot be used, which the store being usable does not mend
//	omniview:cancelled, omniview:resource/timeout  the caller gave up, or its deadline passed, or nobody answered the question whether a plugin may read a credential
//	omniview:internal (500)                        anything else, with a sentence that says nothing of it
//
// TestEveryReasonOfTheCredentialAPIHasWords fails when a StoredReason, a BindingReason or an IssuedReason is added without a row here, and
// the lint of exhaustive maps (golangci-lint, exhaustive) does as well.

// credentialText is what a user reads of a refusal: the class, the stable code, the title and the sentence. named is the sentence
// for a refusal that names a field of the type, with the name where it has %q; it is empty for a refusal that names none.
type credentialText struct {
	kind   string
	status int
	code   string
	title  string
	detail string
	named  string
}

// credentialStoreTitle is the title of every refusal of a store that cannot be used.
const credentialStoreTitle = "Credential store unavailable" //nolint:gosec // G101: a title, not a credential.

// kibibyte is the number of bytes that the limits in the sentences are told in.
const kibibyte = 1 << 10

// sentence is the sentence of the refusal, naming the field when the refusal names one that it has a sentence for.
func (t credentialText) sentence(field string) string {
	if field != "" && t.named != "" {
		return fmt.Sprintf(t.named, field)
	}
	return t.detail
}

// invalidWords is the words of a refusal of a credential, a label, a binding or an argument.
func invalidWords(code, title, detail, named string) credentialText {
	return credentialText{kind: apperror.TypeValidation, status: http.StatusUnprocessableEntity, code: code, title: title, detail: detail, named: named}
}

// storeWords is the words of a refusal of a store that cannot be used: a class of its own, one code for each reason.
func storeWords(code, detail string) credentialText {
	return credentialText{
		kind: apperror.TypeCredentialStoreUnavailable, status: http.StatusFailedDependency, code: code, title: credentialStoreTitle,
		detail: detail, named: "",
	}
}

// storedReasonWords is the words of every reason of a CredentialInvalidError and of a CredentialsUnavailableError, one row for each
// StoredReason there is, for an installation that has a keychain. A reason is told by its own row, whichever of the two errors carries it.
func storedReasonWords() map[StoredReason]credentialText { return storedReasonWordsFor(true) }

// storedReasonWordsFor is storedReasonWords for an installation that has a keychain, or has none: a build with no keychain
// (keycustody.KindUnavailable) keeps no credential whatever is erased, so the sentences of the states that only a reset ends say what the
// reset erases and that the build cannot store credentials, and not that they can be entered again.
func storedReasonWordsFor(keychain bool) map[StoredReason]credentialText {
	fieldLimit := fmt.Sprintf("Omniview keeps at most %d KiB of one field. Shorten it.", maxMaterialFieldBytes/kibibyte)
	return map[StoredReason]credentialText{
		StoredReasonType: invalidWords("CREDENTIAL_TYPE_INVALID", "Credential type not accepted",
			"No running plugin takes that kind of credential. Choose one of the types that Omniview lists.", ""),
		StoredReasonLabel: invalidWords("CREDENTIAL_LABEL_INVALID", "Credential name not valid",
			fmt.Sprintf("A credential's name must be 1 to %d bytes of printable text. Enter another name.", maxStoredLabelBytes), ""),
		StoredReasonTooManyFields: invalidWords("CREDENTIAL_TOO_MANY_FIELDS", "Too many fields",
			fmt.Sprintf("The credential has more fields than Omniview keeps (at most %d). Remove the extra fields.", maxMaterialFields), ""),
		StoredReasonFieldUnknown: invalidWords("CREDENTIAL_FIELD_UNKNOWN", "Unknown field",
			"The credential has a field that its type does not define. Reload the form and try again.", ""),
		StoredReasonFieldMissing: invalidWords("CREDENTIAL_FIELD_MISSING", "Field required",
			"A required field has no value. Enter a value for it.", `The field %q is required. Enter a value for it.`),
		StoredReasonFieldTooLarge: invalidWords("CREDENTIAL_FIELD_TOO_LARGE", "Value too large",
			"A value is too large. "+fieldLimit, `The value of %q is too large. `+fieldLimit),
		StoredReasonTooLarge: invalidWords("CREDENTIAL_TOO_LARGE", "Credential too large",
			"The credential is larger than Omniview stores. Remove what you do not need.", ""),
		StoredReasonArgument: invalidWords("CREDENTIAL_ARGUMENT_INVALID", "Not a valid id",
			"The plugin or credential id is not valid. Reload the list and try again.", ""),

		StoredReasonCustodyLocked: storeWords("CREDENTIAL_KEYCHAIN_LOCKED",
			"The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again."),
		StoredReasonNoCustody: storeWords("CREDENTIAL_NO_KEYCHAIN",
			"Omniview has no keychain to protect credentials with right now, so they cannot be read or saved."),
		StoredReasonKeyMissing: storeWords("CREDENTIAL_KEY_MISSING",
			"The key that protects the stored credentials is missing from the keychain, so the stored credentials "+
				"cannot be used on this installation. "+resetWays(keychain)),
		StoredReasonKindMismatch: storeWords("CREDENTIAL_KEYCHAIN_MISMATCH",
			"The credential store was made with another kind of keychain than this installation uses, so the stored "+
				"credentials cannot be used on this installation. "+resetWays(keychain)),
		StoredReasonDamaged: storeWords("CREDENTIAL_STORE_DAMAGED",
			"The credential store file is damaged, so the stored credentials cannot be used on this installation. "+resetWays(keychain)),
		StoredReasonUnsupportedVersion: storeWords("CREDENTIAL_STORE_UNSUPPORTED_VERSION",
			"The credential store was written by a newer version of Omniview and cannot be read by this one. "+updateOrReset(keychain)),
		StoredReasonErasureOwed: storeWords("CREDENTIAL_ERASURE_OWED",
			"The credentials of an earlier installation of this plugin are not erased yet, and that cannot finish "+
				"until the credential store can be read. "+resetWays(keychain)),
		StoredReasonOwedListUnreadable: storeWords("CREDENTIAL_ERASURE_LIST_UNREADABLE",
			"Omniview cannot read the list of credentials that are still to be erased after plugin uninstalls, so no "+
				"plugin's credentials can be read or saved until it can. "+resetWays(keychain)),
		StoredReasonLegacyRecords: storeWords("CREDENTIAL_STORE_LEGACY_RECORDS",
			"The credential store holds credentials that an earlier version of Omniview kept for one plugin each, which this version does not "+
				"read. Reset the credential store to start again: "+resetThenEnter(keychain)),
		StoredReasonRecordUnreadable: credentialText{
			kind: apperror.TypeCredentialStoreUnavailable, status: http.StatusFailedDependency, code: "CREDENTIAL_RECORD_UNREADABLE",
			title:  "Credential unreadable",
			detail: "This credential's record is damaged or in a form this version cannot read. Delete it and enter the credential again.",
			named:  "",
		},
		StoredReasonIO: storeWords("CREDENTIAL_STORE_IO",
			"Omniview could not read or write the credential store. The change may or may not have been made: "+
				"reload the list to check before you try again."),
		StoredReasonUnavailable: storeWords("CREDENTIAL_STORE_UNAVAILABLE",
			"The credential store cannot be used right now. Try again; if it keeps failing, restart Omniview."),
	}
}

// resetErases is what the reset does to what is stored, as the sentences that offer it say it.
const resetErases = "erases every stored credential and binding of every plugin on this installation"

// resetWithoutKeychain is what a sentence that offers the reset says of what comes after it in a build that has no keychain: none
// of what was erased can be entered again, because this build cannot keep a credential.
const resetWithoutKeychain = ", but this build has no keychain, so it cannot store credentials."

// resetWays is what the sentence of each state that only a reset ends adds to it: what the reset erases, and what a person can do
// after it, which is to enter credentials again where the installation has a keychain to keep them in and nothing where it has none.
// It promises nothing more: the reset erases the stored credentials and bindings, and does not recover them or repair a keychain, and
// it does not give a build a keychain that it has not.
func resetWays(keychain bool) string {
	if keychain {
		return "Resetting the credential store " + resetErases + ", and you can then enter them again."
	}
	return "Resetting the credential store " + resetErases + resetWithoutKeychain
}

// updateOrReset is the sentence of a store that a newer version wrote: an update may read it, and the reset erases it, with what
// resetWays says of what comes after.
func updateOrReset(keychain bool) string {
	if keychain {
		return "Update Omniview, or reset the credential store, which " + resetErases + " so that you can enter them again."
	}
	return "Update Omniview, or reset the credential store, which " + resetErases + resetWithoutKeychain
}

// resetThenEnter is the end of a sentence that tells a person to reset the credential store: what the reset erases, and what comes after
// it, which is to enter credentials again where the installation has a keychain to keep them in and nothing where it has none.
func resetThenEnter(keychain bool) string {
	if keychain {
		return "it " + resetErases + ", and you can then enter them again."
	}
	return "it " + resetErases + resetWithoutKeychain
}

// bindingReasonWords is the words of every reason of a CredentialBindingError, one row for each BindingReason there is.
func bindingReasonWords() map[BindingReason]credentialText {
	return map[BindingReason]credentialText{
		BindingReasonConnection: invalidWords("CREDENTIAL_BINDING_CONNECTION_INVALID", "Connection not valid",
			"The connection id is empty, too long or not text. Choose a connection from the list.", ""),
		BindingReasonSlot: invalidWords("CREDENTIAL_BINDING_SLOT_UNKNOWN", "Slot not defined",
			"The plugin does not define that slot. Reload the plugin's slots and try again.", ""),
		BindingReasonType: invalidWords("CREDENTIAL_BINDING_TYPE_MISMATCH", "Credential type not accepted",
			"That slot does not accept this kind of credential. Choose a credential of a type that the slot accepts.", ""),
		BindingReasonTooManySlots: invalidWords("CREDENTIAL_BINDING_TOO_MANY_SLOTS", "Too many slots",
			fmt.Sprintf("A connection can be bound to at most %d slots. Clear one first.", maxCredentialSources), ""),
	}
}

// issuedReasonWords is the words of every reason of an IssuedCredentialError, one row for each IssuedReason there is.
func issuedReasonWords() map[IssuedReason]credentialText {
	return map[IssuedReason]credentialText{
		IssuedReasonIssuer: invalidWords("CREDENTIAL_ISSUER_INVALID", "Issuer not accepted",
			"That plugin does not offer that issuer, or Omniview does not serve it: an issuer that asks the user or revokes what it "+
				"made is not served. Choose one of the issuers that the list shows as served.", ""),
		IssuedReasonCandidate: invalidWords("CREDENTIAL_CANDIDATE_INVALID", "Candidate not offered",
			"The issuer does not offer that candidate. Reload its candidates and choose one of them.", ""),
		IssuedReasonKey: invalidWords("CREDENTIAL_ISSUED_ARGUMENT_INVALID", "Not a valid issuer or candidate",
			"The plugin, the issuer or the candidate is not text of the kind and size that Omniview admits. Reload the lists and try again.",
			""),
		IssuedReasonMaxTTL: invalidWords("CREDENTIAL_LEASE_CAP_INVALID", "Lease cap not valid",
			fmt.Sprintf("The longest lease must be 0, for the default, or from %d to %d seconds. Enter another number of seconds.",
				credentialhost.MinLeaseTTL/time.Second, credentialhost.MaxLeaseTTL/time.Second), ""),
		IssuedReasonParameterUnknown: invalidWords("CREDENTIAL_ISSUER_PARAMETER_UNKNOWN", "Parameter not defined",
			"A value was given for a parameter that the issuer does not take. Give values only for the parameters that the issuer lists.",
			""),
		IssuedReasonParameterMissing: invalidWords("CREDENTIAL_ISSUER_PARAMETER_MISSING", "Parameter required",
			"The issuer needs a value for a parameter that was not given. Enter a value for each parameter that the issuer requires.",
			`The parameter %q is required. Enter a value for it.`),
		IssuedReasonParameterInvalid: invalidWords("CREDENTIAL_ISSUER_PARAMETER_INVALID", "Parameter not valid",
			fmt.Sprintf("A parameter's value must be 1 to %d bytes of printable text on one line. Enter another value.", maxIssuerParameterBytes),
			fmt.Sprintf(`The value of %%q must be 1 to %d bytes of printable text on one line. Enter another value.`, maxIssuerParameterBytes)),
		IssuedReasonInputUnknown: invalidWords("CREDENTIAL_ISSUER_INPUT_UNKNOWN", "Input not defined",
			"A credential was given for an input that the issuer does not have. Give credentials only for the inputs that the issuer lists.",
			""),
		IssuedReasonInputMissing: invalidWords("CREDENTIAL_ISSUER_INPUT_MISSING", "Input required",
			"The issuer needs a credential for an input that was not given. Choose a credential for each input that the issuer lists.",
			`The input %q needs a credential. Choose one of the issuer plugin's credentials for it.`),
		IssuedReasonInputCredential: invalidWords("CREDENTIAL_ISSUER_INPUT_CREDENTIAL_INVALID", "Credential not accepted",
			"The credential for an input is not one that the issuer's plugin has entered. Reload its credentials and choose one of them.",
			`The credential for the input %q is not one that the issuer's plugin has entered. Reload its credentials and choose one of them.`),
		IssuedReasonInputType: invalidWords("CREDENTIAL_ISSUER_INPUT_TYPE_INVALID", "Credential of another type",
			"The credential for an input is of a type that the input does not take. Choose a credential of a type that the input takes.",
			`The credential for the input %q is of a type that the input does not take. Choose a credential of a type that it takes.`),
		IssuedReasonInputDepth: invalidWords("CREDENTIAL_ISSUER_INPUT_DEPTH", "Chain of credentials too long",
			fmt.Sprintf("A credential that is issued from credentials that are issued is at most %d steps from one that was entered. "+
				"Choose a credential that is nearer.", maxChainDepth), ""),
	}
}

// otherWords is the words of a refusal that is not one of a reason: the credential that the plugin does not have, the plugin that has
// no bind, the plugin that issues a credential and does not run (and the one that runs and fails to answer, needs access that the host
// cannot give, or answers what the SDK's client refuses), a store that holds as many records as it can, a list of removals owed that
// cannot be used (a refusal of its own, and not a reason: no status carries it, and so the generated bindings do not), a choice of when
// a binding applies that is not one, a reset of the store that was not asked for by name, a plugin that no person allowed to read a
// credential (the person said no, or no question was put: there was no window, nobody answered, another question stood, or the person
// said no to the pair a moment ago), a deadline, and the failure that none of them is, which is told in words that say nothing of it.
func otherWords(code string) credentialText {
	switch code {
	case "CREDENTIAL_NOT_FOUND":
		return credentialText{
			kind: apperror.TypeResourceNotFound, status: http.StatusNotFound, code: code, title: "Credential not found",
			detail: "That credential no longer exists. Reload the list.", named: "",
		}
	case "CREDENTIAL_PLUGIN_NOT_BOUND":
		return credentialText{
			kind: apperror.TypePluginNotLoaded, status: http.StatusNotFound, code: code, title: "Credential support not available",
			detail: "The plugin is not running with credential support, so its credentials cannot be created or replaced and its " +
				"bindings cannot be changed until it is. Uninstalling the plugin removes them.",
			named: "",
		}
	case "CREDENTIAL_ISSUER_NOT_RUNNING":
		return credentialText{
			kind: apperror.TypePluginNotLoaded, status: http.StatusNotFound, code: code, title: "Credential issuer not running",
			detail: "The plugin that issues this credential is not running, so it cannot be asked for it. Check that the plugin is " +
				"installed and enabled, then try again.",
			named: "",
		}
	case "CREDENTIAL_ISSUER_FAILED":
		return credentialText{
			kind: apperror.TypeResourceProvider, status: http.StatusBadGateway, code: code, title: "Credential issuer failed",
			detail: "The plugin that issues this credential did not answer, or answered with an error. Try again in a moment, and if it " +
				"keeps failing, check the issuer plugin.",
			named: "",
		}
	case "CREDENTIAL_ISSUER_ACCESS_REQUIRED":
		return credentialText{
			kind: apperror.TypeResourceForbidden, status: http.StatusForbidden, code: code, title: "Credential issuer needs access",
			detail: "The plugin that issues this credential needs access that Omniview cannot give it: a grant, a sign-in or a " +
				"credential. Provide it where the plugin asks for it, then try again.",
			named: "",
		}
	case "CREDENTIAL_ISSUER_ANSWER_INVALID":
		return credentialText{
			kind: apperror.TypeResourceProvider, status: http.StatusBadGateway, code: code, title: "Credential issuer answer refused",
			detail: "The answer of the plugin that issues this credential was not valid, and Omniview refused it. This is a defect of " +
				"the issuer plugin: update it, or report it to its author.",
			named: "",
		}
	case "CREDENTIAL_SIGN_IN_UNAVAILABLE":
		return credentialText{
			kind: apperror.TypeResourceNotFound, status: http.StatusNotFound, code: code, title: "Sign-in not available",
			detail: "The connection has no sign-in that Omniview can run: its plugin does not sign in its connections, or not this one.",
			named:  "",
		}
	case "CREDENTIAL_SIGN_IN_BUSY":
		return credentialText{
			kind: apperror.TypeResourceConflict, status: http.StatusConflict, code: code, title: "Sign-in under way",
			detail: "A sign-in of this connection is waiting for you already. Finish it in your browser or cancel it, then try again.",
			named:  "",
		}
	case "CREDENTIAL_SIGN_IN_NOT_APPROVED":
		return credentialText{
			kind: apperror.TypeResourceForbidden, status: http.StatusForbidden, code: code, title: "Sign-in not approved",
			detail: "The sign-in was denied, or was not approved before its code expired. Connect again to sign in.", named: "",
		}
	case "CREDENTIAL_STORE_FULL":
		return credentialText{
			kind: apperror.TypeResourceLimit, status: http.StatusTooManyRequests, code: code, title: "Credential store full",
			detail: "Omniview holds as many credentials and bindings as it can. Delete one that you no longer use, then try again.",
			named:  "",
		}
	case apperror.CodeCredentialRemovalListUnusable:
		return credentialText{
			kind: apperror.TypeCredentialStoreUnavailable, status: http.StatusFailedDependency, code: code,
			title: "Credential bindings unavailable",
			detail: "Omniview cannot use the list of removed connections whose credential bindings are still to be deleted, so no " +
				"plugin's bindings can be read or changed until it can.",
			named: "",
		}
	case "CREDENTIAL_BINDING_APPLY_INVALID":
		return invalidWords(code, "Apply mode not valid", "Choose whether the change applies now or at the connection's next start.", "")
	case "CREDENTIAL_RESET_NOT_CONFIRMED":
		return invalidWords(code, "Reset not confirmed",
			"Resetting the credential store erases every stored credential and binding of every plugin, so it must be asked for by "+
				"name. Nothing was erased.", "")
	case "CREDENTIAL_GRANT_DENIED":
		return credentialText{
			kind: apperror.TypeResourceForbidden, status: http.StatusForbidden, code: code, title: "Not allowed",
			detail: "You did not allow the plugin to use this credential, so nothing was changed.",
			named:  "",
		}
	case "CREDENTIAL_GRANT_NO_WINDOW":
		return credentialText{
			kind: apperror.TypeResourceForbidden, status: http.StatusForbidden, code: code, title: "No window to ask in",
			detail: "Omniview asks you before a plugin can use a credential, and it has no window to ask in, so nothing was changed. " +
				"Open an Omniview window and try again.",
			named: "",
		}
	case "CREDENTIAL_GRANT_UNANSWERED":
		return credentialText{
			kind: apperror.TypeResourceTimeout, status: http.StatusRequestTimeout, code: code, title: "Question not answered",
			detail: "Nobody answered the question whether the plugin may use this credential, so nothing was changed. Try again.",
			named:  "",
		}
	case "CREDENTIAL_GRANT_REFUSED_RECENTLY":
		return credentialText{
			kind: apperror.TypeResourceForbidden, status: http.StatusForbidden, code: code, title: "Not asked again yet",
			detail: "Omniview asked about this a moment ago and is not asking again yet, so nothing was changed. Try again in a minute.",
			named:  "",
		}
	case "CREDENTIAL_GRANT_ISSUER_NOT_RUNNING":
		return credentialText{
			kind: apperror.TypeResourceConflict, status: http.StatusConflict, code: code, title: "Issuer not running",
			detail: "",
			named: "Omniview asks you what a credential does before a plugin can use it, and %s is not running to say. Start it " +
				"and try again. Nothing was changed.",
		}
	case "CREDENTIAL_GRANT_TARGET_UNKNOWN":
		return credentialText{
			kind: apperror.TypeResourceConflict, status: http.StatusConflict, code: code, title: "No such data source",
			detail: "The plugin has no data source of that ID, so Omniview did not ask you, and nothing was changed.",
			named:  "",
		}
	case "CREDENTIAL_GRANT_TARGET_UNREAD":
		return credentialText{
			kind: apperror.TypeResourceConflict, status: http.StatusConflict, code: code, title: "Cannot say what it is for",
			detail: "Omniview could not read the connection or data source that the credential would be used for, so it did not ask you, and " +
				"nothing was changed. Try again.",
			named: "",
		}
	case "CREDENTIAL_GRANT_TARGET_CHANGED":
		return credentialText{
			kind: apperror.TypeResourceConflict, status: http.StatusConflict, code: code, title: "It changed while you were asked",
			detail: "What the credential would be used for changed while the question was open, so nothing was changed. Try again.",
			named:  "",
		}
	case "CREDENTIAL_GRANT_BUSY":
		return credentialText{
			kind: apperror.TypeResourceConflict, status: http.StatusConflict, code: code, title: "Question waiting",
			detail: "Omniview is already asking whether a plugin may use a credential, and waits for your answer, so nothing was " +
				"changed. Answer that question, then try again.",
			named: "",
		}
	case "CREDENTIAL_TIMEOUT":
		return credentialText{
			kind: apperror.TypeResourceTimeout, status: http.StatusRequestTimeout, code: code, title: "Timed out",
			detail: "The credential operation took too long. Try again.", named: "",
		}
	default:
		return credentialText{
			kind: apperror.TypeInternal, status: http.StatusInternalServerError, code: "CREDENTIAL_OPERATION_FAILED",
			title: "Credential operation failed", detail: "The credential operation could not be completed. Try again.", named: "",
		}
	}
}

// credentialAppError is the error of the words, over the failure that it tells: errors.Is and errors.As still find the failure, and it
// is in no text that the frontend is given. field is the field that the refusal names, or "": it is in the sentence, when the words
// have one for it, and is the instance of the error.
func credentialAppError(cause error, text credentialText, field string) *apperror.AppError {
	app := apperror.WrapWithDetail(cause, text.kind, text.status, text.title, text.sentence(field))
	app.Code = text.code
	if field != "" {
		app = app.WithInstance(field)
	}
	return app
}

// frontendError is the error that the frontend is given for a failure of the credential API on an installation that has a keychain: a
// typed apperror.AppError for each refusal that the API has, and for the caller's own context, and one that says nothing of the failure
// for any other. It is nil for no failure. The API's own text is never in it. The words of a build with no keychain are
// frontendErrorFor's.
func frontendError(err error) error { return frontendErrorFor(err, true) }

// frontendErrorFor is frontendError for an installation that has a keychain, or has none (see storedReasonWordsFor).
func frontendErrorFor(err error, keychain bool) error {
	if err == nil {
		return nil
	}
	var invalid *CredentialInvalidError
	var unavailable *CredentialsUnavailableError
	var binding *CredentialBindingError
	var issued *IssuedCredentialError
	var stopped *CredentialGrantIssuerStoppedError
	switch {
	case errors.Is(err, context.Canceled):
		return apperror.Cancelled()
	case errors.Is(err, context.DeadlineExceeded):
		return credentialAppError(err, otherWords("CREDENTIAL_TIMEOUT"), "")
	case errors.As(err, &invalid):
		if text, ok := storedReasonWordsFor(keychain)[invalid.Reason]; ok {
			return credentialAppError(err, text, invalid.Field)
		}
	case errors.As(err, &unavailable):
		if text, ok := storedReasonWordsFor(keychain)[unavailable.Reason]; ok {
			if unavailable.Advice != "" {
				text.detail = unavailable.Advice
			}
			return credentialAppError(err, text, "")
		}
	case errors.As(err, &binding):
		if text, ok := bindingReasonWords()[binding.Reason]; ok {
			return credentialAppError(err, text, "")
		}
	case errors.As(err, &issued):
		if text, ok := issuedReasonWords()[issued.Reason]; ok {
			return credentialAppError(err, text, issued.Parameter)
		}
	case errors.Is(err, ErrCredentialNotFound):
		return credentialAppError(err, otherWords("CREDENTIAL_NOT_FOUND"), "")
	case errors.Is(err, ErrCredentialPluginNotBound):
		return credentialAppError(err, otherWords("CREDENTIAL_PLUGIN_NOT_BOUND"), "")
	case errors.Is(err, ErrCredentialIssuerNotBound):
		return credentialAppError(err, otherWords("CREDENTIAL_ISSUER_NOT_RUNNING"), "")
	case errors.Is(err, ErrCredentialIssuerFailed):
		return credentialAppError(err, otherWords("CREDENTIAL_ISSUER_FAILED"), "")
	case errors.Is(err, ErrCredentialIssuerAccessRequired):
		return credentialAppError(err, otherWords("CREDENTIAL_ISSUER_ACCESS_REQUIRED"), "")
	case errors.Is(err, ErrCredentialIssuerAnswerInvalid):
		return credentialAppError(err, otherWords("CREDENTIAL_ISSUER_ANSWER_INVALID"), "")
	case errors.Is(err, ErrSignInUnavailable):
		return credentialAppError(err, otherWords("CREDENTIAL_SIGN_IN_UNAVAILABLE"), "")
	case errors.Is(err, ErrSignInBusy):
		return credentialAppError(err, otherWords("CREDENTIAL_SIGN_IN_BUSY"), "")
	case errors.Is(err, ErrSignInNotApproved):
		return credentialAppError(err, otherWords("CREDENTIAL_SIGN_IN_NOT_APPROVED"), "")
	case errors.Is(err, ErrCredentialLimit):
		return credentialAppError(err, otherWords("CREDENTIAL_STORE_FULL"), "")
	case errors.Is(err, ErrCredentialResetNotConfirmed):
		return credentialAppError(err, otherWords("CREDENTIAL_RESET_NOT_CONFIRMED"), "")
	case errors.Is(err, ErrCredentialGrantDenied):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_DENIED"), "")
	case errors.Is(err, ErrCredentialGrantNoWindow):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_NO_WINDOW"), "")
	case errors.Is(err, ErrCredentialGrantUnanswered):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_UNANSWERED"), "")
	case errors.Is(err, ErrCredentialGrantTargetUnknown):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_TARGET_UNKNOWN"), "")
	case errors.Is(err, ErrCredentialGrantTargetUnread):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_TARGET_UNREAD"), "")
	case errors.Is(err, ErrCredentialGrantTargetChanged):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_TARGET_CHANGED"), "")
	case errors.Is(err, ErrCredentialGrantBusy):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_BUSY"), "")
	case errors.Is(err, ErrCredentialGrantRefusedRecently):
		return credentialAppError(err, otherWords("CREDENTIAL_GRANT_REFUSED_RECENTLY"), "")
	case errors.As(err, &stopped):
		text := otherWords("CREDENTIAL_GRANT_ISSUER_NOT_RUNNING")
		text.detail = fmt.Sprintf(text.named, grantText(stopped.Plugin, maxGrantPluginID))
		return credentialAppError(err, text, "")
	case errors.Is(err, ErrRemovalListUnusable):
		return credentialAppError(err, otherWords(apperror.CodeCredentialRemovalListUnusable), "")
	}
	return credentialAppError(err, otherWords(""), "")
}

// restartFailure is how the start that a change of a binding asked for failed, as the frontend is told it: the host's own error of
// that start, with its class and its sentence, and none of what is behind it. The error of a start is always one of the host's
// resource boundary; one that is not is told in no words of its own.
func restartFailure(err error) *apperror.AppError {
	var app *apperror.AppError
	if errors.As(err, &app) {
		public := *app
		public.Err = nil
		return &public
	}
	return credentialAppError(nil, otherWords(""), "")
}
