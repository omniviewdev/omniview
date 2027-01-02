package derived

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

func observeGraphTestTypes(engine *Engine, provider string, types ...string) {
	descriptors := make([]resourcev2.ResourceType, len(types))
	for i, typ := range types {
		descriptors[i].Type = typ
	}
	engine.ObserveCatalog(provider, "test", resourcev2.Catalog{Provider: provider, Types: descriptors, Revision: "1"})
}

func TestGraphHintsResolveOnlyForApplicableTypes(t *testing.T) {
	const (
		cluster = "pgo::v1::PostgresCluster"
		pod     = "core::v1::Pod"
		job     = "batch::v1::Job"
	)
	engine := NewEngine(Options{})
	// The plugin pack must resolve for both previously known and newly discovered types.
	observeGraphTestTypes(engine, "kubernetes", pod, job, "core::v1::Service")
	graph := strings.Replace(pgoGraphExample, `"lenses": []`, `"lenses": [`+fmt.Sprintf(graphTestLens, "operator")+`]`, 1)
	pack := mustGraphTestPack(t, "pgo", "operator", graph)
	require.Empty(t, pack.GraphWarnings)
	engine.SetPluginPacks(t.Context(), "pgo", []visuals.Pack{pack}, nil)
	observeGraphTestTypes(engine, "pgo", cluster, "pgo::v1::Backup")

	types := engine.TypeStyles()
	owner := types["type:pgo/"+cluster]
	require.NotNil(t, owner)
	require.NotNil(t, owner.Graph)
	require.Len(t, owner.Graph.Types, 1)
	require.Equal(t, cluster, owner.Graph.Types[0].Target.Type)
	require.NotNil(t, owner.Graph.Types[0].Tier)
	require.Zero(t, *owner.Graph.Types[0].Tier)
	require.Equal(t, []visuals.GraphRelationHint{{Type: "pgo.replicates", Role: "flow", First: "source"}}, owner.Graph.Relations)
	require.Len(t, owner.Graph.Lenses, 1)
	lensJSON, err := json.Marshal(owner.Graph.Lenses[0])
	require.NoError(t, err)
	require.JSONEq(t, fmt.Sprintf(graphTestLens, "operator"), string(lensJSON))

	backup := types["type:pgo/pgo::v1::Backup"]
	require.NotNil(t, backup)
	require.NotNil(t, backup.Graph)
	require.Empty(t, backup.Graph.Types)
	require.Equal(t, owner.Graph.Lenses, backup.Graph.Lenses)

	for _, kind := range []string{pod, job} {
		style := types["type:kubernetes/"+kind]
		require.NotNil(t, style, kind)
		require.NotNil(t, style.Graph, kind)
		require.Empty(t, style.Graph.Lenses, "owner lenses must not cross providers")
		require.Empty(t, style.Graph.Relations, "foreign type hints do not carry owner relation declarations")
		require.Len(t, style.Graph.Types, 1, kind)
		hint := style.Graph.Types[0]
		require.Equal(t, kind, hint.Target.Type)
		require.Equal(t, []visuals.Selector{{Field: "pgo.cluster", Op: visuals.OpPresent}}, hint.When)
		if kind == pod {
			require.Equal(t, &visuals.GraphFactHint{Fact: "pgo.role"}, hint.GroupBy)
			require.Len(t, hint.Chips, 2)
			require.Equal(t, "pgo.lagMs", hint.Chips[1].Fact)
			require.Equal(t, "duration", hint.Chips[1].Format)
			require.NotNil(t, hint.Chips[1].AttentionAbove)
			require.InDelta(t, 1000, *hint.Chips[1].AttentionAbove, 0)
		} else {
			require.Equal(t, &visuals.GraphFoldHint{AtLeast: 2}, hint.Fold)
		}
	}
	require.NotContains(t, types, "type:kubernetes/core::v1::Service")
}

