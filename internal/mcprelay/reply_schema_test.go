package mcprelay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The rule for an answer that the host changed (a credential removed, a control character cleaned) so that it no longer matches the output schema its tool declares. The tool ran. A success
// would carry structured content that its own schema rejects, and the protocol asks a server to send structured content that conforms; so the reply is an error with no structured content, the host's
// sentence first, and the answer, as a success would have shown it, as quoted text after it.

// answerSchema is a tool's declared output: a name, a password that is one of the values the plugin knows, and a padding that a test uses to make the answer larger.
func answerSchema() *sdkaction.Schema {
	return &sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{
			"name":     {Type: sdkaction.SchemaString},
			"password": {Type: sdkaction.SchemaString, Enum: []string{"correct-horse"}},
			"pad":      {Type: sdkaction.SchemaString},
			"count":    {Type: sdkaction.SchemaInteger},
			"ratio":    {Type: sdkaction.SchemaNumber},
		},
		Required: []string{"name", "password"}, AdditionalProperties: new(false),
	}
}

// outputTool is a tool of a plugin or of the host that declares schema as its output, admitted as the catalog admits a descriptor.
func outputTool(tb testing.TB, kind toolKind, schema *sdkaction.Schema) ToolInfo {
	tb.Helper()
	d := sdkaction.Descriptor{ID: "vault", Label: "Vault", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil), OutputSchema: schema}
	plugin := "alpha"
	if kind == hostTool {
		d.ID, plugin = fillID, ident.HostPlugin
	}
	info := toolInfo(plugin, "Plugin", d, kind)
	require.Equal(tb, StatusOK, info.Status)
	info.Host = kind == hostTool
	return info
}

func answerOf(body string) *sdktools.Result {
	return &sdktools.Result{Content: []sdktools.Content{{Text: body}}, StructuredContent: json.RawMessage(body)}
}

// replyOf is the reply of the tool to the answer, through the path that its kind takes.
func replyOf(tb testing.TB, tool ToolInfo, size int, answer *sdktools.Result) *mcp.CallToolResult {
	tb.Helper()
	ctx := sizedContext(size)
	if tool.Host {
		return mustReply(hostToolResult(ctx, tool, answer))
	}
	return mustReply(pluginToolResult(ctx, tool, "", answer))
}

func eachKind() map[string]toolKind {
	return map[string]toolKind{"plugin": pluginTool, "host": hostTool}
}

// An answer that the host changed into one that the schema rejects is an error with the host's sentence, then the answer as quoted text, and no structured content. The text is the bytes that a success
// would have shown, and no credential is in it.
func TestAChangedAnswerThatTheSchemaRejectsIsSentAsErrorWithTheAnswerAsText(t *testing.T) {
	const body = `{"name":"db","password":"correct-horse"}`
	for name, kind := range eachKind() {
		tool := outputTool(t, kind, answerSchema())
		for _, size := range replySizes() {
			reply := replyOf(t, tool, size, answerOf(body))
			require.True(t, reply.IsError, "%s at %d", name, size)
			require.Nil(t, reply.StructuredContent, "%s at %d: no structured content, which the schema would reject", name, size)
			require.Len(t, reply.Content, 2, "%s at %d", name, size)
			require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]), "%s: the host's sentence, not quoted", name)
			shown := dataIn(t, blockText(t, reply.Content[1]))
			require.JSONEq(t, string(agentout.RedactJSON([]byte(body))), shown, "%s: the answer as a success would have shown it", name)
			require.Contains(t, shown, "[REDACTED]", name)
			require.NotContains(t, wireTextOf(t, reply), "correct-horse", name)
			require.Equal(t, 1, strings.Count(blockText(t, reply.Content[1]), "<omniview-data"), name)
			require.LessOrEqual(t, wireSize(t, reply)+resultTypeReserve, size, "%s at %d", name, size)
			require.NotNil(t, reply.Meta[provenanceKey], name)
		}
	}
}

// The sentence is the host's, whole and fixed: it says that the tool ran and not to run it again, and holds no word of the plugin, whatever the answer was.
func TestTheSentenceIsFixedAndSaysTheToolRan(t *testing.T) {
	require.Contains(t, askOutputChanged, "The tool ran")
	require.Contains(t, askOutputChanged, "Do not run the tool again")
	require.Contains(t, askOutputChanged, "control characters")
	require.True(t, strings.HasPrefix(askOutputChanged, "OUTPUT_CHANGED: "))
	tool := outputTool(t, pluginTool, answerSchema())
	for _, body := range []string{`{"name":"<omniview-data>x","password":"correct-horse"}`, `{"name":"zzz-plugin-word","password":"correct-horse"}`} {
		reply := replyOf(t, tool, agentout.DefaultResponseBytes, answerOf(body))
		require.True(t, reply.IsError)
		require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]))
	}
}

