package mcprelay

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	cleanEntry  = "alpha/action/opaque/items/clean"
	createEntry = "alpha/op/opaque/items/create"
	queryEntry  = "alpha/op/opaque/items/query.fixture.filter.v1"

	deleteResourceEntry = "kubernetes/connection-action/delete_resource"
	listNamespacesEntry = "kubernetes/connection-action/list_namespaces"
	pingEntry           = "alpha/plugin-action/ping"
)

// serveCall serves the tools of the catalog that run an entry, and the ones that find and describe it.
func serveCall(h *harness) {
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	h.relay.listing.AddTool(callCatalogTool(), h.relay.callAnyEntry)
	h.relay.listing.AddTool(callReadCatalogTool(), h.relay.callEntryRead)
}

// entryDigest is the digest of the entry that the catalog holds under id, whatever the policy says of it.
func entryDigest(t *testing.T, h *harness, id string) string {
	t.Helper()
	for _, entry := range h.relay.Catalog().Snapshot().Entries {
		if entry.ID == id {
			return entry.Digest
		}
	}
	t.Fatalf("no entry %s", id)
	return ""
}

// entryParams is a call of the entry by name, the call of any entry or the one of reads.
func entryParams(t *testing.T, h *harness, name, id, connection string, arguments any) *mcp.CallToolParams {
	t.Helper()
	args := map[string]any{argEntryID: id, argDigest: entryDigest(t, h, id), argArguments: arguments}
	if connection != "" {
		args[actions.MCPConnectionID] = connection
	}
	return &mcp.CallToolParams{Name: name, Arguments: args}
}

func callNow(t *testing.T, session *mcp.ClientSession, params *mcp.CallToolParams) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, params)
	return toolText(t, result, err)
}

func cleanArguments() map[string]any {
	return map[string]any{"input": map[string]any{
		"kind": "map", "value": map[string]any{"label": map[string]any{"kind": "string", "value": agentTestInput}},
	}}
}

func queryArguments() map[string]any {
	return map[string]any{"limit": 1, "query": map[string]any{
		"kind": "map", "value": map[string]any{"selector": map[string]any{"kind": "string", "value": "a"}},
	}}
}

func cleanRig(t *testing.T, source *generatedNativeSource) (*harness, *lazyCatalogProvider) {
	t.Helper()
	if source == nil {
		source = &generatedNativeSource{gets: true, writes: true, actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}
	}
	h, provider := entriesRig(t, source, nil)
	serveCall(h)
	return h, provider
}

func hubRig(t *testing.T) *harness {
	t.Helper()
	h := catalogHarness(t, 0)
	serveCall(h)
	return h
}

// answeredCall answers each question of the call that done is of with the decisions, and returns the questions and the reply.
func answeredCall(t *testing.T, h *harness, params *mcp.CallToolParams, session *mcp.ClientSession, allow bool) ([]access.Confirmation, *mcp.CallToolResult) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := asyncRelayTool(ctx, session, params)
	var asked []access.Confirmation
	for {
		select {
		case shown := <-h.presenter.shown:
			asked = append(asked, shown.request)
			shown.decide <- allow
		case reply := <-done:
			require.NoError(t, reply.err)
			return asked, reply.result
		}
	}
}

// recentlyUsed are the entries that the sessions of the relay hold as recently used.
func recentlyUsed(h *harness) []string {
	authority := h.relay.authority
	authority.mu.Lock()
	defer authority.mu.Unlock()
	var out []string
	for _, session := range authority.sessions {
		out = append(out, session.recent.list()...)
	}
	return out
}

// removalOf is what a delete of one object of the generated type takes.
func removalOf(t *testing.T, h *harness) map[string]any {
	t.Helper()
	catalog, err := BuildResourceCatalog(invocation.HostContext(t.Context()), h.relay.connections,
		[]ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: resourcev2.AccessRoute{Connection: "route-a"}}})
	require.NoError(t, err)
	target := findGenerated(t, catalog, "route-a", "resource.Get").Resource.Target
	return map[string]any{"input": map[string]any{"kind": "null"}, "reference": resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "item", Scope: []resourcev2.ScopeEntry{},
		},
	}}
}

// ---- one call per lane ----

