package problems

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
)

// LinkKind is what a link says of two problems.
type LinkKind string

const (
	// LinkCauses says that From, or Thing, is the cause of To.
	LinkCauses LinkKind = "causes"
	// LinkPartOf says that To is of a thing that From owns. Where a problem has both, its cause comes before its owner.
	LinkPartOf LinkKind = "part-of"
)

// Ref names one record of the list.
type Ref struct {
	Source Source
	Key    string
}

// Thing is a cause that is no record: what several problems name as not there, or a sign-in that they share.
type Thing struct {
	// Key tells it apart from every other thing of its plugin and connection.
	Key, TypeName, Name string
	// State is a word of the host, which the window words.
	State              string
	Plugin, Connection string
	// Type is the id of the type of what is named, empty where none is known and for what is no object.
	Type string
}

// Link says that the record To is under the record From, or under Thing where that is set.
type Link struct {
	To, From Ref
	Thing    *Thing
	Kind     LinkKind
	// Weak is of a link that is probable and not sure: it is named and never folds.
	Weak bool
	// Reason is the sentence that says why the link holds, as whoever declared it worded it. It is plain text of a
	// pack: it is drawn as text and never read as markup.
	Reason string
}

// The bounds of what one source links.
const (
	maxLinks = 10_000
	// maxCausesOfOne is how many causes of one problem are held.
	maxCausesOfOne = 16
	maxUnread      = 16
	// UnreadOverLimit is the reason of the problems of a source that linked more than the list holds.
	UnreadOverLimit = "over the limit"
)

// cause is one end that problems are under: a record, or a thing.
type cause struct {
	record identity
	// thing is nil for a record.
	thing *Thing
}

func (c *cause) isThing() bool { return c.thing != nil }

// compareCauses orders records before things, each by what tells them apart.
func compareCauses(a, b *cause) int {
	switch {
	case a.isThing() != b.isThing():
		if a.isThing() {
			return 1
		}
		return -1
	case !a.isThing():
		return compareIdentities(a.record, b.record)
	default:
		return cmp.Or(cmp.Compare(a.thing.Key, b.thing.Key), cmp.Compare(a.thing.Plugin, b.thing.Plugin),
			cmp.Compare(a.thing.Connection, b.thing.Connection))
	}
}

func compareIdentities(a, b identity) int {
	return cmp.Or(compareSources(a.source, b.source), cmp.Compare(a.key, b.key))
}

// heldLink is one link as it is held. from is shared by the links of one set that have one cause.
type heldLink struct {
	to     identity
	from   *cause
	reason string
	// since is the revision that the link was first of: a list that was asked for as of an earlier one does not move
	// what it showed by then.
	since      uint64
	part, weak bool
	// kept is of a link that its source says no longer and that is held while one of its ends cools down.
	kept bool
	// shared is of a link to a thing that two rows or more named, as when they were last all said: the thing keeps its
	// head while what is left of them cools down.
	shared bool
}

func compareLinks(a, b heldLink) int {
	return cmp.Or(compareIdentities(a.to, b.to), compareCauses(a.from, b.from))
}

func sameLinks(a, b heldLink) bool {
	return a.to == b.to && sameCauses(a.from, b.from) && a.reason == b.reason && a.since == b.since && a.part == b.part &&
		a.weak == b.weak && a.kept == b.kept && a.shared == b.shared
}

// sameCauses says that two ends are one, worded alike.
func sameCauses(a, b *cause) bool {
	return a.record == b.record && a.isThing() == b.isThing() && (!a.isThing() || *a.thing == *b.thing)
}

// linkSet is what one source linked. Nothing of it is changed once it is held: a snapshot shares it.
type linkSet struct {
	source Source
	// links are in the order of compareLinks.
	links  []heldLink
	unread map[string]int
}

// Link replaces what source linked. unread counts, by the reason, the problems whose causes source could not read:
// nothing is said of those, which is not that they have none. A link whose ends are not in the list is held and shows
// nothing until they are. One past what can be told apart is left out. Of the causes of one problem the surest are
// held, sixteen at most, and a source that links more than the list holds of one has none of them held: its problems
// are counted as unread.
func (r *Registry) Link(source Source, links []Link, unread map[string]int) {
	if !source.fits() {
		return
	}
	given, counted := boundedLinks(links, unread)
	// Nothing of a link is kept over a restart. A link can end what a snooze hides: a write that fails leaves it ended
	// here.
	_ = r.mutate(func(time.Time) bool { return r.relink(source, given, counted) })
}

