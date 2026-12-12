package cli

import (
	"bytes"
	"fmt"
)

// normalizeJSONC removes comments and trailing commas in-place, preserving line
// positions. The strict JSON decoder still checks all other syntax and keys.
func normalizeJSONC(data []byte) ([]byte, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	previous, before := -1, -1
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case '"':
			for i++; i < len(data) && data[i] != '"'; i++ {
				if data[i] == '\\' {
					i++
				}
			}
			if i >= len(data) {
				return nil, fmt.Errorf("unterminated JSONC string")
			}
		case '/':
			if i+1 == len(data) {
				break
			}
			var end int
			switch data[i+1] {
			case '/':
				end = i + 2
				for end < len(data) && data[end] != '\n' && data[end] != '\r' {
					end++
				}
			case '*':
				n := bytes.Index(data[i+2:], []byte("*/"))
				if n == -1 {
					return nil, fmt.Errorf("unterminated JSONC block comment at byte %d", i)
				}
				end = i + n + 4
			default:
				break
			}
			if end == 0 {
				break
			}
			for ; i < end; i++ {
				if data[i] != '\n' && data[i] != '\r' {
					data[i] = ' '
				}
			}
			i--
			continue
		case '}', ']':
			if before >= 0 && data[previous] == ',' {
				switch data[before] {
				case '{', '[', ',', ':':
				default:
					data[previous] = ' '
				}
			}
		}
		before, previous = previous, i
	}
	return data, nil
}
