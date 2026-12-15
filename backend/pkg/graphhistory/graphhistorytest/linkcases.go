package graphhistorytest

// The cases of the conformance of links are the SDK's: linktest.Cases() holds them as data, the resources of a world with their keys over ticks, the rules in force and the links that
// a read at a tick makes, for every plugin and every join to run. This file holds what is the host's of them, which is the map from each case to what covers it in this tree: the
// sentences of the seam kit that say the rules of its store half in words, each with the mutations of the reference that break it, and the tests of the hub that run its hub half.
// The store half is run by the cases themselves: [StoreEvaluator] joins a scenario through a history, and a provider runs it over its own.

// LinkCoverage is what covers one case of linktest.Cases() in this tree.
type LinkCoverage struct {
	// Sentences are the sentences of the seam kit that say the rules of the store half of the case, by name as [Sentences] lists them. A case that the store runs names at least one.
	Sentences []string
	// HubTests are the tests of the hub that run the hub half of the case, by name. A case that the hub runs names at least one, or says what it waits for in Pending.
	HubTests []string
	// Pending is what the hub half of the case waits for, when no test of the hub runs it yet.
	Pending string
}

// The sentences of the seam kit that the map names.
const (
	sentenceLinkLasts        = "keys: a link lasts while both of its keys are carried"
	sentenceKeysEnd          = "keys: a resource that is recreated or removed ends its keys, and the links they made"
	sentenceRuleJoins        = "rules: a link is made by a rule, between a reference and a holder of the same kind and value"
	sentenceRuleEvidence     = "rules: a link says what made it: the kind, the value, the rule and its strength"
	sentenceRuleSense        = "rules: a rule gives the link it makes the sense it names"
	sentenceHoldersJoin      = "rules: two resources that hold one value of an exclusive kind are one thing, which reads both ways, is returned once, and is never a resource with itself"
	sentencePairJoin         = "rules: a pair of kinds links two resources only where both kinds match, and says the second key"
	sentenceConflictMarked   = "rules: two holders of one value that disagree on another exclusive key are marked, and neither is hidden"
	sentenceFanOutCapped     = "rules: a reference joins at most eight holders, the first by reference, and says how many it left out, while the reverse side is not capped"
	sentenceBeyondTold       = "reach: a link to what lies outside the list is told only when asked, as the environment and the type of its far end"
	sentenceKeysBounded      = "keys: a resource carries at most the bound, and an upsert of more is not valid and changes nothing"
	sentenceLinkWritesNoKey  = "keys: a link writes no key: reading the links of two holders adds no key to either"
	sentenceValuesByteByByte = "keys: a value is compared byte for byte, so that a keyed hash joins as any value does"
)

// What the hub half of a case waits for. The hub's join, its stubs and its coverage are PR 7 of G5b, and the checks that leave weak links out are the checks plan's.
const (
	pendingHub    = "G5b PR 7: the hub joins the live ends, and makes the stub"
	pendingChecks = "L9: the checks leave weak links out by default"
)

// LinkCoverages says what covers each case of linktest.Cases(), by the name of the case. A test holds it to the cases: every case has an entry, and an entry names a case.
func LinkCoverages() map[string]LinkCoverage {
	return map[string]LinkCoverage{
		"either end first: both orders give the same links": {Sentences: []string{sentenceLinkLasts}, HubTests: nil, Pending: pendingHub},
		"as-of before, during and after":                    {Sentences: []string{sentenceLinkLasts}, HubTests: nil, Pending: ""},
		"removal of either key closes the link":             {Sentences: []string{sentenceLinkLasts, sentenceKeysEnd}, HubTests: nil, Pending: pendingHub},
		"same_resource is symmetric and returned once":      {Sentences: []string{sentenceHoldersJoin, sentenceRuleSense}, HubTests: nil, Pending: pendingHub},
		"same_resource writes no extra key rows":            {Sentences: []string{sentenceLinkWritesNoKey}, HubTests: nil, Pending: ""},
		"combined spki and origin rule":                     {Sentences: []string{sentencePairJoin}, HubTests: nil, Pending: pendingHub},
		"no self link":                                      {Sentences: []string{sentenceRuleJoins, sentenceHoldersJoin}, HubTests: nil, Pending: pendingHub},
		"out of reach gives a stub without value":           {Sentences: []string{sentenceBeyondTold}, HubTests: nil, Pending: pendingHub},
		"weak is marked weak":                               {Sentences: []string{sentenceRuleEvidence}, HubTests: nil, Pending: pendingHub},
		"weak is left out of checks by default":             {Sentences: nil, HubTests: nil, Pending: pendingChecks},
		"conflict on one exclusive identity with two accounts": {
			Sentences: []string{sentenceConflictMarked}, HubTests: nil, Pending: pendingHub,
		},
		"fan-out truncates at 8 with a count, and the reverse side paginates": {Sentences: []string{sentenceFanOutCapped}, HubTests: nil, Pending: pendingHub},
		"sensitive values are hashed and withheld":                            {Sentences: []string{sentenceValuesByteByByte}, HubTests: nil, Pending: pendingHub},
		"MaxNodeKeys is respected":                                            {Sentences: []string{sentenceKeysBounded}, HubTests: nil, Pending: ""},
		"a recorded end joins a live end":                                     {Sentences: []string{sentenceRuleJoins}, HubTests: nil, Pending: pendingHub},
		"exclusive same_resource across two profiles of one account":          {Sentences: []string{sentenceHoldersJoin}, HubTests: nil, Pending: pendingHub},
	}
}
