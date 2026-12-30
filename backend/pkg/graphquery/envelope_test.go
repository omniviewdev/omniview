package graphquery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The envelope of a statement, as the hub reads it from the history and writes it for a window (version 3), and as ReadEnvelope reads it again. The pass over the bytes is held to an oracle
// that reads the same document another way (by encoding/json, member by member, and names every resource through the same call) over words that exercise each member, in each spelling,
// order and layout, and over what the reference of the kit answers; and the document it writes is held to the reader.

// translationEnvironment is the handle of the environment that the envelopes of these tests name: the connection c1 of the plugin kubernetes reaches it.
const translationEnvironment = "env-ref-1"

// admissions are the resources that the host was asked to admit, in order, as the type and the name of each.
type admissions struct{ names []string }

// Reach is an immutable snapshot. Each translation still gets a fresh call
// and admission log, including the independent translation by the oracle.
//
//nolint:gochecknoglobals // read-only test fixture shared by the mutation corpus
var translationReach = sync.OnceValue(func() access.Reach {
	return reachOfTypes(translationEnvironment, "nodes", "pods", "replicasets", "deployments", "k", "po")
})

// translationCall is a call that reads the envelopes of the environment, through the connection c1, over a host that admits every resource and says which it was asked about.
func translationCall(tb testing.TB) (*call, *admissions) {
	tb.Helper()
	asked := &admissions{names: nil}
	hub := &Hub{admit: func(_ context.Context, _ string, location access.Location) error {
		asked.names = append(asked.names, location.Reference.Address.Type+"/"+location.Reference.Address.ID)
		return nil
	}}
	return &call{hub: hub, reach: translationReach()}, asked
}

// translated is what the pass makes of an envelope: the document, and the error.
func translated(tb testing.TB, raw []byte) ([]byte, error) {
	tb.Helper()
	c, _ := translationCall(tb)
	return c.envelopeOf(context.Background(), raw)
}

const (
	seamPod     = `{"env":"env-ref-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
	seamNode    = `{"env":"env-ref-1","kind":"nodes","scope":"","name":"node-1"}`
	seamSet     = `{"env":"env-ref-1","kind":"replicasets","scope":"namespace=shop","name":"web"}`
	seamInstant = `"2026-11-17T02:14:00.000001Z"`
	seamBefore  = `"2026-11-17T02:13:00.000000Z"`
)

// microsOf is the instant that an instant of these tests is, in the hub's form.
func microsOf(tb testing.TB, text string) string {
	tb.Helper()
	at, err := time.Parse("2006-01-02T15:04:05.000000Z", strings.Trim(text, `"`))
	require.NoError(tb, err)
	return strconv.FormatInt(at.UnixMicro(), 10)
}

// seamEnvelope is the envelope of a history, made of the members it is given.
func seamEnvelope(members ...string) []byte {
	return []byte(`{"version":1,` + strings.Join(members, ",") + `}`)
}

// A statement's envelope holds what the hub reads of the history's, in the hub's terms: resources the host named and admitted, relationships in the sense they read, the nodes that a
// relationship refers to and the history did not list, the instants of the hub, the populations by their connection, and nothing of what the hub does not read.
func TestTheEnvelopeOfAStatementIsWrittenInTheTermsOfTheHub(t *testing.T) {
	raw := seamEnvelope(
		`"columns":[{"name":"p","type":"node"},{"name":"r","type":"edge"},{"name":"t","type":"timestamp"}]`,
		`"rows":[[{"node":0},{"edge":1},{"time":"2026-11-17T02:14:00.000000Z"}]]`,
		`"graph":{"nodes":[{"id":"n0","ref":`+seamPod+`,"labels":{"b":"2","a":"1"},"withheld_labels":["w"],"valid_from":`+seamInstant+`,"valid_from_gap":`+seamBefore+`,"attrs":{"ready":true},"keys":["secret"]}],`+
			`"edges":[{"id":"e0","src":"n0","dst":"n1","src_ref":`+seamPod+`,"dst_ref":`+seamNode+`,"type":"runs_on","label":"","sense":"forward","inverse":false,"valid_from":`+seamInstant+`},`+
			`{"id":"e1","src_ref":`+seamPod+`,"dst_ref":`+seamSet+`,"type":"owns","label":"owned by","sense":"inverse","inverse":true,"valid_from":`+seamInstant+`,"valid_to":"2026-11-17T02:15:00.000000Z"}]}`,
		`"meta":{"as_of":"2026-11-17T02:15:00.000000Z","live":true,"complete":true,"truncated":["fan_out","rows"],"cuts":[{"op":"o1","causes":["rows"],"effect":"incomplete","note":"words of the history"}],`+
			`"limit_reached":false,"partial":false,"unobserved":[{"env":"env-ref-1","kind":"nodes","scope":""}],"unobserved_total":3,"budgets":{"max_rows":500,"rounds":2},"bounded_instants":true,"notices":[],"ops":[{"id":"o1"}]}`,
	)
	c, asked := translationCall(t)

	out, err := c.envelopeOf(context.Background(), raw)

	require.NoError(t, err)
	got, err := ReadEnvelope(out)
	require.NoError(t, err, "the hub writes what the reader reads: %s", out)
	assert.Equal(t, []string{"pods/web-1", "nodes/node-1", "replicasets/web"}, asked.names, "each resource is admitted once: the one the history listed, and the two that the relationships refer to")
	require.Len(t, got.Graph.Nodes, 3)
	pod, node, set := got.Graph.Nodes[0], got.Graph.Nodes[1], got.Graph.Nodes[2]
	assert.Equal(t, "pods", pod.Resource.Reference.Address.Type)
	assert.Equal(t, "web-1", pod.Resource.Reference.Address.ID)
	assert.Equal(t, "c1", pod.Resource.Route.Connection)
	assert.Equal(t, "kubernetes", pod.Resource.PluginID)
	assert.NotEmpty(t, pod.Resource.AddressKey)
	assert.Equal(t, []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "shop"}}, pod.Resource.Reference.Address.Scope)
	assert.Equal(t, Instant(microsOf(t, seamInstant)), pod.From)
	assert.Equal(t, Instant(microsOf(t, seamBefore)), pod.FromGap)
	assert.Equal(t, map[string]string{"a": "1", "b": "2"}, pod.Labels)
	assert.Equal(t, []string{"w"}, pod.WithheldLabels)
	assert.JSONEq(t, `{"ready":true}`, string(pod.Attributes))
	assert.False(t, pod.Unresolved)
	assert.True(t, node.Unresolved, "a resource that only a relationship names is not recorded at the instant")
	assert.True(t, set.Unresolved)
	assert.Empty(t, node.Labels)
	assert.NotNil(t, node.WithheldLabels)
	require.Len(t, got.Graph.Edges, 2)
	runs, owns := got.Graph.Edges[0], got.Graph.Edges[1]
	assert.Equal(t, EnvelopeEdge{Edge: Edge{Source: 0, Target: 1, Type: "runs_on", Label: "", Sense: SenseForward, Origin: OriginStored, Via: nil, Conflict: false, From: Instant(microsOf(t, seamInstant)), To: ""}, FromGap: "", ToGap: ""}, runs)
	assert.Equal(t, EnvelopeEdge{Edge: Edge{
		Source: 2, Target: 0, Type: "owns", Label: "owned by", Sense: SenseInverse, Origin: OriginStored, Via: nil, Conflict: false,
		From: Instant(microsOf(t, seamInstant)), To: Instant(microsOf(t, `"2026-11-17T02:15:00.000000Z"`)),
	}, FromGap: "", ToGap: ""}, owns, "a relationship of the inverse sense reads from the owner to the owned, whichever end holds it")
	assert.Equal(t, EnvelopeMeta{
		AsOf: Instant(microsOf(t, `"2026-11-17T02:15:00.000000Z"`)), Live: true, Complete: false, Truncated: []Cause{CauseFanOut, CauseRows},
		Cuts:         []EnvelopeCut{{Op: "o1", Causes: []Cause{CauseRows}, Effect: CutIncomplete}},
		LimitReached: false, Partial: false, Unobserved: []Population{{Connection: "c1", Type: "nodes", Scope: ""}}, UnobservedTotal: 3, MaxRows: 500, BoundedInstants: true,
	}, got.Meta, "complete is never more than the rest of the meta says")
	assert.Equal(t, []Cell{{Tag: CellNode, Value: json.RawMessage(`0`)}, {Tag: CellEdge, Value: json.RawMessage(`1`)}, {Tag: CellTime, Value: json.RawMessage(`"2026-11-17T02:14:00.000000Z"`)}}, got.Rows[0])
	for _, unread := range []string{"env", "secret", "words of the history", "notices", "ops", `"id":"n0"`, "keys", "src_ref"} {
		assert.NotContains(t, string(out), unread, "what the hub does not read is not told")
	}
}

// The graph is read nodes first whichever order the history writes its members in, so that a node that a relationship refers to and the history lists is the node it lists.
func TestAnEnvelopeIsWrittenAlikeWhateverOrderAndLayoutItWasReadIn(t *testing.T) {
	members := []string{
		`"columns":[{"name":"p","type":"node"}]`,
		`"rows":[[{"node":0}],[null]]`,
		`"graph":{"nodes":[{"ref":` + seamPod + `,"valid_from":` + seamInstant + `}],"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"runs_on","sense":"forward"}]}`,
		`"meta":{"as_of":` + seamInstant + `,"unobserved":[]}`,
	}
	want, err := translated(t, seamEnvelope(members...))
	require.NoError(t, err)

	reordered := seamEnvelope(members[3], members[2], members[1], members[0])
	got, err := translated(t, reordered)
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "the members of the envelope in another order")

	edgesFirst := seamEnvelope(members[0], members[1], `"graph":{"edges":[{"src_ref":`+seamPod+`,"dst_ref":`+seamNode+`,"type":"runs_on","sense":"forward"}],"nodes":[{"ref":`+seamPod+`,"valid_from":`+seamInstant+`}]}`, members[3])
	got, err = translated(t, edgesFirst)
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "the edges of the graph before its nodes")

	var indented bytes.Buffer
	require.NoError(t, json.Indent(&indented, seamEnvelope(members...), "  ", "\t"))
	got, err = translated(t, indented.Bytes())
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "the envelope laid out with white space")
}

// A statement that the history answers with nothing of a part says nothing of it: the parts that are absent or null are empty ones, in the one form.
func TestAnEnvelopeThatLacksAPartIsWrittenWithItEmpty(t *testing.T) {
	for _, raw := range []string{`{"version":1}`, `{"version":1,"columns":null,"rows":null,"graph":null,"meta":null}`, `{"version":1,"graph":{"nodes":null,"edges":null},"meta":{"unobserved":null,"truncated":null,"cuts":null}}`} {
		out, err := translated(t, []byte(raw))
		require.NoError(t, err, raw)
		envelope, err := ReadEnvelope(out)
		require.NoError(t, err, raw)
		assert.Empty(t, envelope.Columns)
		assert.Empty(t, envelope.Rows)
		assert.Empty(t, envelope.Graph.Nodes)
		assert.Empty(t, envelope.Graph.Edges)
		assert.Zero(t, envelope.Meta.UnobservedTotal)
		assert.False(t, envelope.Meta.Complete, "an answer that says nothing of how complete it is is not complete")
		assert.Contains(t, string(out), `"rows":[]`)
	}
}

