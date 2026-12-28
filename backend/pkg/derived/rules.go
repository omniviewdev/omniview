// Package derived is the host's derived-metadata store. Plugins derive facts
// while they build an observation (resourcev2.DerivedFacts); the host adds the
// facts every observation has (name, type, scope dimensions, labels) and keeps
// them per entity, keyed by the canonical address. Projections read those facts
// through declarative rules, written in the SDK's rule language
// (pkg/visuals). Visuals are the first projection: user rules and plugin packs
// resolve to interned styles that the UI only renders.
package derived

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// Issue reports a skipped rule (or, at index -1, a document problem) without
// failing the rest of the document.
type Issue struct {
	Rule    int    `json:"index"`
	ID      string `json:"rule,omitempty"`
	Message string `json:"message"`
}

// Document bounds. The bounds of one rule are the rule language's.
const (
	// MaxUserRules bounds the user rules a document holds.
	MaxUserRules     = 1024
	maxUserTypes     = 1024
	maxDocumentRules = 4 * MaxUserRules
	maxDisabledPacks = 256
	maxSafeInteger   = 1<<53 - 1
	userDocVersion   = 2
)

// Rules is a parsed user rule document: its valid rules in document order.
type Rules struct {
	revision int64
	rules    []visuals.Rule
	index    []int // each valid rule's index in the document
	types    []TypeRule
	disabled []string
}

// TypeRule is the person's own default style of the resource types a target
// covers: it stands among the packs' type styles, before one of the same
// specificity, and so below every rule.
type TypeRule struct {
	Target TypeTarget    `json:"target"`
	Style  visuals.Style `json:"style"`
}

// TypeTarget names types as a rule's target does: exactly, "<prefix>/*" or "*".
type TypeTarget struct {
	Provider string `json:"provider"`
	Type     string `json:"type"`
}

// validate holds the style to the language of a rule with its target.
func (t TypeRule) validate() error {
	return visuals.ValidateRule(visuals.Rule{ID: "user/type", Label: "", Enabled: nil, When: nil, Part: "", Style: t.Style, Propagate: nil, Order: 0,
		Target: visuals.Target{Provider: t.Target.Provider, Type: t.Target.Type, Connection: nil, Folder: nil}}, visuals.RuleContext{User: true, Assets: nil})
}

// Revision is the document's revision.
func (r Rules) Revision() int64 { return r.revision }

// List is the valid rules in document order; callers must not modify it.
func (r Rules) List() []visuals.Rule { return r.rules }

// DisabledPacks lists the pack ids the person turned off.
func (r Rules) DisabledPacks() []string { return r.disabled }

// AssetIDs lists, sorted and once each, the store assets valid rules and type
// styles reference, enabled or not.
func (r Rules) AssetIDs() []string {
	var ids []string
	add := func(asset string) {
		if asset != "" && !slices.Contains(ids, asset) {
			ids = append(ids, asset)
		}
	}
	for i := range r.rules {
		add(r.rules[i].Style.Asset)
	}
	for i := range r.types {
		add(r.types[i].Style.Asset)
	}
	slices.Sort(ids)
	return ids
}

// ParseUserRules reads a settings document (version 2):
//
//	{"version": 2, "revision": N, "rules": [Rule...], "types": [TypeRule...], "packs": {"disabled": [packID...]}}
//
// It never fails the document: an invalid rule is skipped and reported by its
// index, an invalid type style by its index after the rules, a document problem
// at index -1. An empty document is empty.
func ParseUserRules(doc []byte) (Rules, []Issue) {
	var out Rules
	if len(bytes.TrimSpace(doc)) == 0 {
		return out, nil
	}
	d := ruleDocument{members: nil, issues: nil}
	if !d.read(doc) {
		return out, d.issues
	}
	out.revision = d.revision()
	out.disabled = d.disabledPacks()
	raws, ok := d.ruleList()
	if !ok {
		return out, d.issues
	}
	for i, raw := range raws {
		rule, err := visuals.DecodeRule(raw)
		id := readableID(raw, rule.ID)
		if err == nil {
			err = visuals.ValidateRule(rule, visuals.RuleContext{User: true, Assets: nil})
		}
		switch {
		case err != nil:
		case len(out.rules) == MaxUserRules:
			err = fmt.Errorf("only %d rules are kept", MaxUserRules)
		case slices.ContainsFunc(out.rules, func(other visuals.Rule) bool { return other.ID == rule.ID }):
			err = errors.New("another rule has the same id")
		}
		if err != nil {
			d.issues = append(d.issues, Issue{Rule: i, ID: id, Message: sentence(err)})
			continue
		}
		out.rules = append(out.rules, rule)
		out.index = append(out.index, i)
	}
	out.types = d.typeRules(len(raws))
	return out, d.issues
}

// ruleDocument is a rule document's members and the problems found reading
// them.
type ruleDocument struct {
	members map[string]json.RawMessage
	issues  []Issue
}

