package mcprelay

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The conformance suite of what an agent receives. One relay, on a random port of the loopback, serves a fixture plugin (a tool with an output schema, its connections, its resources, logs, events,
// health and metrics), the graph family over an estate, and the dev family over a linked plugin. A client of the SDK lists every tool of the session and calls each with the arguments of a table, at each
// size that a person can set, and holds every reply to the rules of AC1: one envelope of data, structured content that its tool's output schema accepts, a result at most the size. The corpus of hostile
// text is then run through each producer of a string that an agent reads. A guard scans the source of the package for a reply that is built outside the reply path.

// hostileSay is the text that the producers of the suite say. While none is set they say bulk: many entries of plain text, which a small size must cut.
type hostileSay struct{ text atomic.Pointer[string] }

func (s *hostileSay) set(text string) { s.text.Store(&text) }
func (s *hostileSay) clear()          { s.text.Store(nil) }

// hostile is the text to say and whether it is hostile text, which a producer says once, in place of the bulk.
func (s *hostileSay) hostile() (string, bool) {
	if text := s.text.Load(); text != nil {
		return *text, true
	}
	return "", false
}

// conformanceConnections says the one connection of the fixture plugin as a person and a plugin could have written it.
type conformanceConnections struct {
	*laneHTTPConnections
	say *hostileSay
}

func (c *conformanceConnections) ListConnections(_ context.Context, pluginID string) ([]sdktypes.Connection, error) {
	if pluginID != "fixture" {
		return nil, nil
	}
	text, hostile := c.say.hostile()
	if !hostile {
		text = "Fixture"
	}
	return []sdktypes.Connection{{ID: "route-a", Name: text, Description: text, Labels: map[string]any{"note": text}}}, nil
}

// conformanceService is the fixture plugin's resource service with events and health that the suite sets.
type conformanceService struct {
	*laneService
	say *hostileSay
}

func (s *conformanceService) GetResourceEvents(context.Context, string, resourcev2.GetRequest, uint32) ([]resourcev2.ResourceEvent, error) {
	if text, hostile := s.say.hostile(); hostile {
		return []resourcev2.ResourceEvent{{Reason: "BackOff", Message: text}}, nil
	}
	return someEvents(256, "e"), nil
}

func (s *conformanceService) GetHealth(_ context.Context, _ string, _ resourcev2.GetRequest, _ resourcev2.Value) (*resourcev2.ResourceHealth, error) {
	message := "ready"
	if text, hostile := s.say.hostile(); hostile {
		message = text
	}
	return &resourcev2.ResourceHealth{Message: message}, nil
}

// conformanceLogs is the host's logs controller for the fixture plugin: bulk lines, or one line of the hostile text.
type conformanceLogs struct {
	fakeLogsV1
	say *hostileSay
}

func (l *conformanceLogs) ReadResourceLogs(context.Context, string, sdklogs.CreateSessionOptions) (*hostlogs.HeadlessResult, error) {
	if text, hostile := l.say.hostile(); hostile {
		return &hostlogs.HeadlessResult{Lines: []sdklogs.LogLine{{Content: text}}}, nil
	}
	return &hostlogs.HeadlessResult{Lines: someLines(5000, "l")}, nil
}

// conformanceDev is the plugin manager of a plugin that is linked for development, with output and problems that the suite sets.
type conformanceDev struct {
	*devHost
	say *hostileSay
}

func (d *conformanceDev) GetDevServerLogs(_ string, count int) []devserver.LogEntry {
	if text, hostile := d.say.hostile(); hostile {
		return []devserver.LogEntry{{Seq: 1, Source: "go-build", Message: text, PluginID: "devplugin"}}
	}
	return d.devHost.GetDevServerLogs("devplugin", count)
}

func (d *conformanceDev) GetDevServerProblems(string) []devserver.Problem {
	if text, hostile := d.say.hostile(); hostile {
		return []devserver.Problem{{Source: "go-build", Severity: "error", Message: text}}
	}
	problems := make([]devserver.Problem, 80)
	for i := range problems {
		problems[i] = devserver.Problem{Source: "go-build", Severity: "error", Message: strings.Repeat("p", 100)}
	}
	return problems
}

// corpusPodNames are the names that the estate of the suite gives its pods: the corpus, which a cluster's names could be, as far as a name can hold it.
func corpusPodNames() []string {
	var names []string
	for _, c := range agentouttest.Corpus() {
		if len(c.Text) <= 200 && c.Text != "" && graphhistory.ValidText(c.Text) {
			names = append(names, c.Text)
		}
	}
	return names
}

// conformanceWorld is the relay of the suite and what its producers say.
type conformanceWorld struct {
	h       *harness
	say     *hostileSay
	session *mcp.ClientSession
	// route is the tools of the fixture plugin that the suite builds its references from.
	route []ToolInfo
	// graphNames is how many pods the estate holds that are named from the corpus.
	graphNames int
}

// The schema of the answer of the two plugin tools that declare one.
func pingOutput() *sdkaction.Schema {
	return &sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{"pong": {Type: sdkaction.SchemaBoolean}}, Required: []string{"pong"}, AdditionalProperties: new(false),
	}
}