// A rejection proves something only if the same document without the fault reaches the reader.
func requireBrokenEnvelope(t *testing.T, control, broken []byte) {
	t.Helper()
	out, err := translated(t, control)
	require.NoError(t, err, "valid control: %s", control)
	_, err = ReadEnvelope(out)
	require.NoError(t, err)
	out, err = translated(t, broken)
	require.Error(t, err, "accepted %s", broken)
	assert.Nil(t, out)
	assert.Equal(t, "INTERNAL", codeOf(err))
	assert.NotContains(t, err.Error(), "env-ref")
}

// What the pass refuses is the history's fault: each of these is no envelope the seam describes, and each is told in the host's one sentence.
func TestAnEnvelopeThatIsNoAnswerOfTheSeamIsRefused(t *testing.T) {
	node := `{"ref":` + seamPod + `}`
	nodes := func(items string) string { return `"graph":{"nodes":[` + items + `]}` }
	with := func(fields string) string { return nodes(`{"ref":` + seamPod + `,` + fields + `}`) }
	ends := `"src_ref":` + seamPod + `,"dst_ref":` + seamNode
	edge := func(fields string) string { return `"graph":{"edges":[{` + fields + `}]}` }
	relationship := ends + `,"type":"owns"`
	meta := func(fields string) string { return `"meta":{` + fields + `}` }
	column := `"columns":[{"name":"a","type":"any"}]`
	cut := meta(`"cuts":[{"op":"o1","causes":[],"effect":"bound"}]`)
	population := meta(`"unobserved":[` + seamPod + `]`)
	for name, test := range map[string]struct{ control, broken string }{
		"a node listed twice":                         {nodes(node), nodes(node + `,` + node)},
		"a node that names no resource":               {with(`"labels":{}`), nodes(`{"labels":{}}`)},
		"a node that is null":                         {nodes(node), nodes(`null`)},
		"a node whose environment is empty":           {nodes(node), nodes(strings.Replace(node, "env-ref-1", "", 1))},
		"a node whose name is empty":                  {nodes(node), nodes(strings.Replace(node, "web-1", "", 1))},
		"a label whose value is no text":              {with(`"labels":{"a":"1"}`), with(`"labels":{"a":1}`)},
		"a label that is named twice":                 {with(`"labels":{"a":"1","b":"2"}`), with(`"labels":{"a":"1","\u0061":"2"}`)},
		"attributes that are no object":               {with(`"attrs":{}`), with(`"attrs":[]`)},
		"a gap that starts after its instant":         {with(`"valid_from":` + seamBefore + `,"valid_from_gap":` + seamBefore), with(`"valid_from":` + seamBefore + `,"valid_from_gap":` + seamInstant)},
		"a gap of an instant that is not given":       {with(`"valid_from":` + seamInstant + `,"valid_from_gap":` + seamBefore), with(`"valid_from_gap":` + seamBefore)},
		"an instant that is not in the form":          {with(`"valid_from":` + seamInstant), with(`"valid_from":"2026-11-17T02:14:00Z"`)},
		"an instant before the epoch":                 {with(`"valid_from":` + seamInstant), with(`"valid_from":"1969-12-31T23:59:59.000000Z"`)},
		"an instant that does not exist":              {with(`"valid_from":` + seamInstant), with(`"valid_from":"2026-02-30T02:14:00.000000Z"`)},
		"a relationship without a type":               {edge(relationship), edge(ends)},
		"a relationship without an end":               {edge(relationship), edge(`"src_ref":` + seamPod + `,"type":"owns"`)},
		"a sense that is none of the three":           {edge(relationship + `,"sense":"forward"`), edge(relationship + `,"sense":"sideways"`)},
		"a sense that its inverse contradicts":        {edge(relationship + `,"sense":"inverse","inverse":true`), edge(relationship + `,"sense":"inverse","inverse":false`)},
		"a relationship that keys made":               {edge(relationship), edge(relationship + `,"via":{"kind":"k","value":"v","rule":"r","strength":"strong"}`)},
		"a member named twice":                        {edge(relationship), edge(relationship + `,"type":"b"`)},
		"a cut whose effect is none of the two":       {cut, strings.Replace(cut, "bound", "gone", 1)},
		"a cut that names no operation":               {cut, strings.Replace(cut, `"op":"o1",`, "", 1)},
		"a cause that is no token":                    {meta(`"truncated":["scan"]`), meta(`"truncated":["a cause with words"]`)},
		"a count that is no whole number":             {meta(`"unobserved_total":1`), meta(`"unobserved_total":1.5`)},
		"a count below zero":                          {meta(`"unobserved_total":1`), meta(`"unobserved_total":-1`)},
		"a population without an environment":         {population, strings.Replace(population, `"env":"env-ref-1",`, "", 1)},
		"a flag that is no boolean":                   {meta(`"live":true`), meta(`"live":"yes"`)},
		"a column that is no object":                  {column, `"columns":["a"]`},
		"a column whose name is no text":              {column, `"columns":[{"name":1,"type":"any"}]`},
		"rows that are no list":                       {`"rows":[]`, `"rows":{}`},
		"a graph that is no object":                   {`"graph":{}`, `"graph":[]`},
		"the graph twice":                             {`"graph":{}`, `"graph":{},"graph":{}`},
		"an environment the reach does not hold":      {nodes(node), nodes(strings.Replace(node, "env-ref-1", "env-ref-9", 1))},
		"a type the reach does not hold":              {nodes(node), nodes(strings.Replace(node, "pods", "other", 1))},
		"a population of an environment not in reach": {population, strings.Replace(population, "env-ref-1", "env-ref-9", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			requireBrokenEnvelope(t, seamEnvelope(test.control), seamEnvelope(test.broken))
		})
	}
	for _, broken := range []string{`[]`, ``, `{"version":1}{}`, `{}`} {
		requireBrokenEnvelope(t, []byte(`{"version":1}`), []byte(broken))
	}
}

// A member of the seam that the host reads and the history spells in another case is read two ways, which the pass refuses (see graphhistory.EnvelopeObject.MisspellsMember); a member that
// the hub alone reads is exact by being read by one reader, and a spelling that is not its own is a member that is not read.
func TestAnEnvelopeThatSpellsAMemberTheSeamReadsInAnotherCaseIsRefused(t *testing.T) {
	// Keep the required member present. Without the spelling check, each extra member would be ignored.
	for name, test := range map[string]struct{ doc, spelling string }{
		"the graph":                    {`"extra":{}`, "Graph"},
		"the edges of a graph":         {`"graph":{"extra":[]}`, "EDGES"},
		"the edges, with a long s":     {`"graph":{"extra":[]}`, "edge\u017f"},
		"the end of an edge":           {`"graph":{"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"owns","extra":` + seamPod + `}]}`, "SRC_REF"},
		"an instant of a node":         {`"graph":{"nodes":[{"ref":` + seamPod + `,"extra":` + seamInstant + `}]}`, "VALID_TO"},
		"a member of a reference":      {`"graph":{"nodes":[{"ref":{"extra":"k",` + seamPod[1:] + `}]}`, "KIND"},
		"the kelvin sign in a member":  {`"graph":{"nodes":[{"ref":{"extra":"k",` + seamPod[1:] + `}]}`, "\u212aind"},
		"the populations not observed": {`"meta":{"extra":[]}`, "Unobserved"},
		"the rows":                     {`"extra":[]`, "ROWS"},
		"a column":                     {`"columns":[{"name":"n","type":"any","extra":"n"}]`, "NAME"},
	} {
		t.Run(name, func(t *testing.T) {
			requireBrokenEnvelope(t, seamEnvelope(test.doc), seamEnvelope(strings.Replace(test.doc, "extra", test.spelling, 1)))
		})
	}
	for _, raw := range []string{`{"version":1,"meta":{"As_Of":` + seamInstant + `}}`, `{"version":1,"graph":{"nodes":[{"ref":` + seamPod + `,"ATTRS":{"a":1}}]}}`} {
		out, err := translated(t, []byte(raw))
		require.NoError(t, err, "a member that nothing else reads another way is not read: %s", raw)
		assert.NotContains(t, string(out), `"a":1`)
	}
}

// A column or cell with the form of an environment handle is the history's fault.
func TestACellThatIsTheHandleOfAnEnvironmentIsRefusedAndNoOtherIsChanged(t *testing.T) {
	const column = `"columns":[{"name":"a","type":"any"}]`
	for name, test := range map[string]struct{ doc, handle string }{
		"a column name": {`"columns":[{"name":"text","type":"any"}]`, "env-ref-1"},
		"an unissued":   {column + `,"rows":[[{"string":"text"}]]`, "env-ref-12"},
		"a text":        {column + `,"rows":[[{"string":"text"}]]`, "env-ref-1"},
		"a map key":     {column + `,"rows":[[{"map":{"text":null}}]]`, "env-ref-1"},
		"a document":    {column + `,"rows":[[{"json":{"a":["text"]}}]]`, "env-ref-1"},
		"an escaped":    {column + `,"rows":[[{"string":"text"}]]`, `env\u002dref\u002d1`},
		"a store ID":    {column + `,"rows":[[{"string":"text"}]]`, providerHandle},
	} {
		t.Run(name, func(t *testing.T) {
			requireBrokenEnvelope(t, seamEnvelope(test.doc), seamEnvelope(strings.Replace(test.doc, "text", test.handle, 1)))
		})
	}
	out, err := translated(t, seamEnvelope(`"columns":[{"name":"a","type":"any"},{"name":"b","type":"any"}]`, `"rows":[[{"string":"env-ref-12x"},{"string":"an env-ref-1 text"}]]`))
	require.NoError(t, err)
	assert.Contains(t, string(out), `"env-ref-12x"`)
}

const (
	providerHandle = "01951986-a66c-f9b7-982a-42540a93b542"
	nodeUUID       = "01951986-a66c-79b7-982a-42540a93b542"
)

func TestStatementUUIDResourceProjections(t *testing.T) {
	for _, id := range []string{"12345678-1234-4234-9234-123456789abc", nodeUUID} {
		t.Run(id, func(t *testing.T) { requireUUIDProjections(t, id) })
	}
}

func requireUUIDProjections(t *testing.T, id string) {
	ref := newReferenceOfEnvelopes(t)
	pop := graphhistory.Population{Environment: translationEnvironment, Type: "widgets", Scope: ""}
	listing(t, ref, pop, upsertOf("", id, "1", "i"))
	for _, projection := range []string{"p", "p.name"} {
		t.Run(projection, func(t *testing.T) {
			result, err := ref.Statement(t.Context(), graphhistory.StatementQuery{
				Text: "MATCH (p:widgets) RETURN " + projection, Allow: []graphhistory.Population{pop},
			})
			require.NoError(t, err)
			c, _ := translationCall(t)
			c.reach = reachOfTypes(translationEnvironment, "widgets")
			out, err := c.envelopeOf(t.Context(), result.Envelope)
			require.NoError(t, err)
			answer, err := ReadEnvelope(out)
			require.NoError(t, err)
			require.Len(t, answer.Rows, 1)
			require.Len(t, answer.Rows[0], 1)
			cell := answer.Rows[0][0]
			if projection == "p" {
				pos, ok := cell.Position()
				require.True(t, ok)
				assert.Equal(t, id, answer.Graph.Nodes[pos].Resource.Reference.Address.ID)
			} else {
				assert.Equal(t, CellString, cell.Tag)
				assert.JSONEq(t, `"`+id+`"`, string(cell.Value))
			}
		})
	}
}