func TestGraphLineHintsReachTheStyleOfTheirType(t *testing.T) {
	pack := mustGraphTestPack(t, "dns", "kinds", `{"types":[{
		"target":{"provider":"dns","type":"dns::v1::Record"},
		"when":[{"field":"routing","op":"eq","value":"Weighted"}],
		"line":{"tone":"orange","label":"Weighted","relations":["exposes"]}}]}`)
	engine := NewEngine(Options{})
	engine.SetPluginPacks(t.Context(), "dns", []visuals.Pack{pack}, nil)
	observeGraphTestTypes(engine, "dns", "dns::v1::Record")

	style := engine.TypeStyles()["type:dns/dns::v1::Record"]
	require.NotNil(t, style)
	require.NotNil(t, style.Graph)
	require.Len(t, style.Graph.Types, 1)
	wire, err := json.Marshal(style.Graph.Types[0].Line)
	require.NoError(t, err)
	require.JSONEq(t, `{"tone":"orange","label":"Weighted","relations":["exposes"]}`, string(wire))
}

type graphTestWindow struct {
	serviceWindow
	events []graphTestEvent
}

type graphTestEvent struct {
	topic string
	data  []any
}

func (w *graphTestWindow) EmitEvent(topic string, data ...any) bool {
	w.events = append(w.events, graphTestEvent{topic: topic, data: data})
	return true
}

func graphTestFlush(t *testing.T, service *ResourceVisuals, held *visualWindow, window *graphTestWindow, change func()) *VisualsEvent {
	t.Helper()
	// Drive the real coalescing and flush path without waiting for its wall-clock timer.
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	service.mu.Lock()
	held.timer = timer
	service.mu.Unlock()
	window.events = nil
	change()
	service.flush(held)
	if len(window.events) == 0 {
		return nil
	}
	require.Len(t, window.events, 1)
	event := window.events[0]
	require.Equal(t, EventVisuals, event.topic)
	require.Len(t, event.data, 1)
	delta, ok := event.data[0].(VisualsEvent)
	require.True(t, ok)
	return &delta
}

func graphTestLifecyclePack(t *testing.T, phase string) visuals.Pack {
	t.Helper()
	const types = `,"types":[{"target":{"provider":"fixture","type":"styled"},"style":{"icon":"box","tone":"blue"}}]`
	members := types
	if phase != "" {
		members += fmt.Sprintf(`,"graph":{"types":[
			{"target":{"provider":"fixture","type":"workloads"},"when":[{"field":"phase","op":"eq","value":%q}],"tier":0},
			{"target":{"provider":"fixture","type":"styled"},"form":"dot"}
		]}`, phase)
	}
	pack, err := readGraphTestPack("fixture", "graph", members)
	require.NoError(t, err)
	require.Empty(t, pack.GraphWarnings)
	return pack
}

