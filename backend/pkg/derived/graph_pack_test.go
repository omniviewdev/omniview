package derived

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const pgoGraphExample = `{
  "relations": [
    { "type": "pgo.replicates", "role": "flow", "first": "source" }
  ],
  "types": [
    { "target": { "provider": "pgo", "type": "pgo::v1::PostgresCluster" }, "tier": 0 },
    { "target": { "provider": "kubernetes", "type": "core::v1::Pod" },
      "when": [{ "field": "pgo.cluster", "op": "present" }],
      "tier": 2,
      "groupBy": { "fact": "pgo.role" },
      "chips": [
        { "fact": "pgo.role" },
        { "fact": "pgo.lagMs", "format": "duration", "attentionAbove": 1000 }
      ] },
    { "target": { "provider": "kubernetes", "type": "batch::v1::Job" },
      "when": [{ "field": "pgo.cluster", "op": "present" }],
      "tier": 3, "fold": { "atLeast": 2 } }
  ],
  "lenses": []
}`

const graphTestLens = `{"id":"%s","label":"Groups","spine":["flow"],"groupBy":[{"by":"connection"}],"boundaries":[{"by":"kind"}],"lanes":true,"direction":"right","fold":{"dock":true,"stackAt":4},"relations":"all"}`

func readGraphTestPack(owner, name, members string) (Pack, error) {
	const path = "visuals/test.json"
	doc := fmt.Sprintf(`{"schema":"omniview.visuals/v1","id":%q%s}`, owner+"/"+name, members)
	return ParsePack(owner, fstest.MapFS{path: {Data: []byte(doc)}}, path)
}

func mustGraphTestPack(t *testing.T, owner, name, graph string) Pack {
	t.Helper()
	pack, err := readGraphTestPack(owner, name, `,"graph":`+graph)
	require.NoError(t, err)
	return pack
}

func TestGraphPackPreservesExistingVisuals(t *testing.T) {
	pack, err := readGraphTestPack("pgo", "existing", `,
		"types":[{"target":{"provider":"pgo","type":"clusters"},"style":{"icon":"box","tone":"blue"}}],
		"rules":[{"id":"active","target":{"provider":"pgo","type":"clusters"},"when":[{"field":"status","op":"eq","value":"active"}],"style":{"tone":"green"}}]`)
	require.NoError(t, err)
	require.Nil(t, pack.Graph)
	require.Empty(t, pack.GraphWarnings)
	require.Equal(t, []TypeStyle{{Target: visuals.Target{Provider: "pgo", Type: "clusters"}, Style: visuals.Style{Icon: "box", Tone: visuals.ToneBlue}}}, pack.Types)
	require.Len(t, pack.Rules, 1)
	require.Equal(t, "pgo/existing/active", pack.Rules[0].ID)
	require.Equal(t, []visuals.Selector{eq("status", visuals.StringScalar("active"))}, pack.Rules[0].When)
	require.Equal(t, visuals.ToneGreen, pack.Rules[0].Style.Tone)
}

func TestGraphPackParsesPGOExample(t *testing.T) {
	pack := mustGraphTestPack(t, "pgo", "operator", pgoGraphExample)
	clusterTier, podTier, jobTier, lag := 0, 2, 3, 1000.0
	when := []visuals.Selector{{Field: "pgo.cluster", Op: visuals.OpPresent}}
	require.Empty(t, pack.GraphWarnings)
	require.NotNil(t, pack.Graph)
	require.Equal(t, []GraphRelationHint{{Type: "pgo.replicates", Role: "flow", First: "source"}}, pack.Graph.Relations)
	require.Equal(t, []GraphTypeHint{
		{Target: visuals.Target{Provider: "pgo", Type: "pgo::v1::PostgresCluster"}, Tier: &clusterTier},
		{
			Target: visuals.Target{Provider: "kubernetes", Type: "core::v1::Pod"}, When: when, Tier: &podTier,
			GroupBy: &GraphFactHint{Fact: "pgo.role"},
			Chips: []GraphChipHint{
				{Fact: "pgo.role"},
				{Fact: "pgo.lagMs", Format: "duration", AttentionAbove: &lag},
			},
		},
		{Target: visuals.Target{Provider: "kubernetes", Type: "batch::v1::Job"}, When: when, Tier: &jobTier, Fold: &GraphFoldHint{AtLeast: 2}},
	}, pack.Graph.Types)
	require.Empty(t, pack.Graph.Lenses)
}

