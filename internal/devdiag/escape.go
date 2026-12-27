package devdiag

const (
	esc = 0x1b // begins an escape sequence of a terminal
	bel = 0x07 // ends an operating system command, as a string terminator does

	// The bytes of an escape sequence (ECMA-48): after its introducer it holds parameter
	// bytes, intermediate bytes and a final byte, in that order.
	paramFirst, paramLast = 0x30, 0x3f
	interFirst, interLast = 0x20, 0x2f
	finalFirst, finalLast = 0x40, 0x7e

	// pair is the length of an ESC and the byte after it, which is how long an introducer
	// is and how long the terminator of a string is (ESC and a backslash).
	pair = 2

	// maxStringSequence is how far a string sequence is looked for the end of. A stray
	// introducer must not take the rest of a long text with it.
	maxStringSequence = 4096
)

// EscapeEnd returns the index after the escape sequence of a terminal that begins at text[i],
// which is an ESC. When what follows is not a whole sequence it returns i+1, so that the ESC
// goes and the rest stays as text.
func EscapeEnd(text string, i int) int {
	if i+1 >= len(text) {
		return i + 1
	}
	next := text[i+1]
	switch {
	case next == '[':
		return controlSequenceEnd(text, i)
	case next == ']' || next == 'P' || next == 'X' || next == '^' || next == '_':
		return stringSequenceEnd(text, i)
	case interFirst <= next && next <= interLast:
		return intermediateSequenceEnd(text, i)
	case paramFirst <= next && next <= finalLast:
		return i + pair // a sequence of two bytes
	}
	return i + 1
}

// controlSequenceEnd returns the index after the control sequence ESC [ that begins at
// text[i]: parameters, intermediates and a final byte.
func controlSequenceEnd(text string, i int) int {
	j := skipBytes(text, i+pair, paramFirst, paramLast)
	j = skipBytes(text, j, interFirst, interLast)
	if j < len(text) && finalFirst <= text[j] && text[j] <= finalLast {
		return j + 1
	}
	return i + 1
}

// intermediateSequenceEnd returns the index after a sequence of ESC, intermediate bytes
// and a final byte, which selects a character set, at text[i].
func intermediateSequenceEnd(text string, i int) int {
	j := skipBytes(text, i+1, interFirst, interLast)
	if j < len(text) && paramFirst <= text[j] && text[j] <= finalLast {
		return j + 1
	}
	return i + 1
}

// stringSequenceEnd returns the index after the sequence that begins at text[i] with ESC and
// an introducer of a string (a command of the operating system, a device control string),
// which ends with a BEL or with ESC and a backslash. A string that does not end within
// maxStringSequence bytes, or that is cut by another ESC, is not one.
func stringSequenceEnd(text string, i int) int {
	end := min(len(text), i+pair+maxStringSequence)
	for j := i + pair; j < end; j++ {
		switch text[j] {
		case bel:
			return j + 1
		case esc:
			if j+1 < len(text) && text[j+1] == '\\' {
				return j + pair
			}
			return i + 1
		}
	}
	return i + 1
}

// skipBytes returns the index of the first byte of text at or after i that is not between
// first and last.
func skipBytes(text string, i int, first, last byte) int {
	for i < len(text) && first <= text[i] && text[i] <= last {
		i++
	}
	return i
}
