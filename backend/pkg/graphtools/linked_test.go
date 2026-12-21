package graphtools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// structuredOf is a member of an answer as the JSON that it was read from, with its members in the order of their names.
func structuredOf(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

// asString reads a member of an answer that is a string.
func asString(t *testing.T, value any) string {
	t.Helper()
	text, ok := value.(string)
	require.True(t, ok, "not a string: %v", value)
	return text
}

// namesOf are the names of the resources that one start of a linked answer lists, in order.
func namesOf(t *testing.T, root any) []string {
	t.Helper()
	var names []string
	for _, end := range asList(t, asObject(t, root)["linked"]) {
		names = append(names, asString(t, asObject(t, end)["name"]))
	}
	return names
}

// Each start answers in its place: the resources it is related to, with the relationship, and how many there are in all. A start that was never recorded is found: false with an exact zero. A
// resource whose name is a credential is not listed, and the answer says that entries were withheld.
func TestLinkedListsWhatEachStartIsRelatedTo(t *testing.T) {
	w := newWorld(t, false)
	read := answer(t, w.call("linked", map[string]any{
		"targets": []targetArg{resourceArg("replicasets", "rs-1", ""), resourceArg("nodes", "node-1", ""), podArg("web-0"), podArg("ghost")}, "kinds": []string{"pods"},
	}))
	roots := asList(t, read["roots"])
	require.Len(t, roots, 4, "one entry for each start, in the order they were named")
	set, node, pod, ghost := asObject(t, roots[0]), asObject(t, roots[1]), asObject(t, roots[2]), asObject(t, roots[3])
	require.Equal(t, true, set["found"])
	require.Equal(t, []string{"web-0", "web-1", "web-2"}, namesOf(t, set))
	require.Equal(t, map[string]any{"n": float64(4), "at_least": false}, set["count"], "the count holds the pod that is not listed because its name is a credential")
	require.Equal(t, []string{"web-0", "web-1"}, namesOf(t, node))
	for _, end := range asList(t, set["linked"]) {
		require.Equal(t, 1, asNumber(t, asObject(t, end)["depth"]), "the set reads to its pods")
		require.Equal(t, "owns", asObject(t, end)["relationship"])
	}
	for _, end := range asList(t, node["linked"]) {
		require.Equal(t, -1, asNumber(t, asObject(t, end)["depth"]), "the pods read to their node")
		require.Equal(t, "runs_on", asObject(t, end)["relationship"])
	}
	require.Equal(t, true, pod["found"])
	require.Empty(t, pod["linked"], "a pod is related to no pod")
	require.Equal(t, false, ghost["found"])
	require.Equal(t, map[string]any{"n": float64(0), "at_least": false}, ghost["count"])
	require.Equal(t, "Some entries were withheld.", asObject(t, read["coverage"])["note"])
	require.NotContains(t, quoted(w.call("linked", map[string]any{"targets": []targetArg{resourceArg("replicasets", "rs-1", "")}, "kinds": []string{"pods"}})), credentialName)
}

// A start that cannot be found, one that was never recorded, and one that names another object than the recorded one are answered alike, and the same as a resource of a type the session may not read.
func TestLinkedAnswersAStartThatIsNotFoundAsOneThatWasNeverRecorded(t *testing.T) {
	w := newWorld(t, true)
	ask := func(start targetArg) map[string]any {
		return answer(t, w.call("linked", map[string]any{"targets": []targetArg{start}, "kinds": []string{"pods", "secrets"}}))
	}
	never := ask(podArg("ghost"))["roots"]
	require.Equal(t, false, asObject(t, asList(t, never)[0])["found"])
	for _, field := range []string{"provider", "authority", "incarnation"} {
		stale := podArg("web-1")
		switch field {
		case "provider":
			stale.Reference.Address.Provider = "former-provider"
		case "authority":
			stale.Reference.Address.Authority = "former-authority"
		case "incarnation":
			stale.Reference.Incarnation = new("former-incarnation")
		}
		require.Equal(t, never, ask(stale)["roots"], field)
	}
	// What the session may not read is never a link: web-1 mounts a secret, which is not listed and not counted.
	mounted := asList(t, ask(podArg("web-1"))["roots"])
	require.Equal(t, true, asObject(t, mounted[0])["found"])
	require.NotContains(t, quoted(w.call("linked", map[string]any{"targets": []targetArg{podArg("web-1")}, "kinds": []string{"secrets"}})), "token")
}

// The starts are of one connection, from one to fifty of them, and what is wrong with a call is told before anything is read or asked of the session.
func TestLinkedRefusesWhatNoReadWouldAccept(t *testing.T) {
	w := newWorld(t, false)
	many := make([]targetArg, graphquery.MaxLinkedRoots+1)
	for i := range many {
		many[i] = podArg("web-0")
	}
	elsewhere := podArg("web-1")
	elsewhere.ConnectionID = absent
	blocked := podArg("web-1")
	blocked.ConnectionID = hidden
	cases := map[string]map[string]any{
		"no start":                               {"targets": []targetArg{}, "kinds": []string{"pods"}},
		"more than fifty starts":                 {"targets": many, "kinds": []string{"pods"}},
		"no kind":                                {"targets": []targetArg{podArg("web-0")}, "kinds": []string{}},
		"two connections, one gone":              {"targets": []targetArg{podArg("web-0"), elsewhere}, "kinds": []string{"pods"}},
		"two connections, one not the session's": {"targets": []targetArg{podArg("web-0"), blocked}, "kinds": []string{"pods"}},
		"a fact that is no name":                 {"targets": []targetArg{podArg("web-0")}, "kinds": []string{"pods"}, "attributes": []string{"ZZTOP-1"}},
		"a start that is no one":                 {"targets": []map[string]any{{"plugin": "kubernetes", "connection_id": readable, "reference": map[string]any{}}}, "kinds": []string{"pods"}},
	}
	replies := make(map[string]string)
	for name, arguments := range cases {
		reply := w.call("linked", arguments)
		require.True(t, reply.IsError, name)
		require.Equal(t, "INVALID_REQUEST", reply.ErrorCode, name)
		require.NotContains(t, quoted(reply), "ZZTOP", name)
		require.NotContains(t, quoted(reply), hidden, name)
		require.NotContains(t, quoted(reply), absent, name)
		replies[name] = quoted(reply)
	}
	require.Equal(t, replies["two connections, one gone"], replies["two connections, one not the session's"], "a connection the session may not read is not told from one that does not exist")
	require.Zero(t, w.reader.reached())
}

// A resource that two starts share is listed for each of them, and a reply that cannot hold every listed resource keeps the first of each start in turn, says how many it left out of each, and still
// counts what is linked in all.
func TestALargeLinkedAnswerIsCutByWholeEntriesAndSaysSo(t *testing.T) {
	w := newWorld(t, false)
	w.addCrowd(graphquery.MaxNeighbourhoodNodes, 4)
	starts := make([]targetArg, 20)
	for i := range starts {
		starts[i] = resourceArg("replicasets", "rs-big", "")
	}
	reply := w.call("linked", map[string]any{"targets": starts, "kinds": []string{"pods"}, "per_root": graphquery.MaxLinkedPerRoot})
	read := answer(t, reply)
	require.LessOrEqual(t, len(quoted(reply)), agentout.DefaultResponseBytes)
	roots := asList(t, read["roots"])
	require.Len(t, roots, len(starts))
	left, listed := 0, 0
	for _, root := range roots {
		entry := asObject(t, root)
		require.NotEmpty(t, entry["linked"], "no start is cut to nothing while another keeps entries")
		require.GreaterOrEqual(t, asNumber(t, asObject(t, entry["count"])["n"]), graphquery.MaxLinkedPerRoot, "the count is not cut with the list")
		listed += len(asList(t, entry["linked"]))
		left += asNumber(t, entry["omitted"])
	}
	require.Equal(t, len(starts)*graphquery.MaxLinkedPerRoot, listed+left, "every resource the hub listed is either shown or counted as left out")
	require.Equal(t, left, asNumber(t, asObject(t, read["omitted"])["linked"]))
	require.Equal(t, structured(t, reply), quoted(reply), "the text is the structured content: the relay quotes it")
}

// A fact is data: a tag that would end the envelope does not, a credential in it is removed, only the facts named are in the answer, and one that nothing holds is not there, never null.
func TestFactsAreTheOnesNamedAndAreMadeSafe(t *testing.T) {
	w := newWorld(t, false)
	set := resourceArg("replicasets", "rs-1", "")
	factsOfPods := func(read map[string]any) map[string]string {
		facts := make(map[string]string)
		for _, n := range asList(t, read["nodes"]) {
			entry := asObject(t, n)
			if attributes, has := entry["attributes"]; has {
				encoded := structuredOf(t, attributes)
				facts[asString(t, entry["name"])] = encoded
			}
		}
		return facts
	}
	named := answer(t, w.call("neighbourhood", map[string]any{"target": set, "down": 1, "up": 0, "attributes": []string{"phase", "restarts", "nothing"}}))
	require.Equal(t, map[string]string{"web-0": `{"phase":"Running","restarts":2}`, "web-1": `{"phase":"Running","restarts":0}`, "web-2": `{"phase":"Pending","restarts":1}`}, factsOfPods(named))
	require.Empty(t, factsOfPods(answer(t, w.call("neighbourhood", map[string]any{"target": set, "down": 1, "up": 0}))), "no fact that was not asked for")

	hostile := w.call("neighbourhood", map[string]any{"target": set, "down": 1, "up": 0, "attributes": []string{"note", "owner"}})
	text := quoted(hostile)
	require.NotContains(t, text, credentialName)
	require.NotContains(t, text, "</omniview-data>", "the family's text holds no tag that could end the envelope the relay puts it in")
	require.Equal(t, "Some entries were withheld.", asObject(t, answer(t, hostile)["coverage"])["note"])

	versions := asList(t, answer(t, w.call("history", map[string]any{"target": podArg("web-0"), "attributes": []string{"phase"}}))["versions"])
	require.NotEmpty(t, versions)
	for _, v := range versions {
		require.JSONEq(t, `{"phase":"Running"}`, structuredOf(t, asObject(t, v)["attributes"]))
	}
	for _, v := range asList(t, answer(t, w.call("history", map[string]any{"target": podArg("web-0")}))["versions"]) {
		require.NotContains(t, asObject(t, v), "attributes", "the hub returns every recorded fact of a version when none is named, and an agent is told of none it did not name")
	}
	matches := asList(t, answer(t, w.call("find", map[string]any{"connections": connectionsArg(readable), "type": "pods", "name": "web-1", "attributes": []string{"phase"}}))["matches"])
	require.Len(t, matches, 1)
	require.JSONEq(t, `{"phase":"Running"}`, structuredOf(t, asObject(t, matches[0])["attributes"]))
	linked := asList(t, answer(t, w.call("linked", map[string]any{"targets": []targetArg{set}, "kinds": []string{"pods"}, "attributes": []string{"phase"}}))["roots"])
	for _, end := range asList(t, asObject(t, linked[0])["linked"]) {
		require.Contains(t, asObject(t, end), "attributes")
	}
}

func TestAgentFactsAndCountsCheckEncodedText(t *testing.T) {
	for _, hidden := range []string{
		"Bearer+opaque", "Bearer%20secret", "100% Bearer%20secret", "Bearer%2520opaque", "Be%E2%80%AEarer%20opaque", "password%253Dopaque",
		"env-ref-12", "env%252Dref%252D12", "env-\u202eref-12", "01951986-a66c-%25669b7-982a-42540a93b542",
		"%2525252541KIAIOSFODNN7EXAMPLE",
	} {
		t.Run(hidden, func(t *testing.T) {
			m := newMapper()
			raw := structuredOf(t, map[string]any{"details": []any{hidden, map[string]string{hidden: "private"}}})
			facts := string(m.facts(json.RawMessage(raw)))
			require.NotContains(t, facts, hidden)
			require.NotContains(t, facts, "opaque")
			require.NotContains(t, facts, "secret")
			require.NotContains(t, facts, "private")
			require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)

			m = newMapper()
			groups := m.counts(&graphquery.Counts{
				ByRelationship: []graphquery.RelationshipCount{{Relationship: hidden, Type: hidden}},
				ByAttribute:    []graphquery.AttributeCount{{Value: json.RawMessage(structuredOf(t, hidden))}},
			})
			counts := structuredOf(t, groups)
			require.NotContains(t, counts, hidden)
			require.NotContains(t, counts, "opaque")
			require.NotContains(t, counts, "secret")
			require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)
		})
	}
	safe := `{"note":"two%20words","id":"01951986-a66c-79b7-982a-42540a93b542","restarts":9007199254740993}`
	got := string(newMapper().facts(json.RawMessage(safe)))
	require.JSONEq(t, safe, got)
	require.Contains(t, got, `"restarts":9007199254740993`, "JSONEq rounds both numbers to float64")
}

