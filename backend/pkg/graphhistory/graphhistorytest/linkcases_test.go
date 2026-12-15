package graphhistorytest

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// kitSentenceNames are the sentences that the seam kit of this tree has.
func kitSentenceNames() []string {
	var names []string
	for _, sentence := range Sentences() {
		names = append(names, sentence.Name)
	}
	return names
}

// joinsOf says which joins run a case: those of the case, and those of each of its scenarios.
func joinsOf(c linktest.Case) (bool, bool) {
	var store, hub bool
	for _, scenario := range c.Scenarios {
		joins := c.JoinsOf(scenario)
		store, hub = store || slices.Contains(joins, linktest.JoinStore), hub || slices.Contains(joins, linktest.JoinHub)
	}
	return store, hub
}

// TestLinkCases reports each case of the SDK's conformance of links: covered by the sentences that say the rules of its store half and by the tests of the hub that run its hub half, or
// pending what builds the hub half. It fails for a case that has no entry, an entry that names no case, a case that the store runs and no sentence says, a sentence that the kit does not have,
// and a case that the hub runs that neither a test of the hub runs nor anything is pending.
func TestLinkCases(t *testing.T) {
	known, coverages := kitSentenceNames(), LinkCoverages()
	named := make(map[string]bool)
	for _, c := range linktest.Cases() {
		named[c.Name] = true
		t.Run(c.Name, func(t *testing.T) {
			coverage, covered := coverages[c.Name]
			require.True(t, covered, "the case has no entry in the map of what covers it")
			store, hub := joinsOf(c)
			if store && len(coverage.Sentences) == 0 {
				t.Fatalf("the store runs the case, and no sentence of the kit says the rules of its store half")
			}
			for _, name := range coverage.Sentences {
				if !slices.Contains(known, name) {
					t.Fatalf("the case names the sentence %q, which the kit does not have", name)
				}
			}
			if hub && len(coverage.HubTests) == 0 && coverage.Pending == "" {
				t.Fatalf("the hub runs the case, and no test of the hub runs it and nothing is pending")
			}
			if hub && len(coverage.HubTests) == 0 {
				t.Skip("pending: " + coverage.Pending)
			}
			t.Logf("covered by %q and %q", coverage.Sentences, coverage.HubTests)
		})
	}
	for name := range coverages {
		assert.True(t, named[name], "the map names the case %q, which the SDK does not have", name)
	}
}

// The SDK's cases are the conformance of the store: a history that joins keys by the rules of the seam makes the links that every case says, tick by tick, as the reference does.
func TestTheReferenceMakesTheLinksOfTheCasesOfTheSDK(t *testing.T) {
	linktest.Run(t, linktest.JoinStore, StoreEvaluator(referenceHarness(mutNone)))
}

// The hub-only scenarios include Beyond, for which a provider also has a contract. Exercise the adapter with all
// their ends recorded, without claiming coverage of the live hub.
func TestStoreEvaluatorReadsHubScenariosAsRecorded(t *testing.T) {
	evaluate := StoreEvaluator(referenceHarness(mutNone))
	for _, c := range linktest.Cases() {
		for _, s := range c.Scenarios {
			if slices.Contains(c.JoinsOf(s), linktest.JoinStore) {
				continue
			}
			t.Run(c.Name+"/"+s.Name, func(t *testing.T) {
				for _, e := range s.Expect {
					assert.Empty(t, linktest.Differences(e, evaluate(t, c, s, e)))
				}
			})
		}
	}
}

