package extplace

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

// A host never refuses an installed plugin for what it does not know: an unknown member, word or test inside one point, offer or binding leaves out that one, by its place, and the rest is read. An unknown
// member of the manifest itself is left out too. A document that is broken, over a bound or with characters that can disguise a text is refused whole. The window cuts the same way
// (packages/omniviewdev-runtime/src/ui/extensions/newer.ts), and newer.cases.json holds the two to one answer. The window decides every rule; the host decides those of its own points, of the tests of an
// outlet and of the words it knows.

// Unread is a part of a manifest that this host does not read: its place, such as `offers.cost.targets[0].when[1].matches`, which holds names and positions and never a value, and the refusal it would be.
type Unread struct {
	Place string
	Err   error
}

// rootPath is the path of the manifest itself, and the members that are its lists.
const (
	rootPath       = "root"
	memberPoints   = "points"
	memberOffers   = "offers"
	memberBindings = "bindings"
)

// member is one member of the manifest as it is written, in the order it is written.
type member struct {
	name  string
	value jsontext.Value
}

// reading is what has been read of one manifest so far.
type reading struct {
	written map[string][]jsontext.Value
	unread  []Unread
	// lost are the ids, as written, of the offers that are left out.
	lost map[string]bool
}

// Read reads a manifest as far as this host understands it: what is left out is not in what it answers, and is listed. The error is a refusal of the whole manifest.
func Read(data []byte) (*extmanifest.Manifest, []Unread, error) {
	if err := extmanifest.Grammar(data); err != nil {
		return nil, nil, err
	}
	members, err := membersOf(data)
	if err != nil {
		return nil, nil, err
	}
	read := reading{written: map[string][]jsontext.Value{}, unread: nil, lost: map[string]bool{}}
	manifest := &extmanifest.Manifest{SchemaVersion: 0, ID: "", Points: []extmanifest.Point{}, Offers: []extmanifest.Offer{}, Bindings: []extmanifest.Binding{}}
	for _, held := range members {
		switch held.name {
		case "schemaVersion":
			err = json.Unmarshal(held.value, &manifest.SchemaVersion)
		case "id":
			err = json.Unmarshal(held.value, &manifest.ID)
		case memberPoints, memberOffers, memberBindings:
			var items []jsontext.Value
			err = json.Unmarshal(held.value, &items)
			if items == nil || len(items) > extmanifest.MaxItems {
				err = errors.New("not a list")
			}
			read.written[held.name] = items
		default:
			read.unread = append(read.unread, Unread{Place: held.name, Err: &extmanifest.Error{Path: held.name, Expected: "no other member"}})
		}
		if err != nil {
			return nil, nil, &extmanifest.Error{Path: held.name, Expected: "a member of the schema"}
		}
	}
	if manifest.SchemaVersion != 2 || !segment(manifest.ID) || ReservedOwner(manifest.ID) || len(read.written) != 3 {
		return nil, nil, &extmanifest.Error{Path: rootPath, Expected: "a manifest of the schema"}
	}
	if cut := read.cut(manifest); cut != nil {
		return nil, nil, cut
	}
	if disguised(data, read.written[memberBindings]) {
		if len(read.unread) > 0 {
			return nil, nil, read.unread[0].Err
		}
		return nil, nil, &extmanifest.Error{Path: rootPath, Expected: "names and texts with no control or format character"}
	}
	return manifest, read.unread, nil
}

// membersOf are the members of the manifest in the order they are written.
func membersOf(data []byte) ([]member, error) {
	notObject := &extmanifest.Error{Path: rootPath, Expected: "an object"}
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != jsontext.KindBeginObject {
		return nil, notObject
	}
	var members []member
	for decoder.PeekKind() != jsontext.KindEndObject {
		token, err := decoder.ReadToken()
		if err != nil {
			return nil, notObject
		}
		name := token.String()
		value, err := decoder.ReadValue()
		if err != nil {
			return nil, notObject
		}
		members = append(members, member{name: name, value: value.Clone()})
	}
	return members, nil
}

