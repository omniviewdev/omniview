package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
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
	enumerateEntry = "alpha/op/opaque/items/enumerate"
	deleteEntry    = "alpha/op/opaque/items/delete"
	updateEntry    = "alpha/op/opaque/items/update"
	getEntry       = "alpha/op/opaque/items/get"
	actionEntry    = "alpha/action/opaque/items/calculate"
)

func serveDescribe(h *harness) {
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	h.relay.listing.AddTool(describeCatalogTool(), h.relay.describeCatalog)
}

// twoRoutes is the lazy provider with a second connection that nothing has started.
type twoRoutes struct{ *lazyCatalogProvider }

func (twoRoutes) LoadConnections(context.Context) ([]sdktypes.Connection, error) {
	return []sdktypes.Connection{{ID: "route-a", Name: "First cluster"}, {ID: "route-b", Name: "Second cluster"}}, nil
}

// entriesRig is a relay over the generated provider, which holds the resource entries of its started connection and serves
// the description of the catalog, under a policy that allows everything.
func entriesRig(t *testing.T, source *generatedNativeSource, wrap func(*lazyCatalogProvider) any) (*harness, *lazyCatalogProvider) {
	t.Helper()
	if wrap == nil {
		wrap = func(p *lazyCatalogProvider) any { return twoRoutes{p} }
	}
	h, provider, _ := newNativeRelayHarnessWith(t, source, nil, wrap)
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
	require.NoError(t, err)
	h.relay.resync()
	t.Cleanup(h.relay.Catalog().HoldResources())
	h.relay.Catalog().Wait()
	serveDescribe(h)
	return h, provider
}

func describeEntries(t *testing.T, session *mcp.ClientSession, args map[string]any) ([]describedEntry, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: describeToolName, Arguments: args})
	require.NoError(t, err)
	text := blockText(t, result.Content[0])
	require.False(t, result.IsError, text)
	require.Nil(t, result.StructuredContent, "a reply is its text")
	var out describeReply
	data := body(t, text)
	require.NoError(t, json.Unmarshal([]byte(data), &out), data)
	return out.Entries, text
}

func describeOne(t *testing.T, session *mcp.ClientSession, id string, connection ...string) describedEntry {
	t.Helper()
	args := map[string]any{argIDs: []string{id}}
	if len(connection) > 0 {
		args[actions.MCPConnectionID] = connection[0]
	}
	entries, _ := describeEntries(t, session, args)
	require.Len(t, entries, 1)
	return entries[0]
}

func schemaOf(t *testing.T, entry describedEntry) map[string]any {
	t.Helper()
	schema, ok := entry.InputSchema.(map[string]any)
	require.True(t, ok, "%s has a schema", entry.ID)
	return schema
}

// accepts says that arguments are valid under the schema that a description gave.
func accepts(t *testing.T, schema any, arguments map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(schema)
	require.NoError(t, err)
	var parsed jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &parsed))
	resolved, err := parsed.Resolve(nil)
	require.NoError(t, err)
	require.NoError(t, resolved.Validate(arguments), string(encoded))
}

func catalogReadsOf(provider *lazyCatalogProvider) int {
	provider.catalogMu.Lock()
	defer provider.catalogMu.Unlock()
	return provider.catalogCalls
}

