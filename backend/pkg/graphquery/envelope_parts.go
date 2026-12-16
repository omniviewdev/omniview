package graphquery

import (
	"bytes"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The graph and the meta of an envelope, read and written in the hub's terms (see [call.envelopeOf]).

// The members of a node that the pass reads, as a bit each.
const (
	nodeRefBit uint8 = 1 << iota
	nodeLabelsBit
	nodeWithheldBit
	nodeFromBit
	nodeToBit
	nodeFromGapBit
	nodeToGapBit
	nodeAttrsBit
)

// nodeFacts is what the pass has read of a node of the graph that the history listed.
type nodeFacts struct {
	ref refSlots
	// from, to, fromGap and toGap are instants as microseconds since the epoch, zero for one that the node does not give.
	from, to, fromGap, toGap int64
}

// nodeBit says which member of a node a name is, and is zero for a member that the pass does not read.
func nodeBit(name []byte) uint8 {
	switch string(name) {
	case "ref":
		return nodeRefBit
	case "labels":
		return nodeLabelsBit
	case "withheld_labels":
		return nodeWithheldBit
	case "valid_from":
		return nodeFromBit
	case "valid_to":
		return nodeToBit
	case "valid_from_gap":
		return nodeFromGapBit
	case "valid_to_gap":
		return nodeToGapBit
	case "attrs":
		return nodeAttrsBit
	}
	return 0
}

// nodeList reads the nodes of the graph, or null, which is none.
func (t *translation) nodeList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	return t.list(t.node)
}

// node reads a node of the graph, names it, and writes it.
func (t *translation) node() error {
	var facts nodeFacts
	t.labels, t.withheld, t.attrs = t.labels[:0], t.withheld[:0], t.attrs[:0]
	var seen uint8
	err := t.members(graphhistory.EnvelopeNode, true, func(name []byte) error { return t.nodeMember(&facts, &seen, name) })
	if err != nil {
		return err
	}
	return t.addNode(&facts)
}

// nodeMember reads a member of a node that the pass reads, and skips one that it does not.
func (t *translation) nodeMember(facts *nodeFacts, seen *uint8, name []byte) error {
	bit := nodeBit(name)
	if bit == 0 {
		return t.skip()
	}
	if *seen&bit != 0 {
		return envelopeBroken()
	}
	*seen |= bit
	var err error
	switch bit {
	case nodeRefBit:
		return t.refObject(&facts.ref)
	case nodeLabelsBit:
		return t.labelMap()
	case nodeWithheldBit:
		return t.withheldList()
	case nodeAttrsBit:
		return t.attributes()
	case nodeFromBit:
		facts.from, err = t.instant()
	case nodeToBit:
		facts.to, err = t.instant()
	case nodeFromGapBit:
		facts.fromGap, err = t.instant()
	default:
		facts.toGap, err = t.instant()
	}
	return err
}

// labelMap reads the labels of a node, or null, which is none, and writes them in order of their names, as a map of them is written. A label that is named twice, or whose value is not
// text, fails the call.
func (t *translation) labelMap() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	t.pairs = t.pairs[:0]
	err := t.members(graphhistory.EnvelopeRoot, false, func(key []byte) error {
		value, err := t.str()
		if err != nil {
			return err
		}
		for _, earlier := range t.pairs {
			if bytes.Equal(earlier.key, key) {
				return envelopeBroken()
			}
		}
		t.pairs = append(t.pairs, labelPair{key: key, value: value})
		return nil
	})
	if err != nil {
		return err
	}
	slices.SortFunc(t.pairs, func(a, b labelPair) int { return bytes.Compare(a.key, b.key) })
	t.labels = append(t.labels, '{')
	for i, pair := range t.pairs {
		if i > 0 {
			t.labels = append(t.labels, ',')
		}
		t.labels = append(appendQuoted(t.labels, pair.key), ':')
		if t.labels, err = t.appendText(t.labels, pair.value); err != nil {
			return err
		}
	}
	t.labels = append(t.labels, '}')
	return nil
}

