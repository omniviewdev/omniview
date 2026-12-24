package graphhistorytest

import (
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The kinds of key, the types, the names and the values that the sentences about keys and links give resources. A holder carries a key and a referrer
// refers to one, and the values are what a reference and a holder meet on.
const (
	kindID        = "kit.id"
	kindOther     = "kit.other"
	typeHolders   = "holders"
	typeReferrers = "referrers"
	nameH0        = "h-0"
	nameR0        = "r-0"
	nameR1        = "r-1"
	nameR2        = "r-2"
	nameS0        = "s-0"
	valueV1       = "v1"
	valueV2       = "v2"
	valueV3       = "v3"
	valueV7       = "v7"
	valueV9       = "v9"
	// relDepends is a relationship that a rule of the sentences names besides the one the references of the kit use.
	relDepends = "depends"
	// labelTier is a label that the sentences about finds give resources besides their revision, and tierWeb a value of it.
	labelTier = "tier"
	tierWeb   = "web"
)

// The entries of changes, diffs and feeds that more than one sentence expects, as nodeEntries, linkEntries and keyEntries write them.
const (
	entryAddedW2        = "added w-2"
	entryRemovedW1      = "removed w-1"
	entryW0HoldsKey     = "added w-0 holds kit.id=v1"
	entryG0UsesKey      = "added g-0 uses kit.id=v1"
	entryOwnsRemoved    = "removed w-0 -owns-> w-1"
	entryLinkAdded      = "added r-0 -uses-> h-0 via kit.id=v1"
	entryReferenceEnded = "removed r-0 uses kit.id=v1"
	entryLinkRemoved    = "removed r-0 -uses-> h-0 via kit.id=v1"
	entryModifiedW0     = "modified w-0"
	entryW0HoldsOther   = "added w-0 holds kit.other=v2"
	entryW0LosesOther   = "removed w-0 holds kit.other=v2"
	// runThree is the identifier of the third of the runs that the sentences about runs by populations record.
	runThree = "r-3"
)

// held is a key that a resource holds, and referring a key that it refers to under the relationship the references of the kit use.
func held(kind, value string) graphhistory.Key {
	return graphhistory.Key{Kind: kind, Value: value, Relationship: ""}
}

func referring(kind, value string) graphhistory.Key {
	return graphhistory.Key{Kind: kind, Value: value, Relationship: relUses}
}

// keyed is a resource at a revision that carries a complete set of keys: a new version only when it is not the revision the resource has, and
// a change of keys alone is no version.
func keyed(scope, name, revision string, keys ...graphhistory.Key) graphhistory.Upsert {
	resource := upsert(scope, name, revision)
	resource.Keys = keys
	return resource
}

// ruleFor is the rule that joins the references of a kind to the holders of their values, under the relationship the references of the kit use, and says
// which way the links it makes read.
func ruleFor(kind string, sense graphhistory.Sense, strength graphhistory.KeyStrength) graphhistory.KeyLinkRule {
	return graphhistory.KeyLinkRule{
		Name: "kit-" + kind, Join: graphhistory.JoinReference, Kind: kind, With: "", Agree: nil, Relationship: relUses, Sense: sense, Strength: strength,
	}
}

// rules gives the history the rules that join keys.
func (k *kit) rules(rules ...graphhistory.KeyLinkRule) {
	k.t.Helper()
	k.must("SetKeyLinkRules", k.b.SetKeyLinkRules(k.ctx, rules))
}

// mark settles what was given and returns an instant after it and before whatever is given next.
func (k *kit) mark() graphhistory.Instant {
	k.t.Helper()
	k.settle()
	return k.b.Clock()
}

// environment ensures another environment, which the fingerprint it is given tells from the others.
func (k *kit) environment(name string) graphhistory.Environment {
	k.t.Helper()
	handle, err := k.b.EnsureEnvironment(k.ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: kitUIDScheme, Value: name, Strong: true, Exclusive: false}}, DisplayName: name,
	})
	k.must("EnsureEnvironment", err)
	return handle
}

// viaLinks are the links that keys made, among the links of a read.
func viaLinks(links []graphhistory.Link) []graphhistory.Link {
	return slices.DeleteFunc(slices.Clone(links), func(link graphhistory.Link) bool { return link.Via == nil })
}

