package mcprelay

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	logsv2 "github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdklogsv2 "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// A logs tool is bound to the contract its plugin serves: log contract v2 for a plugin the host's v2 controller holds, and only that one, and contract v1 for every other plugin. The agent's tool, and what it answers, are
// the same whichever contract serves it.

// fakeLogsV1 is the host's v1 logs controller: the plugins it holds are the ones it says handlers of, and it answers the lines it was given.
type fakeLogsV1 struct {
	handlers map[string][]sdklogs.Handler
	result   *hostlogs.HeadlessResult

	mu    sync.Mutex
	calls []sdklogs.CreateSessionOptions
}

func (f *fakeLogsV1) GetSupportedResources(pluginID string) []sdklogs.Handler {
	return f.handlers[pluginID]
}

func (f *fakeLogsV1) ReadResourceLogs(_ context.Context, _ string, opts sdklogs.CreateSessionOptions) (*hostlogs.HeadlessResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, opts)
	return f.result, nil
}

func (f *fakeLogsV1) asked() []sdklogs.CreateSessionOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sdklogs.CreateSessionOptions(nil), f.calls...)
}

// fakeLogsV2 is the host's v2 logs controller: the plugins it holds are the ones it says resources of.
type fakeLogsV2 struct {
	plugins map[string][]sdklogsv2.ResourceInfo
	result  *hostlogs.HeadlessResult

	mu    sync.Mutex
	calls []logsv2.HeadlessRequest
}

func (f *fakeLogsV2) HasPlugin(pluginID string) bool {
	_, held := f.plugins[pluginID]
	return held
}

func (f *fakeLogsV2) GetSupportedResources(pluginID string) []sdklogsv2.ResourceInfo {
	return f.plugins[pluginID]
}

func (f *fakeLogsV2) ReadResourceLogs(_ context.Context, _ string, request logsv2.HeadlessRequest) (*hostlogs.HeadlessResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, request)
	return f.result, nil
}

func (f *fakeLogsV2) asked() []logsv2.HeadlessRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]logsv2.HeadlessRequest(nil), f.calls...)
}

// aLogsResult is what a read of the logs of one resource answers, as either contract does.
func aLogsResult() *hostlogs.HeadlessResult {
	return &hostlogs.HeadlessResult{
		Lines: []sdklogs.LogLine{{
			SessionID: "session", SourceID: "pod/container", Labels: map[string]string{"pod": "pod", "container": "container"},
			Timestamp: time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC), Content: "hello", Origin: sdklogs.LogLineOriginCurrent, Level: sdklogs.LogLevelInfo,
		}},
		Truncated: false, SourceMayBeTruncated: true,
	}
}

// fixtureItemsV1 and fixtureItemsV2 say that the fixture plugin has logs for its items, as contract v1 and as contract v2 say it.
func fixtureItemsV1() map[string][]sdklogs.Handler {
	return map[string][]sdklogs.Handler{"fixture": {{Plugin: "fixture", Resource: "opaque/items"}}}
}

func fixtureItemsV2() map[string][]sdklogsv2.ResourceInfo {
	return map[string][]sdklogsv2.ResourceInfo{"fixture": {{Resource: "opaque/items"}}}
}

// logsToolsOf are the logs tools of the route "route-a" that the catalog of the fixture plugin in the service advertises.
func logsToolsOf(t *testing.T, service *laneService, readers ResourceReaders) []ToolInfo {
	t.Helper()
	var found []ToolInfo
	for _, tool := range laneTools(t, service, readers) {
		if tool.Resource.Route.Connection == "route-a" && tool.Resource.Operation == "logs.CreateSession" {
			found = append(found, tool)
		}
	}
	return found
}

// logsTools are the logs tools of a catalog of the fixture plugin, and the service that built them.
func logsTools(t *testing.T, readers ResourceReaders) (*laneService, []ToolInfo) {
	t.Helper()
	ctrl, _ := generatedController(t)
	service := newLaneService(t, ctrl)
	return service, logsToolsOf(t, service, readers)
}

