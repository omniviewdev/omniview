package graphquery

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The graph and the meta of an envelope, read and written in the hub's terms (see [call.envelopeOf]).

// nodeFacts is what the pass has read of a node of the graph that the history listed.
type nodeFacts struct {
	ref              refSlots
	refStart, refEnd int
	// from, to, fromGap and toGap are instants as microseconds since the epoch, zero for one that the node does not give.
	from, to, fromGap, toGap int64
}

// nodeList reads the nodes of the graph, or null, which is none.
func (t *translation) nodeList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	var order memberOrder
	return t.list(func() error { return t.node(&order) })
}

// node reads a node of the graph, names it, and writes it.
func (t *translation) node(order *memberOrder) error {
	var facts nodeFacts
	t.labels, t.withheld, t.attrs = t.labels[:0], t.withheld[:0], t.attrs[:0]
	t.labelKeys.count = 0
	clear(t.labelKeys.large)
	err := t.record(order, func(name []byte) error { return t.nodeMember(&facts, name) })
	if err != nil {
		return err
	}
	return t.addNode(&facts)
}

// nodeMember reads a member of a node that the pass reads, and skips one that it does not.
func (t *translation) nodeMember(facts *nodeFacts, name []byte) error {
	var err error
	switch string(name) {
	case "id":
		return t.skip()
	case "ref":
		facts.refStart = t.pos
		err = t.refObject(&facts.ref)
		facts.refEnd = t.pos
	case "labels":
		return t.labelMap()
	case "withheld_labels":
		return t.withheldList()
	case "attrs":
		return t.attributes()
	case "valid_from":
		facts.from, err = t.instant()
	case "valid_to":
		facts.to, err = t.instant()
	case "valid_from_gap":
		facts.fromGap, err = t.instant()
	case "valid_to_gap":
		facts.toGap, err = t.instant()
	default:
		return t.skipMember(graphhistory.EnvelopeNode, name)
	}
	return err
}

// Both readers insert into labelKeys before checking the combined limit,
// so the object reader need not build a second set for recorded labels.
func (t *translation) labelKey(key []byte) error {
	if t.labelKeys.count > graphhistory.MaxLabels || len(key) == 0 || !graphhistory.ValidText(string(key)) || rejectsHandle(t.handles, key) {
		return envelopeBroken()
	}
	return nil
}

func (t *translation) labelValue(q quoted, limit int) ([]byte, error) {
	text, err := t.boundedText(q, limit)
	if err != nil || !graphhistory.ValidLabelValue(string(text)) || rejectsHandle(t.handles, text) {
		return nil, envelopeBroken()
	}
	return text, nil
}

// labelMap reads the labels of a node, or null, which is none, and writes them in order of their names, as a map of them is written. A label that is named twice, or whose value is not
// text, fails the call.
func (t *translation) labelMap() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	// A batch of states can share a label map. Match both braces and every
	// byte between. Restore the keys too, so a subsequent withheld list
	// still checks duplicates and the combined limit. When withheld keys
	// came first, check the map against them as usual.
	if t.labelKeys.count == 0 && t.labelKeys.large == nil && t.labelWire != nil && bytes.HasPrefix(t.src[t.pos:], t.labelWire) {
		t.pos += len(t.labelWire)
		t.labels = t.labels[:t.labelSize]
		for i := range t.pairs {
			t.labelKeys.small[i] = t.pairs[i].key
		}
		t.labelKeys.count = len(t.pairs)
		return nil
	}
	start := t.pos
	t.pairs = t.pairs[:0]
	err := t.readObject(nil, &t.labelKeys, graphhistory.MaxNameBytes, func(key []byte) error {
		if err := t.labelKey(key); err != nil {
			return err
		}
		q, err := t.str()
		if err != nil {
			return err
		}
		value, err := t.labelValue(q, graphhistory.MaxNameBytes)
		if err != nil {
			return err
		}
		t.pairs = append(t.pairs, labelPair{key: key, value: value})
		return nil
	})
	if err != nil {
		return err
	}
	if len(t.pairs) > 1 {
		slices.SortFunc(t.pairs, func(a, b labelPair) int { return bytes.Compare(a.key, b.key) })
	}
	t.labels = append(t.labels, '{')
	for i, pair := range t.pairs {
		if i > 0 {
			t.labels = append(t.labels, ',')
		}
		t.labels = append(appendQuoted(t.labels, pair.key), ':')
		t.labels = appendQuoted(t.labels, pair.value)
	}
	t.labels = append(t.labels, '}')
	t.labelWire, t.labelSize = t.src[start:t.pos], len(t.labels)
	return nil
}

