package toolcatalog

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"strconv"
	"strings"
)

// A cursor is how many hits were given, and a mark of what the query asked and which hits those were. The next page ranks
// again and holds the mark against what it finds: a new catalog, another view or query, a use or a hint that moved what
// was given ends the cursor, so that no hit is skipped or given twice. What stands after the offset may move.
const (
	cursorMarkBytes = 16
	maxCursorBytes  = 64
)

func formatCursor(offset int, mark string) string { return strconv.Itoa(offset) + "." + mark }

// parseCursor is the offset and the mark of a cursor, each in the one form that a search writes. The offset counts no
// more hits than an index can hold, so that a forged one costs no more than a long walk.
func parseCursor(cursor string) (int, string, error) {
	if cursor == "" {
		return 0, "", nil
	}
	if len(cursor) > maxCursorBytes {
		return 0, "", ErrCursor
	}
	digits, mark, found := strings.Cut(cursor, ".")
	offset, err := strconv.Atoi(digits)
	if !found || err != nil || offset <= 0 || offset > maxEntries || strconv.Itoa(offset) != digits ||
		len(mark) != hex.EncodedLen(cursorMarkBytes) || strings.Trim(mark, "0123456789abcdef") != "" {
		return 0, "", ErrCursor
	}
	return offset, mark, nil
}

// write adds one text to the mark, with its length, so that no two lists of texts write the same.
func write(into hash.Hash, text string) {
	var length [binary.MaxVarintLen64]byte
	_, _ = into.Write(length[:binary.PutUvarint(length[:], uint64(len(text)))])
	_, _ = into.Write([]byte(text))
}

// mark is what a cursor holds of the query and of the hits given.
func (p *parsedQuery) mark(given []hit) string {
	sum := sha256.New()
	for _, word := range p.words {
		write(sum, "w")
		write(sum, word)
	}
	for _, word := range p.excluded {
		write(sum, "x")
		write(sum, word)
	}
	for _, f := range p.filters {
		write(sum, "f"+strconv.Itoa(int(f.key))+strconv.FormatBool(f.negated)+strconv.FormatBool(f.argument))
		write(sum, f.value)
	}
	for i := range given {
		write(sum, "h")
		write(sum, given[i].entry.ID)
	}
	return hex.EncodeToString(sum.Sum(nil)[:cursorMarkBytes])
}
