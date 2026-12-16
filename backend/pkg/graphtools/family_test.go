package graphtools

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// requireClosed holds every object of a schema to be closed: a member that the schema does not name is refused, so that an agent can not send what the tool does not read.
func requireClosed(t *testing.T, id string, raw []byte) {
	t.Helper()
	var schema any
	require.NoError(t, json.Unmarshal(raw, &schema))
	var walk func(path string, node any)
	walk = func(path string, node any) {
		object, isObject := node.(map[string]any)
		if !isObject {
			return
		}
		if properties, has := object["properties"].(map[string]any); has {
			require.Equal(t, false, object["additionalProperties"], "%s%s is open", id, path)
			for key, child := range properties {
				walk(path+"."+key, child)
			}
		}
		if items, has := object["items"]; has {
			walk(path+"[]", items)
		}
	}
	walk("", schema)
}

// The tools an agent is offered, by id and name, with what each says of itself and the schema of what it takes: pinned, as they are what an agent reads before it calls anything.
func TestTheFamilyOffersItsReadTools(t *testing.T) {
	w := newWorld(t, false)
	require.Len(t, w.family.Tools(), len(specs()))
	require.Equal(t, ident.HostPlugin, w.family.ID())
	require.ElementsMatch(t, []string{
		graphquery.OperationNeighbourhood, graphquery.OperationHistory, graphquery.OperationActionRuns, graphquery.OperationFind, graphquery.OperationPath,
		graphquery.OperationExplain, graphquery.OperationDiff, graphquery.OperationCoverage, graphquery.OperationCatalog,
	}, w.family.Operations())
	type listed struct {
		ID          string          `json:"id"`
		MCPName     string          `json:"mcp_name"`
		Label       string          `json:"label"`
		Description string          `json:"description"`
		Params      json.RawMessage `json:"params"`
	}
	var names []listed
	ids := make(map[string]bool)
	for i, s := range specs() {
		d := w.family.tools[i].Descriptor
		hostID := ident.HostActionID{Area: area, Verb: s.verb, Major: major}
		require.Equal(t, hostID.String(), d.ID)
		require.False(t, ids[d.ID], "%s is twice in the family", d.ID)
		ids[d.ID] = true
		require.Equal(t, sdkaction.EffectRead, d.Effect, d.ID)
		require.Equal(t, sdkaction.ScopePlugin, d.Scope, d.ID)
		require.True(t, d.Idempotent, d.ID)
		require.Nil(t, d.OutputSchema, d.ID)
		first, _, _ := strings.Cut(d.Description, ". ")
		require.LessOrEqual(t, len(first), 160, d.ID)
		params, err := json.Marshal(d.ParamsSchema)
		require.NoError(t, err)
		requireClosed(t, d.ID, params)
		// The host knows no plugin by name: what it says of its tools holds for every plugin.
		for _, plugin := range []string{"kubernetes", "aws", "gcp", "azure", "docker", "helm", "terraform", "github", "postgres"} {
			require.NotContains(t, strings.ToLower(d.Label+" "+d.Description+" "+string(params)), plugin, d.ID)
		}
		names = append(names, listed{ID: d.ID, MCPName: hostID.MCPName(), Label: d.Label, Description: d.Description, Params: params})
	}
	encoded, err := json.MarshalIndent(names, "", "  ")
	require.NoError(t, err)
	requireGolden(t, "listing.golden", string(encoded))
}

// probe is one call of a tool that the fixture answers.
type probe struct {
	verb      string
	arguments map[string]any
}

