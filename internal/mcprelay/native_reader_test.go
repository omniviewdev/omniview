package mcprelay

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The graph family is a host family that reads through the hub, names the operations it asks the boundary to admit, and lets go of what it holds when a session ends.
var (
	_ HostTools    = (*graphtools.Family)(nil)
	_ NativeReader = (*graphtools.Family)(nil)
	_ SessionEnder = (*graphtools.Family)(nil)
)

const (
	nativeReadID   = "omniview/fixture.native_read.v1"
	nativeReadName = "omniview_fixture_native_read"
)

// nativeFamily is a host family with one read, which asks the boundary to admit the operation and the connection that it is told to, and says whether the boundary did.
type nativeFamily struct {
	operations []string
	boundary   *invocation.Boundary
}

func (f *nativeFamily) ID() string              { return ident.HostPlugin }
func (f *nativeFamily) Name() string            { return "Omniview" }
func (f *nativeFamily) Subscribe(func()) func() { return func() {} }
func (f *nativeFamily) Operations() []string    { return f.operations }
func (f *nativeFamily) Tools() []actions.MCPHostTool {
	return []actions.MCPHostTool{{
		Descriptor: sdkaction.Descriptor{
			ID: nativeReadID, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
			ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{
				"operation":  {Type: sdkaction.SchemaString, MinLength: new(uint64(1))},
				"plugin":     {Type: sdkaction.SchemaString},
				"connection": {Type: sdkaction.SchemaString},
			}, "operation"),
		},
		Handler: func(ctx context.Context, arguments json.RawMessage) (actions.MCPHostResult, error) {
			var request struct {
				Operation  string `json:"operation"`
				Plugin     string `json:"plugin"`
				Connection string `json:"connection"`
			}
			if err := json.Unmarshal(arguments, &request); err != nil {
				return actions.MCPHostResult{}, err
			}
			said, outcome := "admitted", sdkaction.OutcomeSucceeded
			if _, err := f.boundary.Admit(ctx, request.Operation, invocation.Target{Provider: request.Plugin, Connection: request.Connection}); err != nil {
				said, outcome = "refused", sdkaction.OutcomeDenied
			}
			return actions.MCPHostResult{Result: sdktools.TextResult(said), Outcome: outcome}, nil
		},
	}}
}

// The operations a family declares are admitted for a call of its own tool, against the connection settings of the session, and no others are: not an operation it did not declare, and not a
// connection that the settings block. The call is audited with the session that made it.
func TestAHostFamilysDeclaredOperationsAreAdmittedAgainstTheSessionsSettings(t *testing.T) {
	family := &nativeFamily{operations: []string{"graphquery.Neighbourhood"}}
	h := hostHarness(t, family, nil)
	family.boundary = invocation.NewBoundary(h.relay.authority)
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "prod", AccessBlocked))
	session := h.connect(t, nil)
	events := captureRelayAudit(h.relay)

	ask := func(operation, plugin, connection string) string {
		text, isError := callText(t, session, nativeReadName, map[string]any{"operation": operation, "plugin": plugin, "connection": connection})
		require.False(t, isError, text)
		return text
	}
	require.Equal(t, "admitted", ask("graphquery.Neighbourhood", "kubernetes", "staging"))
	require.Equal(t, "refused", ask("graphquery.Neighbourhood", "kubernetes", "prod"), "a connection the settings block")
	require.Equal(t, "refused", ask("graphquery.Find", "kubernetes", "staging"), "an operation the family did not declare")
	require.Equal(t, "refused", ask("graphquery.Neighbourhood", "", "staging"), "a connection of no plugin")

	for {
		select {
		case event := <-events:
			if event.Tool == nativeReadName && event.Outcome == string(sdkaction.OutcomeSucceeded) {
				require.NotEmpty(t, event.SessionID, "a read is audited with the session that made it")
				return
			}
		case <-time.After(10 * time.Second):
			require.FailNow(t, "the read was not audited")
		}
	}
}

// idleReads is a pool of the graph services that runs what it is given and holds nothing.
type idleReads struct{}

func (idleReads) Run(ctx context.Context, run func(context.Context) error) error { return run(ctx) }
func (idleReads) Retire(string)                                                  {}

// The relay offers the graph family's tools to a session that reads, takes their descriptors, and refuses arguments that their schemas do not hold, before the family is asked anything.
func TestTheRelayOffersTheGraphToolsToAReadOnlySession(t *testing.T) {
	h := hostHarness(t, graphtools.New(graphtools.Config{Hub: nil, Reads: idleReads{}, Boundary: nil}), nil)
	h.relay.resync()
	session := h.connect(t, nil)
	names := toolNames(t, session)
	for _, verb := range []string{"neighbourhood", "path", "explain", "diff", "history", "find", "catalog", "coverage", "action_runs"} {
		require.Contains(t, names, "omniview_graph_"+verb)
	}
	require.NotContains(t, names, "omniview_graph_related")
	text, isError := callText(t, session, "omniview_graph_find", map[string]any{"connections": []any{}, "ZZTOP": 1})
	require.True(t, isError)
	require.Contains(t, text, "arguments do not match the tool's schema")
}
