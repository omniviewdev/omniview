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
	maxNameBytes    = 128
	maxAuthorBytes  = 256
	maxValueBytes   = 256
	maxSubjectBytes = 1 << 10
)

const documentVersion = 1

var (
	// ErrUnavailable says the settings database cannot be read, so nothing is written to it.
	ErrUnavailable = errors.New("the check settings are not available")
	// ErrDamaged says the document of the connection cannot be read, or a newer version wrote it. It is left as it is.
	ErrDamaged = errors.New("the check settings of the connection cannot be read")
	// ErrInvalid says a setting is past a bound or is not well formed.
	ErrInvalid = errors.New("the check setting is not valid")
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

// encode writes a document that is within its bounds.
func (d Document) encode() (string, error) {
	out := storedDocument{Version: documentVersion, Off: d.Off, Checks: map[string]storedCheck{}, Suppressions: nil}
	for id, chosen := range d.Checks {
		out.Checks[id] = storedCheck(chosen)
	}
	for _, s := range d.Suppressions {
		out.Suppressions = append(out.Suppressions, storedSuppression{
			ID: s.ID, Scope: s.Scope, Finding: s.Finding, Subject: s.Subject, Check: s.Check, Dimension: s.Dimension,
			Value: s.Value, Reason: s.Reason, Expires: s.Expires, Author: s.Author, Note: s.Note, Created: s.Created,
		})
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	// A parameter is kept as it was given, and takes the room it was given.
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(out); err != nil || text.Len() > MaxDocumentBytes {
		return "", ErrInvalid
	}
	return text.String(), nil
}

// decode reads a stored document. Whatever this version did not write is damaged.
func decode(stored any) (Document, error) {
	text, ok := stored.(string)
	if !ok || len(text) > MaxDocumentBytes {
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
		if !isText(name, 1, maxNameBytes) || len(value) > MaxParamBytes || !json.Valid(value) {
			return ErrInvalid
		}
	}
	return nil
}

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
	if !isText(s.ID, 1, maxNameBytes) || !isText(s.Finding, 0, maxSubjectBytes) || !isText(s.Subject, 0, maxSubjectBytes) ||
		!isText(s.Check, 0, maxNameBytes) || !isText(s.Dimension, 0, maxValueBytes) || !isText(s.Value, 0, maxValueBytes) ||
		!isText(s.Author, 0, maxAuthorBytes) || !isText(s.Note, 0, MaxNoteBytes) {
		return ErrInvalid
	}
	return nil
}

// isText says whether s is within its bounds and holds no control, format or line separating character.
func isText(s string, least, most int) bool {
	if len(s) < least || len(s) > most || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
	})
}
