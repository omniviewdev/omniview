package mcprelay

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The graph family is a host family that reads through the hub, names the operations it asks the boundary to admit, and lets go of what it holds when a session ends.
var (
	_ toolcatalog.HostTools    = (*graphtools.Family)(nil)
	_ toolcatalog.SessionEnder = (*graphtools.Family)(nil)
)

const (
	nativeReadID   = "omniview/fixture.native_read.v1"
	nativeReadName = "omniview_fixture_native_read"
)

// nativeFamily is a host family with one read, which asks the boundary to admit the operation and the connection that it is told to, and says whether the boundary did.
type nativeFamily struct {
	boundary *invocation.Boundary
}

func (f *nativeFamily) ID() string              { return ident.HostPlugin }
func (f *nativeFamily) Name() string            { return "Omniview" }
func (f *nativeFamily) Subscribe(func()) func() { return func() {} }
func (f *nativeFamily) Tools() []toolcatalog.HostTool {
	return []toolcatalog.HostTool{{
		NativeOperations: []string{"graphquery.Neighbourhood", "graphquery.Watch"},
		Descriptor: sdkaction.Descriptor{
			ID: nativeReadID, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"operation":  {Type: sdkaction.SchemaString, MinLength: new(uint64(1))},
				"plugin":     {Type: sdkaction.SchemaString},
				"connection": {Type: sdkaction.SchemaString},
			}, "operation"),
		},
		Handler: func(ctx context.Context, arguments json.RawMessage) (toolcatalog.HostResult, error) {
			var request struct {
				Operation  string `json:"operation"`
				Plugin     string `json:"plugin"`
				Connection string `json:"connection"`
			}
			if err := json.Unmarshal(arguments, &request); err != nil {
				return toolcatalog.HostResult{}, err
			}
			said, outcome := "admitted", sdkaction.OutcomeSucceeded
			if _, err := f.boundary.Admit(ctx, request.Operation, invocation.Target{Provider: request.Plugin, Connection: request.Connection}); err != nil {
				said, outcome = "refused", sdkaction.OutcomeDenied
			}
			return toolcatalog.HostResult{Reply: textReply(said), Outcome: outcome}, nil
		},
	}}
}

// The operations a family declares are admitted for a call of its own tool, against the connection settings of the session, and no others are: not an operation it did not declare, and not a
// connection that the settings block. The call is audited with the session that made it.
func TestAHostFamilysDeclaredOperationsAreAdmittedAgainstTheSessionsSettings(t *testing.T) {
	family := &nativeFamily{}
	h := hostHarness(t, family, nil, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		hub.connections = map[string][]sdktypes.Connection{"kubernetes": {{ID: "prod"}, {ID: "staging"}}}
	})
	family.boundary = invocation.NewBoundary(h.relay.authority)
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "prod", actions.AccessBlocked))
	rediscover(h.relay)
	session := h.connect(t, nil)
	events := captureRelayAudit(h.relay)

	ask := func(operation, plugin, connection string) string {
		text, isError := callText(t, session, nativeReadName, map[string]any{"operation": operation, "plugin": plugin, "connection": connection})
		require.False(t, isError, text)
		return dataIn(t, text)
	}
	require.Equal(t, "admitted", ask("graphquery.Neighbourhood", "kubernetes", "staging"))
	require.Equal(t, "refused", ask("graphquery.Neighbourhood", "kubernetes", "prod"), "a connection the settings block")
	require.Equal(t, "admitted", ask("graphquery.Watch", "kubernetes", "staging"), "a tool may declare more than one operation")
	require.Equal(t, "refused", ask("graphquery.Watch", "kubernetes", "prod"), "and each is held to the connection settings")
	require.Equal(t, "refused", ask("graphquery.Find", "kubernetes", "staging"), "an operation the family did not declare")
	require.Equal(t, "refused", ask("graphquery.Neighbourhood", "", "staging"), "a connection of no plugin")

	for {
		select {
		case event := <-events:
			if event.Tool == nativeReadName && event.Outcome == string(sdkaction.OutcomeSucceeded) {
				require.NotEmpty(t, event.SessionID, "a read is audited with the session that made it")
				require.Equal(t, "kubernetes", event.PluginID)
				require.Equal(t, "staging", event.ConnectionID)
				require.Equal(t, "graphquery.Neighbourhood", event.Operation)
				return
			}
		case <-time.After(10 * time.Second):
			require.FailNow(t, "the read was not audited")
		}
	}
}