func TestALogsToolIsBoundToTheContractItsPluginServesAndToOneOnly(t *testing.T) {
	for name, c := range map[string]struct {
		v1       map[string][]sdklogs.Handler
		v2       map[string][]sdklogsv2.ResourceInfo
		noV2Lane bool
		lane     string
	}{
		"a plugin that serves v1":                             {v1: fixtureItemsV1(), v2: map[string][]sdklogsv2.ResourceInfo{"another": {{Resource: "opaque/items"}}}, lane: "v1"},
		"a plugin that serves v2":                             {v2: fixtureItemsV2(), lane: "v2"},
		"a plugin that serves both is read through v2 only":   {v1: fixtureItemsV1(), v2: fixtureItemsV2(), lane: "v2"},
		"a v2 plugin that does not support the type has none": {v1: fixtureItemsV1(), v2: map[string][]sdklogsv2.ResourceInfo{"fixture": {{Resource: "opaque/other"}}}, lane: ""},
		"a host with no v2 controller":                        {v1: fixtureItemsV1(), noV2Lane: true, lane: "v1"},
		"a plugin that serves neither":                        {lane: ""},
	} {
		t.Run(name, func(t *testing.T) {
			v1, v2 := &fakeLogsV1{handlers: c.v1}, &fakeLogsV2{plugins: c.v2}
			readers := ResourceReaders{Logs: v1}
			if !c.noV2Lane {
				readers.LogsV2 = v2
			}

			_, tools := logsTools(t, readers)

			if c.lane == "" {
				assert.Empty(t, tools)
				return
			}
			require.Len(t, tools, 1)
			binding := tools[0].Resource
			switch c.lane {
			case "v1":
				assert.Same(t, v1, binding.Logs)
				assert.Nil(t, binding.LogsV2)
			case "v2":
				assert.Same(t, v2, binding.LogsV2)
				assert.Nil(t, binding.Logs, "a plugin that serves v2 is never read through v1")
			}
			assert.True(t, tools[0].ReadOnly)
		})
	}
}

func TestTheArgumentsOfALogsToolAreTheOnesTheReaderItIsBoundToIsCalledWith(t *testing.T) {
	arguments := func(tool ToolInfo) map[string]any {
		return map[string]any{
			"reference": laneReference(tool, "opaque/items"), "tailLines": 7, "target": "main",
			"resourceData": map[string]any{"kind": "string", "value": "the resource as the agent saw it"},
		}
	}
	data := resourcev2.Value{Kind: "string", String: "the resource as the agent saw it"}
	route := resourcev2.AccessRoute{Connection: "route-a"}

	t.Run("v2", func(t *testing.T) {
		v1, v2 := &fakeLogsV1{handlers: fixtureItemsV1(), result: aLogsResult()}, &fakeLogsV2{plugins: fixtureItemsV2(), result: aLogsResult()}
		service, tools := logsTools(t, ResourceReaders{Logs: v1, LogsV2: v2})
		require.Len(t, tools, 1)

		_, err := laneCall(t, service, tools[0], arguments(tools[0]))

		require.NoError(t, err)
		require.Len(t, v2.asked(), 1)
		request := v2.asked()[0]
		assert.Equal(t, "opaque/items", request.ResourceKey)
		assert.Equal(t, "item", request.ResourceID)
		require.NotNil(t, request.Reference)
		assert.Equal(t, "item", request.Reference.Address.ID)
		assert.Equal(t, "opaque/items", request.Reference.Address.Type)
		assert.Equal(t, &route, request.Route)
		assert.Equal(t, &data, request.ResourceData)
		assert.Equal(t, "main", request.Target)
		assert.Equal(t, int64(7), request.TailLines)
		assert.Empty(t, v1.asked(), "the read of a v2 plugin never reaches v1")
	})
	t.Run("v1", func(t *testing.T) {
		v1, v2 := &fakeLogsV1{handlers: fixtureItemsV1(), result: aLogsResult()}, &fakeLogsV2{plugins: map[string][]sdklogsv2.ResourceInfo{"another": nil}, result: aLogsResult()}
		service, tools := logsTools(t, ResourceReaders{Logs: v1, LogsV2: v2})
		require.Len(t, tools, 1)

		_, err := laneCall(t, service, tools[0], arguments(tools[0]))

		require.NoError(t, err)
		require.Len(t, v1.asked(), 1)
		opts := v1.asked()[0]
		assert.Equal(t, "opaque/items", opts.ResourceKey)
		assert.Equal(t, "item", opts.ResourceID)
		require.NotNil(t, opts.Reference)
		assert.Equal(t, "item", opts.Reference.Address.ID)
		assert.Equal(t, &route, opts.Route)
		assert.Equal(t, &data, opts.ResourceData)
		assert.Equal(t, sdklogs.LogSessionOptions{Target: "main", TailLines: 7}, opts.Options, "a read does not follow")
		assert.Empty(t, v2.asked())
	})
}