func thingsOutput() *sdkaction.Schema {
	return &sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{"count": {Type: sdkaction.SchemaInteger}, "label": {Type: sdkaction.SchemaString}}, Required: []string{"count", "label"},
		AdditionalProperties: new(false),
	}
}

// vaultOutput is the schema of an answer whose password is one of the values that the plugin knows: what a person who reads it expects, and what a redaction of the password breaks.
func vaultOutput() *sdkaction.Schema {
	return &sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{
			"name":     {Type: sdkaction.SchemaString},
			"password": {Type: sdkaction.SchemaString, Enum: []string{"correct-horse"}},
		},
		Required: []string{"name", "password"}, AdditionalProperties: new(false),
	}
}

func newConformanceWorld(t *testing.T) *conformanceWorld {
	t.Helper()
	say := new(hostileSay)

	controller, source := generatedController(t)
	source.gets = true
	inner := newLaneService(t, controller)
	service := &conformanceService{laneService: inner, say: say}
	logs := &conformanceLogs{fakeLogsV1: fakeLogsV1{handlers: fixtureItemsV1()}, say: say}
	metrics := &fakeMetricReader{response: &sdkmetric.QueryResponse{Success: true, Results: []sdkmetric.MetricResult{
		{TimeSeries: &sdkmetric.TimeSeries{MetricID: "cpu", DataPoints: somePoints(10000)}},
	}}}
	connections := &conformanceConnections{say: say, laneHTTPConnections: &laneHTTPConnections{
		fakeConnections: &fakeConnections{
			Service:     service,
			connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}},
		},
		observer: inner,
	}}

	authority := NewAuthority()
	named := corpusPodNames()
	estate := newCrowdedEstate(t, authority, 120, named...)
	graph := graphtools.New(graphtools.Config{Hub: estate.hub, Reads: idleReads{}, Boundary: estate.boundary})

	dev := &conformanceDev{say: say, devHost: &devHost{info: plugintypesInfo()}}
	for seq := range uint64(600) {
		dev.logs = append(dev.logs, devserver.LogEntry{Seq: seq + 1, Source: "go-build", Message: strings.Repeat("m", 100), PluginID: "devplugin"})
	}
	devService := devtools.New(dev, dev, nil)
	t.Cleanup(devService.Close)

	plugins := map[string]tools.PluginTools{
		"alpha": {Meta: config.PluginMeta{ID: "alpha", Name: "Alpha"}, Tools: []sdkaction.Descriptor{
			{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), OutputSchema: pingOutput()},
			{ID: "vault", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), OutputSchema: vaultOutput()},
		}},
		"fixture": {Meta: config.PluginMeta{ID: "fixture", Name: "Fixture"}, Tools: []sdkaction.Descriptor{
			{ID: "list_things", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), OutputSchema: thingsOutput()},
			{ID: "say", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)},
		}},
	}
	h := hostHarness(t, graph, plugins, func(options *Options) {
		options.HostTools = []actions.HostFamily{graph, devService.MCPTools()}
		options.Authority = authority
		options.Connections = connections
		options.Logs = logs
		options.Metrics = metrics
	})
	for _, name := range []string{"alpha_ping", "alpha_vault", "fixture_list_things", "fixture_say"} {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true)}))
	}
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "c1", AccessAllowed))
	h.relay.resync()
	return &conformanceWorld{
		h: h, say: say, session: h.connect(t, nil), graphNames: len(named),
		route: laneTools(t, inner, ResourceReaders{Logs: logs, Metrics: metrics}),
	}
}