func TestADescriptionOfAResourceEntryIsWhatItsCallTakes(t *testing.T) {
	h, _ := entriesRig(t, &generatedNativeSource{gets: true, writes: true, actions: true}, nil)
	session := h.connect(t, nil)

	entries, _ := describeEntries(t, session, map[string]any{argIDs: []string{enumerateEntry, actionEntry, deleteEntry, getEntry}})
	catalog, err := BuildResourceCatalog(invocation.HostContext(t.Context()), h.relay.connections,
		[]ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: resourcev2.AccessRoute{Connection: "route-a"}}})
	require.NoError(t, err)
	finalizeCatalog(catalog)
	for _, entry := range entries {
		require.Empty(t, entry.Error, "%s %s", entry.ID, entry.Note)
		require.NotEmpty(t, entry.Digest, entry.ID)
		require.NotNil(t, entry.InputSchema, entry.ID)
		require.NotContains(t, schemaOf(t, entry)["properties"], actions.MCPConnectionID, entry.ID)
		require.Contains(t, entry.Connections, "route-a", entry.ID)
		require.NotNil(t, entry.AsksPerson, entry.ID)
	}
	assert.Equal(t, []string{callReadToolName, callToolName, callToolName, callReadToolName},
		[]string{entries[0].Call, entries[1].Call, entries[2].Call, entries[3].Call})

	// Arguments that the schema takes are taken by the grouped call that runs the entry.
	for _, tc := range []struct {
		entry                              describedEntry
		group, operation, action, argument string
	}{
		{entry: entries[0], group: resourceReadGroup, operation: "enumerate", argument: `{"limit":1}`},
		{entry: entries[1], group: resourceActionGroup, operation: "action", action: "calculate", argument: `{"input":{"kind":"map","value":{"amount":{"kind":"int64","value":"1"}}}}`},
	} {
		var arguments map[string]any
		require.NoError(t, json.Unmarshal([]byte(tc.argument), &arguments))
		accepts(t, tc.entry.InputSchema, arguments)
		request := map[string]any{"operation": tc.operation, "resource_type": "opaque/items", "arguments": arguments}
		if tc.action != "" {
			request["action"] = tc.action
		}
		raw, marshalErr := json.Marshal(request)
		require.NoError(t, marshalErr)
		operation, selectErr := resourceGroupSelectedOperation(tc.group, raw)
		require.NoError(t, selectErr)
		_, _, resolveErr := resolveResourceGroupTool(operation, "alpha", "route-a", raw, catalog)
		require.NoError(t, resolveErr, tc.operation)
	}
}

func TestEntriesOfOneTypeAreReadOnce(t *testing.T) {
	h, provider := entriesRig(t, &generatedNativeSource{gets: true, writes: true, actions: true}, nil)
	session := h.connect(t, nil)
	read := func(ids ...string) int {
		before := catalogReadsOf(provider)
		entries, _ := describeEntries(t, session, map[string]any{argIDs: ids})
		for _, entry := range entries {
			require.Empty(t, entry.Error, entry.Note)
		}
		return catalogReadsOf(provider) - before
	}
	one := read(enumerateEntry)
	require.Positive(t, one)
	assert.Equal(t, one, read(enumerateEntry, deleteEntry, actionEntry, getEntry))
}

// A connection that the agent names is started; no other description starts one. A blocked connection and one that is not
// there are one answer, and neither is started.
func TestADescriptionStartsOnlyTheConnectionThatIsNamed(t *testing.T) {
	h, provider := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	session := h.connect(t, nil)
	starts := provider.starts.Load()

	require.Empty(t, describeOne(t, session, deleteEntry).Error)
	require.Equal(t, starts, provider.starts.Load(), "no connection is named")

	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "alpha", ConnectionID: "route-b"}, actions.AccessBlocked))
	})
	blocked, text := describeEntries(t, session, map[string]any{argIDs: []string{deleteEntry}, actions.MCPConnectionID: "route-b"})
	assert.Equal(t, codeNotFound, blocked[0].Error)
	assert.Nil(t, blocked[0].InputSchema)
	assert.NotContains(t, text, "Second cluster")
	assert.NotContains(t, text, "route-b")
	missing := describeOne(t, session, deleteEntry, "no-such-route")
	assert.Equal(t, blocked[0], missing, "blocked and unknown are one answer")
	require.Equal(t, starts, provider.starts.Load())

	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "alpha", ConnectionID: "route-b"}, actions.AccessAllowed))
	})
	named := describeOne(t, session, deleteEntry, "route-b")
	require.Empty(t, named.Error, named.Note)
	require.NotNil(t, named.InputSchema)
	require.Equal(t, starts+1, provider.starts.Load())
}

