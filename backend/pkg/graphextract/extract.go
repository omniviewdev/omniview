// Package graphextract is the one place that turns what a plugin declares into edges. A declaration names where in the body of
// a resource its targets are: by the IDs it holds (a field path), or by the labels they carry (a selector). A derived link
// names a target of its own. The package reads both, for the ingest that records the edges in the history and for the live
// walk that reads them as they are now, and it knows nothing of the plugin controller, the window or the store that holds
// them: it takes values and returns values.
//
// It holds the one selector matcher ([Selector]) and the one label index ([Index]) that selectors are answered from. What
// a member holds is read by [Reader.Read]; what a declaration reads from a body is read by [Read], for a caller that makes
// its own edges of it. The keys a type declares are read by [KeyReader], made once for the type, for the ingest and the
// live walk alike: both take the same keys from the same body.
package graphextract

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Links says which derived links of a type are recorded as edges.
type Links struct {
	// Relations are the relations the type declares for its links, sorted. A link of another relation is not one the type
	// declared, and makes no edge.
	Relations []string
	// Targets are the types that a link of this type may point at, each with its sorted identity dimensions: the types the
	// connection records in the environment of the type. A link to another type makes no edge, and never adds a type to
	// what is recorded.
	Targets map[string][]string
	// Facts are the names of the facts of a link that its edge holds as attributes, sorted: the facts the type records as the changes of a resource's facts are recorded, and none for a type that is
	// sensitive. A fact kept as last known has no place on an edge, which has no state to overwrite, and a fact of a link that is not among these is never read. An edge holds at most
	// [graphhistory.MaxEdgeAttributeFacts] of them within [graphhistory.MaxEdgeAttributesBytes] bytes, in the order of their names, and [Result.FactsCut] counts the others.
	Facts []string
}

// Reader reads the edges of the members of one type: the declarations of the type that the extractor reads, and the links
// its members may carry. It holds what the plan of a connection decided of the type, and none of what a member holds.
type Reader struct {
	Rules []Rule
	Links Links
	paths *pathSet
}

// Origins returns the origins of the edges the type may hold, sorted: those of its declarations and of its relations of links.
func (r Reader) Origins() []string {
	origins := make([]string, 0, len(r.Rules)+len(r.Links.Relations))
	for i := range r.Rules {
		origins = append(origins, r.Rules[i].Origin)
	}
	for _, relation := range r.Links.Relations {
		origins = append(origins, LinkOrigin(relation))
	}
	slices.Sort(origins)
	return slices.Compact(origins)
}

// Member is one resource whose edges are read.
type Member struct {
	// Holder names the member to the index, for the selectors it holds.
	Holder Holder
	// Provider is the provider of the member: a link points at a resource of the same one.
	Provider string
	// Body is the JSON of the resource, which the declarations of its type read. It is none when the member's body is not held
	// whole, and then no declaration is read.
	Body []byte
	// Links are the links the member carries.
	Links []derived.Link
	// Keep says whether the edges to the resources of a type, in the scope that a key names, are made: nil makes every edge. An edge it refuses is not made and counts toward no limit, so
	// that what a reader may not be shown neither fills the limit of a member nor is told by the edges that were cut.
	Keep func(typ, scope string) bool
}

// Result is what a member holds.
type Result struct {
	// Edges are the edges the member holds, sorted by origin, then by the scope and the name of the target: at most the limit
	// that was asked for. An edge that two origins both make is one, the one of the declaration.
	Edges []graphhistory.Edge
	// Cut counts the edges that the limit left out.
	Cut int
	// FactsCut counts the facts of links that the bounds of an edge's attributes left out, as each link that made an edge was read: a fact that would make its edge hold more than
	// [graphhistory.MaxEdgeAttributeFacts] facts or [graphhistory.MaxEdgeAttributesBytes] bytes. A link that two edges repeat, and an edge that the limit cuts, count theirs all the same.
	FactsCut int
	// Unclaimed lists the origins of the selectors that the index cannot answer: it does not cover the scope they select in.
	// The member says nothing of the edges of these, and a history that holds some keeps them.
	Unclaimed []string
}

// Read reads the edges a member holds in an environment: those of the declarations of its type, and of the links it carries.
// index answers the selectors, and may be none when the type has no selector. limit is the most edges a member holds, and the
// ones that sort first are kept.
func (r Reader) Read(environment graphhistory.Environment, member Member, index *Index, limit int) Result {
	return r.ReadDoc(environment, member, nil, index, limit)
}