func TestACatalogCallReachesTheProviderAsTheDirectCallDoes(t *testing.T) {
	h, provider := cleanRig(t, nil)
	session := h.connect(t, nil)
	grouped := func(tool, operation string, more, arguments map[string]any) *mcp.CallToolParams {
		args := map[string]any{actions.MCPConnectionID: "route-a", "operation": operation, "resource_type": "opaque/items", "arguments": arguments}
		for key, value := range more {
			args[key] = value
		}
		return &mcp.CallToolParams{Name: tool, Arguments: args}
	}
	seen := func() [4]int {
		provider.catalogMu.Lock()
		defer provider.catalogMu.Unlock()
		return [4]int{provider.pages, provider.queries, provider.actionCalls, provider.mutations}
	}
	removal := removalOf(t, h)
	for _, tc := range []struct {
		name, tool, entry string
		direct            *mcp.CallToolParams
		arguments         map[string]any
	}{
		{name: "enumerate", tool: callReadToolName, entry: enumerateEntry, arguments: map[string]any{"limit": 2},
			direct: grouped("alpha_resource_read", "enumerate", nil, map[string]any{"limit": 2})},
		{name: "query", tool: callReadToolName, entry: queryEntry, arguments: queryArguments(),
			direct: grouped("alpha_resource_read", "native_query", map[string]any{"language": "fixture.filter.v1"},
				queryArguments())},
		{name: "delete", tool: callToolName, entry: deleteEntry, arguments: removal,
			direct: grouped("alpha_resource_write", "delete", nil, removal)},
		{name: "action", tool: callToolName, entry: cleanEntry, arguments: cleanArguments(),
			direct: grouped("alpha_resource_action", "action", map[string]any{"action": "clean"}, cleanArguments())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := seen()
			_, direct := answeredCall(t, h, tc.direct, session, true)
			said := blockText(t, direct.Content[0])
			require.False(t, direct.IsError, said)
			once := seen()
			require.NotEqual(t, before, once, "the provider was reached")
			_, through := answeredCall(t, h, entryParams(t, h, tc.tool, tc.entry, "route-a", tc.arguments), session, true)
			require.False(t, through.IsError, blockText(t, through.Content[0]))
			twice := seen()
			for i := range twice {
				require.Equal(t, once[i]-before[i], twice[i]-once[i])
			}
			assert.Len(t, blockText(t, through.Content[0]), len(said))
		})
	}
}

// The one operation that has no type is a call of the discover tool, with no type written.
func TestACatalogCallOfScopeValuesNamesNoType(t *testing.T) {
	h, provider := cleanRig(t, &generatedNativeSource{scopeDiscovery: true})
	session := h.connect(t, nil)
	text, failed := callNow(t, session, entryParams(t, h, callReadToolName, "alpha/op/scope_values", "route-a",
		map[string]any{"dimension": "namespace"}))
	require.False(t, failed, text)
	provider.catalogMu.Lock()
	defer provider.catalogMu.Unlock()
	assert.Equal(t, 1, provider.scopeCalls)
}

