package mcprelay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
)

// TestEncodedSizeReservesWhatTheSDKAppends: the measure counts the member that the SDK adds to a result when the client asked for a newer protocol.
func TestEncodedSizeReservesWhatTheSDKAppends(t *testing.T) {
	result := new(mcp.CallToolResult)
	result.Content = []mcp.Content{&mcp.TextContent{Text: "x"}}
	got, err := encodedSize(result)
	require.NoError(t, err)
	require.Equal(t, wireSize(t, result)+resultTypeReserve, got)
}

// TestFallbacksFitTheSize: the notice, and the error that is cut to fit, are themselves held to the size, whatever id the provenance carries.
func TestFallbacksFitTheSize(t *testing.T) {
	id := strings.Repeat("&", 1400)
	huge := strings.Repeat("x", 400<<10)
	for _, size := range replySizes() {
		ctx := sizedContext(size)
		tool := ToolInfo{PluginID: fixtureName}
		large := mustReply(pluginToolResult(ctx, tool, id, textReply(huge)))
		require.LessOrEqual(t, wireSize(t, large), size, "the notice at %d", size)
		cut := errorFitting(strings.Repeat("&", 3*size), size)
		require.LessOrEqual(t, wireSize(t, cut), size, "the cut error at %d", size)
		catalog := mustReply(catalogResult(ctx, fixtureName, id, askCatalog("", ""), someDescriptors(1, strings.Repeat("&", 3*size))))
		require.LessOrEqual(t, wireSize(t, catalog), size, "the catalog notice at %d", size)
	}
}

// postRPC sends a JSON-RPC request to the relay and answers the body, the status and the session id it set.
func postRPC(t *testing.T, h *harness, session, version, body string) (string, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url, strings.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+h.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if session != "" {
		request.Header.Set("Mcp-Session-Id", session)
		request.Header.Set("MCP-Protocol-Version", version)
	}
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return string(answer), response.Header.Get("Mcp-Session-Id")
}