func TestFactPercentagesAreNotEscapes(t *testing.T) {
	m := newMapper()
	const data = `{"complete":"100%","rate":"50% of total","request":"10%25"}`
	require.JSONEq(t, data, string(m.value(json.RawMessage(data))))
	for _, value := range []string{"a+b 100%", "x%2Fy 10%", "10% x%252Fy", "50% %badges+%!"} {
		require.Equal(t, value, m.text(value))
		require.True(t, m.reads(value), "an unchanged name must not hide its resource")
	}
	require.Empty(t, m.page(graphquery.Page{}).Coverage.Note)
}

func TestSensitiveFactNamesWithholdTheirWholeValue(t *testing.T) {
	m := newMapper()
	facts := m.facts(json.RawMessage(`{"password":"opaque","detail":[{"apiKey":{"nested":"private"},"coo\u202ekie":34,"to%256ben":["hidden"],"tokenizer":true}]}`))
	require.JSONEq(t, `{"detail":[{"tokenizer":true}]}`, string(facts))
	require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)
}

func TestSensitiveCountByIsRefusedBeforeReading(t *testing.T) {
	w := newWorld(t, false)
	for _, key := range []string{"password", "clientSecret", "privateKey", "to\u202eken", "coo%256bie"} {
		reply := w.call("neighbourhood", map[string]any{"target": podArg("web-0"), "count_by": key})
		require.Equal(t, "INVALID_REQUEST: The arguments are not the ones this tool takes.", quoted(reply))
		require.Equal(t, sdkaction.OutcomeFailed, reply.Outcome)
	}
	require.Zero(t, w.reader.reached())
}

