package extplace

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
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

// manifestShape is what CheckHostBindings reads of a manifest: nothing else is decoded.
type manifestShape struct {
	Points   []manifestPoint   `json:"points"`
	Offers   []manifestOffer   `json:"offers"`
	Bindings []manifestBinding `json:"bindings"`
}

// decode reads the shape of a manifest, and says whether the manifest is JSON of that shape at all.
func decode(manifest []byte) (manifestShape, bool) {
	var shape manifestShape
	err := json.Unmarshal(manifest, &shape)
	return shape, err == nil
}

// idLimit is the length of the longest id the window's decoder takes as a segment.
const idLimit = 128

// The members of a manifest that the rules of a host point read. Nothing else is decoded: the window's decoder stays the arbiter of every other rule.
type manifestPoint struct {
	ID       string `json:"id"`
	Protocol string `json:"protocol"`
}

type manifestOffer struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Protocol string   `json:"protocol"`
	Requests []string `json:"requests"`
	// The members that are checked for being there and for what they are, which is why they are raw: JSON null is a member that is there.
	Action   json.RawMessage `json:"action"`
	Order    json.RawMessage `json:"order"`
	Fields   json.RawMessage `json:"fields"`
	Optional json.RawMessage `json:"optional"`
	Schema   json.RawMessage `json:"schema"`
	Read     json.RawMessage `json:"read"`
}

type manifestBinding struct {
	Offer  string `json:"offer"`
	Target string `json:"target"`
}

// declared is an offer that the bindings are checked against: how a sentence names it, and the host point it is published for, when it is.
type declared struct {
	name  string
	id    string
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

// CheckHostBindings applies the rules of the points the host declares to a manifest: what the catalogue publishes, an offer names and carries no definition of; an offer of
// it asks only for the facts of its point, has an order that is a whole number of the range the catalogue gives, and an action that its placement takes; it is bound to
// that point and to no other, once; and nothing else is bound to a point of the host. The name an item's command is exported under is the id of no other offer. A plugin
// declares no point and defines no protocol under an owner the host reserves.
// It reads only the members those rules need, and nothing that is not JSON it can read is refused here: the window's decoder refuses that, in its own words, and decides
// every other rule. The error names the offer.
func CheckHostBindings(manifest []byte) error {
	decoded, readable := decode(manifest)
	if !readable {
		return nil
	}
	for i := range decoded.Points {
		if ReservedOwner(ownerOf(decoded.Points[i].Protocol)) {
			return refuse("protocol of "+named("point", i, decoded.Points[i].ID), "a private protocol of the point owner")
		}
	}
	offers := make(map[string]declared, len(decoded.Offers))
	for i := range decoded.Offers {
		offer := &decoded.Offers[i]
		found, err := checkOffer(named("offer", i, offer.ID), offer)
		if err != nil {
			return err
		}
		if _, repeated := offers[offer.ID]; !repeated {
			offers[offer.ID] = found
		}
	}
	if err := checkExports(decoded.Offers, offers); err != nil {
		return err
	}
	return checkBindings(offers, decoded.Bindings)
}

// commandExportSuffix is what follows the id of an item in the name its command is exported under. The window's decoder makes the name (commandExportOf in wire.ts), and the cases of host bindings
// hold the two to one rule.
const commandExportSuffix = "Command"

// checkExports applies the rule that what the role module of a manifest exports is one set of names: the command of an item has a name of its own, and no other offer has that id.
func checkExports(list []manifestOffer, offers map[string]declared) error {
	for i := range list {
		offer := &list[i]
		if offer.Kind != KindItem || offer.Action == nil || actionKind(offer.Action) != ActionCommand {
			continue
		}
		if other, taken := offers[offer.ID+commandExportSuffix]; taken {
			return refuse("id of "+other.name, "an id that is not the export of the command of "+offers[offer.ID].name)
		}
	}
	return nil
}

// checkOffer applies the rules of one offer, and answers the host point it is published for when its protocol is one of the catalogue's.
func checkOffer(name string, offer *manifestOffer) (declared, error) {
	found := declared{name: name, id: offer.ID, point: nil}
	entry, published := LookupProtocol(offer.Protocol)
	switch {
	case published:
		found.point = &entry
		return found, checkPublished(name, offer, &entry)
	case ReservedOwner(ownerOf(offer.Protocol)):
		return found, refuse("protocol of "+name, "a protocol the host publishes, or a private protocol of a plugin")
	case offer.Order != nil:
		return found, refuse("order of "+name, "this member to be omitted: only an offer at a point the host declares has an order")
	}
	return found, nil
}

func checkPublished(name string, offer *manifestOffer, entry *Entry) error {
	if offer.Kind != entry.Kind {
		return refuse("kind of "+name, entry.Kind+", the kind of "+entry.HostPoint.Protocol)
	}
	for _, own := range []struct {
		member string
		value  json.RawMessage
	}{{"fields", offer.Fields}, {"schema", offer.Schema}, {"optional", offer.Optional}, {"read", offer.Read}} {
		if own.value != nil {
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
	if offer.Action != nil && !takesAction(offer.Action, entry) {
		return refuse("action of "+name, "a kind that "+entry.Placement+" takes ("+strings.Join(entry.Actions, ", ")+")")
	}
	return nil
}

// inOrderRange reports whether a member is a whole number of the range the catalogue gives an order hint.
func inOrderRange(raw json.RawMessage) bool {
	var order float64
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &order) != nil {
		return false
	}
	return order == math.Trunc(order) && order >= OfferOrderMin && order <= OfferOrderMax
}

// actionKind reads the kind of the action of an offer, and says nothing of one that is not an object with a kind.
func actionKind(raw json.RawMessage) string {
	var action struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &action) != nil {
		return ""
	}
	return action.Kind
}

// takesAction reports whether the action of an offer is of a kind that the placement of its point takes.
func takesAction(raw json.RawMessage, entry *Entry) bool {
	return entry.Takes(actionKind(raw))
}

// checkBindings applies the rules of the points the host declares to the bindings of the offers a manifest declares. A binding of an offer that nothing declares is the window's to refuse.
func checkBindings(offers map[string]declared, bindings []manifestBinding) error {
	seen := make(map[[2]string]bool, len(bindings))
	for _, binding := range bindings {
		offer, ok := offers[binding.Offer]
		if !ok {
			continue
		}
		point, isHostPoint := LookupHostPoint(binding.Target)
		if ReservedOwner(ownerOf(binding.Target)) && !isHostPoint {
			return refuse("target of the binding of "+offer.name, "a point of a plugin, or one of the host's points ("+hostTargets()+")")
		}
		if isHostPoint {
			pair := [2]string{binding.Target, offer.id}
			if seen[pair] {
				return refuse("binding of "+offer.name+" to "+binding.Target, "a unique (target, offer) pair")
			}
			seen[pair] = true
		}
		// What the host publishes binds to the one point it is published for, and what a plugin defines to no point of the host.
		if offer.point != nil && offer.point.Placement != point.Placement || offer.point == nil && isHostPoint {
			return refuse("target of the binding of "+offer.name, "the point of the protocol of the offer")
		}
	}
	return nil
}
