package mcprelay

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	sdklogsv2 "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// TestProviderRepliesObeyTheSizeThePersonSet: the whole result of a read of a resource or a prompt of a provider, as it is written, with its URI and
// the escapes of JSON and of HTML in it, is at most the size that was admitted for the read: the largest reply that fits is shown, and one byte more
// is refused with the fixed sentence, at each size, for text that JSON writes as it is and for text that HTML writes as six bytes for one.
func TestProviderRepliesObeyTheSizeThePersonSet(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	args := map[string]string{"connection": "c1", "kind": "pods"}
	first, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	require.NoError(t, err)
	mime := first.Contents[0].MIMEType
	for _, size := range replySizes() {
		require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, size))
		for _, kind := range []string{"resource", "prompt"} {
			for _, fill := range []string{"a", "&"} {
				wrap := func(text string) any {
					if kind == "resource" {
						return resourceReadResult(fixtureInstructions, mime, text)
					}
					return promptResult(text)
				}
				text := func(k int) string { return asData(fixturePlugin, kind, strings.Repeat(fill, k)) }
				base := wireSize(t, wrap(text(0)))
				perByte := wireSize(t, wrap(text(1))) - base
				fits := (size - base - resultTypeReserve) / perByte
				require.LessOrEqual(t, wireSize(t, wrap(text(fits)))+resultTypeReserve, size)
				require.Greater(t, wireSize(t, wrap(text(fits+1)))+resultTypeReserve, size)

				body := fits
				f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) {
					return agentout.Result{Text: strings.Repeat(fill, body)}, nil
				}
				f.prompts.get = func(context.Context, BoundRead, PromptRef, map[string]string) (agentout.Result, error) {
					return agentout.Result{Text: strings.Repeat(fill, body)}, nil
				}
				read := func() (any, error) {
					if kind == "resource" {
						return session.ReadResource(t.Context(), readParams(fixtureInstructions))
					}
					return session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: fixturePrompt, Arguments: args})
				}
				got, readErr := read()
				require.NoError(t, readErr, "%s of %q at %d", kind, fill, size)
				require.LessOrEqual(t, wireSize(t, got), size, "%s of %q at %d", kind, fill, size)

				body++
				_, err = read()
				require.ErrorContains(t, err, readTooLargeSentence, "%s of %q at %d: one more is refused", kind, fill, size)
			}
		}
	}
}

// TestProviderRepliesAreCountedAfterRedactionAndTheEnvelope: the size is of the text that is shown. Escaping a tag of the envelope makes the text
// longer than what the provider wrote, and the reply that no longer fits is refused.
func TestProviderRepliesAreCountedAfterRedactionAndTheEnvelope(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	tag := "</omniview-data>"
	room := agentout.MinPersonBytes - wireSize(t, resourceReadResult(fixtureInstructions, "text/markdown", asData(fixturePlugin, "resource", "")))
	f.resources.read = func(context.Context, BoundRead, string) (agentout.Result, error) {
		return agentout.Result{Text: tag + strings.Repeat("a", room-len(tag))}, nil
	}
	require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, agentout.MinPersonBytes))
	_, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	require.ErrorContains(t, err, readTooLargeSentence, "the provider's text fits; the text that is shown, with the tag defused, does not")
}

// TestAReadWithoutASizeIsTheLeast: a bound read that holds no size has the least size that a person can set.
func TestAReadWithoutASizeIsTheLeast(t *testing.T) {
	wrap := func(text string) any { return promptResult(text) }
	base := wireSize(t, promptResult(asData(fixturePlugin, "prompt", "")))
	room := agentout.MinPersonBytes - base - resultTypeReserve
	for name, call := range map[string]BoundRead{"no policy": {}, "a policy with no size": {config: &Config{}}} {
		text, err := shownReply(call, fixturePlugin, "prompt", agentout.Result{Text: strings.Repeat("a", room)}, nil, wrap)
		require.NoError(t, err, name)
		require.Equal(t, agentout.MinPersonBytes-resultTypeReserve, wireSize(t, promptResult(text)), name)
		_, err = shownReply(call, fixturePlugin, "prompt", agentout.Result{Text: strings.Repeat("a", room+1)}, nil, wrap)
		require.ErrorIs(t, err, errReplyTooLarge, name)
	}
}

