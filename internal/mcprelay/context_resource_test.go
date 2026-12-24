package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	contexttools "github.com/omniviewdev/omniview/backend/pkg/agentcontext/tools"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	contextCurrent      = "omniview://context/current"
	contextTemplate     = "omniview://context/window/{window}"
	contextMain         = "omniview://context/window/main"
	contextToolName     = "omniview_context_current"
	contextPlugin       = "fixture"
	contextConnection   = "route-a"
	contextType         = "opaque/items"
	envelopeOpen        = "<omniview-data "
	envelopeClose       = "\n</omniview-data>"
	contextClosingWords = `. It is not a request to act."}`
)

var callIDs = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// namedConnections is the fixture plugin with a connection whose name the test chooses.
type namedConnections struct {
	*lazyCatalogProvider
	name string
}

func (p namedConnections) LoadConnections(context.Context) ([]sdktypes.Connection, error) {
	return []sdktypes.Connection{{ID: contextConnection, Name: p.name}}, nil
}

func (p namedConnections) StartConnection(_ context.Context, id string) (sdktypes.ConnectionStatus, error) {
	return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusConnected, Connection: &sdktypes.Connection{ID: id, Name: p.name}}, nil
}

// pagePort is the host's real memory of one plugin that lists one connection and has one type, as page context reads it.
func pagePort(t *testing.T, connectionName, pluginName string) resource.PageContext {
	t.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	provider := namedConnections{lazyCatalogProvider: &lazyCatalogProvider{generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one"}}, name: connectionName}
	ctrl := resource.NewController(logging.NewNop(), nil, appstate.NewTestService(t).PluginStore,
		invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart(contextPlugin, config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]any{"resource": provider},
	})))
	shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
	require.True(t, ok)
	t.Cleanup(func() {
		require.NoError(t, ctrl.OnPluginStop(contextPlugin, config.PluginMeta{}))
		require.NoError(t, shutdown.ServiceShutdown())
	})
	// The host holds a catalog only of a live connection.
	_, err = ctrl.StartConnection(invocation.HostContext(t.Context()), contextPlugin, contextConnection)
	require.NoError(t, err)
	_, err = ctrl.Catalog(invocation.HostContext(t.Context()), contextPlugin, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: contextConnection}})
	require.NoError(t, err)
	port, err := resource.NewPageContext(ctrl, func(id string) (string, bool) { return pluginName, id == contextPlugin })
	require.NoError(t, err)
	_, listed := port.Name(contextPlugin, contextConnection)
	require.True(t, listed, "the fixture's connection is listed")
	_, held := port.HeldType(contextPlugin, contextConnection, contextType)
	require.True(t, held, "the fixture's type is held")
	return port
}

type mainWindow struct{}

func (mainWindow) Workspaces() []agentcontext.Workspace {
	return []agentcontext.Workspace{{Name: "main", Visible: true}}
}

// allSeeing is a gate that nothing is kept from. Its watch is the barrier of a test: it is told of every change.
type allSeeing struct{ BoundRead }

func (allSeeing) Sharing() agentcontext.Sharing          { return agentcontext.SharingSelection }
func (allSeeing) PluginOn(string) bool                   { return true }
func (allSeeing) PluginContent(string) bool              { return true }
func (allSeeing) Sees(string, string) bool               { return true }
func (allSeeing) ReadsResources(string, string) bool     { return true }
func (allSeeing) Withholds(resourcev2.ResourceType) bool { return false }

// pageRig is the relay with page context as the application wires it: the real store, view and port, and a real client.
type pageRig struct {
	*subscriptionsFixture
	store    *agentcontext.Store
	view     *agentcontext.View
	window   agentcontext.Window
	sentinel chan struct{}
}

func newPageRig(t *testing.T, connectionName, pluginName string, configure ...func(*Options)) *pageRig {
	t.Helper()
	port := pagePort(t, connectionName, pluginName)
	return newPageRigOf(t, pagePorts{port: port, types: port, health: heldHost{}, signals: heldHost{}, windows: mainWindow{}}, configure...)
}

