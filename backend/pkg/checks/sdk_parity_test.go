package checks_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/checktest"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The sample pack of the SDK, and the owner of its checks.
const (
	sampleModule = "github.com/omniviewdev/plugin-sdk"
	sampleDir    = "templates/checks"
	sampleOwner  = "example"
)

// sampleFixture is what the engine needs of a fixture file of checktest.
type sampleFixture struct {
	Types    []resourcev2.ResourceType             `json:"types"`
	Now      time.Time                             `json:"now"`
	Params   map[string]map[string]json.RawMessage `json:"params"`
	Subjects []struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Address struct {
			ID    string            `json:"id"`
			Scope map[string]string `json:"scope"`
		} `json:"address"`
		Sensitive bool                            `json:"sensitive"`
		Facts     map[string]resourcev2.FactValue `json:"facts"`
		Body      json.RawMessage                 `json:"body"`
		Fired     map[string][]string             `json:"fired"`
		Bindings  map[string]sampleBinding        `json:"bindings"`
	} `json:"subjects"`
}

// sampleBinding is what a fixture gives for one binding of a kind that the engine has a port for: why it cannot be read,
// or its value.
type sampleBinding struct {
	Status check.Reason       `json:"status"`
	Metric *check.MetricValue `json:"metric"`
	Events []check.EventValue `json:"events"`
}

// signalBindings returns a port of the kinds that the sample pack is judged with.
func signalBindings() *memports.Bindings {
	return memports.NewBindings(check.KindMetric, check.KindEvents)
}

// sampleExpect is one expectation as a fixture writes it.
type sampleExpect struct {
	Subject     string                  `yaml:"subject"`
	Check       string                  `yaml:"check"`
	Part        string                  `yaml:"part"`
	Outcome     check.Outcome           `yaml:"outcome"`
	Reason      check.Reason            `yaml:"reason,omitempty"`
	Message     string                  `yaml:"message"`
	Evidence    map[string]any          `yaml:"evidence"`
	NoEvidence  map[string]check.Reason `yaml:"no_evidence"`
	Fingerprint string                  `yaml:"fingerprint"`
}

// reported is the checktest.TB that keeps what a run says is wrong.
type reported []string

func (*reported) Helper() {}

func (r *reported) Errorf(format string, args ...any) { *r = append(*r, fmt.Sprintf(format, args...)) }

// sampleRoot is the sample pack in the module cache, at the version of the SDK that the host is built with: there is no
// copy to drift from it.
func sampleRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", sampleModule).Output()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(strings.TrimSpace(string(out)), sampleDir)
}