func TestGraphHintsFollowPackLifecycleInVisualSnapshotsAndDeltas(t *testing.T) {
	const (
		workloads = "type:fixture/workloads"
		styled    = "type:fixture/styled"
	)
	engine := NewEngine(Options{})
	observeGraphTestTypes(engine, "fixture", "workloads", "styled")
	service := NewResourceVisuals(engine, invocation.NewWindowRealm(nil), nil)
	window := &graphTestWindow{serviceWindow: serviceWindow{id: 1}}
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	snapshot := func() TypesSnapshot {
		t.Helper()
		current, err := service.Types(ctx)
		require.NoError(t, err)
		return current
	}
	before := snapshot()
	require.Empty(t, before.Types)
	require.Equal(t, EventVisuals, before.Topic)
	held, err := service.window(ctx)
	require.NoError(t, err)

	flush := func(change func()) *VisualsEvent { return graphTestFlush(t, service, held, window, change) }
	load := func(phase string) *VisualsEvent {
		pack := graphTestLifecyclePack(t, phase)
		return flush(func() { engine.SetPluginPacks(ctx, "fixture", []visuals.Pack{pack}, nil) })
	}
	settings := func(disabled ...string) *VisualsEvent {
		return flush(func() { engine.SetUserRules(Rules{disabled: disabled}, nil) })
	}

	added := load("ready")
	require.NotNil(t, added)
	require.Equal(t, before.Epoch, added.Epoch)
	require.Empty(t, added.Clear)
	loaded := snapshot()
	require.Len(t, loaded.Types, 2)
	workloadStyle, styledStyle := loaded.Types[workloads], loaded.Types[styled]
	require.NotNil(t, workloadStyle)
	require.NotNil(t, workloadStyle.Graph)
	require.NotNil(t, styledStyle)
	require.Equal(t, "box", styledStyle.Icon)
	require.Equal(t, visuals.ToneBlue, styledStyle.Tone)
	require.ElementsMatch(t, []Binding{{Key: workloads, Style: workloadStyle}, {Key: styled, Style: styledStyle}}, added.Set)

	encoded, err := json.Marshal(Binding{Key: workloads, Style: workloadStyle})
	require.NoError(t, err)
	require.JSONEq(t, fmt.Sprintf(`[%q,{"id":%d,"graph":{"types":[
		{"target":{"provider":"fixture","type":"workloads"},"when":[{"field":"phase","op":"eq","value":"ready"}],"tier":0}
	]}}]`, workloads, workloadStyle.ID), string(encoded))

	// Reloading equal JSON must keep ids and produce no changes.
	require.Nil(t, load("ready"))
	require.Equal(t, workloadStyle.ID, snapshot().Types[workloads].ID)

	changed := load("waiting")
	require.NotNil(t, changed)
	require.Empty(t, changed.Clear)
	updated := snapshot()
	updatedWorkload := updated.Types[workloads]
	require.NotNil(t, updatedWorkload)
	require.NotNil(t, updatedWorkload.Graph)
	require.NotEqual(t, workloadStyle.ID, updatedWorkload.ID)
	require.Equal(t, styledStyle.ID, updated.Types[styled].ID)
	require.Equal(t, []Binding{{Key: workloads, Style: updatedWorkload}}, changed.Set)
	require.Equal(t, []visuals.Selector{eq("phase", visuals.StringScalar("ready"))}, workloadStyle.Graph.Types[0].When)
	require.Equal(t, []visuals.Selector{eq("phase", visuals.StringScalar("waiting"))}, updatedWorkload.Graph.Types[0].When)

	disabled := settings("fixture/graph")
	require.NotNil(t, disabled)
	require.Empty(t, disabled.Set)
	require.ElementsMatch(t, []string{workloads, styled}, disabled.Clear)
	require.Empty(t, snapshot().Types)
	require.Nil(t, load("latest"), "reloading a disabled pack must not restore its hints")
	require.Empty(t, snapshot().Types)

	enabled := settings()
	require.NotNil(t, enabled)
	require.Empty(t, enabled.Clear)
	restored := snapshot().Types
	require.ElementsMatch(t, []Binding{{Key: workloads, Style: restored[workloads]}, {Key: styled, Style: restored[styled]}}, enabled.Set)
	require.Equal(t, []visuals.Selector{eq("phase", visuals.StringScalar("latest"))}, restored[workloads].Graph.Types[0].When)

	droppedGraph := load("")
	require.NotNil(t, droppedGraph)
	require.Equal(t, []string{workloads}, droppedGraph.Clear)
	require.Len(t, droppedGraph.Set, 1)
	style := droppedGraph.Set[0].Style
	require.Equal(t, styled, droppedGraph.Set[0].Key)
	require.NotNil(t, style)
	require.Nil(t, style.Graph)
	require.Equal(t, styledStyle.Icon, style.Icon)
	require.Equal(t, styledStyle.Tone, style.Tone)
	require.Equal(t, map[string]*VisualStyle{styled: style}, snapshot().Types)

	unloaded := flush(func() { engine.SetPluginPacks(ctx, "fixture", nil, nil) })
	require.NotNil(t, unloaded)
	require.Empty(t, unloaded.Set)
	require.Equal(t, []string{styled}, unloaded.Clear)
	require.Empty(t, snapshot().Types)
}

