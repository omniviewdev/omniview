package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The bounds of one document.
const (
	MaxChecks        = 512
	MaxParams        = 64
	MaxParamBytes    = 4 << 10
	MaxSuppressions  = 1000
	MaxNoteBytes     = 1 << 10
	MaxDocumentBytes = 1 << 20
)

// The bounds of the names in a document.
const (
	maxNameBytes   = 128
	maxAuthorBytes = 256
	maxValueBytes  = 256
	// The key of a subject holds the fingerprints of its environment and its address, each as long as their source makes
	// them: far past this, and the document's own bound is near.
	maxSubjectBytes = 64 << 10
)

const documentVersion = 1

var (
	// ErrUnavailable says the settings database cannot be read, so nothing is written to it.
	ErrUnavailable = errors.New("the check settings are not available")
	// ErrDamaged says the document of the connection cannot be read, or a newer version wrote it. It is left as it is.
	ErrDamaged = errors.New("the check settings of the connection cannot be read")
	// ErrInvalid says a setting is past a bound or is not well formed.
	ErrInvalid = errors.New("the check setting is not valid")
	// ErrChanged says what a change was asked about is no longer what holds, so nothing was written.
	ErrChanged = errors.New("the check settings are no longer what the change was asked about")
	// ErrRemoved says the settings of the connection were erased since the change was begun, so nothing was written.
	ErrRemoved = errors.New("the check settings of the connection were erased since")
)

// Document is what a person set for the checks of one connection of a plugin.
type Document struct {
	// Off says no check runs on the connection.
	Off bool
	// Checks are the choices about single checks, by id.
	Checks map[string]Check
	// Suppressions are ordered by id.
	Suppressions []Suppression
}

// Check is what a person set for one check.
type Check struct {
	// Enabled is nil for a check whose maturity decides.
	Enabled *bool
	// Params are the values given to parameters, as JSON by name.
	Params map[string]json.RawMessage
	// Severity is empty to keep the one the check declares.
	Severity severity.Severity
}

// Suppression is a suppression and who made it.
type Suppression struct {
	checks.Suppression

	Author, Note string
	Created      time.Time
}

// Check says whether a check runs on the connection and with what. development says this is a development profile: only
// there is a sandbox check on without being asked for.
func (d Document) Check(info checks.CheckInfo, development bool) checks.CheckSettings {
	chosen := d.Checks[info.ID]
	enabled := info.Maturity == check.MaturityStable || (info.Maturity == check.MaturitySandbox && development)
	if chosen.Enabled != nil {
		enabled = *chosen.Enabled
	}
	return checks.CheckSettings{Enabled: enabled && !d.Off, Params: cloneParams(chosen.Params), Severity: chosen.Severity}
}

// TurnedOff says that a person turned the check off, where one that is off may ship so.
func (d Document) TurnedOff(id string) bool {
	enabled := d.Checks[id].Enabled
	return enabled != nil && !*enabled
}

func (d Document) clone() Document {
	out := Document{Off: d.Off, Checks: make(map[string]Check, len(d.Checks)), Suppressions: slices.Clone(d.Suppressions)}
	for id, chosen := range d.Checks {
		out.Checks[id] = chosen.clone()
	}
	return out
}

func (c Check) clone() Check {
	if c.Enabled != nil {
		enabled := *c.Enabled
		c.Enabled = &enabled
	}
	c.Params = cloneParams(c.Params)
	return c
}

func cloneParams(params map[string]json.RawMessage) map[string]json.RawMessage {
	out := maps.Clone(params)
	for name, value := range out {
		out[name] = bytes.Clone(value)
	}
	return out
}

func (d Document) empty() bool { return !d.Off && len(d.Checks) == 0 && len(d.Suppressions) == 0 }

// ended says the suppression holds no longer.
func (s Suppression) ended(now time.Time) bool { return !s.Expires.IsZero() && !now.Before(s.Expires) }

// prune drops the suppressions that have ended.
func (d *Document) prune(now time.Time) {
	d.Suppressions = slices.DeleteFunc(d.Suppressions, func(s Suppression) bool { return s.ended(now) })
}

// suppression is where the one with the id is, or belongs.
func (d Document) suppression(id string) (int, bool) {
	return slices.BinarySearchFunc(d.Suppressions, id, func(s Suppression, id string) int { return strings.Compare(s.ID, id) })
}

// The document as it is stored.
type storedDocument struct {
	Version      int                    `json:"version"`
	Off          bool                   `json:"off"`
	Checks       map[string]storedCheck `json:"checks,omitempty"`
	Suppressions []storedSuppression    `json:"suppressions,omitempty"`
}

type storedCheck struct {
	Enabled  *bool                      `json:"enabled,omitempty"`
	Params   map[string]json.RawMessage `json:"params,omitempty"`
	Severity severity.Severity          `json:"severity,omitempty"`
}