func TestEnvelopeOpaqueMembersAndTypedNumbers(t *testing.T) {
	long := strings.Repeat("x", graphhistory.MaxNameBytes+1)
	future := `"` + long + `":{"n":[9007199254740992,1e999]}`
	const column = `"columns":[{"name":"a","type":"any"}]`
	const rows = `"rows":[[{"float":9007199254740992}],[{"float":9007199254740992.0}]]`
	out, err := translated(t, seamEnvelope(future, column, rows, `"meta":{`+future+`}`))
	require.NoError(t, err)
	assert.NotContains(t, string(out), long)
	got, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, got.Rows, 2)
	assert.Equal(t, "9007199254740992", string(got.Rows[0][0].Value))
	assert.Equal(t, "9007199254740992.0", string(got.Rows[1][0].Value))
	requireBrokenEnvelope(t, seamEnvelope(future), seamEnvelope(future, future))
	requireBrokenEnvelope(t, seamEnvelope(future), seamEnvelope(strings.Replace(future, "1e999", "1e+", 1)))
	for _, cell := range []string{`{"int":9007199254740992}`, `{"json":[9007199254740993]}`, `{"float":1e999}`, `{"json":[1e999]}`} {
		broken := `"rows":[[` + cell + `]]`
		requireBrokenEnvelope(t, seamEnvelope(column, rows), seamEnvelope(column, broken))
		_, err = ReadEnvelope(bytes.Replace(out, []byte(rows), []byte(broken), 1))
		require.ErrorIs(t, err, ErrEnvelope, cell)
	}
}

func TestEnvelopeNumericFactsRoundTrip(t *testing.T) {
	attributes, err := json.Marshal(map[string]resourcev2.FactValue{"bytes": resourcev2.NumberFact(1 << 53)})
	require.NoError(t, err)
	doc := func(attrs string) []byte {
		return seamEnvelope(`"columns":[{"name":"w","type":"node"},{"name":"w.attrs","type":"any"}]`,
			`"rows":[[{"node":0},{"json":`+attrs+`}]]`, `"graph":{"nodes":[{"ref":`+seamPod+`,"attrs":`+attrs+`}]}`)
	}
	out, err := translated(t, doc(string(attributes)))
	require.NoError(t, err)
	answer, err := ReadEnvelope(out)
	require.NoError(t, err)
	for _, raw := range []json.RawMessage{answer.Graph.Nodes[0].Attributes, answer.Rows[0][1].Value} {
		var decoded map[string]json.Number
		require.NoError(t, json.Unmarshal(raw, &decoded))
		assert.Equal(t, json.Number("9007199254740992"), decoded["bytes"])
	}
	for _, n := range []string{"-9007199254740992", "9007199254740994", "1.0", "0.1", "1.50e+3", "5e-324", "1.7976931348623157e+308", "100000000000000000000"} {
		valid, readErr := translated(t, doc(`{"bytes":`+n+`}`))
		require.NoError(t, readErr, n)
		_, readErr = ReadEnvelope(valid)
		require.NoError(t, readErr, n)
	}
	for _, n := range []string{"9007199254740993", "-9007199254740993.0", "90071992547409930e-1", "0.10000000000000001", "1e-999", "1e999"} {
		bad := []byte(`{"bytes":` + n + `}`)
		// Mutate only the row, then only the graph; neither may silently round the value.
		for source, original := range map[string][]byte{"seam": doc(string(attributes)), "hub": out} {
			require.Equal(t, 2, bytes.Count(original, attributes))
			for _, at := range []int{bytes.Index(original, attributes), bytes.LastIndex(original, attributes)} {
				broken := bytes.Join([][]byte{original[:at], bad, original[at+len(attributes):]}, nil)
				if source == "seam" {
					_, readErr := translated(t, broken)
					require.Error(t, readErr, n)
				} else {
					_, readErr := ReadEnvelope(broken)
					require.ErrorIs(t, readErr, ErrEnvelope, n)
				}
			}
		}
	}
}

func TestEnvelopePathHopsJoinTheirNeighbours(t *testing.T) {
	const column = `"columns":[{"name":"a","type":"any"}]`
	graph := `"graph":{"nodes":[{"ref":` + seamPod + `},{"ref":` + seamNode + `},{"ref":` + seamSet + `}],` +
		`"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"uses"},` +
		`{"src_ref":` + seamSet + `,"dst_ref":` + seamNode + `,"type":"owns"}]}`
	for _, path := range []string{`"nodes":[0,1,2],"edges":[0,1]`, `"edges":[0,1],"nodes":[0,1,2]`} {
		rows := `"rows":[[{"list":[{"path":{` + path + `}}]}]]`
		wrong := strings.Replace(rows, "[0,1,2]", "[0,1,0]", 1)
		requireBrokenEnvelope(t, seamEnvelope(column, rows, graph), seamEnvelope(column, wrong, graph))
		requireBrokenEnvelope(t, seamEnvelope(graph, rows, column), seamEnvelope(graph, wrong, column))
	}
}

func TestStatementCompletenessNeverExceedsItsEvidence(t *testing.T) {
	for _, test := range []struct {
		member   string
		complete bool
		total    int
	}{
		{`"unobserved":[]`, true, 0},
		{`"limit_reached":true`, true, 0},
		{`"partial":true`, false, 0},
		{`"truncated":["rows"]`, false, 0},
		{`"cuts":[{"op":"a","causes":[],"effect":"incomplete"}]`, false, 0},
		{`"cuts":[{"op":"a","causes":[],"effect":"bound"}]`, false, 0},
		{`"unobserved":[],"unobserved_total":1`, false, 1},
		{`"unobserved":[` + seamPod + `]`, false, 1},
	} {
		out, err := translated(t, seamEnvelope(`"meta":{"complete":true,`+test.member+`}`))
		require.NoError(t, err)
		assert.Contains(t, string(out), `"complete":`+strconv.FormatBool(test.complete), test.member)
		// A reader may receive a contradictory document even when the writer normalizes it.
		read, err := ReadEnvelope(bytes.Replace(out, []byte(`"complete":false`), []byte(`"complete":true`), 1))
		require.NoError(t, err)
		assert.Equal(t, test.complete, read.Meta.Complete, test.member)
		assert.Equal(t, test.total, read.Meta.UnobservedTotal, test.member)
	}
}