// boundedLinks are the links of a publication within their bounds, in the order of compareLinks and with no pair
// twice. More than the list holds are none of them: what is shown never depends on where they were cut.
func boundedLinks(links []Link, unread map[string]int) ([]heldLink, map[string]int) {
	if len(links) > maxLinks {
		return nil, boundedUnread(unread, problemsOf(links))
	}
	causes := map[causeKey]*cause{}
	// The links of one publication hold each id and each sentence once: what says them holds one of each for every link.
	words := interned{}
	out := make([]heldLink, 0, len(links))
	for i := range links {
		link := &links[i]
		from, ok := causeEnd(link)
		if !ok || link.Kind != LinkCauses && link.Kind != LinkPartOf || !named(link.To) {
			continue
		}
		shared := causes[from]
		if shared == nil {
			shared = &cause{record: words.identity(from.record.source, from.record.key), thing: nil}
			if thing := from.thing; thing.Key != "" {
				shared.thing = &thing
			}
			causes[from] = shared
		}
		out = append(out, heldLink{
			to: words.identity(link.To.Source, link.To.Key), from: shared, reason: words.of(clip(oneLine(link.Reason), maxTitleBytes)),
			since: 0, part: link.Kind == LinkPartOf, weak: link.Weak, kept: false, shared: false,
		})
	}
	// Of the links of one pair the surest stands: strong before weak, a cause before an owner, then the first given.
	slices.SortStableFunc(out, func(a, b heldLink) int {
		return cmp.Or(compareLinks(a, b), compareBool(a.weak, b.weak), compareBool(a.part, b.part))
	})
	return fewCauses(slices.CompactFunc(out, func(a, b heldLink) bool { return compareLinks(a, b) == 0 })), boundedUnread(unread, 0)
}

// interned are the strings that are held, each once.
type interned map[string]string

func (words interned) of(text string) string {
	if held, ok := words[text]; ok {
		return held
	}
	words[text] = text
	return text
}

func (words interned) identity(source Source, key string) identity {
	source.Name, source.Plugin = words.of(source.Name), words.of(source.Plugin)
	source.Connection, source.Window = words.of(source.Connection), words.of(source.Window)
	return identity{source, words.of(key)}
}

// causeKey tells one cause from another: the record, or the thing.
type causeKey struct {
	record identity
	thing  Thing
}

// causeEnd is the end of a link that the other is under, within its bounds, or false for one that cannot be told apart.
func causeEnd(link *Link) (causeKey, bool) {
	var out causeKey
	if link.Thing == nil {
		out.record = identity{link.From.Source, link.From.Key}
		return out, named(link.From) && link.From != link.To
	}
	thing := *link.Thing
	of := Source{Name: "", Plugin: thing.Plugin, Connection: thing.Connection, Window: ""}
	if thing.Key == "" || len(thing.Key) > maxKeyBytes || !of.fits() {
		return out, false
	}
	thing.TypeName, thing.Name = clip(oneLine(thing.TypeName), maxNameBytes), clip(oneLine(thing.Name), maxNameBytes)
	thing.State = clip(oneLine(thing.State), maxWordBytes)
	// An id is never cut: a type that is longer than it can be is not known.
	if len(thing.Type) > maxLabelValueBytes {
		thing.Type = ""
	}
	out.thing = thing
	return out, true
}

// oneLine is a text of a plugin or a pack as a row draws it: without what breaks a line, reorders it or hides.
func oneLine(text string) string {
	hidden := func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) }
	if !strings.ContainsFunc(text, hidden) {
		return text
	}
	return strings.Map(func(r rune) rune {
		if hidden(r) {
			return -1
		}
		return r
	}, text)
}

// problemsOf counts the problems that links are of.
func problemsOf(links []Link) int {
	of := make(map[Ref]struct{}, len(links))
	for i := range links {
		of[links[i].To] = struct{}{}
	}
	return len(of)
}

// fewCauses keeps the surest causes of each problem, of links that are in the order of their problems and causes: a
// sure one before a probable one, and a cause before an owner.
func fewCauses(links []heldLink) []heldLink {
	out := links[:0]
	for start := 0; start < len(links); {
		end := start + 1
		for end < len(links) && links[end].to == links[start].to {
			end++
		}
		of := links[start:end]
		if len(of) > maxCausesOfOne {
			slices.SortStableFunc(of, func(a, b heldLink) int { return cmp.Or(compareBool(a.weak, b.weak), compareBool(a.part, b.part)) })
			of = of[:maxCausesOfOne]
			slices.SortFunc(of, compareLinks)
		}
		out = append(out, of...)
		start = end
	}
	return out
}

// boundedUnread are the counts of what was not read within their bounds, with those of links that were too many.
func boundedUnread(unread map[string]int, over int) map[string]int {
	var out map[string]int
	count := func(reason string, problems int) {
		reason = clip(oneLine(reason), maxNameBytes)
		if problems <= 0 || out[reason] == 0 && len(out) == maxUnread {
			return
		}
		if out == nil {
			out = map[string]int{}
		}
		out[reason] += problems
	}
	count(UnreadOverLimit, over)
	for _, reason := range slices.Sorted(maps.Keys(unread)) {
		count(reason, unread[reason])
	}
	return out
}

