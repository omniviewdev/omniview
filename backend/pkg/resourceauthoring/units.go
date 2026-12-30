package resourceauthoring

import (
	"unicode/utf8"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The wire unit of authoring is UTF-8 bytes (UnitUTF8Byte): what the host
// validates and emits for the exact source of a document revision. An offset is
// valid only on a scalar boundary of that source: inside a multi-byte sequence
// there is no position. Such offsets are rejected and never clamped. Combining
// marks are separate scalars; nothing is normalized.

func offsetError(message string) error {
	return resourcev2.NewError("INVALID_REQUEST", message)
}

// ValidateOffset reports whether offset is a scalar boundary of source.
func ValidateOffset(source string, offset int) error {
	if offset < 0 || offset > len(source) {
		return offsetError("Offset is outside the source.")
	}
	if offset < len(source) && !utf8.RuneStart(source[offset]) {
		return offsetError("Offset splits a UTF-8 sequence.")
	}
	return nil
}
