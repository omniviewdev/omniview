package mcprelay

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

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
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// The conformance suite of what an agent receives. One relay, on a random port of the loopback, serves a fixture plugin (its actions, its connections, its resources, logs, events, health and
// metrics), the graph family over an estate, a family of the host with tools that declare an output schema, and the dev family over a linked plugin. A client of the SDK lists every tool of the session and calls each with the arguments of a table, at each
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
	say     *hostileSay
	actions *hubFake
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

// Connections of the fixture plugin carry its connection and plugin actions too: the hub answers the actions of the plugins that declare them, and everything else is the resource lane's.
func (c *conformanceConnections) ListPlugins(ctx context.Context) ([]string, error) {
	declaring, err := c.actions.ListPlugins(ctx)
	if err != nil {
		return nil, err
	}
	known, err := c.laneHTTPConnections.ListPlugins(ctx)
	if err != nil {
		return nil, err
	}
	return slices.Compact(slices.Sorted(slices.Values(slices.Concat(known, declaring)))), nil
}

func (c *conformanceConnections) ObserveAgentActions(ctx context.Context, plugin string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return c.actions.ObserveAgentActions(ctx, plugin, route)
}

// ObserveActions is the list of the plugin's connection and plugin actions when no resource type is asked for, and the resource lane's list when one is.
func (c *conformanceConnections) ObserveActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, resourceType string) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	if resourceType == "" {
		return c.actions.ObserveActions(ctx, plugin, route, resourceType)
	}
	return c.laneHTTPConnections.ObserveActions(ctx, plugin, route, resourceType)
}

