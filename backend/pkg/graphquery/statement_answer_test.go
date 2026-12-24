package graphquery

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the hub holds the answer to a statement to before and while it names it for a window: the bounds of the request, and the environments of the history, which no cell of a row may
// show. The history is scripted here, so that it answers as a history that breaks the bound or says an environment would, which the reference of the kit never does.

const (
	answerOwn   graphhistory.Environment = "env-ref-1"
	answerOther graphhistory.Environment = "env-ref-2"
)

// scriptedAnswer is a history that answers a statement with what it was given, and knows the environments it says it holds: those it tells a horizon of, and those it tells a usage of
// and no horizon, as an environment that holds nothing yet.
type scriptedAnswer struct {
	Reader
	result       graphhistory.StatementResult
	environments []graphhistory.Environment
	capped       []graphhistory.Environment
	// refused is what the history answers a statement with instead of a result, when it is set.
	refused error
}

func (s scriptedAnswer) Info(context.Context) (graphhistory.Info, error) {
	horizons := make([]graphhistory.Horizon, len(s.environments))
	for i, environment := range s.environments {
		horizons[i] = graphhistory.Horizon{Environment: environment, HistoryStart: "1"}
	}
	usage := make([]graphhistory.EnvironmentUsage, len(s.capped))
	for i, environment := range s.capped {
		usage[i] = graphhistory.EnvironmentUsage{Environment: environment, UsedBytes: 0, CapBytes: 1, OverCap: false}
	}
	return graphhistory.Info{Available: true, Horizons: horizons, Environments: usage}, nil
}

func (s scriptedAnswer) Statement(context.Context, graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	return s.result, s.refused
}

type openGate struct{}

func (openGate) Active() bool                                              { return true }
func (openGate) Enabled(string, string) bool                               { return true }
func (openGate) ClearedIn([]graphhistory.Environment) graphhistory.Instant { return "" }
func (openGate) ClearingIn(graphhistory.Environment) bool                  { return false }

// brokenRules keeps what the hub told of an answer that broke a rule.
type brokenRules struct {
	mu    sync.Mutex
	rules []string
}

func (b *brokenRules) Failed(context.Context, string, error) {}

func (b *brokenRules) Broke(_ context.Context, _ string, err error) {
	b.mu.Lock()
	b.rules = append(b.rules, err.Error())
	b.mu.Unlock()
}

// answerRig is a hub over a scripted history, and a window that reads through it.
type answerRig struct {
	hub       *Hub
	ctx       context.Context
	principal invocation.Principal
	broken    *brokenRules
	own       graphhistory.Environment
	// history is the scripted history, which a test may tell more environments of.
	history *scriptedAnswer
	// reached are the environments that connections of the call, other than the one it reads through, observe the pods of: the connection c2 observes the first, c3 the second.
	reached []graphhistory.Environment
}

// answerSources is what the host has open for an answer rig: the connection c1 observes the pods and the nodes of the rig's environment, and the connections that the
// test makes it reach observe the pods of another environment each.
type answerSources struct{ rig *answerRig }

func (s answerSources) Connected() []access.Key {
	keys := []access.Key{{Plugin: "kubernetes", Connection: "c1"}}
	for i := range s.rig.reached {
		keys = append(keys, access.Key{Plugin: "kubernetes", Connection: "c" + strconv.Itoa(i+2)})
	}
	return keys
}

func (s answerSources) Observe(_ context.Context, plugin, connection string) (access.Observation, error) {
	if plugin != "kubernetes" {
		return access.Observation{}, access.ErrNotConnected
	}
	observed := func(environment graphhistory.Environment, types ...string) []access.Observed {
		listed := make([]access.Observed, len(types))
		for i, typ := range types {
			listed[i] = access.Observed{Type: typ, Authority: "authority:" + connection, Environment: environment, Scopes: []string{""}}
		}
		return listed
	}
	if connection == "c1" {
		return access.Observation{Provider: "kubernetes", Types: observed(s.rig.own, "nodes", "pods"), Unobserved: nil}, nil
	}
	if index, err := strconv.Atoi(strings.TrimPrefix(connection, "c")); err == nil && index >= 2 && index-2 < len(s.rig.reached) {
		return access.Observation{Provider: "kubernetes", Types: observed(s.rig.reached[index-2], "pods"), Unobserved: nil}, nil
	}
	return access.Observation{}, access.ErrNotConnected
}

// newAnswerRig makes a hub that reaches the pods of the environment answerOwn through the connection c1, over a history that holds the environments, and answers a statement with
// the result.
func newAnswerRig(t testing.TB, result graphhistory.StatementResult, environments ...graphhistory.Environment) *answerRig {
	t.Helper()
	rig := &answerRig{own: answerOwn, broken: &brokenRules{}, history: &scriptedAnswer{Reader: nil, result: result, environments: environments, capped: nil, refused: nil}}
	// The window is the person's own, which no budget of the hub bounds: what these tests hold an answer to is the bounds of its request.
	windows, scope, transport := authenticatedWindow(t)
	rig.principal = scope.Principal()
	rig.hub, _ = New(Config{
		Reader: rig.history, Policy: access.New(answerSources{rig: rig}, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: rig.principal})),
		Admit: func(context.Context, string, access.Location) error { return nil }, WholePopulation: everyMember, Gate: openGate{}, Depth: func() int { return 2 }, Report: rig.broken,
	})
	var err error
	rig.ctx, err = invocation.NewBoundary(nil).Admit(scope.Context(transport), OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	return rig
}