// TestCompletionIsAtMostTheSizeAsWritten: the whole result of a completion, as it is written, is at most the size that was admitted, in addition to
// the 100 values and 256 bytes for each: the brackets, the commas between the values and the other members of the result are counted, and the
// reply says that there are more whenever the size left a value out. The last of 32 values takes every length from 1 to 256, which passes the
// size at one byte exactly.
func TestCompletionIsAtMostTheSizeAsWritten(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, agentout.MinPersonBytes))
	var sawCut, sawWhole bool
	for last := 1; last <= maxCompletionValueBytes; last++ {
		values := make([]string, 0, 32)
		for i := range 31 {
			values = append(values, strconv.Itoa(1000+i)+strings.Repeat("v", maxCompletionValueBytes-4))
		}
		values = append(values, strings.Repeat("w", last))
		f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) { return values, nil }
		got, err := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", ""))
		require.NoError(t, err)
		f.audited() // the fixture keeps 256 audit events and nothing reads them here
		require.LessOrEqual(t, wireSize(t, got), agentout.MinPersonBytes, "the last value is %d bytes", last)
		require.Equal(t, values[:len(got.Completion.Values)], got.Completion.Values, "whole values, in order")
		require.Equal(t, 32, got.Completion.Total)
		require.Equal(t, len(got.Completion.Values) < len(values), got.Completion.HasMore, "has more whenever the size left a value out")
		sawCut, sawWhole = sawCut || got.Completion.HasMore, sawWhole || !got.Completion.HasMore
	}
	require.True(t, sawCut && sawWhole, "the lengths pass the size")

	values := make([]string, 150)
	for i := range values {
		values[i] = strconv.Itoa(1000+i) + strings.Repeat("v", maxCompletionValueBytes-4)
	}
	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) { return values, nil }
	var offered []int
	for _, size := range replySizes() {
		require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, size))
		got, err := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", ""))
		require.NoError(t, err)
		require.LessOrEqual(t, wireSize(t, got), size, "at %d", size)
		require.LessOrEqual(t, len(got.Completion.Values), maxCompletionValues)
		require.True(t, got.Completion.HasMore)
		offered = append(offered, len(got.Completion.Values))
	}
	require.Less(t, offered[0], offered[1], "a larger size offers more")
	require.Equal(t, maxCompletionValues, offered[2], "the count caps the rest")
}

// TestPluginToolReplyThroughTheRelayObeysTheSize: a plugin's tool answers text of any length through the relay, at each size: the largest reply that
// fits is shown, one byte more is the refusal, and the whole result, as written, is at most the size, with the provenance in it.
func TestPluginToolReplyThroughTheRelayObeysTheSize(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	call := func() *mcp.CallToolResult {
		result, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}}, true)
		require.NoError(t, err)
		return result
	}
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		for _, fill := range []string{"n", "&"} {
			wrap := func(k int) *mcp.CallToolResult {
				return mustReply(pluginToolResult(sizedContext(size), ToolInfo{PluginID: "alpha"}, "", stringReply(t, strings.Repeat(fill, k))))
			}
			base := wireSize(t, wrap(0))
			fits := (size - base - resultTypeReserve) / (wireSize(t, wrap(1)) - base)
			// The answer is a tagged value, written as JSON: the fill is shown as it is written there.
			written, err := json.Marshal(strings.Repeat(fill, 5))
			require.NoError(t, err)
			shown := string(written[1 : len(written)-1])
			h.hub.mu.Lock()
			h.hub.reply = func(resourcev2.ActionRequest) resourcev2.Value {
				return resourcev2.Value{Kind: "string", String: strings.Repeat(fill, fits)}
			}
			h.hub.mu.Unlock()
			result := call()
			require.False(t, result.IsError)
			require.LessOrEqual(t, wireSize(t, result), size, "at %d of %q", size, fill)
			require.NotNil(t, result.Content)
			require.Contains(t, blockText(t, result.Content[0]), shown, "a reply that fits is shown")
			require.Equal(t, map[string]any{"plugin": "alpha", "kind": "tool"}, result.Meta[provenanceKey], "ids only, and no connection for a tool that has none")

			h.hub.mu.Lock()
			h.hub.reply = func(resourcev2.ActionRequest) resourcev2.Value {
				return resourcev2.Value{Kind: "string", String: strings.Repeat(fill, fits+1)}
			}
			h.hub.mu.Unlock()
			result = call()
			require.False(t, result.IsError)
			require.Nil(t, result.StructuredContent)
			require.LessOrEqual(t, wireSize(t, result), size)
			require.NotContains(t, blockText(t, result.Content[0]), shown, "nothing of it is shown")
			require.Contains(t, blockText(t, result.Content[0]), `"budget":{"responseBytes":`+strconv.Itoa(size)+`}`, "it names the budget that refused it")
		}
	}
}

