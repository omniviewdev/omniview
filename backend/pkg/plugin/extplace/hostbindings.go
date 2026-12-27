package extplace

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// HostBindingError is the refusal of a manifest that offers to the points the host declares in a way the catalogue does not allow. It says what the window's own
// decoder says in the same case, in the same form ("Extension manifest <where>: expected <what>"), and names the offer and the member an author wrote.
type HostBindingError struct {
	// Where says which member of which declaration, such as `order of offer "cost"`.
	Where string
	// Expected says what the member should have been.
	Expected string
}

func (e *HostBindingError) Error() string {
	return "Extension manifest " + e.Where + ": expected " + e.Expected
}

func refuse(where, expected string) error {
	return &HostBindingError{Where: where, Expected: expected}
}

// idLimit is the length of the longest id the window's decoder takes as a segment.
const idLimit = 128

// declared is an offer that the bindings are checked against: how a sentence names it, and the host point it is published for, when it is.
type declared struct {
	name  string
	id    string
	kind  string
	point *Entry
	// lender is the plugin whose types a column of what is linked reads, when they are another's.
	lender string
}

// segment reports whether an id is one that the decoder takes as a segment, and so one that a sentence may print as it was written.
func segment(id string) bool {
	if id == "" || len(id) > idLimit {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || i > 0 && (c == '.' || c == '-' || c == '_') {
			continue
		}
		return false
	}
	return true
}

// named is how a sentence names the offer at an index of the manifest: by its id when that is one the sentence may print, and else by its place.
func named(kind string, index int, id string) string {
	if segment(id) {
		return kind + ` "` + id + `"`
	}
	return kind + "s[" + strconv.Itoa(index) + "]"
}

func ownerOf(name string) string {
	owner, _, _ := strings.Cut(name, "/")
	return owner
}

// hostTargets lists the points the host declares as a binding names them, for the sentence that says where an offer may be bound.
func hostTargets() string {
	targets := make([]string, 0, len(catalogue))
	for _, entry := range catalogue {
		if entry.HostPoint != nil {
			targets = append(targets, HostOwner+"/"+entry.HostPoint.ID)
		}
	}
	return strings.Join(targets, ", ")
}

// commandExportSuffix is what follows the id of an item in the name its command is exported under. The window's decoder makes the name (commandExportOf in wire.ts), and the cases of host bindings
// hold the two to one rule.
const commandExportSuffix = "Command"

// checkPoint applies the rules of one point of a plugin: its protocol is a plugin's, and its kind and placement are ones this host has.
func checkPoint(name string, point *extmanifest.Point) error {
	if ReservedOwner(ownerOf(point.Protocol)) {
		return refuse("protocol of "+name, "a private protocol of the point owner")
	}
	if !ownerKind(point.Kind) {
		return refuse("kind of "+name, "one of "+KindSection+", "+KindMenu+", "+KindView)
	}
	if err := checkFacts(name, point.Kind, point.Fields, point.Schema); err != nil {
		return err
	}
	// Which kind a placement takes is the window's to hold a point to: here, a place this host does not have, or one of a point of its own.
	if entry, ok := Lookup(point.Placement); !ok || entry.HostPoint != nil {
		return refuse("placement of "+name, "a placement that a point of a plugin can have")
	}
	return nil
}

func ownerKind(kind string) bool {
	return kind == KindSection || kind == KindMenu || kind == KindView
}

// factString is the tag of a fact that is a text, the one a section draws.
const factString = "string"

// factList is the tag of a fact that is a list of texts.
const factList = "list"

// factTag reports whether tag is one of a fact this host knows.
func factTag(tag string) bool {
	return tag == factString || tag == "number" || tag == factList
}