func TestFactNameCollisionsWithholdEveryMember(t *testing.T) {
	m := newMapper()
	facts := m.facts(json.RawMessage(`{"detail":{"phase":1,"pha\u202ese":2,"phas\u0001e":3,"ready":true}}`))
	require.JSONEq(t, `{"detail":{"ready":true}}`, string(facts))
	require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)
}

func TestCountGroupsMergeAfterRedactionWithoutLosingMissingValues(t *testing.T) {
	m := newMapper()
	groups := m.counts(&graphquery.Counts{ByAttribute: []graphquery.AttributeCount{
		{Value: json.RawMessage(`"AKIAIOSFODNN7EXAMPLE"`), Count: graphquery.Count{N: 2}},
		{Value: json.RawMessage(`"Running"`), Count: graphquery.Count{N: 1}},
		{Value: json.RawMessage(`"AKIAIOSFODNN7EXAMPL1"`), Count: graphquery.Count{N: 3, AtLeast: true}},
		{Count: graphquery.Count{N: 4}},
	}})
	require.JSONEq(t, `[
		{"value":"[REDACTED]","count":{"n":5,"at_least":true}},
		{"value":"Running","count":{"n":1,"at_least":false}},
		{"count":{"n":4,"at_least":false}}
	]`, structuredOf(t, groups.ByAttribute))
	require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)
}

