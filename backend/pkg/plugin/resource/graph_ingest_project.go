package resource

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the history keeps of a member is chosen here. A member is never recorded as it is: its name, its incarnation, its
// source revision, its labels as the plugin carried them (clamped to what the history holds), the derived facts its
// type declares, and the edges its type's declarations read from its body. Nothing else leaves the host's memory, and
// a body is read only to find the references of a declaration.

const (
	// maxGraphIngestAttributeBytes bounds the attributes of a member. They are a handful of derived facts, never a
	// body: a fact that does not fit is left out. It is far below what the history holds.
	maxGraphIngestAttributeBytes = 4096
	// maxGraphIngestFactBytes bounds one fact of the attributes.
	maxGraphIngestFactBytes = 1024
	// maxGraphIngestEdges bounds the edges of one member.
	maxGraphIngestEdges = 256
	// maxGraphIngestOrigins bounds the origins a member lists: the declarations of its type, and the ones dropped since
	// whose edges are still to close.
	maxGraphIngestOrigins = 256
)

// ingestMember is what the ingest remembers of a member it recorded: enough to name its removal, which the source
// reports by address key alone.
type ingestMember struct {
	scope       string
	name        string
	incarnation string
}

// clampText returns text as the history can hold it, at most limit bytes: none when it is not valid text, and cut at the
// end of a character when it is too long. The limit is at most the bound of a name, which is what the history holds of
// any text, and lower where a field has a bound of its own.
func clampText(text string, limit int) string {
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return ""
	}
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// clampGraphLabels returns the labels the history can hold: the pairs of text it accepts, the first of them in the
// order of their keys when there are more than it keeps.
func clampGraphLabels(labels map[string]string) map[string]string {
	keys := make([]string, 0, len(labels))
	for key, value := range labels {
		if key != "" && graphhistory.ValidText(key) && graphhistory.ValidText(value) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	if len(keys) > graphhistory.MaxLabels {
		keys = keys[:graphhistory.MaxLabels]
	}
	kept := make(map[string]string, len(keys))
	for _, key := range keys {
		kept[key] = labels[key]
	}
	return kept
}

// graphAttributes returns the derived facts of a member that its type declares, as a JSON object, or nil when there are
// none. A fact the type does not declare is never recorded, whatever the plugin derived: the declaration is the
// plugin's word that the fact says something about the resource and nothing private.
func graphAttributes(facts *derived.FactSet, names []string) json.RawMessage {
	if facts == nil {
		return nil
	}
	var out bytes.Buffer
	for _, name := range names {
		value, found := facts.Lookup(name)
		if !found {
			continue
		}
		raw, err := value.MarshalJSON()
		key, keyErr := json.Marshal(name)
		if err != nil || keyErr != nil || len(raw) > maxGraphIngestFactBytes || out.Len()+len(key)+len(raw)+2 > maxGraphIngestAttributeBytes {
			continue
		}
		if out.Len() == 0 {
			out.WriteByte('{')
		} else {
			out.WriteByte(',')
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(raw)
	}
	if out.Len() == 0 {
		return nil
	}
	out.WriteByte('}')
	return out.Bytes()
}

// upsertOf projects a member, without its edges. It reports false for a member the history cannot name: one whose
// name or scope is not text the history holds.
func (t *ingestType) upsertOf(member sourceMember) (graphhistory.Upsert, ingestMember, bool) {
	var none graphhistory.Upsert
	header := member.header
	if header == nil {
		return none, ingestMember{scope: "", name: "", incarnation: ""}, false
	}
	address := header.reference.Address
	entries := make([]graphhistory.ScopeEntry, 0, len(address.Scope))
	for _, entry := range address.Scope {
		entries = append(entries, graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
	}
	scope := graphhistory.ScopeKey(entries)
	if address.ID == "" || !graphhistory.ValidText(address.ID) || !graphhistory.ValidText(scope) {
		return none, ingestMember{scope: "", name: "", incarnation: ""}, false
	}
	incarnation := ""
	if held := header.reference.Incarnation; held != nil && graphhistory.ValidText(*held) {
		incarnation = *held
	}
	revision := ""
	if held := header.sourceRevision; held != nil && graphhistory.ValidText(*held) {
		revision = *held
	}
	var labels map[string]string
	if member.metadata != nil {
		labels = clampGraphLabels(member.metadata.Labels)
	}
	upsert := graphhistory.Upsert{
		Scope: scope, Name: address.ID, Incarnation: incarnation, Labels: labels, Attributes: graphAttributes(member.facts, t.facts),
		SourceRevision: revision, EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
	return upsert, ingestMember{scope: scope, name: address.ID, incarnation: incarnation}, true
}

// targetScope is the scope of the targets of a declaration read from the body of the declaring resource: its literal
// entries and the ones its extractors read. It reports false when they do not name the identity of the target type.
func (d ingestDeclaration) targetScope(raw []byte) ([]graphhistory.ScopeEntry, bool) {
	scope := make([]graphhistory.ScopeEntry, 0, len(d.descriptor.TargetScope)+len(d.descriptor.ScopeExtractors))
	dimensions := make([]string, 0, cap(scope))
	for _, entry := range d.descriptor.TargetScope {
		scope = append(scope, graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
		dimensions = append(dimensions, entry.Dimension)
	}
	for _, extractor := range d.descriptor.ScopeExtractors {
		value := gjson.GetBytes(raw, extractor.FieldPath)
		if !value.Exists() || value.Type != gjson.String {
			return nil, false
		}
		scope = append(scope, graphhistory.ScopeEntry{Dimension: extractor.Dimension, Value: value.String()})
		dimensions = append(dimensions, extractor.Dimension)
	}
	slices.Sort(dimensions)
	return scope, slices.Equal(dimensions, d.targetIdentity)
}

// edges reads the references of a declaration from the body of a resource of the environment: the resources of the
// same environment it points at.
func (d ingestDeclaration) edges(environment graphhistory.Environment, raw []byte) []graphhistory.Edge {
	field := gjson.GetBytes(raw, d.descriptor.Extractor.FieldPath)
	if !field.Exists() {
		return nil
	}
	var names []string
	switch {
	case field.IsArray():
		field.ForEach(func(_, value gjson.Result) bool {
			if value.Type == gjson.String && value.String() != "" {
				names = append(names, value.String())
			}
			return true
		})
	case field.Type == gjson.String && field.String() != "":
		names = []string{field.String()}
	}
	if len(names) == 0 {
		return nil
	}
	scope, ok := d.targetScope(raw)
	if !ok {
		return nil
	}
	key := graphhistory.ScopeKey(scope)
	label := clampText(d.descriptor.Label, graphhistory.MaxEdgeLabelBytes)
	edges := make([]graphhistory.Edge, 0, len(names))
	for _, name := range names {
		target := graphhistory.Ref{Environment: environment, Type: d.descriptor.TargetType, Scope: key, Name: name}
		if target.Validate() != nil {
			continue
		}
		edges = append(edges, graphhistory.Edge{Relationship: string(d.descriptor.Type), Inverse: d.inverse, Label: label, Target: target, Origin: d.origin})
	}
	return edges
}

// edgesOf reads the edges of the declarations of the type from the body of a member, once each, at most the history
// keeps for one resource.
func (t *ingestType) edgesOf(environment graphhistory.Environment, raw []byte) []graphhistory.Edge {
	var edges []graphhistory.Edge
	for _, declaration := range t.declarations {
		edges = append(edges, declaration.edges(environment, raw)...)
	}
	slices.SortFunc(edges, func(a, b graphhistory.Edge) int {
		return cmp.Or(cmp.Compare(a.Origin, b.Origin), cmp.Compare(a.Target.Scope, b.Target.Scope), cmp.Compare(a.Target.Name, b.Target.Name))
	})
	edges = slices.CompactFunc(edges, func(a, b graphhistory.Edge) bool { return a.Origin == b.Origin && a.Target == b.Target })
	if len(edges) > maxGraphIngestEdges {
		edges = edges[:maxGraphIngestEdges]
	}
	return edges
}

// attach completes the upsert of a member with the edges its type's declarations read from its body, and lists the origins
// the source claims: the declarations of the type, and the ones dropped since, whether or not an edge of them is found, so
// that an edge a declaration no longer yields closes. The list is the upsert's own, because a sink may repair what it is
// given in place.
func (t *ingestType) attach(upsert *graphhistory.Upsert, environment graphhistory.Environment, raw []byte, claimed []string) {
	upsert.Edges = t.edgesOf(environment, raw)
	upsert.EdgeOrigins = slices.Clone(claimed)
}

// ingestBody decodes the body of a member to the JSON the extractors read, and charges the decoding to the graph's
// scratch ledger as the graph does for the same work.
func (c *controller) ingestBody(member sourceMember) ([]byte, error) {
	cost := member.transient
	if cost < 0 || !c.graphScratch.reserveLimit(cost, maxGraphAggregateScratchBytes) {
		return nil, errSourceReadLimit
	}
	defer c.graphScratch.release(cost)
	body, err := decodeSourceBody(member)
	if err != nil {
		return nil, err
	}
	native, err := resourcev2.NativeFromValue(body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(native)
}