// withheldList reads the keys of the labels that the history records by name only, or null, which is none.
func (t *translation) withheldList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	t.withheld = append(t.withheld, '[')
	err := t.list(func() error {
		q, err := t.str()
		if err != nil {
			return err
		}
		key, err := t.boundedText(q, graphhistory.MaxNameBytes)
		if err != nil {
			return err
		}
		if t.labelKeys.duplicate(key) {
			return envelopeBroken()
		}
		if err = t.labelKey(key); err != nil {
			return err
		}
		if len(t.withheld) > 1 {
			t.withheld = append(t.withheld, ',')
		}
		t.withheld = appendQuoted(t.withheld, key)
		return nil
	})
	t.withheld = append(t.withheld, ']')
	return err
}

// attributes reads the attributes of a node, a JSON object, or null, which is none, and keeps them as they came.
func (t *translation) attributes() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	if t.at() != '{' {
		return envelopeBroken()
	}
	// Limit the input visible to the parser before it decodes a string or grows the output.
	src, limit, saved := t.src, t.depthLimit, t.out
	t.src = src[:min(len(src), t.pos+graphhistory.MaxAttributesBytes)]
	t.depthLimit = t.depth + graphhistory.MaxAttributesDepth
	t.out = t.attrs
	err := t.copyValue(true)
	t.attrs, t.out, t.src, t.depthLimit = t.out, saved, src, limit
	if len(t.attrs) > graphhistory.MaxAttributesBytes {
		return envelopeBroken()
	}
	return err
}

// gapQualifies reports whether the gap of an instant is a gap that the seam says: none, or the start of a gap that falls no later than an instant that is given.
func gapQualifies(at, gap int64) bool { return gap == 0 || at != 0 && gap <= at }

// Most projections name only a few of the populations in a wide reach.
// Check against those exact allow-list entries with the seam's Covers rule.
// Bound the number of scans; a more diverse answer uses the full index.
func (t *translation) within(ref graphhistory.Ref) bool {
	const maxScans = 4
	if t.call.isLaid {
		return t.call.within(ref)
	}
	for _, pop := range t.populations {
		if pop.Covers(ref) {
			return true
		}
	}
	if len(t.populations) == maxScans {
		return t.call.within(ref)
	}
	// A wide reach can share one environment. Reject other types before
	// comparing the same environment handle for every population.
	allow := t.call.reach.Allow()
	for i := range allow {
		if allow[i].Type == ref.Type && allow[i].Covers(ref) {
			t.populations = append(t.populations, allow[i])
			return true
		}
	}
	return false
}

// Check the allow list, locate and admit every distinct resource.
func (t *translation) admittedLocation(ref graphhistory.Ref) (access.Location, error) {
	if !t.within(ref) {
		return access.Location{}, envelopeBroken()
	}
	if t.locate == nil {
		t.locate = t.call.reach.Locator()
	}
	location, found := t.locate(ref)
	if !found {
		return access.Location{}, connectionChanged()
	}
	return location, t.call.admitAt(t.ctx, ref, location)
}

// A history or a diff can list several versions of one resource. Positions identify versions;
// admission and the encoded resource belong to the first occurrence of the reference.
type listedVersion struct {
	first, start, end int
	refStart, refEnd  int
	from, to          int64
}

func (t *translation) addNode(facts *nodeFacts) error {
	parts, err := t.partsOf(&facts.ref)
	if err != nil || !gapQualifies(facts.from, facts.fromGap) || !gapQualifies(facts.to, facts.toGap) {
		return envelopeBroken()
	}
	if first, listed := t.index[string(t.key)]; listed {
		return t.addVersion(first, facts)
	}
	return t.nameNode(&parts, facts)
}

type versionIndex struct {
	byStart map[int64]int
	starts  []int64
}

func (t *translation) addVersion(first int, facts *nodeFacts) error {
	versions := t.versions[first]
	if versions == nil {
		if t.versions == nil {
			t.versions = make(map[int]*versionIndex)
		}
		versions = &versionIndex{byStart: map[int64]int{t.listed[first].from: first}, starts: nil}
		t.versions[first] = versions
	}
	if _, duplicate := versions.byStart[facts.from]; duplicate {
		return envelopeBroken()
	}
	versions.byStart[facts.from] = t.nodeCount
	t.appendNode(first, nil, nil, facts)
	return nil
}