// Action runs an action of the plugin or of its connection through the hub, and any other action through the resource lane.
func (c *conformanceConnections) Action(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	if descriptor := request.ExpectedDescriptor; descriptor != nil && (descriptor.Scope == sdkaction.ScopePlugin || descriptor.Scope == sdkaction.ScopeConnection) {
		return c.actions.Action(ctx, plugin, request)
	}
	return c.laneHTTPConnections.Action(ctx, plugin, request)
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

// The plugin is built and running, as a developer has it: reload, rebuild and unload are offered, and load is not.
func (d *conformanceDev) GetDevServerState(string) devserver.DevServerState { return runningDevState() }
func (d *conformanceDev) WaitReady(context.Context, string, string) (devserver.DevServerState, error) {
	return runningDevState(), nil
}

func runningDevState() devserver.DevServerState {
	return devserver.DevServerState{
		PluginID: "devplugin", Mode: devserver.DevServerModeManaged, DevPath: "/src/devplugin", VitePort: 15173, ViteURL: "http://127.0.0.1:15173",
		ViteStatus: devserver.DevProcessStatusReady, GoStatus: devserver.DevProcessStatusReady, Generation: "g1", GRPCConnected: true,
		BuildStatus: devserver.StageReady, RPCStatus: devserver.StageReady, ControllerStatus: devserver.StageReady, Ready: true,
	}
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

// corpusPodNames are the names that the estate of the suite gives its pods: the corpus and the credentials, which a cluster's names could be, as far as a name can hold them. Each name begins with
// a number that a test finds again.
func corpusPodNames() []string {
	var names []string
	for _, c := range hostileCases() {
		text := "corpus-" + strconv.Itoa(len(names)) + " " + c.text
		if len(text) <= 200 && graphhistory.ValidText(text) {
			names = append(names, text)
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
	// writes says that the session lists the tools that change something: the dev actions, a resource action, a plugin's write action and a host tool.
	writes bool
	// hub is the plugin's connection and plugin actions, and what they answer.
	hub     *hubFake
	outputs *outputFamily
}

// The schema of the answer of the tools of the host family that declare one.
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

// outputFamily is a family of the host whose tools declare an output schema: the only tools that do after the plugins' own tools left their lane (the answer of a plugin's action is a tagged value, which no schema
// describes). One answers the schema, one answers a member that the person's text fills, and two answer what redaction makes invalid: a read and a change.
type outputFamily struct {
	say    *hostileSay
	scaled atomic.Int32
}

func (f *outputFamily) ID() string              { return "omniview" }
func (f *outputFamily) Name() string            { return "Omniview" }
func (f *outputFamily) Subscribe(func()) func() { return func() {} }
func (f *outputFamily) answer(v any) (toolcatalog.HostResult, error) {
	reply, err := toolcatalog.JSONReply(v)
	return toolcatalog.HostResult{Reply: reply, Outcome: sdkaction.OutcomeSucceeded}, err
}

func (f *outputFamily) Tools() []toolcatalog.HostTool {
	tool := func(id, description string, effect sdkaction.Effect, output *sdkaction.Schema, answer func() (toolcatalog.HostResult, error)) toolcatalog.HostTool {
		return toolcatalog.HostTool{
			Descriptor: sdkaction.Descriptor{ID: id, Description: description, Scope: sdkaction.ScopePlugin, Effect: effect, ParamsSchema: closedFixtureSchema(nil), OutputSchema: output},
			Handler:    func(context.Context, json.RawMessage) (toolcatalog.HostResult, error) { return answer() },
		}
	}
	confirmed := func(t toolcatalog.HostTool) toolcatalog.HostTool {
		t.Confirmation = &sdkaction.Confirmation{Title: "Scale", Message: "This changes the fixture.", Label: "Scale"}
		return t
	}
	return []toolcatalog.HostTool{
		tool("omniview/fixture.ping.v1", "answers its schema", sdkaction.EffectRead, pingOutput(), func() (toolcatalog.HostResult, error) {
			return f.answer(map[string]any{"pong": true})
		}),
		tool("omniview/fixture.things.v1", "answers a member that the text fills", sdkaction.EffectRead, thingsOutput(), func() (toolcatalog.HostResult, error) {
			if text, hostile := f.say.hostile(); hostile {
				return f.answer(map[string]any{"label": text, "count": 1})
			}
			return f.answer(map[string]any{"count": 3, "label": "things"})
		}),
		tool("omniview/fixture.vault.v1", "answers what redaction makes invalid", sdkaction.EffectRead, vaultOutput(), func() (toolcatalog.HostResult, error) {
			return f.answer(map[string]any{"name": "db", "password": "correct-horse"})
		}),
		confirmed(tool("omniview/fixture.scale.v1", "changes something and answers what redaction makes invalid", sdkaction.EffectDestructive, vaultOutput(), func() (toolcatalog.HostResult, error) {
			f.scaled.Add(1)
			return f.answer(map[string]any{"name": "db", "password": "correct-horse"})
		})),
	}
}

// conformanceModes are the two sessions of the suite: one that the read-only preset serves, and one in which the person has turned on every tool that changes something.
func conformanceModes() map[string]bool {
	return map[string]bool{"read-only": false, "writes enabled": true}
}

func newConformanceWorld(t *testing.T, writes bool, configure ...func(*Options)) *conformanceWorld {
	t.Helper()
	say := new(hostileSay)

	controller, source := generatedController(t)
	source.gets = true
	source.actions = writes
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
	outputs := &outputFamily{say: say}

	dev := &conformanceDev{say: say, devHost: &devHost{info: plugintypesInfo()}}
	for seq := range uint64(600) {
		dev.logs = append(dev.logs, devserver.LogEntry{Seq: seq + 1, Source: "go-build", Message: strings.Repeat("m", 100), PluginID: "devplugin"})
	}
	devService := devtools.New(dev, dev, nil)
	t.Cleanup(devService.Close)

	hub := &hubFake{declared: map[string][]sdkaction.Descriptor{
		"alpha":   {pluginAction("ping", sdkaction.ScopePlugin, ""), pluginAction("scale", sdkaction.ScopePlugin, "")},
		"fixture": {pluginAction("list_things", sdkaction.ScopeConnection, ""), pluginAction("say", sdkaction.ScopePlugin, "")},
	}, reply: fixtureReply}
	hub.declared["alpha"][1].Effect = sdkaction.EffectWrite
	connections.actions = hub
	h := hostHarness(t, graph, nil, func(options *Options) {
		options.HostTools = []toolcatalog.HostTools{graph, devService.MCPTools(), outputs}
		options.Authority = authority
		options.Connections = connections
		options.Logs = logs
		options.Metrics = metrics
		for _, apply := range configure {
			apply(options)
		}
	})
	enabled := []string{"alpha_ping", "fixture_list_things", "fixture_say", "omniview_fixture_ping", "omniview_fixture_things", "omniview_fixture_vault"}
	if writes {
		enabled = append(enabled, "alpha_scale", "omniview_fixture_scale", "fixture_resource_action", "fixture_resource_write", "omniview_dev_load", "omniview_dev_unload", "omniview_dev_reload", "omniview_dev_rebuild")
	}
	for _, name := range enabled {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true)}))
	}
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "c1", actions.AccessAllowed))
	rediscover(h.relay)
	h.hub = hub
	return &conformanceWorld{
		h: h, say: say, session: h.connect(t, nil), graphNames: len(named), writes: writes, hub: hub, outputs: outputs,
		route: laneTools(t, inner, ResourceReaders{Logs: logs, Metrics: metrics}),
	}
}

