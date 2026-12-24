package checks

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// factsEnv declares the facts of widgets, each a text.
func factsEnv(t *testing.T, names ...string) eval.Env {
	t.Helper()
	typ := resourcev2.ResourceType{Type: "widget"}
	for _, name := range names {
		typ.Facts = append(typ.Facts, resourcev2.FactField{Name: name, Kind: resourcev2.FactKindString})
	}
	declared, err := eval.NewFacts(typ)
	if err != nil {
		t.Fatal(err)
	}
	return eval.Env{Facts: declared, Body: nil}
}

func named(name string) check.Check {
	c := widgetCheck()
	c.ID = testPlugin + "/" + name
	return c
}

func packOf(list ...check.Check) check.Pack {
	return check.Pack{Schema: check.PackSchema, Checks: list}
}

func loadedIDs(lib *library) []string {
	var ids []string
	for _, c := range lib.checks() {
		ids = append(ids, c.Data().ID)
	}
	return ids
}

func bound(c check.Check) check.Check {
	c.Bind = map[string]check.Binding{"near": {Events: &check.Events{Window: "15m"}}}
	return c
}

func TestLoadRefusesAnIdThatIsTaken(t *testing.T) {
	shared := widgetCheck()
	shared.ID = "user/widget.shared"

	lib := newLibrary()
	issues := lib.load("one", []check.Pack{packOf(shared, shared)})
	if len(issues) != 1 || issues[0].Check != shared.ID || issues[0].Field != "id" {
		t.Fatalf("the same id twice in one load: %v", issues)
	}
	issues = lib.load("two", []check.Pack{packOf(shared)})
	if len(issues) != 1 || issues[0].Message != "the plugin one has loaded a check with this id" {
		t.Fatalf("an id that another plugin holds: %v", issues)
	}
	if len(lib.checks()) != 1 {
		t.Fatalf("the first plugin keeps its check: %d", len(lib.checks()))
	}
	// A plugin that reloads its own check is not refused by itself.
	if issues = lib.load("one", []check.Pack{packOf(shared)}); len(issues) != 0 {
		t.Fatalf("reload: %v", issues)
	}
}

func TestACheckTheHostCannotComputeHoldsNoID(t *testing.T) {
	lib := newLibrary()
	issues := lib.load(testPlugin, []check.Pack{packOf(bound(named("a")), named("a"))})
	if len(issues) != 1 || issues[0].Field != "bind" {
		t.Fatalf("issues = %v, want the binding alone", issues)
	}
	if got := loadedIDs(lib); !slices.Equal(got, []string{"demo/a"}) {
		t.Fatalf("loaded %v, want the check without the binding", got)
	}
}

// Nothing that the engine leaves out of a compile takes an id a real check has, or moves what an issue of another
// check calls it.
func TestWhatTheHostLeavesOutTakesNoIDAndMovesNoPosition(t *testing.T) {
	for _, list := range [][]check.Check{
		{bound(named("a")), named("zz-placeholder.0")},
		{named("zz-placeholder.0"), bound(named("a"))},
	} {
		lib := newLibrary()
		issues := lib.load(testPlugin, []check.Pack{packOf(list...)})
		if len(issues) != 1 || issues[0].Field != "bind" {
			t.Fatalf("issues = %v, want the binding alone", issues)
		}
		if got := loadedIDs(lib); !slices.Equal(got, []string{"demo/zz-placeholder.0"}) {
			t.Fatalf("loaded %v", got)
		}
	}

	broken := widgetCheck()
	broken.ID, broken.When = "demo/Broken", "1 +"
	issues := newLibrary().load(testPlugin, []check.Pack{
		packOf(bound(named("a"))),
		packOf(bound(named("b")), broken),
	})
	at := slices.IndexFunc(issues, func(i check.Issue) bool { return i.Field == "when" })
	if at < 0 || issues[at].Check != "packs[1].checks[1]" {
		t.Fatalf("issues = %v, want the predicate of packs[1].checks[1]", issues)
	}
	// A pack left with nothing to compile moves no later pack either.
	issues = newLibrary().load(testPlugin, []check.Pack{packOf(bound(named("a"))), {Schema: "other", Checks: nil}})
	if !slices.ContainsFunc(issues, func(i check.Issue) bool { return i.Field == "packs[1].schema" }) {
		t.Fatalf("issues = %v, want the schema of packs[1]", issues)
	}
}