// pagePorts is what the view of a rig asks: the host's memory, the types that it holds, the checks, the signals and the
// windows.
type pagePorts struct {
	port    resource.PageContext
	types   agentcontext.Types
	health  agentcontext.Health
	signals agentcontext.Signals
	windows agentcontext.Windows
}

func newPageRigOf(t *testing.T, ports pagePorts, configure ...func(*Options)) *pageRig {
	t.Helper()
	port := ports.port
	r := &pageRig{
		store:    agentcontext.NewStore(),
		window:   agentcontext.Window{Name: "main", Scope: invocation.NewScope(invocation.KindWindow), Document: "document-1"},
		sentinel: make(chan struct{}, 256),
	}
	clock := func() time.Time { return time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC) }
	r.view = agentcontext.NewView(r.store, port, ports.types, ports.health, ports.signals, ports.windows, clock)
	t.Cleanup(r.view.Close)
	port.Observe(r.view.Changed)
	r.subscriptionsFixture = newSubscriptionsFixture(t, func(o *Options) {
		o.Resources = []ResourceProvider{NewContextResources(r.view)}
		o.HostTools = []toolcatalog.HostTools{contexttools.New(r.view)}
		o.ContextWants = r.store.SetSharing
		for _, change := range configure {
			change(o)
		}
	})
	r.relay.resync()
	settle(r.relay)
	cancel, err := r.view.Watch(allSeeing{}, "", func() {
		select {
		case r.sentinel <- struct{}{}:
		default:
		}
	})
	require.NoError(t, err)
	t.Cleanup(cancel)
	return r
}

// detail is the record of a detail page of the fixture plugin with the title, and with its one subject.
func detail(title string) map[string]any {
	return map[string]any{
		"v": 1, "visit": 1, "unsaved": false, "connection": contextConnection,
		"page": map[string]any{"plugin": contextPlugin, "contribution": "items", "kind": "detail", "title": title, "crumbs": []any{"Items"}},
		"subject": map[string]any{
			"kind": "resource", "route": map[string]any{"connection": contextConnection}, "label": title,
			"reference": map[string]any{"address": map[string]any{
				"provider": "fixture-native", "authority": "fixture", "type": contextType, "scope": []any{}, "id": title,
			}},
		},
	}
}

func (r *pageRig) publish(t *testing.T, record map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	require.NoError(t, r.store.Publish(r.window, string(encoded), func() bool { return true }))
}

// publishUnseen publishes a change that the subscriber may not be told of and returns once every watch has looked at it.
func (r *pageRig) publishUnseen(t *testing.T, record map[string]any) {
	t.Helper()
	for len(r.sentinel) > 0 {
		<-r.sentinel
	}
	wait := func() {
		select {
		case <-r.sentinel:
		case <-time.After(eventTimeout):
			t.Fatal("the view told no watch of the change")
		}
	}
	r.clock.Advance(resourceUpdateInterval)
	r.publish(t, record)
	wait()
	// The pass that told the barrier may still be looking at the other watches. A second change is told by a later pass.
	record["unsaved"] = record["unsaved"] != true
	r.publish(t, record)
	wait()
}

func readContext(t *testing.T, session interface {
	ReadResource(context.Context, *mcp.ReadResourceParams) (*mcp.ReadResourceResult, error)
}, uri string) string {
	t.Helper()
	result, err := session.ReadResource(t.Context(), readParams(uri))
	require.NoError(t, err)
	require.Len(t, result.Contents, 1)
	require.Equal(t, privateScope, result.CacheScope)
	return result.Contents[0].Text
}

// structuredJSON is the structured content of a result as a client holds it, written again.
func structuredJSON(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	encoded, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	return string(encoded)
}

// membersOf is a member of a record that is an object.
func membersOf(t *testing.T, value any) map[string]any {
	t.Helper()
	members, ok := value.(map[string]any)
	require.True(t, ok, "%T is no object", value)
	return members
}

// textOf is the one text of a result of a tool.
func textOf(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	require.Len(t, result.Content, 1)
	content, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok, "%T is no text", result.Content[0])
	return content.Text
}

