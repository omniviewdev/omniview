package extplace

import (
	"encoding/json/v2"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
	"github.com/omniviewdev/plugin-sdk/pkg/typeselect"
)

// A condition of a binding may test what its outlet is at: the type of its resource (`type`), a label of it (`label`), or
// what its connection serves (`serves`). These are the rules the window's decoder holds such a test to (`comparisons` in
// wire.ts), refused at the same place. What a condition tests of a fact or a link is the window's to decide.

// placementsOf are the placements the point that a binding names may have: the one that the host or the manifest says,
// and else any of the kind of the offer.
func placementsOf(target, kind string, points map[string]string) []Entry {
	if entry, ok := LookupHostPoint(target); ok {
		return []Entry{entry}
	}
	if entry, ok := Lookup(points[target]); ok {
		return []Entry{entry}
	}
	return slices.DeleteFunc(All(), func(e Entry) bool { return e.Kind != kind })
}

// checkConditions applies the rules of the tests of a binding of the offer that name names, at one of placements.
func checkConditions(name string, placements []Entry, when []extmanifest.Comparison) error {
	seen := make(map[string]bool, len(when))
	for i := range when {
		test := &when[i]
		where := "condition " + strconv.Itoa(i+1) + " of " + name
		var once, twice string
		var has func(Entry) bool
		var needs string
		var err error
		switch {
		case test.Type != nil:
			once, twice, has, needs = "type", "one test of type in a condition", atResource, "a point that is at a resource"
			err = checkSelectors(where, once, test, test.Type)
		case test.Serves != nil:
			once, twice, has, needs = "serves", "one test of serves in a condition", inConnection, "a point that is read in a connection"
			err = checkSelectors(where, once, test, test.Serves)
		case test.Label != nil:
			once, twice, has, needs = "label:"+*test.Label, "each label tested once", atResource, "a point that is at a resource"
			err = checkLabel(where, test)
		default:
			continue
		}
		if err != nil {
			return err
		}
		if seen[once] {
			return refuse(where, twice)
		}
		seen[once] = true
		// A test that can never hold is a mistake of the author.
		if len(placements) > 0 && !slices.ContainsFunc(placements, has) {
			return refuse(where, needs+", which a "+placements[0].Placement+" is not")
		}
	}
	return nil
}

func atResource(e Entry) bool   { return e.Names != "" }
func inConnection(e Entry) bool { return e.Connection }

// alone says that a test of the outlet tests no fact and no link besides.
func alone(test *extmanifest.Comparison) bool {
	return test.Linked == nil && test.Field == nil && test.Includes == nil
}

// checkSelectors holds a test of the type or of what is served, which member names, to selectors of one provider, each
// once.
func checkSelectors(where, member string, test *extmanifest.Comparison, selectors []extmanifest.Selector) error {
	if !alone(test) || test.Label != nil || test.Equals != nil || test.Type != nil && test.Serves != nil {
		return refuse(where, "only these members: "+member)
	}
	if len(selectors) == 0 {
		return refuse(where, "an array of 1–16 entries")
	}
	seen := make(map[string]bool, len(selectors))
	for _, selector := range selectors {
		if !word(selector.Provider) || strings.Contains(selector.Provider, "*") || selector.Provider != selectors[0].Provider ||
			!word(selector.Type) || !typeselect.Valid(selector.Type) || seen[selector.Type] {
			return refuse(where, "selectors of one provider, each once: a provider with no wildcard, and a type that is exact, a prefix and /*, or *")
		}
		seen[selector.Type] = true
	}
	return nil
}

// checkLabel holds a test of a label to its key and, where one is given, its value.
func checkLabel(where string, test *extmanifest.Comparison) error {
	if !alone(test) {
		return refuse(where, "only these members: label, equals")
	}
	if !word(*test.Label) || !labelValue(test.Equals) {
		return refuse(where, "the key of a label, and equals to be its value where one is given")
	}
	return nil
}

// word is a text that a person or a log may read: not blank, with no control and no format character. The shape of the
// manifest holds its length.
func word(text string) bool {
	return strings.TrimSpace(text) != "" && printable(text)
}

func printable(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	})
}

// labelValue says that equals, where a test of a label gives it, is a text that may be read.
func labelValue(raw []byte) bool {
	if raw == nil {
		return true
	}
	var value string
	return raw[0] == '"' && json.Unmarshal(raw, &value) == nil && printable(value)
}