// ReadDoc is [Reader.Read] for a document shared with the key reader. A nil
// document is private to this call. Walks reuse one document with [Reader.Scan].
func (r Reader) ReadDoc(environment graphhistory.Environment, member Member, doc *Doc, index *Index, limit int) Result {
	var result Result
	var edges []graphhistory.Edge
	if member.Body != nil && len(r.Rules) != 0 {
		if doc == nil {
			owned := NewDoc(member.Body)
			doc = &owned
		}
		if doc.paths == nil && len(doc.extras) == 0 {
			r.Scan(doc, doc.body)
		}
		for i := range r.Rules {
			rule := &r.Rules[i]
			if rule.Selecting() {
				edges = rule.selected(environment, member, doc, index, limit, edges, &result)
			} else {
				edges = rule.referenced(environment, doc, member.Keep, edges)
			}
		}
	}
	if len(member.Links) > 0 {
		edges = r.Links.edges(environment, member, edges, &result.FactsCut)
	}
	if len(edges) > 1 {
		slices.SortFunc(edges, compareEdges)
		edges = slices.CompactFunc(edges, func(a, b graphhistory.Edge) bool {
			return a.Origin == b.Origin && a.Target == b.Target && a.Sense == b.Sense && bytes.Equal(a.Attributes, b.Attributes)
		})
	}
	if len(edges) > limit {
		result.Cut += len(edges) - limit
		edges = edges[:limit]
	}
	result.Edges = edges
	return result
}

func compareEdges(a, b graphhistory.Edge) int {
	return cmp.Or(
		cmp.Compare(a.Origin, b.Origin), cmp.Compare(a.Target.Scope, b.Target.Scope), cmp.Compare(a.Target.Name, b.Target.Name), cmp.Compare(a.Sense, b.Sense),
		bytes.Compare(a.Attributes, b.Attributes),
	)
}

func (r *Rule) edge(target graphhistory.Ref) graphhistory.Edge {
	return graphhistory.Edge{Relationship: string(r.Descriptor.Type), Sense: r.Sense, Label: r.Label, Target: target, Origin: r.Origin, Attributes: nil}
}

// referenced reads the edges of a field path: the resources of the environment that the body names.
func (r *Rule) referenced(environment graphhistory.Environment, doc *Doc, keep func(typ, scope string) bool, into []graphhistory.Edge) []graphhistory.Edge {
	reading := ReadDoc(r.Descriptor, doc)
	if len(reading.Names) == 0 {
		return into
	}
	scope, ok := TargetScopeDoc(r.Descriptor, doc)
	if !ok || !scopeIs(scope, r.Identity) {
		return into
	}
	key := graphhistory.ScopeKey(scope)
	if keep != nil && !keep(r.Target, key) {
		return into
	}
	for _, name := range reading.Names {
		target := graphhistory.Ref{Environment: environment, Type: r.Target, Scope: key, Name: name}
		if target.Validate() != nil {
			continue
		}
		into = append(into, r.edge(target))
	}
	return into
}

// selected reads the edges of a selector: the members of the target type, in the scope the body gives, that it selects. The
// selection is kept in the index, so that a change of the labels of a member finds it. A selector that the index cannot answer
// yet makes no edge and is not claimed.
func (r *Rule) selected(environment graphhistory.Environment, member Member, doc *Doc, index *Index, limit int, into []graphhistory.Edge, result *Result) []graphhistory.Edge {
	holder := member.Holder
	reading := ReadDoc(r.Descriptor, doc)
	scope, scoped := TargetScopeDoc(r.Descriptor, doc)
	if !reading.Selecting || !scoped || !scopeIs(scope, r.Identity) {
		if index != nil {
			index.Unselect(holder, r.Origin)
		}
		return into
	}
	key := graphhistory.ScopeKey(scope)
	if member.Keep != nil && !member.Keep(r.Target, key) {
		if index != nil {
			index.Unselect(holder, r.Origin)
		}
		return into
	}
	var names []string
	var total int
	covered := false
	if index != nil {
		names, total, covered = index.Select(holder, r.Origin, Selection{Type: r.Target, Scope: key, Selector: reading.Selector}, limit)
	}
	if !covered {
		result.Unclaimed = append(result.Unclaimed, r.Origin)
		return into
	}
	result.Cut += total - len(names)
	for _, name := range names {
		into = append(into, r.edge(graphhistory.Ref{Environment: environment, Type: r.Target, Scope: key, Name: name}))
	}
	return into
}