// The rows are copied as they came, without their white space and with the separators that a window reads as the end of a line written as escapes, and are counted against the request.
func TestTheRowsOfAnEnvelopeAreCopiedAsTheyCameAndCountedAgainstTheRequest(t *testing.T) {
	out, err := translated(t, seamEnvelope(`"columns":[{"name":"a","type":"any"},{"name":"b","type":"any"}]`, "\"rows\":[ [ {\"string\" : \"a\u2028b\\u00e9\"} , null ] , [ {\"int\":3},{\"list\":[]} ] ]"))
	require.NoError(t, err)
	assert.Contains(t, string(out), `"rows":[[{"string":"a\u2028b\u00e9"},null],[{"int":3},{"list":[]}]]`)

	c, _ := translationCall(t)
	c.maxRows = 1
	_, err = c.envelopeOf(context.Background(), seamEnvelope(`"columns":[{"name":"a","type":"any"}]`, `"rows":[[null],[null]]`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "more than the request allows")
}

func TestStatementGraphTextAndProjectionBounds(t *testing.T) {
	node := func(members string) string {
		return `"graph":{"nodes":[{"ref":` + seamPod + `,` + members + `}]}`
	}
	edge := func(label string) string {
		return `"graph":{"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"owns","label":"` + label + `"}]}`
	}
	name := func(id string) string {
		return `"graph":{"nodes":[{"ref":` + strings.ReplaceAll(seamPod, "web-1", id) + `}]}`
	}
	keys := make([]string, graphhistory.MaxLabels)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"k%d":"v"`, i)
	}
	labels := `"labels":{` + strings.Join(keys, ",") + `}`
	attrs := func(depth int) string {
		return node(`"attrs":{"x":` + strings.Repeat("[", depth-1) + strings.Repeat("]", depth-1) + `}`)
	}
	sized := func(n int) string {
		return node(`"attrs":{"x":"` + strings.Repeat("a", n-len(`{"x":""}`)) + `"}`)
	}
	for _, good := range []string{
		node(labels), name(strings.Repeat("n", graphhistory.MaxNameBytes)), edge(strings.Repeat("x", graphhistory.MaxEdgeLabelBytes)),
		attrs(graphhistory.MaxAttributesDepth), sized(graphhistory.MaxAttributesBytes),
	} {
		out, err := translated(t, seamEnvelope(good))
		require.NoError(t, err)
		_, err = ReadEnvelope(out)
		require.NoError(t, err)
	}
	long := strings.Repeat("x", graphhistory.MaxNameBytes+1)
	for reason, bad := range map[string]string{
		"combined labels":    node(`"withheld_labels":["extra"],` + labels),
		"recorded labels":    node(strings.Replace(labels, `}`, `,"extra":"v"}`, 1)),
		"duplicate withheld": node(`"withheld_labels":["x","\u0078"]`),
		"duplicate mixed":    node(`"labels":{"x":"v"},"withheld_labels":["x"]`),
		"empty label key":    node(`"labels":{"":"x"}`),
		"long label key":     node(`"labels":{"` + long + `":"x"}`),
		"long withheld":      node(`"withheld_labels":["` + long + `"]`),
		"label control":      node(`"labels":{"x":"\u007f"}`),
		"edge control":       edge(`\t`),
		"edge label":         edge(strings.Repeat("x", graphhistory.MaxEdgeLabelBytes+1)),
		"nul name":           name(`web\u0000x`),
		"long name":          name(long),
		"long escaped name":  name(strings.Repeat(`\u0078`, graphhistory.MaxNameBytes+1)),
		"attribute depth":    attrs(graphhistory.MaxAttributesDepth + 1),
		"attribute bytes":    sized(graphhistory.MaxAttributesBytes + 1),
	} {
		t.Run(reason, func(t *testing.T) {
			out, err := translated(t, seamEnvelope(bad))
			assert.Nil(t, out)
			require.Error(t, err)
			assert.Equal(t, messageOf(t, envelopeBroken()), messageOf(t, err))
		})
	}
}

func TestStatementVersionsPreservePositionsButAdmitOneResource(t *testing.T) {
	before := `{"id":"a","ref":` + seamPod + `,"valid_from":` + seamBefore + `,"valid_to":` + seamInstant + `,"labels":{"rev":"old"}}`
	after := `{"id":"a","ref":` + seamPod + `,"valid_from":` + seamInstant + `,"labels":{"rev":"new"}}`
	columns := `"columns":[{"name":"before","type":"node"},{"name":"after","type":"node"}]`
	rows := `"rows":[[{"node":0},{"node":1}]]`
	document := func(nodes string) []byte {
		return seamEnvelope(columns, rows, `"graph":{"nodes":[`+nodes+`]}`)
	}
	versions := before + "," + after
	c, asked := translationCall(t)
	out, err := c.envelopeOf(t.Context(), document(versions))
	require.NoError(t, err)
	assert.Equal(t, []string{"pods/web-1"}, asked.names)
	answer, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, answer.Graph.Nodes, 2)
	nodes := answer.Graph.Nodes
	assert.Equal(t, nodes[0].Resource, nodes[1].Resource)
	assert.Equal(t, microsOf(t, seamBefore), string(nodes[0].From))
	assert.Equal(t, microsOf(t, seamInstant), string(nodes[1].From))
	assert.Equal(t, nodes[0].To, nodes[1].From)
	for i, rev := range []string{"old", "new"} {
		at, ok := answer.Rows[0][i].Position()
		require.True(t, ok)
		assert.Equal(t, i, at)
		assert.Equal(t, rev, nodes[at].Labels["rev"])
	}
	requireTheOracleAgrees(t, document(versions))
	requireBrokenEnvelope(t, document(versions), document(versions+","+after))
}

func TestStatementSelfLoopUsesTheVersionNamedInThePath(t *testing.T) {
	raw := seamEnvelope(`"graph":{"nodes":[{"ref":`+seamPod+`,"valid_from":`+seamBefore+`},{"ref":`+seamPod+`,"valid_from":`+seamInstant+`}],`+
		`"edges":[{"src_ref":`+seamPod+`,"dst_ref":`+seamPod+`,"type":"uses"}]}`,
		`"columns":[{"name":"p","type":"any"}],"rows":[[{"path":{"nodes":[1,1],"edges":[0]}}]]`)
	out := requireTheOracleAgrees(t, raw)
	require.NotNil(t, out)
	answer, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, answer.Graph.Edges, 1)
	assert.Equal(t, 1, answer.Graph.Edges[0].Source)
	assert.Equal(t, 1, answer.Graph.Edges[0].Target)
}

func TestStatementVersionedEndpoints(t *testing.T) {
	before := `{"ref":` + seamPod + `,"valid_from":` + seamBefore + `,"valid_to":` + seamInstant + `}`
	after := `{"ref":` + seamPod + `,"valid_from":` + seamInstant + `}`
	nodes := `"nodes":[` + before + `,{"ref":` + seamNode + `},` + after + `]`
	edge := `{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"runs_on"`
	edges := `"edges":[` + edge + `,"valid_from":` + seamInstant + `},` + edge + `,"valid_to":` + seamInstant + `},` + edge + `}]`
	rows := `"columns":[{"name":"path","type":"any"}],"rows":[[{"path":{"nodes":[1,2],"edges":[2]}}]]`
	for _, graph := range []string{`"graph":{` + nodes + `,` + edges + `}`, `"graph":{` + edges + `,` + nodes + `}`} {
		for _, raw := range [][]byte{seamEnvelope(graph, rows), seamEnvelope(rows, graph)} {
			c, asked := translationCall(t)
			out, err := c.envelopeOf(t.Context(), raw)
			require.NoError(t, err)
			assert.Equal(t, []string{"pods/web-1", "nodes/node-1"}, asked.names)
			answer, err := ReadEnvelope(out)
			require.NoError(t, err)
			require.Len(t, answer.Graph.Edges, 3)
			for i, source := range []int{2, 0, 2} {
				assert.Equal(t, source, answer.Graph.Edges[i].Source)
				assert.Equal(t, 1, answer.Graph.Edges[i].Target)
			}
			requireTheOracleAgrees(t, raw)
		}
	}
}

// The pass names each resource once for the call, however many times the answer says it: the resources that are listed and the ends of relationships that are not.
func TestEachResourceOfAnEnvelopeIsAdmittedOnceHoweverOftenItIsNamed(t *testing.T) {
	var edges []string
	for range 50 {
		edges = append(edges, `{"src_ref":`+seamPod+`,"dst_ref":`+seamNode+`,"type":"runs_on","sense":"forward"}`)
	}
	c, asked := translationCall(t)

	out, err := c.envelopeOf(context.Background(), seamEnvelope(`"graph":{"nodes":[{"ref":`+seamNode+`,"valid_from":`+seamInstant+`}],"edges":[`+strings.Join(edges, ",")+`]}`))

	require.NoError(t, err)
	assert.Equal(t, []string{"nodes/node-1", "pods/web-1"}, asked.names)
	envelope, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, envelope.Graph.Nodes, 2)
	assert.False(t, envelope.Graph.Nodes[0].Unresolved || !envelope.Graph.Nodes[1].Unresolved, "the node the history listed is the first, and the pod that only the relationships name is the second")
	for _, edge := range envelope.Graph.Edges {
		assert.Equal(t, 1, edge.Source)
		assert.Equal(t, 0, edge.Target)
	}
}

func TestStatementRepeatedMembersStillRequireUniqueNames(t *testing.T) {
	// Changing one name must invalidate predictions for all later members.
	// A later duplicate may have the same spelling as in the preceding node.
	nodes := func(members string) []byte {
		return seamEnvelope(`"graph":{"nodes":[{"ref":` + seamPod + `,"a":1,"b":2},{"ref":` + seamNode + `,` + members + `}]}`)
	}
	control := nodes(`"a": 1,"b":2`)
	for _, broken := range []string{`"b":1,"b":2`, `"\u0062":1,"b":2`, `"a":1,"\u0061":2`, `"a":1,"b":2,"ref":` + seamSet} {
		requireBrokenEnvelope(t, control, nodes(broken))
	}
	var fields []string
	for i := range 20 {
		fields = append(fields, fmt.Sprintf(`"key%d":null`, i))
	}
	large := strings.Join(fields, ",")
	requireBrokenEnvelope(t, nodes(large), nodes(large+`,"k\u0065y0":null`))
}

func TestStatementKeysFollowTheVisibleReference(t *testing.T) {
	first := strings.Replace(seamPod, "web-1", `web-\"\\\u2028é`, 1)
	raw := seamEnvelope(`"graph":{"nodes":[{"ref":` + first + `},{"ref":` + seamNode + `}]}`)
	for _, plugin := range []string{"kubernetes", "foreign"} {
		c, _ := translationCall(t)
		c.hub.handles = newHandles()
		c.hub.watches = &registry{hub: c.hub}
		c.principal = invocation.ForPlugin(plugin).Principal()
		out, err := c.envelopeOf(t.Context(), raw)
		require.NoError(t, err)
		// Compare the wire objects directly. A foreign stub has no connection
		// and is not itself a routable SDK subject.
		var answer struct {
			Graph struct {
				Nodes []struct {
					Resource json.RawMessage `json:"resource"`
				} `json:"nodes"`
			} `json:"graph"`
		}
		require.NoError(t, json.Unmarshal(out, &answer))
		require.Len(t, answer.Graph.Nodes, 2)
		key := c.hub.handleKey(c.principal, false)
		for i, id := range []string{"web-\"\\\u2028é", "node-1"} {
			wire := answer.Graph.Nodes[i].Resource
			var shown struct {
				Handle Handle `json:"handle"`
			}
			require.NoError(t, json.Unmarshal(wire, &shown))
			target, ok := key.open(shown.Handle)
			require.True(t, ok)
			require.Equal(t, id, target.Reference.Address.ID)
			want := Resource{PluginID: "kubernetes", Handle: shown.Handle}
			if plugin == want.PluginID {
				want.Route, want.Reference = target.Route, target.Reference
				want.AddressKey, err = resourcev2.AddressKey(target.Reference.Address)
				require.NoError(t, err)
			}
			encoded, encodeErr := json.Marshal(want)
			require.NoError(t, encodeErr)
			assert.JSONEq(t, string(encoded), string(wire))
		}
	}
}

func TestStatementKeysUseEachAdmittedIDAndScope(t *testing.T) {
	var nodes []string
	for _, name := range []string{`first-\"\\\u2028é`, `plain`, `last<&>\n\u2029`} {
		ref := strings.Replace(seamPod, "web-1", name, 1)
		nodes = append(nodes, `{"ref":`+ref+`}`, `{"ref":`+strings.Replace(ref, "namespace=shop", "namespace=other", 1)+`}`)
	}
	raw := seamEnvelope(`"graph":{"nodes":[` + strings.Join(nodes, ",") + `]}`)
	out := requireTheOracleAgrees(t, raw)
	require.NotNil(t, out)
	got, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, got.Graph.Nodes, len(nodes))
	for _, node := range got.Graph.Nodes {
		key, keyErr := resourcev2.AddressKey(node.Resource.Reference.Address)
		require.NoError(t, keyErr)
		assert.Equal(t, key, node.Resource.AddressKey)
	}
}

func TestStatementEdgeReferencesMustMatchInFull(t *testing.T) {
	graph := func(src, dst string) []byte {
		return seamEnvelope(`"graph":{"nodes":[{"ref":` + seamPod + `},{"ref":` + seamNode + `}],` +
			`"edges":[{"type":"runs_on","src_ref":` + src + `,"dst_ref":` + dst + `}]}`)
	}
	control := graph(seamPod, seamNode)
	requireBrokenEnvelope(t, control, graph(seamPod, strings.TrimSuffix(seamNode, "}")+`,"name":"other"}`))
	other := strings.Replace(seamNode, "node-1", "node-2", 1)
	out, err := translated(t, graph(seamPod, other))
	require.NoError(t, err)
	got, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, got.Graph.Nodes, 3)
	require.Len(t, got.Graph.Edges, 1)
	assert.Equal(t, 2, got.Graph.Edges[0].Target)
	assert.Equal(t, "node-2", got.Graph.Nodes[2].Resource.Reference.Address.ID)
}

func TestStatementLateUnresolvedEndPreservesPreviousEdges(t *testing.T) {
	raw := seamEnvelope(`"columns":[{"name":"r","type":"edge"}]`, `"rows":[[{"edge":0}],[{"edge":1}]]`,
		`"graph":{"nodes":[{"ref":`+seamPod+`},{"ref":`+seamNode+`}],"edges":[`+
			`{"type":"runs_on","src_ref":`+seamPod+`,"dst_ref":`+seamNode+`},`+
			`{"type":"owns","src_ref":`+seamSet+`,"dst_ref":`+seamPod+`}]}`)
	out := requireTheOracleAgrees(t, raw)
	require.NotNil(t, out)
	got, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, got.Graph.Nodes, 3)
	require.Len(t, got.Graph.Edges, 2)
	assert.Equal(t, 1, got.Graph.Edges[0].Target)
	assert.Equal(t, 2, got.Graph.Edges[1].Source)
	assert.True(t, got.Graph.Nodes[2].Unresolved)
}

func TestStatementDenseEdgesDoNotRetainSpaceForDistinctEnds(t *testing.T) {
	const count = 18
	var refs, nodes, edges, rows []string
	for i := range count {
		ref := fmt.Sprintf(`{"env":"env-ref-1","kind":"pods","name":"%0256d"}`, i)
		refs = append(refs, ref)
		nodes = append(nodes, `{"ref":`+ref+`}`)
	}
	for i, src := range refs {
		for j, dst := range refs {
			if i != j {
				rows = append(rows, `{"edge":`+strconv.Itoa(len(edges))+`}`)
				edges = append(edges, `{"type":"uses","src_ref":`+src+`,"dst_ref":`+dst+`}`)
			}
		}
	}
	raw := seamEnvelope(`"columns":[{"name":"r","type":"edge"}]`, `"rows":[[`+strings.Join(rows, "],[")+`]]`,
		`"graph":{"nodes":[`+strings.Join(nodes, ",")+`],"edges":[`+strings.Join(edges, ",")+`]}`)
	out, err := translated(t, raw)
	require.NoError(t, err)
	got, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, got.Graph.Nodes, count)
	require.Len(t, got.Graph.Edges, len(edges))
	require.Len(t, got.Rows, len(edges))
	assert.LessOrEqual(t, cap(out)-len(out), len(out), "a dense answer should not retain more slack than JSON")
}

