package namesearch

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"math/bits"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

const (
	diskAllGroup             = "\x01"
	diskSignalsGroup         = "\x02"
	diskTermGroup       byte = 3
	diskTermPrefixGroup byte = 4
	diskFacetGroup      byte = 5
	diskScopeGroup      byte = 6
	diskNameGroup       byte = 7
	diskRawNameGroup    byte = 8
	diskGramGroup       byte = 16 // Eight tags for the encoded width of the packed gram.

	diskTermPrefixRunes   = 4
	diskRankNameBytes     = 64
	diskStablePrefixBytes = 8
	diskFieldEscape       = 0xff
	diskBitsPerByte       = 8
	diskGramWidths        = 8 // Encoded byte widths possible for a packed gram.
)

// Posting groups are prefix-free. In variable fields 00 ends the field and
// 00 FF represents NUL, preserving byte order even for arbitrary strings.
func appendDiskText(dst []byte, text string) []byte {
	for {
		at := strings.IndexByte(text, 0)
		if at < 0 {
			return append(dst, text...)
		}
		dst = append(append(dst, text[:at]...), 0, diskFieldEscape)
		text = text[at+1:]
	}
}

func appendDiskField(dst []byte, text string) []byte {
	return append(appendDiskText(dst, text), 0, 0)
}

func appendDiskTextKey(dst []byte, kind byte, text string) []byte {
	return appendDiskField(append(dst, kind), text)
}

func diskTextKey(kind byte, text string) string {
	var scratch [32]byte
	return string(appendDiskTextKey(scratch[:0], kind, text))
}

func appendDiskFacetKey(dst []byte, f field, text string) []byte {
	return appendDiskField(append(dst, diskFacetGroup, byte(f)), text)
}

func diskFacetKey(f field, text string) string {
	var scratch [32]byte
	return string(appendDiskFacetKey(scratch[:0], f, text))
}

func appendDiskNameKey(dst []byte, text string, length int) []byte {
	key := binary.BigEndian.AppendUint16(append(dst, diskNameGroup), diskLength(length))
	return appendDiskField(key, text)
}

func diskNameKey(text string, length int) string {
	var scratch [32]byte
	return string(appendDiskNameKey(scratch[:0], text, length))
}

func diskGramKey(gram uint64) string {
	var key [1 + diskGramWidths]byte
	return string(encodeDiskGramKey(&key, gram))
}

func appendDiskGramKey(dst []byte, gram uint64) []byte {
	var key [1 + diskGramWidths]byte
	return append(dst, encodeDiskGramKey(&key, gram)...)
}

func diskGramKeySize(gram uint64) int {
	return 1 + (bits.Len64(gram)+diskBitsPerByte-1)/diskBitsPerByte
}

func encodeDiskGramKey(key *[1 + diskGramWidths]byte, gram uint64) []byte {
	binary.BigEndian.PutUint64(key[1:], gram)
	width := diskGramKeySize(gram) - 1
	at := len(key) - width - 1
	key[at] = diskGramGroup + byte(width-1) //nolint:gosec // A nonzero uint64 occupies one to eight bytes.
	return key[at:]
}

func diskPostingGroupLen(key []byte) int {
	if len(key) == 0 {
		return 0
	}
	start := 1
	switch key[0] {
	case diskAllGroup[0], diskSignalsGroup[0]:
		return 1
	case diskFacetGroup:
		start++
	case diskNameGroup:
		start += diskRankLengthBytes
	case diskTermGroup, diskTermPrefixGroup, diskScopeGroup, diskRawNameGroup:
	default:
		width := int(key[0]) - int(diskGramGroup) + 1
		if n := start + width; width > 0 && width <= diskGramWidths && n <= len(key) {
			return n
		}
		return 0
	}
	for at := start; at+1 < len(key); at++ {
		if key[at] != 0 {
			continue
		}
		at++
		switch key[at] {
		case 0:
			return at + 1
		case diskFieldEscape:
		default:
			return 0
		}
	}
	return 0
}

func diskWordPrefix(word string) string {
	at := 0
	for range diskTermPrefixRunes {
		if at == len(word) {
			return word
		}
		_, n := utf8.DecodeRuneInString(word[at:])
		at += n
	}
	return word[:at]
}

