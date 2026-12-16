package resourcecatalog

import (
	"context"
	"strconv"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PathOfPointer reads an RFC 6901 pointer into the body of a record as the path that Navigate takes, and returns the description of the field that the pointer names, as the
// catalog lists it among the fields of its parent. The empty pointer names the root: it has no steps and no field.
//
// A step is matched against the fields that the schema lists at that position. A token that names a listed field is that field. A token that is "-" or a decimal index is the
// item of an array, and any other token is the value of a map, when the position has either. A token that matches none is a path that the schema does not have. A schema that
// is absent, which a plugin says has none, has no path to resolve: PathOfPointer answers no steps and no field for any pointer.
func PathOfPointer(ctx context.Context, schema *Schema, pointer string, policy Policy) ([]PathSegment, *FieldInfo, error) {
	if schema == nil {
		return nil, nil, nil
	}
	tokens, ok := pointerTokens(pointer)
	if !ok {
		return nil, nil, invalidf("schema pointer is not an RFC 6901 pointer")
	}
	path := make([]PathSegment, 0, len(tokens))
	var described *FieldInfo
	for _, token := range tokens {
		navigation, err := Navigate(ctx, schema, path, policy)
		if err != nil {
			return nil, nil, err
		}
		at := matchToken(navigation.Fields, token)
		switch {
		case at >= 0:
			path = append(path, navigation.Fields[at].Segment)
			described = &navigation.Fields[at]
		case navigation.Truncated:
			return nil, nil, &documentLimitError{resourcev2.NewError(codeResourceLimit, "The walk of the schema was cut short before the pointer was resolved.")}
		default:
			return nil, nil, invalidf("schema pointer does not resolve at step %d", len(path))
		}
	}
	return path, described, nil
}

// pointerTokens splits a pointer into its reference tokens, unescaped. It says false for text that is not a pointer.
func pointerTokens(pointer string) ([]string, bool) {
	if pointer == "" {
		return nil, true
	}
	if pointer[0] != '/' {
		return nil, false
	}
	tokens := strings.Split(pointer[1:], "/")
	for i, token := range tokens {
		token = strings.ReplaceAll(token, "~1", "/")
		tokens[i] = strings.ReplaceAll(token, "~0", "~")
	}
	return tokens, true
}

// matchToken is the index of the field that a token names among the fields listed at a position, or -1. A field that the position lists by name comes before the item of an
// array, which comes before the value of a map: a map that has a key of the name of a listed field is that field.
func matchToken(fields []FieldInfo, token string) int {
	item, mapValue := -1, -1
	for i := range fields {
		switch segment := fields[i].Segment; segment.Kind {
		case SegmentField:
			if segment.Name == token {
				return i
			}
		case SegmentItem:
			if item < 0 && isIndex(token) {
				item = i
			}
		case SegmentMapValue:
			if mapValue < 0 {
				mapValue = i
			}
		}
	}
	if item >= 0 {
		return item
	}
	return mapValue
}

// isIndex says that a token is the index of an array: "-" for the member after the last, or a decimal number with no sign and no leading zero.
func isIndex(token string) bool {
	if token == "-" {
		return true
	}
	n, err := strconv.Atoi(token)
	return err == nil && n >= 0 && strconv.Itoa(n) == token
}