// stringReply is the reply that the relay makes of a plugin's action that answers the string text: the encoded value as the text and as the structured content.
func stringReply(t testing.TB, text string) *toolcatalog.Reply {
	t.Helper()
	encoded, err := json.Marshal(resourcev2.Value{Kind: "string", String: text})
	require.NoError(t, err)
	return &toolcatalog.Reply{Content: []toolcatalog.Text{{Text: string(encoded)}}, StructuredContent: encoded, IsError: false, ErrorCode: ""}
}

// TestPluginActionErrorThroughTheRelayIsTheHostsSentence: a plugin's action that fails is the host's sentence and nothing of the plugin's text, at most the size as written.
func TestPluginActionErrorThroughTheRelayIsTheHostsSentence(t *testing.T) {
	h := newHarness(t)
	session := h.connect(t, nil)
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		h.hub.mu.Lock()
		h.hub.callErr = resourcev2.NewError("TIMEOUT", strings.Repeat("&", 3*size)+" token=abc123secret")
		h.hub.mu.Unlock()
		result, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{}}, true)
		require.NoError(t, err)
		require.True(t, result.IsError)
		require.LessOrEqual(t, wireSize(t, result), size)
		require.Equal(t, callTimedOut, blockText(t, result.Content[0]))
		require.Len(t, result.Content, 1)
		require.NotContains(t, wireTextOf(t, result), "abc123secret", "nothing of the plugin's text reaches the agent")
		require.NotContains(t, wireTextOf(t, result), "&&&&&")
	}
}

// TestListConnectionsThroughTheRelayObeysTheSize: the list of connections, as written, is at most the size. Every connection is listed by id and name
// when any list is, and one that cannot list them all is the refusal that says to raise the size.
func TestListConnectionsThroughTheRelayObeysTheSize(t *testing.T) {
	h := newHarness(t)
	fake := h.hub.fakeConnections
	many := make([]sdktypes.Connection, 1000)
	for i := range many {
		many[i] = sdktypes.Connection{ID: "c" + strconv.Itoa(i), Name: "Cluster " + strconv.Itoa(i), Description: strings.Repeat("&", 100)}
	}
	fake.connections["kubernetes"] = many
	session := h.connect(t, nil)
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "kubernetes_list_connections", Arguments: map[string]any{}})
		require.NoError(t, err)
		require.LessOrEqual(t, wireSize(t, result), size, "at %d", size)
		if result.StructuredContent == nil {
			require.Less(t, size, agentout.MaxResponseBytes, "a thousand connections by id and name fit the most")
			require.Contains(t, blockText(t, result.Content[0]), askRaiseSize)
			continue
		}
		var answer struct {
			Connections []struct {
				ID string `json:"id"`
			} `json:"connections"`
		}
		raw, marshalErr := json.Marshal(result.StructuredContent)
		require.NoError(t, marshalErr)
		require.NoError(t, json.Unmarshal(raw, &answer))
		require.Len(t, answer.Connections, len(many), "every connection is listed")
	}
}

