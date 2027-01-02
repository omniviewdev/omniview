package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// fakeLogs says the logs signals of plugins, and answers the lines it was given.
type fakeLogs struct {
	signals map[string][]signals.Descriptor
	result  *ResourceLogs
	err     error

	mu    sync.Mutex
	calls []ResourceLogsRequest
}

func (f *fakeLogs) LogSignals(_ context.Context, pluginID string, _ resourcev2.AccessRoute) ([]signals.Descriptor, error) {
	return f.signals[pluginID], f.err
}

func (f *fakeLogs) ReadResourceLogs(_ context.Context, _ string, request ResourceLogsRequest) (*ResourceLogs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, request)
	return f.result, nil
}

func (f *fakeLogs) asked() []ResourceLogsRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ResourceLogsRequest(nil), f.calls...)
}

// itemLogs is a logs signal of the fixture plugin for resources of a type.
func itemLogs(id, typ string) signals.Descriptor {
	return signals.Descriptor{
		ID: id, Kind: signals.KindLogs, Display: "Logs", Source: hubtest.Source("fixture"), SelectsRows: true,
		Applies:    signals.Applies{Targets: []signals.Target{{Provider: "fixture-native", Type: typ}}},
		Dimensions: []signals.Dimension{{Key: "pod"}, {Key: "container"}},
	}
}

// fixtureLogSignals says that the fixture plugin has logs for its items.
func fixtureLogSignals() map[string][]signals.Descriptor {
	return map[string][]signals.Descriptor{"fixture": {itemLogs("fixture.logs", "opaque/items")}}
}

func aLogsResult() *ResourceLogs {
	return &ResourceLogs{Lines: []LogLine{{SourceID: "pod/container", Content: "hello"}}}
}

// logsToolsOf are the logs tools of the route "route-a" that the catalog of the fixture plugin in the service advertises.
func logsToolsOf(t *testing.T, service *laneService, readers ResourceReaders) []ToolInfo {
	t.Helper()
	var found []ToolInfo
	for _, tool := range laneTools(t, service, readers) {
		if tool.Resource.Route.Connection == "route-a" && tool.Resource.Operation == opLogsCreateSession {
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

func TestATypeHasALogsToolWhenALogsSignalOfItsPluginIsOfIt(t *testing.T) {
	for name, c := range map[string]struct {
		signals []signals.Descriptor
		want    string
	}{
		"one signal":              {signals: []signals.Descriptor{itemLogs("a", "opaque/items")}, want: "a"},
		"the first of two":        {signals: []signals.Descriptor{itemLogs("a", "opaque/other"), itemLogs("b", "*"), itemLogs("c", "opaque/items")}, want: "b"},
		"a signal of other types": {signals: []signals.Descriptor{itemLogs("a", "opaque/other")}},
		"none":                    {},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeLogs{signals: map[string][]signals.Descriptor{"fixture": c.signals}}
			_, tools := logsTools(t, ResourceReaders{Logs: reader})
			if c.want == "" {
				require.Empty(t, tools)
				return
			}
			require.Len(t, tools, 1)
			assert.Same(t, reader, tools[0].Resource.Logs)
			assert.Equal(t, c.want, tools[0].Resource.LogSignal.ID)
			assert.True(t, tools[0].ReadOnly)
		})
	}
}

func TestACatalogWhoseLogsCouldNotBeAskedForFails(t *testing.T) {
	ctrl, _ := generatedController(t)
	_, err := BuildResourceCatalogWithReaders(
		invocation.HostContext(t.Context()), newLaneService(t, ctrl), []ResourceRoute{{PluginID: "fixture", Route: resourcev2.AccessRoute{Connection: "route-a"}}},
		ResourceReaders{Logs: &fakeLogs{err: resourcev2.NewError(codeUnavailable, "")}},
	)
	require.Equal(t, codeUnavailable, resourcev2.ErrorCode(err))
}

func TestALogsToolReadsWithItsArguments(t *testing.T) {
	reader := &fakeLogs{signals: fixtureLogSignals(), result: aLogsResult()}
	service, tools := logsTools(t, ResourceReaders{Logs: reader})
	require.Len(t, tools, 1)
	arguments := map[string]any{"reference": laneReference(tools[0], "opaque/items"), "tailLines": 7, "target": "main"}

	value, err := laneCall(t, service, tools[0], arguments)

	require.NoError(t, err)
	result, ok := value.(ResourceLogsResult)
	require.True(t, ok)
	assert.Equal(t, reader.result, result.Logs)
	require.Len(t, reader.asked(), 1)
	request := reader.asked()[0]
	assert.Equal(t, "fixture.logs", request.Signal.ID)
	assert.Equal(t, resourcev2.AccessRoute{Connection: "route-a"}, request.Route)
	assert.Equal(t, "item", request.Reference.Address.ID)
	assert.Equal(t, "main", request.Target)
	assert.Equal(t, int64(7), request.TailLines)

	arguments["resourceData"] = map[string]any{"kind": "null"}
	_, err = laneCall(t, service, tools[0], arguments)
	require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err), "the reference alone names the resource")
}