// compareBool orders false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	default:
		return 1
	}
}

func named(ref Ref) bool { return ref.Key != "" && len(ref.Key) <= maxKeyBytes && ref.Source.fits() }

// relink takes what source links now. A link that was held keeps its revision. One whose ends one is cooling down
// stays though the source says it no longer: it links what is open, and the group of a cause that went holds for as
// long as the cause is shown. It says whether a link ended what a snooze hides. mu is held.
func (r *Registry) relink(source Source, given []heldLink, unread map[string]int) bool {
	before := r.links[source]
	var was []heldLink
	var counted map[string]int
	if before != nil {
		was, counted = before.links, before.unread
	}
	at := r.revision + 1
	merged := make([]heldLink, 0, len(given))
	i, j := 0, 0
	for i < len(was) || j < len(given) {
		order := 1
		switch {
		case j == len(given):
			order = -1
		case i < len(was):
			order = compareLinks(was[i], given[j])
		}
		switch {
		case order < 0:
			if old := was[i]; r.cools(old.to) || !old.from.isThing() && r.cools(old.from.record) {
				old.kept = true
				merged = append(merged, old)
			}
			i++
		case order > 0:
			link := given[j]
			link.since = at
			merged = append(merged, link)
			j++
		default:
			link := given[j]
			link.since = at
			if was[i].weak == link.weak && was[i].part == link.part {
				link.since = was[i].since
			}
			merged = append(merged, link)
			i, j = i+1, j+1
		}
	}
	r.share(was, merged)
	if slices.EqualFunc(was, merged, sameLinks) && maps.Equal(counted, unread) {
		return false
	}
	r.hold(source, merged, unread)
	r.relinked()
	return r.causedAnew(merged, at)
}

// naming is what names one thing: whether two rows of the list do, whether one of them cools down, and whether two did
// when they were last all said.
type naming struct {
	first                         identity
	group                         string
	named, several, cools, shared bool
}

// share marks the links to each thing that two rows or more of the list name. While one of what names a thing cools
// down, what was so of it stays so. mu is held.
func (r *Registry) share(was, merged []heldLink) {
	things := r.namings(merged)
	if len(things) == 0 {
		return
	}
	for i := range was {
		// Only what was held for a record that cooled down carries the mark over: what is still said is counted anew.
		if link := &was[i]; link.shared && link.kept {
			if of := things[link.from.thing.Key]; of != nil {
				of.shared = true
			}
		}
	}
	for i := range merged {
		if link := &merged[i]; link.from.isThing() {
			of := things[link.from.thing.Key]
			link.shared = of.several || of.cools && of.shared
		}
	}
}

// namings are what names each thing of the links, by its key. mu is held.
func (r *Registry) namings(links []heldLink) map[string]*naming {
	var things map[string]*naming
	for i := range links {
		link := &links[i]
		if !link.from.isThing() {
			continue
		}
		if things == nil {
			things = map[string]*naming{}
		}
		of := things[link.from.thing.Key]
		if of == nil {
			of = &naming{} //nolint:exhaustruct // Nothing names it yet.
			things[link.from.thing.Key] = of
		}
		// What somebody put away is no row under the thing.
		if it := r.sources[link.to.source][link.to.key]; it != nil && (it.shown == nil || !putAway(it.shown)) {
			of.take(link.to, it)
		}
	}
	return things
}

// take notes one record of the list that names a thing. The records of one owner are one row.
func (n *naming) take(id identity, it *item) {
	n.cools = n.cools || !it.coolUntil.IsZero()
	switch group := it.said.Group; {
	case !n.named:
		n.first, n.group, n.named = id, group, true
	case id != n.first && (group == "" || group != n.group):
		n.several = true
	}
}

// hold takes the links of a source for what it linked. mu is held.
func (r *Registry) hold(source Source, links []heldLink, unread map[string]int) {
	if len(links) == 0 && len(unread) == 0 {
		delete(r.links, source)
		return
	}
	r.links[source] = &linkSet{source: source, links: links, unread: unread}
}

// unkeep notes a record that the links held for it while it cooled down go with: it has left the list, or is said
// again. They are dropped together before the list is shown, so that the many that leave at once are one pass over the
// links. mu is held.
func (r *Registry) unkeep(id identity) {
	if r.orphaned[id] {
		r.unkept[id] = true
	}
}