// withheldList reads the keys of the labels that the history records by name only, or null, which is none.
func (t *translation) withheldList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	t.withheld = append(t.withheld, '[')
	err := t.list(func() error {
		key, err := t.str()
		if err != nil {
			return err
		}
		if len(t.withheld) > 1 {
			t.withheld = append(t.withheld, ',')
		}
		t.withheld, err = t.appendText(t.withheld, key)
		return err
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
	saved := t.out
	t.out = t.attrs
	err := t.copyValue(false)
	t.attrs, t.out = t.out, saved
	return err
}

// gapQualifies reports whether the gap of an instant is a gap that the seam says: none, or the start of a gap that falls no later than an instant that is given.
func gapQualifies(at, gap int64) bool { return gap == 0 || at != 0 && gap <= at }

// addNode names a node that the history listed, admits it, and writes it. The graph holds a node once: a reference that it lists twice is the history's fault.
func (t *translation) addNode(facts *nodeFacts) error {
	parts, err := t.partsOf(&facts.ref)
	if err != nil {
		return err
	}
	ref, err := t.resourceRef(&parts)
	if err != nil {
		return err
	}
	if _, listed := t.index[string(t.key)]; listed || !gapQualifies(facts.from, facts.fromGap) || !gapQualifies(facts.to, facts.toGap) {
		return envelopeBroken()
	}
	resource, err := t.call.resourceOf(t.ctx, ref, "")
	if err != nil {
		return err
	}
	t.index[string(t.key)] = t.nodeCount
	t.nodeCount++
	t.appendNode(&resource, facts)
	return nil
}

// appendNode writes a node of the graph: one that the history listed, or, with no facts, one that only a relationship refers to.
func (t *translation) appendNode(resource *Resource, facts *nodeFacts) {
	if len(t.nodes) > 0 {
		t.nodes = append(t.nodes, ',')
	}
	t.nodes = append(t.nodes, `{"resource":`...)
	t.nodes = appendResource(t.nodes, resource)
	var from, to, fromGap, toGap int64
	var labels, withheld, attrs []byte
	if facts != nil {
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

// The members of an edge that the pass reads, as a bit each.
const (
	edgeTypeBit uint16 = 1 << iota
	edgeLabelBit
	edgeSenseBit
	edgeInverseBit
	edgeViaBit
	edgeSrcBit
	edgeDstBit
	edgeFromBit
	edgeToBit
	edgeFromGapBit
	edgeToGapBit
)

// edgeFacts is what the pass has read of an edge of the graph.
type edgeFacts struct {
	src, dst           refSlots
	kind, label, sense quoted
	inverse            bool
	from, to           int64
	fromGap, toGap     int64
}

// edgeBit says which member of an edge a name is, and is zero for a member that the pass does not read.
func edgeBit(name []byte) uint16 {
	switch string(name) {
	case "type":
		return edgeTypeBit
	case "label":
		return edgeLabelBit
	case "sense":
		return edgeSenseBit
	case "inverse":
		return edgeInverseBit
	case "via":
		return edgeViaBit
	case "src_ref":
		return edgeSrcBit
	case "dst_ref":
		return edgeDstBit
	case "valid_from":
		return edgeFromBit
	case "valid_to":
		return edgeToBit
	case "valid_from_gap":
		return edgeFromGapBit
	case "valid_to_gap":
		return edgeToGapBit
	}
	return 0
}

// edgeList reads the edges of the graph, or null, which is none.
func (t *translation) edgeList() error {
	if t.at() == 'n' {
		return t.literal("null")
	}
	return t.list(t.edge)
}

// edge reads an edge of the graph, points it at its nodes, and writes it.
func (t *translation) edge() error {
	var facts edgeFacts
	var seen uint16
	err := t.members(graphhistory.EnvelopeEdge, true, func(name []byte) error { return t.edgeMember(&facts, &seen, name) })
	if err != nil {
		return err
	}
	return t.addEdge(&facts)
}

// edgeMember reads a member of an edge that the pass reads, and skips one that it does not. A statement asks for no links that keys make (see [StatementRequest]), so an edge that says what joined
// its ends is the history's fault.
func (t *translation) edgeMember(facts *edgeFacts, seen *uint16, name []byte) error {
	bit := edgeBit(name)
	if bit == 0 {
		return t.skip()
	}
	if *seen&bit != 0 {
		return envelopeBroken()
	}
	*seen |= bit
	var err error
	switch bit {
	case edgeTypeBit:
		facts.kind, err = t.optionalString()
	case edgeLabelBit:
		facts.label, err = t.optionalString()
	case edgeSenseBit:
		facts.sense, err = t.optionalString()
	case edgeInverseBit:
		facts.inverse, err = t.boolean()
	case edgeViaBit:
		if t.at() != 'n' {
			return envelopeBroken()
		}
		return t.literal("null")
	case edgeSrcBit:
		return t.refObject(&facts.src)
	case edgeDstBit:
		return t.refObject(&facts.dst)
	case edgeFromBit:
		facts.from, err = t.instant()
	case edgeToBit:
		facts.to, err = t.instant()
	case edgeFromGapBit:
		facts.fromGap, err = t.instant()
	default:
		facts.toGap, err = t.instant()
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
	text, err := t.decoded(facts.sense)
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
func (t *translation) endAt(fields *refSlots) (int, error) {
	parts, err := t.partsOf(fields)
	if err != nil {
		return 0, err
	}
	if at, listed := t.index[string(t.key)]; listed {
		return at, nil
	}
	ref, err := t.resourceRef(&parts)
	if err != nil {
		return 0, err
	}
	resource, err := t.call.resourceOf(t.ctx, ref, "")
	if err != nil {
		return 0, err
	}
	at := t.nodeCount
	t.index[string(t.key)] = at
	t.nodeCount++
	t.appendNode(&resource, nil)
	return at, nil
}

// addEdge points an edge at the positions of its two ends, in the order its relationship reads, and writes it.
func (t *translation) addEdge(facts *edgeFacts) error {
	if facts.kind.end-facts.kind.start <= len(`""`) || !gapQualifies(facts.from, facts.fromGap) || !gapQualifies(facts.to, facts.toGap) {
		return envelopeBroken()
	}
	sense, err := t.senseOf(facts)
	if err != nil {
		return err
	}
	held, err := t.endAt(&facts.src)
	if err != nil {
		return err
	}
	target, err := t.endAt(&facts.dst)
	if err != nil {
		return err
	}
	source, end := edgeEnds(sense, held, target)
	if len(t.edges) > 0 {
		t.edges = append(t.edges, ',')
	}
	t.edges = strconv.AppendInt(append(t.edges, `{"source":`...), int64(source), decimal)
	t.edges = strconv.AppendInt(append(t.edges, `,"target":`...), int64(end), decimal)
	t.edges = append(t.edges, `,"type":`...)
	if t.edges, err = t.appendText(t.edges, facts.kind); err != nil {
		return err
	}
	t.edges = append(t.edges, `,"label":`...)
	if t.edges, err = t.appendText(t.edges, facts.label); err != nil {
		return err
	}
	t.edges = appendQuoted(append(t.edges, `,"sense":`...), string(sense))
	t.edges = append(t.edges, `,"origin":`...)
	t.edges = appendQuoted(t.edges, string(OriginStored))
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
	var seen uint8
	pending := -1
	err := t.members(graphhistory.EnvelopeGraph, true, func(name []byte) error {
		switch string(name) {
		case "nodes":
			if seen&1 != 0 {
				return envelopeBroken()
			}
			seen |= 1
			if err := t.nodeList(); err != nil {
				return err
			}
			if pending < 0 {
				return nil
			}
			at := pending
			pending = -1
			return t.edgesAt(at)
		case "edges":
			if seen&2 != 0 {
				return envelopeBroken()
			}
			seen |= 2
			if seen&1 == 0 {
				pending = t.pos
				return t.skip()
			}
			return t.edgeList()
		}
		return t.skip()
	})
	if err != nil || pending < 0 {
		return err
	}
	return t.edgesAt(pending)
}

// edgesAt reads the edges that lie at a position, and goes back to where it was.
func (t *translation) edgesAt(at int) error {
	back := t.pos
	t.pos = at
	err := t.edgeList()
	t.pos = back
	return err
}

// The members of a meta that the pass reads, as a bit each.
const (
	metaAsOf uint16 = 1 << iota
	metaLive
	metaComplete
	metaTruncated
	metaCuts
	metaLimit
	metaPartial
	metaUnobserved
	metaTotal
	metaBudgets
	metaBounded
)

// metaFacts is what the pass has read of the meta.
type metaFacts struct {
	asOf                                           int64
	live, complete, partial, limitReached, bounded bool
	// truncated and observed are how many bounds and how many populations the meta lists, and total how many populations it says there are, when it says.
	truncated, observed, total int
	hasTotal                   bool
	maxRows                    int
}

// metaBit says which member of a meta a name is, and is zero for a member that the pass does not read: the notices are the history's words and are never told.
func metaBit(name []byte) uint16 {
	switch string(name) {
	case "as_of":
		return metaAsOf
	case "live":
		return metaLive
	case "complete":
		return metaComplete
	case "truncated":
		return metaTruncated
	case "cuts":
		return metaCuts
	case "limit_reached":
		return metaLimit
	case "partial":
		return metaPartial
	case "unobserved":
		return metaUnobserved
	case "unobserved_total":
		return metaTotal
	case "budgets":
		return metaBudgets
	case "bounded_instants":
		return metaBounded
	}
	return 0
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
		var seen uint16
		err := t.members(graphhistory.EnvelopeMeta, true, func(name []byte) error { return t.metaMember(&facts, &seen, name) })
		if err != nil {
			return err
		}
	}
	t.writeMeta(&facts)
	return nil
}

// metaMember reads a member of the meta that the pass reads, and skips one that it does not.
func (t *translation) metaMember(facts *metaFacts, seen *uint16, name []byte) error {
	bit := metaBit(name)
	if bit == 0 {
		return t.skip()
	}
	if *seen&bit != 0 {
		return envelopeBroken()
	}
	*seen |= bit
	var err error
	switch bit {
	case metaAsOf:
		facts.asOf, err = t.instant()
	case metaLive:
		facts.live, err = t.boolean()
	case metaComplete:
		facts.complete, err = t.boolean()
	case metaTruncated:
		facts.truncated, err = t.causeList(&t.truncated)
	case metaCuts:
		err = t.cutList()
	case metaLimit:
		facts.limitReached, err = t.boolean()
	case metaPartial:
		facts.partial, err = t.boolean()
	case metaUnobserved:
		facts.observed, err = t.unobservedList()
	case metaTotal:
		facts.total, err = t.count()
		facts.hasTotal = true
	case metaBudgets:
		facts.maxRows, err = t.budgets()
	default:
		facts.bounded, err = t.boolean()
	}
	return err
}

// budgets reads the bounds that the history applied, or null, and returns the one on rows, which is zero when it does not say.
func (t *translation) budgets() (int, error) {
	if t.at() == 'n' {
		return 0, t.literal("null")
	}
	maxRows := 0
	err := t.members(graphhistory.EnvelopeRoot, false, func(name []byte) error {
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
	case "nodes":
		return CauseNodes, true
	case "edges":
		return CauseEdges, true
	case "fan_out":
		return CauseFanOut, true
	case "rows":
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
	err := t.members(graphhistory.EnvelopeRoot, false, func(name []byte) error {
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
	name, err := t.decoded(q)
	if err != nil {
		return nil, err
	}
	if !isToken(name) {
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
		environment, err := t.field(fields[refEnv])
		if err != nil {
			return err
		}
		kind, err := t.field(fields[refKind])
		if err != nil {
			return err
		}
		scope, err := t.field(fields[refScope])
		if err != nil {
			return err
		}
		if len(environment) == 0 || len(kind) == 0 {
			return envelopeBroken()
		}
		population, err := t.call.populationOf(graphhistory.Population{Environment: graphhistory.Environment(environment), Type: string(kind), Scope: string(scope)})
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
	complete := facts.complete && facts.truncated == 0 && !facts.partial && facts.observed == 0
	total := facts.total
	if !facts.hasTotal {
		total = facts.observed
	}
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
