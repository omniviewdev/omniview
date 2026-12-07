// Package derived is the host's derived-metadata store. Plugins derive facts
// while they build an observation (resourcev2.DerivedFacts); the host adds the
// facts every observation has (name, type, scope dimensions, labels) and keeps
// them per entity, keyed by the canonical address. Projections read those facts
// through declarative rules. Visuals are the first projection: user rules and
// plugin packs resolve to interned styles that the UI only renders.
package derived

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
)

// Tone is a theme color a style tints with.
type Tone string

// The tones the kit draws.
const (
	ToneNeutral Tone = "neutral"
	ToneOrange  Tone = "orange"
	ToneGreen   Tone = "green"
	ToneBlue    Tone = "blue"
	TonePurple  Tone = "purple"
	TonePink    Tone = "pink"
	ToneRed     Tone = "red"
	ToneTeal    Tone = "teal"
)

func validTone(tone Tone) bool {
	switch tone {
	case ToneNeutral, ToneOrange, ToneGreen, ToneBlue, TonePurple, TonePink, ToneRed, ToneTeal:
		return true
	}
	return false
}

// Mode says how the UI draws an asset: a monochrome mask tinted by tone and
// theme, or full-color art.
type Mode string

// The asset modes.
const (
	ModeMask  Mode = "mask"
	ModeImage Mode = "image"
)

// Style is what a rule or type default sets: a kit glyph, an asset, a tone and
// an identity, each resolved independently by precedence.
type Style struct {
	Icon     string `json:"icon,omitempty"`
	Asset    string `json:"asset,omitempty"`
	Tone     Tone   `json:"tone,omitempty"`
	Identity string `json:"identity,omitempty"`
}

func (s Style) empty() bool { return s.Icon == "" && s.Asset == "" && s.Tone == "" && s.Identity == "" }

// PluginTarget names the plugin whose connections or folders a rule targets.
type PluginTarget struct {
	Plugin string `json:"plugin"`
}

// Target selects what a rule applies to: resources of one provider whose type is
// exact, matches "<prefix>/*" or is any ("*"); or one plugin's connections or
// folders. Exactly one form is set.
type Target struct {
	Provider   string        `json:"provider,omitempty"`
	Type       string        `json:"type,omitempty"`
	Connection *PluginTarget `json:"connection,omitempty"`
	Folder     *PluginTarget `json:"folder,omitempty"`
}

// Op is a selector operation.
type Op string

// The selector operations. There are no expressions and no regular expressions.
const (
	OpEq      Op = "eq"
	OpIn      Op = "in"
	OpPresent Op = "present"
)

// Selector tests one fact. A keyed test reads one key of a stringMap fact;
// eq and in on a strings fact test any element. A rule's selectors all hold.
type Selector struct {
	Field  string   `json:"field"`
	Key    string   `json:"key,omitempty"`
	Op     Op       `json:"op"`
	Value  *Scalar  `json:"value,omitempty"`
	Values []Scalar `json:"values,omitempty"`
}

// Rule maps the entities its target and selectors match to a style. A rule with
// Part applies to the parts of that category instead of the entity.
type Rule struct {
	ID        string     `json:"id"`
	Label     string     `json:"label,omitempty"`
	Enabled   *bool      `json:"enabled,omitempty"`
	Target    Target     `json:"target"`
	When      []Selector `json:"when,omitempty"`
	Part      string     `json:"part,omitempty"`
	Style     Style      `json:"style"`
	Propagate *bool      `json:"propagate,omitempty"`
	Order     int64      `json:"order,omitempty"`
}

func (r *Rule) enabled() bool { return r.Enabled == nil || *r.Enabled }

// ScalarKind is the type of a selector value.
type ScalarKind uint8

// The selector value types.
const (
	ScalarString ScalarKind = iota + 1
	ScalarNumber
	ScalarBool
)

// Scalar is a selector value: a string, a finite number or a boolean. It is
// comparable, so compiled rules index by it.
type Scalar struct {
	kind ScalarKind
	text string
	num  float64
}