type storedSuppression struct {
	ID        string                   `json:"id"`
	Scope     checks.SuppressionScope  `json:"scope"`
	Finding   string                   `json:"finding,omitempty"`
	Subject   string                   `json:"subject,omitempty"`
	Check     string                   `json:"check,omitempty"`
	Dimension string                   `json:"dimension,omitempty"`
	Value     string                   `json:"value,omitempty"`
	Reason    checks.SuppressionReason `json:"reason,omitempty"`
	Expires   time.Time                `json:"expires,omitzero"`
	Author    string                   `json:"author,omitempty"`
	Note      string                   `json:"note,omitempty"`
	Created   time.Time                `json:"created,omitzero"`
}

func stored(s Suppression) storedSuppression {
	return storedSuppression{
		ID: s.ID, Scope: s.Scope, Finding: s.Finding, Subject: s.Subject, Check: s.Check, Dimension: s.Dimension,
		Value: s.Value, Reason: s.Reason, Expires: s.Expires, Author: s.Author, Note: s.Note, Created: s.Created,
	}
}

// encode writes a document that is within its bounds.
func (d Document) encode() (string, error) {
	out := storedDocument{Version: documentVersion, Off: d.Off, Checks: map[string]storedCheck{}, Suppressions: nil}
	for id, chosen := range d.Checks {
		out.Checks[id] = storedCheck(chosen)
	}
	for _, s := range d.Suppressions {
		out.Suppressions = append(out.Suppressions, stored(s))
	}
	text, err := written(out)
	if err != nil || len(text) > MaxDocumentBytes {
		return "", ErrInvalid
	}
	return string(text), nil
}

// written is the text of a value as a document holds it, which the size bound measures. What is not escaped takes no
// more room than it was given.
func written(value any) ([]byte, error) {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(value)
	return text.Bytes(), err
}

// decode reads a stored document. Whatever this version did not write is damaged.
func decode(stored any) (Document, error) {
	text, ok := stored.(string)
	if !ok || len(text) > MaxDocumentBytes {
		return Document{}, ErrDamaged
	}
	if !saysOneThing(text) {
		return Document{}, ErrDamaged
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	var in storedDocument
	if decoder.Decode(&in) != nil || in.Version != documentVersion {
		return Document{}, ErrDamaged
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Document{}, ErrDamaged
	}
	// Before anything is copied or sorted.
	if len(in.Checks) > MaxChecks || len(in.Suppressions) > MaxSuppressions {
		return Document{}, ErrDamaged
	}
	out := Document{Off: in.Off, Checks: make(map[string]Check, len(in.Checks)), Suppressions: nil}
	for id, chosen := range in.Checks {
		out.Checks[id] = Check(chosen)
	}
	for _, s := range in.Suppressions {
		out.Suppressions = append(out.Suppressions, Suppression{
			Suppression: checks.Suppression{
				ID: s.ID, Scope: s.Scope, Finding: s.Finding, Subject: s.Subject, Check: s.Check,
				Dimension: s.Dimension, Value: s.Value, Reason: s.Reason, Expires: s.Expires,
			},
			Author: s.Author, Note: s.Note, Created: s.Created,
		})
	}
	slices.SortFunc(out.Suppressions, func(a, b Suppression) int { return strings.Compare(a.ID, b.ID) })
	repeated := slices.CompactFunc(slices.Clone(out.Suppressions), func(a, b Suppression) bool { return a.ID == b.ID })
	if len(repeated) != len(out.Suppressions) || out.validate() != nil {
		return Document{}, ErrDamaged
	}
	return out, nil
}

// saysOneThing says that a document is an object that names each of its members once, as this version spells it, that
// says whether it is off, and whose checks and suppressions name nothing twice either. The decoder takes the last of
// two, and a member of a struct in any case of letters: a second "off" or "enabled" must not turn anything on.
func saysOneThing(text string) bool {
	off := false
	return members([]byte(text), exactly, func(name string, value json.RawMessage) bool {
		switch name {
		case "version":
			return true
		case "off":
			off = string(value) == "true" || string(value) == "false"
			return off
		case "checks":
			// Ids are told apart by case, the members of a check are not.
			return members(value, exactly, func(_ string, check json.RawMessage) bool {
				return members(check, strings.ToLower, func(member string, params json.RawMessage) bool {
					return !strings.EqualFold(member, "params") || members(params, exactly, anyValue)
				})
			})
		case "suppressions":
			var list []json.RawMessage
			return json.Unmarshal(value, &list) == nil && !slices.ContainsFunc(list, func(s json.RawMessage) bool {
				return !members(s, strings.ToLower, anyValue)
			})
		}
		return false
	}) && off
}

func exactly(name string) string { return name }

func anyValue(string, json.RawMessage) bool { return true }

// members says that raw is null, or an object that names no member twice, as fold tells names apart, and whose members
// each pass.
func members(raw json.RawMessage, fold func(string) string, pass func(string, json.RawMessage) bool) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	open, err := decoder.Token()
	if err != nil || (open != nil && open != json.Delim('{')) {
		return false
	}
	seen := map[string]bool{}
	for open != nil && decoder.More() {
		token, tokenErr := decoder.Token()
		name, _ := token.(string)
		var value json.RawMessage
		if tokenErr != nil || seen[fold(name)] || decoder.Decode(&value) != nil || !pass(name, value) {
			return false
		}
		seen[fold(name)] = true
	}
	return true
}