func (t *translation) nameNode(parts *refParts, facts *nodeFacts) error {
	key := string(t.key)
	location, err := t.admittedLocation(parts.resourceRef(key))
	if err != nil {
		return err
	}
	form, err := t.addressForm(&location)
	if err != nil {
		return err
	}
	// Check the actual strings decoded from the scope key, too.
	for _, entry := range location.Reference.Address.Scope {
		if t.handles.rejects(entry.Dimension) || t.handles.rejects(entry.Value) {
			return envelopeBroken()
		}
	}
	resource, err := t.call.shown(Resource{
		PluginID:   location.PluginID,
		Subject:    resourcev2.Subject{Route: location.Route, Reference: &location.Reference, Part: nil},
		AddressKey: "",
		Handle:     "",
	})
	if err != nil {
		return err
	}
	if form == nil && resource.Handle == "" && resource.Reference != nil && resource.Reference.Incarnation == nil {
		form = &t.forms[t.nextForm]
		t.nextForm = (t.nextForm + 1) % len(t.forms)
		address := &location.Reference.Address
		form.plugin, form.connection = location.PluginID, location.Route.Connection
		form.provider, form.authority, form.kind = address.Provider, address.Authority, address.Type
		form.scope = append(form.scope[:0], address.Scope...)
		form.id = 0
	}
	if t.nodeCount == 0 {
		t.startGraph()
	}
	t.index[key] = t.nodeCount
	t.appendNode(t.nodeCount, &resource, form, facts)
	return nil
}

// The SDK validates every admitted address. Only the encoding of the fields
// shared by resources on the same route and in the same scope can be reused.
func (t *translation) addressForm(location *access.Location) (*resourceForm, error) {
	address := &location.Reference.Address
	if location.Reference.Incarnation == nil {
		for i := range t.forms {
			form := &t.forms[i]
			if form.id != 0 && form.kind == address.Type && form.plugin == location.PluginID && form.connection == location.Route.Connection &&
				form.provider == address.Provider && form.authority == address.Authority && slices.Equal(form.scope, address.Scope) {
				return form, resourcev2.ValidateAddress(*address)
			}
		}
	}
	// The index and location now own the reference string. Reuse the scratch
	// for the SDK's validated address key, consumed before the next reference.
	var err error
	t.key, err = resourcev2.AppendAddressKey(t.key[:0], *address)
	return nil, err
}

const (
	typicalNodeBytes = 544
	typicalEdgeBytes = 192
	endsPerEdge      = 2
	// Bound the space inferred for nodes from edges alone. Many edges
	// may share the same two ends, even when the input is large.
	maxInferredNodeBytes = 256 << 10
)

// A projected relationship can bring two distinct nodes. Size the index and
// writer together, bounding untrusted positions by the input before arithmetic.
// In the usual member order write the document directly into the node buffer.
func (t *translation) startGraph() {
	limit := len(t.src) / typicalNodeBytes
	edges := min(t.lastEdge, limit) + 1
	inferred := min(endsPerEdge*edges, maxInferredNodeBytes/typicalNodeBytes)
	nodes := max(1, min(t.lastNode, limit)+1, inferred)
	t.index = make(map[string]int, nodes)
	t.listed = make([]listedVersion, 0, nodes)
	size := nodes * typicalNodeBytes
	if len(t.columns) != 0 && len(t.rowList) != 0 {
		size += len(t.columns) + len(t.rowList) + edges*typicalEdgeBytes + assembleSlack
		t.nodes = t.prefix(make([]byte, 0, size))
		t.prefixed = true
	} else {
		t.nodes = make([]byte, 0, size)
	}
}

// appendNode writes a node of the graph: one that the history listed, or, with no facts, one that only a relationship refers to.
func (t *translation) appendNode(first int, resource *Resource, form *resourceForm, facts *nodeFacts) {
	if t.nodeCount != 0 {
		t.nodes = append(t.nodes, ',')
	}
	t.nodeCount++
	t.nodes = append(t.nodes, `{"resource":`...)
	start := len(t.nodes)
	switch {
	case resource == nil:
		prior := &t.listed[first]
		t.nodes = append(t.nodes, t.nodes[prior.start:prior.end]...)
	case form != nil && form.id != 0:
		t.nodes = form.appendID(t.nodes, resource.Reference.Address.ID)
	default:
		t.nodes = appendResource(t.nodes, resource, t.key, form)
	}
	var from, to, fromGap, toGap int64
	var labels, withheld, attrs []byte
	if facts != nil {
		t.listed = append(t.listed, listedVersion{
			first: first, start: start, end: len(t.nodes), refStart: facts.refStart, refEnd: facts.refEnd, from: facts.from, to: facts.to,
		})
		from, to, fromGap, toGap = facts.from, facts.to, facts.fromGap, facts.toGap
		labels, withheld, attrs = t.labels, t.withheld, t.attrs
	}
	t.nodes = appendInstant(append(t.nodes, `,"from":`...), from)
	t.nodes = appendInstant(append(t.nodes, `,"to":`...), to)
	t.nodes = appendInstant(append(t.nodes, `,"fromGap":`...), fromGap)
	t.nodes = appendInstant(append(t.nodes, `,"toGap":`...), toGap)
	t.nodes = appendOr(append(t.nodes, `,"labels":`...), labels, `{}`)
	t.nodes = appendOr(append(t.nodes, `,"withheldLabels":`...), withheld, `[]`)
	t.nodes = appendOr(append(t.nodes, `,"attributes":`...), attrs, `null`)
	t.nodes = strconv.AppendBool(append(t.nodes, `,"unresolved":`...), from == 0)
	t.nodes = append(t.nodes, '}')
}

