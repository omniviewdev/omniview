package graphhistorytest

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// graph is what a reference holds of the frames it was given: the environments, the periods in which each population was observed, the
// versions of every resource and the relationships between them. Every time in it is a stamp of the clock of the reference.
type graph struct {
	mutation     mutation
	environments map[graphhistory.Environment]*environment
	fingerprints map[fingerprint]graphhistory.Environment
	populations  map[graphhistory.Population]*population
	resources    map[graphhistory.Ref]*resource
	types        map[typeKey]*typeIndex
	out          map[graphhistory.Ref]*edgeSet
	in           map[graphhistory.Ref][]*edge
	// keys are the keys that each resource carried, and keyIndex the same intervals by the value that joins them.
	keys     map[graphhistory.Ref]*keySet
	keyIndex map[keyValue][]*keyInterval
	// owed is how many rows an expiry has deleted that no call of its pass has counted yet.
	owed int
}

func newGraph(m mutation) graph {
	return graph{
		mutation:     m,
		environments: make(map[graphhistory.Environment]*environment), fingerprints: make(map[fingerprint]graphhistory.Environment),
		populations: make(map[graphhistory.Population]*population), resources: make(map[graphhistory.Ref]*resource),
		types: make(map[typeKey]*typeIndex), out: make(map[graphhistory.Ref]*edgeSet), in: make(map[graphhistory.Ref][]*edge),
		keys: make(map[graphhistory.Ref]*keySet), keyIndex: make(map[keyValue][]*keyInterval), owed: 0,
	}
}

// is reports whether the graph is broken in the way a mutation says.
func (g *graph) is(m mutation) bool { return g.mutation == m }

type fingerprint struct{ scheme, value string }

// environment is a target that was ensured. Its history starts at the stamp of the first frame that was committed for it, and later when an
// expiry or a clear moved it. cut is the horizon of the last expiry or the fence of the last clear: the history tells no change at or before it,
// for what it holds of that time is a state that goes on, and no change.
type environment struct {
	start, cut int64
}

// interval is a period of time, from the instant it began to the instant it ended, which is zero while it goes on.
type interval struct{ from, to int64 }

// population is what is known of the observation of one population: the periods in which it was observed, oldest first.
type population struct {
	runs []interval
}

// open begins a period of observation, and says whether the population was not observed before.
func (p *population) open(stamp int64) bool {
	if p.observed() {
		return false
	}
	p.runs = append(p.runs, interval{from: stamp, to: 0})
	return true
}

// close ends the period of observation that goes on, and says whether one did.
func (p *population) close(stamp int64) bool {
	if !p.observed() {
		return false
	}
	p.runs[len(p.runs)-1].to = stamp
	return true
}

// observed reports whether the population is observed now.
func (p *population) observed() bool { return len(p.runs) > 0 && p.runs[len(p.runs)-1].to == 0 }

// resource is a resource of the history with all its versions, oldest first.
type resource struct {
	ref graphhistory.Ref
	// population is the population whose frame wrote the resource last.
	population graphhistory.Population
	versions   []*version
}

// version is one state of a resource: a period in which its content was the same.
type version struct {
	from, to     int64
	incarnation  string
	labels       map[string]string
	withheld     []string
	attributes   json.RawMessage
	reason       graphhistory.EndReason
	revision     string
	eventTime    graphhistory.Instant
	endEventTime graphhistory.Instant
}

// live is the version that is current, and nil when the resource does not exist now.
func (res *resource) live() *version {
	if n := len(res.versions); n > 0 && res.versions[n-1].to == 0 {
		return res.versions[n-1]
	}
	return nil
}

// at is the version that was current at an instant, nil when the resource did not exist then, and the version that is current for the
// instant zero, which is now.
func (res *resource) at(at int64) *version {
	if at == 0 {
		return res.live()
	}
	next, _ := slices.BinarySearchFunc(res.versions, at, func(v *version, instant int64) int {
		if v.from <= instant {
			return -1
		}
		return 1
	})
	if next == 0 {
		return nil
	}
	if v := res.versions[next-1]; v.to == 0 || at < v.to {
		return v
	}
	return nil
}

// last is the newest version that ended at or before an instant, which is the last state a resource had before it was removed.
func (res *resource) last(at int64) *version {
	for i := len(res.versions) - 1; i >= 0; i-- {
		if v := res.versions[i]; v.to != 0 && (at == 0 || v.to <= at) {
			return v
		}
	}
	return nil
}

