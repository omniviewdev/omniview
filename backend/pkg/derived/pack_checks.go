package derived

// The checks that pack type styles and graph hints still make here. A pack's and a person's rules are checked by the
// SDK's rule language; these go when the pack decoder and the graph hints come from the SDK too.

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// Bounds. Text bounds count UTF-8 bytes unless noted.
const (
	maxSelectors      = 8
	maxSelectorValues = 32
	maxLabelRunes     = 128
	maxIdentityBytes  = 256
	maxIconBytes      = 64
	maxValueBytes     = 256
	maxFieldBytes     = 64
	maxKeyBytes       = 256
	maxProviderBytes  = 128
	maxTypeBytes      = 256
)

func validTone(tone visuals.Tone) bool {
	switch tone {
	case visuals.ToneNeutral, visuals.ToneOrange, visuals.ToneGreen, visuals.ToneBlue,
		visuals.TonePurple, visuals.TonePink, visuals.ToneRed, visuals.ToneTeal:
		return true
	}
	return false
}

// validLensID reports whether id is 1 to 128 id characters.
func validLensID(id string) error {
	if id == "" || len(id) > visuals.MaxRuleIDBytes || !idText(id) {
		return errors.New("the id is not 1 to 128 letters, digits and . _ : / -")
	}
	return nil
}

// resourceTarget reports whether target is exactly the {provider, type} form.
func resourceTarget(target visuals.Target) bool {
	return target.Connection == nil && target.Folder == nil &&
		target.Provider != "" && len(target.Provider) <= maxProviderBytes && plainText(target.Provider) &&
		typePattern(target.Type)
}

// typePattern admits an exact type, a "<prefix>/*" glob or "*".
func typePattern(pattern string) bool {
	if pattern == "*" {
		return true
	}
	if pattern == "" || len(pattern) > maxTypeBytes || !plainText(pattern) {
		return false
	}
	if prefix, glob := strings.CutSuffix(pattern, "/*"); glob {
		return prefix != "" && !strings.Contains(prefix, "*")
	}
	return !strings.Contains(pattern, "*")
}

func validateSelector(selector *visuals.Selector) error {
	if !fieldName(selector.Field) {
		return errors.New("the field is not a fact name")
	}
	if selector.Key != "" && (len(selector.Key) > maxKeyBytes || !plainText(selector.Key)) {
		return errors.New("the key is longer than 256 bytes or has control characters")
	}
	switch selector.Op {
	case visuals.OpPresent:
		if selector.Value != nil || selector.Values != nil {
			return errors.New("present takes no value")
		}
	case visuals.OpEq:
		if selector.Value == nil || selector.Values != nil {
			return errors.New("eq takes one value")
		}
		return validateScalar(*selector.Value)
	case visuals.OpIn:
		if selector.Value != nil {
			return fmt.Errorf("in takes 1 to %d values", maxSelectorValues)
		}
		return validateInValues(selector.Values)
	default:
		return errors.New("the operation is eq, in or present")
	}
	return nil
}

// validateInValues admits 1 to maxSelectorValues valid values of one type.
func validateInValues(values []visuals.Scalar) error {
	if len(values) == 0 || len(values) > maxSelectorValues {
		return fmt.Errorf("in takes 1 to %d values", maxSelectorValues)
	}
	for _, value := range values {
		if value.Kind() != values[0].Kind() {
			return errors.New("the values of in have one type")
		}
		if err := validateScalar(value); err != nil {
			return err
		}
	}
	return nil
}

func validateScalar(value visuals.Scalar) error {
	switch value.Kind() {
	case visuals.ScalarString:
		if len(value.Text()) > maxValueBytes || !utf8.ValidString(value.Text()) {
			return errors.New("a text value is longer than 256 bytes or is not UTF-8")
		}
	case visuals.ScalarNumber:
		if math.IsNaN(value.Number()) || math.IsInf(value.Number(), 0) {
			return errors.New("a number is not finite")
		}
	case visuals.ScalarBool:
	default:
		return errors.New("a value is a string, a number or a boolean")
	}
	return nil
}

// validateStyle checks a pack's type style against the pack's assets.
func validateStyle(style visuals.Style, assets map[string]visuals.Mode) error {
	if style.Empty() {
		return errors.New("the style sets no icon, asset, tone or identity")
	}
	if style.Icon != "" && !iconName(style.Icon) {
		return errors.New("the icon is not a glyph name")
	}
	if style.Asset != "" {
		if _, ok := assets[style.Asset]; !ok {
			return fmt.Errorf("the asset %q is not declared by the pack", style.Asset)
		}
	}
	if style.Tone != "" && !validTone(style.Tone) {
		return errors.New("the tone is not one of neutral, orange, green, blue, purple, pink, red, teal")
	}
	if len(style.Identity) > maxIdentityBytes || !plainText(style.Identity) {
		return errors.New("the identity is longer than 256 bytes or has control characters")
	}
	return nil
}

// plainText is UTF-8 without control characters.
func plainText(text string) bool {
	if !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func idText(text string) bool {
	for i := range len(text) {
		c := text[i]
		if !asciiAlnum(c) && c != '.' && c != '_' && c != ':' && c != '/' && c != '-' {
			return false
		}
	}
	return true
}

func asciiAlnum(c byte) bool { return asciiLetter(c) || asciiDigit(c) }

func asciiLetter(c byte) bool { return asciiLower(c) || (c >= 'A' && c <= 'Z') }

func asciiLower(c byte) bool { return c >= 'a' && c <= 'z' }

func asciiDigit(c byte) bool { return c >= '0' && c <= '9' }

// factName is the SDK fact-name syntax [a-z][a-zA-Z0-9.]{0,63}.
func factName(name string) bool {
	if name == "" || len(name) > maxFieldBytes || !asciiLower(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if c := name[i]; !asciiAlnum(c) && c != '.' {
			return false
		}
	}
	return true
}

// fieldName admits fact names and host-derived scope dimension names.
func fieldName(name string) bool {
	if name == "" || len(name) > maxFieldBytes || !asciiLetter(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if c := name[i]; !asciiAlnum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func iconName(name string) bool {
	if name == "" || len(name) > maxIconBytes {
		return false
	}
	for i := range len(name) {
		if c := name[i]; !asciiLower(c) && !asciiDigit(c) && c != '-' {
			return false
		}
	}
	return true
}