// walk reads the neighbourhood of a resource, as of now, that crosses the links that keys make.
func (k *kit) walk(allow []graphhistory.Population, root graphhistory.Ref, up, down int) graphhistory.NeighbourhoodResult {
	k.t.Helper()
	return k.neighbourhoodOf(allow, root, "", up, down, true)
}

// nodeEntries, linkEntries and keyEntries list what a result of changes or of a diff holds, one text for each entry, in order, so that a result can be
// compared with what it must hold whichever order the entries of one instant come in.
func nodeEntries(changes []graphhistory.NodeChange) []string {
	entries := make([]string, len(changes))
	for i, change := range changes {
		entries[i] = string(change.Kind) + " " + change.Ref.Name
	}
	slices.Sort(entries)
	return entries
}

func linkEntries(changes []graphhistory.LinkChange) []string {
	entries := make([]string, len(changes))
	for i, change := range changes {
		link := change.Link
		entries[i] = string(change.Kind) + " " + link.Source.Name + " -" + link.Relationship + "-> " + link.Target.Name
		if link.Sense != graphhistory.SenseForward {
			entries[i] += " (" + string(link.Sense) + ")"
		}
		if link.Via != nil {
			entries[i] += " via " + link.Via.Kind + "=" + link.Via.Value
		}
	}
	slices.Sort(entries)
	return entries
}

func keyText(key graphhistory.Key) string {
	if key.Refers() {
		return key.Relationship + " " + key.Kind + "=" + key.Value
	}
	return "holds " + key.Kind + "=" + key.Value
}

func keyEntries(changes []graphhistory.KeyChange) []string {
	entries := make([]string, len(changes))
	for i, change := range changes {
		entries[i] = string(change.Kind) + " " + change.Ref.Name + " " + keyText(change.Key)
	}
	slices.Sort(entries)
	return entries
}

// holdersOf returns the names of the resources that carry a key, found in every environment, type and scope that the list holds.
func (k *kit) holdersOf(allow []graphhistory.Population, key graphhistory.Key) []string {
	k.t.Helper()
	found := k.findAll(graphhistory.FindQuery{
		Environment: "", Type: "", Scope: "", Prefix: "", Name: "", Labels: nil, Key: key, At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false,
	})
	names := make([]string, len(found))
	for i, match := range found {
		names[i] = match.Ref.Name
	}
	slices.Sort(names)
	return names
}

func sentenceKeysAreTheCompleteSet(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	r0 := ref(referrers, nameR0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1))})
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1), held(kindID, valueV2))})
	k.settle()
	wantList(t, "the holders of the first key", k.holdersOf(allow, held(kindID, valueV1)), []string{nameH0})
	wantList(t, "the holders of the second key", k.holdersOf(allow, held(kindID, valueV2)), []string{nameH0})
	wantList(t, "what refers to the first key", k.holdersOf(allow, referring(kindID, valueV1)), []string{nameR0})
	if links := viaLinks(k.walk(allow, r0, 1, 1).Links); len(links) != 1 {
		t.Errorf("a reference to a value that a resource holds is %d links: %v", len(links), links)
	}

	// A set that leaves a key out ends it, and the link made of another key stays.
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.settle()
	wantList(t, "the holders of a key that a later set left out", k.holdersOf(allow, held(kindID, valueV2)), []string{})
	wantList(t, "the holders of a key that the later set kept", k.holdersOf(allow, held(kindID, valueV1)), []string{nameH0})

	// A set that repeats the keys of the set before it ends none and begins none, and does not make the link twice.
	repeated := k.mark()
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.settle()
	if again := k.keyChanges(allow, nil, repeated, "", 0, ""); len(again.Keys) != 0 {
		t.Errorf("a set that repeats the keys of the one before it told a change of keys: %v", keyEntries(again.Keys))
	}
	if links := viaLinks(k.walk(allow, r0, 1, 1).Links); len(links) != 1 {
		t.Errorf("a set that repeats its keys made %d links, and not one: %v", len(links), links)
	}

	// A set with no key ends them all, and the keys that come back begin anew. None of it opened a version.
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1")})
	k.settle()
	wantList(t, "the holders of a key after a set with no key", k.holdersOf(allow, held(kindID, valueV1)), []string{})
	if links := viaLinks(k.walk(allow, r0, 1, 1).Links); len(links) != 0 {
		t.Errorf("a link outlived the key it was made of: %v", links)
	}
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.settle()
	wantList(t, "the holders of a key that came back", k.holdersOf(allow, held(kindID, valueV1)), []string{nameH0})
	if versions := k.history(allow, holders, nameH0).Versions; len(versions) != 1 {
		t.Errorf("a change of keys alone opened %d versions, and no version is opened by keys", len(versions))
	}
}