// checkFacts applies the rules of the facts that a plugin declares of its own: the tags this host knows, and for a section the schema of what it shows.
func checkFacts(name, kind string, fields map[string]string, schema *extmanifest.Schema) error {
	for key, tag := range fields {
		if !segment(key) || !factTag(tag) {
			return refuse("fields of "+name, "safe field names with string, number or list type tags")
		}
	}
	switch {
	case kind == KindSection && (schema == nil || schema.Label != factString || schema.Value != factString):
		return refuse("schema of "+name, `exactly {label:"string", value:"string"}`)
	case kind != KindSection && schema != nil:
		return refuse("schema of "+name, "this member to be omitted")
	}
	return nil
}

// checkLinked applies the rules of what an offer of a plugin's own reads through links.
func checkLinked(source, name, kind string, linked *extmanifest.Linked) error {
	switch {
	case linked == nil:
		return nil
	case kind != KindView && kind != KindSection:
		return refuse("linked of "+name, "this member to be omitted: only a view or a section offer reads links")
	case linked.Of != nil && !anotherPlugin(source, *linked.Of):
		return refuse("linked.of of "+name, "the ID of another plugin, or to be omitted")
	case slices.ContainsFunc(linked.Kinds, isHostType):
		return refuse("linked.kinds of "+name, "a type of the plugin")
	}
	return nil
}

// anotherPlugin reports whether of may name the plugin whose types are lent: another than source, since a plugin's own types are named with no `of`, and never the host.
func anotherPlugin(source, of string) bool {
	return of != source && segment(of) && !ReservedOwner(of)
}

// hostTypes is what the name of each type of the host's own begins with.
const hostTypes = "omniview/"

// isHostType reports whether a linked type is one of the host's own, which are named under its own name: no plugin reads links of them.
func isHostType(kind string) bool {
	return strings.HasPrefix(kind, hostTypes)
}

// knownAction refuses an action of a kind that this host does not have.
func knownAction(name string, action *extmanifest.Action) error {
	kinds := []string{ActionInfo, ActionOpenView, ActionOpenLinked, ActionCommand, ActionAction}
	if action != nil && !slices.Contains(kinds, action.Kind) {
		return refuse("action.kind of "+name, strings.Join(kinds, ", "))
	}
	return nil
}

// checkOffer applies the rules of one offer of the plugin source, and answers the host point it is published for when its protocol is one of the catalogue's.
func checkOffer(source, name string, offer *extmanifest.Offer) (declared, error) {
	found := declared{name: name, id: offer.ID, kind: offer.Kind, point: nil, lender: ""}
	if value := offer.Value; value != nil && value.Linked != nil && value.Linked.Of != nil {
		found.lender = *value.Linked.Of
	}
	if err := checkOfferFacts(name, offer); err != nil {
		return found, err
	}
	entry, published := LookupProtocol(offer.Protocol)
	switch {
	case published:
		found.point = &entry
		return found, checkPublished(source, name, offer, &entry)
	case ReservedOwner(ownerOf(offer.Protocol)):
		return found, refuse("protocol of "+name, "a protocol the host publishes, or a private protocol of a plugin")
	case offer.Order != nil:
		return found, refuse("order of "+name, "this member to be omitted: only an offer at a point the host declares has an order")
	case !ownerKind(offer.Kind):
		return found, refuse("kind of "+name, "one of "+KindSection+", "+KindMenu+", "+KindView)
	}
	if err := checkFacts(name, offer.Kind, offer.Fields, offer.Schema); err != nil {
		return found, err
	}
	if err := checkLinked(source, name, offer.Kind, offer.Linked); err != nil {
		return found, err
	}
	if err := knownAction(name, offer.Action); err != nil {
		return found, err
	}
	if err := checkPanelMembers(name, offer); err != nil {
		return found, err
	}
	return found, checkCellMembers(name, offer)
}