func TestCountGroupsWithTheSameCleanLabelJoinTheWithheldGroup(t *testing.T) {
	m := newMapper()
	groups := m.counts(&graphquery.Counts{ByAttribute: []graphquery.AttributeCount{
		{Value: json.RawMessage(`"Runn\u202eing"`), Count: graphquery.Count{N: 2}},
		{Value: json.RawMessage(`"env-ref-1"`), Count: graphquery.Count{N: 4}},
		{Value: json.RawMessage(`"Running"`), Count: graphquery.Count{N: 3}},
		{Value: json.RawMessage(`"Running\u0001"`), Count: graphquery.Count{N: 1}},
	}})
	require.JSONEq(t, `[{"value":"[REDACTED]","count":{"n":10,"at_least":false}}]`, structuredOf(t, groups.ByAttribute))
	require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)
}

func TestCountGroupsDoNotDistinguishWithheldMembers(t *testing.T) {
	m := newMapper()
	groups := m.counts(&graphquery.Counts{
		ByRelationship: []graphquery.RelationshipCount{
			{Relationship: "owns", Type: "env-ref-1", Direction: graphquery.CountDown, Count: graphquery.Count{N: 2}},
			{Relationship: "owns", Type: "env-ref-2", Direction: graphquery.CountDown, Count: graphquery.Count{N: 1, AtLeast: true}},
			{Relationship: "owns", Type: "env-ref-2", Direction: graphquery.CountUp, Count: graphquery.Count{N: 1}},
		},
		ByAttribute: []graphquery.AttributeCount{
			{Value: json.RawMessage(`{"password":"one"}`), Count: graphquery.Count{N: 2}},
			{Value: json.RawMessage(`{"password":"two"}`), Count: graphquery.Count{N: 2}},
		},
	})
	require.Len(t, groups.ByRelationship, 2)
	require.Equal(t, count{N: 3, AtLeast: true}, groups.ByRelationship[0].Count)
	require.Equal(t, "up", groups.ByRelationship[1].Direction)
	require.JSONEq(t, `[{"value":"[REDACTED]","count":{"n":4,"at_least":false}}]`, structuredOf(t, groups.ByAttribute))
	require.Equal(t, withheldNote, m.page(graphquery.Page{}).Coverage.Note)
}

// resultCostOf is what an answer costs in the result of a call: its JSON, in both copies (see [agentout.BodyCost]).
func resultCostOf(t *testing.T, value any) int {
	t.Helper()
	return agentout.BodyCost([]byte(structuredOf(t, value)))
}

