package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// maxRequestBytes bounds the JSON text of a request. It is checked before anything of the text is decoded.
const maxRequestBytes = 4 << 20

// maxRequestDepth is deeper than the deepest member of a request, a scope entry of a subject's address.
const maxRequestDepth = 8

// The names of the members whose values the scanner holds to bounds of their own.
const (
	memberSubjects = "subjects"
	memberSignals  = "signals"
	memberPluginID = "pluginId"
	memberSession  = "session"
	memberWhere    = "where"
	memberValues   = "values"
	memberInclude  = "include"
	memberExclude  = "exclude"
	memberStates   = "states"

	memberTransport = "transport"
)

const (
	// maxMemberBytes is longer than the longest member name of a request.
	maxMemberBytes = 16
	// maxEscape is the most bytes of JSON that one byte of a text is written as, as \u0000 writes it.
	maxEscape = 6
)

type catalogRequest struct {
	Subject subjectRequest `json:"subject"`
}

type queryRequest struct {
	Subjects []subjectRequest `json:"subjects"`
	Signals  []string         `json:"signals"`
	Window   windowRequest    `json:"window"`
}

type watchRequest struct {
	Session    string           `json:"session"`
	Subjects   []subjectRequest `json:"subjects"`
	Signals    []string         `json:"signals"`
	Window     windowRequest    `json:"window"`
	IntervalMs int64            `json:"intervalMs"`
	Transport  string           `json:"transport"`
}

type openRequest struct {
	Session string         `json:"session"`
	Subject subjectRequest `json:"subject"`
	Signal  string         `json:"signal"`
	// Selection is nil when the request has none, which asks for the default sources.
	Selection *selectionRequest `json:"selection"`
	Since     int64             `json:"since"`
	Tail      int64             `json:"tail"`
	Follow    bool              `json:"follow"`
	Previous  bool              `json:"previous"`
	Transport string            `json:"transport"`
}

// live is the request of the hub for a signal of the kind of the subject.
func (r openRequest) live(kind signals.Kind, origin signals.QuerySubject, current func() error) hub.LiveRequest {
	selection := signals.DefaultSelection()
	if r.Selection != nil {
		selection = r.Selection.selection()
	}
	return hub.LiveRequest{
		Origin: origin, Signal: r.Signal, Kind: kind, Selection: selection, Since: r.Since, Tail: r.Tail, Follow: r.Follow, Previous: r.Previous, Current: current,
	}
}

// openLogRequest asks for the log of a subject, or has the log of another session of the window read on, when it has Resume and nothing else but the session and transport.
type openLogRequest struct {
	openRequest

	Resume *resumeRequest `json:"resume"`
}

// resumeRequest is the session whose log is read on, which ends, and the number of the line to read from: the first that is held when that is later.
type resumeRequest struct {
	Session string `json:"session"`
	From    uint64 `json:"from"`
}

// countRequest asks for the lines of a log from a number on, without those of the sources that it excludes.
type countRequest struct {
	From    uint64   `json:"from"`
	Exclude []string `json:"exclude"`
}

type selectionChange struct {
	Selection *selectionRequest `json:"selection"`
}

type selectionRequest struct {
	Rules   []ruleRequest `json:"rules"`
	Include []string      `json:"include"`
	Exclude []string      `json:"exclude"`
	Limit   int           `json:"limit"`
}

type ruleRequest struct {
	DefaultsOnly bool            `json:"defaultsOnly"`
	Text         string          `json:"text"`
	Where        []filterRequest `json:"where"`
}

type filterRequest struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
	Not    bool     `json:"not"`
}

type sourcesRequest struct {
	Text   string                `json:"text"`
	Where  []filterRequest       `json:"where"`
	States []signals.SourceState `json:"states"`
	Cursor string                `json:"cursor"`
	Limit  int                   `json:"limit"`
}

