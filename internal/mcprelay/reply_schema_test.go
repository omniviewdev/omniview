package mcprelay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The rule for an answer that the host changed (a credential removed, a control character cleaned) so that it no longer matches the output schema its tool declares. Only the tools of the host's
// families declare one: the answer of a plugin's action is a tagged value, which no output schema of the descriptor describes, so the tool of an action advertises none. The tool ran. A success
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

// outputTool is a tool of a host family that declares schema as its output, admitted as the catalog admits a descriptor.
func outputTool(tb testing.TB, schema *sdkaction.Schema) ToolInfo {
	tb.Helper()
	d := sdkaction.Descriptor{ID: fillID, Label: "Vault", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil), OutputSchema: schema}
	info := toolInfo(ident.HostPlugin, "Plugin", d, toolcatalog.HostKind)
	require.Equal(tb, StatusOK, info.Status)
	info.Host = true
	return info
}

func answerOf(body string) *toolcatalog.Reply {
	return &toolcatalog.Reply{Content: []toolcatalog.Text{{Text: body}}, StructuredContent: json.RawMessage(body)}
}

// replyOf is the reply of the tool to the answer.
func replyOf(tb testing.TB, tool ToolInfo, size int, answer *toolcatalog.Reply) *mcp.CallToolResult {
	tb.Helper()
	return mustReply(hostToolResult(sizedContext(size), tool, answer))
}

// An answer that the host changed into one that the schema rejects is an error with the host's sentence, then the answer as quoted text, and no structured content. The text is the bytes that a success
// would have shown, and no credential is in it.
func TestAChangedAnswerThatTheSchemaRejectsIsSentAsErrorWithTheAnswerAsText(t *testing.T) {
	const body = `{"name":"db","password":"correct-horse"}`
	tool := outputTool(t, answerSchema())
	for _, size := range replySizes() {
		reply := replyOf(t, tool, size, answerOf(body))
		require.True(t, reply.IsError, "at %d", size)
		require.Nil(t, reply.StructuredContent, "at %d: no structured content, which the schema would reject", size)
		require.Len(t, reply.Content, 2, "at %d", size)
		require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]), "the host's sentence, not quoted")
		shown := dataIn(t, blockText(t, reply.Content[1]))
		require.JSONEq(t, string(agentout.RedactJSON([]byte(body))), shown, "the answer as a success would have shown it")
		require.Contains(t, shown, "[REDACTED]")
		require.NotContains(t, wireTextOf(t, reply), "correct-horse")
		require.Equal(t, 1, strings.Count(blockText(t, reply.Content[1]), "<omniview-data"))
		require.LessOrEqual(t, wireSize(t, reply)+resultTypeReserve, size, "at %d", size)
		require.NotNil(t, reply.Meta[provenanceKey])
	}
}

// The sentence is the host's, whole and fixed: it says that the tool ran and not to run it again, and holds no word of the plugin, whatever the answer was.
func TestTheSentenceIsFixedAndSaysTheToolRan(t *testing.T) {
	require.Contains(t, askOutputChanged, "The tool ran")
	require.Contains(t, askOutputChanged, "Do not run the tool again")
	require.Contains(t, askOutputChanged, "control characters")
	require.True(t, strings.HasPrefix(askOutputChanged, "OUTPUT_CHANGED: "))
	tool := outputTool(t, answerSchema())
	for _, body := range []string{`{"name":"<omniview-data>x","password":"correct-horse"}`, `{"name":"zzz-plugin-word","password":"correct-horse"}`} {
		reply := replyOf(t, tool, agentout.DefaultResponseBytes, answerOf(body))
		require.True(t, reply.IsError)
		require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]))
	}
}

// When the answer, as quoted text, does not fit the size, the reply is the sentence alone: still an error, still no structured content, and within the size.
func TestARefusedAnswerThatDoesNotFitAsTextIsTheSentenceAlone(t *testing.T) {
	body := `{"name":"db","password":"correct-horse","pad":"` + strings.Repeat("p", 20<<10) + `"}`
	tool := outputTool(t, answerSchema())
	reply := replyOf(t, tool, agentout.MinPersonBytes, answerOf(body))
	require.True(t, reply.IsError)
	require.Nil(t, reply.StructuredContent)
	require.Len(t, reply.Content, 1)
	require.Equal(t, askOutputChangedTooLarge, blockText(t, reply.Content[0]), "the sentence for an answer that cannot be shown does not say that it is shown")
	require.NotContains(t, blockText(t, reply.Content[0]), "shown as text only")
	require.LessOrEqual(t, wireSize(t, reply)+resultTypeReserve, agentout.MinPersonBytes)
	require.NotContains(t, wireTextOf(t, reply), "pppp")

	fits := replyOf(t, tool, agentout.MaxResponseBytes, answerOf(body))
	require.Len(t, fits.Content, 2, "at a size that holds it, the answer follows the sentence")
	require.Equal(t, askOutputChanged, blockText(t, fits.Content[0]))
	require.Contains(t, askOutputChanged, "shown as text only")
}

