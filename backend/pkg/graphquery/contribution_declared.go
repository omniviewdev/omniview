package graphquery

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a contributor is linked to by the relationships that the page's plugin declares is a linked read of the subject, as the Relationships section of the page reads it: from the history, and
// from the connection as it is now where the history holds nothing of it. It is asked for an ask of types of the page's plugin alone, one hop both ways, and a selector match is no part of it: only
// what a declaration names is. Each ask is read apart, held to its own types and relationships before anything is bounded, so that what it says does not change with what else is linked, but for
// one thing: the history charges its scan, of [MaxCountScan] steps, before it looks at a far end's type, so a subject with more edges than that can make a "no" "not known".

// relationWords are what the edges of a declaration are said with.
type relationWords struct{ relationship, label string }

// exactRead keeps a linked read of the hub to the relationships whose declarations name their other end.
type exactRead struct {
	page access.Key
	// from is the type of the subject.
	from string
	// declared is what the types of the page's connection declare, and is not planned while the host cannot say.
	declared ConnectionDeclarations
	// recorded says that the history answers the read. The walk of a live connection keeps to such declarations itself (see [LiveRequest.Exact]).
	recorded bool
	// unplanned says that what the types declare is not known. pending names the asked types that the connection is still to list, and refused those that it is not let to.
	unplanned        bool
	pending, refused []string
	// cut says that the history holds more than it listed, before anything was refused to the caller.
	cut bool
	// named holds, for each type of a recorded read, what the declarations that join it to the subject say their edges with.
	named map[string][]relationWords
}

// listed keeps what the history said of its list before the hub refuses any of it, and says so no more.
func (e *exactRead) listed(out *graphhistory.LinkedResult) {
	e.cut = slices.Contains(out.Truncation.Causes, graphhistory.CauseNodes) || slices.Contains(out.Truncation.Causes, graphhistory.CauseScan)
}

// unobserved says why the connection that lends does not observe a type that it follows, and false for one that it does not follow.
func (e *exactRead) unobserved(reach access.Reach, typ string) (access.TypeReason, bool) {
	for _, one := range reach.Connections() {
		if one.Key != e.page {
			continue
		}
		for _, unobserved := range one.Unobserved {
			if unobserved.Type == typ {
				return unobserved.Reason, true
			}
		}
	}
	return "", false
}

// narrow holds the request of a recorded read to the types that a declaration joins to the subject, and to the relationships of those. It says whether anything is left to read.
func (e *exactRead) narrow(reach access.Reach, request *LinkedRequest) bool {
	e.recorded = true
	if !e.declared.Planned {
		e.unplanned = true
		return false
	}
	var types, relationships []string
	e.named = make(map[string][]relationWords, len(request.Types))
	for _, kind := range request.Types {
		named, targeted := namedRelations(e.declared.Types, e.from, kind)
		if len(request.Relationships) > 0 {
			named = slices.DeleteFunc(named, func(one relationWords) bool { return !slices.Contains(request.Relationships, one.relationship) })
		}
		switch {
		case len(named) == 0:
		case !reach.Observes(e.page, kind):
			switch reason, followed := e.unobserved(reach, kind); {
			case reason == access.Refused:
				e.refused = append(e.refused, kind)
			// A type that the connection does not follow and that only the links of a member could name is not one that is still to be listed: nothing reads such a link.
			case followed || targeted:
				e.pending = append(e.pending, kind)
			}
		default:
			e.named[kind] = named
			types = append(types, kind)
			for _, one := range named {
				relationships = append(relationships, one.relationship)
			}
		}
	}
	slices.Sort(relationships)
	request.Types, request.Relationships = types, slices.Compact(relationships)
	return len(types) > 0
}

// namedRelations are what the declarations that name their other end say the edges with that join a resource of the type `from` to one of the type `to`, held by either. What a selector between
// the two says with the same words is left out: a read cannot tell the two apart. It says besides whether a declaration names the other type, and not only the links of a member, which may name any.
func namedRelations(types []TypeDeclaration, from, to string) ([]relationWords, bool) {
	var named, selected []relationWords
	targeted := false
	of := func(typ string) int {
		return slices.IndexFunc(types, func(one TypeDeclaration) bool { return one.Type == typ })
	}
	if of(to) < 0 {
		return nil, false
	}
	for _, held := range [...][2]string{{from, to}, {to, from}} {
		i := of(held[0])
		if i < 0 {
			continue
		}
		for _, relation := range types[i].Relations {
			if relation.Target != "" && relation.Target != held[1] {
				continue
			}
			words := relationWords{relationship: relation.Relationship, label: relation.Label}
			if relation.Selects {
				selected = append(selected, words)
			} else {
				named, targeted = append(named, words), targeted || relation.Target != ""
			}
		}
	}
	return slices.DeleteFunc(named, func(one relationWords) bool { return slices.Contains(selected, one) }), targeted
}