func TestATargetIsOfferedForASignalThatSelectsItsSources(t *testing.T) {
	signal := itemLogs("logs", "opaque/items")
	for _, selects := range []bool{true, false} {
		signal.SelectsRows = selects
		_, tools := logsTools(t, ResourceReaders{Logs: &fakeLogs{signals: map[string][]signals.Descriptor{"fixture": {signal}}}})
		require.Len(t, tools, 1)
		properties, ok := tools[0].InputSchema["properties"].(map[string]any)
		require.True(t, ok)
		_, offered := properties["target"]
		assert.Equal(t, selects, offered)
		assert.Contains(t, properties, "tailLines")
	}
}

func TestALogsToolIsReadOverHTTP(t *testing.T) {
	reader := &fakeLogs{signals: fixtureLogSignals(), result: aLogsResult()}
	// The relay and the tool the agent calls are made by one service: a reference is bound to the authority of the catalog it was advertised in.
	service, tools := logsTools(t, ResourceReaders{Logs: reader})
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
	h.relay.logs = reader
	h.relay.resync()
	session := h.connect(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "fixture_resource_telemetry",
		Arguments: map[string]any{
			"connection_id": "route-a", "operation": "logs", "resource_type": "opaque/items",
			"arguments": map[string]any{"reference": laneReference(tools[0], "opaque/items"), "tailLines": 5},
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
	require.Len(t, reader.asked(), 1)
}

// logsRig is the reader over the real hub: a plugin with a logs and a numeric signal, and another whose logs signal is bound to
// the same connection. The hub's own policy lets no agent read any connection.
type logsRig struct {
	reader     *SignalLogs
	own, bound *hubtest.Fake
	admitted   []invocation.Kind
	refusal    error
	gone       error
}

func newLogsRig(t *testing.T) *logsRig {
	t.Helper()
	rig := &logsRig{own: hubtest.NewFake(), bound: hubtest.NewFake()}
	cpu := itemLogs("fixture.cpu", "opaque/items")
	cpu.Kind, cpu.Unit, cpu.SelectsRows, cpu.Dimensions = signals.KindNumeric, "cores", false, nil
	rig.own.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{cpu, itemLogs("fixture.logs", "opaque/items")}})
	other := itemLogs("other.logs", "opaque/items")
	other.Source = hubtest.Source("other")
	rig.bound.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{other}})
	signalHub, err := hub.New(hub.Config{
		Providers: hubtest.Providers{"fixture": rig.own, "other": rig.bound}, Policy: hubtest.Policy(nil),
		Sources: func(access.Key) []access.Key { return []access.Key{{Plugin: "other", Connection: "c2"}} },
	})
	require.NoError(t, err)
	t.Cleanup(signalHub.Close)
	rig.reader = &SignalLogs{
		Hub: signalHub, Serves: func(pluginID string) bool { return pluginID == "fixture" },
		Admit: func(ctx context.Context, operation, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			require.Equal(t, opLogsCreateSession, operation)
			caller, _ := invocation.PrincipalOf(ctx)
			rig.admitted = append(rig.admitted, caller.Kind())
			return ctx, rig.refusal
		},
		Current: func(context.Context) error { return rig.gone },
	}
	return rig
}

// answers has the plugin answer lines of two sources.
func (r *logsRig) answers(t *testing.T) {
	t.Helper()
	r.own.OnQuery(func(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
		builder := signals.NewLogs(signals.LogsSpec{Source: hubtest.Source("fixture")})
		subject, err := builder.AddSubject(request.Subjects[0].PluginID, request.Subjects[0].Subject)
		require.NoError(t, err)
		main, err := builder.AddSource("pod/main", subject, true, signals.Label{Key: "container", Value: "main"})
		require.NoError(t, err)
		side, err := builder.AddSource("pod/side", subject, true, signals.Label{Key: "container", Value: "side"})
		require.NoError(t, err)
		at := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC).UnixMicro()
		builder.Line(signals.Line{Source: main, Time: at, Body: []byte("first"), Severity: severity.Info, Origin: signals.OriginCurrent})
		builder.Line(signals.Line{Source: side, Time: at + 1, Body: []byte("second"), Origin: signals.OriginPrevious})
		frame, err := builder.Frame()
		require.NoError(t, err)
		return signals.QueryResponse{Frames: []signals.Frame{frame}, NextCursor: "older"}, nil
	})
}

func agentReads(t *testing.T) context.Context {
	t.Helper()
	return invocation.ForAgent("session").Context(t.Context())
}

func aLogsRequest() ResourceLogsRequest {
	return ResourceLogsRequest{
		Signal: itemLogs("fixture.logs", "opaque/items"), Route: resourcev2.AccessRoute{Connection: "route-a"},
		Reference: *hubtest.SubjectOf("fixture-native", "route-a", "opaque/items", "item").Reference,
	}
}