func TestAnActionThatChangedSinceItWasListedHasNoSchema(t *testing.T) {
	h, provider := entriesRig(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, nil)
	session := h.connect(t, nil)
	const entry = "alpha/action/opaque/items/clean"
	require.Empty(t, describeOne(t, session, entry).Error)

	provider.catalogMu.Lock()
	changed := groupChangeDescriptor()
	changed.Description = "Cleans more."
	provider.revision, provider.actionDescriptors = "two", []sdkaction.Descriptor{changed}
	provider.catalogMu.Unlock()

	got := describeOne(t, session, entry)
	assert.Equal(t, codeDescriptorChanged, got.Error, got.Note)
	assert.Nil(t, got.InputSchema)
}

// A plugin that changes its action while it is read for a description: the schema that was read is not that of the entry.
func TestAnActionThatChangesDuringItsDescriptionHasNoSchema(t *testing.T) {
	waiting := waitingActions{block: new(atomic.Bool), entered: make(chan struct{}, 1), during: new(atomic.Pointer[func()])}
	h, provider := entriesRig(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}},
		func(p *lazyCatalogProvider) any {
			waiting.lazyCatalogProvider = p
			return waiting
		})
	session := h.connect(t, nil)
	change := func() {
		changed := groupChangeDescriptor()
		changed.Description = "Cleans more."
		provider.catalogMu.Lock()
		defer provider.catalogMu.Unlock()
		provider.actionDescriptors = []sdkaction.Descriptor{changed}
	}
	waiting.during.Store(&change)
	got := describeOne(t, session, "alpha/action/opaque/items/clean")
	assert.Equal(t, codeDescriptorChanged, got.Error, got.Note)
	assert.Nil(t, got.InputSchema)
}

// markedService says that every type has write-only values, as the host knows it after a read of a schema.
type markedService struct{ catalogService }

type catalogService interface {
	resource.Service
	catalogObserver
}

func (markedService) KnowsWriteOnly(context.Context, string, string, string) bool { return true }

func TestAnUpdateOfAWriteOnlyTypeHasNoSchema(t *testing.T) {
	h, _ := entriesRig(t, &generatedNativeSource{gets: true, writes: true}, nil)
	session := h.connect(t, nil)
	require.NotNil(t, describeOne(t, session, updateEntry).InputSchema)

	h.relay.Catalog().Wait()
	marked, ok := h.relay.connections.(catalogService)
	require.True(t, ok)
	h.relay.connections = markedService{marked}

	update := describeOne(t, session, updateEntry)
	assert.Nil(t, update.InputSchema)
	assert.Equal(t, resource.AgentWriteOnlySentence, update.Note)
	assert.NotNil(t, describeOne(t, session, deleteEntry).InputSchema, "only an update sends values back")
}

// A description of entries whose discover tool asks nobody asks nobody, whatever their calls ask, and a question that is
// open stays open over it.
func TestADescriptionAsksNobody(t *testing.T) {
	h, _ := entriesRig(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, nil)
	for _, tool := range resourceGroupTools("alpha", "Alpha") {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, tool.MCPName,
			ToolOverride{Enabled: new(true), Confirm: new(tool.Group != discoverGroup)}))
	}
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, groupChangeCall())
	shown := exactQuestion(t, h, done)

	for range 5 {
		got := describeOne(t, session, "alpha/action/opaque/items/clean", "route-a")
		require.Empty(t, got.Error, got.Note)
		require.True(t, *got.AsksPerson)
	}
	select {
	case asked := <-h.presenter.shown:
		t.Fatalf("a description asked: %s", asked.request.Title)
	default:
	}
	require.NoError(t, shown.ctx.Err(), "the question stands")
	shown.decide <- true
	reply := receiveRelay(t, done)
	said, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, said)
}

// silent says that no person was asked.
func silent(t *testing.T, h *harness) {
	t.Helper()
	select {
	case asked := <-h.presenter.shown:
		t.Fatalf("a person was asked: %s", asked.request.Title)
	default:
	}
}

// lookQuestion is what a question says, without what differs of two questions of one thing.
func lookQuestion(asked access.Confirmation) access.Confirmation {
	asked.ID, asked.InvocationID, asked.RequestedAt = "", "", time.Time{}
	asked.PolicyRevision, asked.CatalogRevision = 0, 0
	return asked
}