// declaredEnds are what the declared relationships of the subject give one ask.
type declaredEnds struct {
	ends map[links.Resource]declaredEnd
	// more says that the list of the read was cut, and unread that it, or a type it needs, could not be read. The others are those of [exactRead].
	more, unread, unplanned bool
	pending, refused        []string
}

// declaredEnd is a resource as the read named it, and the edge that joins it to the subject, whose ends are the positions 0 for the subject and 1 for the resource.
type declaredEnd struct {
	resource Resource
	edge     Edge
}

// declaredKinds are the types of an ask that declared relationships can answer, each once: those of the page's plugin that the contributor is lent, or its own where the page's plugin is the
// contributor.
func (s *answerSet) declaredKinds(contributor invocation.Principal, ask *LinkedAsk) []string {
	page := s.page()
	var kinds []string
	for _, kind := range ask.Kinds {
		if ask.Of == page.Plugin && s.lent[kind].State == access.Lent || ask.Of == "" && contributor.Plugin() == page.Plugin {
			kinds = append(kinds, kind)
		}
	}
	slices.Sort(kinds)
	return slices.Compact(kinds)
}

// declaredOf reads what the declared relationships of the subject give each ask of a set, by the identifier of the ask. Asks of the same types and relationships share one read.
func (h *Hub) declaredOf(ctx context.Context, principal, contributor invocation.Principal, subject Target, set *answerSet, declarations LiveDeclarations) (map[string]*declaredEnds, error) {
	var out map[string]*declaredEnds
	var read map[string]*declaredEnds
	var declared []ConnectionDeclarations
	for i := range set.request.Asks {
		ask := &set.request.Asks[i]
		kinds := set.declaredKinds(contributor, ask)
		if len(kinds) == 0 {
			continue
		}
		if out == nil {
			out, read = make(map[string]*declaredEnds), make(map[string]*declaredEnds)
			declared = h.links.Declared([]access.Key{set.page()})
		}
		relationships := slices.Sorted(slices.Values(ask.Relationships))
		signature := strings.Join(kinds, "\x00") + "\x00\x00" + strings.Join(relationships, "\x00")
		ends := read[signature]
		if ends == nil {
			exact := &exactRead{
				page: set.page(), from: set.of.self.Type, declared: ConnectionDeclarations{Plugin: "", Connection: "", Planned: false, Types: nil},
				recorded: false, unplanned: false, pending: nil, refused: nil, cut: false, named: nil,
			}
			if len(declared) == 1 {
				exact.declared = declared[0]
			}
			var err error
			ends, err = h.readDeclared(ctx, principal, subject, set.of.self, exact, kinds, relationships, declarations)
			switch {
			case err == nil:
			// The end of the call, and a subject that is gone, are of every ask. A list that failed says why it did, and one that the connection answers "not found" is no subject that is gone.
			case ctx.Err() != nil || ReadReasonOf(err) == "" && resourcev2.ErrorCode(err) == codeNotFound:
				return nil, err
			default:
				// One type that cannot be listed is not known, and takes no other ask with it.
				ends = &declaredEnds{ends: nil, more: false, unread: true, unplanned: false, pending: nil, refused: nil}
			}
			read[signature] = ends
		}
		out[ask.ID] = ends
	}
	return out, nil
}