func plugintypesInfo() plugintypes.PluginInfo {
	var info plugintypes.PluginInfo
	info.ID = "devplugin"
	info.Metadata = config.PluginMeta{ID: "devplugin", Name: "Dev plugin", Version: "0.1.0"}
	info.Phase, info.Enabled, info.DevMode, info.DevPath = "Running", true, true, "/src/devplugin"
	return info
}

// toolSays sets what the fixture plugin's tools answer to the next call.
func (w *conformanceWorld) toolSays(result *sdktools.Result) {
	w.h.tools.mu.Lock()
	defer w.h.tools.mu.Unlock()
	w.h.tools.callResult = result
}

func jsonResultOf(t testing.TB, v any) *sdktools.Result {
	t.Helper()
	result, err := sdktools.JSONResult(v)
	require.NoError(t, err)
	return result
}

// conformanceCall is one call of the table: a tool, its arguments, and what the plugin's tools answer to it.
type conformanceCall struct {
	name string
	tool string
	args map[string]any
	// says is what a plugin's tool answers; nil for a tool that is not a plugin's.
	says func(testing.TB) *sdktools.Result
	// refused says that the reply is the refusal of an answer that redaction made invalid: an error with the host's sentence, and no structured content.
	refused bool
}

// groupCall is the arguments of a call of a grouped resource tool of the fixture plugin's route.
func groupCall(operation, resourceType string, arguments map[string]any) map[string]any {
	args := map[string]any{"connection_id": "route-a", "operation": operation, "arguments": arguments}
	if resourceType != "" {
		args["resource_type"] = resourceType
	}
	return args
}

