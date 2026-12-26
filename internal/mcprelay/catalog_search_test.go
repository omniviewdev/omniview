package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// publishPolicy puts an edit of the policy in force and projects the tools under it.
func publishPolicy(r *Relay, edit func(*Config)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.cfg.clone()
	edit(&next)
	r.adoptPolicyLocked(next)
	r.projectPolicyLocked(r.configRevision, true)
}

// catalogHarness is a harness whose kubernetes declares checks more actions, that serves the tools of the catalog, and
// whose policy allows everything.
func catalogHarness(t *testing.T, checks int) *harness {
	t.Helper()
	h := newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		declared := hub.declared["kubernetes"]
		for i := range checks {
			d := optedIn(actionDescriptor(fmt.Sprintf("check_%02d", i), sdkaction.ScopeConnection, sdkaction.EffectRead, nil, ""))
			d.Description = "Checks one thing of the cluster, " + strings.Repeat("and more of it, ", 9)
			declared = append(declared, d)
		}
		hub.declared["kubernetes"] = declared
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	h.relay.mu.Lock()
	h.relay.listing.AddTool(searchCatalogTool(), h.relay.searchCatalog)
	h.relay.mu.Unlock()
	return h
}

type searchAnswer struct {
	Total       int                   `json:"total"`
	Rows        []toolcatalog.Row     `json:"rows"`
	Cursor      string                `json:"cursor"`
	Complete    bool                  `json:"complete"`
	SearchAgain bool                  `json:"search_again"`
	Overview    *toolcatalog.Overview `json:"overview"`
	Note        string                `json:"note"`
}

func (a searchAnswer) ids() []string {
	out := []string{}
	for i := range a.Rows {
		out = append(out, a.Rows[i].ID)
	}
	return out
}

func search(t *testing.T, session *mcp.ClientSession, args map[string]any) (searchAnswer, string, *mcp.CallToolResult) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: searchToolName, Arguments: args})
	require.NoError(t, err)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	data := body(t, blockText(t, result.Content[0]))
	var out searchAnswer
	require.NoError(t, json.Unmarshal([]byte(data), &out))
	return out, data, result
}

