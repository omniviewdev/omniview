package graphhistory_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
)

// The scan of an envelope that holds the names of its members exact reads the envelope once, and copies none of it. It replaced a reading that decoded every object of the
// envelope again at each level it lay in, and copied every member it found. That reading is kept here, in the rule that the scan holds now, so that the two are held to the
// same verdict on every document that these tests make, and on every one that the fuzzing finds: an envelope is refused when an object of it that the host reads names a member twice,
// or names a member that the host reads in another case than the seam writes it. The words of the refusal are the same too, as far as a document breaks one rule: the order of
// two rules that one document breaks is the order it is written in.
//
// The names that the host reads of each object are written out here once more, from the fields of the structs it decodes the envelope into, and not taken from the scan.

// oracleBroken is answerBroken, as the reading that was replaced told it.
func oracleBroken(rule string) error {
	return fmt.Errorf("%w: %s", graphhistory.ErrStatementAnswer, rule)
}

// The names of the members that the host reads, of each object of the envelope.
//
//nolint:gochecknoglobals // Lists of names that nothing writes.
var (
	oracleRootNames   = []string{"version", "columns", "rows", "graph", "meta"}
	oracleColumnNames = []string{"name", "type"}
	oracleGraphNames  = []string{"nodes", "edges"}
	oracleMetaNames   = []string{"unobserved"}
	oracleInstants    = []string{"valid_from", "valid_to", "valid_from_gap", "valid_to_gap"}
	oracleNodeNames   = append([]string{"ref", "labels", "withheld_labels"}, oracleInstants...)
	oracleEdgeNames   = append([]string{"label", "inverse", "sense", "via", "src_ref", "dst_ref"}, oracleInstants...)
	oracleRefNames    = []string{"env", "kind", "scope", "name"}
	oracleViaNames    = []string{"kind", "value", "rule", "strength"}
)

// oracleExactEnvelope refuses an envelope that names a member of an object the host reads twice, or in another case than the seam writes it.
func oracleExactEnvelope(raw json.RawMessage, verified map[string]json.RawMessage) error {
	root, err := oracleMembers(raw, oracleRootNames)
	if err != nil {
		return err
	}
	// The three subtrees have independent rules. Only reuse a seed's verdict
	// when the entire member is byte-identical, never just its decoded value.
	if !bytes.Equal(root["columns"], verified["columns"]) {
		if err = oracleObjects(root["columns"], oracleColumnNames); err != nil {
			return err
		}
	}
	if !bytes.Equal(root["graph"], verified["graph"]) {
		if err = oracleGraph(root["graph"]); err != nil {
			return err
		}
	}
	if !bytes.Equal(root["meta"], verified["meta"]) {
		return oracleMeta(root["meta"])
	}
	return nil
}

func oracleGraph(raw json.RawMessage) error {
	if oracleAbsent(raw) {
		return nil
	}
	members, err := oracleMembers(raw, oracleGraphNames)
	if err != nil {
		return err
	}
	for _, list := range [...]struct {
		name string
		edge bool
	}{{"nodes", false}, {"edges", true}} {
		items, listErr := oracleList(members[list.name])
		if listErr != nil {
			return listErr
		}
		for _, item := range items {
			if err = oracleResource(item, list.edge); err != nil {
				return err
			}
		}
	}
	return nil
}

// oracleResource reads a node, or with edge an edge: the host reads the reference of a node, and the references and the via of an edge.
func oracleResource(raw json.RawMessage, edge bool) error {
	names, refs := oracleNodeNames, []string{"ref"}
	if edge {
		names, refs = oracleEdgeNames, []string{"src_ref", "dst_ref"}
	}
	fields, err := oracleMembers(raw, names)
	if err != nil {
		return err
	}
	for _, name := range refs {
		if value := fields[name]; !oracleAbsent(value) {
			if _, err = oracleMembers(value, oracleRefNames); err != nil {
				return err
			}
		}
	}
	if via := fields["via"]; edge && !oracleAbsent(via) {
		_, err = oracleMembers(via, oracleViaNames)
	}
	return err
}

func oracleMeta(raw json.RawMessage) error {
	if oracleAbsent(raw) {
		return nil
	}
	members, err := oracleMembers(raw, oracleMetaNames)
	if err != nil {
		return err
	}
	return oracleObjects(members["unobserved"], oracleRefNames)
}