// cut fills the manifest with what is understood of each of its points, offers and bindings.
func (r *reading) cut(manifest *extmanifest.Manifest) error {
	points, err := r.points(manifest)
	if err != nil {
		return err
	}
	offers, order, err := r.offers()
	if err != nil {
		return err
	}
	list := make([]extmanifest.Offer, 0, len(order))
	for _, id := range order {
		list = append(list, *offers[id].offer)
	}
	found := make(map[string]declared, len(offers))
	for id, held := range offers {
		found[id] = held.found
	}
	if taken := checkExports(list, found); taken != nil {
		return taken
	}
	bindings := r.bindings(manifest.ID, offers, points)

	targets := make(map[string][]string, len(offers))
	for _, binding := range bindings {
		targets[binding.Offer] = append(targets[binding.Offer], binding.Target)
	}
	dropped := map[string]bool{}
	for _, id := range order {
		held := offers[id]
		if unbound := checkBound(held, offers, targets); unbound != nil {
			dropped[id] = true
			place := r.placeOf(memberOffers, held.index)
			path := pathOf(unbound)
			// An offer whose every binding was left out is told of by them.
			told := path == "" && slices.ContainsFunc(r.unread, func(u Unread) bool { return strings.HasPrefix(u.Place, place+".targets[") })
			if !told {
				r.add(memberOffers, held.index, path, unbound)
			}
			continue
		}
		manifest.Offers = append(manifest.Offers, *held.offer)
	}
	for _, binding := range bindings {
		if !dropped[binding.Offer] {
			manifest.Bindings = append(manifest.Bindings, binding)
		}
	}
	return nil
}

// points reads the points, and answers the placements of the ones it keeps by the name a binding gives them.
func (r *reading) points(manifest *extmanifest.Manifest) (map[string]string, error) {
	points := map[string]string{}
	for i, raw := range r.written[memberPoints] {
		point, misfit := extmanifest.Item[extmanifest.Point](raw)
		if misfit != nil {
			r.add(memberPoints, i, misfit.Path, misfit)
			continue
		}
		if err := checkPoint(named("point", i, point.ID), point); err != nil {
			r.add(memberPoints, i, pathOf(err), err)
			continue
		}
		target := manifest.ID + "/" + point.ID
		if _, repeated := points[target]; repeated {
			return nil, refuse("points["+strconv.Itoa(i)+"].id", "a unique local point ID")
		}
		points[target] = point.Placement
		manifest.Points = append(manifest.Points, *point)
	}
	return points, nil
}

// keptOffer is an offer that is read, with its place in the list as it is written.
type keptOffer struct {
	offer *extmanifest.Offer
	found declared
	index int
}

// offers reads the offers, by their ids, and answers the ids in the order they are written.
func (r *reading) offers() (map[string]keptOffer, []string, error) {
	offers := map[string]keptOffer{}
	var order []string
	for i, raw := range r.written[memberOffers] {
		offer, misfit := extmanifest.Item[extmanifest.Offer](raw)
		if misfit != nil {
			r.lost[textOf(raw, "id")] = true
			r.add(memberOffers, i, misfit.Path, misfit)
			continue
		}
		found, err := checkOffer(named("offer", i, offer.ID), offer)
		if err != nil {
			r.lost[offer.ID] = true
			r.add(memberOffers, i, pathOf(err), err)
			continue
		}
		if _, repeated := offers[offer.ID]; repeated {
			return nil, nil, refuse("offers["+strconv.Itoa(i)+"].id", "a unique local offer ID")
		}
		offers[offer.ID] = keptOffer{offer: offer, found: found, index: i}
		order = append(order, offer.ID)
	}
	return offers, order, nil
}

// bindings reads the bindings of the offers that are read.
func (r *reading) bindings(source string, offers map[string]keptOffer, points map[string]string) []extmanifest.Binding {
	var bindings []extmanifest.Binding
	bound := map[[2]string]bool{}
	for i, raw := range r.written[memberBindings] {
		// A binding of an offer that is left out goes with it.
		if r.lost[textOf(raw, "offer")] {
			if _, kept := offers[textOf(raw, "offer")]; !kept {
				continue
			}
		}
		binding, misfit := extmanifest.Item[extmanifest.Binding](raw)
		if misfit != nil {
			r.add(memberBindings, i, misfit.Path, misfit)
			continue
		}
		held, known := offers[binding.Offer]
		if !known {
			r.add(memberBindings, i, "offer", refuse("bindings["+strconv.Itoa(i)+"].offer", "a declared local offer"))
			continue
		}
		if err := checkBinding(source, held.found, binding, points, bound); err != nil {
			r.add(memberBindings, i, pathOf(err), err)
			continue
		}
		bound[[2]string{binding.Target, held.offer.ID}] = true
		bindings = append(bindings, *binding)
	}
	return bindings
}

