package extplace

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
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
	memberFacts    = "facts"
)

// member is one member of the manifest as it is written, in the order it is written.
type member struct {
	name  string
	value jsontext.Value
}

// item is one point, offer or binding as it is written.
type item struct {
	raw jsontext.Value
	// id is its id, and for a binding the offer it binds; empty where it has none that is a text.
	id string
	// position is that of a binding among the bindings of its offer.
	position int
}

// reading is what has been read of one manifest so far.
type reading struct {
	written map[string][]item
	unread  []Unread
	// lost are the ids, as written, of the offers that are left out.
	lost map[string]bool
	// told are the places of the offers that a binding left out tells of.
	told map[string]bool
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
	read := reading{written: map[string][]item{}, unread: nil, lost: map[string]bool{}, told: map[string]bool{}}
	manifest := &extmanifest.Manifest{SchemaVersion: 0, ID: "", Points: []extmanifest.Point{}, Offers: []extmanifest.Offer{}, Bindings: []extmanifest.Binding{}}
	for position, held := range members {
		switch held.name {
		case "schemaVersion":
			err = json.Unmarshal(held.value, &manifest.SchemaVersion)
		case "id":
			err = json.Unmarshal(held.value, &manifest.ID)
		case memberPoints, memberOffers, memberBindings, memberFacts:
			var items []jsontext.Value
			err = json.Unmarshal(held.value, &items)
			if items == nil || len(items) > extmanifest.MaxItems || held.name == memberFacts && len(items) > maxFactSets {
				err = errors.New("not a list")
			}
			read.written[held.name] = itemsOf(items, held.name)
		default:
			name := held.name
			if !segment(name) {
				name = "#" + strconv.Itoa(position)
			}
			read.unread = append(read.unread, Unread{Place: name, Err: &extmanifest.Error{Path: name, Expected: "no other member"}})
		}
		if err != nil {
			return nil, nil, &extmanifest.Error{Path: held.name, Expected: "a member of the schema"}
		}
	}
	// Sets of facts are the one list that need not be there.
	lists := 3
	if _, published := read.written[memberFacts]; published {
		lists++
	}
	if manifest.SchemaVersion != 2 || !segment(manifest.ID) || ReservedOwner(manifest.ID) || len(read.written) != lists {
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

// itemsOf are the items of a list of the manifest, each with what its place is named by, read once.
func itemsOf(raws []jsontext.Value, list string) []item {
	name := "id"
	if list == memberBindings {
		name = "offer"
	}
	items := make([]item, len(raws))
	positions := map[string]int{}
	for i, raw := range raws {
		var members map[string]jsontext.Value
		var id string
		if json.Unmarshal(raw, &members) != nil || json.Unmarshal(members[name], &id) != nil {
			id = ""
		}
		items[i] = item{raw: raw, id: id, position: positions[id]}
		positions[id]++
	}
	return items
}

// unique refuses a manifest that gives one id twice, whether this host reads both or not.
func (r *reading) unique(list, what string) error {
	seen := map[string]bool{}
	for i, held := range r.written[list] {
		if segment(held.id) && seen[held.id] {
			return refuse(list+"["+strconv.Itoa(i)+"].id", "a unique local "+what+" ID")
		}
		seen[held.id] = true
	}
	return nil
}

// checkExports refuses a manifest in which the command of an item is exported under the id of an offer: what the role module of a manifest exports is one set of names, whether
// this host reads both offers or not.
func (r *reading) checkExports() error {
	offers := r.written[memberOffers]
	ids := make(map[string]int, len(offers))
	for i, held := range offers {
		ids[held.id] = i
	}
	for i, held := range offers {
		var offer struct {
			Kind   string `json:"kind"`
			Action struct {
				Kind string `json:"kind"`
			} `json:"action"`
		}
		// An item that is no object, or whose members are no texts, carries no command.
		if json.Unmarshal(held.raw, &offer) != nil || offer.Kind != KindItem || offer.Action.Kind != ActionCommand {
			continue
		}
		if other, taken := ids[held.id+commandExportSuffix]; taken {
			return refuse("id of "+named("offer", other, offers[other].id), "an id that is not the export of the command of "+named("offer", i, held.id))
		}
	}
	return nil
}

// keptOffer is an offer that is read, with its place in the list as it is written.
type keptOffer struct {
	offer *extmanifest.Offer
	found declared
	index int
}

// keptBinding is a binding that is read, with its place in the list as it is written.
type keptBinding struct {
	binding *extmanifest.Binding
	index   int
}

// kept is what is read of a manifest before the parts of it are held to one another.
type kept struct {
	offers   map[string]keptOffer
	order    []string
	bindings []keptBinding
}

// cut fills the manifest with what is understood of each of its points, offers and bindings, and of what they make together.
func (r *reading) cut(manifest *extmanifest.Manifest) error {
	if err := r.unique(memberPoints, "point"); err != nil {
		return err
	}
	if err := r.unique(memberOffers, "offer"); err != nil {
		return err
	}
	if err := r.facts(manifest); err != nil {
		return err
	}
	points, err := r.points(manifest)
	if err != nil {
		return err
	}
	if taken := r.checkExports(); taken != nil {
		return taken
	}
	read := r.offers(manifest.ID)
	read.bindings = r.bindings(manifest.ID, read.offers, points)

	// What is left out takes with it what needs it, and then what the parts that are left make together is held to its bounds, in the order they are written: a part
	// that is left out counts for nothing.
	r.sweep(&read)
	r.bound(&read)
	r.sweep(&read)
	for _, id := range read.order {
		manifest.Offers = append(manifest.Offers, *read.offers[id].offer)
	}
	for _, held := range read.bindings {
		manifest.Bindings = append(manifest.Bindings, *held.binding)
	}
	return nil
}

// sweep drops the offers that are bound nowhere, or open a view that is not there, and the bindings of what is dropped.
func (r *reading) sweep(read *kept) {
	targets := make(map[string][]string, len(read.offers))
	for _, held := range read.bindings {
		targets[held.binding.Offer] = append(targets[held.binding.Offer], held.binding.Target)
	}
	var dropped []string
	for _, id := range read.order {
		held := read.offers[id]
		unbound := checkBound(held, read.offers, targets)
		if unbound == nil {
			continue
		}
		dropped = append(dropped, id)
		path := pathOf(unbound)
		// An offer whose every binding was left out is told of by them.
		if path != "" || !r.told[r.placeOf(memberOffers, held.index)] {
			r.add(memberOffers, held.index, path, unbound)
		}
	}
	read.drop(dropped)
}

// drop takes offers out, with their bindings.
func (k *kept) drop(ids []string) {
	for _, id := range ids {
		delete(k.offers, id)
	}
	k.order = slices.DeleteFunc(k.order, func(id string) bool { _, ok := k.offers[id]; return !ok })
	k.bindings = slices.DeleteFunc(k.bindings, func(held keptBinding) bool { _, ok := k.offers[held.binding.Offer]; return !ok })
}

// What the offers of one plugin read links of goes to the host as one read for a page, which the host holds to these bounds (MaxAsks, MaxCountTypes).
const (
	maxLinkedKinds = 64
	maxLinkedAsks  = 32
)

// linkedRead is one selection of links: the types, the relationships it keeps them to, whether it asks for the links of weak keys, and whose types they are.
type linkedRead struct {
	Kinds, Relationships []string
	Weak                 bool
	Of                   *string
	// Column marks a column of what is linked, which counts for its type and is no selection of the page's read.
	Column bool `json:"-"`
}

// linkedTotals is what the parts taken so far read links of.
type linkedTotals struct{ kinds, asks map[string]bool }

// take counts a part whole, or refuses it where it goes over a bound and counts nothing of it.
func (t *linkedTotals) take(where string, reads []linkedRead) error {
	if len(reads) == 0 {
		return nil
	}
	kinds, asks := maps.Clone(t.kinds), maps.Clone(t.asks)
	for _, read := range reads {
		for _, kind := range read.Kinds {
			kinds[kind] = true
		}
		if read.Column {
			continue
		}
		sorted := linkedRead{Kinds: slices.Sorted(slices.Values(read.Kinds)), Relationships: slices.Sorted(slices.Values(read.Relationships)), Weak: read.Weak, Of: read.Of, Column: false}
		key, err := json.Marshal(sorted)
		if err != nil {
			return refuse(where, "a selection of links")
		}
		asks[string(key)] = true
	}
	if len(kinds) > maxLinkedKinds {
		return refuse(where, "at most "+strconv.Itoa(maxLinkedKinds)+" types over all offers and conditions")
	}
	if len(asks) > maxLinkedAsks {
		return refuse(where, "at most "+strconv.Itoa(maxLinkedAsks)+" selections over all offers and conditions")
	}
	t.kinds, t.asks = kinds, asks
	return nil
}

// bound leaves out the offers, and then the bindings, that read more links than the host reads for a page.
func (r *reading) bound(read *kept) {
	totals := linkedTotals{kinds: map[string]bool{}, asks: map[string]bool{}}
	var dropped []string
	for _, id := range read.order {
		held := read.offers[id]
		var reads []linkedRead
		where := "linked of " + held.found.name
		if linked := held.offer.Linked; linked != nil {
			reads = append(reads, linkedRead{Kinds: linked.Kinds, Relationships: linked.Relationships, Weak: weak(linked), Of: linked.Of, Column: false})
		}
		if value := held.offer.Value; value != nil && value.Linked != nil {
			where = "value of " + held.found.name
			reads = append(reads, linkedRead{Kinds: []string{value.Linked.Kind}, Relationships: nil, Weak: false, Of: nil, Column: true})
		}
		if over := totals.take(where, reads); over != nil {
			dropped = append(dropped, id)
			r.add(memberOffers, held.index, pathOf(over), over)
		}
	}
	read.drop(dropped)
	read.bindings = slices.DeleteFunc(read.bindings, func(held keptBinding) bool {
		offer := read.offers[held.binding.Offer]
		var reads []linkedRead
		for _, test := range held.binding.When {
			if test.Linked != nil {
				reads = append(reads, linkedRead{Kinds: []string{*test.Linked}, Relationships: nil, Weak: weak(offer.offer.Linked), Of: test.Of, Column: false})
			}
		}
		over := totals.take("conditions of "+offer.found.name, reads)
		if over == nil {
			return false
		}
		r.add(memberBindings, held.index, pathOf(over), over)
		return true
	})
}

func weak(linked *extmanifest.Linked) bool {
	return linked != nil && linked.IncludeWeak != nil && *linked.IncludeWeak
}

// points reads the points, and answers the placements of the ones it keeps by the name a binding gives them.
func (r *reading) points(manifest *extmanifest.Manifest) (map[string]string, error) {
	points, locators := map[string]string{}, map[extmanifest.Contract]bool{}
	for i, held := range r.written[memberPoints] {
		point, misfit := extmanifest.Item[extmanifest.Point](held.raw)
		if misfit != nil {
			r.add(memberPoints, i, misfit.Path, misfit)
			continue
		}
		if err := checkPoint(named("point", i, point.ID), point); err != nil {
			r.add(memberPoints, i, pathOf(err), err)
			continue
		}
		if point.Contract != nil {
			if locators[*point.Contract] {
				return nil, refuse("points["+strconv.Itoa(i)+"].contract", "one point per named package export")
			}
			locators[*point.Contract] = true
		}
		points[manifest.ID+"/"+point.ID] = point.Placement
		manifest.Points = append(manifest.Points, *point)
	}
	return points, nil
}

// offers reads the offers, by their ids, in the order they are written.
func (r *reading) offers(source string) kept {
	read := kept{offers: map[string]keptOffer{}, order: nil, bindings: nil}
	for i, held := range r.written[memberOffers] {
		offer, misfit := extmanifest.Item[extmanifest.Offer](held.raw)
		if misfit != nil {
			r.lost[held.id] = true
			r.add(memberOffers, i, misfit.Path, misfit)
			continue
		}
		found, err := checkOffer(source, named("offer", i, offer.ID), offer)
		if err != nil {
			r.lost[offer.ID] = true
			r.add(memberOffers, i, pathOf(err), err)
			continue
		}
		read.offers[offer.ID] = keptOffer{offer: offer, found: found, index: i}
		read.order = append(read.order, offer.ID)
	}
	return read
}

// bindings reads the bindings of the offers that are read.
func (r *reading) bindings(source string, offers map[string]keptOffer, points map[string]string) []keptBinding {
	var bindings []keptBinding
	bound := map[[2]string]bool{}
	for i, written := range r.written[memberBindings] {
		// A binding of an offer that is left out goes with it.
		if _, known := offers[written.id]; !known && r.lost[written.id] {
			continue
		}
		binding, misfit := extmanifest.Item[extmanifest.Binding](written.raw)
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
		bindings = append(bindings, keptBinding{binding: binding, index: i})
	}
	return bindings
}

// checkBound applies the rules of what the bindings of a whole manifest make of one offer: it is bound somewhere, and the view it opens is offered and bound where it says.
func checkBound(held keptOffer, offers map[string]keptOffer, targets map[string][]string) error {
	where := "offers[" + strconv.Itoa(held.index) + "]"
	if len(targets[held.offer.ID]) == 0 {
		return refuse(where, "at least one binding for each offer")
	}
	if err := checkOpens(held, offers); err != nil {
		return err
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
	if point, ok := LookupHostPoint(*action.Point); ok && point.Panel != nil {
		return refuse("action of "+named("offer", held.index, held.offer.ID), "a point whose view is opened, which a panel is not")
	}
	return checkOpener(named("offer", held.index, held.offer.ID), *action.Point, targets[held.offer.ID])
}

// checkOpener refuses an offer that opens a tab of a resource from a place that has no page to open it on: only the menu of a
// resource has one, and an item of a bar that named such a tab would do nothing.
func checkOpener(name, opened string, targets []string) error {
	view, ok := LookupHostPoint(opened)
	if !ok || view.Names == "" {
		return nil
	}
	for _, target := range targets {
		if from, found := LookupHostPoint(target); !found || from.Kind != KindMenu || from.Names != view.Names {
			return refuse("target of the binding of "+name, "host/resource-item, the menu of the resource whose tab it opens")
		}
	}
	return nil
}

// placeOf is how the list of what was left out names an item: by its id, and a binding by its offer and its position among the bindings of that offer.
func (r *reading) placeOf(list string, index int) string {
	held := r.written[list][index]
	switch {
	case !segment(held.id):
		return list + "[" + strconv.Itoa(index) + "]"
	case list != memberBindings:
		return list + "." + held.id
	}
	return "offers." + held.id + ".targets[" + strconv.Itoa(held.position) + "]"
}

func (r *reading) add(list string, index int, path string, err error) {
	place := r.placeOf(list, index)
	if list == memberBindings {
		r.told["offers."+r.written[list][index].id] = true
	}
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
	ofIndexed   = regexp.MustCompile(`^(?:points|offers|bindings|facts)\[\d+\]\.?(.*)$`)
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
	found := ofMember.FindStringSubmatch(refusal.Where)
	switch {
	case found == nil || found[1] == "binding":
		return ""
	case found[1] == "conditions":
		return "when"
	}
	return found[1]
}

// disguised reports whether a name of a member, or a text of a test of an outlet that this host knows, has a character that can make it read in another order than it is
// stored, or not show at all.
func disguised(data []byte, bindings []item) bool {
	var document any
	if json.Unmarshal(data, &document) != nil || hidesName(document) {
		return true
	}
	for _, held := range bindings {
		var binding struct {
			When []map[string]any `json:"when"`
		}
		// A binding of another shape is left out, and holds no test that is read.
		if json.Unmarshal(held.raw, &binding) != nil {
			continue
		}
		for _, test := range binding.When {
			if slices.ContainsFunc(testTexts(test), func(text any) bool {
				written, ok := text.(string)
				return ok && !printable(written)
			}) {
				return true
			}
		}
	}
	return false
}

// testTexts are the texts of a test of an outlet that are read as they are stored: what else a later test holds goes with it.
func testTexts(test map[string]any) []any {
	texts := []any{test["label"]}
	if test["label"] != nil {
		texts = append(texts, test["equals"])
	}
	for _, list := range []any{test["type"], test["serves"]} {
		selectors, _ := list.([]any)
		for _, one := range selectors {
			if selector, ok := one.(map[string]any); ok {
				texts = append(texts, selector["provider"], selector["type"])
			}
		}
	}
	return texts
}

// hidesName walks a value for such a character in the names of its members.
func hidesName(value any) bool {
	switch held := value.(type) {
	case []any:
		return slices.ContainsFunc(held, hidesName)
	case map[string]any:
		for name, inner := range held {
			if !printable(name) || hidesName(inner) {
				return true
			}
		}
	}
	return false
}