// Where the person asks to be asked before a plugin is looked at, a description asks the question of the catalog
// operation, once for a connection, and starts and reads nothing without the yes.
func TestADescriptionAsksWhereTheCatalogOperationAsks(t *testing.T) {
	h, provider := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_discover",
		ToolOverride{Enabled: new(true), Confirm: new(true)}))
	session := h.connect(t, nil)
	starts := provider.starts.Load()
	params := &mcp.CallToolParams{Name: describeToolName, Arguments: map[string]any{
		argIDs: []string{deleteEntry, actionEntry}, actions.MCPConnectionID: "route-b",
	}}

	direct := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: "alpha_resource_discover", Arguments: map[string]any{
		actions.MCPConnectionID: "route-b", "operation": "catalog", "arguments": map[string]any{},
	}})
	directly := h.presenter.next(t)
	directly.decide <- false
	receiveRelay(t, direct)

	reads := catalogReadsOf(provider)
	done := asyncRelayTool(t.Context(), session, params)
	shown := h.presenter.next(t)
	assert.Equal(t, lookQuestion(directly.request), lookQuestion(shown.request))
	require.Equal(t, starts, provider.starts.Load(), "nothing is started before the yes")
	require.Equal(t, reads, catalogReadsOf(provider), "and nothing is read")
	shown.decide <- false
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, text)
	var out describeReply
	require.NoError(t, json.Unmarshal([]byte(body(t, text)), &out))
	require.Len(t, out.Entries, 2)
	for _, entry := range out.Entries {
		assert.Equal(t, codeForbidden, entry.Error)
		assert.Equal(t, noteNeedsYes, entry.Note)
		assert.NotEmpty(t, entry.Title, "what a search shows stays")
		assert.Nil(t, entry.InputSchema)
		assert.Empty(t, entry.Digest+entry.Call+entry.Connection)
		assert.Nil(t, entry.AsksPerson)
	}
	require.Equal(t, starts, provider.starts.Load())
	require.Equal(t, reads, catalogReadsOf(provider))
	silent(t, h)

	done = asyncRelayTool(t.Context(), session, params)
	h.presenter.next(t).decide <- true
	reply = receiveRelay(t, done)
	text, failed = toolText(t, reply.result, reply.err)
	require.False(t, failed, text)
	out = describeReply{}
	require.NoError(t, json.Unmarshal([]byte(body(t, text)), &out))
	for _, entry := range out.Entries {
		assert.Empty(t, entry.Error, entry.Note)
		assert.NotNil(t, entry.InputSchema)
		assert.Equal(t, "route-b", entry.Connection)
	}
	require.Equal(t, starts+1, provider.starts.Load())
	silent(t, h)
}

// routesRead is the lazy provider that keeps the connection of each list of actions.
type routesRead struct {
	*lazyCatalogProvider
	seen *[]string
}

func (p routesRead) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	p.catalogMu.Lock()
	*p.seen = append(*p.seen, route.Connection)
	p.catalogMu.Unlock()
	return p.lazyCatalogProvider.GetActions(ctx, route, typ)
}

func (p routesRead) LoadConnections(ctx context.Context) ([]sdktypes.Connection, error) {
	return twoRoutes{p.lazyCatalogProvider}.LoadConnections(ctx)
}