// appendOr writes a part of a node that the pass has written, or the part that stands for one that it has not.
func appendOr(dst, written []byte, none string) []byte {
	if len(written) == 0 {
		return append(dst, none...)
	}
	return append(dst, written...)
}

type edgeEnd struct {
	ref    refSlots
	listed *listedVersion
}

// A graph often lists nodes in order of first use. Compare the entire reference
// object, including both braces, with the next admitted one at the same depth.
// Neither IDs nor order establish identity. A different spelling goes through
// the normal parser and index, as do all ends needing version resolution.
func (t *translation) edgeRef(end *edgeEnd) error {
	if t.versions == nil && t.nextEnd < len(t.listed) {
		node := &t.listed[t.nextEnd]
		if wire := t.src[node.refStart:node.refEnd]; bytes.HasPrefix(t.src[t.pos:], wire) {
			t.pos += len(wire)
			t.nextEnd++
			end.listed = node
			return nil
		}
	}
	return t.refObject(&end.ref)
}

// edgeFacts is what the pass has read of an edge of the graph.
type edgeFacts struct {
	src, dst           edgeEnd
	kind, label, sense quoted
	inverse            bool
	from, to           int64
	fromGap, toGap     int64
	via                viaFacts
}

// viaFacts is what the pass has read of what joined the two ends of an edge that keys made: set says there is one, and the rest are the strings that hold it, the second key of a pair among them.
type viaFacts struct {
	set                         bool
	kind, value, rule, strength quoted
	with                        bool
	withKind, withValue         quoted
}

// via reads what joined the two ends of an edge, or null, which is none. A statement that asked for no link has none to read: what the history says of a link it was not asked for is its fault.
func (t *translation) via(facts *viaFacts) error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	if t.call.link == nil {
		return envelopeBroken()
	}
	facts.set = true
	var order memberOrder
	return t.record(&order, func(name []byte) error { return t.viaMember(facts, name) })
}

// The names of the members of what joined two ends, which the object of a key and the object of what joined a link share.
const (
	memberKind  = "kind"
	memberValue = "value"
)

func (t *translation) viaMember(facts *viaFacts, name []byte) error {
	var err error
	switch string(name) {
	case memberKind:
		facts.kind, err = t.optionalString()
	case memberValue:
		facts.value, err = t.optionalString()
	case "rule":
		facts.rule, err = t.optionalString()
	case "strength":
		facts.strength, err = t.optionalString()
	case "with":
		return t.secondKey(facts)
	default:
		return t.skipMember(graphhistory.EnvelopeVia, name)
	}
	return err
}

// secondKey reads the second key of a link that a rule of a pair made, or null, which is none.
func (t *translation) secondKey(facts *viaFacts) error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	facts.with = true
	var order memberOrder
	return t.record(&order, func(name []byte) error {
		var err error
		switch string(name) {
		case memberKind:
			facts.withKind, err = t.optionalString()
		case memberValue:
			facts.withValue, err = t.optionalString()
		default:
			return t.skipMember(graphhistory.EnvelopeKey, name)
		}
		return err
	})
}

// Key values are checked by Key.Validate; the shorter text limit applies to names and tokens only.
func (t *translation) viaText(q quoted, limit int) (string, error) {
	decoded, err := t.boundedText(q, limit)
	if err != nil || len(decoded) == 0 || rejectsHandle(t.handles, decoded) {
		return "", envelopeBroken()
	}
	text := string(decoded)
	if limit != graphhistory.MaxKeyValueBytes && !graphhistory.ValidText(text) {
		return "", envelopeBroken()
	}
	return text, nil
}

