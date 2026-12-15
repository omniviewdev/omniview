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
	return s.result, nil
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
	// history is the scripted history, which a test may tell more environments of.
	history *scriptedAnswer
	// reached are the environments that connections of the call, other than the one it reads through, observe the pods of: the connection c2 observes the first, c3 the second.
	reached []graphhistory.Environment
}

// answerSources is what the host has open for an answer rig: the connection c1 observes the pods and the nodes of the environment answerOwn, and the connections that the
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
		return access.Observation{Provider: "kubernetes", Types: observed(answerOwn, "nodes", "pods"), Unobserved: nil}, nil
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
	rig := &answerRig{broken: &brokenRules{}, history: &scriptedAnswer{Reader: nil, result: result, environments: environments, capped: nil}}
	rig.hub = New(Config{
		Reader: rig.history, Policy: access.New(answerSources{rig: rig}), Admit: func(context.Context, string, access.Location) error { return nil },
		Gate: openGate{}, Depth: func() int { return 2 }, Report: rig.broken,
	})
	scope := invocation.NewScope(invocation.KindWindow)
	rig.principal = scope.Principal()
	var err error
	rig.ctx, err = invocation.NewBoundary(nil).Admit(scope.Context(context.Background()), OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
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
		EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Cost: graphhistory.StatementCost{Rows: cost}, Settled: "1",
		Envelope: json.RawMessage(`{"version":1,"columns":[{"name":"n.env","type":"any"}],"rows":` + rows + `,"graph":{"nodes":[],"edges":[]},"meta":{"unobserved":[]}}`),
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

func TestARowThatHoldsTheEnvironmentOfTheCallIsAnsweredWithItsConnection(t *testing.T) {
	handle := string(answerOwn)
	for name, test := range map[string]struct {
		cell, want string
		// kept says that the text of the cell is none of the handle, though it holds it or is like it, so that it is shown as it is.
		kept bool
	}{
		"a text":                      {`{"string":"` + handle + `"}`, `{"string":"c1"}`, false},
		"a bare string":               {`"` + handle + `"`, `"c1"`, false},
		"a text written with escapes": {`{"string":"env\u002dref\u002d1"}`, `{"string":"c1"}`, false},
		"a list of cells":             {`{"list":[{"string":"` + handle + `"},{"string":"web"}]}`, `{"list":[{"string":"c1"},{"string":"web"}]}`, false},
		"a map of cells":              {`{"map":{"k":{"string":"` + handle + `"}}}`, `{"map":{"k":{"string":"c1"}}}`, false},
		"the key of a map":            {`{"map":{"` + handle + `":{"int":1}}}`, `{"map":{"c1":{"int":1}}}`, false},
		"a document":                  {`{"json":{"a":[["` + handle + `"],{"b":"` + handle + `"}]}}`, `{"json":{"a":[["c1"],{"b":"c1"}]}}`, false},
		"a text that begins like it":  {`{"string":"` + handle + `0"}`, `{"string":"` + handle + `0"}`, true},
		"a text that holds it":        {`{"string":"a ` + handle + ` b"}`, `{"string":"a ` + handle + ` b"}`, true},
		"a text of its length":        {`{"string":"env-ref-9"}`, `{"string":"env-ref-9"}`, true},
		"a number":                    {`{"int":1}`, `{"int":1}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newAnswerRig(t, scriptedStatementOf(`[[`+test.cell+`],[`+test.cell+`]]`, 2), answerOwn)

			result, err := rig.statement(0)

			require.NoError(t, err)
			want := `[[` + test.want + `],[` + test.want + `]]`
			var expected []any
			require.NoError(t, json.Unmarshal([]byte(want), &expected))
			assert.Equal(t, expected, rowsOf(t, result))
			if !test.kept {
				assert.NotContains(t, string(result.Envelope), handle, "a window is shown no handle")
			}
		})
	}
}

// A cell that holds the handle of an environment that a connection of the call observes says that connection, as the handle of the environment of the connection the call is
// about does: every environment the caller reads is named in its terms, whichever connection the call reaches it through.
func TestARowThatHoldsAnEnvironmentOfAnotherConnectionOfTheCallSaysThatConnection(t *testing.T) {
	rig := newAnswerRig(t, scriptedStatementOf(`[[{"string":"`+string(answerOwn)+`"}],[{"string":"`+string(answerOther)+`"}]]`, 2), answerOwn, answerOther)
	rig.reached = []graphhistory.Environment{answerOther}

	result, err := rig.statement(0)

	require.NoError(t, err)
	assert.Equal(t, []any{[]any{map[string]any{"string": "c1"}}, []any{map[string]any{"string": "c2"}}}, rowsOf(t, result))
	assert.NotContains(t, string(result.Envelope), string(answerOther), "a window is shown no handle")
}

// A cell that holds the handle of another environment that the hub knows is answered with the empty text, and the call is answered: a refusal would tell a window that wrote a
// handle into its statement, as a literal, that the handle was one. The hub knows an environment from the horizons the history tells of, and from the usage it tells of an
// environment that holds nothing yet.
func TestARowThatHoldsAnotherEnvironmentTheHubKnowsIsAnsweredWithTheEmptyText(t *testing.T) {
	handle := string(answerOther)
	knowings := map[string]func(rig *answerRig){
		"a horizon":              func(rig *answerRig) { rig.history.environments = []graphhistory.Environment{answerOwn, answerOther} },
		"a usage and no horizon": func(rig *answerRig) { rig.history.capped = []graphhistory.Environment{answerOther} },
		"a usage while the call's own is cleared": func(rig *answerRig) {
			rig.history.environments, rig.history.capped = nil, []graphhistory.Environment{answerOther}
		},
	}
	for name, test := range map[string]struct{ cell, want string }{
		"a text":        {`{"string":"` + handle + `"}`, `{"string":""}`},
		"a bare string": {`"` + handle + `"`, `""`},
		"an escape":     {`{"string":"env\u002dref\u002d2"}`, `{"string":""}`},
		"in a list":     {`{"list":[{"string":"` + handle + `"},{"string":"web"}]}`, `{"list":[{"string":""},{"string":"web"}]}`},
		"a key":         {`{"map":{"` + handle + `":{"int":1}}}`, `{"map":{"":{"int":1}}}`},
		"a document":    {`{"json":{"a":"` + handle + `"}}`, `{"json":{"a":""}}`},
	} {
		for knowing, know := range knowings {
			t.Run(name+", known by "+knowing, func(t *testing.T) {
				rig := newAnswerRig(t, scriptedStatementOf(`[[`+test.cell+`]]`, 1), answerOwn)
				know(rig)

				result, err := rig.statement(0)

				require.NoError(t, err, "a handle in a row is answered, and never refused")
				var expected []any
				require.NoError(t, json.Unmarshal([]byte(`[[`+test.want+`]]`), &expected))
				assert.Equal(t, expected, rowsOf(t, result))
				assert.NotContains(t, string(result.Envelope), handle, "a window is shown no handle")
				assert.Empty(t, rig.broken.rules, "a handle in a row is no rule that the history broke")
			})
		}
	}
	t.Run("both handles in one cell", func(t *testing.T) {
		rig := newAnswerRig(t, scriptedStatementOf(`[[{"list":[{"string":"`+string(answerOwn)+`"},{"string":"`+handle+`"}]}]]`, 1))
		rig.history.environments = []graphhistory.Environment{answerOther}

		result, err := rig.statement(0)

		require.NoError(t, err)
		assert.JSONEq(t, `[[{"list":[{"string":"c1"},{"string":""}]}]]`, mustMarshal(t, rowsOf(t, result)))
	})
	t.Run("an environment that none of these says is none that the hub can know", func(t *testing.T) {
		rig := newAnswerRig(t, scriptedStatementOf(`[[{"string":"`+handle+`"}]]`, 1), answerOwn)

		result, err := rig.statement(0)

		require.NoError(t, err)
		assert.Equal(t, []any{[]any{map[string]any{"string": handle}}}, rowsOf(t, result))
	})
}

func mustMarshal(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

// The environment of the call is known to the hub from its reach, whatever the history tells of it: an environment that a clearing has taken the horizon of is still the one a cell
// that holds its handle says the connection for.
func TestARowThatHoldsTheEnvironmentOfTheCallIsAnsweredWithItsConnectionWhateverTheHistoryTellsOfIt(t *testing.T) {
	rig := newAnswerRig(t, scriptedStatementOf(`[[{"string":"`+string(answerOwn)+`"}]]`, 1))

	result, err := rig.statement(0)

	require.NoError(t, err)
	assert.Equal(t, []any{[]any{map[string]any{"string": "c1"}}}, rowsOf(t, result))
}

// The names of the members of an envelope are exact. The host decodes the envelope with encoding/json, which matches a name to a field without regard to case, and a window reads a
// name as it is written: an object that spells the name of a member the host reads in another case, as "Graph", "GRAPH", an "edges" with a long s, "VALID_TO" or a second "KIND" in
// a via, is read as two things, and is no answer. Each of the documents is an answer when the member is spelt as the seam spells it.
func TestAnEnvelopeThatSpellsAMemberTheHostReadsInAnotherCaseIsNoAnswer(t *testing.T) {
	const (
		ref     = `{"env":"env-ref-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
		instant = `"2026-11-17T02:14:00.000000Z"`
		via     = `{"kind":"k","value":"v","rule":"r","strength":"strong"`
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
	edgesNamed := whole(columns, rows, `"graph":{"nodes":[],"MEMBER":[{"src_ref":`+ref+`,"dst_ref":`+ref+`}]}`, meta)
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
		{`an instant of an edge spelt "Valid_From_Gap"`, whole(columns, rows, `"graph":{"nodes":[],"edges":[{"src_ref":`+ref+`,"dst_ref":`+ref+`,"valid_from":`+instant+`,"MEMBER":`+instant+`}]}`, meta), "Valid_From_Gap", "valid_from_gap", true},
		{`the end of an edge spelt "SRC_REF"`, whole(columns, rows, `"graph":{"nodes":[],"edges":[{"MEMBER":`+ref+`,"dst_ref":`+ref+`}]}`, meta), "SRC_REF", "src_ref", true},
		{`a member of a reference spelt with the sign of the kelvin`, whole(columns, rows, `"graph":{"nodes":[{"ref":{"env":"env-ref-1","MEMBER":"pods","scope":"","name":"a"}}],"edges":[]}`, meta), "\u212aind", "kind", true},
		{`the populations that were not observed`, whole(columns, rows, graph, `"meta":{"MEMBER":[]}`), "Unobserved", "unobserved", true},
		{`the rows`, whole(columns, `"MEMBER":[]`, graph, meta), "ROWS", "rows", true},
		{`the version`, whole(columns, rows, graph, meta, `"MEMBER":1`), "Version", "level", true},
		{`a second "KIND" in a via`, whole(columns, rows, `"graph":{"nodes":[],"edges":[{"sense":"forward","via":`+via+`,"MEMBER":"x"},"src_ref":`+ref+`,"dst_ref":`+ref+`}]}`, meta), "KIND", "extra", false},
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
				c, _ := translationCall()
				_, err = c.envelopeOf(test.document(test.fine))
				require.NoError(t, err, "the translation writes the envelope that spells the member as the seam does")

				_, err = c.envelopeOf(test.document(test.member))

				require.Error(t, err, "the translation refuses a member it reads in another case, whatever checked the envelope before it")
				assert.Equal(t, "INTERNAL", codeOf(err))
			}
		})
	}
}