func TestGraphAuditRecordsMalformedAndDisabledAttemptsWithoutArguments(t *testing.T) {
	family := graphtools.New(graphtools.Config{Reads: idleReads{}})
	h := hostHarness(t, family, nil)
	catalog, _ := catalogOf([]toolcatalog.HostTools{family})
	var find ToolInfo
	for _, tool := range catalog {
		if tool.MCPName == "omniview_graph_find" {
			find = tool
		}
	}
	require.NotEmpty(t, find.MCPName)
	session := openSession(t, h.relay.authority)
	events := auditedBy(h.relay.authority)
	handler := h.relay.handler(find)
	for _, args := range []string{`["never-audit"]`, `{"query":"never-audit"}`} {
		request := &mcp.CallToolRequest{Session: session.native, Params: &mcp.CallToolParamsRaw{Name: find.MCPName, Arguments: []byte(args)}}
		reply, err := handler(h.relay.authority.Authenticate(t.Context()), request)
		require.True(t, err != nil || reply.IsError)
	}
	got := events()
	require.Equal(t, []string{auditRefused, auditRefused}, outcomesOf(got))
	for _, event := range got {
		require.Equal(t, session.id, event.SessionID)
		require.Equal(t, find.MCPName, event.Tool)
		require.NotEmpty(t, event.InvocationID)
		wire, err := json.Marshal(event)
		require.NoError(t, err)
		require.NotContains(t, string(wire), "never-audit")
	}
}

func TestGraphFindCannotAdmitActionRuns(t *testing.T) {
	family := graphtools.New(graphtools.Config{Reads: idleReads{}})
	catalog, _ := catalogOf([]toolcatalog.HostTools{family})
	a, _ := reachFixture(t)
	a.UpdateCatalog(catalog)
	session := openSession(t, a)
	for _, tool := range catalog {
		if tool.MCPName != "omniview_graph_find" {
			continue
		}
		ctx, err := a.Bind(session.ctx, tool, "", nil)
		require.NoError(t, err)
		require.NoError(t, a.Dispatch(ctx, func(ctx context.Context) error {
			boundary := invocation.NewBoundary(a)
			_, admitErr := boundary.Admit(ctx, "graphquery.ActionRuns", invocation.Target{})
			require.Error(t, admitErr)
			_, admitErr = boundary.Admit(ctx, "graphquery.Find", invocation.Target{})
			return admitErr
		}))
		return
	}
	t.Fatal("no graph find tool")
}

// A tool that declares two operations, as the changes tool does for its window and its follow, is certified for a whole population in each of them, and in none that it did not declare.
func TestGraphPopulationIsCertifiedForEachOperationAToolDeclares(t *testing.T) {
	family := graphtools.New(graphtools.Config{Reads: idleReads{}})
	catalog, _ := catalogOf([]toolcatalog.HostTools{family})
	a, _ := reachFixture(t)
	a.UpdateCatalog(catalog)
	session := openSession(t, a)
	for _, tool := range catalog {
		if tool.MCPName != "omniview_graph_changes" {
			continue
		}
		ctx, err := a.Bind(session.ctx, tool, "", nil)
		require.NoError(t, err)
		require.NoError(t, a.Dispatch(ctx, func(ctx context.Context) error {
			boundary := invocation.NewBoundary(a)
			population := invocation.Target{Provider: "kubernetes", Connection: "staging", ResourceType: "pods"}
			for _, operation := range []string{graphquery.OperationChanges, graphquery.OperationWatch} {
				admitted, admitErr := boundary.Admit(ctx, operation, population)
				require.NoError(t, admitErr, operation)
				require.True(t, boundary.CoversGraphPopulation(admitted, operation, population), operation)
			}
			_, admitErr := boundary.Admit(ctx, graphquery.OperationFind, population)
			require.Error(t, admitErr, "an operation that the tool did not declare")
			return nil
		}))
		return
	}
	t.Fatal("no graph changes tool")
}