// keyedVia holds what joined the two ends of an edge to the rules that the statement follows, and writes it as the host tells it: the rule must be one in force that the statement follows, and the edge must
// be what the rule says of the links it makes. A kind that the host stores as a hash is never told by its value.
func (t *translation) keyedVia(facts *edgeFacts, kind []byte, sense Sense) ([]byte, error) {
	l, v := t.call.link, &facts.via
	viaKind, err := t.viaText(v.kind, graphhistory.MaxNameBytes)
	if err != nil {
		return nil, err
	}
	value, err := t.viaText(v.value, graphhistory.MaxKeyValueBytes)
	if err != nil {
		return nil, err
	}
	ruleName, err := t.viaText(v.rule, graphhistory.MaxNameBytes)
	if err != nil {
		return nil, err
	}
	strength, err := t.viaText(v.strength, maxToken)
	if err != nil {
		return nil, err
	}
	rule := l.rules.byName[ruleName]
	if rule == nil || (graphhistory.Key{Kind: viaKind, Value: value, Relationship: ""}).Validate() != nil {
		return nil, envelopeBroken()
	}
	if ruleSense, _ := edgeSense(rule.Sense); rule.Kind != viaKind || string(rule.Strength) != strength || rule.Relationship != string(kind) || ruleSense != sense || (rule.Join == graphhistory.JoinPair) != v.with {
		return nil, envelopeBroken()
	}
	var with *graphhistory.LinkKey
	if v.with {
		withKind, withErr := t.viaText(v.withKind, graphhistory.MaxNameBytes)
		if withErr != nil {
			return nil, withErr
		}
		withValue, withErr := t.viaText(v.withValue, graphhistory.MaxKeyValueBytes)
		if withErr != nil {
			return nil, withErr
		}
		if withKind != rule.With || (graphhistory.Key{Kind: withKind, Value: withValue, Relationship: ""}).Validate() != nil {
			return nil, envelopeBroken()
		}
		with = &graphhistory.LinkKey{Kind: withKind, Value: withValue}
	}
	told, marshalErr := json.Marshal(l.viaOf(rule, value, with))
	if marshalErr != nil {
		return nil, envelopeBroken()
	}
	return told, nil
}

// Edges preceding their nodes, or needing a path to distinguish versions, must wait. Hold
// offsets in the source rather than tokenizing the list a second time.
func (t *translation) edgeList(nodesRead bool) error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	var order memberOrder
	return t.list(func() error {
		var facts edgeFacts
		err := t.record(&order, func(name []byte) error { return t.edgeMember(&facts, name) })
		if err != nil {
			return err
		}
		if nodesRead && t.versions == nil {
			return t.addEdge(&facts)
		}
		if facts.kind.end == 0 || facts.src.ref[refName].end == 0 || facts.dst.ref[refName].end == 0 {
			return envelopeBroken()
		}
		t.pending = append(t.pending, facts)
		return nil
	})
}

// A statement that asked for no links that keys make has none, so an edge that says what joined its ends is the history's fault; one that asked for them reads it (see [translation.via]).
func (t *translation) edgeMember(facts *edgeFacts, name []byte) error {
	var err error
	switch string(name) {
	case "id", "src", "dst":
		// The hub assigns its own positions from the references, not these IDs.
		return t.skip()
	case "type":
		facts.kind, err = t.optionalString()
	case "label":
		facts.label, err = t.optionalString()
	case "sense":
		facts.sense, err = t.optionalString()
	case "inverse":
		facts.inverse, err = t.boolean()
	case "via":
		return t.via(&facts.via)
	case "src_ref":
		return t.edgeRef(&facts.src)
	case "dst_ref":
		return t.edgeRef(&facts.dst)
	case "valid_from":
		facts.from, err = t.instant()
	case "valid_to":
		facts.to, err = t.instant()
	case "valid_from_gap":
		facts.fromGap, err = t.instant()
	case "valid_to_gap":
		facts.toGap, err = t.instant()
	default:
		return t.skipMember(graphhistory.EnvelopeEdge, name)
	}
	return err
}

// senseOf says in which sense a relationship reads: the one it names, which the history holds to say what its inverse says, or, when it names none, the one its inverse says.
func (t *translation) senseOf(facts *edgeFacts) (Sense, error) {
	if facts.sense.end == 0 {
		if facts.inverse {
			return SenseInverse, nil
		}
		return SenseForward, nil
	}
	text, err := t.boundedText(facts.sense, maxToken)
	if err != nil {
		return "", err
	}
	sense, valid := edgeSense(graphhistory.Sense(text))
	if !valid || facts.inverse != (sense == SenseInverse) {
		return "", envelopeBroken()
	}
	return sense, nil
}

// endAt is the position among the nodes of the resource that an end of a relationship names. A resource that the history did not list is named, admitted and written now, as a node that is only
// referred to, after the ones it listed, so that the positions that the rows name stay where they are.
func (t *translation) endAt(end *edgeEnd, edge *edgeFacts, other int) (int, error) {
	if end.listed != nil {
		return end.listed.first, nil
	}
	parts, err := t.partsOf(&end.ref)
	if err != nil {
		return 0, err
	}
	if at, listed := t.index[string(t.key)]; listed {
		if versions := t.versions[at]; versions != nil {
			at = t.versionAt(at, versions, edge, other)
		}
		return at, nil
	}
	// This end adds a node after we started writing edges. Move the edges
	// out of the way before extending the node list.
	if t.inlineEdges {
		t.edges = slices.Clone(t.edges)
		t.inlineEdges = false
	}
	at := t.nodeCount
	return at, t.nameNode(&parts, nil)
}