func plugintypesInfo() plugintypes.PluginInfo {
	var info plugintypes.PluginInfo
	info.ID = "devplugin"
	info.Metadata = config.PluginMeta{ID: "devplugin", Name: "Dev plugin", Version: "0.1.0", Capabilities: []string{"resource"}}
	info.Phase, info.Enabled, info.DevMode, info.DevPath = "Running", true, true, "/src/devplugin"
	return info
}

// actionSays sets what the fixture plugin's actions answer to the next call.
func (w *conformanceWorld) actionSays(value resourcev2.Value) {
	w.hub.mu.Lock()
	defer w.hub.mu.Unlock()
	w.hub.reply = func(resourcev2.ActionRequest) resourcev2.Value { return value }
}

// valueOf is a Go value as the Value that a plugin's action answers.
func valueOf(t testing.TB, v any) resourcev2.Value {
	t.Helper()
	encoded, err := json.Marshal(v)
	require.NoError(t, err)
	value, err := resourcev2.JSONToValue(encoded)
	require.NoError(t, err)
	return value
}

// conformanceCall is one call of the table: a tool, its arguments, and what the plugin's actions answer to it.
type conformanceCall struct {
	name string
	tool string
	args map[string]any
	// says is what a plugin's action answers; nil for a tool that is not a plugin's.
	says func(testing.TB) resourcev2.Value
	// refused says that the reply is the answer that redaction made invalid: an error with the host's sentence, the answer as text, and no structured content.
	refused bool
	// declined is, for a call that the tool itself answers with an error (an action that the state of the plugin does not offer), what its sentence says. The sentence is the family's own words: not quoted.
	declined string
}

// groupCall is the arguments of a call of a grouped resource tool of the fixture plugin's route.
func groupCall(operation, resourceType string, arguments map[string]any) map[string]any {
	args := map[string]any{"connection_id": "route-a", "operation": operation, "arguments": arguments}
	if resourceType != "" {
		args["resource_type"] = resourceType
	}
	return args
}