// StringScalar returns a string selector value.
func StringScalar(value string) Scalar { return Scalar{kind: ScalarString, text: value, num: 0} }

// NumberScalar returns a numeric selector value. -0 is 0.
func NumberScalar(value float64) Scalar {
	if value == 0 {
		value = 0
	}
	return Scalar{kind: ScalarNumber, text: "", num: value}
}

// BoolScalar returns a boolean selector value.
func BoolScalar(value bool) Scalar {
	var num float64
	if value {
		num = 1
	}
	return Scalar{kind: ScalarBool, text: "", num: num}
}

// Kind reports the value's type; zero for an unset value.
func (s Scalar) Kind() ScalarKind { return s.kind }

// MarshalJSON encodes the plain JSON value.
func (s Scalar) MarshalJSON() ([]byte, error) {
	switch s.kind {
	case ScalarString:
		return json.Marshal(s.text)
	case ScalarNumber:
		return json.Marshal(s.num)
	case ScalarBool:
		return json.Marshal(s.num != 0)
	}
	return nil, errors.New("unset selector value")
}

// UnmarshalJSON decodes a plain JSON string, number or boolean.
func (s *Scalar) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return errors.New("missing selector value")
	}
	switch data[0] {
	case '"':
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		*s = StringScalar(text)
	case 't', 'f':
		var value bool
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		*s = BoolScalar(value)
	case 'n', '[', '{':
		return errors.New("a selector value is a string, a number or a boolean")
	default:
		var value float64
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		*s = NumberScalar(value)
	}
	return nil
}

// Issue reports a skipped rule (or, at index -1, a document problem) without
// failing the rest of the document.
type Issue struct {
	Rule    int    `json:"index"`
	ID      string `json:"rule,omitempty"`
	Message string `json:"message"`
}

// Rule and document bounds. Text bounds count UTF-8 bytes unless noted.
const (
	// MaxUserRules bounds the user rules a document holds.
	MaxUserRules      = 1024
	maxDocumentRules  = 4 * MaxUserRules
	maxDisabledPacks  = 256
	maxSelectors      = 8
	maxSelectorValues = 32
	maxRuleIDBytes    = 128
	maxLabelRunes     = 128
	maxIdentityBytes  = 256
	maxIconBytes      = 64
	maxValueBytes     = 256
	maxFieldBytes     = 64
	maxKeyBytes       = 256
	maxProviderBytes  = 128
	maxTypeBytes      = 256
	maxPluginBytes    = 128
	maxPackIDBytes    = 128
	maxSafeInteger    = 1<<53 - 1
	userRulePrefix    = "user/"
	userDocVersion    = 2
)

// Rules is a parsed user rule document: its valid rules in document order.
type Rules struct {
	revision int64
	rules    []Rule
	index    []int // each valid rule's index in the document
	disabled []string
}

// Revision is the document's revision.
func (r Rules) Revision() int64 { return r.revision }

// List is the valid rules in document order; callers must not modify it.
func (r Rules) List() []Rule { return r.rules }

// DisabledPacks lists the pack ids the person turned off.
func (r Rules) DisabledPacks() []string { return r.disabled }

// AssetIDs lists, sorted and once each, the store assets valid rules reference,
// enabled or not.
func (r Rules) AssetIDs() []string {
	var ids []string
	for i := range r.rules {
		if asset := r.rules[i].Style.Asset; asset != "" && !slices.Contains(ids, asset) {
			ids = append(ids, asset)
		}
	}
	slices.Sort(ids)
	return ids
}