// A path gives exact positions. A standalone change names only a reference: choose the
// state at the edge's start, or the next state if it starts before the edge ends.
// With no such state the first occurrence still names the resource.
func (t *translation) versionAt(first int, versions *versionIndex, edge *edgeFacts, other int) int {
	if pair, ok := t.paths.hops[t.edgeCount]; ok {
		for _, at := range pair {
			if (at != other || pair[0] == pair[1]) && at < len(t.listed) && t.listed[at].first == first {
				return at
			}
		}
	}
	if edge.from == 0 && edge.to == 0 {
		return first
	}
	return versions.at(t.listed, first, edge)
}

func (v *versionIndex) at(listed []listedVersion, first int, edge *edgeFacts) int {
	// Build the ordered index only when a relationship actually needs it, once all
	// versions have arrived. A diff with many edges must not search the history per end.
	if v.starts == nil {
		v.starts = make([]int64, 0, len(v.byStart))
		for start := range v.byStart {
			v.starts = append(v.starts, start)
		}
		slices.Sort(v.starts)
	}
	i, exact := slices.BinarySearch(v.starts, edge.from)
	if !exact && i > 0 {
		previous := v.byStart[v.starts[i-1]]
		if end := listed[previous].to; end == 0 || edge.from < end {
			return previous
		}
	}
	if i < len(v.starts) && (edge.to == 0 || v.starts[i] < edge.to) {
		return v.byStart[v.starts[i]]
	}
	return first
}

// addEdge points an edge at the positions of its two ends, in the order its relationship reads, and writes it.
func (t *translation) addEdge(facts *edgeFacts) error {
	if facts.kind.end-facts.kind.start <= len(`""`) || !gapQualifies(facts.from, facts.fromGap) || !gapQualifies(facts.to, facts.toGap) {
		return envelopeBroken()
	}
	kind, err := t.boundedText(facts.kind, graphhistory.MaxNameBytes)
	if err != nil || !graphhistory.ValidText(string(kind)) || rejectsHandle(t.handles, kind) {
		return envelopeBroken()
	}
	label, err := t.labelValue(facts.label, graphhistory.MaxEdgeLabelBytes)
	if err != nil {
		return err
	}
	sense, err := t.senseOf(facts)
	if err != nil {
		return err
	}
	held, err := t.endAt(&facts.src, facts, -1)
	if err != nil {
		return err
	}
	target, err := t.endAt(&facts.dst, facts, held)
	if err != nil {
		return err
	}
	source, end := edgeEnds(sense, held, target)
	// If the rows came first and named no paths, no edge positions need to be retained.
	if t.rows == 0 || len(t.paths.hops) != 0 {
		t.edgePairs = append(t.edgePairs, pathPair(source, end))
	}
	t.edgeCount++
	if len(t.edges) > 0 {
		t.edges = append(t.edges, ',')
	} else {
		count := min(max(t.lastEdge, 0), len(t.src)/typicalEdgeBytes) + 1
		size := count * typicalEdgeBytes
		// startGraph reserved space for projected edges after the nodes.
		// Use it directly when it fits. If appending outgrows it, assemble
		// also needs a larger buffer and copies the edges from there.
		start := len(t.nodes) + len(edgesStart)
		if t.prefixed && cap(t.nodes)-start >= size {
			t.edges = t.nodes[start:start]
			t.inlineEdges = true
		} else {
			t.edges = make([]byte, 0, size)
		}
	}
	t.edges = strconv.AppendInt(append(t.edges, `{"source":`...), int64(source), decimal)
	t.edges = strconv.AppendInt(append(t.edges, `,"target":`...), int64(end), decimal)
	t.edges = appendQuoted(append(t.edges, `,"type":`...), kind)
	t.edges = appendQuoted(append(t.edges, `,"label":`...), label)
	t.edges = appendQuoted(append(t.edges, `,"sense":`...), string(sense))
	if facts.via.set {
		told, viaErr := t.keyedVia(facts, kind, sense)
		if viaErr != nil {
			return viaErr
		}
		t.edges = append(append(append(t.edges, `,"origin":`...), `"keys","via":`...), told...)
	} else {
		t.edges = append(t.edges, `,"origin":`...)
		t.edges = appendQuoted(t.edges, string(OriginStored))
	}
	t.edges = appendInstant(append(t.edges, `,"from":`...), facts.from)
	t.edges = appendInstant(append(t.edges, `,"to":`...), facts.to)
	t.edges = appendInstant(append(t.edges, `,"fromGap":`...), facts.fromGap)
	t.edges = appendInstant(append(t.edges, `,"toGap":`...), facts.toGap)
	t.edges = append(t.edges, '}')
	return nil
}

