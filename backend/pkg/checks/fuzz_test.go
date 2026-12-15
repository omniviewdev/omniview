package checks

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// grammar turns bytes into CEL expressions over the facts status, n and tags, so
// that most inputs are expressions that load, and the fuzzer spends its time in
// evaluation and not in the parser.
type grammar struct {
	data  []byte
	pos   int
	depth int
}

// next consumes one byte, as a choice among n.
func (g *grammar) next(n int) int {
	if g.pos >= len(g.data) {
		return 0
	}
	b := int(g.data[g.pos])
	g.pos++
	return b % n
}

func (g *grammar) boolean() string {
	const maxDepth = 4
	if g.depth >= maxDepth {
		return []string{"true", "false"}[g.next(2)]
	}
	g.depth++
	defer func() { g.depth-- }()
	switch g.next(10) {
	case 0:
		return g.value() + " == " + g.value()
	case 1:
		return g.value() + " < " + g.value()
	case 2:
		return "(" + g.boolean() + ") && (" + g.boolean() + ")"
	case 3:
		return "(" + g.boolean() + ") || (" + g.boolean() + ")"
	case 4:
		return "!(" + g.boolean() + ")"
	case 5:
		return "has(self.facts." + g.fact() + ")"
	case 6:
		return `"` + g.fact() + `" in self.facts`
	case 7:
		return "self.facts.tags.exists(t, t == " + g.value() + ")"
	case 8:
		return "self.facts.tags.all(t, size(t) < " + g.value() + ")"
	default:
		return "true"
	}
}

func (g *grammar) fact() string { return []string{"status", "n", "tags", "other"}[g.next(4)] }

func (g *grammar) value() string {
	switch g.next(12) {
	case 0:
		return "self.facts.status"
	case 1:
		return "self.facts.n"
	case 2:
		return "self.facts.tags"
	case 3:
		return `"x"`
	case 4:
		return "1"
	case 5:
		return "2.5"
	case 6:
		return "size(self.facts.tags)"
	case 7:
		return "string(self.facts.n)"
	case 8:
		return "int(self.facts.n)"
	case 9:
		return `self.facts.status + "y"`
	case 10:
		return "size(self.facts.status)"
	default:
		return "self.facts." + g.fact()
	}
}

func FuzzEvaluate(f *testing.F) {
	f.Add([]byte{0, 0, 3}, []byte{1, 2}, "failed", 3.5, "a,b")
	f.Add([]byte{2, 5, 0, 6, 1}, []byte{9, 9, 9}, "x", 0.0, "")
	f.Add([]byte{3, 7, 3, 8, 4, 0, 0}, []byte{0}, "\xff\u2028<&>", -1e300, "x,xx,xxx")
	f.Add([]byte{4, 4, 4, 4, 4, 4}, []byte{255, 254}, "", 1e21, ",,")
	f.Fuzz(func(t *testing.T, when, evidence []byte, status string, n float64, tags string) {
		data := widgetCheck()
		data.When = (&grammar{data: when, pos: 0, depth: 0}).boolean()
		data.Evidence = map[string]string{"e": (&grammar{data: evidence, pos: 0, depth: 0}).value()}
		data.Message = "{evidence.e}"
		lib := newLibrary()
		if errs := lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{data}}}); len(errs) != 0 {
			return
		}
		c := lib.checks()[0]
		p, errs := c.programFor(nil)
		if len(errs) != 0 {
			t.Fatalf("a check that loaded does not compile: %v", errs)
		}
		subject := widget(facts{
			"status": text(status),
			"n":      resourcev2.NumberFact(n),
			"tags":   resourcev2.StringsFact(strings.Split(tags, ",")),
		})
		r := request{params: c.params.defaults, now: epoch(), fired: nil}
		var results [2][]Evaluation
		var spent [2]uint64
		for i := range results {
			b := newBinding(passthrough{})
			b.reset(subject)
			var err error
			results[i], spent[i], err = b.evaluate(context.Background(), p, r, nil)
			if err != nil {
				t.Fatalf("evaluate: %v", err)
			}
		}
		if !reflect.DeepEqual(results[0], results[1]) || spent[0] != spent[1] {
			t.Fatalf("replay differs: %+v and %+v", results[0], results[1])
		}
		if len(results[0]) != 1 {
			t.Fatalf("a check that judges the subject whole gave %d results", len(results[0]))
		}
		checkResult(t, results[0][0].Result)
	})
}

