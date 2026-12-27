package graphhistorytest

// CutKind is how many resources of a type a [CutCase] links to its root, and how many of them the answer keeps.
type CutKind struct {
	Type string
	// Down says that the walk down reaches them, and not the walk up.
	Down       bool
	Have, Kept int
	// Edges is how many edges tie each of them to the root: one when it is zero.
	Edges int
}

// CutCase is a neighbourhood of one level in each direction with more resources than it may hold (see [graphhistory.ShareFarEnds] and [graphhistory.ShareNodes]). Every walk of a graph answers the cases alike: the one of a history and the host's own of
// what is not recorded.
type CutCase struct {
	Name string
	// MaxNodes counts the root too.
	MaxNodes int
	Kinds    []CutKind
}

// The kinds of the cases, in the order an answer has them.
const (
	alphas = "alphas"
	betas  = "betas"
	gammas = "gammas"
)

// CutCases are the cases of the cut.
func CutCases() []CutCase {
	return []CutCase{
		{"a kind with one is there beside two with many", 10, []CutKind{{alphas, false, 20, 4, 0}, {betas, false, 19, 4, 0}, {gammas, false, 1, 1, 0}}},
		{"what a small kind leaves is shared again", 12, []CutKind{{alphas, false, 9, 5, 0}, {betas, false, 2, 2, 0}, {gammas, false, 4, 4, 0}}},
		{"what does not divide goes to the first kinds", 9, []CutKind{{alphas, false, 9, 3, 0}, {betas, false, 9, 3, 0}, {gammas, false, 9, 2, 0}}},
		{"with less room than kinds the first are there", 3, []CutKind{{alphas, false, 3, 1, 0}, {betas, false, 3, 1, 0}, {gammas, false, 3, 0, 0}}},
		{"one direction does not hide the other", 7, []CutKind{{alphas, true, 8, 5, 0}, {gammas, false, 1, 1, 0}}},
		{"several edges to one resource take the room of one", 10, []CutKind{{alphas, false, 12, 5, 0}, {betas, false, 4, 4, 3}}},
		{"more links than an answer holds leave no resource without one", 250, []CutKind{{alphas, false, 512, 124, 5}, {betas, false, 511, 124, 5}, {gammas, false, 1, 1, 0}}},
		{"a level that fits is whole", 5, []CutKind{{alphas, false, 3, 3, 0}, {betas, false, 1, 1, 0}}},
	}
}