// graph reads the graph, or null, which is none: the nodes first, whichever order the history writes its members in, so that every end of a relationship is found among them or is a node
// that is only referred to.
func (t *translation) graph() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	nodesRead := false
	return t.object(func(name []byte) error {
		switch string(name) {
		case memberNodes:
			nodesRead = true
			return t.nodeList()
		case memberEdges:
			return t.edgeList(nodesRead)
		default:
			return t.skipMember(graphhistory.EnvelopeGraph, name)
		}
	})
}

// metaFacts is what the pass has read of the meta.
type metaFacts struct {
	asOf                                           int64
	live, complete, partial, limitReached, bounded bool
	// truncated and observed are how many bounds and how many populations the meta lists, and total how many populations it says there are, when it says.
	truncated, observed, total int
	hasTotal                   bool
	maxRows                    int
}

// metaObject reads the meta, or null, which says nothing, and writes it.
func (t *translation) metaObject() error {
	facts := metaFacts{asOf: 0, live: false, complete: false, partial: false, limitReached: false, bounded: false, truncated: 0, observed: 0, total: 0, hasTotal: false, maxRows: 0}
	t.truncated, t.cuts, t.unobserved = t.truncated[:0], t.cuts[:0], t.unobserved[:0]
	if t.at() == 'n' {
		if err := t.literal("null"); err != nil {
			return err
		}
	} else {
		err := t.object(func(name []byte) error { return t.metaMember(&facts, name) })
		if err != nil {
			return err
		}
	}
	if facts.hasTotal && facts.total < facts.observed {
		return envelopeBroken()
	}
	t.writeMeta(&facts)
	return nil
}

// metaMember reads a member of the meta that the pass reads, and skips one that it does not.
func (t *translation) metaMember(facts *metaFacts, name []byte) error {
	var err error
	switch string(name) {
	case "as_of":
		facts.asOf, err = t.instant()
	case "live":
		facts.live, err = t.boolean()
	case "complete":
		facts.complete, err = t.boolean()
	case "truncated":
		facts.truncated, err = t.causeList(&t.truncated)
	case "cuts":
		err = t.cutList()
	case "limit_reached":
		facts.limitReached, err = t.boolean()
	case "partial":
		facts.partial, err = t.boolean()
	case "unobserved":
		facts.observed, err = t.unobservedList()
	case "unobserved_total":
		facts.total, err = t.count()
		facts.hasTotal = true
	case "budgets":
		facts.maxRows, err = t.budgets()
	case "notices":
		if t.at() == 'n' {
			return t.literal("null")
		}
		return t.list(envelopeBroken)
	case "bounded_instants":
		facts.bounded, err = t.boolean()
	default:
		return t.skipMember(graphhistory.EnvelopeMeta, name)
	}
	return err
}

// budgets reads the bounds that the history applied, or null, and returns the one on rows, which is zero when it does not say.
func (t *translation) budgets() (int, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	maxRows := 0
	err := t.object(func(name []byte) error {
		if string(name) != "max_rows" {
			return t.skip()
		}
		var err error
		maxRows, err = t.count()
		return err
	})
	return maxRows, err
}

// isToken reports whether a text is a name of the history's own, such as the name of a bound or an operation: a few letters, digits and underscores.
func isToken(text []byte) bool {
	if len(text) == 0 || len(text) > maxToken {
		return false
	}
	for _, c := range text {
		if c != '_' && (c < '0' || c > '9') && (c|caseBit < 'a' || c|caseBit > 'z') {
			return false
		}
	}
	return true
}

// causeOf names a bound that cut an answer as the hub names one: the history writes the bound on the fan-out of a resource as "fan_out", and any other it names, which is a token, is told as it is.
func causeOf(name []byte) (Cause, bool) {
	switch string(name) {
	case "depth":
		return CauseDepth, true
	case string(CauseNodes):
		return CauseNodes, true
	case string(CauseEdges):
		return CauseEdges, true
	case "fan_out":
		return CauseFanOut, true
	case string(CauseRows):
		return CauseRows, true
	case "scan":
		return CauseScan, true
	}
	return Cause(name), isToken(name)
}

// causeList reads a list of the bounds that cut an answer, or null, and writes their names to the list, which it returns the length of.
func (t *translation) causeList(dst *[]byte) (int, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	count := 0
	err := t.list(func() error {
		q, err := t.str()
		if err != nil {
			return err
		}
		name, err := t.decoded(q)
		if err != nil {
			return err
		}
		cause, valid := causeOf(name)
		if !valid {
			return envelopeBroken()
		}
		if count > 0 {
			*dst = append(*dst, ',')
		}
		*dst = appendQuoted(*dst, cause)
		count++
		return nil
	})
	return count, err
}

// The members of a cut that the pass reads, as a bit each.
const (
	cutOp uint8 = 1 << iota
	cutCauses
	cutEffect
)

