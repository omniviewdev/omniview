package query

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The keys and the prefixes that are named in more than one place.
const (
	keyClass    = "class"
	keySeverity = "severity"
	keyCount    = "count"
	keySince    = "since"
	keyUntil    = "until"
	keyCausedBy = "caused-by"
	scopePrefix = "scope."
	labelPrefix = "label."
)

// compile is the term of one key, and the group it is one of: "" for a term that holds by itself, as a comparison does.
func compile(label, value string, now time.Time, zone *time.Location) (pred, string, error) {
	key := strings.ToLower(label)
	// The name of a scope's dimension and of a label is as it was written.
	for _, prefix := range [...]string{scopePrefix, labelPrefix} {
		if strings.HasPrefix(key, prefix) && len(label) > len(prefix) {
			name := label[len(prefix):]
			if prefix == scopePrefix {
				name = prefix + name
			}
			return equal(prefix+label[len(prefix):], value, func(r *problems.Record) string { return r.Labels[name] })
		}
	}
	switch key {
	case "is":
		return is(value)
	case keySeverity:
		return severityTerm(value)
	case keyCount:
		return countTerm(value)
	case keySince, keyUntil:
		return timeTerm(key, value, now, zone)
	case keyClass:
		return classTerm(value)
	case "name":
		word := textfold.Fold(value)
		if word == "" {
			return nil, "", &ValueError{Key: key}
		}
		return func(r *problems.Record) bool { return strings.Contains(r.Target, word) }, key, nil
	case "category":
		return equal(key, value, func(r *problems.Record) string { return r.Category })
	case "check":
		return equal(key, value, func(r *problems.Record) string { return r.Labels["check"] })
	case "kind":
		if value == "" {
			return nil, "", &ValueError{Key: key}
		}
		return func(r *problems.Record) bool { return ofKind(r, value) }, key, nil
	case "plugin":
		return equal(key, value, pluginOf)
	case "connection":
		if value == "" {
			return nil, "", &ValueError{Key: key}
		}
		return func(r *problems.Record) bool {
			return strings.EqualFold(connectionOf(r), value) || strings.EqualFold(r.ConnectionName, value)
		}, key, nil
	case "source":
		if value == "" {
			return nil, "", &ValueError{Key: key}
		}
		return func(r *problems.Record) bool {
			return strings.EqualFold(r.Source.Name, value) || strings.EqualFold(r.SourceName, value)
		}, key, nil
	default:
		return nil, "", &UnknownKeyError{Key: key}
	}
}

func equal(key, value string, of func(*problems.Record) string) (pred, string, error) {
	if value == "" {
		return nil, "", &ValueError{Key: key}
	}
	return func(r *problems.Record) bool { return strings.EqualFold(of(r), value) }, key, nil
}

func pluginOf(r *problems.Record) string {
	if r.Subject.Plugin != "" {
		return r.Subject.Plugin
	}
	return r.Source.Plugin
}

func connectionOf(r *problems.Record) string {
	if r.Subject.Connection != "" {
		return r.Subject.Connection
	}
	return r.Source.Connection
}

// ofKind says that asked names the type of a record: its id, or one of its own names, singular or plural. A record that
// gives the id only is found by the last part of the id too.
func ofKind(r *problems.Record, asked string) bool {
	typ := r.Labels["type"]
	if strings.EqualFold(typ, asked) {
		return true
	}
	named := false
	for _, name := range r.TypeNames {
		if name != "" {
			named = true
			if strings.EqualFold(name, asked) || pluralOf(name, asked) {
				return true
			}
		}
	}
	if named {
		return false
	}
	last := typ[strings.LastIndexAny(typ, "/:")+1:]
	return last != "" && (strings.EqualFold(last, asked) || pluralOf(last, asked) || pluralOf(asked, last))
}

// pluralOf says that plural is the English plural of one, by the ends that a type's name has: ies for a y after a
// consonant, es after a hiss, else s.
func pluralOf(one, plural string) bool {
	added := func(stem, end string) bool {
		return len(plural) == len(stem)+len(end) && strings.EqualFold(plural[:len(stem)], stem) &&
			strings.EqualFold(plural[len(stem):], end)
	}
	n := len(one)
	if n == 0 {
		return false
	}
	last := one[n-1] | ('a' - 'A')
	switch {
	case last == 'y' && n > 1 && !strings.ContainsRune("aeiou", rune(one[n-2]|('a'-'A'))):
		return added(one[:n-1], "ies")
	case last == 's' || last == 'x' || last == 'z':
		return added(one, "es")
	case last == 'h' && n > 1 && (one[n-2]|('a'-'A') == 'c' || one[n-2]|('a'-'A') == 's'):
		return added(one, "es")
	default:
		return added(one, "s")
	}
}

