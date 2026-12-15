package resource

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the history keeps of a member is chosen here. A member is never recorded as it is: its name, its incarnation, its
// source revision, its labels as the declaration of its plugin allows (each is recorded with its value, recorded by its key
// alone, or left out), the derived facts its type declares and does not leave untracked, and the edges its type's
// declarations read from its body. Nothing else leaves the host's memory, and a body is read only to find the references of
// a declaration.
//
// What makes a version is decided here too. The history opens a version whenever the content it is given differs from the
// live version's, so the ingest sends a member only when something a version is made of changed: its identity, its labels,
// the facts its plugin tracks, or its edges. A fact the plugin declares as last known is sent with the version that another
// change makes, with the value it has then, and while the ingest goes on following the type a change of it alone sends
// nothing. For that the ingest remembers, for each member it sent, a digest of what a version is made of (see [digestOf]).
// What it remembers goes with the source that follows the type: the first listing of a source that starts afresh (after a
// restart of the application, a reconnect, recording turned off and on, or a change of the catalog) sends the facts as they
// are then, and the history opens a version for a member whose only difference from its live version is one of them.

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
	// graphIngestDigestBytes is the size of the digest of a member: the first bytes of a SHA-256 of what a version is made
	// of. Two states of one member that the history would hold as two versions are never taken for one, short of a chance of
	// 2 to the power of minus 128 for each change.
	graphIngestDigestBytes = 16
	// graphIngestDigestHint is the size a digest's input is first given: most members are well within it.
	graphIngestDigestHint = 512
)

// ingestDigest says, in sixteen bytes, what a version of a member is made of: the digests of two states of a member are the
// same when the history would hold one version for both.
type ingestDigest [graphIngestDigestBytes]byte