// body is the JSON inside the one envelope of the text of the resource.
func body(t *testing.T, text string) string {
	t.Helper()
	require.Equal(t, 1, strings.Count(text, envelopeOpen), "one envelope: %s", text)
	require.Equal(t, 1, strings.Count(text, strings.TrimPrefix(envelopeClose, "\n")), "one envelope: %s", text)
	require.True(t, strings.HasPrefix(text, envelopeOpen), "nothing before the envelope: %s", text)
	require.True(t, strings.HasSuffix(text, envelopeClose), "nothing after the envelope: %s", text)
	_, inside, found := strings.Cut(strings.TrimSuffix(text, envelopeClose), "\n")
	require.True(t, found)
	return inside
}

func callContext(t *testing.T, session *mcp.ClientSession, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: contextToolName, Arguments: args})
	require.NoError(t, err)
	return result
}

func TestAnAgentReadsThePageAndIsToldWhenItChanges(t *testing.T) {
	r := newPageRig(t, "Lab", "Fixture plugin")
	r.publish(t, detail("alpha"))
	c := r.connectWatching(t, "")

	listed, err := c.ListResources(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{contextCurrent}, uris(listed.Resources))
	templates, err := c.ListResourceTemplates(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, templates.ResourceTemplates, 1)
	require.Equal(t, contextTemplate, templates.ResourceTemplates[0].URITemplate)

	current := body(t, readContext(t, c, contextCurrent))
	require.Contains(t, current, `"title":"alpha"`)
	require.Contains(t, current, `"connection":{"id":"route-a","name":"Lab"}`)
	require.Contains(t, current, `"pluginName":"Fixture plugin"`)
	require.True(t, strings.HasSuffix(current, contextClosingWords), current)
	require.Equal(t, current, body(t, readContext(t, c, contextMain)), "the window by its name")
	for _, unknown := range []string{"omniview://context/window/other", "omniview://context/window/" + strings.Repeat("w", 65)} {
		_, err = c.ReadResource(t.Context(), readParams(unknown))
		code, message, data := toldOf(t, err, unknown)
		const nothing = "omniview://context/nothing"
		_, err = c.ReadResource(t.Context(), readParams(nothing))
		nothingCode, nothingMessage, nothingData := toldOf(t, err, nothing)
		require.Equal(t, []any{nothingCode, nothingMessage, nothingData}, []any{code, message, data}, "as a URI that nothing serves")
	}
	var refused *jsonrpc.Error
	require.ErrorAs(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "omniview://context/window/other"}), &refused)

	// The tool answers the same JSON, under the read-only preset that the relay starts with.
	result := callContext(t, c.ClientSession, map[string]any{})
	require.False(t, result.IsError)
	require.JSONEq(t, current, structuredJSON(t, result))
	require.Equal(t, current, body(t, textOf(t, result)))

	c.subscribe(t, contextCurrent)
	r.clock.Advance(resourceUpdateInterval)
	r.publish(t, detail("beta"))
	c.expect(t, contextCurrent)
	require.Contains(t, body(t, readContext(t, c, contextCurrent)), `"title":"beta"`)

	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: contextCurrent}))
	r.publishUnseen(t, detail("gamma"))
	r.quiet(t, c)
}

