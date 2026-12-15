package mcprelay

import "strings"

// uriWildcard stands for an expression of a template in a pattern. No byte of a URI that checkURI accepts is a NUL.
const uriWildcard = '\x00'

// uriPattern is a URI, or a template, as the relay matches it: each {name} is one wildcard. checkURI has accepted the
// template, so every brace closes.
func uriPattern(uri string) string {
	if !strings.Contains(uri, "{") {
		return uri
	}
	var b strings.Builder
	for rest := uri; rest != ""; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:open])
		b.WriteByte(uriWildcard)
		rest = rest[open+strings.IndexByte(rest[open:], '}')+1:]
	}
	return b.String()
}

// matchesPattern says whether a URI is one that a pattern can stand for. A wildcard stands for any text, "/" and nothing
// included, which is more than an expression of a template matches in the SDK: the relay reads a URI as a match when the SDK
// might, so that what it refuses is a superset of what the SDK would route.
func matchesPattern(pattern, uri string) bool {
	p, u, star, mark := 0, 0, -1, 0
	for u < len(uri) {
		switch {
		case p < len(pattern) && pattern[p] == uriWildcard:
			star, mark = p, u
			p++
		case p < len(pattern) && pattern[p] == uri[u]:
			p++
			u++
		case star >= 0:
			mark++
			p, u = star+1, mark
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == uriWildcard {
		p++
	}
	return p == len(pattern)
}

// patternsOverlap says whether some URI is stood for by both patterns, with the wildcards of [matchesPattern].
func patternsOverlap(p, q string) bool {
	if !strings.ContainsRune(q, uriWildcard) {
		return matchesPattern(p, q)
	}
	if !strings.ContainsRune(p, uriWildcard) {
		return matchesPattern(q, p)
	}
	// meets[j] says whether p[i:] and q[j:] stand for a text in common, one row of i at a time, from the ends.
	below := make([]bool, len(q)+1)
	row := make([]bool, len(q)+1)
	for i := len(p); i >= 0; i-- {
		for j := len(q); j >= 0; j-- {
			switch {
			case i == len(p) && j == len(q):
				row[j] = true
			case i == len(p):
				row[j] = q[j] == uriWildcard && row[j+1]
			case j == len(q):
				row[j] = p[i] == uriWildcard && below[j]
			case p[i] == uriWildcard:
				row[j] = below[j] || row[j+1]
			case q[j] == uriWildcard:
				row[j] = row[j+1] || below[j]
			default:
				row[j] = p[i] == q[j] && below[j+1]
			}
		}
		below, row = row, below
	}
	return below[0]
}