// An id that another plugin holds is reported at the check that would have loaded, not at an earlier one of the same id
// that was left out or refused.
func TestAnIDThatIsTakenIsReportedAtTheCheckThatWouldLoad(t *testing.T) {
	theirs := widgetCheck()
	theirs.ID = "user/Widget"
	broken := theirs
	broken.When = "1 +"
	for name, first := range map[string]check.Check{"left out": bound(theirs), "refused": broken} {
		lib := newLibrary()
		lib.load("one", []check.Pack{packOf(theirs)})
		issues := lib.load("two", []check.Pack{packOf(first, theirs)})
		taken := slices.IndexFunc(issues, func(i check.Issue) bool {
			return i.Message == "the plugin one has loaded a check with this id"
		})
		if taken < 0 || issues[taken].Check != "packs[0].checks[1]" {
			t.Errorf("%s: issues = %v, want the id taken at packs[0].checks[1]", name, issues)
		}
	}
}

// A pack of another schema is skipped whole, so no check of it is the one that would have loaded.
func TestAnIDThatIsTakenIsNotReportedInAPackOfAnotherSchema(t *testing.T) {
	theirs := widgetCheck()
	theirs.ID = "user/Widget"
	lib := newLibrary()
	lib.load("one", []check.Pack{packOf(theirs)})
	issues := lib.load("two", []check.Pack{{Schema: "other", Checks: []check.Check{theirs}}, packOf(theirs)})
	taken := slices.IndexFunc(issues, func(i check.Issue) bool {
		return i.Message == "the plugin one has loaded a check with this id"
	})
	if taken < 0 || issues[taken].Check != "packs[1].checks[0]" {
		t.Errorf("issues = %v, want the id taken at packs[1].checks[0]", issues)
	}
}

func TestAnOverflowOfAdviceAloneIsNoRefusal(t *testing.T) {
	list := make([]check.Check, 0, check.MaxIssues+1)
	for i := range check.MaxIssues + 1 {
		list = append(list, named("Upper"+strconv.Itoa(i)))
	}
	lib := newLibrary()
	issues := lib.load(testPlugin, []check.Pack{packOf(list...)})
	if len(lib.checks()) != len(list) || len(issues) != check.MaxIssues+1 {
		t.Fatalf("%d loaded, %d issues", len(lib.checks()), len(issues))
	}
	for _, issue := range issues {
		if !issue.AuthorOnly {
			t.Fatalf("%+v is a refusal", issue)
		}
	}
}

func TestThePackBoundsHoldBeforeOwnersAreSplit(t *testing.T) {
	theirs := widgetCheck()
	theirs.ID = "user/widget.mine"

	full := make([]check.Check, 0, check.MaxChecksPerPack+1)
	for i := range check.MaxChecksPerPack {
		full = append(full, named("c"+strconv.Itoa(i)))
	}
	lib := newLibrary()
	issues := lib.load(testPlugin, []check.Pack{packOf(append(full, theirs)...)})
	if len(issues) != 1 || issues[0].Field != "packs[0].checks" || len(lib.checks()) != check.MaxChecksPerPack {
		t.Fatalf("a mixed pack of one too many: %v, %d loaded", issues, len(lib.checks()))
	}

	packs := make([]check.Pack, 0, config.MaxCheckPacks+1)
	for i := range config.MaxCheckPacks {
		packs = append(packs, packOf(named("p"+strconv.Itoa(i))))
	}
	lib = newLibrary()
	issues = lib.load(testPlugin, append(packs, packOf(theirs)))
	if len(issues) != 1 || issues[0].Field != "packs" || slices.Contains(loadedIDs(lib), theirs.ID) {
		t.Fatalf("a pack past the bound: %v, loaded %v", issues, loadedIDs(lib))
	}
}

