package graphquery

import (
	"encoding/json"
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The facts a read returns of a resource are the ones its caller names: a projection of at most MaxAttributeNames recorded facts, each a name that begins with a lower-case letter and
// holds letters, digits and dots. The history is asked for them and is not trusted to have returned only those: a resource that holds a name that was not asked for fails the whole read.

// validateAttributes checks a projection before the host is asked about it.
func validateAttributes(names []string) error {
	if err := graphhistory.ValidateAttributeNames(names); err != nil {
		return Invalid(fmt.Sprintf("A read names at most %d recorded facts, each a name of at most %d bytes that begins with a lower-case letter and holds letters, digits and dots.",
			MaxAttributeNames, graphhistory.MaxAttributeNameBytes))
	}
	return nil
}

// checkFacts refuses the facts of a resource that hold what was not asked for: any at all when none was asked, and a name outside the projection when some was. A resource that holds none of
// the facts asked for answers no facts or an empty object, and the first is the same to a caller as the second.
func checkFacts(facts json.RawMessage, asked []string) error {
	if len(facts) == 0 {
		return nil
	}
	if len(asked) == 0 || len(facts) > graphhistory.MaxAttributesBytes || !factsWithin(facts, asked) {
		return answeredWrongly("Graph history returned recorded facts that were not asked for.")
	}
	return nil
}

// checkVersionFacts holds the versions of a history to the projection it was asked for. A history asked for none returns whole projections, which are the caller's to read.
func checkVersionFacts(versions []graphhistory.Version, asked []string) error {
	if len(asked) == 0 {
		return nil
	}
	for i := range versions {
		if err := checkFacts(versions[i].Attributes, asked); err != nil {
			return err
		}
	}
	return nil
}

// factsWithin says whether facts is one JSON object, and every key of it is one of the names. It reads the keys of the object and skips each value without decoding it, and allocates
// nothing. A key that is written with an escape is never one of the names, which hold no character that is escaped, so it is refused; a text that is not one JSON object is refused. It does not
// check that the values are JSON: the answer is encoded for the window, which does.
func factsWithin(facts []byte, names []string) bool {
	i := skipSpace(facts, 0)
	if i >= len(facts) || facts[i] != '{' {
		return false
	}
	i = skipSpace(facts, i+1)
	if i < len(facts) && facts[i] == '}' {
		return skipSpace(facts, i+1) == len(facts)
	}
	for {
		if i >= len(facts) || facts[i] != '"' {
			return false
		}
		end := stringEnd(facts, i)
		if end < 0 || !isName(names, facts[i+1:end-1]) {
			return false
		}
		if i = skipSpace(facts, end); i >= len(facts) || facts[i] != ':' {
			return false
		}
		if i = valueEnd(facts, skipSpace(facts, i+1)); i < 0 {
			return false
		}
		if i = skipSpace(facts, i); i >= len(facts) {
			return false
		}
		switch facts[i] {
		case ',':
			i = skipSpace(facts, i+1)
		case '}':
			return skipSpace(facts, i+1) == len(facts)
		default:
			return false
		}
	}
}

// isName says whether key is one of the names. A comparison of a string with converted bytes allocates nothing.
func isName(names []string, key []byte) bool {
	for _, name := range names {
		if name == string(key) {
			return true
		}
	}
	return false
}

func skipSpace(text []byte, i int) int {
	for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r') {
		i++
	}
	return i
}

// stringEnd returns the index just past the string that begins at text[i], which is its opening quote, and -1 for a string that does not end.
func stringEnd(text []byte, i int) int {
	for i++; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return -1
}

// valueEnd returns the index just past the JSON value that begins at text[i], and -1 for text that holds none there: a string and the brackets of an object or an array are followed to their
// end, and any other value runs to the next separator.
func valueEnd(text []byte, i int) int {
	if i >= len(text) {
		return -1
	}
	switch text[i] {
	case '"':
		return stringEnd(text, i)
	case '{', '[':
		return bracketsEnd(text, i)
	}
	start := i
	for i < len(text) && text[i] != ',' && text[i] != '}' && text[i] != ']' && text[i] != ' ' && text[i] != '\t' && text[i] != '\n' && text[i] != '\r' {
		i++
	}
	if i == start {
		return -1
	}
	return i
}

// bracketsEnd returns the index just past the object or array that begins at text[i], and -1 for one that does not end.
func bracketsEnd(text []byte, i int) int {
	depth := 0
	for ; i < len(text); i++ {
		switch text[i] {
		case '"':
			end := stringEnd(text, i)
			if end < 0 {
				return -1
			}
			i = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}
