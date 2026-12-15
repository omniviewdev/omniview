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

// scriptedAnswer is a history that answers a statement with what it was given, and knows the environments it says it holds.
type scriptedAnswer struct {
	Reader
	result       graphhistory.StatementResult
	environments []graphhistory.Environment
}

func (s scriptedAnswer) Info(context.Context) (graphhistory.Info, error) {
	horizons := make([]graphhistory.Horizon, len(s.environments))
	for i, environment := range s.environments {
		horizons[i] = graphhistory.Horizon{Environment: environment, HistoryStart: "1"}
	}
	return graphhistory.Info{Available: true, Horizons: horizons}, nil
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
	located   int
}

// newAnswerRig makes a hub that reaches the pods of the environment answerOwn through the connection c1, over a history that holds the environments, and answers a statement with
// the result.
func newAnswerRig(t testing.TB, result graphhistory.StatementResult, environments ...graphhistory.Environment) *answerRig {
	t.Helper()
	rig := &answerRig{broken: &brokenRules{}}
	allow := []graphhistory.Population{{Environment: answerOwn, Type: "pods", Scope: ""}, {Environment: answerOwn, Type: "nodes", Scope: ""}}
	reach := func(context.Context, invocation.Principal, Target) (Reach, error) {
		return Reach{
			Environment: answerOwn, Allow: allow,
			Locate: func(ref graphhistory.Ref) (Location, bool) {
				rig.located++
				if ref.Environment != answerOwn {
					return Location{}, false
				}
				return Location{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: resourcev2.ResourceReference{}}, true
			},
		}, nil
	}
	rig.hub = New(Config{
		Reader: scriptedAnswer{Reader: nil, result: result, environments: environments}, Reach: reach, Admit: func(context.Context, string, Location) error { return nil },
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
	return r.hub.Statement(r.ctx, r.principal, StatementRequest{
		Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}, Text: "MATCH (n) RETURN n", MaxRows: maxRows,
	})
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

func TestARowThatHoldsAnotherEnvironmentOfTheHistoryIsNoAnswer(t *testing.T) {
	for name, cell := range map[string]string{
		"a text":        `{"string":"` + string(answerOther) + `"}`,
		"a bare string": `"` + string(answerOther) + `"`,
		"an escape":     `{"string":"env\u002dref\u002d2"}`,
		"in a list":     `{"list":[{"string":"` + string(answerOther) + `"}]}`,
		"a key":         `{"map":{"` + string(answerOther) + `":{"int":1}}}`,
		"a document":    `{"json":{"a":"` + string(answerOther) + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newAnswerRig(t, scriptedStatementOf(`[[`+cell+`]]`, 1), answerOwn, answerOther)

			result, err := rig.statement(0)

			require.Error(t, err)
			assert.Equal(t, "INTERNAL", codeOf(err))
			assert.Empty(t, result.Envelope)
			assert.NotContains(t, err.Error(), string(answerOther))
		})
	}
	t.Run("an environment the history does not say it holds is none that the hub can know", func(t *testing.T) {
		rig := newAnswerRig(t, scriptedStatementOf(`[[{"string":"`+string(answerOther)+`"}]]`, 1), answerOwn)

		_, err := rig.statement(0)

		require.NoError(t, err)
	})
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

	require.NoError(t, err)
	assert.Equal(t, 2, rig.located, "the pods and the nodes of the environment are 802 references and two types")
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
		Reach: func(context.Context, invocation.Principal, Target) (Reach, error) {
			return Reach{Environment: environment, Allow: allow, Locate: func(graphhistory.Ref) (Location, bool) {
				return Location{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: resourcev2.ResourceReference{}}, true
			}}, nil
		},
		Admit: func(context.Context, string, Location) error { return nil }, Gate: openGate{}, Depth: func() int { return 2 }, Report: &brokenRules{},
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
