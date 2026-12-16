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

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/internal/devdiag"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// LinkTarget describes a type a link may point at. Sensitive types can be
// linked to, but no fact of a link to one may be recorded.
type LinkTarget struct {
	Identity  []string
	Sensitive bool
}

// Links says which derived links of a type are recorded as edges.
type Links struct {
	// Relations are the relations the type declares for its links, sorted. A link of another relation is not one the type
	// declared, and makes no edge.
	Relations []string
	// Targets are the types that a link of this type may point at, each with its sorted identity dimensions: the types the
	// connection records in the environment of the type. A link to another type makes no edge, and never adds a type to
	// what is recorded.
	Targets map[string]LinkTarget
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
	// Admit checks individual names from fields and derived links before a member's edge limit
	// applies. A caller with member-level admission also puts only admitted candidates in the
	// selector index, so its ordered selection and its count have the same boundary.
	Admit func(target graphhistory.Ref) bool
}

// Result is what a member holds.
type Result struct {
	// Edges are the edges the member holds, sorted by origin, then by the scope and the name of the target: at most the limit
	// that was asked for. An edge that two origins both make is one, the one of the declaration.
	Edges []graphhistory.Edge
	// Cut counts the edges that the limit left out.
	Cut int
	// FactsCut counts requested link facts left out by the bounds or the text policy,
	// before repeated edges are folded together and the member's edge limit is applied.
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
				edges = rule.referenced(environment, doc, &member, edges, i+1 < len(r.Rules))
			}
		}
	}
	if len(edges) > 1 {
		edges = uniqueDeclarations(edges)
		if len(r.Rules) > 1 {
			slices.SortFunc(edges, compareEdges)
		}
	}
	if len(member.Links) > 0 {
		edges = r.Links.edges(environment, member, edges, &result.FactsCut)
	}
	if len(edges) > limit {
		result.Cut += len(edges) - limit
		edges = edges[:limit]
	}
	result.Edges = edges
	return result
}

// Different paths may declare the same edge. Keep the least origin for each
// identity before a link adds facts, so no bare copy survives enrichment.
func uniqueDeclarations(edges []graphhistory.Edge) []graphhistory.Edge {
	slices.SortFunc(edges, func(a, b graphhistory.Edge) int {
		return cmp.Or(cmp.Compare(a.Relationship, b.Relationship), compareTargets(a, b), cmp.Compare(a.Label, b.Label), cmp.Compare(a.Origin, b.Origin))
	})
	return slices.CompactFunc(edges, func(a, b graphhistory.Edge) bool {
		return a.Relationship == b.Relationship && a.Target == b.Target && a.Sense == b.Sense && a.Label == b.Label
	})
}

func compareTargets(a, b graphhistory.Edge) int {
	return cmp.Or(cmp.Compare(a.Target.Scope, b.Target.Scope), cmp.Compare(a.Target.Name, b.Target.Name),
		cmp.Compare(a.Target.Type, b.Target.Type), cmp.Compare(a.Sense, b.Sense))
}

func compareEdges(a, b graphhistory.Edge) int {
	return cmp.Or(cmp.Compare(a.Origin, b.Origin), compareTargets(a, b), cmp.Compare(a.Label, b.Label), bytes.Compare(a.Attributes, b.Attributes))
}

func (r *Rule) edge(target graphhistory.Ref) graphhistory.Edge {
	return graphhistory.Edge{Relationship: string(r.Descriptor.Type), Sense: r.Sense, Label: r.Label, Target: target, Origin: r.Origin, Attributes: nil}
}