type facetValuesRequest struct {
	Key    string `json:"key"`
	Text   string `json:"text"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

func (s selectionRequest) selection() signals.Selection {
	var rules []signals.SourceRule
	for _, rule := range s.Rules {
		rules = append(rules, signals.SourceRule{DefaultsOnly: rule.DefaultsOnly, Text: rule.Text, Where: filtersOf(rule.Where)})
	}
	return signals.Selection{Rules: rules, Include: s.Include, Exclude: s.Exclude, Limit: s.Limit}
}

func filtersOf(requested []filterRequest) []signals.DimensionFilter {
	var filters []signals.DimensionFilter
	for _, filter := range requested {
		filters = append(filters, signals.DimensionFilter(filter))
	}
	return filters
}

// maxStates is more than the words that a state of a source has.
const maxStates = 16

// maxIntervalMs is the longest interval that a watch may ask for, in milliseconds.
const maxIntervalMs = int64(signals.MaxInterval / time.Millisecond)

type readRequest struct {
	Subjects []subjectRequest `json:"subjects"`
	Signals  []string         `json:"signals"`
	Window   windowRequest    `json:"window"`
	MaxRows  int              `json:"maxRows"`
	Cursor   string           `json:"cursor"`
	Mode     hub.ReadMode     `json:"mode"`
}

// subjectRequest is a subject as a frame's subject table writes it, without the number and the address key.
type subjectRequest struct {
	PluginID string `json:"pluginId"`
	resourcev2.Subject
}

type windowRequest struct {
	Current *currentRequest `json:"current"`
	Range   *rangeRequest   `json:"range"`
	Rows    *rowsRequest    `json:"rows"`
}

// currentRequest, rangeRequest and rowsRequest hold microseconds, as the times of a frame do.
type currentRequest struct {
	At           int64 `json:"at"`
	MaxSampleAge int64 `json:"maxSampleAge"`
}

type rangeRequest struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
	Step int64 `json:"step"`
}

type rowsRequest struct {
	Since int64         `json:"since"`
	Until int64         `json:"until"`
	Limit int           `json:"limit"`
	Order signals.Order `json:"order"`
}

// decode reads one request strictly. Its error carries the host's words only: nothing of the request is repeated.
func decode(encoded string, out any) error {
	if len(encoded) > maxRequestBytes {
		return classError(hub.ClassTooLarge)
	}
	// Before anything is decoded into a value, so that no list or text over its bound is ever allocated as one.
	scan := scanner{decoder: json.NewDecoder(strings.NewReader(encoded)), encoded: encoded}
	scan.decoder.UseNumber()
	if err := scan.value("", "", 0, nil); err != nil {
		return err
	}
	err := transportjson.Decode(encoded, out)
	if err == nil {
		return nil
	}
	var refused *apperror.AppError
	if errors.As(err, &refused) && refused.Code == codeLimit {
		return classError(hub.ClassTooLarge)
	}
	return classError(hub.ClassInvalid)
}

// scanner walks the tokens of a request and refuses what the decoder of a value would accept or would only refuse after
// it had allocated it: a member name that is not written as the contract writes it, a string or a list over its cap and a
// subject over the bounds of the signals wire. It keeps nothing of the request.
type scanner struct {
	decoder *json.Decoder
	encoded string
}

// fits says whether the next token is not a string, or is one whose literal is no longer than a text of limit bytes can
// be written. [json.Decoder.Token] builds a whole string before it returns it, so the literal is measured first: what
// the decoder then builds is at most maxEscape times the limit.
func (s scanner) fits(limit int) bool {
	rest := strings.TrimLeft(s.encoded[s.decoder.InputOffset():], " \t\r\n,:")
	if rest == "" || rest[0] != '"' {
		return true
	}
	for i := 1; i < len(rest); i++ {
		if i-1 > limit*maxEscape {
			return false
		}
		switch rest[i] {
		case '\\':
			i++
		case '"':
			return true
		}
	}
	// The literal is not ended: the decoder reads what there is of it before it says so.
	return len(rest)-1 <= limit*maxEscape
}

// fieldBound is the SDK's bound of a text of a datasource request, by the member that holds the text's object (none for the request itself) and the text's member,
// and zero for any other text.
func fieldBound(holder, member string) int {
	switch holder + "." + member {
	case ".connection", "about.connection", "provider.connection", "source.connection":
		return signals.MaxIDBytes
	case ".signal":
		return signals.MaxNameBytes
	case ".id", ".datasource", "datasource.id":
		return signals.MaxDatasourceIDBytes
	case ".metric":
		return signals.MaxMetricNameBytes
	case ".label", "matchers.key":
		return signals.MaxLabelKeyBytes
	case "datasource.name", "signIn.name":
		return signals.MaxDisplayBytes
	case "datasource.type":
		return signals.MaxSettingNameBytes
	case "signIn.credential", "signIn.type":
		return signals.MaxIDBytes
	case "datasource.credentialSlot", "recipe.id", "params.name", "values.name":
		return signals.MaxNameBytes
	case "values.value":
		return hub.MaxBindingValueBytes
	case "settings.name":
		return signals.MaxSettingNameBytes
	case "settings.value":
		return signals.MaxSettingValueBytes
	case "matchers.value", "params.value":
		return signals.MaxLabelValueBytes
	case "recipe.evaluator":
		return signals.MaxIDBytes
	case "recipe.expression":
		return signals.MaxRecipeExpressionBytes
	}
	return 0
}

// textBound is the most bytes of a string value of the member of the object that the member holder holds. The texts of a subject are bounded together as well, and
// no other string of a request may be longer than that.
func textBound(holder, member string, subject bool) int {
	if !subject {
		if limit := fieldBound(holder, member); limit != 0 {
			return limit
		}
	}
	switch member {
	case memberSignals:
		return signals.MaxNameBytes
	case memberPluginID:
		return signals.MaxIDBytes
	case memberSession:
		return sessionIDBytes
	case memberTransport:
		return len(transportInline)
	case "signal":
		return signals.MaxNameBytes
	case "text":
		return signals.MaxSelectionTextBytes
	case "key":
		return signals.MaxSourceLabelKeyBytes
	case memberValues:
		return signals.MaxSourceLabelValueBytes
	case memberInclude, memberExclude:
		return signals.MaxSourceIDBytes
	}
	return signals.MaxSubjectEntryBytes
}

// subjectText counts the bytes of the texts of one subject, as the SDK counts those of a subject table entry: every text
// of its route, its address and its part. The plugin id has its own bound.
type subjectText struct{ bytes int }

// value reads the value of the member name, or an element of its list, which is inside the subject when subject is not
// nil.
func (s scanner) value(holder, name string, depth int, subject *subjectText) error {
	limit := textBound(holder, name, subject != nil)
	if !s.fits(limit) {
		return classError(hub.ClassTooLarge)
	}
	token, err := s.decoder.Token()
	if err != nil {
		return classError(hub.ClassInvalid)
	}
	switch token := token.(type) {
	case string:
		if len(token) > limit {
			return classError(hub.ClassTooLarge)
		}
		if subject != nil && name != memberPluginID {
			if subject.bytes += len(token); subject.bytes > signals.MaxSubjectEntryBytes {
				return classError(hub.ClassTooLarge)
			}
		}
		return nil
	case json.Delim:
		if depth == maxRequestDepth {
			return classError(hub.ClassInvalid)
		}
		if token == '{' {
			return s.object(name, depth, subject)
		}
		return s.list(name, depth, subject)
	}
	return nil
}

func (s scanner) object(holder string, depth int, subject *subjectText) error {
	for s.decoder.More() {
		if !s.fits(maxMemberBytes) {
			return classError(hub.ClassInvalid)
		}
		token, err := s.decoder.Token()
		name, named := token.(string)
		// The members of a typed sign-in are the names of its type's fields.
		if err != nil || !named || (holder != "material" && !isMember(name)) {
			return classError(hub.ClassInvalid)
		}
		inside := subject
		if inside == nil && name == "subject" {
			inside = new(subjectText)
		}
		if err = s.value(holder, name, depth+1, inside); err != nil {
			return err
		}
	}
	return s.close()
}

func (s scanner) list(name string, depth int, subject *subjectText) error {
	limit := -1
	switch name {
	case memberSubjects:
		limit = signals.MaxSubjects
	case memberSignals:
		limit = signals.MaxSignals
	case "scope":
		limit = signals.MaxSubjectScope
	case "rules":
		limit = signals.MaxSelectionRules
	case memberWhere:
		limit = signals.MaxRuleFilters
	case memberValues:
		limit = signals.MaxFilterValues
	case memberInclude, memberExclude:
		limit = signals.MaxSelectionRefs
	case memberStates:
		limit = maxStates
	case "settings":
		limit = signals.MaxSettingFields
	case "matchers":
		limit = signals.MaxDiscoveryMatchers
	case "params":
		limit = signals.MaxRecipeParams
	case "share":
		limit = hub.MaxBindings
	case "found":
		limit = signals.MaxFoundSources
	}
	for count := 0; s.decoder.More(); count++ {
		if count == limit {
			return classError(hub.ClassTooLarge)
		}
		inside := subject
		if inside == nil && name == memberSubjects {
			inside = new(subjectText)
		}
		if err := s.value(name, name, depth+1, inside); err != nil {
			return err
		}
	}
	return s.close()
}

func (s scanner) close() error {
	if _, err := s.decoder.Token(); err != nil {
		return classError(hub.ClassInvalid)
	}
	return nil
}

// isMember says whether a request has a member of exactly this name. The decoder of a value matches a member whatever
// its case, so without this a member could be written twice under two spellings. No two of these differ in case only.
func isMember(name string) bool {
	switch name {
	case "subject", memberSubjects, memberSignals, "window", "maxRows", "cursor", "mode", memberSession, "intervalMs",
		memberPluginID, "route", "connection", "reference", "part", "kind", "name",
		"address", "incarnation", "provider", "authority", "type", "scope", "id", "dimension", "value",
		"current", "range", "rows", "at", "maxSampleAge", "from", "to", "step", "since", "until", "limit", "order",
		"signal", "selection", "tail", "follow", "previous", "rules", "defaultsOnly", "text", memberWhere, "key", memberValues, "not",
		memberInclude, memberExclude, memberStates, memberTransport,
		"datasource", "credentialSlot", "settings", "metric", "label", "matchers", "recipe", "evaluator", "expression", "params", "about", "source",
		"signIn", "credential", "material", "share", "found", "front", "resume":
		return true
	}
	return false
}

func (s subjectRequest) query() signals.QuerySubject {
	return signals.QuerySubject{PluginID: s.PluginID, Subject: s.Subject}
}

// valid checks what an admission is asked with, so that nothing over a bound of the hub reaches the resource controller.
func (s subjectRequest) valid() error {
	if len(s.PluginID) > signals.MaxIDBytes || len(s.Route.Connection) > signals.MaxIDBytes {
		return classError(hub.ClassTooLarge)
	}
	if s.PluginID == "" || resourcev2.ValidateSubject(s.Subject) != nil {
		return classError(hub.ClassInvalid)
	}
	return nil
}

// query is the hub's request for the admitted subjects, the signal ids and the window.
func (w windowRequest) query(subjects []signals.QuerySubject, ids []string) (hub.QueryRequest, error) {
	window, err := w.sdk()
	return hub.QueryRequest{Subjects: subjects, Signals: ids, Window: window, Current: nil, Background: false}, err
}

func (w windowRequest) sdk() (signals.ReadWindow, error) {
	var out signals.ReadWindow
	if current := w.Current; current != nil {
		// Checked before the conversion, which would wrap a large number into one the hub accepts.
		if current.MaxSampleAge < 0 || current.MaxSampleAge > signals.MaxInterval.Microseconds() {
			return out, classError(hub.ClassInvalid)
		}
		out.Current = &signals.CurrentRead{At: current.At, MaxSampleAge: time.Duration(current.MaxSampleAge) * time.Microsecond}
	}
	if span := w.Range; span != nil {
		out.Range = &signals.Window{From: span.From, To: span.To, Step: span.Step}
	}
	if rows := w.Rows; rows != nil {
		out.Rows = &signals.RowsRead{Since: rows.Since, Until: rows.Until, Limit: rows.Limit, Cursor: "", Order: rows.Order}
	}
	return out, nil
}
