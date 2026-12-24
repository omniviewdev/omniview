package derived

import (
	"reflect"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// applyGraphBudget runs before publication, including for plugins loaded from
// a directory without archive validation. Disabled packs still count towards
// their plugin's limits. Keep unrelated styles when a graph section overflows.
func applyGraphBudget(loaded []*loadedPack) {
	if !slices.ContainsFunc(loaded, func(p *loadedPack) bool {
		return p.pack.Graph != nil || len(p.pack.GraphWarnings) != 0
	}) {
		return
	}
	slices.SortFunc(loaded, comparePackID)
	var budget visuals.GraphBudget
	for _, held := range loaded {
		for _, message := range held.pack.GraphWarnings {
			held.issues = append(held.issues, Issue{Rule: -1, ID: "", Message: message})
		}
		if err := budget.Add(held.pack.Graph); err != nil {
			held.issues = append(held.issues, Issue{Rule: -1, ID: "", Message: "Graph hints ignored: " + err.Error()})
			filtered := *held.pack
			filtered.Graph = nil
			held.pack = &filtered
		}
	}
}

// graphIndex groups declarations by the provider that can use them. The index
// and its projections are used only at pack changes and first type discovery.
type graphIndex map[string]*providerGraph

type providerGraph struct {
	hints visuals.GraphHints
	views map[string]*visuals.GraphHints
}

func (g graphIndex) forProvider(provider string) *visuals.GraphHints {
	p := g[provider]
	if p == nil {
		p = new(providerGraph)
		g[provider] = p
	}
	return &p.hints
}

// enabled is in pack ID order. Preserve declaration order within each pack,
// including selectors: the window tests them against each node's recorded facts.
func compileGraphHints(enabled []*loadedPack) graphIndex {
	var index graphIndex
	for _, held := range enabled {
		hints := held.pack.Graph
		if hints == nil {
			continue
		}
		if index == nil {
			index = make(graphIndex)
		}
		if len(hints.Relations) != 0 || len(hints.Lenses) != 0 {
			owner := index.forProvider(held.pack.Plugin)
			owner.Relations = append(owner.Relations, hints.Relations...)
			owner.Lenses = append(owner.Lenses, hints.Lenses...)
		}
		for i := range hints.Types {
			hint := &hints.Types[i]
			target := index.forProvider(hint.Target.Provider)
			target.Types = append(target.Types, *hint)
		}
	}
	return index
}

// reuse keeps the projections of unaffected providers and reports whether all
// providers are unchanged. No graph comparison runs on entity updates.
func (g graphIndex) reuse(previous graphIndex) bool {
	same := len(g) == len(previous)
	for provider, p := range g {
		if old := previous[provider]; old != nil && reflect.DeepEqual(&old.hints, &p.hints) {
			g[provider] = old
		} else {
			same = false
		}
	}
	return same
}

// Exact, prefix and universal targets nest. Types with the same most specific
// match therefore share the entire projection, including broader declarations.
func (p *providerGraph) pattern(typ string) string {
	best := ""
	for i := range p.hints.Types {
		pattern := p.hints.Types[i].Target.Type
		if pattern == typ {
			return pattern
		}
		if len(pattern) > len(best) && matchesPattern(pattern, typ) {
			best = pattern
		}
	}
	return best
}

func (g graphIndex) project(provider, typ string, previous graphIndex) *visuals.GraphHints {
	p := g[provider]
	if p == nil {
		return nil
	}
	key := p.pattern(typ)
	if key == "" && len(p.hints.Relations) == 0 && len(p.hints.Lenses) == 0 {
		return nil
	}
	if view := p.views[key]; view != nil {
		return view
	}
	view := &visuals.GraphHints{Relations: p.hints.Relations, Types: nil, Lenses: p.hints.Lenses}
	if key != "" {
		for i := range p.hints.Types {
			hint := &p.hints.Types[i]
			if matchesPattern(hint.Target.Type, typ) {
				view.Types = append(view.Types, *hint)
			}
		}
	}
	// Pointer identity is part of the style key. A partial pack reload must
	// not churn IDs or send deltas for projections whose contents did not change.
	if old := previous[provider]; old != nil && reflect.DeepEqual(old.views[key], view) {
		view = old.views[key]
	}
	if p.views == nil {
		p.views = make(map[string]*visuals.GraphHints)
	}
	p.views[key] = view
	return view
}
