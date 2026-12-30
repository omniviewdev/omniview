package viewdata

import (
	"encoding/json"
	"slices"
	"strconv"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The caps of a projection.
const (
	// MaxProjectionBytes is the most bytes a projection holds.
	MaxProjectionBytes = 16 << 10
	// MaxProjectionFields is the most fields of a record's body that a projection names.
	MaxProjectionFields = 64
	// MaxProjectionFacts is the most facts that a projection names: no more than a type declares.
	MaxProjectionFacts = resourcev2.MaxFactFields
)

const (
	memberFields      = "fields"
	memberNoBody      = "noBody"
	memberFacts       = "facts"
	memberDisplayName = "displayName"
	memberConceal     = "conceal"
)

// Projection says what one reader of a binding takes of each record that the binding delivers. It belongs to the reader: it is never part of a [Key], so that readers
// of one upstream draw other columns of it. It applies to the sources that deliver records, [SourceResources] and [SourceObject]; any other source refuses a
// projection that names anything ([Projection.CheckFor]).
//
// A reader that names no fields takes the whole body of a record. A reader that names some takes the record's key and revision, and only those fields of the body, with the display name
// ([Projection.TakesDisplayName]) and the facts that it names. A reader that says it takes no body is told only the fields that it names of one, and an empty body when it names none:
// the identity of the record, and what else it names.
type Projection struct {
	// Fields are the parts of the record's body that the reader draws, each an RFC 6901 pointer into the body, where a `*` stands for each element of a list. The maps and the lists on the way to a
	// named part are told, empty when they hold none of it.
	Fields []string `json:"fields,omitempty"`
	// NoBody says that the reader draws nothing of the record's body but its Fields, and so nothing when it names none: no pointer stands for no part of a body.
	NoBody bool `json:"noBody,omitempty"`
	// Facts are the names of the derived facts of the record that the reader draws.
	Facts []string `json:"facts,omitempty"`
	// DisplayName says that the reader draws the record's display name.
	DisplayName bool `json:"displayName,omitempty"`
	// Conceal says that the reader is not to be told a value of its Fields that may be secret: the host leaves it out of
	// the record and names it in [ViewRecord.Covered]. It judges by the whole record.
	Conceal bool `json:"conceal,omitempty"`
}

// Empty says that the projection names nothing: its reader takes whole records.
func (p Projection) Empty() bool {
	return len(p.Fields) == 0 && !p.NoBody && len(p.Facts) == 0 && !p.DisplayName && !p.Conceal
}

// CutsBody says that the reader is told less than the whole body of a record.
func (p Projection) CutsBody() bool { return p.NoBody || len(p.Fields) > 0 }

// TakesDisplayName says that the reader is told the display name of each record: it asked for it, or it takes whole records and so takes what the plugin said of each record besides its
// body. A reader that cuts the body and does not name the display name takes what it named.
func (p Projection) TakesDisplayName() bool { return p.DisplayName || !p.CutsBody() }

// DecodeProjection reads one projection from its JSON text, with the strictness of [Decode]: the text is one object, it names no member that a projection lacks, it
// repeats no field and no fact, and it is within its caps. A refusal names the field and never repeats a value.
func DecodeProjection(data []byte) (Projection, error) {
	var p Projection
	if len(data) > MaxProjectionBytes {
		return p, refuseIn("Projection", "projection", "is over its cap of "+strconv.Itoa(MaxProjectionBytes)+" bytes")
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return p, refuseIn("Projection", "projection", "is not one JSON value")
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil || members == nil {
		return p, refuseIn("Projection", "projection", "is not a JSON object")
	}
	r := &reader{what: "Projection", members: members, err: nil}
	r.value(memberFields, &p.Fields)
	r.value(memberNoBody, &p.NoBody)
	r.value(memberFacts, &p.Facts)
	r.value(memberDisplayName, &p.DisplayName)
	r.value(memberConceal, &p.Conceal)
	if r.err != nil {
		return Projection{Fields: nil, NoBody: false, Facts: nil, DisplayName: false, Conceal: false}, r.err
	}
	if len(r.members) > 0 {
		names := make([]string, 0, len(r.members))
		for name := range r.members {
			names = append(names, name)
		}
		return Projection{Fields: nil, NoBody: false, Facts: nil, DisplayName: false, Conceal: false}, r.refuse(slices.Min(names), "is not defined for a projection")
	}
	if err := p.Validate(); err != nil {
		return Projection{Fields: nil, NoBody: false, Facts: nil, DisplayName: false, Conceal: false}, err
	}
	return p, nil
}

// Validate refuses a projection that [DecodeProjection] would refuse, with the field named. A projection that names nothing is valid.
func (p Projection) Validate() error {
	// What is covered is what the fields name: without them the whole body would go out as it is.
	if p.Conceal && len(p.Fields) == 0 {
		return refuseIn("Projection", memberConceal, "needs fields")
	}
	if err := checkNames(memberFields, p.Fields, MaxProjectionFields, validField); err != nil {
		return err
	}
	return checkNames(memberFacts, p.Facts, MaxProjectionFacts, validFactName)
}

// CheckFor refuses a projection that names something of a binding whose source delivers no records: a projection has no use there, and a field that its source does not
// define is refused and never ignored.
func (p Projection) CheckFor(b Binding) error {
	if p.Empty() {
		return nil
	}
	switch source := b.Source(); source {
	case SourceResources, SourceObject, SourceUnion:
		return nil
	case SourceGraph, SourceRead, SourceSchema, SourceCounts, SourceProblems, SourceOrganization, SourceTelemetry:
		field := memberDisplayName
		switch {
		case p.NoBody:
			field = memberNoBody
		case len(p.Fields) > 0:
			field = memberFields
		case len(p.Facts) > 0:
			field = memberFacts
		case p.Conceal:
			field = memberConceal
		}
		return refuseIn("Projection", field, "is not defined for source "+strconv.Quote(string(source)))
	}
	return nil
}

func checkNames(field string, names []string, most int, valid func(string) bool) error {
	if len(names) > most {
		return refuseIn("Projection", field, "is over its cap of "+strconv.Itoa(most)+" entries")
	}
	for i, name := range names {
		if !valid(name) {
			return refuseIn("Projection", field, reasonInvalid)
		}
		if slices.Contains(names[:i], name) {
			return refuseIn("Projection", field, "names an entry twice")
		}
	}
	return nil
}

// validField says whether a name is the pointer to one part of a record's body. The whole body has no pointer here: a reader that wants it names no fields.
func validField(name string) bool { return validPointer(name) }

// validFactName says whether a name is one that a type can declare a fact by: a lower case letter, then letters, digits and dots, at most 64 bytes.
func validFactName(name string) bool {
	if name == "" || len(name) > maxFactNameBytes || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		lower, upper, digit := c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9'
		if !lower && !upper && !digit && c != '.' {
			return false
		}
	}
	return true
}
