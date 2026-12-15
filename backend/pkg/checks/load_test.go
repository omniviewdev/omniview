package checks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// integerParam is a parameter of type integer, at least one, that defaults to three.
func integerParam() check.Param {
	minimum := action.Number("1")
	return check.Param{
		Schema:  action.SchemaProperty{Type: action.SchemaInteger, Minimum: minimum},
		Default: json.RawMessage("3"),
	}
}

func TestLoadRefusesEveryField(t *testing.T) {
	tooMany := map[string]string{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		tooMany[name] = `"x"`
	}
	tests := []struct {
		name   string
		change func(*check.Check)
		field  string
		text   string
	}{
		{"id without an owner", func(c *check.Check) { c.ID = "widget" }, "id", "<owner>/<name>"},
		{"id with an empty name", func(c *check.Check) { c.ID = "demo/" }, "id", "<owner>/<name>"},
		{"id owned by another plugin", func(c *check.Check) { c.ID = "other/widget" }, "id", "the plugin that ships it, demo, or user"},
		{"version", func(c *check.Check) { c.Version = "1" }, "version", "semantic version"},
		{"severity trace", func(c *check.Check) { c.Severity = severity.Trace }, "severity", "a finding is not a log line"},
		{"severity debug", func(c *check.Check) { c.Severity = severity.Debug }, "severity", "a finding is not a log line"},
		{"severity unset", func(c *check.Check) { c.Severity = "" }, "severity", "info, warning, error or fatal"},
		{"category", func(c *check.Check) { c.Category = "cost" }, "category", "the category of a check is one of"},
		{"maturity", func(c *check.Check) { c.Maturity = "beta" }, "maturity", "the maturity of a check is one of"},
		{"target without a provider", func(c *check.Check) { c.Target.Provider = "" }, "target", "a provider and a type"},
		{"target with a glob in the middle", func(c *check.Check) { c.Target.Type = "a*b" }, "target", "a provider and a type"},
		{"target glob without a prefix", func(c *check.Check) { c.Target.Type = "/*" }, "target", "a provider and a type"},
		{"binding kind", func(c *check.Check) { c.Needs = []check.Need{"related"} }, "needs", "unsupported binding kind related"},
		{"clock that is not a duration", func(c *check.Check) { c.Clock = "soon" }, "clock", "a clock is a duration"},
		{"clock under a second", func(c *check.Check) { c.Clock = "999ms" }, "clock", "a clock is at least 1s"},
		{"param name", func(c *check.Check) { c.Params = map[string]check.Param{"max-count": integerParam()} }, "params.max-count", "a plain name"},
		{"param schema", func(c *check.Check) {
			c.Params = map[string]check.Param{"limit": {Schema: action.SchemaProperty{Type: "tuple"}, Default: nil}}
		}, "params.limit.schema", ""},
		{"param default", func(c *check.Check) {
			p := integerParam()
			p.Default = json.RawMessage(`"three"`)
			c.Params = map[string]check.Param{"limit": p}
		}, "params.limit.default", "the value of limit"},
		{"param default below its minimum", func(c *check.Check) {
			p := integerParam()
			p.Default = json.RawMessage("0")
			c.Params = map[string]check.Param{"limit": p}
		}, "params.limit.default", "the value of limit"},
		{"each variable", func(c *check.Check) {
			c.Each = &check.Each{In: "self.facts.items", As: "self", Key: "", Part: ""}
		}, "each.as", "a plain name other than self"},
		{"each part too long", func(c *check.Check) {
			c.Each = &check.Each{In: "self.facts.items", As: "i", Key: "i", Part: strings.Repeat("p", 257)}
		}, "each.part", "at most 256 bytes"},
		{"each list is not a list", func(c *check.Check) {
			c.Each = &check.Each{In: "1 + 1", As: "i", Key: "string(i)", Part: ""}
			c.When = "i > 0"
		}, "each.in", "must give a list, and gives int"},
		{"each key is not text", func(c *check.Check) {
			c.Each = &check.Each{In: "self.facts.items", As: "i", Key: "1", Part: ""}
			c.When = `i == "x"`
		}, "each.key", "must give text"},
		{"too many evidence values", func(c *check.Check) { c.Evidence = tooMany }, "evidence", "at most 8 evidence values"},
		{"evidence name", func(c *check.Check) { c.Evidence = map[string]string{"a-b": `"x"`} }, "evidence.a-b", "a plain name"},
		{"evidence expression", func(c *check.Check) { c.Evidence = map[string]string{"a": "self.facts.status +"} }, "evidence.a", ""},
		{"message names no evidence", func(c *check.Check) { c.Message = "{evidence.nope}" }, "message", `no evidence value named "nope"`},
		{"message evidence path", func(c *check.Check) {
			c.Evidence = map[string]string{"a": `"x"`}
			c.Message = "{evidence.a.b}"
		}, "message", "names one value"},
		{"message root", func(c *check.Check) { c.Message = "{params.x}" }, "message", "reads evidence, self or the variable of each"},
		{"message path", func(c *check.Check) { c.Message = "{self.facts[0]}" }, "message", "a path of names separated by dots"},
		{"message not closed", func(c *check.Check) { c.Message = "a {evidence.a" }, "message", "not closed"},
		{"message stray brace", func(c *check.Check) { c.Message = "a } b" }, "message", "has no { before it"},
		{"message path that does not resolve", func(c *check.Check) { c.Message = "{self.name}" }, "message", "undefined field"},
		{"empty predicate", func(c *check.Check) { c.When = "" }, "when", "the expression is empty"},
		{"predicate syntax", func(c *check.Check) { c.When = "self.facts.status ==" }, "when", ""},
		{"predicate that is not Boolean", func(c *check.Check) { c.When = "1 + 1" }, "when", "must give true or false, and gives int"},
		{"predicate with an undeclared variable", func(c *check.Check) { c.When = "other == 1" }, "when", "undeclared reference"},
		{"predicate that reads the clock without one", func(c *check.Check) { c.When = "now > timestamp(1)" }, "when", "undeclared reference to 'now'"},
		{"predicate that reads an undeclared param", func(c *check.Check) { c.When = "params.limit > 1" }, "when", "undefined field 'limit'"},
		{"computed fact name", func(c *check.Check) { c.When = `self.facts[self.facts.status] == "x"` }, "when", "not a literal"},
		{"computed fact name in a presence test", func(c *check.Check) { c.When = `self.facts.status in self.facts` }, "when", "not a literal"},
		{"every fact", func(c *check.Check) { c.When = `size(self.facts) > 0` }, "when", "may only be read by name"},
		{"facts as a comprehension range", func(c *check.Check) { c.When = `self.facts.exists(k, k == "status")` }, "when", "may only be read by name"},
		{"body without a need", func(c *check.Check) { c.When = `self.body.spec.replicas == 0` }, "when", `must list "body" in needs`},
		{"macro variable that shadows self", func(c *check.Check) { c.When = `[1].exists(self, self == 1)` }, "when", "shadows a reserved name"},
		{"regex that is not a literal", func(c *check.Check) { c.When = `self.facts.status.matches(self.facts.status)` }, "when", "literal regex pattern"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data := widgetCheck()
			test.change(&data)
			errs := loadErrors(data)
			found := errorOf(errs, test.field)
			if found == nil {
				t.Fatalf("errors = %v, want one for the field %q", errs, test.field)
			}
			if found.Check != data.ID {
				t.Fatalf("the error names the check %q, want %q", found.Check, data.ID)
			}
			if !strings.Contains(found.Message, test.text) {
				t.Fatalf("message = %q, want it to contain %q", found.Message, test.text)
			}
			if !strings.Contains(found.Error(), data.ID+": "+test.field+": ") {
				t.Fatalf("Error() = %q does not name the check and the field", found.Error())
			}
		})
	}
}

