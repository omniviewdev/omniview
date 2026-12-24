package agentcontext

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"unicode/utf16"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// MaxRecordBytes is the longest record that a window may send, as UTF-8 of its JSON.
const MaxRecordBytes = 8192

// The other bounds are those of the window's deriver (ui-next/shell/core/context/limits.ts), which cuts and counts to
// them before it sends. The host refuses a record that is over one. Text is measured in UTF-16 units, as there.
const (
	maxTitle      = 120
	maxCrumbs     = 8
	maxCrumb      = 80
	maxLabel      = 120
	maxScopeText  = 253
	maxSubjects   = 20
	maxDimensions = 2
	maxValues     = 16
	maxIdentifier = 512
	// maxWhole is the largest whole number that JavaScript holds exactly.
	maxWhole = 1<<53 - 1
	// recordVersion is the version of PageContextV1.
	recordVersion = 1
)

// Why a record was not taken. The words are fixed: no error holds a value of the record.
var (
	ErrTooLarge = errors.New("page context record is larger than the host allows")
	ErrInvalid  = errors.New("page context record refused")
)

// Decode reads the JSON of one record. It takes what the window's deriver writes and nothing else: an unknown member, a
// member spelt in another case, a repeated or a null member, a text or a list over its bound, a subject that the SDK
// refuses and a subject or a selection of another connection than the page's each refuse the whole record.
func Decode(encoded string) (*Record, error) {
	if len(encoded) > MaxRecordBytes {
		return nil, ErrTooLarge
	}
	data := []byte(encoded)
	// Repeated members, unpaired surrogates, text after the value and a deep nest.
	if resourcev2.ValidateJSON(data) != nil {
		return nil, ErrInvalid
	}
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.UseNumber()
	var tree any
	if reader.Decode(&tree) != nil {
		return nil, ErrInvalid
	}
	var d decoding
	record := d.record(tree)
	if d.refused {
		return nil, ErrInvalid
	}
	return record, nil
}

// decoding reads the parts of one record. It goes on after a part that is not as it must be, and the caller drops all
// that was read once it has refused.
type decoding struct{ refused bool }

func (d *decoding) require(holds bool) {
	if !holds {
		d.refused = true
	}
}

// object is value as an object that has no member other than those named, matched exactly.
func (d *decoding) object(value any, names ...string) map[string]any {
	object, ok := value.(map[string]any)
	d.require(ok)
	d.only(object, names...)
	return object
}

func (d *decoding) only(object map[string]any, names ...string) {
	for name := range object {
		d.require(slices.Contains(names, name))
	}
}

// text is the member name as text of at most limit UTF-16 units.
func (d *decoding) text(object map[string]any, name string, limit int) string {
	return d.asText(object[name], limit)
}

func (d *decoding) asText(value any, limit int) string {
	text, ok := value.(string)
	d.require(ok && fits(text, limit))
	return text
}

// named is text that is not empty.
func (d *decoding) named(object map[string]any, name string, limit int) string {
	text := d.text(object, name, limit)
	d.require(text != "")
	return text
}

// fits says whether text is at most limit UTF-16 units.
func fits(text string, limit int) bool {
	// A unit is at least one byte.
	if len(text) <= limit {
		return true
	}
	units := 0
	for _, r := range text {
		units += utf16.RuneLen(r)
	}
	return units <= limit
}

// whole is the member name as a whole number from least to the largest that JavaScript holds.
func (d *decoding) whole(object map[string]any, name string, least int64) int64 {
	number, _ := object[name].(json.Number)
	value, err := strconv.ParseInt(string(number), 10, 64)
	d.require(err == nil && value >= least && value <= maxWhole)
	return value
}

// list is the member name as a list of at most limit entries.
func (d *decoding) list(object map[string]any, name string, limit int) []any {
	list, ok := object[name].([]any)
	d.require(ok && len(list) <= limit)
	if len(list) > limit {
		return nil
	}
	return list
}

func (d *decoding) record(tree any) *Record {
	object := d.object(tree, "v", "visit", "page", "connection", "subject", "focus", "selection", "scope", "panel", "unsaved")
	d.require(d.whole(object, "v", recordVersion) == recordVersion)
	record := new(Record)
	record.Visit = d.whole(object, "visit", 0)
	record.Page = d.page(object["page"])
	unsaved, ok := object["unsaved"].(bool)
	d.require(ok)
	record.Unsaved = unsaved
	if _, has := object["connection"]; has {
		record.Connection = d.named(object, "connection", maxIdentifier)
	}
	if value, has := object["subject"]; has {
		record.Subject = d.subjectOf(value)
	}
	if value, has := object["focus"]; has {
		record.Focus = d.subjectOf(value)
	}
	if value, has := object["selection"]; has {
		record.Selection = d.selection(value)
	}
	if _, has := object["scope"]; has {
		record.Scope = d.scope(object)
	}
	if value, has := object["panel"]; has {
		record.Panel = d.panel(value)
	}
	d.ofThePage(record)
	return record
}

// ofThePage holds the subject and the selection to the connection that the page is read in, as the deriver does whatever
// the page is. What reaches across connections is the focus of the graph page and the panel's session.
func (d *decoding) ofThePage(record *Record) {
	elsewhere := func(subject Subject) bool { return subject.Route.Connection != record.Connection }
	d.require(record.Subject == nil || !elsewhere(*record.Subject))
	d.require(record.Selection == nil || !slices.ContainsFunc(record.Selection.Subjects, elsewhere))
}