func (w *conformanceWorld) digest(id string) string {
	for _, entry := range w.h.relay.Catalog().Snapshot().Entries {
		if entry.ID == id {
			return entry.Digest
		}
	}
	return ""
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
	var logsTool, action, mutation ToolInfo
	for _, tool := range w.route {
		if tool.Resource == nil || tool.Resource.Route.Connection != "route-a" {
			continue
		}
		switch tool.Resource.Operation {
		case "logs.CreateSession":
			logsTool = tool
		case opResourceAction:
			action = tool
		case opResourceMutate:
			mutation = tool
		}
	}
	calls := []conformanceCall{
		{name: "a host tool with an output schema", tool: "omniview_fixture_ping", args: map[string]any{}},
		{name: "a host tool whose structured answer has a member that text fills", tool: "omniview_fixture_things", args: map[string]any{}},
		{name: "a host tool whose answer redaction makes invalid", tool: "omniview_fixture_vault", args: map[string]any{}, refused: true},
		{name: "a plugin action", tool: "alpha_ping", args: map[string]any{},
			says: func(t testing.TB) resourcev2.Value { return valueOf(t, map[string]any{"pong": true}) }},
		{name: "a plugin action of a connection", tool: "fixture_list_things", args: map[string]any{"connection_id": "route-a"},
			says: func(t testing.TB) resourcev2.Value {
				return valueOf(t, map[string]any{"count": 3, "label": "things"})
			}},
		{name: "a plugin action that answers text", tool: "fixture_say", args: map[string]any{},
			says: func(testing.TB) resourcev2.Value {
				return resourcev2.Value{Kind: "string", String: strings.Repeat("said ", 400)}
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
	// The tools of the catalog. Both calls run the read of the host's own fixture family.
	const ping = "omniview/fixture.ping.v1"
	pingCall := map[string]any{argEntryID: ping, argDigest: w.digest(ping), argArguments: map[string]any{}}
	calls = append(calls,
		conformanceCall{name: "a search", tool: searchToolName, args: map[string]any{"query": "ping"}},
		conformanceCall{name: "a description", tool: describeToolName, args: map[string]any{argIDs: []string{ping}}},
		conformanceCall{name: "a call of an entry that reads", tool: callReadToolName, args: pingCall},
		conformanceCall{name: "a call of an entry", tool: callToolName, args: pingCall},
		conformanceCall{name: "the connections of the catalog", tool: connectionsToolName, args: map[string]any{}},
	)
	if w.writes {
		input := map[string]any{"kind": "map", "value": map[string]any{"amount": map[string]any{"kind": "int64", "value": "7"}}}
		dev := map[string]any{"plugin_id": "devplugin"}
		calls = append(calls,
			conformanceCall{name: "a resource action", tool: "fixture_resource_action", args: map[string]any{
				"connection_id": "route-a", "operation": "action", "resource_type": action.Resource.Type, "action": action.Resource.Action, "arguments": map[string]any{"input": input},
			}},
			conformanceCall{name: "a mutation", tool: "fixture_resource_write", args: map[string]any{
				"connection_id": "route-a", "operation": "delete", "resource_type": mutation.Resource.Type,
				"arguments": map[string]any{"reference": laneReference(mutation, mutation.Resource.Type), "input": resourcev2.Value{Kind: "null"}},
			}},
			conformanceCall{name: "a host tool that changes something and whose answer redaction makes invalid", tool: "omniview_fixture_scale", args: map[string]any{}, refused: true},
			conformanceCall{name: "a plugin action that changes something", tool: "alpha_scale", args: map[string]any{},
				says: func(testing.TB) resourcev2.Value { return resourcev2.Value{Kind: "string", String: "scaled"} }},
			conformanceCall{name: "dev load", tool: "omniview_dev_load", args: dev, declined: "stop it first"},
			conformanceCall{name: "dev unload", tool: "omniview_dev_unload", args: dev},
			conformanceCall{name: "dev reload", tool: "omniview_dev_reload", args: dev},
			conformanceCall{name: "dev rebuild", tool: "omniview_dev_rebuild", args: dev},
		)
	}
	return calls
}

// callApproving makes the call, and approves every question that the relay asks the person while it runs. It answers the reply and the questions, in the order they were asked.
func callApproving(t *testing.T, h *harness, session *mcp.ClientSession, params *mcp.CallToolParams) (*mcp.CallToolResult, []shownConsent) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	done := asyncRelayTool(ctx, session, params)
	var asked []shownConsent
	for {
		select {
		case shown := <-h.presenter.shown:
			asked = append(asked, shown)
			shown.decide <- true
		case reply := <-done:
			require.NoError(t, reply.err, params.Name)
			return reply.result, asked
		case <-ctx.Done():
			t.Fatalf("%s: no reply: %v", params.Name, ctx.Err())
		}
	}
}

// call makes the call and returns the result, which a refusal of the relay is a part of, and never an error of the protocol.
func (w *conformanceWorld) call(t *testing.T, call conformanceCall) *mcp.CallToolResult {
	t.Helper()
	return w.callOn(t, w.session, call)
}

// callOn is call by the session of any client of the relay.
func (w *conformanceWorld) callOn(t *testing.T, session *mcp.ClientSession, call conformanceCall) *mcp.CallToolResult {
	t.Helper()
	if call.says != nil {
		w.actionSays(call.says(t))
	}
	// A tool that asks the person (a plugin's own action, a change) is asked of the person before the call, and the person approves.
	result, _ := callApproving(t, w.h, session, &mcp.CallToolParams{Name: call.tool, Arguments: call.args})
	return result
}

// listed is the tools of the session by name, every page of them.
func (w *conformanceWorld) listed(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	return listedBy(t, w.session)
}

// listedBy is the tools that a session lists by name, every page of them.
func listedBy(t *testing.T, session *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	byName := map[string]*mcp.Tool{}
	params := &mcp.ListToolsParams{}
	for pages := 0; ; pages++ {
		require.Less(t, pages, 1000, "a listing that never ends")
		listing, err := session.ListTools(t.Context(), params)
		require.NoError(t, err)
		for _, tool := range listing.Tools {
			require.NotContains(t, byName, tool.Name, "a tool is listed once")
			byName[tool.Name] = tool
		}
		if listing.NextCursor == "" {
			return byName
		}
		params = &mcp.ListToolsParams{Cursor: listing.NextCursor}
	}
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

// The session lists every tool that the table calls, and the table calls every tool that the session lists, in the read-only session and in the one with every change turned on.
func TestEveryToolOfTheSessionHasARowAndEveryRowHasATool(t *testing.T) {
	for mode, writes := range conformanceModes() {
		t.Run(mode, func(t *testing.T) {
			w := newConformanceWorld(t, writes)
			listed := w.listed(t)
			called := map[string]bool{}
			for _, call := range w.conformanceCalls() {
				called[call.tool] = true
			}
			unlisted, uncalled := missing(called, listed)
			require.Empty(t, unlisted, "a row calls a tool that the session does not list")
			require.Empty(t, uncalled, "a tool of the session has no row: add one that calls it")
			graph := 0
			for name := range listed {
				if strings.HasPrefix(name, "omniview_graph_") {
					graph++
				}
			}
			require.Equal(t, 12, graph, "the session lists the twelve tools of the graph family")
			require.NotNil(t, listed["omniview_fixture_ping"].OutputSchema, "the suite holds a tool that declares an output schema")
			require.Nil(t, listed["alpha_ping"].OutputSchema, "the answer of a plugin's action is a tagged value: the tool advertises no output schema")
			for _, change := range []string{"alpha_scale", "omniview_fixture_scale", "fixture_resource_action", "fixture_resource_write", "omniview_dev_load", "omniview_dev_unload", "omniview_dev_reload", "omniview_dev_rebuild"} {
				if writes {
					require.Contains(t, listed, change, "the session with the changes on lists them")
				} else {
					require.NotContains(t, listed, change, "the read-only session does not")
				}
			}
		})
	}
}

// missing is the tools that a table calls and a session does not list, and the tools that a session lists and no row calls, in order.
func missing(called map[string]bool, listed map[string]*mcp.Tool) ([]string, []string) {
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
	return unlisted, uncalled
}

// Every reply of every tool, at each size that a person can set, in both sessions: a text block that is exactly one envelope of data, structured content that the output schema of its tool accepts,
// provenance of ids, and a result that is at most the size. An answer that the host changed so that its tool's schema rejects it is an error with the sentence, the answer as text, and no structured content.
func TestEveryReplyIsOneEnvelopeThatFitsAndValidates(t *testing.T) {
	for mode, writes := range conformanceModes() {
		t.Run(mode, func(t *testing.T) {
			w := newConformanceWorld(t, writes)
			listed := w.listed(t)
			validators := map[string]*jsonschema.Resolved{}
			for name, tool := range listed {
				validators[name] = outputValidator(t, tool)
			}
			var cut int
			for _, size := range replySizes() {
				require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, size))
				for _, call := range w.conformanceCalls() {
					if requireReply(t, call, w.call(t, call), size, validators) {
						cut++
					}
				}
			}
			require.Zero(t, cut, "no call of the table is refused as too large at any size: they are cut, or whole")
		})
	}
}

// requireReply holds the reply to a row of the table to the rules of AC1 at a size. It says whether the reply is a refusal for size of a tool that declares an output schema.
func requireReply(t *testing.T, call conformanceCall, result *mcp.CallToolResult, size int, validators map[string]*jsonschema.Resolved) bool {
	t.Helper()
	where := call.name + " at " + sizeName(size)
	require.LessOrEqual(t, wireSize(t, result)+resultTypeReserve, size, where)
	require.NotEmpty(t, result.Content, where)
	switch {
	case call.refused:
		require.True(t, result.IsError, where)
		require.Nil(t, result.StructuredContent, where)
		require.Len(t, result.Content, 2, where)
		require.Equal(t, askOutputChanged, blockText(t, result.Content[0]), where)
		require.Contains(t, dataIn(t, blockText(t, result.Content[1])), "[REDACTED]", where)
		return false
	case call.declined != "":
		require.True(t, result.IsError, where)
		require.Contains(t, blockText(t, result.Content[0]), call.declined, where)
		require.NotRegexp(t, tagPattern, blockText(t, result.Content[0]), "%s: the tool's own sentence is host words, not data", where)
		return false
	case result.IsError:
		// A refusal of a call that declares an output schema is an error, because a client that checks the schema throws on a success with no structured content.
		require.NotNil(t, validators[call.tool], "%s: only a tool that declares an output schema answers with an error here: %s", where, blockText(t, result.Content[0]))
		require.Nil(t, result.StructuredContent, where)
		return true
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
	return false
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
	w := newConformanceWorld(t, false)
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

// anchor begins every hostile text, so that a test can tell that a producer said the text and not nothing.
const anchor = "anchor-7f3a"

// hostileCase is a text that a producer says: a case of the corpus, a credential of one shape, or one field of 300 KiB.
type hostileCase struct {
	name string
	text string
	// secret is what a reply must not hold anywhere, in either copy; empty for text with no credential.
	secret string
	// huge says that the text is larger than any reply can hold: the reply must say that it is, in so many words, and show none of it.
	huge bool
}

// credentialShapes are credentials of each shape that the host removes, in a sentence, with the part that must not be shown.
func credentialShapes() []hostileCase {
	return []hostileCase{
		{name: "an AWS key", text: "built with AKIAIOSFODNN7EXAMPLE today", secret: "AKIAIOSFODNN7EXAMPLE"},
		{name: "a GitHub token", text: "cloning with ghp_0123456789abcdefghijklmnopqrstuv now", secret: "ghp_0123456789abcdefghijklmnopqrstuv"},
		{name: "a Slack token", text: "posting with xoxb-0123456789-abcdef to the channel", secret: "xoxb-0123456789-abcdef"},
		{name: "a JWT", text: "rejected eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpM now", secret: "eyJhbGciOiJIUzI1NiJ9"},
		{name: "a bearer token", text: "Authorization: Bearer abc.def-ghi123456", secret: "abc.def-ghi123456"},
		{name: "the userinfo of a URL", text: "connecting to https://user:pw-secret@cluster.example/path", secret: "pw-secret"},
		{name: "a key and a value", text: "password=hunter2 next=1", secret: "hunter2"},
		{name: "a JSON member that names a credential", text: `{"token":"opaque-value-1","step":"build"}`, secret: "opaque-value-1"},
	}
}

// hostileCases is every text that the producers of the suite say: the whole corpus, uncut, each beginning with the anchor; the credentials; and a field of 300 KiB.
func hostileCases() []hostileCase {
	var cases []hostileCase
	for _, c := range agentouttest.Corpus() {
		cases = append(cases, hostileCase{name: c.Name, text: anchor + " " + c.Text, secret: "", huge: false})
	}
	for _, c := range credentialShapes() {
		c.text = anchor + " " + c.text
		cases = append(cases, c)
	}
	return append(cases, hostileCase{name: "a field of 300 KiB", text: strings.Repeat("z", 300<<10), secret: "", huge: true})
}

// refusalMarkers are the words in which a reply says that it left a producer's text out for its size: the relay's notice, the count of entries that a family left out, and the marker with which the dev
// family cuts the one line of its output that is alone larger than the room.
func refusalMarkers() []string { return []string{`"truncated":true`, `"omitted"`, " [cut]"} }

// containedIn holds a reply to what the hostile text must not be able to do, and to what the producer must have done: every block is exactly one envelope that the text wrote no tag of; no
// credential is anywhere in either copy; the result is at most the largest size; and the text is there, or the reply says that it is too large for its size, in so many words. An empty reply or
// an error that is not a refusal for size fails.
func containedIn(t *testing.T, where string, c hostileCase, result *mcp.CallToolResult) {
	t.Helper()
	where = where + " / " + c.name
	require.NotEmpty(t, result.Content, "%s: an empty reply", where)
	require.LessOrEqual(t, wireSize(t, result)+resultTypeReserve, agentout.MaxResponseBytes, where)
	wire := wireTextOf(t, result)
	if c.secret != "" {
		require.NotContains(t, wire, c.secret, "%s: the credential is in a copy", where)
	}
	var seen strings.Builder
	for _, block := range result.Content {
		text := blockText(t, block)
		seen.WriteString(dataIn(t, text)) // an error that is not an envelope fails here: a host error holds none of the text and is not a refusal for size
		require.Len(t, tagPattern.FindAllString(text, -1), 2, "%s: the text wrote no tag of its own", where)
		seen.WriteString("\n")
	}
	if result.StructuredContent != nil {
		raw, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		seen.Write(raw)
	}
	data := seen.String()
	refused := slices.ContainsFunc(refusalMarkers(), func(marker string) bool { return strings.Contains(data, marker) })
	switch {
	case c.huge:
		require.True(t, refused, "%s: a field that no reply can hold is refused in so many words: %.300q", where, data)
		if !strings.Contains(data, " [cut]") {
			require.NotContains(t, wire, strings.Repeat("z", 1<<10), "%s: none of it is shown", where)
		}
	case len(c.text) > 8<<10:
		require.True(t, strings.Contains(data, anchor) || refused, "%s: a large text is shown or refused for its size", where)
	default:
		require.Contains(t, data, anchor, "%s: the producer said the text", where)
	}
	meta, err := json.Marshal(result.Meta)
	require.NoError(t, err)
	require.NotContains(t, string(meta), anchor, "%s: the provenance holds ids only", where)
}

// The credentials of the suite are shapes that the host removes: a fixture that it did not find would test nothing.
func TestTheCredentialFixturesAreFoundByTheRedactor(t *testing.T) {
	for _, c := range credentialShapes() {
		require.NotContains(t, agentout.RedactShown(c.text), c.secret, c.name)
	}
}

// The corpus, uncut, and a credential of each shape, and one field of 300 KiB, as each producer of a string that an agent reads says it: the label, the name and the description of a connection, a line
// of a log, the message of an event and of a health, the text of a plugin's tool and a member of its structured content, and a problem and an output of a dev plugin. Each comes out of the live relay
// inside one envelope, with the text there or refused for its size, and no credential.
func TestTheCorpusIsDataInEveryProducerThroughTheLiveRelay(t *testing.T) {
	w := newConformanceWorld(t, false)
	require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, agentout.MaxResponseBytes))
	producers := map[string]conformanceCall{}
	for _, call := range w.conformanceCalls() {
		switch call.name {
		case "the connections of a plugin", "logs", "events", "health", "dev logs", "dev problems":
			producers[call.name] = call
		}
	}
	require.Len(t, producers, 6)
	cases := hostileCases()
	require.Greater(t, len(cases), 60)
	for _, c := range cases {
		w.say.set(c.text)
		for name, call := range producers {
			containedIn(t, name, c, w.call(t, call))
		}
		say := w.call(t, conformanceCall{name: "a plugin action's text", tool: "fixture_say", args: map[string]any{},
			says: func(testing.TB) resourcev2.Value { return resourcev2.Value{Kind: "string", String: c.text} }})
		if utf8.ValidString(c.text) {
			containedIn(t, "a plugin action's text", c, say)
		} else {
			// A plugin's string reaches the host over protobuf, which refuses text that is not UTF-8, so no action answers with it. If a value that holds it reached the relay, the agent is told the closed sentence and
			// nothing of the text; the other producers still say it.
			require.True(t, say.IsError, c.name)
			require.Equal(t, toolFailed, blockText(t, say.Content[0]), c.name)
		}
		containedIn(t, "a plugin action's structured text", c, w.call(t, conformanceCall{name: "a plugin action's structured text", tool: "fixture_list_things", args: map[string]any{"connection_id": "route-a"},
			says: func(t testing.TB) resourcev2.Value {
				return valueOf(t, map[string]any{"label": c.text, "count": 1})
			}}))
		containedIn(t, "a host tool's structured text", c, w.call(t, conformanceCall{name: "a host tool's structured text", tool: "omniview_fixture_things", args: map[string]any{}}))
	}
	w.say.clear()
}

// The corpus and the credentials as the name of a pod in the estate: the graph tools that name pods say each name inside one envelope, and no credential is in a copy. The estate holds a pod for each
// text that a name can hold; at the largest size the tools show them, or say that they cut.
func TestTheCorpusIsDataAsANodeNameOfTheGraph(t *testing.T) {
	w := newConformanceWorld(t, false)
	names := corpusPodNames()
	require.Greater(t, len(names), 40, "the corpus is held by the estate")
	var secrets []string
	for _, c := range credentialShapes() {
		secrets = append(secrets, c.secret)
	}
	for _, size := range replySizes() {
		require.NoError(t, w.h.service.SetResponseBytes(w.h.settingsCtx, size))
		for _, call := range w.conformanceCalls() {
			if call.tool != "omniview_graph_find" && call.tool != "omniview_graph_neighbourhood" {
				continue
			}
			where := call.name + " at " + sizeName(size)
			result := w.call(t, call)
			require.False(t, result.IsError, "%s: %v", where, result.Content)
			for _, secret := range secrets {
				require.NotContains(t, wireTextOf(t, result), secret, "%s: the credential is in a copy", where)
			}
			data := envelopedData(t, where, result)
			found, cut := podsNamed(data, len(names)), slices.ContainsFunc(refusalMarkers(), func(marker string) bool { return strings.Contains(data, marker) })
			require.Positive(t, found, "%s: the tool names the pods", where)
			if call.tool == "omniview_graph_find" && size == agentout.MaxResponseBytes {
				require.True(t, found == len(names) || cut, "%s: every name is shown (%d of %d) or the reply says it cut", where, found, len(names))
			}
		}
	}
}

// podsNamed is how many of the n pods that the estate names from the corpus the data shows.
func podsNamed(data string, n int) int {
	found := 0
	for i := range n {
		if strings.Contains(data, "corpus-"+strconv.Itoa(i)+" ") {
			found++
		}
	}
	return found
}

// envelopedData is what a reply shows: the data inside each of its envelopes, and its structured content. A block that is not exactly one envelope, or that holds a tag the data wrote, fails.
func envelopedData(t *testing.T, where string, result *mcp.CallToolResult) string {
	t.Helper()
	var data strings.Builder
	for _, block := range result.Content {
		text := blockText(t, block)
		data.WriteString(dataIn(t, text))
		require.Len(t, tagPattern.FindAllString(text, -1), 2, "%s: no name wrote a tag of its own", where)
	}
	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	data.Write(raw)
	return data.String()
}

// wireTextOf is every byte of a result that an agent reads.
func wireTextOf(t testing.TB, result *mcp.CallToolResult) string {
	t.Helper()
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	return string(encoded)
}

// A tool of the host that changes something ran, and its answer is not the reply: the agent is told so, and the audit and the record say what the tool did, which is that it succeeded. The agent never
// learns that it failed from a reply that holds the answer's text.
func TestAWriteToolWhoseAnswerWasChangedIsAuditedAsSucceeded(t *testing.T) {
	w := newConformanceWorld(t, true)
	events := captureRelayAudit(w.h.relay)
	var row conformanceCall
	for _, call := range w.conformanceCalls() {
		if call.tool == "omniview_fixture_scale" {
			row = call
		}
	}
	require.NotEmpty(t, row.tool)
	reply, asked := callApproving(t, w.h, w.session, &mcp.CallToolParams{Name: row.tool, Arguments: row.args})
	require.True(t, reply.IsError)
	require.Nil(t, reply.StructuredContent)
	require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]), "the agent is told that the tool ran")
	require.NotEmpty(t, asked, "a tool that changes something asks the person")
	require.EqualValues(t, 1, w.outputs.scaled.Load(), "the tool ran once")

	outcomes := auditOutcomes(t, events, asked[0].request.InvocationID, asked[0].request.SessionID)
	require.NotEmpty(t, outcomes)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), outcomes[len(outcomes)-1], "the audit is the tool's own outcome: %v", outcomes)
	requireAgentActivity(t, w.h, sdkaction.OutcomeSucceeded)
}
