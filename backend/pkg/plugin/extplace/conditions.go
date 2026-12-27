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

// testType is the member of a condition that tests the type of the resource.
const testType = "type"

// placementsOf are the placements the point that a binding names may have: the one that the host or the manifest says,
// and else any of the kind of the offer that a point of a plugin can have.
func placementsOf(target, kind string, points map[string]string) []Entry {
	if entry, ok := LookupHostPoint(target); ok {
		return []Entry{entry}
	}
	if entry, ok := Lookup(points[target]); ok {
		return []Entry{entry}
	}
	return slices.DeleteFunc(All(), func(e Entry) bool { return e.Kind != kind || e.HostPoint != nil })
}

// checkConditions applies the rules of the tests of a binding of the offer that name names, at the point target, whose
// placement is one of placements. `type` and `label` are of the resource an outlet is at, which only a point of the host
// that the catalogue says names one can tell: it is asked of the point, also where nobody knows its placement. `serves`
// is of the connection an outlet is read in, which its placement says.
func checkConditions(source, name, target string, placements []Entry, when []extmanifest.Comparison) error {
	point, _ := LookupHostPoint(target)
	seen := make(map[string]bool, len(when))
	for i := range when {
		test := &when[i]
		where := "condition " + strconv.Itoa(i+1) + " of " + name
		var once string
		var ofResource bool
		var err error
		switch {
		case test.Of != nil && test.Linked == nil:
			return refuse(where, "`of` beside `linked` alone")
		case test.Of != nil && !anotherPlugin(source, *test.Of):
			return refuse(where, "the ID of another plugin, or `of` to be omitted")
		case test.Type != nil:
			once, ofResource = testType, true
			err = checkSelectors(where, once, test, test.Type)
		case test.Serves != nil:
			once = "serves"
			err = checkSelectors(where, once, test, test.Serves)
		case test.Label != nil:
			once, ofResource = "label:"+*test.Label, true
			err = checkLabel(where, test)
		case test.Linked != nil && isHostType(*test.Linked):
			return refuse(where, "a type of the plugin")
		default:
			continue
		}
		if err != nil {
			return err
		}
		if seen[once] {
			return refuse(where, "each test once")
		}
		seen[once] = true
		// A test that can never hold is a mistake of the author.
		if ofResource && point.Names == "" {
			return refuse(where, "a point of the host that names a resource")
		}
		if test.Serves != nil && len(placements) > 0 && !slices.ContainsFunc(placements, func(e Entry) bool { return e.Connection }) {
			return refuse(where, "a point with a connection, not a "+placements[0].Placement)
		}
	}
	return nil
}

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
	if why := selectorsRefusal(selectors); why != "" {
		return refuse(where, why)
	}
	return nil
}

// selectorsRefusal says why what a test or a set of facts names is not 1–16 selectors of one provider, each once, and
// nothing where it is. The shape of the manifest holds the most.
func selectorsRefusal(selectors []extmanifest.Selector) string {
	if len(selectors) == 0 {
		return "an array of 1–16 entries"
	}
	seen := make(map[string]bool, len(selectors))
	for _, selector := range selectors {
		if !word(selector.Provider) || strings.Contains(selector.Provider, "*") || selector.Provider != selectors[0].Provider ||
			!word(selector.Type) || !typeselect.Valid(selector.Type) || seen[selector.Type] {
			return "distinct selectors of one provider, each exact, a prefix and /*, or *"
		}
		// The key of a visual writes the provider in front of the type: an author who copies it names no type.
		if key := "type:" + selector.Provider + "/"; strings.HasPrefix(selector.Type, key) {
			return "a type without \"" + key + "\", which is the key of a visual"
		}
		seen[selector.Type] = true
	}
	return ""
}

// checkLabel holds a test of a label to its key and, where one is given, its value.
func checkLabel(where string, test *extmanifest.Comparison) error {
	if !alone(test) {
		return refuse(where, "only these members: label, equals")
	}
	if !word(*test.Label) || !labelValue(test.Equals) {
		return refuse(where, "a label key, and its value for equals")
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