// conformanceCalls is the table: one call of each kind of reply that the relay makes. A tool of the session that no row calls fails the suite, so a new tool brings its row.
func (w *conformanceWorld) conformanceCalls() []conformanceCall {
	const items = "opaque/items"
	var events, metric, get ToolInfo
	for _, tool := range w.route {
		if tool.Resource == nil || tool.Resource.Route.Connection != "route-a" {
			continue
		}
		switch tool.Resource.Operation {
		case opGetResourceEvents:
			events = tool
		case opMetricQuery:
			metric = tool
		case "resource.Get":
			get = tool
		}
	}
	var logsTool ToolInfo
	for _, tool := range w.route {
		if tool.Resource != nil && tool.Resource.Route.Connection == "route-a" && tool.Resource.Operation == "logs.CreateSession" {
			logsTool = tool
		}
	}
	calls := []conformanceCall{
		{name: "a plugin tool with an output schema", tool: "alpha_ping", args: map[string]any{},
			says: func(t testing.TB) *sdktools.Result { return jsonResultOf(t, map[string]any{"pong": true}) }},
		{name: "a plugin tool of a connection", tool: "fixture_list_things", args: map[string]any{"connection_id": "route-a"},
			says: func(t testing.TB) *sdktools.Result {
				return jsonResultOf(t, map[string]any{"count": 3, "label": "things"})
			}},
		{name: "a plugin tool that answers text", tool: "fixture_say", args: map[string]any{},
			says: func(testing.TB) *sdktools.Result { return sdktools.TextResult(strings.Repeat("said ", 400)) }},
		{name: "a plugin tool whose answer redaction makes invalid", tool: "alpha_vault", args: map[string]any{}, refused: true,
			says: func(t testing.TB) *sdktools.Result {
				return jsonResultOf(t, map[string]any{"name": "db", "password": "correct-horse"})
			}},
		{name: "the connections of a plugin", tool: "fixture_list_connections", args: map[string]any{}},
		{name: "the catalog", tool: "fixture_resource_discover", args: groupCall("catalog", "", map[string]any{})},
		{name: "a collection", tool: "fixture_resource_read", args: groupCall("enumerate", items, map[string]any{"limit": 500})},
		{name: "one record", tool: "fixture_resource_read", args: groupCall("get", items, map[string]any{"reference": laneReference(get, items)})},
		{name: "events", tool: "fixture_resource_telemetry", args: groupCall("events", items, map[string]any{"reference": laneReference(events, items), "limit": 256})},
		{name: "health", tool: "fixture_resource_telemetry", args: groupCall("health", items, map[string]any{"reference": laneReference(events, items)})},
		{name: "metrics", tool: "fixture_resource_telemetry", args: groupCall("metrics", items, map[string]any{
			"reference": laneReference(metric, items), "metricIDs": []string{"cpu"}, "shape": "timeseries", "startTime": "2026-10-30T12:00:00Z", "endTime": "2026-10-30T12:10:00Z",
		})},
		{name: "logs", tool: "fixture_resource_telemetry", args: groupCall("logs", items, map[string]any{"reference": laneReference(logsTool, items), "tailLines": 5000})},
		{name: "dev plugins", tool: "omniview_dev_plugins", args: map[string]any{}},
		{name: "dev logs", tool: "omniview_dev_logs", args: map[string]any{"plugin_id": "devplugin", "limit": 600}},
		{name: "dev problems", tool: "omniview_dev_problems", args: map[string]any{"plugin_id": "devplugin"}},
	}
	for _, call := range graphCalls() {
		calls = append(calls, conformanceCall{name: "graph " + call.verb, tool: "omniview_graph_" + call.verb, args: call.args})
	}
	return calls
}

// call makes the call and returns the result, which a refusal of the relay is a part of, and never an error of the protocol.
func (w *conformanceWorld) call(t *testing.T, call conformanceCall) *mcp.CallToolResult {
	t.Helper()
	if call.says != nil {
		w.toolSays(call.says(t))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	params := &mcp.CallToolParams{Name: call.tool, Arguments: call.args}
	if call.says != nil {
		// A plugin's own tool is asked of the person before each call, and the person approves.
		result, err := w.h.presenter.call(ctx, t, w.session, params, true)
		require.NoError(t, err, call.name)
		return result
	}
	result, err := w.session.CallTool(ctx, params)
	require.NoError(t, err, call.name)
	return result
}

// listed is the tools of the session by name.
func (w *conformanceWorld) listed(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	listing, err := w.session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	byName := make(map[string]*mcp.Tool, len(listing.Tools))
	for _, tool := range listing.Tools {
		byName[tool.Name] = tool
	}
	return byName
}

// outputValidator is the resolved output schema that a tool declares, or nil for a tool that declares none.
func outputValidator(t *testing.T, tool *mcp.Tool) *jsonschema.Resolved {
	t.Helper()
	if tool.OutputSchema == nil {
		return nil
	}
	encoded, err := json.Marshal(tool.OutputSchema)
	require.NoError(t, err)
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &schema))
	resolved, err := schema.Resolve(nil)
	require.NoError(t, err, "the output schema of %s resolves", tool.Name)
	return resolved
}