// envelopef reports a problem of the document rather than of one rule.
func (d *ruleDocument) envelopef(format string, args ...any) {
	d.issues = append(d.issues, Issue{Rule: -1, ID: "", Message: fmt.Sprintf(format, args...)})
}

// read decodes the document's members: a JSON object of the current version.
// Unknown members are reported and ignored.
func (d *ruleDocument) read(doc []byte) bool {
	if err := strictDecode(doc, &d.members); err != nil || d.members == nil {
		d.envelopef("The document is not a JSON object.")
		return false
	}
	for name := range d.members {
		switch name {
		case "version", "revision", "rules", "types", "packs":
		default:
			d.envelopef("The document has an unknown member %q.", name)
		}
	}
	var version int
	if err := strictDecode(d.members["version"], &version); err != nil || version != userDocVersion {
		d.envelopef("The document version is not %d.", userDocVersion)
		return false
	}
	return true
}

// revision is the document's revision; 0 when it has none or a bad one.
func (d *ruleDocument) revision() int64 {
	raw, ok := d.members["revision"]
	if !ok {
		return 0
	}
	var revision int64
	if err := strictDecode(raw, &revision); err != nil || revision < 0 || revision > maxSafeInteger {
		d.envelopef("The document revision is not a non-negative integer.")
		return 0
	}
	return revision
}

// disabledPacks is the valid pack ids the person turned off, once each.
func (d *ruleDocument) disabledPacks() []string {
	raw, ok := d.members["packs"]
	if !ok {
		return nil
	}
	var packs struct {
		Disabled []string `json:"disabled"`
	}
	if err := strictDecode(raw, &packs); err != nil {
		d.envelopef("The packs member is not {\"disabled\": [pack ids]}.")
		return nil
	}
	var disabled []string
	for _, id := range packs.Disabled {
		switch {
		case len(disabled) == maxDisabledPacks:
			d.envelopef("Only %d packs can be turned off.", maxDisabledPacks)
		case !visuals.ValidPackID(id):
			d.envelopef("%q is not a pack id.", id)
		case !slices.Contains(disabled, id):
			disabled = append(disabled, id)
		}
	}
	return disabled
}

// typeRules is the valid type styles, one for each target; from is the index
// the first of them is reported by.
func (d *ruleDocument) typeRules(from int) []TypeRule {
	raw, ok := d.members["types"]
	if !ok {
		return nil
	}
	var raws []json.RawMessage
	if err := strictDecode(raw, &raws); err != nil {
		d.envelopef("The types member is not a list.")
		return nil
	}
	var types []TypeRule
	for i, entry := range raws {
		var rule TypeRule
		err := strictDecode(entry, &rule)
		if err == nil {
			err = rule.validate()
		}
		switch {
		case err != nil:
		case len(types) == maxUserTypes:
			err = fmt.Errorf("only %d type styles are kept", maxUserTypes)
		case slices.ContainsFunc(types, func(other TypeRule) bool { return other.Target == rule.Target }):
			err = errors.New("another style has the same target")
		}
		if err != nil {
			d.issues = append(d.issues, Issue{Rule: from + i, ID: "", Message: sentence(err)})
			continue
		}
		types = append(types, rule)
	}
	return types
}

// ruleList is the document's rules, at most maxDocumentRules of them; false
// when the rules member is not a list.
func (d *ruleDocument) ruleList() ([]json.RawMessage, bool) {
	var raws []json.RawMessage
	if raw, ok := d.members["rules"]; ok {
		if err := strictDecode(raw, &raws); err != nil {
			d.envelopef("The rules member is not a list.")
			return nil, false
		}
	}
	if len(raws) > maxDocumentRules {
		d.envelopef("Only the first %d rules of the document are read.", maxDocumentRules)
		raws = raws[:maxDocumentRules]
	}
	return raws, true
}

// readableID is the id of a rule that did not decode, when it has one.
func readableID(raw json.RawMessage, decoded string) string {
	if decoded != "" {
		return boundedText(decoded, visuals.MaxRuleIDBytes)
	}
	var probe struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &probe) == nil {
		return boundedText(probe.ID, visuals.MaxRuleIDBytes)
	}
	return ""
}

func boundedText(text string, limit int) string {
	if len(text) > limit || !utf8.ValidString(text) {
		return ""
	}
	return text
}

// sentence makes an error a sentence for a person: capitalized, with a period.
func sentence(err error) string {
	text := err.Error()
	if text == "" {
		return "The rule is invalid."
	}
	first, size := utf8.DecodeRuneInString(text)
	text = string(unicode.ToUpper(first)) + text[size:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return text
}

// strictDecode decodes one JSON value, rejecting unknown fields and trailing data.
func strictDecode(data []byte, into any) error {
	if len(data) == 0 {
		return errors.New("missing value")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}