// A person who asks to be asked about a second connection while the question about a first is open is not passed over:
// nothing is read of either.
func TestAChoiceThatMovesWhileADescriptionAsksStopsItsReads(t *testing.T) {
	var seen []string
	h, provider := entriesRig(t, &generatedNativeSource{actions: true}, func(p *lazyCatalogProvider) any {
		return routesRead{lazyCatalogProvider: p, seen: &seen}
	})
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-b")
	require.NoError(t, err)
	h.relay.resync()
	h.relay.Catalog().Wait()
	first := Scope{PluginID: "alpha", ConnectionID: "route-a"}
	second := Scope{PluginID: "alpha", ConnectionID: "route-b"}
	// Writes are off on the first connection, so that a delete is described on the second.
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, first, actions.PresetReadOnly))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, first, "alpha_resource_discover",
		ToolOverride{Enabled: new(true), Confirm: new(true)}))
	session := h.connect(t, nil)
	h.relay.Catalog().Wait()
	params := &mcp.CallToolParams{Name: describeToolName, Arguments: map[string]any{argIDs: []string{enumerateEntry, deleteEntry}}}
	// forget drops the lists of actions that the host made so far, and readOf are those since.
	forget := func() {
		h.relay.Catalog().Wait()
		provider.catalogMu.Lock()
		defer provider.catalogMu.Unlock()
		seen = nil
	}
	readOf := func() []string {
		h.relay.Catalog().Wait()
		provider.catalogMu.Lock()
		defer provider.catalogMu.Unlock()
		return slices.Clone(seen)
	}
	// The description reads the second connection unasked, as the choice is now.
	forget()
	done := asyncRelayTool(t.Context(), session, params)
	h.presenter.next(t).decide <- true
	receiveRelay(t, done)
	require.Contains(t, readOf(), "route-b")

	forget()
	done = asyncRelayTool(t.Context(), session, params)
	h.presenter.next(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, second, "alpha_resource_discover",
		ToolOverride{Enabled: new(true), Confirm: new(true)}))
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed, text)
	assert.Equal(t, toolAuthorizationExpired, text)
	assert.NotContains(t, readOf(), "route-b")
}

// The schema and the word on asking can differ by the connection, so the reply names the one it is of.
func TestADescriptionNamesTheConnectionThatItDescribes(t *testing.T) {
	h, _ := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	assert.Equal(t, "route-a", describeOne(t, h.connect(t, nil), enumerateEntry).Connection)

	hub := catalogHarness(t, 0)
	serveDescribe(hub)
	session := hub.connect(t, nil)
	assert.Equal(t, "test", describeOne(t, session, "kubernetes/connection-action/list_namespaces", "test").Connection)
	assert.Empty(t, describeOne(t, session, "alpha/plugin-action/ping").Connection)
}

func TestTheCatalogToolsThatSayWordsOfPluginsSayThatTheyAreData(t *testing.T) {
	assert.Contains(t, describeCatalogTool().Description, pluginWordsAreData)
	assert.Contains(t, searchCatalogTool().Description, pluginWordsAreData)
}

// A schema is made of what plugins wrote: a string under the name of an id of the reply, at any depth in it, is redacted as
// any of their words is. The ids of the reply itself stay.
func TestAnIDInASchemaIsNotOneOfTheReply(t *testing.T) {
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	held := map[string]any{"id": secret, "plugin": secret, "digest": secret, "connection": secret, "connections": []any{secret}}
	reply := describeReply{Entries: []describedEntry{{
		ID: "host/" + secret[:8], Digest: secret[4:], InputSchema: map[string]any{"type": "object", "default": held},
		OutputSchema: map[string]any{"examples": []any{held}},
	}}}
	frame := newReplyFrame(t.Context(), "omniview", kindTools, "")
	frame.size, frame.declarations, frame.identifies, frame.textOnly = 1<<16, true, describeIdentifier, true
	result, err := describedResult(&reply, frame)
	require.NoError(t, err)
	text := blockText(t, result.Content[0])
	require.Contains(t, text, `"default"`)
	assert.NotContains(t, text, secret)
	assert.Contains(t, text, `"digest":"`+secret[4:]+`"`)
}

// deadlines is the lazy provider that keeps the deadline of each list of actions.
type deadlines struct {
	*lazyCatalogProvider
	seen *[]time.Time
}

func (p deadlines) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	at, _ := ctx.Deadline()
	p.catalogMu.Lock()
	*p.seen = append(*p.seen, at)
	p.catalogMu.Unlock()
	return p.lazyCatalogProvider.GetActions(ctx, route, typ)
}

