package toolcatalog

import (
	"bytes"
	"cmp"
	"maps"
	"slices"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	maxOverviewKinds = 20
	maxOverviewBytes = 4096
)

// Overview says what there is to search, of what the view allows.
type Overview struct {
	Plugins  []OverviewPlugin         `json:"plugins"`
	Lanes    map[Lane]int             `json:"lanes"`
	Effects  map[sdkaction.Effect]int `json:"effects"`
	Kinds    []OverviewKind           `json:"kinds"`
	Complete bool                     `json:"complete"`
}

type OverviewPlugin struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OverviewKind struct {
	Kind    string `json:"kind"`
	Entries int    `json:"entries"`
}

// overviewOf counts the visible entries of s by plugin, lane, effect and resource kind, within its budget.
func overviewOf(s *Snapshot, view View) *Overview {
	out := &Overview{
		Plugins: nil, Lanes: make(map[Lane]int), Effects: make(map[sdkaction.Effect]int), Kinds: nil, Complete: s.ResourcesComplete,
	}
	plugins := map[string]bool{}
	kinds := map[string]int{}
	for _, entry := range s.Entries {
		if _, visible := view(entry); !visible {
			continue
		}
		if s.Omitted[entry.Plugin] > 0 {
			out.Complete = false
		}
		plugins[entry.Plugin] = true
		out.Lanes[entry.Lane]++
		out.Effects[entry.Effect]++
		if entry.Resource != nil && entry.Resource.Kind != "" {
			kinds[entry.Resource.Kind]++
		}
	}
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		out.Plugins = append(out.Plugins, OverviewPlugin{ID: id, Name: cmp.Or(s.Plugins[id], id)})
	}
	for kind, entries := range kinds {
		out.Kinds = append(out.Kinds, OverviewKind{Kind: kind, Entries: entries})
	}
	slices.SortFunc(out.Kinds, func(a, b OverviewKind) int {
		return cmp.Or(cmp.Compare(b.Entries, a.Entries), cmp.Compare(a.Kind, b.Kind))
	})
	out.Kinds = out.Kinds[:min(len(out.Kinds), maxOverviewKinds)]
	// The kinds go first, then plugins from the end.
	var encoded bytes.Buffer
	for rowSize(&encoded, out) > maxOverviewBytes && len(out.Kinds)+len(out.Plugins) > 0 {
		if len(out.Kinds) > 0 {
			out.Kinds = out.Kinds[:len(out.Kinds)-1]
		} else {
			out.Plugins = out.Plugins[:len(out.Plugins)-1]
		}
	}
	return out
}
