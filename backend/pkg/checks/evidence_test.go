package checks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// redactorFunc is a Redactor that is a function of the name and the value.
type redactorFunc func(name string, value json.RawMessage) (json.RawMessage, error)

func (f redactorFunc) Redact(_ context.Context, _ *Subject, name string, value json.RawMessage) (json.RawMessage, error) {
	return f(name, value)
}

// firing evaluates a check that fires, with the redactor, and returns its result.
func firing(t *testing.T, data check.Check, subject Subject, redactor Redactor) check.Result {
	t.Helper()
	c := load(t, data)
	p, errs := c.programFor(nil)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	b := newBinding(redactor)
	b.reset(subject)
	out, _, err := b.evaluate(context.Background(), p, request{params: c.params.defaults, now: epoch(), fired: nil}, nil)
	if err != nil || len(out) != 1 {
		t.Fatalf("evaluate = %v, %v", out, err)
	}
	return out[0].Result
}

func evidenceOf(expression string) check.Check {
	data := widgetCheck()
	data.When = "true"
	data.Evidence = map[string]string{"value": expression}
	return data
}

func TestEvidenceIsCanonicalJSON(t *testing.T) {
	tests := []struct {
		expression string
		want       string
	}{
		{`{"b": 1, "a": {"y": true, "x": null}}`, `{"a":{"x":null,"y":true},"b":1}`},
		{`[1, 2u, 2.5, "x", [], {}]`, `[1,2,2.5,"x",[],{}]`},
		{`{1: "a", 20: "b", 3: "c"}`, `{"1":"a","20":"b","3":"c"}`},
		{`"<a href=\"x\">&</a>"`, `"<a href=\"x\">&</a>"`},
		{`"tab\there\nnew \u0001 \u2028 \u2029"`, `"tab\there\nnew \u0001 \u2028 \u2029"`},
		{`self.facts.broken`, `"a\ufffdb"`},
		{`1.0`, `1`},
		{`0.000001`, `0.000001`},
		{`0.0000001`, `1e-7`},
		{`1e21`, `1e+21`},
		{`-0.5`, `-0.5`},
		{`9223372036854775807`, `9223372036854775807`},
		{`18446744073709551615u`, `18446744073709551615`},
		{`b"ab"`, `"YWI="`},
		{`timestamp("2026-12-14T10:07:31Z")`, `"2026-12-14T10:07:31Z"`},
		{`duration("90m")`, `"5400s"`},
		{`null`, `null`},
		{`self.facts.tags`, `["dev","prod"]`},
		{`self.facts.labels`, `{"app":"web","tier":"1"}`},
	}
	subject := widget(facts{
		"broken": text("a\xffb"),
		"tags":   resourcev2.StringsFact([]string{"dev", "prod"}),
		"labels": resourcev2.StringMapFact(map[string]string{"tier": "1", "app": "web"}),
	})
	for _, test := range tests {
		got := firing(t, evidenceOf(test.expression), subject, passthrough{})
		if len(got.Evidence) != 1 || string(got.Evidence[0].Value) != test.want || got.Evidence[0].Reason != "" {
			t.Errorf("%s = %+v, want %s", test.expression, got.Evidence, test.want)
			continue
		}
		var decoded any
		if err := json.Unmarshal(got.Evidence[0].Value, &decoded); err != nil {
			t.Errorf("%s: %s is not JSON: %v", test.expression, got.Evidence[0].Value, err)
		}
	}
}

func TestEvidenceIsOrderedByName(t *testing.T) {
	data := widgetCheck()
	data.When = "true"
	data.Evidence = map[string]string{"zeta": "1", "alpha": "2", "Mid": "3", "mid": "4"}
	got := firing(t, data, widget(nil), passthrough{})
	names := make([]string, len(got.Evidence))
	for i, item := range got.Evidence {
		names[i] = item.Name
	}
	if want := "Mid alpha mid zeta"; strings.Join(names, " ") != want {
		t.Fatalf("names = %v, want %s", names, want)
	}
}