// Five entries of five types are read under one limit, and the connection that is named is started once.
func TestADescriptionHasOneStartAndOneLimit(t *testing.T) {
	var seen []time.Time
	h, provider := entriesRig(t, &generatedNativeSource{actions: true, typeCount: 5}, func(p *lazyCatalogProvider) any {
		return deadlines{lazyCatalogProvider: p, seen: &seen}
	})
	session := h.connect(t, nil)
	ids := []string{actionEntry}
	for i := 1; i < 5; i++ {
		ids = append(ids, fmt.Sprintf("alpha/action/opaque/items-%d/calculate", i))
	}
	describe := func(args map[string]any) {
		entries, _ := describeEntries(t, session, args)
		for _, entry := range entries {
			require.Empty(t, entry.Error, "%s %s", entry.ID, entry.Note)
		}
	}
	starts := provider.starts.Load()
	describe(map[string]any{argIDs: ids, actions.MCPConnectionID: "route-a"})
	assert.Equal(t, starts+1, provider.starts.Load(), "one start")

	// A start has the host read the connection again. With none named there is none, and the reads are all the description's.
	h.relay.Catalog().Wait()
	provider.catalogMu.Lock()
	seen = nil
	provider.catalogMu.Unlock()
	describe(map[string]any{argIDs: ids})
	provider.catalogMu.Lock()
	defer provider.catalogMu.Unlock()
	require.Len(t, seen, 5)
	for _, at := range seen {
		require.False(t, at.IsZero())
		assert.Equal(t, seen[0], at, "one limit is over every read")
	}
}

// A hidden entry and one that is not there are one answer.
func TestADescriptionTellsNothingOfAHiddenEntry(t *testing.T) {
	h, _ := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	publishPolicy(h.relay, func(c *Config) {
		c.Global.ToolOverrides = map[string]ToolOverride{"alpha_resource_write": {Enabled: new(false)}}
	})
	session := h.connect(t, nil)
	hidden := describeOne(t, session, deleteEntry)
	unknown := describeOne(t, session, deleteEntry+"x")
	require.Equal(t, codeNotFound, hidden.Error)
	unknown.ID = hidden.ID
	assert.Equal(t, hidden, unknown)
}

// waitingActions is the lazy provider whose list of actions, while block is set, answers only once its context ends.
type waitingActions struct {
	*lazyCatalogProvider
	block   *atomic.Bool
	entered chan struct{}
	during  *atomic.Pointer[func()]
}

func (p waitingActions) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	if during := p.during.Swap(nil); during != nil {
		(*during)()
	}
	if p.block.Load() {
		p.entered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return p.lazyCatalogProvider.GetActions(ctx, route, typ)
}

func TestADescriptionEndsWithItsRequestAndItsPolicy(t *testing.T) {
	waiting := waitingActions{block: new(atomic.Bool), entered: make(chan struct{}, 1), during: new(atomic.Pointer[func()])}
	h, _ := entriesRig(t, &generatedNativeSource{actions: true}, func(p *lazyCatalogProvider) any {
		waiting.lazyCatalogProvider = p
		return waiting
	})
	session := h.connect(t, nil)
	require.Empty(t, describeOne(t, session, actionEntry).Error)
	held := func() int {
		h.relay.authority.mu.Lock()
		defer h.relay.authority.mu.Unlock()
		return len(h.relay.authority.calls)
	}
	before := held()

	// The person's choice moves while the plugin is read: the reply is dropped.
	change := func() {
		publishPolicy(h.relay, func(c *Config) { c.Global.Preset = actions.PresetReadOnly })
	}
	waiting.during.Store(&change)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: describeToolName, Arguments: map[string]any{argIDs: []string{actionEntry}}})
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Equal(t, toolAuthorizationExpired, blockText(t, result.Content[0]))
	publishPolicy(h.relay, func(c *Config) { c.Global.Preset = actions.PresetAll })

	// A request that the agent gives up ends the read.
	waiting.block.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	done := asyncRelayTool(ctx, session, &mcp.CallToolParams{Name: describeToolName, Arguments: map[string]any{argIDs: []string{actionEntry}}})
	select {
	case <-waiting.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the plugin was not read")
	}
	cancel()
	receiveRelay(t, done)
	waiting.block.Store(false)

	require.Empty(t, describeOne(t, session, actionEntry).Error, "the next description works")
	require.Eventually(t, func() bool { return held() <= before }, 10*time.Second, 10*time.Millisecond, "no admission is left")
}

