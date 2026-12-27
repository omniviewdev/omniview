package graphtools

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions/actionstest"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

// Each tool declares the words a search matches besides its label and description, under the SDK's rules for them.
func TestEveryToolOfTheFamilyDeclaresKeywords(t *testing.T) {
	w := newWorld(t, false)
	for _, tool := range w.family.Tools() {
		require.NotEmpty(t, tool.Keywords, tool.ID)
		require.NoError(t, sdkaction.ValidateKeywords(tool.Keywords), tool.ID)
		require.NoError(t, sdkaction.Validate(tool.Descriptor), tool.ID)
	}
}

// The tools an agent is offered, by id and name, with what each says of itself and the schema of what it takes: pinned, as they are what an agent reads before it calls anything.
func TestTheFamilyOffersItsReadTools(t *testing.T) {
	w := newWorld(t, false)
	require.Len(t, w.family.Tools(), len(specs()))
	require.Equal(t, ident.HostPlugin, w.family.ID())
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
		require.Equal(t, s.operations(), w.family.tools[i].NativeOperations)
		require.Equal(t, s.operation, s.operations()[0], "the call is recorded under the operation of the tool")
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
		require.NoError(t, actionstest.SearchLimits(d), d.ID)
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
		{"linked", map[string]any{"targets": []targetArg{resourceArg("replicasets", "rs-1", ""), resourceArg("nodes", "node-1", ""), podArg("web-0"), podArg("ghost")}, "kinds": []string{"pods"}}},
		{"path", map[string]any{"from": podArg("web-0"), "to": podArg("web-1"), "hops": 2}},
		{"explain", map[string]any{"a": podArg("web-0"), "b": podArg("web-1"), "hops": 2}},
		{"diff", map[string]any{"target": podArg("web-0"), "from": rfc3339(graphquery.Instant(w.began))}},
		{"changes", map[string]any{"target": podArg("web-0")}},
		{"history", map[string]any{"target": podArg("web-0")}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods"}},
		{"catalog", map[string]any{"connections": connectionsArg(readable)}},
		{"coverage", map[string]any{"connections": connectionsArg(readable), "types": []string{"pods"}}},
		{"statement", map[string]any{"text": podStatement("web-0"), "connections": connectionsArg(readable)}},
		{"action_runs", map[string]any{"target": podArg("web-0")}},
	}
}