// cutList reads the bounds that stopped an operation of the statement, or null, and writes each as the hub tells it: the operation, the bounds and what they did. The words that the history
// says of a cut are its own and are not told.
func (t *translation) cutList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	return t.list(t.cut)
}

func (t *translation) cut() error {
	var op, effect []byte
	var seen uint8
	t.causes = t.causes[:0]
	err := t.object(func(name []byte) error {
		bit := cutBit(name)
		if bit == 0 {
			return t.skip()
		}
		if seen&bit != 0 {
			return envelopeBroken()
		}
		seen |= bit
		var err error
		switch bit {
		case cutOp:
			op, err = t.token()
		case cutCauses:
			_, err = t.causeList(&t.causes)
		default:
			effect, err = t.token()
		}
		return err
	})
	if err != nil {
		return err
	}
	if seen != cutOp|cutCauses|cutEffect || string(effect) != string(CutIncomplete) && string(effect) != string(CutBound) {
		return envelopeBroken()
	}
	if len(t.cuts) > 0 {
		t.cuts = append(t.cuts, ',')
	}
	t.cuts = append(appendQuoted(append(t.cuts, `{"op":`...), op), `,"causes":[`...)
	t.cuts = append(append(t.cuts, t.causes...), `],"effect":`...)
	t.cuts = append(appendQuoted(t.cuts, effect), '}')
	return nil
}

// cutBit says which member of a cut a name is, and is zero for a member that the pass does not read: the words of a cut are the history's own.
func cutBit(name []byte) uint8 {
	switch string(name) {
	case "op":
		return cutOp
	case "causes":
		return cutCauses
	case "effect":
		return cutEffect
	}
	return 0
}

// token reads a string that is a name of the history's own.
func (t *translation) token() ([]byte, error) {
	q, err := t.str()
	if err != nil {
		return nil, err
	}
	name, err := t.boundedText(q, maxToken)
	if err != nil {
		return nil, err
	}
	if !isToken(name) || rejectsHandle(t.handles, name) {
		return nil, envelopeBroken()
	}
	return name, nil
}

// unobservedList reads the populations that the answer says were not observed, or null, names the connection of each, and writes them. It returns how many.
func (t *translation) unobservedList() (int, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	count := 0
	err := t.list(func() error {
		var fields refSlots
		if t.at() != '{' {
			return envelopeBroken()
		}
		if err := t.refObject(&fields); err != nil {
			return err
		}
		environment, err := t.refText(&fields, refEnv)
		if err != nil {
			return err
		}
		kind, err := t.refText(&fields, refKind)
		if err != nil {
			return err
		}
		scope, err := t.refText(&fields, refScope)
		if err != nil {
			return err
		}
		if len(environment) == 0 || len(kind) == 0 {
			return envelopeBroken()
		}
		pop := graphhistory.Population{Environment: graphhistory.Environment(environment), Type: string(kind), Scope: string(scope)}
		if !t.within(graphhistory.Ref{Environment: pop.Environment, Type: pop.Type, Scope: pop.Scope, Name: ""}) {
			return envelopeBroken()
		}
		population, err := t.call.populationOf(pop)
		if err != nil {
			return err
		}
		if count > 0 {
			t.unobserved = append(t.unobserved, ',')
		}
		t.unobserved = appendPopulation(t.unobserved, population)
		count++
		return nil
	})
	return count, err
}

// writeMeta writes the meta as the hub tells it. It is complete only when nothing says otherwise: the history's word is never more than what the rest of the meta says.
func (t *translation) writeMeta(facts *metaFacts) {
	total := facts.total
	if !facts.hasTotal {
		total = facts.observed
	}
	complete := statementComplete(facts.complete, facts.partial, facts.truncated, len(t.cuts), total)
	out := t.meta[:0]
	out = append(out, `{"asOf":`...)
	out = appendInstant(out, facts.asOf)
	out = strconv.AppendBool(append(out, `,"live":`...), facts.live)
	out = strconv.AppendBool(append(out, `,"complete":`...), complete)
	out = append(append(append(out, `,"truncated":[`...), t.truncated...), `],"cuts":[`...)
	out = append(append(out, t.cuts...), `],"limitReached":`...)
	out = strconv.AppendBool(out, facts.limitReached)
	out = strconv.AppendBool(append(out, `,"partial":`...), facts.partial)
	out = append(append(append(out, `,"unobserved":[`...), t.unobserved...), `],"unobservedTotal":`...)
	out = strconv.AppendInt(out, int64(total), decimal)
	out = strconv.AppendInt(append(out, `,"maxRows":`...), int64(facts.maxRows), decimal)
	out = strconv.AppendBool(append(out, `,"boundedInstants":`...), facts.bounded)
	out = append(out, '}')
	t.meta = out
	t.metaWritten = true
}