// ingestMember is what the ingest remembers of a member it sent to the history: enough to name its removal, which the
// source reports by address key alone, and to tell a change that makes a version from one that does not.
//
// It costs the digest, 16 bytes, and a header of 16 bytes for the facts the type keeps as last known, whose text is held
// only for a type that has some: at most maxGraphIngestAttributeBytes, which bounds all the attributes of a member, and a few
// tens of bytes for a counter. A source holds one for each member its session holds, at most maxSourceSessionMembers, and
// lets them go when it ends.
type ingestMember struct {
	scope       string
	name        string
	incarnation string
	// digest is the digest of what was last sent for the member: see [digestOf].
	digest ingestDigest
	// latest holds the facts the type keeps as last known, as the members of a JSON object, with the values they had when the
	// member was last sent. A listing sends them again while nothing else of the member changed, so that facts that moved
	// since are not a change the history takes for one, for as long as the source lasts: a source that starts afresh holds
	// none, and sends the facts as they are.
	latest string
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

// edgeLabel returns the label a declaration gives its edges as the history can hold it: at most the bound of a label of an edge, and
// none when it is not valid text or holds a control character ([graphhistory.ValidLabelValue]), which the words a person reads for
// an edge never need.
func edgeLabel(text string) string {
	label := clampText(text, graphhistory.MaxEdgeLabelBytes)
	if !graphhistory.ValidLabelValue(label) {
		return ""
	}
	return label
}

// ingestLabelKind says what the history records of a label of a member.
type ingestLabelKind uint8

const (
	// ingestLabelLeftOut: nothing, neither the key nor the value.
	ingestLabelLeftOut ingestLabelKind = iota
	// ingestLabelWithheld: the key alone.
	ingestLabelWithheld
	// ingestLabelRecorded: the key and the value.
	ingestLabelRecorded
)

// ingestLabel is a label of a member that the history records, and how.
type ingestLabel struct {
	key  string
	kind ingestLabelKind
}

// graphLabel applies the declaration of a type to one label of a member. The judgement is the SDK's own
// ([resourcev2.HistoryPolicy.LabelDisposition], which serves a type with no declaration as well), and the bounds of the
// history are the last word (see [ingestLabelOf]).
func (t *ingestType) graphLabel(key, value string) ingestLabelKind {
	return ingestLabelOf(t.history.LabelDisposition(key, value), key, value)
}

// ingestLabelOf says what the history records of a label, given the disposition the declaration of its type gives it. The
// disposition is not the last word: a key the history cannot hold is left out, and a value it cannot hold is withheld,
// never cut, and so is one that holds a control character ([graphhistory.ValidLabelValue]), whatever the disposition says,
// so that no frame the ingest sends carries a value that the history refuses or may reserve.
func ingestLabelOf(disposition resourcev2.LabelDisposition, key, value string) ingestLabelKind {
	if key == "" || !graphhistory.ValidText(key) {
		return ingestLabelLeftOut
	}
	switch disposition {
	case resourcev2.LabelRecord:
		if graphhistory.ValidLabelValue(value) {
			return ingestLabelRecorded
		}
		return ingestLabelWithheld
	case resourcev2.LabelKeyOnly:
		return ingestLabelWithheld
	case resourcev2.LabelDrop:
	}
	return ingestLabelLeftOut
}

// graphLabels applies the declaration of a type to the labels of one of its members, label by label. It returns the labels
// whose values are recorded and the keys of the labels whose values are withheld, sorted: together no more than the history
// holds, the first of them in the order of their keys when there are more. A sensitive type records neither.
func (t *ingestType) graphLabels(labels map[string]string) (map[string]string, []string) {
	if len(labels) == 0 || (t.history != nil && t.history.Sensitive) {
		return nil, nil
	}
	kept := make([]ingestLabel, 0, len(labels))
	for key, value := range labels {
		if kind := t.graphLabel(key, value); kind != ingestLabelLeftOut {
			kept = append(kept, ingestLabel{key: key, kind: kind})
		}
	}
	slices.SortFunc(kept, func(a, b ingestLabel) int { return cmp.Compare(a.key, b.key) })
	kept = kept[:min(len(kept), graphhistory.MaxLabels)]
	var recorded map[string]string
	var withheld []string
	for _, label := range kept {
		if label.kind == ingestLabelWithheld {
			withheld = append(withheld, label.key)
			continue
		}
		if recorded == nil {
			recorded = make(map[string]string, len(kept))
		}
		recorded[label.key] = labels[label.key]
	}
	return recorded, withheld
}

// graphAttributes returns the derived facts of a member that its type records, as the members of two JSON objects: the
// facts a change of which makes a version, and the facts kept as last known, each in the order of the names, or none. A
// fact the type does not record is never read, whatever the plugin derived: the declaration is the plugin's word that
// the fact says something about the resource and nothing private. A fact that does not fit is left out, so that both
// together are never more than maxGraphIngestAttributeBytes and never a body.
func graphAttributes(facts *derived.FactSet, recorded []ingestFact) ([]byte, []byte) {
	if facts == nil {
		return nil, nil
	}
	var changing, latest []byte
	size, members := 2, 0 // the braces of the object that both make
	for _, fact := range recorded {
		value, found := facts.Lookup(fact.name)
		if !found {
			continue
		}
		raw, err := value.MarshalJSON()
		key, keyErr := json.Marshal(fact.name)
		add := len(key) + 1 + len(raw)
		if members > 0 {
			add++
		}
		if err != nil || keyErr != nil || len(raw) > maxGraphIngestFactBytes || size+add > maxGraphIngestAttributeBytes {
			continue
		}
		size += add
		members++
		part := &latest
		if fact.changes {
			part = &changing
		}
		if len(*part) > 0 {
			*part = append(*part, ',')
		}
		*part = append(*part, key...)
		*part = append(*part, ':')
		*part = append(*part, raw...)
	}
	return changing, latest
}

// joinAttributes returns the attributes that the two halves of the facts of a member make: one JSON object, or none when
// it has no fact to record.
func joinAttributes(changing []byte, latest string) json.RawMessage {
	if len(changing)+len(latest) == 0 {
		return nil
	}
	object := make([]byte, 0, len(changing)+len(latest)+len("{,}"))
	object = append(object, '{')
	object = append(object, changing...)
	if len(changing) > 0 && len(latest) > 0 {
		object = append(object, ',')
	}
	object = append(object, latest...)
	return append(object, '}')
}

// upsertOf projects a member, without its edges, and returns with it the facts a change of which makes a version, as
// [graphAttributes] gives them. It reports false for a member the history cannot name: one whose name or scope is not text
// the history holds.
func (t *ingestType) upsertOf(member sourceMember) (graphhistory.Upsert, ingestMember, []byte, bool) {
	var none graphhistory.Upsert
	var unnamed ingestMember
	header := member.header
	if header == nil {
		return none, unnamed, nil, false
	}
	address := header.reference.Address
	entries := make([]graphhistory.ScopeEntry, 0, len(address.Scope))
	for _, entry := range address.Scope {
		entries = append(entries, graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
	}
	scope := graphhistory.ScopeKey(entries)
	if address.ID == "" || !graphhistory.ValidText(address.ID) || !graphhistory.ValidText(scope) {
		return none, unnamed, nil, false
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
	var withheld []string
	if member.metadata != nil {
		labels, withheld = t.graphLabels(member.metadata.Labels)
	}
	changing, latest := graphAttributes(member.facts, t.facts)
	latestText := string(latest)
	upsert := graphhistory.Upsert{
		Scope: scope, Name: address.ID, Incarnation: incarnation, Keys: nil, Labels: labels, WithheldLabels: withheld, Attributes: joinAttributes(changing, latestText),
		SourceRevision: revision, EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
	return upsert, ingestMember{scope: scope, name: address.ID, incarnation: incarnation, digest: ingestDigest{}, latest: latestText}, changing, true
}

// appendDigestText appends text to what a digest is made of, with its length, so that no two sequences of texts make one.
func appendDigestText(buf []byte, text string) []byte {
	return append(binary.AppendUvarint(buf, uint64(len(text))), text...)
}

// digestOf says what a version of a member is made of, for the upsert that projects it and the facts a change of which
// makes a version: its identity and incarnation, its labels with their values, the keys of the labels it withholds, those
// facts, its edges and the origins it claims. The source revision and the event time are evidence and not in it, nor are
// the values of withheld labels and of the facts kept as last known: a change of those alone is no change.
func digestOf(upsert *graphhistory.Upsert, changing []byte) ingestDigest {
	buf := make([]byte, 0, graphIngestDigestHint)
	buf = appendDigestText(appendDigestText(appendDigestText(buf, upsert.Scope), upsert.Name), upsert.Incarnation)
	buf = binary.AppendUvarint(buf, uint64(len(upsert.Labels)))
	for _, key := range slices.Sorted(maps.Keys(upsert.Labels)) {
		buf = appendDigestText(appendDigestText(buf, key), upsert.Labels[key])
	}
	buf = binary.AppendUvarint(buf, uint64(len(upsert.WithheldLabels)))
	for _, key := range slices.Sorted(slices.Values(upsert.WithheldLabels)) {
		buf = appendDigestText(buf, key)
	}
	buf = append(binary.AppendUvarint(buf, uint64(len(changing))), changing...)
	buf = binary.AppendUvarint(buf, uint64(len(upsert.EdgeOrigins)))
	for _, origin := range upsert.EdgeOrigins {
		buf = appendDigestText(buf, origin)
	}
	buf = binary.AppendUvarint(buf, uint64(len(upsert.Edges)))
	for i := range upsert.Edges {
		edge := &upsert.Edges[i]
		buf = appendDigestText(appendDigestText(appendDigestText(buf, edge.Relationship), edge.Label), edge.Origin)
		buf = appendDigestText(appendDigestText(appendDigestText(appendDigestText(buf, string(edge.Target.Environment)), edge.Target.Type), edge.Target.Scope), edge.Target.Name)
		buf = appendDigestText(buf, string(edge.Sense))
	}
	sum := sha256.Sum256(buf)
	return ingestDigest(sum[:graphIngestDigestBytes])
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

// graphEdgeSense is the sense of the edges that a declaration makes. The plugin SDK declares a relationship outgoing, which reads from the declaring
// resource, or incoming, which reads from its target, and has none that reads both ways, so the host sends the two senses that it has and no more.
func graphEdgeSense(inverse bool) graphhistory.Sense {
	if inverse {
		return graphhistory.SenseInverse
	}
	return graphhistory.SenseForward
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
	label := edgeLabel(d.descriptor.Label)
	edges := make([]graphhistory.Edge, 0, len(names))
	for _, name := range names {
		target := graphhistory.Ref{Environment: environment, Type: d.descriptor.TargetType, Scope: key, Name: name}
		if target.Validate() != nil {
			continue
		}
		edges = append(edges, graphhistory.Edge{Relationship: string(d.descriptor.Type), Sense: graphEdgeSense(d.inverse), Label: label, Target: target, Origin: d.origin})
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