func (w *world) probes() []probe {
	return []probe{
		{"neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "up": 1, "down": 1}},
		{"path", map[string]any{"from": podArg("web-0"), "to": podArg("web-1"), "hops": 2}},
		{"explain", map[string]any{"a": podArg("web-0"), "b": podArg("web-1"), "hops": 2}},
		{"diff", map[string]any{"target": podArg("web-0"), "from": rfc3339(graphquery.Instant(w.began))}},
		{"history", map[string]any{"target": podArg("web-0")}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods"}},
		{"catalog", map[string]any{"connections": connectionsArg(readable)}},
		{"coverage", map[string]any{"connections": connectionsArg(readable), "types": []string{"pods"}}},
		{"action_runs", map[string]any{"target": podArg("web-0")}},
	}
}

// Each tool answers the fixture as pinned: the text an agent reads, byte for byte, with the same JSON as structured content. A relationship into a type the session may not read, and a
// resource that is named as a credential is, are not in any of them, and no handle of an environment is.
func TestEachToolAnswersTheFixtureAsPinned(t *testing.T) {
	w := newWorld(t, true)
	for _, p := range w.probes() {
		t.Run(p.verb, func(t *testing.T) {
			reply := w.call(p.verb, p.arguments)
			require.False(t, reply.IsError, quoted(reply))
			require.Equal(t, sdkaction.OutcomeSucceeded, reply.Outcome)
			source := agentout.Source{Plugin: ident.HostPlugin, Kind: "graph." + p.verb, Connection: ""}
			require.Equal(t, agentout.Quote(source, structured(t, reply)), quoted(reply))
			text := quoted(reply)
			for _, hiddenThing := range []string{handleOwn, handleOther, string(w.env), string(w.other), "token", "secrets", "db-0", credentialName, "a1b2c3d4"} {
				require.NotContains(t, text, hiddenThing, p.verb)
			}
			requireGolden(t, p.verb+".golden", masked(text))
		})
	}
}

// A connection that the session may not read is refused as one that does not exist, in the same words, before anything is read, whichever end of the call it is.
func TestAHiddenConnectionIsRefusedAsAnAbsentOne(t *testing.T) {
	w := newWorld(t, false)
	for _, verb := range []string{"find", "catalog", "coverage"} {
		with := func(id string) actions.MCPHostResult {
			arguments := map[string]any{"connections": connectionsArg(id)}
			switch verb {
			case "find":
				arguments["type"] = "pods"
			case "coverage":
				arguments["types"] = []string{"pods"}
			}
			return w.call(verb, arguments)
		}
		foreign, missing := with(hidden), with(absent)
		require.True(t, foreign.IsError, verb)
		require.Equal(t, quoted(missing), quoted(foreign), verb)
		require.Equal(t, missing.ErrorCode, foreign.ErrorCode, verb)
		require.Equal(t, sdkaction.OutcomeDenied, foreign.Outcome, verb)
	}
	remote, ghost := podArg("db-0"), podArg("ghost")
	remote.ConnectionID, ghost.ConnectionID = hidden, absent
	for _, arguments := range []map[string]any{
		{"target": remote}, {"target": ghost},
	} {
		for _, verb := range []string{"history", "neighbourhood", "action_runs"} {
			require.True(t, w.call(verb, arguments).IsError, verb)
		}
	}
	foreign, missing := w.call("history", map[string]any{"target": remote}), w.call("history", map[string]any{"target": ghost})
	require.Equal(t, quoted(missing), quoted(foreign))
	for _, verb := range []string{"path", "explain"} {
		ends := map[string]any{"from": podArg("web-0"), "to": remote}
		if verb == "explain" {
			ends = map[string]any{"a": podArg("web-0"), "b": remote}
		}
		reply := w.call(verb, ends)
		require.True(t, reply.IsError, verb)
		require.Equal(t, sdkaction.OutcomeDenied, reply.Outcome, verb)
	}
	require.Zero(t, w.reader.reached(), "a call the session may not make read nothing")
}

// A later connection that the session may not read is left out and named as one it may not read, the same for one that does not exist, and nothing else of it is in the answer.
func TestALaterHiddenConnectionIsLeftOutAndNamed(t *testing.T) {
	w := newWorld(t, false)
	with := func(second string) string {
		reply := w.call("find", map[string]any{"connections": connectionsArg(readable, second), "type": "pods"})
		require.False(t, reply.IsError, quoted(reply))
		return quoted(reply)
	}
	foreign, missing := with(hidden), with(absent)
	require.Contains(t, foreign, "notPermitted")
	require.NotContains(t, foreign, "db-0")
	require.Equal(t, strings.ReplaceAll(missing, absent, hidden), foreign)
}

// What the session may not read changes nothing in what it reads: with a secret that the pods hold a relationship to, and without it, every answer is the same.
func TestWhatTheSessionMayNotReadChangesNothing(t *testing.T) {
	without, with := newWorld(t, false), newWorld(t, true)
	calls := []probe{
		{"neighbourhood", map[string]any{"target": podArg("web-1"), "up": 2, "down": 2}},
		{"history", map[string]any{"target": podArg("web-1")}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods"}},
		{"catalog", map[string]any{"connections": connectionsArg(readable)}},
		{"coverage", map[string]any{"connections": connectionsArg(readable), "types": []string{"pods"}}},
		{"explain", map[string]any{"a": podArg("web-1"), "b": resourceArg("secrets", "token", "")}},
		{"path", map[string]any{"from": podArg("web-1"), "to": resourceArg("secrets", "token", ""), "hops": 3}},
	}
	for _, c := range calls {
		t.Run(c.verb, func(t *testing.T) {
			require.Equal(t, masked(quoted(without.call(c.verb, c.arguments))), masked(quoted(with.call(c.verb, c.arguments))))
		})
	}
}

// The runs an agent reads are the trimmed ones: what ran and how it ended, and not who ran it or with what.
func TestRunsAreTrimmed(t *testing.T) {
	w := newWorld(t, false)
	reply := w.call("action_runs", map[string]any{"target": podArg("web-0")})
	runs := asList(t, answer(t, reply)["runs"])
	require.Len(t, runs, 1)
	allowed := []string{"run_id", "action_id", "actor_kind", "origin", "started", "finished", "outcome", "role", "disposition", "incomplete"}
	for key := range asObject(t, runs[0]) {
		require.Contains(t, allowed, key)
	}
	for _, left := range []string{"a1b2c3d4", strings.Repeat("a", 64), "session", "params"} {
		require.NotContains(t, quoted(reply), left)
	}
	require.NotContains(t, answer(t, w.call("history", map[string]any{"target": podArg("web-0")})), "runs")
}

// What a resource says of itself is data: a credential in a label is removed, a tag that would end the envelope of data does not, and a resource whose name is a credential is left out, with the
// relationships that reach it, and the others keep their places.
func TestWhatTheGraphSaysOfItselfIsData(t *testing.T) {
	require.NotEqual(t, credentialName, agentout.Redact(credentialName), "the name of the fixture must be one that is removed")
	w := newWorld(t, false)
	history := w.call("history", map[string]any{"target": podArg("web-2")})
	text := quoted(history)
	require.NotContains(t, text, credentialName)
	require.Equal(t, 1, strings.Count(text, "</omniview-data>"), "only the envelope ends the envelope")
	require.Contains(t, text, "password", "the key of a label whose value is withheld is named")
	hood := answer(t, w.call("neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "down": 1, "up": 0}))
	nodes, edges := asList(t, hood["nodes"]), asList(t, hood["edges"])
	require.Len(t, nodes, 4, "the set and three of its four pods")
	require.Len(t, edges, 3)
	for _, e := range edges {
		link := asObject(t, e)
		require.Less(t, asNumber(t, link["from"]), len(nodes))
		require.Less(t, asNumber(t, link["to"]), len(nodes))
	}
	require.NotContains(t, quoted(w.call("neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "down": 1})), credentialName)
	require.Len(t, answer(t, w.call("find", map[string]any{"connections": connectionsArg(readable), "type": "pods"}))["matches"], 3)
}

// An answer that is more than a reply holds is cut by whole entries, says what it left out, and is still the same JSON as its structured content. A page that is cut gives no cursor: it would
// skip what was left out.
func TestALargeAnswerIsCutByWholeEntriesAndSaysSo(t *testing.T) {
	w := newWorld(t, false)
	w.addCrowd(graphquery.MaxNeighbourhoodNodes, graphquery.MaxHistoryVersions+5)
	t.Run("neighbourhood", func(t *testing.T) {
		reply := w.call("neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-big", ""), "down": 1})
		read := answer(t, reply)
		require.LessOrEqual(t, len(quoted(reply)), agentout.DefaultResponseBytes)
		nodes, left := asList(t, read["nodes"]), asObject(t, read["omitted"])
		require.Equal(t, "rs-big", asObject(t, nodes[0])["name"])
		require.Equal(t, int(graphquery.MaxNeighbourhoodNodes), len(nodes)+asNumber(t, left["nodes"]))
		for _, e := range asList(t, read["edges"]) {
			require.Less(t, asNumber(t, asObject(t, e)["from"]), len(nodes))
			require.Less(t, asNumber(t, asObject(t, e)["to"]), len(nodes))
		}
		source := agentout.Source{Plugin: ident.HostPlugin, Kind: "graph.neighbourhood", Connection: ""}
		require.Equal(t, agentout.Quote(source, structured(t, reply)), quoted(reply))
	})
	t.Run("history", func(t *testing.T) {
		reply := w.call("history", map[string]any{"target": podArg("web-0"), "limit": graphquery.MaxHistoryVersions})
		read := answer(t, reply)
		require.LessOrEqual(t, len(quoted(reply)), agentout.DefaultResponseBytes)
		versions, left := asList(t, read["versions"]), asObject(t, read["omitted"])
		require.Equal(t, int(graphquery.MaxHistoryVersions), len(versions)+asNumber(t, left["versions"]))
		require.NotContains(t, read, "cursor")
		require.Contains(t, left["note"], "smaller limit")
	})
	t.Run("a smaller limit is read in pages", func(t *testing.T) {
		arguments := map[string]any{"target": podArg("web-0"), "limit": 2}
		first := answer(t, w.call("history", arguments))
		require.NotContains(t, first, "omitted")
		require.NotEmpty(t, first["cursor"])
		arguments["cursor"] = first["cursor"]
		second := answer(t, w.call("history", arguments))
		require.NotEqual(t, first["versions"], second["versions"])
	})
}

// Only an agent reads: a window and a call that no caller made are refused, and read nothing.
func TestOnlyAnAgentReads(t *testing.T) {
	w := newWorld(t, false)
	arguments := map[string]any{"connections": connectionsArg(readable), "type": "pods"}
	for name, ctx := range map[string]context.Context{
		"a window": invocation.NewScope(invocation.KindWindow).Context(context.Background()),
		"nobody":   context.Background(),
	} {
		reply := w.callAs(ctx, "find", arguments)
		require.True(t, reply.IsError, name)
	}
	require.Zero(t, w.reader.reached())
	require.Zero(t, w.pool.runs)
}

// The end of a session lets go of what the session held in the hub.
func TestTheEndOfASessionRetiresItsWatches(t *testing.T) {
	w := newWorld(t, false)
	w.family.SessionEnded(session)
	require.Equal(t, []string{session}, w.pool.retired)
}

// A call that names something no read would accept is refused in the host's words, with no text of the arguments in them, and before the history is asked.
func TestErrorsAreToldInTheHostsWords(t *testing.T) {
	w := newWorld(t, false)
	cases := map[string]probe{
		"a find that names nothing":   {"find", map[string]any{"connections": connectionsArg(readable)}},
		"a label twice":               {"find", map[string]any{"connections": connectionsArg(readable), "labels": []map[string]string{{"key": "ZZTOP", "value": "1"}, {"key": "ZZTOP", "value": "2"}}}},
		"an instant that is not one":  {"history", map[string]any{"target": podArg("web-0"), "from": "ZZTOP-yesterday"}},
		"a member the tool lacks":     {"catalog", map[string]any{"ZZTOP": 1}},
		"a find without a connection": {"find", map[string]any{"type": "pods"}},
		"a reference that is no one":  {"history", map[string]any{"target": map[string]any{"plugin": "kubernetes", "connection_id": readable, "reference": map[string]any{}}}},
	}
	for name, c := range cases {
		reply := w.call(c.verb, c.arguments)
		require.True(t, reply.IsError, name)
		require.Equal(t, "INVALID_REQUEST", reply.ErrorCode, name)
		require.True(t, strings.HasPrefix(quoted(reply), "INVALID_REQUEST: "), quoted(reply))
		require.NotContains(t, quoted(reply), "ZZTOP", name)
		require.Equal(t, sdkaction.OutcomeFailed, reply.Outcome, name)
	}
	require.Zero(t, w.reader.reached())
	reply := w.call("history", map[string]any{"target": podArg("web-0"), "cursor": "ZZTOP-not-a-cursor"})
	require.True(t, reply.IsError)
	require.NotContains(t, quoted(reply), "ZZTOP")
}

// The family reads the graph through the hub and nothing else: it knows no window, no relay and no rule of reach.
func TestTheFamilyImportsOnlyWhatItMay(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, spec := range file.Imports {
			path := strings.Trim(spec.Path.Value, `"`)
			require.NotContains(t, path, "wails", entry.Name())
			require.NotContains(t, path, "internal/mcprelay", entry.Name())
			require.NotContains(t, path, "graphhistory", entry.Name())
			require.NotEqual(t, "github.com/omniviewdev/omniview/backend/pkg/access/accesstest", path, entry.Name())
		}
	}
}