// readDeclared is one linked read of the subject held to what names its other end, and what of it is a row.
func (h *Hub) readDeclared(
	ctx context.Context, principal invocation.Principal, subject Target, self links.Resource, exact *exactRead, kinds, relationships []string, declarations LiveDeclarations,
) (*declaredEnds, error) {
	answer, err := h.Linked(ctx, principal, LinkedRequest{
		Target: subject, Roots: nil, omitted: 0, exact: exact, declarations: declarations, At: "", Types: slices.Clone(kinds), Relationships: relationships, Attributes: nil,
		PerRoot: MaxLinkedPerRoot, Links: LinksOff,
	})
	if err != nil {
		return nil, err
	}
	out := &declaredEnds{ends: nil, more: exact.cut, unread: len(answer.Coverage.Unread) > 0, unplanned: exact.unplanned, pending: exact.pending, refused: exact.refused}
	if len(answer.Roots) != 1 {
		return out, nil
	}
	root := &answer.Roots[0]
	// A live walk refuses before it counts, so that its count is of what the caller may be shown.
	out.more = out.more || root.Count.N > len(root.Nodes) || slices.Contains(answer.Truncation.Causes, CauseScan)
	out.ends = make(map[links.Resource]declaredEnd, len(root.Nodes))
	for i := range root.Nodes {
		node, edge := &root.Nodes[i], &root.Edges[i]
		reference := node.Resource.Reference
		// A name that nothing lists, or that is another object now, is no resource to link to.
		if node.Unresolved || node.State != NodeLive || reference == nil {
			continue
		}
		far := links.Resource{
			Plugin: node.Resource.PluginID, Connection: node.Resource.Route.Connection, Type: reference.Address.Type,
			Scope: access.ScopeKey(reference.Address.Scope), Name: reference.Address.ID,
		}
		if far == self || far.Plugin != exact.page.Plugin || far.Connection != exact.page.Connection || !slices.Contains(kinds, far.Type) ||
			exact.recorded && !slices.Contains(exact.named[far.Type], relationWords{relationship: edge.Type, label: edge.Label}) {
			continue
		}
		if _, held := out.ends[far]; held {
			continue
		}
		source, target := 0, 1
		if edge.Source != 0 {
			source, target = 1, 0
		}
		out.ends[far] = declaredEnd{resource: node.Resource, edge: Edge{
			Source: source, Target: target, Type: edge.Type, Label: "", Sense: edge.Sense, Origin: edge.Origin, Via: nil, Conflict: false, Attributes: nil, From: "", To: "",
		}}
	}
	return out, nil
}

// referenced says whether a resource that a declaration names is still read by the window, and by the contributor or lent to it.
func (e *farEnds) referenced(ctx context.Context, resource *Resource) bool {
	address := &resource.Reference.Address
	far := links.Resource{Plugin: resource.PluginID, Connection: resource.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}
	return (lends(e.lent, e.page, far) || e.hub.policy.Permits(e.contributor, access.Key{Plugin: far.Plugin, Connection: far.Connection})) &&
		e.request.PermitsConnection(ctx, far.Plugin, far.Connection) &&
		e.hub.admit(ctx, OperationLinked, access.Location{PluginID: resource.PluginID, Route: resource.Route, Reference: *resource.Reference}) == nil
}

// beside are the resources that keys found and those that declared relationships give, in order, each once.
func (d *declaredEnds) beside(found []links.Resource) []links.Resource {
	if d == nil || len(d.ends) == 0 {
		return found
	}
	all := slices.AppendSeq(slices.Clone(found), maps.Keys(d.ends))
	slices.SortFunc(all, compareResources)
	return slices.Compact(all)
}

// cover says what of the declared relationships of an ask is not known, and whether there are more of them than are shown. connection is the one it names, empty for a lent ask.
func (d *declaredEnds) cover(plugin, connection string, out *AskAnswer) {
	if d == nil {
		return
	}
	// A type that the person can no longer list keeps no row that was shown of it: it is named as nothing that is on its way.
	if len(d.refused) > 0 {
		out.Coverage.Indexing = slices.DeleteFunc(out.Coverage.Indexing, func(one Indexing) bool { return slices.Contains(d.refused, one.Type) })
	}
	for _, typ := range d.pending {
		if !slices.ContainsFunc(out.Coverage.Indexing, func(one Indexing) bool { return one.Type == typ }) {
			out.Coverage.Indexing = append(out.Coverage.Indexing, Indexing{Plugin: plugin, Connection: connection, Type: typ, State: IndexCold, Polled: false, Stale: false, ListedAt: "", Dropped: 0})
		}
	}
	if d.unplanned {
		skipped := Skipped{Plugin: plugin, Connection: connection, Reason: SkipNotObserved}
		if !slices.Contains(out.Coverage.Skipped, skipped) {
			out.Coverage.Skipped = append(out.Coverage.Skipped, skipped)
		}
	}
	if d.more && len(out.Nodes) > 0 {
		out.Truncated = true
	}
	// A list that was cut and holds none of the ask says nothing of what is past it.
	out.Coverage.Partial = out.Coverage.Partial || d.unplanned || len(d.pending) > 0 || len(d.refused) > 0 || d.unread || d.more && len(out.Nodes) == 0
}
