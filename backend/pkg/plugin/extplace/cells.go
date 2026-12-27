package extplace

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// A column or a mark of a list is data: it names where its value comes from and the host reads it. These are the rules the
// window's decoder holds such an offer to (`cellRefusal` and `cellBindingRefusal` in outletTests.ts), refused at the same
// place.

// The sources of the value of a cell, as the catalogue names them.
const (
	sourceLabel  = "label"
	sourceLinked = "linked"
	sourceRead   = "read"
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

// checkCell applies the rules of one column or mark of the plugin source: its header, where its value comes from, and its
// width, as the catalogue lets its point.
func checkCell(source, name string, offer *extmanifest.Offer, cell *Cell) error {
	if len(utf16.Encode([]rune(offer.Label))) > cell.Label {
		return refuse("label of "+name, "a header of at most "+strconv.Itoa(cell.Label)+" UTF-16 units")
	}
	if why := valueRefusal(source, offer.Value, cell.Sources); why != "" {
		return refuse("value of "+name, why)
	}
	sized := len(cell.Widths) > 0
	omitted := "this member to be omitted"
	if offer.Width != nil && !slices.Contains(cell.Widths, *offer.Width) {
		if sized {
			return refuse("width of "+name, "one of "+strings.Join(cell.Widths, ", "))
		}
		return refuse("width of "+name, omitted)
	}
	if offer.Align != nil && (!sized || *offer.Align != "end") {
		if sized {
			return refuse("align of "+name, "end, or to be omitted")
		}
		return refuse("align of "+name, omitted)
	}
	return nil
}

// valueRefusal says why where the value of a cell comes from is refused: it is one source, of those its point takes.
func valueRefusal(source string, value *extmanifest.ValueSource, sources []string) string {
	if value == nil {
		return "where the value comes from: a label, linked, or read with member"
	}
	var named []string
	if value.Label != nil {
		named = append(named, sourceLabel)
	}
	if value.Linked != nil {
		named = append(named, sourceLinked)
	}
	if value.Read != nil {
		named = append(named, sourceRead)
	}
	if len(named) != 1 || (value.Read != nil) != (value.Member != nil) {
		return "one source: a label, linked, or read with member"
	}
	if !slices.Contains(sources, named[0]) {
		return "a source this point takes: " + strings.Join(sources, ", ")
	}
	switch named[0] {
	case sourceLabel:
		if !word(*value.Label) {
			return "a label key"
		}
	case sourceRead:
		// An id with a slash names an action of another, of a plugin or of the host: a column reads its own plugin's backend alone.
		if !word(*value.Read) || strings.Contains(*value.Read, "/") || !segment(*value.Member) {
			return "the id of a read action of the plugin's own, and the member of its answer"
		}
	default:
		if !word(value.Linked.Kind) || isHostType(value.Linked.Kind) {
			return "a type of a plugin, as kind, and the plugin whose it is, as of"
		}
		if value.Linked.Of != nil && !anotherPlugin(source, *value.Linked.Of) {
			return "of to be the ID of another plugin, or to be omitted"
		}
	}
	return ""
}

// checkCellBinding applies the rules of the condition of a column or a mark: it names the types of the lists it is in, and
// tests nothing of what a row is linked to.
func checkCellBinding(name string, when []extmanifest.Comparison) error {
	if linked := slices.IndexFunc(when, func(test extmanifest.Comparison) bool { return test.Linked != nil }); linked >= 0 {
		return refuse("condition "+strconv.Itoa(linked+1)+" of "+name, "a test of the type, of a label or of what is served")
	}
	if !slices.ContainsFunc(when, func(test extmanifest.Comparison) bool { return test.Type != nil }) {
		return refuse("conditions of "+name, "a test of the type, which names the lists it is in")
	}
	return nil
}
