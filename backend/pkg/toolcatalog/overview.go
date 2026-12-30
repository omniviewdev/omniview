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
	Reading  bool                     `json:"reading"`
	// Cut says that plugins or kinds were left out to keep the overview in its budget.
	Cut bool `json:"cut"`
}

type OverviewPlugin struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OverviewKind struct {
	Kind    string `json:"kind"`
	Entries int    `json:"entries"`
}

// byEntries are the kinds, the one with the most entries first.
func byEntries(kinds map[string]int) []OverviewKind {
	out := make([]OverviewKind, 0, len(kinds))
	for kind, entries := range kinds {
		out = append(out, OverviewKind{Kind: kind, Entries: entries})
	}
	slices.SortFunc(out, func(a, b OverviewKind) int {
		return cmp.Or(cmp.Compare(b.Entries, a.Entries), cmp.Compare(a.Kind, b.Kind))
	})
	return out
}

// overviewOf counts the visible entries of s by plugin, lane, effect and resource kind, within its budget.
func overviewOf(s *Snapshot, access Access, done <-chan struct{}) *Overview {
	out := &Overview{
		Plugins: []OverviewPlugin{}, Lanes: make(map[Lane]int), Effects: make(map[sdkaction.Effect]int), Kinds: []OverviewKind{},
		Complete: false, Reading: false, Cut: false,
	}
	visible, unlistable := map[string]bool{}, false
	view := until(done, access.view(visible))
	plugins := map[string]bool{}
	kinds := map[string]int{}
	for _, entry := range s.Entries {
		if _, visible := view(entry); !visible {
			continue
		}
		if entry.words.unlistable {
			unlistable = true
			continue
		}
		plugins[entry.Plugin] = true
		out.Lanes[entry.Lane]++
		out.Effects[entry.Effect]++
		if entry.Resource != nil && entry.Resource.Kind != "" {
			kinds[entry.Resource.Kind]++
		}
	}
	proof := s.proof(access, visible)
	proof.Complete = proof.Complete && !unlistable
	out.Reading = proof.Reading
	counted := byEntries(kinds)
	// The size is taken with what is longest for Complete and Cut, then added to item by item. Plugins are listed before
	// kinds, so that the kinds are what goes first.
	var encoded bytes.Buffer
	used := rowSize(&encoded, out)
	fits := func(item any, first bool) bool {
		size := rowSize(&encoded, item)
		if !first {
			size += len(",")
		}
		if used+size > maxOverviewBytes {
			return false
		}
		used += size
		return true
	}
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		plugin := OverviewPlugin{ID: id, Name: cmp.Or(s.Plugins[id], id)}
		if !fits(plugin, len(out.Plugins) == 0) {
			out.Cut, proof.Complete = true, false
			break
		}
		out.Plugins = append(out.Plugins, plugin)
	}
	for _, kind := range counted[:min(len(counted), maxOverviewKinds)] {
		if len(out.Plugins) < len(plugins) || !fits(kind, len(out.Kinds) == 0) {
			out.Cut = true
			break
		}
		out.Kinds = append(out.Kinds, kind)
	}
	out.Complete = proof.Complete
	return out
}