// edge is a relationship between two resources, held by one of them, over the period in which it was current.
type edge struct {
	holder, target              graphhistory.Ref
	relationship, label, origin string
	sense                       graphhistory.Sense
	// attributes are the facts the edge was sent with, as they were sent, and none for an edge that was sent none.
	attributes json.RawMessage
	// serial distinguishes attributed intervals even after Redact erases their facts.
	serial   uint64
	from, to int64
	// via says what joined the two resources of an edge that keys made, and is nil for one that a resource declared. join says which join of a rule made it, and is
	// empty for one that a resource declared; conflict is whether the two resources of an edge that a rule of holders made disagree on another exclusive key.
	via      *graphhistory.LinkVia
	join     graphhistory.KeyJoin
	conflict bool
}

// edgeKey is what makes two edges of one holder the same edge: where it points, the relationship, the label, the sense the relationship
// reads in and the attributes it was sent with. The origin that declared it is no part of it: an edge that two origins declare is one, and it keeps the origin that opened it.
// Only a graph that is broken to take the origin for a part of the identity of an edge sets it.
type edgeKey struct {
	target                      graphhistory.Ref
	relationship, label, origin string
	sense                       graphhistory.Sense
	attributes                  string
	// Only the live index uses this discriminator. Redacted twins all match the same bare declaration.
	redacted uint64
}

// current reports whether the edge was current at an instant, or is current now for the instant zero.
func (e *edge) current(at int64) bool {
	if at == 0 {
		return e.to == 0
	}
	return e.from <= at && (e.to == 0 || at < e.to)
}

// edgeSet is the edges that one resource holds, all that ever were and those that are current.
type edgeSet struct {
	all  []*edge
	live map[edgeKey]*edge
	last uint64
	// No edge opened after this instant can tie another on every field but To.
	redactedThrough int64
}

// typeKey names the resources of one type of one environment.
type typeKey struct {
	environment graphhistory.Environment
	typ         string
}

// typeIndex lists the resources of a type in scope and name order for finds and bounded counts.
type typeIndex struct {
	resources []*resource
	sorted    bool
}

// inOrder returns the resources in ascending order of scope key and then name, byte for byte.
func (t *typeIndex) inOrder() []*resource {
	if !t.sorted {
		slices.SortFunc(t.resources, func(a, b *resource) int {
			return cmp.Or(strings.Compare(a.ref.Scope, b.ref.Scope), strings.Compare(a.ref.Name, b.ref.Name))
		})
		t.sorted = true
	}
	return t.resources
}

// population returns what is known of a population, and starts to know it.
func (g *graph) population(id graphhistory.Population) *population {
	p := g.populations[id]
	if p == nil {
		p = &population{runs: nil}
		g.populations[id] = p
	}
	return p
}

// sortedEnvironments returns the handles of the environments in order.
func (g *graph) sortedEnvironments() []graphhistory.Environment {
	return slices.Sorted(maps.Keys(g.environments))
}

// resource returns the resource a reference names, and makes it when the history has none yet.
func (g *graph) resource(ref graphhistory.Ref, writer graphhistory.Population) *resource {
	res := g.resources[ref]
	if res == nil {
		res = &resource{ref: ref, population: writer, versions: nil}
		g.resources[ref] = res
		key := typeKey{environment: ref.Environment, typ: ref.Type}
		index := g.types[key]
		if index == nil {
			index = &typeIndex{resources: nil, sorted: true}
			g.types[key] = index
		}
		if n := len(index.resources); n > 0 && compareRefs(index.resources[n-1].ref, ref) > 0 {
			index.sorted = false
		}
		index.resources = append(index.resources, res)
	}
	res.population = writer
	return res
}

// apply commits a frame, and says whether it changed a resource or a relationship and whether it began or ended the observation of its
// population.
func (g *graph) apply(f *frame) (bool, bool) {
	population := g.population(f.population)
	if f.kind == frameReset {
		return false, population.close(f.stamp)
	}
	resources := false
	// Keep each side of a step ordered on write. A bounded walk can then stop without collecting
	// or sorting the rest of a high-degree root. Many holders can name one target in this frame.
	reorder := make(map[graphhistory.Ref]bool)
	for i := range f.upserts {
		resources = g.upsert(f.population, &f.upserts[i], f.stamp, reorder) || resources
	}
	for target := range reorder {
		slices.SortFunc(g.in[target], compareIncoming)
	}
	if len(f.upserts) != 0 {
		g.types[typeKey{environment: f.population.Environment, typ: f.population.Type}].inOrder()
	}
	for i := range f.removes {
		resources = g.remove(f.population, &f.removes[i], f.stamp) || resources
	}
	observation := false
	if f.kind == frameSnapshot && f.complete {
		resources = g.closeAbsent(f) || resources
		observation = population.open(f.stamp)
	}
	return resources, observation
}