// TestRefusalsThroughTheRelayAreAtMostTheSize: a refusal that says an id that the agent made up, and every error of the protocol that says a name, is
// small, at each size.
func TestRefusalsThroughTheRelayAreAtMostTheSize(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	huge := strings.Repeat("g", 300<<10)
	for _, size := range replySizes() {
		require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, size))
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "kubernetes_list_namespaces", Arguments: map[string]any{"connection_id": huge}})
		require.NoError(t, err)
		require.True(t, result.IsError)
		require.LessOrEqual(t, wireSize(t, result), size, "at %d", size)
		require.Less(t, wireSize(t, result), 1<<10, "the id is cut to a small bound")
		require.NotContains(t, blockText(t, result.Content[0]), huge)
		require.Contains(t, blockText(t, result.Content[0]), errorCut, "what the agent wrote is cut to a small bound")
	}
	for name, err := range map[string]error{
		"an unknown prompt":    second(session.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: huge})),
		"a prompt to complete": second(session.Complete(t.Context(), completePrompt(huge, "x", ""))),
		"a missing resource":   second(session.ReadResource(t.Context(), readParams("omniview://nothing/"+huge))),
		"an unknown tool":      second(session.CallTool(t.Context(), &mcp.CallToolParams{Name: huge, Arguments: map[string]any{}})),
	} {
		require.Error(t, err, name)
		require.Less(t, len(err.Error()), 2<<10, name)
	}
}

func second[T any](_ T, err error) error { return err }

// TestTelemetryRepliesThroughTheRelayObeyTheSize: the events, the metrics and the health of a resource, asked through the relay, are at most the
// size as written, at each size, for text that HTML writes as six bytes for one.
func TestTelemetryRepliesThroughTheRelayObeyTheSize(t *testing.T) {
	h := newHarness(t)
	controller, source := generatedController(t)
	source.gets = true
	service := newLaneService(t, controller)
	service.events = someEvents(256, "&")
	service.health = &resourcev2.ResourceHealth{Message: strings.Repeat("&", 400<<10)}
	metrics := &fakeMetricReader{response: &sdkmetric.QueryResponse{Success: true, Results: []sdkmetric.MetricResult{
		{TimeSeries: &sdkmetric.TimeSeries{MetricID: "cpu", DataPoints: somePoints(10000)}},
	}}}
	h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
	h.relay.connections = &laneHTTPConnections{
		fakeConnections: &fakeConnections{
			Service:     service,
			connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}},
		},
		observer: service,
	}
	h.relay.metrics = metrics
	h.relay.resync()
	session := h.connect(t, nil)
	tools := laneTools(t, service, ResourceReaders{Metrics: metrics})
	events := findGenerated(t, tools, "route-a", opGetResourceEvents)
	metric := findGenerated(t, tools, "route-a", opMetricQuery)
	call := func(operation string, arguments map[string]any) *mcp.CallToolResult {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
			Name:      "fixture_resource_telemetry",
			Arguments: map[string]any{"connection_id": "route-a", "operation": operation, "resource_type": "opaque/items", "arguments": arguments},
		})
		require.NoError(t, err)
		require.False(t, result.IsError, "%v", result.Content)
		return result
	}
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		for name, result := range map[string]*mcp.CallToolResult{
			"events": call("events", map[string]any{"reference": laneReference(events, "opaque/items"), "limit": 256}),
			"health": call("health", map[string]any{"reference": laneReference(events, "opaque/items")}),
			"metrics": call("metrics", map[string]any{"reference": laneReference(metric, "opaque/items"), "metricIDs": []string{"cpu"}, "shape": "timeseries",
				"startTime": "2026-10-30T12:00:00Z", "endTime": "2026-10-30T12:10:00Z"}),
		} {
			require.LessOrEqual(t, wireSize(t, result), size, "%s at %d", name, size)
			require.Len(t, result.Content, 1, name)
			dataIn(t, blockText(t, result.Content[0]))
		}
	}
}