func (r *answerRig) statement(maxRows int) (StatementResult, error) {
	var opts []Option
	for i := range r.reached {
		opts = append(opts, WithTargets(invocation.Target{Provider: "kubernetes", Connection: "c" + strconv.Itoa(i+2), ResourceType: "", Object: "", Action: "", Scope: nil}))
	}
	return r.hub.Statement(r.ctx, r.principal, StatementRequest{
		Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}, Text: "MATCH (n) RETURN n", MaxRows: maxRows,
	}, opts...)
}

// answerOf is an answer of rows of one column of any kind, and no graph.
func scriptedStatementOf(rows string, cost int) graphhistory.StatementResult {
	return graphhistory.StatementResult{
		EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Cost: graphhistory.StatementCost{Rounds: 1, Operations: 1, Rows: cost}, Settled: "1",
		Envelope: json.RawMessage(`{"version":1,"columns":[{"name":"n.name","type":"any"}],"rows":` + rows + `,"graph":{"nodes":[],"edges":[]},"meta":{"unobserved":[]}}`),
	}
}

func rowsOf(t *testing.T, result StatementResult) []any {
	t.Helper()
	var envelope struct {
		Rows []any `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(result.Envelope, &envelope))
	return envelope.Rows
}

func TestStatementRequiresWholePopulationsBeforePlanning(t *testing.T) {
	without, with := newFixture(t, false), newFixture(t, false)
	listing(t, without.ref, graphhistory.Population{Environment: without.env, Type: "pods"},
		upsertOf(namespaceDefault, "web-0", "4", "uid-web-0"))
	for _, f := range []*fixture{without, with} {
		f.denied["web-1"] = true
		f.hub.wholePopulation = func(_ context.Context, operation string, location access.Location) bool {
			return operation == OperationStatement && location.Reference.Address.Type != "pods"
		}
	}
	for _, text := range []string{"MATCH (p:pods) RETURN p", "MATCH (p:pods) RETURN p.name"} {
		for _, explain := range []bool{false, true} {
			read := func(f *fixture) (StatementResult, string) {
				got, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: text, Explain: explain})
				require.Error(t, err)
				require.Equal(t, "FORBIDDEN", codeOf(err))
				require.Equal(t, "Statements require permission to read every resource in the requested populations.", messageOf(t, err))
				assert.Zero(t, f.reader.callCount(), "even availability and planning must follow admission")
				return got, err.Error()
			}
			left, first := read(without)
			right, second := read(with)
			assert.Equal(t, StatementResult{}, left)
			assert.Equal(t, left, right)
			assert.Equal(t, first, second)
		}
	}
	with.hub.wholePopulation = nil
	assert.Equal(t, "FORBIDDEN", codeOf(askPodStatement(with)))
	assert.Zero(t, with.reader.callCount())
}

// An alias chosen by the caller cannot tell whether a matching environment exists outside the reach.
func TestStatementAliasDoesNotRevealHiddenHandles(t *testing.T) {
	const alias = "hidden_handle"
	out := scriptedStatementOf("[]", 1)
	out.Envelope = json.RawMessage(`{"version":1,"columns":[{"name":"` + alias + `","type":"string"}],"rows":[[{"string":"web"}]],"graph":{"nodes":[],"edges":[]},"meta":{}}`)
	answer := func(rig *answerRig) StatementResult {
		got, err := rig.hub.Statement(rig.ctx, rig.principal, StatementRequest{Target: clusterTarget("c1"), Text: "MATCH (n) RETURN n.name AS " + alias})
		require.NoError(t, err)
		assert.Empty(t, rig.broken.rules)
		return got
	}
	absent := answer(newAnswerRig(t, out, answerOwn))
	assert.Contains(t, string(absent.Envelope), alias)
	assert.Equal(t, absent, answer(newAnswerRig(t, out, answerOwn, alias)))
	capped := newAnswerRig(t, out, answerOwn)
	capped.history.capped = []graphhistory.Environment{alias}
	assert.Equal(t, absent, answer(capped))
}

// Creating an invisible environment first changes the number issued to the visible one.
func TestStatementReservedTextIsIndependentOfEnvironmentNumbering(t *testing.T) {
	for name, fragment := range map[string]string{
		"alias":            `"columns":[{"name":"env-ref-1","type":"string"}]`,
		"provider alias":   `"columns":[{"name":"` + providerHandle + `","type":"string"}]`,
		"provider ID":      `"columns":[{"name":"id","type":"string"}],"rows":[[{"string":"` + providerHandle + `"}]]`,
		"literal":          `"columns":[{"name":"p","type":"string"}],"rows":[[{"string":"env-ref-1"}]]`,
		"nested attribute": `"graph":{"nodes":[{"ref":REF,"attrs":{"debug":[{"id":"env\u002dref-1"}]}}]}`,
		"attribute key":    `"graph":{"nodes":[{"ref":REF,"attrs":{"env-ref-1":true}}]}`,
		"label":            `"graph":{"nodes":[{"ref":REF,"labels":{"debug":"env-ref-1"}}]}`,
		"label key":        `"graph":{"nodes":[{"ref":REF,"labels":{"env-ref-1":"v"}}]}`,
		"withheld label":   `"graph":{"nodes":[{"ref":REF,"withheld_labels":["env-ref-1"]}]}`,
		"relationship":     `"graph":{"edges":[{"src_ref":REF,"dst_ref":REF,"type":"env-ref-1"}]}`,
		"edge label":       `"graph":{"edges":[{"src_ref":REF,"dst_ref":REF,"type":"owns","label":"env-ref-1"}]}`,
		"resource name":    `"graph":{"nodes":[{"ref":{"env":"OWN","kind":"pods","name":"env-ref-1"}}]}`,
		"scope value":      `"graph":{"nodes":[{"ref":{"env":"OWN","kind":"pods","scope":"namespace=env-ref-1","name":"web"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			read := func(own graphhistory.Environment, environments ...graphhistory.Environment) (StatementResult, string) {
				ref := strings.ReplaceAll(seamPod, string(answerOwn), string(own))
				out := scriptedStatementOf("[]", 1)
				out.Envelope = seamEnvelope(strings.NewReplacer("REF", ref, "OWN", string(own)).Replace(fragment))
				rig := newAnswerRig(t, out, environments...)
				rig.own = own
				got, err := rig.statement(0)
				require.Error(t, err)
				require.Equal(t, "INTERNAL", codeOf(err))
				require.Equal(t, messageOf(t, envelopeBroken()), messageOf(t, err))
				return got, err.Error()
			}
			left, first := read(answerOwn, answerOwn)
			right, second := read(answerOther, answerOwn, answerOther)
			assert.Equal(t, StatementResult{}, left)
			assert.Equal(t, left, right)
			assert.Equal(t, first, second)
		})
	}
}

// The history provider's element IDs are ordinary UUIDv7 values. A UUID spelling in the
// caller's alias must also have the same outcome whether or not another environment exists.
func TestStatementElementIDAndAliasAreNotEnvironmentHandles(t *testing.T) {
	result := scriptedStatementOf("[]", 1)
	result.Envelope = seamEnvelope(`"columns":[{"name":"`+nodeUUID+`","type":"string"}]`, `"rows":[[{"string":"`+nodeUUID+`"}]]`)
	read := func(hidden ...graphhistory.Environment) StatementResult {
		rig := newAnswerRig(t, result, append([]graphhistory.Environment{providerHandle}, hidden...)...)
		rig.own = providerHandle
		answer, err := rig.hub.Statement(rig.ctx, rig.principal, StatementRequest{
			Target: clusterTarget("c1"), Text: "MATCH (p:pods) RETURN elementId(p) AS `" + nodeUUID + "`",
		})
		require.NoError(t, err)
		return answer
	}
	got := read()
	assert.Equal(t, got, read(nodeUUID))
	answer, err := ReadEnvelope(got.Envelope)
	require.NoError(t, err)
	assert.Equal(t, nodeUUID, answer.Columns[0].Name)
	assert.Equal(t, CellString, answer.Rows[0][0].Tag)
	assert.JSONEq(t, `"`+nodeUUID+`"`, string(answer.Rows[0][0].Value))
}

func TestStatementDiagnosticUsesTheSameHandleGuard(t *testing.T) {
	for _, test := range []struct {
		owner graphhistory.Environment
		diag  graphhistory.Diagnostic
	}{
		{providerHandle, graphhistory.Diagnostic{Message: providerHandle}},
		{"OLD", graphhistory.Diagnostic{Message: "OLD"}},
		{"OLD", graphhistory.Diagnostic{Message: "Invalid statement.", Code: "OLD"}},
		{nodeUUID, graphhistory.Diagnostic{Message: "01951986-a66c-79b7-982a-42540a93b543"}},
	} {
		rig := newAnswerRig(t, graphhistory.StatementResult{}, test.owner)
		rig.own = test.owner
		rig.history.refused = graphhistory.RefuseStatement(test.diag)
		got, err := rig.statement(0)
		require.Error(t, err)
		assert.Nil(t, got.Diagnostic)
		assert.NotContains(t, err.Error(), string(test.owner))
	}
}

func TestStatementLegacyHandleGuard(t *testing.T) {
	for _, test := range []struct{ environment, cell string }{
		{nodeUUID, `{"string":"` + nodeUUID + `"}`},
		{nodeUUID, `{"string":"01951986-a66c-79b7-982a-42540a93b543"}`},
		{"old", `{"string":"old"}`},
		{"old", `{"json":{"k":"old"}}`},
		{"old", `{"map":{"old":null}}`},
	} {
		raw := scriptedStatementOf(`[[`+test.cell+`]]`, 1)
		visible := graphhistory.Environment(test.environment)
		rig := newAnswerRig(t, raw, visible)
		rig.own = visible
		answer, err := rig.statement(0)
		require.Error(t, err)
		assert.Equal(t, "INTERNAL", codeOf(err))
		assert.Nil(t, answer.Envelope)
		// Hidden handles may not change an alias or literal into a probe.
		_, err = newAnswerRig(t, raw, answerOwn, visible).statement(0)
		require.NoError(t, err)
	}
}

// The name of a column is held to the same guard as a cell: no column of a history that keeps to the seam is named for an environment.
func TestAColumnThatIsNamedForTheHandleOfAnEnvironmentTheHubKnowsFailsTheCall(t *testing.T) {
	handle := string(answerOwn)
	result := scriptedStatementOf("[]", 0)
	result.Envelope = json.RawMessage(`{"version":1,"columns":[{"name":"` + handle + `","type":"any"}],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{"unobserved":[]}}`)
	rig := newAnswerRig(t, result, answerOwn)

	answered, err := rig.statement(0)

	require.Error(t, err)
	assert.Equal(t, "INTERNAL", resourcev2.ErrorCode(err))
	assert.NotContains(t, err.Error(), handle)
	assert.Nil(t, answered.Envelope)
	assert.Len(t, rig.broken.rules, 1, "the host is told that the history broke a rule")
}

// A statement that the history refuses, and can say why, is answered with the code of the fault and its place, from its beginning to its end, when each is what the seam says it is: a
// code that is a token, and a place that lies in the text that was sent, whose end is not before its beginning. A diagnostic that fails any of them is none, and the call is the host's own
// words for an invalid request. A history that names no code and no end is answered with neither.
func TestARefusalIsAnsweredWithItsCodeAndItsPlaceWhenTheyAreWhatTheSeamSays(t *testing.T) {
	const text = "MATCH (n) RETURN n"
	refusal := func(code string, line, column, endLine, endColumn int) graphhistory.Diagnostic {
		return graphhistory.Diagnostic{Message: "RETURN needs a pattern that names its variable.", Code: code, Line: line, Column: column, EndLine: endLine, EndColumn: endColumn}
	}
	answered := func(code string, line, column, endLine, endColumn int) *Diagnostic {
		return &Diagnostic{Message: "RETURN needs a pattern that names its variable.", Code: code, Line: line, Column: column, EndLine: endLine, EndColumn: endColumn}
	}
	for name, test := range map[string]struct {
		refused graphhistory.Diagnostic
		want    *Diagnostic
	}{
		"a code and a place from its beginning to its end": {refusal("UNKNOWN_VARIABLE", 1, 11, 1, 17), answered("UNKNOWN_VARIABLE", 1, 11, 1, 17)},
		"a place to the end of the text":                   {refusal("SYNTAX", 1, 18, 1, 19), answered("SYNTAX", 1, 18, 1, 19)},
		"a code and a beginning, and no end":               {refusal("SYNTAX", 1, 11, 0, 0), answered("SYNTAX", 1, 11, 0, 0)},
		"no code and no place":                             {refusal("", 0, 0, 0, 0), answered("", 0, 0, 0, 0)},
		"a message that is a reserved handle":              {graphhistory.Diagnostic{Message: "env-ref-1"}, nil},
		"a code that is not a token":                       {refusal("unknown-variable", 1, 11, 1, 17), nil},
		"a code that is too long":                          {refusal(strings.Repeat("A", graphhistory.MaxDiagnosticCode+1), 1, 11, 1, 17), nil},
		"an end before its beginning":                      {refusal("SYNTAX", 1, 11, 1, 10), nil},
		"an end column and no end line":                    {refusal("SYNTAX", 1, 11, 0, 1), nil},
		"an end past the end of the text":                  {refusal("SYNTAX", 1, 11, 1, 20), nil},
		"an end on a line that the text does not have":     {refusal("SYNTAX", 1, 11, 2, 1), nil},
		"an end with no beginning":                         {refusal("SYNTAX", 0, 0, 1, 5), nil},
		"a beginning past the end of the text":             {refusal("SYNTAX", 1, 20, 0, 0), nil},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newAnswerRig(t, graphhistory.StatementResult{}, answerOwn)
			rig.history.refused = graphhistory.RefuseStatement(test.refused)

			result, err := rig.hub.Statement(rig.ctx, rig.principal, StatementRequest{
				Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}, Text: text,
			})

			if test.want == nil {
				require.Error(t, err)
				assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "a diagnostic that is not what the seam says is no diagnostic")
				assert.Nil(t, result.Diagnostic)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, result.Diagnostic)
			assert.Zero(t, result.EnvelopeVersion)
			assert.Nil(t, result.Envelope)
		})
	}
}