// One byte short of a reply with two listed entries and an omission. The first
// entry of an optional list must pay for the field as well as its own contents.
func TestOptionalListsFitTheCutReply(t *testing.T) {
	t.Run("by_attribute", func(t *testing.T) {
		first := attributeCount{Value: json.RawMessage(`"Running"`), Count: count{N: 1}}
		nodes := []node{{Depth: 0}, {Depth: 1}, {Depth: 2}}
		two := &neighbourhoodResult{
			Nodes: nodes[:2], Edges: []edge{}, Counts: &counts{ByRelationship: []relationshipCount{}, ByAttribute: []attributeCount{first}},
			Omitted: omitted{listNodes: 1, listValues: 1},
		}
		budget := resultCostOf(t, two) - 1
		two.Nodes = nodes
		two.Counts.ByAttribute = append(two.Counts.ByAttribute, attributeCount{Value: json.RawMessage(`"` + strings.Repeat("x", budget/2) + `"`)})
		two.cut(budget)
		require.LessOrEqual(t, resultCostOf(t, two), budget)
		require.Equal(t, nodes[:1], two.Nodes)
		require.Equal(t, []attributeCount{first}, two.Counts.ByAttribute)
		require.Equal(t, omitted{listNodes: 2, listValues: 1}, two.Omitted)
	})
	t.Run("runs", func(t *testing.T) {
		runs := []changeRun{{RunID: "first"}, {RunID: "second"}, {RunID: "third"}}
		diff := &diffResult{Nodes: []nodeChange{}, Edges: []edgeChange{}, Runs: runs[:2], Omitted: omitted{listRuns: 1}}
		budget := resultCostOf(t, diff) - 1
		diff.Runs = runs
		diff.cut(budget)
		require.LessOrEqual(t, resultCostOf(t, diff), budget)
		require.Equal(t, runs[:1], diff.Runs)
		require.Equal(t, omitted{listRuns: 2}, diff.Omitted)

		window := &changesResult{Nodes: []nodeChange{}, Edges: []edgeChange{}, Runs: runs}
		window.cut(budget)
		require.LessOrEqual(t, resultCostOf(t, window), budget)
		require.Equal(t, runs[:1], window.Runs)
		require.Equal(t, omitted{listRuns: 2}, window.Omitted)
	})
}

// The first hop of a resource is counted and never listed, whatever the walk reached, and counted by the value of a fact when one is named. A count by a fact alone is a count.
func TestTheFirstHopIsCountedAndNotCutByTheWalk(t *testing.T) {
	w := newWorld(t, false)
	set := resourceArg("replicasets", "rs-1", "")
	read := answer(t, w.call("neighbourhood", map[string]any{"target": set, "down": 0, "up": 0, "count_by": "phase"}))
	require.Len(t, asList(t, read["nodes"]), 1, "the walk went nowhere and the count did not")
	counted := asObject(t, read["counts"])
	require.Equal(t, map[string]any{"n": float64(4), "at_least": false}, counted["total"])
	groups := asList(t, counted["by_relationship"])
	require.Len(t, groups, 1)
	group := asObject(t, groups[0])
	require.Equal(t, "owns", group["relationship"])
	require.Equal(t, "pods", group["type"])
	require.Equal(t, "down", group["direction"])
	require.Equal(t, map[string]any{"n": float64(4), "at_least": false}, group["count"])
	byValue := make(map[string]int)
	for _, v := range asList(t, counted["by_attribute"]) {
		entry := asObject(t, v)
		value, _ := entry["value"].(string)
		byValue[value] += asNumber(t, asObject(t, entry["count"])["n"])
	}
	require.Equal(t, map[string]int{"Running": 2, "Pending": 1, "": 1}, byValue, "the pod that holds no phase is counted without a value")
	require.NotContains(t, answer(t, w.call("neighbourhood", map[string]any{"target": set, "down": 0, "up": 0})), "counts")
	plain := answer(t, w.call("neighbourhood", map[string]any{"target": set, "down": 0, "up": 0, "counts": true}))
	require.NotContains(t, asObject(t, plain["counts"]), "by_attribute")
}

// A find that counts and a history that counts answer numbers and name the reason when there is none, and take nothing that a count cannot use.
func TestCountModesAnswerNumbers(t *testing.T) {
	w := newWorld(t, false)
	rows := asList(t, answer(t, w.call("find", map[string]any{"connections": connectionsArg(readable), "count": map[string]any{"types": []string{"pods", "nodes", "secrets", "pods"}}}))["counts"])
	require.Len(t, rows, 3, "a type named twice is counted once")
	for _, r := range rows {
		row := asObject(t, r)
		require.Equal(t, "kubernetes", row["plugin"])
		require.Equal(t, readable, row["connection_id"])
		switch row["type"] {
		case "pods":
			require.Equal(t, map[string]any{"n": float64(4), "at_least": false}, row["count"])
		case "nodes":
			require.Equal(t, map[string]any{"n": float64(1), "at_least": false}, row["count"])
		case "secrets":
			require.NotContains(t, row, "count", "a type that the connection does not record is not counted as zero")
			require.NotEmpty(t, row["reason"])
		default:
			require.FailNow(t, "a row that was not asked for", "%v", row)
		}
	}
	versions := answer(t, w.call("history", map[string]any{"target": podArg("web-0"), "count": true}))
	require.Equal(t, map[string]any{"n": float64(4), "at_least": false}, versions["count"])
	require.NotContains(t, versions, "versions")
	require.NotContains(t, versions, "cursor")

	for name, c := range map[string]probe{
		"a count of types with a type":    {"find", map[string]any{"connections": connectionsArg(readable), "type": "pods", "count": map[string]any{"types": []string{"pods"}}}},
		"a count of types with facts":     {"find", map[string]any{"connections": connectionsArg(readable), "attributes": []string{"phase"}, "count": map[string]any{"types": []string{"pods"}}}},
		"a count of types with no types":  {"find", map[string]any{"connections": connectionsArg(readable), "count": map[string]any{"types": []string{}}}},
		"a count with removed resources":  {"find", map[string]any{"connections": connectionsArg(readable), "include_removed": true, "count": map[string]any{"types": []string{"pods"}}}},
		"a count of versions with a page": {"history", map[string]any{"target": podArg("web-0"), "count": true, "limit": 2}},
		"a count of versions with facts":  {"history", map[string]any{"target": podArg("web-0"), "count": true, "attributes": []string{"phase"}}},
	} {
		reply := w.call(c.verb, c.arguments)
		require.True(t, reply.IsError, name)
		require.Equal(t, "INVALID_REQUEST", reply.ErrorCode, name)
		require.Equal(t, sdkaction.OutcomeFailed, reply.Outcome, name)
	}
}