// BenchmarkGraphTools compares each native handler to the same request made
// directly to the hub with its operation already admitted. Inputs are encoded
// before the timer, just as they are when the relay dispatches a host tool.
func BenchmarkGraphTools(b *testing.B) {
	w := newWorld(b, false)
	b.Cleanup(w.upkeep.Close)
	for _, p := range w.probes() {
		b.Run(p.verb, func(b *testing.B) { w.benchPair(b, p, false) })
	}
	w.addCrowd(graphquery.MaxNeighbourhoodNodes, graphquery.MaxHistoryVersions+5)
	for _, p := range []probe{
		{"neighbourhood", map[string]any{"target": resourceArg("replicasets", "rs-big", ""), "down": 1}},
		{"linked", map[string]any{"targets": []targetArg{resourceArg("replicasets", "rs-big", "")}, "kinds": []string{"pods"}, "per_root": graphquery.MaxLinkedPerRoot}},
		{"history", map[string]any{"target": podArg("web-0"), "limit": graphquery.MaxHistoryVersions}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods", "limit": graphquery.MaxFindResults}},
	} {
		b.Run("large/"+p.verb, func(b *testing.B) { w.benchPair(b, p, true) })
	}
}

func (w *world) benchPair(b *testing.B, p probe, large bool) {
	b.Helper()
	tool := w.tool(p.verb)
	args, err := json.Marshal(p.arguments)
	require.NoError(b, err)
	caller := agent()
	ctx, err := w.family.boundary.Admit(caller, tool.NativeOperations[0], invocation.Target{Provider: "kubernetes", Connection: readable})
	require.NoError(b, err)
	read := w.benchHub(ctx, p.verb, large)
	b.Run("hub", func(b *testing.B) { timeGraphRead(b, read) })
	b.Run("tool", func(b *testing.B) {
		size := 0
		timeGraphRead(b, func() error {
			reply, callErr := tool.Handler(caller, args)
			if callErr != nil {
				return callErr
			}
			if reply.IsError {
				b.Fatal(quoted(reply))
			}
			size = len(quoted(reply))
			return nil
		})
		require.LessOrEqual(b, size, agentout.DefaultResponseBytes)
		b.ReportMetric(float64(size), "reply-B")
	})
}

func timeGraphRead(b *testing.B, read func() error) {
	b.Helper()
	require.NoError(b, read())
	took := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range took {
		start := time.Now()
		if err := read(); err != nil {
			b.Fatal(err)
		}
		took[i] = time.Since(start).Nanoseconds()
	}
	b.StopTimer()
	slices.Sort(took)
	b.ReportMetric(float64(took[len(took)*95/100]), "p95-ns/op")
}

func (w *world) benchHub(ctx context.Context, verb string, large bool) func() error {
	admission, _ := invocation.FromContext(ctx)
	principal := admission.Principal()
	pod, other := podArg("web-0").hub(), podArg("web-1").hub()
	connection, _ := connections(connectionsArg(readable)).hub()
	set, versions, matches := "rs-1", 0, 0
	if large {
		set, versions, matches = "rs-big", graphquery.MaxHistoryVersions, graphquery.MaxFindResults
	}
	root := resourceArg("replicasets", set, "").hub()
	history := graphquery.HistoryRequest{Target: pod, Limit: versions}
	linked := graphquery.LinkedRequest{Target: connection, Roots: []resourcev2.ResourceReference{*root.Reference}, Types: []string{"pods"}, PerRoot: graphquery.DefaultLinkedPerRoot}
	if large {
		linked.PerRoot = graphquery.MaxLinkedPerRoot
	}
	coverage := graphquery.CoverageRequest{Target: connection, Units: []graphquery.Unit{{Type: "pods"}}}
	return func() error {
		var err error
		switch verb {
		case "neighbourhood":
			_, err = w.hub.Neighbourhood(ctx, principal, graphquery.NeighbourhoodRequest{Target: root, Up: 1, Down: 1, Links: graphquery.LinksOff})
		case "linked":
			_, err = w.hub.Linked(ctx, principal, linked)
		case "path":
			_, err = w.hub.Path(ctx, principal, graphquery.PathRequest{From: pod, To: other, Direction: graphquery.PathAny, Hops: 2})
		case "explain":
			_, err = w.hub.Explain(ctx, principal, graphquery.ExplainRequest{From: pod, To: other, Hops: 2})
		case "diff":
			_, err = w.hub.Diff(ctx, principal, graphquery.DiffRequest{Target: pod, From: graphquery.Instant(w.began), Up: diffDepth, Down: diffDepth})
		case "changes":
			_, err = w.hub.Changes(ctx, principal, graphquery.ChangesRequest{Target: pod, Up: changesDepth, Down: changesDepth, Runs: true, TrimRuns: true})
		case "history":
			_, err = w.hub.History(ctx, principal, history)
		case "find":
			_, err = w.hub.Find(ctx, principal, graphquery.FindRequest{Target: connection, Type: "pods", Limit: matches})
		case "catalog":
			_, err = w.hub.Catalog(ctx, principal, graphquery.CatalogRequest{Target: connection})
		case "coverage":
			_, err = w.hub.Coverage(ctx, principal, coverage)
		case "statement":
			_, err = w.hub.Statement(ctx, principal, graphquery.StatementRequest{Target: connection, Text: podStatement("web-0"), MaxRows: graphquery.GuestStatementRows})
		case "action_runs":
			_, err = w.hub.ActionRuns(ctx, principal, graphquery.ActionRunsRequest{Target: pod, TrimRuns: true}, graphquery.DetailTrimmed)
		default:
			w.t.Fatal("missing baseline for " + verb)
		}
		return err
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
			require.Equal(t, structured(t, reply), quoted(reply), "the text is the structured content: the relay quotes it: %s", p.verb)
			text := quoted(reply)
			for _, hiddenThing := range []string{handleOwn, handleOther, string(w.env), string(w.other), "token", "secrets", "db-0", credentialName, "a1b2c3d4"} {
				require.NotContains(t, text, hiddenThing, p.verb)
			}
			requireGolden(t, p.verb+".golden", masked(text))
		})
	}
}

// A history can return matches without knowing how far back it goes or how far it is complete.
type unsettledFind struct{ graphquery.Reader }

func (r unsettledFind) Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	out, err := r.Reader.Find(ctx, query)
	out.Settled, out.Coverage.HistoryStart = "", ""
	return out, err
}