func TestSignalLogsListsTheLogsSignalsOfTheOwnPlugin(t *testing.T) {
	rig := newLogsRig(t)
	route := resourcev2.AccessRoute{Connection: "route-a"}

	list, err := rig.reader.LogSignals(agentReads(t), "fixture", route)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "fixture.logs", list[0].ID)
	assert.Empty(t, rig.bound.Describes(), "a source that a person bound is not asked")

	list, err = rig.reader.LogSignals(agentReads(t), "serves-none", route)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestSignalLogsAnswersTheNewestLinesOldestFirst(t *testing.T) {
	rig := newLogsRig(t)
	rig.answers(t)

	logs, err := rig.reader.ReadResourceLogs(agentReads(t), "fixture", aLogsRequest())

	require.NoError(t, err)
	assert.Equal(t, []invocation.Kind{invocation.KindAgent}, rig.admitted, "the reference is admitted as the caller's")
	assert.JSONEq(t, `{"truncated": true, "lines": [
		{"source_id": "pod/main", "labels": {"container": "main"}, "timestamp": "2026-12-01T10:00:00Z", "content": "first", "origin": 0, "level": 3},
		{"source_id": "pod/side", "labels": {"container": "side"}, "timestamp": "2026-12-01T10:00:00.000001Z", "content": "second", "origin": 1, "level": 0}
	]}`, string(mustJSON(t, logs)))
	require.Len(t, rig.own.Queries(), 1)
	rows := rig.own.Queries()[0].Window.Rows
	assert.Equal(t, signals.RowsRead{Limit: 200, Order: signals.OrderOldestFirst}, *rows, "the default sources")
	assert.Empty(t, rig.bound.Queries())
}

func TestATargetSelectsTheSourceOfThatIDOrLabelValue(t *testing.T) {
	rig := newLogsRig(t)
	rig.answers(t)
	request := aLogsRequest()
	request.Target, request.TailLines = "main", 9

	_, err := rig.reader.ReadResourceLogs(agentReads(t), "fixture", request)

	require.NoError(t, err)
	rows := rig.own.Queries()[0].Window.Rows
	assert.Equal(t, 9, rows.Limit)
	assert.Equal(t, &signals.Selection{Include: []string{"main"}, Rules: []signals.SourceRule{
		{Where: []signals.DimensionFilter{{Key: "pod", Values: []string{"main"}}}},
		{Where: []signals.DimensionFilter{{Key: "container", Values: []string{"main"}}}},
	}}, rows.Selection)
}

func TestSignalLogsSaysWhyItReadNothing(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*testing.T, *logsRig, *ResourceLogsRequest)
		code   string
		asked  int
	}{
		"a tail over the most": {code: codeInvalidRequest, change: func(_ *testing.T, _ *logsRig, r *ResourceLogsRequest) { r.TailLines = 5001 }},
		"a tail below one":     {code: codeInvalidRequest, change: func(_ *testing.T, _ *logsRig, r *ResourceLogsRequest) { r.TailLines = -1 }},
		"a reference that is not admitted": {code: codeForbidden, change: func(_ *testing.T, rig *logsRig, _ *ResourceLogsRequest) {
			rig.refusal = resourcev2.NewError(codeForbidden, "")
		}},
		"what admitted it is gone": {code: codeUnavailable, change: func(_ *testing.T, rig *logsRig, _ *ResourceLogsRequest) { rig.gone = errors.New("gone") }},
		"a target of a signal that selects none": {code: codeUnsupported, change: func(t *testing.T, rig *logsRig, r *ResourceLogsRequest) {
			t.Helper()
			signal := itemLogs("fixture.logs", "opaque/items")
			signal.SelectsRows = false
			rig.own.SetCatalog(signals.Catalog{Descriptors: []signals.Descriptor{signal}})
			r.Target = "main"
		}},
		"a source that refuses": {code: codeForbidden, asked: 1, change: func(_ *testing.T, rig *logsRig, _ *ResourceLogsRequest) {
			rig.own.FailQuery(status.Error(codes.PermissionDenied, "the plugin's words"))
		}},
		"a source that fails": {code: "INTERNAL", asked: 1, change: func(_ *testing.T, rig *logsRig, _ *ResourceLogsRequest) {
			rig.own.FailQuery(status.Error(codes.Internal, "the plugin's words"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			rig, request := newLogsRig(t), aLogsRequest()
			c.change(t, rig, &request)
			_, err := rig.reader.ReadResourceLogs(agentReads(t), "fixture", request)
			require.Equal(t, c.code, resourcev2.ErrorCode(err), "%v", err)
			assert.NotContains(t, err.Error(), "the plugin's words")
			assert.Len(t, rig.own.Queries(), c.asked)
		})
	}
}
