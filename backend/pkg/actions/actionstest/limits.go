// Package actionstest holds checks that the tests of the host's tool families share.
package actionstest

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	maxLabelRunes    = 64
	maxDescription   = 1024
	maxFirstSentence = 160
)

// SearchLimits is a local copy of the limits on a label and a description that plugin-sdk adds to action.Validate for search (tool catalog plan, TC1 SDK PR 2): a
// label of at most 64 characters, and a description of at most 1,024 characters whose first sentence is at most 160. The host stays on the SDK it pins, which does not
// hold them yet, so the families check themselves against this copy. The change that moves the pin compares the copy with the SDK's authoring rules, checks the families
// with the SDK's author-side check (ValidateAuthored, TC1 SDK PR 2) and not with Validate, which deliberately admits old text, and deletes this package.
func SearchLimits(d sdkaction.Descriptor) error {
	if err := sdkaction.Validate(d); err != nil {
		return err
	}
	if utf8.RuneCountInString(d.Label) > maxLabelRunes {
		return fmt.Errorf("label is over %d characters", maxLabelRunes)
	}
	if utf8.RuneCountInString(d.Description) > maxDescription {
		return fmt.Errorf("description is over %d characters", maxDescription)
	}
	if utf8.RuneCountInString(FirstSentence(d.Description)) > maxFirstSentence {
		return fmt.Errorf("the first sentence of the description is over %d characters", maxFirstSentence)
	}
	return nil
}

// FirstSentence is the text up to and including the first '.', '!' or '?' that is followed by white space or ends the text; the whole text when there is none.
func FirstSentence(text string) string {
	for i, r := range text {
		if !strings.ContainsRune(".!?", r) {
			continue
		}
		rest := text[i+1:]
		if rest == "" {
			return text
		}
		if next, _ := utf8.DecodeRuneInString(rest); unicode.IsSpace(next) {
			return text[:i+1]
		}
	}
	return text
}