func TestStatementAdmitsEachIDInItsExactScope(t *testing.T) {
	// The two scopes and IDs would collide without a boundary between fields.
	first := `{"env":"env-ref-1","kind":"pods","scope":"namespace=a","name":"bc"}`
	second := `{"env":"env-ref-1","kind":"pods","scope":"namespace=ab","name":"c"}`
	third := `{"env":"env-ref-1","kind":"pods","scope":"namespace=\u0061","name":"c"}`
	raw := seamEnvelope(`"columns":[{"name":"r","type":"edge"}]`, `"rows":[[{"edge":0}]]`,
		`"graph":{"nodes":[{"ref":`+first+`},{"ref":`+second+`}],"edges":[{"type":"uses","src_ref":`+second+`,"dst_ref":`+third+`}]}`)
	c, _ := translationCall(t)
	var admitted []string
	refused := resourcev2.NewError("FORBIDDEN", "denied")
	c.hub.admit = func(_ context.Context, _ string, location access.Location) error {
		address := location.Reference.Address
		admitted = append(admitted, address.Scope[0].Value+"/"+address.ID)
		if address.Scope[0].Value == "a" && address.ID == "c" {
			return refused
		}
		return nil
	}

	out, err := c.envelopeOf(context.Background(), raw)

	require.ErrorIs(t, err, refused)
	assert.Nil(t, out)
	assert.Equal(t, []string{"a/bc", "ab/c", "a/c"}, admitted)
}

func TestStatementRechecksPopulationsAcrossTheAnswer(t *testing.T) {
	var nodes []string
	for _, kind := range []string{"pods", "replicasets", "nodes", "deployments", "k", "po"} {
		nodes = append(nodes, `{"ref":{"env":"env-ref-1","kind":"`+kind+`","scope":"n=one","name":"item"}}`)
	}
	for _, width := range []int{1, len(nodes)} {
		graph := `"graph":{"nodes":[` + strings.Join(nodes[:width], ",") + `]}`
		meta := `"meta":{"unobserved":[{"env":"env-ref-1","kind":"pods","scope":"n=two"}]}`
		other := strings.Replace(meta, "env-ref-1", "env-ref-2", 1)
		requireBrokenEnvelope(t, seamEnvelope(graph, meta), seamEnvelope(graph, other))
	}
}

func TestStatementRepeatedLabelsStillCheckWithheldKeys(t *testing.T) {
	const labels = `"labels":{"rev":"1","team":"search"}`
	graph := func(members string) []byte {
		return seamEnvelope(`"graph":{"nodes":[{"ref":` + seamPod + `,` + labels + `},{"ref":` + seamSet +
			`,"withheld_labels":["owner"]},{"ref":` + seamNode + `,` + members + `}]}`)
	}
	control := graph(labels + `,"withheld_labels":["owner"]`)
	require.NotNil(t, requireTheOracleAgrees(t, control))
	requireBrokenEnvelope(t, control, graph(labels+`,"withheld_labels":["rev"]`))
	requireBrokenEnvelope(t, control, graph(`"withheld_labels":["team"],`+labels))
}