func TestASearchReplyHoldsItsOwnMembersOnly(t *testing.T) {
	h := catalogHarness(t, 0)
	session := h.connect(t, nil)
	members := func(data string) []string {
		var out map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(data), &out))
		return slices.Sorted(maps.Keys(out))
	}

	require.Eventually(t, func() bool {
		read, _, _ := search(t, session, nil)
		return !read.SearchAgain
	}, 10*time.Second, 5*time.Millisecond, "the relay holds the catalog while it listens")

	found, data, result := search(t, session, map[string]any{"query": "namespaces"})
	require.NotEmpty(t, found.Rows)
	assert.Equal(t, []string{"complete", "rows", "search_again", "total"}, members(data), "a whole catalog needs no note")
	assert.Nil(t, result.StructuredContent, "a reply is its text")
	var rows struct {
		Rows []map[string]json.RawMessage `json:"rows"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &rows))
	assert.Equal(t, []string{
		"actions_unlisted", "connection_count", "connection_count_at_least", "connections", "effect", "id", "kind",
		"needs_connection", "plugin", "summary", "title",
	}, slices.Sorted(maps.Keys(rows.Rows[0])))

	_, data, _ = search(t, session, nil)
	assert.Equal(t, []string{"complete", "overview", "search_again", "total"}, members(data))

	found, data, _ = search(t, session, map[string]any{"query": "no-such-word-anywhere"})
	assert.Zero(t, found.Total)
	assert.Contains(t, data, `"rows":[]`)
}

func TestASearchTellsNothingOfWhatThePolicyHides(t *testing.T) {
	h := catalogHarness(t, 0)
	session := h.connect(t, nil)
	all, _, _ := search(t, session, map[string]any{"query": "plugin:kubernetes"})
	assert.ElementsMatch(t, []string{"kubernetes/connection-action/delete_resource", "kubernetes/connection-action/list_namespaces"}, all.ids())

	publishPolicy(h.relay, func(c *Config) {
		c.Global.ToolOverrides = map[string]ToolOverride{"kubernetes_delete_resource": {Enabled: new(false)}}
	})
	read, _, _ := search(t, session, map[string]any{"query": "plugin:kubernetes"})
	assert.Equal(t, []string{"kubernetes/connection-action/list_namespaces"}, read.ids())
	assert.Equal(t, 1, read.Total)
	// Read-only admits no action of a plugin, whatever it says that it does.
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetReadOnly, map[string]ToolOverride{}
	})
	none, _, _ := search(t, session, map[string]any{"query": "plugin:kubernetes"})
	assert.Zero(t, none.Total)
	overview, data, _ := search(t, session, nil)
	require.NotNil(t, overview.Overview)
	assert.Zero(t, overview.Overview.Effects[sdkaction.EffectDestructive])
	assert.NotContains(t, data, "delete_resource")

	// A connection that the person blocked is in no reply: not its id, not its name, and it filters to nothing.
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset = actions.PresetAll
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.AccessBlocked))
	})
	for _, args := range []map[string]any{nil, {"query": "plugin:kubernetes"}, {"connection_id": "test"}, {"query": "conn:test"}} {
		found, reply, _ := search(t, session, args)
		assert.NotContains(t, reply, `"test"`, "%v", args)
		assert.NotContains(t, reply, "Test cluster", "%v", args)
		if args["connection_id"] == "test" || args["query"] == "conn:test" {
			assert.Zero(t, found.Total, "%v", args)
		}
	}
}

func TestASearchRefusesHostileArgumentsWithAFixedSentence(t *testing.T) {
	h := catalogHarness(t, 0)
	session := h.connect(t, nil)
	marker := "zzmarkerzz"
	for name, one := range map[string]struct {
		args map[string]any
		want string
	}{
		"a long query":      {map[string]any{"query": marker + strings.Repeat("a", 247)}, "INVALID_REQUEST: the query is too long."},
		"a forged cursor":   {map[string]any{"query": "namespaces", "cursor": "1." + strings.Repeat("0", 32)}, "CATALOG_CHANGED: the catalog changed, search again."},
		"a broken cursor":   {map[string]any{"query": "namespaces", "cursor": marker}, "INVALID_REQUEST: the cursor is not one of a search."},
		"an unknown member": {map[string]any{marker: 1}, searchArgsRefused},
		"a wrong type":      {map[string]any{"query": 7}, searchArgsRefused},
		"no rows":           {map[string]any{"limit": 0}, searchArgsRefused},
		"too many rows":     {map[string]any{"limit": 21}, searchArgsRefused},
		"a long hint":       {map[string]any{"context": map[string]any{"resource_type": marker + strings.Repeat("a", 512)}}, searchArgsRefused},
		"huge":              {map[string]any{"query": strings.Repeat(marker, 4000)}, searchArgsRefused},
		"nine effects":      {map[string]any{"effect": slices.Repeat([]any{"read"}, 9)}, "INVALID_REQUEST: an effect is one of read, write, destructive or open-ui."},
	} {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: searchToolName, Arguments: one.args})
		if err != nil { // the SDK refuses what the schema of the tool does not allow before the relay is called
			t.Errorf("%s: %v", name, err)
			continue
		}
		assert.True(t, result.IsError, name)
		text := blockText(t, result.Content[0])
		assert.Equal(t, one.want, text, name)
		assert.NotContains(t, text, marker, name)
	}
	var args searchArguments
	assert.False(t, decodeArguments(json.RawMessage("{\"query\":\"\xff\"}"), &args), "bytes that are not UTF-8")
	assert.False(t, decodeArguments(json.RawMessage(`{"query":"a","query":"b"}`), &args), "a member twice")
}

// A member is read by its own name alone, at every level: a name in another case would be a second way to say it, and the
// one that the schema of the tool did not check.
func TestArgumentsAreReadByTheirExactNames(t *testing.T) {
	type call struct {
		ID        string          `json:"id"`
		Arguments json.RawMessage `json:"arguments"`
		Refs      []struct {
			Name string `json:"name"`
		} `json:"refs"`
		Context *struct {
			Type string `json:"resource_type"`
		} `json:"context"`
	}
	for name, raw := range map[string]string{
		"a second name in another case":  `{"id":"a","ID":"b"}`,
		"a name in another case alone":   `{"Id":"a"}`,
		"a name that folds to another":   "{\"ref\u017f\":[]}",
		"inside an object":               `{"context":{"resource_type":"a","Resource_Type":"b"}}`,
		"inside an object of a list":     `{"refs":[{"name":"a"},{"Name":"b"}]}`,
		"an unknown member of an object": `{"context":{"other":1}}`,
	} {
		var out call
		assert.False(t, decodeArguments(json.RawMessage(raw), &out), name)
	}
	var out call
	require.True(t, decodeArguments(json.RawMessage(`{"id":"a","arguments":{"ID":1,"id":2},"refs":[{"name":"b"}],"context":null}`), &out),
		"what is passed on as it is has names of its own")
	assert.JSONEq(t, `{"ID":1,"id":2}`, string(out.Arguments))
	var search searchArguments
	assert.False(t, decodeArguments(json.RawMessage(`{"query":"get","QUERY":"delete"}`), &search))
	assert.False(t, decodeArguments(json.RawMessage(`{"context":{"Resource_type":"x"}}`), &search))
}

// Another agent's use of an entry orders nothing of this one's: its pages do not end.
func TestWhatOneSessionUsedDoesNotOrderAnothersSearch(t *testing.T) {
	h := catalogHarness(t, 4)
	h.relay.mu.Lock()
	h.relay.listing.AddTool(&mcp.Tool{Name: "used", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			agent, err := h.relay.authority.Session(ctx, req.Session)
			if err != nil {
				return errorResult("no session"), nil //nolint:nilerr // The reply says it.
			}
			var args struct {
				ID string `json:"id"`
			}
			if !decodeArguments(req.Params.Arguments, &args) {
				return errorResult("no id"), nil
			}
			recentOf(agent).use(args.ID)
			return new(mcp.CallToolResult), nil
		})
	h.relay.mu.Unlock()
	use := func(session *mcp.ClientSession, id string) {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "used", Arguments: map[string]any{"id": id}})
		require.NoError(t, err)
		require.False(t, result.IsError)
	}
	mine, other := h.connect(t, nil), h.connect(t, nil)
	args := map[string]any{"query": "check", "limit": 2}
	first, _, _ := search(t, mine, args)
	require.NotEmpty(t, first.Cursor)
	whole, _, _ := search(t, mine, map[string]any{"query": "check", "limit": 20})
	last := whole.Rows[len(whole.Rows)-1].ID

	use(other, last)
	args["cursor"] = first.Cursor
	next, _, _ := search(t, mine, args)
	assert.Equal(t, whole.ids()[2:4], next.ids())
	of, _, _ := search(t, other, map[string]any{"query": "check", "limit": 1})
	assert.Equal(t, []string{last}, of.ids(), "the session that used it has it first")
}

func TestASearchPagesEveryHitUnderTheSmallestReplySize(t *testing.T) {
	h := catalogHarness(t, 40)
	publishPolicy(h.relay, func(c *Config) { c.Response.Bytes = agentout.MinPersonBytes })
	session := h.connect(t, nil)
	var seen []string
	args := map[string]any{"query": "plugin:kubernetes", "limit": 20}
	pages, total := 0, 0
	for ; pages < 100; pages++ {
		found, _, result := search(t, session, args)
		assert.LessOrEqual(t, len(wireTextOf(t, result)), agentout.MinPersonBytes)
		require.NotEmpty(t, found.Rows)
		assert.Less(t, len(found.Rows), 20, "a page of the catalog's own size is over the person's")
		seen, total = append(seen, found.ids()...), found.Total
		if found.Cursor == "" {
			break
		}
		args["cursor"] = found.Cursor
	}
	assert.Equal(t, 42, total)
	assert.Len(t, seen, total)
	slices.Sort(seen)
	assert.Len(t, slices.Compact(seen), total, "no hit twice")
}

func TestASearchReadsNoProviderAndKeepsNoCall(t *testing.T) {
	h := catalogHarness(t, 0)
	session := h.connect(t, nil)
	// The reads that are held: a session's own call ends when its request does, which is after the answer.
	held := func() int {
		h.relay.authority.mu.Lock()
		defer h.relay.authority.mu.Unlock()
		held := 0
		for _, call := range h.relay.authority.calls {
			if call.read != nil {
				held++
			}
		}
		return held
	}
	routes, reads := h.hub.observedRoutes(), len(h.hub.catalogReadsOf())
	h.hub.listHook = func() { t.Error("a search listed connections") }
	h.hub.stateHook = func() { t.Error("a search read connection states") }
	t.Cleanup(func() { h.hub.listHook, h.hub.stateHook = nil, nil })

	search(t, session, map[string]any{"query": "namespaces"})
	search(t, session, nil)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: searchToolName, Arguments: map[string]any{"cursor": "no"}})
	require.NoError(t, err)
	assert.True(t, result.IsError)

	assert.Equal(t, routes, h.hub.observedRoutes())
	assert.Len(t, h.hub.catalogReadsOf(), reads)
	assert.Zero(t, held(), "every bound read ended")
	assert.Zero(t, h.hub.callCount())
}

// A policy that moves while an answer is made takes the answer: what it holds was judged by a policy that is not in force.
func TestACatalogReadIsDroppedWhenThePolicyMoves(t *testing.T) {
	h := catalogHarness(t, 0)
	h.relay.mu.Lock()
	h.relay.listing.AddTool(&mcp.Tool{Name: "held", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return h.relay.catalogRead(ctx, req.Session, ToolsSearch, "held", func(context.Context, context.Context, BoundRead) (*mcp.CallToolResult, error) {
				publishPolicy(h.relay, func(c *Config) { c.Global.Preset = actions.PresetNone })
				return errorResult("judged before"), nil
			})
		})
	h.relay.mu.Unlock()
	session := h.connect(t, nil)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "held", Arguments: map[string]any{}})
	require.NoError(t, err)
	assert.True(t, result.IsError)
	assert.Equal(t, toolAuthorizationExpired, blockText(t, result.Content[0]))
}

func pageOf(t *testing.T, snapshot toolcatalog.Snapshot, query toolcatalog.Query, projected bool) searchAnswer {
	t.Helper()
	open := toolcatalog.Access{
		Entry:      func(*toolcatalog.Entry) bool { return true },
		Runs:       func(*toolcatalog.Entry, string) bool { return true },
		Named:      func(string, string, string) bool { return true },
		Connection: func(string, string, string) bool { return true },
	}
	frame := newReplyFrame(context.Background(), "omniview", kindTools, "")
	frame.identifies, frame.textOnly = searchIdentifier, true
	result, err := searchPage(snapshot, open, query, projected, frame)
	require.NoError(t, err)
	var out searchAnswer
	require.NoError(t, json.Unmarshal([]byte(body(t, blockText(t, result.Content[0]))), &out))
	return out
}

// Asking again is said only where waiting can bring more: what is not known yet is not said to be absent.
func TestASearchSaysWhetherAskingAgainCanBringMore(t *testing.T) {
	query := toolcatalog.Query{Plugin: "fixture-plugin", Limit: 8}
	read := toolcatalog.Snapshot{ResourcesHost: toolcatalog.Proof{Complete: true}}
	for name, one := range map[string]struct {
		host      toolcatalog.Proof
		projected bool
		complete  bool
		again     bool
		note      string
	}{
		"all read":       {toolcatalog.Proof{Complete: true}, true, true, false, ""},
		"being read":     {toolcatalog.Proof{Reading: true}, true, false, true, noteReading},
		"cut for good":   {toolcatalog.Proof{}, true, false, false, noteNotListed},
		"nothing is yet": {toolcatalog.Proof{Complete: true}, false, false, true, noteReading},
	} {
		snapshot := read
		snapshot.ResourcesHost = one.host
		got := pageOf(t, snapshot, query, one.projected)
		assert.Equal(t, one.complete, got.Complete, name)
		assert.Equal(t, one.again, got.SearchAgain, name)
		assert.Equal(t, one.note, got.Note, name)
	}
}

// twoTypes is a host with one connection that declares two resource types, each under the name given.
type twoTypes struct {
	emptySource
	connection string
	types      [2]string
	names      [2]string
}

func (twoTypes) Plugins(context.Context) (map[string]string, error) {
	return map[string]string{"fixture-plugin": "Fixture"}, nil
}

func (s twoTypes) Inventory(context.Context) toolcatalog.Inventory {
	ids := map[string][]string{"fixture-plugin": {s.connection}}
	return toolcatalog.Inventory{Configured: ids, Connected: ids, Complete: true}
}

func (s twoTypes) ResourceTypes(context.Context, string, string) (toolcatalog.ResourceTypes, error) {
	var out toolcatalog.ResourceTypes
	for i := range s.types {
		var typ resourcev2.ResourceType
		typ.Type, typ.DisplayName = s.types[i], s.names[i]
		typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet}}
		out.Catalog.Types = append(out.Catalog.Types, typ)
	}
	out.Catalog.Provider, out.Catalog.Revision, out.Catalog.Coverage.Kind = "fixture", "1", "complete"
	return out, nil
}

func heldSnapshot(t *testing.T, source toolcatalog.Source) toolcatalog.Snapshot {
	t.Helper()
	builder := toolcatalog.New(toolcatalog.Options{Source: source})
	t.Cleanup(builder.Close)
	builder.Build(t.Context())
	t.Cleanup(builder.HoldResources())
	builder.Wait()
	return builder.Snapshot()
}

func TestASearchKeepsIDsWholeAndHidesACredentialInATitle(t *testing.T) {
	connection, secret := "ghp_0123456789abcdefghijklmnopqrstuvwxyz", "hunter2hunter2"
	snapshot := heldSnapshot(t, twoTypes{
		emptySource: emptySource{}, connection: connection,
		types: [2]string{"token:AKIAIOSFODNN7EXAMPLE", "token:AKIAIOSFODNN7EXAMPLF"},
		names: [2]string{"password=" + secret, "password=" + secret},
	})
	query := toolcatalog.Query{Plugin: "fixture-plugin", Limit: 1}
	first := pageOf(t, snapshot, query, true)
	require.Len(t, first.Rows, 1)
	assert.Equal(t, "fixture-plugin/op/token:AKIAIOSFODNN7EXAMPLE/get", first.Rows[0].ID)
	assert.Equal(t, []string{connection}, first.Rows[0].Connections)
	assert.NotContains(t, first.Rows[0].Title, secret)
	require.NotEmpty(t, first.Cursor)
	query.Cursor = first.Cursor
	assert.Equal(t, []string{"fixture-plugin/op/token:AKIAIOSFODNN7EXAMPLF/get"}, pageOf(t, snapshot, query, true).ids(),
		"the cursor comes back as it is")
}

// What a person looks at orders the rows and hides none.
func TestTheContextOfASearchOnlyReorders(t *testing.T) {
	snapshot := heldSnapshot(t, twoTypes{
		emptySource: emptySource{}, connection: "c1", types: [2]string{"gadgets", "widgets"}, names: [2]string{"gadgets", "widgets"},
	})
	var args searchArguments
	require.True(t, decodeArguments(json.RawMessage(`{"query":"get","context":{"resource_type":"widgets"}}`), &args))
	hinted, ok := args.query()
	require.True(t, ok)
	plain := hinted
	plain.Hint = toolcatalog.Hint{}
	before, after := pageOf(t, snapshot, plain, true), pageOf(t, snapshot, hinted, true)
	require.Equal(t, []string{"fixture-plugin/op/gadgets/get", "fixture-plugin/op/widgets/get"}, before.ids())
	assert.Equal(t, []string{"fixture-plugin/op/widgets/get", "fixture-plugin/op/gadgets/get"}, after.ids())
	assert.Equal(t, before.Total, after.Total)
}

func TestTheRecentEntriesAreFewAndNewestFirst(t *testing.T) {
	var recent recentEntries
	for i := range 40 {
		recent.use(fmt.Sprint("e", i))
	}
	recent.use("e20")
	got := recent.list()
	require.Len(t, got, maxRecentEntries)
	assert.Equal(t, []string{"e20", "e39", "e38"}, got[:3])
	assert.Equal(t, 1, strings.Count(strings.Join(got, ",")+",", "e20,"))
	assert.Nil(t, recentOf(context.Background()), "a context of no session keeps nothing")
}

// A page that is over the person's size is cut from the ranking that was made: the entries are judged once.
func TestAPageOverTheReplySizeIsNotSearchedAgain(t *testing.T) {
	builder := toolcatalog.New(toolcatalog.Options{Source: manyTypes{}})
	t.Cleanup(builder.Close)
	builder.Build(t.Context())
	t.Cleanup(builder.HoldResources())
	builder.Wait()
	snapshot := builder.Snapshot()
	judged := 0
	open := toolcatalog.Access{
		Entry:      func(*toolcatalog.Entry) bool { judged++; return true },
		Runs:       func(*toolcatalog.Entry, string) bool { return true },
		Named:      func(string, string, string) bool { return true },
		Connection: func(string, string, string) bool { return true },
	}
	frame := newReplyFrame(context.Background(), "omniview", kindTools, "")
	frame.size, frame.identifies, frame.textOnly = 1, searchIdentifier, true
	result, err := searchPage(snapshot, open, toolcatalog.Query{Text: "widget", Limit: 20}, true, frame)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, len(snapshot.Entries), judged)
}

// A search is of its read: where the read ends, the search stops.
func TestASearchStopsWithItsRead(t *testing.T) {
	h := catalogHarness(t, 0)
	var stopped, record error
	h.relay.mu.Lock()
	h.relay.listing.AddTool(&mcp.Tool{Name: "ended", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			agent, err := h.relay.authority.Session(ctx, req.Session)
			if err != nil {
				return errorResult("no session"), nil //nolint:nilerr // The reply says it.
			}
			read, call, err := h.relay.authority.BindRead(agent, ToolsSearch, "ended", "", h.relay.access)
			if err != nil {
				return errorResult("no read"), nil //nolint:nilerr // The reply says it.
			}
			publishPolicy(h.relay, func(c *Config) { c.Global.Preset = actions.PresetReadOnly })
			_, stopped = h.relay.searchAnswer(agent, read, call, json.RawMessage(`{"query":"namespaces"}`))
			record = h.relay.authority.EndRead(read, stopped)
			return new(mcp.CallToolResult), nil
		})
	h.relay.mu.Unlock()
	session := h.connect(t, nil)
	_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "ended", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.ErrorIs(t, stopped, toolcatalog.ErrStopped)
	require.ErrorIs(t, record, errResultRetired)
}