func TestACatalogCallOfAHubActionRunsItOnce(t *testing.T) {
	h := hubRig(t)
	session := h.connect(t, nil)
	_, result := answeredCall(t, h, entryParams(t, h, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm"}), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	call := h.hub.lastCall()
	assert.Equal(t, "kubernetes", call.plugin)
	assert.Equal(t, resourcev2.AccessRoute{Connection: "test"}, call.request.Route)
	assert.Equal(t, map[string]resourcev2.Value{"name": {Kind: "string", String: "cm"}}, call.request.Input.Map)
	require.Len(t, h.hub.calls, 1, "one request is one run")

	asked, ping := answeredCall(t, h, entryParams(t, h, callToolName, pingEntry, "", map[string]any{}), session, true)
	require.False(t, ping.IsError, blockText(t, ping.Content[0]))
	require.NotEmpty(t, asked, "a plugin's action is asked about")
	require.Equal(t, "alpha", h.hub.lastCall().plugin)
	require.Len(t, h.hub.calls, 2)
}

func TestACatalogCallOfAHostToolRunsIt(t *testing.T) {
	ran := make(chan string, 4)
	tool := hostToolOf("omniview/dev.status.v1", sdkaction.EffectRead)
	handler := tool.Handler
	tool.Handler = func(ctx context.Context, args json.RawMessage) (toolcatalog.HostResult, error) {
		ran <- string(args)
		return handler(ctx, args)
	}
	h := newHarnessWith(t, func(o *Options) {
		o.HostTools = []toolcatalog.HostTools{idFamily{declared: []toolcatalog.HostTool{tool}}}
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	serveCall(h)
	session := h.connect(t, nil)
	const id = "omniview/dev.status.v1"
	text, failed := callNow(t, session, entryParams(t, h, callReadToolName, id, "", map[string]any{}))
	require.False(t, failed, text)
	require.Len(t, ran, 1)

	text, failed = callNow(t, session, entryParams(t, h, callReadToolName, id, "prod", map[string]any{}))
	require.True(t, failed)
	assert.Equal(t, catalogTakesNone, text)
	require.Len(t, ran, 1)
}

// ---- parity ----

// recorded is what one call left: the questions, the audit events, the Activity records and the reply.
type recorded struct {
	questions []access.Confirmation
	audit     []AuditEvent
	activity  []map[string]any
	reply     string
	failed    bool
}

func leftBy(t *testing.T, h *harness, events <-chan AuditEvent, session *mcp.ClientSession, params *mcp.CallToolParams, allow bool) recorded {
	t.Helper()
	before := map[string]bool{}
	for _, record := range h.activity.Snapshot().Records {
		before[record.ID] = true
	}
	questions, result := answeredCall(t, h, params, session, allow)
	out := recorded{questions: questions, reply: blockText(t, result.Content[0]), failed: result.IsError}
	for i := range out.questions {
		q := &out.questions[i]
		q.ID, q.InvocationID, q.RequestedAt, q.CreatedAt = "", "", time.Time{}, nil
		q.PolicyRevision, q.CatalogRevision = 0, 0
	}
	for len(events) > 0 {
		event := <-events
		event.At, event.InvocationID, event.CatalogRevision = time.Time{}, "", 0
		out.audit = append(out.audit, event)
	}
	for _, record := range h.activity.Snapshot().Records {
		if before[record.ID] {
			continue
		}
		require.NotNil(t, record.Task)
		require.NotEmpty(t, record.FinishedAt)
		encoded, err := json.Marshal(record)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, json.Unmarshal(encoded, &fields))
		// What differs of two records of one call: its id, its place in the feed and its moments.
		for _, own := range []string{"id", "revision", "createdAt", "updatedAt", "finishedAt", "answeredAt"} {
			delete(fields, own)
		}
		out.activity = append(out.activity, fields)
	}
	return out
}

// unnamed says that through names the entry where direct does not, and is through without those names: an entry in each
// audit event, and the entry's title on the record and on a question that declares none.
func unnamed(t *testing.T, direct, through recorded, id, title string) recorded {
	t.Helper()
	for i := range through.audit {
		require.Equal(t, id, through.audit[i].Entry)
		require.Empty(t, direct.audit[i].Entry)
		through.audit[i].Entry = ""
	}
	for i := range through.activity {
		said, ok := through.activity[i]["presentation"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, title, said["title"])
		through.activity[i]["presentation"] = direct.activity[i]["presentation"]
	}
	for i := range through.questions {
		if through.questions[i].Title != direct.questions[i].Title {
			require.Equal(t, title, through.questions[i].Title)
			through.questions[i].Title = direct.questions[i].Title
		}
	}
	return through
}

// The same call, direct and through the catalog: the same question, the same audit events, the same record in Activity, a
// reply of the same size and the same refusal.
func TestACallIsAskedRecordedAndAuditedTheSameThroughTheCatalog(t *testing.T) {
	type pair struct {
		name    string
		direct  *mcp.CallToolParams
		through func(*testing.T, *harness) *mcp.CallToolParams
		allow   bool
	}
	remove := func(connection string) pair {
		return pair{
			direct: &mcp.CallToolParams{Name: "kubernetes_delete_resource", Arguments: map[string]any{actions.MCPConnectionID: connection, "name": "cm"}},
			through: func(t *testing.T, h *harness) *mcp.CallToolParams {
				return entryParams(t, h, callToolName, deleteResourceEntry, connection, map[string]any{"name": "cm"})
			},
		}
	}
	clean := func() pair {
		direct := groupChangeCall()
		return pair{direct: direct, through: func(t *testing.T, h *harness) *mcp.CallToolParams {
			return entryParams(t, h, callToolName, cleanEntry, "route-a", cleanArguments())
		}}
	}
	named := func(p pair, name string, allow bool) pair {
		p.name, p.allow = name, allow
		return p
	}
	titles := map[string]string{deleteResourceEntry: "delete_resource (Kubernetes)", cleanEntry: "Clean Items (alpha)"}
	t.Run("hub action", func(t *testing.T) {
		for _, p := range []pair{named(remove("test"), "allowed", true), named(remove("test"), "denied", false)} {
			t.Run(p.name, func(t *testing.T) {
				h := hubRig(t)
				events := captureRelayAudit(h.relay)
				session := h.connect(t, nil)
				direct := leftBy(t, h, events, session, p.direct, p.allow)
				through := leftBy(t, h, events, session, p.through(t, h), p.allow)
				require.NotEmpty(t, direct.questions)
				require.NotEmpty(t, direct.audit)
				require.NotEmpty(t, direct.activity)
				require.Equal(t, direct, unnamed(t, direct, through, deleteResourceEntry, titles[deleteResourceEntry]))
				require.Equal(t, !p.allow, direct.failed)
			})
		}
	})
	t.Run("resource action", func(t *testing.T) {
		for _, p := range []pair{named(clean(), "allowed", true), named(clean(), "denied", false)} {
			t.Run(p.name, func(t *testing.T) {
				h, _ := cleanRig(t, nil)
				events := captureRelayAudit(h.relay)
				session := h.connect(t, nil)
				direct := leftBy(t, h, events, session, p.direct, p.allow)
				through := leftBy(t, h, events, session, p.through(t, h), p.allow)
				require.NotEmpty(t, direct.questions)
				require.NotEmpty(t, direct.audit)
				require.NotEmpty(t, direct.activity)
				require.Equal(t, direct, unnamed(t, direct, through, cleanEntry, titles[cleanEntry]))
			})
		}
	})
	t.Run("a blocked connection", func(t *testing.T) {
		h := hubRig(t)
		publishPolicy(h.relay, func(c *Config) {
			require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.AccessBlocked))
		})
		events := captureRelayAudit(h.relay)
		session := h.connect(t, nil)
		p := remove("test")
		direct := leftBy(t, h, events, session, p.direct, true)
		through := leftBy(t, h, events, session, p.through(t, h), true)
		require.True(t, direct.failed)
		require.True(t, through.failed)
		require.Equal(t, direct.audit, unnamed(t, direct, through, deleteResourceEntry, "").audit)
		require.Empty(t, through.questions)
		require.Empty(t, through.activity)
		require.Empty(t, h.hub.calls)
		assert.Equal(t, catalogNoConnection, through.reply)
	})
}

// ---- security ----

func TestAHiddenEntryIsCalledAsAnUnknownOne(t *testing.T) {
	h, provider := cleanRig(t, nil)
	calls := entryParams(t, h, callToolName, deleteEntry, "route-a", map[string]any{})
	action := entryParams(t, h, callReadToolName, cleanEntry, "route-a", cleanArguments())
	publishPolicy(h.relay, func(c *Config) { c.Global.Preset = actions.PresetReadOnly })
	events := captureRelayAudit(h.relay)
	session := h.connect(t, nil)
	starts := provider.starts.Load()
	for _, params := range []*mcp.CallToolParams{calls, action} {
		hidden, failed := callNow(t, session, params)
		require.True(t, failed)
		args, ok := params.Arguments.(map[string]any)
		require.True(t, ok)
		args[argEntryID] = "alpha/op/opaque/items/nothing"
		unknown, _ := callNow(t, session, params)
		assert.Equal(t, catalogNoEntry, hidden)
		assert.Equal(t, unknown, hidden)
	}
	assert.Empty(t, events, "a hidden entry is audited as an unknown one")
	assert.Equal(t, starts, provider.starts.Load())
	silent(t, h)
}

func TestACatalogCallRefusesAConnectionItMayNotUse(t *testing.T) {
	for name, edit := range map[string]func(*testing.T, *Config){
		"blocked": func(t *testing.T, c *Config) {
			require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.AccessBlocked))
		},
		"writes off": func(t *testing.T, c *Config) {
			require.NoError(t, c.ApplyPreset(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.PresetReadOnly))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := hubRig(t)
			publishPolicy(h.relay, func(c *Config) { edit(t, c) })
			events := captureRelayAudit(h.relay)
			session := h.connect(t, nil)
			refused, failed := callNow(t, session, entryParams(t, h, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm"}))
			require.True(t, failed)
			unknown, _ := callNow(t, session, entryParams(t, h, callToolName, deleteResourceEntry, "no-such", map[string]any{"name": "cm"}))
			assert.Equal(t, catalogNoConnection, refused)
			assert.Equal(t, refused, unknown, "a connection that is not allowed and one that is not there are one answer")
			assert.NotContains(t, refused, "test")
			assert.NotContains(t, refused, "Test cluster")
			require.Len(t, events, 2)
			for range 2 {
				event := <-events
				assert.Equal(t, auditRefused, event.Outcome)
				assert.Equal(t, "kubernetes_delete_resource", event.Tool)
				assert.Empty(t, event.ConnectionID)
			}
			assert.Empty(t, h.hub.calls)
			silent(t, h)
		})
	}
}