func checkPublished(source, name string, offer *extmanifest.Offer, entry *Entry) error {
	if offer.Kind != entry.Kind {
		return refuse("kind of "+name, entry.Kind+", the kind of "+entry.HostPoint.Protocol)
	}
	for _, own := range []struct {
		member string
		there  bool
	}{{"fields", offer.Fields != nil}, {"schema", offer.Schema != nil}, {"optional", offer.Optional != nil}, {"linked", offer.Linked != nil && !entry.Linked}} {
		if own.there {
			return refuse(own.member+" of "+name, "this member to be omitted: the host publishes the definition of "+entry.HostPoint.Protocol)
		}
	}
	for i, fact := range offer.Requests {
		_, known := entry.Facts[fact]
		if offer.Facts != nil {
			_, named := offer.Facts.Fields[fact]
			known = known || named
		}
		if !known || slices.Contains(offer.Requests[:i], fact) {
			return refuse("requests of "+name, "distinct keys declared in fields")
		}
	}
	if err := checkLinked(source, name, offer.Kind, offer.Linked); err != nil {
		return err
	}
	if offer.Order != nil && !inOrderRange(offer.Order) {
		return refuse("order of "+name, "a whole number from "+strconv.Itoa(OfferOrderMin)+" to "+strconv.Itoa(OfferOrderMax))
	}
	switch {
	case entry.Kind == KindMenu && offer.Action == nil:
		return refuse("action of "+name, "what the item does")
	case len(entry.Actions) == 0 && offer.Action != nil:
		return refuse("action of "+name, "this member to be omitted")
	}
	if err := knownAction(name, offer.Action); err != nil {
		return err
	}
	if offer.Action != nil && !entry.Takes(offer.Action.Kind) {
		return refuse("action of "+name, "a kind that "+entry.Placement+" takes ("+strings.Join(entry.Actions, ", ")+")")
	}
	if entry.Panel != nil {
		if err := checkCellMembers(name, offer); err != nil {
			return err
		}
		return checkPanel(name, offer, entry.Panel)
	}
	if err := checkPanelMembers(name, offer); err != nil {
		return err
	}
	if entry.Cell != nil {
		return checkCell(source, name, offer, entry.Cell)
	}
	return checkCellMembers(name, offer)
}

// inOrderRange reports whether a member is a whole number of the range the catalogue gives an order hint.
func inOrderRange(raw jsontext.Value) bool {
	var order float64
	if string(raw) == "null" || json.Unmarshal(raw, &order) != nil {
		return false
	}
	return order == math.Trunc(order) && order >= OfferOrderMin && order <= OfferOrderMax
}

// checkBinding applies the rules of the points the host declares, and of the conditions, to one binding of an offer. points are the placements of the manifest's own points
// by the name a binding gives them, and source is the plugin of the manifest. bound holds the pairs of a target and an offer that are bound already.
func checkBinding(source string, offer declared, binding *extmanifest.Binding, points map[string]string, bound map[[2]string]bool) error {
	point, isHostPoint := LookupHostPoint(binding.Target)
	if ReservedOwner(ownerOf(binding.Target)) && !isHostPoint {
		return refuse("target of the binding of "+offer.name, "a point of a plugin, or one of the host's points ("+hostTargets()+")")
	}
	if bound[[2]string{binding.Target, offer.id}] {
		return refuse("binding of "+offer.name+" to "+binding.Target, "a unique (target, offer) pair")
	}
	if _, declaredHere := points[binding.Target]; !declaredHere && ownerOf(binding.Target) == source {
		return refuse("target of the binding of "+offer.name, "a declared point for a same-source binding")
	}
	// What the host publishes binds to the one point it is published for, and what a plugin defines to no point of the host.
	if offer.point != nil && offer.point.Placement != point.Placement || offer.point == nil && isHostPoint {
		return refuse("target of the binding of "+offer.name, "the point of the protocol of the offer")
	}
	if err := checkConditions(source, offer.name, binding.Target, placementsOf(binding.Target, offer.kind, points), binding.When); err != nil {
		return err
	}
	if offer.point != nil && offer.point.Cell != nil {
		return checkCellBinding(offer.name, offer.lender, binding.When)
	}
	if offer.point != nil && offer.point.Panel != nil {
		return checkPanelBinding(offer.name, offer.point, binding.When)
	}
	return nil
}
