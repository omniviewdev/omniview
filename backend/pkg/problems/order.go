package problems

import (
	"bytes"
	"cmp"
	"slices"
)

// compareItems is the order of the list: the more severe first, then the source's name, then the target's, what has none
// last, then the source and the key.
func compareItems(a, b *item) int {
	x, y := &a.said, &b.said
	return cmp.Or(
		cmp.Compare(y.Severity.Rank(), x.Severity.Rank()),
		bytes.Compare(a.sourceOrder, b.sourceOrder),
		compareNone(x.TargetName, y.TargetName),
		bytes.Compare(a.targetOrder, b.targetOrder),
		compareSources(x.Source, y.Source),
		cmp.Compare(x.Key, y.Key),
	)
}

// compareNone puts a name before no name.
func compareNone(a, b string) int {
	switch {
	case (a == "") == (b == ""):
		return 0
	case a == "":
		return 1
	default:
		return -1
	}
}

// items are all that is held, in the order of the list. mu is held.
func (r *Registry) items() []*item {
	out := make([]*item, 0, r.count)
	for _, held := range r.sources {
		for _, it := range held {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, compareItems)
	return out
}