// ParseUserRules reads a settings document (version 2):
//
//	{"version": 2, "revision": N, "rules": [Rule...], "packs": {"disabled": [packID...]}}
//
// It never fails the document: an invalid rule is skipped and reported by its
// index, a document problem is reported at index -1. An empty document is empty.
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
		rule, err := decodeRule(raw)
		id := readableID(raw, rule.ID)
		if err == nil {
			err = validateRule(&rule, ruleContext{user: true, assets: nil})
		}
		switch {
		case err != nil:
		case len(out.rules) == MaxUserRules:
			err = fmt.Errorf("only %d rules are kept", MaxUserRules)
		case slices.ContainsFunc(out.rules, func(other Rule) bool { return other.ID == rule.ID }):
			err = errors.New("another rule has the same id")
		}
		if err != nil {
			d.issues = append(d.issues, Issue{Rule: i, ID: id, Message: sentence(err)})
			continue
		}
		out.rules = append(out.rules, rule)
		out.index = append(out.index, i)
	}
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
		case "version", "revision", "rules", "packs":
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
		case !validPackID(id):
			d.envelopef("%q is not a pack id.", id)
		case !slices.Contains(disabled, id):
			disabled = append(disabled, id)
		}
	}
	return disabled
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

// ValidateRule checks a user rule draft as ParseUserRules checks a stored one.
func ValidateRule(rule Rule) error {
	return validateRule(&rule, ruleContext{user: true, assets: nil})
}

// readableID is the id of a rule that did not decode, when it has one.
func readableID(raw json.RawMessage, decoded string) string {
	if decoded != "" {
		return boundedText(decoded, maxRuleIDBytes)
	}
	var probe struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &probe) == nil {
		return boundedText(probe.ID, maxRuleIDBytes)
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

func decodeRule(raw json.RawMessage) (Rule, error) {
	var rule Rule
	if err := strictDecode(raw, &rule); err != nil {
		var probe Rule
		_ = json.Unmarshal(raw, &probe)
		return probe, fmt.Errorf("the rule is not well formed: %s", jsonProblem(err))
	}
	return rule, nil
}

// jsonProblem words a decoding error without echoing document content.
func jsonProblem(err error) string {
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return "invalid JSON"
	case errors.As(err, &kind):
		if kind.Field != "" {
			return kind.Field + " has the wrong type"
		}
		return "a value has the wrong type"
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return strings.TrimPrefix(err.Error(), "json: ")
	}
	return err.Error()
}

// ruleContext is what validation needs beyond the rule: whether it is a user
// rule (store asset ids, "user/" ids) or a pack's (pack-local assets).
type ruleContext struct {
	user   bool
	assets map[string]Mode
}

func validateRule(rule *Rule, context ruleContext) error {
	if err := validateRuleID(rule.ID, context.user); err != nil {
		return err
	}
	if utf8.RuneCountInString(rule.Label) > maxLabelRunes || !plainText(rule.Label) {
		return fmt.Errorf("the label is longer than %d characters or has control characters", maxLabelRunes)
	}
	kind, err := validateTarget(rule.Target)
	if err != nil {
		return err
	}
	if len(rule.When) > maxSelectors {
		return fmt.Errorf("a rule has at most %d conditions", maxSelectors)
	}
	for i := range rule.When {
		if err = validateSelector(&rule.When[i]); err != nil {
			return fmt.Errorf("condition %d: %w", i+1, err)
		}
	}
	if rule.Part != "" && (kind != targetResource || !factName(rule.Part)) {
		return errors.New("a part is a category name of a resource rule")
	}
	if rule.Propagate != nil && (kind != targetResource || rule.Part != "") {
		return errors.New("only resource rules propagate to the resources they control")
	}
	if rule.Order < -maxSafeInteger || rule.Order > maxSafeInteger {
		return errors.New("the order is out of range")
	}
	return validateStyle(rule.Style, context)
}

// validateRuleID admits "user/<id text>" for a user rule and id text for a
// pack rule.
func validateRuleID(id string, user bool) error {
	if user {
		rest, ok := strings.CutPrefix(id, userRulePrefix)
		if !ok || rest == "" || len(id) > maxRuleIDBytes || !idText(rest) {
			return errors.New(`the id is not "user/" followed by letters, digits and . _ : / -`)
		}
		return nil
	}
	if id == "" || len(id) > maxRuleIDBytes || !idText(id) {
		return errors.New("the id is not 1 to 128 letters, digits and . _ : / -")
	}
	return nil
}