func sentenceKeysEndWithTheirResource(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	r0 := ref(referrers, nameR0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1))})
	k.give(holders, []graphhistory.Upsert{incarnate(keyed("", nameH0, "1", held(kindID, valueV1)), "i1")})
	first := k.mark()

	// A resource that is recreated is another object: the keys it gave end with the one it replaces, and the keys it gives begin anew, so that the
	// links they make end and begin with them.
	k.give(holders, []graphhistory.Upsert{incarnate(keyed("", nameH0, "1", held(kindID, valueV1)), "i2")})
	second := k.mark()
	recreated := k.keyChanges(allow, nil, first, "", 0, "")
	wantList(t, "the keys that a recreation told", keyEntries(recreated.Keys), []string{"added h-0 holds kit.id=v1", "removed h-0 holds kit.id=v1"})
	links := k.changesAround(allow, r0, first, "", true).Links
	wantList(t, "the links that a recreation told", linkEntries(links), []string{
		entryLinkAdded, entryLinkRemoved,
	})

	// A resource that is removed is gone with its keys: it is found by none of them and linked by none, as of any instant after it.
	k.give(holders, nil, remove("", nameH0))
	k.settle()
	wantList(t, "the holders of a key of a resource that was removed", k.holdersOf(allow, held(kindID, valueV1)), []string{})
	if now := viaLinks(k.walk(allow, r0, 1, 1).Links); len(now) != 0 {
		t.Errorf("a resource that was removed is still linked by the keys it held: %v", now)
	}
	if before := viaLinks(k.neighbourhoodOf(allow, r0, second, 1, 1, true).Links); len(before) != 1 {
		t.Errorf("the link that a resource had before it was removed is not read as of an instant before: %v", before)
	}
	removed := k.keyChanges(allow, nil, second, "", 0, "")
	wantList(t, "the keys that a removal told", keyEntries(removed.Keys), []string{"removed h-0 holds kit.id=v1"})
}

// changesAround reads the changes around a resource, a level up and a level down, that the window holds, with the links that keys make when asked.
func (k *kit) changesAround(allow []graphhistory.Population, root graphhistory.Ref, from, to graphhistory.Instant, links bool) graphhistory.ChangesResult {
	k.t.Helper()
	result, err := k.b.Changes(k.ctx, graphhistory.ChangesQuery{
		Root: root, Up: 1, Down: 1, Relationships: nil, Links: links, From: from, To: to, Limit: graphhistory.MaxChangeEntries, Cursor: "", Allow: allow,
	})
	k.must("Changes", err)
	return result
}

// intervalWorld is a holder and a referrer that carry a key together and apart, in turn, so that the link that the key makes begins and ends twice. Each
// of the five changes of keys is given and settled in turn: marks[i] is an instant after the i-th and before the next, marks[0] is after the resources
// were recorded with no key, and linked[i] says whether the two are linked at marks[i].
type intervalWorld struct {
	k                *kit
	allow            []graphhistory.Population
	holder, referrer graphhistory.Ref
	marks            []graphhistory.Instant
	linked           []bool
}

