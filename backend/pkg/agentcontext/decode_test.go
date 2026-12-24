package agentcontext

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// canary is a text that no error may hold.
const canary = "canary-7f3a"

type members = map[string]any

func resourceSubject(id string) members {
	return members{"kind": "resource", "route": members{"connection": "c1"}, "reference": members{
		"address": members{"provider": "widgets", "authority": "fixture", "type": "gadgets", "scope": []any{}, "id": id},
	}}
}

// detail is a record of a detail page that the decoder takes, as a tree that a test can change.
func detail() members {
	return members{
		"v": 1, "visit": 2, "unsaved": false, "connection": "c1",
		"page":    members{"plugin": "fixture-plugin", "contribution": "gadgets", "kind": "detail", "title": "alpha", "crumbs": []any{"Widgets"}},
		"subject": resourceSubject("g-1"),
	}
}

func encode(t testing.TB, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return string(data)
}

func at(record members, path ...string) members {
	for _, name := range path {
		next, ok := record[name].(members)
		if !ok {
			panic("no object at " + name)
		}
		record = next
	}
	return record
}

func repeated(value any, count int) []any {
	out := make([]any, count)
	for i := range out {
		out[i] = value
	}
	return out
}

func TestDecodeTakesTheSmallestAndTheLongestRecord(t *testing.T) {
	record, err := Decode(encode(t, detail()))
	require.NoError(t, err)
	require.NotNil(t, record.Subject)
	assert.Equal(t, `["omniview.address.v1","widgets","fixture","gadgets",[],"g-1"]`, record.Subject.AddressKey)

	full := encode(t, detail())
	_, err = Decode(full + strings.Repeat(" ", MaxRecordBytes-len(full)))
	require.NoError(t, err)

	edge := detail()
	at(edge, "page")["title"] = strings.Repeat("t", 118) + "\U0001F600"
	_, err = Decode(encode(t, edge))
	require.NoError(t, err, "120 UTF-16 units is not over the bound")
}

func TestDecodeRefusesARecordOverTheByteBoundBeforeReadingIt(t *testing.T) {
	record, err := Decode(canary + strings.Repeat("{", MaxRecordBytes))
	require.ErrorIs(t, err, ErrTooLarge)
	assert.Nil(t, record)
	assert.NotContains(t, err.Error(), canary)
}

func TestDecodeRefusesAHostileRecord(t *testing.T) {
	tests := map[string]func(record members){
		"a window that the record names":  func(r members) { r["window"] = canary },
		"an unknown member":               func(r members) { r["extra"] = canary },
		"a member spelt in another case":  func(r members) { r["Connection"] = canary },
		"an unknown member of the page":   func(r members) { at(r, "page")["extra"] = canary },
		"an unknown member of a subject":  func(r members) { at(r, "subject")["pluginID"] = canary },
		"an address key that is sent":     func(r members) { at(r, "subject")["addressKey"] = canary },
		"an unknown member of an address": func(r members) { at(r, "subject", "reference", "address")["extra"] = canary },
		"another version":                 func(r members) { r["v"] = 2 },
		"no version":                      func(r members) { delete(r, "v") },
		"no page":                         func(r members) { delete(r, "page") },
		"no unsaved":                      func(r members) { delete(r, "unsaved") },
		"a null member":                   func(r members) { r["subject"] = nil },
		"a visit under zero":              func(r members) { r["visit"] = -1 },
		"a visit that is not whole":       func(r members) { r["visit"] = 1.5 },
		"an empty connection":             func(r members) { r["connection"] = "" },
		"a long connection":               func(r members) { r["connection"] = strings.Repeat("c", 513) },
		"a long plugin":                   func(r members) { at(r, "page")["plugin"] = strings.Repeat("p", 513) },
		"a long contribution":             func(r members) { at(r, "page")["contribution"] = strings.Repeat("p", 513) },
		"a page kind that is not one":     func(r members) { at(r, "page")["kind"] = canary },
		"a title that is not text":        func(r members) { at(r, "page")["title"] = 7 },
		"a long title":                    func(r members) { at(r, "page")["title"] = canary + strings.Repeat("t", 120) },
		"a title one unit too long":       func(r members) { at(r, "page")["title"] = strings.Repeat("t", 119) + "\U0001F600" },
		"nine crumbs":                     func(r members) { at(r, "page")["crumbs"] = repeated("c", 9) },
		"a long crumb":                    func(r members) { at(r, "page")["crumbs"] = []any{strings.Repeat("c", 81)} },
		"a subject kind that is not one":  func(r members) { at(r, "subject")["kind"] = canary },
		"a subject with no connection":    func(r members) { at(r, "subject", "route")["connection"] = "" },
		"a subject with no id":            func(r members) { at(r, "subject", "reference", "address")["id"] = "" },
		"an empty incarnation":            func(r members) { at(r, "subject", "reference")["incarnation"] = "" },
		"a long label":                    func(r members) { at(r, "subject")["label"] = strings.Repeat("l", 121) },
		"a long part":                     func(r members) { at(r, "subject")["part"] = members{"kind": "wheel", "name": strings.Repeat("n", 257)} },
		"a connection subject with a ref": func(r members) { at(r, "subject")["kind"] = "connection" },
		"a type subject with a ref":       func(r members) { at(r, "subject")["kind"] = "type" },
		"a repeated scope dimension of a subject": func(r members) {
			at(r, "subject", "reference", "address")["scope"] = repeated(members{"dimension": "zone", "value": "a"}, 2)
		},
		"twenty-one selected subjects": func(r members) {
			r["selection"] = members{"count": 21, "subjects": repeated(resourceSubject("g"), 21)}
		},
		"a count under the subjects": func(r members) {
			r["selection"] = members{"count": 1, "subjects": repeated(resourceSubject("g"), 2)}
		},
		"a selection of nothing": func(r members) { r["selection"] = members{"count": 0, "subjects": []any{}} },
		"a selected connection": func(r members) {
			r["selection"] = members{"count": 1, "subjects": []any{members{"kind": "connection", "route": members{"connection": "c1"}}}}
		},
		"three scope dimensions": func(r members) {
			r["scope"] = []any{
				members{"dimension": "a", "values": []any{}}, members{"dimension": "b", "values": []any{}},
				members{"dimension": "c", "values": []any{}},
			}
		},
		"a repeated scope dimension": func(r members) { r["scope"] = repeated(members{"dimension": "a", "values": []any{}}, 2) },
		"seventeen scope values": func(r members) {
			r["scope"] = []any{members{"dimension": "a", "values": repeated("v", 17)}}
		},
		"a long scope value": func(r members) {
			r["scope"] = []any{members{"dimension": "a", "values": []any{strings.Repeat("v", 254)}}}
		},
		"a scope with no values": func(r members) { r["scope"] = []any{members{"dimension": "a"}} },
		"an omitted count of zero": func(r members) {
			r["scope"] = []any{members{"dimension": "a", "values": []any{}, "omitted": 0}}
		},
		"a panel tool that is not one": func(r members) { r["panel"] = members{"tool": canary} },
		"a type in the panel": func(r members) {
			r["panel"] = members{"tool": "logs", "subject": members{
				"kind": "type", "route": members{"connection": "c1"}, "plugin": "fixture-plugin", "provider": "widgets", "type": "gadgets",
			}}
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			tree := detail()
			change(tree)
			record, err := Decode(encode(t, tree))
			require.ErrorIs(t, err, ErrInvalid)
			assert.Nil(t, record)
			assert.Equal(t, ErrInvalid.Error(), err.Error(), "the words are fixed")
		})
	}
}