// checkResult asserts what holds for every result: the outcome and the reason are
// of the closed sets, and what a result keeps is within its caps.
func checkResult(t *testing.T, result check.Result) {
	t.Helper()
	if !result.Outcome.Valid() {
		t.Fatalf("outcome %q", result.Outcome)
	}
	if (result.Outcome == check.OutcomeUnknown) != (result.Reason != "") || (result.Reason != "" && !result.Reason.Valid()) {
		t.Fatalf("reason %q with the outcome %s", result.Reason, result.Outcome)
	}
	if len(result.Detail) > MaxDetailBytes || (result.Outcome != check.OutcomeUnknown && result.Detail != "") {
		t.Fatalf("detail %q with the outcome %s", result.Detail, result.Outcome)
	}
	if result.Outcome != check.OutcomeFire && (result.Message != "" || len(result.Evidence) != 0) {
		t.Fatalf("a result that is not a fire keeps a message or evidence: %+v", result)
	}
	if len(result.Message) > MaxMessageBytes || !utf8.ValidString(result.Message) || len(result.Evidence) > MaxEvidenceItems {
		t.Fatalf("message of %d bytes, %d evidence items", len(result.Message), len(result.Evidence))
	}
	for _, item := range result.Evidence {
		if len(item.Value) > MaxEvidenceBytes || (item.Reason != "" && item.Value != nil) || (item.Reason == "" && !json.Valid(item.Value)) {
			t.Fatalf("evidence item %+v", item)
		}
	}
}

// valueKinds are the parameter types that FuzzBind binds a value to.
func valueKinds() []action.SchemaProperty {
	return []action.SchemaProperty{
		{Type: action.SchemaString},
		{Type: action.SchemaInteger},
		{Type: action.SchemaNumber},
		{Type: action.SchemaBoolean},
		{Type: action.SchemaArray},
		{Type: action.SchemaArray, Items: &action.SchemaProperty{Type: action.SchemaInteger}},
		{Type: action.SchemaObject},
		{Type: action.SchemaObject, Properties: map[string]action.SchemaProperty{"k": {Type: action.SchemaNumber}}},
	}
}

func FuzzBind(f *testing.F) {
	for kind, seed := range []string{`"text"`, `7`, `2.5`, `true`, `[1,"a",null,{"b":[]}]`, `[1,2]`, `{"a":1,"b":[2]}`, `{"k":1.5}`} {
		f.Add(uint8(kind), []byte(seed), "a", "b")
	}
	f.Add(uint8(1), []byte(`1e400`), "", "")
	f.Add(uint8(1), []byte(`9223372036854775808`), "", "")
	f.Add(uint8(2), []byte(`-0`), "\xff", "")
	f.Add(uint8(4), []byte(`[`), "", "")
	f.Fuzz(func(t *testing.T, kind uint8, override []byte, key, value string) {
		kinds := valueKinds()
		data := widgetCheck()
		data.Params = map[string]check.Param{"p": {Schema: kinds[int(kind)%len(kinds)], Default: nil}}
		data.When = "params.p == params.p"
		lib := newLibrary()
		if errs := lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{data}}}); len(errs) != 0 {
			t.Fatalf("a check with one parameter does not load: %v", errs)
		}
		c := lib.checks()[0]
		values, err := c.params.bind(map[string]json.RawMessage{"p": json.RawMessage(override)})
		again, errAgain := c.params.bind(map[string]json.RawMessage{"p": json.RawMessage(override)})
		if (err == nil) != (errAgain == nil) || !reflect.DeepEqual(values, again) {
			t.Fatalf("binding twice differs: %v and %v", values, again)
		}
		// A bound parameter is a value that CEL reads as the type of its schema:
		// the predicate compares it to itself and holds.
		subject := widget(facts{key: text(value)})
		if err == nil {
			if got := evaluateWith(t, c, subject, request{params: values, now: epoch(), fired: nil}); got.results[0].Result.Outcome != check.OutcomeFire {
				t.Fatalf("the bound value %v of the kind %d does not compare to itself: %+v", values, kind, got.results[0].Result)
			}
		}
		// Every fact is a value CEL can read, or it is absent.
		b := newBinding(passthrough{})
		b.reset(subject)
		b.fact(key)
	})
}
