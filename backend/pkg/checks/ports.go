package checks

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrWithheld is what a Redactor returns for a value that the engine may not
// keep at all.
var ErrWithheld = errors.New("the value may not be kept")

// Redactor is the host's answer about what of an evidence value may be stored and
// shown. The engine cannot compute it: the plugin's history policy says which
// types and fields are sensitive, and the host applies it.
//
// Every evidence value, and every value that the message of a finding quotes from
// the subject, passes through Redact before it is kept.
type Redactor interface {
	// Redact returns the value to keep: value itself, or a copy of it with what
	// must not be kept taken out. name is the name of the evidence value, or the
	// placeholder that a message quotes. The result must be one JSON value that is
	// no larger than the cap on an evidence item. Redact returns ErrWithheld for a
	// value that must not be kept at all, and any other error when it cannot
	// answer. The caller owns value, and copies the result, so that a Redactor may
	// return a slice of its own buffer.
	Redact(ctx context.Context, subject *Subject, name string, value json.RawMessage) (json.RawMessage, error)
}
