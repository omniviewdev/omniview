package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	grpcplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// failingEventsService is the resource service of a host whose plugin answers a
// resource read with an error that carries the plugin's own words.
type failingEventsService struct {
	*laneService
	err error
}

func (s *failingEventsService) GetResourceEvents(
	context.Context, string, resourcev2.GetRequest, uint32,
) ([]resourcev2.ResourceEvent, error) {
	return nil, s.err
}

const pluginSentence = "PLUGIN-SENTENCE the cluster did not complete the request in time."

// A plugin's sentence reaches the user (apperror.ForResource keeps it), and must
// never reach an agent: the SDK tools contract keeps agent errors a closed
// vocabulary with fixed text, and plugin text that reached an agent would be a
// prompt-injection channel. The boundary is the relay's handler: whatever a
// dispatch returns, the agent is given a fixed string.
func TestPluginErrorTextNeverReachesAnAgent(t *testing.T) {
	typed := &resourcev2.ResourceOperationError{Code: "TIMEOUT", Title: "PLUGIN-TITLE", Message: pluginSentence}
	normalised := apperror.ForResource(typed, "req-1")
	require.Contains(t, normalised.Error(), "PLUGIN-SENTENCE", "the premise: the user is given the sentence")
	wire, err := status.New(codes.Aborted, "resource operation failed").WithDetails(
		&errdetails.ErrorInfo{Reason: "CONFLICT", Domain: "omniview.resource.v2"},
		&errdetails.LocalizedMessage{Locale: "en", Message: pluginSentence},
	)
	require.NoError(t, err)

	const (
		failed       = "tool invocation failed"
		changed      = "The action or its target changed. If the call changes something, check the result. Then list the tools or read the catalog again before you retry."
		unavailable  = "Something this call needs is not available now. If the call changes something, check the result before you retry."
		loginExpired = "Login expired or refused. The person may have to log in again. If the call changes something, check the result before you retry."
		timedOut     = "The call did not finish in time. If it changes something, check the result before you retry."
	)
	reset := &resourcev2.ResourceOperationError{Code: "RESET_REQUIRED", Title: "PLUGIN-TITLE", Message: pluginSentence}
	login := &resourcev2.ResourceOperationError{Code: "UNAUTHORIZED", Title: "PLUGIN-TITLE", Message: pluginSentence}
	gone := &resourcev2.ResourceOperationError{Code: "UNAVAILABLE", Title: "PLUGIN-TITLE", Message: pluginSentence}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"the normalised error":              {normalised, timedOut},
		"the normalised error, wrapped":     {fmt.Errorf("read: %w", normalised), timedOut},
		"the typed error":                   {typed, timedOut},
		"a reset":                           {reset, changed},
		"a reset, normalised":               {apperror.ForResource(reset, "req-1"), changed},
		"a login that ended":                {login, loginExpired},
		"a login that ended, normalised":    {apperror.ForResource(login, "req-1"), loginExpired},
		"something unavailable":             {gone, unavailable},
		"something unavailable, normalised": {apperror.ForResource(gone, "req-1"), unavailable},
		"the SDK client's error and status": {grpcplugin.ResourceDomainError(wire.Err()), failed},
		"a governance denial with text":     {&resourcev2.ResourceOperationError{Code: "GRANT_DENIED", Message: pluginSentence}, "GRANT_DENIED: Cross-plugin connection access is not permitted."},
		"a plain error with text":           {fmt.Errorf("%s", pluginSentence), failed},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			controller, source := generatedController(t)
			source.gets = true
			failing := &failingEventsService{laneService: newLaneService(t, controller), err: tc.err}
			h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
			h.relay.connections = &laneHTTPConnections{
				fakeConnections: &fakeConnections{
					Service:     failing,
					connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}},
				},
				observer: failing,
			}
			h.relay.resync()
			session := h.connect(t, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			events := findGenerated(t, laneTools(t, failing, ResourceReaders{}), "route-a", opGetResourceEvents)
			result, callErr := session.CallTool(ctx, &mcp.CallToolParams{
				Name: "fixture_resource_telemetry",
				Arguments: map[string]any{
					"connection_id": "route-a", "operation": "events", "resource_type": "opaque/items",
					"arguments": map[string]any{"reference": laneReference(events, "opaque/items"), "limit": 20},
				},
			})
			require.NoError(t, callErr)
			require.True(t, result.IsError)
			require.Len(t, result.Content, 1)
			require.Equal(t, tc.want, result.Content[0].(*mcp.TextContent).Text)
			encoded, marshalErr := json.Marshal(result)
			require.NoError(t, marshalErr)
			require.NotContains(t, string(encoded), "PLUGIN")
			require.Nil(t, result.StructuredContent, "structured failure content does not cross to an agent")
		})
	}
}

// errorResult (and errorFitting, which cuts it to the size) is the one way a relay failure becomes text an agent
// reads. Its argument must be fixed text. The sites below are the only ones that pass an
// error's own text, and each is host-originated:
//
//   - dispatchResourceGroup: the host's validation of the agent's own
//     arguments against descriptors the host built (three sites).
//   - searchPage: the errors of toolcatalog.Search, which are sentinels whose
//     texts are fixed and hold nothing of the query (toolcatalog/search.go).
//   - toolResponse: the write gate's refusal to send (apperror.NotSent). Only
//     the host makes that error, before anything reaches a plugin, and its type
//     does not cross from one.
//
// A new site that passes an error's text would be the path by which a plugin's
// sentence, which the host now keeps, reaches an agent; this fails until it is
// mapped to fixed text, or reviewed and listed here with its reason.
func TestErrorResultCarriesFixedTextOnly(t *testing.T) {
	reviewed := map[string]int{
		"resource_groups.go:dispatchResourceGroup": 3,
		"catalog_search.go:searchPage":             1,
		"tool_response.go:toolResponse":            1,
	}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	found := map[string]int{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		require.NoError(t, parseErr)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if name, isIdent := call.Fun.(*ast.Ident); !isIdent || (name.Name != "errorResult" && name.Name != "errorFitting") {
					return true
				}
				if len(call.Args) >= 1 && carriesAnError(call.Args[0]) {
					found[filepath.Base(path)+":"+fn.Name.Name]++
				}
				return true
			})
		}
	}
	require.Equal(t, reviewed, found)
}

// carriesAnError reports whether an expression passes the text of an error: a call
// of Error() or a value named err.
func carriesAnError(expr ast.Expr) bool {
	carries := false
	ast.Inspect(expr, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.CallExpr:
			if sel, ok := v.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" {
				carries = true
			}
		case *ast.Ident:
			if v.Name == "err" || strings.HasSuffix(v.Name, "Err") {
				carries = true
			}
		}
		return !carries
	})
	return carries
}
