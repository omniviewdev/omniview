package problems

import (
	"slices"
	"strings"
)

// orderOf is the place of a record in the list, as bytes that compare: the more severe first, then the source's name,
// then the target's, what has none last, then the source and the key. The two names are collation keys.
func orderOf(record *Record, sourceName, targetName []byte) string {
	var out strings.Builder
	// Each part ends with two bytes that sort before any byte of a longer part, so that the parts compare one by one.
	part := func(text string) {
		out.WriteString(strings.ReplaceAll(text, "\x00", "\x00\xff"))
		out.WriteString("\x00\x01")
	}
	const ranks = 6
	out.WriteByte(byte(ranks - record.Severity.Rank())) //nolint:gosec // A rank is 0 to 6.
	part(string(sourceName))
	if record.TargetName == "" {
		out.WriteByte(1)
	} else {
		out.WriteByte(0)
	}
	part(string(targetName))
	part(record.Source.Name)
	part(record.Source.Plugin)
	part(record.Source.Connection)
	part(record.Source.Window)
	out.WriteString(record.Key)
	return out.String()
}

// items are all that is held, in the order of the list. mu is held.
func (r *Registry) items() []*item {
	out := make([]*item, 0, r.count)
	for _, held := range r.sources {
		for _, it := range held {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b *item) int { return strings.Compare(a.said.Order, b.said.Order) })
	return out
}
