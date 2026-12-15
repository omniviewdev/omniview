package graphextract

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// originHashBytes is how many bytes of the hash of a declaration its origin keeps.
const originHashBytes = 6

// Reads reports whether the extractor reads a declaration: it names a method of the vocabulary and a path in the body of
// the resource that declares it. A declaration that leaves resolution to its plugin has no extractor, and is not read.
func Reads(d resourcev2.RelationshipDescriptor) bool {
	return d.Extractor != nil && d.Extractor.Method.Valid() && d.Extractor.FieldPath != ""
}

// Records reports whether the edges a declaration makes are held by the resource that declares it, which is where the
// extractor finds them: it reads the declaration, and the declaring end is the end that records the relationship (see
// [resourcev2.RelationshipDescriptor.HeldBySource]). A declaration of the other end is read by the declaration of the end
// that holds the relationship, if its plugin makes one.
func Records(d resourcev2.RelationshipDescriptor) bool {
	return Reads(d) && d.HeldBySource()
}

// SenseOf is the sense of the edges that a declaration, or a derived link, of this direction makes: an outgoing one reads from
// the resource that holds the edge to its target, an incoming one from the target to the holder, and a symmetric one both ways.
func SenseOf(direction resourcev2.EdgeDirection) graphhistory.Sense {
	switch direction {
	case resourcev2.EdgeIncoming:
		return graphhistory.SenseInverse
	case resourcev2.EdgeSymmetric:
		return graphhistory.SenseSymmetric
	case resourcev2.EdgeOutgoing:
		return graphhistory.SenseForward
	}
	return graphhistory.SenseForward
}

// Origin identifies a declaration by what it reads and where it points, so that dropping it closes exactly its edges. The
// text of an origin is recorded in a history: what a declaration is, for this, is never changed for a declaration that
// already has an origin, or the edges it made would never close.
func Origin(d resourcev2.RelationshipDescriptor) string {
	parts := make([]string, 0, 5+len(d.TargetScope)+len(d.ScopeExtractors))
	parts = append(parts, string(d.Type), d.TargetType, string(d.Direction), d.Extractor.FieldPath)
	if d.Extractor.Method != resourcev2.MethodFieldPath {
		parts = append(parts, string(d.Extractor.Method))
	}
	for _, entry := range d.TargetScope {
		parts = append(parts, entry.Dimension+"="+entry.Value)
	}
	for _, extractor := range d.ScopeExtractors {
		parts = append(parts, extractor.Dimension+":"+extractor.FieldPath)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return string(d.Type) + ":" + hex.EncodeToString(sum[:originHashBytes])
}

// LinkOrigin is the origin of the edges that the derived links of one relation make.
func LinkOrigin(relation string) string {
	return "link:" + relation
}

// Label returns the label a declaration gives its edges as the history can hold it: at most the bound of a label of an
// edge, and none when it is not valid text or holds a control character ([graphhistory.ValidLabelValue]), which the words a
// person reads for an edge never need.
func Label(text string) string {
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return ""
	}
	if len(text) > graphhistory.MaxEdgeLabelBytes {
		cut := graphhistory.MaxEdgeLabelBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	if !graphhistory.ValidLabelValue(text) {
		return ""
	}
	return text
}

// Rule is a declaration that the extractor reads, with what its edges are made of: it is compiled once, when the plan of a
// connection is made, and read for every member of the type that declares it.
type Rule struct {
	Descriptor resourcev2.RelationshipDescriptor
	// Origin identifies the declaration (see [Origin]).
	Origin string
	// Sense is the sense of its edges.
	Sense graphhistory.Sense
	// Label is the words a person reads for its edges, as the history holds them.
	Label string
	// Target is the type its edges point at.
	Target string
	// Identity is the sorted identity dimensions of the target type: the scope of a target names exactly these.
	Identity []string
}

// NewRule compiles a declaration that [Records] says is read. identity is the sorted identity dimensions of the type it
// points at.
func NewRule(d resourcev2.RelationshipDescriptor, identity []string) Rule {
	return Rule{Descriptor: d, Origin: Origin(d), Sense: SenseOf(d.Direction), Label: Label(d.Label), Target: d.TargetType, Identity: identity}
}

// Selecting reports whether the rule selects its targets by labels, and does not name them.
func (r *Rule) Selecting() bool {
	return r.Descriptor.Extractor.Method != resourcev2.MethodFieldPath
}
