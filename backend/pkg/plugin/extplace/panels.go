package extplace

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// A panel is a view in a frame of the host's: its heading and its height are the offer's. These are the rules the window's
// decoder holds such an offer to (`panelRefusal` and `panelBindingRefusal` in outletTests.ts), refused at the same place.

// checkPanelMembers holds an offer to the members that only a panel has: an offer of any other kind has none of them.
func checkPanelMembers(name string, offer *extmanifest.Offer) error {
	switch {
	case offer.Size != nil:
		return refuse("size of "+name, "this member to be omitted")
	case offer.Opens != nil:
		return refuse("opens of "+name, "this member to be omitted")
	}
	return nil
}

// checkPanel applies the rules of one panel: the word of its heading and the height of its body, as the catalogue lets its point.
func checkPanel(name string, offer *extmanifest.Offer, panel *Panel) error {
	if len(utf16.Encode([]rune(offer.Label))) > panel.Label {
		return refuse("label of "+name, "a heading of at most "+strconv.Itoa(panel.Label)+" UTF-16 units")
	}
	if !word(offer.Label) {
		return refuse("label of "+name, "a heading with no control or format character")
	}
	if offer.Size == nil || !slices.Contains(panel.Sizes, *offer.Size) {
		return refuse("size of "+name, "a size: "+strings.Join(panel.Sizes, ", "))
	}
	return nil
}

// checkPanelBinding applies the rules of the condition of a panel, which is never on every page: at a point that names a
// resource it names the types of the pages it is on, and at a connection's it tests the connection.
func checkPanelBinding(name string, point *Entry, when []extmanifest.Comparison) error {
	switch {
	case point.Names == "" && len(when) == 0:
		return refuse("conditions of "+name, "a test of the connections it is on")
	case point.Names != "" && !slices.ContainsFunc(when, func(test extmanifest.Comparison) bool { return test.Type != nil }):
		return refuse("conditions of "+name, "a test of the type, which names the pages it is on")
	}
	return nil
}

// checkOpens applies the rule of what the heading of a panel opens: a view offer of the same plugin at a point of a plugin,
// which can be opened with no resource, or, for a panel of a resource, a tab the plugin adds to that page.
func checkOpens(held keptOffer, offers map[string]keptOffer) error {
	opens := held.offer.Opens
	if opens == nil {
		return nil
	}
	opened, known := offers[*opens]
	tab := known && opened.found.point != nil && opened.found.point.Placement == PlacementResourceTab && held.found.point != nil && held.found.point.Placement == PlacementResourcePanel
	if !known || opened.found.kind != KindView || (opened.found.point != nil && !tab) {
		return refuse("opens of "+held.found.name, "a view offer of this plugin at a point of a plugin, or its tab for a panel of a resource")
	}
	return nil
}