// A find that counts says, as a find that lists does, whether its numbers are those of the recorded history or of a current read of a connection that the history holds nothing of.
func TestAFindThatCountsSaysWhereItsNumbersCameFrom(t *testing.T) {
	source := &switchingFinder{recording: true, listed: map[string]int{"pods": 7}}
	relay := &switchable{}
	relay.allow(access.Key{Plugin: "kubernetes", Connection: readable})
	w := newWorldWith(t, false, func(context.Context, string, access.Location) error { return nil }, relay, func(config *graphquery.Config) {
		config.Gate, config.Live = source, source
	})
	args := map[string]any{"connections": connectionsArg(readable), "count": map[string]any{"types": []string{"pods"}}}
	countOfPods := func(read map[string]any) any {
		rows := asList(t, read["counts"])
		require.Len(t, rows, 1)
		return asObject(t, rows[0])["count"]
	}

	stored := answer(t, w.call("find", args))
	require.Equal(t, "stored", stored["origin"])
	require.Equal(t, map[string]any{"n": float64(4), "at_least": false}, countOfPods(stored))

	source.recording = false
	current := answer(t, w.call("find", args))
	require.Equal(t, "live", current["origin"])
	require.Equal(t, map[string]any{"n": float64(7), "at_least": false}, countOfPods(current))
}

// The fixture holds a relationship that the session may not read, into a pod that it may. Asked with the population of the secrets in its reach, the history lists the secret as linked to the pod; the
// tools are not, and say nothing of it: it is not linked to the pod, and it is in no count of what is one step from it.
func TestAHolderThatTheSessionMayNotReadIsNeitherLinkedNorCounted(t *testing.T) {
	w := newWorld(t, true)
	allow := []graphhistory.Population{population(w.env, "nodes"), population(w.env, "replicasets"), population(w.env, "pods"), population(w.env, "secrets")}
	held, err := w.ref.Linked(context.Background(), graphhistory.LinkedQuery{Roots: []graphhistory.Ref{podRef(w.env, "web-0")}, Kinds: []string{"secrets"}, Allow: allow})
	require.NoError(t, err)
	require.Len(t, held.Roots[0].Nodes, 1, "the history holds the secret that holds a relationship into the pod")

	roots := asList(t, answer(t, w.call("linked", map[string]any{"targets": []targetArg{podArg("web-0")}, "kinds": []string{"secrets", "replicasets", "nodes"}}))["roots"])
	require.ElementsMatch(t, []string{"node-1", "rs-1"}, namesOf(t, roots[0]))
	require.Equal(t, map[string]any{"n": float64(2), "at_least": false}, asObject(t, roots[0])["count"])

	counted := asObject(t, answer(t, w.call("neighbourhood", map[string]any{"target": podArg("web-0"), "up": 2, "down": 2, "counts": true}))["counts"])
	require.Equal(t, map[string]any{"n": float64(2), "at_least": false}, counted["total"])
	for _, g := range asList(t, counted["by_relationship"]) {
		require.NotEqual(t, "secrets", asObject(t, g)["type"])
	}
}

