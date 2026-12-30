package mcprelay

import (
	"maps"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// askRow is one call of a tool of the catalog under a choice to be asked about a direct tool: whether it asks, and what
// its reply holds. Where it asks, no is what the reply does not hold after a no and yes what it holds after a yes; where
// nothing is asked, it holds yes and not no.
type askRow struct {
	name, tool string
	args       map[string]any
	entry      string // for a call: the entry, whose digest the arguments take
	asks       bool
	no, yes    []string
}

// What a direct tool gives only after a question, no tool of the catalog gives before the same question (catalog_ask.go).
// Each row is one call of one of the five.
func TestTheCatalogAsksWhatTheDirectToolAsks(t *testing.T) {
	// The connections, by what only the list of them gives, and what only the discover tool gives of one.
	connections := []string{"route-a", "route-b", "cluster"}
	resources := []string{"opaque", "Items", "items"}
	for _, of := range []struct {
		direct    string
		arguments map[string]any
		rows      []askRow
	}{
		{direct: "alpha_list_connections", arguments: map[string]any{}, rows: []askRow{
			{name: "the list", tool: connectionsToolName, args: map[string]any{}, asks: true, no: connections, yes: []string{"route-a", "Disconnected cluster"}},
			{name: "the list of the plugin", tool: connectionsToolName, args: map[string]any{argPlugin: "alpha"}, asks: true, no: connections, yes: []string{"Second cluster"}},
			{name: "an overview", tool: searchToolName, args: map[string]any{}, no: connections, yes: []string{"Items"}},
			{name: "a search by words", tool: searchToolName, args: map[string]any{"query": "enumerate"}, no: connections, yes: []string{enumerateEntry}},
			{name: "a search of a connection", tool: searchToolName, args: map[string]any{actions.MCPConnectionID: "route-a"}, asks: true, no: []string{"route-a", enumerateEntry}, yes: []string{"route-a", enumerateEntry}},
			{name: "a search of a connection by key", tool: searchToolName, args: map[string]any{"query": "enumerate conn:route-a"}, asks: true, no: []string{enumerateEntry}, yes: []string{"route-a"}},
			{name: "a description", tool: describeToolName, args: map[string]any{argIDs: []string{enumerateEntry}}, no: connections},
			{name: "a description on a connection", tool: describeToolName, args: map[string]any{argIDs: []string{enumerateEntry}, actions.MCPConnectionID: "route-a"}, no: []string{"route-b", "cluster"}, yes: []string{"input_schema"}},
			{name: "a read that names no connection", tool: callReadToolName, args: map[string]any{argArguments: map[string]any{}}, entry: enumerateEntry, no: connections, yes: []string{catalogNeedsConnection}},
			{name: "a call that names no connection", tool: callToolName, args: map[string]any{argArguments: map[string]any{}}, entry: deleteEntry, no: connections, yes: []string{catalogNeedsConnection}},
		}},
		{direct: "alpha_resource_discover", arguments: map[string]any{actions.MCPConnectionID: "route-a", "operation": "catalog", "arguments": map[string]any{}}, rows: []askRow{
			{name: "an overview", tool: searchToolName, args: map[string]any{}, no: resources},
			{name: "a search by words", tool: searchToolName, args: map[string]any{"query": "enumerate"}, no: resources, yes: []string{noteWithheld}},
			{name: "a search of the plugin", tool: searchToolName, args: map[string]any{argPlugin: "alpha"}, no: resources},
			{name: "a search of a connection", tool: searchToolName, args: map[string]any{actions.MCPConnectionID: "route-a"}, asks: true, no: resources, yes: []string{enumerateEntry}},
			{name: "a description on a connection", tool: describeToolName, args: map[string]any{argIDs: []string{enumerateEntry}, actions.MCPConnectionID: "route-a"}, asks: true, no: []string{`"title":`, `"kind":`, `"summary":`, `"connections":`, `"input_schema":`, `"digest":`}, yes: []string{"input_schema"}},
			{name: "the list", tool: connectionsToolName, args: map[string]any{}, no: resources, yes: []string{"Disconnected cluster"}},
		}},
		// What a call reads is given after the question of the tool that runs the entry.
		{direct: "alpha_resource_read", arguments: map[string]any{actions.MCPConnectionID: "route-a", "operation": "enumerate", "resource_type": "opaque/items", "arguments": map[string]any{}}, rows: []askRow{
			{name: "a read", tool: callReadToolName, args: map[string]any{actions.MCPConnectionID: "route-a", argArguments: map[string]any{}}, entry: enumerateEntry, asks: true, no: []string{"records"}, yes: []string{"records"}},
		}},
	} {
		t.Run(of.direct, func(t *testing.T) {
			for _, tc := range of.rows {
				t.Run(tc.name, func(t *testing.T) { askedAsDirectly(t, of.direct, of.arguments, tc) })
			}
		})
	}
}

// askedAsDirectly makes the call of tc under a choice to be asked about direct, once with a no and once with a yes.
func askedAsDirectly(t *testing.T, directTool string, arguments map[string]any, tc askRow) {
	t.Helper()
	// A rig for each row: a yes may be remembered, and a later question not be put.
	h, _ := entriesRig(t, &generatedNativeSource{actions: true}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, directTool, ToolOverride{Enabled: new(true), Confirm: new(true)}))
	session := h.connect(t, nil)
	question := func(asked access.Confirmation) access.Confirmation {
		out := lookQuestion(asked)
		if tc.entry != "" {
			out.Title = "" // A call of the catalog names its entry in the question.
		}
		return out
	}
	questions, _ := answeredCall(t, h, &mcp.CallToolParams{Name: directTool, Arguments: arguments}, session, false)
	require.Len(t, questions, 1, "the direct tool asks")
	direct := question(questions[0])

	args := tc.args
	if tc.entry != "" {
		args = map[string]any{argEntryID: tc.entry, argDigest: entryDigest(t, h, tc.entry)}
		maps.Copy(args, tc.args)
	}
	for _, allow := range []bool{false, true} {
		asked, result := answeredCall(t, h, &mcp.CallToolParams{Name: tc.tool, Arguments: args}, session, allow)
		text := blockText(t, result.Content[0])
		if tc.asks {
			require.Len(t, asked, 1, text)
			assert.Equal(t, direct, question(asked[0]), "the question of the direct tool")
		} else {
			require.Empty(t, asked, text)
		}
		if !allow || !tc.asks {
			for _, held := range tc.no {
				assert.NotContains(t, text, held)
			}
		}
		if allow || !tc.asks {
			for _, held := range tc.yes {
				assert.Contains(t, text, held)
			}
		}
	}
}