func readFile(t *testing.T, root, name string) []byte {
	t.Helper()
	file, err := os.OpenInRoot(root, name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func testsOf(c check.Check) []string {
	if c.Tests == nil {
		return nil
	}
	return slices.Concat(c.Tests.Fires, c.Tests.Clears, c.Tests.Unknown)
}

// The engine, fed each sample fixture through its ports, gives what checktest gives: the same results byte for byte as
// the evaluator that checktest drives, which checktest itself then holds to what the engine gave. The fixtures it cannot
// run are those of the checks with a binding of a kind it has no port for.
func TestSDKParityOverTheSamplePack(t *testing.T) {
	root := sampleRoot(t)
	pack, err := check.DecodePack(readFile(t, root, "checks/example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	runnable, fixtures, beyond := split(t, pack)
	// C7 gives the engine the other kinds, and must take their fixtures from this list.
	want := []string{"fixtures/host-down.yaml", "fixtures/out-of-memory.yaml", "fixtures/several-problems.yaml"}
	if !slices.Equal(beyond, want) {
		t.Fatalf("fixtures the engine cannot run = %q, want %q", beyond, want)
	}

	// The fixtures as the SDK wrote them are the oracle that neither evaluator writes.
	held := t.TempDir()
	for _, name := range fixtures {
		writeFile(t, filepath.Join(held, name), readFile(t, root, name))
	}
	runChecktest(t, "the sample pack does not pass as it is", runnable, held)
	// A fixture whose subtest is not selected keeps what the SDK wrote.
	for _, name := range fixtures {
		t.Run(path.Base(name), func(t *testing.T) {
			var rewritten []byte
			synctest.Test(t, func(t *testing.T) { rewritten = parity(t, runnable, name, readFile(t, root, name)) })
			if len(rewritten) > 0 {
				writeFile(t, filepath.Join(held, name), rewritten)
			}
		})
	}
	if t.Failed() {
		return
	}
	runChecktest(t, "checktest does not give what the engine gave", runnable, held)
}

func runChecktest(t *testing.T, wrong string, pack check.Pack, dir string) {
	t.Helper()
	var said reported
	checktest.Run(&said, []check.Pack{pack}, dir)
	for _, problem := range said {
		t.Error(wrong + ": " + problem)
	}
}

// tallied holds what the coverage of the pass counts to what the evaluator driven as checktest gives for the same
// subjects. It runs before any evaluation on demand, which counts too.
func tallied(t *testing.T, name string, pack check.Pack, f fed, engine *checks.Engine) {
	t.Helper()
	// A count is of one type, check and outcome, and for an unknown one of its reason too.
	got := map[string]uint64{}
	count := func(into map[string]uint64, typ, id string, outcome check.Outcome, reason check.Reason, n uint64) {
		if n > 0 {
			into[fmt.Sprintf("%s %s %s %s", typ, id, outcome, reason)] += n
		}
	}
	for _, row := range engine.Coverage(f.connection.ID).Rows {
		count(got, row.Type, row.Check, check.OutcomeFire, "", row.Fired)
		count(got, row.Type, row.Check, check.OutcomeClear, "", row.Cleared)
		for reason, n := range row.Unknown {
			count(got, row.Type, row.Check, check.OutcomeUnknown, reason, n)
		}
	}
	want := map[string]uint64{}
	for _, e := range asChecktestAll(t, pack, f) {
		reason := check.Reason("")
		if e.Result.Outcome == check.OutcomeUnknown {
			reason = e.Result.Reason
		}
		count(want, e.typ, e.Check, e.Result.Outcome, reason, 1)
	}
	if !maps.Equal(got, want) {
		t.Errorf("%s: the pass counted\n %v\nand checktest gives\n %v", name, got, want)
	}
}

// typed is an evaluation and the type of its subject.
type typed struct {
	eval.Evaluation
	typ string
}

// asChecktestAll judges every subject of the fixture as checktest does.
func asChecktestAll(t *testing.T, pack check.Pack, f fed) []typed {
	t.Helper()
	lib, issues := eval.Compile(sampleOwner, pack)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	var out []typed
	for _, typ := range slices.Sorted(maps.Keys(f.envs)) {
		err := f.inputs.Subjects(t.Context(), f.connection, typ, func(batch []checks.Subject) bool {
			for i := range batch {
				for _, e := range asChecktest(t, lib, f, typ, batch[i]) {
					out = append(out, typed{Evaluation: e, typ: typ})
				}
			}
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// split returns the checks of the pack that the engine loads, the fixtures they name, and the fixtures of the others,
// each list in order.
func split(t *testing.T, pack check.Pack) (check.Pack, []string, []string) {
	t.Helper()
	loader := checks.New(t.Context(), checks.Ports{
		Inputs: memports.NewInputs(), Settings: memports.NewSettings(), Clock: memports.NewClock(rigEpoch()),
		Sink: nil, Redactor: memports.NewRedactor(), Bindings: signalBindings(),
	}, checks.Options{})
	refused := make(map[string]struct{})
	for _, issue := range loader.LoadPacks(sampleOwner, []check.Pack{pack}) {
		if !strings.HasPrefix(issue.Message, "unsupported binding kind ") {
			t.Fatalf("the engine refuses a sample check for another reason: %v", issue)
		}
		refused[issue.Check] = struct{}{}
	}
	closeEngine(t, loader)

	runnable := check.Pack{Schema: pack.Schema, Checks: nil}
	fixtures, beyond := map[string]struct{}{}, map[string]struct{}{}
	for _, c := range pack.Checks {
		into := fixtures
		if _, ok := refused[c.ID]; ok {
			into = beyond
		} else {
			runnable.Checks = append(runnable.Checks, c)
		}
		for _, name := range testsOf(c) {
			into[name] = struct{}{}
		}
	}
	return runnable, slices.Sorted(maps.Keys(fixtures)), slices.Sorted(maps.Keys(beyond))
}

func closeEngine(t *testing.T, engine *checks.Engine) {
	t.Helper()
	if err := engine.Close(); err != nil {
		t.Error(err)
	}
}

func writeFile(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o700), os.WriteFile(name, data, 0o600)); err != nil {
		t.Fatal(err)
	}
}

// fed is one fixture in the ports of an engine.
type fed struct {
	connection checks.Connection
	fixture    sampleFixture
	inputs     *memports.Inputs
	settings   *memports.Settings
	envs       map[string]eval.Env
	// bindings holds what the fixture gives for the bindings of its subjects.
	bindings *memports.Bindings
	// ids are the ids of the subjects of the fixture by their keys.
	ids map[string]string
}

func decodeFixture(t *testing.T, data []byte) sampleFixture {
	t.Helper()
	var tree any
	if err := yaml.Unmarshal(data, &tree); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var fixture sampleFixture
	if err = json.Unmarshal(encoded, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func feed(t *testing.T, name string, data []byte) fed {
	t.Helper()
	f := fed{
		connection: checks.Connection{ID: "fixture", Provider: sampleOwner}, fixture: decodeFixture(t, data),
		inputs: memports.NewInputs(), settings: memports.NewSettings(),
		envs: map[string]eval.Env{}, bindings: signalBindings(), ids: map[string]string{},
	}
	for id, params := range f.fixture.Params {
		f.settings.SetParams(f.connection.ID, id, params)
	}
	types := map[string]resourcev2.ResourceType{}
	for _, typ := range f.fixture.Types {
		facts, err := eval.NewFacts(typ)
		if err != nil {
			t.Fatal(err)
		}
		f.envs[typ.Type], types[typ.Type] = eval.Env{Facts: facts, Body: nil}, typ
		f.inputs.SetSchema(f.connection, typ.Type, f.envs[typ.Type], nil)
	}
	for i := range f.fixture.Subjects {
		s := &f.fixture.Subjects[i]
		if len(s.Fired) > 0 {
			t.Fatalf("%s: a runnable fixture gives fired parts, which this test does not feed the engine", name)
		}
		address := resourcev2.DurableAddress{Provider: sampleOwner, Type: s.Type, Scope: nil, ID: s.Address.ID}
		facts := map[string]resourcev2.FactValue{
			"name": resourcev2.StringFact(s.Address.ID), "type": resourcev2.StringFact(s.Type),
		}
		for _, dimension := range slices.Sorted(maps.Keys(s.Address.Scope)) {
			value := s.Address.Scope[dimension]
			address.Scope = append(address.Scope, resourcev2.ScopeEntry{Dimension: dimension, Value: value})
			facts[dimension] = resourcev2.StringFact(value)
		}
		maps.Copy(facts, s.Facts)
		key, _, err := check.DurableSubjectKey(sampleOwner, types[s.Type].Environment, address)
		if err != nil {
			t.Fatal(err)
		}
		object := memports.Object{Key: key, Durable: true, Facts: facts, Body: nil, BodyRevision: "", Sensitive: s.Sensitive}
		if len(s.Body) > 0 {
			body, bodyErr := resourcev2.JSONToValue(s.Body)
			if bodyErr != nil {
				t.Fatal(bodyErr)
			}
			object.Body, object.BodyRevision = &body, "1"
		}
		f.ids[key] = s.ID
		for name, given := range s.Bindings {
			f.bindings.Set(f.connection.ID, key, name, eval.BindingValue{Reason: given.Status, Metric: given.Metric, Events: given.Events})
		}
		f.inputs.Put(f.connection, s.Type, object)
	}
	return f
}

// parity judges one fixture with the engine and with the evaluator as checktest drives it, holds the two to the same
// bytes, and returns the fixture with what the engine gave as its expectations.
func parity(t *testing.T, pack check.Pack, name string, data []byte) []byte {
	t.Helper()
	f := feed(t, name, data)
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: f.inputs, Settings: f.settings, Clock: memports.NewClock(f.fixture.Now), Sink: nil,
		Redactor: memports.NewRedactor(), Bindings: f.bindings,
	}, checks.Options{})
	defer closeEngine(t, engine)
	if issues := engine.LoadPacks(sampleOwner, []check.Pack{pack}); len(issues) != 0 {
		t.Fatal(issues)
	}
	if err := engine.Observe(f.connection); err != nil {
		t.Fatal(err)
	}
	engine.Flush()
	synctest.Wait()
	engine.Flush()

	tallied(t, name, pack, f, engine)
	found := map[string]checks.Finding{}
	for finding := range engine.Findings(checks.Query{Connection: f.connection.ID}).All() {
		found[finding.ID] = *finding
	}
	expects := judge(t, name, pack, f, engine, found)
	// A finding that no evaluation of a fixture gives would be one that the pass made and the evaluator does not.
	for id := range found {
		if !slices.ContainsFunc(expects, func(e sampleExpect) bool { return e.Fingerprint == id && e.Outcome == check.OutcomeFire }) {
			t.Errorf("%s: the engine holds a finding of %s that is not a result", name, found[id].Check)
		}
	}
	return rewrite(t, data, expects)
}

// judge evaluates every subject of the fixture with the engine and as checktest does, and returns what the engine gave.
func judge(
	t *testing.T, name string, pack check.Pack, f fed, engine *checks.Engine, found map[string]checks.Finding,
) []sampleExpect {
	t.Helper()
	lib, issues := eval.Compile(sampleOwner, pack)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	var expects []sampleExpect
	for _, typ := range slices.Sorted(maps.Keys(f.envs)) {
		listErr := f.inputs.Subjects(t.Context(), f.connection, typ, func(batch []checks.Subject) bool {
			for i := range batch {
				subject := batch[i]
				got, err := engine.Evaluate(t.Context(), subject)
				if err != nil {
					t.Fatal(err)
				}
				want := asChecktest(t, lib, f, typ, subject)
				compare(t, name+", subject "+f.ids[subject.Key], got, want)
				expects = append(expects, expectations(t, f.ids[subject.Key], subject.Key, lib, got)...)
				held(t, name+", subject "+f.ids[subject.Key], subject.Key, lib, got, found)
			}
			return true
		})
		if listErr != nil {
			t.Fatal(listErr)
		}
	}
	return expects
}

// rewrite returns the fixture with other expectations, and every other node as it was.
func rewrite(t *testing.T, data []byte, expects []sampleExpect) []byte {
	t.Helper()
	var document, list yaml.Node
	if err := errors.Join(yaml.Unmarshal(data, &document), list.Encode(expects)); err != nil {
		t.Fatal(err)
	}
	members := document.Content[0].Content
	for i := 0; i+1 < len(members); i += 2 {
		if members[i].Value == "expect" {
			members[i+1] = &list
		}
	}
	rewritten, err := yaml.Marshal(&document)
	if err != nil {
		t.Fatal(err)
	}
	return rewritten
}

// asChecktest judges a subject as checktest does: a program for the declarations of its type, the params the fixture
// gives, and the time of the fixture.
func asChecktest(t *testing.T, lib *eval.Library, f fed, typ string, subject checks.Subject) []eval.Evaluation {
	t.Helper()
	env, fixture := f.envs[typ], f.fixture
	var out []eval.Evaluation
	for _, c := range lib.Checks() {
		if !c.Matches(subject.Provider, subject.Type) {
			continue
		}
		// A fixture declares the facts that the checks naming it read: the type of another check's refuses it, and
		// the engine must then give nothing for it.
		program, _ := c.Program(env)
		if program == nil {
			continue
		}
		params, err := c.BindParams(fixture.Params[c.Data().ID])
		if err != nil {
			t.Fatal(err)
		}
		evaluator := eval.NewEvaluator(nil)
		if !subject.Sensitive {
			evaluator = eval.NewEvaluator(keepEvidence{})
		}
		evaluator.Reset(eval.Subject{
			Source: nil, Sensitive: subject.Sensitive, Facts: subject.Facts, Body: subject.Body,
			Bindings: fixtureReader{fed: f, key: subject.Key},
		})
		out, _, err = evaluator.Evaluate(t.Context(), program, eval.Request{Params: params, Now: fixture.Now, Fired: nil}, out)
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// fixtureReader answers the bindings of one subject as checktest does, from the fixture.
type fixtureReader struct {
	fed fed
	key string
}

func (r fixtureReader) Binding(_ context.Context, _ *eval.Subject, request eval.BindingRequest) (eval.BindingValue, error) {
	for i := range r.fed.fixture.Subjects {
		if s := &r.fed.fixture.Subjects[i]; s.ID == r.fed.ids[r.key] {
			given, ok := s.Bindings[request.Name]
			if ok {
				return eval.BindingValue{Reason: given.Status, Metric: given.Metric, Events: given.Events}, nil
			}
		}
	}
	return eval.BindingValue{Reason: check.ReasonUnavailable}, nil
}

type keepEvidence struct{}

func (keepEvidence) Redact(_ context.Context, _ *eval.Subject, _ string, value json.RawMessage) (json.RawMessage, error) {
	return value, nil
}

// compare holds the results of the engine to those of the evaluator, byte for byte.
func compare(t *testing.T, at string, got, want []eval.Evaluation) {
	t.Helper()
	lines := func(list []eval.Evaluation) []string {
		out := make([]string, len(list))
		for i := range list {
			data, err := json.Marshal(list[i])
			if err != nil {
				t.Fatal(err)
			}
			out[i] = string(data)
		}
		slices.Sort(out)
		return out
	}
	if g, w := lines(got), lines(want); !slices.Equal(g, w) {
		t.Errorf("%s:\n engine    %s\n checktest %s", at, g, w)
	}
}

func fingerprint(t *testing.T, lib *eval.Library, key string, e eval.Evaluation) string {
	t.Helper()
	c, ok := lib.Check(e.Check)
	if !ok {
		t.Fatalf("no check %s", e.Check)
	}
	return check.Fingerprint(c.Owner(), e.Check, c.Major(), key, e.Part)
}

// held holds the finding of each result that fired to the result, byte for byte.
func held(
	t *testing.T, at, key string, lib *eval.Library, got []eval.Evaluation, found map[string]checks.Finding,
) {
	t.Helper()
	for _, e := range got {
		if e.Result.Outcome != check.OutcomeFire {
			continue
		}
		finding, ok := found[fingerprint(t, lib, key, e)]
		kept, keptErr := json.Marshal(finding.Evidence)
		given, givenErr := json.Marshal(e.Result.Evidence)
		if err := errors.Join(keptErr, givenErr); err != nil {
			t.Fatal(err)
		}
		if !ok || finding.Message != e.Result.Message || string(kept) != string(given) {
			t.Errorf("%s, check %s: the finding (%v) is %q with %s, the result %q with %s",
				at, e.Check, ok, finding.Message, kept, e.Result.Message, given)
		}
	}
}

// expectations returns the results of one subject as a fixture writes them.
func expectations(t *testing.T, subject, key string, lib *eval.Library, got []eval.Evaluation) []sampleExpect {
	t.Helper()
	out := make([]sampleExpect, 0, len(got))
	for _, e := range got {
		part := ""
		if e.Part != nil {
			part = e.Part.Name
		}
		expect := sampleExpect{
			Subject: subject, Check: e.Check, Part: part, Outcome: e.Result.Outcome, Reason: e.Result.Reason,
			Message: e.Result.Message, Evidence: map[string]any{}, NoEvidence: map[string]check.Reason{},
			Fingerprint: fingerprint(t, lib, key, e),
		}
		for _, item := range e.Result.Evidence {
			if item.Reason != "" {
				expect.NoEvidence[item.Name] = item.Reason
				continue
			}
			var value any
			if err := json.Unmarshal(item.Value, &value); err != nil {
				t.Fatal(err)
			}
			expect.Evidence[item.Name] = value
		}
		out = append(out, expect)
	}
	return out
}
