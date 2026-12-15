package graphhistorytest

// LinkJoin says which join a link case runs against. The hub joins the live ends from the live key index, and the store joins the recorded ends
// from key intervals; some cases run against both, and one joins a recorded end to a live end.
type LinkJoin string

const (
	JoinHub   LinkJoin = "hub"
	JoinStore LinkJoin = "store"
	JoinBoth  LinkJoin = "both"
)

// LinkCase is one case of the conformance of links: the cases that the links plan lists for `linktest`, which graph G5b builds as an SDK package
// (this is not that package, which does not exist yet). Each case says what turns it on.
//
// A case is covered when the sentences of the seam kit say all of it, and pending when something is still to be built: Phase names the phase
// that turns it on. A case that the kit says the store half of keeps both: Sentences names what covers the store, and Phase the hub join.
type LinkCase struct {
	// Name is the case in the words of the links plan.
	Name string
	// Join is the join that the case runs against.
	Join LinkJoin
	// Phase is the phase that turns the case on, and none for a case that Sentences covers whole.
	Phase string
	// Sentences are the names of the sentences of the seam kit that cover the case, as [Sentences] lists them.
	Sentences []string
	// Plan says where in the links plan the case comes from.
	Plan string
}

// The sentences of the seam kit that the cases name and that only the seam v2 branch of graph G3 has so far. They are read from its working tree
// of Dec 14. Once G3 PR 1 merges the kit has them, a case that names one is covered by it, and the test says so: if the kit then lacks one of them,
// PR 1 renamed it, and this list is changed with the rename.
//
//nolint:gochecknoglobals // read-only table data
var seamV2Sentences = []string{
	sentenceLinkLasts, sentenceKeysEnd, sentenceRuleJoins, sentenceRuleEvidence, sentenceRuleSense,
}

const (
	sentenceLinkLasts    = "keys: a link lasts while both of its keys are carried"
	sentenceKeysEnd      = "keys: a resource that is recreated or removed ends its keys, and the links they made"
	sentenceRuleJoins    = "rules: a link is made by a rule, between a reference and a holder of the same kind and value"
	sentenceRuleEvidence = "rules: a link says what made it: the kind, the value, the rule and its strength"
	sentenceRuleSense    = "rules: a rule gives the link it makes the sense it names"

	// The phases that turn cases on. G5b builds the key link rules, the live key index and both joins; G3 PR 2 is the store layout of graph-store.
	phaseG5b  = "G5b"
	phaseG3P2 = "G3 PR 2"
	phaseL5   = "L5"
	phaseL9   = "L9"
	planRow   = "Tests, `linktest` row"
)

// LinkCases lists every case of the plan, each covered by a sentence of the kit or pending a phase.
func LinkCases() []LinkCase {
	return []LinkCase{
		{
			Name: "either end first: both orders give the same links", Join: JoinBoth, Phase: phaseG5b, Plan: planRow,
			// The interval world of the sentence begins a link both ways in turn (the reference before the holder, then the holder before the
			// reference), and says the same link each time. The hub join is G5b's.
			Sentences: []string{sentenceLinkLasts},
		},
		{Name: "as-of before, during and after", Join: JoinStore, Phase: "", Plan: planRow, Sentences: []string{sentenceLinkLasts}},
		{
			Name: "removal of either key closes the link", Join: JoinBoth, Phase: phaseG5b, Plan: planRow,
			Sentences: []string{sentenceLinkLasts, sentenceKeysEnd},
		},
		{
			Name: "same_resource is symmetric and returned once", Join: JoinBoth, Phase: phaseG5b, Plan: planRow,
			// The seam carries the sense; the rule that makes an exclusive kind a same_resource link is G5b's.
			Sentences: []string{sentenceRuleSense},
		},
		{Name: "same_resource writes no extra key rows", Join: JoinStore, Phase: phaseG3P2, Plan: planRow, Sentences: nil},
		{Name: "combined spki and origin rule", Join: JoinBoth, Phase: phaseG5b + " store and hub, " + phaseL5 + " data", Plan: planRow, Sentences: nil},
		{Name: "no self link", Join: JoinBoth, Phase: phaseG5b, Plan: planRow, Sentences: []string{sentenceRuleJoins}},
		{Name: "out of reach gives a stub without value", Join: JoinHub, Phase: phaseG5b, Plan: planRow, Sentences: nil},
		{Name: "weak is marked weak", Join: JoinBoth, Phase: phaseG5b, Plan: planRow, Sentences: []string{sentenceRuleEvidence}},
		{Name: "weak is left out of checks by default", Join: JoinHub, Phase: phaseL9, Plan: planRow, Sentences: nil},
		{Name: "conflict on one exclusive identity with two accounts", Join: JoinBoth, Phase: phaseG5b + ", " + phaseL9 + " problem", Plan: planRow, Sentences: nil},
		{Name: "fan-out truncates at 8 with a count, and the reverse side paginates", Join: JoinBoth, Phase: phaseG5b, Plan: planRow, Sentences: nil},
		{Name: "sensitive values are hashed and withheld", Join: JoinBoth, Phase: phaseG5b, Plan: planRow, Sentences: nil},
		{Name: "MaxNodeKeys is respected", Join: JoinStore, Phase: phaseG3P2, Plan: planRow, Sentences: nil},
		{Name: "a recorded end joins a live end", Join: JoinBoth, Phase: phaseG5b, Plan: planRow, Sentences: nil},
		{Name: "exclusive same_resource across two profiles of one account", Join: JoinBoth, Phase: phaseG5b, Plan: planRow, Sentences: nil},
	}
}