// edges adds the edges of the derived links a member carries. A link makes an edge held by the member that carries it, in the
// direction it states, when its relation is one the type declared and its target is a resource of the same provider, of a type
// that is recorded, in the scope that names the identity of that type. A link that repeats an edge of a declaration is that
// edge, and is not recorded twice: it gives the edge the facts it carries when the edge holds none. Two links that name one
// target in one sense and carry other facts make two edges, which differ in their attributes alone, and two that carry the same make one.
func (l *Links) edges(environment graphhistory.Environment, member Member, into []graphhistory.Edge, factsCut *int) []graphhistory.Edge {
	declared := len(into)
	var seen linkScope
	for i := range member.Links {
		link := &member.Links[i]
		identity, recorded := l.Targets[link.Target.Type]
		if !recorded || link.Target.Provider != member.Provider || !slices.Contains(l.Relations, link.Relation) {
			continue
		}
		key, named := seen.of(link.Target, identity)
		if !named || (member.Keep != nil && !member.Keep(link.Target.Type, key)) {
			continue
		}
		edge := graphhistory.Edge{
			Relationship: link.Relation, Sense: SenseOf(link.Direction), Label: "",
			Target: graphhistory.Ref{Environment: environment, Type: link.Target.Type, Scope: key, Name: link.Target.ID}, Origin: LinkOrigin(link.Relation), Attributes: nil,
		}
		if edge.Target.Validate() != nil {
			continue
		}
		edge.Attributes = l.attributesOf(link, factsCut)
		// A link that repeats an edge of a declaration is that edge, and gives it the facts it carries when the edge holds none. An edge of a declaration that holds
		// other facts already, from another link, is not that edge: the link makes one of its own, as two edges that differ in their facts alone are two.
		if held := slices.IndexFunc(into[:declared], func(held graphhistory.Edge) bool {
			return held.Relationship == edge.Relationship && held.Sense == edge.Sense && held.Target == edge.Target && (len(held.Attributes) == 0 || bytes.Equal(held.Attributes, edge.Attributes))
		}); held >= 0 {
			if len(into[held].Attributes) == 0 {
				into[held].Attributes = edge.Attributes
			}
			continue
		}
		into = append(into, edge)
	}
	return into
}

// attributesOf returns the attributes of the edge that a link makes: the facts of the link that its type records, as one JSON object in the order of their names, or none when the link holds none of
// them. A fact that would make the object hold more than [graphhistory.MaxEdgeAttributeFacts] facts or [graphhistory.MaxEdgeAttributesBytes] bytes is left out, and counted in factsCut. The first
// facts in the order of the names are the ones kept, and a later fact that is small enough to fit is kept with them.
func (l *Links) attributesOf(link *derived.Link, factsCut *int) json.RawMessage {
	var object []byte
	held := 0
	length := len(`{}`) // what the object is as long as, once it is closed
	for _, name := range l.Facts {
		value, found := link.Lookup(name)
		if !found {
			continue
		}
		raw, err := value.MarshalJSON()
		if err != nil {
			continue
		}
		size := len(`"":`) + len(name) + len(raw)
		if held > 0 {
			size++ // the comma
		}
		if held == graphhistory.MaxEdgeAttributeFacts || length+size > graphhistory.MaxEdgeAttributesBytes {
			*factsCut++
			continue
		}
		if held == 0 {
			object = make([]byte, 1, length+size)
			object[0] = '{'
		} else {
			object = append(object, ',')
		}
		object = append(object, '"')
		object = append(object, name...)
		object = append(object, '"', ':')
		object = append(object, raw...)
		length += size
		held++
	}
	if held == 0 {
		return nil
	}
	return append(object, '}')
}

// linkScope remembers the scope key of the last target a link named: the links of a release point at a few scopes, one after
// the other, so that the key is made once for each run of them.
type linkScope struct {
	typ   string
	scope []resourcev2.ScopeEntry
	key   string
	named bool
	known bool
}