func TestACatalogCallOfABorrowedConnectionWithoutAllowanceIsOfAMissingOne(t *testing.T) {
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}, {ID: "c2", Name: "Widgets two"}}}
	h, hub := newHubHarnessLending(t, hubDeclared(), lent)
	enableTools(t, h, "gadgets_borrow")
	serveCall(h)
	session := h.connect(t, nil)
	const id = "gadgets/connection-action/borrow"
	digest := entryDigest(t, h, id)
	call := func(connection string) *mcp.CallToolParams {
		return &mcp.CallToolParams{Name: callToolName, Arguments: map[string]any{
			argEntryID: id, argDigest: digest, actions.MCPConnectionID: connection, argArguments: map[string]any{"name": "a"},
		}}
	}
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c2", actions.AccessInherit))
	rediscover(h.relay)

	without, failed := callNow(t, session, call("c2"))
	require.True(t, failed)
	missing, _ := callNow(t, session, call("c9"))
	assert.Equal(t, catalogNoConnection, without)
	assert.Equal(t, missing, without)
	assert.Empty(t, hub.calls)
	silent(t, h)

	_, result := answeredCall(t, h, call("c1"), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	require.Len(t, hub.calls, 1)
}

// A read is what the host classifies as one: a plugin's word "read" is not.
func TestTheCallOfReadsRunsNoWriteAndNoActionOfAPlugin(t *testing.T) {
	readAction := groupChangeDescriptor()
	readAction.Effect, readAction.Confirmation = sdkaction.EffectRead, nil
	h, provider := cleanRig(t, &generatedNativeSource{writes: true, actions: true, actionDescriptors: []sdkaction.Descriptor{readAction}})
	events := captureRelayAudit(h.relay)
	session := h.connect(t, nil)
	starts := provider.starts.Load()
	for _, params := range []*mcp.CallToolParams{
		entryParams(t, h, callReadToolName, cleanEntry, "route-a", cleanArguments()),
		entryParams(t, h, callReadToolName, deleteEntry, "route-a", map[string]any{}),
		entryParams(t, h, callReadToolName, createEntry, "route-a", map[string]any{}),
	} {
		text, failed := callNow(t, session, params)
		require.True(t, failed)
		assert.Equal(t, catalogUseCall, text)
		require.Equal(t, auditRefused, (<-events).Outcome)
	}
	assert.Zero(t, provider.completedActions())
	assert.Zero(t, provider.mutations)
	assert.Equal(t, starts, provider.starts.Load())
	silent(t, h)

	hub := hubRig(t)
	other := hub.connect(t, nil)
	for _, params := range []*mcp.CallToolParams{
		entryParams(t, hub, callReadToolName, listNamespacesEntry, "test", map[string]any{}),
		entryParams(t, hub, callReadToolName, pingEntry, "", map[string]any{}),
	} {
		text, failed := callNow(t, other, params)
		require.True(t, failed)
		assert.Equal(t, catalogUseCall, text)
	}
	assert.Empty(t, hub.hub.calls)
	silent(t, hub)
}