// TestLogsThroughTheRelayObeyTheSize: a log read of 5,000 lines, asked through the relay, is at most the size as written, at each size, and keeps
// the newest lines.
func TestLogsThroughTheRelayObeyTheSize(t *testing.T) {
	lines := someLines(5000, "&")
	v1, v2 := &fakeLogsV1{handlers: fixtureItemsV1(), result: &hostlogs.HeadlessResult{Lines: lines}}, &fakeLogsV2{plugins: map[string][]sdklogsv2.ResourceInfo{"another": nil}}
	service, tools := logsTools(t, ResourceReaders{Logs: v1, LogsV2: v2})
	require.Len(t, tools, 1)
	h := newHarness(t)
	h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
	h.relay.connections = &laneHTTPConnections{
		fakeConnections: &fakeConnections{
			Service:     service,
			connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}},
		},
		observer: service,
	}
	h.relay.logs, h.relay.logsV2 = v1, v2
	h.relay.resync()
	session := h.connect(t, nil)
	var kept []int
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
			Name: "fixture_resource_telemetry",
			Arguments: map[string]any{"connection_id": "route-a", "operation": "logs", "resource_type": "opaque/items",
				"arguments": map[string]any{"reference": laneReference(tools[0], "opaque/items"), "tailLines": 5000}},
		})
		require.NoError(t, err)
		require.False(t, result.IsError, "%v", result.Content)
		require.LessOrEqual(t, wireSize(t, result), size, "at %d", size)
		var answer struct {
			Logs struct {
				Lines []struct {
					Content string `json:"content"`
				} `json:"lines"`
			} `json:"logs"`
		}
		raw, marshalErr := json.Marshal(result.StructuredContent)
		require.NoError(t, marshalErr)
		require.NoError(t, json.Unmarshal(raw, &answer))
		require.NotEmpty(t, answer.Logs.Lines)
		require.Equal(t, lines[len(lines)-1].Content, answer.Logs.Lines[len(answer.Logs.Lines)-1].Content, "the newest line is kept")
		kept = append(kept, len(answer.Logs.Lines))
	}
	require.Less(t, kept[0], kept[1])
	require.Less(t, kept[1], kept[2])
}

// TestGroupedRepliesThroughTheRelayObeyTheSize: the catalog and a collection of a plugin's resources, asked through the relay, are at most the size as
// written, at each size; a catalog that is cut lists every resource type.
func TestGroupedRepliesThroughTheRelayObeyTheSize(t *testing.T) {
	h, _, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, typeCount: 40}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_read", ToolOverride{Confirm: new(true)}))
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "alpha_resource_discover", ToolOverride{Confirm: new(true)}))
	startRoute(t, h)
	session := h.connect(t, nil)
	var types []int
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		catalog, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{
			Name: "alpha_resource_discover", Arguments: map[string]any{"connection_id": "route-a", "operation": "catalog", "arguments": map[string]any{}},
		}, true)
		require.NoError(t, err)
		require.False(t, catalog.IsError, "%v", catalog.Content)
		require.LessOrEqual(t, wireSize(t, catalog), size, "the catalog at %d", size)
		var answer struct {
			Types []string   `json:"types"`
			Cut   *cutNotice `json:"cut"`
		}
		raw, marshalErr := json.Marshal(catalog.StructuredContent)
		require.NoError(t, marshalErr)
		require.NoError(t, json.Unmarshal(raw, &answer))
		if answer.Cut != nil {
			require.Equal(t, size, answer.Cut.Budget.ResponseBytes)
			types = append(types, len(answer.Types))
		}

		collection, err := h.presenter.call(t.Context(), t, session, &mcp.CallToolParams{
			Name: "alpha_resource_read", Arguments: map[string]any{"connection_id": "route-a", "operation": "enumerate", "resource_type": "opaque/items",
				"arguments": map[string]any{"limit": 500}},
		}, true)
		require.NoError(t, err)
		require.False(t, collection.IsError, "%v", collection.Content)
		require.LessOrEqual(t, wireSize(t, collection), size, "the collection at %d", size)
	}
	require.NotEmpty(t, types, "a catalog of 40 types is cut at the least size")
	for _, count := range types {
		require.Equal(t, types[0], count, "every cut catalog lists every type")
	}
	require.Greater(t, types[0], 1)
}