// oracleObjects reads a list of objects that the host reads the names of the members of.
func oracleObjects(raw json.RawMessage, names []string) error {
	items, err := oracleList(raw)
	if err != nil {
		return err
	}
	for _, item := range items {
		if _, err = oracleMembers(item, names); err != nil {
			return err
		}
	}
	return nil
}

func oracleList(raw json.RawMessage) ([]json.RawMessage, error) {
	if oracleAbsent(raw) {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, oracleBroken("the envelope holds a member that is not the list this package describes")
	}
	return items, nil
}

func oracleAbsent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// oracleMembers reads the members of an object into a map, and refuses one that names a member twice, or names one of the names in another case.
func oracleMembers(raw json.RawMessage, known []string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, oracleBroken("the envelope is not the JSON object this package describes")
	}
	members := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		name, isName := token.(string)
		if err != nil || !isName {
			return nil, oracleBroken("the envelope is not the JSON object this package describes")
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return nil, oracleBroken("the envelope is not the JSON object this package describes")
		}
		if _, seen := members[name]; seen {
			return nil, oracleBroken("an object of the envelope names a member twice")
		}
		if oracleMisspelt(name, known) {
			return nil, oracleBroken("an object of the envelope spells the name of a member that the host reads in another way than the seam writes it")
		}
		members[name] = value
	}
	return members, nil
}

// oracleMisspelt reports whether a name is one of the names that the host reads in another case: the same without regard to case, and not the same.
func oracleMisspelt(name string, known []string) bool {
	return !slices.Contains(known, name) && slices.ContainsFunc(known, func(member string) bool { return strings.EqualFold(member, name) })
}

// requireSameVerdict holds the scan to what the reading that was replaced made of a document: the same acceptance, and, when both refuse a document that is JSON, the same rule.
func requireSameVerdict(t testing.TB, raw []byte, sameRule bool, verified map[string]json.RawMessage) {
	t.Helper()
	// Always exercise the scanner, even on malformed input. Both verdicts include
	// the same final JSON validity check, so neither can accept invalid JSON.
	is := graphhistory.ExactEnvelope(raw)
	if !json.Valid(raw) {
		return
	}
	was := oracleExactEnvelope(raw, verified)
	if (was == nil) != (is == nil) {
		t.Fatalf("the verdict on %.400q: it was %v, and is %v", raw, was, is)
	}
	if sameRule && was != nil && was.Error() != is.Error() {
		t.Fatalf("the rule that %.400q breaks: it was %v, and is %v", raw, was, is)
	}
}

// referenceEnvelopes are the envelopes that the reference of the kit answers statements with: a graph of nodes and edges, rows of every kind of cell, populations that were not observed,
// the plan of a statement and an answer with nothing in it.
func referenceEnvelopes(t testing.TB) [][]byte {
	t.Helper()
	ctx := context.Background()
	reference := graphhistorytest.NewReference()
	t.Cleanup(func() { _ = reference.Close(ctx) })
	environment, err := reference.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "estate", Strong: true, Exclusive: false}}, DisplayName: "estate",
	})
	require.NoError(t, err)
	population := func(kind string) graphhistory.Population {
		return graphhistory.Population{Environment: environment, Type: kind, Scope: ""}
	}
	ref := func(kind, name string) graphhistory.Ref {
		return graphhistory.Ref{Environment: environment, Type: kind, Scope: "", Name: name}
	}
	upsert := func(name string, edges ...graphhistory.Edge) graphhistory.Upsert {
		return graphhistory.Upsert{
			Scope: "", Name: name, Incarnation: "uid-" + name, Labels: map[string]string{"app": "web", "rev": "1"}, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "",
			Edges: edges, EdgeOrigins: []string{"test"},
		}
	}
	edge := func(target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Edge {
		return graphhistory.Edge{Relationship: relationship, Sense: sense, Label: "", Target: target, Origin: "test"}
	}
	list := func(kind string, upserts ...graphhistory.Upsert) {
		require.NoError(t, reference.BeginSnapshot(population(kind)))
		require.NoError(t, reference.SnapshotPart(population(kind), upserts))
		require.NoError(t, reference.EndSnapshot(population(kind), true))
	}
	list("nodes", upsert("node-1"), upsert("node-2"))
	list("pods", upsert("web-1", edge(ref("nodes", "node-1"), "runs_on", graphhistory.SenseForward)), upsert("web-2", edge(ref("nodes", "node-2"), "runs_on", graphhistory.SenseForward)))
	reference.Advance(1_000_000)
	require.NoError(t, reference.Update(population("pods"), []graphhistory.Upsert{upsert("web-1", edge(ref("nodes", "node-2"), "runs_on", graphhistory.SenseForward))}, nil))
	allow := []graphhistory.Population{population("nodes"), population("pods")}
	var envelopes [][]byte
	for _, text := range []string{
		"MATCH (p:pods) RETURN p.name ORDER BY p.name",
		"MATCH (p:pods)-[r]->(n) RETURN p.name, r, n.name ORDER BY p.name",
		"MATCH (p:pods {scope: '', name: 'web-1'}) RETURN p",
		"MATCH (p:pods {scope: '', name: 'absent'}) RETURN count(*)",
		"EXPLAIN MATCH (p:pods) RETURN p.name",
	} {
		result, statementErr := reference.Statement(ctx, graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow})
		require.NoError(t, statementErr, text)
		require.NoError(t, result.ValidateWithin(allow), text)
		envelopes = append(envelopes, result.Envelope)
	}
	return envelopes
}

