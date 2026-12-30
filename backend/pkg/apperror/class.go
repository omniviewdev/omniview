package apperror

import (
	"encoding/json"
	"errors"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Class says what a failure of the data plane asks of whoever meets it. It is for deciding what to do next, where the code says what happened: every code has one class, in the one
// table below, and the runtime decides by the class whether it asks again and what it tells the person.
type Class string

// The classes. They are declared together, in one block of one file, because the binding generator orders the members of an enum by where they are declared.
const (
	// ClassDenied means the person may not read this, and asking again does not change it.
	ClassDenied Class = "denied"
	// ClassOffline means the source cannot be reached now.
	ClassOffline Class = "offline"
	// ClassRetrying means what the answer stood on changed while it was made: asking again answers.
	ClassRetrying Class = "retrying"
	// ClassBusy means the host has no place for the request now. It says nothing of the request, and a place comes free by itself.
	ClassBusy Class = "busy"
	// ClassInvalid means the request can never be answered as it is. It is the one class that may ask the person to change something.
	ClassInvalid Class = "invalid"
	// ClassInternal means the host or the plugin failed at something that the person has no part in.
	ClassInternal Class = "internal"
)

// classes is the class of each code that the data plane raises. A code that is not here is an internal failure, and a test holds that none is raised that is not here.
//
//nolint:gochecknoglobals,goconst // The one table of the codes, never written: each is spelled here as the packages that raise it spell it.
var classes = map[string]Class{
	"FORBIDDEN":             ClassDenied,
	"PERMISSION_DENIED":     ClassDenied,
	"UNAUTHORIZED":          ClassDenied,
	"GRANT_DENIED":          ClassDenied,
	"DELEGATION_NOT_ACTIVE": ClassDenied,
	CodeDeclined:            ClassDenied,

	"UNAVAILABLE":            ClassOffline,
	"CONNECTION_ERROR":       ClassOffline,
	"CONNECTION_NOT_STARTED": ClassOffline,
	"OWNER_UNAVAILABLE":      ClassOffline,
	"TIMEOUT":                ClassOffline,
	"CERTIFICATE_ERROR":      ClassOffline,

	"RESET_REQUIRED":       ClassRetrying,
	"CONTINUATION_EXPIRED": ClassRetrying,
	"CONFLICT":             ClassRetrying,
	"CANCELLED":            ClassRetrying,

	"INVALID_REQUEST":         ClassInvalid,
	"INVALID_INPUT":           ClassInvalid,
	"FILTER_UNKNOWN_FIELD":    ClassInvalid,
	"FILTER_INVALID_OPERATOR": ClassInvalid,
	"UNSUPPORTED":             ClassInvalid,
	"NOT_FOUND":               ClassInvalid,
	"ALREADY_EXISTS":          ClassInvalid,
	// A limit that protects one request from being too large. A limit on what the host does at once is [Busy].
	"RESOURCE_LIMIT": ClassInvalid,

	"PARTIAL_RESULT":   ClassInternal,
	"INVALID_RESPONSE": ClassInternal,
	"PROVIDER_ERROR":   ClassInternal,
	"INTERNAL":         ClassInternal,

	CodeCredentialStoreUnreadable:     ClassOffline,
	CodeCredentialRecordDamaged:       ClassOffline,
	CodeCredentialRemovalListUnusable: ClassOffline,
	CodeCredentialIssuerUnavailable:   ClassOffline,
	CodeCredentialTargetMismatch:      ClassOffline,
	CodeCredentialAudienceMismatch:    ClassOffline,
	CodeCredentialUnusable:            ClassOffline,

	CodeConfirmationUnavailable: ClassOffline,
	CodeEnding:                  ClassOffline,
}

// ClassOf is the class of a code.
func ClassOf(code string) Class {
	if class, ok := classes[code]; ok {
		return class
	}
	return ClassInternal
}

type busyError struct{ error }

func (e busyError) Unwrap() error { return e.error }

// Error is the envelope that a page reads of the failure, with its class: a busy error that is told as it is, and not through [ForResource], says that it is one.
func (e busyError) Error() string {
	var failure *resource.ResourceOperationError
	if !errors.As(e.error, &failure) {
		return e.error.Error()
	}
	encoded, err := json.Marshal(struct {
		Code    string `json:"code"`
		Class   Class  `json:"class"`
		Title   string `json:"title"`
		Message string `json:"message"`
	}{failure.Code, ClassBusy, failure.Title, failure.Message})
	if err != nil {
		return e.error.Error()
	}
	return string(encoded)
}

// Busy marks the refusal of a host that is at a limit of what it does at once, whoever asks: the same code as a request that is too large, and another class.
func Busy(err error) error { return busyError{err} }

// IsBusy says that the failure is of a host at a limit of what it does at once.
func IsBusy(err error) bool {
	var busy busyError
	return errors.As(err, &busy)
}

// classOfError is the class of a failure with the code.
func classOfError(err error, code string) Class {
	if IsBusy(err) {
		return ClassBusy
	}
	return ClassOf(code)
}