func (d *decoding) page(value any) Page {
	object := d.object(value, "plugin", "contribution", "kind", "title", "crumbs")
	var page Page
	page.Plugin = d.text(object, "plugin", maxIdentifier)
	page.Contribution = d.text(object, "contribution", maxIdentifier)
	page.Kind = PageKind(d.text(object, "kind", maxIdentifier))
	page.Title = d.text(object, "title", maxTitle)
	switch page.Kind {
	case PageList, PageFilterList, PageDetail, PageOverview, PageCustom, PageGraph, PageExtensionView, PageHost:
	default:
		d.require(false)
	}
	for _, crumb := range d.list(object, "crumbs", maxCrumbs) {
		page.Crumbs = append(page.Crumbs, d.asText(crumb, maxCrumb))
	}
	return page
}

func (d *decoding) subjectOf(value any) *Subject {
	subject := d.subject(value)
	return &subject
}

// subject reads one subject, of the arm that its kind says. Every page kind may hold every arm: which of them a page
// has is the deriver's choice, and what an agent is shown of one is the gate's.
func (d *decoding) subject(value any) Subject {
	object, ok := value.(map[string]any)
	d.require(ok)
	var subject Subject
	subject.Kind = SubjectKind(d.text(object, "kind", maxIdentifier))
	switch subject.Kind {
	case SubjectResource:
		d.only(object, "kind", "route", "reference", "part", "label")
		subject.Reference = d.reference(object["reference"])
		if part, has := object["part"]; has {
			members := d.object(part, "kind", "name")
			subject.Part = &resourcev2.Part{
				Kind: d.text(members, "kind", MaxRecordBytes), Name: d.text(members, "name", MaxRecordBytes),
			}
		}
	case SubjectConnection:
		d.only(object, "kind", "route", "label")
	case SubjectType:
		d.only(object, "kind", "route", "plugin", "provider", "type", "label")
		subject.Plugin = d.named(object, "plugin", MaxRecordBytes)
		subject.Provider = d.named(object, "provider", MaxRecordBytes)
		subject.Type = d.named(object, "type", MaxRecordBytes)
	default:
		d.require(false)
	}
	route := d.object(object["route"], "connection")
	subject.Route.Connection = d.text(route, "connection", MaxRecordBytes)
	if _, has := object["label"]; has {
		subject.Label = d.text(object, "label", maxLabel)
	}
	d.require(resourcev2.ValidateSubject(subject.Subject) == nil)
	if subject.Reference != nil && !d.refused {
		key, err := resourcev2.AddressKey(subject.Reference.Address)
		d.require(err == nil)
		subject.AddressKey = key
	}
	return subject
}

func (d *decoding) reference(value any) *resourcev2.ResourceReference {
	object := d.object(value, "address", "incarnation")
	members := d.object(object["address"], "provider", "authority", "type", "scope", "id")
	entries := d.list(members, "scope", MaxRecordBytes)
	reference := new(resourcev2.ResourceReference)
	reference.Address = resourcev2.ResourceAddress{
		Provider:  d.text(members, "provider", MaxRecordBytes),
		Authority: d.text(members, "authority", MaxRecordBytes),
		Type:      d.text(members, "type", MaxRecordBytes),
		Scope:     make([]resourcev2.ScopeEntry, 0, len(entries)),
		ID:        d.text(members, "id", MaxRecordBytes),
	}
	for _, value := range entries {
		entry := d.object(value, "dimension", "value")
		reference.Address.Scope = append(reference.Address.Scope, resourcev2.ScopeEntry{
			Dimension: d.text(entry, "dimension", MaxRecordBytes), Value: d.text(entry, "value", MaxRecordBytes),
		})
	}
	if _, has := object["incarnation"]; has {
		incarnation := d.text(object, "incarnation", MaxRecordBytes)
		reference.Incarnation = &incarnation
	}
	return reference
}

// selection holds resources only, and a count of at least those it names.
func (d *decoding) selection(value any) *Selection {
	object := d.object(value, "count", "subjects")
	listed := d.list(object, "subjects", maxSubjects)
	selection := &Selection{Count: d.whole(object, "count", 1), Subjects: make([]Subject, 0, len(listed))}
	d.require(selection.Count >= int64(len(listed)))
	for _, entry := range listed {
		subject := d.subject(entry)
		d.require(subject.Kind == SubjectResource)
		selection.Subjects = append(selection.Subjects, subject)
	}
	return selection
}

func (d *decoding) scope(record map[string]any) []ScopeDimension {
	listed := d.list(record, "scope", maxDimensions)
	scope := make([]ScopeDimension, 0, len(listed))
	for _, value := range listed {
		object := d.object(value, "dimension", "values", "omitted")
		var dimension ScopeDimension
		dimension.Dimension = d.named(object, "dimension", maxScopeText)
		d.require(!slices.ContainsFunc(scope, func(held ScopeDimension) bool { return held.Dimension == dimension.Dimension }))
		for _, item := range d.list(object, "values", maxValues) {
			dimension.Values = append(dimension.Values, d.asText(item, maxScopeText))
		}
		if _, has := object["omitted"]; has {
			dimension.Omitted = d.whole(object, "omitted", 1)
		}
		scope = append(scope, dimension)
	}
	return scope
}

// panel holds a tool and, for a session in a resource or a connection, that subject.
func (d *decoding) panel(value any) *Panel {
	object := d.object(value, "tool", "subject")
	panel := new(Panel)
	panel.Tool = PanelTool(d.text(object, "tool", maxIdentifier))
	switch panel.Tool {
	case PanelLogs, PanelTerminal, PanelProblems, PanelOperations, PanelActivity, PanelPorts:
	default:
		d.require(false)
	}
	if session, has := object["subject"]; has {
		panel.Subject = d.subjectOf(session)
		d.require(panel.Subject.Kind != SubjectType)
	}
	return panel
}