// referenced reads the edges of a field path: the resources of the environment that the body names.
func (r *Rule) referenced(environment graphhistory.Environment, doc *Doc, member *Member, into []graphhistory.Edge, moreRules bool) []graphhistory.Edge {
	reading := readDoc(r.Descriptor, doc, make([]string, 0, 1))
	if len(reading.Names) == 0 {
		return into
	}
	scope, ok := TargetScopeDoc(r.Descriptor, doc)
	if !ok || !scopeIs(scope, r.Identity) {
		return into
	}
	key := graphhistory.ScopeKey(scope)
	if member.Keep != nil && !member.Keep(r.Target, key) {
		return into
	}
	for i, name := range reading.Names {
		target := graphhistory.Ref{Environment: environment, Type: r.Target, Scope: key, Name: name}
		if target.Validate() != nil || member.Admit != nil && !member.Admit(target) {
			continue
		}
		// Wait for an admitted edge. If another can follow, leave room for
		// it without reserving a whole catalog of optional relationships.
		if into == nil && (moreRules || i+1 < len(reading.Names)) {
			const edgePair = 2
			into = make([]graphhistory.Edge, 0, edgePair)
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
// that is recorded, in the scope that names the identity of that type. Links are a set: the first distinct nonempty
// attributes in byte order belong to the matching declaration, regardless of the order the links came in.
func (l *Links) edges(environment graphhistory.Environment, member Member, into []graphhistory.Edge, factsCut *int) []graphhistory.Edge {
	declared := len(into)
	var seen linkScope
	for i := range member.Links {
		link := &member.Links[i]
		target, recorded := l.Targets[link.Target.Type]
		if !recorded || link.Target.Provider != member.Provider || !slices.Contains(l.Relations, link.Relation) {
			continue
		}
		key, named := seen.of(link.Target, target.Identity)
		if !named || (member.Keep != nil && !member.Keep(link.Target.Type, key)) {
			continue
		}
		edge := graphhistory.Edge{
			Relationship: link.Relation, Sense: SenseOf(link.Direction), Label: "",
			Target: graphhistory.Ref{Environment: environment, Type: link.Target.Type, Scope: key, Name: link.Target.ID}, Origin: LinkOrigin(link.Relation), Attributes: nil,
		}
		if edge.Target.Validate() != nil || member.Admit != nil && !member.Admit(edge.Target) {
			continue
		}
		if !target.Sensitive && len(l.Facts) != 0 {
			l.attachFacts(&edge, link, factsCut)
		}
		into = append(into, edge)
	}
	if declared == len(into) {
		return into
	}
	links := into[declared:]
	if len(links) > 1 {
		slices.SortFunc(links, compareEdges)
		links = slices.CompactFunc(links, func(a, b graphhistory.Edge) bool {
			return a.Relationship == b.Relationship && a.Target == b.Target && a.Sense == b.Sense && bytes.Equal(a.Attributes, b.Attributes)
		})
	}
	if declared == 0 {
		return links
	}
	return foldLinks(into[:declared], links)
}

// foldLinks keeps the declaration's origin and label for the first distinct
// projection, leaving further projections to their derived link origins.
func foldLinks(declared, links []graphhistory.Edge) []graphhistory.Edge {
	kept := declared
	for _, link := range links {
		match := slices.IndexFunc(declared, func(held graphhistory.Edge) bool {
			return held.Relationship == link.Relationship && held.Sense == link.Sense && held.Target == link.Target
		})
		if match >= 0 {
			// A bare link folds into its declaration without claiming the fact slot.
			if len(declared[match].Attributes) == 0 {
				declared[match].Attributes = link.Attributes
				continue
			}
		}
		kept = append(kept, link)
	}
	if len(kept) > len(declared) {
		slices.SortFunc(kept, compareEdges)
	}
	return kept
}

// AllText visits each list item or map entry once. Reject a whole fact that
// exceeds the item bound or fails the text policy before JSON escaping.
func recordableFact(value derived.Value) bool {
	items := 0
	return value.AllText(func(key, text string) bool {
		items++
		if items > graphhistory.MaxEdgeFactItems || (key != "" && (devdiag.SensitiveKey(key) || !safeText(key))) {
			return false
		}
		return safeText(text)
	})
}

func safeText(text string) bool {
	return graphhistory.ValidEdgeFactText(text) && agentout.Plain(text) == text && agentout.Redact(text) == text
}

// attachFacts keeps the first facts by name that fit. A later, smaller fact
// may still fit after an oversized or withheld one.
func (l *Links) attachFacts(edge *graphhistory.Edge, link *derived.Link, factsCut *int) {
	var object json.RawMessage
	held := 0
	length := len(`{}`) // what the object is as long as, once it is closed
	for _, name := range l.Facts {
		value, found := link.Lookup(name)
		if !found {
			continue
		}
		if held == graphhistory.MaxEdgeAttributeFacts || devdiag.SensitiveKey(name) || !recordableFact(value) {
			*factsCut++
			continue
		}
		raw, err := value.MarshalJSON()
		if err != nil {
			*factsCut++
			continue
		}
		size := len(`"":`) + len(name) + len(raw)
		if held > 0 {
			size++ // the comma
		}
		if length+size > graphhistory.MaxEdgeAttributesBytes {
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
		return
	}
	object = append(object, '}')
	edge.Attributes = object
	// A bad projection must never make the history reject a whole frame.
	if edge.Validate() != nil {
		edge.Attributes = nil
		*factsCut += held
	}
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