func graphTestRejection(t *testing.T, members string, private ...string) *GraphHintError {
	t.Helper()
	// A rejected graph must not return partial results, even when other styles are valid.
	const ordinary = `,"types":[{"target":{"provider":"pgo","type":"clusters"},"style":{"icon":"box"}}]`
	pack, err := readGraphTestPack("pgo", "invalid", ordinary+members)
	var diagnostic *GraphHintError
	require.ErrorAs(t, err, &diagnostic)
	for _, text := range private {
		require.NotContains(t, err.Error(), text)
	}
	require.Equal(t, Pack{}, pack)
	return diagnostic
}

func rejectGraphTestPack(t *testing.T, members, message string, private ...string) {
	t.Helper()
	require.EqualError(t, graphTestRejection(t, members, private...), message)
}

func TestGraphPackRejectsUnknownFieldsAtEveryLevel(t *testing.T) {
	for _, tc := range []struct {
		name, anchor, field, message string
	}{
		{"graph", `"relations": [`, "layout", "graph: unknown field in graph"},
		{"relation", `"type": "pgo.replicates"`, "weight", "graph: unknown field in relations"},
		{"type", `"tier": 0`, "coordinates", "graph: unknown field in types"},
		{"target", `"provider": "pgo"`, "pattern", "graph: unknown field in target"},
		{"selector", `"field": "pgo.cluster"`, "expression", "graph: unknown field in when"},
		{"fold", `"atLeast": 2`, "limit", "graph: unknown field in fold"},
		{"group", `"fact": "pgo.role"`, "caption", "graph: unknown field in groupBy"},
		{"known key in wrong object", `"fact": "pgo.role"`, "label", "graph: unknown field or invalid value; check the graph schema"},
		{"chip", `"fact": "pgo.lagMs"`, "color", "graph: unknown field in chips"},
		{"lens", `"label":"Groups"`, "renderer", "graph: unknown field in lenses"},
		{"lens group", `"by":"connection"`, "colors", "graph: unknown field in groupBy"},
		{"lens boundary", `"by":"kind"`, "pattern", "graph: unknown field in boundaries"},
		{"lens fold", `"dock":true`, "threshold", "graph: unknown field in fold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := strings.Replace(pgoGraphExample, `"lenses": []`, `"lenses": [`+fmt.Sprintf(graphTestLens, "operator")+`]`, 1)
			graph = strings.Replace(graph, tc.anchor, fmt.Sprintf(`%q:true,%s`, tc.field, tc.anchor), 1)
			rejectGraphTestPack(t, `,"graph":`+graph, tc.message, tc.field)
		})
	}
}