func TestHostileDescriptionArgumentsAreRefusedBeforeAnythingIsRead(t *testing.T) {
	h, provider := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	session := h.connect(t, nil)
	before := catalogReadsOf(provider)
	long := strings.Repeat("a", 100_000)
	for name, args := range map[string]any{
		"no id":               map[string]any{argIDs: []string{}},
		"six ids":             map[string]any{argIDs: []string{"a", "b", "c", "d", "e", "f"}},
		"a long id":           map[string]any{argIDs: []string{deleteEntry, long}},
		"an id of 301 bytes":  map[string]any{argIDs: []string{strings.Repeat("a", maxEntryIDBytes+1)}},
		"an empty id":         map[string]any{argIDs: []string{""}},
		"a long connection":   map[string]any{argIDs: []string{deleteEntry}, actions.MCPConnectionID: strings.Repeat("a", maxConnectionIDBytes+1)},
		"an unknown member":   map[string]any{argIDs: []string{deleteEntry}, "schema": true},
		"a member twice":      json.RawMessage(`{"ids":["a"],"ids":["b"]}`),
		"no list":             map[string]any{argIDs: "a"},
		"ids that are no ids": map[string]any{argIDs: []int{1}},
	} {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: describeToolName, Arguments: args})
		require.NoError(t, err, name)
		require.True(t, result.IsError, name)
		require.Equal(t, describeArgsRefused, blockText(t, result.Content[0]), name)
	}
	assert.Equal(t, before, catalogReadsOf(provider))
}

// The schemas of hub actions and host tools are the published ones, without the connection, and are read of no plugin.
func TestADescriptionOfAHubActionAndAHostTool(t *testing.T) {
	h := catalogHarness(t, 0)
	serveDescribe(h)
	session := h.connect(t, nil)
	entries, _ := describeEntries(t, session, map[string]any{argIDs: []string{
		"kubernetes/connection-action/list_namespaces", "alpha/plugin-action/ping", "kubernetes/connection-action/delete_resource",
	}})
	for _, entry := range entries {
		require.Empty(t, entry.Error, "%s %s", entry.ID, entry.Note)
		require.Equal(t, callToolName, entry.Call, entry.ID)
		schema := schemaOf(t, entry)
		if properties, ok := schema["properties"]; ok {
			require.NotContains(t, properties, actions.MCPConnectionID, entry.ID)
		}
		if required, ok := schema["required"]; ok {
			require.NotContains(t, required, actions.MCPConnectionID, entry.ID)
		}
		require.Nil(t, entry.OutputSchema, entry.ID)
	}
	assert.Equal(t, []string{"prod", "test"}, entries[0].Connections)
	assert.Empty(t, entries[1].Connections)
	assert.True(t, *entries[2].AsksPerson, "a destructive action asks")

	refused := describeOne(t, session, "kubernetes/connection-action/list_namespaces", "no-such")
	assert.Equal(t, codeNotFound, refused.Error)
	assert.Nil(t, refused.InputSchema)
}

// Ids and digests stay byte for byte whatever they look like, and a credential in a plugin's words is hidden.
func TestADescriptionHidesACredentialAndKeepsItsDigest(t *testing.T) {
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	h := newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		d := optedIn(actionDescriptor("rotate", sdkaction.ScopeConnection, sdkaction.EffectWrite, nil, ""))
		d.Description = "Rotates the token " + secret + " of the cluster."
		hub.declared["kubernetes"] = append(hub.declared["kubernetes"], d)
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	serveDescribe(h)
	session := h.connect(t, nil)
	const id = "kubernetes/connection-action/rotate"
	entries, text := describeEntries(t, session, map[string]any{argIDs: []string{id}})
	assert.NotContains(t, text, secret)
	found, ok := toolcatalog.Find(h.relay.Catalog().Snapshot(), h.relay.catalogAccess().access(), id)
	require.True(t, ok)
	assert.Equal(t, found.Entry.Digest, entries[0].Digest)
	assert.Equal(t, id, entries[0].ID)
}