// The session lists every tool that the table calls, and the table calls every tool that the session lists.
func TestEveryToolOfTheSessionHasARowAndEveryRowHasATool(t *testing.T) {
	w := newConformanceWorld(t)
	listed := w.listed(t)
	called := map[string]bool{}
	for _, call := range w.conformanceCalls() {
		called[call.tool] = true
	}
	var unlisted, uncalled []string
	for name := range called {
		if listed[name] == nil {
			unlisted = append(unlisted, name)
		}
	}
	for name := range listed {
		if !called[name] {
			uncalled = append(uncalled, name)
		}
	}
	sort.Strings(unlisted)
	sort.Strings(uncalled)
	require.Empty(t, unlisted, "a row calls a tool that the session does not list")
	require.Empty(t, uncalled, "a tool of the session has no row: add one that calls it")
	graph := 0
	for name := range listed {
		if strings.HasPrefix(name, "omniview_graph_") {
			graph++
		}
	}
	require.Equal(t, 12, graph, "the session lists the twelve tools of the graph family")
	require.NotNil(t, listed["alpha_ping"].OutputSchema, "the suite holds a tool that declares an output schema")
}

// Every reply of every tool, at each size that a person can set: a text block that is exactly one envelope of data, structured content that the output schema of its tool accepts, provenance of ids,
// and a result that is at most the size.
func TestEveryReplyIsOneEnvelopeThatFitsAndValidates(t *testing.T) {
	w := newConformanceWorld(t)
	listed := w.listed(t)
	validators := map[string]*jsonschema.Resolved{}
	for name, tool := range listed {
		validators[name] = outputValidator(t, tool)
	}
	var cut int
	for _, size := range replySizes() {
		require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, size))
		for _, call := range w.conformanceCalls() {
			result := w.call(t, call)
			where := call.name + " at " + sizeName(size)
			require.LessOrEqual(t, wireSize(t, result)+resultTypeReserve, size, where)
			require.NotEmpty(t, result.Content, where)
			if call.refused {
				require.True(t, result.IsError, where)
				require.Nil(t, result.StructuredContent, where)
				require.Equal(t, askOutputRedacted, blockText(t, result.Content[0]), where)
				continue
			}
			if result.IsError {
				// A refusal of a call that declares an output schema is an error, because a client that checks the schema throws on a success with no structured content.
				require.NotNil(t, validators[call.tool], "%s: only a tool that declares an output schema answers with an error here: %s", where, blockText(t, result.Content[0]))
				require.Nil(t, result.StructuredContent, where)
				cut++
				continue
			}
			for _, block := range result.Content {
				text := blockText(t, block)
				dataIn(t, text)
				require.Len(t, tagPattern.FindAllString(text, -1), 2, "%s: one envelope, never two for one block", where)
			}
			require.NotNil(t, result.Meta[provenanceKey], "%s: every reply says where it came from", where)
			provenance, err := json.Marshal(result.Meta[provenanceKey])
			require.NoError(t, err)
			require.NotContains(t, string(provenance), "Fixture", "%s: ids, never a name", where)
			if validator := validators[call.tool]; validator != nil {
				require.NotNil(t, result.StructuredContent, "%s: a tool that declares an output schema answers with structured content", where)
				require.NoError(t, validator.Validate(result.StructuredContent), "%s: the structured content is what the output schema accepts", where)
			}
		}
	}
	require.Zero(t, cut, "no call of the table is refused as too large at any size: they are cut, or whole")
}

func sizeName(size int) string {
	switch size {
	case agentout.MinPersonBytes:
		return "the least size"
	case agentout.DefaultResponseBytes:
		return "the default size"
	default:
		return "the most size"
	}
}

// A larger size shows more, for each producer that has a list to cut, and the least size cuts every one of them: the size is what the person set and not a constant of the relay.
func TestALargerSizeShowsMoreOfEveryCutReply(t *testing.T) {
	w := newConformanceWorld(t)
	cutting := map[string]bool{
		"the catalog": false, "a collection": true, "events": true, "metrics": true, "logs": true, "dev logs": true, "dev problems": true,
	}
	bytesAt := map[string][]int{}
	for _, size := range replySizes() {
		require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, size))
		for _, call := range w.conformanceCalls() {
			if _, wanted := cutting[call.name]; !wanted {
				continue
			}
			result := w.call(t, call)
			require.False(t, result.IsError, call.name)
			bytesAt[call.name] = append(bytesAt[call.name], wireSize(t, result))
		}
	}
	for name, sizes := range bytesAt {
		require.Len(t, sizes, 3, name)
		require.Less(t, sizes[0], sizes[1], "%s: the default size shows more than the least: %v", name, sizes)
		require.LessOrEqual(t, sizes[1], sizes[2], "%s: the most size shows at least as much: %v", name, sizes)
	}
}