// Each tool of the graph family is admitted for the operations it declares and certified for a whole population in each, and for no other operation of the hub: the table is the whole of what an
// agent may ask the hub through the relay. The linked list and the statement are each the operation of one tool, and the dependents of a resource and the information of the history are the
// operation of none. The hub requires the certificate of a whole population before it counts what a resource is linked to for an agent, and before it plans a statement for one.
func TestEachGraphToolIsAdmittedForItsOwnOperationsAndNoOther(t *testing.T) {
	declared := map[string][]string{
		"neighbourhood": {graphquery.OperationNeighbourhood},
		"linked":        {graphquery.OperationLinked},
		"path":          {graphquery.OperationPath},
		"explain":       {graphquery.OperationExplain},
		"diff":          {graphquery.OperationDiff},
		"changes":       {graphquery.OperationChanges, graphquery.OperationWatch},
		"history":       {graphquery.OperationHistory},
		"find":          {graphquery.OperationFind},
		"catalog":       {graphquery.OperationCatalog},
		"coverage":      {graphquery.OperationCoverage},
		"statement":     {graphquery.OperationStatement},
		"action_runs":   {graphquery.OperationActionRuns},
	}
	operations := []string{
		graphquery.OperationInfo, graphquery.OperationHistory, graphquery.OperationActionRuns, graphquery.OperationNeighbourhood, graphquery.OperationFind, graphquery.OperationPath,
		graphquery.OperationExplain, graphquery.OperationDiff, graphquery.OperationChanges, graphquery.OperationCoverage, graphquery.OperationStatement, graphquery.OperationCatalog,
		graphquery.OperationLinked, graphquery.OperationDependents, graphquery.OperationWatch,
	}
	family := graphtools.New(graphtools.Config{Reads: idleReads{}})
	catalog, _ := catalogOf([]toolcatalog.HostTools{family})
	a, _ := reachFixture(t)
	a.UpdateCatalog(catalog)
	session := openSession(t, a)
	checked := 0
	for _, tool := range catalog {
		verb, isGraph := strings.CutPrefix(tool.MCPName, "omniview_graph_")
		if !isGraph {
			continue
		}
		checked++
		ctx, err := a.Bind(session.ctx, tool, "", nil)
		require.NoError(t, err, verb)
		require.NoError(t, a.Dispatch(ctx, func(ctx context.Context) error {
			boundary := invocation.NewBoundary(a)
			population := invocation.Target{Provider: "kubernetes", Connection: "staging", ResourceType: "pods"}
			for _, operation := range operations {
				admitted, admitErr := boundary.Admit(ctx, operation, population)
				if slices.Contains(declared[verb], operation) {
					require.NoError(t, admitErr, "%s is admitted for %s", verb, operation)
					require.True(t, boundary.CoversGraphPopulation(admitted, operation, population), "%s covers a population for %s", verb, operation)
					continue
				}
				require.Error(t, admitErr, "%s is not admitted for %s", verb, operation)
			}
			return nil
		}))
	}
	require.Len(t, declared, checked, "every tool of the family is in the table, and the table has no tool the family lacks")
}

// idleReads is a pool of the graph services that runs what it is given and holds nothing.
type idleReads struct{}

func (idleReads) Run(ctx context.Context, run func(context.Context) error) error { return run(ctx) }
func (idleReads) Retire(string)                                                  {}

func TestGraphToolsRequireAnExplicitSwitchOutsideEveryBuiltInPreset(t *testing.T) {
	h := hostHarness(t, graphtools.New(graphtools.Config{Hub: nil, Reads: idleReads{}, Boundary: nil}), nil)
	h.relay.resync()
	session := h.connect(t, nil)
	const find = "omniview_graph_find"
	require.NotContains(t, toolNames(t, session), find)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, find, ToolOverride{Enabled: new(true)}))
	require.NotContains(t, toolNames(t, session), find, "a dormant override cannot bypass the switch")
	for _, preset := range []string{actions.PresetAll, actions.PresetNone, actions.PresetReadOnly} {
		require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
		require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, preset))
		require.False(t, h.service.configView().GraphReads)
		require.NotContains(t, toolNames(t, session), find, preset)
	}
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	names := toolNames(t, session)
	for _, verb := range []string{"neighbourhood", "linked", "path", "explain", "diff", "changes", "history", "find", "catalog", "coverage", "statement", "action_runs"} {
		require.Contains(t, names, "omniview_graph_"+verb)
	}
	require.NotContains(t, names, "omniview_graph_related")
	text, isError := callText(t, session, "omniview_graph_find", map[string]any{"connections": []any{}, "ZZTOP": 1})
	require.True(t, isError)
	require.Contains(t, text, "arguments do not match the tool's schema")
}