// TestErrorsTheSDKWritesBeforeTheMiddlewareAreBounded: the SDK decodes the parameters of a request before any middleware runs, and writes the whole
// parameters in the error when they do not decode. The error that reaches the agent is small all the same, and keeps its code.
func TestErrorsTheSDKWritesBeforeTheMiddlewareAreBounded(t *testing.T) {
	h := newHarness(t)
	_, session := postRPC(t, h, "", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	require.NotEmpty(t, session)
	postRPC(t, h, session, "2025-06-18", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	huge := strings.Repeat("n", 300<<10)
	body, _ := postRPC(t, h, session, "2025-06-18", `{"jsonrpc":"2.0","id":2,"method":"prompts/get","params":{"name":"`+huge+`","arguments":5}}`)
	require.Contains(t, body, `"error"`)
	require.Less(t, len(body), 2<<10)
	require.Contains(t, body, `"code":-32602`, "the code is the SDK's")
	_, data, found := strings.Cut(body, "data: ")
	require.True(t, found, body)
	var response struct {
		Error struct {
			Code    int64           `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(data)), &response))
	require.LessOrEqual(t, len(response.Error.Message), wireMessageBytes, "the marker is inside the cap")
	require.LessOrEqual(t, len(response.Error.Data), wireDataBytes)
}

// TestRedactionUnderACredentialKeyReplacesStringsAndKeepsTheShape: under a key that names a credential only the strings are replaced, in arrays and
// objects too; numbers, booleans, null and the structure stay, and a tagged value keeps its kind.
func TestRedactionUnderACredentialKeyReplacesStringsAndKeepsTheShape(t *testing.T) {
	in := `{"password":["a b","c"],"secretKeyRef":{"name":"n","key":"k"},"imagePullSecrets":[{"name":"x"}],` +
		`"automountServiceAccountToken":true,"tokenCount":3,"token":{"kind":"string","value":"hunter2"},"password2":null,"ok":"fine"}`
	want := `{"password":["[REDACTED]","[REDACTED]"],"secretKeyRef":{"name":"[REDACTED]","key":"[REDACTED]"},"imagePullSecrets":[{"name":"[REDACTED]"}],` +
		`"automountServiceAccountToken":true,"tokenCount":3,"token":{"kind":"string","value":"[REDACTED]"},"password2":null,"ok":"fine"}`
	require.JSONEq(t, want, string(agentout.RedactJSON([]byte(in))))
}

// TestPluginTextThatIsJSONIsRedactedAsJSON: the text of a tool that writes its value as indented JSON beside the structured content is redacted as
// the structured content is, so a secret with spaces or in a list does not reach the agent through the text.
func TestPluginTextThatIsJSONIsRedactedAsJSON(t *testing.T) {
	value := map[string]any{"password": "correct horse", "secret": []string{"tail one", "tail two"}, "ok": "fine", "count": 3}
	result, err := indentedJSONReply(value)
	require.NoError(t, err)
	reply, err := pluginToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: fixtureName}, "", result)
	require.NoError(t, err)
	for _, shown := range []string{replyBlock(t, reply), string(structuredOf(t, reply))} {
		for _, leaked := range []string{"horse", "correct", "tail one", "tail two"} {
			require.NotContains(t, shown, leaked)
		}
		require.Contains(t, shown, "fine")
	}
	require.Contains(t, replyBlock(t, reply), `"count": 3`, "the text keeps its indentation and its numbers")
}

// TestCatalogSchemasAreNotRedactedByKey: a schema is a declaration. A property that is called password stays a schema.
func TestCatalogSchemasAreNotRedactedByKey(t *testing.T) {
	descriptors := someDescriptors(1, "d")
	descriptors[0].InputSchema = map[string]any{"type": "object", "properties": map[string]any{"password": map[string]any{"type": "string", "minLength": 8}}}
	result, err := catalogResult(sizedContext(agentout.DefaultResponseBytes), fixtureName, "conn-1", askCatalog("", ""), descriptors)
	require.NoError(t, err)
	var answer struct {
		Tools []struct {
			InputSchema struct {
				Properties map[string]map[string]any `json:"properties"`
			} `json:"input_schema"`
		} `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(structuredOf(t, result), &answer))
	require.Equal(t, "string", answer.Tools[0].InputSchema.Properties["password"]["type"])
	require.InDelta(t, 8, answer.Tools[0].InputSchema.Properties["password"]["minLength"], 0)
	require.Contains(t, replyBlock(t, result), `"minLength":8`)
}

// TestATooLargeAnswerOfAToolWithAnOutputSchemaIsAnError: a client that checks output schemas throws on a successful reply with no structured content. Only a host family's tool declares an
// output schema: the tool of a plugin's action advertises none, so its refusal is never an error.
func TestATooLargeAnswerOfAToolWithAnOutputSchemaIsAnError(t *testing.T) {
	huge := textReply(strings.Repeat("x", 400<<10))
	ctx := sizedContext(agentout.MinPersonBytes)
	declared := mustReply(hostToolResult(ctx, ToolInfo{PluginID: fixtureName, Host: true, OutputSchema: map[string]any{"type": "object"}}, huge))
	require.True(t, declared.IsError)
	require.True(t, isRefusal(t, declared))
	plain := mustReply(hostToolResult(ctx, ToolInfo{PluginID: fixtureName, Host: true}, huge))
	require.False(t, plain.IsError)
	require.True(t, isRefusal(t, plain))
	action := mustReply(pluginToolResult(ctx, ToolInfo{PluginID: fixtureName}, "", huge))
	require.False(t, action.IsError)
	require.True(t, isRefusal(t, action))
}

// TestCompletionIsMeasuredAsTheSDKWritesIt: the SDK writes a completion result without the escapes of HTML, so values of ampersands cost one byte each
// and a result that fits whole is whole, with no more to say.
func TestCompletionIsMeasuredAsTheSDKWritesIt(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	values := make([]string, maxCompletionValues)
	for i := range values {
		values[i] = strings.Repeat("&", maxCompletionValueBytes)
	}
	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) { return values, nil }
	got, err := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", ""))
	require.NoError(t, err)
	require.Len(t, got.Completion.Values, maxCompletionValues)
	require.False(t, got.Completion.HasMore, "nothing was left out")
}

// TestRefusalGuidanceNamesWhatTheToolAccepts: the sentence of a reply of which no entry fits names an argument that the tool really has: logs take
// tailLines, events and collections take limit, and scope values take no argument that narrows them.
func TestRefusalGuidanceNamesWhatTheToolAccepts(t *testing.T) {
	ctx := sizedContext(agentout.MinPersonBytes)
	huge := strings.Repeat("x", 20<<10)
	logs := mustReply(resourceReply(ctx, replyTool("logs.CreateSession"), ResourceLogsResult{Reference: fixtureReference(), Logs: &hostlogs.HeadlessResult{Lines: []sdklogs.LogLine{{Content: huge}}}}))
	require.Contains(t, replyBlock(t, logs), "tailLines")
	require.NotContains(t, replyBlock(t, logs), "limit")
	scope := mustReply(resourceReply(ctx, replyTool("resource.ScopeValues"), ResourceScopeValuesResult{Dimension: "namespace", Values: []string{huge}}))
	require.NotContains(t, replyBlock(t, scope), "limit")
	require.Contains(t, replyBlock(t, scope), "raise the reply size")
	events := mustReply(resourceReply(ctx, replyTool(opGetResourceEvents), ResourceEventsResult{Reference: fixtureReference(), Events: []resourcev2.ResourceEvent{{Message: huge}}}))
	require.Contains(t, replyBlock(t, events), "limit")
}

// TestAnEntryHeavyInStrippedCharactersStillFits: the text copy of an entry loses the characters that Quote strips, so an entry is not counted twice
// at its full length.
func TestAnEntryHeavyInStrippedCharactersStillFits(t *testing.T) {
	message := strings.Repeat("\u202e", 2000) // 6,000 bytes in the structured copy, none in the text
	result, err := resourceReply(sizedContext(agentout.MinPersonBytes), replyTool(opGetResourceEvents),
		ResourceEventsResult{Reference: fixtureReference(), Events: []resourcev2.ResourceEvent{{Message: message}}})
	require.NoError(t, err)
	require.False(t, isRefusal(t, result), "the entry fits")
	require.LessOrEqual(t, wireSize(t, result), agentout.MinPersonBytes)
}

// TestAnExactFitReplyStaysUnderTheSizeOnTheWire: the largest reply that the relay measures as fitting is at most the size as the transport carries it,
// for a client that asked for the newest protocol, to which the SDK adds a member to the result.
func TestAnExactFitReplyStaysUnderTheSizeOnTheWire(t *testing.T) {
	f := newProvidersFixture(t)
	const newest = "2026-07-28"
	_, session := postRPC(t, f.harness, "", newest, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+newest+`","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	require.NotEmpty(t, session)
	// The server negotiates down, and keeps the version that the client asked for in its initialization.
	postRPC(t, f.harness, session, "2025-06-18", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	size := agentout.MinPersonBytes
	require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, size))
	base := wireSize(t, resourceReadResult(fixtureInstructions, "text/markdown", asData(fixturePlugin, "resource", "")))
	read := func(k int) []string {
		f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) {
			return agentout.Result{Text: strings.Repeat("n", k)}, nil
		}
		body, _ := postRPC(t, f.harness, session, "2025-06-18", `{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"`+fixtureInstructions+`"}}`)
		return resultsOnTheWire(t, body)
	}
	// The reply that fills the size before the SDK adds its member is shown only if the member fits too, and never goes over on the wire.
	for _, k := range []int{size - base, size - base - resultTypeReserve} {
		for _, onTheWire := range read(k) {
			require.LessOrEqual(t, len(onTheWire), size, "the result as the transport carries it, with %d bytes of text", k)
		}
	}
	shown := read(size - base - resultTypeReserve)
	require.Len(t, shown, 1, "the largest reply that fits with the member is shown")
	require.Contains(t, shown[0], `"resultType":"complete"`, "the client asked for the newest protocol, so the SDK added it")
	require.Empty(t, read(size-base), "one that would fit only without the member is refused")
}

// resultsOnTheWire are the results of the responses in a body of server-sent events.
func resultsOnTheWire(t *testing.T, recorded string) []string {
	t.Helper()
	var results []string
	for _, line := range strings.Split(recorded, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var message struct {
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal([]byte(data), &message) == nil && len(message.Result) > 0 {
			results = append(results, string(message.Result))
		}
	}
	return results
}