// A window reads the place of a fault by these names.
func TestTheDiagnosticOfARefusalIsWrittenWithItsCodeAndItsEnd(t *testing.T) {
	encoded, err := json.Marshal(Diagnostic{Message: "m", Code: "UNKNOWN_VARIABLE", Line: 1, Column: 11, EndLine: 1, EndColumn: 17})

	require.NoError(t, err)
	assert.JSONEq(t, `{"message":"m","code":"UNKNOWN_VARIABLE","line":1,"column":11,"endLine":1,"endColumn":17}`, string(encoded))
}

// A reserved handle is never returned, even when no environment has that handle.
func TestStatementCellsRejectReservedHandles(t *testing.T) {
	knowings := map[string]struct {
		handle graphhistory.Environment
		know   func(rig *answerRig)
	}{
		"the environment of the call, from its reach": {answerOwn, func(*answerRig) {}},
		"an environment of another connection of the call, from its reach": {answerOther, func(rig *answerRig) {
			rig.reached = []graphhistory.Environment{answerOther}
		}},
		"another environment, from a horizon": {answerOther, func(rig *answerRig) {
			rig.history.environments = []graphhistory.Environment{answerOwn, answerOther}
		}},
		"another environment, from a usage and no horizon": {answerOther, func(rig *answerRig) { rig.history.capped = []graphhistory.Environment{answerOther} }},
		"another environment, from a usage while the call's own is cleared": {answerOther, func(rig *answerRig) {
			rig.history.environments, rig.history.capped = nil, []graphhistory.Environment{answerOther}
		}},
	}
	shapes := map[string]string{
		"a text":           `{"string":"HANDLE"}`,
		"a bare string":    `"HANDLE"`,
		"a list of cells":  `{"list":[{"string":"HANDLE"},{"string":"web"}]}`,
		"a map of cells":   `{"map":{"k":{"string":"HANDLE"}}}`,
		"the key of a map": `{"map":{"HANDLE":{"int":1}}}`,
		"a document":       `{"json":{"a":[["HANDLE"],{"b":"HANDLE"}]}}`,
		// ESCAPED is the handle written with the escape of each of its hyphens, which is the text it is.
		"a text written with escapes": `{"string":"ESCAPED"}`,
	}
	for knowing, test := range knowings {
		for shape, cell := range shapes {
			t.Run(knowing+", in "+shape, func(t *testing.T) {
				handle := string(test.handle)
				written := strings.NewReplacer("HANDLE", handle, "ESCAPED", strings.ReplaceAll(handle, "-", `\u002d`)).Replace(cell)
				out := scriptedStatementOf(`[[`+written+`],[`+written+`]]`, 2)
				rig := newAnswerRig(t, out, answerOwn)
				test.know(rig)

				result, err := rig.statement(0)

				require.Error(t, err)
				assert.Equal(t, "INTERNAL", resourcev2.ErrorCode(err))
				assert.Contains(t, err.Error(), "Graph history returned an answer that cannot be shown.")
				assert.NotContains(t, err.Error(), handle, "the words of the refusal hold nothing of the answer")
				assert.Nil(t, result.Envelope)
				assert.Len(t, rig.broken.rules, 1, "the host is told that the history broke a rule")
			})
		}
	}
}