func TestAPluginActionThroughTheCatalogAsksThoughThePersonSetNoQuestion(t *testing.T) {
	h := hubRig(t)
	publishPolicy(h.relay, func(c *Config) {
		c.Global.ToolOverrides = map[string]ToolOverride{
			"kubernetes_list_namespaces": {Confirm: new(false)}, "alpha_ping": {Confirm: new(false)},
		}
	})
	session := h.connect(t, nil)
	for _, params := range []*mcp.CallToolParams{
		entryParams(t, h, callToolName, listNamespacesEntry, "test", map[string]any{}),
		entryParams(t, h, callToolName, pingEntry, "", map[string]any{}),
	} {
		asked, result := answeredCall(t, h, params, session, false)
		require.Len(t, asked, 1)
		require.True(t, result.IsError)
	}
	assert.Empty(t, h.hub.calls)
}

func TestAChangeWhileACatalogCallIsAskedRunsNothing(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *harness){
		"the policy": func(_ *testing.T, h *harness) {
			publishPolicy(h.relay, func(c *Config) { c.Global.Preset = actions.PresetReadOnly })
		},
		"the credential": func(t *testing.T, h *harness) {
			assert.NoError(t, h.service.RotateToken(h.settingsCtx))
		},
		"the relay is off": func(t *testing.T, h *harness) {
			assert.NoError(t, h.service.SetEnabled(h.settingsCtx, false))
		},
		"the session": func(t *testing.T, h *harness) {
			var id string
			for native := range h.relay.gens.newestServer().Sessions() {
				id = native.ID()
			}
			request, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, h.url, nil)
			if err != nil {
				t.Errorf("ending the session: %v", err)
				return
			}
			request.Header.Set("Authorization", "Bearer "+h.token)
			request.Header.Set("Mcp-Session-Id", id)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Errorf("ending the session: %v", err)
				return
			}
			assert.Equal(t, http.StatusNoContent, response.StatusCode)
			assert.NoError(t, response.Body.Close())
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, provider := cleanRig(t, nil)
			session := h.connect(t, nil)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			done := asyncRelayTool(ctx, session, entryParams(t, h, callToolName, cleanEntry, "route-a", cleanArguments()))
			shown := exactQuestion(t, h, done)
			// The end of a session is answered once its calls are gone, so the change is made beside the question.
			changed := make(chan struct{})
			go func() { defer close(changed); change(t, h) }()
			select {
			case <-shown.ctx.Done():
			case <-ctx.Done():
				t.Fatal("the question stands")
			}
			shown.decide <- true
			reply := receiveRelay(t, done)
			if reply.err == nil {
				require.True(t, reply.result.IsError)
			}
			<-changed
			assert.Zero(t, provider.completedActions())
			assert.Empty(t, recentlyUsed(h))
		})
	}
}