// checkBound applies the rules of what the bindings of a whole manifest make of one offer: it is bound somewhere, and the view it opens is offered and bound where it says.
func checkBound(held keptOffer, offers map[string]keptOffer, targets map[string][]string) error {
	where := "offers[" + strconv.Itoa(held.index) + "]"
	if len(targets[held.offer.ID]) == 0 {
		return refuse(where, "at least one binding for each offer")
	}
	// An openView that does not say what it opens is the window's to refuse.
	action := held.offer.Action
	if action == nil || action.Kind != ActionOpenView || action.Offer == nil || action.Point == nil {
		return nil
	}
	if view, ok := offers[*action.Offer]; !ok || view.offer.Kind != KindView {
		return refuse(where+".action.offer", "a local view offer")
	}
	if !slices.Contains(targets[*action.Offer], *action.Point) {
		return refuse(where+".action.point", "an explicit binding of the destination view offer to this exact point")
	}
	return nil
}

// textOf is a member of an item as it is written, when the item is an object and the member a text.
func textOf(raw jsontext.Value, name string) string {
	var members map[string]jsontext.Value
	var text string
	if json.Unmarshal(raw, &members) != nil || json.Unmarshal(members[name], &text) != nil {
		return ""
	}
	return text
}

// placeOf is how the list of what was left out names an item: by its id, and a binding by its offer and its position among the bindings of that offer.
func (r *reading) placeOf(list string, index int) string {
	name := "id"
	if list == memberBindings {
		name = "offer"
	}
	id := textOf(r.written[list][index], name)
	if !segment(id) {
		return list + "[" + strconv.Itoa(index) + "]"
	}
	if list != memberBindings {
		return list + "." + id
	}
	position := 0
	for _, raw := range r.written[list][:index] {
		if textOf(raw, name) == id {
			position++
		}
	}
	return "offers." + id + ".targets[" + strconv.Itoa(position) + "]"
}

func (r *reading) add(list string, index int, path string, err error) {
	place := r.placeOf(list, index)
	switch {
	case path == "":
	case strings.HasPrefix(path, "["):
		place += path
	default:
		place += "." + path
	}
	r.unread = append(r.unread, Unread{Place: place, Err: err})
}

// The forms of the place a refusal names (HostBindingError.Where), as newer.ts reads them of the window's.
var (
	ofCondition = regexp.MustCompile(`^condition (\d+) of `)
	ofIndexed   = regexp.MustCompile(`^(?:points|offers|bindings)\[\d+\]\.?(.*)$`)
	ofMember    = regexp.MustCompile(`^([\w.]+) of `)
)

// pathOf is the member of an item that a refusal of its rules is about, as a path; empty where it is about the whole of it.
func pathOf(err error) string {
	var refusal *HostBindingError
	if !errors.As(err, &refusal) {
		return ""
	}
	if found := ofCondition.FindStringSubmatch(refusal.Where); found != nil {
		number, _ := strconv.Atoi(found[1])
		return "when[" + strconv.Itoa(number-1) + "]"
	}
	if found := ofIndexed.FindStringSubmatch(refusal.Where); found != nil {
		return found[1]
	}
	if found := ofMember.FindStringSubmatch(refusal.Where); found != nil && found[1] != "binding" {
		return found[1]
	}
	return ""
}

// disguised reports whether a name of a member, or a text of a test of an outlet, has a character that can make it read in another order than it is stored, or not show at all.
func disguised(data []byte, bindings []jsontext.Value) bool {
	var document any
	if json.Unmarshal(data, &document) != nil || hides(document, false) {
		return true
	}
	for _, raw := range bindings {
		var binding struct {
			When []map[string]any `json:"when"`
		}
		// A binding of another shape is left out, and holds no test that is read.
		if json.Unmarshal(raw, &binding) != nil {
			continue
		}
		for _, test := range binding.When {
			if (test["type"] != nil || test["label"] != nil || test["serves"] != nil) && hides(test, true) {
				return true
			}
		}
	}
	return false
}

// hides walks a value for such a character in the names of its members, and with texts in its strings too.
func hides(value any, texts bool) bool {
	switch held := value.(type) {
	case string:
		return texts && !printable(held)
	case []any:
		return slices.ContainsFunc(held, func(item any) bool { return hides(item, texts) })
	case map[string]any:
		for name, item := range held {
			if !printable(name) || hides(item, texts) {
				return true
			}
		}
	}
	return false
}