// errorOf is the error of a field, or nil.
func errorOf(errs []LoadError, field string) *LoadError {
	for i := range errs {
		if errs[i].Field == field {
			return &errs[i]
		}
	}
	return nil
}

func TestLoadReportsEveryProblemOfACheck(t *testing.T) {
	data := widgetCheck()
	data.Severity = severity.Debug
	data.Category = "cost"
	data.Maturity = "beta"
	errs := loadErrors(data)
	fields := map[string]bool{}
	for _, err := range errs {
		fields[err.Field] = true
	}
	if len(errs) != 3 || !fields["severity"] || !fields["category"] || !fields["maturity"] {
		t.Fatalf("errors = %v, want one each for severity, category and maturity", errs)
	}
}

func TestLoadKeepsTheGoodChecksOfAPack(t *testing.T) {
	good, bad := widgetCheck(), widgetCheck()
	bad.ID = "demo/widget.bad"
	bad.When = "self.facts.status =="
	other := widgetCheck()
	other.ID = "demo/widget.other"

	lib := newLibrary()
	errs := lib.load(testPlugin, []check.Pack{
		{Schema: check.PackSchema, Checks: []check.Check{good, bad}},
		{Schema: "omniview.checks/v0", Checks: []check.Check{other}},
	})
	if len(errs) != 2 || errs[0].Check != "demo/widget.bad" || errs[0].Field != "when" ||
		errs[1].Check != "" || errs[1].Field != "schema" || errs[1].Message != `the schema of a pack is "omniview.checks/v1"` {
		t.Fatalf("errors = %v", errs)
	}
	loaded := lib.checks()
	if len(loaded) != 1 || loaded[0].data.ID != good.ID {
		t.Fatalf("loaded %d checks, want only %s", len(loaded), good.ID)
	}
}