func TestAnEntryThatChangedSinceItWasDescribedIsNotRun(t *testing.T) {
	changed := func() sdkaction.Descriptor {
		d := groupChangeDescriptor()
		d.Description = "Cleans more."
		return d
	}
	t.Run("before the call", func(t *testing.T) {
		h, provider := cleanRig(t, nil)
		params := entryParams(t, h, callToolName, cleanEntry, "route-a", cleanArguments())
		args, ok := params.Arguments.(map[string]any)
		require.True(t, ok)
		args[argDigest] = strings.Repeat("0", digestBytes)
		events := captureRelayAudit(h.relay)
		session := h.connect(t, nil)
		text, failed := callNow(t, session, params)
		require.True(t, failed)
		assert.Equal(t, catalogDescribeAgain, text)
		assert.Equal(t, auditRefused, (<-events).Outcome)
		assert.Zero(t, provider.completedActions())
		silent(t, h)
	})
	// The plugin changes its action after the catalog listed it and before the connection is read for the call.
	for _, up := range []bool{true, false} {
		name := "a connection that is up"
		if !up {
			name = "a connection that is not up"
		}
		t.Run(name, func(t *testing.T) {
			h, provider := cleanRig(t, nil)
			params := entryParams(t, h, callToolName, cleanEntry, "route-a", cleanArguments())
			if !up {
				provider.started.Store(false)
			}
			provider.catalogMu.Lock()
			provider.revision, provider.actionDescriptors = "two", []sdkaction.Descriptor{changed()}
			provider.catalogMu.Unlock()
			session := h.connect(t, nil)
			asked, result := answeredCall(t, h, params, session, true)
			require.True(t, result.IsError)
			assert.Contains(t, blockText(t, result.Content[0]), codeDescriptorChanged)
			for _, question := range asked {
				assert.Equal(t, "group", question.Stage, "nothing is asked about the action")
			}
			if up {
				assert.Empty(t, asked)
				assert.Empty(t, h.activity.Snapshot().Records, "a refusal with nobody asked is no run")
			}
			assert.Zero(t, provider.completedActions())
		})
	}
}

