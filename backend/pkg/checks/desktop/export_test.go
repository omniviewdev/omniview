package desktop

import "encoding/base64"

// CursorText is what a cursor holds.
func CursorText(cursor string) (string, error) {
	text, err := base64.RawURLEncoding.DecodeString(cursor)
	return string(text), err
}
