package graphquery

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The envelope of a statement is named in the caller's terms in one pass over its bytes. It replaced a translation that decoded every object of the envelope into maps of
// raw members, changed the references and wrote the maps again. That translation is kept here as it was, so that the two are held to the same answer on every envelope these
// tests make and on every one the fuzzing finds: what the new one writes is the bytes the old one wrote, and what it refuses is what the old one refused, with the one
// addition that the names of the members are exact (see [graphhistory.EnvelopeObject.MisspellsMember]): the new one refuses an object that names a member twice, where the old one
// chose between the two members at random, and an object that spells the name of a member that the host reads in another case, which the old one read as the name.

// oracleEnvelope is the translation that was replaced. connection names the connection of a reference, as the call did.
func oracleEnvelope(raw json.RawMessage, connection func(graphhistory.Ref) (string, error)) (json.RawMessage, error) {
	if oracleIsNull(raw) {
		return nil, envelopeBroken()
	}
	t := oracleTranslation{connection: connection, connections: make(map[graphhistory.Ref]string)}
	return t.envelope(raw)
}

type oracleTranslation struct {
	connection  func(graphhistory.Ref) (string, error)
	connections map[graphhistory.Ref]string
}

type oracleEnvelopeRef struct {
	Env   string `json:"env"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Name  string `json:"name"`
}

type oracleWindowRef struct {
	Connection string `json:"connection"`
	Kind       string `json:"kind"`
	Scope      string `json:"scope"`
	Name       string `json:"name"`
}

func (t *oracleTranslation) named(ref graphhistory.Ref) (string, error) {
	if known, ok := t.connections[ref]; ok {
		return known, nil
	}
	connection, err := t.connection(ref)
	if err != nil {
		return "", err
	}
	t.connections[ref] = connection
	return connection, nil
}

func (t *oracleTranslation) envelope(raw json.RawMessage) (json.RawMessage, error) {
	return oracleObject(raw, func(root map[string]json.RawMessage) error {
		for key := range root {
			if strings.EqualFold(key, "version") {
				delete(root, key)
			}
		}
		root["version"] = json.RawMessage(strconv.Itoa(StatementEnvelopeVersion))
		if err := oracleRewrite(root, "graph", func(graph json.RawMessage) (json.RawMessage, error) { return oracleObject(graph, t.graph) }); err != nil {
			return err
		}
		return oracleRewrite(root, "meta", func(meta json.RawMessage) (json.RawMessage, error) { return oracleObject(meta, t.meta) })
	})
}

func (t *oracleTranslation) graph(graph map[string]json.RawMessage) error {
	if err := oracleRewrite(graph, "nodes", func(nodes json.RawMessage) (json.RawMessage, error) {
		return oracleList(nodes, func(node json.RawMessage) (json.RawMessage, error) {
			return oracleObject(node, func(members map[string]json.RawMessage) error { return oracleRewrite(members, "ref", t.ref) })
		})
	}); err != nil {
		return err
	}
	return oracleRewrite(graph, "edges", func(edges json.RawMessage) (json.RawMessage, error) {
		return oracleList(edges, func(edge json.RawMessage) (json.RawMessage, error) {
			return oracleObject(edge, func(members map[string]json.RawMessage) error {
				if err := oracleRewrite(members, "src_ref", t.ref); err != nil {
					return err
				}
				return oracleRewrite(members, "dst_ref", t.ref)
			})
		})
	})
}

func (t *oracleTranslation) meta(meta map[string]json.RawMessage) error {
	return oracleRewrite(meta, "unobserved", func(populations json.RawMessage) (json.RawMessage, error) { return oracleList(populations, t.ref) })
}

func (t *oracleTranslation) ref(raw json.RawMessage) (json.RawMessage, error) {
	var ref oracleEnvelopeRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, envelopeBroken()
	}
	connection, err := t.named(graphhistory.Ref{Environment: graphhistory.Environment(ref.Env), Type: ref.Kind, Scope: ref.Scope, Name: ref.Name})
	if err != nil {
		return nil, err
	}
	return oracleEncode(oracleWindowRef{Connection: connection, Kind: ref.Kind, Scope: ref.Scope, Name: ref.Name})
}

func oracleRewrite(members map[string]json.RawMessage, name string, change func(json.RawMessage) (json.RawMessage, error)) error {
	var spellings []string
	for key := range members {
		if strings.EqualFold(key, name) {
			spellings = append(spellings, key)
		}
	}
	for _, key := range spellings {
		changed, err := change(members[key])
		if err != nil {
			return err
		}
		delete(members, key)
		members[name] = changed
	}
	return nil
}

func oracleObject(raw json.RawMessage, change func(map[string]json.RawMessage) error) (json.RawMessage, error) {
	if oracleIsNull(raw) {
		return raw, nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || members == nil {
		return nil, envelopeBroken()
	}
	if err := change(members); err != nil {
		return nil, err
	}
	return oracleEncode(members)
}

func oracleList(raw json.RawMessage, change func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	if oracleIsNull(raw) {
		return raw, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, envelopeBroken()
	}
	for i, item := range items {
		changed, err := change(item)
		if err != nil {
			return nil, err
		}
		items[i] = changed
	}
	return oracleEncode(items)
}

func oracleIsNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

func oracleEncode(value any) (json.RawMessage, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, envelopeBroken()
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

// translationEnvironment is the handle of the environment that the envelopes of these tests name: a connection of one plugin reaches it.
const translationEnvironment = "env-ref-1"

// translationReach is what a window reads of the connection c1 of the plugin kubernetes, which observes the types that the envelopes of these tests name in the environment of
// theirs. It is made once: a call of the translation holds it, and the allocations of the translation are the call's.
//
//nolint:gochecknoglobals // A value computed once, which the tests only read.
var translationReach = sync.OnceValue(func() access.Reach {
	return reachOfTypes(translationEnvironment, "nodes", "pods", "replicasets", "deployments", "k", "po")
})

// translationCall is the call that translates an envelope of the environment, and the connection that the old translation named a reference through. Both name the environment as c1,
// and refuse every other as one the connection no longer reaches.
func translationCall() (*call, func(graphhistory.Ref) (string, error)) {
	reach := translationReach()
	connection := func(ref graphhistory.Ref) (string, error) {
		// What the translation that was replaced named a reference by was its type in its environment, whatever its scope and its name.
		location, found := reach.Locate(graphhistory.Ref{Environment: ref.Environment, Type: ref.Type, Scope: "", Name: ""})
		if !found {
			return "", resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
		}
		return location.Route.Connection, nil
	}
	return &call{reach: reach}, connection
}

// breaksTheNameRule reports whether an object of the document that the translation reads (the envelope, its graph and its meta, their nodes, edges and populations, and the
// references in them) names a member twice, or names one that the host reads of the object in another case than the seam writes it.
func breaksTheNameRule(raw []byte) bool {
	walk := nameWalk{decoder: json.NewDecoder(bytes.NewReader(raw)), broken: false}
	walk.value(walkObject, graphhistory.EnvelopeRoot)
	return walk.broken
}

// nameWalk reads a document token by token, as the translation reads the objects that it reads, and notes an object that breaks the rule of the names.
type nameWalk struct {
	decoder *json.Decoder
	broken  bool
}

// walkKind says what the translation reads a member as.
type walkKind uint8

const (
	// walkSkipped is a member that the translation copies, whatever it is.
	walkSkipped walkKind = iota
	// walkObject is an object, or null, that the translation reads the members of.
	walkObject
	// walkList is a list, or null, of such objects.
	walkList
)

// walkOf says what the translation reads the member of an object of the role as, and the role of the objects it is.
func walkOf(role graphhistory.EnvelopeObject, name string) (walkKind, graphhistory.EnvelopeObject) {
	switch {
	case role == graphhistory.EnvelopeRoot && name == "graph":
		return walkObject, graphhistory.EnvelopeGraph
	case role == graphhistory.EnvelopeRoot && name == "meta":
		return walkObject, graphhistory.EnvelopeMeta
	case role == graphhistory.EnvelopeGraph && name == "nodes":
		return walkList, graphhistory.EnvelopeNode
	case role == graphhistory.EnvelopeGraph && name == "edges":
		return walkList, graphhistory.EnvelopeEdge
	case role == graphhistory.EnvelopeMeta && name == "unobserved":
		return walkList, graphhistory.EnvelopeRef
	case role == graphhistory.EnvelopeNode && name == "ref", role == graphhistory.EnvelopeEdge && (name == "src_ref" || name == "dst_ref"):
		return walkObject, graphhistory.EnvelopeRef
	}
	return walkSkipped, role
}

// value reads the next value as the kind says, and reports whether the document went on to be read.
func (w *nameWalk) value(kind walkKind, role graphhistory.EnvelopeObject) bool {
	token, err := w.decoder.Token()
	if err != nil {
		return false
	}
	switch {
	case token == json.Delim('{') && kind == walkObject:
		return w.object(role)
	case token == json.Delim('[') && kind == walkList:
		return w.list(role)
	case token == json.Delim('{') || token == json.Delim('['):
		return w.skip()
	}
	return true
}

// object reads the members of an object that the translation reads, after its opening.
func (w *nameWalk) object(role graphhistory.EnvelopeObject) bool {
	var seen []string
	for w.decoder.More() {
		token, err := w.decoder.Token()
		name, _ := token.(string)
		if err != nil {
			return false
		}
		if slices.Contains(seen, name) || role.MisspellsMember([]byte(name)) {
			w.broken = true
		}
		seen = append(seen, name)
		kind, inner := walkOf(role, name)
		if !w.value(kind, inner) {
			return false
		}
	}
	_, err := w.decoder.Token()
	return err == nil
}

// list reads the elements of a list of objects that the translation reads, after its opening.
func (w *nameWalk) list(role graphhistory.EnvelopeObject) bool {
	for w.decoder.More() {
		if !w.value(walkObject, role) {
			return false
		}
	}
	_, err := w.decoder.Token()
	return err == nil
}

// skip reads what is left of an object or a list that the translation copies, after its opening.
func (w *nameWalk) skip() bool {
	for depth := 1; depth > 0; {
		token, err := w.decoder.Token()
		if err != nil {
			return false
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
	return true
}

// requireSameTranslation holds the translation of a document to what the one that was replaced made of it.
func requireSameTranslation(t testing.TB, raw []byte) {
	t.Helper()
	c, connection := translationCall()
	got, err := c.envelopeOf(raw)
	want, wantErr := oracleEnvelope(raw, connection)
	shown := raw
	if len(shown) > 300 {
		shown = shown[:300]
	}
	if err == nil {
		require.NoError(t, wantErr, "the translation wrote %q for %q, which the one it replaced refused", got, shown)
		require.Equal(t, string(want), string(got), "the translation of %q", shown)
		return
	}
	if wantErr == nil {
		if resourcev2.ErrorCode(err) == "RESET_REQUIRED" {
			// The locator of the reach names no resource of a scope that is not a scope key, which the one that was replaced was never asked about.
			return
		}
		require.True(t, breaksTheNameRule(raw), "the translation refused %q, which the one it replaced wrote as %q: %v", shown, want, err)
	}
}

// translationEnvelopes are the envelopes that the reference of the kit answers statements with, over an environment whose handle is translationEnvironment.
func translationEnvelopes(t testing.TB) [][]byte {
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
	allow := []graphhistory.Population{population("nodes", ""), population("pods", namespaced), population("replicasets", "")}
	params, err := json.Marshal(map[string]string{"env": string(environment)})
	require.NoError(t, err)
	var envelopes [][]byte
	for _, text := range []string{
		"MATCH (p:pods {env: $env}) RETURN p.name ORDER BY p.name",
		"MATCH (p:pods {env: $env})-[r]->(n) RETURN p.name, r, n.name ORDER BY p.name",
		"MATCH (p:pods {env: $env, name: 'web-1'}) RETURN p",
		"MATCH (p:pods {env: $env, name: 'absent'}) RETURN count(*)",
		"MATCH (r:replicasets {env: $env}) RETURN r.name",
		"EXPLAIN MATCH (p:pods {env: $env}) RETURN p.name",
	} {
		result, statementErr := reference.Statement(ctx, graphhistory.StatementQuery{Text: text, Params: params, At: "", Links: false, Explain: false, MaxRows: 0, Allow: allow})
		require.NoError(t, statementErr, text)
		envelopes = append(envelopes, result.Envelope)
	}
	return envelopes
}

// translationWords are documents that exercise each member the translation reads, and each way a member may be written that it must read alike: in another case, in another order,
// with white space, with escapes, with members it does not know, with null in the place of what it expects, and with what it expects in the wrong kind of value.
func translationWords() []string {
	const (
		ref   = `{"env":"env-ref-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
		other = `{"env":"env-ref-2","kind":"pods","scope":"","name":"a"}`
	)
	documents := []string{
		`{}`, `{ }`, ` {"version":1} `, `{"version":7}`, `{"Version":1}`, `{"VERSION":"x"}`, `{"graph":null}`, `{"meta":null}`, `{"graph":{}}`, `{"meta":{}}`, `{"graph":{"nodes":null,"edges":null}}`,
		`{"version":1,"columns":[],"rows":[],"graph":{"nodes":[],"edges":[]},"meta":{"unobserved":[]}}`,
		`{"rows":[[{"string":"a"},{"int":3},{"node":0}]],"columns":[{"name":"n","type":"node"}],"version":1}`,
		`{"graph":{"nodes":[{"ref":` + ref + `,"id":"n0","labels":{"a":"b"},"withheld_labels":[],"valid_from":"2026-01-01T00:00:00.000000Z"}],"edges":[]}}`,
		`{"graph":{"nodes":[{"id":"n0","labels":{"a":"b"},"ref":` + ref + `}],"edges":[]}}`,
		`{"graph":{"nodes":[{"Ref":` + ref + `}]}}`, `{"graph":{"nodes":[{"REF":` + ref + `}]}}`, `{"GRAPH":{"NODES":[{"ReF":` + ref + `}],"EDGES":[]}}`,
		`{"graph":{"edges":[{"src_ref":` + ref + `,"dst_ref":` + ref + `,"type":"runs_on","sense":"forward","inverse":false}]}}`,
		`{"graph":{"edges":[{"SRC_REF":` + ref + `,"Dst_Ref":` + ref + `}]}}`, `{"graph":{"edges":[{"src_ref":null,"dst_ref":null}]}}`, `{"graph":{"edges":[{"src_ref":` + ref + `}]}}`,
		`{"graph":{"nodes":[{"ref":` + ref + `,"src_ref":` + other + `}]}}`, `{"graph":{"edges":[{"ref":` + other + `}]}}`,
		`{"meta":{"unobserved":[{"env":"env-ref-1","kind":"nodes","scope":""}],"live":true}}`, `{"meta":{"unobserved":[{"env":"env-ref-1","kind":"nodes","scope":"","name":"x"}]}}`,
		`{"meta":{"UNOBSERVED":[{"ENV":"env-ref-1","KIND":"nodes","SCOPE":"","NAME":""}]}}`, `{"meta":{"unobserved":[null]}}`, `{"meta":{"unobserved":null}}`, `{"meta":{"unobserved":{}}}`,
		`{"graph":{"nodes":[{"ref":` + other + `}]}}`, `{"graph":{"nodes":[{"ref":{"env":"","kind":"","scope":"","name":""}}]}}`, `{"graph":{"nodes":[{"ref":{}}]}}`, `{"graph":{"nodes":[{"ref":null}]}}`,
		`{"graph":{"nodes":[{"ref":{"name":"web-1","scope":"namespace=shop","kind":"pods","env":"env-ref-1"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"namespace=shop","name":"web-1","extra":{"a":[1,2,{"b":null}]},"env2":"x"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":null,"scope":null,"name":"x"}}]}}`, `{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":1,"name":"x"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","name":["x"]}}]}}`, `{"graph":{"nodes":[{"ref":"env-ref-1"}]}}`, `{"graph":{"nodes":[{"ref":3}]}}`, `{"graph":{"nodes":[{"ref":[]}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env\u002dref\u002d1","kind":"po\u0064s","scope":"","name":"\u0077eb"}}]}}`, `{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"a\"b\\c\/d\n\t\u0001"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"é世界😀"}}]}}`, "{\"graph\":{\"nodes\":[{\"ref\":{\"env\":\"env-ref-1\",\"kind\":\"pods\",\"scope\":\"\",\"name\":\"a\xffb\"}}]}}",
		"{\"graph\":{\"nodes\":[{\"ref\":{\"env\":\"env-ref-1\",\"kind\":\"pods\",\"scope\":\"\",\"name\":\"a\u2028b\u2029\"}}]}}", `{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"<a&b>"}}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"\ud800\u2028"}}]}}`,
		`{"graph":{"nodes":[{"ref":` + ref + `,"labels":{"é":"\u00e9","a b":"<>&","\u0061":"x"},"attrs":{"n":[1,-2.5e+3,0,true,false,null,"s"],"o":{"a":{"b":[]}}}}]}}`,
		"{\"graph\":{\"nodes\":[{\"ref\":" + ref + ",\"labels\":{\"a\":\"\xff\",\"b\":\"\u2028\",\"c\":\"\\u2028\",\"d\":\"\xe2\x80\"}}]}}",
		`{"rows":[[{"string":"<>&é\u00e9\/"}],[null]],"meta":{"notices":["a\u0000b"]}}`, `{"z":1,"a":2,"é":3,"B":4,"_":5,"~":6,"😀":7,"\u00e8":8}`,
		`{"graph":{"nodes":[` + `{"ref":` + ref + `}` + `,null,` + `{"ref":` + ref + `}]}}`, `{"graph":{"nodes":[3]}}`, `{"graph":{"nodes":["a"]}}`, `{"graph":{"nodes":{}}}`, `{"graph":{"nodes":3}}`, `{"graph":{"edges":[[]]}}`,
		`{"graph":3}`, `{"graph":"a"}`, `{"graph":[]}`, `{"meta":3}`, `{"meta":[]}`, `{"meta":"a"}`, `{"graph":{"nodes":[{"id":"a"}],"Nodes":[]}}`, `{"graph":{"nodes":[{"ref":` + ref + `,"REF":` + ref + `}]}}`,
		`{"graph":{"nodes":[{"ref":{"env":"env-ref-1","ENV":"env-ref-2","kind":"pods"}}]}}`, `{"version":1,"Version":2}`, `{"graph":{},"GRAPH":{}}`, `{"rows":[],"Rows":[]}`,
		`null`, `[]`, `3`, `"a"`, `true`, ``, ` `, `{`, `}`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`, `{"a":1,}`, `{"a":1}{}`, `{"a":1} x`, `{'a':1}`, "{\"a\":\"\x01\"}", `{"a":01}`, `{"a":-}`, `{"a":1.}`,
		`{"a":tru}`, `{"a":"\x"}`, `{"a":"\u12"}`, `{"a":[1,2,]}`, `{"a":1.5e}`, "\ufeff{}",
	}
	for _, inside := range []string{`"graph"`, `"meta"`, `"rows"`, `"columns"`, `"nodes"`, `"edges"`, `"ref"`, `"src_ref"`, `"unobserved"`} {
		// A cell of the rows that holds the handle of an environment the call reads says its connection, which the translation that was replaced never did: the rows of these
		// words name the other environment, whose handle the call knows nothing of.
		named := ref
		if inside == `"rows"` {
			named = other
		}
		for _, value := range []string{`null`, `0`, `-1.5e3`, `"s"`, `true`, `[]`, `{}`, `[{}]`, `[null]`, `[0]`, `{"a":1}`, `[` + named + `]`, named} {
			documents = append(documents,
				`{`+inside+`:`+value+`}`,
				`{"graph":{`+inside+`:`+value+`}}`,
				`{"graph":{"nodes":[{`+inside+`:`+value+`}]}}`,
				`{"graph":{"edges":[{`+inside+`:`+value+`}]}}`,
				`{"meta":{`+inside+`:`+value+`}}`,
			)
		}
	}
	return documents
}

func TestTheTranslationOfAnEnvelopeWritesWhatTheOneItReplacedWrote(t *testing.T) {
	var documents [][]byte
	for _, words := range translationWords() {
		documents = append(documents, []byte(words))
	}
	for _, envelope := range translationEnvelopes(t) {
		var indented bytes.Buffer
		require.NoError(t, json.Indent(&indented, envelope, "  ", "\t"))
		documents = append(documents, envelope, indented.Bytes())
	}
	for _, document := range documents {
		requireSameTranslation(t, document)
	}
}

func TestTheTranslationOfAnEnvelopeWritesWhatTheOneItReplacedWroteOnADocumentDamagedByOneByte(t *testing.T) {
	envelopes := translationEnvelopes(t)
	seeds := [][]byte{envelopes[1][:len(envelopes[1])/2], []byte(`{"version":1,"columns":[{"name":"n","type":"node"}],"rows":[[{"node":0},{"string":"a\u00e9\n"}]],` +
		`"graph":{"nodes":[{"id":"n0","ref":{"env":"env-ref-1","kind":"pods","scope":"","name":"a"},"labels":{"a":"b"},"valid_from":"2026-11-17T02:14:00.000000Z"}],` +
		`"edges":[{"id":"e0","src":"n0","dst":"n0","src_ref":{"env":"env-ref-1","kind":"k","scope":"","name":"a"},"dst_ref":{"env":"env-ref-1","kind":"k","scope":"","name":"é"},"valid_to":null}]},` +
		`"meta":{"unobserved":[{"env":"env-ref-1","kind":"nodes","scope":""}],"live":true,"n":-1.5e+3}}`)}
	damage := []byte(`{}[]",:\ 0e-+.tfnua/Ā` + "\n\x00\x01\x7f\xff\xe2")
	for _, seed := range seeds {
		step := 1
		if len(seed) > 1200 {
			step = len(seed)/1200 + 1
		}
		for at := 0; at < len(seed); at += step {
			requireSameTranslation(t, seed[:at])
			requireSameTranslation(t, append(append([]byte{}, seed[:at]...), seed[at+1:]...))
			for _, byteOf := range damage {
				requireSameTranslation(t, append(append(append([]byte{}, seed[:at]...), byteOf), seed[at:]...))
				requireSameTranslation(t, append(append(append([]byte{}, seed[:at]...), byteOf), seed[at+1:]...))
			}
		}
	}
}

func FuzzTheTranslationOfAnEnvelopeWritesWhatTheOneItReplacedWrote(f *testing.F) {
	for _, words := range translationWords() {
		f.Add([]byte(words))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		requireSameTranslation(t, raw)
	})
}

func deepValue(depth int) string { return strings.Repeat("[", depth) + strings.Repeat("]", depth) }

func TestTheTranslationOfAnEnvelopeRefusesWhatIsNestedDeeperThanTheHostReads(t *testing.T) {
	for _, depth := range []int{1, 100, 9_998, 9_999, 10_000, 10_001} {
		for _, document := range []string{
			`{"labels":` + deepValue(depth) + `}`,
			`{"rows":[[` + deepValue(depth) + `]]}`,
			`{"graph":{"nodes":[{"labels":` + deepValue(depth) + `}]}}`,
		} {
			requireSameTranslation(t, []byte(document))
		}
	}
	c, _ := translationCall()
	_, err := c.envelopeOf([]byte(`{"labels":` + deepValue(maxEnvelopeDepth) + `}`))
	require.Error(t, err, "the envelope holds one level and the labels ten thousand")
	_, err = c.envelopeOf([]byte(`{"labels":` + deepValue(maxEnvelopeDepth-1) + `}`))
	require.NoError(t, err)
}
