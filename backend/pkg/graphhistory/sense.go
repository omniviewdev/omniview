package graphhistory

// Sense says which way a relationship reads between the two ends of an edge, or of a link that keys made. It is part of what an edge is (see [Edge]) and
// every read that returns one returns it, so that a window never has to guess which end an "owns" reads from.
//
// The three are declared together, in one block of one file, as the reasons of [Reason] are.
type Sense string

// The senses of a relationship. An edge is stored once, from the resource that holds it to its target, whichever the sense: the sense says how it reads.
const (
	// SenseForward says that the relationship reads from the resource that holds the edge to its target: "uses", which the resource that uses holds. For a
	// link that keys made it reads from the resource that refers to the resource that holds the value.
	SenseForward Sense = "forward"
	// SenseInverse says that the relationship reads from the target to the resource that holds the edge: "owns", which the owned resource holds and which
	// reads from its owner. For a link that keys made it reads from the resource that holds the value to the one that refers to it.
	SenseInverse Sense = "inverse"
	// SenseSymmetric says that the relationship reads both ways, each end related to the other alike: "peers", "same_resource". It has no end that it reads from,
	// so a walk crosses it from either end, in either direction: Up and Down of a neighbourhood and of the reads that follow one, and [PathDown] of a path.
	SenseSymmetric Sense = "symmetric"
)

// Valid reports whether the text is a sense.
func (s Sense) Valid() bool { return s == SenseForward || s == SenseInverse || s == SenseSymmetric }