func TestDecodeRefusesTextThatIsNotOneRecord(t *testing.T) {
	whole := encode(t, detail())
	for name, encoded := range map[string]string{
		"nothing":                "",
		"not JSON":               canary,
		"a list":                 "[" + whole + "]",
		"two records":            whole + whole,
		"a repeated member":      strings.Replace(whole, `"v":1`, `"v":1,"v":1`, 1),
		"a lone surrogate":       strings.Replace(whole, `"alpha"`, `"\ud800"`, 1),
		"text that is not UTF-8": strings.Replace(whole, "alpha", "\xff", 1),
		"a deep nest":            strings.Repeat("[", 4000) + strings.Repeat("]", 4000),
	} {
		t.Run(name, func(t *testing.T) {
			record, err := Decode(encoded)
			require.ErrorIs(t, err, ErrInvalid)
			assert.Nil(t, record)
		})
	}
}

func TestDecodeTakesTheLargestWholeNumberThatTheWindowHolds(t *testing.T) {
	tree := detail()
	tree["visit"] = int64(9007199254740991)
	record, err := Decode(encode(t, tree))
	require.NoError(t, err)
	assert.Equal(t, int64(9007199254740991), record.Visit)

	tree["visit"] = int64(9007199254740992)
	_, err = Decode(encode(t, tree))
	require.ErrorIs(t, err, ErrInvalid)
}

// The deriver makes no subject and no selection of another connection than the page's, whatever the page is: only the
// focus of the graph page and the panel's session reach across.
func TestDecodeRefusesASubjectOfAnotherConnectionThanThePage(t *testing.T) {
	elsewhere := func() members {
		subject := resourceSubject("g-2")
		subject["route"] = members{"connection": "c2"}
		return subject
	}
	for _, kind := range []string{"list", "filter-list", "detail", "overview", "custom", "graph", "extension-view", "host"} {
		for name, change := range map[string]func(r members){
			"subject": func(r members) { r["subject"] = elsewhere() },
			"selection": func(r members) {
				r["selection"] = members{"count": 2, "subjects": []any{resourceSubject("g-1"), elsewhere()}}
			},
			"subject of no connection": func(r members) { delete(r, "connection") },
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				tree := detail()
				at(tree, "page")["kind"] = kind
				change(tree)

				_, err := Decode(encode(t, tree))

				require.ErrorIs(t, err, ErrInvalid)
			})
		}
	}
}
