package graphhistorytest

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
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

func TestStoreEvaluatorSeesSimultaneousAgreementChanges(t *testing.T) {
	const (
		accountAt = 2
		readUntil = 3
	)
	var c linktest.Case
	c.Name = "agreement changes in two environments at the same tick"
	c.Rules = []linktest.Rule{{
		Name: "same instance", Join: linktest.RuleHolders, Kind: sdklink.KindAWSEC2Instance, With: "", Agree: []string{sdklink.KindAWSAccount},
		Relationship: sdklink.RelationshipSameResource, Sense: linktest.SenseSymmetric, Strength: sdklink.Strong,
	}}
	instance := func(id, account string) linktest.Resource {
		var r linktest.Resource
		r.ID, r.Name, r.Environment, r.Type = id, id, id, "instances"
		r.Keys = []linktest.Key{
			{Key: sdklink.Key{Kind: sdklink.KindAWSEC2Instance, Value: "i-0123456789abcdef0", Relationship: ""}, From: 1, Until: 0},
			{Key: sdklink.Key{Kind: sdklink.KindAWSAccount, Value: account, Relationship: ""}, From: accountAt, Until: 0},
		}
		return r
	}
	for _, account := range []string{"111111111111", "222222222222"} {
		var s linktest.Scenario
		s.Resources = []linktest.Resource{instance("a", "111111111111"), instance("b", account)}
		var e linktest.Expectation
		e.Root, e.PageSize = "a", 1
		e.Window = &linktest.Window{From: 1, To: readUntil, Read: linktest.Changes}
		e.Changes = linktest.Evaluate(t, c, s, e).Changes
		require.Len(t, e.Changes, replacementEntries, "both agreement changes together replace exactly one piece, even when the verdict stays the same")
		got := StoreEvaluator(referenceHarness(mutNone))(t, c, s, e)
		assert.Empty(t, linktest.Differences(e, got), "account on b: %s", account)
	}
}

func TestStoreEvaluatorJoinsPiecesSeparatedOnlyByAnIntratickPair(t *testing.T) {
	cases := linktest.Cases()
	i := slices.IndexFunc(cases, func(c linktest.Case) bool { return c.Name == "combined spki and origin rule" })
	require.GreaterOrEqual(t, i, 0)
	c := cases[i]
	s := c.Scenarios[0]
	// The two ends exchange smaller SPKIs. Whichever population is written first, its new key temporarily
	// matches the other end's old key. At every tick the same original SPKI is the only one shared.
	const begin, swap, end = 2, 3, 4
	x := sdklink.Key{Kind: c.Rules[0].Kind, Value: "0000000000000000000000000000000000000000000000000000000000000000", Relationship: ""}
	y := sdklink.Key{Kind: x.Kind, Value: "0000000000000000000000000000000000000000000000000000000000000001", Relationship: ""}
	for index := range s.Resources {
		r := &s.Resources[index]
		for j := range r.Keys {
			r.Keys[j].From, r.Keys[j].Until = begin, end
		}
		r.Keys = append(r.Keys, linktest.Key{Key: x, From: begin, Until: swap}, linktest.Key{Key: y, From: swap, Until: end})
		x, y = y, x
	}
	for _, window := range []linktest.Window{
		{From: 1, To: swap, Read: linktest.Changes}, {From: begin, To: end, Read: linktest.Changes},
		{From: 1, To: swap, Read: linktest.Diff}, {From: begin, To: end, Read: linktest.Diff},
	} {
		var e linktest.Expectation
		e.Root, e.PageSize, e.Window = s.Resources[0].ID, 1, &window
		e.Changes = linktest.Evaluate(t, c, s, e).Changes
		require.Len(t, e.Changes, 1)
		got := StoreEvaluator(referenceHarness(mutNone))(t, c, s, e)
		assert.Empty(t, linktest.Differences(e, got))
	}
}

// The SDK evaluator asks for testing.TB. Route a refusal to the kit's recorder instead of failing this test.
type recordingFatal struct {
	testing.TB
	report T
}

func (r recordingFatal) Fatalf(format string, args ...any) { r.report.Fatalf(format, args...) }

func TestStoreEvaluatorRefusesCutsWithoutARoot(t *testing.T) {
	cases := linktest.Cases()
	i := slices.IndexFunc(cases, func(c linktest.Case) bool { return c.Name == "holders cap visible peers per shared key" })
	require.GreaterOrEqual(t, i, 0)
	c := cases[i]
	s := c.Scenarios[0]
	e := s.Expect[0]
	e.Root = ""
	e.Cuts = linktest.Evaluate(t, c, s, e).Cuts
	require.NotEmpty(t, e.Cuts)
	failures := attempt(Sentence{Name: c.Name, Run: func(report T, h Harness) {
		StoreEvaluator(h)(recordingFatal{TB: t, report: report}, c, s, e)
	}}, referenceHarness(mutNone))
	require.Len(t, failures, 1)
	assert.Contains(t, failures[0], "require a root")
	assert.Contains(t, failures[0], "distinct holders")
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