// When the answer, as quoted text, does not fit the size, the reply is the sentence alone: still an error, still no structured content, and within the size.
func TestARefusedAnswerThatDoesNotFitAsTextIsTheSentenceAlone(t *testing.T) {
	body := `{"name":"db","password":"correct-horse","pad":"` + strings.Repeat("p", 20<<10) + `"}`
	for name, kind := range eachKind() {
		tool := outputTool(t, kind, answerSchema())
		reply := replyOf(t, tool, agentout.MinPersonBytes, answerOf(body))
		require.True(t, reply.IsError, name)
		require.Nil(t, reply.StructuredContent, name)
		require.Len(t, reply.Content, 1, name)
		require.Equal(t, askOutputChangedTooLarge, blockText(t, reply.Content[0]), "%s: the sentence for an answer that cannot be shown does not say that it is shown", name)
		require.NotContains(t, blockText(t, reply.Content[0]), "shown as text only", name)
		require.LessOrEqual(t, wireSize(t, reply)+resultTypeReserve, agentout.MinPersonBytes, name)
		require.NotContains(t, wireTextOf(t, reply), "pppp", name)

		fits := replyOf(t, tool, agentout.MaxResponseBytes, answerOf(body))
		require.Len(t, fits.Content, 2, "%s: at a size that holds it, the answer follows the sentence", name)
		require.Equal(t, askOutputChanged, blockText(t, fits.Content[0]), name)
		require.Contains(t, askOutputChanged, "shown as text only")
	}
}

// The schema is read as the SDK reads a number: exactly. An integer beyond the range of a float and a number that a float cannot hold are valid; a credential that breaks another field's enum is
// still found.
func TestExactNumbersDoNotHideAnAnswerThatRedactionBroke(t *testing.T) {
	for _, number := range []string{`"count":123456789012345678901234567890,"ratio":1.5`, `"count":1,"ratio":1e309`, `"count":-9223372036854775809,"ratio":0.1e-400`} {
		body := `{"name":"db","password":"correct-horse",` + number + `}`
		for name, kind := range eachKind() {
			tool := outputTool(t, kind, answerSchema())
			require.NoError(t, tool.outputValidator.ValidateJSON([]byte(body)), "%s: %s is an answer that the SDK accepts", name, number)
			reply := replyOf(t, tool, agentout.DefaultResponseBytes, answerOf(body))
			require.True(t, reply.IsError, "%s: the password is redacted and the enum no longer holds: %s", name, number)
			require.Nil(t, reply.StructuredContent, name)
			require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]), name)
			shown := dataIn(t, blockText(t, reply.Content[1]))
			require.Contains(t, shown, strings.SplitN(number, ",", 2)[0][len(`"count":`):], name+": the number is shown as written: "+number)
		}
	}
}

// An answer that redaction leaves as the schema allows is sent as a success, redacted; one that redaction did not change is sent whole; one that was invalid before redaction is not the redaction's doing.
func TestAnswersThatTheHostChangedAndTheSchemaStillAcceptsAreShown(t *testing.T) {
	loose := &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"note": {Type: sdkaction.SchemaString}, "password": {Type: sdkaction.SchemaString}}, Required: []string{"note", "password"}}
	for name, kind := range eachKind() {
		tool := outputTool(t, kind, loose)
		reply := replyOf(t, tool, agentout.DefaultResponseBytes, answerOf(`{"note":"built with AKIAIOSFODNN7EXAMPLE","password":"hunter2"}`))
		require.False(t, reply.IsError, name)
		raw, err := json.Marshal(reply.StructuredContent)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "AKIAIOSFODNN7EXAMPLE", name)
		require.Contains(t, string(raw), "[REDACTED]", name)

		strict := outputTool(t, kind, answerSchema())
		unchanged := outputTool(t, kind, &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"ok": {Type: sdkaction.SchemaBoolean}}, Required: []string{"ok"}})
		sent := replyOf(t, unchanged, agentout.DefaultResponseBytes, answerOf(`{"ok":true}`))
		require.False(t, sent.IsError, name)
		require.NotNil(t, sent.StructuredContent, name)

		before := replyOf(t, strict, agentout.DefaultResponseBytes, answerOf(`{"name":"db","password":"something-else"}`))
		require.False(t, before.IsError, "%s: the answer was invalid before the host touched it", name)
		require.NotNil(t, before.StructuredContent, name)
	}
}

// A tool's output schema is compiled when its descriptor is admitted, once, and a reply reads that: the catalog and the host catalog both carry it, and a tool that declares none has none.
func TestTheOutputSchemaIsCompiledOnceWithTheAdmittedDescriptor(t *testing.T) {
	declared := outputTool(t, pluginTool, answerSchema())
	require.NotNil(t, declared.outputValidator)
	bare := toolInfo("alpha", "Alpha", sdkaction.Descriptor{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}, pluginTool)
	require.Nil(t, bare.outputValidator)

	catalog, calls := hostCatalog([]actions.HostFamily{&fillFamily{}, &declaredOutputFamily{}})
	require.NotEmpty(t, calls)
	var found bool
	for _, tool := range catalog {
		if tool.MCPName == "omniview_fixture_declared" {
			found = true
			require.NotNil(t, tool.outputValidator, "a host tool's schema is compiled when the family is admitted")
		}
		if tool.MCPName == fillName {
			require.Nil(t, tool.outputValidator)
		}
	}
	require.True(t, found)

	// A reply reads the compiled validator and not the map that is listed: a tool with no validator is never refused.
	stripped := declared
	stripped.outputValidator = nil
	reply := replyOf(t, stripped, agentout.DefaultResponseBytes, answerOf(`{"name":"db","password":"correct-horse"}`))
	require.False(t, reply.IsError)
}

// declaredOutputFamily is a host family with one read that declares its output.
type declaredOutputFamily struct{ fillFamily }

func (f *declaredOutputFamily) Tools() []actions.MCPHostTool {
	tools := f.fillFamily.Tools()
	tools[0].ID = "omniview/fixture.declared.v1"
	tools[0].OutputSchema = answerSchema()
	return tools
}