func TestGraphPackRejectsBadSelectorsWithoutBroadeningTargets(t *testing.T) {
	for _, tc := range []struct {
		name, selector, reason string
	}{
		{"unknown operation", `{"field":"pgo.cluster","op":"PRIVATE_DIAGNOSTIC_SENTINEL"}`, "the operation is eq, in or present"},
		{"invalid field", `{"field":"PRIVATE_DIAGNOSTIC_SENTINEL bad field","op":"present"}`, "the field is not a fact name"},
		{"present with value", `{"field":"pgo.cluster","op":"present","value":"PRIVATE_DIAGNOSTIC_SENTINEL"}`, "present takes no value"},
		{"eq without value", `{"field":"pgo.cluster","op":"eq"}`, "eq takes one value"},
		{"mixed in values", `{"field":"pgo.cluster","op":"in","values":["PRIVATE_DIAGNOSTIC_SENTINEL",1]}`, "the values of in have one type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := `,"graph":{"types":[
				{"target":{"provider":"pgo","type":"good"},"tier":3},
				{"target":{"provider":"pgo","type":"bad"},"when":[` + tc.selector + `],"tier":2}
			]}`
			rejectGraphTestPack(t, graph, "graph.types[1]: when[0]: "+tc.reason, "PRIVATE_DIAGNOSTIC_SENTINEL")
		})
	}
}

func TestGraphPackRequiresOwnerNamespaceForForeignHints(t *testing.T) {
	pack := mustGraphTestPack(t, "pgo", "ownership", `{
		"relations":[{"type":"pgo.owned","role":"flow","first":"source"}],
		"types":[
			{"target":{"provider":"pgo","type":"own"},"tier":1},
			{"target":{"provider":"kubernetes","type":"managed"},"when":[{"field":"pgo.cluster","op":"in","values":["one","two"]},{"field":"status","op":"present"}],"tier":3}
		]
	}`)
	require.NotNil(t, pack.Graph)
	require.Equal(t, []GraphRelationHint{{Type: "pgo.owned", Role: "flow", First: "source"}}, pack.Graph.Relations)
	require.Len(t, pack.Graph.Types, 2)
	require.Equal(t, "own", pack.Graph.Types[0].Target.Type)
	require.Equal(t, "managed", pack.Graph.Types[1].Target.Type)
	require.Equal(t, []visuals.Selector{in("pgo.cluster", "one", "two"), {Field: "status", Op: visuals.OpPresent}}, pack.Graph.Types[1].When)
	require.Empty(t, pack.GraphWarnings)

	for _, relation := range []string{"other.foreign", "pgoish.lookalike", "pgo."} {
		t.Run(relation, func(t *testing.T) {
			graph := fmt.Sprintf(`,"graph":{"relations":[
				{"type":"pgo.owned","role":"flow","first":"source"},
				{"type":%q,"role":"flow","first":"source"}
			]}`, relation)
			rejectGraphTestPack(t, graph, "graph.relations[1]: type must be this plugin's own <plugin>.<name> relation", relation)
		})
	}

	for _, tc := range []struct {
		name, when string
	}{
		{"unconditional", ""},
		{"label spoof", `,"when":[{"field":"labels","key":"pgo.cluster","op":"eq","value":"PRIVATE_DIAGNOSTIC_SENTINEL"}]`},
		{"prefix lookalike", `,"when":[{"field":"pgoish.cluster","op":"present"}]`},
		{"empty suffix", `,"when":[{"field":"pgo.","op":"present"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := `,"graph":{"types":[
				{"target":{"provider":"pgo","type":"own"},"tier":1},
				{"target":{"provider":"kubernetes","type":"pods"},"tier":2` + tc.when + `}
			]}`
			rejectGraphTestPack(t, graph, "graph.types[1]: a foreign target requires a when selector on a fact named <plugin>.<fact>", "PRIVATE_DIAGNOSTIC_SENTINEL")
		})
	}
}

func TestGraphPackRefusesCoreRelationOverrides(t *testing.T) {
	for _, relation := range []string{
		"owns", "manages", "exposes", "selects", "backed_by", "runs_on", "member_of", "uses", "authenticates_with", "issued_by", "same_resource",
	} {
		t.Run(relation, func(t *testing.T) {
			graph := fmt.Sprintf(`,"graph":{"relations":[
				{"type":"pgo.replicates","role":"flow","first":"source"},
				{"type":%q,"role":"flow","first":"target"}
			]}`, relation)
			rejectGraphTestPack(t, graph, "graph.relations[1]: a core relation cannot be overridden", relation)
		})
	}
}

func TestGraphPackTierAndFoldClampOnlyOutsideBounds(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		tier, fold, wantTier, wantFold int
		warn                           bool
	}{
		{"minimum", 0, 2, 0, 2, false},
		{"maximum", 15, 50, 15, 50, false},
		{"below", -1, 1, 0, 2, true},
		{"above", 16, 51, 15, 50, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lens := strings.Replace(fmt.Sprintf(graphTestLens, "rank"), `"stackAt":4`, fmt.Sprintf(`"stackAt":%d`, tc.fold), 1)
			pack := mustGraphTestPack(t, "pgo", "ranks", fmt.Sprintf(`{"types":[
				{"target":{"provider":"pgo","type":"clusters"},"tier":%d,"fold":{"atLeast":%d}}
			],"lenses":[%s]}`, tc.tier, tc.fold, lens))
			require.NotNil(t, pack.Graph)
			require.Len(t, pack.Graph.Types, 1)
			hint := pack.Graph.Types[0]
			require.Equal(t, &tc.wantTier, hint.Tier)
			require.Equal(t, &GraphFoldHint{AtLeast: tc.wantFold}, hint.Fold)
			require.Len(t, pack.Graph.Lenses, 1)
			require.Equal(t, tc.wantFold, pack.Graph.Lenses[0].Fold.StackAt)
			if tc.warn {
				require.Equal(t, []string{
					fmt.Sprintf("graph.types[0].tier clamped to %d; use an integer from 0 to 15", tc.wantTier),
					fmt.Sprintf("graph.types[0].fold.atLeast clamped to %d; use an integer from 2 to 50", tc.wantFold),
					fmt.Sprintf("graph.lenses[0].fold.stackAt clamped to %d; use an integer from 2 to 50", tc.wantFold),
				}, pack.GraphWarnings)
			} else {
				require.Empty(t, pack.GraphWarnings)
			}
		})
	}
}