type targetKind uint8

const (
	targetResource targetKind = iota + 1
	targetConnection
	targetFolder
)

func validateTarget(target Target) (targetKind, error) {
	forms := 0
	var kind targetKind
	if target.Provider != "" || target.Type != "" {
		forms, kind = forms+1, targetResource
	}
	if target.Connection != nil {
		forms, kind = forms+1, targetConnection
	}
	if target.Folder != nil {
		forms, kind = forms+1, targetFolder
	}
	if forms != 1 {
		return 0, errors.New("the target is one of {provider, type}, {connection: {plugin}} or {folder: {plugin}}")
	}
	switch kind {
	case targetConnection:
		if !pluginID(target.Connection.Plugin) {
			return 0, errors.New("the target's plugin is not a plugin id")
		}
	case targetFolder:
		if !pluginID(target.Folder.Plugin) {
			return 0, errors.New("the target's plugin is not a plugin id")
		}
	case targetResource:
		if target.Provider == "" || len(target.Provider) > maxProviderBytes || !plainText(target.Provider) {
			return 0, errors.New("the target's provider is missing or invalid")
		}
		if !typePattern(target.Type) {
			return 0, errors.New(`the target's type is an exact type, "<prefix>/*" or "*"`)
		}
	}
	return kind, nil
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

func validateSelector(selector *Selector) error {
	if !fieldName(selector.Field) {
		return errors.New("the field is not a fact name")
	}
	if selector.Key != "" && (len(selector.Key) > maxKeyBytes || !plainText(selector.Key)) {
		return errors.New("the key is longer than 256 bytes or has control characters")
	}
	switch selector.Op {
	case OpPresent:
		if selector.Value != nil || selector.Values != nil {
			return errors.New("present takes no value")
		}
	case OpEq:
		if selector.Value == nil || selector.Values != nil {
			return errors.New("eq takes one value")
		}
		return validateScalar(*selector.Value)
	case OpIn:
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
func validateInValues(values []Scalar) error {
	if len(values) == 0 || len(values) > maxSelectorValues {
		return fmt.Errorf("in takes 1 to %d values", maxSelectorValues)
	}
	for _, value := range values {
		if value.kind != values[0].kind {
			return errors.New("the values of in have one type")
		}
		if err := validateScalar(value); err != nil {
			return err
		}
	}
	return nil
}

func validateScalar(value Scalar) error {
	switch value.kind {
	case ScalarString:
		if len(value.text) > maxValueBytes || !utf8.ValidString(value.text) {
			return errors.New("a text value is longer than 256 bytes or is not UTF-8")
		}
	case ScalarNumber:
		if math.IsNaN(value.num) || math.IsInf(value.num, 0) {
			return errors.New("a number is not finite")
		}
	case ScalarBool:
	default:
		return errors.New("a value is a string, a number or a boolean")
	}
	return nil
}

func validateStyle(style Style, context ruleContext) error {
	if style.empty() {
		return errors.New("the style sets no icon, asset, tone or identity")
	}
	if style.Icon != "" && !iconName(style.Icon) {
		return errors.New("the icon is not a glyph name")
	}
	if style.Asset != "" {
		if context.user {
			if !visualassets.ValidID(style.Asset) {
				return errors.New("the asset is not an uploaded image id")
			}
		} else if _, ok := context.assets[style.Asset]; !ok {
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

func pluginID(id string) bool {
	if id == "" || len(id) > maxPluginBytes {
		return false
	}
	for i := range len(id) {
		if c := id[i]; !asciiAlnum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// validPackID is "<pluginId>/<name>" with id characters.
func validPackID(id string) bool {
	plugin, rest, ok := strings.Cut(id, "/")
	return ok && len(id) <= maxPackIDBytes && pluginID(plugin) && rest != "" && idText(rest)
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
