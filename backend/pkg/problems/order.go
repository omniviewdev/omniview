package problems

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// The labels that say what a record of a check is of, what it is within, and what owns what it is about.
const (
	checkLabel     = "check"
	scopeLabels    = "scope."
	ownerLabel     = "owner"
	ownerKindLabel = "ownerKind"
	typeLabel      = "type"
)

// groupOf is what records share that one check of one source says about things of one owner within one scope, at one
// severity: "" for a record without a check or an owner.
func groupOf(record *Record) string {
	if record.Labels[checkLabel] == "" || record.Labels[ownerLabel] == "" {
		return ""
	}
	parts := []string{record.Source.Name, record.Source.Plugin, record.Source.Connection, record.Source.Window, string(record.Severity)}
	for _, name := range slices.Sorted(maps.Keys(record.Labels)) {
		if name == checkLabel || name == ownerLabel || name == ownerKindLabel || strings.HasPrefix(name, scopeLabels) {
			parts = append(parts, name, record.Labels[name])
		}
	}
	// A list of texts always encodes.
	encoded, _ := json.Marshal(parts)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:12])
}

// within is false for what a check finds of something that is inside no scope, which is listed
// before the rest of those as severe: much inside the scopes can fail because of it, and a list that is cut short
// must not lose it.
func within(record *Record) bool {
	if record.Labels[checkLabel] == "" {
		return true
	}
	for name := range record.Labels {
		if strings.HasPrefix(name, scopeLabels) {
			return true
		}
	}
	return false
}

// orderOf is the place of a record in the list, as bytes that compare: the more severe first, then what a check finds of
// something inside no scope, then the source's name, then the target's, what has none last, then the source and the key.
// The names are collation keys. A record of a group is placed by the owner's name in place of its target's, then by the
// group, so that the members of one stand together and a row of them keeps its place as they come and go.
func orderOf(record *Record, sourceName, targetName, owner []byte) string {
	var out strings.Builder
	// Each part ends with two bytes that sort before any byte of a longer part, so that the parts compare one by one.
	part := func(text string) {
		out.WriteString(strings.ReplaceAll(text, "\x00", "\x00\xff"))
		out.WriteString("\x00\x01")
	}
	const ranks = 6
	out.WriteByte(byte(ranks - record.Severity.Rank())) //nolint:gosec // A rank is 0 to 6.
	if within(record) {
		out.WriteByte(1)
	} else {
		out.WriteByte(0)
	}
	part(string(sourceName))
	switch {
	case record.Group != "":
		out.WriteByte(0)
		part(string(owner))
		part(record.Group)
	case record.TargetName == "":
		out.WriteByte(1)
	default:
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