func graphTestChips(facts string) string {
	chips := make([]string, 0, len(facts))
	for _, fact := range facts {
		chips = append(chips, fmt.Sprintf(`{"fact":%q}`, string(fact)))
	}
	return `[` + strings.Join(chips, ",") + `]`
}

func graphTestChipNames(chips []GraphChipHint) string {
	var names strings.Builder
	for _, chip := range chips {
		names.WriteString(chip.Fact)
	}
	return names.String()
}

func graphTestWithBudgets(chips []string, lensCount int) string {
	types := make([]string, len(chips))
	for i, facts := range chips {
		types[i] = fmt.Sprintf(`{"target":{"provider":"pgo","type":"type%d"},"chips":%s}`, i, graphTestChips(facts))
	}
	lenses := make([]string, lensCount)
	for i := range lenses {
		lenses[i] = fmt.Sprintf(graphTestLens, fmt.Sprintf("lens-%d", i))
	}
	return `{"types":[` + strings.Join(types, ",") + `],"lenses":[` + strings.Join(lenses, ",") + `]}`
}

func TestGraphPackBudgetsChipsAndLensesInDeclarationOrder(t *testing.T) {
	chips := []string{"abcd", "efgh", "ijkl", "mna"}
	pack := mustGraphTestPack(t, "pgo", "budgets", graphTestWithBudgets(chips, 8))
	require.NotNil(t, pack.Graph)
	require.Empty(t, pack.GraphWarnings)
	require.Len(t, pack.Graph.Types, 4)
	for i, want := range chips {
		require.Equal(t, want, graphTestChipNames(pack.Graph.Types[i].Chips), "type %d", i)
	}
	require.Len(t, pack.Graph.Lenses, 8)
	for i, lens := range pack.Graph.Lenses {
		require.Equal(t, fmt.Sprintf("lens-%d", i), lens.ID)
	}
}

func graphTestHints(prefix, typ string, count, selectors int) string {
	types := make([]string, count)
	for i := range types {
		when := make([]string, selectors)
		for j := range when {
			when[j] = fmt.Sprintf(`{"field":"pgo.%s%dx%d","op":"present"}`, prefix, i, j)
		}
		types[i] = fmt.Sprintf(`{"target":{"provider":"kubernetes","type":%q},"when":[%s],"tier":1}`, typ, strings.Join(when, ","))
	}
	return `{"types":[` + strings.Join(types, ",") + `]}`
}