// intervalWorld records the world. When declared is set the referrer also declares a relationship to the holder from the start, so that the holder is
// among the resources around the referrer whether or not links that keys make are crossed.
func (k *kit) intervalWorld(declared bool) *intervalWorld {
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1")})
	referrer := keyed("", nameR0, "1")
	if declared {
		referrer = withEdge(referrer, ref(holders, nameH0))
	}
	k.give(referrers, []graphhistory.Upsert{referrer})
	world := &intervalWorld{
		k: k, allow: []graphhistory.Population{holders, referrers}, holder: ref(holders, nameH0), referrer: ref(referrers, nameR0),
		marks: []graphhistory.Instant{k.mark()}, linked: []bool{false},
	}
	for _, step := range []struct {
		population graphhistory.Population
		resource   graphhistory.Upsert
		linked     bool
	}{
		// The reference begins, and nothing holds the value.
		{referrers, keyed("", nameR0, "1", referring(kindID, valueV1)), false},
		// The value is held: the link begins.
		{holders, keyed("", nameH0, "1", held(kindID, valueV1)), true},
		// The reference ends: the link ends, though the value is still held.
		{referrers, keyed("", nameR0, "1"), false},
		// The reference begins again: the link begins anew.
		{referrers, keyed("", nameR0, "1", referring(kindID, valueV1)), true},
		// The value is not held any more: the link ends.
		{holders, keyed("", nameH0, "1"), false},
	} {
		k.give(step.population, []graphhistory.Upsert{step.resource})
		world.marks = append(world.marks, k.mark())
		world.linked = append(world.linked, step.linked)
	}
	return world
}

func sentenceKeysLastWhileBothAreCarried(t T, harness Harness) {
	w := start(t, harness).intervalWorld(false)
	for i, mark := range w.marks {
		for _, root := range []graphhistory.Ref{w.referrer, w.holder} {
			links := viaLinks(w.k.neighbourhoodOf(w.allow, root, mark, 1, 1, true).Links)
			want := 0
			if w.linked[i] {
				want = 1
			}
			if len(links) != want {
				t.Errorf("at the instant %d, %s is linked by %d keys, and not %d: %v", i, root.Name, len(links), want, links)
				continue
			}
			if want == 1 && (links[0].Source != w.referrer || links[0].Target != w.holder || links[0].Relationship != relUses) {
				t.Errorf("the link that a reference makes does not read from the resource that refers to the one that holds: %+v", links[0])
			}
		}
	}
	// A read that does not ask for the links that keys make does not hold them, though the keys are carried.
	linkedAt := slices.Index(w.linked, true)
	if links := w.k.neighbourhoodOf(w.allow, w.referrer, w.marks[linkedAt], 1, 1, false); len(links.Links) != 0 || len(links.Nodes) != 1 {
		t.Errorf("a neighbourhood that did not ask for the links that keys make holds %d nodes and %d links", len(links.Nodes), len(links.Links))
	}
}

func sentenceKeysChangesTellTheLinks(t T, harness Harness) {
	w := start(t, harness).intervalWorld(true)
	// The window ends when the two are linked, so that the resource that holds the value is among the resources that it reads.
	asked := w.k.changesAround(w.allow, w.referrer, w.marks[0], w.marks[4], true)
	wantList(t, "the links that keys made, told as changes", linkEntries(asked.Links), []string{
		entryLinkAdded, entryLinkAdded, entryLinkRemoved,
	})
	var own []graphhistory.KeyChange
	for _, change := range asked.Keys {
		if change.Ref == w.referrer {
			own = append(own, change)
		}
	}
	wantList(t, "the keys that a resource gained and lost, told as changes", keyEntries(own), []string{
		"added r-0 uses kit.id=v1", "added r-0 uses kit.id=v1", entryReferenceEnded,
	})
	if !slices.IsSortedFunc(asked.Links, func(a, b graphhistory.LinkChange) int { return compareInstants(a.At, b.At) }) {
		t.Errorf("the changes of links are not in order of time")
	}
	unasked := w.k.changesAround(w.allow, w.referrer, w.marks[0], w.marks[4], false)
	if len(unasked.Links) != 0 || slices.ContainsFunc(unasked.Nodes, func(change graphhistory.NodeChange) bool { return change.Ref == w.holder }) {
		t.Errorf("changes that did not ask for the links that keys make hold some: %v %v", linkEntries(unasked.Links), nodeEntries(unasked.Nodes))
	}
	if len(unasked.Keys) == 0 {
		t.Errorf("changes that did not ask for the links that keys make do not hold the keys that the resource gained and lost")
	}
}

// compareInstants orders two instants that are in canonical form.
func compareInstants(a, b graphhistory.Instant) int {
	left, _ := a.Micros()
	right, _ := b.Micros()
	switch {
	case left < right:
		return -1
	case left > right:
		return 1
	}
	return 0
}

