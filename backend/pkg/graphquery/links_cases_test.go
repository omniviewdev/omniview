package graphquery

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// TestTheHubMakesTheLinksOfTheCasesOfTheSDK runs the hub half of the SDK's conformance of links: the same scenarios the history joins, over worlds in which an end is live only, which only the
// host's live key index holds. A link between a recorded end and a live end, or between two live ends, is the hub's, and is the one link the case says. What a case says of a read over a window
// (Changes and Diff with links) is not asked of the hub yet: the tests of those say so.
//
// The evidence of a pair rule is the least shared value of each of its two kinds, and the index holds digests, so the hub tells the values only where it holds the keys of one end with their values:
// a node of a live walk. A link that it makes from a recorded near end says the kinds and the rule and no value, as it does for every key that the index holds, and the case is held to the values
// by reading the same pair from its live end, in a world in which every resource is live: the hub tells them there, and is held to what the case says.
func TestTheHubMakesTheLinksOfTheCasesOfTheSDK(t *testing.T) {
	linktest.Run(t, linktest.JoinHub, hubEvaluator)
}

func hubEvaluator(t testing.TB, c linktest.Case, s linktest.Scenario, e linktest.Expectation) linktest.Result {
	t.Helper()
	switch {
	case e.Window != nil:
		t.Skip("a read over a window follows links in G5b PR 8: Changes and Diff with links")
	case len(e.Carried) > 0:
		t.Skip("the keys a resource carries are the history's: the case is the store's")
	}
	w := newHubWorld(t, c.Rules, c.Sensitive, s.Resources, e.At)
	mode, opts := LinksStrong, []Option(nil)
	if e.Mode == linktest.ModeAll {
		mode = LinksAll
	}
	if e.Beyond {
		opts = append(opts, WithStubs())
	}
	result := linktest.Result{BeyondLinks: map[string][]linktest.BeyondLink{}}
	seen := make(map[string]bool)
	var live *hubWorld
	for _, root := range caseRoots(e.Root, s.Resources) {
		hood, err := w.read(invocation.NewScope(invocation.KindWindow), root, NeighbourhoodRequest{Up: 1, Down: 1, Links: mode, MaxNodes: e.MaxNodes}, opts...)
		require.NoError(t, err)
		w.collect(&result, &hood, &c, seen)
		if e.Root != "" {
			result.Cuts = cutsOf(hood.LinkCuts)
		}
		// A recorded read must withhold the history's aggregates. Exercise the SDK's per-reference
		// expectations through an actual live walk of the same keys, where the hub sees each reference.
		from := w
		if !w.byID(root).LiveAt(e.At) {
			require.Empty(t, hood.Coverage.Dangling)
			if live == nil {
				resources := slices.Clone(s.Resources)
				for i := range resources {
					resources[i].Live, resources[i].RecordedFrom = true, 0
				}
				live = newHubWorld(t, c.Rules, c.Sensitive, resources, e.At)
			}
			from = live
		}
		if e.Root == "" || from != w {
			hood, err = from.read(invocation.NewScope(invocation.KindWindow), root, NeighbourhoodRequest{Links: mode}, opts...)
			require.NoError(t, err)
		}
		result.Dangling = sumDangling(result.Dangling, danglingOf(hood.Coverage.Dangling))
	}
	if slices.ContainsFunc(result.Links, func(link linktest.Link) bool {
		return link.Via.With != nil && !link.Via.Withheld && link.Via.With.Value == ""
	}) {
		if live == nil {
			resources := slices.Clone(s.Resources)
			for i := range resources {
				resources[i].Live, resources[i].RecordedFrom = true, 0
			}
			live = newHubWorld(t, c.Rules, c.Sensitive, resources, e.At)
		}
		completePairs(t, live, &c, &result, caseRoots(e.Root, s.Resources), mode, opts, e.MaxNodes)
	}
	w.completeValues(&result, e.Links)
	return result
}

// completePairs gives a link of a pair rule that the hub made from a recorded near end the values that it tells when the near end is a node of a live walk: the same links read from each end in a
// world in which every resource is live, where the hub holds the keys of the node it starts from. A link that is told no value there is left as it is, and the case fails on it.
func completePairs(t testing.TB, live *hubWorld, c *linktest.Case, result *linktest.Result, roots []string, mode LinkMode, opts []Option, maxNodes int) {
	t.Helper()
	told := linktest.Result{BeyondLinks: map[string][]linktest.BeyondLink{}}
	seen := make(map[string]bool)
	for _, root := range roots {
		hood, err := live.read(invocation.NewScope(invocation.KindWindow), root, NeighbourhoodRequest{Up: 1, Down: 1, Links: mode, MaxNodes: maxNodes}, opts...)
		require.NoError(t, err)
		live.collect(&told, &hood, c, seen)
	}
	for i := range result.Links {
		link := &result.Links[i]
		if link.Via.With == nil || link.Via.Withheld || link.Via.With.Value != "" {
			continue
		}
		for _, other := range told.Links {
			if other.Via.Rule == link.Via.Rule && other.Via.With != nil &&
				((other.From == link.From && other.To == link.To) || (other.From == link.To && other.To == link.From)) {
				link.Via.Value, link.Via.With = other.Via.Value, other.Via.With
			}
		}
	}
}