func TestASubscriberHearsNothingOfAPageAfterABlock(t *testing.T) {
	for _, byDefault := range []bool{false, true} {
		t.Run(fmt.Sprintf("block by default %t", byDefault), func(t *testing.T) {
			r := newPageRig(t, "Lab", "Fixture plugin")
			allow, block := actions.AccessInherit, actions.AccessBlocked
			if byDefault {
				require.NoError(t, r.service.SetBlockConnectionsByDefault(r.settingsCtx, true))
				allow, block = actions.AccessAllowed, actions.AccessInherit
				require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, contextPlugin, "", contextConnection, allow))
			}
			r.publish(t, detail("alpha"))
			c := r.connectWatching(t, "")
			c.subscribe(t, contextCurrent)
			r.clock.Advance(resourceUpdateInterval)
			r.publish(t, detail("beta"))
			c.expect(t, contextCurrent)
			require.Contains(t, readContext(t, c, contextCurrent), `"title":"beta"`)

			// A change of the policy tells every subscription once to read again, and admits it under the new one.
			r.clock.Advance(resourceUpdateInterval)
			require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, contextPlugin, "", contextConnection, block))
			c.expect(t, contextCurrent)
			after := body(t, readContext(t, c, contextCurrent))
			for _, shown := range []string{"beta", "Lab", contextConnection, contextPlugin, "Fixture", "items", "Items"} {
				require.NotContains(t, after, shown)
			}
			require.Contains(t, after, `"withheld":{"page":1,"subjects":0}`)

			r.publishUnseen(t, detail("gamma"))
			r.quiet(t, c)
			r.publishUnseen(t, detail("delta"))
			r.quiet(t, c)

			// Allowed again, it is told of what the page is now.
			r.clock.Advance(resourceUpdateInterval)
			require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, contextPlugin, "", contextConnection, allow))
			c.expect(t, contextCurrent)
			r.clock.Advance(resourceUpdateInterval)
			r.publish(t, detail("epsilon"))
			c.expect(t, contextCurrent)
		})
	}
}

func TestPageContextWithSharingOffSaysSoAndNothingElse(t *testing.T) {
	r := newPageRig(t, "Lab", "Fixture plugin")
	r.publish(t, detail("alpha"))
	require.NoError(t, r.service.SetContextSharing(r.settingsCtx, SharingOff))
	session := r.connect(t, nil)

	const off = `{"sharing":"off","note":"Context sharing is off."}`
	require.JSONEq(t, off, body(t, readContext(t, session, contextCurrent)))
	require.JSONEq(t, off, body(t, readContext(t, session, "omniview://context/window/other")))
	require.JSONEq(t, off, structuredJSON(t, callContext(t, session, map[string]any{"window": "other"})))
	_, held := r.store.Get("main")
	require.False(t, held, "nothing is held while sharing is off")
}

func TestThePageContextToolRefusesWhatItDoesNotServe(t *testing.T) {
	r := newPageRig(t, "Lab", "Fixture plugin")
	r.publish(t, detail("alpha"))
	session := r.connect(t, nil)

	for _, window := range []string{"other", strings.Repeat("w", 65), strings.Repeat("é", 33)} {
		result := callContext(t, session, map[string]any{"window": window})
		require.True(t, result.IsError, window)
		require.NotContains(t, textOf(t, result), window)
	}
	require.False(t, callContext(t, session, map[string]any{"window": "main"}).IsError)

	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, contextToolName, ToolOverride{Enabled: new(false)}))
	require.NotContains(t, toolNames(t, session), contextToolName)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: contextToolName, Arguments: map[string]any{}})
	text, failed := toolText(t, result, err)
	require.True(t, failed)
	require.NotContains(t, text, "alpha")
}

func TestPageContextIsAuditedWithoutArgumentOrContent(t *testing.T) {
	r := newPageRig(t, "canary-connection", "canary-plugin")
	r.publish(t, detail("canary-title"))
	c := r.connectWatching(t, "")
	r.audited()

	readContext(t, c, contextMain)
	c.subscribe(t, contextCurrent)
	require.False(t, callContext(t, c.ClientSession, map[string]any{"window": "main"}).IsError)

	events := r.audited()
	require.NotEmpty(t, events)
	said := fmt.Sprintf("%+v %+v", events, r.logs.Records())
	require.NotContains(t, said, "canary")
	require.NotContains(t, said, "main")
}