// The style of every type that a wildcard hint matches carries it, in each snapshot and delta of the window's visuals, and the style of a
// type carries the hints that name it: the packs of one plugin share the cap on what a style carries, and the one that goes over it loses its hints.
func TestGraphBudgetCapsWhatAStyleCarries(t *testing.T) {
	heavy := len(graphTestHints("a", "*", 1, maxSelectors))
	load := func(t *testing.T, first, second string) []*loadedPack {
		t.Helper()
		a, b := mustGraphTestPack(t, "pgo", "a", first), mustGraphTestPack(t, "pgo", "b", second)
		loaded := []*loadedPack{
			{pack: &a, assets: nil, issues: nil, failure: "", file: ""},
			{pack: &b, assets: nil, issues: nil, failure: "", file: ""},
		}
		applyGraphBudget(loaded)
		return loaded
	}
	for _, tc := range []struct{ name, first, second, message string }{
		{"wildcard declarations", graphTestHints("a", "*", maxGraphViewDeclarations/2, 1), graphTestHints("b", "*", maxGraphViewDeclarations/2+1, 1), "wildcard type hints"},
		{"wildcard bytes", graphTestHints("a", "*", maxGraphViewBytes*6/10/heavy, maxSelectors), graphTestHints("b", "*", maxGraphViewBytes*6/10/heavy, maxSelectors), "wildcard type hints"},
		{"declarations of one type", graphTestHints("a", "core::v1::Pod", maxGraphViewDeclarations/2, 1), graphTestHints("b", "core::v1::Pod", maxGraphViewDeclarations/2+1, 1), "the type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loaded := load(t, tc.first, tc.second)
			require.NotNil(t, loaded[0].pack.Graph)
			require.Empty(t, loaded[0].issues)
			require.Nil(t, loaded[1].pack.Graph, "the hints of the pack that goes over the cap are dropped")
			require.Len(t, loaded[1].issues, 1)
			require.Contains(t, loaded[1].issues[0].Message, "Graph hints ignored: graph")
			require.Contains(t, loaded[1].issues[0].Message, tc.message)
		})
	}
	t.Run("hints within the cap stay", func(t *testing.T) {
		for _, held := range load(t, graphTestHints("a", "*", 16, 1), graphTestHints("b", "core::v1::Pod", 16, 1)) {
			require.NotNil(t, held.pack.Graph)
			require.Empty(t, held.issues)
		}
	})
}

func TestGraphPackRejectsOverBudgetHints(t *testing.T) {
	t.Run("fifth chip per type", func(t *testing.T) {
		graph := graphTestWithBudgets([]string{"abcdx", "efgh", "ijkl", "mna"}, 8)
		rejectGraphTestPack(t, `,"graph":`+graph, "graph: chips allows at most 4 entries")
	})
	t.Run("fifteenth distinct fact per pack", func(t *testing.T) {
		graph := graphTestWithBudgets([]string{"abcd", "efgh", "ijkl", "mnao"}, 8)
		rejectGraphTestPack(t, `,"graph":`+graph, "graph.types[3]: at most 14 distinct chip facts per pack")
	})
	t.Run("ninth lens", func(t *testing.T) {
		graph := graphTestWithBudgets([]string{"abcd", "efgh", "ijkl", "mna"}, 9)
		rejectGraphTestPack(t, `,"graph":`+graph, "graph: lenses allows at most 8 entries")
	})
	t.Run("fifth chip across matching type declarations", func(t *testing.T) {
		graph := `,"graph":{"types":[
			{"target":{"provider":"pgo","type":"clusters"},"chips":` + graphTestChips("abcd") + `},
			{"target":{"provider":"pgo","type":"clusters"},"when":[{"field":"phase","op":"present"}],"chips":` + graphTestChips("e") + `}
		]}`
		rejectGraphTestPack(t, graph, "graph.types[1]: at most 4 chips per type")
	})
}

func TestGraphPackRejectsMalformedShapes(t *testing.T) {
	// An indexed path must point to the bad value; the decoder owns the index notation.
	const first = `(\.0|\[0\])`
	const wrongType = ` has the wrong type or a number out of range`
	for _, tc := range []struct {
		name, graph, diagnostic string
	}{
		{"graph array", `[]`, "unknown field or invalid value; check the graph schema"},
		{"null graph", `null`, "graph requires a non-null value"},
		{"types object", `{"types":{}}`, `types` + wrongType},
		{"fractional tier", `{"types":[{"target":{"provider":"pgo","type":"one"},"tier":1.5}]}`, `types` + first + `\.tier` + wrongType},
		{"non-numeric fold", `{"types":[{"target":{"provider":"pgo","type":"one"},"fold":{"atLeast":"PRIVATE_DIAGNOSTIC_SENTINEL"}}]}`, `types` + first + `\.fold\.atLeast` + wrongType},
		{"non-chip", `{"types":[{"target":{"provider":"pgo","type":"one"},"chips":[false]}]}`, `types` + first + `\.chips` + first + wrongType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := graphTestRejection(t, `,"graph":`+tc.graph, "PRIVATE_DIAGNOSTIC_SENTINEL")
			require.Regexp(t, `^graph: `+tc.diagnostic+`$`, err.Error())
		})
	}
}