func TestAPackOfOnePersonAloneIsNotRefused(t *testing.T) {
	theirs := widgetCheck()
	theirs.ID = "user/widget.mine"
	lib := newLibrary()
	if issues := lib.load(testPlugin, []check.Pack{packOf(theirs), packOf(named("a"))}); len(issues) != 0 {
		t.Fatalf("issues = %v", issues)
	}
	if got := loadedIDs(lib); !slices.Equal(got, []string{"demo/a", theirs.ID}) {
		t.Fatalf("loaded %v", got)
	}
}

func TestTheIssuesOfTheHostAreValueFreeAndCapped(t *testing.T) {
	hostile := bound(widgetCheck())
	hostile.ID = "demo/\x1b[2Jsecret"
	issues := newLibrary().load(testPlugin, []check.Pack{packOf(hostile)})
	if len(issues) != 1 || issues[0].Check != "packs[0].checks[0]" || strings.Contains(issues[0].Error(), "secret") {
		t.Fatalf("issues = %q", issues)
	}

	many := make([]check.Check, 0, 100)
	for i := range 100 {
		many = append(many, bound(named("c"+strconv.Itoa(i))))
	}
	issues = newLibrary().load(testPlugin, []check.Pack{packOf(many...)})
	if len(issues) != check.MaxIssues+1 || issues[check.MaxIssues].Message != "and 36 more" {
		t.Fatalf("%d issues, last %+v", len(issues), issues[len(issues)-1])
	}
}

// typed is an Inputs that gives the schema a test sets, and nothing else.
type typed struct {
	Inputs
	env eval.Env
}

func (s *typed) Schema(context.Context, Connection, string) (eval.Env, error) { return s.env, nil }

// The programs compiled for the declarations of the facts of a type are forgotten once the type declares others.
func TestTheProgramsOfOldFactsAreReleased(t *testing.T) {
	inputs := &typed{Inputs: nil, env: factsEnv(t, "status")}
	e := New(t.Context(), Ports{Inputs: inputs, Settings: nil, Clock: SystemClock(), Sink: nil, Redactor: passthrough{}}, Options{Workers: 1, Turn: 0})
	t.Cleanup(func() { _ = e.Close() })
	if issues := e.LoadPacks(testPlugin, []check.Pack{packOf(widgetCheck())}); len(issues) != 0 {
		t.Fatal(issues)
	}
	loaded := e.lib.checks()[0]
	old := inputs.env
	c := newConnState(Connection{ID: "conn", Provider: testPlugin})
	ts := newTypeState("widget")
	e.readSchema(t.Context(), c, ts)
	first, _ := loaded.Program(old)
	if first == nil {
		t.Fatal("no program")
	}
	inputs.env = factsEnv(t, "status", "score")
	e.readSchema(t.Context(), c, ts)
	if again, _ := loaded.Program(old); again == first {
		t.Fatal("the program of the facts the type no longer declares is still held")
	}
}

// A check that was withdrawn while a pass held it says nothing of the type: the coverage does not get its row back.
func TestARetiredRunGetsNoCoverageRowBack(t *testing.T) {
	inputs := &typed{Inputs: nil, env: factsEnv(t, "other")}
	e := New(t.Context(), Ports{Inputs: inputs, Settings: nil, Clock: SystemClock(), Sink: nil, Redactor: passthrough{}}, Options{Workers: 1, Turn: 0})
	t.Cleanup(func() { _ = e.Close() })
	c := newConnState(Connection{ID: "conn", Provider: testPlugin})
	run := newCheckRun(load(t, widgetCheck()), nil, eval.Params{}, FindingCheck{Plugin: testPlugin, ID: widgetCheck().ID})
	run.retired.Store(true)
	p := e.newPass(c, newTypeState("widget"), classBackground, modeScan)
	p.scan = []*checkRun{run}
	p.prepare(p.scan)
	if err := p.run(t.Context(), []Subject{widget(facts{"other": resourcev2.StringFact("x")})}); err != nil {
		t.Fatal(err)
	}
	if rows := e.Coverage("conn").Rows; len(rows) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
}