func TestStatementLabelLimitStartsFreshAfterLargeNode(t *testing.T) {
	keys := make([]string, graphhistory.MaxLabels)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"k%d":"v"`, i)
	}
	labels := `"labels":{` + strings.Join(keys, ",") + `}`
	nodes := `"graph":{"nodes":[{"ref":` + seamPod + `,` + labels + `},{"ref":` + seamSet + `,` + labels
	out, err := translated(t, seamEnvelope(nodes+`}]}`))
	require.NoError(t, err)
	got, err := ReadEnvelope(out)
	require.NoError(t, err)
	require.Len(t, got.Graph.Nodes, 2)
	assert.Len(t, got.Graph.Nodes[1].Labels, graphhistory.MaxLabels)
	requireBrokenEnvelope(t, seamEnvelope(nodes+`}]}`), seamEnvelope(nodes+`,"withheld_labels":["extra"]}]}`))
}

// A host that refuses to admit a resource of the answer fails the call, and shows nothing of the answer.
func TestAResourceTheHostRefusesFailsTheWholeEnvelope(t *testing.T) {
	c, _ := translationCall(t)
	refused := resourcev2.NewError("NOT_FOUND", "no")
	c.hub.admit = func(_ context.Context, _ string, location access.Location) error {
		if location.Reference.Address.ID == "node-1" {
			return refused
		}
		return nil
	}

	out, err := c.envelopeOf(context.Background(), seamEnvelope(`"graph":{"nodes":[{"ref":`+seamPod+`}],"edges":[{"src_ref":`+seamPod+`,"dst_ref":`+seamNode+`,"type":"runs_on","sense":"forward"}]}`))

	require.Error(t, err)
	assert.Nil(t, out)
}

// An envelope that is nested deeper than the host reads is refused, at the level the host refuses it.
func TestAnEnvelopeNestedDeeperThanTheHostReadsIsRefused(t *testing.T) {
	deep := func(depth int) string { return strings.Repeat("[", depth) + strings.Repeat("]", depth) }
	// The envelope, its rows, a row and the tag object are four levels.
	for _, depth := range []int{1, 100, maxEnvelopeDepth - 4} {
		_, err := translated(t, seamEnvelope(`"columns":[{"name":"j","type":"json"}]`, `"rows":[[{"json":`+deep(depth)+`}]]`))
		require.NoError(t, err, depth)
	}
	for _, depth := range []int{maxEnvelopeDepth - 3, maxEnvelopeDepth - 1, maxEnvelopeDepth, maxEnvelopeDepth + 1} {
		_, err := translated(t, seamEnvelope(`"columns":[{"name":"j","type":"json"}]`, `"rows":[[{"json":`+deep(depth)+`}]]`))
		require.Error(t, err, depth)
	}
	requireBrokenEnvelope(t, seamEnvelope(`"graph":{"nodes":[{"ref":`+seamPod+`,"attrs":{"a":[]}}]}`),
		seamEnvelope(`"graph":{"nodes":[{"ref":`+seamPod+`,"attrs":{"a":`+deep(maxEnvelopeDepth)+`}}]}`))
}

// appendQuoted writes what encoding/json writes, for every byte and for the runes that it escapes or replaces.
func TestAStringIsWrittenAsEncodingJSONWritesIt(t *testing.T) {
	texts := []string{"", "plain", "a\"b\\c/d", "\u2028\u2029", "é世界😀", "<a&b>", "\x7f", "a\xffb", "\xe2\x80", "\xed\xa0\x80", "tab\there\nnew\rline\bback\ffeed"}
	for b := range 256 {
		texts = append(texts, string([]byte{byte(b)}), "x"+string([]byte{byte(b)})+"y")
	}
	for _, text := range texts {
		var want bytes.Buffer
		encoder := json.NewEncoder(&want)
		encoder.SetEscapeHTML(false)
		require.NoError(t, encoder.Encode(text))
		expected := strings.TrimSuffix(want.String(), "\n")

		assert.Equal(t, expected, string(appendQuoted(nil, text)), "the text %q", text)
		assert.Equal(t, expected, string(appendQuoted(nil, []byte(text))), "the bytes of %q", text)
		assert.True(t, utf8.ValidString(expected), "what is written is text")
	}
}

// A resource is written as encoding/json writes it, whatever it holds.
func TestAResourceIsWrittenAsEncodingJSONWritesIt(t *testing.T) {
	incarnation := "uid-é\u2028"
	address := func(scope []resourcev2.ScopeEntry, id string) resourcev2.ResourceAddress {
		return resourcev2.ResourceAddress{Provider: "p", Authority: "a:c1", Type: "pods", Scope: scope, ID: id}
	}
	for name, resource := range map[string]Resource{
		"a resource with a scope": {PluginID: "kubernetes", Subject: resourcev2.Subject{
			Route:     resourcev2.AccessRoute{Connection: "c1"},
			Reference: &resourcev2.ResourceReference{Address: address([]resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a\"b"}, {Dimension: "z", Value: ""}}, "web-<1>&"), Incarnation: &incarnation},
			Part:      &resourcev2.Part{Kind: "container", Name: "app"},
		}, AddressKey: `["k"]`, Handle: "h-1"},
		"a resource without a scope":     {PluginID: "kubernetes", Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address(nil, "x")}}, AddressKey: "k"},
		"a resource with an empty scope": {PluginID: "kubernetes", Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address([]resourcev2.ScopeEntry{}, "x")}}, AddressKey: "k"},
		"a resource that is a stub":      {PluginID: "kubernetes", Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: ""}}, AddressKey: ""},
	} {
		t.Run(name, func(t *testing.T) {
			want, err := json.Marshal(resource)
			require.NoError(t, err)

			written := appendResource(nil, &resource, []byte(resource.AddressKey), nil)

			assert.JSONEq(t, string(want), string(written), "the same document, whichever way a character is written: the SDK escapes what HTML reads in an address")
			if resource.Reference == nil {
				return
			}
			var again Resource
			require.NoError(t, json.Unmarshal(written, &again))
			if len(resource.Reference.Address.Scope) == 0 {
				resource.Reference.Address.Scope = []resourcev2.ScopeEntry{}
			}
			assert.Equal(t, resource, again)
		})
	}
}

// An instant of the envelope is read in the one form the seam writes it, and no other.
func TestAnInstantOfTheEnvelopeIsReadInTheOneFormTheSeamWritesIt(t *testing.T) {
	for text, want := range map[string]int64{
		"2026-11-17T02:14:00.000001Z": time.Date(2026, 11, 17, 2, 14, 0, 1000, time.UTC).UnixMicro(),
		"1970-01-01T00:00:00.000001Z": 1,
		"2024-02-29T23:59:59.999999Z": time.Date(2024, 2, 29, 23, 59, 59, 999_999_000, time.UTC).UnixMicro(),
	} {
		got, ok := instantMicros([]byte(text))
		assert.True(t, ok, text)
		assert.Equal(t, want, got, text)
	}
	for _, text := range []string{
		"", "2026-11-17T02:14:00Z", "2026-11-17T02:14:00.000000", "2026-11-17 02:14:00.000000Z", "2026-11-17T02:14:00.000000z", "2026-13-17T02:14:00.000000Z", "2026-11-31T02:14:00.000000Z",
		"2025-02-29T02:14:00.000000Z", "2026-11-17T24:00:00.000000Z", "2026-11-17T02:60:00.000000Z", "2026-11-17T02:14:60.000000Z", "2026-11-17T02:14:00.0000000Z", "1970-01-01T00:00:00.000000Z",
		"1969-12-31T23:59:59.999999Z", "2026-11-17T02:14:0a.000000Z", "+026-11-17T02:14:00.000000Z",
	} {
		_, ok := instantMicros([]byte(text))
		assert.False(t, ok, text)
	}
}

// Both readers apply the same single-part changes to a path through the hub's graph.
func TestStatementReadersRejectBadEnvelopes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "statement.json"))
	require.NoError(t, err)
	var answer struct {
		Envelope map[string]json.RawMessage `json:"envelope"`
	}
	require.NoError(t, json.Unmarshal(raw, &answer))
	base := answer.Envelope
	base["columns"] = json.RawMessage(`[{"name":"c","type":"any"}]`)
	base["rows"] = json.RawMessage(`[[{"path":{"nodes":[0,1],"edges":[0]}}]]`)
	valid, err := json.Marshal(base)
	require.NoError(t, err)
	_, err = ReadEnvelope(valid)
	require.NoError(t, err)

	raw, err = os.ReadFile(filepath.Join("testdata", "badEnvelopes.json"))
	require.NoError(t, err)
	var cases map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.NotEmpty(t, cases)
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			bad := maps.Clone(base)
			if omit, ok := change["omit"]; ok {
				var key string
				require.NoError(t, json.Unmarshal(omit, &key))
				delete(bad, key)
			} else {
				maps.Copy(bad, change)
			}
			doc, marshalErr := json.Marshal(bad)
			require.NoError(t, marshalErr)
			got, readErr := ReadEnvelope(doc)
			require.ErrorIs(t, readErr, ErrEnvelope)
			assert.Equal(t, Envelope{}, got)
		})
	}
}

// The reader refuses what the hub does not write.
func TestTheReaderRefusesWhatTheHubDoesNotWrite(t *testing.T) {
	address := resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "pods", Scope: []resourcev2.ScopeEntry{}, ID: "a"}
	written := appendResource(nil, &Resource{PluginID: "kubernetes", Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address}}}, []byte("k"), nil)
	node := `{"resource":` + string(written) + `,"from":"","to":"","fromGap":"","toGap":"","labels":{},"withheldLabels":[],"attributes":null,"unresolved":false}`
	const edge = `{"source":0,"target":0,"type":"owns","label":"","sense":"forward","origin":"stored","from":"","to":"","fromGap":"","toGap":""}`
	const meta = `"meta":{"asOf":"","live":false,"complete":false,"truncated":[],"cuts":[],"limitReached":false,"partial":false,"unobserved":[],"unobservedTotal":0,"maxRows":0,"boundedInstants":false}`
	whole := func(columns, rows, nodes, edges string) string {
		return `{"version":3,"columns":[` + columns + `],"rows":[` + rows + `],"graph":{"nodes":[` + nodes + `],"edges":[` + edges + `]},` + meta + `}`
	}
	column := `{"name":"n","type":"any"}`
	_, err := ReadEnvelope([]byte(whole(column, `[null]`, node, edge)))
	require.NoError(t, err, "the envelope the cases below break")
	for name, raw := range map[string]string{
		"another version":                     strings.Replace(whole(column, `[null]`, node, edge), `"version":3`, `"version":2`, 1),
		"no object":                           `[]`,
		"a row of another width":              whole(column, `[null,null]`, node, edge),
		"a cell of two members":               whole(column, `[{"string":"a","int":1}]`, node, edge),
		"a cell that is no object":            whole(column, `["a"]`, node, edge),
		"a text that is no text":              whole(column, `[{"string":1}]`, node, edge),
		"a position the graph does not carry": whole(column, `[{"node":1}]`, node, edge),
		"a position that is negative":         whole(column, `[{"edge":-1}]`, node, edge),
		"a path to a node the graph lacks":    whole(column, `[{"path":{"nodes":[0,5],"edges":[0]}}]`, node, edge),
		"a label that is withheld and not":    whole(column, `[{"withheld":false}]`, node, edge),
		"a list with a bad cell":              whole(column, `[{"list":[{"node":9}]}]`, node, edge),
		"a map with a bad cell":               whole(column, `[{"map":{"a":{"bool":"x"}}}]`, node, edge),
		"a node with no reference":            whole(column, `[null]`, strings.Replace(node, `"reference"`, `"x"`, 1), edge),
		"a node with an instant that is no":   whole(column, `[null]`, strings.Replace(node, `"from":""`, `"from":"x"`, 1), edge),
		"a relationship to a node it lacks":   whole(column, `[null]`, node, strings.Replace(edge, `"target":0`, `"target":1`, 1)),
		"a relationship with a null end":      whole(column, `[null]`, node, strings.Replace(edge, `"source":0`, `"source":null`, 1)),
		"a relationship with a missing end":   whole(column, `[null]`, node, strings.Replace(edge, `"target":0,`, ``, 1)),
		"a missing flag":                      whole(column, `[null]`, strings.Replace(node, `,"unresolved":false`, ``, 1), edge),
		"a missing gap":                       whole(column, `[null]`, strings.Replace(node, `,"fromGap":""`, ``, 1), edge),
		"a relationship in no sense":          whole(column, `[null]`, node, strings.Replace(edge, `"forward"`, `"sideways"`, 1)),
		"a relationship without a type":       whole(column, `[null]`, node, strings.Replace(edge, `"owns"`, `""`, 1)),
		"a keyed relationship without via":    whole(column, `[null]`, node, strings.Replace(edge, `"stored"`, `"keys"`, 1)),
		"a stored relationship with via":      whole(column, `[null]`, node, strings.Replace(edge, `"origin":"stored"`, `"origin":"stored","via":{"kind":"k","value":"v","rule":"r","strength":"strong"}`, 1)),
		"a population without a connection":   strings.Replace(whole(column, `[null]`, node, edge), `"unobserved":[]`, `"unobserved":[{"connection":"","type":"pods","scope":""}]`, 1),
		"more populations than are counted":   strings.Replace(whole(column, `[null]`, node, edge), `"unobserved":[]`, `"unobserved":[{"connection":"c","type":"pods","scope":""}]`, 1),
	} {
		_, refused := ReadEnvelope([]byte(raw))
		require.ErrorIs(t, refused, ErrEnvelope, name)
	}
	keyed := strings.Replace(edge, `"origin":"stored"`, `"origin":"keys","via":{"kind":"k","value":"v","rule":"r","strength":"strong"}`, 1)
	read, err := ReadEnvelope([]byte(whole(column, `[null]`, node, keyed)))
	require.NoError(t, err, "a relationship that keys made says what joined its ends")
	assert.Equal(t, OriginKeys, read.Graph.Edges[0].Origin)
	assert.Equal(t, &Via{Kind: "k", Value: "v", Rule: "r", Strength: "strong", With: nil}, read.Graph.Edges[0].Via)
	unknown, err := ReadEnvelope([]byte(whole(column, `[{"hologram":{"a":[9007199254740992,1e999]}}]`, node, edge)))
	require.NoError(t, err, "a tag this version does not know is kept for the reader to say it cannot draw")
	assert.Equal(t, CellTag("hologram"), unknown.Rows[0][0].Tag)
	var future map[string][]json.Number
	require.NoError(t, json.Unmarshal(unknown.Rows[0][0].Value, &future))
	assert.Equal(t, []json.Number{"9007199254740992", "1e999"}, future["a"])
}

// Every golden file of a statement is an envelope the reader reads, and the reader writes back what it read.
func TestEveryGoldenStatementIsReadByTheReader(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "statement*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, readErr := os.ReadFile(file)
			require.NoError(t, readErr)
			var result StatementResult
			require.NoError(t, json.Unmarshal(data, &result))
			require.Equal(t, StatementEnvelopeVersion, result.EnvelopeVersion)

			envelope, parseErr := ReadEnvelope(result.Envelope)

			require.NoError(t, parseErr)
			written, writeErr := json.Marshal(envelope)
			require.NoError(t, writeErr)
			assert.JSONEq(t, string(result.Envelope), string(written), "the reader keeps every member that the hub wrote")
		})
	}
}

// FuzzTheReaderOfAnEnvelope: what the reader accepts it writes in a form that it reads again, and writes again alike.
func FuzzTheReaderOfAnEnvelope(f *testing.F) {
	for _, seed := range []string{
		`{"version":3,"columns":[{"name":"n","type":"any"}],"rows":[[{"string":"a"}],[null]],"graph":{"nodes":[],"edges":[]},"meta":{"asOf":"","unobservedTotal":0}}`,
		`{"version":3,"columns":[],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{}}`,
		`{"version":3,"columns":[{"name":"p","type":"path"}],"rows":[[{"path":{"nodes":[],"edges":[]}}]],"graph":{"nodes":[],"edges":[]},"meta":{}}`,
		`{"version":2}`, `null`, `{"version":3,"rows":[[{"list":[{"map":{"a":null}}]}]]}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		envelope, err := ReadEnvelope(raw)
		if err != nil {
			require.ErrorIs(t, err, ErrEnvelope)
			return
		}
		written, err := json.Marshal(envelope)
		require.NoError(t, err)
		again, err := ReadEnvelope(written)
		require.NoError(t, err, "what the reader read is read again: %s", written)
		rewritten, err := json.Marshal(again)
		require.NoError(t, err)
		assert.Equal(t, string(written), string(rewritten))
	})
}

// oracle reads an envelope of the history a second way: by encoding/json, member by member and by their exact names, naming the resources through a call of its own. It returns the document that
// the pass must write, as a value of JSON, and false for a document that the pass is allowed to refuse.
type oracle struct {
	ctx context.Context
	c   *call
	ok  bool
}

func (o *oracle) members(raw json.RawMessage) map[string]json.RawMessage {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || len(raw) == 0 {
		return map[string]json.RawMessage{}
	}
	var held map[string]json.RawMessage
	if err := json.Unmarshal(raw, &held); err != nil || held == nil {
		o.ok = false
		return map[string]json.RawMessage{}
	}
	return held
}

func (o *oracle) list(raw json.RawMessage) []json.RawMessage {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || len(raw) == 0 {
		return nil
	}
	var held []json.RawMessage
	if err := json.Unmarshal(raw, &held); err != nil {
		o.ok = false
	}
	return held
}

func (o *oracle) text(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		o.ok = false
	}
	return text
}

func (o *oracle) flag(raw json.RawMessage) bool {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false
	}
	var flag bool
	if err := json.Unmarshal(raw, &flag); err != nil {
		o.ok = false
	}
	return flag
}

func (o *oracle) number(raw json.RawMessage) int {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0
	}
	var number int
	if err := json.Unmarshal(raw, &number); err != nil || number < 0 {
		o.ok = false
	}
	return number
}

func (o *oracle) instant(raw json.RawMessage) string {
	text := o.text(raw)
	if text == "" {
		return ""
	}
	micros, ok := instantMicros([]byte(text))
	if !ok {
		o.ok = false
	}
	return strconv.FormatInt(micros, 10)
}

func (o *oracle) ref(raw json.RawMessage) graphhistory.Ref {
	held := o.members(raw)
	ref := graphhistory.Ref{Environment: graphhistory.Environment(o.text(held["env"])), Type: o.text(held["kind"]), Scope: o.text(held["scope"]), Name: o.text(held["name"])}
	if ref.Environment == "" || ref.Type == "" || ref.Name == "" {
		o.ok = false
	}
	return ref
}

func (o *oracle) resource(ref graphhistory.Ref) any {
	resource, err := o.c.resourceOf(o.ctx, ref, "")
	if err != nil {
		o.ok = false
		return nil
	}
	encoded, _ := json.Marshal(resource)
	return json.RawMessage(encoded)
}

func (o *oracle) causes(raw json.RawMessage) []any {
	names := []any{}
	for _, item := range o.list(raw) {
		name := o.text(item)
		cause, valid := causeOf([]byte(name))
		if !valid {
			o.ok = false
		}
		names = append(names, string(cause))
	}
	return names
}

// Compare the seam's canonical UTC timestamps directly, independently of the writer's
// microsecond bounds. One reference can have several positions in a history or a diff.
type oracleVersion struct {
	at       int
	from, to string
}

