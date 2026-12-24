package agentout

import (
	"encoding/base64"
	"strings"
)

// Text for agents never holds compressed data: redaction cannot see inside it, and it can hold anything, as the release
// that Helm's storage keeps in a ConfigMap or a Secret holds its values and its rendered Secrets. What is found is gzip
// in base64, in one, two or three layers. It is found by how it begins, so that a text that was cut is found too, and
// nothing of it is decompressed. Data that is compressed in another way, or that is not in base64, is not found.

const (
	// gzipPeek is how many characters of a run say what it holds, through every layer.
	gzipPeek = 16
	// gzipLayers is how many layers of base64 are looked through.
	gzipLayers = 3
	// wrappedLine is the shortest line of base64 that another line can continue: what wraps a long text writes longer ones.
	wrappedLine = 16

	// The header of gzip data (RFC 1952): its two magic bytes, the method deflate, and flags whose top three bits are zero.
	gzipFirst, gzipSecond, gzipDeflate = 0x1f, 0x8b, 0x08
	gzipReservedFlags                  = 0xe0
	gzipHeader                         = 4
)

// HoldsGzip says that text holds a run of base64 that begins gzip data, in one, two or three layers.
func HoldsGzip(text string) bool { return withoutCompressed(text) != text }

// withoutCompressed returns text with each run of base64 that begins compressed data replaced by [Redacted], the lines
// that wrap the run with it. It returns text itself, uncopied, when there is none.
func withoutCompressed(text string) string {
	// How gzip data begins in base64: in one layer, in two and in three.
	prefixes := [gzipLayers]string{"H4sI", "SDRzSU", "U0RSelNV"}
	var next [gzipLayers]int // where each prefix is next, or len(text)
	for i, prefix := range prefixes {
		next[i] = indexFrom(text, prefix, 0)
	}
	var out strings.Builder
	copied := 0
	for {
		at := min(next[0], next[1], next[2])
		if at == len(text) {
			break
		}
		from := at + 1
		if startsRun(text, at) && beginsGzip(text[at:]) {
			from = runEnd(text, at)
			out.WriteString(text[copied:at])
			out.WriteString(Redacted)
			copied = from
		}
		for i, prefix := range prefixes {
			if next[i] < from {
				next[i] = indexFrom(text, prefix, from)
			}
		}
	}
	if copied == 0 {
		return text
	}
	out.WriteString(text[copied:])
	return out.String()
}

// indexFrom is the index of the first substr in text at or after from, or len(text).
func indexFrom(text, substr string, from int) int {
	if at := strings.Index(text[from:], substr); at >= 0 {
		return from + at
	}
	return len(text)
}

// startsRun says whether a run of base64 begins at text[at]: what is before it is no part of one. The letter of an escape
// that is written out, as in "\n", is no part of one.
func startsRun(text string, at int) bool {
	if at == 0 || !isBase64Byte(text[at-1]) {
		return true
	}
	return at >= 2 && text[at-2] == '\\' && strings.IndexByte("nrt", text[at-1]) >= 0
}

// beginsGzip says whether run, a text of base64, begins gzip data in one, two or three layers: it reads the first characters
// of the run and no more.
func beginsGzip(run string) bool {
	var layer [gzipPeek]byte
	var data [gzipPeek]byte
	n := 0
	for n < len(run) && n < gzipPeek && isBase64Byte(run[n]) {
		layer[n] = run[n]
		n++
	}
	for range gzipLayers {
		for i, c := range layer[:n] {
			// The alphabet that is safe in a URL writes two characters another way.
			switch c {
			case '-':
				layer[i] = '+'
			case '_':
				layer[i] = '/'
			}
		}
		if n%4 == 1 {
			n-- // one character past a group of four holds no whole byte
		}
		size, err := base64.RawStdEncoding.Decode(data[:], layer[:n])
		if err != nil {
			return false
		}
		if size >= gzipHeader && data[0] == gzipFirst && data[1] == gzipSecond && data[2] == gzipDeflate && data[3]&gzipReservedFlags == 0 {
			return true
		}
		n = copy(layer[:], data[:size])
	}
	return false
}

// runEnd is where the run of base64 that begins at text[from] ends: its padding, and the lines that wrap it, are part of it.
func runEnd(text string, from int) int {
	end := segmentEnd(text, from)
	for length := end - from; length >= wrappedLine && text[end-1] != '='; {
		start, stop, wraps := continuation(text, end)
		if !wraps {
			break
		}
		length, end = stop-start, stop
	}
	return end
}

// segmentEnd is where the base64 that begins at text[from] ends on its line, with its padding.
func segmentEnd(text string, from int) int {
	i := from
	for i < len(text) && isBase64Byte(text[i]) {
		i++
	}
	for i < len(text) && text[i] == '=' {
		i++
	}
	return i
}

// continuation is the line after end that goes on with a run of base64: it holds nothing else, after its indentation and
// before a quote or a backslash. The line break may be continued by a backslash, or be written out as "\n" or "\r\n".
func continuation(text string, end int) (int, int, bool) {
	next, broken := afterBreak(text[end:])
	if !broken {
		return 0, 0, false
	}
	start := skipBlank(text, end+next)
	stop := segmentEnd(text, start)
	// A line of dashes alone separates documents.
	if strings.Trim(text[start:stop], "-") == "" {
		return 0, 0, false
	}
	after := skipBlank(text, stop)
	if after < len(text) && !strings.ContainsRune("\r\n\"'\\", rune(text[after])) {
		return 0, 0, false
	}
	return start, stop, true
}

// afterBreak is the length of the line break that text begins with, as it is or written out, and whether it begins with one.
func afterBreak(text string) (int, bool) {
	for _, written := range [...]string{`\r\n`, `\n`, "\\\r\n", "\\\n", "\r\n", "\n"} {
		if strings.HasPrefix(text, written) {
			return len(written), true
		}
	}
	return 0, false
}

// skipBlank is the index of the first byte of text at or after i that is no space and no tab.
func skipBlank(text string, i int) int {
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i
}

// isBase64Byte says whether c is a character of base64, of either alphabet. Padding is not one: a run begins after it.
func isBase64Byte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '+' || c == '/' || c == '-' || c == '_'
}