// of returns the scope key of a link's target, and false when its scope does not name exactly the identity of its type.
func (s *linkScope) of(target resourcev2.ResourceAddress, identity []string) (string, bool) {
	if s.known && s.typ == target.Type && slices.Equal(s.scope, target.Scope) {
		return s.key, s.named
	}
	entries := make([]graphhistory.ScopeEntry, 0, len(target.Scope))
	for _, entry := range target.Scope {
		entries = append(entries, graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
	}
	s.typ, s.scope, s.known = target.Type, target.Scope, true
	s.named = scopeIs(entries, identity) && !duplicated(entries)
	s.key = ""
	if s.named {
		s.key = graphhistory.ScopeKey(entries)
	}
	return s.key, s.named
}

func duplicated(scope []graphhistory.ScopeEntry) bool {
	for i := range scope {
		if scopeNames(scope[:i], scope[i].Dimension) {
			return true
		}
	}
	return false
}

// Admit returns the declarations of the types of a plugin that the host takes, and the relationships it refuses. It refuses
// a relation of the plugin's own, named <plugin>.<name>, whose prefix is not the ID of the plugin: a plugin has no say in what
// another's relations mean. It refuses one whose declarations do not agree on a direction, because a plugin relation is held by
// the end that its declarations share, and no declaration is then the one to read. It also refuses a relationship whose
// field or scope uses recursive descent (@dig or deep @flatten). The declarations are unchanged when none is refused.
func Admit(plugin string, declared map[string][]resourcev2.RelationshipDescriptor) (map[string][]resourcev2.RelationshipDescriptor, []resourcev2.RelationshipType) {
	var directions map[resourcev2.RelationshipType]resourcev2.EdgeDirection
	var refused map[resourcev2.RelationshipType]struct{}
	for _, descriptors := range declared {
		for i := range descriptors {
			d := &descriptors[i]
			relationship := d.Type
			recursive := d.Extractor != nil && recursiveModifier(d.Extractor.FieldPath) ||
				slices.ContainsFunc(d.ScopeExtractors, func(scope resourcev2.ScopeExtractor) bool {
					return recursiveModifier(scope.FieldPath)
				})
			if relationship.Core() && !recursive {
				continue
			}
			if directions == nil {
				directions, refused = make(map[resourcev2.RelationshipType]resourcev2.EdgeDirection), make(map[resourcev2.RelationshipType]struct{})
			}
			if direction, seen := directions[relationship]; recursive || !ownedBy(plugin, relationship) || (seen && direction != d.Direction) {
				refused[relationship] = struct{}{}
			}
			directions[relationship] = d.Direction
		}
	}
	if len(refused) == 0 {
		return declared, nil
	}
	kept := make(map[string][]resourcev2.RelationshipDescriptor, len(declared))
	for typ, descriptors := range declared {
		kept[typ] = slices.DeleteFunc(slices.Clone(descriptors), func(d resourcev2.RelationshipDescriptor) bool {
			_, gone := refused[d.Type]
			return gone
		})
	}
	return kept, slices.Sorted(maps.Keys(refused))
}

// AdmitLinks returns the types of a catalog with the link relations that the host takes, and the relations it refuses. A relation that
// a type declares for its links is taken by the rule that takes a relation of a declaration: one of the plugin's own, named
// <plugin>.<name>, only under the prefix of the plugin (see [Admit]). The types are returned as they are when no relation is refused.
func AdmitLinks(plugin string, types []resourcev2.ResourceType) ([]resourcev2.ResourceType, []resourcev2.RelationshipType) {
	var refused map[resourcev2.RelationshipType]struct{}
	for i := range types {
		for _, relation := range types[i].Links {
			if relationship := resourcev2.RelationshipType(relation); !relationship.Core() && !ownedBy(plugin, relationship) {
				if refused == nil {
					refused = make(map[resourcev2.RelationshipType]struct{})
				}
				refused[relationship] = struct{}{}
			}
		}
	}
	if len(refused) == 0 {
		return types, nil
	}
	kept := slices.Clone(types)
	for i := range kept {
		kept[i].Links = slices.DeleteFunc(slices.Clone(kept[i].Links), func(relation string) bool {
			_, gone := refused[resourcev2.RelationshipType(relation)]
			return gone
		})
	}
	return kept, slices.Sorted(maps.Keys(refused))
}

// ownedBy reports whether a plugin relation is a valid name whose prefix is the ID of the plugin.
func ownedBy(plugin string, relationship resourcev2.RelationshipType) bool {
	prefix, _, found := strings.Cut(string(relationship), ".")
	return found && relationship.Valid() && prefix == plugin
}
