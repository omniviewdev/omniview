package graphhistory

// The two tokens of JSON that both readers of a statement's envelope tell the length of: the history's own, which refuses what is not exact,
// and the hub's, which translates it.

// EscapeLength gives the length of the escape that after holds, the bytes that follow a backslash in a string.
func EscapeLength(after []byte) (int, bool) {
	if len(after) == 0 {
		return 0, false
	}
	switch after[0] {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		return 1, true
	case 'u':
		if len(after) <= hexDigitsOfEscape {
			return 0, false
		}
		for _, digit := range after[1 : 1+hexDigitsOfEscape] {
			if !isHexDigit(digit) {
				return 0, false
			}
		}
		return 1 + hexDigitsOfEscape, true
	}
	return 0, false
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c|caseBit && c|caseBit <= 'f'
}

// NumberEnd gives where the number that starts at pos of src ends, and false when no number of JSON starts there.
func NumberEnd(src []byte, pos int) (int, bool) {
	at := func() byte {
		if pos < len(src) {
			return src[pos]
		}
		return 0
	}
	digits := func() bool {
		start := pos
		for pos < len(src) && '0' <= src[pos] && src[pos] <= '9' {
			pos++
		}
		return pos > start
	}
	if at() == '-' {
		pos++
	}
	switch c := at(); {
	case c == '0':
		pos++
	case '1' <= c && c <= '9':
		digits()
	default:
		return pos, false
	}
	if at() == '.' {
		pos++
		if !digits() {
			return pos, false
		}
	}
	if c := at(); c == 'e' || c == 'E' {
		pos++
		if c = at(); c == '+' || c == '-' {
			pos++
		}
		if !digits() {
			return pos, false
		}
	}
	return pos, true
}