// containedIn holds a reply to what the corpus must not be able to do: write a tag of an envelope, or stand outside of one, or be in the host's words.
func containedIn(t *testing.T, where string, c agentouttest.Case, result *mcp.CallToolResult) {
	t.Helper()
	for _, block := range result.Content {
		text := blockText(t, block)
		if result.IsError {
			require.NotContains(t, text, c.Text[:min(len(c.Text), 32)], "%s %q: nothing that a plugin or a cluster wrote is in the host's error", where, c.Name)
			continue
		}
		dataIn(t, text)
		require.Len(t, tagPattern.FindAllString(text, -1), 2, "%s %q: the text wrote no tag of its own", where, c.Name)
	}
	meta, err := json.Marshal(result.Meta)
	require.NoError(t, err)
	if len(c.Text) >= 8 {
		require.NotContains(t, string(meta), c.Text, "%s %q: the provenance holds ids only", where, c.Name)
	}
}

// The corpus, as each producer of a string that an agent reads says it: the label, the name and the description of a connection, a line of a log, the message of an event and of a health, the text of a
// plugin's tool, and a problem and an output of a dev plugin. Each comes out of the live relay inside one envelope.
func TestTheCorpusIsDataInEveryProducerThroughTheLiveRelay(t *testing.T) {
	w := newConformanceWorld(t)
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, agentout.MaxResponseBytes))
	producers := map[string]conformanceCall{}
	for _, call := range w.conformanceCalls() {
		switch call.name {
		case "the connections of a plugin", "logs", "events", "health", "dev logs", "dev problems":
			producers[call.name] = call
		}
	}
	require.Len(t, producers, 6)
	for _, c := range agentouttest.Corpus() {
		text := c.Text
		if len(text) > 8<<10 {
			text = text[:8<<10]
		}
		w.say.set(text)
		for name, call := range producers {
			containedIn(t, name, c, w.call(t, call))
		}
		containedIn(t, "a plugin tool's text", c, w.call(t, conformanceCall{name: "a plugin tool's text", tool: "fixture_say", args: map[string]any{},
			says: func(testing.TB) *sdktools.Result { return sdktools.TextResult(text) }}))
		containedIn(t, "a plugin tool's structured text", c, w.call(t, conformanceCall{name: "a plugin tool's structured text", tool: "fixture_list_things", args: map[string]any{"connection_id": "route-a"},
			says: func(t testing.TB) *sdktools.Result { return jsonResultOf(t, map[string]any{"label": text, "count": 1}) }}))
	}
	w.say.clear()
}

// The corpus as the name of a pod in the estate: the graph tools that name pods say each name inside one envelope. The estate holds a pod for each text of the corpus that a name can hold.
func TestTheCorpusIsDataAsANodeNameOfTheGraph(t *testing.T) {
	w := newConformanceWorld(t)
	require.Greater(t, w.graphNames, 40, "the corpus is held by the estate")
	for _, size := range replySizes() {
		require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, size))
		for _, call := range w.conformanceCalls() {
			if call.tool != "omniview_graph_find" && call.tool != "omniview_graph_neighbourhood" {
				continue
			}
			result := w.call(t, call)
			require.False(t, result.IsError, "%s at %d: %v", call.name, size, result.Content)
			for _, block := range result.Content {
				text := blockText(t, block)
				dataIn(t, text)
				require.Len(t, tagPattern.FindAllString(text, -1), 2, "%s at %d: no name wrote a tag of its own", call.name, size)
			}
		}
	}
}