func sentenceKeysDiffTellTheNet(t T, harness Harness) {
	w := start(t, harness).intervalWorld(false)
	diff := func(from, to int) graphhistory.DiffResult {
		return w.k.diff(w.allow, w.referrer, w.marks[from], w.marks[to], true)
	}
	began := diff(step1, step2)
	wantList(t, "the links that began between two instants", linkEntries(began.Links), []string{entryLinkAdded})
	wantList(t, "the keys that began between two instants", keyEntries(began.Keys), []string{"added h-0 holds kit.id=v1"})
	ended := diff(step2, step3)
	wantList(t, "the links that ended between two instants", linkEntries(ended.Links), []string{entryLinkRemoved})
	wantList(t, "the keys that ended between two instants", keyEntries(ended.Keys), []string{entryReferenceEnded})
	// The link began and ended between the two instants, and the second is no different from the first for it.
	between := diff(step1, step3)
	wantList(t, "the links of two instants that the link began and ended between", linkEntries(between.Links), []string{})
	wantList(t, "the keys of two instants that the link began and ended between", keyEntries(between.Keys), []string{entryReferenceEnded})
	// A link that goes on at both instants, however it came and went between them, is no difference.
	same := diff(step2, step4)
	wantList(t, "the links of two instants that both have the link", linkEntries(same.Links), []string{})
	// A start that lies before the history says so.
	early := w.k.diff(w.allow, w.referrer, graphhistory.InstantFromMicros(1), w.marks[2], true)
	if !early.Coverage.BeforeHistoryStart {
		t.Errorf("a diff from an instant before the history began does not say so: %+v", early.Coverage)
	}
}

func sentenceRulesJoinByKindAndValue(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1), held(kindOther, valueV2))})
	k.give(referrers, []graphhistory.Upsert{
		keyed("", nameR0, "1", referring(kindID, valueV1)),
		// A reference to a value that nothing holds, and a reference to a value that is held as the key of another kind.
		keyed("", nameR1, "1", referring(kindID, valueV9)),
		keyed("", nameR2, "1", referring(kindOther, valueV1)),
		// A resource that holds the value that it refers to is not linked to itself.
		keyed("", nameS0, "1", held(kindID, valueV7), referring(kindID, valueV7)),
	})
	linksOf := func(name string) []string {
		k.t.Helper()
		var targets []string
		for _, link := range viaLinks(k.walk(allow, ref(referrers, name), 1, 1).Links) {
			targets = append(targets, link.Source.Name+"->"+link.Target.Name+" "+link.Relationship)
		}
		slices.Sort(targets)
		return targets
	}
	k.settle()
	for _, name := range []string{nameR0, nameR1, nameR2, nameS0} {
		wantList(t, "the links of "+name+" when no rule joins keys", linksOf(name), nil)
	}

	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	wantList(t, "the links of a reference to a value that a resource holds", linksOf(nameR0), []string{"r-0->h-0 uses"})
	wantList(t, "the links of a reference to a value that nothing holds", linksOf(nameR1), nil)
	wantList(t, "the links of a reference to a kind that no rule joins", linksOf(nameR2), nil)
	wantList(t, "the links of a resource that refers to the value that it holds", linksOf(nameS0), nil)

	// A rule joins the references that name its relationship, and no others.
	k.rules(
		ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong),
		graphhistory.KeyLinkRule{
			Name: "kit-depends", Join: graphhistory.JoinReference, Kind: kindOther, With: "", Agree: nil, Relationship: relDepends, Sense: graphhistory.SenseForward,
			Strength: graphhistory.KeyStrong,
		},
	)
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR2, "1", referring(kindOther, valueV2))})
	k.settle()
	wantList(t, "the links of a reference whose relationship no rule names", linksOf(nameR2), nil)
	reference := graphhistory.Key{Kind: kindOther, Value: valueV2, Relationship: relDepends}
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR2, "1", reference)})
	k.settle()
	wantList(t, "the links of a reference whose relationship a rule names", linksOf(nameR2), []string{"r-2->h-0 depends"})
}