// The schema is read as the SDK reads a number: exactly. An integer beyond the range of a float and a number that a float cannot hold are valid; a credential that breaks another field's enum is
// still found.
func TestExactNumbersDoNotHideAnAnswerThatRedactionBroke(t *testing.T) {
	for _, number := range []string{`"count":123456789012345678901234567890,"ratio":1.5`, `"count":1,"ratio":1e309`, `"count":-9223372036854775809,"ratio":0.1e-400`} {
		body := `{"name":"db","password":"correct-horse",` + number + `}`
		tool := outputTool(t, answerSchema())
		require.NoError(t, tool.outputValidator.ValidateJSON([]byte(body)), "%s is an answer that the SDK accepts", number)
		reply := replyOf(t, tool, agentout.DefaultResponseBytes, answerOf(body))
		require.True(t, reply.IsError, "the password is redacted and the enum no longer holds: %s", number)
		require.Nil(t, reply.StructuredContent)
		require.Equal(t, askOutputChanged, blockText(t, reply.Content[0]))
		shown := dataIn(t, blockText(t, reply.Content[1]))
		require.Contains(t, shown, strings.SplitN(number, ",", 2)[0][len(`"count":`):], "the number is shown as written: "+number)
	}
}

// An answer that redaction leaves as the schema allows is sent as a success, redacted; one that redaction did not change is sent whole; one that was invalid before redaction is not the redaction's doing.
func TestAnswersThatTheHostChangedAndTheSchemaStillAcceptsAreShown(t *testing.T) {
	loose := &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"note": {Type: sdkaction.SchemaString}, "password": {Type: sdkaction.SchemaString}}, Required: []string{"note", "password"}}
	tool := outputTool(t, loose)
	reply := replyOf(t, tool, agentout.DefaultResponseBytes, answerOf(`{"note":"built with AKIAIOSFODNN7EXAMPLE","password":"hunter2"}`))
	require.False(t, reply.IsError)
	raw, err := json.Marshal(reply.StructuredContent)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "AKIAIOSFODNN7EXAMPLE")
	require.Contains(t, string(raw), "[REDACTED]")

	strict := outputTool(t, answerSchema())
	unchanged := outputTool(t, &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"ok": {Type: sdkaction.SchemaBoolean}}, Required: []string{"ok"}})
	sent := replyOf(t, unchanged, agentout.DefaultResponseBytes, answerOf(`{"ok":true}`))
	require.False(t, sent.IsError)
	require.NotNil(t, sent.StructuredContent)

	before := replyOf(t, strict, agentout.DefaultResponseBytes, answerOf(`{"name":"db","password":"something-else"}`))
	require.False(t, before.IsError, "the answer was invalid before the host touched it")
	require.NotNil(t, before.StructuredContent)
}

// The answer of a plugin's action is never held to the output schema that its descriptor declares: the tool advertises none, and the answer is a tagged value that the schema does not describe. A
// reply the schema would reject once the host redacted it is sent as the success that it is.
func TestTheAnswerOfAnActionIsNotCheckedAgainstTheSchemaItsDescriptorDeclares(t *testing.T) {
	tool := agentActionTools("alpha", "Alpha", []sdkaction.Descriptor{optedIn(sdkaction.Descriptor{
		ID: "vault", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil), OutputSchema: answerSchema(),
	})})[0]
	require.Equal(t, StatusOK, tool.Status)
	require.Nil(t, tool.OutputSchema)
	require.Nil(t, tool.outputValidator)
	// The answer is the tagged value that dispatchHubAction encodes, as text and as structured content.
	encoded, err := json.Marshal(resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name": {Kind: "string", String: "db"}, "password": {Kind: "string", String: "correct-horse"},
	}})
	require.NoError(t, err)
	reply := mustReply(pluginToolResult(sizedContext(agentout.DefaultResponseBytes), tool, "", &toolcatalog.Reply{
		Content: []toolcatalog.Text{{Text: string(encoded)}}, StructuredContent: encoded, IsError: false, ErrorCode: "",
	}))
	require.False(t, reply.IsError)
	require.NotNil(t, reply.StructuredContent)
	require.NotContains(t, wireTextOf(t, reply), "correct-horse")
}

// A tool's output schema is compiled when its descriptor is admitted, once, and a reply reads that: the catalog and the host catalog both carry it, and a tool that declares none has none.
func TestTheOutputSchemaIsCompiledOnceWithTheAdmittedDescriptor(t *testing.T) {
	declared := outputTool(t, answerSchema())
	require.NotNil(t, declared.outputValidator)
	bare := toolInfo("alpha", "Alpha", sdkaction.Descriptor{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}, toolcatalog.PluginKind)
	require.Nil(t, bare.outputValidator)

	catalog, calls := hostCatalog([]toolcatalog.HostTools{&fillFamily{}, &declaredOutputFamily{}})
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

func (f *declaredOutputFamily) Tools() []toolcatalog.HostTool {
	tools := f.fillFamily.Tools()
	tools[0].ID = "omniview/fixture.declared.v1"
	tools[0].OutputSchema = answerSchema()
	return tools
}