type oracleGraph struct {
	nodes    []any
	position map[graphhistory.Ref][]oracleVersion
	hops     map[int][]int
}

func (o *oracle) pathPositions(graph *oracleGraph, raw json.RawMessage) {
	cell := o.members(raw)
	for _, item := range o.list(cell["list"]) {
		o.pathPositions(graph, item)
	}
	for _, item := range o.members(cell["map"]) {
		o.pathPositions(graph, item)
	}
	path := o.members(cell["path"])
	nodes := o.list(path["nodes"])
	for i, edge := range o.list(path["edges"]) {
		if i+1 >= len(nodes) {
			o.ok = false
			return
		}
		graph.hops[o.number(edge)] = []int{o.number(nodes[i]), o.number(nodes[i+1])}
	}
}

// listedNode reads a node that the graph lists.
func (o *oracle) listedNode(graph *oracleGraph, held map[string]json.RawMessage) {
	ref := o.ref(held["ref"])
	labels := map[string]string{}
	for key, value := range o.members(held["labels"]) {
		labels[key] = o.text(value)
	}
	withheld := []string{}
	for _, key := range o.list(held["withheld_labels"]) {
		withheld = append(withheld, o.text(key))
	}
	var attributes any
	if attrs := o.members(held["attrs"]); len(held["attrs"]) > 0 && !bytes.Equal(bytes.TrimSpace(held["attrs"]), []byte("null")) {
		attributes = attrs
	}
	from, fromGap, to, toGap := o.instant(held["valid_from"]), o.instant(held["valid_from_gap"]), o.instant(held["valid_to"]), o.instant(held["valid_to_gap"])
	if fromGap != "" && (from == "" || fromGap > from && len(fromGap) >= len(from)) || toGap != "" && to == "" {
		o.ok = false
	}
	version := oracleVersion{at: len(graph.nodes), from: o.text(held["valid_from"]), to: o.text(held["valid_to"])}
	for _, prior := range graph.position[ref] {
		if prior.from == version.from {
			o.ok = false
		}
	}
	graph.position[ref] = append(graph.position[ref], version)
	graph.nodes = append(graph.nodes, map[string]any{
		"resource": o.resource(ref), "from": from, "to": to, "fromGap": fromGap, "toGap": toGap, "labels": labels, "withheldLabels": withheld, "attributes": attributes, "unresolved": from == "",
	})
}

// endOf reads the reference at an end of a relationship: where the graph lists it, or where it is put when it does not.
func (o *oracle) endOf(graph *oracleGraph, raw json.RawMessage, from, to string, hop []int, other int) int {
	ref := o.ref(raw)
	if versions := graph.position[ref]; len(versions) > 0 {
		for _, v := range versions {
			if len(hop) > 0 && (hop[0] == v.at || hop[1] == v.at) && (v.at != other || hop[0] == hop[1]) {
				return v.at
			}
		}
		return oracleEnd(versions, from, to)
	}
	at := len(graph.nodes)
	graph.position[ref] = []oracleVersion{{at: at}}
	graph.nodes = append(graph.nodes, map[string]any{
		"resource": o.resource(ref), "from": "", "to": "", "fromGap": "", "toGap": "", "labels": map[string]string{}, "withheldLabels": []string{}, "attributes": nil, "unresolved": true,
	})
	return at
}

func oracleEnd(versions []oracleVersion, from, to string) int {
	if from == "" && to == "" {
		return versions[0].at
	}
	var prior, next *oracleVersion
	for i, v := range versions {
		if v.from <= from {
			if prior == nil || prior.from < v.from {
				prior = &versions[i]
			}
		} else if next == nil || next.from > v.from {
			next = &versions[i]
		}
	}
	if prior != nil && (prior.to == "" || prior.to > from) {
		return prior.at
	}
	if next != nil && (to == "" || next.from < to) {
		return next.at
	}
	return versions[0].at
}

// edgeOf reads a relationship of the graph, in the sense its type reads.
func (o *oracle) edgeOf(graph *oracleGraph, held map[string]json.RawMessage, i int) map[string]any {
	sense := Sense(o.text(held["sense"]))
	inverse := o.flag(held["inverse"])
	if sense == "" {
		sense = SenseForward
		if inverse {
			sense = SenseInverse
		}
	}
	if _, valid := edgeSense(graphhistory.Sense(sense)); !valid || inverse != (sense == SenseInverse) || o.text(held["type"]) == "" || len(held["via"]) > 0 && string(bytes.TrimSpace(held["via"])) != "null" {
		o.ok = false
	}
	from, to := o.text(held["valid_from"]), o.text(held["valid_to"])
	src := o.endOf(graph, held["src_ref"], from, to, graph.hops[i], -1)
	dst := o.endOf(graph, held["dst_ref"], from, to, graph.hops[i], src)
	source, target := edgeEnds(sense, src, dst)
	return map[string]any{
		"source": source, "target": target, "type": o.text(held["type"]), "label": o.text(held["label"]), "sense": string(sense), "origin": "stored",
		"from": o.instant(held["valid_from"]), "to": o.instant(held["valid_to"]), "fromGap": o.instant(held["valid_from_gap"]), "toGap": o.instant(held["valid_to_gap"]),
	}
}

func (o *oracle) graph(root map[string]json.RawMessage) ([]any, []any) {
	graph := &oracleGraph{nodes: []any{}, position: map[graphhistory.Ref][]oracleVersion{}, hops: map[int][]int{}}
	graphParts := o.members(root["graph"])
	for _, item := range o.list(graphParts["nodes"]) {
		o.listedNode(graph, o.members(item))
	}
	if len(graph.nodes) != len(graph.position) {
		for _, row := range o.list(root["rows"]) {
			for _, cell := range o.list(row) {
				o.pathPositions(graph, cell)
			}
		}
	}
	edges := []any{}
	for i, item := range o.list(graphParts["edges"]) {
		edges = append(edges, o.edgeOf(graph, o.members(item), i))
	}
	return graph.nodes, edges
}

func (o *oracle) document(raw []byte) (map[string]any, bool) {
	o.ok = true
	root := o.members(raw)
	nodes, edges := o.graph(root)
	columns := []any{}
	for _, item := range o.list(root["columns"]) {
		held := o.members(item)
		columns = append(columns, map[string]any{"name": o.text(held["name"]), "type": o.text(held["type"])})
	}
	var rows any = []any{}
	if o.list(root["rows"]) != nil {
		rows = root["rows"]
	}
	meta := o.members(root["meta"])
	unobserved := []any{}
	for _, item := range o.list(meta["unobserved"]) {
		held := o.members(item)
		population, err := o.c.populationOf(graphhistory.Population{Environment: graphhistory.Environment(o.text(held["env"])), Type: o.text(held["kind"]), Scope: o.text(held["scope"])})
		if err != nil || o.text(held["env"]) == "" || o.text(held["kind"]) == "" {
			o.ok = false
		}
		unobserved = append(unobserved, map[string]any{"connection": population.Connection, "type": population.Type, "scope": population.Scope})
	}
	cuts := []any{}
	for _, item := range o.list(meta["cuts"]) {
		held := o.members(item)
		effect := o.text(held["effect"])
		if o.text(held["op"]) == "" || effect != string(CutIncomplete) && effect != string(CutBound) || !isToken([]byte(o.text(held["op"]))) {
			o.ok = false
		}
		cuts = append(cuts, map[string]any{"op": o.text(held["op"]), "causes": o.causes(held["causes"]), "effect": effect})
	}
	truncated := o.causes(meta["truncated"])
	total := len(unobserved)
	if _, said := meta["unobserved_total"]; said {
		total = o.number(meta["unobserved_total"])
	}
	return map[string]any{
		"version": StatementEnvelopeVersion, "columns": columns, "rows": rows,
		"graph": map[string]any{"nodes": nodes, "edges": edges},
		"meta": map[string]any{
			"asOf": o.instant(meta["as_of"]), "live": o.flag(meta["live"]), "complete": o.flag(meta["complete"]) && len(truncated) == 0 && len(cuts) == 0 && !o.flag(meta["partial"]) && total == 0,
			"truncated": truncated, "cuts": cuts, "limitReached": o.flag(meta["limit_reached"]), "partial": o.flag(meta["partial"]), "unobserved": unobserved, "unobservedTotal": total,
			"maxRows": o.number(o.members(meta["budgets"])["max_rows"]), "boundedInstants": o.flag(meta["bounded_instants"]),
		},
	}, o.ok
}

// requireTheOracleAgrees holds the pass to the oracle on a document: where the pass writes an envelope, it is the one the oracle says, and the oracle reads the document too.
func requireTheOracleAgrees(t testing.TB, raw []byte) []byte {
	t.Helper()
	got, err := translated(t, raw)
	if err != nil {
		assert.Contains(t, []string{"INTERNAL", "RESET_REQUIRED"}, codeOf(err))
		return nil
	}
	wantCall, _ := translationCall(t)
	want, ok := (&oracle{ctx: context.Background(), c: wantCall, ok: true}).document(raw)
	if !ok {
		// The oracle may read what the pass refuses, but never the other way: the pass refuses a document that names a member twice, which a map takes the last of.
		require.Failf(t, "the pass wrote an envelope for a document that the oracle refuses", "%q wrote %q", raw, got)
	}
	expected, marshalErr := json.Marshal(want)
	require.NoError(t, marshalErr)
	require.JSONEq(t, string(expected), string(got), "the envelope %q", raw)
	return got
}