func sentenceRulesSayWhatMadeTheLink(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	r0 := ref(referrers, nameR0)
	k.rules(
		ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong),
		graphhistory.KeyLinkRule{
			Name: "kit-weak", Join: graphhistory.JoinReference, Kind: kindOther, With: "", Agree: nil, Relationship: relUses, Sense: graphhistory.SenseForward,
			Strength: graphhistory.KeyWeak,
		},
	)
	// The holder also holds a relationship that it declares, which no key made.
	declared := linked("", nameH0, "1", edgeTo(r0, relOwns, graphhistory.SenseForward))
	declared.Keys = []graphhistory.Key{held(kindID, valueV1), held(kindOther, valueV2)}
	k.give(holders, []graphhistory.Upsert{declared})
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1), referring(kindOther, valueV2))})
	k.settle()
	links := k.walk(allow, r0, 1, 1).Links
	byKind := make(map[string]graphhistory.LinkVia)
	for _, link := range links {
		if link.Via != nil {
			byKind[link.Via.Kind] = *link.Via
		}
	}
	want := map[string]graphhistory.LinkVia{
		kindID:    {Kind: kindID, Value: valueV1, Rule: "kit-" + kindID, Strength: graphhistory.KeyStrong, With: nil},
		kindOther: {Kind: kindOther, Value: valueV2, Rule: "kit-weak", Strength: graphhistory.KeyWeak, With: nil},
	}
	if len(byKind) != len(want) {
		t.Fatalf("the links that two rules made carry %d of what made them, and not %d: %v", len(byKind), len(want), links)
	}
	for kind, via := range want {
		if byKind[kind] != via {
			t.Errorf("the link that a rule of the kind %s made says it was made of %+v, and not of %+v", kind, byKind[kind], via)
		}
	}
	// A relationship that was declared is no link that keys made, whatever else joins the two resources.
	if declaredLinks := len(links) - len(viaLinks(links)); declaredLinks != 1 {
		t.Errorf("the relationship that a resource declared is returned as %d links without keys, and not one: %v", declaredLinks, links)
	}
}

func sentenceRulesGiveTheLinkItsSense(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	h0, r0 := ref(holders, nameH0), ref(referrers, nameR0)
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1), held(kindOther, valueV2))})
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1), referring(kindOther, valueV2))})
	reaches := func(root, far graphhistory.Ref, up, down int) bool {
		k.t.Helper()
		return slices.ContainsFunc(k.walk(allow, root, up, down).Nodes, func(node graphhistory.Node) bool { return node.Ref == far })
	}

	// A rule that reads from the reference to the holder: an owner reaches what it refers to going down, and the holder going up.
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong), ruleFor(kindOther, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.settle()
	if !reaches(r0, h0, 0, 1) || reaches(h0, r0, 0, 1) || !reaches(h0, r0, 1, 0) || reaches(r0, h0, 1, 0) {
		t.Errorf("a link that reads from the resource that refers to the one that holds is not crossed down from the first and up from the second")
	}

	// The set that replaces it: the one kind that it names, in the other sense. A kind that it leaves out joins no more.
	k.rules(ruleFor(kindID, graphhistory.SenseInverse, graphhistory.KeyStrong))
	k.settle()
	if !reaches(h0, r0, 0, 1) || reaches(r0, h0, 0, 1) || !reaches(r0, h0, 1, 0) || reaches(h0, r0, 1, 0) {
		t.Errorf("a link that reads the other way is not crossed down from the holder and up from the referrer")
	}
	links := viaLinks(k.walk(allow, r0, 1, 1).Links)
	if len(links) != 1 || links[0].Sense != graphhistory.SenseInverse || links[0].Via == nil || links[0].Via.Kind != kindID {
		t.Errorf("a rule of the other sense made %v, and not the one link of its kind, that says so", links)
	}

	// A rule whose links read both ways is crossed from either end, in either direction.
	k.rules(ruleFor(kindID, graphhistory.SenseSymmetric, graphhistory.KeyStrong))
	k.settle()
	for _, ends := range [...][2]graphhistory.Ref{{r0, h0}, {h0, r0}} {
		if !reaches(ends[0], ends[1], 0, 1) || !reaches(ends[0], ends[1], 1, 0) {
			t.Errorf("a link that reads both ways is not crossed down and up from %s", ends[0].Name)
		}
	}
	if links = viaLinks(k.walk(allow, r0, 1, 1).Links); len(links) != 1 || links[0].Sense != graphhistory.SenseSymmetric {
		t.Errorf("a rule whose links read both ways made %v, and not the one link of its kind, that says so", links)
	}
}