func TestEvidenceIsCappedAtItsSmallestOverflow(t *testing.T) {
	data := evidenceOf("self.facts.blob")
	// A string is its length and two quotes.
	fits := widget(facts{"blob": text(strings.Repeat("a", MaxEvidenceBytes-2))})
	got := firing(t, data, fits, passthrough{})
	if item := got.Evidence[0]; item.Reason != "" || len(item.Value) != MaxEvidenceBytes {
		t.Fatalf("an item of exactly the cap: reason %q, %d bytes", item.Reason, len(item.Value))
	}
	over := widget(facts{"blob": text(strings.Repeat("a", MaxEvidenceBytes-1))})
	got = firing(t, data, over, passthrough{})
	if item := got.Evidence[0]; item.Reason != check.ReasonOverBudget || item.Value != nil || item.Name != "value" {
		t.Fatalf("an item over the cap: %+v", item)
	}
	if got.Outcome != check.OutcomeFire {
		t.Fatalf("an item that does not fit does not change the outcome: %+v", got)
	}

	// A list is not followed past the cap, whatever its length.
	long := make([]string, resourcev2.MaxFactListItems)
	for i := range long {
		long[i] = strings.Repeat("b", 80)
	}
	got = firing(t, evidenceOf("self.facts.names"), widget(facts{"names": resourcev2.StringsFact(long)}), passthrough{})
	if item := got.Evidence[0]; item.Reason != check.ReasonOverBudget || item.Value != nil {
		t.Fatalf("a long list: %+v", item)
	}
}

func TestEvidenceThatCannotBeKept(t *testing.T) {
	tests := []struct {
		name       string
		expression string
		subject    Subject
		reason     check.Reason
	}{
		{"an expression that fails", "int(self.facts.status)", widget(facts{"status": text("x")}), check.ReasonInvalid},
		{"a fact that is absent", "self.facts.absent", widget(nil), check.ReasonMissing},
		{"a type", "type(1)", widget(nil), check.ReasonInvalid},
		{"a number that is not finite", "1.0 / 0.0", widget(nil), check.ReasonInvalid},
		{"a result that is not a value", "dyn(self.facts.names)[1]", widget(facts{"names": resourcev2.StringsFact([]string{"a"})}), check.ReasonInvalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := firing(t, evidenceOf(test.expression), test.subject, passthrough{})
			if got.Outcome != check.OutcomeFire || len(got.Evidence) != 1 {
				t.Fatalf("result = %+v: evidence does not change the outcome", got)
			}
			if item := got.Evidence[0]; item.Reason != test.reason || item.Value != nil {
				t.Fatalf("item = %+v, want the reason %s and no value", item, test.reason)
			}
		})
	}
}

func TestEvidenceIsNotEvaluatedUnlessTheCheckFires(t *testing.T) {
	data := widgetCheck()
	data.Evidence = map[string]string{"value": "int(self.facts.status)"}
	c := load(t, data)
	got := evaluate(t, c, widget(facts{"status": text("running")}))
	if got.Outcome != check.OutcomeClear || got.Evidence != nil || got.Message != "" {
		t.Fatalf("result = %+v", got)
	}
}

