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

// checkExports applies the rule that what the role module of a manifest exports is one set of names: the command of an item has a name of its own, and no other offer has that id.
func checkExports(list []extmanifest.Offer, offers map[string]declared) error {
	for i := range list {
		offer := &list[i]
		if offer.Kind != KindItem || offer.Action == nil || offer.Action.Kind != ActionCommand {
			continue
		}
		if other, taken := offers[offer.ID+commandExportSuffix]; taken {
			return refuse("id of "+other.name, "an id that is not the export of the command of "+offers[offer.ID].name)
		}
	}
	return nil
}

// checkPoint applies the rules of one point of a plugin: its protocol is a plugin's, and its kind and placement are ones this host has.
func checkPoint(name string, point *extmanifest.Point) error {
	if ReservedOwner(ownerOf(point.Protocol)) {
		return refuse("protocol of "+name, "a private protocol of the point owner")
	}
	if !ownerKind(point.Kind) {
		return refuse("kind of "+name, "one of "+KindSection+", "+KindMenu+", "+KindView)
	}
	// Which kind a placement takes is the window's to hold a point to: here, a place this host does not have.
	if _, ok := Lookup(point.Placement); !ok {
		return refuse("placement of "+name, "a placement that this host has")
	}
	return nil
}

func ownerKind(kind string) bool {
	return kind == KindSection || kind == KindMenu || kind == KindView
}

// knownAction refuses an action of a kind that this host does not have.
func knownAction(name string, action *extmanifest.Action) error {
	kinds := []string{ActionInfo, ActionOpenView, ActionOpenLinked, ActionCommand, ActionAction}
	if action != nil && !slices.Contains(kinds, action.Kind) {
		return refuse("action.kind of "+name, strings.Join(kinds, ", "))
	}
	return nil
}

// checkOffer applies the rules of one offer, and answers the host point it is published for when its protocol is one of the catalogue's.
func checkOffer(name string, offer *extmanifest.Offer) (declared, error) {
	found := declared{name: name, id: offer.ID, kind: offer.Kind, point: nil}
	entry, published := LookupProtocol(offer.Protocol)
	switch {
	case published:
		found.point = &entry
		return found, checkPublished(name, offer, &entry)
	case ReservedOwner(ownerOf(offer.Protocol)):
		return found, refuse("protocol of "+name, "a protocol the host publishes, or a private protocol of a plugin")
	case offer.Order != nil:
		return found, refuse("order of "+name, "this member to be omitted: only an offer at a point the host declares has an order")
	case !ownerKind(offer.Kind):
		return found, refuse("kind of "+name, "one of "+KindSection+", "+KindMenu+", "+KindView)
	}
	return found, knownAction(name, offer.Action)
}

func checkPublished(name string, offer *extmanifest.Offer, entry *Entry) error {
	if offer.Kind != entry.Kind {
		return refuse("kind of "+name, entry.Kind+", the kind of "+entry.HostPoint.Protocol)
	}
	for _, own := range []struct {
		member string
		there  bool
	}{{"fields", offer.Fields != nil}, {"schema", offer.Schema != nil}, {"optional", offer.Optional != nil}, {"linked", offer.Linked != nil}} {
		if own.there {
			return refuse(own.member+" of "+name, "this member to be omitted: the host publishes the definition of "+entry.HostPoint.Protocol)
		}
	}
	for i, fact := range offer.Requests {
		if _, known := entry.Facts[fact]; !known || slices.Contains(offer.Requests[:i], fact) {
			return refuse("requests of "+name, "distinct keys declared in fields")
		}
	}
	if offer.Order != nil && !inOrderRange(offer.Order) {
		return refuse("order of "+name, "a whole number from "+strconv.Itoa(OfferOrderMin)+" to "+strconv.Itoa(OfferOrderMax))
	}
	if err := knownAction(name, offer.Action); err != nil {
		return err
	}
	if offer.Action != nil && !entry.Takes(offer.Action.Kind) {
		return refuse("action of "+name, "a kind that "+entry.Placement+" takes ("+strings.Join(entry.Actions, ", ")+")")
	}
	return nil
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
	return checkConditions(offer.name, placementsOf(binding.Target, offer.kind, points), binding.When)
}