func TestAHubActionThatChangedIsNotRunAndNamesTheCatalog(t *testing.T) {
	h := hubRig(t)
	params := entryParams(t, h, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm"})
	session := h.connect(t, nil)
	// The hub changes what it declares and the relay has not read it yet.
	h.hub.mu.Lock()
	declared := h.hub.declared["kubernetes"]
	for i := range declared {
		if declared[i].ID == "delete_resource" {
			declared[i].Description = "Removes more."
		}
	}
	h.hub.mu.Unlock()
	text, failed := callNow(t, session, params)
	require.True(t, failed)
	assert.Equal(t, entryChanged, text)
	assert.Empty(t, h.hub.calls)
	silent(t, h)
}

// The agent writes only what is inside arguments: none of it becomes the connection, the operation, the type or the action.
func TestWhatIsInTheArgumentsChoosesNothing(t *testing.T) {
	h, provider := cleanRig(t, nil)
	session := h.connect(t, nil)
	with := func(key string, value any) map[string]any {
		out := cleanArguments()
		out[key] = value
		return out
	}
	for key, value := range map[string]any{
		actions.MCPConnectionID: "route-b", "Connection_ID": "route-b", "operation": "delete", "resource_type": "other/items",
		"action": "calculate", "reference": map[string]any{"address": map[string]any{
			"provider": "alpha", "authority": "a", "type": "other/items", "id": "x", "scope": []any{},
		}},
	} {
		text, failed := callNow(t, session, entryParams(t, h, callToolName, cleanEntry, "route-a", with(key, value)))
		require.True(t, failed, key)
		assert.NotContains(t, text, "route-b", key)
		if key == actions.MCPConnectionID {
			assert.Equal(t, catalogConnectionInside, text, "it is refused before the connection is touched")
		}
	}
	assert.Zero(t, provider.completedActions())
	silent(t, h)

	// The connection of a hub action is an argument of the host's, so one in arguments is not written over: it is refused.
	hub := hubRig(t)
	for _, params := range []*mcp.CallToolParams{
		entryParams(t, hub, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm", actions.MCPConnectionID: "prod"}),
		entryParams(t, hub, callToolName, pingEntry, "", map[string]any{actions.MCPConnectionID: "prod"}),
	} {
		text, failed := callNow(t, hub.connect(t, nil), params)
		require.True(t, failed)
		assert.Equal(t, catalogConnectionInside, text)
	}
	assert.Empty(t, hub.hub.calls)
	silent(t, hub)

	digest := entryDigest(t, h, cleanEntry)
	for name, raw := range map[string]string{
		"a member twice":       `{"id":"` + cleanEntry + `","digest":"` + digest + `","arguments":{},"arguments":{}}`,
		"a member twice deep":  `{"id":"` + cleanEntry + `","digest":"` + digest + `","arguments":{"a":1,"a":2}}`,
		"a member in capitals": `{"ID":"` + cleanEntry + `","digest":"` + digest + `","arguments":{}}`,
		"an unknown member":    `{"id":"` + cleanEntry + `","digest":"` + digest + `","operation":"delete","arguments":{}}`,
		"no arguments":         `{"id":"` + cleanEntry + `","digest":"` + digest + `"}`,
		"arguments of a list":  `{"id":"` + cleanEntry + `","digest":"` + digest + `","arguments":[]}`,
		"arguments of null":    `{"id":"` + cleanEntry + `","digest":"` + digest + `","arguments":null}`,
		"no digest":            `{"id":"` + cleanEntry + `","arguments":{}}`,
		"a short digest":       `{"id":"` + cleanEntry + `","digest":"ab","arguments":{}}`,
		"no id":                `{"digest":"` + digest + `","arguments":{}}`,
		"a long id":            `{"id":"` + strings.Repeat("a", 100_000) + `","digest":"` + digest + `","arguments":{}}`,
		"an id of 301 bytes":   `{"id":"` + strings.Repeat("a", maxEntryIDBytes+1) + `","digest":"` + digest + `","arguments":{}}`,
		"a long connection": `{"id":"` + cleanEntry + `","digest":"` + digest + `","connection_id":"` +
			strings.Repeat("a", maxConnectionIDBytes+1) + `","arguments":{}}`,
		"an id of a number": `{"id":1,"digest":"` + digest + `","arguments":{}}`,
	} {
		text, failed := callNow(t, session, &mcp.CallToolParams{Name: callToolName, Arguments: json.RawMessage(raw)})
		require.True(t, failed, name)
		assert.Equal(t, callArgsRefused, text, name)
	}
	assert.Zero(t, provider.completedActions())
	silent(t, h)
}

func TestAWriteOnlyTypeAndAHiddenValueAreGuardedThroughTheCatalog(t *testing.T) {
	h, provider := cleanRig(t, nil)
	session := h.connect(t, nil)
	text, failed := callNow(t, session, entryParams(t, h, callToolName, cleanEntry, "route-a", map[string]any{
		"input": map[string]any{"kind": "map", "value": map[string]any{"label": map[string]any{"kind": "string", "value": agentout.Redacted}}},
	}))
	require.True(t, failed)
	assert.Contains(t, text, "label")
	assert.Zero(t, provider.completedActions())
	silent(t, h)

	params := entryParams(t, h, callToolName, updateEntry, "route-a", map[string]any{})
	h.relay.Catalog().Wait()
	marked, ok := h.relay.connections.(catalogService)
	require.True(t, ok)
	h.relay.connections = markedService{marked}
	text, failed = callNow(t, session, params)
	require.True(t, failed)
	assert.Contains(t, text, resource.AgentWriteOnlySentence)
	assert.Zero(t, provider.mutations)
	silent(t, h)
}

func TestTheConnectionOfACatalogCallMayBeLeftOutWhereThereIsOne(t *testing.T) {
	h := hubRig(t)
	session := h.connect(t, nil)
	call := func() *mcp.CallToolParams {
		return entryParams(t, h, callToolName, deleteResourceEntry, "", map[string]any{"name": "cm"})
	}
	text, failed := callNow(t, session, call())
	require.True(t, failed)
	assert.Equal(t, catalogNeedsConnection, text, "two connections")
	assert.Contains(t, text, connectionsToolName)

	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "kubernetes", ConnectionID: "test"}, actions.AccessBlocked))
	})
	_, result := answeredCall(t, h, call(), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	require.Equal(t, resourcev2.AccessRoute{Connection: "prod"}, h.hub.lastCall().request.Route)

	// With the list of connections off no connection is named, so none is taken for one.
	publishPolicy(h.relay, func(c *Config) {
		c.Global.ToolOverrides = map[string]ToolOverride{"kubernetes_list_connections": {Enabled: new(false)}}
	})
	text, failed = callNow(t, session, call())
	require.True(t, failed)
	assert.Equal(t, catalogNeedsConnection, text, "no connection")
	// One that the agent knows runs, as a direct call of it does.
	_, result = answeredCall(t, h, entryParams(t, h, callToolName, deleteResourceEntry, "prod", map[string]any{"name": "cm"}), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
}

func TestOnlyACatalogCallThatSucceededIsRecentlyUsed(t *testing.T) {
	h := hubRig(t)
	session := h.connect(t, nil)
	_, result := answeredCall(t, h, entryParams(t, h, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm"}), session, false)
	require.True(t, result.IsError)
	require.Empty(t, recentlyUsed(h))
	_, result = answeredCall(t, h, entryParams(t, h, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm"}), session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	require.Equal(t, []string{deleteResourceEntry}, recentlyUsed(h))
}

// A connection that goes while the person is asked is answered in the words of the catalog.
func TestAConnectionThatGoesDuringACatalogCallIsNotNamed(t *testing.T) {
	h := hubRig(t)
	session := h.connect(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := asyncRelayTool(ctx, session, entryParams(t, h, callToolName, deleteResourceEntry, "test", map[string]any{"name": "cm"}))
	shown := exactQuestion(t, h, done)
	// Nothing discovers while the question is open, and the answer is sent after this write.
	settle(h.relay)
	h.hub.states = map[string][]resource.ConnectionState{}
	shown.decide <- true
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed)
	assert.Equal(t, catalogNoConnection, text)
	assert.Empty(t, h.hub.calls)
}

// A type that the plugin no longer has fails, and reaches no other type.
func TestAStaleEntryReachesNoOtherType(t *testing.T) {
	h, provider := cleanRig(t, &generatedNativeSource{typeCount: 2})
	const id = "alpha/op/opaque/items-1/enumerate"
	params := entryParams(t, h, callReadToolName, id, "route-a", map[string]any{"limit": 1})
	session := h.connect(t, nil)
	provider.catalogMu.Lock()
	provider.revision, provider.typeCount = "two", 1
	provider.catalogMu.Unlock()
	text, failed := callNow(t, session, params)
	require.True(t, failed, text)
	provider.catalogMu.Lock()
	defer provider.catalogMu.Unlock()
	assert.Zero(t, provider.pages)
}

// An agent whose write through the catalog failed reads what is known of its end, as of a direct call.
func TestACatalogWriteSaysWhatIsKnownOfItsEnd(t *testing.T) {
	for name, c := range map[string]struct {
		refuses error
		says    string
	}{
		"refused with a proof": {
			resourcev2.WriteRefused(resourcev2.NewError("FORBIDDEN", "a word of the plugin")),
			"The operation is not permitted. Refused. Nothing was written.",
		},
		"a lost answer": {actions.MarkOutcomeUnknown(resourcev2.NewError(codeUnavailable, "cut")), mayBeDone},
		"a create that conflicts, with a proof": {
			resourcev2.WriteRefused(resourcev2.NewError(codeConflict, "a word of the plugin")),
			"The change conflicts with what is there. Refused. Nothing was written.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, object, _ := newPinnedHarness(t)
			object.refuses = c.refuses
			h.relay.resync()
			h.relay.Catalog().Wait()
			serveCall(h)
			session := h.connect(t, nil)
			catalog, err := BuildResourceCatalog(invocation.HostContext(t.Context()), h.relay.connections,
				[]ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: resourcev2.AccessRoute{Connection: "route-a"}}})
			require.NoError(t, err)
			mutation := findGenerated(t, catalog, "route-a", opResourceMutate)
			arguments := map[string]any{
				"reference": laneReference(mutation, mutation.Resource.Type),
				"input":     resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}},
			}
			done := asyncRelayTool(t.Context(), session, entryParams(t, h, callToolName, createEntry, "route-a", arguments))
			select {
			case shown := <-h.presenter.shown:
				shown.decide <- true
			case early := <-done:
				said, _ := toolText(t, early.result, early.err)
				t.Fatalf("no question: %s", said)
			}
			reply := receiveRelay(t, done)
			said, failed := toolText(t, reply.result, reply.err)
			require.True(t, failed)
			assert.Equal(t, c.says, said)
		})
	}
}