// words are documents that exercise each member the pass reads, each way a member may be written that it must read alike, and each way it may be broken.
func envelopeWords() []string {
	words := []string{
		`{"columns":[{"name":"x","type":"any"}],"rows":[[{"string":"an env-ref-1 text"}],[{"map":{"env-ref-12x":null}}]]}`,
		`{"meta":{"complete":true,"unobserved_total":1},"future":9007199254740992}`,
		`{"graph":{"nodes":[{"ref":` + seamPod + `,"valid_from":` + seamBefore + `},{"ref":` + seamPod + `,"valid_from":` + seamInstant + `}]}}`,
		`{}`, ` {"version":1} `, `{"graph":null}`, `{"meta":null}`, `{"graph":{}}`, `{"meta":{}}`, `{"rows":[[{"string":"a"},{"int":3},{"node":0}]],"columns":[{"name":"n","type":"node"}]}`,
		`{"graph":{"nodes":[{"ref":` + seamPod + `,"id":"n0","labels":{"a":"b","é":"\u00e9"},"withheld_labels":["w"],"valid_from":` + seamInstant + `,"attrs":{"n":[1,-2.5e+3,true,null,"s"],"o":{"a":{"b":[]}}}}]}}`,
		`{"graph":{"nodes":[{"ref":` + seamPod + `}],"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"runs_on","sense":"forward","inverse":false}]}}`,
		`{"graph":{"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamNode + `,"type":"runs_on","inverse":true,"label":"a\"b\u2028","valid_from":` + seamInstant + `,"valid_from_gap":` + seamBefore + `}],"nodes":[{"ref":` + seamNode + `}]}}`,
		`{"graph":{"edges":[{"src_ref":` + seamPod + `,"dst_ref":` + seamSet + `,"type":"owns","sense":"symmetric"}]}}`,
		`{"graph":{"nodes":[{"ref":{"name":"web-1","scope":"namespace=shop","kind":"pods","env":"env-ref-1"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env\u002dref\u002d1","kind":"po\u0064s","scope":"","name":"\u0077eb"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"a\"b\\c\/d\n\t\u0001"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"é世界😀"}}]}}`,
		"{\"graph\":{\"nodes\":[{\"ref\":{\"env\":\"env-ref-1\",\"kind\":\"pods\",\"scope\":\"\",\"name\":\"a\xffb\"}}]}}",
		"{\"graph\":{\"nodes\":[{\"ref\":{\"env\":\"env-ref-1\",\"kind\":\"pods\",\"scope\":\"\",\"name\":\"a\u2028b\u2029\"}}]}}",
		`{"graph":{"nodes":[{"ref":` + seamPod + `,"labels":{"a":"\u2028","b":"<>&"}}]}}`,
		`{"meta":{"as_of":` + seamInstant + `,"live":true,"complete":true,"truncated":[],"unobserved":[],"budgets":{"max_rows":7},"bounded_instants":false}}`,
		`{"meta":{"complete":true,"truncated":["scan"],"limit_reached":true,"partial":true,"unobserved":[{"env":"env-ref-1","kind":"nodes","scope":""},{"env":"env-ref-1","kind":"pods","scope":"namespace=shop","name":"x"}],"unobserved_total":9}}`,
		`{"meta":{"truncated":["fan_out","depth","0x40"],"cuts":[{"op":"shape","causes":["fan_out"],"effect":"bound","note":"words"},{"op":"o2","causes":[],"effect":"incomplete"}]}}`,
		`{"rows":[[{"string":"<>&é\u00e9\/"}],[null]],"meta":{"notices":["a\u0000b"]}}`,
		`{"rows":[],"graph":{"nodes":[],"edges":[]},"columns":[],"meta":{"unobserved":[]},"version":1}`,
		`{"graph":{"nodes":[` + `{"ref":` + seamPod + `}` + `,null]}}`, `{"graph":{"nodes":[3]}}`, `{"graph":{"edges":[[]]}}`, `{"graph":3}`, `{"meta":3}`, `{"meta":[]}`, `{"rows":3}`, `{"columns":{}}`,
		`{"graph":{"nodes":[{"ref":` + seamPod + `,"labels":{"a":null}}]}}`, `{"graph":{"nodes":[{"ref":` + seamPod + `,"withheld_labels":[1]}]}}`, `{"meta":{"truncated":[1]}}`, `{"meta":{"cuts":[1]}}`,
		`null`, `[]`, `3`, `"a"`, `true`, ``, ` `, `{`, `}`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`, `{"a":1,}`, `{"a":1}{}`, `{'a':1}`, "{\"a\":\"\x01\"}", `{"a":01}`, `{"a":-}`, `{"a":1.}`,
		`{"a":tru}`, `{"a":"\x"}`, `{"a":"\u12"}`, `{"a":[1,2,]}`, `{"a":1.5e}`, "\ufeff{}",
	}
	for _, inside := range []string{`"graph"`, `"meta"`, `"rows"`, `"columns"`, `"nodes"`, `"edges"`, `"ref"`, `"src_ref"`, `"unobserved"`, `"labels"`, `"attrs"`, `"truncated"`, `"cuts"`, `"budgets"`} {
		for _, value := range []string{`null`, `0`, `-1.5e3`, `"s"`, `true`, `[]`, `{}`, `[{}]`, `[null]`, `[0]`, `{"a":1}`, `[` + seamPod + `]`, seamPod} {
			words = append(words,
				`{`+inside+`:`+value+`}`, `{"graph":{`+inside+`:`+value+`}}`, `{"graph":{"nodes":[{`+inside+`:`+value+`}]}}`, `{"graph":{"edges":[{`+inside+`:`+value+`}]}}`, `{"meta":{`+inside+`:`+value+`}}`,
			)
		}
	}
	for i, word := range words {
		if strings.HasPrefix(word, `{"`) && !strings.Contains(word, `"version"`) {
			words[i] = `{"version":1,` + word[1:]
		}
	}
	return words
}

func TestTheEnvelopeIsWrittenAsTheOracleReadsIt(t *testing.T) {
	for _, words := range envelopeWords() {
		requireTheOracleAgrees(t, []byte(words))
	}
	for _, envelope := range referenceEnvelopes(t) {
		var indented bytes.Buffer
		require.NoError(t, json.Indent(&indented, envelope, "  ", "\t"))
		requireTheOracleAgrees(t, envelope)
		requireTheOracleAgrees(t, indented.Bytes())
	}
}

// A document damaged by one byte is refused or written as the oracle reads it, and never anything else.
func TestTheEnvelopeIsWrittenAsTheOracleReadsItWhenOneByteIsDamaged(t *testing.T) {
	seed := []byte(`{"version":1,"columns":[{"name":"n","type":"node"},{"name":"s","type":"string"}],"rows":[[{"node":0},{"string":"a\u00e9\n"}]],` +
		`"graph":{"nodes":[{"id":"n0","ref":` + seamPod + `,"labels":{"a":"b"},"valid_from":` + seamInstant + `}],` +
		`"edges":[{"id":"e0","src_ref":` + seamPod + `,"dst_ref":{"env":"env-ref-1","kind":"k","scope":"","name":"é"},"type":"x","valid_to":null}]},` +
		`"meta":{"unobserved":[{"env":"env-ref-1","kind":"nodes","scope":""}],"live":true,"n":-1.5e+3}}`)
	damage := []byte(`{}[]",:\ 0e-+.tfnua/Ā` + "\n\x00\x01\x7f\xff\xe2")
	inserted := make([]byte, len(seed)+1)
	replaced := bytes.Clone(seed)
	for at := range seed {
		requireTheOracleAgrees(t, seed[:at])
		copy(inserted, seed[:at])
		copy(inserted[at:], seed[at+1:])
		requireTheOracleAgrees(t, inserted[:len(seed)-1])
		copy(inserted[at+1:], seed[at:])
		for _, b := range damage {
			inserted[at], replaced[at] = b, b
			requireTheOracleAgrees(t, inserted)
			requireTheOracleAgrees(t, replaced)
		}
		replaced[at] = seed[at]
	}
}

// FuzzTheEnvelopeIsWrittenAsTheOracleReadsIt: no document is written as anything but what the oracle reads of it, and what is written is read by the reader and names no environment.
func FuzzTheEnvelopeIsWrittenAsTheOracleReadsIt(f *testing.F) {
	for _, words := range envelopeWords() {
		f.Add([]byte(words))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		out := requireTheOracleAgrees(t, raw)
		if out == nil {
			return
		}
		_, err := ReadEnvelope(out)
		require.NoError(t, err)
		decoder := json.NewDecoder(bytes.NewReader(out))
		decoder.UseNumber()
		var document any
		require.NoError(t, decoder.Decode(&document))
		requireNoReservedText(t, document)
	})
}

func requireNoReservedText(t *testing.T, value any) {
	t.Helper()
	switch held := value.(type) {
	case string:
		require.False(t, ReservedHandle(held), "reserved text %q", held)
	case []any:
		for _, item := range held {
			requireNoReservedText(t, item)
		}
	case map[string]any:
		for key, item := range held {
			require.False(t, ReservedHandle(key), "reserved key %q", key)
			requireNoReservedText(t, item)
		}
	}
}

// newReferenceOfEnvelopes is a reference of the kit that holds two nodes and three pods that run on them, one of which moved, over an environment whose handle is translationEnvironment.
func newReferenceOfEnvelopes(t testing.TB) *graphhistorytest.Reference {
	t.Helper()
	ctx := context.Background()
	reference := graphhistorytest.NewReference()
	t.Cleanup(func() { _ = reference.Close(ctx) })
	environment, err := reference.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "estate", Strong: true, Exclusive: false}}, DisplayName: "estate",
	})
	require.NoError(t, err)
	require.Equal(t, graphhistory.Environment(translationEnvironment), environment)
	namespaced := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "shop"}})
	population := func(kind, scope string) graphhistory.Population {
		return graphhistory.Population{Environment: environment, Type: kind, Scope: scope}
	}
	ref := func(kind, scope, name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: environment, Type: kind, Scope: scope, Name: name}
	}
	upsert := func(scope, name string, edges ...graphhistory.Edge) graphhistory.Upsert {
		return graphhistory.Upsert{
			Scope: scope, Name: name, Incarnation: "uid-" + name, Labels: map[string]string{"app": "web", "rev": "1"}, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "",
			Edges: edges, EdgeOrigins: []string{"test"},
		}
	}
	edge := func(target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Edge {
		return graphhistory.Edge{Relationship: relationship, Sense: sense, Label: "", Target: target, Origin: "test"}
	}
	list := func(kind, scope string, upserts ...graphhistory.Upsert) {
		require.NoError(t, reference.BeginSnapshot(population(kind, scope)))
		require.NoError(t, reference.SnapshotPart(population(kind, scope), upserts))
		require.NoError(t, reference.EndSnapshot(population(kind, scope), true))
	}
	list("nodes", "", upsert("", "node-1"), upsert("", "node-2"))
	list("pods", namespaced,
		upsert(namespaced, "web-1", edge(ref("nodes", "", "node-1"), "runs_on", graphhistory.SenseForward)),
		upsert(namespaced, "web-2", edge(ref("nodes", "", "node-2"), "runs_on", graphhistory.SenseForward)),
		upsert(namespaced, "web-é", edge(ref("nodes", "", "node-2"), "runs_on", graphhistory.SenseInverse)))
	reference.Advance(1_000_000)
	require.NoError(t, reference.Update(population("pods", namespaced), []graphhistory.Upsert{upsert(namespaced, "web-1", edge(ref("nodes", "", "node-2"), "runs_on", graphhistory.SenseForward))}, nil))
	return reference
}

// referenceEnvelopes are the envelopes that the reference of the kit answers statements with, over an environment whose handle is translationEnvironment.
func referenceEnvelopes(t testing.TB) [][]byte {
	t.Helper()
	ctx := context.Background()
	reference := newReferenceOfEnvelopes(t)
	allow := []graphhistory.Population{
		{Environment: translationEnvironment, Type: "nodes", Scope: ""}, {Environment: translationEnvironment, Type: "pods", Scope: graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "shop"}})},
		{Environment: translationEnvironment, Type: "replicasets", Scope: ""},
	}
	var envelopes [][]byte
	for _, text := range []string{
		"MATCH (p:pods) RETURN p.name ORDER BY p.name", "MATCH (p:pods)-[r]->(n) RETURN p.name, r, n.name ORDER BY p.name", "MATCH (p:pods {name: 'web-1'}) RETURN p",
		"MATCH (p:pods {name: 'absent'}) RETURN count(*)", "MATCH (r:replicasets) RETURN r.name", "EXPLAIN MATCH (p:pods) RETURN p.name", "MATCH (p:pods)-[r]->(n) RETURN p, r, n ORDER BY p.name",
	} {
		result, err := reference.Statement(ctx, graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow})
		require.NoError(t, err, text)
		envelopes = append(envelopes, result.Envelope)
	}
	return envelopes
}

func TestTheNameOfAHandleIsNotInTheEnvelopeTheReferenceAnswers(t *testing.T) {
	for _, envelope := range referenceEnvelopes(t) {
		out, err := translated(t, envelope)
		require.NoError(t, err)
		_, err = ReadEnvelope(out)
		require.NoError(t, err)
		assert.NotContains(t, string(out), fmt.Sprintf("%q", translationEnvironment))
	}
}