// upsert gives a resource the content of an upsert and says whether that changed anything: a version that the live one does not have, or
// a relationship. An upsert that names an incarnation that differs from the one the live version names recreates the resource: the version
// ends as recreated, and so do its relationships, so that those the upsert declares open anew.
func (g *graph) upsert(writer graphhistory.Population, u *graphhistory.Upsert, stamp int64, reorder map[graphhistory.Ref]bool) bool {
	ref := graphhistory.Ref{Environment: writer.Environment, Type: writer.Type, Scope: u.Scope, Name: u.Name}
	res := g.resource(ref, writer)
	changed := false
	live := res.live()
	switch {
	case live == nil:
		res.versions = append(res.versions, opened(u, u.Incarnation, stamp))
		changed = true
	case !g.sameContent(live, u):
		reason, incarnation := graphhistory.EndChanged, u.Incarnation
		recreated := recreates(live, u)
		switch {
		case recreated:
			reason = graphhistory.EndRecreated
		case u.Incarnation == "" && !g.is(mutEmptyIncarnationIsAClaim):
			// An upsert that names no incarnation makes no claim, and the version it opens is of the object that the live one is of.
			incarnation = live.incarnation
		}
		live.to, live.reason = stamp, reason
		res.versions = append(res.versions, opened(u, incarnation, stamp))
		if recreated && !g.is(mutRecreationKeepsEdges) {
			g.closeEdges(res, stamp)
		}
		if recreated && !g.is(mutKeysSurviveRecreation) {
			g.closeKeys(res, stamp)
		}
		changed = true
	case live.incarnation == "":
		// The live version names none, and the upsert says the same of the resource and names one: the version takes it, and is no other.
		live.incarnation = u.Incarnation
	}
	edges := g.edges(res, u, stamp, reorder)
	keys := g.syncKeys(res, u, stamp)
	return edges || keys || changed
}

// opened is the version that an upsert begins at a stamp, of the object that incarnation names.
func opened(u *graphhistory.Upsert, incarnation string, stamp int64) *version {
	return &version{
		from: stamp, to: 0, incarnation: incarnation, labels: u.Labels, withheld: sortedKeys(u.WithheldLabels),
		attributes: u.Attributes, reason: "", revision: u.SourceRevision, eventTime: u.EventTime, endEventTime: "",
	}
}

func sortedKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	return slices.Sorted(slices.Values(keys))
}

// recreates reports whether an upsert is about another object than the live version is of: both name an incarnation, and the two differ.
// An incarnation that is empty makes no claim.
func recreates(live *version, u *graphhistory.Upsert) bool {
	return live.incarnation != "" && u.Incarnation != "" && live.incarnation != u.Incarnation
}

// sameContent reports whether an upsert says what the live version says: its labels, its withheld keys, its attributes and the object it is
// of. An incarnation is compared only when both name one.
func (g *graph) sameContent(v *version, u *graphhistory.Upsert) bool {
	same := !recreates(v, u)
	if g.is(mutEmptyIncarnationIsAClaim) {
		same = v.incarnation == u.Incarnation
	}
	return same && maps.Equal(v.labels, u.Labels) && slices.Equal(v.withheld, sortedKeys(u.WithheldLabels)) && bytes.Equal(v.attributes, u.Attributes)
}

// keyOf is the identity of an edge that an upsert declares.
func (g *graph) keyOf(declared *graphhistory.Edge) edgeKey {
	key := edgeKey{target: declared.Target, relationship: declared.Relationship, label: declared.Label, origin: "", sense: declared.Sense, attributes: string(declared.Attributes), redacted: 0}
	if g.is(mutSenseNotIdentity) {
		key.sense = graphhistory.SenseForward
	}
	if g.is(mutEdgeAttributesNotIdentity) {
		key.attributes = ""
	}
	if g.is(mutEdgeKeyHasOrigin) {
		key.origin = declared.Origin
	}
	return key
}