func diskLength(length int) uint16 {
	return uint16(length) //nolint:gosec // Names and one-edit variants are bounded below uint16.
}

// Only a strict prefix comparison can rule out a candidate. Omit the stable
// key if the name itself is clipped: unseen name bytes outrank any tie key.
func appendDiskRank(dst []byte, length int, name, stableKey string) []byte {
	dst = binary.BigEndian.AppendUint16(dst, diskLength(length))
	if len(name) > diskRankNameBytes {
		name, stableKey = name[:diskRankNameBytes], ""
	}
	dst = appendDiskField(dst, name)
	return appendDiskField(dst, stableKey[:min(len(stableKey), diskStablePrefixBytes)])
}

type diskGroupRef struct{ start, end int }

// The writer reuses this scratch for one side of an upsert. Groups and rank
// borrow its buffers until the next prepare and never alias document fields.
// Keep grams packed until the compact writer needs to encode a key.
type diskPostingEntry struct {
	text   []byte
	groups []diskGroupRef
	grams  []uint64
	rank   []byte
}

func (e *diskPostingEntry) group(ref diskGroupRef) []byte {
	return e.text[ref.start:ref.end:ref.end]
}

func (e *diskPostingEntry) addGroup(text []byte) {
	e.groups = append(e.groups, diskGroupRef{start: len(e.text), end: len(text)})
	e.text = text
}

// Keep one complete name for exact and typo lookups. Prefix queries reuse
// the bounded rank suffix rather than indexing every name prefix.
func (e *diskPostingEntry) prepare(d *Document) bool {
	e.text, e.groups, e.grams, e.rank = e.text[:0], e.groups[:0], e.grams[:0], nil
	if d.ID == "" {
		return false
	}
	name, ok := normalizedName(d.Name)
	if !ok {
		return false
	}
	length := utf8.RuneCountInString(name)
	e.addGroup(append(e.text, diskAllGroup...))
	e.addGroup(appendDiskNameKey(e.text, name, length))
	e.addGroup(appendDiskTextKey(e.text, diskRawNameGroup, d.Name))
	if d.Signals.Usage != 0 || d.Signals.UpdatedAt != 0 {
		e.addGroup(append(e.text, diskSignalsGroup...))
	}
	if d.Namespace != "" {
		e.addGroup(appendDiskTextKey(e.text, diskScopeGroup, d.Namespace))
	}
	e.addFacets(d)
	for gram := range grams(name, 1, trigramWidth) {
		e.grams = append(e.grams, gram)
	}
	// ASCII token folding only lowercases substrings of the whole name.
	termGrams := !textfold.IsASCII(d.Name)
	textfold.VisitTerms(d.Name, func(term string) { e.addTerm(term, termGrams) })
	slices.Sort(e.grams)
	e.grams = slices.Compact(e.grams)
	slices.SortFunc(e.groups, func(a, b diskGroupRef) int { return bytes.Compare(e.group(a), e.group(b)) })
	e.groups = slices.CompactFunc(e.groups, func(a, b diskGroupRef) bool { return bytes.Equal(e.group(a), e.group(b)) })
	at := len(e.text)
	e.text = appendDiskRank(e.text, length, name, cmp.Or(d.StableKey, d.ID))
	e.rank = e.text[at:]
	return true
}

func (e *diskPostingEntry) addFacets(d *Document) {
	primary, aliases := foldDocumentFacets(d)
	for f, value := range primary {
		if value != "" {
			e.addGroup(appendDiskFacetKey(e.text, field(f), value))
		}
		if alias := aliases[f]; alias != "" {
			e.addGroup(appendDiskFacetKey(e.text, field(f), alias))
		}
	}
}

func (e *diskPostingEntry) addTerm(term string, termGrams bool) {
	e.addGroup(appendDiskTextKey(e.text, diskTermGroup, term))
	prefix := diskWordPrefix(term)
	for at := range prefix {
		if at != 0 {
			e.addGroup(appendDiskTextKey(e.text, diskTermPrefixGroup, prefix[:at]))
		}
	}
	e.addGroup(appendDiskTextKey(e.text, diskTermPrefixGroup, prefix))
	if !termGrams {
		return
	}
	// A token prefix follows token folding, not whole-name folding.
	for gram := range grams(term, trigramWidth, trigramWidth) {
		e.grams = append(e.grams, gram)
	}
}