// Switching recording off lets the same connection answer the same request from its current listing.
type switchingFinder struct {
	openGate
	graphquery.Live
	recording bool
	matches   []graphquery.Match
	// listed is how many resources of a type the connection lists now, for a find that counts.
	listed map[string]int
}

func (s *switchingFinder) Enabled(string, string) bool { return s.recording }

func (s *switchingFinder) Find(_ context.Context, request graphquery.LiveRequest, query graphquery.FindRequest) (graphquery.Matches, error) {
	if query.Count == nil {
		return graphquery.Matches{Matches: s.matches}, nil
	}
	rows := make([]graphquery.CountRow, len(query.Count.Types))
	for i, typ := range query.Count.Types {
		n := graphquery.Count{N: s.listed[typ]}
		rows[i] = graphquery.CountRow{Plugin: request.Target.PluginID, Connection: request.Target.Route.Connection, Type: typ, Count: &n}
	}
	return graphquery.Matches{Counts: rows}, nil
}

func TestAgentFindDistinguishesRecordedAndLiveMatches(t *testing.T) {
	pod := resourceArg("pods", "web-0", "uid-web-0").hub()
	key, err := resourcev2.AddressKey(pod.Reference.Address)
	require.NoError(t, err)
	row := graphquery.Resource{PluginID: pod.PluginID, Subject: resourcev2.Subject{Route: pod.Route, Reference: pod.Reference}, AddressKey: key}
	source := &switchingFinder{recording: true, matches: []graphquery.Match{{Resource: row, State: graphquery.NodeLive}}}
	relay := &switchable{}
	relay.allow(access.Key{Plugin: pod.PluginID, Connection: readable})
	w := newWorldWith(t, false, func(context.Context, string, access.Location) error { return nil }, relay, func(config *graphquery.Config) {
		config.Reader = unsettledFind{config.Reader}
		config.Gate, config.Live = source, source
	})

	args := map[string]any{"connections": connectionsArg(readable), "type": "pods", "name": "web-0"}
	stored := answer(t, w.call("find", args))
	require.Equal(t, "stored", stored["origin"])
	require.NotContains(t, stored, "settled")
	matches := asList(t, stored["matches"])
	require.Len(t, matches, 1)
	require.Equal(t, "live", asObject(t, matches[0])["state"])

	source.recording = false
	current := answer(t, w.call("find", args))
	require.Equal(t, "live", current["origin"])
	require.NotContains(t, current, "settled")
	require.Equal(t, matches, current["matches"])

	source.matches = nil
	empty := answer(t, w.call("find", args))
	require.Equal(t, "live", empty["origin"])
	require.Empty(t, asList(t, empty["matches"]))
}