func TestGraphHintsInternEqualStylesButSeparateGraphDifferences(t *testing.T) {
	engine := NewEngine(Options{})
	observeGraphTestTypes(engine, "fixture", "one", "two", "three")
	pack := mustGraphTestPack(t, "fixture", "shared", `{"types":[
		{"target":{"provider":"fixture","type":"*"},"form":"dot"},
		{"target":{"provider":"fixture","type":"three"},"tier":3}
	]}`)
	engine.SetPluginPacks(t.Context(), "fixture", []visuals.Pack{pack}, nil)

	styles := engine.TypeStyles()
	one, two, three := styles["type:fixture/one"], styles["type:fixture/two"], styles["type:fixture/three"]
	require.NotNil(t, one)
	require.NotNil(t, two)
	require.NotNil(t, three)
	require.Equal(t, one.ID, two.ID)
	require.NotEqual(t, one.ID, three.ID)
}

func TestGraphHintsBoundLensesAcrossPacksByPlugin(t *testing.T) {
	engine := NewEngine(Options{})
	observeGraphTestTypes(engine, "fixture", "items")
	observeGraphTestTypes(engine, "other", "items")
	lenses := func(ids ...string) string {
		presets := make([]string, len(ids))
		for i, id := range ids {
			presets[i] = fmt.Sprintf(graphTestLens, id)
		}
		return `{"lenses":[` + strings.Join(presets, ",") + `]}`
	}

	first := mustGraphTestPack(t, "fixture", "a", lenses("a1", "a2", "a3", "a4"))
	second := mustGraphTestPack(t, "fixture", "b", lenses("b1", "b2", "b3", "b4"))
	excess, err := readGraphTestPack("fixture", "c", `,"graph":`+lenses("c1")+`,
		"types":[{"target":{"provider":"fixture","type":"items"},"style":{"icon":"box"}}]`)
	require.NoError(t, err)
	other := mustGraphTestPack(t, "other", "a", lenses("a1"))
	engine.SetPluginPacks(t.Context(), "fixture", []visuals.Pack{excess, second, first}, nil)
	engine.SetPluginPacks(t.Context(), "other", []visuals.Pack{other}, nil)

	styles := engine.TypeStyles()
	fixtureStyle, otherStyle := styles["type:fixture/items"], styles["type:other/items"]
	require.NotNil(t, fixtureStyle)
	require.NotNil(t, otherStyle)
	require.Equal(t, "box", fixtureStyle.Icon, "an over-budget graph must not discard ordinary styles")
	require.NotNil(t, fixtureStyle.Graph)
	got := make([]string, len(fixtureStyle.Graph.Lenses))
	for i, lens := range fixtureStyle.Graph.Lenses {
		got[i] = lens.ID
	}
	require.Equal(t, []string{"a1", "a2", "a3", "a4", "b1", "b2", "b3", "b4"}, got)
	require.NotNil(t, otherStyle.Graph)
	require.Len(t, otherStyle.Graph.Lenses, 1)
	require.Equal(t, "a1", otherStyle.Graph.Lenses[0].ID)
}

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

func readGraphTestPack(owner, name, members string) (visuals.Pack, error) {
	const path = "visuals/test.json"
	doc := fmt.Sprintf(`{"schema":"omniview.visuals/v1","id":%q%s}`, owner+"/"+name, members)
	return visuals.ParsePack(owner, fstest.MapFS{path: {Data: []byte(doc)}}, path)
}

func mustGraphTestPack(t *testing.T, owner, name, graph string) visuals.Pack {
	t.Helper()
	pack, err := readGraphTestPack(owner, name, `,"graph":`+graph)
	require.NoError(t, err)
	return pack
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
	const (
		selectors    = 8        // the most a hint has
		declarations = 296      // of the hints a style carries
		bytes        = 32 << 10 // of those hints
	)
	heavy := len(graphTestHints("a", "*", 1, selectors))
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
		{"wildcard declarations", graphTestHints("a", "*", declarations/2, 1), graphTestHints("b", "*", declarations/2+1, 1), "wildcard type hints"},
		{"wildcard bytes", graphTestHints("a", "*", bytes*6/10/heavy, selectors), graphTestHints("b", "*", bytes*6/10/heavy, selectors), "wildcard type hints"},
		{"declarations of one type", graphTestHints("a", "core::v1::Pod", declarations/2, 1), graphTestHints("b", "core::v1::Pod", declarations/2+1, 1), "the type"},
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