func TestTheRowsOfAnAnswerAreHeldToTheBoundOfTheRequestAtTheSmallestInputThatCrossesIt(t *testing.T) {
	rows := func(n int) string { return "[" + strings.Repeat("[1],", n-1) + "[1]]" }
	t.Run("one row is the most a request of one row allows", func(t *testing.T) {
		_, err := newAnswerRig(t, scriptedStatementOf(rows(1), 1), answerOwn).statement(1)
		require.NoError(t, err)
	})
	t.Run("two rows are one more, whatever the plan said of them", func(t *testing.T) {
		rig := newAnswerRig(t, scriptedStatementOf(rows(2), 1), answerOwn)

		_, err := rig.statement(1)

		require.Error(t, err)
		assert.Equal(t, "INTERNAL", codeOf(err))
		assert.Contains(t, err.Error(), "more than the request allows")
		assert.Len(t, rig.broken.rules, 1, "the host is told that the history broke the bound")
	})
	t.Run("a request that leaves the rows to the default has a thousand", func(t *testing.T) {
		_, err := newAnswerRig(t, scriptedStatementOf(rows(DefaultStatementRows), DefaultStatementRows), answerOwn).statement(0)
		require.NoError(t, err)
		_, err = newAnswerRig(t, scriptedStatementOf(rows(DefaultStatementRows+1), DefaultStatementRows), answerOwn).statement(0)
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
		assert.Less(t, len(answer.Envelope), 200, "the white space of the history is not passed on")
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

// The reach is asked once for each type of each environment that an answer names, however many references it makes.
func TestTheReachIsAskedOnceForEachTypeOfEachEnvironmentOfAnAnswer(t *testing.T) {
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
	asked := &call{reach: reachOfTypes(answerOwn, "nodes", "pods")}
	_, translateErr := asked.envelopeOf(result.Envelope)

	require.NoError(t, err)
	require.NoError(t, translateErr)
	assert.Len(t, asked.connections, 2, "the pods and the nodes of the environment are 802 references and two types")
	assert.NotContains(t, string(answer.Envelope), string(answerOwn))
	assert.Equal(t, 802, strings.Count(string(answer.Envelope), `"connection":"c1"`), "every reference names the connection: 400 nodes, 400 ends of 200 edges and 2 populations")
}

// The pass over an envelope allocates for the call and not for each reference: what the translation of an envelope of ten references allocates, one of a thousand allocates too.
func TestTheTranslationOfAnEnvelopeAllocatesForTheCallAndNotForEachReference(t *testing.T) {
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
			c, _ := translationCall()
			if _, err := c.envelopeOf(raw); err != nil {
				t.Fatal(err)
			}
		})
	}
	few, many := allocations(10), allocations(1_000)

	assert.InDelta(t, few, many, 6, "ten references and a thousand cost the call the same")
	assert.Less(t, many, 40.0)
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
	params, err := json.Marshal(map[string]string{"env": string(environment)})
	require.NoError(t, err)
	const text = "MATCH (s:replicasets {env: $env})-[r]->(d) RETURN s.name, r, d.name ORDER BY s.name"
	info, err := reference.Info(ctx)
	require.NoError(t, err)
	hub := New(Config{
		Reader: fixedInfo{Reader: reference, info: info},
		Policy: access.New(&fixture{env: environment, allow: allow}),
		Admit:  func(context.Context, string, access.Location) error { return nil }, Gate: openGate{}, Depth: func() int { return 2 }, Report: &brokenRules{},
	})
	scope := invocation.NewScope(invocation.KindWindow)
	call, err := invocation.NewBoundary(nil).Admit(scope.Context(ctx), OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	request := StatementRequest{Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}, Text: text, Params: params}
	query := graphhistory.StatementQuery{Text: text, Params: params, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow}
	answered, err := hub.Statement(call, scope.Principal(), request)
	require.NoError(t, err)
	require.NotEmpty(t, answered.Envelope)
	require.Contains(t, string(answered.Envelope), `"connection":"c1"`)

	seam := testing.AllocsPerRun(10, func() {
		if _, readErr := reference.Statement(ctx, query); readErr != nil {
			t.Fatal(readErr)
		}
	})
	read := testing.AllocsPerRun(10, func() {
		if _, readErr := hub.Statement(call, scope.Principal(), request); readErr != nil {
			t.Fatal(readErr)
		}
	})

	assert.Less(t, read, 2.5*seam, "a read through the hub makes %.0f allocations, and the read of the history on its own makes %.0f", read, seam)
}