// A session that cannot be shown to read every resource of a population is told no exact count of what the population holds, whatever it holds: what a start is linked to is counted as at least what
// was listed, the first hop of a resource is not counted, and a type is not counted. Nothing hidden decides it, so the answers are the same with and without what the session may not read.
func TestAReaderOfAPopulationInPartIsToldNoExactCount(t *testing.T) {
	partial := func(withOutside bool) *world {
		agents := accesstest.NewAgents(session, access.Key{Plugin: "kubernetes", Connection: readable})
		return newWorldWith(t, withOutside, func(context.Context, string, access.Location) error { return nil }, agents, func(config *graphquery.Config) {
			config.WholePopulation = func(context.Context, string, access.Location) bool { return false }
		})
	}
	without, with := partial(false), partial(true)
	calls := []probe{
		{"linked", map[string]any{
			"targets": []targetArg{resourceArg("replicasets", "rs-1", ""), resourceArg("nodes", "node-1", ""), podArg("web-0"), podArg("ghost")}, "kinds": []string{"pods", "nodes", "replicasets", "secrets"},
		}},
		{"neighbourhood", map[string]any{"target": podArg("web-0"), "up": 1, "down": 1, "counts": true, "count_by": "phase"}},
		{"find", map[string]any{"connections": connectionsArg(readable), "count": map[string]any{"types": []string{"pods", "nodes", "secrets"}}}},
	}
	for name, w := range map[string]*world{"without what it may not read": without, "with it": with} {
		t.Run(name, func(t *testing.T) {
			for _, root := range asList(t, answer(t, w.call(calls[0].verb, calls[0].arguments))["roots"]) {
				entry := asObject(t, root)
				if entry["found"] == true {
					require.Equal(t, true, asObject(t, entry["count"])["at_least"], "%v", entry)
				} else {
					require.Equal(t, map[string]any{"n": float64(0), "at_least": false}, entry["count"], "a start that is not there has no population to count")
				}
			}
			counted := asObject(t, answer(t, w.call(calls[1].verb, calls[1].arguments))["counts"])
			require.Equal(t, "notCounted", counted["reason"])
			require.NotContains(t, counted, "total")
			require.NotContains(t, counted, "by_attribute")
			require.Empty(t, counted["by_relationship"])
			rows := asList(t, answer(t, w.call(calls[2].verb, calls[2].arguments))["counts"])
			require.Len(t, rows, 3)
			for _, r := range rows {
				row := asObject(t, r)
				require.NotContains(t, row, "count", "%v", row)
				require.NotEmpty(t, row["reason"], "%v", row)
			}
		})
	}
	for _, c := range calls {
		require.Equal(t, masked(quoted(without.call(c.verb, c.arguments))), masked(quoted(with.call(c.verb, c.arguments))), c.verb)
	}
}

func TestLinkedCountsAdmittedMembersOfTheFirstHundredBeforeTheRequestedCut(t *testing.T) {
	agents := accesstest.NewAgents(session, access.Key{Plugin: "kubernetes", Connection: readable})
	admit := func(_ context.Context, _ string, location access.Location) error {
		a := location.Reference.Address
		if a.Type == "pods" && a.ID != "big-001" && a.ID != "big-003" && a.ID != "big-100" {
			return resourcev2.NewError("FORBIDDEN", "not a visible member")
		}
		return nil
	}
	w := newWorldWith(t, false, admit, agents, func(config *graphquery.Config) {
		config.WholePopulation = func(context.Context, string, access.Location) bool { return false }
	})
	w.addCrowd(graphquery.MaxLinkedPerRoot+1, 4)
	// big-100 is readable but beyond the history's list cap. Neither it nor
	// the rejected members contribute to the lower bound or the nodes mark.
	for _, limit := range []int{1, 2} {
		read := answer(t, w.call("linked", map[string]any{
			"targets": []targetArg{resourceArg("replicasets", "rs-big", "")}, "kinds": []string{"pods"}, "per_root": limit,
		}))
		root := asObject(t, asList(t, read["roots"])[0])
		require.Equal(t, []string{"big-001", "big-003"}[:limit], namesOf(t, root))
		require.Equal(t, map[string]any{"n": float64(2), "at_least": true}, root["count"])
		require.NotContains(t, read, "settled")
		causes := []any{}
		if limit == 1 {
			causes = append(causes, "nodes")
		}
		require.Equal(t, map[string]any{"truncated": limit == 1, "causes": causes}, read["truncation"])
	}
}

// recordEdgeFacts records the first pod again, with the relationship to its node holding facts: the path a resource is mounted at, in the way of such a fact. The pod is as it was in every other way.
func (w *world) recordEdgeFacts(facts string) {
	w.t.Helper()
	scope := defaultScope()
	set := graphhistory.Ref{Environment: w.env, Type: "replicasets", Scope: scope, Name: "rs-1"}
	node := graphhistory.Ref{Environment: w.env, Type: "nodes", Scope: "", Name: "node-1"}
	runsOn := edgeOf(node, "runs_on", graphhistory.SenseForward)
	runsOn.Attributes = json.RawMessage(facts)
	w.ref.Advance(time.Second)
	require.NoError(w.t, w.ref.Update(population(w.env, "pods"), []graphhistory.Upsert{upsertOf(scope, "web-0", "5", "uid-web-0", edgeOf(set, "owns", graphhistory.SenseInverse), runsOn)}, nil))
}

