package extplace

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// A column of a list is data: it names where its value comes from and the host reads it. These are the rules the window's
// decoder holds such an offer to (`cellRefusal` and `cellBindingRefusal` in outletTests.ts), refused at the same place.

// The sources of the value of a cell, as the catalogue names them.
const (
	sourceLabel  = "label"
	sourceLinked = "linked"
)

// checkCellMembers holds an offer to the members that only a cell has: an offer of any other kind has none of them.
func checkCellMembers(name string, offer *extmanifest.Offer) error {
	for _, member := range []struct {
		member string
		there  bool
	}{{"value", offer.Value != nil}, {"width", offer.Width != nil}, {"align", offer.Align != nil}} {
		if member.there {
			return refuse(member.member+" of "+name, "this member to be omitted")
		}
	}
	return nil
}

// checkCell applies the rules of one column of the plugin source: its header, where its value comes from, and its width,
// as the catalogue lets its point.
func checkCell(source, name string, offer *extmanifest.Offer, cell *Cell) error {
	if len(utf16.Encode([]rune(offer.Label))) > cell.Label {
		return refuse("label of "+name, "a header of at most "+strconv.Itoa(cell.Label)+" UTF-16 units")
	}
	if !word(offer.Label) {
		return refuse("label of "+name, "a header with no control or format character")
	}
	if why := valueRefusal(source, offer.Value, cell.Sources); why != "" {
		return refuse("value of "+name, why)
	}
	if offer.Width != nil && !slices.Contains(cell.Widths, *offer.Width) {
		return refuse("width of "+name, "one of "+strings.Join(cell.Widths, ", "))
	}
	if offer.Align != nil && *offer.Align != "end" {
		return refuse("align of "+name, "end, or to be omitted")
	}
	return nil
}

// valueRefusal says why where the value of a cell comes from is refused: it is one source, of those its point takes.
func valueRefusal(source string, value *extmanifest.ValueSource, sources []string) string {
	if value == nil {
		return "where the value comes from: a label, or linked"
	}
	if (value.Label == nil) == (value.Linked == nil) {
		return "one source: a label, or linked"
	}
	from := sourceLabel
	if value.Linked != nil {
		from = sourceLinked
	}
	if !slices.Contains(sources, from) {
		return "a source this point takes: " + strings.Join(sources, ", ")
	}
	if from == sourceLabel {
		if !word(*value.Label) || strings.ContainsFunc(*value.Label, unicode.IsSpace) {
			return "a label key, with no space"
		}
		return ""
	}
	// A type, and no pattern: what a row is linked to is named by one type.
	if !word(value.Linked.Kind) || strings.Contains(value.Linked.Kind, "*") || isHostType(value.Linked.Kind) {
		return "a type of a plugin, as kind, and the plugin whose it is, as of"
	}
	if of := value.Linked.Of; of != nil && (!anotherPlugin(source, *of) || unsafeID(*of)) {
		return "of to be the ID of another plugin, or to be omitted"
	}
	return ""
}

// unsafeID is an id that the window's decoder takes for no plugin (`unsafeKey` in json.ts).
func unsafeID(id string) bool {
	return id == "__proto__" || id == "constructor" || id == "prototype"
}

// checkCellBinding applies the rules of the condition of a column: it names the types of the lists it is in, and tests
// nothing of what a row is linked to. A column of the types of another plugin that lends them (`linked.of`) is on the
// lists of that plugin.
func checkCellBinding(name, lender string, when []extmanifest.Comparison) error {
	if linked := slices.IndexFunc(when, func(test extmanifest.Comparison) bool { return test.Linked != nil }); linked >= 0 {
		return refuse("condition "+strconv.Itoa(linked+1)+" of "+name, "a test of the type, of a label or of what is served")
	}
	typed := slices.IndexFunc(when, func(test extmanifest.Comparison) bool { return test.Type != nil })
	if typed < 0 {
		return refuse("conditions of "+name, "a test of the type, which names the lists it is in")
	}
	if lender != "" && slices.ContainsFunc(when[typed].Type, func(selector extmanifest.Selector) bool { return selector.Provider != lender }) {
		return refuse("conditions of "+name, "a test of the types of "+lender+", the plugin whose types linked.of lends")
	}
	return nil
}