// The record is a hint: what it names is read by no tool.
func TestAPageWidensNoRead(t *testing.T) {
	r := newPageRig(t, "Lab", "Fixture plugin")
	require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, contextPlugin, "", contextConnection, actions.AccessBlocked))
	require.NoError(t, r.service.SetConnectionAccess(r.settingsCtx, "kubernetes", "", "prod", actions.AccessBlocked))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, Scope{}, "kubernetes_list_namespaces", ToolOverride{Enabled: new(true)}))
	session := r.connect(t, nil)
	// Every tool that reads a connection, with no connection_id.
	everyCall := func() map[string]string {
		listed, err := session.ListTools(t.Context(), nil)
		require.NoError(t, err)
		answers := map[string]string{}
		for _, tool := range listed.Tools {
			// alpha_ping is a plugin's action, which asks the person first and reads no connection.
			if tool.Name == contextToolName || tool.Name == "alpha_ping" {
				continue
			}
			result, callErr := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.Name, Arguments: map[string]any{}})
			text, failed := toolText(t, result, callErr)
			// The id of one call is in no other.
			answers[tool.Name] = fmt.Sprint(failed, " ", callIDs.ReplaceAllString(text, "id"))
		}
		require.Contains(t, answers, "kubernetes_resource_read")
		return answers
	}

	before := everyCall()
	record := detail("alpha")
	record["connection"] = "prod"
	membersOf(t, record["page"])["plugin"] = "kubernetes"
	membersOf(t, record["subject"])["route"] = map[string]any{"connection": "prod"}
	r.publish(t, record)
	require.Equal(t, before, everyCall())
	r.publish(t, detail("alpha"))
	require.Equal(t, before, everyCall())
}

// shortened is the start of a hostile text, short enough for a title of the record.
func shortened(text string) string {
	runes := []rune(text)
	return string(runes[:min(len(runes), 50)])
}

func TestTheTextOfAPageStaysInsideItsEnvelope(t *testing.T) {
	var hostile atomic.Pointer[string]
	first := agentouttest.Corpus()[0].Text
	hostile.Store(&first)
	for _, attempt := range agentouttest.Corpus() {
		t.Run(attempt.Name, func(t *testing.T) {
			text := shortened(attempt.Text)
			r := newPageRig(t, text, text)
			record := detail("alpha")
			page := membersOf(t, record["page"])
			page["title"], page["crumbs"] = text, []any{text}
			membersOf(t, record["subject"])["label"] = text
			r.publish(t, record)
			session := r.connect(t, nil)

			read := readContext(t, session, contextCurrent)
			require.True(t, json.Valid([]byte(body(t, read))), read)
			result := callContext(t, session, map[string]any{})
			require.False(t, result.IsError)
			require.Equal(t, body(t, read), body(t, textOf(t, result)))
		})
	}
}

func TestAPageAtTheLeastReplySizeIsCutAndNotRefused(t *testing.T) {
	// Names of 512 characters that are each several bytes of a reply.
	long := strings.Repeat("\"<>&", 128)
	r := newPageRig(t, long, long)
	require.NoError(t, r.service.SetContextSharing(r.settingsCtx, SharingSelection))
	require.NoError(t, r.service.SetResponseBytes(r.settingsCtx, agentout.MinPersonBytes))
	record := detail("alpha")
	subjects := make([]any, 20)
	for i := range subjects {
		subjects[i] = detail(fmt.Sprintf("%02d-%s", i, strings.Repeat("\"", 40)))["subject"]
	}
	record["selection"] = map[string]any{"count": 20, "subjects": subjects}
	r.publish(t, record)
	session := r.connect(t, nil)

	for _, uri := range []string{contextCurrent, contextMain} {
		result, err := session.ReadResource(t.Context(), readParams(uri))
		require.NoError(t, err)
		encoded, marshalErr := json.Marshal(result)
		require.NoError(t, marshalErr)
		require.LessOrEqual(t, len(encoded), agentout.MinPersonBytes)
		require.NotContains(t, result.Contents[0].Text, `"truncated":{"subjects":0}`)
	}
	result := callContext(t, session, map[string]any{})
	require.False(t, result.IsError, textOf(t, result))
	var answered struct {
		Truncated struct {
			Subjects int `json:"subjects"`
			Names    int `json:"names"`
		} `json:"truncated"`
	}
	require.NoError(t, json.Unmarshal([]byte(structuredJSON(t, result)), &answered))
	require.Positive(t, answered.Truncated.Subjects)
	require.Positive(t, answered.Truncated.Names)
}