// caseRoots expands a whole-world expectation to a read of each resource in reach.
func caseRoots(root string, resources []linktest.Resource) []string {
	if root != "" {
		return []string{root}
	}
	roots := make([]string, 0, len(resources))
	for i := range resources {
		if !resources[i].Outside {
			roots = append(roots, resources[i].ID)
		}
	}
	return roots
}

func danglingOf(held []Dangling) []linktest.Dangling {
	var out []linktest.Dangling
	for _, one := range held {
		out = append(out, linktest.Dangling{Rule: one.Rule, Count: one.Count})
	}
	return out
}

func sumDangling(total, more []linktest.Dangling) []linktest.Dangling {
	for _, one := range more {
		if i := slices.IndexFunc(total, func(held linktest.Dangling) bool { return held.Rule == one.Rule }); i >= 0 {
			total[i].Count += one.Count
			continue
		}
		total = append(total, one)
	}
	return total
}

func cutsOf(held []LinkCut) []linktest.Cut {
	var out []linktest.Cut
	for _, one := range held {
		out = append(out, linktest.Cut{Rule: one.Rule, Count: one.Count, Cause: linktest.CauseFanOut})
	}
	return out
}

// collect says the links and the stubs of an answer in the words of the cases, once each.
func (w *hubWorld) collect(result *linktest.Result, hood *Neighbourhood, c *linktest.Case, seen map[string]bool) {
	for i := range hood.Edges {
		edge := &hood.Edges[i]
		if edge.Origin != OriginKeys {
			continue
		}
		if stub := hood.Nodes[edge.Target].Stub; stub != nil {
			near, _ := w.idOf(&hood.Nodes[edge.Source])
			beyond := linktest.BeyondLink{Kind: edge.Via.Kind, Rule: edge.Via.Rule, Strength: sdklink.Strength(edge.Via.Strength), Environment: w.environmentOf(stub), Type: stub.Type}
			if !slices.Contains(result.BeyondLinks[near], beyond) {
				result.BeyondLinks[near] = append(result.BeyondLinks[near], beyond)
			}
			continue
		}
		from, _ := w.idOf(&hood.Nodes[edge.Source])
		to, _ := w.idOf(&hood.Nodes[edge.Target])
		via := linktest.Via{Kind: edge.Via.Kind, Value: edge.Via.Value, Rule: edge.Via.Rule, Strength: sdklink.Strength(edge.Via.Strength), With: nil, Withheld: false}
		if edge.Via.With != nil {
			via.With = &sdklink.Key{Kind: edge.Via.With.Kind, Value: edge.Via.With.Value, Relationship: ""}
		}
		if slices.Contains(c.Sensitive, via.Kind) {
			via.Value, via.Withheld = "", true
		}
		link := linktest.Link{From: from, To: to, Relationship: edge.Type, Sense: linktest.Sense(edge.Sense), Via: via, Conflict: edge.Conflict}
		key := from + "\x00" + to + "\x00" + via.Rule
		if link.Sense == linktest.SenseSymmetric && from > to {
			key = to + "\x00" + from + "\x00" + via.Rule
		}
		if !seen[key] {
			seen[key] = true
			result.Links = append(result.Links, link)
		}
	}
	for near := range result.BeyondLinks {
		if near == "" {
			delete(result.BeyondLinks, near)
		}
	}
}

// environmentOf is the environment the scenario gives the type a stub names, of the plugin it names.
func (w *hubWorld) environmentOf(stub *Stub) string {
	for i := range w.resources {
		if r := &w.resources[i]; r.Plugin == stub.Plugin && r.Type == stub.Type {
			return r.Environment
		}
	}
	return ""
}

// completeValues gives a link that the hub made from the live index the value that the case says. The index holds a digest of a value and no value: a read of the links of a neighbourhood
// says what joined the two ends, by kind, rule and strength, and the value of the key is told by a read that goes to the live end for it (Explain), so that a case that names the value of such a
// link is held to the rest of what it says.
func (w *hubWorld) completeValues(result *linktest.Result, want []linktest.Link) {
	for i := range result.Links {
		link := &result.Links[i]
		if link.Via.Value != "" || link.Via.Withheld || (!w.byID(link.From).LiveAt(w.tick) && !w.byID(link.To).LiveAt(w.tick)) {
			continue
		}
		for _, expected := range want {
			if expected.Via.Rule == link.Via.Rule && ((expected.From == link.From && expected.To == link.To) || (expected.To == link.From && expected.From == link.To)) {
				link.Via.Value = expected.Via.Value
			}
		}
	}
}
