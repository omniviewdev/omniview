package apperror

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The bounds of a field map, those of the SDK's transport (plugin-sdk, resource/v2/plugin: MaxErrorFields and the two beside it).
const (
	maxFields        = 32
	maxFieldKeyBytes = 256
	maxFieldRunes    = 200
)

// fieldRefused stands for a sentence that [PublicText] refuses: the place is still named, in the host's words.
const fieldRefused = "This value was not accepted."

// WithFields is the one way an [AppError] gets the field map of a provider's error: [ForResource] sets none, so that a failure
// goes without it wherever it goes (a status broadcast to every window, activity, a kept reason). A boundary that answers the
// person who gave the input asks for it here. It returns a copy of the problem with the map of the provider's error in its
// chain, when the problem is of that error's own classification and the class shows provider text, and err otherwise.
func WithFields(err error) error {
	var problem *AppError
	var roe *resource.ResourceOperationError
	if !errors.As(err, &problem) || classTextOnly(problem.Code) || !errors.As(err, &roe) {
		return err
	}
	if code, _ := classifyResource(roe.Code); code != problem.Code {
		return err
	}
	fields := cleanFields(roe.Fields)
	if fields == nil {
		return err
	}
	asked := *problem
	asked.Fields = fields
	return &asked
}

// cleanFields returns a provider's field map with each sentence cleaned by [PublicText]. A map over a bound, or with a key that
// is not a plain JSON Pointer, is dropped whole. It is nil for an empty one.
func cleanFields(carried map[string]string) map[string]string {
	if len(carried) == 0 || len(carried) > maxFields {
		return nil
	}
	for key := range carried {
		if !fieldPointer(key) {
			return nil
		}
	}
	fields := make(map[string]string, len(carried))
	for key, value := range carried {
		text, ok := PublicText(value, maxFieldRunes)
		if !ok {
			text = fieldRefused
		}
		fields[key] = text
	}
	return fields
}

// fieldPointer reports whether key is a JSON Pointer (RFC 6901) of 1 to maxFieldKeyBytes bytes that names a place below the
// root and holds no control, format or other character that cannot be shown.
func fieldPointer(key string) bool {
	if key == "" || len(key) > maxFieldKeyBytes || key[0] != '/' || !utf8.ValidString(key) ||
		strings.ContainsFunc(key, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return false
	}
	for i := range len(key) {
		if key[i] == '~' && (i+1 == len(key) || key[i+1] != '0' && key[i+1] != '1') {
			return false
		}
	}
	return true
}