// A case is of use when a way of breaking the reference makes it fail. Each row is a way that a case is about, and the case that must notice it.
func TestEveryCaseOfTheSDKFailsForTheWayOfBreakingTheReferenceThatItIsAbout(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		mutation mutation
		kase     string
	}{
		{"keys that make no link", mutKeysNoLinks, "either end first: both orders give the same links"},
		{"a link that does not end with the key it was made of", mutKeysLinkNeverEnds, "as-of before, during and after"},
		{"keys that an upsert only adds to", mutKeysOnlyGrow, "removal of either key closes the link"},
		{"holders that no rule joins", mutHoldersIgnored, "same_resource is symmetric and returned once"},
		{"a link of two holders that is returned twice", mutHoldersBothWays, "same_resource is symmetric and returned once"},
		{"a link of two holders that writes a key on each of them", mutHoldersWriteKeys, "same_resource writes no extra key rows"},
		{"a pair that links where one kind matches", mutPairEitherKind, "combined spki and origin rule"},
		{"a pair that does not say the second key", mutPairNoSecondKey, "combined spki and origin rule"},
		{"a link from a resource to itself", mutKeysSelfLink, "no self link"},
		{"a link that does not say its strength", mutKeysLinkNoStrength, "weak is marked weak"},
		{"holders that disagree and are not marked", mutConflictNeverMarked, "conflict on one exclusive identity with two accounts"},
		{"holders that agree and are marked", mutConflictAlwaysMarked, "conflict on one exclusive identity with two accounts"},
		{"a reference that joins every holder", mutFanOutUncapped, "fan-out truncates at 8 with a count, and the reverse side paginates"},
		{"a reference that does not say what it left out", mutFanOutNoCount, "fan-out truncates at 8 with a count, and the reverse side paginates"},
		{"a holder that is linked to the first eight of its referrers", mutFanOutCapsTheReverse, "fan-out truncates at 8 with a count, and the reverse side paginates"},
		{"holders of two environments that no rule joins", mutHoldersIgnored, "exclusive same_resource across two profiles of one account"},
		{"a hidden holder that displaces a visible one", mutFanOutCountsHidden, "reach precedes the fan-out cap"},
		{"an agreement judged only once", mutConflictAtStart, "conflict follows agreement keys over time"},
		{"a pair with the greatest evidence", mutPairGreatest, "a pair reports one link with the least shared values"},
		{"holders ordered by name first", mutFanOutNameFirst, "holders sort by environment type scope and name"},
		{"uncapped holders", mutFanOutSkipsSymmetric, "holders cap visible peers per shared key"},
		{"uncapped pairs", mutFanOutSkipsSymmetric, "pairs cap visible peers after matching both keys"},
		{"weak links that spend the node budget", mutWeakAlways, "strength precedes caps and dangling counts are per rule"},
		{"dangling references combined by kind", mutDanglingByKind, "strength precedes caps and dangling counts are per rule"},
		{"a window cut at only one endpoint", mutFanOutOneEndpoint, "a window cuts distinct holders at either endpoint"},
		{"a cut without a cause", mutFanOutNoCause, "a window cuts distinct holders at either endpoint"},
		{"an omitted out-of-reach end", mutBeyondIgnored, "out of reach gives a stub without value"},
		{"a weak link in strong mode", mutWeakAlways, "weak is left out of checks by default"},
		{"no evidence at the visible ends", mutBeyondIgnored, "beyond links are distinct under each near end"},
	} {
		t.Run(test.name+" ("+test.kase+")", func(t *testing.T) {
			t.Parallel()
			index := slices.IndexFunc(linktest.Cases(), func(c linktest.Case) bool { return c.Name == test.kase })
			require.GreaterOrEqual(t, index, 0, "the SDK has no case of that name")
			assert.True(t, differsFromTheCase(t, StoreEvaluator(referenceHarness(test.mutation)), linktest.Cases()[index]), "the case did not notice")
		})
	}
}

// differsFromTheCase also reads the hub's scenarios as recorded, just like TestStoreEvaluatorReadsHubScenariosAsRecorded.
func differsFromTheCase(t *testing.T, evaluate linktest.Evaluator, c linktest.Case) bool {
	t.Helper()
	for _, scenario := range c.Scenarios {
		for _, expectation := range scenario.Expect {
			if linktest.Differences(expectation, evaluate(t, c, scenario, expectation)) != "" {
				return true
			}
		}
	}
	return false
}
