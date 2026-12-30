package organization

import (
	"cmp"
	"encoding/json/v2"
	"iter"
	"maps"
	"math"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

const (
	// All evidence stays until one of two limits is reached: maxSightings for one address, and maxStored for all of them together.
	maxSightings = 4096
	maxStored    = 32768
	// pluginShare is what a plugin may hold of the store, in sightings and so in addresses, whatever others want to keep. It may hold more while there is room.
	pluginShare = maxStored / 4
	// keptNames and maxGivenBytes bound what is kept of the names of a connection: a plugin may make a new one at each listing.
	keptNames     = 64
	maxGivenBytes = 4096
)

// Listed is what a plugin's listing says of one connection. The host keeps no Target and no value of a key, only their digests.
type Listed struct {
	Connection string
	Name       string   // as its source calls it
	Former     []string // the ids that it had
	Target     string
	Keys       []link.ConnectionKey
	// Override stands for how a profile of a person has the connection reached, when the listing cannot say which system that is. Secrets stands for the
	// secrets of that profile: it is compared with the one before and stored nowhere.
	Override, Secrets systemdigest.Digest
	Version           string // of the plugin
	Facts             Facts
}

// same says that a listing says nothing else of a connection than the one before. Its facts are no evidence: another one does not say that another system is there.
func (l *Listed) same(other *Listed) bool {
	return l.Connection == other.Connection && l.Name == other.Name && l.Target == other.Target && l.Override == other.Override && l.Secrets == other.Secrets &&
		slices.Equal(l.Former, other.Former) && slices.Equal(l.Keys, other.Keys)
}

// noting is the circumstance of evidence: its revision, that of a change that is made at the same time, and the time.
type noting struct {
	revision, pending uint64
	at                time.Time
}

// validAddress says that a connection can be named in the file: no plugin has a slash in its id, and no id is empty or no text.
func validAddress(key AddressKey) bool {
	return key.Plugin != "" && !strings.Contains(key.Plugin, "/") && key.Connection != "" && len(key.Plugin) <= maxGivenBytes &&
		len(key.Connection) <= maxGivenBytes && utf8.ValidString(key.Plugin) && utf8.ValidString(key.Connection)
}

// sound says that the evidence is as this host writes it: one present sighting at most, and none of a revision that is still to come.
func (a Address) sound(revision uint64) bool {
	present := 0
	for _, s := range a.Seen {
		if s.Last == 0 {
			present++
		}
		if s.First == 0 || s.First > revision || s.Last > revision || s.Last != 0 && s.Last < s.First {
			return false
		}
	}
	return present <= 1 && a.DroppedAt <= revision
}

// present is where the present sighting is, below zero when there is none.
func (a Address) present() int {
	return slices.IndexFunc(a.Seen, func(s Sighting) bool { return s.Last == 0 })
}

// sightingOf is what a listing says of a connection, as evidence.
func sightingOf(listed *Listed) Sighting {
	s := Sighting{Form: systemdigest.Form} //nolint:exhaustruct // see sets the rest when it is kept.
	if !listed.Override.IsZero() {
		return hiddenBy(listed)
	}
	s.Keys, s.Loopback = digestsOf(listed.Keys)
	if listed.Target != "" {
		s.Target = systemdigest.Of(listed.Target)
	}
	return s
}

// digestsOf are keys as evidence, sorted and once each, and whether one is an origin on this machine: whatever listens there today has it, so it is no
// key. A value that its kind does not accept is none.
func digestsOf(keys []link.ConnectionKey) ([]KeyDigest, bool) {
	var out []KeyDigest
	loopback := false
	for _, key := range keys {
		kind, known := link.Core().Lookup(key.Kind)
		if !known {
			continue
		}
		value, accepted := kind.Normalize(key.Value)
		switch {
		case !accepted:
		case kind.Name == link.KindHTTPOrigin && onThisMachine(value):
			loopback = true
		default:
			out = append(out, KeyDigest{Kind: kind.Name, Digest: systemdigest.Of(value)})
		}
	}
	return sortedKeys(out), loopback
}

func sortedKeys(keys []KeyDigest) []KeyDigest {
	slices.SortFunc(keys, func(a, b KeyDigest) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Digest.Hex(), b.Digest.Hex()))
	})
	return slices.Compact(keys)
}