// edges gives a resource the edges of an upsert for the origins it lists: the live edges of those origins that the upsert does not declare
// are closed, and the edges it declares that are not live are opened, with the origin of the first declaration. An edge that is live stays as
// it is, whichever origin declares it now.
func (g *graph) edges(res *resource, u *graphhistory.Upsert, stamp int64, reorder map[graphhistory.Ref]bool) bool {
	set := g.out[res.ref]
	if set == nil && len(u.Edges) == 0 {
		return false
	}
	if set == nil {
		set = &edgeSet{all: nil, live: make(map[edgeKey]*edge), last: 0, redactedThrough: 0}
		g.out[res.ref] = set
	}
	wanted := make(map[edgeKey]*graphhistory.Edge, len(u.Edges))
	declared := make([]edgeKey, 0, len(u.Edges))
	for i := range u.Edges {
		key := g.keyOf(&u.Edges[i])
		if _, repeated := wanted[key]; !repeated {
			wanted[key] = &u.Edges[i]
			declared = append(declared, key)
		}
	}
	changed := false
	for index, held := range set.live {
		key := index
		key.redacted = 0
		_, keep := wanted[key]
		// A reference that is broken to take a repeat of the facts of an edge for a change of them ends the edge and begins it again.
		if (!keep || key.attributes != "" && g.is(mutEdgeAttributesRepeatReopens)) && slices.Contains(u.EdgeOrigins, held.origin) {
			held.to = stamp
			delete(set.live, index)
			if held.from <= set.redactedThrough {
				reorder[held.target] = true
			}
			changed = true
		} else if keep {
			wanted[key] = nil // Every current interval, including each redacted twin, stays open.
		}
	}
	for _, key := range declared {
		if wanted[key] == nil {
			continue
		}
		opening := &edge{
			holder: res.ref, target: key.target, relationship: key.relationship, label: key.label, origin: wanted[key].Origin,
			sense: wanted[key].Sense, attributes: slices.Clone(wanted[key].Attributes), serial: 0, from: stamp, to: 0, via: nil, join: "", conflict: false,
		}
		if len(opening.attributes) != 0 {
			set.last++
			opening.serial = set.last
		}
		set.all = append(set.all, opening)
		set.live[key] = opening
		g.indexIncoming(opening, reorder)
		changed = true
	}
	if changed && !g.is(mutLinkedStorageOrder) && !slices.IsSortedFunc(set.all, compareOutgoing) {
		slices.SortFunc(set.all, compareOutgoing)
	}
	return changed
}

func (g *graph) indexIncoming(e *edge, reorder map[graphhistory.Ref]bool) {
	edges := g.in[e.target]
	if n := len(edges); n > 0 && compareIncoming(edges[n-1], e) > 0 {
		reorder[e.target] = true
	}
	g.in[e.target] = append(edges, e)
}

// closeEdges closes the edges that a resource holds.
func (g *graph) closeEdges(res *resource, stamp int64) {
	set := g.out[res.ref]
	if set == nil {
		return
	}
	var changed map[graphhistory.Ref]struct{}
	for _, held := range set.live {
		held.to = stamp
		if held.from <= set.redactedThrough {
			if changed == nil {
				changed = make(map[graphhistory.Ref]struct{})
			}
			changed[held.target] = struct{}{}
		}
	}
	clear(set.live)
	g.orderRedacted(set, changed)
}

// remove ends a resource, unless the removal is about an object that is already gone.
func (g *graph) remove(writer graphhistory.Population, rm *graphhistory.Remove, stamp int64) bool {
	res := g.resources[graphhistory.Ref{Environment: writer.Environment, Type: writer.Type, Scope: rm.Scope, Name: rm.Name}]
	if res == nil {
		return false
	}
	live := res.live()
	if live == nil || (rm.Incarnation != "" && live.incarnation != "" && rm.Incarnation != live.incarnation) {
		return false
	}
	g.end(res, live, stamp, graphhistory.EndRemoved, rm.EventTime)
	return true
}

// end closes the live version of a resource, and the edges and the keys the resource holds.
func (g *graph) end(res *resource, live *version, stamp int64, reason graphhistory.EndReason, eventTime graphhistory.Instant) {
	live.to, live.reason, live.endEventTime = stamp, reason, eventTime
	g.closeEdges(res, stamp)
	if !g.is(mutKeysSurviveRemoval) {
		g.closeKeys(res, stamp)
	}
}

// closeAbsent ends the resources of the population of a complete snapshot that the listing did not name, and says whether it ended any.
func (g *graph) closeAbsent(f *frame) bool {
	index := g.types[typeKey{environment: f.population.Environment, typ: f.population.Type}]
	if index == nil {
		return false
	}
	changed := false
	for _, res := range index.resources {
		if _, listed := f.named[res.ref]; listed || !f.population.Covers(res.ref) {
			continue
		}
		if live := res.live(); live != nil {
			g.end(res, live, f.stamp, graphhistory.EndAbsent, "")
			changed = true
		}
	}
	return changed
}

// compareRefs orders references by environment, type, scope and name.
func compareRefs(a, b graphhistory.Ref) int {
	return cmp.Or(
		strings.Compare(string(a.Environment), string(b.Environment)), strings.Compare(a.Type, b.Type),
		strings.Compare(a.Scope, b.Scope), strings.Compare(a.Name, b.Name),
	)
}

// comparePopulations orders populations by environment, type and scope.
func comparePopulations(a, b graphhistory.Population) int {
	return cmp.Or(
		strings.Compare(string(a.Environment), string(b.Environment)), strings.Compare(a.Type, b.Type), strings.Compare(a.Scope, b.Scope),
	)
}
