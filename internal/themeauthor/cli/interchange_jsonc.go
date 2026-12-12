package cli

import (
	"bytes"
	"errors"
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
			i = jsoncStringEnd(data, i+1)
			if i >= len(data) {
				return nil, errors.New("unterminated JSONC string")
			}
		case '/':
			end, err := jsoncCommentEnd(data, i)
			if err != nil {
				return nil, err
			}
			if end == i {
				break
			}
			blankJSONCComment(data[i:end])
			i = end - 1
			continue
		case '}', ']':
			stripJSONCTrailingComma(data, before, previous)
		}
		before, previous = previous, i
	}
	return data, nil
}

func jsoncStringEnd(data []byte, start int) int {
	i := start
	for i < len(data) && data[i] != '"' {
		if data[i] == '\\' {
			i++
		}
		i++
	}
	return i
}

func jsoncCommentEnd(data []byte, start int) (int, error) {
	body := start + len("//")
	if body > len(data) {
		return start, nil
	}
	switch data[body-1] {
	case '/':
		for body < len(data) && data[body] != '\n' && data[body] != '\r' {
			body++
		}
		return body, nil
	case '*':
		const closeComment = "*/"
		end := bytes.Index(data[body:], []byte(closeComment))
		if end < 0 {
			return 0, fmt.Errorf("unterminated JSONC block comment at byte %d", start)
		}
		return body + end + len(closeComment), nil
	default:
		return start, nil
	}
}

func blankJSONCComment(comment []byte) {
	for i, b := range comment {
		if b != '\n' && b != '\r' {
			comment[i] = ' '
		}
	}
}

func stripJSONCTrailingComma(data []byte, before, previous int) {
	if before < 0 || data[previous] != ',' {
		return
	}
	switch data[before] {
	case '{', '[', ',', ':':
	default:
		data[previous] = ' '
	}
}
