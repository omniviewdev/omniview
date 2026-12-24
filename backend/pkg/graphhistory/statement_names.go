package graphhistory

import "bytes"

// The names of the members of the envelope of a statement are exact. The host decodes the envelope with encoding/json, which matches the name of a member to a field without
// regard to case, and by Unicode folding (the long s is an s, the sign of the kelvin a k); the window reads the envelope as a map, and matches a name exactly. An envelope that
// spells the name of a member that the host reads in another case is read by the two as two different things: the host reads the member it checked, and the window draws the
// one that it did not, or draws nothing of it. So an object of the envelope that the host reads names the members that the host reads exactly as the seam writes them,
// and an object that names one in another case is refused. The scan of the envelope (see [exactEnvelope]) holds every envelope to it, and so does the translation of the hub, over the
// objects it reads, with the same table.

// EnvelopeObject is an object of the envelope of a statement of which the host reads members by their names.
type EnvelopeObject uint8

// The objects of the envelope of which the host reads members by their names. They are declared together, in one block of one file, as the other sets of words of this package are.
const (
	// EnvelopeRoot is the envelope itself: its version, its columns, its rows, its graph and its meta.
	EnvelopeRoot EnvelopeObject = iota
	// EnvelopeColumn is a column: its name and its type.
	EnvelopeColumn
	// EnvelopeGraph is the graph: its nodes and its edges.
	EnvelopeGraph
	// EnvelopeMeta is the meta: the populations that the answer says were not observed, and its notices, which are none.
	EnvelopeMeta
	// EnvelopeNode is a node of the graph.
	EnvelopeNode
	// EnvelopeEdge is an edge of the graph.
	EnvelopeEdge
	// EnvelopeRef is a reference to a resource or to a population: the "ref" of a node, the two ends of an edge and a population that was not observed.
	EnvelopeRef
	// EnvelopeVia is what joined the two ends of an edge that keys made.
	EnvelopeVia
	// EnvelopeKey is the second key that a relationship rests on, when a rule of a pair of keys made it: the "with" of what joined its ends.
	EnvelopeKey
)

// readNames are the members of each object of the envelope that the host reads, by the names the seam writes them. A member that the host does not read, such as the "attrs" of a node,
// has no place here: the host checks nothing of it, so that nothing can be read of it in two ways. A test holds each list to the fields that the host decodes the object into.
//
//nolint:gochecknoglobals // A table of names that nothing writes.
var readNames = [...][]string{
	EnvelopeRoot:   {"version", "columns", "rows", "graph", "meta"},
	EnvelopeColumn: {"name", "type"},
	EnvelopeGraph:  {"nodes", "edges"},
	EnvelopeMeta:   {"unobserved", "notices"},
	EnvelopeNode:   {"ref", "labels", "withheld_labels", "valid_from", "valid_to", "valid_from_gap", "valid_to_gap"},
	EnvelopeEdge:   {"label", "inverse", "sense", "via", "src_ref", "dst_ref", "valid_from", "valid_to", "valid_from_gap", "valid_to_gap"},
	EnvelopeRef:    {"env", "kind", "scope", "name"},
	EnvelopeVia:    {"kind", "value", "rule", "strength", "with"},
	EnvelopeKey:    {"kind", "value"},
}

// MisspellsMember reports whether a member of an object of the envelope is named as one of the members that the host reads of the object, in another spelling than the seam
// writes it: it is the same name when case is folded as encoding/json folds it, and it is not the name. name is the name of the member with its escapes undone. A member that is
// named exactly, and one that is none of the names the host reads, are not misspelt.
func (o EnvelopeObject) MisspellsMember(name []byte) bool {
	known := readNames[o]
	for _, exact := range known {
		if string(name) == exact {
			return false
		}
	}
	ascii := isASCII(name)
	for _, folded := range known {
		if ascii {
			if len(name) == len(folded) && foldsASCII(name, folded) {
				return true
			}
		} else if bytes.EqualFold(name, []byte(folded)) {
			return true
		}
	}
	return false
}

// isASCII reports whether a text holds nothing but ASCII, whose letters fold to ASCII letters alone and only by the case bit.
func isASCII(text []byte) bool {
	for _, c := range text {
		if c >= asciiLimit {
			return false
		}
	}
	return true
}

// asciiLimit is the first byte that is no ASCII character.
const asciiLimit = 0x80

// foldsASCII reports whether two texts of one length, spelt in ASCII, are the same without regard to case.
func foldsASCII[T ~string | ~[]byte](a []byte, b T) bool {
	for i := range a {
		if different := a[i] ^ b[i]; different != 0 && (different != caseBit || !isASCIILetter(a[i])) {
			return false
		}
	}
	return true
}

// caseBit is the bit by which the capital and the small form of an ASCII letter differ.
const caseBit = 'a' - 'A'

func isASCIILetter(c byte) bool { return 'a' <= c|caseBit && c|caseBit <= 'z' }