// The facts that are recorded with an edge are the hub's to tell, and no tool of the family tells them to an agent: an edge is its relationship, its sense and its origin.
func TestNoToolTellsTheFactsOfAnEdge(t *testing.T) {
	w := newWorld(t, true)
	const facts = `{"mode":"direct","weight":3}`
	w.recordEdgeFacts(facts)

	// The hub holds the facts and gives them to a read that returns the edge, or the test would prove nothing.
	admitted, err := w.family.boundary.Admit(agent(), graphquery.OperationLinked, invocation.Target{Provider: "kubernetes", Connection: readable})
	require.NoError(t, err)
	request, _ := invocation.FromContext(admitted)
	node := resourceArg("nodes", "node-1", "").hub()
	read, err := w.hub.Linked(admitted, request.Principal(), graphquery.LinkedRequest{
		Target: graphquery.Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: readable}}, Roots: []resourcev2.ResourceReference{*node.Reference}, Types: []string{"pods"},
	})
	require.NoError(t, err)
	told := make([]string, 0, len(read.Roots[0].Edges))
	for _, edge := range read.Roots[0].Edges {
		told = append(told, string(edge.Attributes))
	}
	require.Contains(t, told, facts)

	for _, p := range []probe{
		{"linked", map[string]any{"targets": []targetArg{resourceArg("nodes", "node-1", "")}, "kinds": []string{"pods"}}},
		{"neighbourhood", map[string]any{"target": podArg("web-0"), "up": 2, "down": 2}},
		{"path", map[string]any{"from": podArg("web-0"), "to": podArg("web-1"), "hops": 2}},
		{"explain", map[string]any{"a": podArg("web-0"), "b": podArg("web-1"), "hops": 2}},
		{"diff", map[string]any{"target": podArg("web-0"), "from": rfc3339(graphquery.Instant(w.began))}},
		{"changes", map[string]any{"target": podArg("web-0")}},
	} {
		text := quoted(w.call(p.verb, p.arguments))
		for _, left := range []string{`"mode"`, `"direct"`, `"weight"`, `"attributes"`} {
			require.NotContains(t, text, left, p.verb)
		}
	}
}

// Each tool is admitted for the one operation of the hub that it reads through, and for no other. The changes tool alone adds the operation of a watch, for its follows. No tool is admitted for the
// dependents of a resource, the linked tool is the only one admitted for a linked list, and the statement tool is the only one admitted for a statement.
func TestEachToolIsAdmittedForItsOwnOperationAndOnlyChangesFollows(t *testing.T) {
	operations := map[string][]string{
		"neighbourhood": {graphquery.OperationNeighbourhood},
		"linked":        {graphquery.OperationLinked},
		"path":          {graphquery.OperationPath},
		"explain":       {graphquery.OperationExplain},
		"diff":          {graphquery.OperationDiff},
		"changes":       {graphquery.OperationChanges, graphquery.OperationWatch},
		"history":       {graphquery.OperationHistory},
		"find":          {graphquery.OperationFind},
		"catalog":       {graphquery.OperationCatalog},
		"coverage":      {graphquery.OperationCoverage},
		"statement":     {graphquery.OperationStatement},
		"action_runs":   {graphquery.OperationActionRuns},
	}
	w := newWorld(t, false)
	require.Len(t, w.family.Tools(), len(operations))
	for _, s := range specs() {
		require.Equal(t, operations[s.verb], w.tool(s.verb).NativeOperations, s.verb)
	}
}

// The new arguments tell nothing that the others do not: no handle of an environment, nothing of a type the session may not read, no label of a session that ran an action, no credential, and no tag
// that would end the envelope of data.
func TestTheNewArgumentsTellNothingOfWhatIsHidden(t *testing.T) {
	w := newWorld(t, true)
	everything := []targetArg{resourceArg("replicasets", "rs-1", ""), resourceArg("nodes", "node-1", ""), podArg("web-0"), podArg("web-1"), podArg("web-2"), podArg("ghost")}
	facts := []string{"phase", "restarts", "replicas", "note", "owner"}
	for _, p := range []probe{
		{"neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "up": 1, "down": 2, "attributes": facts, "counts": true, "count_by": "owner"}},
		{"neighbourhood", map[string]any{"target": podArg("web-0"), "up": 2, "down": 2, "attributes": facts, "count_by": "note"}},
		{"history", map[string]any{"target": podArg("web-2"), "attributes": facts}},
		{"history", map[string]any{"target": podArg("web-0"), "count": true}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods", "attributes": facts}},
		{"find", map[string]any{"connections": connectionsArg(readable), "count": map[string]any{"types": []string{"pods", "nodes", "replicasets"}}}},
		{"linked", map[string]any{"targets": everything, "kinds": []string{"pods", "nodes", "replicasets", "secrets"}, "attributes": facts, "per_root": graphquery.MaxLinkedPerRoot}},
	} {
		reply := w.call(p.verb, p.arguments)
		require.False(t, reply.IsError, quoted(reply))
		text := quoted(reply)
		for _, hiddenThing := range []string{handleOwn, handleOther, string(w.env), string(w.other), "token", "secrets", "db-0", credentialName, "a1b2c3d4"} {
			require.NotContains(t, text, hiddenThing, p.verb)
		}
		require.NotContains(t, text, "</omniview-data>", "the family's text holds no tag that could end the envelope the relay puts it in: %s", p.verb)
	}
}
