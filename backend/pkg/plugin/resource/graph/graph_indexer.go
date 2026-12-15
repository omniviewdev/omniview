package graph

import (
	"encoding/json"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Indexer binds what graphextract reads from the data of a resource to the live graph: the declarations are read there, and
// what this adds is the admission of the routes and targets the edges are bound to.
type Indexer struct {
	graph *RelationshipGraph
	store registry.Store
}

func NewGraphIndexer(graph *RelationshipGraph, store registry.Store) *Indexer {
	return &Indexer{graph: graph, store: store}
}

func (gi *Indexer) OnAdd(entry registry.ResourceEntry, raw json.RawMessage) {
	gi.graph.RemoveDerivedEdges(entry.EntryKey())
	gi.bindEdges(entry, raw)
	gi.CheckLabelSelectorsForEntry(entry)
}

// OnUpdate re-derives the edges that come from this resource's data. Edges
// other resources declared about it (a Pod's "runs on" edge to an updated
// Node, a Pod's ownership edge from an updated ReplicaSet) are left alone.
func (gi *Indexer) OnUpdate(old, updated registry.ResourceEntry, raw json.RawMessage) {
	gi.graph.RemoveDerivedEdges(old.EntryKey())
	gi.bindEdges(updated, raw)
	gi.CheckLabelSelectorsForEntry(updated)
}

// OnDelete withdraws the edges derived from this resource's data. Field-path
// edges other resources declared to it stay, like references to resources
// that do not exist yet, and resolve again if it is recreated.
func (gi *Indexer) OnDelete(entry registry.ResourceEntry) {
	gi.graph.RemoveDerivedEdges(entry.EntryKey())
}

func nodeFromEntry(entry registry.ResourceEntry) GraphNode {
	return GraphNode{
		PluginID:  entry.PluginID,
		Reference: entry.Reference,
		Route:     entry.Route,
	}
}

// scopeMatches compares explicit canonical scope dimensions, never metadata.
func scopeMatches(scope, target []resource.ScopeEntry) bool {
	if len(scope) != len(target) {
		return false
	}
	for _, expected := range scope {
		found := false
		for _, actual := range target {
			if expected == actual {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// bindEdges binds the declarations of the entry's type to the live graph: each is read from the data of the resource, and its
// edges are added to the nodes its target binding admits.
func (gi *Indexer) bindEdges(entry registry.ResourceEntry, raw json.RawMessage) {
	snapshot, admitted := gi.admitSource(entry)
	if !admitted {
		return
	}
	sourceNode := nodeFromEntry(entry)
	for _, decl := range snapshot.declarations {
		gi.bindDeclaration(sourceNode, entry, raw, decl, snapshot)
	}
}

// admitSource returns the declaration snapshot that the edges of an entry are bound by, and false when there are none to bind: the type
// has no declarations, or the entry is outside what they admit.
func (gi *Indexer) admitSource(entry registry.ResourceEntry) (*boundSet, bool) {
	snapshot, bound := gi.graph.boundSnapshot(entry.PluginID, entry.Route, entry.Reference.Address.Type)
	// A nil witness means a complete current catalog excludes this Type.
	if snapshot == nil {
		return nil, false
	}
	if bound && snapshot.noRules {
		return nil, false
	}
	if !bound {
		gi.graph.unresolvedNode(nodeFromEntry(entry), "source declaration binding unavailable", snapshot)
		return nil, false
	}
	// A captured observation outside the admitted source belongs to retired
	// or unbound input, not to this declaration snapshot's coverage.
	if !bindingMatches(snapshot.bindings.Source, nodeFromEntry(entry)) {
		return nil, false
	}
	if !exactScope(snapshot.bindings.Source, entry.Reference.Address.Scope) {
		gi.graph.unresolvedNode(nodeFromEntry(entry), "source identity dimensions do not match admitted declarations", snapshot)
		return nil, false
	}
	return snapshot, true
}

// bindDeclaration reads one declaration from the data of the entry, and adds its edges to the nodes the binding of its target admits.
func (gi *Indexer) bindDeclaration(sourceNode GraphNode, entry registry.ResourceEntry, raw json.RawMessage, decl resource.RelationshipDescriptor, snapshot *boundSet) {
	reading := graphextract.Read(decl, raw)
	// Optional absent relationship fields are known absence, not failed mapping.
	if reading.Absent {
		return
	}
	targetBinding, found := uniqueTarget(snapshot.bindings.Targets, decl.TargetType)
	if !found || targetBinding.Target.Provider == "" || targetBinding.Target.Authority == "" || targetBinding.Target.Route.Connection == "" {
		gi.graph.unresolvedNode(sourceNode, "target declaration binding unavailable or ambiguous", snapshot)
		return
	}
	scope, valid := declaredScope(decl, raw)
	if !valid || !exactScope(targetBinding, scope) || !queryScopeMatches(targetBinding.Target.Scope, scope) {
		gi.graph.unresolvedNode(sourceNode, "target identity scope mapping incomplete", snapshot)
		return
	}
	decl.TargetScope = scope
	if decl.Extractor.Method == resource.MethodFieldPath {
		gi.addNamed(sourceNode, entry, reading, decl, targetBinding, snapshot)
	} else {
		gi.addSelected(sourceNode, entry, reading, decl, targetBinding, snapshot)
	}
}

// uniqueTarget returns the binding of a target type, and false when the type has none or more than one.
func uniqueTarget(targets []TargetBinding, typ string) (TargetBinding, bool) {
	var binding, none TargetBinding
	found := false
	for _, candidate := range targets {
		if candidate.Target.Type != typ {
			continue
		}
		if found {
			return none, false
		}
		binding, found = candidate, true
	}
	return binding, found
}

// declaredScope is the scope of the targets of a declaration read from the data of its source, with a copy of every value:
// the graph keeps what it is given, and the data it was read from is not its to keep.
func declaredScope(decl resource.RelationshipDescriptor, raw []byte) ([]resource.ScopeEntry, bool) {
	read, ok := graphextract.TargetScope(decl, raw)
	if !ok {
		return nil, false
	}
	scope := make([]resource.ScopeEntry, len(read))
	for i, entry := range read {
		scope[i] = resource.ScopeEntry{Dimension: entry.Dimension, Value: strings.Clone(entry.Value)}
	}
	return scope, true
}

// addNamed adds the edges of a field path: one to each target the data names.
func (gi *Indexer) addNamed(
	source GraphNode,
	entry registry.ResourceEntry,
	reading graphextract.Reading,
	decl resource.RelationshipDescriptor,
	binding TargetBinding,
	snapshot *boundSet,
) {
	for range reading.NotText {
		gi.graph.unresolvedNode(source, "target ID must be a native string", snapshot)
	}
	for _, targetID := range reading.Names {
		address := resource.ResourceAddress{
			Provider: binding.Target.Provider, Authority: binding.Target.Authority,
			Type: binding.Target.Type, Scope: decl.TargetScope, ID: strings.Clone(targetID),
		}
		if err := resource.ValidateAddress(address, binding.IdentityDimensions); err != nil {
			gi.graph.unresolvedNode(source, "target address is invalid", snapshot)
			continue
		}
		target := GraphNode{
			PluginID:  entry.PluginID,
			Reference: resource.ResourceReference{Address: address},
			Route:     binding.Target.Route,
		}
		if !bindingMatches(binding, target) {
			gi.graph.unresolvedNode(source, "target scope exceeds admitted query scope", snapshot)
			continue
		}

		// EdgeIncoming reverses edge direction (used for ownership). Either
		// way the declaring resource is the source node.
		if decl.Direction == resource.EdgeIncoming {
			gi.graph.addBoundEdge(GraphEdge{
				Source: target,
				Target: source,
				Type:   decl.Type,
				Label:  decl.Label,
			}, source, false, snapshot)
		} else {
			gi.graph.addBoundEdge(GraphEdge{
				Source: source,
				Target: target,
				Type:   decl.Type,
				Label:  decl.Label,
			}, source, false, snapshot)
		}
	}
}

// addSelected adds the edges of a selector: one to each resource of the target type that the selector selects, and keeps the
// selector, so that resources that appear later are matched against it.
func (gi *Indexer) addSelected(
	source GraphNode,
	entry registry.ResourceEntry,
	reading graphextract.Reading,
	decl resource.RelationshipDescriptor,
	binding TargetBinding,
	snapshot *boundSet,
) {
	if gi.store == nil {
		gi.graph.unresolvedNode(source, "selector registry unavailable", snapshot)
		return
	}
	if reading.Invalid {
		gi.graph.unresolvedNode(source, "invalid label selector object", snapshot)
		return
	}
	if !reading.Selecting {
		return
	}
	selector := reading.Selector

	gi.graph.setSelector(source, decl, selector, binding, snapshot)

	gi.store.VisitByResourceKey(entry.PluginID, binding.Target.Route.Connection, binding.Target.Type, selector.Pairs(), func(match registry.ResourceEntry) bool {
		candidate := nodeFromEntry(match)
		if !bindingMatches(binding, candidate) || !scopeMatches(decl.TargetScope, match.Reference.Address.Scope) || !selector.Matches(graphextract.LabelMap(match.Labels)) {
			return true
		}
		edge := GraphEdge{Source: source, Target: candidate, Type: decl.Type, Label: decl.Label}
		if decl.Direction == resource.EdgeIncoming {
			edge.Source, edge.Target = edge.Target, edge.Source
		}
		gi.graph.addBoundEdge(edge, source, true, snapshot)
		return gi.graph.CheckLimit() == nil
	})
}

// CheckLabelSelectorsForEntry matches a newly added or updated entry against
// the cached selectors. Entries without labels are checked too: empty
// selectors and NotIn/DoesNotExist expressions can match them.
func (gi *Indexer) CheckLabelSelectorsForEntry(entry registry.ResourceEntry) {
	if gi.store == nil {
		return
	}

	entryNode := nodeFromEntry(entry)

	for _, cached := range gi.graph.selectorSnapshot(entryNode) {
		selectorNode := cached.node

		if !cached.selector.Matches(graphextract.LabelMap(entry.Labels)) {
			continue
		}

		edge := GraphEdge{Source: selectorNode, Target: entryNode, Type: cached.decl.Type, Label: cached.decl.Label}
		if cached.decl.Direction == resource.EdgeIncoming {
			edge.Source, edge.Target = edge.Target, edge.Source
		}
		gi.graph.addBoundEdge(edge, selectorNode, true, cached.snapshot)
		if gi.graph.CheckLimit() != nil {
			return
		}
	}
}
