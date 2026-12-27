package mcprelay

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// catalogToolNames are the five tools that every session lists.
func catalogToolNames() []string {
	return []string{searchToolName, describeToolName, callReadToolName, callToolName, connectionsToolName}
}

// The budgets of the plan for what an agent carries: the five tools as listed, and those with one search and one
// description.
const (
	listedCatalogMax   = 4 << 10
	listedAndReadMax   = 10 << 10
	scaleEntry         = "alpha/action/opaque/items/scale"
	firstSentenceBytes = 160
)

func TestEverySessionListsTheFiveToolsOfTheCatalog(t *testing.T) {
	source := &fakeInstructions{}
	h := newHarnessWith(t, func(o *Options) { o.Instructions = source })
	settle(h.relay)
	old := h.connect(t, nil)
	require.Subset(t, toolNames(t, old), catalogToolNames())

	source.set(fixtureText("Search before you call."))
	settle(h.relay)
	fresh := h.connect(t, nil)
	require.NotEqual(t, old.InitializeResult().Instructions, fresh.InitializeResult().Instructions, "another generation")
	require.Subset(t, toolNames(t, fresh), catalogToolNames())

	// No policy row names them: with every tool of the policy off they are listed still, and they are no row of the settings.
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetNone, map[string]ToolOverride{}
	})
	for _, session := range []*mcp.ClientSession{old, fresh} {
		assert.ElementsMatch(t, catalogToolNames(), toolNames(t, session))
	}
	views, err := h.service.ListTools(h.settingsCtx, Scope{})
	require.NoError(t, err)
	require.NotEmpty(t, views)
	for i := range views {
		assert.NotContains(t, catalogToolNames(), views[i].MCPName)
	}

	require.NoError(t, h.service.SetEnabled(h.settingsCtx, false))
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	_, err = client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: h.url, HTTPClient: &http.Client{Transport: bearerTransport{token: h.token}}, MaxRetries: -1,
	}, nil)
	require.Error(t, err, "a relay that is off lists nothing")
}

// A host tool that would be named as one of the five is not offered: the tool of the catalog answers to the name.
func TestAHostToolTakesNoNameOfTheCatalog(t *testing.T) {
	ran := make(chan struct{}, 1)
	taking := hostToolOf("omniview/tools.search.v1", sdkaction.EffectRead)
	taking.Handler = func(context.Context, json.RawMessage) (toolcatalog.HostResult, error) {
		ran <- struct{}{}
		return toolcatalog.HostResult{Reply: textReply("taken"), Outcome: sdkaction.OutcomeSucceeded}, nil
	}
	h := newHarnessWith(t, func(o *Options) {
		o.HostTools = []toolcatalog.HostTools{idFamily{declared: []toolcatalog.HostTool{taking}}}
	})
	publishPolicy(h.relay, func(c *Config) {
		c.Global.Preset, c.Global.ToolOverrides = actions.PresetAll, map[string]ToolOverride{}
	})
	session := h.connect(t, nil)

	listed := listedBy(t, session)
	require.Contains(t, listed, searchToolName)
	assert.Equal(t, searchCatalogTool().Description, listed[searchToolName].Description)
	text, failed := callText(t, session, searchToolName, map[string]any{})
	require.False(t, failed, text)
	assert.Contains(t, text, `"complete":`)
	assert.Empty(t, ran)

	views, err := h.service.ListTools(h.settingsCtx, Scope{})
	require.NoError(t, err)
	at := slices.IndexFunc(views, func(v ToolView) bool { return v.MCPName == searchToolName })
	require.GreaterOrEqual(t, at, 0)
	assert.Equal(t, StatusConflict, views[at].Status)
}

func scaleArguments(t *testing.T, h *harness) map[string]any {
	t.Helper()
	arguments := removalOf(t, h)
	reference, ok := arguments["reference"].(resourcev2.ResourceReference)
	require.True(t, ok)
	reference.Incarnation = new("uid-1")
	arguments["reference"] = reference
	arguments["input"] = map[string]any{"kind": "map", "value": map[string]any{
		"replicas": map[string]any{"kind": "int64", "value": "3"},
	}}
	return arguments
}

// One client from end to end, with what it reads on the way: it lists, searches, describes the scale action and calls it.
func TestAClientFindsDescribesAndCallsAnEntry(t *testing.T) {
	scale := mcpProjectionTemplates()[1]
	ran := make(chan resourcev2.ActionRequest, 1)
	h, _ := entriesRig(t, &generatedNativeSource{
		gets: true, actions: true, actionDescriptors: []sdkaction.Descriptor{scale},
		validateAction: func(request resourcev2.ActionRequest) error {
			ran <- request
			return nil
		},
	}, nil)
	session := h.connect(t, nil)

	list, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	listedBytes := 0
	for _, tool := range list.Tools {
		if !slices.Contains(catalogToolNames(), tool.Name) {
			continue
		}
		encoded, encodeErr := json.Marshal(tool)
		require.NoError(t, encodeErr)
		t.Log(tool.Name, len(encoded))
		listedBytes += len(encoded)
		first, _, found := strings.Cut(tool.Description, ". ")
		assert.True(t, found && len(first) < firstSentenceBytes, "%s opens with %q", tool.Name, first)
	}
	assert.LessOrEqual(t, listedBytes, listedCatalogMax)

	found, searched, _ := search(t, session, map[string]any{"query": "scale"})
	require.Contains(t, found.ids(), scaleEntry)
	entries, described := describeEntries(t, session, map[string]any{argIDs: []string{scaleEntry}})
	require.Empty(t, entries[0].Error, entries[0].Note)
	require.Equal(t, callToolName, entries[0].Call)
	t.Log("listed", listedBytes, "search", len(searched), "describe", len(described))
	assert.LessOrEqual(t, listedBytes+len(searched)+len(described), listedAndReadMax)

	params := &mcp.CallToolParams{Name: entries[0].Call, Arguments: map[string]any{
		argEntryID: scaleEntry, argDigest: entries[0].Digest, argArguments: scaleArguments(t, h),
		"connection_id": "route-a",
	}}
	asked, result := answeredCall(t, h, params, session, true)
	require.False(t, result.IsError, blockText(t, result.Content[0]))
	require.Len(t, asked, 1)
	require.Len(t, ran, 1)
}