// is is a state, of which one is to hold, or a flag, which is to hold itself.
func is(value string) (pred, string, error) {
	switch word := strings.ToLower(value); word {
	case "open", "suppressed", "resolving", "snoozed":
		return func(r *problems.Record) bool { return string(r.State) == word }, "is", nil
	case "flapping":
		return func(r *problems.Record) bool { return r.Flapping }, "", nil
	case "stale":
		return func(r *problems.Record) bool { return r.Stale }, "", nil
	case "unknown":
		return func(r *problems.Record) bool { return r.Unknown }, "", nil
	case "note":
		return (*problems.Record).Note, "", nil
	default:
		return nil, "", &ValueError{Key: "is"}
	}
}

// compared splits a value into its comparison and what it compares with. No sign is equality.
func compared(value string) (string, string) {
	for _, sign := range [...]string{">=", "<=", ">", "<", "="} {
		if rest, ok := strings.CutPrefix(value, sign); ok {
			return sign, rest
		}
	}
	return "", value
}

// holds says whether a comparison of sign holds where difference is that of the record's number and the asked one.
func holds(sign string, difference int) bool {
	switch sign {
	case ">=":
		return difference >= 0
	case "<=":
		return difference <= 0
	case ">":
		return difference > 0
	case "<":
		return difference < 0
	default:
		return difference == 0
	}
}

// comparison is the term of a number. An equality is one of its key's values; any other sign holds by itself.
func comparison(key, sign string, asked int, of func(*problems.Record) int) (pred, string, error) {
	group := ""
	if sign == "" || sign == "=" {
		group = key
	}
	return func(r *problems.Record) bool { return holds(sign, of(r)-asked) }, group, nil
}

func severityTerm(value string) (pred, string, error) {
	sign, word := compared(value)
	asked := severity.Severity(strings.ToLower(word))
	if !asked.Valid() {
		return nil, "", &ValueError{Key: keySeverity}
	}
	return comparison(keySeverity, sign, asked.Rank(), func(r *problems.Record) int { return r.Severity.Rank() })
}

func countTerm(value string) (pred, string, error) {
	sign, number := compared(value)
	asked, err := strconv.Atoi(number)
	if err != nil || asked < 0 {
		return nil, "", &ValueError{Key: keyCount}
	}
	return comparison(keyCount, sign, asked, func(r *problems.Record) int { return r.Count })
}

// timeTerm is since, which holds what was last seen at or after a time, or until, what was first seen at or before one. A
// date is a day of the calendar of zone: since it starts, until it ends. Days are compared, not instants: a zone can skip
// the midnight that starts one.
func timeTerm(key, value string, now time.Time, zone *time.Location) (pred, string, error) {
	if day, err := time.Parse(time.DateOnly, value); err == nil {
		asked := dayNumber(day)
		if key == keySince {
			return func(r *problems.Record) bool { return dayNumber(r.LastSeen.In(zone)) >= asked }, "", nil
		}
		return func(r *problems.Record) bool { return dayNumber(r.FirstSeen.In(zone)) <= asked }, "", nil
	}
	at, ok := timeOf(value, now)
	if !ok {
		return nil, "", &ValueError{Key: key}
	}
	if key == keySince {
		return func(r *problems.Record) bool { return !r.LastSeen.Before(at) }, "", nil
	}
	return func(r *problems.Record) bool { return !r.FirstSeen.After(at) }, "", nil
}

// dayNumber orders the days of a calendar.
func dayNumber(t time.Time) int {
	year, month, day := t.Date()
	const months, days = 100, 100
	return (year*months+int(month))*days + day
}

// timeOf reads a time: RFC 3339, or how long ago as a number of minutes (m), hours (h), days (d) or weeks (w).
func timeOf(value string, now time.Time) (time.Time, bool) {
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at, true
	}
	if value == "" {
		return time.Time{}, false
	}
	const day, week = 24 * time.Hour, 7 * 24 * time.Hour
	unit := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': day, 'w': week}[value[len(value)-1]]
	number, err := strconv.Atoi(value[:len(value)-1])
	// The bound is of the unit, so that no number overflows a duration.
	if unit == 0 || err != nil || number < 0 || number > int(math.MaxInt64/unit) {
		return time.Time{}, false
	}
	return now.Add(-time.Duration(number) * unit), true
}

// classTerm holds a class that the pattern matches, where * is any characters and ? is one.
func classTerm(value string) (pred, string, error) {
	pattern := strings.ToLower(value)
	if pattern == "" {
		return nil, "", &ValueError{Key: keyClass}
	}
	return func(r *problems.Record) bool { return glob(pattern, r.ClassLower) }, keyClass, nil
}

// glob matches with no more than one place to go back to, so that no pattern costs more than its length times the text's.
func glob(pattern, text string) bool {
	p, t := 0, 0
	star, resume := -1, 0
	for t < len(text) {
		_, size := utf8.DecodeRuneInString(text[t:])
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, resume, p = p, t, p+1
		case p < len(pattern) && pattern[p] == '?':
			p, t = p+1, t+size
		case p < len(pattern) && pattern[p] == text[t]:
			p, t = p+1, t+1
		case star >= 0:
			_, skipped := utf8.DecodeRuneInString(text[resume:])
			resume += skipped
			p, t = star+1, resume
		default:
			return false
		}
	}
	return strings.Trim(pattern[p:], "*") == ""
}