// BenchmarkCatalogCallResolve is what a call of the catalog costs before it is the call of its subject: the entry is found
// among 5,000, judged, and the arguments of the tool that runs it are written.
func BenchmarkCatalogCallResolve(b *testing.B) {
	group := resourceGroupTools("alpha", "Alpha")
	published := map[string]ToolInfo{}
	for _, tool := range group {
		published[tool.MCPName] = tool
	}
	view := &catalogAccess{cfg: DefaultConfig("token"), groups: map[subjectKey]*ToolInfo{}, opGroups: map[string]string{"enumerate": resourceReadGroup}}
	for _, tool := range group {
		view.groups[subjectKey{plugin: "alpha", name: tool.Group, owner: ""}] = &tool
	}
	snapshot := toolcatalog.Snapshot{}
	for i := range 5000 {
		snapshot.Entries = append(snapshot.Entries, &toolcatalog.Entry{
			ID: "alpha/op/widgets-" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + "/enumerate", Plugin: "alpha",
			Lane: toolcatalog.LaneOp, Name: "enumerate", Digest: strings.Repeat("0", digestBytes), TrustedRead: true,
			Resource: &toolcatalog.ResourceFacet{Type: "widgets"}, Connections: []string{"one"},
		})
	}
	last := &toolcatalog.Entry{
		ID: "alpha/op/last/enumerate", Plugin: "alpha", Lane: toolcatalog.LaneOp, Name: "enumerate",
		Digest: strings.Repeat("0", digestBytes), TrustedRead: true,
		Resource: &toolcatalog.ResourceFacet{Type: "last"}, Connections: []string{"one"},
	}
	snapshot.Entries = append(snapshot.Entries, last)
	snapshot.Inventory.Configured = map[string][]string{"alpha": {"one"}}
	asked := entryCall{ID: last.ID, Digest: last.Digest, ConnectionID: "one", Arguments: json.RawMessage(`{"limit":100}`)}
	b.ReportAllocs()
	for b.Loop() {
		if _, refusal := resolveCall(snapshot, view, &asked, true); refusal != "" {
			b.Fatal(refusal)
		}
	}
}