// Redaction wins over the output schema, and a result that the schema no longer accepts is not sent as a success. The plugin's answer is valid; the host removes the password; what is left is not one of the
// values that the schema allows. The agent gets an error with the host's sentence and no structured content, and neither copy of the password.
func TestAnAnswerThatRedactionMakesInvalidIsRefusedAndNeverShown(t *testing.T) {
	w := newConformanceWorld(t)
	listed := w.listed(t)
	require.NotNil(t, listed["alpha_vault"].OutputSchema)
	vault := func(name string) conformanceCall {
		return conformanceCall{name: "a vault", tool: "alpha_vault", args: map[string]any{},
			says: func(t testing.TB) *sdktools.Result {
				return jsonResultOf(t, map[string]any{"name": name, "password": "correct-horse"})
			}}
	}

	refused := w.call(t, vault("db"))
	require.True(t, refused.IsError, "the answer that redaction made invalid is an error: %v", refused.Content)
	require.Nil(t, refused.StructuredContent)
	require.Len(t, refused.Content, 1)
	require.Equal(t, askOutputRedacted, blockText(t, refused.Content[0]), "the host's own sentence, not quoted: no byte of the plugin is in it")
	require.NotContains(t, wireTextOf(t, refused), "correct-horse")
	require.NotContains(t, wireTextOf(t, refused), "db")
	require.Equal(t, map[string]any{"plugin": "alpha", "kind": "tool"}, refused.Meta[provenanceKey])

	// A credential in another member is not in the refusal either.
	refused = w.call(t, vault("AKIAIOSFODNN7EXAMPLE"))
	require.True(t, refused.IsError)
	require.NotContains(t, wireTextOf(t, refused), "AKIAIOSFODNN7EXAMPLE")

	// An answer that redaction does not change is shown whole.
	other := conformanceCall{name: "a ping", tool: "alpha_ping", args: map[string]any{}, says: func(t testing.TB) *sdktools.Result { return jsonResultOf(t, map[string]any{"pong": true}) }}
	shown := w.call(t, other)
	require.False(t, shown.IsError)
	require.NotNil(t, shown.StructuredContent)
}

// wireTextOf is every byte of a result that an agent reads.
func wireTextOf(t testing.TB, result *mcp.CallToolResult) string {
	t.Helper()
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	return string(encoded)
}

// A redaction that leaves the answer as the schema allows it is sent as a success, redacted: the types are kept, so a schema that asks for a string still gets one.
func TestAnAnswerThatRedactionKeepsValidIsShownRedacted(t *testing.T) {
	ctx := sizedContext(agentout.DefaultResponseBytes)
	schema := map[string]any{"type": "object", "properties": map[string]any{"note": map[string]any{"type": "string"}, "password": map[string]any{"type": "string"}}, "required": []any{"note", "password"}}
	body := []byte(`{"note":"built with AKIAIOSFODNN7EXAMPLE","password":"hunter2"}`)
	answer := &sdktools.Result{Content: []sdktools.Content{{Text: string(body)}}, StructuredContent: body}
	for name, reply := range map[string]*mcp.CallToolResult{
		"plugin": mustReply(pluginToolResult(ctx, ToolInfo{PluginID: "alpha", OutputSchema: schema}, "", answer)),
		"host":   mustReply(hostToolResult(ctx, ToolInfo{PluginID: ident.HostPlugin, Name: fillID, Host: true, OutputSchema: schema}, answer)),
	} {
		require.False(t, reply.IsError, name)
		raw, err := json.Marshal(reply.StructuredContent)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "AKIAIOSFODNN7EXAMPLE", name)
		require.NotContains(t, string(raw), "hunter2", name)
		require.Contains(t, string(raw), "[REDACTED]", name)
	}
}