func TestStatementKeepsTextOutsideReservedForms(t *testing.T) {
	for name, cell := range map[string]string{
		"a text that begins like one": `{"string":"env-ref-1a"}`,
		"a text that holds one":       `{"string":"a env-ref-1 b"}`,
		"a text of the length of one": `{"string":"env-ref-x"}`,
		"a number":                    `{"int":1}`,
		"a list that holds none":      `{"list":[{"string":"web"},null]}`,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newAnswerRig(t, scriptedStatementOf(`[[`+cell+`],[`+cell+`]]`, 2), answerOwn)

			result, err := rig.statement(0)

			require.NoError(t, err)
			var expected []any
			require.NoError(t, json.Unmarshal([]byte(`[[`+cell+`],[`+cell+`]]`), &expected))
			assert.Equal(t, expected, rowsOf(t, result))
			assert.Empty(t, rig.broken.rules, "a text is no rule that the history broke")
		})
	}
}

// The names of the members of an envelope are exact. The host decodes the envelope with encoding/json, which matches a name to a field without regard to case, and a window reads a
// name as it is written: an object that spells the name of a member the host reads in another case, as "Graph", "GRAPH", an "edges" with a long s, "VALID_TO" or a second "KIND" in
// a via, is read as two things, and is no answer. Each of the documents is an answer when the member is spelt as the seam spells it.
func TestAnEnvelopeThatSpellsAMemberTheHostReadsInAnotherCaseIsNoAnswer(t *testing.T) {
	const (
		ref     = `{"env":"env-ref-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
		instant = `"2026-11-17T02:14:00.000000Z"`
		columns = `"columns":[]`
		rows    = `"rows":[]`
		graph   = `"graph":{"nodes":[],"edges":[]}`
		meta    = `"meta":{}`
	)
	// whole is an envelope of the members it is given, which hold the name that a test spells in the place of MEMBER.
	whole := func(members ...string) func(string) json.RawMessage {
		return func(member string) json.RawMessage {
			return json.RawMessage(strings.ReplaceAll(`{"version":1,`+strings.Join(members, ",")+`}`, "MEMBER", member))
		}
	}
	graphNamed := whole(columns, rows, `"MEMBER":{"nodes":[{"ref":`+ref+`}],"edges":[]}`, meta)
	edgesNamed := whole(columns, rows, `"graph":{"nodes":[],"MEMBER":[{"type":"x","src_ref":`+ref+`,"dst_ref":`+ref+`}]}`, meta)
	for _, test := range []struct {
		name     string
		document func(member string) json.RawMessage
		// member is a spelling that the host reads as a name that it reads, and fine is one that it does not.
		member, fine string
		// translated says that the translation reads the object that holds the member, and so refuses it when nothing has checked the envelope before it.
		translated bool
	}{
		{`a graph spelt "Graph"`, graphNamed, "Graph", "graph", true},
		{`a graph spelt "GRAPH"`, graphNamed, "GRAPH", "graph", true},
		{`the edges of a graph spelt with a long s`, edgesNamed, "edge\u017f", "edges", true},
		{`the edges of a graph spelt with the escape of a long s`, edgesNamed, `edge\u017f`, "edges", true},
		{`an instant of a node spelt "VALID_TO"`, whole(columns, rows, `"graph":{"nodes":[{"ref":`+ref+`,"valid_from":`+instant+`,"MEMBER":`+instant+`}],"edges":[]}`, meta), "VALID_TO", "valid_to", true},
		{`an instant of an edge spelt "Valid_From_Gap"`, whole(columns, rows, `"graph":{"nodes":[],"edges":[{"type":"x","src_ref":`+ref+`,"dst_ref":`+ref+`,"valid_from":`+instant+`,"MEMBER":`+instant+`}]}`, meta), "Valid_From_Gap", "valid_from_gap", true},
		{`the end of an edge spelt "SRC_REF"`, whole(columns, rows, `"graph":{"nodes":[],"edges":[{"type":"x","MEMBER":`+ref+`,"dst_ref":`+ref+`}]}`, meta), "SRC_REF", "src_ref", true},
		{`a member of a reference spelt with the sign of the kelvin`, whole(columns, rows, `"graph":{"nodes":[{"ref":{"env":"env-ref-1","MEMBER":"pods","scope":"","name":"a"}}],"edges":[]}`, meta), "\u212aind", "kind", true},
		{`the populations that were not observed`, whole(columns, rows, graph, `"meta":{"MEMBER":[]}`), "Unobserved", "unobserved", true},
		{`the rows`, whole(columns, `"MEMBER":[]`, graph, meta), "ROWS", "rows", true},
		{`the version`, whole(columns, rows, graph, meta, `"MEMBER":1`), "Version", "level", true},
		{`a column named in another case`, whole(`"columns":[{"name":"n","type":"node","MEMBER":"x"}]`, rows, graph, meta), "NAME", "extra", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			shown := func(member string) (*answerRig, StatementResult, error) {
				answer := scriptedStatementOf("[]", 0)
				answer.Envelope = test.document(member)
				rig := newAnswerRig(t, answer, answerOwn)
				result, err := rig.statement(0)
				return rig, result, err
			}
			_, _, err := shown(test.fine)
			require.NoError(t, err, "the answer that spells the member as the seam does is shown")

			rig, result, err := shown(test.member)

			require.Error(t, err)
			assert.Equal(t, "INTERNAL", codeOf(err))
			assert.Empty(t, result.Envelope)
			assert.Len(t, rig.broken.rules, 1, "the host is told that the history broke a rule")
			if test.translated {
				_, err = translated(t, test.document(test.fine))
				require.NoError(t, err, "the translation writes the envelope that spells the member as the seam does")

				_, err = translated(t, test.document(test.member))

				require.Error(t, err, "the translation refuses a member it reads in another case, whatever checked the envelope before it")
				assert.Equal(t, "INTERNAL", codeOf(err))
			}
		})
	}
}

func TestStatementRefusesMalformedProviderCells(t *testing.T) {
	for reason, cell := range map[string]string{
		"unknown tag":        `{"unknown":{"text":"private"}}`,
		"bare value":         `1`,
		"two tags":           `{"string":"a","int":1}`,
		"duplicate tag":      `{"string":"a","\u0073tring":"b"}`,
		"duplicate map key":  `{"map":{"a":null,"\u0061":null}}`,
		"duplicate JSON key": `{"json":[{"x":true,"x":false}]}`,
		"invalid UTF-8":      "{\"string\":\"a\xff\"}",
		"null boolean":       `{"bool":null}`,
		"null node":          `{"node":null}`,
		"dangling node":      `{"list":[{"node":0}]}`,
		"dangling edge":      `{"map":{"key":{"edge":0}}}`,
		"path position":      `{"path":{"nodes":[0,0],"edges":[0]}}`,
		"invalid time":       `{"time":"2026-02-30T01:02:03.000000Z"}`,
		"fractional int":     `{"int":3.5}`,
		"int exponent":       `{"int":1e2}`,
		"unsafe positive":    `{"int":9007199254740992}`,
		"unsafe negative":    `{"int":-9007199254740993}`,
		"unsafe JSON":        `{"json":{"n":9007199254740993}}`,
		"float overflow":     `{"float":1e999}`,
		"bad float string":   `{"float":"NaN"}`,
		"bad int string":     `{"int":"1.5"}`,
		"missing path part":  `{"path":{"nodes":[]}}`,
		"extra path payload": `{"path":{"nodes":[],"edges":[],"secret":"x"}}`,
		"invalid nested tag": `{"list":[{"map":{"x":{"no":0}}}]}`,
	} {
		t.Run(reason, func(t *testing.T) {
			out := scriptedStatementOf(`[[`+cell+`]]`, 1)
			got, err := newAnswerRig(t, out, answerOwn).statement(0)
			require.Error(t, err)
			assert.Equal(t, StatementResult{}, got)
			assert.Equal(t, "INTERNAL", codeOf(err))
			assert.Equal(t, "Graph history returned an answer that cannot be shown.", messageOf(t, err))
		})
	}
	const rows = `[[{"list":[{"int":9007199254740991},{"int":"-9007199254740993"},{"float":1.5e+3},{"map":{"x":null}},{"json":{"a":true}}]}]]`
	got, err := newAnswerRig(t, scriptedStatementOf(rows, 1), answerOwn).statement(0)
	require.NoError(t, err)
	assert.Contains(t, string(got.Envelope), rows)
}

// The provider can report the admitted cost and still exceed it in the envelope. Zero planned rows is a real bound.
func TestStatementRunCannotDeliverMoreRowsThanPlanned(t *testing.T) {
	for _, planned := range []int{0, 1, GuestStatementRows} {
		t.Run(strconv.Itoa(planned), func(t *testing.T) {
			f := newAgentFixture(t, false)
			f.hub.reader = &liar{Reader: f.reader, statement: func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
				if query.Explain {
					return scriptedStatementOf("[]", planned), nil
				}
				return scriptedStatementOf("["+strings.Repeat("[null],", planned)+"[null]]", planned), nil
			}}

			got, err := f.hub.Statement(f.statementCtx(), f.principal, StatementRequest{Target: f.connection(), Text: podStatement()})

			require.Error(t, err)
			assert.Equal(t, internalFault, codeOf(err))
			assert.Equal(t, "Graph history ran a statement for more than its plan said.", messageOf(t, err))
			assert.Equal(t, StatementResult{}, got)
			assert.Len(t, f.reporter.broke, 1)
		})
	}
}

func TestTheRowsOfAnAnswerAreHeldToTheBoundOfTheRequestAtTheSmallestInputThatCrossesIt(t *testing.T) {
	rows := func(n int) string { return "[" + strings.Repeat("[null],", n-1) + "[null]]" }
	t.Run("one row is the most a request of one row allows", func(t *testing.T) {
		_, err := newAnswerRig(t, scriptedStatementOf(rows(1), 1), answerOwn).statement(1)
		require.NoError(t, err)
	})
	t.Run("two rows are one more than the admitted plan allows", func(t *testing.T) {
		rig := newAnswerRig(t, scriptedStatementOf(rows(2), 1), answerOwn)

		_, err := rig.statement(1)

		require.Error(t, err)
		assert.Equal(t, "INTERNAL", codeOf(err))
		assert.Equal(t, "Graph history ran a statement for more than its plan said.", messageOf(t, err))
		assert.Len(t, rig.broken.rules, 1, "the host is told that the history broke the bound")
	})
	t.Run("a request that leaves the rows to the default has a thousand", func(t *testing.T) {
		_, err := newAnswerRig(t, scriptedStatementOf(rows(DefaultStatementRows), DefaultStatementRows), answerOwn).statement(0)
		require.NoError(t, err)
		rig := newAnswerRig(t, scriptedStatementOf(rows(DefaultStatementRows+1), DefaultStatementRows), answerOwn)
		_, err = rig.hub.Statement(rig.ctx, rig.principal, StatementRequest{Target: clusterTarget("c1"), Text: podStatement(), Explain: true})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "more than the request allows")
	})
	t.Run("a plan that says it may hold more rows than the request allows is refused before the envelope is read", func(t *testing.T) {
		result := scriptedStatementOf(rows(1), 2)
		result.Envelope = json.RawMessage("this is not JSON, and nothing reads it")
		rig := newAnswerRig(t, result, answerOwn)

		_, err := rig.statement(1)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "more than the request allows", "the envelope was never read: an envelope that cannot be read would be told otherwise")
	})
}

func TestTheEnvelopeOfAnAnswerIsHeldToTheBoundOfTheHubAtTheSmallestInputThatCrossesIt(t *testing.T) {
	padded := func(size int) json.RawMessage {
		base := `{"version":1,"columns":[],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{}}`
		return json.RawMessage(base + strings.Repeat(" ", size-len(base)))
	}
	t.Run("an envelope of the bound is read", func(t *testing.T) {
		result := scriptedStatementOf("[]", 0)
		result.Envelope = padded(MaxStatementEnvelopeBytes)

		answer, err := newAnswerRig(t, result, answerOwn).statement(0)

		require.NoError(t, err)
		assert.Less(t, len(answer.Envelope), 300, "the white space of the history is not passed on")
	})
	t.Run("an envelope of one byte more is not read", func(t *testing.T) {
		result := scriptedStatementOf("[]", 0)
		result.Envelope = padded(MaxStatementEnvelopeBytes + 1)
		rig := newAnswerRig(t, result, answerOwn)

		_, err := rig.statement(0)

		require.Error(t, err)
		assert.Equal(t, "INTERNAL", codeOf(err))
		assert.Contains(t, err.Error(), "more than the request allows")
		assert.Len(t, rig.broken.rules, 1)
	})
	t.Run("an envelope of one byte more is refused before it is read, whatever it holds", func(t *testing.T) {
		result := scriptedStatementOf("[]", 0)
		result.Envelope = json.RawMessage(strings.Repeat("{", MaxStatementEnvelopeBytes+1))

		_, err := newAnswerRig(t, result, answerOwn).statement(0)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "more than the request allows", "an envelope that is read is told to be one that cannot be shown")
	})
}

func TestTheBoundsOfTheAnswerToAStatementAreInTheTableOfTheLimits(t *testing.T) {
	assert.Equal(t, 1_000, DefaultStatementRows)
	assert.Equal(t, MaxStatementRows*1024, MaxStatementEnvelopeBytes, "a kibibyte for each of the most rows a request may ask for")
	assert.Less(t, DefaultStatementRows, MaxStatementRows)
}

// The envelope of an answer names the connection of every resource of it, whatever it is asked about, and no environment.
func TestTheEnvelopeOfAnAnswerNamesTheConnectionOfEveryResourceOfIt(t *testing.T) {
	var nodes, edges []string
	for i := range 200 {
		ref := func(kind string) string {
			return `{"env":"` + string(answerOwn) + `","kind":"` + kind + `","scope":"namespace=n` + strconv.Itoa(i) + `","name":"r` + strconv.Itoa(i) + `"}`
		}
		nodes = append(nodes, `{"id":"p`+strconv.Itoa(i)+`","ref":`+ref("pods")+`}`, `{"id":"n`+strconv.Itoa(i)+`","ref":`+ref("nodes")+`}`)
		edges = append(edges, `{"id":"e`+strconv.Itoa(i)+`","src":"p","dst":"n","src_ref":`+ref("pods")+`,"dst_ref":`+ref("nodes")+`,"type":"runs_on","sense":"forward","inverse":false}`)
	}
	result := scriptedStatementOf("[]", 0)
	result.Envelope = json.RawMessage(`{"version":1,"columns":[],"rows":[],"graph":{"nodes":[` + strings.Join(nodes, ",") + `],"edges":[` + strings.Join(edges, ",") + `]},"meta":{"unobserved":[` +
		`{"env":"` + string(answerOwn) + `","kind":"pods","scope":""},{"env":"` + string(answerOwn) + `","kind":"nodes","scope":""}]}}`)
	rig := newAnswerRig(t, result, answerOwn)

	answer, err := rig.statement(0)

	require.NoError(t, err)
	assert.NotContains(t, string(answer.Envelope), string(answerOwn))
	envelope, err := ReadEnvelope(answer.Envelope)
	require.NoError(t, err)
	assert.Len(t, envelope.Graph.Nodes, 400)
	assert.Len(t, envelope.Graph.Edges, 200)
	assert.Len(t, envelope.Meta.Unobserved, 2)
	for _, node := range envelope.Graph.Nodes {
		assert.Equal(t, "c1", node.Resource.Route.Connection)
	}
	for _, population := range envelope.Meta.Unobserved {
		assert.Equal(t, "c1", population.Connection)
	}
}

// The pass over an envelope allocates for each resource it names and for nothing else that grows with the answer: what a node costs, a thousand cost a thousand times.
func TestTheTranslationOfAnEnvelopeAllocatesForEachNodeAndForNothingElse(t *testing.T) {
	envelope := func(references int) json.RawMessage {
		var nodes []string
		for i := range references {
			nodes = append(nodes, `{"id":"p`+strconv.Itoa(i)+`","labels":{"app":"web"},"ref":{"env":"`+string(answerOwn)+`","kind":"pods","scope":"namespace=shop","name":"web-`+strconv.Itoa(i)+`"},"valid_from":"2026-11-17T02:14:00.000000Z"}`)
		}
		return json.RawMessage(`{"version":1,"columns":[{"name":"p","type":"node"}],"rows":[],"graph":{"nodes":[` + strings.Join(nodes, ",") + `],"edges":[]},"meta":{"unobserved":[]}}`)
	}
	allocations := func(references int) float64 {
		raw := envelope(references)
		return testing.AllocsPerRun(20, func() {
			c, _ := translationCall(t)
			if _, err := c.envelopeOf(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
		})
	}
	few, many := allocations(10), allocations(1_000)

	assert.Less(t, (many-few)/990, 20.0, "a node costs the pass few allocations: %.1f for ten, and %.1f for a thousand", few, many)
}

// What the hub adds to the seam's read of a statement, in allocations, is a fraction of the read. The translation that was replaced decoded the envelope into maps and wrote
// them again, and made six times the allocations of the read of the reference on its own: at twenty relationships it showed already.
func TestAStatementAllocatesALittleMoreThanTheReadOfTheHistory(t *testing.T) {
	ctx := context.Background()
	reference := graphhistorytest.NewReference()
	t.Cleanup(func() { _ = reference.Close(ctx) })
	environment, err := reference.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "estate", Strong: true, Exclusive: false}}, DisplayName: "estate",
	})
	require.NoError(t, err)
	require.Equal(t, answerOwn, environment)
	ref := func(kind, name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: environment, Type: kind, Scope: "", Name: name}
	}
	var deployments, sets []graphhistory.Upsert
	for i := range 20 {
		name := strconv.Itoa(i)
		deployments = append(deployments, graphhistory.Upsert{
			Scope: "", Name: "deploy-" + name, Incarnation: "", Labels: map[string]string{"app": "web"}, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
		})
		sets = append(sets, graphhistory.Upsert{
			Scope: "", Name: "set-" + name, Incarnation: "", Labels: map[string]string{"app": "web"}, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "",
			Edges:       []graphhistory.Edge{{Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "", Target: ref("deployments", "deploy-"+name), Origin: "test"}},
			EdgeOrigins: []string{"test"},
		})
	}
	for kind, upserts := range map[string][]graphhistory.Upsert{"deployments": deployments, "replicasets": sets} {
		population := graphhistory.Population{Environment: environment, Type: kind, Scope: ""}
		require.NoError(t, reference.BeginSnapshot(population))
		require.NoError(t, reference.SnapshotPart(population, upserts))
		require.NoError(t, reference.EndSnapshot(population, true))
	}
	allow := []graphhistory.Population{{Environment: environment, Type: "deployments", Scope: ""}, {Environment: environment, Type: "replicasets", Scope: ""}}
	const text = "MATCH (s:replicasets)-[r]->(d) RETURN s.name, r, d.name ORDER BY s.name"
	info, err := reference.Info(ctx)
	require.NoError(t, err)
	windows, scope, transport := authenticatedWindow(t)
	hub, _ := New(Config{
		Reader: fixedInfo{Reader: reference, info: info},
		Policy: access.New(&fixture{env: environment, allow: allow}, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: scope.Principal()})),
		Admit:  func(context.Context, string, access.Location) error { return nil }, WholePopulation: everyMember, Gate: openGate{}, Depth: func() int { return 2 }, Report: &brokenRules{},
	})
	call, err := invocation.NewBoundary(nil).Admit(scope.Context(transport), OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	request := StatementRequest{Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}, Text: text, Params: nil}
	query := graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow}
	plan := query
	plan.Explain = true
	answered, err := hub.Statement(call, scope.Principal(), request)
	require.NoError(t, err)
	require.NotEmpty(t, answered.Envelope)
	require.Contains(t, string(answered.Envelope), `"connection":"c1"`)

	// The hub asks for the plan of a statement before it runs it, so the read of the history that it is held to is both.
	seam := testing.AllocsPerRun(10, func() {
		for _, asked := range []graphhistory.StatementQuery{plan, query} {
			if _, readErr := reference.Statement(ctx, asked); readErr != nil {
				t.Fatal(readErr)
			}
		}
	})
	read := testing.AllocsPerRun(10, func() {
		if _, readErr := hub.Statement(call, scope.Principal(), request); readErr != nil {
			t.Fatal(readErr)
		}
	})

	assert.Less(t, read, 2.5*seam, "a read through the hub makes %.0f allocations, and the reads of the history on their own, of the plan and of the run, make %.0f", read, seam)
}