// onThisMachine says that an origin is reached on this machine: a loopback address, its name, or the address of no interface, which a connection
// takes for the loopback one.
func onThisMachine(origin string) bool {
	address, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(address.Hostname(), ".")
	if ip, ipErr := netip.ParseAddr(host); ipErr == nil {
		return ip.Unmap().IsLoopback() || ip.IsUnspecified()
	}
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// listing is the present sighting after a listing said another, and whether that is another one. What a listing does not say is no difference. The same
// target keeps the ids that were read behind it, and may state fewer keys. Where no target says that the system is the same, fewer keys do not say so.
func (s Sighting) listing(said Sighting) (Sighting, bool) {
	if said.Hidden || s.Hidden {
		if said.sameWay(s) {
			return s, false
		}
		return said, true
	}
	if said.Target.IsZero() && len(said.Keys) == 0 && !said.Loopback {
		return s, false
	}
	if said.Form != s.Form {
		return said, true
	}
	if said.Target.IsZero() {
		return said, said.Loopback != s.Loopback || !slices.Equal(said.Keys, s.Keys)
	}
	if said.Target != s.Target {
		return said, true
	}
	said.Exclusive = s.Exclusive
	return said, !holds(s.Keys, said.Keys) || said.Loopback && !s.Loopback
}

// signIn is the present sighting after a sign-in read ids, and whether that is another one. An id of a kind that had another one says that the system
// is another, of which nothing else was read yet. One of a kind that had none is added to the others.
func (s Sighting) signIn(ids []KeyDigest) (Sighting, bool) {
	if s.Form != systemdigest.Form {
		// Nothing of another form is carried over.
		return Sighting{Form: systemdigest.Form, Hidden: s.Hidden, Exclusive: ids}, len(ids) != 0 //nolint:exhaustruct // Nothing else is known.
	}
	if holds(s.Exclusive, ids) {
		return s, false
	}
	differs := slices.ContainsFunc(ids, func(id KeyDigest) bool {
		return !slices.Contains(s.Exclusive, id) && slices.ContainsFunc(s.Exclusive, func(k KeyDigest) bool { return k.Kind == id.Kind })
	})
	if !differs {
		ids = sortedKeys(slices.Concat(s.Exclusive, ids))
	}
	s.Exclusive = ids
	return s, true
}

func holds(all, some []KeyDigest) bool {
	return !slices.ContainsFunc(some, func(k KeyDigest) bool { return !slices.Contains(all, k) })
}

// see makes s the present sighting. One that comes back is a new one. The address is a copy that shares nothing it writes.
func (a Address) see(s Sighting, n noting, version string) Address {
	a.Seen = slices.Clone(a.Seen)
	if i := a.present(); i >= 0 {
		a.Seen[i].Last = n.revision
	}
	if !utf8.ValidString(version) {
		version = ""
	}
	s.First, s.Last, s.At, s.PluginVersion, s.Unknown = n.revision, 0, n.at, version, nil
	a.Seen = append(a.Seen, s)
	return a
}

// presentAt says that a sighting was the present one when a change of a revision was made.
func (s Sighting) presentAt(revision uint64) bool {
	return s.First < revision && (s.Last == 0 || revision < s.Last)
}

// item is what two sightings may have in common: a target, an id or a key, of one form.
type item struct {
	form   uint16
	kind   string // empty for a target
	digest systemdigest.Digest
}

func (s Sighting) items(visit func(item)) {
	if !s.Target.IsZero() {
		visit(item{s.Form, "", s.Target})
	}
	for _, keys := range [][]KeyDigest{s.Keys, s.Exclusive} {
		for _, k := range keys {
			visit(item{s.Form, k.Kind, k.Digest})
		}
	}
}

func (s Sighting) hasOne(of map[item]bool) bool {
	found := false
	s.items(func(i item) { found = found || of[i] })
	return found
}

// needs are the addresses that have a card, or had one that an undo can bring back, each with the revisions at which an environment was said of it. Each
// word counts, also one that is not production, because the word itself can be made so later.
type needs map[AddressKey][]uint64

func (d *document) needs() needs {
	addresses := make(map[ThingID][]AddressKey, len(d.Things))
	out := needs{}
	place := func(id ThingID, thing Thing) {
		if key := thing.address(); !slices.Contains(addresses[id], key) {
			addresses[id] = append(addresses[id], key)
			out[key] = nil
		}
	}
	for id, thing := range d.Things {
		place(id, thing)
	}
	for c := range d.undone() {
		var thing Thing
		if c.Table == tableThings && c.Before != nil && json.Unmarshal(c.Before, &thing) == nil {
			place(ThingID(c.Key), thing)
		}
	}
	say := func(id ThingID, revision uint64) {
		for _, key := range addresses[id] {
			out[key] = append(out[key], revision)
		}
	}
	for row, marks := range d.Marks {
		if marks.Environment.Set {
			say(row.ID, marks.Environment.Stamp.Said)
		}
	}
	for c := range d.undone() {
		if said, there := c.environmentSaid(); there {
			say(rowOf[ThingID](c.place).ID, said)
		}
	}
	return out
}

// undone are the cells of every change that can be undone.
func (d *document) undone() iter.Seq[*cell] {
	return func(yield func(*cell) bool) {
		for i := range d.Undo {
			for j := range d.Undo[i].Cells {
				if !yield(&d.Undo[i].Cells[j]) {
					return
				}
			}
		}
	}
}

// notes takes evidence into the next document. Nothing is dropped but at a limit, and then it is counted. For the limit of the store whole addresses go
// (supplies.next says which). Where there is none, a new address is not taken, and one that grows gives its own oldest sighting. A sighting in which an
// environment was said stays.
type notes struct {
	noting

	base, next *document
	changed    bool
	who        presence
	free       int
	// supplies are worked out at the limit of the store, and needed at each limit.
	supplies *supplies
	needed   needs
	// lost are the items of what was dropped or not taken.
	lost map[item]bool
	// retried says that what is put now was not taken before and is counted already.
	retried bool
	// skipped are the addresses that were not taken, taken those that are listed and went for others, and cut what is to be told of what was dropped.
	skipped int
	taken   []AddressKey
	cut     []limited
}

// limits are maxSightings, maxStored and pluginShare, but in a test.
type limits struct{ sightings, stored, share int }

// presence says what is known of the plugins of now. Until known, nobody knows which are installed, and nothing goes for others.
type presence struct {
	limits limits
	known  bool
	// gone says that a plugin lists an address no more, or is not installed, and absent that it is not.
	gone   func(AddressKey) bool
	absent func(plugin string) bool
}

func (d *document) notes(n noting, who presence) *notes {
	next := *d
	next.Revision = n.revision
	free := who.limits.stored
	for _, address := range d.Addresses {
		free -= len(address.Seen)
	}
	return &notes{noting: n, base: d, next: &next, who: who, free: free} //nolint:exhaustruct // The rest is worked out at a limit.
}

func (e *notes) addresses() map[AddressKey]Address {
	if !e.changed {
		e.changed, e.next.Addresses = true, maps.Clone(e.base.Addresses)
	}
	return e.next.Addresses
}

// put keeps an address that may have one sighting more than before. named says that a card is made for it now: it is taken in any case.
func (e *notes) put(key AddressKey, is Address, named bool) {
	was := e.next.Addresses[key]
	if len(is.Seen) <= len(was.Seen) {
		e.addresses()[key] = is
		return
	}
	_, carded := e.needsOf(key)
	carded = carded || named
	room := e.room(key, carded)
	if !room && len(was.Seen) == 0 && !named {
		e.skipped++
		if !e.retried {
			e.lose(is.Seen)
		}
		return
	}
	// Over the limit for as long as a change is made or a start is under way: the next sighting makes the room.
	waits := !e.who.known || carded && e.pending != math.MaxUint64
	if !room && !waits || len(is.Seen) > e.who.limits.sightings {
		is = e.shorten(key, is)
	}
	if e.next.Dropped != 0 && is.complete() {
		// Of the address itself, or of what it is like now, something may have gone before.
		is.DroppedAt = max(e.next.DroppedAt, 1)
	}
	e.free -= len(is.Seen) - len(was.Seen)
	if e.supplies != nil {
		e.supplies.used[key.Plugin] += len(is.Seen) - len(was.Seen)
	}
	e.addresses()[key] = is
}

// room makes room for a sighting of an address, and says whether there is. While a change is made nobody knows which address it gives a card.
func (e *notes) room(key AddressKey, carded bool) bool {
	for e.free <= 0 {
		if e.pending != math.MaxUint64 || !e.who.known {
			return false
		}
		if e.supplies == nil {
			e.supplies = e.supply()
		}
		first, there := e.supplies.next(key, carded)
		if !there {
			return false
		}
		gone := e.next.Addresses[first].Seen
		e.free += len(gone)
		e.supplies.used[first.Plugin] -= len(gone)
		delete(e.addresses(), first)
		e.lose(gone)
		e.cut = append(e.cut, limited{first.Plugin, overStored})
		if !e.who.gone(first) {
			e.taken = append(e.taken, first)
		}
	}
	return true
}

// lose counts what was dropped or not taken.
func (e *notes) lose(gone []Sighting) {
	e.addresses()
	e.next.Dropped, e.next.DroppedAt = e.next.Dropped+1, e.revision
	if e.lost == nil {
		e.lost = map[item]bool{}
	}
	for _, s := range gone {
		s.items(func(i item) { e.lost[i] = true })
	}
}

// settle counts what was lost on each address that has something in common with it.
func (e *notes) settle() {
	if len(e.lost) == 0 {
		return
	}
	for key, address := range e.next.Addresses {
		if address.DroppedAt == e.revision && address.Dropped != 0 || !slices.ContainsFunc(address.Seen, func(s Sighting) bool { return s.hasOne(e.lost) }) {
			continue
		}
		address.missing(e.revision)
		e.addresses()[key] = address
		if _, carded := e.needs()[key]; carded {
			e.cut = append(e.cut, limited{key.Plugin, overAlike})
		}
	}
}

func (a *Address) missing(revision uint64) { a.Dropped, a.DroppedAt = a.Dropped+1, revision }

// complete says that nothing of the evidence of an address, or of what it has something in common with, is known to be missing or may be.
func (a Address) complete() bool { return a.Dropped == 0 && a.DroppedAt == 0 }

// unproven says of a document that is not the last one that was saved that evidence may be missing: of each address, and of each that is recorded later.
func (d *document) unproven(revision uint64) {
	d.Dropped, d.DroppedAt = d.Dropped+1, revision
	for key, address := range d.Addresses {
		address.missing(revision)
		d.Addresses[key] = address
	}
}

func (e *notes) needsOf(key AddressKey) ([]uint64, bool) {
	if e.needed == nil && e.free > 0 && len(e.next.Addresses[key].Seen) < e.who.limits.sightings {
		return nil, false // Nobody needs to know: there is room.
	}
	said, carded := e.needs()[key]
	return said, carded
}

func (e *notes) needs() needs {
	if e.needed == nil {
		e.needed = e.base.needs()
	}
	return e.needed
}

// supplies are the addresses that can go for others, by plugin. None has a card.
type supplies struct {
	needed needs
	share  int // that of a plugin
	of     map[string]*supply
	used   map[string]int
	absent func(plugin string) bool
}

// supply are the addresses of one plugin that can go, of each class the oldest first.
type supply [classes][]AddressKey

// The classes of what can go, the first one first. Something in common with a card is a reason to go later, not to stay: a plugin could fill the store
// with it.
const (
	goneClass = iota
	listedClass
	goneAlikeClass
	listedAlikeClass
	classes
)

func (e *notes) supply() *supplies {
	carded := map[item]bool{}
	out := &supplies{needed: e.needs(), share: e.who.limits.share, of: map[string]*supply{}, used: map[string]int{}, absent: e.who.absent}
	for key := range out.needed {
		for _, s := range e.next.Addresses[key].Seen {
			s.items(func(i item) { carded[i] = true })
		}
	}
	newest := make(map[AddressKey]uint64, len(e.next.Addresses))
	for key, address := range e.next.Addresses {
		out.used[key.Plugin] += len(address.Seen)
		of := out.of[key.Plugin]
		if of == nil {
			of = &supply{}
			out.of[key.Plugin] = of
		}
		newest[key] = address.newest()
		if out.hasCard(key) {
			continue
		}
		class := goneClass
		if !e.who.gone(key) {
			class = listedClass
		}
		if slices.ContainsFunc(address.Seen, func(s Sighting) bool { return s.hasOne(carded) }) {
			class += goneAlikeClass
		}
		of[class] = append(of[class], key)
	}
	for _, of := range out.of {
		for _, keys := range of {
			slices.SortFunc(keys, func(a, b AddressKey) int {
				return cmp.Or(cmp.Compare(newest[a], newest[b]), cmp.Compare(a.Connection, b.Connection))
			})
		}
	}
	return out
}

func (a Address) newest() uint64 {
	newest := uint64(0)
	for _, s := range a.Seen {
		newest = max(newest, s.First)
	}
	return newest
}

func (s *supplies) hasCard(key AddressKey) bool {
	_, has := s.needed[key]
	return has
}

// next is the address that goes for another one, which has a card or not: first of the plugins that are not installed or over their share, then of the
// plugin itself, then of the others, and of more than one the largest first.
func (s *supplies) next(key AddressKey, carded bool) (AddressKey, bool) {
	var ranks [3][]string
	for _, plugin := range slices.SortedFunc(maps.Keys(s.of), func(a, b string) int { return cmp.Or(cmp.Compare(s.used[b], s.used[a]), cmp.Compare(a, b)) }) {
		rank := 2
		if s.over(plugin) {
			rank = 0
		} else if plugin == key.Plugin {
			rank = 1
		}
		ranks[rank] = append(ranks[rank], plugin)
	}
	for _, plugins := range ranks {
		for class := range classes {
			for _, plugin := range plugins {
				if !carded && !s.gives(plugin, class, key.Plugin) {
					continue
				}
				if first, there := s.of[plugin].pop(class, key); there {
					return first, true
				}
			}
		}
	}
	return key, false
}

func (s *supplies) over(plugin string) bool { return s.used[plugin] > s.share || s.absent(plugin) }

// gives says that a plugin gives a class of what it has for an address of another one, or of its own, that has no card. For one with a card each gives all.
func (s *supplies) gives(plugin string, class int, to string) bool {
	under := s.used[to] < s.share
	switch {
	case s.absent(plugin):
		return true
	case plugin == to:
		return class == goneClass || class == goneAlikeClass
	case class == goneClass:
		return under || s.over(plugin)
	default:
		return under && s.over(plugin)
	}
}

// pop takes the first address of a class out, but for one.
func (s *supply) pop(class int, but AddressKey) (AddressKey, bool) {
	for len(s[class]) != 0 {
		first := s[class][0]
		s[class] = s[class][1:]
		if first != but {
			return first, true
		}
	}
	return but, false
}

// shorten drops the oldest sighting of an address but the present one, those in which an environment was said, and those of which a newer build says
// more. The change that is made now may say one.
func (e *notes) shorten(key AddressKey, a Address) Address {
	said := append(slices.Clip(e.needs()[key]), e.pending)
	i := slices.IndexFunc(a.Seen, func(s Sighting) bool {
		return s.Last != 0 && len(s.Unknown) == 0 && !slices.ContainsFunc(said, s.presentAt)
	})
	if i < 0 {
		return a
	}
	gone := a.Seen[i : i+1]
	a.Seen = slices.Concat(a.Seen[:i], a.Seen[i+1:])
	a.missing(e.revision)
	e.lose(gone)
	e.cut = append(e.cut, limited{key.Plugin, overStored})
	return a
}

// name keeps the names that a listing gave a connection, and says whether one was new. The first ones stay.
func (a Address) name(listed *Listed) (Address, bool) {
	changed := false
	for _, name := range append(slices.Clone(listed.Former), listed.Name) {
		if len(a.Given) >= keptNames {
			break
		}
		if name == "" || len(name) > maxGivenBytes || !utf8.ValidString(name) || slices.Contains(a.Given, name) {
			continue
		}
		a.Given, changed = append(slices.Clone(a.Given), name), true
	}
	return a, changed
}

// listing is a listing of a plugin over the one before it.
type listing struct {
	plugin string
	// all are the connections of the listing, and before those of the one before it: nothing for the first one.
	all, before map[string]*Listed
	// again says that there are some of the one before that were not taken.
	again bool
}

// listed takes a listing of a plugin. Only what differs from the one before is looked at, and what was not taken then.
func (e *notes) listed(l listing) {
	for _, id := range slices.Sorted(maps.Keys(l.all)) {
		now, before := l.all[id], l.before[id]
		same := before != nil && now.same(before)
		if same && !l.again {
			continue
		}
		key := AddressKey{Plugin: l.plugin, Connection: id}
		was, known := e.next.Addresses[key]
		if same && known {
			continue
		}
		if is, differs := was.listing(now, before != nil && now.Secrets != before.Secrets, e.noting); differs {
			e.retried = same
			e.put(key, is, false)
		}
	}
	e.retried = false
}

// listing is an address after a listing said something of it, and whether it is another one. rerouted says that the secrets of a profile of a person are
// others than before: what was read with the ones before is not known of these.
func (a Address) listing(now *Listed, rerouted bool, n noting) (Address, bool) {
	is, differs := a.name(now)
	said := sightingOf(now)
	another := true
	if i := a.present(); i >= 0 {
		was := a.Seen[i]
		if said, another = was.listing(said); !another && was.Hidden && rerouted && len(was.Exclusive) != 0 {
			said.Exclusive, another = nil, true
		}
	}
	if another {
		return is.see(said, n, now.Version), true
	}
	return is, differs
}

// signedIn takes the ids that a sign-in of a connection read.
func (e *notes) signedIn(key AddressKey, ids []KeyDigest, version string) {
	is := e.base.Addresses[key]
	var was Sighting
	if i := is.present(); i >= 0 {
		was = is.Seen[i]
	} else {
		was.Form = systemdigest.Form
	}
	if said, differs := was.signIn(ids); differs {
		e.put(key, is.see(said, e.noting, version), false)
	}
}