func sentenceRulesAreASet(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	r0 := ref(referrers, nameR0)
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1), held(kindOther, valueV2))})
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1), referring(kindOther, valueV2))})
	kindsOf := func() []string {
		k.t.Helper()
		var kinds []string
		for _, link := range viaLinks(k.walk(allow, r0, 1, 1).Links) {
			kinds = append(kinds, link.Via.Kind)
		}
		slices.Sort(kinds)
		return kinds
	}
	k.settle()
	wantList(t, "the links made when no rule was given", kindsOf(), nil)

	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong), ruleFor(kindOther, graphhistory.SenseForward, graphhistory.KeyStrong))
	wantList(t, "the links that two rules made", kindsOf(), []string{kindID, kindOther})

	// A set replaces the one before it: a rule that it leaves out is no longer in force.
	k.rules(ruleFor(kindOther, graphhistory.SenseForward, graphhistory.KeyStrong))
	wantList(t, "the links after a set that left a rule out", kindsOf(), []string{kindOther})

	// A set that breaks a bound is refused and changes nothing.
	duplicate := ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong)
	twice := []graphhistory.KeyLinkRule{duplicate, duplicate}
	noKind := ruleFor("", graphhistory.SenseForward, graphhistory.KeyStrong)
	noStrength := ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrength("maybe"))
	hidden := ruleFor("@"+kindID, graphhistory.SenseForward, graphhistory.KeyStrong)
	noSense := ruleFor(kindID, graphhistory.Sense("sideways"), graphhistory.KeyStrong)
	noJoin := ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong)
	noJoin.Join = ""
	forwardHolders := holdersRule()
	forwardHolders.Sense = graphhistory.SenseForward
	oneKindPair := pairRule()
	oneKindPair.With = kindID
	noSecondKind := pairRule()
	noSecondKind.With = ""
	for what, set := range map[string][]graphhistory.KeyLinkRule{
		"a rule named twice": twice, "a rule of no kind": {noKind}, "a rule of a strength that is none": {noStrength}, "a rule of a kind that no key has": {hidden},
		"a rule of a sense that is none": {noSense}, "a rule that joins nothing": {noJoin}, "holders that read one way": {forwardHolders},
		"a pair of one kind": {oneKindPair}, "a pair that names no second kind": {noSecondKind},
		"two rules that join the holders of one kind": {holdersRule(), graphhistory.KeyLinkRule{
			Name: "kit-same-again", Join: graphhistory.JoinHolders, Kind: kindID, With: "", Agree: nil, Relationship: relSame, Sense: graphhistory.SenseSymmetric,
			Strength: graphhistory.KeyStrong,
		}},
		"holders of a kind that a pair joins": {holdersRule(), pairRule()},
	} {
		if err := k.b.SetKeyLinkRules(k.ctx, set); !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("a set with %s was answered with %v, and not as one that is not valid", what, err)
		}
	}
	wantList(t, "the links after sets that were refused", kindsOf(), []string{kindOther})

	// An empty set leaves every key unlinked.
	k.rules()
	wantList(t, "the links after an empty set", kindsOf(), nil)
}

func sentenceRulesAreTold(t T, harness Harness) {
	k := start(t, harness)
	other := k.environment("other")
	rule := ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong)
	covers := func(mark int, environment graphhistory.Environment) bool {
		return k.events.namedSince(mark, graphhistory.Population{Environment: environment, Type: typeHolders, Scope: ""})
	}
	mark := k.events.count()
	k.rules(rule)
	k.eventually("the rules to be told for both environments", func() bool { return covers(mark, k.env) && covers(mark, other) })
	k.quiet()
	mark = k.events.count()
	k.rules(rule)
	k.quiet()
	if covers(mark, k.env) || covers(mark, other) {
		t.Errorf("a set of rules that is the one in force was told as a change")
	}
}
