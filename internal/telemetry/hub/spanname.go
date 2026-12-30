package hub

import (
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// SpanName turns a span name into the registry's form: dot-separated segments of lower-case
// letters, digits and underscores (registry validate.go nameRe). Host code names spans after
// the Go method or protocol operation that runs ("exec.CreateSession", "mcp.relay.tools/call",
// otelgrpc's "omniview.sdk.exec.v1.ExecPlugin/CreateSession"), and the same strings are
// operation ids in the access and admission policies, so the names are mapped here, once, as
// spans start, rather than at every call site. CamelCase becomes snake_case, "/" becomes ".",
// and spaces and dashes become "_". A name already in the registry's form is returned as is.
func SpanName(name string) string {
	if registryForm(name) {
		return name
	}
	if v, found := spanNames.m.Load(name); found {
		if s, isString := v.(string); isString {
			return s
		}
	}
	out := normalizeSpanName(name)
	// Span names are bounded (operations, protocol methods), but a caller could build them
	// from data. Stop caching past a cap so a bad caller costs CPU, not memory.
	if spanNames.n.Load() < spanNameCacheCap {
		if _, loaded := spanNames.m.LoadOrStore(name, out); !loaded {
			spanNames.n.Add(1)
		}
	}
	return out
}

const spanNameCacheCap = 4096

// spanNames caches normalized names. It is process-wide because every tracer the hub hands
// out shares it.
var spanNames struct { //nolint:gochecknoglobals // see above
	m sync.Map
	n atomic.Int64
}

func registryForm(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	prevDot := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_':
			prevDot = false
		case c == '.':
			if prevDot || i == len(name)-1 {
				return false
			}
			prevDot = true
		default:
			return false
		}
	}
	return true
}

func normalizeSpanName(name string) string {
	var b strings.Builder
	b.Grow(len(name) + len(name)/2)
	segments := strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '/' })
	for _, seg := range segments {
		s := snakeSegment(seg)
		if s == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s)
	}
	out := b.String()
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		return "span." + strings.TrimPrefix(out, ".")
	}
	return out
}

// snakeSegment lower-cases one segment, splitting CamelCase words with "_" ("CreateSession"
// to "create_session", "HTTPRequest" to "http_request") and mapping anything that is not a
// letter or digit to "_".
func snakeSegment(seg string) string {
	rs := []rune(seg)
	var b strings.Builder
	b.Grow(len(seg) + len(seg)/2)
	lastUnderscore := true
	for i, r := range rs {
		switch {
		case r < unicode.MaxASCII && unicode.IsUpper(r):
			prevLowerOrDigit := i > 0 && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]))
			acronymEnd := i > 0 && unicode.IsUpper(rs[i-1]) && i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if (prevLowerOrDigit || acronymEnd) && !lastUnderscore {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			lastUnderscore = false
		case r < unicode.MaxASCII && (unicode.IsLower(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			lastUnderscore = false
		default:
			if !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	return strings.TrimRight(b.String(), "_")
}