// A schema is whole or not there, and the reply is within the person's size.
func TestADescriptionThatDoesNotFitSaysSo(t *testing.T) {
	h := newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		properties := map[string]sdkaction.SchemaProperty{}
		for i := range 90 {
			properties["field_"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+strings.Repeat("y", i/26)] =
				sdkaction.SchemaProperty{Type: sdkaction.SchemaString, Description: strings.Repeat("what it is, ", 8)}
		}
		d := optedIn(actionDescriptor("wide", sdkaction.ScopeConnection, sdkaction.EffectWrite, nil, ""))
		d.ParamsSchema = closedFixtureSchema(properties)
		hub.declared["kubernetes"] = append(hub.declared["kubernetes"], d)
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
		c.Response.Bytes = agentout.MinPersonBytes
	})
	serveDescribe(h)
	session := h.connect(t, nil)
	const wide, small = "kubernetes/connection-action/wide", "kubernetes/connection-action/list_namespaces"

	alone := describeOne(t, session, wide)
	assert.Equal(t, codeResourceLimit, alone.Error)
	assert.Equal(t, noteSchemaTooLarge, alone.Note)
	assert.Nil(t, alone.InputSchema)

	entries, text := describeEntries(t, session, map[string]any{argIDs: []string{small, wide}})
	assert.NotNil(t, entries[0].InputSchema)
	assert.Empty(t, entries[0].Error)
	assert.Equal(t, codeResourceLimit, entries[1].Error)
	assert.Equal(t, noteDescribeAlone, entries[1].Note)
	assert.LessOrEqual(t, len(text), agentout.MinPersonBytes)
}

// The budget of the plan: the description of the scale action of the fixture is at most 2,560 B.
func TestTheDescriptionOfTheScaleActionIsWithinItsBudget(t *testing.T) {
	scale := mcpProjectionTemplates()[1]
	h, _ := entriesRig(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{scale}}, nil)
	session := h.connect(t, nil)
	entries, text := describeEntries(t, session, map[string]any{argIDs: []string{"alpha/action/opaque/items/scale"}})
	require.Empty(t, entries[0].Error, entries[0].Note)
	require.NotNil(t, entries[0].InputSchema)
	assert.LessOrEqual(t, len(text), 2560, text)
}

// BenchmarkCatalogDescribe is the live part of one description of an action of a type of 25, from warm metadata: the
// read of the catalog of the type, the choice of the binding and its schema.
func BenchmarkCatalogDescribe(b *testing.B) {
	source := newActionBaselineSource(b)
	typ := source.catalog.Types[0].Type
	observer, ok := actionBaselineObserver(b, actionBaselineController(b, source)).(catalogService)
	require.True(b, ok)
	relay := &Relay{connections: observer, readTimeout: time.Minute}
	view := &catalogAccess{cfg: DefaultConfig("token")}
	key := liveKey{plugin: actionBaselinePlugin, connection: actionBaselineConnection, resourceType: typ}
	action := source.actions[typ][0]
	digest, err := sdkaction.DescriptorDigest(action)
	require.NoError(b, err)
	entry := &toolcatalog.Entry{Plugin: actionBaselinePlugin, Lane: toolcatalog.LaneAction, Name: action.ID, Digest: digest,
		Resource: &toolcatalog.ResourceFacet{Type: typ}}
	ctx := invocation.HostContext(b.Context())
	b.ReportAllocs()
	for b.Loop() {
		catalog, readErr := relay.readLiveCatalog(ctx, key, false)
		if readErr != nil {
			b.Fatal(readErr)
		}
		var out describedEntry
		relay.describeBinding(ctx, view, key, liveEntry{at: 0, entry: entry, tool: ToolInfo{}}, catalog, &out)
		if out.InputSchema == nil {
			b.Fatal(out.Error)
		}
	}
}
