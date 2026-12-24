package graphextract

import (
	"slices"

	"github.com/tidwall/gjson"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Reading is what a declaration reads from the body of the resource that declares it.
type Reading struct {
	// Names are the IDs of the targets that a field path names: each text, never empty, in the order of the body. They are
	// parts of the body, and a caller that keeps one past the life of the body copies it.
	Names []string
	// NotText counts the values of the field that are not text, which name no target.
	NotText int
	// Selector is what a selector declaration selects with. It holds no part of the body.
	Selector Selector
	// Selecting says that a selector declaration has a selector: the field holds one that selects, and Selector is it. An
	// empty one is a selector too, when it is an object, which selects every member of the scope.
	Selecting bool
	// Invalid says that the field is a selector object that Kubernetes would reject: it selects nothing.
	Invalid bool
	// Absent says that the body declares nothing: the field is not there, or holds no value, or is a plain label map with no
	// pair, which selects nothing. It is known absence, and no failure to read.
	Absent bool
}

// Read reads one declaration from a body, which is the JSON of the resource that declares it. A declaration that the
// extractor does not read (see [Reads]) is absent.
func Read(d resourcev2.RelationshipDescriptor, body []byte) Reading {
	doc := NewDoc(body)
	return ReadDoc(d, &doc)
}

// ReadDoc is [Read] for a body that is looked up through a [Doc], so that what another declaration, or a key of the type, already looked up in it is not scanned for again.
func ReadDoc(d resourcev2.RelationshipDescriptor, doc *Doc) Reading {
	return readDoc(d, doc, nil)
}

// A rule that consumes the names immediately can supply its own scratch.
func readDoc(d resourcev2.RelationshipDescriptor, doc *Doc, names []string) Reading {
	var reading Reading
	if !Reads(d) {
		reading.Absent = true
		return reading
	}
	field := doc.Get(d.Extractor.FieldPath)
	if !field.Exists() {
		reading.Absent = true
		return reading
	}
	switch d.Extractor.Method {
	case resourcev2.MethodFieldPath:
		return readNames(field, names)
	case resourcev2.MethodLabelSelector:
		// A plain label map selects nothing when it is empty, as a Service with no selector does.
		reading.Selector = parseLabelMap(field)
		reading.Absent = reading.Selector.Empty()
		reading.Selecting = !reading.Absent
	case resourcev2.MethodLabelSelectorObject:
		reading.Selector, reading.Selecting = parseLabelSelectorObject(field)
		reading.Invalid = !reading.Selecting
	}
	return reading
}

// readNames reads the targets of a field path: a text, or an array of them. A value that is not text names no target.
func readNames(field gjson.Result, names []string) Reading {
	var reading Reading
	switch {
	case field.IsArray():
		count := 0
		field.ForEach(func(_, value gjson.Result) bool {
			count++
			switch {
			case value.Type != gjson.String:
				reading.NotText++
			case value.String() != "":
				names = append(names, value.String())
			}
			return true
		})
		reading.Absent = count == 0
	case field.Type == gjson.String:
		if field.String() == "" {
			reading.Absent = true
		} else {
			names = append(names, field.String())
		}
	default:
		reading.NotText = 1
	}
	reading.Names = names
	return reading
}

// TargetScope returns the scope of the targets of a declaration, as the body of its source gives it: the literal entries
// of the declaration, then the ones its scope extractors read from the body. It reports false when an extractor finds no
// text, or a dimension is named twice, and then names no target. The values are parts of the body.
func TargetScope(d resourcev2.RelationshipDescriptor, body []byte) ([]graphhistory.ScopeEntry, bool) {
	doc := NewDoc(body)
	return TargetScopeDoc(d, &doc)
}

// TargetScopeDoc is [TargetScope] for a body that is looked up through a [Doc].
func TargetScopeDoc(d resourcev2.RelationshipDescriptor, doc *Doc) ([]graphhistory.ScopeEntry, bool) {
	// Keep the allocation in this small wrapper so a caller that uses
	// a short scope only to make its key can keep it on the stack.
	return readScope(d, doc, make([]graphhistory.ScopeEntry, 0, len(d.TargetScope)+len(d.ScopeExtractors)))
}

func readScope(d resourcev2.RelationshipDescriptor, doc *Doc, scope []graphhistory.ScopeEntry) ([]graphhistory.ScopeEntry, bool) {
	for _, entry := range d.TargetScope {
		if scopeNames(scope, entry.Dimension) {
			return nil, false
		}
		scope = append(scope, graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
	}
	for _, extractor := range d.ScopeExtractors {
		value := doc.Get(extractor.FieldPath)
		if !value.Exists() || value.Type != gjson.String || scopeNames(scope, extractor.Dimension) {
			return nil, false
		}
		scope = append(scope, graphhistory.ScopeEntry{Dimension: extractor.Dimension, Value: value.String()})
	}
	return scope, true
}

func scopeNames(scope []graphhistory.ScopeEntry, dimension string) bool {
	return slices.ContainsFunc(scope, func(entry graphhistory.ScopeEntry) bool { return entry.Dimension == dimension })
}

// scopeIs reports whether a scope names exactly the dimensions of an identity, each once. The identity is sorted, and
// the dimensions of a scope are distinct, which [TargetScope] sees to.
func scopeIs(scope []graphhistory.ScopeEntry, identity []string) bool {
	if len(scope) != len(identity) {
		return false
	}
	for _, dimension := range identity {
		if !scopeNames(scope, dimension) {
			return false
		}
	}
	return true
}