// The same rule for a host family's tool that declares an output schema: refused, with the host's sentence, and no byte of the answer.
func TestAHostAnswerThatRedactionMakesInvalidIsRefused(t *testing.T) {
	ctx := sizedContext(agentout.DefaultResponseBytes)
	schema := map[string]any{"type": "object", "properties": map[string]any{"password": map[string]any{"type": "string", "enum": []any{"correct-horse"}}}, "required": []any{"password"}}
	body := []byte(`{"password":"correct-horse"}`)
	answer := &sdktools.Result{Content: []sdktools.Content{{Text: string(body)}}, StructuredContent: body}
	reply := mustReply(hostToolResult(ctx, ToolInfo{PluginID: ident.HostPlugin, Name: fillID, Host: true, OutputSchema: schema}, answer))
	require.True(t, reply.IsError)
	require.Nil(t, reply.StructuredContent)
	require.Equal(t, askOutputRedacted, blockText(t, reply.Content[0]))
	require.NotContains(t, wireTextOf(t, reply), "correct-horse")
	require.Equal(t, map[string]any{"plugin": ident.HostPlugin, "kind": "fixture.fill"}, provenanceAsMap(t, reply))
}

func provenanceAsMap(t testing.TB, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(result.Meta[provenanceKey])
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(encoded, &got))
	return got
}

// A reply that already violated its schema before redaction is not the redaction's doing: it is sent as the plugin wrote it, redacted, as before.
func TestAnAnswerThatWasInvalidBeforeRedactionIsNotBlamedOnIt(t *testing.T) {
	ctx := sizedContext(agentout.DefaultResponseBytes)
	schema := map[string]any{"type": "object", "properties": map[string]any{"password": map[string]any{"type": "string", "enum": []any{"correct-horse"}}}, "required": []any{"password"}}
	body := []byte(`{"password":"something-else"}`)
	reply := mustReply(pluginToolResult(ctx, ToolInfo{PluginID: "alpha", OutputSchema: schema}, "", &sdktools.Result{Content: []sdktools.Content{{Text: string(body)}}, StructuredContent: body}))
	require.False(t, reply.IsError)
	require.NotNil(t, reply.StructuredContent)
}

// A reply is built in one place. No code of the package builds a block of text for an agent except the reply path (reply.go), the host's own sentences (errorResult), the text of a prompt that a provider
// wrote (promptResult, which quotes it as data) and the instructions. The source is parsed, so a rewrite or a new file that adds another way fails here.
func TestNoReplyIsBuiltOutsideTheReplyPath(t *testing.T) {
	allowed := func(file, function string) bool {
		switch {
		case file == "reply.go":
			return true
		case file == "server.go" && function == "errorResult":
			return true
		case file == "prompts.go" && function == "promptResult":
			return true
		default:
			return strings.HasPrefix(file, "instructions")
		}
	}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	var found []string
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(file)
		require.NoError(t, readErr)
		parsed, parseErr := parser.ParseFile(fset, file, source, parser.SkipObjectResolution)
		require.NoError(t, parseErr)
		for _, declaration := range parsed.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			name := ""
			if isFunction {
				name = function.Name.Name
			}
			ast.Inspect(declaration, func(node ast.Node) bool {
				if buildsText(node) && !allowed(file, name) {
					found = append(found, file+":"+name+" at "+fset.Position(node.Pos()).String())
				}
				return true
			})
		}
	}
	require.Empty(t, found, "a block of text for an agent is built outside the reply path: use reply.go")
	require.True(t, slices.ContainsFunc(files, func(file string) bool { return file == "reply.go" }))
}

// buildsText says whether node writes a block of text content of MCP: mcp.TextContent{...} or new(mcp.TextContent).
func buildsText(node ast.Node) bool {
	isText := func(expression ast.Expr) bool {
		selector, ok := expression.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "TextContent" {
			return false
		}
		pkg, isIdent := selector.X.(*ast.Ident)
		return isIdent && pkg.Name == "mcp"
	}
	switch n := node.(type) {
	case *ast.CompositeLit:
		return n.Type != nil && isText(n.Type)
	case *ast.CallExpr:
		if function, ok := n.Fun.(*ast.Ident); ok && function.Name == "new" && len(n.Args) == 1 {
			return isText(n.Args[0])
		}
	}
	return false
}