// dropUnkept drops the links that their sources no longer say and that were held for a record that was noted. mu is
// held.
func (r *Registry) dropUnkept() {
	if len(r.unkept) == 0 {
		return
	}
	over := func(link heldLink) bool {
		return link.kept && (r.unkept[link.to] || !link.from.isThing() && r.unkept[link.from.record])
	}
	for source, set := range r.links {
		if slices.ContainsFunc(set.links, over) {
			// What was held is shared with a snapshot and never changed.
			r.hold(source, slices.DeleteFunc(slices.Clone(set.links), over), set.unread)
		}
	}
	clear(r.unkept)
	r.relinked()
}

// cools says that a record is in the list and no longer said. mu is held.
func (r *Registry) cools(id identity) bool {
	it := r.sources[id.source][id.key]
	return it != nil && !it.coolUntil.IsZero()
}

// relinked puts together what a snapshot reads of the links, after a change of them. mu is held.
func (r *Registry) relinked() {
	r.linked = slices.SortedFunc(maps.Values(r.links), func(a, b *linkSet) int { return compareSources(a.source, b.source) })
	clear(r.heading)
	clear(r.orphaned)
	for _, set := range r.linked {
		for i := range set.links {
			link := &set.links[i]
			if from := link.from; !from.isThing() && !link.weak {
				r.heading[from.record] = append(r.heading[from.record], link)
			}
			if link.kept {
				r.orphaned[link.to] = true
				if !link.from.isThing() {
					r.orphaned[link.from.record] = true
				}
			}
		}
	}
	r.changed = true
}

// leave takes out the records that were said to be gone and that problems were under. One stays while a problem that is
// not gone with it is under it, or under others that stay for one: a circle of causes that are all gone holds nothing.
// held are the records of their source. mu is held.
func (r *Registry) leave(heads []identity, held map[string]*item, now time.Time) {
	stays := r.staying(heads)
	// All are decided before any is removed, which drops links.
	for _, id := range heads {
		if stays[id] {
			r.depart(id, held[id.key], now)
		}
	}
	for _, id := range heads {
		if !stays[id] {
			r.remove(id)
			delete(r.history, id)
		}
	}
}

// depart keeps a record that was said to be gone, and that problems are under, for as long as one that is no longer
// said: it heads them meanwhile. It is not listed as resolved. mu is held.
func (r *Registry) depart(id identity, it *item, now time.Time) {
	it.deleted, it.stood = true, nil
	it.coolUntil, it.clearedAt = now.Add(cooldown), now
	r.cooling[id] = it.coolUntil
	r.moved[id] = true
	delete(r.history, id)
}

// staying are the ones of heads that stay: those with a problem under them that is not gone, and those over one of
// these. Each link is looked at once, however long a chain of them is. mu is held.
func (r *Registry) staying(heads []identity) map[identity]bool {
	going := make(map[identity]bool, len(heads))
	for _, id := range heads {
		going[id] = true
	}
	stays := make(map[identity]bool, len(heads))
	var found []identity
	// over are, by a head, those that have it under them.
	over := map[identity][]identity{}
	for _, id := range heads {
		for _, link := range r.heading[id] {
			switch {
			// A link that was only kept for a record that is back, or left, is none.
			case link.kept && r.unkept[link.to]:
			case going[link.to]:
				over[link.to] = append(over[link.to], id)
			case !stays[id] && r.sources[link.to.source][link.to.key] != nil:
				stays[id], found = true, append(found, id)
			}
		}
	}
	for i := 0; i < len(found); i++ {
		for _, id := range over[found[i]] {
			if !stays[id] {
				stays[id], found = true, append(found, id)
			}
		}
	}
	return stays
}

// hurry has the problems under a cause that leaves now, and that are cooling down too, leave with it, and those under
// them with them. mu is held.
func (r *Registry) hurry(id identity, now time.Time) {
	for _, link := range r.heading[id] {
		if it := r.sources[link.to.source][link.to.key]; it != nil && it.coolUntil.After(now) {
			it.coolUntil = now
			r.cooling[link.to] = now
			r.hurry(link.to, now)
		}
	}
}

// unlink drops what was linked by the sources of a connection that was removed, or with no connection of a plugin. mu
// is held.
func (r *Registry) unlink(of removal) {
	dropped := false
	for source := range r.links {
		if source.Plugin == of.plugin && (of.connection == "" || source.Connection == of.connection) {
			delete(r.links, source)
			dropped = true
		}
	}
	if dropped {
		r.relinked()
	}
}

// Unread counts, by the reason, the problems whose causes could not be read, of the sources that access says.
func (s Snapshot) Unread(access func(Source) bool) map[string]int {
	out := map[string]int{}
	for _, set := range s.links {
		if len(set.unread) > 0 && access(set.source) {
			for reason, problems := range set.unread {
				out[reason] += problems
			}
		}
	}
	return out
}