func TestLoadReplacesWhatThePluginHad(t *testing.T) {
	first, second := widgetCheck(), widgetCheck()
	second.ID = "demo/widget.second"
	lib := newLibrary()
	lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{first}}})
	lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{second}}})
	if loaded := lib.checks(); len(loaded) != 1 || loaded[0].data.ID != second.ID {
		t.Fatalf("the second load must replace the first: %d checks", len(loaded))
	}
	if errs := lib.load(testPlugin, nil); len(errs) != 0 || len(lib.checks()) != 0 {
		t.Fatalf("an empty load unloads the plugin: %v, %d checks", errs, len(lib.checks()))
	}
}

func TestLoadRefusesAnIdThatIsTaken(t *testing.T) {
	shared := widgetCheck()
	shared.ID = "user/widget.shared"
	pack := []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{shared, shared}}}

	lib := newLibrary()
	errs := lib.load("one", pack)
	if len(errs) != 1 || errs[0].Field != "id" || errs[0].Message != "another check of the plugin has this id" {
		t.Fatalf("the same id twice in one load: %v", errs)
	}
	pack[0].Checks = pack[0].Checks[:1]
	if errs = lib.load("two", pack); len(errs) != 1 || errs[0].Message != "the plugin one has loaded a check with this id" {
		t.Fatalf("an id that another plugin holds: %v", errs)
	}
	if len(lib.checks()) != 1 {
		t.Fatalf("the first plugin keeps its check: %d", len(lib.checks()))
	}
	// A plugin that reloads its own check is not refused by itself.
	if errs = lib.load("one", pack); len(errs) != 0 {
		t.Fatalf("reload: %v", errs)
	}
}

func TestLoadDoesNotKeepWhatTheCallerOwns(t *testing.T) {
	data := widgetCheck()
	data.Evidence = map[string]string{"status": "self.facts.status"}
	data.Needs = []check.Need{check.NeedBody}
	c := load(t, data)
	data.Evidence["status"] = "1 +"
	data.Needs[0] = "related"
	data.When = "false"
	if c.data.Evidence["status"] != "self.facts.status" || c.data.Needs[0] != check.NeedBody || c.data.When == "false" {
		t.Fatalf("a loaded check shares the caller's data: %+v", c.data)
	}
}

func TestTargetMatching(t *testing.T) {
	tests := []struct {
		target   check.Target
		provider string
		typ      string
		want     bool
	}{
		{check.Target{Provider: "aws", Type: "ec2/instance"}, "aws", "ec2/instance", true},
		{check.Target{Provider: "aws", Type: "ec2/instance"}, "aws", "ec2/volume", false},
		{check.Target{Provider: "aws", Type: "ec2/instance"}, "gcp", "ec2/instance", false},
		{check.Target{Provider: "aws", Type: "ec2/*"}, "aws", "ec2/volume", true},
		{check.Target{Provider: "aws", Type: "ec2/*"}, "aws", "ec2", false},
		{check.Target{Provider: "aws", Type: "ec2/*"}, "aws", "ec2x/volume", false},
		{check.Target{Provider: "aws", Type: "ec2/*"}, "gcp", "ec2/volume", false},
		{check.Target{Provider: "aws", Type: "*"}, "aws", "anything/at/all", true},
		{check.Target{Provider: "aws", Type: "*"}, "gcp", "anything", false},
	}
	for _, test := range tests {
		data := widgetCheck()
		data.Target = test.target
		c := load(t, data)
		if got := c.matches(test.provider, test.typ); got != test.want {
			t.Errorf("target %+v on %s %s = %v, want %v", test.target, test.provider, test.typ, got, test.want)
		}
	}
}