// addition is what a change can add to a document: a check or a suppression, and the room it takes.
type addition struct {
	check, suppression string
	bytes              int
}

func (a addition) empty() bool { return a.check == "" && a.suppression == "" }

func addedCheck(id string, chosen Check) addition {
	text, err := written(map[string]storedCheck{id: storedCheck(chosen)})
	if err != nil {
		return addition{check: id, suppression: "", bytes: MaxDocumentBytes}
	}
	return addition{check: id, suppression: "", bytes: len(text)}
}

func addedSuppression(s Suppression) addition {
	text, err := written(stored(s))
	if err != nil {
		return addition{check: "", suppression: s.ID, bytes: MaxDocumentBytes}
	}
	return addition{check: "", suppression: s.ID, bytes: len(text) + 1}
}

// documentOverhead is room for what a document holds beside its entries.
const documentOverhead = 128

// sizes are the entries a document can come to hold, each with the most room it takes.
type sizes struct{ checks, suppressions map[string]int }

func newSizes() sizes { return sizes{checks: map[string]int{}, suppressions: map[string]int{}} }

func (s sizes) add(a addition) {
	switch {
	case a.check != "":
		s.checks[a.check] = max(s.checks[a.check], a.bytes)
	case a.suppression != "":
		s.suppressions[a.suppression] = max(s.suppressions[a.suppression], a.bytes)
	}
}

func (s sizes) document(d Document) {
	for id, chosen := range d.Checks {
		s.add(addedCheck(id, chosen))
	}
	now := time.Now()
	for _, suppression := range d.Suppressions {
		if !suppression.ended(now) {
			s.add(addedSuppression(suppression))
		}
	}
}

func (s sizes) within() bool {
	total := documentOverhead
	for _, entries := range []map[string]int{s.checks, s.suppressions} {
		for _, n := range entries {
			total += n
		}
	}
	return len(s.checks) <= MaxChecks && len(s.suppressions) <= MaxSuppressions && total <= MaxDocumentBytes
}

// validate checks every bound of the document but that of its size, which encode checks.
func (d Document) validate() error {
	if len(d.Checks) > MaxChecks || len(d.Suppressions) > MaxSuppressions {
		return ErrInvalid
	}
	for id, chosen := range d.Checks {
		if err := validateCheck(id, chosen); err != nil {
			return err
		}
	}
	for _, s := range d.Suppressions {
		if err := validateSuppression(s); err != nil {
			return err
		}
	}
	return nil
}

func validateCheck(id string, chosen Check) error {
	if !isText(id, 1, maxNameBytes) || len(chosen.Params) > MaxParams ||
		(chosen.Severity != "" && !chosen.Severity.Valid()) {
		return ErrInvalid
	}
	for name, value := range chosen.Params {
		if !isText(name, 1, maxNameBytes) || len(value) > MaxParamBytes || !json.Valid(value) || !utf8.Valid(value) {
			return ErrInvalid
		}
	}
	return nil
}

// ValidSuppression says whether the store takes the suppression, before anybody is asked about it.
func ValidSuppression(s Suppression) error { return validateSuppression(s) }

func validateSuppression(s Suppression) error {
	switch s.Scope {
	case checks.SuppressByFinding, checks.SuppressBySubject, checks.SuppressByCheck, checks.SuppressByCheckIn,
		checks.SuppressByConnection:
	default:
		return ErrInvalid
	}
	switch s.Reason {
	case "", checks.SuppressAcceptedRisk, checks.SuppressFalsePositive, checks.SuppressNotApplicable,
		checks.SuppressHandledElsewhere, checks.SuppressOther:
	default:
		return ErrInvalid
	}
	// The finding and the subject are keys, which nobody reads: they are what the engine made them.
	if !isText(s.ID, 1, maxNameBytes) || !isKey(s.Finding) || !isKey(s.Subject) ||
		!isText(s.Check, 0, maxNameBytes) || !isText(s.Dimension, 0, maxValueBytes) || !isText(s.Value, 0, maxValueBytes) ||
		!isText(s.Author, 0, maxAuthorBytes) || !isText(s.Note, 0, MaxNoteBytes) {
		return ErrInvalid
	}
	return nil
}

func isKey(s string) bool { return len(s) <= maxSubjectBytes && utf8.ValidString(s) }

// isText says whether s is within its bounds and holds no control, format or line separating character.
func isText(s string, least, most int) bool {
	if len(s) < least || len(s) > most || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
	})
}