func TestGraphPackRejectsMalformedHints(t *testing.T) {
	for _, tc := range []struct {
		name, member, message string
	}{
		{"invalid role", `"relations":[{"type":"pgo.invalid","role":"PRIVATE_DIAGNOSTIC_SENTINEL","first":"source"}]`, "graph.relations[0]: role must be hierarchy, flow, placement or reference"},
		{"invalid end", `"relations":[{"type":"pgo.invalid","role":"flow","first":"left"}]`, "graph.relations[0]: first must be source or target"},
		{"non-resource target", `"types":[{"target":{"connection":{"plugin":"pgo"}},"tier":4}]`, "graph: unknown field in target"},
		{"missing provider", `"types":[{"target":{"type":"one"},"tier":4}]`, "graph.types[0]: target must be a valid resource {provider, type}"},
		{"invalid lens direction", `"lenses":[` + strings.Replace(fmt.Sprintf(graphTestLens, "bad"), `"direction":"right"`, `"direction":"diagonal"`, 1) + `]`, "graph.lenses[0]: direction must be right or down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rejectGraphTestPack(t, `,"graph":{`+tc.member+`}`, tc.message, "PRIVATE_DIAGNOSTIC_SENTINEL")
		})
	}
}

func TestGraphPackRejectsDuplicateHints(t *testing.T) {
	lens := fmt.Sprintf(graphTestLens, "duplicate-preset")
	for _, tc := range []struct {
		name, members, message string
	}{
		{"graph section", `,"graph":{},"graph":{}`, "graph is declared twice"},
		{"tier field", `,"graph":{"types":[{"target":{"provider":"pgo","type":"clusters"},"tier":1,"tier":2}]}`, "graph: duplicate tier field in types"},
		{"relation type", `,"graph":{"relations":[
			{"type":"pgo.duplicate","role":"flow","first":"source"},
			{"type":"pgo.duplicate","role":"hierarchy","first":"target"}
		]}`, "graph.relations[1]: duplicate relation type"},
		{"lens id", `,"graph":{"lenses":[` + lens + `,` + lens + `]}`, "graph.lenses[1]: duplicate lens id"},
		{"groupBy per type", `,"graph":{"types":[
			{"target":{"provider":"pgo","type":"clusters"},"when":[{"field":"phase","op":"eq","value":"active"}],"groupBy":{"fact":"phase"}},
			{"target":{"provider":"pgo","type":"clusters"},"when":[{"field":"phase","op":"eq","value":"pending"}],"groupBy":{"fact":"state"}}
		]}`, "graph.types[1]: only one groupBy per type"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rejectGraphTestPack(t, tc.members, tc.message, "pgo.duplicate", "duplicate-preset")
		})
	}
}

func TestGraphPackKeepsDistinctSelectorsForTheSameType(t *testing.T) {
	pack := mustGraphTestPack(t, "pgo", "selectors", `{"types":[
		{"target":{"provider":"pgo","type":"clusters"},"when":[{"field":"phase","op":"eq","value":"active"}],"tier":1,"chips":[{"fact":"phase"}]},
		{"target":{"provider":"pgo","type":"clusters"},"when":[{"field":"phase","op":"eq","value":"pending"}],"tier":3}
	]}`)
	require.NotNil(t, pack.Graph)
	require.Empty(t, pack.GraphWarnings)
	require.Len(t, pack.Graph.Types, 2)
	require.Equal(t, "phase", graphTestChipNames(pack.Graph.Types[0].Chips))
	require.Equal(t, []visuals.Selector{eq("phase", visuals.StringScalar("active"))}, pack.Graph.Types[0].When)
	require.NotNil(t, pack.Graph.Types[0].Tier)
	require.Equal(t, 1, *pack.Graph.Types[0].Tier)
	require.Equal(t, []visuals.Selector{eq("phase", visuals.StringScalar("pending"))}, pack.Graph.Types[1].When)
	require.NotNil(t, pack.Graph.Types[1].Tier)
	require.Equal(t, 3, *pack.Graph.Types[1].Tier)
}