// pretty writes an envelope with white space between its tokens, as an implementation that indents its answer writes it.
func pretty(t testing.TB, raw []byte) []byte {
	t.Helper()
	var indented bytes.Buffer
	require.NoError(t, json.Indent(&indented, raw, "  ", "\t"))
	return indented.Bytes()
}

// exactWords are the documents that break one rule each, written out: a member named twice or in another spelling than it is read under in each object the host reads, an object or a list that is none,
// a member that is spelt with an escape, and the instants of a node or an edge in another spelling.
func exactWords() []string {
	const (
		ref  = `{"env":"e","kind":"pods","scope":"","name":"a"}`
		node = `{"ref":` + ref + `}`
	)
	enclosed := func(inside string) string {
		return `{"version":1,"columns":[],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{}` + inside + `}`
	}
	documents := []string{
		`{"version":1,"columns":[],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{}}`,
		`{}`, `{ }`, ` {} `, "\n{\t}\r\n",
		`{"graph":{"nodes":[` + node + `],"edges":[]},"graph":{}}`,
		`{"graph":{},"GRAPH":{}}`, `{"Graph":{"nodes":[],"Nodes":[]}}`, `{"gra\u0070h":{},"graph":{}}`, `{"\u0067raph":{}, "G\u0052APH": {}}`,
		`{"ſ":1,"s":2}`, `{"K":1,"k":2}`, `{"K":1,"\u212a":2}`, `{"é":1,"É":2}`, `{"é":1,"\u00e9":2}`, `{"\ud800":1,"\ud801":2}`, "{\"\xff\":1,\"\xfe\":2}",
		`{"columns":[{"name":"a","NAME":"b"}]}`, `{"columns":[{"name":"a"},{"name":"b","type":"c"}]}`, `{"columns":[null]}`, `{"columns":[1]}`, `{"columns":["a"]}`, `{"columns":[[]]}`,
		`{"columns":3}`, `{"columns":"a"}`, `{"columns":{}}`, `{"columns":true}`, `{"columns":null}`, `{"Columns":3}`, `{"columns":[],"Columns":[]}`, `{"columns":[3,`, `{"columns":[3`,
		`{"graph":3}`, `{"graph":"a"}`, `{"graph":[]}`, `{"graph":true}`, `{"graph":null}`, `{"graph":{"nodes":3}}`, `{"graph":{"nodes":{}}}`, `{"graph":{"nodes":"a"}}`, `{"graph":{"nodes":null,"edges":null}}`,
		`{"graph":{"nodes":[null]}}`, `{"graph":{"nodes":[3]}}`, `{"graph":{"nodes":[[]]}}`, `{"graph":{"edges":[{}]}}`, `{"graph":{"edges":[{"id":1,"ID":2}]}}`, `{"graph":{"nodes":[{"id":1,"id":2}]}}`,
		`{"graph":{"nodes":[` + node + `,` + node + `],"edges":[{"src_ref":` + ref + `,"dst_ref":` + ref + `}]}}`,
		`{"graph":{"nodes":[{"ref":3}]}}`, `{"graph":{"nodes":[{"ref":"a"}]}}`, `{"graph":{"nodes":[{"ref":[]}]}}`, `{"graph":{"nodes":[{"ref":null}]}}`, `{"graph":{"nodes":[{"ref":{}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"a","ENV":"b"}}]}}`, `{"graph":{"nodes":[{"ref":{"env":"a","kind":"b"},"REF":{}}]}}`, `{"graph":{"nodes":[{"Ref":{"env":"a","env":"b"}}]}}`,
		`{"graph":{"edges":[{"src_ref":3}]}}`, `{"graph":{"edges":[{"dst_ref":[]}]}}`, `{"graph":{"edges":[{"via":"a"}]}}`, `{"graph":{"edges":[{"via":{"kind":"a","Kind":"b"}}]}}`, `{"graph":{"edges":[{"via":null}]}}`,
		`{"graph":{"nodes":[{"valid_from":"a","VALID_FROM":"b"}]}}`, `{"graph":{"nodes":[{"Valid_From":"a"}]}}`, `{"graph":{"nodes":[{"VALID_TO":"a"}]}}`, `{"graph":{"edges":[{"valid_from_GAP":"a"}]}}`,
		`{"graph":{"edges":[{"Valid_To_Gap":"a"}]}}`, `{"graph":{"nodes":[{"valid_from":"a","valid_to":"b","valid_from_gap":"c","valid_to_gap":"d"}]}}`, `{"graph":{"nodes":[{"valid\u005ffrom":"a"}]}}`,
		`{"graph":{"nodes":[{"VALID\u005ffrom":"a"}]}}`, `{"graph":{"nodes":[{"valid_fro\u006d":"a"}]}}`, `{"graph":{"nodes":[{"valid_from ":"a"}]}}`, `{"graph":{"nodes":[{"valıd_from":"a"}]}}`,
		`{"meta":3}`, `{"meta":[]}`, `{"meta":"a"}`, `{"meta":null}`, `{"meta":{"unobserved":3}}`, `{"meta":{"unobserved":{}}}`, `{"meta":{"unobserved":[null]}}`, `{"meta":{"unobserved":[3]}}`,
		`{"meta":{"unobserved":[{"env":"a","ENV":"b"}]}}`, `{"meta":{"unobserved":[],"UNOBSERVED":[]}}`, `{"meta":{"Unobserved":3}}`, `{"meta":{"unobserved":[{"env":"a"},{"env":"b"}]}}`,
		`{"rows":[[{"string":"a","STRING":"b"}]],"labels":{"a":1,"A":2}}`, `{"graph":{"nodes":[{"labels":{"App":"a","app":"b"}}]}}`,
		`{"version":1,"version":1}`, `{"version":1,"Version":1}`,
		`{"Graph":{"nodes":[],"edges":[]}}`, `{"GRAPH":{"nodes":[` + node + `]}}`, `{"graph":{"edgeſ":[]}}`, `{"graph":{"edge\u017f":[]}}`, `{"graph":{"Nodes":[` + node + `]}}`,
		`{"graph":{"nodes":[{"ref":` + ref + `,"VALID_TO":"a"}]}}`, `{"graph":{"edges":[{"via":{"kind":"a","KIND":"b"}}]}}`, `{"graph":{"edges":[{"via":{"kind":"a","\u212aind":"b"}}]}}`,
		`{"graph":{"edges":[{"VIA":{"kind":"a"}}]}}`, `{"graph":{"edges":[{"SRC_REF":` + ref + `}]}}`, `{"graph":{"nodes":[{"Ref":` + ref + `}]}}`, `{"graph":{"edges":[{"label":"a","Label":"b"}]}}`,
		`{"columns":[{"Name":"a"}]}`, `{"columns":[{"TYPE":"a"}]}`, `{"meta":{"Unobserved":[]}}`, `{"meta":{"unobserved":[{"Kind":"a"}]}}`, `{"meta":{"unobserved":[{"\u017fcope":"a"}]}}`,
		`{"graph":{"nodes":[{"ID":1,"id":2}]}}`, `{"graph":{"nodes":[{"attrs":{"A":1,"a":2}}]}}`, `{"graph":{"nodes":[{"ref":` + ref + `,"REF2":1}]}}`, `{"graph":{"edges":[{"via":{"Other":1,"other":2}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"a","env":"b"}}]}}`, `{"graph":{"nodes":[{"ref":` + ref + `,"ref":` + ref + `}]}}`, `{"columns":[{"name":"a","name":"b"}]}`,
		`{"graph":{"nodes":[{"valid_from":"a"}],"nodes":[]}}`, `{"graph":{"edges":[{"via":{"kind":"a"},"via":{"kind":"b"}}]}}`,
		`[]`, `null`, `3`, `"a"`, `true`, ``, ` `, `{`, `}`, `{"`, `{"a`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`, `{"a":1,}`, `{,}`, `{"a" 1}`, `{"a":1 "b":2}`, `{"a":1}{}`, `{"a":1} x`, `{"a":1}  `, `{'a':1}`,
		`{"a":01}`, `{"a":-}`, `{"a":1.}`, `{"a":.5}`, `{"a":1e}`, `{"a":1e+}`, `{"a":-0}`, `{"a":0.0e-0}`, `{"a":1E5}`, `{"a":tru}`, `{"a":nul}`, `{"a":trueee}`, `{"a":nullx}`, `{"a":NaN}`, `{"a":+1}`,
		`{"a":"\x"}`, `{"a":"\u12"}`, `{"a":"\u12g4"}`, `{"a":"\uD800"}`, `{"a":"\/\b\f\n\r\t\"\\"}`, "{\"a\":\"\x01\"}", "{\"a\":\"\x1f\"}", "{\"a\":\"\x7f\"}", "{\"a\":\"\xff\"}", "{\"a\":\"\u2028\"}", `{"a":"é"}`,
		`{"a":"unterminated}`, `{"a":"\`, `{"a":"\u`, `{"a":"\u00`, `{"a":"\u0041`, "{\"a\x01\":1}", "{\"a\":1,\"b\":[1,2,{\"c\":[]},3]}", `{"a":[1,2,3,]}`, `{"a":[,1]}`, `{"a":[1 2]}`, `{"a":[[[[[[]]]]]]}`,
		"\ufeff{}", "{\"a\":1}\x00", "{\x00}", `{"a":{"b":{"c":{"d":{}}}}}`, `{"a":1}` + strings.Repeat(" ", 10),
		enclosed(``), enclosed(`,"extra":{"a":[1,2,3]}`), enclosed(`,"labels":{"a":"b"}`),
	}
	for _, inside := range []string{`"columns"`, `"graph"`, `"meta"`, `"rows"`, `"version"`, `"nodes"`, `"edges"`, `"ref"`, `"unobserved"`} {
		for _, value := range []string{`null`, `0`, `-1.5e3`, `"s"`, `true`, `false`, `[]`, `{}`, `[{}]`, `[null]`, `[0]`, `[[]]`, `{"a":1}`, `{"a":1,"A":2}`, `[{"a":1,"A":2}]`} {
			documents = append(documents,
				`{`+inside+`:`+value+`}`,
				`{"graph":{`+inside+`:`+value+`}}`,
				`{"graph":{"nodes":[{`+inside+`:`+value+`}]}}`,
				`{"graph":{"edges":[{`+inside+`:`+value+`}]}}`,
				`{"meta":{`+inside+`:`+value+`}}`,
				`{"columns":[{`+inside+`:`+value+`}]}`,
				`{"graph":{"nodes":[{"ref":{`+inside+`:`+value+`}}]}}`,
				`{"graph":{"edges":[{"via":{`+inside+`:`+value+`}}]}}`,
			)
		}
	}
	return documents
}

// deepArrays is an array nested depth deep.
func deepArrays(depth int) string { return strings.Repeat("[", depth) + strings.Repeat("]", depth) }

func TestTheScanOfAnEnvelopeGivesTheVerdictOfTheReadingItReplaced(t *testing.T) {
	var documents [][]byte
	for _, words := range exactWords() {
		documents = append(documents, []byte(words))
	}
	for _, envelope := range referenceEnvelopes(t) {
		documents = append(documents, envelope, pretty(t, envelope))
	}
	for _, document := range []map[string]any{envelope(), withinEnvelope(t)} {
		encoded, err := json.Marshal(document)
		require.NoError(t, err)
		documents = append(documents, encoded, pretty(t, encoded))
	}
	for _, document := range documents {
		requireSameVerdict(t, document, true, nil)
	}
}

func TestTheScanOfAnEnvelopeGivesTheVerdictOfTheReadingItReplacedOnADocumentDamagedByOneByte(t *testing.T) {
	var seeds [][]byte
	seeds = append(seeds, referenceEnvelopes(t)[:2]...)
	seeds = append(seeds, []byte(`{"version":1,"columns":[{"name":"n","type":"node"}],"rows":[[{"node":0},{"string":"a\u00e9\n"}]],`+
		`"graph":{"nodes":[{"id":"n0","ref":{"env":"e","kind":"pods","scope":"","name":"a"},"labels":{"a":"b"},"valid_from":"2026-11-17T02:14:00.000000Z"}],`+
		`"edges":[{"id":"e0","src":"n0","dst":"n0","src_ref":{"env":"e","kind":"k","scope":"","name":"a"},"via":{"kind":"k"},"valid_to":null}]},`+
		`"meta":{"unobserved":[{"env":"e","kind":"nodes","scope":""}],"live":true,"n":-1.5e+3}}`))
	damage := []byte(`{}[]",:\ 0e-+.tfnua/Ā` + "\n\x00\x01\x7f\xff")
	for _, seed := range seeds {
		require.NoError(t, oracleExactEnvelope(seed, nil))
		verified, err := oracleMembers(seed, oracleRootNames)
		require.NoError(t, err)
		step := 1
		if len(seed) > 1500 {
			step = len(seed)/1500 + 1
		}
		inserted := make([]byte, len(seed)+1)
		replaced := slices.Clone(seed)
		for at := 0; at < len(seed); at += step {
			requireSameVerdict(t, seed[:at], false, verified)
			copy(inserted, seed[:at])
			copy(inserted[at:], seed[at+1:])
			requireSameVerdict(t, inserted[:len(seed)-1], false, verified)
			copy(inserted[at+1:], seed[at:])
			for _, byteOf := range damage {
				inserted[at], replaced[at] = byteOf, byteOf
				requireSameVerdict(t, inserted, false, verified)
				requireSameVerdict(t, replaced, false, verified)
			}
			replaced[at] = seed[at]
		}
	}
}

func TestTheScanOfAnEnvelopeRefusesWhatIsNestedDeeperThanTheHostReads(t *testing.T) {
	for _, depth := range []int{1, 2, 100, 9_998, 9_999, 10_000, 10_001, 20_000} {
		for _, document := range []string{
			`{"labels":` + deepArrays(depth) + `}`,
			`{"graph":{"nodes":[{"labels":` + deepArrays(depth) + `}]}}`,
			`{"columns":[{"name":` + deepArrays(depth) + `}]}`,
			`{"a":` + strings.Repeat(`{"a":`, depth) + `1` + strings.Repeat(`}`, depth) + `}`,
		} {
			requireSameVerdict(t, []byte(document), true, nil)
		}
	}
	envelope := `{"labels":` + deepArrays(10_000) + `}`
	require.Error(t, graphhistory.ExactEnvelope([]byte(envelope)), "the root holds one level, so that a document of 10,001 levels is too deep")
	envelope = `{"labels":` + deepArrays(9_999) + `}`
	require.NoError(t, graphhistory.ExactEnvelope([]byte(envelope)))
}

func FuzzTheScanOfAnEnvelopeGivesTheVerdictOfTheReadingItReplaced(f *testing.F) {
	for _, words := range exactWords() {
		f.Add([]byte(words))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		requireSameVerdict(t, raw, false, nil)
	})
}

// The scan holds every byte of a document to the grammar of JSON that encoding/json holds it to, so that a document it lets pass is one the host decodes next.
func FuzzTheScanOfAnEnvelopeReadsJSONAsEncodingJSONDoes(f *testing.F) {
	for _, words := range exactWords() {
		f.Add([]byte(words))
	}
	for _, text := range []string{`0`, `-0`, `1.5e+10`, `"a"`, `"\u00e9"`, `[]`, `[1,2]`, `{"a":[{"b":null}]}`, `true`, `false`, `null`, `"\ud83d\ude00"`, "\"\xe2\x80\xa8\"", ` [ 1 , 2 ] `} {
		f.Add([]byte(text))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		require.Equal(t, json.Valid(raw), graphhistory.ScansJSON(raw), "%q", raw)
	})
}