// A connection that the session may not read is refused as one that does not exist, in the same words, before anything is read, whichever end of the call it is.
func TestAHiddenConnectionIsRefusedAsAnAbsentOne(t *testing.T) {
	w := newWorld(t, false)
	for _, verb := range []string{"find", "catalog", "coverage", "changes", "action_runs", "statement"} {
		with := func(id string) toolcatalog.HostResult {
			arguments := map[string]any{"connections": connectionsArg(id)}
			switch verb {
			case "find":
				arguments["type"] = "pods"
			case "coverage":
				arguments["types"] = []string{"pods"}
			case "statement":
				arguments["text"] = podStatement("web-0")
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
	foreign = w.call("linked", map[string]any{"targets": []targetArg{remote}, "kinds": []string{"pods"}})
	missing = w.call("linked", map[string]any{"targets": []targetArg{ghost}, "kinds": []string{"pods"}})
	require.True(t, foreign.IsError)
	require.Equal(t, quoted(missing), quoted(foreign))
	require.Equal(t, sdkaction.OutcomeDenied, foreign.Outcome)
	for _, verb := range []string{"path", "explain"} {
		ends := map[string]any{"from": podArg("web-0"), "to": remote}
		if verb == "explain" {
			ends = map[string]any{"a": podArg("web-0"), "b": remote}
		}
		reply := w.call(verb, ends)
		require.True(t, reply.IsError, verb)
		require.Equal(t, sdkaction.OutcomeDenied, reply.Outcome, verb)
		if verb == "explain" {
			ends["b"] = ghost
		} else {
			ends["to"] = ghost
		}
		require.Equal(t, quoted(reply), quoted(w.call(verb, ends)), verb)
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
	at := rfc3339(graphquery.Instant(with.ref.Clock()))
	relationships := []string{"owns", "runs_on", "protects"}
	calls := []probe{
		{"neighbourhood", map[string]any{"target": podArg("web-1"), "up": 2, "down": 2}},
		{"history", map[string]any{"target": podArg("web-1")}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods"}},
		{"catalog", map[string]any{"connections": connectionsArg(readable)}},
		{"coverage", map[string]any{"connections": connectionsArg(readable), "types": []string{"pods"}}},
		{"explain", map[string]any{"a": podArg("web-1"), "b": resourceArg("secrets", "token", "")}},
		{"path", map[string]any{"from": podArg("web-1"), "to": resourceArg("secrets", "token", ""), "hops": 3}},
		{"changes", map[string]any{"target": podArg("web-1"), "up": 2, "down": 2}},
		{"changes", map[string]any{"connections": connectionsArg(readable)}},
		{"action_runs", map[string]any{"connections": connectionsArg(readable)}},
		{"diff", map[string]any{"target": podArg("web-1"), "from": rfc3339(graphquery.Instant(without.began))}},
		{"action_runs", map[string]any{"target": podArg("web-1")}},
		{"linked", map[string]any{"targets": []targetArg{podArg("web-1"), podArg("web-0")}, "kinds": []string{"pods", "secrets", "replicasets", "nodes"}, "attributes": []string{"phase"}}},
		{"linked", map[string]any{"targets": []targetArg{resourceArg("secrets", "token", "")}, "kinds": []string{"pods"}}},
		{"neighbourhood", map[string]any{"target": podArg("web-1"), "up": 1, "down": 1, "counts": true, "count_by": "phase", "attributes": []string{"phase", "restarts"}}},
		// The first pod has a holder that the session may not read: the secret holds a relationship into it, so that what is linked to the pod from above, and how many resources there are one step away,
		// are asked of a resource that has a hidden holder.
		{"neighbourhood", map[string]any{"target": podArg("web-0"), "up": 2, "down": 2, "counts": true, "count_by": "phase", "attributes": []string{"phase"}}},
		{"linked", map[string]any{"targets": []targetArg{podArg("web-0")}, "kinds": []string{"secrets"}}},
		{"linked", map[string]any{
			"targets": []targetArg{podArg("web-0")}, "kinds": []string{"secrets", "nodes", "replicasets"}, "per_root": 1, "relationships": relationships, "at": at,
		}},
		{"neighbourhood", map[string]any{"target": podArg("web-0"), "counts": true, "count_by": "phase", "max_nodes": 1, "relationships": relationships, "at": at}},
		{"find", map[string]any{
			"connections": connectionsArg(readable, hidden), "count": map[string]any{"types": []string{"pods", "secrets"}}, "scope": podArg("web-0").Reference.Address.Scope, "at": at,
		}},
		{"find", map[string]any{"connections": connectionsArg(readable), "count": map[string]any{"types": []string{"pods", "nodes", "secrets"}}}},
		{"find", map[string]any{"connections": connectionsArg(readable), "type": "pods", "attributes": []string{"phase"}}},
		{"history", map[string]any{"target": podArg("web-1"), "count": true}},
		{"history", map[string]any{"target": podArg("web-1"), "attributes": []string{"phase"}}},
	}
	for _, c := range calls {
		t.Run(c.verb, func(t *testing.T) {
			left, right := without.call(c.verb, c.arguments), with.call(c.verb, c.arguments)
			if _, fixed := c.arguments["at"]; fixed {
				require.False(t, left.IsError, quoted(left))
				require.False(t, right.IsError, quoted(right))
			}
			require.Equal(t, masked(quoted(left)), masked(quoted(right)))
		})
	}
}

func TestAgentGraphRejectsStaleRouteAndIncarnationClaims(t *testing.T) {
	w := newWorld(t, false)
	for _, field := range []string{"provider", "authority", "incarnation"} {
		target := podArg("web-0")
		switch field {
		case "provider":
			target.Reference.Address.Provider = "former-provider"
		case "authority":
			target.Reference.Address.Authority = "former-authority"
		case "incarnation":
			target.Reference.Incarnation = new("former-incarnation")
		}
		for _, p := range []probe{
			{"history", map[string]any{"target": target}},
			{"path", map[string]any{"from": podArg("web-1"), "to": target, "hops": 2}},
			{"path", map[string]any{"from": target, "to": podArg("web-1"), "hops": 2}},
			{"explain", map[string]any{"a": podArg("web-1"), "b": target, "hops": 2}},
			{"diff", map[string]any{"target": target, "from": rfc3339(graphquery.Instant(w.began))}},
		} {
			reply := w.call(p.verb, p.arguments)
			require.True(t, reply.IsError, "%s: %s returned %s", field, p.verb, quoted(reply))
			require.Equal(t, "NOT_FOUND", reply.ErrorCode)
		}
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
	// The runs between the two instants of a diff are the trimmed ones as well, and an agent chooses no more detail of them.
	diff := map[string]any{"target": podArg("web-0"), "from": rfc3339(graphquery.Instant(w.began))}
	reply = w.call("diff", diff)
	between := asList(t, answer(t, reply)["runs"])
	require.Len(t, between, 1)
	for key := range asObject(t, between[0]) {
		require.Contains(t, []string{"at", "run_id", "action_id", "actor_kind", "started", "finished", "outcome", "incomplete", "links"}, key)
	}
	for _, left := range []string{"a1b2c3d4", strings.Repeat("a", 64), "session", "params"} {
		require.NotContains(t, quoted(reply), left)
	}
	diff["runs"] = true
	require.True(t, w.call("diff", diff).IsError, "an agent names no detail of runs")
}

func TestAgentReadmissionHidesProviderDiagnostics(t *testing.T) {
	w := newWorldWithAdmission(t, false, func(context.Context, string, access.Location) error {
		return resourcev2.NewError("UNAVAILABLE", "Private cluster x-298 cannot load /srv/platform/credentials.")
	})
	reply := w.call("find", map[string]any{"connections": connectionsArg(readable), "type": "pods"})
	require.True(t, reply.IsError)
	require.Equal(t, "UNAVAILABLE: The source is unavailable.", quoted(reply))
}

func TestAgentCoverageWithholdsEncodedCredentialScopes(t *testing.T) {
	for _, entry := range []graphhistory.ScopeEntry{
		{Dimension: "namespace", Value: "Bearer abc123secret"},
		{Dimension: "password=abc123secret", Value: "default"},
		{Dimension: "namespace", Value: "https://user:abc123secret@example.net/"},
	} {
		scope := graphhistory.ScopeKey([]graphhistory.ScopeEntry{entry})
		population := graphquery.Population{Connection: readable, Type: "pods", Scope: scope}
		m := newMapper()
		covered := populationsOf(m, []graphquery.PopulationCoverage{{Population: population}})
		require.Empty(t, covered, scope)
		p := newMapper().page(graphquery.Page{Coverage: graphquery.Coverage{Unobserved: []graphquery.Population{population}, UnobservedTotal: 1}})
		require.Empty(t, p.Coverage.Unobserved, scope)
		require.Zero(t, p.Coverage.UnobservedTotal)
		require.True(t, p.Coverage.Partial)
	}
}

func TestAgentGraphsNeverIncludeTheFactsOfAnEdge(t *testing.T) {
	_, links, ok := newMapper().graph([]graphquery.Node{{
		Resource: graphquery.Resource{PluginID: "acme", Subject: resourcev2.Subject{Reference: new(podArg("web-0").Reference)}},
	}}, []graphquery.Edge{{Type: "uses", Attributes: json.RawMessage(`{"private":"classified"}`)}})
	require.True(t, ok)
	require.Len(t, links, 1)
	encoded, err := json.Marshal(links)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "attributes")
	require.NotContains(t, string(encoded), "classified")
}

// What follows a line break can be the rest of a credential: such a label is hidden whole.
func TestAnEdgeLabelOfTwoLinesThatHoldsACredentialIsHidden(t *testing.T) {
	for _, label := range []string{"Bearer s3cr3tHEAD\rvalueTAIL", "Bearer s3cr3tHEAD\nvalueTAIL", "Bearer s3cr3tHEAD\u2028valueTAIL"} {
		_, links, ok := newMapper().graph([]graphquery.Node{{Resource: graphquery.Resource{
			PluginID: "acme", Subject: resourcev2.Subject{Reference: new(podArg("web-0").Reference)},
		}}}, []graphquery.Edge{{Label: label}})
		require.True(t, ok)
		require.Len(t, links, 1)
		require.NotContains(t, links[0].Label, "HEAD", "%q", label)
		require.NotContains(t, links[0].Label, "TAIL", "%q", label)
	}
}

func TestAgentEdgeLabelsCannotReassembleCredentials(t *testing.T) {
	split := credentialName[:7] + "\u202e" + credentialName[7:]
	_, links, ok := newMapper().graph([]graphquery.Node{{Resource: graphquery.Resource{
		PluginID: "kubernetes", Subject: resourcev2.Subject{Reference: new(podArg("web-0").Reference)},
	}}}, []graphquery.Edge{{Label: "owner: " + split}})
	require.True(t, ok)
	require.Len(t, links, 1)
	require.NotContains(t, links[0].Label, credentialName)
	require.Contains(t, links[0].Label, "owner:")
}

// What a resource says of itself is data: a credential in a label is removed, a tag that would end the envelope of data does not, and a resource whose name is a credential is left out, with the
// relationships that reach it, and the others keep their places.
func TestWhatTheGraphSaysOfItselfIsData(t *testing.T) {
	require.NotEqual(t, credentialName, agentout.Redact(credentialName), "the name of the fixture must be one that is removed")
	w := newWorld(t, false)
	history := w.call("history", map[string]any{"target": podArg("web-2")})
	text := quoted(history)
	require.NotContains(t, text, credentialName)
	require.NotContains(t, text, "</omniview-data>", "the family's text holds no tag that could end the envelope the relay puts it in")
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
	found := answer(t, w.call("find", map[string]any{"connections": connectionsArg(readable), "type": "pods"}))
	require.Len(t, found["matches"], 3)
	for _, result := range []map[string]any{hood, found, answer(t, history)} {
		covered := asObject(t, result["coverage"])
		require.Equal(t, true, covered["partial"])
		require.Equal(t, "Some entries were withheld.", covered["note"])
		require.NotContains(t, result, "omitted", "no count of credential-filtered entries")
	}
}

func TestAgentGraphWithholdsBrokenAndOversizedChains(t *testing.T) {
	w := newWorld(t, false)
	key := resourceArg("pods", credentialName, "uid-key")
	set := resourceArg("replicasets", "rs-1", "")
	for _, p := range []probe{
		{"path", map[string]any{"from": set, "to": key, "hops": 1}},
		{"explain", map[string]any{"a": key, "b": set, "hops": 1}},
	} {
		check := func(result map[string]any) {
			t.Helper()
			require.Empty(t, result["nodes"])
			require.Empty(t, result["edges"])
			require.Equal(t, true, asObject(t, result["truncation"])["truncated"])
			require.Equal(t, "Some entries were withheld.", asObject(t, result["coverage"])["note"], "%s: %v", p.verb, result)
			if p.verb == "path" {
				require.Equal(t, false, result["found"])
			} else {
				require.Equal(t, false, result["related"])
				require.Equal(t, "withheld", result["reason"])
			}
		}
		check(answer(t, w.call(p.verb, p.arguments)))
		nodes := []node{{resource: resource{Name: strings.Repeat("x", agentout.DefaultResponseBytes)}}}
		var chain result = &pathResult{Found: true, Nodes: nodes}
		if p.verb == "explain" {
			chain = &explainResult{Related: true, Nodes: nodes}
		}
		text, cut, err := fitted(agent(), chain)
		require.NoError(t, err)
		require.True(t, cut)
		var got map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &got))
		check(got)
	}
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
		require.Equal(t, structured(t, reply), quoted(reply), "the text is the structured content: the relay quotes it")
	})
	t.Run("history", func(t *testing.T) {
		reply := w.call("history", map[string]any{"target": podArg("web-0"), "limit": graphquery.MaxHistoryVersions})
		read := answer(t, reply)
		require.LessOrEqual(t, len(quoted(reply)), agentout.DefaultResponseBytes)
		versions, left := asList(t, read["versions"]), asObject(t, read["omitted"])
		require.Equal(t, int(graphquery.MaxHistoryVersions), len(versions)+asNumber(t, left["versions"]))
		require.NotContains(t, read, "cursor")
		require.Contains(t, left["note"], "smaller limit")
		require.Contains(t, left["note"], "without the cursor")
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
	linked := map[string]any{"targets": []targetArg{podArg("web-0")}, "kinds": []string{"pods"}}
	for name, ctx := range map[string]context.Context{
		"a window": invocation.NewScope(invocation.KindWindow).Context(context.Background()),
		"nobody":   context.Background(),
	} {
		require.True(t, w.callAs(ctx, "find", arguments).IsError, name)
		require.True(t, w.callAs(ctx, "linked", linked).IsError, name)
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