func TestEvidencePassesThroughTheRedactor(t *testing.T) {
	var asked []string
	subject := widget(facts{"token": text("hunter2"), "plain": text("visible")})
	subject.Key = "the-subject"
	data := widgetCheck()
	data.When = "true"
	data.Evidence = map[string]string{"token": "self.facts.token", "plain": "self.facts.plain", "broken": `"x"`}
	data.Message = "{evidence.plain} {self.facts.token}"
	redact := func(name string, value json.RawMessage) (json.RawMessage, error) {
		asked = append(asked, name+"="+string(value))
		switch name {
		case "token", "self.facts.token":
			return json.RawMessage(`"***"`), nil
		case "broken":
			return nil, ErrWithheld
		}
		return value, nil
	}
	c := load(t, data)
	p, _ := c.programFor(nil)
	b := newBinding(redactorFunc(redact))
	b.reset(subject)
	out, _, err := b.evaluate(context.Background(), p, request{params: nil, now: epoch(), fired: nil}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := out[0].Result
	items := map[string]check.EvidenceItem{}
	for _, item := range got.Evidence {
		items[item.Name] = item
	}
	if string(items["token"].Value) != `"***"` || string(items["plain"].Value) != `"visible"` {
		t.Fatalf("items = %+v", got.Evidence)
	}
	if items["broken"].Reason != check.ReasonForbidden || items["broken"].Value != nil {
		t.Fatalf("a value that may not be kept: %+v", items["broken"])
	}
	// The message quotes the subject through the redactor as well.
	if got.Message != "visible ***" {
		t.Fatalf("message = %q", got.Message)
	}
	if want := `broken="x" plain="visible" token="hunter2" self.facts.token="hunter2"`; strings.Join(asked, " ") != want {
		t.Fatalf("asked = %v, want %s", asked, want)
	}
}

func TestARedactorThatFailsOrAnswersBadly(t *testing.T) {
	tests := []struct {
		name   string
		redact redactorFunc
		reason check.Reason
	}{
		{"cannot answer", func(string, json.RawMessage) (json.RawMessage, error) { return nil, errors.New("no policy") }, check.ReasonUnavailable},
		{"answers with text that is not JSON", func(string, json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{"a":`), nil }, check.ReasonUnavailable},
		{"answers with more than the cap", func(string, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`"` + strings.Repeat("a", MaxEvidenceBytes) + `"`), nil
		}, check.ReasonOverBudget},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := firing(t, evidenceOf(`"x"`), widget(nil), test.redact)
			if item := got.Evidence[0]; item.Reason != test.reason || item.Value != nil {
				t.Fatalf("item = %+v, want %s", item, test.reason)
			}
		})
	}
}

func TestEvidenceDoesNotShareTheBuffersOfTheBinding(t *testing.T) {
	data := widgetCheck()
	data.When = "true"
	data.Evidence = map[string]string{"a": `"first"`, "b": `"second"`}
	got := firing(t, data, widget(nil), passthrough{})
	if string(got.Evidence[0].Value) != `"first"` || string(got.Evidence[1].Value) != `"second"` {
		t.Fatalf("items = %+v", got.Evidence)
	}
}

func TestTheMessage(t *testing.T) {
	data := widgetCheck()
	data.When = "true"
	data.Evidence = map[string]string{"restarts": "self.facts.restarts", "tags": "self.facts.tags", "gone": "self.facts.gone"}
	subject := widget(facts{
		"name":     text("web-1"),
		"restarts": resourcev2.NumberFact(7),
		"tags":     resourcev2.StringsFact([]string{"a", "b"}),
	})
	tests := []struct {
		template string
		want     string
	}{
		{"", ""},
		{"plain text, no placeholder", "plain text, no placeholder"},
		{"{self.facts.name} restarted {evidence.restarts} times", "web-1 restarted 7 times"},
		{"tags {evidence.tags}", `tags ["a","b"]`},
		{"{{literal}} braces {self.facts.name}", "{literal} braces web-1"},
		{"gone: {evidence.gone}, absent: {self.facts.nothing}", "gone: ?, absent: ?"},
		{"é{evidence.restarts}é", "é7é"},
	}
	for _, test := range tests {
		data.Message = test.template
		got := firing(t, data, subject, passthrough{})
		if got.Message != test.want {
			t.Errorf("%q = %q, want %q", test.template, got.Message, test.want)
		}
	}
}

func TestAMessageIsClippedOnACharacterBoundary(t *testing.T) {
	data := widgetCheck()
	data.When = "true"
	data.Evidence = map[string]string{"long": "self.facts.long"}
	data.Message = "{evidence.long}"
	// Two-byte characters: the cut falls inside one for an odd cap.
	subject := widget(facts{"long": text(strings.Repeat("é", 300))})
	got := firing(t, data, subject, passthrough{})
	if len(got.Message) > MaxMessageBytes || !utf8.ValidString(got.Message) || !strings.HasSuffix(got.Message, ellipsis) {
		t.Fatalf("message of %d bytes ends in %q", len(got.Message), got.Message[len(got.Message)-6:])
	}
	// A message with no placeholder is clipped once, when the check loads.
	data.Evidence, data.Message = nil, strings.Repeat("x", MaxMessageBytes+1)
	if got = firing(t, data, widget(nil), passthrough{}); len(got.Message) != MaxMessageBytes || !strings.HasSuffix(got.Message, ellipsis) {
		t.Fatalf("static message: %d bytes", len(got.Message))
	}
	data.Message = strings.Repeat("x", MaxMessageBytes)
	if got = firing(t, data, widget(nil), passthrough{}); got.Message != data.Message {
		t.Fatalf("a message at the cap is kept whole: %d bytes", len(got.Message))
	}
}