func TestALogsToolAnswersTheSameShapeWhicheverContractServesIt(t *testing.T) {
	// One catalog: a reference is bound to the authority of the catalog it was advertised in.
	ctrl, _ := generatedController(t)
	service := newLaneService(t, ctrl)
	answer := func(t *testing.T, readers ResourceReaders) []byte {
		t.Helper()
		tools := logsToolsOf(t, service, readers)
		require.Len(t, tools, 1)
		value, err := laneCall(t, service, tools[0], map[string]any{"reference": laneReference(tools[0], "opaque/items")})
		require.NoError(t, err)
		result, ok := value.(ResourceLogsResult)
		require.True(t, ok)
		encoded, marshalErr := json.Marshal(result)
		require.NoError(t, marshalErr)
		return encoded
	}

	fromV1 := answer(t, ResourceReaders{Logs: &fakeLogsV1{handlers: fixtureItemsV1(), result: aLogsResult()}})
	fromV2 := answer(t, ResourceReaders{LogsV2: &fakeLogsV2{plugins: fixtureItemsV2(), result: aLogsResult()}})

	assert.JSONEq(t, string(fromV1), string(fromV2))
	var shape struct {
		Route     map[string]any `json:"route"`
		Reference map[string]any `json:"reference"`
		Logs      map[string]any `json:"logs"`
	}
	require.NoError(t, json.Unmarshal(fromV2, &shape))
	assert.Equal(t, map[string]any{"connection": "route-a"}, shape.Route)
	assert.Contains(t, shape.Reference, "address")
	assert.JSONEq(t, `{
		"lines": [{
			"session_id": "session", "source_id": "pod/container", "labels": {"pod": "pod", "container": "container"},
			"timestamp": "2026-12-01T10:00:00Z", "content": "hello", "origin": 0, "level": 3
		}],
		"truncated": false, "source_may_be_truncated": true
	}`, string(mustJSON(t, shape.Logs)))
}

func TestALogsToolOfAPluginThatServesV2IsReadThroughV2OverHTTPAndOneThatServesV1ThroughV1(t *testing.T) {
	for name, c := range map[string]struct {
		v2     map[string][]sdklogsv2.ResourceInfo
		wantV1 int
		wantV2 int
	}{
		"v2": {v2: fixtureItemsV2(), wantV1: 0, wantV2: 1},
		"v1": {v2: map[string][]sdklogsv2.ResourceInfo{"another": nil}, wantV1: 1, wantV2: 0},
	} {
		t.Run(name, func(t *testing.T) {
			v1, v2 := &fakeLogsV1{handlers: fixtureItemsV1(), result: aLogsResult()}, &fakeLogsV2{plugins: c.v2, result: aLogsResult()}
			// The relay and the tool the agent calls are made by one service: a reference is bound to the authority of the catalog it was advertised in.
			service, tools := logsTools(t, ResourceReaders{Logs: v1, LogsV2: v2})
			require.Len(t, tools, 1)
			tool := tools[0]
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
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			result, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name: "fixture_resource_telemetry",
				Arguments: map[string]any{
					"connection_id": "route-a", "operation": "logs", "resource_type": "opaque/items",
					"arguments": map[string]any{"reference": laneReference(tool, "opaque/items"), "tailLines": 5},
				},
			})

			require.NoError(t, err)
			require.False(t, result.IsError)
			var answer ResourceLogsResult
			require.NoError(t, json.Unmarshal(mustJSON(t, result.StructuredContent), &answer))
			require.NotNil(t, answer.Logs)
			require.Len(t, answer.Logs.Lines, 1)
			assert.Equal(t, "hello", answer.Logs.Lines[0].Content)
			assert.Equal(t, "pod/container", answer.Logs.Lines[0].SourceID)
			assert.Len(t, v1.asked(), c.wantV1)
			assert.Len(t, v2.asked(), c.wantV2)
		})
	}
}
