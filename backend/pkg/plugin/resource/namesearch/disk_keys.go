package namesearch

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"strings"
	"unicode/utf8"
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

func diskTextKey(kind byte, text string) string {
	var scratch [32]byte
	return string(append(appendDiskText(append(scratch[:0], kind), text), 0, 0))
}

func diskFacetKey(f field, text string) string {
	var scratch [32]byte
	return string(append(appendDiskText(append(scratch[:0], diskFacetGroup, byte(f)), text), 0, 0))
}

func diskNameKey(text string, length int) string {
	var scratch [32]byte
	key := binary.BigEndian.AppendUint16(append(scratch[:0], diskNameGroup), diskLength(length))
	return string(append(appendDiskText(key, text), 0, 0))
}

func diskGramKey(gram uint64) string {
	var key [1 + diskGramWidths]byte
	binary.BigEndian.PutUint64(key[1:], gram)
	width := (bits.Len64(gram) + diskBitsPerByte - 1) / diskBitsPerByte
	at := len(key) - width - 1
	key[at] = diskGramGroup + byte(width-1) //nolint:gosec // A nonzero uint64 occupies one to eight bytes.
	return string(key[at:])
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
	dst = append(appendDiskText(dst, name), 0, 0)
	dst = appendDiskText(dst, stableKey[:min(len(stableKey), diskStablePrefixBytes)])
	return append(dst, 0, 0)
}

// Analyze once per write. Keep one complete name for exact and typo lookups.
// Prefix queries reuse the bounded rank suffix rather than indexing prefixes.
func diskIndexEntry(d Document) ([]string, string) {
	e, ok := prepare(d, nil)
	if !ok {
		return nil, ""
	}
	var smallGrams [96]uint64
	postGrams := smallGrams[:0]
	for gram := range grams(e.name, 1, trigramWidth) {
		postGrams = append(postGrams, gram)
	}
	// A token prefix follows token folding, not whole-name folding.
	for _, term := range e.terms {
		for gram := range grams(term, trigramWidth, trigramWidth) {
			postGrams = append(postGrams, gram)
		}
	}
	slices.Sort(postGrams)
	postGrams = slices.Compact(postGrams)
	groups := make([]string, 0, 4+2*int(fieldCount)+len(e.terms)*(1+diskTermPrefixRunes)+len(postGrams))
	groups = append(groups, diskAllGroup, diskNameKey(e.name, e.length), diskTextKey(diskRawNameGroup, d.Name))
	if e.signals.Usage != 0 || e.signals.UpdatedAt != 0 {
		groups = append(groups, diskSignalsGroup)
	}
	if d.Namespace != "" {
		groups = append(groups, diskTextKey(diskScopeGroup, d.Namespace))
	}
	for f, value := range e.primary {
		if value != "" {
			groups = append(groups, diskFacetKey(field(f), value))
		}
		if alias := e.aliases[f]; alias != "" {
			groups = append(groups, diskFacetKey(field(f), alias))
		}
	}
	for _, term := range e.terms {
		groups = append(groups, diskTextKey(diskTermGroup, term))
		prefix := diskWordPrefix(term)
		for at := range prefix {
			if at != 0 {
				groups = append(groups, diskTextKey(diskTermPrefixGroup, prefix[:at]))
			}
		}
		groups = append(groups, diskTextKey(diskTermPrefixGroup, prefix))
	}
	for _, gram := range postGrams {
		groups = append(groups, diskGramKey(gram))
	}
	slices.Sort(groups)
	var scratch [diskRankLengthBytes + 2*(diskRankNameBytes+diskStablePrefixBytes) + 4]byte
	return slices.Compact(groups), string(appendDiskRank(scratch[:0], e.length, e.name, e.stableKey))
}
